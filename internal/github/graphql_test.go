package github

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/shurcooL/githubv4"
)

type checkRunContextFields struct {
	ID          string
	Name        string
	Summary     string
	Status      string
	Conclusion  string
	StartedAt   githubv4.DateTime
	CompletedAt githubv4.DateTime
	DetailsURL  string
	Annotations []struct {
		Message         string
		Path            string
		Title           string
		AnnotationLevel string
		StartLine       int
	}
	WorkflowName  string
	AppName       string
	WorkflowRunID int64
	WorkflowID    int64
}

func makeCheckRunNode(f checkRunContextFields) contextNode {
	var annotationNodes []struct {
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
	for _, a := range f.Annotations {
		annotationNodes = append(annotationNodes, struct {
			Message         string
			Path            string
			Title           string
			AnnotationLevel string
			Location        struct {
				Start struct {
					Line int
				} `graphql:"start"`
			} `graphql:"location"`
		}{
			Message:         a.Message,
			Path:            a.Path,
			Title:           a.Title,
			AnnotationLevel: a.AnnotationLevel,
			Location: struct {
				Start struct {
					Line int
				} `graphql:"start"`
			}{
				Start: struct{ Line int }{Line: a.StartLine},
			},
		})
	}

	return contextNode{
		Typename: "CheckRun",
		CheckRunContext: struct {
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
		}{
			ID:          f.ID,
			Name:        f.Name,
			Summary:     f.Summary,
			Status:      f.Status,
			Conclusion:  f.Conclusion,
			StartedAt:   f.StartedAt,
			CompletedAt: f.CompletedAt,
			DetailsURL:  f.DetailsURL,
			Annotations: struct {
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
			}{
				Nodes: annotationNodes,
			},
			CheckSuite: struct {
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
			}{
				WorkflowRun: struct {
					DatabaseID BigInt `graphql:"databaseId"`
					Workflow   struct {
						DatabaseID BigInt `graphql:"databaseId"`
						Name       string
					}
				}{
					DatabaseID: BigInt(f.WorkflowRunID),
					Workflow: struct {
						DatabaseID BigInt `graphql:"databaseId"`
						Name       string
					}{DatabaseID: BigInt(f.WorkflowID), Name: f.WorkflowName},
				},
				App: struct {
					Name string
					Slug string
				}{
					Name: f.AppName,
					Slug: f.AppName,
				},
			},
		},
	}
}

func TestContextNodesToCheckRuns(t *testing.T) {
	startedAt := githubv4.DateTime{}
	startedAt.Time = time.Date(2024, 1, 15, 10, 30, 0, 0, time.UTC)

	completedAt := githubv4.DateTime{}
	completedAt.Time = time.Date(2024, 1, 15, 10, 35, 0, 0, time.UTC)

	tests := []struct {
		name              string
		nodes             []contextNode
		wantLen           int
		wantName          []string
		wantWorkflowName  []string
		wantAppName       []string
		wantWorkflowRunID []int64
		wantWorkflowID    []int64
	}{
		{
			name:     "empty nodes returns nil",
			nodes:    []contextNode{},
			wantLen:  0,
			wantName: nil,
		},
		{
			name: "StatusContext success maps to completed/success",
			nodes: []contextNode{
				{
					Typename: "StatusContext",
					StatusContext: struct {
						Context     string
						Description string
						State       string
						TargetURL   string `graphql:"targetUrl"`
					}{
						Context:   "ci/travis",
						State:     "success",
						TargetURL: "https://travis-ci.org/owner/repo/builds/1",
					},
				},
			},
			wantLen:  1,
			wantName: []string{"ci/travis"},
		},
		{
			name: "CheckRun with workflow name and timestamps",
			nodes: []contextNode{
				makeCheckRunNode(checkRunContextFields{
					Name:         "lint",
					Status:       "COMPLETED",
					Conclusion:   "SUCCESS",
					StartedAt:    startedAt,
					CompletedAt:  completedAt,
					DetailsURL:   "https://github.com/owner/repo/actions/runs/100/job/200",
					WorkflowName: "CI",
				}),
			},
			wantLen:          1,
			wantName:         []string{"lint"},
			wantWorkflowName: []string{"CI"},
		},
		{
			name: "CheckRun without workflow name",
			nodes: []contextNode{
				makeCheckRunNode(checkRunContextFields{
					Name:       "legacy-check",
					Status:     "COMPLETED",
					Conclusion: "FAILURE",
				}),
			},
			wantLen:          1,
			wantName:         []string{"legacy-check"},
			wantWorkflowName: []string{""},
		},
		{
			name: "unknown typename is skipped",
			nodes: []contextNode{
				{Typename: "SomeOtherType"},
				makeCheckRunNode(checkRunContextFields{
					Name:       "valid-check",
					Status:     "IN_PROGRESS",
					Conclusion: "",
				}),
			},
			wantLen:  1,
			wantName: []string{"valid-check"},
		},
		{
			name: "mixed StatusContext and CheckRun nodes",
			nodes: []contextNode{
				{
					Typename: "StatusContext",
					StatusContext: struct {
						Context     string
						Description string
						State       string
						TargetURL   string `graphql:"targetUrl"`
					}{
						Context: "ci/travis",
						State:   "success",
					},
				},
				makeCheckRunNode(checkRunContextFields{
					Name:       "test",
					Status:     "QUEUED",
					Conclusion: "",
				}),
			},
			wantLen:  2,
			wantName: []string{"ci/travis", "test"},
		},
		{
			name: "CheckRun with annotations",
			nodes: []contextNode{
				makeCheckRunNode(checkRunContextFields{
					Name:         "lint",
					Status:       "COMPLETED",
					Conclusion:   "FAILURE",
					WorkflowName: "CI",
					Annotations: []struct {
						Message         string
						Path            string
						Title           string
						AnnotationLevel string
						StartLine       int
					}{
						{
							Message:         "unused variable",
							Path:            "main.go",
							Title:           "go vet",
							AnnotationLevel: "WARNING",
							StartLine:       42,
						},
					},
				}),
			},
			wantLen:          1,
			wantName:         []string{"lint"},
			wantWorkflowName: []string{"CI"},
		},
		{
			name: "GHAS check with AppName but no WorkflowName",
			nodes: []contextNode{
				makeCheckRunNode(checkRunContextFields{
					Name:       "analyze",
					Status:     "COMPLETED",
					Conclusion: "SUCCESS",
					AppName:    "GitHub Code Scanning",
				}),
			},
			wantLen:          1,
			wantName:         []string{"analyze"},
			wantWorkflowName: []string{""},
			wantAppName:      []string{"GitHub Code Scanning"},
		},
		{
			name: "CheckRun with workflow IDs",
			nodes: []contextNode{
				makeCheckRunNode(checkRunContextFields{
					Name:          "test",
					Status:        "COMPLETED",
					Conclusion:    "SUCCESS",
					WorkflowName:  "CI",
					WorkflowRunID: 123,
					WorkflowID:    456,
				}),
			},
			wantLen:           1,
			wantName:          []string{"test"},
			wantWorkflowName:  []string{"CI"},
			wantWorkflowRunID: []int64{123},
			wantWorkflowID:    []int64{456},
		},
		{
			name: "CheckRun with large workflow IDs exceeding int32",
			nodes: []contextNode{
				makeCheckRunNode(checkRunContextFields{
					Name:          "test",
					Status:        "COMPLETED",
					Conclusion:    "SUCCESS",
					WorkflowName:  "CI",
					WorkflowRunID: 25027630970,
					WorkflowID:    9876543210,
				}),
			},
			wantLen:           1,
			wantName:          []string{"test"},
			wantWorkflowName:  []string{"CI"},
			wantWorkflowRunID: []int64{25027630970},
			wantWorkflowID:    []int64{9876543210},
		},
		{
			name: "WorkflowName takes priority over AppName",
			nodes: []contextNode{
				makeCheckRunNode(checkRunContextFields{
					Name:         "build",
					Status:       "COMPLETED",
					Conclusion:   "SUCCESS",
					WorkflowName: "CI",
					AppName:      "GitHub Actions",
				}),
			},
			wantLen:          1,
			wantName:         []string{"build"},
			wantWorkflowName: []string{"CI"},
			wantAppName:      []string{"GitHub Actions"},
		},
		{
			name: "Third-party app with AppName but no WorkflowName",
			nodes: []contextNode{
				makeCheckRunNode(checkRunContextFields{
					Name:       "Checkov",
					Status:     "COMPLETED",
					Conclusion: "SUCCESS",
					AppName:    "Bridgecrew",
				}),
			},
			wantLen:          1,
			wantName:         []string{"Checkov"},
			wantWorkflowName: []string{""},
			wantAppName:      []string{"Bridgecrew"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := contextNodesToCheckRuns(tt.nodes)
			if len(got) != tt.wantLen {
				t.Errorf("contextNodesToCheckRuns() got %d results, want %d", len(got), tt.wantLen)
			}
			if tt.wantLen == 0 && got != nil {
				t.Errorf("contextNodesToCheckRuns() expected nil for empty result, got %v", got)
			}
			if tt.wantName != nil {
				for i, name := range tt.wantName {
					if i >= len(got) {
						break
					}
					if got[i].Name != name {
						t.Errorf("contextNodesToCheckRuns()[%d].Name = %q, want %q", i, got[i].Name, name)
					}
				}
			}
			if tt.wantWorkflowName != nil {
				for i, wn := range tt.wantWorkflowName {
					if i >= len(got) {
						break
					}
					if got[i].WorkflowName != wn {
						t.Errorf("contextNodesToCheckRuns()[%d].WorkflowName = %q, want %q", i, got[i].WorkflowName, wn)
					}
				}
			}
			if tt.wantAppName != nil {
				for i, an := range tt.wantAppName {
					if i >= len(got) {
						break
					}
					if got[i].AppName != an {
						t.Errorf("contextNodesToCheckRuns()[%d].AppName = %q, want %q", i, got[i].AppName, an)
					}
				}
			}
			if tt.wantWorkflowRunID != nil {
				for i, id := range tt.wantWorkflowRunID {
					if i >= len(got) {
						break
					}
					if got[i].WorkflowRunID != id {
						t.Errorf("contextNodesToCheckRuns()[%d].WorkflowRunID = %d, want %d", i, got[i].WorkflowRunID, id)
					}
				}
			}
			if tt.wantWorkflowID != nil {
				for i, id := range tt.wantWorkflowID {
					if i >= len(got) {
						break
					}
					if got[i].WorkflowID != id {
						t.Errorf("contextNodesToCheckRuns()[%d].WorkflowID = %d, want %d", i, got[i].WorkflowID, id)
					}
				}
			}
		})
	}
}

func TestContextNodesToCheckRuns_StatusMapping(t *testing.T) {
	nodes := []contextNode{
		{
			Typename: "StatusContext",
			StatusContext: struct {
				Context     string
				Description string
				State       string
				TargetURL   string `graphql:"targetUrl"`
			}{
				Context: "ci/success",
				State:   "success",
			},
		},
		{
			Typename: "StatusContext",
			StatusContext: struct {
				Context     string
				Description string
				State       string
				TargetURL   string `graphql:"targetUrl"`
			}{
				Context: "ci/failure",
				State:   "failure",
			},
		},
		{
			Typename: "StatusContext",
			StatusContext: struct {
				Context     string
				Description string
				State       string
				TargetURL   string `graphql:"targetUrl"`
			}{
				Context: "ci/error",
				State:   "error",
			},
		},
		{
			Typename: "StatusContext",
			StatusContext: struct {
				Context     string
				Description string
				State       string
				TargetURL   string `graphql:"targetUrl"`
			}{
				Context: "ci/pending",
				State:   "pending",
			},
		},
		{
			Typename: "StatusContext",
			StatusContext: struct {
				Context     string
				Description string
				State       string
				TargetURL   string `graphql:"targetUrl"`
			}{
				Context: "ci/unknown",
				State:   "unknown_state",
			},
		},
	}

	got := contextNodesToCheckRuns(nodes)

	if len(got) != 5 {
		t.Fatalf("expected 5 results, got %d", len(got))
	}

	checkMapping := []struct {
		idx        int
		name       string
		status     string
		conclusion string
	}{
		{0, "ci/success", "completed", "success"},
		{1, "ci/failure", "completed", "failure"},
		{2, "ci/error", "completed", "failure"},
		{3, "ci/pending", "queued", ""},
		{4, "ci/unknown", "queued", ""},
	}

	for _, m := range checkMapping {
		if got[m.idx].Name != m.name {
			t.Errorf("got[%d].Name = %q, want %q", m.idx, got[m.idx].Name, m.name)
		}
		if got[m.idx].Status != m.status {
			t.Errorf("got[%d].Status = %q, want %q", m.idx, got[m.idx].Status, m.status)
		}
		if got[m.idx].Conclusion != m.conclusion {
			t.Errorf("got[%d].Conclusion = %q, want %q", m.idx, got[m.idx].Conclusion, m.conclusion)
		}
	}
}

func TestContextNodesToCheckRuns_CheckRunFields(t *testing.T) {
	startedAt := githubv4.DateTime{}
	startedAt.Time = time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)

	completedAt := githubv4.DateTime{}
	completedAt.Time = time.Date(2024, 3, 1, 12, 5, 0, 0, time.UTC)

	nodes := []contextNode{
		makeCheckRunNode(checkRunContextFields{
			ID:            "CR_kwDOnode42",
			Name:          "build / compile",
			Summary:       "Build passed",
			Status:        "completed",
			Conclusion:    "success",
			StartedAt:     startedAt,
			CompletedAt:   completedAt,
			DetailsURL:    "https://github.com/owner/repo/actions/runs/42/job/99",
			WorkflowName:  "CI Pipeline",
			WorkflowRunID: 42,
			WorkflowID:    7,
		}),
	}

	got := contextNodesToCheckRuns(nodes)

	if len(got) != 1 {
		t.Fatalf("expected 1 result, got %d", len(got))
	}

	cr := got[0]
	if cr.Name != "build / compile" {
		t.Errorf("Name = %q, want %q", cr.Name, "build / compile")
	}
	if cr.WorkflowName != "CI Pipeline" {
		t.Errorf("WorkflowName = %q, want %q", cr.WorkflowName, "CI Pipeline")
	}
	if cr.Summary != "Build passed" {
		t.Errorf("Summary = %q, want %q", cr.Summary, "Build passed")
	}
	if cr.Status != "completed" {
		t.Errorf("Status = %q, want %q", cr.Status, "completed")
	}
	if cr.Conclusion != "success" {
		t.Errorf("Conclusion = %q, want %q", cr.Conclusion, "success")
	}
	if cr.StartedAt == nil || !cr.StartedAt.Equal(startedAt.Time) {
		t.Errorf("StartedAt = %v, want %v", cr.StartedAt, startedAt.Time)
	}
	if cr.CompletedAt == nil || !cr.CompletedAt.Equal(completedAt.Time) {
		t.Errorf("CompletedAt = %v, want %v", cr.CompletedAt, completedAt.Time)
	}
	if cr.DetailsURL != "https://github.com/owner/repo/actions/runs/42/job/99" {
		t.Errorf("DetailsURL = %q, want %q", cr.DetailsURL, "https://github.com/owner/repo/actions/runs/42/job/99")
	}
	if cr.WorkflowRunID != 42 {
		t.Errorf("WorkflowRunID = %d, want %d", cr.WorkflowRunID, 42)
	}
	if cr.WorkflowID != 7 {
		t.Errorf("WorkflowID = %d, want %d", cr.WorkflowID, 7)
	}
	// The node ID is what PR mode's steps lookup targets (issue #659).
	if cr.CheckRunNodeID != "CR_kwDOnode42" {
		t.Errorf("CheckRunNodeID = %q, want %q", cr.CheckRunNodeID, "CR_kwDOnode42")
	}
}

