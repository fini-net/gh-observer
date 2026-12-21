package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/go-github/v93/github"
	"github.com/shurcooL/githubv4"
)

func TestConvertWorkflowJobCarriesSteps(t *testing.T) {
	started := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	job := &github.WorkflowJob{
		Name:         new("build"),
		WorkflowName: new("CI"),
		Status:       new("IN_PROGRESS"),
		Steps: []*github.TaskStep{
			{
				Name:        new("Set up job"),
				Status:      new("completed"),
				Conclusion:  new("success"),
				StartedAt:   new(github.Timestamp{Time: started}),
				CompletedAt: new(github.Timestamp{Time: started.Add(2 * time.Second)}),
			},
			nil, // a null entry in the list is skipped
			{Name: new("Run tests"), Status: new("in_progress"), StartedAt: new(github.Timestamp{Time: started.Add(2 * time.Second)})},
			{Name: new("Upload coverage"), Status: new("pending")},
		},
	}

	info := convertWorkflowJob(job)

	want := []StepInfo{
		{Name: "Set up job", Status: "completed", Conclusion: "success", StartedAt: new(started), CompletedAt: new(started.Add(2 * time.Second))},
		{Name: "Run tests", Status: "in_progress", StartedAt: new(started.Add(2 * time.Second))},
		{Name: "Upload coverage", Status: "pending"},
	}
	if len(info.Steps) != len(want) {
		t.Fatalf("steps = %+v, want %d steps", info.Steps, len(want))
	}
	for i := range want {
		got, w := info.Steps[i], want[i]
		if got.Name != w.Name || got.Status != w.Status || got.Conclusion != w.Conclusion {
			t.Errorf("steps[%d] = %+v, want %+v", i, got, w)
		}
		if (got.StartedAt == nil) != (w.StartedAt == nil) || (got.StartedAt != nil && !got.StartedAt.Equal(*w.StartedAt)) {
			t.Errorf("steps[%d].StartedAt = %v, want %v", i, got.StartedAt, w.StartedAt)
		}
		if (got.CompletedAt == nil) != (w.CompletedAt == nil) || (got.CompletedAt != nil && !got.CompletedAt.Equal(*w.CompletedAt)) {
			t.Errorf("steps[%d].CompletedAt = %v, want %v", i, got.CompletedAt, w.CompletedAt)
		}
	}

	// REST reports every step, so none are left out, and the steps travel
	// onto the check the TUI renders.
	checks := WorkflowJobInfoToCheckRuns([]WorkflowJobInfo{info})
	if len(checks) != 1 || len(checks[0].Steps) != len(want) || checks[0].StepsOmitted != 0 {
		t.Fatalf("WorkflowJobInfoToCheckRuns() = %+v, want the job's %d steps and none omitted", checks, len(want))
	}
	if checks[0].Steps[1].Name != "Run tests" || checks[0].Steps[2].Status != "pending" {
		t.Errorf("steps on the check run = %+v", checks[0].Steps)
	}
}

func TestRepoContextNodesCarryCheckRunNodeID(t *testing.T) {
	startedAt := githubv4.DateTime{}
	startedAt.Time = time.Now()
	node := makeRepoCheckRunNode("build", "IN_PROGRESS", "", "CI", "github-actions", startedAt, githubv4.DateTime{}, "https://example.test", 1, 2)
	node.CheckRunContext.ID = "CR_kwDOExample"

	runs := repoContextNodesToCheckRuns([]repoContextNode{node})
	if len(runs) != 1 || runs[0].CheckRunNodeID != "CR_kwDOExample" {
		t.Fatalf("CheckRunNodeID = %q, want the node's id (runs: %+v)", runs[0].CheckRunNodeID, runs)
	}

	// A commit status is not a check run and has no node to look up.
	status := repoContextNode{Typename: "StatusContext"}
	status.StatusContext.Context = "ci/travis"
	if runs := repoContextNodesToCheckRuns([]repoContextNode{status}); len(runs) != 1 || runs[0].CheckRunNodeID != "" {
		t.Errorf("a StatusContext's CheckRunNodeID = %q, want empty", runs[0].CheckRunNodeID)
	}
}

func TestGraphQLEndpointForHost(t *testing.T) {
	for _, host := range []string{"github.com", ""} {
		if got := graphQLEndpointForHost(host); got != defaultGraphQLURL {
			t.Errorf("endpoint for host %q = %q, want %q", host, got, defaultGraphQLURL)
		}
	}

	t.Setenv(GraphQLURLEnvOverride, "https://ghe.example.com/api/graphql/")
	if got, want := graphQLEndpointForHost("ghe.example.com"), "https://ghe.example.com/api/graphql"; got != want {
		t.Errorf("enterprise endpoint = %q, want the override %q", got, want)
	}
}

