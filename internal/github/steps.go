package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fini-net/gh-observer/v4/internal/debug"
)

// StepInfo is one workflow step of a job, as Actions reports it. Steps run
// in order and GitHub lists all of them, including the ones that have not
// started (status pending or queued); Status and Conclusion are lowercased
// like every other status the app carries (issue #651).
type StepInfo struct {
	Name        string
	Status      string
	Conclusion  string
	StartedAt   *time.Time
	CompletedAt *time.Time
}

// CheckRunSteps is what a steps lookup found for one check run: its steps,
// and how many earlier steps of the job were left out of them because the
// job has more than the lookup asks for.
type CheckRunSteps struct {
	Steps   []StepInfo
	Omitted int
}

const (
	// defaultGraphQLURL is api.github.com's GraphQL endpoint, which
	// APIURLsForHost leaves blank for the public host (the GraphQL client
	// library supplies it); a request built by hand needs the literal. It
	// has to be the endpoint the library uses, api.github.com/graphql, so
	// that the two kinds of request go to the same place.
	defaultGraphQLURL = "https://api.github.com/graphql"

	// maxStepsCheckRunsPerQuery caps how many check runs one steps request
	// asks about. The lookup is cheap in rate-limit points (a request with
	// 100 check runs still costs the 1-point minimum) but not in time: on a
	// busy repo 50 took about 5s and 100 about 6s, and GitHub cuts requests
	// off at around 10s. Smaller requests that run side by side finish
	// sooner than one large one.
	maxStepsCheckRunsPerQuery = 50

	// maxStepsQueriesInFlight bounds how many steps requests run at once.
	maxStepsQueriesInFlight = 4

	// maxStepsFetched caps how many steps are requested per check run.
	// The LAST steps are the ones asked for, so a long-running job always
	// reports the step it is on; CheckRunSteps.Omitted says how many
	// earlier steps were passed over.
	maxStepsFetched = 100
)

// FetchCheckRunSteps looks up the workflow steps of check runs by their
// GraphQL node IDs (CheckRunInfo.CheckRunNodeID), for PR and repo mode's steps
// toggle (issues #651, #659). It returns what was found for each ID asked about
// — a check run with no steps (a third-party app's) maps to an empty entry
// — the lowest rate-limit remaining seen, and an error if any request
// failed, along with whatever the other requests found; the rate limit is
// then the lowest seen by the requests that succeeded. A check run that no
// longer exists (its run was re-run since the checks were read) gets no
// entry rather than an error: GitHub reports it as a NOT_FOUND error for
// its alias alone, and the rest of the response is good.
//
// This is a hand-built request rather than a githubv4 query struct because
// the number of check runs varies and each needs its own aliased `node`
// field. Steps are fetched apart from the batched PR query on purpose: with
// steps inline that query returned 502 Bad Gateway on a busy repo (see the
// comment on repoContextNode for the same story with annotations), while
// the same steps cost one point when asked for this way.
func FetchCheckRunSteps(ctx context.Context, token, host string, nodeIDs []string) (map[string]CheckRunSteps, int, error) {
	client := newAuthenticatedHTTPClient(ctx, token)
	return fetchCheckRunSteps(ctx, client, graphQLEndpointForHost(host), nodeIDs)
}

// graphQLEndpointForHost returns the GraphQL endpoint a hand-built request
// should be sent to for the host.
func graphQLEndpointForHost(host string) string {
	if _, graphqlURL := APIURLsForHost(host); graphqlURL != "" {
		return graphqlURL
	}
	return defaultGraphQLURL
}