func TestContextNodesToCheckRuns_ZeroTimestamps(t *testing.T) {
	nodes := []contextNode{
		makeCheckRunNode(checkRunContextFields{
			Name:       "queued-check",
			Status:     "queued",
			Conclusion: "",
		}),
	}

	got := contextNodesToCheckRuns(nodes)

	if len(got) != 1 {
		t.Fatalf("expected 1 result, got %d", len(got))
	}

	if got[0].StartedAt != nil {
		t.Errorf("StartedAt should be nil for zero timestamp, got %v", got[0].StartedAt)
	}
	if got[0].CompletedAt != nil {
		t.Errorf("CompletedAt should be nil for zero timestamp, got %v", got[0].CompletedAt)
	}
}

type mockQuerier struct {
	responses []mockResponse
	callCount int
}

type mockResponse struct {
	query *pullRequestQuery
	err   error
}

func (m *mockQuerier) Query(_ context.Context, q interface{}, _ map[string]interface{}) error {
	if m.callCount >= len(m.responses) {
		return fmt.Errorf("unexpected query call #%d", m.callCount+1)
	}
	resp := m.responses[m.callCount]
	m.callCount++
	if resp.err != nil {
		return resp.err
	}
	target := q.(*pullRequestQuery)
	*target = *resp.query
	return nil
}

