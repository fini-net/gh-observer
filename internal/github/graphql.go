package github

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/fini-net/gh-observer/v4/internal/debug"
	"github.com/shurcooL/githubv4"
)

type BigInt int64

func (b *BigInt) UnmarshalJSON(data []byte) error {
	var v json.Number
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	n, err := v.Int64()
	if err != nil {
		return err
	}
	*b = BigInt(n)
	return nil
}

func (b BigInt) MarshalJSON() ([]byte, error) {
	return json.Marshal(int64(b))
}

// Annotation represents a check run annotation (error/warning)
type Annotation struct {
	Message         string
	Path            string
	StartLine       int
	Title           string
	AnnotationLevel string
}

// CheckRunInfo contains enriched check run data with workflow name.
//
// Kind discriminates the row type. The zero value ("") denotes a regular
// check run sourced from GraphQL/REST. "review" denotes a synthetic row
// representing a Copilot code review; in that case ReviewState carries the
// review state vocabulary (pending/approved/changes_requested/commented/
// dismissed/stale) which is intentionally distinct from Status/Conclusion
// so that timing and conclusion helpers remain untouched. Synthetic review
// rows must not participate in timing calculations: StartedAt is used only
// to drive the in_progress runtime display while a review is pending, and
// CompletedAt stays nil.
//
// Steps lists the job's workflow steps, when known (issue #651). The REST
// jobs endpoint returns them with every job; for PR checks they arrive
// separately from FetchCheckRunSteps, keyed by CheckRunNodeID — the
// GraphQL node ID of the check run, which both the single-PR and the repo
// queries fetch (issue #659). Steps only render while the `s` toggle is on.
type CheckRunInfo struct {
	Name           string
	WorkflowName   string
	AppName        string
	Summary        string
	Status         string
	Conclusion     string
	StartedAt      *time.Time
	CompletedAt    *time.Time
	DetailsURL     string
	Annotations    []Annotation
	WorkflowRunID  int64
	WorkflowID     int64
	Kind           string
	ReviewState    string
	CheckRunNodeID string
	Steps          []StepInfo
	// StepsOmitted counts earlier steps of the job that precede Steps
	// because the GraphQL lookup (FetchCheckRunSteps) asks for only
	// the last maxStepsFetched of them; REST reports every step, so it is
	// always zero on that path.
	StepsOmitted int
	// StepsFetched reports that the GraphQL steps lookup has answered for
	// this check run. It lets PR and repo mode tell a check that has been looked
	// up and has no steps (a third-party app's) from one not looked up
	// yet, so the former isn't asked for on every poll. Steps being empty
	// can't say that on its own: a queued Actions job has none until it
	// starts. Always false on the REST path, which needs no lookup.
	StepsFetched bool
}

// contextNode represents a union type in the StatusCheckRollup
type contextNode struct {
	Typename        string `graphql:"__typename"`
	CheckRunContext struct {
		// ID is the check run's GraphQL node ID, the handle
		// FetchCheckRunSteps looks its steps up by when PR mode's steps
		// toggle is on (issue #659). A scalar, so it costs nothing against
		// the query's score.
		ID          string `graphql:"id"`
		Name        string
		Summary     string
		Status      string
		Conclusion  string
		StartedAt   githubv4.DateTime
		CompletedAt githubv4.DateTime
		DetailsURL  string `graphql:"detailsUrl"`
		Annotations struct {
			Nodes []struct {
				Message         string
				Path            string
				Title           string
				AnnotationLevel string
				Location        struct {
					Start struct {
						Line int
					} `graphql:"start"`
				} `graphql:"location"`
			}
		} `graphql:"annotations(first: 5)"`
		CheckSuite struct {
			WorkflowRun struct {
				DatabaseID BigInt `graphql:"databaseId"`
				Workflow   struct {
					DatabaseID BigInt `graphql:"databaseId"`
					Name       string
				}
			}
			App struct {
				Name string
				Slug string
			}
		}
	} `graphql:"... on CheckRun"`
	StatusContext struct {
		Context     string
		Description string
		State       string
		TargetURL   string `graphql:"targetUrl"`
	} `graphql:"... on StatusContext"`
}

