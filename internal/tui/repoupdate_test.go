package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
	"github.com/mattn/go-runewidth"
)

func TestRepoChecksUpdateFadeOut(t *testing.T) {
	now := time.Now()
	fadeSuccess := 15 * time.Minute
	fadeFailure := 30 * time.Minute

	successCompletedAt := now.Add(-10 * time.Minute)
	failureCompletedAt := now.Add(-20 * time.Minute)
	fadedSuccessCompletedAt := now.Add(-20 * time.Minute)
	fadedFailureCompletedAt := now.Add(-45 * time.Minute)

	tests := []struct {
		name              string
		prData            map[int]ghclient.PRCheckData
		wantPRCount       int
		wantVisibleChecks int
	}{
		{
			name: "active check keeps PR visible",
			prData: map[int]ghclient.PRCheckData{
				1: {
					Number: 1,
					Title:  "Active PR",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "in_progress", Name: "build"},
					},
				},
			},
			wantPRCount:       1,
			wantVisibleChecks: 1,
		},
		{
			name: "queued check keeps PR visible",
			prData: map[int]ghclient.PRCheckData{
				1: {
					Number: 1,
					Title:  "Queued PR",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "queued", Name: "deploy"},
					},
				},
			},
			wantPRCount:       1,
			wantVisibleChecks: 1,
		},
		{
			name: "recent success stays visible",
			prData: map[int]ghclient.PRCheckData{
				1: {
					Number: 1,
					Title:  "Recent success",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "completed", Conclusion: "success", Name: "build", CompletedAt: &successCompletedAt},
					},
				},
			},
			wantPRCount:       1,
			wantVisibleChecks: 1,
		},
		{
			name: "faded success removed",
			prData: map[int]ghclient.PRCheckData{
				1: {
					Number: 1,
					Title:  "Old success",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "completed", Conclusion: "success", Name: "build", CompletedAt: &fadedSuccessCompletedAt},
					},
				},
			},
			wantPRCount:       0,
			wantVisibleChecks: 0,
		},
		{
			name: "recent failure stays visible",
			prData: map[int]ghclient.PRCheckData{
				1: {
					Number: 1,
					Title:  "Recent failure",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "completed", Conclusion: "failure", Name: "build", CompletedAt: &failureCompletedAt},
					},
				},
			},
			wantPRCount:       1,
			wantVisibleChecks: 1,
		},
		{
			name: "faded failure removed",
			prData: map[int]ghclient.PRCheckData{
				1: {
					Number: 1,
					Title:  "Old failure",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "completed", Conclusion: "failure", Name: "build", CompletedAt: &fadedFailureCompletedAt},
					},
				},
			},
			wantPRCount:       0,
			wantVisibleChecks: 0,
		},
		{
			name: "mixed checks - active keeps PR visible, faded dropped",
			prData: map[int]ghclient.PRCheckData{
				1: {
					Number: 1,
					Title:  "Mixed PR",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "completed", Conclusion: "success", Name: "old-build", CompletedAt: &fadedSuccessCompletedAt},
						{Status: "in_progress", Name: "test"},
					},
				},
			},
			wantPRCount:       1,
			wantVisibleChecks: 1,
		},
		{
			name: "all faded - PR dropped entirely",
			prData: map[int]ghclient.PRCheckData{
				1: {
					Number: 1,
					Title:  "All faded",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "completed", Conclusion: "success", Name: "a", CompletedAt: &fadedSuccessCompletedAt},
						{Status: "completed", Conclusion: "failure", Name: "b", CompletedAt: &fadedFailureCompletedAt},
					},
				},
			},
			wantPRCount:       0,
			wantVisibleChecks: 0,
		},
		{
			name: "multiple PRs - only active ones kept",
			prData: map[int]ghclient.PRCheckData{
				1: {
					Number: 1,
					Title:  "Active",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "in_progress", Name: "build"},
					},
				},
				2: {
					Number: 2,
					Title:  "Faded",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "completed", Conclusion: "success", Name: "build", CompletedAt: &fadedSuccessCompletedAt},
					},
				},
			},
			wantPRCount:       1,
			wantVisibleChecks: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := RepoModel{
				prs:         make(map[int]PRViewData),
				fadeSuccess: fadeSuccess,
				fadeFailure: fadeFailure,
			}

			msg := RepoChecksUpdateMsg{
				PRData:             tt.prData,
				RateLimitRemaining: 5000,
			}

			newModel, _ := m.Update(msg)
			rm := newModel.(*RepoModel)

			if len(rm.prs) != tt.wantPRCount {
				t.Errorf("visible PRs = %d, want %d", len(rm.prs), tt.wantPRCount)
			}

			visibleChecks := 0
			for _, pr := range rm.prs {
				visibleChecks += len(pr.CheckRuns)
			}
			if visibleChecks != tt.wantVisibleChecks {
				t.Errorf("visible checks = %d, want %d", visibleChecks, tt.wantVisibleChecks)
			}
		})
	}
}