func makeContextNodeCheckRun(name, status, conclusion string) contextNode {
	return makeCheckRunNode(checkRunContextFields{
		Name:       name,
		Status:     status,
		Conclusion: conclusion,
	})
}

func makeTestQuery(checkRunNames []string, hasNextPage bool, endCursor string, rateLimitRemaining int) *pullRequestQuery {
	q := &pullRequestQuery{
		RateLimit: struct {
			Limit     int
			Remaining int
		}{Limit: 5000, Remaining: rateLimitRemaining},
	}

	var nodes []contextNode
	for _, name := range checkRunNames {
		nodes = append(nodes, makeContextNodeCheckRun(name, "COMPLETED", "SUCCESS"))
	}

	q.Repository.PullRequest.Commits.Nodes = []struct {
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
	}{{}}

	commit := &q.Repository.PullRequest.Commits.Nodes[0]
	commit.Commit.StatusCheckRollup.Contexts.Nodes = nodes
	commit.Commit.StatusCheckRollup.Contexts.PageInfo.HasNextPage = hasNextPage
	commit.Commit.StatusCheckRollup.Contexts.PageInfo.EndCursor = githubv4.String(endCursor)

	return q
}

func TestFetchCheckRunsGraphQL_SinglePage(t *testing.T) {
	mock := &mockQuerier{
		responses: []mockResponse{
			{query: makeTestQuery([]string{"lint", "test"}, false, "", 4999)},
		},
	}

	checkRuns, _, rateLimit, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(checkRuns) != 2 {
		t.Errorf("expected 2 check runs, got %d", len(checkRuns))
	}
	if rateLimit != 4999 {
		t.Errorf("expected rate limit 4999, got %d", rateLimit)
	}
	if mock.callCount != 1 {
		t.Errorf("expected 1 query call, got %d", mock.callCount)
	}
}