// cannedStep and cannedSteps are a steps connection as the GraphQL lookup
// receives it.
type cannedStep struct {
	Name        string     `json:"name"`
	Status      string     `json:"status"`
	Conclusion  string     `json:"conclusion"`
	StartedAt   *time.Time `json:"startedAt"`
	CompletedAt *time.Time `json:"completedAt"`
}

type cannedSteps struct {
	TotalCount int          `json:"totalCount"`
	Nodes      []cannedStep `json:"nodes"`
}

// stepsServer is a fake GraphQL endpoint serving steps lookups. A node ID
// in canned comes back with those steps and any other as null. Responses
// carry the rate limits in rateLimits in order, the last one repeating.
type stepsServer struct {
	mu          sync.Mutex
	requests    int
	inFlight    int
	maxInFlight int
	rateLimits  []int
	canned      map[string]string // node ID -> JSON of a steps connection
	respondWith func(w http.ResponseWriter, r *http.Request)
	queries     []string
	variables   []map[string]string
}

func (s *stepsServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if got := r.Header.Get("Content-Type"); got != "application/json" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return
	}

	s.mu.Lock()
	s.requests++
	s.inFlight++
	s.maxInFlight = max(s.maxInFlight, s.inFlight)
	n := s.requests
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inFlight--
		s.mu.Unlock()
	}()

	if s.respondWith != nil {
		s.respondWith(w, r)
		return
	}

	var req struct {
		Query     string            `json:"query"`
		Variables map[string]string `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.queries = append(s.queries, req.Query)
	s.variables = append(s.variables, req.Variables)
	remaining := UnknownRateLimit
	if len(s.rateLimits) > 0 {
		remaining = s.rateLimits[min(n-1, len(s.rateLimits)-1)]
	}
	s.mu.Unlock()

	data := map[string]any{
		"rateLimit": map[string]int{"limit": 5000, "remaining": remaining},
	}
	for i := 0; ; i++ {
		id, ok := req.Variables[fmt.Sprintf("id%d", i)]
		if !ok {
			break
		}
		if steps, ok := s.canned[id]; ok {
			data[fmt.Sprintf("c%d", i)] = map[string]json.RawMessage{"steps": json.RawMessage(steps)}
		} else {
			data[fmt.Sprintf("c%d", i)] = nil
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// start serves s for the test and returns its URL and a client for it.
func (s *stepsServer) start(t *testing.T) (string, *http.Client) {
	t.Helper()
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	return server.URL, server.Client()
}

func (s *stepsServer) snapshot() (requests, maxInFlight int, variables []map[string]string, lastQuery string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	vars := append([]map[string]string(nil), s.variables...)
	if n := len(s.queries); n > 0 {
		lastQuery = s.queries[n-1]
	}
	return s.requests, s.maxInFlight, vars, lastQuery
}

func TestFetchCheckRunSteps(t *testing.T) {
	ctx := context.Background()
	started := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	encode := func(s cannedSteps) string {
		raw, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	running := cannedSteps{TotalCount: 3, Nodes: []cannedStep{
		{Name: "Set up job", Status: "COMPLETED", Conclusion: "SUCCESS", StartedAt: new(started), CompletedAt: new(started.Add(2 * time.Second))},
		{Name: "Run tests", Status: "IN_PROGRESS", StartedAt: new(started.Add(2 * time.Second))},
		{Name: "Upload coverage", Status: "PENDING"},
	}}
	// The same three steps, but a job of 150: the rest were not fetched.
	long := cannedSteps{TotalCount: 150, Nodes: running.Nodes}

	fake := &stepsServer{
		canned:     map[string]string{"CR_running": encode(running), "CR_long": encode(long)},
		rateLimits: []int{4900},
	}
	url, client := fake.start(t)

	t.Run("steps are decoded, lowercased, and keyed by node ID", func(t *testing.T) {
		got, rate, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_running"})
		if err != nil {
			t.Fatalf("fetchCheckRunSteps error: %v", err)
		}
		if rate != 4900 {
			t.Errorf("rate limit = %d, want 4900", rate)
		}
		found := got["CR_running"]
		if found.Omitted != 0 {
			t.Errorf("Omitted = %d, want 0", found.Omitted)
		}
		want := []StepInfo{
			{Name: "Set up job", Status: "completed", Conclusion: "success", StartedAt: new(started), CompletedAt: new(started.Add(2 * time.Second))},
			{Name: "Run tests", Status: "in_progress", StartedAt: new(started.Add(2 * time.Second))},
			{Name: "Upload coverage", Status: "pending"},
		}
		if len(found.Steps) != len(want) {
			t.Fatalf("steps = %+v, want %d", found.Steps, len(want))
		}
		for i := range want {
			have, w := found.Steps[i], want[i]
			if have.Name != w.Name || have.Status != w.Status || have.Conclusion != w.Conclusion {
				t.Errorf("steps[%d] = %+v, want %+v", i, have, w)
			}
			if (have.StartedAt == nil) != (w.StartedAt == nil) || (have.StartedAt != nil && !have.StartedAt.Equal(*w.StartedAt)) {
				t.Errorf("steps[%d].StartedAt = %v, want %v", i, have.StartedAt, w.StartedAt)
			}
			if (have.CompletedAt == nil) != (w.CompletedAt == nil) || (have.CompletedAt != nil && !have.CompletedAt.Equal(*w.CompletedAt)) {
				t.Errorf("steps[%d].CompletedAt = %v, want %v", i, have.CompletedAt, w.CompletedAt)
			}
		}
	})

	t.Run("steps of the job beyond the page are counted as omitted", func(t *testing.T) {
		got, _, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_long"})
		if err != nil {
			t.Fatalf("fetchCheckRunSteps error: %v", err)
		}
		if got["CR_long"].Omitted != 147 {
			t.Errorf("Omitted = %d, want 147 (150 on the job, 3 fetched)", got["CR_long"].Omitted)
		}
	})

	t.Run("a check run with no result is empty, not an error", func(t *testing.T) {
		got, _, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_gone"})
		if err != nil {
			t.Fatalf("fetchCheckRunSteps error: %v", err)
		}
		if found, ok := got["CR_gone"]; !ok || len(found.Steps) != 0 || found.Omitted != 0 {
			t.Errorf("result for a vanished check run = %+v (present: %v), want an empty entry", found, ok)
		}
	})

	t.Run("nothing to look up makes no request", func(t *testing.T) {
		fresh := &stepsServer{}
		url, client := fresh.start(t)
		got, rate, err := fetchCheckRunSteps(ctx, client, url, []string{"", "", ""})
		if err != nil || len(got) != 0 || rate != UnknownRateLimit {
			t.Errorf("got %v, %d, %v; want no results, the unknown rate limit, and no error", got, rate, err)
		}
		if requests, _, _, _ := fresh.snapshot(); requests != 0 {
			t.Errorf("made %d requests for an empty lookup", requests)
		}
	})

	t.Run("each check run is asked about once, fifty to a request", func(t *testing.T) {
		counter := &stepsServer{}
		counterURL, counterClient := counter.start(t)
		var ids []string
		for i := 0; i < 120; i++ {
			ids = append(ids, fmt.Sprintf("CR_%03d", i))
		}
		ids = append(ids, ids[0], ids[7]) // repeats, asked about once
		got, _, err := fetchCheckRunSteps(ctx, counterClient, counterURL, ids)
		if err != nil {
			t.Fatalf("fetchCheckRunSteps error: %v", err)
		}
		if len(got) != 120 {
			t.Errorf("results = %d, want 120", len(got))
		}
		requests, maxInFlight, variables, _ := counter.snapshot()
		if requests != 3 {
			t.Errorf("requests = %d, want 3 (50 + 50 + 20)", requests)
		}
		if maxInFlight > maxStepsQueriesInFlight {
			t.Errorf("up to %d requests in flight, want at most %d", maxInFlight, maxStepsQueriesInFlight)
		}
		seen := make(map[string]int)
		for _, vars := range variables {
			for _, id := range vars {
				seen[id]++
			}
		}
		if len(seen) != 120 {
			t.Fatalf("asked about %d distinct check runs, want 120", len(seen))
		}
		for id, n := range seen {
			if n != 1 {
				t.Fatalf("check run %s asked about %d times, want once", id, n)
			}
		}
	})

	t.Run("each check run gets its own alias and variable", func(t *testing.T) {
		_, _, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_a", "CR_b"})
		if err != nil {
			t.Fatalf("fetchCheckRunSteps error: %v", err)
		}
		_, _, variables, query := fake.snapshot()
		alias := regexp.MustCompile(`c(\d+): node\(id: \$id(\d+)\) \{ \.\.\. on CheckRun \{ steps\(last: (\d+)\) \{ totalCount nodes \{ name status conclusion startedAt completedAt \} \} \} \}`)
		matches := alias.FindAllStringSubmatch(query, -1)
		if len(matches) != 2 || matches[0][1] != matches[0][2] || matches[1][1] != matches[1][2] {
			t.Fatalf("aliases in query %q", query)
		}
		if matches[0][3] != fmt.Sprint(maxStepsFetched) {
			t.Errorf("asks for %s steps, want the last %d", matches[0][3], maxStepsFetched)
		}
		vars := variables[len(variables)-1]
		if vars["id0"] != "CR_a" || vars["id1"] != "CR_b" || len(vars) != 2 {
			t.Errorf("variables = %v", vars)
		}
	})

	t.Run("the lowest rate limit of the requests is reported", func(t *testing.T) {
		other := &stepsServer{rateLimits: []int{4950, 4800, 4900}}
		url, client := other.start(t)
		var ids []string
		for i := 0; i < 120; i++ {
			ids = append(ids, fmt.Sprintf("CR_%03d", i))
		}
		if _, rate, err := fetchCheckRunSteps(ctx, client, url, ids); err != nil || rate != 4800 {
			t.Errorf("rate limit = %d, err = %v; want 4800 and no error", rate, err)
		}
	})

	t.Run("a failed request is an error that does not carry the whole body", func(t *testing.T) {
		failing := &stepsServer{respondWith: func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("<html><body><h1>502 Bad Gateway</h1>" + strings.Repeat("x", 500)))
		}}
		url, client := failing.start(t)
		_, _, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_a"})
		if err == nil || !strings.Contains(err.Error(), "502") {
			t.Fatalf("error = %v, want one naming the status", err)
		}
		if len(err.Error()) > 400 {
			t.Errorf("error is %d characters long; it should hold only an excerpt of the body", len(err.Error()))
		}
	})

	t.Run("a GraphQL error is an error", func(t *testing.T) {
		failing := &stepsServer{respondWith: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"errors":[{"message":"Something went wrong","type":"RATE_LIMITED"}],"data":null}`))
		}}
		url, client := failing.start(t)
		_, _, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_a"})
		if err == nil || !strings.Contains(err.Error(), "Something went wrong") || !strings.Contains(err.Error(), "RATE_LIMITED") {
			t.Errorf("error = %v, want the message and its type", err)
		}
	})

	t.Run("a response with no rate limit reports the unknown one, not zero", func(t *testing.T) {
		// A host with rate limiting disabled sends none; a 0 here would
		// look like an exhausted quota and put the view into backoff.
		bare := &stepsServer{respondWith: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"c0":null}}`))
		}}
		url, client := bare.start(t)
		if _, rate, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_a"}); err != nil || rate != UnknownRateLimit {
			t.Errorf("rate limit = %d, err = %v; want %d (unknown) and no error", rate, err, UnknownRateLimit)
		}
	})

	t.Run("the rate limit comes from the requests that succeeded", func(t *testing.T) {
		var calls atomic.Int32
		flaky := &stepsServer{respondWith: func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			// Every check run asked about is answered, with none found.
			var req struct {
				Variables map[string]string `json:"variables"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			data := map[string]any{"rateLimit": map[string]int{"limit": 5000, "remaining": 4800}}
			for i := 0; i < len(req.Variables); i++ {
				data[fmt.Sprintf("c%d", i)] = nil
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		}}
		url, client := flaky.start(t)
		var ids []string
		for i := 0; i < 120; i++ {
			ids = append(ids, fmt.Sprintf("CR_%03d", i))
		}
		_, rate, err := fetchCheckRunSteps(ctx, client, url, ids)
		if err == nil {
			t.Error("fetchCheckRunSteps() gave no error though a request failed")
		}
		if rate != 4800 {
			t.Errorf("rate limit = %d, want 4800 from the requests that succeeded", rate)
		}
	})

	t.Run("a check run that no longer exists costs only its own entry", func(t *testing.T) {
		// GitHub answers a node that is gone with null for its alias and
		// an error naming that alias; everything else in the response is good.
		replaced := &stepsServer{respondWith: func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Variables map[string]string `json:"variables"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"c0":        map[string]any{"steps": json.RawMessage(fake.canned["CR_running"])},
					"c1":        nil,
					"rateLimit": map[string]int{"limit": 5000, "remaining": 4700},
				},
				"errors": []map[string]any{{
					"type": "NOT_FOUND", "path": []string{"c1"}, "message": "Could not resolve to a node",
				}},
			})
		}}
		url, client := replaced.start(t)
		got, rate, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_a", "CR_b"})
		if err != nil {
			t.Fatalf("fetchCheckRunSteps error: %v; a missing check run should cost nothing but its own entry", err)
		}
		if rate != 4700 {
			t.Errorf("rate limit = %d, want 4700", rate)
		}
		if len(got["CR_a"].Steps) != 3 {
			t.Errorf("the check run that exists got %+v, want its 3 steps", got["CR_a"])
		}
		if found, ok := got["CR_b"]; ok {
			t.Errorf("the check run that is gone got an entry: %+v", found)
		}

		t.Run("but an error of another kind fails the request", func(t *testing.T) {
			// A path can lead through a list, where it holds an index.
			for _, bad := range []struct {
				kind string
				path []any
			}{
				{"FORBIDDEN", []any{"c1"}},
				{"NOT_FOUND", []any{"elsewhere"}},
				{"NOT_FOUND", []any{"c9"}},
				{"NOT_FOUND", []any{"c1", "steps", "nodes", 2}},
				{"FIELD_ERROR", []any{"c1", "steps", "nodes", 2}},
			} {
				failing := &stepsServer{respondWith: func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{
						"data":   map[string]any{"c0": nil, "c1": nil},
						"errors": []map[string]any{{"type": bad.kind, "path": bad.path, "message": "the real message"}},
					})
				}}
				url, client := failing.start(t)
				_, _, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_a", "CR_b"})
				if err == nil {
					t.Errorf("an error of type %s at %v gave no error, want the request to fail", bad.kind, bad.path)
					continue
				}
				// What is reported is the error the API sent, not a failure to
				// read the response that held it.
				if !strings.Contains(err.Error(), "the real message") || strings.Contains(err.Error(), "decoding steps response") {
					t.Errorf("an error of type %s at %v reported %v, want the API's message", bad.kind, bad.path, err)
				}
			}
		})
	})

	t.Run("an unreachable endpoint is an error", func(t *testing.T) {
		server := httptest.NewServer(&stepsServer{})
		url, client := server.URL, server.Client()
		server.Close()
		if _, _, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_a"}); err == nil {
			t.Error("fetchCheckRunSteps() gave no error for an endpoint that is down")
		}
	})

	t.Run("a response that is not JSON is an error", func(t *testing.T) {
		broken := &stepsServer{respondWith: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("<html>not graphql</html>"))
		}}
		url, client := broken.start(t)
		_, _, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_a"})
		if err == nil || !strings.Contains(err.Error(), "decoding steps response") {
			t.Errorf("error = %v, want one about decoding the response", err)
		}
	})

	t.Run("a response that leaves a check run out is an error", func(t *testing.T) {
		partial := &stepsServer{respondWith: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"rateLimit":{"limit":5000,"remaining":4999},"c0":null}}`))
		}}
		url, client := partial.start(t)
		_, _, err := fetchCheckRunSteps(ctx, client, url, []string{"CR_a", "CR_b"})
		if err == nil || !strings.Contains(err.Error(), "no result for check run 1") {
			t.Errorf("error = %v, want one naming the check run that got no result", err)
		}
	})
}