// GraphQL query structure matching gh pr checks
type pullRequestQuery struct {
	Repository struct {
		PullRequest struct {
			CreatedAt githubv4.DateTime `graphql:"createdAt"`
			Commits   struct {
				Nodes []struct {
					Commit struct {
						PushedDate        githubv4.DateTime `graphql:"pushedDate"`
						CommittedDate     githubv4.DateTime `graphql:"committedDate"`
						StatusCheckRollup struct {
							Contexts struct {
								Nodes    []contextNode
								PageInfo struct {
									HasNextPage bool
									EndCursor   githubv4.String
								}
							} `graphql:"contexts(first: 100, after: $contextsCursor)"`
						}
					}
				}
			} `graphql:"commits(last: 1)"`
		} `graphql:"pullRequest(number: $prNumber)"`
	} `graphql:"repository(owner: $owner, name: $repo)"`
	RateLimit struct {
		Limit     int
		Remaining int
	}
}

type graphqlQuerier interface {
	Query(ctx context.Context, q interface{}, variables map[string]interface{}) error
}

// contextNodesToCheckRuns converts GraphQL context nodes to CheckRunInfo slice
func contextNodesToCheckRuns(nodes []contextNode) []CheckRunInfo {
	var checkRuns []CheckRunInfo

	for _, node := range nodes {
		if node.Typename == "StatusContext" {
			statusContext := node.StatusContext
			state := strings.ToLower(statusContext.State)

			var status, conclusion string
			switch state {
			case "success":
				status = "completed"
				conclusion = "success"
			case "error", "failure":
				status = "completed"
				conclusion = "failure"
			case "pending":
				status = "queued"
				conclusion = ""
			default:
				status = "queued"
				conclusion = ""
			}

			checkRuns = append(checkRuns, CheckRunInfo{
				Name:       statusContext.Context,
				Summary:    statusContext.Description,
				Status:     status,
				Conclusion: conclusion,
				DetailsURL: statusContext.TargetURL,
			})
			continue
		}

		if node.Typename != "CheckRun" {
			continue
		}

		checkRun := node.CheckRunContext
		workflowName := checkRun.CheckSuite.WorkflowRun.Workflow.Name
		appName := checkRun.CheckSuite.App.Name
		workflowRunID := int64(checkRun.CheckSuite.WorkflowRun.DatabaseID)
		workflowID := int64(checkRun.CheckSuite.WorkflowRun.Workflow.DatabaseID)

		var startedAt, completedAt *time.Time
		if !checkRun.StartedAt.IsZero() {
			t := checkRun.StartedAt.Time
			startedAt = &t
		}
		if !checkRun.CompletedAt.IsZero() {
			t := checkRun.CompletedAt.Time
			completedAt = &t
		}

		var annotations []Annotation
		for _, ann := range checkRun.Annotations.Nodes {
			annotations = append(annotations, Annotation{
				Message:         ann.Message,
				Path:            ann.Path,
				StartLine:       ann.Location.Start.Line,
				Title:           ann.Title,
				AnnotationLevel: strings.ToLower(ann.AnnotationLevel),
			})
		}

		checkRuns = append(checkRuns, CheckRunInfo{
			Name:          checkRun.Name,
			WorkflowName:  workflowName,
			AppName:       appName,
			Summary:       checkRun.Summary,
			Status:        strings.ToLower(checkRun.Status),
			Conclusion:    strings.ToLower(checkRun.Conclusion),
			StartedAt:     startedAt,
			CompletedAt:   completedAt,
			DetailsURL:    checkRun.DetailsURL,
			Annotations:   annotations,
			WorkflowRunID: workflowRunID,
			WorkflowID:    workflowID,
			// For the steps lookup (issue #659).
			CheckRunNodeID: checkRun.ID,
		})
	}

	return checkRuns
}

// cycleStart combines the head commit's push time with the PR's creation
// time into the effective cycle-start anchor: the later of the two
// (issue #518). The push time alone can predate the current CI cycle — a
// PR opened from an already-pushed branch, or a committedDate fallback
// dragged stale by a rebase — making every "since push" display (queue
// latency, the "Started Xs ago" header, the Copilot wait budget) read
// misleadingly old. Creation time clamps that stale anchor; a force-push
// after PR creation keeps the push time, so the common case is unchanged.
// A zero pushTime with a non-zero creation time returns the creation time
// (a strictly better fallback than a stale committedDate); both zero
// returns zero so callers render the existing placeholder.
func cycleStart(pushTime, prCreatedAt time.Time) time.Time {
	if pushTime.IsZero() || prCreatedAt.After(pushTime) {
		return prCreatedAt
	}
	return pushTime
}