func TestFetchCheckRunsGraphQL_MultiPagePagination(t *testing.T) {
	mock := &mockQuerier{
		responses: []mockResponse{
			{query: makeTestQuery([]string{"build"}, true, "cursor-page-1", 4998)},
			{query: makeTestQuery([]string{"lint", "test"}, false, "", 4997)},
		},
	}

	checkRuns, _, rateLimit, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(checkRuns) != 3 {
		t.Errorf("expected 3 check runs across 2 pages, got %d", len(checkRuns))
	}
	if checkRuns[0].Name != "build" {
		t.Errorf("expected first check 'build', got %q", checkRuns[0].Name)
	}
	if checkRuns[1].Name != "lint" {
		t.Errorf("expected second check 'lint', got %q", checkRuns[1].Name)
	}
	if checkRuns[2].Name != "test" {
		t.Errorf("expected third check 'test', got %q", checkRuns[2].Name)
	}
	if rateLimit != 4997 {
		t.Errorf("expected rate limit 4997, got %d", rateLimit)
	}
	if mock.callCount != 2 {
		t.Errorf("expected 2 query calls for pagination, got %d", mock.callCount)
	}
}

func TestFetchCheckRunsGraphQL_EmptyCommits(t *testing.T) {
	q := &pullRequestQuery{
		RateLimit: struct {
			Limit     int
			Remaining int
		}{Limit: 5000, Remaining: 4999},
	}
	mock := &mockQuerier{
		responses: []mockResponse{{query: q}},
	}

	checkRuns, _, rateLimit, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(checkRuns) != 0 {
		t.Errorf("expected 0 check runs, got %d", len(checkRuns))
	}
	if rateLimit != 4999 {
		t.Errorf("expected rate limit 4999, got %d", rateLimit)
	}
}