func TestRepoRunsUpdateFadeOut(t *testing.T) {
	now := time.Now()
	fadeSuccess := 15 * time.Minute
	fadeFailure := 30 * time.Minute

	recentStart := now.Add(-5 * time.Minute)
	fadedStart := now.Add(-45 * time.Minute)

	tests := []struct {
		name        string
		prs         map[int]PRViewData
		runs        []ghclient.BranchRunData
		wantVisible int
		wantExtras  []string
	}{
		{
			name: "in_progress run stays visible",
			runs: []ghclient.BranchRunData{
				{RunID: 1, Status: "in_progress", Event: "push", HeadBranch: "main", HeadSHA: "commit-a"},
			},
			wantVisible: 1,
		},
		{
			name: "queued run stays visible",
			runs: []ghclient.BranchRunData{
				{RunID: 2, Status: "queued", Event: "push", HeadBranch: "main", HeadSHA: "commit-a"},
			},
			wantVisible: 1,
		},
		{
			name: "recently completed success stays visible",
			runs: []ghclient.BranchRunData{
				{RunID: 3, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: recentStart},
			},
			wantVisible: 1,
		},
		{
			name: "recently completed failure stays visible",
			runs: []ghclient.BranchRunData{
				{RunID: 4, Status: "completed", Conclusion: "failure", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: recentStart},
			},
			wantVisible: 1,
		},
		{
			name: "faded completed run removed",
			runs: []ghclient.BranchRunData{
				{RunID: 5, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: fadedStart},
			},
			wantVisible: 0,
		},
		{
			name: "active run stays while a run on another commit fades",
			runs: []ghclient.BranchRunData{
				{RunID: 6, Status: "in_progress", Event: "push", HeadBranch: "main", HeadSHA: "commit-a"},
				{RunID: 7, Status: "completed", Conclusion: "success", Event: "schedule", HeadBranch: "main", HeadSHA: "commit-b", RunStartedAt: fadedStart},
			},
			wantVisible: 1,
		},
		{
			// Before #621 the finished run would fade on its own here.
			name: "same commit: finished run stays while a later run is still going",
			runs: []ghclient.BranchRunData{
				{RunID: 8, Status: "in_progress", Event: "push", HeadBranch: "main", HeadSHA: "commit-a"},
				{RunID: 9, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: fadedStart, UpdatedAt: now.Add(-40 * time.Minute)},
			},
			wantVisible: 2,
		},
		{
			// The first run finished long ago; the commit's window only
			// starts when the last of its runs completes.
			name: "same commit fades from its last completion",
			runs: []ghclient.BranchRunData{
				{RunID: 10, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: now.Add(-50 * time.Minute), UpdatedAt: now.Add(-40 * time.Minute)},
				{RunID: 11, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: now.Add(-7 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)},
			},
			wantVisible: 2,
		},
		{
			name: "same commit gone once its last run is past the window",
			runs: []ghclient.BranchRunData{
				{RunID: 12, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: now.Add(-20 * time.Minute), UpdatedAt: now.Add(-16 * time.Minute)},
				{RunID: 13, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: now.Add(-19 * time.Minute), UpdatedAt: now.Add(-18 * time.Minute)},
			},
			wantVisible: 0,
		},
		{
			name: "a failure anywhere on the commit earns the failure window",
			runs: []ghclient.BranchRunData{
				{RunID: 14, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: now.Add(-21 * time.Minute), UpdatedAt: now.Add(-20 * time.Minute)},
				{RunID: 15, Status: "completed", Conclusion: "failure", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: now.Add(-21 * time.Minute), UpdatedAt: now.Add(-20 * time.Minute)},
			},
			wantVisible: 2,
		},
		{
			name: "commit fading does not touch the next commit's window",
			runs: []ghclient.BranchRunData{
				{RunID: 16, Status: "completed", Conclusion: "failure", Event: "push", HeadBranch: "main", HeadSHA: "commit-a", RunStartedAt: now.Add(-21 * time.Minute), UpdatedAt: now.Add(-20 * time.Minute)},
				{RunID: 17, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "main", HeadSHA: "commit-b", RunStartedAt: now.Add(-21 * time.Minute), UpdatedAt: now.Add(-20 * time.Minute)},
			},
			wantVisible: 1,
		},
		{
			// A run on a tracked PR's commit is not a commit group: its
			// leftover jobs hang under the PR and it still fades on its own.
			name: "run on a tracked PR's commit keeps per-run fade",
			prs: map[int]PRViewData{
				7: {Title: "Mine", HeadSHA: "pr-head", CheckRuns: []ghclient.CheckRunInfo{{Name: "build", WorkflowName: "CI"}}},
			},
			runs: []ghclient.BranchRunData{
				{RunID: 18, Status: "completed", Conclusion: "success", Event: "push", HeadBranch: "pr-branch", HeadSHA: "pr-head", RunStartedAt: fadedStart, Jobs: []ghclient.CheckRunInfo{{Name: "old-extra", WorkflowName: "Copilot"}}},
				{RunID: 19, Status: "in_progress", Event: "push", HeadBranch: "pr-branch", HeadSHA: "pr-head", RunStartedAt: recentStart, Jobs: []ghclient.CheckRunInfo{{Name: "new-extra", WorkflowName: "Copilot"}}},
			},
			wantVisible: 0,
			wantExtras:  []string{"Copilot / new-extra"},
		},
		{
			name:        "empty list",
			runs:        []ghclient.BranchRunData{},
			wantVisible: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := RepoModel{
				prs:         tt.prs,
				fadeSuccess: fadeSuccess,
				fadeFailure: fadeFailure,
			}

			msg := RepoRunsUpdateMsg{
				Runs:               tt.runs,
				RateLimitRemaining: 5000,
			}

			newModel, _ := m.Update(msg)
			rm := newModel.(*RepoModel)

			if len(rm.standaloneRuns) != tt.wantVisible {
				t.Errorf("visible branch runs = %d, want %d", len(rm.standaloneRuns), tt.wantVisible)
			}
			var extras []string
			for _, pr := range rm.prs {
				for _, extra := range pr.ExtraCheckRuns {
					extras = append(extras, formatBranchJobName(extra))
				}
			}
			if strings.Join(extras, ",") != strings.Join(tt.wantExtras, ",") {
				t.Errorf("extras attached under PRs = %v, want %v", extras, tt.wantExtras)
			}
		})
	}
}

func TestIsActiveBranchRun(t *testing.T) {
	tests := []struct {
		status string
		want   bool
	}{
		{"in_progress", true},
		{"queued", true},
		{"waiting", true},
		{"pending", true},
		{"completed", false},
		{"", false},
		{"unknown", false},
	}

	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			if got := isActiveBranchRun(tt.status); got != tt.want {
				t.Errorf("isActiveBranchRun(%q) = %v, want %v", tt.status, got, tt.want)
			}
		})
	}
}

func TestRepoModelSortedPRNumbers(t *testing.T) {
	m := RepoModel{
		prs: map[int]PRViewData{
			3: {Title: "c"},
			1: {Title: "a"},
			2: {Title: "b"},
		},
	}
	got := m.sortedPRNumbers()
	want := []int{1, 2, 3}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sortedPRNumbers[%d] = %d, want %d", i, got[i], want[i])
		}
	}
}