// FetchCheckRunsGraphQL fetches check runs with workflow names using GraphQL
// with cursor-based pagination to handle PRs with more than 100 status contexts.
// Also returns the PR's cycle start time — the later of the head commit's
// push time (pushedDate, falling back to committedDate when pushedDate is
// absent) and the PR's createdAt (issue #518) — so callers can render queue
// latency and "Started Xs ago" against when the current CI cycle actually
// began rather than a (possibly stale) commit time. The anchor is populated
// from the first page only; if the PR has no commits or the first page
// errors, the zero value is returned and callers must fall back.
// The host selects the GraphQL endpoint: "" or github.com uses the public
// endpoint; any other host uses the derived enterprise endpoint.
func FetchCheckRunsGraphQL(ctx context.Context, token, host, owner, repo string, prNumber int) ([]CheckRunInfo, time.Time, int, error) {
	httpClient := newAuthenticatedHTTPClient(ctx, token)
	client := newGraphQLClient(host, httpClient)
	return fetchCheckRunsGraphQL(ctx, client, owner, repo, prNumber)
}

func fetchCheckRunsGraphQL(ctx context.Context, client graphqlQuerier, owner, repo string, prNumber int) ([]CheckRunInfo, time.Time, int, error) {
	var allCheckRuns []CheckRunInfo
	var headPushedTime time.Time
	var prCreatedAt time.Time
	var cursor *githubv4.String
	rateLimitRemaining := UnknownRateLimit

	prNum, err := safeGraphQLInt(prNumber)
	if err != nil {
		return nil, headPushedTime, rateLimitRemaining, err
	}

	for {
		var query pullRequestQuery
		variables := map[string]any{
			"owner":    githubv4.String(owner),
			"repo":     githubv4.String(repo),
			"prNumber": prNum,
		}
		if cursor != nil {
			variables["contextsCursor"] = *cursor
		} else {
			variables["contextsCursor"] = (*githubv4.String)(nil)
		}

		err := client.Query(ctx, &query, variables)
		if err != nil {
			debug.Log("graphql query failed", "owner", owner, "repo", repo, "pr", prNumber, "err", err)
			return nil, headPushedTime, rateLimitRemaining, err
		}

		debug.Log("graphql query success", "owner", owner, "repo", repo, "pr", prNumber, "rate_limit_remaining", query.RateLimit.Remaining)

		// Normalize per-page: an enterprise host with rate limiting disabled
		// returns null here (zero-value struct), which must not look like a
		// "0 remaining" quota (see normalizeRateLimit).
		remaining := normalizeRateLimit(query.RateLimit.Limit, query.RateLimit.Remaining)
		if remaining < rateLimitRemaining {
			rateLimitRemaining = remaining
		}

		// Capture the PR creation time on the first page (same value every
		// page). It lives on the PullRequest level, so it's populated even
		// when the commit list is empty and still yields a usable anchor.
		if prCreatedAt.IsZero() && !query.Repository.PullRequest.CreatedAt.IsZero() {
			prCreatedAt = query.Repository.PullRequest.CreatedAt.Time
		}

		if len(query.Repository.PullRequest.Commits.Nodes) == 0 {
			break
		}

		commit := query.Repository.PullRequest.Commits.Nodes[0]
		// Capture push time from the first page; subsequent pages operate
		// on the same commit and would just overwrite with the same value.
		if headPushedTime.IsZero() {
			if !commit.Commit.PushedDate.IsZero() {
				headPushedTime = commit.Commit.PushedDate.Time
			} else if !commit.Commit.CommittedDate.IsZero() {
				headPushedTime = commit.Commit.CommittedDate.Time
			}
		}

		contexts := commit.Commit.StatusCheckRollup.Contexts
		allCheckRuns = append(allCheckRuns, contextNodesToCheckRuns(contexts.Nodes)...)

		if !contexts.PageInfo.HasNextPage {
			break
		}
		cursor = &contexts.PageInfo.EndCursor
	}

	// Combine the push time and PR creation time into the cycle start
	// anchor (issue #518): creation clamps a push that predates the PR (a
	// PR opened from an already-pushed branch, or a stale committedDate
	// fallback); a force-push after creation keeps the push time.
	anchor := cycleStart(headPushedTime, prCreatedAt)
	debug.Log("cycle start computed", "push", headPushedTime, "pr_created", prCreatedAt, "anchor", anchor)

	return allCheckRuns, anchor, rateLimitRemaining, nil
}