func TestFetchCheckRunsGraphQL_QueryError(t *testing.T) {
	mock := &mockQuerier{
		responses: []mockResponse{
			{err: fmt.Errorf("network error")},
		},
	}

	checkRuns, _, rateLimit, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if checkRuns != nil {
		t.Errorf("expected nil check runs on error, got %v", checkRuns)
	}
	if rateLimit != 5000 {
		t.Errorf("expected default rate limit 5000 on error, got %d", rateLimit)
	}
}

func TestBigInt_UnmarshalJSON(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    int64
		wantErr bool
	}{
		{"small int", `42`, 42, false},
		{"zero", `0`, 0, false},
		{"negative", `-1`, -1, false},
		{"max int32", `2147483647`, 2147483647, false},
		{"exceeds int32", `25027630970`, 25027630970, false},
		{"large negative", `-9223372036854775808`, -9223372036854775808, false},
		{"overflow", `9223372036854775808`, 0, true},
		{"string value", `"hello"`, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b BigInt
			err := b.UnmarshalJSON([]byte(tt.input))
			if tt.wantErr {
				if err == nil {
					t.Error("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if int64(b) != tt.want {
				t.Errorf("got %d, want %d", int64(b), tt.want)
			}
		})
	}
}

// FuzzBigIntUnmarshalJSON checks the custom unmarshaler that lets the GraphQL
// layer decode GitHub IDs delivered as JSON numbers larger than int32 (issue:
// run/workflow IDs already exceed 2^34). Runs as a seed-corpus unit test
// under plain `go test ./...`; real fuzzing is opt-in via `just fuzz`.
// Invariant: on success the value must survive a Marshal/Unmarshal round
// trip unchanged — encoding/json accepts surrounding whitespace and various
// numeric spellings, so we assert on the decoded value rather than the input
// bytes.
func FuzzBigIntUnmarshalJSON(f *testing.F) {
	seeds := []string{
		`42`,
		`0`,
		`-1`,
		`2147483647`,
		`25027630970`,
		`-9223372036854775808`,
		`9223372036854775808`,
		`"hello"`,
		`1.5`,
		`1e3`,
		`null`,
		` 42 `,
		`[1]`,
		`{"a":1}`,
		`true`,
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var b BigInt
		if err := b.UnmarshalJSON(data); err != nil {
			return
		}
		marshaled, err := b.MarshalJSON()
		if err != nil {
			t.Fatalf("BigInt(%d).MarshalJSON() failed: %v", int64(b), err)
		}
		var b2 BigInt
		if err := b2.UnmarshalJSON(marshaled); err != nil {
			t.Fatalf("round-trip: UnmarshalJSON(%q) failed: %v", marshaled, err)
		}
		if b2 != b {
			t.Errorf("round-trip mismatch: %d became %d via %q", int64(b), int64(b2), marshaled)
		}
	})
}