func TestChunkStrings(t *testing.T) {
	if got := chunkStrings(nil, 50); len(got) != 0 {
		t.Errorf("chunkStrings(nil) = %v, want no chunks", got)
	}
	if got := chunkStrings([]string{"a"}, 50); len(got) != 1 || len(got[0]) != 1 {
		t.Errorf("chunkStrings([a]) = %v, want one chunk holding it", got)
	}
}

func TestResponseExcerpt(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "short body is kept, on one line", body: "  <h1>502\nBad\tGateway</h1>  ", want: "<h1>502 Bad Gateway</h1>"},
		{name: "long body is cut", body: strings.Repeat("y", 300), want: strings.Repeat("y", 200) + "…"},
		{name: "exactly the limit is kept", body: strings.Repeat("y", 200), want: strings.Repeat("y", 200)},
		{name: "a cut inside a multi-byte character backs up to its start", body: strings.Repeat("日", 100), want: strings.Repeat("日", 66) + "…"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := responseExcerpt([]byte(tt.body)); got != tt.want {
				t.Errorf("responseExcerpt() = %q, want %q", got, tt.want)
			}
			if !utf8.ValidString(tt.want) {
				t.Errorf("the wanted excerpt %q is not valid UTF-8", tt.want)
			}
		})
	}
}