// fetchCheckRunSteps is FetchCheckRunSteps against an explicit endpoint
// and client, so tests can point it at a local server.
func fetchCheckRunSteps(ctx context.Context, client *http.Client, endpoint string, nodeIDs []string) (map[string]CheckRunSteps, int, error) {
	found := make(map[string]CheckRunSteps)
	ids := uniqueNonEmpty(nodeIDs)
	if len(ids) == 0 {
		return found, UnknownRateLimit, nil
	}

	chunks := chunkStrings(ids, maxStepsCheckRunsPerQuery)
	results := make([]stepsChunkResult, len(chunks))
	var wg sync.WaitGroup
	inFlight := make(chan struct{}, maxStepsQueriesInFlight)
	for i, chunk := range chunks {
		wg.Add(1)
		go func(i int, ids []string) {
			defer wg.Done()
			inFlight <- struct{}{}
			defer func() { <-inFlight }()
			results[i] = fetchStepsChunk(ctx, client, endpoint, ids)
		}(i, chunk)
	}
	wg.Wait()

	rateLimitRemaining := UnknownRateLimit
	var errs []error
	for _, result := range results {
		if result.err != nil {
			errs = append(errs, result.err)
			continue
		}
		for id, steps := range result.found {
			found[id] = steps
		}
		if result.rateLimitRemaining < rateLimitRemaining {
			rateLimitRemaining = result.rateLimitRemaining
		}
	}
	if len(errs) > 0 {
		return found, rateLimitRemaining, fmt.Errorf("failed to fetch steps for %d of %d requests: %w", len(errs), len(chunks), errors.Join(errs...))
	}

	debug.Log("fetched check run steps", "check_runs", len(ids), "requests", len(chunks),
		"rate_limit_remaining", rateLimitRemaining)
	return found, rateLimitRemaining, nil
}

// stepsChunkResult is the outcome of one steps request.
type stepsChunkResult struct {
	found              map[string]CheckRunSteps
	rateLimitRemaining int
	err                error
}