// makeTestQueryWithCycleTimes builds a *pullRequestQuery like makeTestQuery
// but also populates the PR's CreatedAt and the head commit's PushedDate and
// CommittedDate so callers can exercise the cycle-start extraction path in
// FetchCheckRunsGraphQL (issues #349, #518).
func makeTestQueryWithCycleTimes(pushedDate, committedDate, prCreatedAt time.Time, rateLimitRemaining int) *pullRequestQuery {
	q := makeTestQuery([]string{"lint"}, false, "", rateLimitRemaining)
	commit := &q.Repository.PullRequest.Commits.Nodes[0]
	if !pushedDate.IsZero() {
		commit.Commit.PushedDate.Time = pushedDate
	}
	if !committedDate.IsZero() {
		commit.Commit.CommittedDate.Time = committedDate
	}
	if !prCreatedAt.IsZero() {
		q.Repository.PullRequest.CreatedAt.Time = prCreatedAt
	}
	return q
}

// TestFetchCheckRunsGraphQL_CycleStartFromPushedDate asserts the anchor
// returned by FetchCheckRunsGraphQL is sourced from pushedDate when both
// pushedDate and committedDate are present and PR creation is older
// (issues #349, #518).
func TestFetchCheckRunsGraphQL_CycleStartFromPushedDate(t *testing.T) {
	pushed := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
	committed := pushed.Add(-2 * time.Hour) // older than pushed
	created := pushed.Add(-24 * time.Hour)  // PR predates the push
	mock := &mockQuerier{
		responses: []mockResponse{
			{query: makeTestQueryWithCycleTimes(pushed, committed, created, 4999)},
		},
	}

	_, got, _, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Equal(pushed) {
		t.Errorf("CycleStartTime = %v, want %v (pushedDate should win over committedDate and creation)", got, pushed)
	}
}

// TestFetchCheckRunsGraphQL_CycleStartFallsBackToCommittedDate
// asserts that when pushedDate is absent (zero), committedDate is used
// (creation still older, so the fallback wins the max).
func TestFetchCheckRunsGraphQL_CycleStartFallsBackToCommittedDate(t *testing.T) {
	committed := time.Date(2024, 6, 1, 10, 0, 0, 0, time.UTC)
	created := committed.Add(-24 * time.Hour)
	mock := &mockQuerier{
		responses: []mockResponse{
			{query: makeTestQueryWithCycleTimes(time.Time{}, committed, created, 4999)},
		},
	}

	_, got, _, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Equal(committed) {
		t.Errorf("CycleStartTime = %v, want %v (committedDate fallback)", got, committed)
	}
}