func TestRepoModelFadeWindow(t *testing.T) {
	tests := []struct {
		name        string
		fadeSuccess time.Duration
		fadeFailure time.Duration
		want        time.Duration
	}{
		{"failure larger", 15 * time.Minute, 30 * time.Minute, 30 * time.Minute},
		{"success larger", 30 * time.Minute, 15 * time.Minute, 30 * time.Minute},
		{"equal", 15 * time.Minute, 15 * time.Minute, 15 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := RepoModel{fadeSuccess: tt.fadeSuccess, fadeFailure: tt.fadeFailure}
			if got := m.fadeWindow(); got != tt.want {
				t.Errorf("fadeWindow() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPluralS(t *testing.T) {
	tests := []struct {
		n    int
		want string
	}{
		{0, "s"},
		{1, ""},
		{2, "s"},
		{10, "s"},
	}
	for _, tt := range tests {
		if got := pluralS(tt.n); got != tt.want {
			t.Errorf("pluralS(%d) = %q, want %q", tt.n, got, tt.want)
		}
	}
}

func TestRepoChecksUpdateErrorNonFatal(t *testing.T) {
	fadeSuccess := 15 * time.Minute
	fadeFailure := 30 * time.Minute

	// Seed the model with a known good PR so we can verify the error path
	// preserves it rather than clearing it.
	now := time.Now()
	goodCompletedAt := now.Add(-1 * time.Minute)
	seedPR := RepoModel{
		prs: map[int]PRViewData{
			42: {
				Title: "Pre-existing PR",
				CheckRuns: []ghclient.CheckRunInfo{
					{Status: "in_progress", Name: "build"},
					{Status: "completed", Conclusion: "success", Name: "lint", CompletedAt: &goodCompletedAt},
				},
				CycleStartTime: now.Add(-2 * time.Minute),
			},
		},
		fadeSuccess:        fadeSuccess,
		fadeFailure:        fadeFailure,
		fetchReceived:      true,
		rateLimitRemaining: 4000,
	}

	t.Run("error preserves last good state and sets fetchErrChecks", func(t *testing.T) {
		m := seedPR
		msg := RepoChecksUpdateMsg{
			Err: fmt.Errorf("non-200 OK status code: 504 Gateway Timeout body: \"<!DOCTYPE html>..."),
		}

		newModel, _ := m.Update(msg)
		rm := newModel.(*RepoModel)

		if rm.fetchErrChecks == nil {
			t.Error("fetchErrChecks should be set on error")
		}
		if rm.fetchErrChecksAt.IsZero() {
			t.Error("fetchErrChecksAt should be set on error")
		}
		// The runs-source error should be untouched.
		if rm.fetchErrRuns != nil {
			t.Error("fetchErrRuns should not be touched by a checks-source error")
		}
		if rm.fetchReceived != true {
			t.Error("fetchReceived should remain true after error (already received before)")
		}
		// Last good PRs preserved.
		if len(rm.prs) != 1 {
			t.Errorf("prs = %d, want 1 (last good state preserved)", len(rm.prs))
		}
		if _, ok := rm.prs[42]; !ok {
			t.Error("PR #42 should still be present after error")
		}
		// Rate limit should be unchanged from before (not reset to 5000-default-on-error).
		if rm.rateLimitRemaining != 4000 {
			t.Errorf("rateLimitRemaining = %d, want 4000 (unchanged on error)", rm.rateLimitRemaining)
		}
	})

	t.Run("success clears fetchErrChecks only and updates state", func(t *testing.T) {
		// Start from an errored state on BOTH sources. The checks success
		// must clear only fetchErrChecks, leaving fetchErrRuns intact.
		m := seedPR
		m.fetchErrChecks = fmt.Errorf("previous 504")
		m.fetchErrChecksAt = time.Now().Add(-1 * time.Minute)
		m.fetchErrRuns = fmt.Errorf("ongoing 502 from runs source")
		m.fetchErrRunsAt = time.Now().Add(-30 * time.Second)

		msg := RepoChecksUpdateMsg{
			PRData: map[int]ghclient.PRCheckData{
				7: {
					Number: 7,
					Title:  "New PR",
					CheckRuns: []ghclient.CheckRunInfo{
						{Status: "in_progress", Name: "test"},
					},
				},
			},
			RateLimitRemaining: 4900,
		}

		newModel, _ := m.Update(msg)
		rm := newModel.(*RepoModel)

		if rm.fetchErrChecks != nil {
			t.Error("fetchErrChecks should be cleared on checks success")
		}
		if !rm.fetchErrChecksAt.IsZero() {
			t.Error("fetchErrChecksAt should be cleared on checks success")
		}
		// The runs-side error must survive the checks success — this is
		// the core isolation property fix #2 adds.
		if rm.fetchErrRuns == nil {
			t.Error("fetchErrRuns should survive a checks-source success")
		}
		if rm.fetchErrRunsAt.IsZero() {
			t.Error("fetchErrRunsAt should survive a checks-source success")
		}
		if rm.fetchReceived != true {
			t.Error("fetchReceived should remain true")
		}
		// Fix #4: handleRepoChecksUpdate now applies the min-across-sources
		// guard, so a 4900 message against a seeded 4000 leaves 4000 in
		// place rather than overwriting with 4900.
		if rm.rateLimitRemaining != 4000 {
			t.Errorf("rateLimitRemaining = %d, want 4000 (min across sources)", rm.rateLimitRemaining)
		}
		// The PR map is replaced wholesale with the new message's PRs (fade-out
		// only filters within the new message — it does not carry over PRs
		// from the previous render). So only PR #7 should be present.
		if len(rm.prs) != 1 {
			t.Errorf("prs = %d, want 1 (new message replaces map)", len(rm.prs))
		}
		if _, ok := rm.prs[7]; !ok {
			t.Error("PR #7 should be present after success")
		}
	})

	t.Run("checks success does not clear runs error", func(t *testing.T) {
		// Minimal isolation check: seed only fetchErrRuns, send a successful
		// RepoChecksUpdateMsg, and assert fetchErrRuns is still set.
		m := seedPR
		m.fetchErrRuns = fmt.Errorf("ongoing 502")
		m.fetchErrRunsAt = time.Now().Add(-30 * time.Second)

		msg := RepoChecksUpdateMsg{
			PRData:             map[int]ghclient.PRCheckData{},
			RateLimitRemaining: 4900,
		}

		newModel, _ := m.Update(msg)
		rm := newModel.(*RepoModel)

		if rm.fetchErrRuns == nil {
			t.Error("fetchErrRuns should survive a checks-source success")
		}
		if rm.fetchErrChecks != nil {
			t.Error("fetchErrChecks should be nil on a checks success")
		}
	})
}

func TestRepoRunsUpdateErrorNonFatal(t *testing.T) {
	fadeSuccess := 15 * time.Minute
	fadeFailure := 30 * time.Minute

	seedRuns := []ghclient.BranchRunData{
		{RunID: 1, Status: "in_progress", Event: "push", HeadBranch: "main"},
	}
	m := RepoModel{
		standaloneRuns:     seedRuns,
		fadeSuccess:        fadeSuccess,
		fadeFailure:        fadeFailure,
		fetchReceived:      true,
		rateLimitRemaining: 4000,
	}

	t.Run("error preserves last good runs and sets fetchErrRuns", func(t *testing.T) {
		msg := RepoRunsUpdateMsg{
			Err: fmt.Errorf("non-200 OK status code: 502 Bad Gateway"),
		}

		newModel, _ := m.Update(msg)
		rm := newModel.(*RepoModel)

		if rm.fetchErrRuns == nil {
			t.Error("fetchErrRuns should be set on error")
		}
		if rm.fetchErrRunsAt.IsZero() {
			t.Error("fetchErrRunsAt should be set on error")
		}
		// The checks-source error should be untouched.
		if rm.fetchErrChecks != nil {
			t.Error("fetchErrChecks should not be touched by a runs-source error")
		}
		if len(rm.standaloneRuns) != 1 {
			t.Errorf("standaloneRuns = %d, want 1 (last good state preserved)", len(rm.standaloneRuns))
		}
	})

	t.Run("success clears fetchErrRuns only", func(t *testing.T) {
		// Seed both source errors; the runs success must clear only
		// fetchErrRuns, leaving fetchErrChecks intact.
		m2 := m
		m2.fetchErrRuns = fmt.Errorf("previous 502")
		m2.fetchErrRunsAt = time.Now().Add(-1 * time.Minute)
		m2.fetchErrChecks = fmt.Errorf("ongoing 504 from checks source")
		m2.fetchErrChecksAt = time.Now().Add(-30 * time.Second)

		msg := RepoRunsUpdateMsg{
			Runs: []ghclient.BranchRunData{
				{RunID: 2, Status: "in_progress", Event: "push", HeadBranch: "develop"},
			},
			RateLimitRemaining: 4900,
		}

		newModel, _ := m2.Update(msg)
		rm := newModel.(*RepoModel)

		if rm.fetchErrRuns != nil {
			t.Error("fetchErrRuns should be cleared on runs success")
		}
		// The checks-side error must survive the runs success.
		if rm.fetchErrChecks == nil {
			t.Error("fetchErrChecks should survive a runs-source success")
		}
		if rm.fetchErrChecksAt.IsZero() {
			t.Error("fetchErrChecksAt should survive a runs-source success")
		}
		if len(rm.standaloneRuns) != 1 {
			t.Errorf("standaloneRuns = %d, want 1 (new active run)", len(rm.standaloneRuns))
		}
		if rm.standaloneRuns[0].RunID != 2 {
			t.Errorf("standaloneRuns[0].RunID = %d, want 2", rm.standaloneRuns[0].RunID)
		}
	})

	t.Run("runs success does not clear checks error", func(t *testing.T) {
		// Minimal isolation check: seed only fetchErrChecks, send a
		// successful RepoRunsUpdateMsg, and assert fetchErrChecks is still set.
		m3 := m
		m3.fetchErrChecks = fmt.Errorf("ongoing 504")
		m3.fetchErrChecksAt = time.Now().Add(-30 * time.Second)

		msg := RepoRunsUpdateMsg{
			Runs: []ghclient.BranchRunData{
				{RunID: 3, Status: "in_progress", Event: "push", HeadBranch: "main"},
			},
			RateLimitRemaining: 4900,
		}

		newModel, _ := m3.Update(msg)
		rm := newModel.(*RepoModel)

		if rm.fetchErrChecks == nil {
			t.Error("fetchErrChecks should survive a runs-source success")
		}
		if rm.fetchErrRuns != nil {
			t.Error("fetchErrRuns should be nil on a runs success")
		}
	})
}

// TestRepoChecksUpdateRateLimitMinAcrossSources verifies fix #4: the checks
// source applies a min-across-sources guard (mirroring handleRepoRunsUpdate)
// so a GraphQL response with a higher remaining quota cannot raise the model
// value past what the REST runs source already observed.
func TestRepoChecksUpdateRateLimitMinAcrossSources(t *testing.T) {
	t.Run("min wins when checks quota is higher", func(t *testing.T) {
		m := RepoModel{
			prs:                make(map[int]PRViewData),
			fadeSuccess:        15 * time.Minute,
			fadeFailure:        30 * time.Minute,
			fetchReceived:      true,
			rateLimitRemaining: 4000,
		}
		msg := RepoChecksUpdateMsg{
			PRData:             map[int]ghclient.PRCheckData{},
			RateLimitRemaining: 4900,
		}
		newModel, _ := m.Update(msg)
		rm := newModel.(*RepoModel)
		if rm.rateLimitRemaining != 4000 {
			t.Errorf("rateLimitRemaining = %d, want 4000 (min across sources)", rm.rateLimitRemaining)
		}
	})

	t.Run("first observed wins on a fresh model", func(t *testing.T) {
		m := RepoModel{
			prs:           make(map[int]PRViewData),
			fadeSuccess:   15 * time.Minute,
			fadeFailure:   30 * time.Minute,
			fetchReceived: false,
		}
		msg := RepoChecksUpdateMsg{
			PRData:             map[int]ghclient.PRCheckData{},
			RateLimitRemaining: 4500,
		}
		newModel, _ := m.Update(msg)
		rm := newModel.(*RepoModel)
		if rm.rateLimitRemaining != 4500 {
			t.Errorf("rateLimitRemaining = %d, want 4500 (first observed)", rm.rateLimitRemaining)
		}
		if !rm.fetchReceived {
			t.Error("fetchReceived should be true after first successful checks update")
		}
	})
}

// TestRepoRunsUpdateRateLimitMinAcrossSources hardens the existing behavior
// on the runs side (the min-across-sources guard in handleRepoRunsUpdate) so
// it stays tested alongside the new checks-side equivalent above.
func TestRepoRunsUpdateRateLimitMinAcrossSources(t *testing.T) {
	t.Run("min wins when runs quota is higher", func(t *testing.T) {
		m := RepoModel{
			standaloneRuns:     []ghclient.BranchRunData{},
			fadeSuccess:        15 * time.Minute,
			fadeFailure:        30 * time.Minute,
			fetchReceived:      true,
			rateLimitRemaining: 4000,
		}
		msg := RepoRunsUpdateMsg{
			Runs:               []ghclient.BranchRunData{},
			RateLimitRemaining: 4900,
		}
		newModel, _ := m.Update(msg)
		rm := newModel.(*RepoModel)
		if rm.rateLimitRemaining != 4000 {
			t.Errorf("rateLimitRemaining = %d, want 4000 (min across sources)", rm.rateLimitRemaining)
		}
	})

	t.Run("first observed wins on a fresh model", func(t *testing.T) {
		m := RepoModel{
			standaloneRuns: []ghclient.BranchRunData{},
			fadeSuccess:    15 * time.Minute,
			fadeFailure:    30 * time.Minute,
			fetchReceived:  false,
		}
		msg := RepoRunsUpdateMsg{
			Runs:               []ghclient.BranchRunData{},
			RateLimitRemaining: 4500,
		}
		newModel, _ := m.Update(msg)
		rm := newModel.(*RepoModel)
		if rm.rateLimitRemaining != 4500 {
			t.Errorf("rateLimitRemaining = %d, want 4500 (first observed)", rm.rateLimitRemaining)
		}
		if !rm.fetchReceived {
			t.Error("fetchReceived should be true after first successful runs update")
		}
	})
}

func TestRepoModelFetchReceivedGatesRateLimit(t *testing.T) {
	// Verify the fetchReceived flag starts false on a fresh model.
	m := NewRepoModel(
		context.Background(), "tok", "github.com", "o", "r",
		30*time.Second, NewStyles(10, 9, 11, 8), true,
		15*time.Minute, 30*time.Minute,
	)
	if m.fetchReceived {
		t.Error("fetchReceived should be false on a fresh model")
	}

	// A successful RepoChecksUpdateMsg flips it true.
	msg := RepoChecksUpdateMsg{
		PRData:             map[int]ghclient.PRCheckData{},
		RateLimitRemaining: 4500,
	}
	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)
	if !rm.fetchReceived {
		t.Error("fetchReceived should be true after a successful checks update")
	}
}

func TestTruncateFetchError(t *testing.T) {
	tests := []struct {
		name  string
		input string
		max   int
		want  string
	}{
		{
			name:  "short passthrough",
			input: "connection refused",
			max:   80,
			want:  "connection refused",
		},
		{
			name:  "under-max passthrough",
			input: "0123456789012345678901234567890123456789012345678901234567890123", // 64 chars
			max:   80,
			want:  "0123456789012345678901234567890123456789012345678901234567890123",
		},
		{
			name:  "truncates long 504 body",
			input: `non-200 OK status code: 504 Gateway Timeout body: "<!DOCTYPE html><html><head><title>Server Error</title></head><body><h1>Server Error</h1><p>Sorry about that.</p></body></html>`,
			max:   80,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateFetchError(tt.input, tt.max)
			if tt.want != "" {
				if got != tt.want {
					t.Errorf("truncateFetchError() = %q, want %q", got, tt.want)
				}
				return
			}
			// For truncation cases, just verify it fits and ends with ellipsis.
			if runewidth.StringWidth(got) > tt.max {
				t.Errorf("truncateFetchError() width = %d, want <= %d", runewidth.StringWidth(got), tt.max)
			}
			if !strings.HasSuffix(got, "…") {
				t.Errorf("truncateFetchError() = %q, want suffix …", got)
			}
		})
	}
}

// makeDedupPRCheck builds a CheckRunInfo with the given workflow and job name,
// status in_progress so fade-out keeps it visible without a CompletedAt.
func makeDedupPRCheck(workflow, name string) ghclient.CheckRunInfo {
	return ghclient.CheckRunInfo{
		Name:         name,
		WorkflowName: workflow,
		Status:       "in_progress",
	}
}

// makeDedupBranchJob builds a CheckRunInfo suitable for a branch-run Jobs
// slice. Identical to makeDedupPRCheck; aliased for test readability.
var makeDedupBranchJob = makeDedupPRCheck

// TestRepoRunsDedupAgainstPRs verifies issue #331: a standalone branch run whose
// HeadSHA matches a tracked PR drops jobs that already appear in the PR's
// CheckRuns, keeps "extra" jobs the PR GraphQL query missed (e.g. Copilot),
// attaches those extras under the matching PR, and does NOT leave the run in
// the standalone section.
func TestRepoRunsDedupAgainstPRs(t *testing.T) {
	const sharedSHA = "abc123"
	m := RepoModel{
		prs: map[int]PRViewData{
			7: {
				Title: "Add feature",
				CheckRuns: []ghclient.CheckRunInfo{
					makeDedupPRCheck("CI", "build"),
					makeDedupPRCheck("CI", "lint"),
				},
				HeadSHA: sharedSHA,
			},
		},
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	msg := RepoRunsUpdateMsg{
		Runs: []ghclient.BranchRunData{
			{
				RunID:      100,
				HeadBranch: "feature-branch",
				HeadSHA:    sharedSHA,
				Status:     "in_progress",
				Event:      "push",
				Jobs: []ghclient.CheckRunInfo{
					makeDedupBranchJob("CI", "build"),             // duplicate -> dropped
					makeDedupBranchJob("CI", "lint"),              // duplicate -> dropped
					makeDedupBranchJob("Copilot", "coding-agent"), // extra -> attached to PR
				},
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	// The run shares a commit with PR #7 and should be removed from the
	// standalone section entirely (its extras attach under the PR).
	if len(rm.standaloneRuns) != 0 {
		t.Errorf("standaloneRuns = %d, want 0 (run's commit matches PR #7)", len(rm.standaloneRuns))
		for _, r := range rm.standaloneRuns {
			t.Logf("  leftover standalone: RunID=%d HeadSHA=%q jobs=%d", r.RunID, r.HeadSHA, len(r.Jobs))
		}
	}

	// PR #7 should now carry the Copilot extra in addition to its own checks.
	// Extras land in ExtraCheckRuns (separate from CheckRuns) so the next
	// PR-checks poll can replace CheckRuns without wiping the extras.
	pr := rm.prs[7]
	if len(pr.CheckRuns) != 2 {
		t.Fatalf("PR #7 CheckRuns = %d, want 2 (original GraphQL checks untouched)", len(pr.CheckRuns))
	}
	if len(pr.ExtraCheckRuns) != 1 {
		t.Fatalf("PR #7 ExtraCheckRuns = %d, want 1 (Copilot extra attached here)", len(pr.ExtraCheckRuns))
	}
	names := map[string]bool{}
	for _, cr := range pr.CheckRuns {
		names[cr.WorkflowName+"/"+cr.Name] = true
	}
	for _, cr := range pr.ExtraCheckRuns {
		names[cr.WorkflowName+"/"+cr.Name] = true
	}
	if !names["Copilot/coding-agent"] {
		t.Error("PR #7 missing attached Copilot/coding-agent extra", names)
	}
	if !names["CI/build"] {
		t.Error("PR #7 missing original CI/build check")
	}
	if !names["CI/lint"] {
		t.Error("PR #7 missing original CI/lint check")
	}
}

// TestRepoRunsDedupStandaloneNoMatchingPR verifies that a run whose HeadSHA
// matches no tracked PR stays in the standalone section with all its jobs.
func TestRepoRunsDedupStandaloneNoMatchingPR(t *testing.T) {
	m := RepoModel{
		prs: map[int]PRViewData{
			7: {
				Title: "Add feature",
				CheckRuns: []ghclient.CheckRunInfo{
					makeDedupPRCheck("CI", "build"),
				},
				HeadSHA: "pr-sha-aaa",
			},
		},
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	msg := RepoRunsUpdateMsg{
		Runs: []ghclient.BranchRunData{
			{
				RunID:      200,
				HeadBranch: "main",
				HeadSHA:    "standalone-sha-bbb", // different commit
				Status:     "in_progress",
				Event:      "schedule",
				Jobs: []ghclient.CheckRunInfo{
					makeDedupBranchJob("Nightly", "test"),
					makeDedupBranchJob("Nightly", "deploy"),
				},
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	if len(rm.standaloneRuns) != 1 {
		t.Fatalf("standaloneRuns = %d, want 1 (no matching PR)", len(rm.standaloneRuns))
	}
	run := rm.standaloneRuns[0]
	if run.RunID != 200 {
		t.Errorf("standaloneRuns[0].RunID = %d, want 200", run.RunID)
	}
	if len(run.Jobs) != 2 {
		t.Errorf("standaloneRuns[0].Jobs = %d, want 2 (no dedup against unmatched PR)", len(run.Jobs))
	}
	// PR #7 must be unchanged: no extras attached.
	if len(rm.prs[7].CheckRuns) != 1 {
		t.Errorf("PR #7 CheckRuns = %d, want 1 (unchanged)", len(rm.prs[7].CheckRuns))
	}
}

// TestRepoRunsDedupNoPRsSkipsDedup verifies that when m.prs is empty (PR data
// not yet arrived), dedupeAndAttachExtraJobs is a no-op and all runs stay
// standalone. This covers the ordering case where RepoRunsUpdateMsg arrives
// before RepoChecksUpdateMsg.
func TestRepoRunsDedupNoPRsSkipsDedup(t *testing.T) {
	m := RepoModel{
		prs:           make(map[int]PRViewData),
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	msg := RepoRunsUpdateMsg{
		Runs: []ghclient.BranchRunData{
			{
				RunID:      300,
				HeadBranch: "main",
				HeadSHA:    "sha-ccc",
				Status:     "in_progress",
				Event:      "push",
				Jobs: []ghclient.CheckRunInfo{
					makeDedupBranchJob("CI", "build"),
				},
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	if len(rm.standaloneRuns) != 1 {
		t.Fatalf("standaloneRuns = %d, want 1 (no PRs to dedup against)", len(rm.standaloneRuns))
	}
	if len(rm.standaloneRuns[0].Jobs) != 1 {
		t.Errorf("Jobs = %d, want 1 (unchanged)", len(rm.standaloneRuns[0].Jobs))
	}
}

// TestRepoRunsDedupMatchingPRRunAllJobsDuped verifies that a run whose commit
// matches a tracked PR is dropped from the standalone section entirely — even
// when all its jobs are duplicates (so no extras attach) and the run is
// completed. The run is dropped via the prByHeadSHA branch, NOT the standalone
// "zero leftover" branch; the dedicated test below covers that path.
func TestRepoRunsDedupMatchingPRRunAllJobsDuped(t *testing.T) {
	const sharedSHA = "sha-ddd"
	now := time.Now()
	recentStart := now.Add(-5 * time.Minute)

	m := RepoModel{
		prs: map[int]PRViewData{
			1: {
				Title: "PR",
				CheckRuns: []ghclient.CheckRunInfo{
					makeDedupPRCheck("CI", "build"),
				},
				HeadSHA: sharedSHA,
			},
		},
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	msg := RepoRunsUpdateMsg{
		Runs: []ghclient.BranchRunData{
			{
				RunID:        400,
				HeadBranch:   "feature",
				HeadSHA:      sharedSHA,
				Status:       "completed",
				Conclusion:   "success",
				Event:        "push",
				RunStartedAt: recentStart,
				Jobs: []ghclient.CheckRunInfo{
					makeDedupBranchJob("CI", "build"), // duplicate -> nothing attaches
				},
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	if len(rm.standaloneRuns) != 0 {
		t.Errorf("standaloneRuns = %d, want 0 (run matches PR #1, dropped)", len(rm.standaloneRuns))
	}
	// PR unchanged — no extras to attach.
	if len(rm.prs[1].CheckRuns) != 1 {
		t.Errorf("PR #1 CheckRuns = %d, want 1", len(rm.prs[1].CheckRuns))
	}
	if len(rm.prs[1].ExtraCheckRuns) != 0 {
		t.Errorf("PR #1 ExtraCheckRuns = %d, want 0 (all jobs were dupes)", len(rm.prs[1].ExtraCheckRuns))
	}
}

// TestRepoRunsDedupStandaloneCompletedRunAllJobsDupedDropped verifies the
// standalone-with-zero-leftover branch of dedupeAndAttachExtraJobs: a
// completed run whose SHA matches NO tracked PR but whose only job duplicates
// a job already present in some PR's CheckRuns is dropped from the standalone
// section (rather than rendered as an empty header). This exercises the
// `len(leftover) == 0 && !isActiveBranchRun(run.Status)` path, distinct from
// the matching-PR path tested above.
func TestRepoRunsDedupStandaloneCompletedRunAllJobsDupedDropped(t *testing.T) {
	const prSHA = "sha-pr1"
	const runSHA = "sha-run-other" // does NOT match the PR

	m := RepoModel{
		prs: map[int]PRViewData{
			1: {
				Title: "PR",
				CheckRuns: []ghclient.CheckRunInfo{
					// PR carries a build job on its own SHA, so the dedup key
					// (prSHA, "CI", "build") is in the seen set.
					makeDedupPRCheck("CI", "build"),
				},
				HeadSHA: prSHA,
			},
		},
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	msg := RepoRunsUpdateMsg{
		Runs: []ghclient.BranchRunData{
			{
				// HeadSHA differs from prSHA, so prByHeadSHA does NOT match
				// and the run falls through to the standalone branch. A run
				// that doesn't share a PR's SHA can never have its jobs
				// deduped against a PR (the SHA scopes the dedup key), so the
				// realistic trigger for this branch is a run with zero jobs
				// at all — e.g. a trigger that produced no job steps. Test it.
				RunID:      401,
				HeadBranch: "other-branch",
				HeadSHA:    runSHA,
				Status:     "completed",
				Conclusion: "success",
				Event:      "push",
				Jobs:       nil, // zero jobs -> leftover is empty, completed -> dropped
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	if len(rm.standaloneRuns) != 0 {
		t.Errorf("standaloneRuns = %d, want 0 (completed run with zero jobs dropped)", len(rm.standaloneRuns))
	}
	if len(rm.prs[1].ExtraCheckRuns) != 0 {
		t.Errorf("PR #1 ExtraCheckRuns = %d, want 0 (SHA mismatch, no attach)", len(rm.prs[1].ExtraCheckRuns))
	}
}

// TestRepoRunsDedupActiveRunMatchesPRKeepsExtrasAttached verifies that an
// in_progress run whose commit matches a PR is still removed from the
// standalone section (per issue: extras surface under the PR, not a branch
// group), but any non-duplicate jobs it carries attach to the PR.
func TestRepoRunsDedupActiveRunMatchesPRKeepsExtrasAttached(t *testing.T) {
	const sharedSHA = "sha-eee"
	m := RepoModel{
		prs: map[int]PRViewData{
			5: {
				Title: "PR",
				CheckRuns: []ghclient.CheckRunInfo{
					makeDedupPRCheck("CI", "build"),
				},
				HeadSHA: sharedSHA,
			},
		},
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	msg := RepoRunsUpdateMsg{
		Runs: []ghclient.BranchRunData{
			{
				RunID:      500,
				HeadBranch: "feature",
				HeadSHA:    sharedSHA,
				Status:     "in_progress",
				Event:      "push",
				Jobs: []ghclient.CheckRunInfo{
					makeDedupBranchJob("CI", "build"), // duplicate
					makeDedupBranchJob("Copilot", "coding-agent"),
				},
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	if len(rm.standaloneRuns) != 0 {
		t.Errorf("standaloneRuns = %d, want 0 (run's commit matches PR #5)", len(rm.standaloneRuns))
	}
	if len(rm.prs[5].CheckRuns) != 1 {
		t.Fatalf("PR #5 CheckRuns = %d, want 1 (original untouched)", len(rm.prs[5].CheckRuns))
	}
	if len(rm.prs[5].ExtraCheckRuns) != 1 {
		t.Errorf("PR #5 ExtraCheckRuns = %d, want 1 (Copilot extra)", len(rm.prs[5].ExtraCheckRuns))
	}
}

// TestRepoRunsDedupDropsStaleExtras verifies that ExtraCheckRuns is rebuilt
// (not appended to) every runs tick: when a Copilot run that previously
// attached an extra fades out of the visible window, the next runs poll —
// which no longer reports it — must drop the stale extra rather than letting
// it linger under the PR indefinitely.
func TestRepoRunsDedupDropsStaleExtras(t *testing.T) {
	const sharedSHA = "sha-stale"
	m := RepoModel{
		prs: map[int]PRViewData{
			5: {
				Title: "PR",
				CheckRuns: []ghclient.CheckRunInfo{
					makeDedupPRCheck("CI", "build"),
				},
				// Previously-attached extra from a Copilot run that has now
				// faded out of the visible runs window.
				ExtraCheckRuns: []ghclient.CheckRunInfo{makeDedupBranchJob("Copilot", "coding-agent")},
				HeadSHA:        sharedSHA,
			},
		},
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	// New runs poll reports no runs at all for this SHA — the Copilot run
	// has faded. The stale extra must be dropped, not carried forward.
	msg := RepoRunsUpdateMsg{
		Runs:               []ghclient.BranchRunData{},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	if len(rm.prs[5].CheckRuns) != 1 {
		t.Fatalf("PR #5 CheckRuns = %d, want 1 (untouched)", len(rm.prs[5].CheckRuns))
	}
	if len(rm.prs[5].ExtraCheckRuns) != 0 {
		t.Errorf("PR #5 ExtraCheckRuns = %d, want 0 (stale Copilot extra must be dropped when its run fades)",
			len(rm.prs[5].ExtraCheckRuns))
	}
}

// TestRepoRunsDedupReattachesStillVisibleExtra verifies that when an extra's
// run is still in the visible window, the extra is re-attached on the next
// tick (rebuilt, not lost) — i.e. the rebuild doesn't drop extras whose run
// is still being reported.
func TestRepoRunsDedupReattachesStillVisibleExtra(t *testing.T) {
	const sharedSHA = "sha-reattach"
	copilot := makeDedupBranchJob("Copilot", "coding-agent")
	m := RepoModel{
		prs: map[int]PRViewData{
			5: {
				Title: "PR",
				CheckRuns: []ghclient.CheckRunInfo{
					makeDedupPRCheck("CI", "build"),
				},
				ExtraCheckRuns: []ghclient.CheckRunInfo{copilot},
				HeadSHA:        sharedSHA,
			},
		},
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	msg := RepoRunsUpdateMsg{
		Runs: []ghclient.BranchRunData{
			{
				RunID:   700,
				HeadSHA: sharedSHA,
				Status:  "in_progress",
				Jobs: []ghclient.CheckRunInfo{
					makeDedupBranchJob("CI", "build"), // duplicate
					copilot,                           // still present, should re-attach
				},
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	if len(rm.prs[5].ExtraCheckRuns) != 1 {
		t.Fatalf("PR #5 ExtraCheckRuns = %d, want 1 (still-visible extra must re-attach)",
			len(rm.prs[5].ExtraCheckRuns))
	}
	if rm.prs[5].ExtraCheckRuns[0].Name != "coding-agent" {
		t.Errorf("ExtraCheckRuns[0].Name = %q, want %q", rm.prs[5].ExtraCheckRuns[0].Name, "coding-agent")
	}
}

// TestRepoRunsDedupMultipleRunsSameSHA verifies that when two runs share a PR's
// head SHA, both are deduped/attached and the same extra job isn't attached twice.
func TestRepoRunsDedupMultipleRunsSameSHA(t *testing.T) {
	const sharedSHA = "sha-fff"
	m := RepoModel{
		prs: map[int]PRViewData{
			9: {
				Title: "PR",
				CheckRuns: []ghclient.CheckRunInfo{
					makeDedupPRCheck("CI", "build"),
				},
				HeadSHA: sharedSHA,
			},
		},
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	msg := RepoRunsUpdateMsg{
		Runs: []ghclient.BranchRunData{
			{
				RunID:   600,
				HeadSHA: sharedSHA,
				Status:  "in_progress",
				Jobs: []ghclient.CheckRunInfo{
					makeDedupBranchJob("CI", "build"),      // duplicate
					makeDedupBranchJob("Copilot", "agent"), // extra
				},
			},
			{
				RunID:   601,
				HeadSHA: sharedSHA,
				Status:  "in_progress",
				Jobs: []ghclient.CheckRunInfo{
					makeDedupBranchJob("CI", "build"),      // duplicate
					makeDedupBranchJob("Copilot", "agent"), // same extra — should NOT attach twice
				},
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	if len(rm.standaloneRuns) != 0 {
		t.Errorf("standaloneRuns = %d, want 0", len(rm.standaloneRuns))
	}
	if len(rm.prs[9].CheckRuns) != 1 {
		t.Fatalf("PR #9 CheckRuns = %d, want 1 (original untouched)", len(rm.prs[9].CheckRuns))
	}
	if len(rm.prs[9].ExtraCheckRuns) != 1 {
		t.Fatalf("PR #9 ExtraCheckRuns = %d, want 1 (one Copilot extra, not duplicated)", len(rm.prs[9].ExtraCheckRuns))
	}
}

// TestJobDedupKey verifies the canonical key format (NUL-separated) and
// lowercasing. NUL is used as the field delimiter so a workflow or job name
// containing "|" can't collide with another key split across fields.
func TestJobDedupKey(t *testing.T) {
	const sep = "\x00"
	tests := []struct {
		headSHA, workflow, name string
		want                    string
	}{
		{"abc", "CI", "Build", "abc" + sep + "ci" + sep + "build"},
		{"", "", "lint", sep + sep + "lint"},
		{"DEF", "CI", "Build", "def" + sep + "ci" + sep + "build"},
		// A workflow name containing "|" must not collide with a name-only split.
		{"abc", "CI|extra", "build", "abc" + sep + "ci|extra" + sep + "build"},
		{"abc", "CI", "extra|build", "abc" + sep + "ci" + sep + "extra|build"},
	}
	for _, tt := range tests {
		if got := jobDedupKey(tt.headSHA, tt.workflow, tt.name); got != tt.want {
			t.Errorf("jobDedupKey(%q,%q,%q) = %q, want %q", tt.headSHA, tt.workflow, tt.name, got, tt.want)
		}
	}
}

// TestPRByHeadSHA verifies PR lookup by head SHA.
func TestPRByHeadSHA(t *testing.T) {
	m := RepoModel{
		prs: map[int]PRViewData{
			1: {HeadSHA: "aaa"},
			2: {HeadSHA: "bbb"},
		},
	}
	if got := m.prByHeadSHA("bbb"); got != 2 {
		t.Errorf("prByHeadSHA(bbb) = %d, want 2", got)
	}
	if got := m.prByHeadSHA("zzz"); got != 0 {
		t.Errorf("prByHeadSHA(zzz) = %d, want 0", got)
	}
	if got := m.prByHeadSHA(""); got != 0 {
		t.Errorf("prByHeadSHA(empty) = %d, want 0 (empty SHA never matches)", got)
	}
}

// TestPRByHeadSHADeterministic verifies that when multiple PRs share the same
// HeadSHA, prByHeadSHA returns the lowest PR number deterministically rather
// than whichever entry Go's map iteration happens to yield first.
func TestPRByHeadSHADeterministic(t *testing.T) {
	const sharedSHA = "deadbeef"
	// Insert in reverse order to ensure the result isn't just "first inserted".
	// Use enough entries to make map-iteration nondeterminism likely to surface
	// across runs, and run the lookup many times to catch any ordering drift.
	m := RepoModel{
		prs: map[int]PRViewData{
			42: {HeadSHA: sharedSHA},
			7:  {HeadSHA: sharedSHA},
			99: {HeadSHA: sharedSHA},
		},
	}
	for i := 0; i < 50; i++ {
		if got := m.prByHeadSHA(sharedSHA); got != 7 {
			t.Fatalf("iteration %d: prByHeadSHA(%q) = %d, want 7 (lowest matching PR number)", i, sharedSHA, got)
		}
	}
}

// TestRepoChecksUpdatePreservesExtras verifies the flicker fix: a
// RepoChecksUpdateMsg replaces m.prs wholesale, but extras attached by the
// last runs-poll must survive so Copilot-style jobs don't vanish between runs
// ticks. The PR-checks poll must carry forward ExtraCheckRuns from the prior
// PRViewData for the same PR number.
func TestRepoChecksUpdatePreservesExtras(t *testing.T) {
	const sharedSHA = "sha-preserve"
	copilot := makeDedupBranchJob("Copilot", "coding-agent")

	// Seed: PR #7 with GraphQL checks and a previously-attached Copilot extra.
	m := RepoModel{
		prs: map[int]PRViewData{
			7: {
				Title:          "Add feature",
				CheckRuns:      []ghclient.CheckRunInfo{makeDedupPRCheck("CI", "build")},
				ExtraCheckRuns: []ghclient.CheckRunInfo{copilot},
				HeadSHA:        sharedSHA,
			},
		},
		fadeSuccess:   15 * time.Minute,
		fadeFailure:   30 * time.Minute,
		fetchReceived: true,
	}

	// A new PR-checks poll arrives with the same PR (still active) but the
	// fresh CheckRuns slice does not include Copilot (GraphQL misses it).
	msg := RepoChecksUpdateMsg{
		PRData: map[int]ghclient.PRCheckData{
			7: {
				Number: 7,
				Title:  "Add feature",
				CheckRuns: []ghclient.CheckRunInfo{
					makeDedupPRCheck("CI", "build"),
					makeDedupPRCheck("CI", "lint"),
				},
				HeadSHA: sharedSHA,
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	pr := rm.prs[7]
	if len(pr.CheckRuns) != 2 {
		t.Errorf("CheckRuns = %d, want 2 (fresh GraphQL checks)", len(pr.CheckRuns))
	}
	// The core assertion: the Copilot extra must survive the PR-checks poll.
	if len(pr.ExtraCheckRuns) != 1 {
		t.Fatalf("ExtraCheckRuns = %d, want 1 (Copilot extra must survive PR-checks poll)", len(pr.ExtraCheckRuns))
	}
	if pr.ExtraCheckRuns[0].Name != "coding-agent" {
		t.Errorf("ExtraCheckRuns[0].Name = %q, want %q", pr.ExtraCheckRuns[0].Name, "coding-agent")
	}
}

// TestRepoChecksUpdateDropsExtrasWhenPRFades verifies that when a PR falls
// out of the active set (all checks faded), its extras are dropped too — we
// don't want orphaned extras lingering for a PR that no longer renders.
func TestRepoChecksUpdateDropsExtrasWhenPRFades(t *testing.T) {
	now := time.Now()
	fadedCompletedAt := now.Add(-45 * time.Minute)
	fadeSuccess := 15 * time.Minute
	fadeFailure := 30 * time.Minute

	m := RepoModel{
		prs: map[int]PRViewData{
			7: {
				Title:          "Add feature",
				CheckRuns:      []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success", Name: "build", CompletedAt: &fadedCompletedAt}},
				ExtraCheckRuns: []ghclient.CheckRunInfo{makeDedupBranchJob("Copilot", "coding-agent")},
				HeadSHA:        "sha-fade",
			},
		},
		fadeSuccess:   fadeSuccess,
		fadeFailure:   fadeFailure,
		fetchReceived: true,
	}

	// PR-checks poll reports only the already-faded build check -> PR drops.
	msg := RepoChecksUpdateMsg{
		PRData: map[int]ghclient.PRCheckData{
			7: {
				Number: 7,
				Title:  "Add feature",
				CheckRuns: []ghclient.CheckRunInfo{
					{Status: "completed", Conclusion: "success", Name: "build", CompletedAt: &fadedCompletedAt},
				},
				HeadSHA: "sha-fade",
			},
		},
		RateLimitRemaining: 5000,
	}

	newModel, _ := m.Update(msg)
	rm := newModel.(*RepoModel)

	if _, ok := rm.prs[7]; ok {
		t.Error("PR #7 should have been dropped (all checks faded)")
	}
}