// fetchStepsChunk asks for the steps of one request's worth of check runs.
func fetchStepsChunk(ctx context.Context, client *http.Client, endpoint string, ids []string) stepsChunkResult {
	// Each check run gets its own alias so one request carries them all:
	//   c0: node(id: $id0) { ... on CheckRun { steps(last: 100) { ... } } }
	var query strings.Builder
	declarations := make([]string, len(ids))
	for i := range ids {
		declarations[i] = fmt.Sprintf("$id%d: ID!", i)
	}
	fmt.Fprintf(&query, "query(%s) {\n", strings.Join(declarations, ", "))
	for i := range ids {
		fmt.Fprintf(&query, "c%d: node(id: $id%d) { ... on CheckRun { steps(last: %d) { totalCount nodes { name status conclusion startedAt completedAt } } } }\n",
			i, i, maxStepsFetched)
	}
	query.WriteString("rateLimit { limit remaining }\n}")

	variables := make(map[string]string, len(ids))
	for i, id := range ids {
		variables[fmt.Sprintf("id%d", i)] = id
	}
	payload, err := json.Marshal(map[string]any{"query": query.String(), "variables": variables})
	if err != nil {
		return stepsChunkResult{err: fmt.Errorf("encoding steps query: %w", err)}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return stepsChunkResult{err: fmt.Errorf("building steps request: %w", err)}
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return stepsChunkResult{err: fmt.Errorf("steps request: %w", err)}
	}
	// Nothing can be done with a failure to close a body that was read in
	// full, so it is discarded explicitly.
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxStepsResponseBytes))
	if err != nil {
		return stepsChunkResult{err: fmt.Errorf("reading steps response: %w", err)}
	}
	if resp.StatusCode != http.StatusOK {
		// Truncated: a 502/504 body is an HTML error page, not data.
		return stepsChunkResult{err: fmt.Errorf("steps request: %s: %s", resp.Status, responseExcerpt(body))}
	}

	var response struct {
		Data map[string]json.RawMessage `json:"data"`
		// An error's type and path tell a check run that is not found from a
		// failure of the request. A path leads to what failed and holds an
		// index wherever it passes into a list, so its elements are names or
		// numbers.
		Errors []struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Path    []any  `json:"path"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return stepsChunkResult{err: fmt.Errorf("decoding steps response: %w", err)}
	}
	// An error naming one of this request's check runs as not found means
	// that check run is gone (its run was re-run since the checks were
	// read): it gets no entry, and the rest of the response is still good.
	// Any other error fails the whole request.
	gone := make(map[string]bool)
	var messages []error
	for _, e := range response.Errors {
		// An error belongs to one check run only when its path is that
		// check run's alias alone.
		alias, isAlias := "", len(e.Path) == 1
		if isAlias {
			alias, isAlias = e.Path[0].(string)
		}
		if e.Type == "NOT_FOUND" && isAlias && aliasIn(len(ids), alias) {
			gone[alias] = true
			continue
		}
		kind := e.Type
		if kind != "" {
			kind = " (" + kind + ")"
		}
		messages = append(messages, fmt.Errorf("%s%s", e.Message, kind))
	}
	if len(messages) > 0 {
		return stepsChunkResult{err: fmt.Errorf("steps query: %w", errors.Join(messages...))}
	}

	// A response with no rate limit (a host with rate limiting disabled)
	// must not read as 0 remaining: that would look like an exhausted quota.
	result := stepsChunkResult{
		found:              make(map[string]CheckRunSteps, len(ids)),
		rateLimitRemaining: UnknownRateLimit,
	}
	if limit, ok := response.Data["rateLimit"]; ok {
		var rateLimit struct {
			Limit     int `json:"limit"`
			Remaining int `json:"remaining"`
		}
		if err := json.Unmarshal(limit, &rateLimit); err != nil {
			return stepsChunkResult{err: fmt.Errorf("decoding steps rate limit: %w", err)}
		}
		result.rateLimitRemaining = normalizeRateLimit(rateLimit.Limit, rateLimit.Remaining)
	}

	for i, id := range ids {
		alias := fmt.Sprintf("c%d", i)
		if gone[alias] {
			continue
		}
		raw, ok := response.Data[alias]
		if !ok {
			return stepsChunkResult{err: fmt.Errorf("steps response has no result for check run %d", i)}
		}
		// A check run with no steps comes back as JSON null steps.
		var node struct {
			Steps struct {
				TotalCount int `json:"totalCount"`
				Nodes      []struct {
					Name        string     `json:"name"`
					Status      string     `json:"status"`
					Conclusion  string     `json:"conclusion"`
					StartedAt   *time.Time `json:"startedAt"`
					CompletedAt *time.Time `json:"completedAt"`
				} `json:"nodes"`
			} `json:"steps"`
		}
		if err := json.Unmarshal(raw, &node); err != nil {
			return stepsChunkResult{err: fmt.Errorf("decoding steps of check run %d: %w", i, err)}
		}
		steps := make([]StepInfo, len(node.Steps.Nodes))
		for j, n := range node.Steps.Nodes {
			steps[j] = StepInfo{
				Name:        n.Name,
				Status:      strings.ToLower(n.Status),
				Conclusion:  strings.ToLower(n.Conclusion),
				StartedAt:   n.StartedAt,
				CompletedAt: n.CompletedAt,
			}
		}
		omitted := node.Steps.TotalCount - len(steps)
		if omitted < 0 {
			omitted = 0
		}
		result.found[id] = CheckRunSteps{Steps: steps, Omitted: omitted}
	}
	return result
}

// aliasIn reports whether name is one of the first n aliases (c0, c1, ...).
func aliasIn(n int, name string) bool {
	if len(name) < 2 || name[0] != 'c' {
		return false
	}
	i, err := strconv.Atoi(name[1:])
	return err == nil && i >= 0 && i < n
}

// maxStepsResponseBytes bounds how much of a steps response is read.
const maxStepsResponseBytes = 4 << 20

// maxExcerptBytes bounds a response excerpt, in bytes.
const maxExcerptBytes = 200

// responseExcerpt returns a short, single-line piece of a response body for
// an error message, cut at a character boundary.
func responseExcerpt(body []byte) string {
	s := strings.Join(strings.Fields(string(body)), " ")
	if len(s) <= maxExcerptBytes {
		return s
	}
	cut := maxExcerptBytes
	for !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// uniqueNonEmpty returns the non-empty strings of list, in order, each once.
func uniqueNonEmpty(list []string) []string {
	seen := make(map[string]bool, len(list))
	var out []string
	for _, s := range list {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// chunkStrings splits list into runs of at most size items. An empty list
// is no chunks, not one empty one.
func chunkStrings(list []string, size int) [][]string {
	if len(list) == 0 {
		return nil
	}
	var chunks [][]string
	for len(list) > size {
		chunks = append(chunks, list[:size])
		list = list[size:]
	}
	return append(chunks, list)
}