// TestFetchCheckRunsGraphQL_CycleStartZeroWhenAbsent asserts that when
// neither pushedDate, committedDate, nor PR creation time is present, the
// zero time is returned so callers can render the fallback header.
func TestFetchCheckRunsGraphQL_CycleStartZeroWhenAbsent(t *testing.T) {
	mock := &mockQuerier{
		responses: []mockResponse{
			{query: makeTestQueryWithCycleTimes(time.Time{}, time.Time{}, time.Time{}, 4999)},
		},
	}

	_, got, _, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.IsZero() {
		t.Errorf("CycleStartTime = %v, want zero", got)
	}
}

// TestFetchCheckRunsGraphQL_CycleStartClampedByPRCreation asserts the PR
// creation time clamps a push that predates the PR: a PR opened from an
// already-pushed branch must not anchor queue latency or the "Started Xs
// ago" header to the stale push (issue #518).
func TestFetchCheckRunsGraphQL_CycleStartClampedByPRCreation(t *testing.T) {
	pushed := time.Date(2024, 6, 1, 9, 0, 0, 0, time.UTC) // 3 days before creation
	created := time.Date(2024, 6, 4, 9, 0, 0, 0, time.UTC)
	mock := &mockQuerier{
		responses: []mockResponse{
			{query: makeTestQueryWithCycleTimes(pushed, time.Time{}, created, 4999)},
		},
	}

	_, got, _, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Equal(created) {
		t.Errorf("CycleStartTime = %v, want %v (creation must clamp stale push)", got, created)
	}
}

// TestFetchCheckRunsGraphQL_CycleStartPushWinsAfterCreation asserts a push
// newer than the PR creation (the force-push-after-creation case) keeps the
// push time, so the common case is unchanged (issue #518).
func TestFetchCheckRunsGraphQL_CycleStartPushWinsAfterCreation(t *testing.T) {
	created := time.Date(2024, 6, 1, 9, 0, 0, 0, time.UTC)
	pushed := time.Date(2024, 6, 4, 9, 0, 0, 0, time.UTC) // push after creation
	mock := &mockQuerier{
		responses: []mockResponse{
			{query: makeTestQueryWithCycleTimes(pushed, time.Time{}, created, 4999)},
		},
	}

	_, got, _, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Equal(pushed) {
		t.Errorf("CycleStartTime = %v, want %v (push must win after creation)", got, pushed)
	}
}

// TestFetchCheckRunsGraphQL_CycleStartCommittedFallbackClamped asserts the
// committedDate fallback (engaged when pushedDate is absent) is clamped by
// the PR creation time, so a rebase dragging in an ancient committer date
// can't anchor the cycle before the PR existed (issue #518).
func TestFetchCheckRunsGraphQL_CycleStartCommittedFallbackClamped(t *testing.T) {
	committed := time.Date(2024, 6, 1, 9, 0, 0, 0, time.UTC) // stale committer date
	created := time.Date(2024, 6, 4, 9, 0, 0, 0, time.UTC)
	mock := &mockQuerier{
		responses: []mockResponse{
			{query: makeTestQueryWithCycleTimes(time.Time{}, committed, created, 4999)},
		},
	}

	_, got, _, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Equal(created) {
		t.Errorf("CycleStartTime = %v, want %v (creation must clamp committedDate fallback)", got, created)
	}
}

// TestFetchCheckRunsGraphQL_CycleStartCreationOnly asserts that when
// neither pushedDate nor committedDate is present, the PR creation time
// anchors the cycle — a strictly better fallback than zero (issue #518).
func TestFetchCheckRunsGraphQL_CycleStartCreationOnly(t *testing.T) {
	created := time.Date(2024, 6, 4, 9, 0, 0, 0, time.UTC)
	mock := &mockQuerier{
		responses: []mockResponse{
			{query: makeTestQueryWithCycleTimes(time.Time{}, time.Time{}, created, 4999)},
		},
	}

	_, got, _, err := fetchCheckRunsGraphQL(context.Background(), mock, "owner", "repo", 1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Equal(created) {
		t.Errorf("CycleStartTime = %v, want %v (creation-only fallback)", got, created)
	}
}
