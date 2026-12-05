package tui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
)

func makeModel() *Model {
	return &Model{
		ctx:                     context.Background(),
		token:                   "test-token",
		owner:                   "test-owner",
		repo:                    "test-repo",
		rateLimitRemaining:      5000,
		scrollState:             newScrollState(),
		jobAverages:             make(map[string]time.Duration),
		workflowAverages:        make(map[int64]map[string]time.Duration),
		advSecMatchWorkflow:     make(map[string]int64),
		runIDToWorkflowID:       make(map[int64]int64),
		fetchedWorkflowIDs:      make(map[int64]bool),
		pendingWorkflowFetch:    make(map[int64]bool),
		dispatchedWorkflowFetch: make(map[int64]bool),
		seenCheckKeys:           make(map[string]bool),
	}
}

//nolint:unused // test helper for pointer time values
//go:fix inline
func ptrTime(t time.Time) *time.Time {
	return &t
}

func TestAllChecksComplete(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name   string
		checks []ghclient.CheckRunInfo
		want   bool
	}{
		{
			name:   "empty list returns false",
			checks: []ghclient.CheckRunInfo{},
			want:   false,
		},
		{
			name: "all completed returns true",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "success"},
				{Status: "completed", Conclusion: "failure"},
				{Status: "completed", Conclusion: "skipped"},
			},
			want: true,
		},
		{
			name: "one in_progress returns false",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "success"},
				{Status: "in_progress", StartedAt: &now},
			},
			want: false,
		},
		{
			name: "one queued returns false",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "success"},
				{Status: "queued"},
			},
			want: false,
		},
		{
			name: "single completed returns true",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "success"},
			},
			want: true,
		},
		{
			name: "single in_progress returns false",
			checks: []ghclient.CheckRunInfo{
				{Status: "in_progress", StartedAt: &now},
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := allChecksComplete(tt.checks)
			if got != tt.want {
				t.Errorf("allChecksComplete() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDetermineExitCode(t *testing.T) {
	tests := []struct {
		name   string
		checks []ghclient.CheckRunInfo
		want   int
	}{
		{
			name:   "empty list returns 0",
			checks: []ghclient.CheckRunInfo{},
			want:   0,
		},
		{
			name: "all success returns 0",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "success"},
				{Status: "completed", Conclusion: "success"},
			},
			want: 0,
		},
		{
			name: "one failure returns 1",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "success"},
				{Status: "completed", Conclusion: "failure"},
			},
			want: 1,
		},
		{
			name: "timed_out returns 1",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "timed_out"},
			},
			want: 1,
		},
		{
			name: "action_required returns 1",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "action_required"},
			},
			want: 1,
		},
		{
			name: "cancelled returns 0",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "cancelled"},
			},
			want: 0,
		},
		{
			name: "skipped returns 0",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "skipped"},
			},
			want: 0,
		},
		{
			name: "in_progress does not affect exit code",
			checks: []ghclient.CheckRunInfo{
				{Status: "in_progress"},
				{Status: "completed", Conclusion: "success"},
			},
			want: 0,
		},
		{
			name: "multiple failures returns 1",
			checks: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "failure"},
				{Status: "completed", Conclusion: "failure"},
				{Status: "completed", Conclusion: "success"},
			},
			want: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := determineExitCode(tt.checks, "", false)
			if got != tt.want {
				t.Errorf("determineExitCode() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHandleChecksUpdate(t *testing.T) {
	tests := []struct {
		name               string
		msg                ChecksUpdateMsg
		rateLimit          int
		expectedCheckCount int
		wantErr            bool
		wantExitCode       int
		wantQuitting       bool
		wantChecksStored   bool
	}{
		{
			name:             "error in message stores error and returns nil cmd",
			msg:              ChecksUpdateMsg{Err: context.Canceled},
			wantErr:          true,
			wantExitCode:     0,
			wantQuitting:     false,
			wantChecksStored: false,
		},
		{
			name:             "successful update stores check runs",
			msg:              ChecksUpdateMsg{CheckRuns: []ghclient.CheckRunInfo{{Status: "in_progress", Conclusion: ""}}, RateLimitRemaining: 5000},
			rateLimit:        5000,
			wantErr:          false,
			wantChecksStored: true,
		},
		{
			name:               "all checks complete sets exit code 0 on success",
			msg:                ChecksUpdateMsg{CheckRuns: []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}, RateLimitRemaining: 5000},
			rateLimit:          5000,
			expectedCheckCount: 1,
			wantErr:            false,
			wantExitCode:       0,
			wantQuitting:       true,
			wantChecksStored:   true,
		},
		{
			name:               "all checks complete sets exit code 1 on failure",
			msg:                ChecksUpdateMsg{CheckRuns: []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "failure"}}, RateLimitRemaining: 5000},
			rateLimit:          5000,
			expectedCheckCount: 1,
			wantErr:            false,
			wantExitCode:       1,
			wantQuitting:       true,
			wantChecksStored:   true,
		},
		{
			name:             "in_progress checks do not quit",
			msg:              ChecksUpdateMsg{CheckRuns: []ghclient.CheckRunInfo{{Status: "in_progress"}}, RateLimitRemaining: 5000},
			rateLimit:        5000,
			wantErr:          false,
			wantQuitting:     false,
			wantChecksStored: true,
		},
		{
			name:               "premature exit blocked when expected count not met",
			msg:                ChecksUpdateMsg{CheckRuns: []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}, RateLimitRemaining: 5000},
			rateLimit:          5000,
			expectedCheckCount: 10,
			wantErr:            false,
			wantExitCode:       0,
			wantQuitting:       false,
			wantChecksStored:   true,
		},
		{
			name:               "no expected count blocks premature exit",
			msg:                ChecksUpdateMsg{CheckRuns: []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}, RateLimitRemaining: 5000},
			rateLimit:          5000,
			expectedCheckCount: 0,
			wantErr:            false,
			wantExitCode:       0,
			wantQuitting:       false,
			wantChecksStored:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := makeModel()
			m.rateLimitRemaining = tt.rateLimit
			m.expectedCheckCount = tt.expectedCheckCount
			m.firstCheckSeenAt = time.Now().Add(-15 * time.Second)

			model, _ := m.handleChecksUpdate(tt.msg)
			result := model.(*Model)

			if tt.wantErr && result.err == nil {
				t.Error("expected error, got nil")
			}
			if !tt.wantErr && result.err != nil {
				t.Errorf("unexpected error: %v", result.err)
			}

			if tt.wantChecksStored && len(result.checkRuns) != len(tt.msg.CheckRuns) {
				t.Errorf("checkRuns not stored, got %d, want %d", len(result.checkRuns), len(tt.msg.CheckRuns))
			}

			if tt.wantExitCode != result.exitCode {
				t.Errorf("exitCode = %d, want %d", result.exitCode, tt.wantExitCode)
			}

			if tt.wantQuitting != result.quitting {
				t.Errorf("quitting = %v, want %v", result.quitting, tt.wantQuitting)
			}
		})
	}
}

func TestFirstCheckSeenAt(t *testing.T) {
	t.Run("sets firstCheckSeenAt on first check run", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		if !m.firstCheckSeenAt.IsZero() {
			t.Error("firstCheckSeenAt should start as zero")
		}

		msg := ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{{Status: "in_progress"}},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if result.firstCheckSeenAt.IsZero() {
			t.Error("firstCheckSeenAt should be set after first check run")
		}
	})

	t.Run("does not overwrite firstCheckSeenAt on subsequent updates", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		originalTime := time.Now().Add(-5 * time.Second)
		m.firstCheckSeenAt = originalTime

		msg := ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{{Status: "in_progress"}},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if !result.firstCheckSeenAt.Equal(originalTime) {
			t.Error("firstCheckSeenAt should not be overwritten")
		}
	})

	t.Run("empty check runs do not set firstCheckSeenAt", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000

		msg := ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if !result.firstCheckSeenAt.IsZero() {
			t.Error("firstCheckSeenAt should remain zero for empty check runs")
		}
	})
}

func TestHistoryFetchDelay(t *testing.T) {
	t.Run("history fetch blocked when hold-off not elapsed", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.firstCheckSeenAt = time.Now().Add(-5 * time.Second)
		m.runIDToWorkflowID = make(map[int64]int64)

		msg := ChecksUpdateMsg{
			CheckRuns: []ghclient.CheckRunInfo{
				{Status: "in_progress", DetailsURL: "https://github.com/test/test/actions/runs/123/job/456"},
			},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if result.avgFetchPending {
			t.Error("avgFetchPending should be false when hold-off not elapsed (5s < 10s)")
		}
	})

	t.Run("history fetch proceeds when hold-off elapsed", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.firstCheckSeenAt = time.Now().Add(-15 * time.Second)
		m.runIDToWorkflowID = make(map[int64]int64)

		msg := ChecksUpdateMsg{
			CheckRuns: []ghclient.CheckRunInfo{
				{Status: "in_progress", DetailsURL: "https://github.com/test/test/actions/runs/123/job/456"},
			},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if !result.avgFetchPending {
			t.Error("avgFetchPending should be true when hold-off elapsed (15s > 10s)")
		}
	})

	t.Run("history fetch blocked on first update despite firstCheckSeenAt being set", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.runIDToWorkflowID = make(map[int64]int64)

		msg := ChecksUpdateMsg{
			CheckRuns: []ghclient.CheckRunInfo{
				{Status: "in_progress", DetailsURL: "https://github.com/test/test/actions/runs/123/job/456"},
			},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if result.firstCheckSeenAt.IsZero() {
			t.Error("firstCheckSeenAt should be set on first check run update")
		}
		if result.avgFetchPending {
			t.Error("avgFetchPending should be false on first update (elapsed < delay)")
		}
	})

	t.Run("old PR with checks already present fetches after delay", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.firstCheckSeenAt = time.Now().Add(-11 * time.Second)
		m.runIDToWorkflowID = make(map[int64]int64)

		msg := ChecksUpdateMsg{
			CheckRuns: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "success", DetailsURL: "https://github.com/test/test/actions/runs/123/job/456"},
			},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if !result.avgFetchPending {
			t.Error("avgFetchPending should be true for old PR after delay")
		}
	})

	t.Run("fetches immediately when all checks complete on first update", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.runIDToWorkflowID = make(map[int64]int64)

		msg := ChecksUpdateMsg{
			CheckRuns: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "success", DetailsURL: "https://github.com/test/test/actions/runs/123/job/456"},
			},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if result.firstCheckSeenAt.IsZero() {
			t.Error("firstCheckSeenAt should be set")
		}
		if !result.avgFetchPending {
			t.Error("avgFetchPending should be true when all checks complete on first update")
		}
	})

	t.Run("fetches immediately on first update if all checks already complete", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.runIDToWorkflowID = make(map[int64]int64)

		msg := ChecksUpdateMsg{
			CheckRuns: []ghclient.CheckRunInfo{
				{Status: "completed", Conclusion: "success", DetailsURL: "https://github.com/test/test/actions/runs/123/job/456"},
				{Status: "completed", Conclusion: "success", DetailsURL: "https://github.com/test/test/actions/runs/124/job/789"},
			},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if !result.avgFetchPending {
			t.Error("avgFetchPending should be true - should fetch immediately for already-complete checks")
		}
	})
}

func TestWorkflowsDiscoveredMsg(t *testing.T) {
	t.Run("error sets avgFetchErr and clears pending", func(t *testing.T) {
		m := makeModel()
		m.avgFetchPending = true
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)

		msg := WorkflowsDiscoveredMsg{Err: context.Canceled}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.avgFetchPending {
			t.Error("avgFetchPending should be false after error")
		}
		if result.avgFetchErr == nil {
			t.Error("avgFetchErr should be set")
		}
	})

	t.Run("successful discovery tracks pending workflows", func(t *testing.T) {
		m := makeModel()
		m.avgFetchPending = true
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)
		m.pendingWorkflowFetch = make(map[int64]bool)
		m.dispatchedWorkflowFetch = make(map[int64]bool)

		msg := WorkflowsDiscoveredMsg{
			NewRunIDToWorkflowID: map[int64]int64{123: 456, 789: 456},
			WorkflowIDsToFetch:   []int64{456},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.runIDToWorkflowID[123] != 456 {
			t.Error("run ID to workflow ID mapping should be stored")
		}
		if !result.pendingWorkflowFetch[456] {
			t.Error("workflow ID should be in pending set")
		}
		if !result.dispatchedWorkflowFetch[456] {
			t.Error("workflow ID should be in dispatched set")
		}
	})

	t.Run("no workflows to fetch completes immediately", func(t *testing.T) {
		m := makeModel()
		m.avgFetchPending = true
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)
		m.pendingWorkflowFetch = make(map[int64]bool)
		m.dispatchedWorkflowFetch = make(map[int64]bool)

		msg := WorkflowsDiscoveredMsg{
			NewRunIDToWorkflowID: map[int64]int64{123: 456},
			WorkflowIDsToFetch:   []int64{},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.avgFetchPending {
			t.Error("avgFetchPending should be false when no workflows to fetch")
		}
		if result.avgFetchLastDuration == 0 {
			t.Error("avgFetchLastDuration should be set")
		}
	})

	t.Run("already dispatched workflow is not redispatched", func(t *testing.T) {
		m := makeModel()
		m.avgFetchPending = true
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)
		m.pendingWorkflowFetch = make(map[int64]bool)
		m.dispatchedWorkflowFetch = map[int64]bool{456: true}

		msg := WorkflowsDiscoveredMsg{
			WorkflowIDsToFetch: []int64{456},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.pendingWorkflowFetch[456] {
			t.Error("workflow should not be added to pending if already dispatched")
		}
	})

	t.Run("quits when checks complete and no pending fetches", func(t *testing.T) {
		m := makeModel()
		m.avgFetchPending = true
		m.avgFetchStartTime = time.Now()
		m.checksComplete = true
		m.pendingWorkflowFetch = make(map[int64]bool)
		m.dispatchedWorkflowFetch = make(map[int64]bool)

		msg := WorkflowsDiscoveredMsg{
			WorkflowIDsToFetch: []int64{},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if !result.quitting {
			t.Error("should quit when checks complete and no pending fetches")
		}
	})
}

func TestJobAveragesPartialMsg(t *testing.T) {
	t.Run("merges averages and removes from pending", func(t *testing.T) {
		m := makeModel()
		m.pendingWorkflowFetch = map[int64]bool{456: true, 789: true}
		m.fetchedWorkflowIDs = make(map[int64]bool)
		m.jobAverages = make(map[string]time.Duration)
		m.avgFetchStartTime = time.Now().Add(-2 * time.Second)

		msg := JobAveragesPartialMsg{
			WorkflowID: 456,
			Averages: map[string]time.Duration{
				"build": time.Minute,
				"test":  2 * time.Minute,
			},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.pendingWorkflowFetch[456] {
			t.Error("456 should be removed from pending")
		}
		if !result.fetchedWorkflowIDs[456] {
			t.Error("456 should be in fetched set")
		}
		if result.jobAverages["build"] != time.Minute {
			t.Error("build average should be merged")
		}
		if result.avgFetchPending {
			t.Error("avgFetchPending should be false while fetches pending")
		}
	})

	t.Run("re-sorts running checks by merged averages (issue #574)", func(t *testing.T) {
		m := makeModel()
		m.pendingWorkflowFetch = map[int64]bool{456: true}
		m.fetchedWorkflowIDs = make(map[int64]bool)
		m.jobAverages = make(map[string]time.Duration)
		m.avgFetchStartTime = time.Now().Add(-2 * time.Second)
		now := time.Now()
		// Pre-sorted in elapsed order: integration (5s elapsed) above
		// lint (40s elapsed).
		m.checkRuns = []ghclient.CheckRunInfo{
			{Name: "integration", Status: "in_progress", StartedAt: ptrTime(now.Add(-5 * time.Second))},
			{Name: "lint", Status: "in_progress", StartedAt: ptrTime(now.Add(-40 * time.Second))},
		}

		msg := JobAveragesPartialMsg{
			WorkflowID: 456,
			Averages: map[string]time.Duration{
				"integration": 12 * time.Minute,
				"lint":        30 * time.Second,
			},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.checkRuns[0].Name != "lint" || result.checkRuns[1].Name != "integration" {
			t.Errorf("checkRuns order after merge = [%s, %s], want [lint, integration]",
				result.checkRuns[0].Name, result.checkRuns[1].Name)
		}
	})

	t.Run("sets avgFetchLastDuration when all fetches complete", func(t *testing.T) {
		m := makeModel()
		m.pendingWorkflowFetch = map[int64]bool{456: true}
		m.fetchedWorkflowIDs = make(map[int64]bool)
		m.jobAverages = make(map[string]time.Duration)
		m.avgFetchStartTime = time.Now().Add(-2 * time.Second)

		msg := JobAveragesPartialMsg{
			WorkflowID: 456,
			Averages: map[string]time.Duration{
				"build": time.Minute,
			},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.avgFetchLastDuration == 0 {
			t.Error("avgFetchLastDuration should be set when all fetches complete")
		}
		if result.avgFetchPending {
			t.Error("avgFetchPending should be false when all fetches complete")
		}
	})

	t.Run("handles error and continues", func(t *testing.T) {
		m := makeModel()
		m.pendingWorkflowFetch = map[int64]bool{456: true}
		m.fetchedWorkflowIDs = make(map[int64]bool)
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)

		msg := JobAveragesPartialMsg{
			WorkflowID: 456,
			Err:        context.Canceled,
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.pendingWorkflowFetch[456] {
			t.Error("456 should be removed from pending even on error")
		}
		if !result.fetchedWorkflowIDs[456] {
			t.Error("456 should be in fetched set even on error")
		}
	})

	t.Run("quits when checks complete and fetches finish", func(t *testing.T) {
		m := makeModel()
		m.pendingWorkflowFetch = map[int64]bool{456: true}
		m.fetchedWorkflowIDs = make(map[int64]bool)
		m.jobAverages = make(map[string]time.Duration)
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)
		m.checksComplete = true

		msg := JobAveragesPartialMsg{
			WorkflowID: 456,
			Averages: map[string]time.Duration{
				"build": time.Minute,
			},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if !result.quitting {
			t.Error("should quit when checks complete and fetches finish")
		}
	})

	t.Run("updates expectedCheckCount from averages", func(t *testing.T) {
		m := makeModel()
		m.pendingWorkflowFetch = map[int64]bool{456: true}
		m.fetchedWorkflowIDs = make(map[int64]bool)
		m.jobAverages = make(map[string]time.Duration)
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)

		msg := JobAveragesPartialMsg{
			WorkflowID: 456,
			Averages: map[string]time.Duration{
				"build": time.Minute,
				"test":  2 * time.Minute,
				"lint":  30 * time.Second,
			},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.expectedCheckCount != 3 {
			t.Errorf("expectedCheckCount = %d, want 3", result.expectedCheckCount)
		}
	})

	t.Run("AdvSec matched workflow adds alias to jobAverages", func(t *testing.T) {
		m := makeModel()
		m.pendingWorkflowFetch = map[int64]bool{789: true}
		m.fetchedWorkflowIDs = make(map[int64]bool)
		m.jobAverages = make(map[string]time.Duration)
		m.workflowAverages = make(map[int64]map[string]time.Duration)
		m.advSecMatchWorkflow = map[string]int64{"CodeQL": 789}
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)

		msg := JobAveragesPartialMsg{
			WorkflowID: 789,
			Averages: map[string]time.Duration{
				"Analyze (go)": 2 * time.Minute,
			},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.jobAverages["CodeQL"] != 2*time.Minute {
			t.Errorf("jobAverages[CodeQL] = %v, want %v", result.jobAverages["CodeQL"], 2*time.Minute)
		}
		if result.workflowAverages[789]["Analyze (go)"] != 2*time.Minute {
			t.Errorf("workflowAverages[789][Analyze (go)] = %v, want %v", result.workflowAverages[789]["Analyze (go)"], 2*time.Minute)
		}
	})
}

func TestCanTrustCompletion(t *testing.T) {
	now := time.Now()

	t.Run("returns false when firstCheckSeenAt is zero", func(t *testing.T) {
		m := makeModel()
		m.firstCheckSeenAt = time.Time{}
		if canTrustCompletion(m) {
			t.Error("should not trust completion when firstCheckSeenAt is zero")
		}
	})

	t.Run("returns true after grace period elapsed even with no expected count", func(t *testing.T) {
		m := makeModel()
		m.firstCheckSeenAt = now.Add(-3 * time.Minute)
		m.checkRuns = []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}
		m.peakCheckCount = 1
		if !canTrustCompletion(m) {
			t.Error("should trust completion after grace period")
		}
	})

	t.Run("returns false when expected count not met within ratio", func(t *testing.T) {
		m := makeModel()
		m.firstCheckSeenAt = now.Add(-30 * time.Second)
		m.checkRuns = []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}
		m.peakCheckCount = 1
		m.expectedCheckCount = 10
		if canTrustCompletion(m) {
			t.Error("should not trust completion when only 1/10 checks seen (10% < 30% threshold)")
		}
	})

	t.Run("returns true when appearance ratio met", func(t *testing.T) {
		m := makeModel()
		m.firstCheckSeenAt = now.Add(-30 * time.Second)
		checks := make([]ghclient.CheckRunInfo, 4)
		for i := range checks {
			checks[i] = ghclient.CheckRunInfo{Status: "completed", Conclusion: "success"}
		}
		m.checkRuns = checks
		m.peakCheckCount = 4
		m.expectedCheckCount = 10
		if !canTrustCompletion(m) {
			t.Error("should trust completion when 4/10 checks seen (40% >= 30% threshold)")
		}
	})

	t.Run("returns true when expected count equals check count", func(t *testing.T) {
		m := makeModel()
		m.firstCheckSeenAt = now.Add(-30 * time.Second)
		m.checkRuns = []ghclient.CheckRunInfo{
			{Status: "completed", Conclusion: "success"},
			{Status: "completed", Conclusion: "success"},
		}
		m.peakCheckCount = 2
		m.expectedCheckCount = 2
		if !canTrustCompletion(m) {
			t.Error("should trust completion when all expected checks present")
		}
	})

	t.Run("returns false when peak count exceeds current count", func(t *testing.T) {
		m := makeModel()
		m.firstCheckSeenAt = now.Add(-30 * time.Second)
		m.checkRuns = []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}
		m.peakCheckCount = 5
		m.expectedCheckCount = 10
		if canTrustCompletion(m) {
			t.Error("should not trust completion when checks disappeared (peak 5 > current 1)")
		}
	})

	t.Run("returns false with no expected count before grace period", func(t *testing.T) {
		m := makeModel()
		m.firstCheckSeenAt = now.Add(-30 * time.Second)
		m.checkRuns = []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}
		m.peakCheckCount = 1
		m.expectedCheckCount = 0
		if canTrustCompletion(m) {
			t.Error("should not trust completion with no expected count before grace period")
		}
	})

	t.Run("quick mode returns true when peak matches current count", func(t *testing.T) {
		m := makeModel()
		m.noAvg = true
		m.firstCheckSeenAt = now.Add(-5 * time.Second)
		m.checkRuns = []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}
		m.peakCheckCount = 1
		m.expectedCheckCount = 0
		if !canTrustCompletion(m) {
			t.Error("should trust completion in quick mode when peak matches current count")
		}
	})

	t.Run("quick mode returns false when peak exceeds current count", func(t *testing.T) {
		m := makeModel()
		m.noAvg = true
		m.firstCheckSeenAt = now.Add(-5 * time.Second)
		m.checkRuns = []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}
		m.peakCheckCount = 3
		if canTrustCompletion(m) {
			t.Error("should not trust completion in quick mode when checks disappeared")
		}
	})

	t.Run("quick mode returns false when firstCheckSeenAt is zero", func(t *testing.T) {
		m := makeModel()
		m.noAvg = true
		m.firstCheckSeenAt = time.Time{}
		if canTrustCompletion(m) {
			t.Error("should not trust completion in quick mode when firstCheckSeenAt is zero")
		}
	})

	t.Run("quick mode ignores expectedCheckCount and grace period", func(t *testing.T) {
		m := makeModel()
		m.noAvg = true
		m.firstCheckSeenAt = now.Add(-5 * time.Second)
		m.checkRuns = []ghclient.CheckRunInfo{
			{Status: "completed", Conclusion: "success"},
			{Status: "completed", Conclusion: "success"},
		}
		m.peakCheckCount = 2
		m.expectedCheckCount = 10
		if !canTrustCompletion(m) {
			t.Error("should trust completion in quick mode regardless of expected count")
		}
	})
}

func TestPeakCheckCountTracking(t *testing.T) {
	t.Run("trackCheckCount updates peakCheckCount", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.expectedCheckCount = 3
		m.firstCheckSeenAt = time.Now().Add(-15 * time.Second)

		msg := ChecksUpdateMsg{
			CheckRuns: []ghclient.CheckRunInfo{
				{Status: "in_progress"},
				{Status: "in_progress"},
				{Status: "in_progress"},
			},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if result.peakCheckCount != 3 {
			t.Errorf("peakCheckCount = %d, want 3", result.peakCheckCount)
		}
	})
}

func TestRediscoveryOnNewJobs(t *testing.T) {
	t.Run("new check runs trigger re-discovery after initial discovery completed", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.firstCheckSeenAt = time.Now().Add(-15 * time.Second)
		m.runIDToWorkflowID = map[int64]int64{100: 200}
		m.fetchedWorkflowIDs = map[int64]bool{200: true}
		m.dispatchedWorkflowFetch = map[int64]bool{200: true}
		m.jobAverages = map[string]time.Duration{"build": time.Minute}

		initialCheck := ghclient.CheckRunInfo{
			Name:          "build",
			Status:        "completed",
			Conclusion:    "success",
			WorkflowRunID: 100,
			WorkflowID:    200,
			DetailsURL:    "https://github.com/test/test/actions/runs/100/job/1",
		}
		key := checkKey(initialCheck)
		m.seenCheckKeys[key] = true

		m.avgFetchPending = false
		m.pendingWorkflowFetch = map[int64]bool{}

		newCheck := ghclient.CheckRunInfo{
			Name:          "test",
			Status:        "in_progress",
			WorkflowRunID: 300,
			DetailsURL:    "https://github.com/test/test/actions/runs/300/job/2",
		}

		msg := ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{initialCheck, newCheck},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if !result.avgFetchPending {
			t.Error("avgFetchPending should be true when new checks appear after discovery completed")
		}
	})

	t.Run("no re-discovery for already-seen check runs", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.firstCheckSeenAt = time.Now().Add(-15 * time.Second)
		m.runIDToWorkflowID = map[int64]int64{100: 200}
		m.fetchedWorkflowIDs = map[int64]bool{200: true}
		m.dispatchedWorkflowFetch = map[int64]bool{200: true}
		m.avgFetchPending = false
		m.pendingWorkflowFetch = map[int64]bool{}

		existingCheck := ghclient.CheckRunInfo{
			Name:          "build",
			Status:        "completed",
			Conclusion:    "success",
			WorkflowRunID: 100,
			WorkflowID:    200,
			DetailsURL:    "https://github.com/test/test/actions/runs/100/job/1",
		}
		key := checkKey(existingCheck)
		m.seenCheckKeys[key] = true

		msg := ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{existingCheck},
			RateLimitRemaining: 5000,
		}

		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if result.avgFetchPending {
			t.Error("avgFetchPending should remain false when no new checks appear")
		}
	})
}

func TestCheckKey(t *testing.T) {
	t.Run("uses WorkflowRunID when available", func(t *testing.T) {
		cr := ghclient.CheckRunInfo{Name: "build", WorkflowRunID: 100}
		key := checkKey(cr)
		if key != "run:100:build" {
			t.Errorf("checkKey = %q, want run:100:build", key)
		}
	})

	t.Run("falls back to DetailsURL", func(t *testing.T) {
		cr := ghclient.CheckRunInfo{
			Name:       "test",
			DetailsURL: "https://github.com/o/r/actions/runs/42/job/7",
		}
		key := checkKey(cr)
		expected := "url:https://github.com/o/r/actions/runs/42/job/7:test"
		if key != expected {
			t.Errorf("checkKey = %q, want %q", key, expected)
		}
	})

	t.Run("falls back to name only", func(t *testing.T) {
		cr := ghclient.CheckRunInfo{Name: "lint"}
		key := checkKey(cr)
		if key != "name:lint" {
			t.Errorf("checkKey = %q, want name:lint", key)
		}
	})
}

func TestHasNewChecks(t *testing.T) {
	t.Run("returns true when new check appears", func(t *testing.T) {
		seen := map[string]bool{"run:100:build": true}
		checks := []ghclient.CheckRunInfo{
			{Name: "build", WorkflowRunID: 100},
			{Name: "test", WorkflowRunID: 200},
		}
		if !hasNewChecks(checks, seen) {
			t.Error("should detect new check")
		}
	})

	t.Run("returns false when all checks seen", func(t *testing.T) {
		seen := map[string]bool{"run:100:build": true, "run:200:test": true}
		checks := []ghclient.CheckRunInfo{
			{Name: "build", WorkflowRunID: 100},
			{Name: "test", WorkflowRunID: 200},
		}
		if hasNewChecks(checks, seen) {
			t.Error("should not detect new checks when all are seen")
		}
	})

	t.Run("returns false for empty checks", func(t *testing.T) {
		seen := map[string]bool{}
		if hasNewChecks([]ghclient.CheckRunInfo{}, seen) {
			t.Error("empty checks should not report new")
		}
	})
}

func TestAdvSecAliasOnRediscovery(t *testing.T) {
	t.Run("AdvSec alias created from cached workflowAverages when re-discovery delivers WorkflowsDiscoveredMsg", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.firstCheckSeenAt = time.Now().Add(-15 * time.Second)
		m.avgFetchPending = true
		m.historyFetchCompleted = true
		m.pendingWorkflowFetch = map[int64]bool{}
		m.dispatchedWorkflowFetch = map[int64]bool{}
		m.fetchedWorkflowIDs = map[int64]bool{789: true}
		m.workflowAverages = map[int64]map[string]time.Duration{
			789: {"Analyze (go)": 2 * time.Minute},
		}
		m.jobAverages = map[string]time.Duration{"Analyze (go)": 2 * time.Minute}
		m.runIDToWorkflowID = map[int64]int64{100: 789}

		ciCheck := ghclient.CheckRunInfo{
			Name:          "Analyze (go)",
			Status:        "in_progress",
			WorkflowRunID: 100,
			WorkflowID:    789,
			WorkflowName:  "CodeQL",
			DetailsURL:    "https://github.com/test/test/actions/runs/100/job/1",
		}
		advSecCheck := ghclient.CheckRunInfo{
			Name:       "CodeQL",
			Status:     "in_progress",
			AppName:    "GitHub",
			DetailsURL: "https://github.com/test/test/runs/73263098935",
		}
		m.checkRuns = []ghclient.CheckRunInfo{ciCheck, advSecCheck}

		msg := WorkflowsDiscoveredMsg{
			NewRunIDToWorkflowID: map[int64]int64{},
			WorkflowIDsToFetch:   []int64{},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if _, ok := result.jobAverages["CodeQL"]; !ok {
			t.Error("jobAverages should have CodeQL alias from workflowAverages cache")
		}
		if result.jobAverages["CodeQL"] != 2*time.Minute {
			t.Errorf("jobAverages[CodeQL] = %v, want %v", result.jobAverages["CodeQL"], 2*time.Minute)
		}
		if result.advSecMatchWorkflow["CodeQL"] != 789 {
			t.Errorf("advSecMatchWorkflow[CodeQL] = %d, want 789", result.advSecMatchWorkflow["CodeQL"])
		}
	})

	t.Run("AdvSec alias created from workflowAverages in WorkflowsDiscoveredMsg handler", func(t *testing.T) {
		m := makeModel()
		m.avgFetchPending = true
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)
		m.pendingWorkflowFetch = map[int64]bool{}
		m.dispatchedWorkflowFetch = map[int64]bool{}
		m.fetchedWorkflowIDs = map[int64]bool{789: true}
		m.workflowAverages = map[int64]map[string]time.Duration{
			789: {"Analyze (go)": 2 * time.Minute},
		}
		m.jobAverages = map[string]time.Duration{"Analyze (go)": 2 * time.Minute}
		m.checkRuns = []ghclient.CheckRunInfo{
			{Name: "Analyze (go)", WorkflowRunID: 100, WorkflowID: 789, WorkflowName: "CodeQL", DetailsURL: "https://github.com/test/test/actions/runs/100/job/1"},
			{Name: "CodeQL", AppName: "GitHub", DetailsURL: "https://github.com/test/test/runs/73263098935"},
		}

		msg := WorkflowsDiscoveredMsg{
			NewRunIDToWorkflowID: map[int64]int64{100: 789},
			WorkflowIDsToFetch:   []int64{},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.jobAverages["CodeQL"] != 2*time.Minute {
			t.Errorf("jobAverages[CodeQL] = %v, want %v", result.jobAverages["CodeQL"], 2*time.Minute)
		}
		if result.advSecMatchWorkflow["CodeQL"] != 789 {
			t.Errorf("advSecMatchWorkflow[CodeQL] = %d, want 789", result.advSecMatchWorkflow["CodeQL"])
		}
	})

	t.Run("AdvSec alias not overwritten if already in jobAverages", func(t *testing.T) {
		m := makeModel()
		m.avgFetchPending = true
		m.avgFetchStartTime = time.Now().Add(-1 * time.Second)
		m.pendingWorkflowFetch = map[int64]bool{}
		m.dispatchedWorkflowFetch = map[int64]bool{}
		m.fetchedWorkflowIDs = map[int64]bool{789: true}
		m.workflowAverages = map[int64]map[string]time.Duration{
			789: {"Analyze (go)": 2 * time.Minute},
		}
		m.jobAverages = map[string]time.Duration{
			"Analyze (go)": 2 * time.Minute,
			"CodeQL":       3 * time.Minute,
		}
		m.checkRuns = []ghclient.CheckRunInfo{
			{Name: "Analyze (go)", WorkflowRunID: 100, WorkflowID: 789, WorkflowName: "CodeQL", DetailsURL: "https://github.com/test/test/actions/runs/100/job/1"},
			{Name: "CodeQL", AppName: "GitHub", DetailsURL: "https://github.com/test/test/runs/73263098935"},
		}

		msg := WorkflowsDiscoveredMsg{
			NewRunIDToWorkflowID: map[int64]int64{},
			WorkflowIDsToFetch:   []int64{},
		}
		model, _ := m.Update(msg)
		result := model.(Model)

		if result.jobAverages["CodeQL"] != 3*time.Minute {
			t.Errorf("jobAverages[CodeQL] = %v, want %v (should not overwrite existing)", result.jobAverages["CodeQL"], 3*time.Minute)
		}
	})
}

func TestPresumedAverages(t *testing.T) {
	dco := ghclient.CheckRunInfo{
		Name:       "DCO",
		AppName:    "DCO",
		Status:     "completed",
		Conclusion: "success",
		DetailsURL: "https://probot.github.io/apps/dco/",
	}
	build := ghclient.CheckRunInfo{
		Name:          "build",
		WorkflowRunID: 100,
		WorkflowID:    200,
		Status:        "in_progress",
		DetailsURL:    "https://github.com/o/r/actions/runs/100/job/1",
	}

	t.Run("handleChecksUpdate injects presumed DCO average", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.firstCheckSeenAt = time.Now().Add(-15 * time.Second)
		m.presumedAverages = map[string]time.Duration{"DCO": 1 * time.Second}

		msg := ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{dco, build},
			RateLimitRemaining: 5000,
		}
		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if result.jobAverages["DCO"] != 1*time.Second {
			t.Errorf("jobAverages[DCO] = %v, want 1s", result.jobAverages["DCO"])
		}
		if _, present := result.jobAverages["build"]; present {
			t.Errorf("jobAverages[build] should not be presumed-set, got %v", result.jobAverages["build"])
		}
	})

	t.Run("handleChecksUpdate does not overwrite real history", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.firstCheckSeenAt = time.Now().Add(-15 * time.Second)
		m.presumedAverages = map[string]time.Duration{"DCO": 1 * time.Second}
		m.jobAverages = map[string]time.Duration{"DCO": 5 * time.Second}

		msg := ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{dco},
			RateLimitRemaining: 5000,
		}
		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if result.jobAverages["DCO"] != 5*time.Second {
			t.Errorf("jobAverages[DCO] = %v, want 5s (real history should win)", result.jobAverages["DCO"])
		}
	})

	t.Run("handleChecksUpdate no-op when presumedAverages is nil", func(t *testing.T) {
		m := makeModel()
		m.rateLimitRemaining = 5000
		m.firstCheckSeenAt = time.Now().Add(-15 * time.Second)

		msg := ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{dco},
			RateLimitRemaining: 5000,
		}
		model, _ := m.handleChecksUpdate(msg)
		result := model.(*Model)

		if _, present := result.jobAverages["DCO"]; present {
			t.Errorf("jobAverages[DCO] should not be set with nil presumedAverages, got %v", result.jobAverages["DCO"])
		}
	})
}

func TestCopilotGateSatisfied(t *testing.T) {
	tests := []struct {
		name           string
		waitForCopilot bool
		pending        bool
		stale          bool
		maxWaitElapsed bool
		want           bool
	}{
		{name: "disabled", waitForCopilot: false, want: true},
		{name: "not pending", waitForCopilot: true, pending: false, want: true},
		{name: "pending and not stale", waitForCopilot: true, pending: true, stale: false, want: false},
		{name: "pending but stale", waitForCopilot: true, pending: true, stale: true, want: true},
		{name: "pending max wait elapsed", waitForCopilot: true, pending: true, maxWaitElapsed: true, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &Model{
				waitForCopilot: tt.waitForCopilot,
				copilotPending: tt.pending,
				copilotStale:   tt.stale,
			}
			if tt.maxWaitElapsed {
				m.copilotWaitStartTime = time.Now().Add(-200 * time.Second)
				m.copilotMaxWait = 180 * time.Second
			} else if tt.pending {
				m.copilotWaitStartTime = time.Now()
				m.copilotMaxWait = 180 * time.Second
			}
			if got := copilotGateSatisfied(m); got != tt.want {
				t.Errorf("copilotGateSatisfied() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHandleCopilotReview(t *testing.T) {
	completedChecks := []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}

	t.Run("approved review completes and can quit", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.checksComplete = true
		m.checkRuns = completedChecks

		model, _ := m.handleCopilotReview(CopilotReviewMsg{
			State: "approved",
		})
		result := model.(*Model)
		if result.copilotPending {
			t.Error("copilotPending should be false after approved review")
		}
		if !result.copilotReviewComplete {
			t.Error("copilotReviewComplete should be true after approved review")
		}
		if !result.copilotEvidenceSeen {
			t.Error("copilotEvidenceSeen should be true after an approved review (positive Copilot evidence)")
		}
		if !result.quitting {
			t.Error("should quit when checks complete and copilot approved")
		}
		if result.exitCode != 0 {
			t.Errorf("exitCode = %d, want 0", result.exitCode)
		}
	})

	t.Run("changes_requested sets exit code 1", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.checksComplete = true
		m.checkRuns = completedChecks

		model, _ := m.handleCopilotReview(CopilotReviewMsg{
			State: "changes_requested",
		})
		result := model.(*Model)
		if result.exitCode != 1 {
			t.Errorf("exitCode = %d, want 1 for changes_requested", result.exitCode)
		}
		if !result.quitting {
			t.Error("should quit when checks complete and copilot changes_requested")
		}
	})

	t.Run("pending review stays pending", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true

		model, _ := m.handleCopilotReview(CopilotReviewMsg{
			State:   "pending",
			Pending: true,
		})
		result := model.(*Model)
		if !result.copilotPending {
			t.Error("copilotPending should remain true")
		}
		if !result.copilotEvidenceSeen {
			t.Error("copilotEvidenceSeen should be true for a requested-but-not-submitted review (positive Copilot evidence)")
		}
		if result.quitting {
			t.Error("should not quit while copilot pending")
		}
	})

	t.Run("stale review does not block", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.checksComplete = true
		m.checkRuns = completedChecks

		model, _ := m.handleCopilotReview(CopilotReviewMsg{
			Stale:        true,
			NotRequested: true,
		})
		result := model.(*Model)
		if result.copilotPending {
			t.Error("copilotPending should be false after stale")
		}
		// A stale review still proves the PR uses Copilot, so it counts as
		// evidence for the row's visibility (issue #442).
		if !result.copilotEvidenceSeen {
			t.Error("copilotEvidenceSeen should be true after a stale review (a review exists on this PR)")
		}
		if !result.quitting {
			t.Error("should quit with stale review when checks complete")
		}
	})

	t.Run("not requested requires two consecutive", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true

		// First not-requested: should stay pending
		model, _ := m.handleCopilotReview(CopilotReviewMsg{
			NotRequested: true,
		})
		result := model.(*Model)
		if !result.copilotPending {
			t.Error("should stay pending after first not-requested")
		}
		if result.copilotNotReqStreak != 1 {
			t.Errorf("streak = %d, want 1", result.copilotNotReqStreak)
		}

		// Second not-requested: should complete
		model, _ = result.handleCopilotReview(CopilotReviewMsg{
			NotRequested: true,
		})
		result = model.(*Model)
		if result.copilotPending {
			t.Error("should not be pending after two consecutive not-requested")
		}
		if !result.copilotReviewComplete {
			t.Error("copilotReviewComplete should be true")
		}
		if result.copilotEvidenceSeen {
			t.Error("copilotEvidenceSeen must stay false on the not-requested path (no Copilot on this PR — the row stays hidden)")
		}
	})

	t.Run("real zero rate limit from a successful query is honored", func(t *testing.T) {
		// Concern #3: error paths return UnknownRateLimit, so a 0 reaching
		// the handler is a genuine exhausted quota from a successful query
		// (normalizeRateLimit preserves it) and must lower the model's
		// accounting — engaging backoff for the requests that follow,
		// consistent with handleRepoChecksUpdate/handleRepoRunsUpdate.
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.rateLimitRemaining = 5000
		m.fetchReceived = true

		model, _ := m.handleCopilotReview(CopilotReviewMsg{
			State:              "approved",
			RateLimitRemaining: 0,
		})
		result := model.(*Model)
		if result.rateLimitRemaining != 0 {
			t.Errorf("rateLimitRemaining = %d, want 0 (real exhausted quota is honored, not dropped)", result.rateLimitRemaining)
		}
	})

	t.Run("rate limit observations never raise the model's value", func(t *testing.T) {
		// Min-accumulation: a Copilot query observing a higher remaining
		// (e.g. quota reset between polls) must not lift the value the
		// check-runs poll already observed.
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.rateLimitRemaining = 200
		m.fetchReceived = true

		model, _ := m.handleCopilotReview(CopilotReviewMsg{
			State:              "approved",
			RateLimitRemaining: 4999,
		})
		result := model.(*Model)
		if result.rateLimitRemaining != 200 {
			t.Errorf("rateLimitRemaining = %d, want 200 (observations take the minimum)", result.rateLimitRemaining)
		}
	})

	t.Run("error stores error and stays pending", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true

		model, _ := m.handleCopilotReview(CopilotReviewMsg{
			Err: context.Canceled,
		})
		result := model.(*Model)
		if result.err == nil {
			t.Error("should store error")
		}
		if !result.copilotPending {
			t.Error("should stay pending on error")
		}
	})

	t.Run("cold start: PRInfoMsg arms gate, TickMsg fires first poll after initial delay", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotInitialDelay = 50 * time.Millisecond
		m.copilotPollInterval = 10 * time.Millisecond
		m.copilotMaxWait = 5 * time.Second
		m.prNumber = 42
		m.headSHA = "abc123"

		// PRInfoMsg should arm the gate (copilotPending=true), set
		// copilotWaitStartTime to now (max-wait measured from PR-info time),
		// and copilotPollStartTime to now + initialDelay, but NOT dispatch a
		// fetch. The gate must remain unsatisfied while pending and within
		// max-wait.
		model, _ := m.Update(PRInfoMsg{
			Number:  42,
			Title:   "test",
			HeadSHA: "abc123",
		})
		result := model.(Model)
		if !result.copilotPending {
			t.Fatal("copilotPending should be true after PRInfoMsg (gate armed)")
		}
		if result.copilotWaitStartTime.IsZero() {
			t.Fatal("copilotWaitStartTime should be set after PRInfoMsg")
		}
		if result.copilotPollStartTime.IsZero() {
			t.Fatal("copilotPollStartTime should be set after PRInfoMsg")
		}
		if !result.copilotPollStartTime.After(result.copilotWaitStartTime) {
			t.Error("copilotPollStartTime should be after copilotWaitStartTime (now + initialDelay vs now)")
		}
		if copilotGateSatisfied(&result) {
			t.Error("gate should not be satisfied while pending and within max-wait")
		}

		// Wait for the initial-delay window to elapse, then drive a TickMsg.
		// The tick should batch a copilot fetch in addition to the two
		// baseline cmds (fetchCheckRuns + tick). Margin is 150ms to avoid
		// flakes on loaded CI runners (10ms was too tight).
		time.Sleep(200 * time.Millisecond)
		_, cmd := result.Update(TickMsg(time.Now()))
		if n := countBatchedCmds(cmd); n < 3 {
			t.Errorf("TickMsg after initial delay should dispatch copilot fetch; got %d cmds (want >=3)", n)
		}
	})

	t.Run("cold start: TickMsg before initial delay does not poll copilot", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotInitialDelay = 1 * time.Hour // far in the future
		m.copilotPollInterval = 10 * time.Millisecond
		m.copilotMaxWait = 5 * time.Second
		m.prNumber = 42
		m.headSHA = "abc123"

		model, _ := m.Update(PRInfoMsg{
			Number:  42,
			Title:   "test",
			HeadSHA: "abc123",
		})
		result := model.(Model)
		if !result.copilotPending {
			t.Fatal("copilotPending should be true after PRInfoMsg")
		}

		// TickMsg immediately after PRInfoMsg: initial-delay window not
		// elapsed, so only the 2 baseline cmds (fetchCheckRuns + tick).
		_, cmd := result.Update(TickMsg(time.Now()))
		if n := countBatchedCmds(cmd); n != 2 {
			t.Errorf("TickMsg before initial delay should not poll copilot; got %d cmds (want 2)", n)
		}
	})
}

func TestTickMsg_CopilotTimeout(t *testing.T) {
	t.Run("max wait elapsed while pending stops polling and marks timed out", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.copilotState = "pending"
		m.copilotMaxWait = 100 * time.Millisecond
		m.copilotWaitStartTime = time.Now().Add(-200 * time.Millisecond)
		m.copilotPollStartTime = time.Now().Add(-100 * time.Millisecond) // past, so poll would otherwise fire
		// A poll has already fired (so the timeout isn't preempting the
		// not-requested resolution) and saw a real review request (evidence
		// seen) that never completed — the genuine "requested but never
		// submitted" case the timed-out row exists for (issue #442).
		m.copilotLastPoll = time.Now().Add(-20 * time.Second)
		m.copilotEvidenceSeen = true
		m.rateLimitRemaining = 5000
		m.fetchReceived = true

		model, cmd := m.Update(TickMsg(time.Now()))
		result := model.(Model)

		if result.copilotPending {
			t.Error("copilotPending should be false once max wait elapses")
		}
		if !result.copilotReviewComplete {
			t.Error("copilotReviewComplete should be true once max wait elapses")
		}
		if !result.copilotTimedOut {
			t.Error("copilotTimedOut should be true once max wait elapses with evidence")
		}
		if result.copilotState != "" {
			t.Errorf("copilotState = %q, want empty after timeout", result.copilotState)
		}
		// Only the 2 baseline cmds (fetchCheckRuns + tick) — no copilot fetch,
		// since copilotPending is cleared before the poll-dispatch check runs.
		if n := countBatchedCmds(cmd); n != 2 {
			t.Errorf("TickMsg after max wait elapsed should not poll copilot; got %d cmds (want 2)", n)
		}
	})

	t.Run("spent budget with no evidence resolves silently, not timed out", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.copilotMaxWait = 100 * time.Millisecond
		m.copilotWaitStartTime = time.Now().Add(-5 * time.Minute) // push-anchored budget already spent
		m.copilotPollStartTime = time.Now()
		m.copilotLastPoll = time.Time{} // no poll has fired yet
		m.rateLimitRemaining = 5000
		m.fetchReceived = true

		// First: a poll must still be dispatched so the not-requested rule
		// can resolve; the timeout does not preempt it on a healthy quota.
		_, cmd := m.Update(TickMsg(time.Now()))
		if n := countBatchedCmds(cmd); n != 3 {
			t.Errorf("first tick after spent budget should still dispatch a copilot poll; got %d cmds (want 3)", n)
		}

		// After polls ran but found nothing (no evidence), the timeout
		// resolves silently — no "giving up" row for a repo that doesn't
		// use Copilot (issue #442).
		m.copilotLastPoll = time.Now()
		model, _ := m.Update(TickMsg(time.Now()))
		result := model.(Model)
		if result.copilotPending {
			t.Error("copilotPending should be false once the timeout resolves")
		}
		if result.copilotTimedOut {
			t.Error("copilotTimedOut must NOT be set when Copilot was never seen on this PR")
		}
		if !result.copilotReviewComplete {
			t.Error("copilotReviewComplete should be true once the timeout resolves")
		}
	})

	t.Run("zero-value rate limit before first fetch does not fire the timeout", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.copilotMaxWait = 100 * time.Millisecond
		m.copilotWaitStartTime = time.Now().Add(-200 * time.Millisecond)
		m.copilotPollStartTime = time.Now().Add(-100 * time.Millisecond)
		m.copilotLastPoll = time.Time{}  // no poll has fired yet
		m.fetchReceived = false          // no successful response yet
		m.rateLimitRemaining = 0         // pre-first-fetch zero value

		model, _ := m.Update(TickMsg(time.Now()))
		result := model.(Model)

		// The rate-limit arm of the timeout disjunct must not treat the
		// zero-value default as a genuinely low quota: before the first
		// response arrives, no timeout — the gate stays pending so the
		// first real poll can run (mirrors the backoff gate's own
		// fetchReceived guard).
		if result.copilotTimedOut {
			t.Error("timeout must not fire on the pre-first-fetch zero rate limit")
		}
		if !result.copilotPending {
			t.Error("gate should stay pending before any poll or fetch response")
		}
	})

	t.Run("stale review is not re-marked timed out", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.copilotStale = true
		m.copilotMaxWait = 100 * time.Millisecond
		m.copilotWaitStartTime = time.Now().Add(-200 * time.Millisecond)
		m.rateLimitRemaining = 5000
		m.fetchReceived = true

		model, _ := m.Update(TickMsg(time.Now()))
		result := model.(Model)

		if result.copilotTimedOut {
			t.Error("a stale review should not also be marked timed out")
		}
	})

	t.Run("not yet elapsed leaves pending state untouched", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.copilotMaxWait = 5 * time.Second
		m.copilotWaitStartTime = time.Now()
		m.rateLimitRemaining = 5000
		m.fetchReceived = true

		model, _ := m.Update(TickMsg(time.Now()))
		result := model.(Model)

		if result.copilotTimedOut {
			t.Error("copilotTimedOut should be false before max wait elapses")
		}
		if !result.copilotPending {
			t.Error("copilotPending should remain true before max wait elapses")
		}
	})
}

// TestTickMsg_CopilotTimeoutUnderBackoff reproduces the issue #442 follow-up
// report: an enterprise host returned no usable rate limit, every tick took
// the rate-limit backoff early-return, and the copilot_max_wait timeout —
// which lived below that return — never fired. The TUI spun "Copilot review
// in progress…" indefinitely (192h elapsed in the wild). The timeout must
// fire regardless of backoff state, because it is a pure local state
// transition with no API cost.
func TestTickMsg_CopilotTimeoutUnderBackoff(t *testing.T) {
	t.Run("timeout fires even while in rate-limit backoff", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.copilotState = "pending"
		m.copilotMaxWait = 100 * time.Millisecond
		m.copilotWaitStartTime = time.Now().Add(-200 * time.Millisecond)
		m.copilotPollStartTime = time.Now().Add(-100 * time.Millisecond)
		m.copilotLastPoll = time.Time{}
		// A Copilot request was observed before the quota collapsed (evidence
		// seen) — the timed-out row's "giving up" is accurate for it.
		m.copilotEvidenceSeen = true
		// Backoff condition is met: a previous "successful" response
		// reported a critically low rate limit.
		m.rateLimitRemaining = 5
		m.fetchReceived = true

		model, cmd := m.Update(TickMsg(time.Now()))
		result := model.(Model)

		if !result.copilotTimedOut {
			t.Error("copilot_max_wait timeout must fire even during rate-limit backoff")
		}
		if result.copilotPending {
			t.Error("copilotPending should be cleared by the timeout even during backoff")
		}
		if !result.copilotReviewComplete {
			t.Error("copilotReviewComplete should be true after timeout under backoff")
		}
		// The backoff path returns only its delayed tick command.
		if cmd == nil {
			t.Fatal("expected a backoff tick command, got nil")
		}
		msg := cmd()
		if _, ok := msg.(TickMsg); !ok {
			t.Errorf("expected TickMsg from backoff path, got %T", msg)
		}
	})
}

// TestCopilotProbeMsg reproduces the issue #442 enterprise scenario end to
// end: the host capability probe returns "incapable" (no Copilot reviewer
// app on the host), which must disarm the gate, stop all copilot polling,
// and hide the row — no matter what state the gate was in.
func TestCopilotProbeMsg(t *testing.T) {
	t.Run("incapable host disarms an armed gate", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.copilotState = "pending"
		m.copilotWaitStartTime = time.Now()
		m.copilotPollStartTime = time.Now().Add(-1 * time.Second)

		model, _ := m.Update(CopilotProbeMsg{Capable: false})
		result := model.(Model)

		if result.copilotPending {
			t.Error("copilotPending should be false on an incapable host")
		}
		if !result.copilotReviewComplete {
			t.Error("copilotReviewComplete should be true on an incapable host")
		}
		if !result.copilotHostChecked || result.copilotHostCapable {
			t.Error("probe result should be recorded (checked=true, capable=false)")
		}
		if !result.copilotWaitStartTime.IsZero() {
			t.Error("copilotWaitStartTime should be reset so no row/status line renders")
		}
	})

	t.Run("capable host leaves armed gate untouched", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		waitStart := time.Now()
		m.copilotWaitStartTime = waitStart

		model, _ := m.Update(CopilotProbeMsg{Capable: true})
		result := model.(Model)

		if !result.copilotPending {
			t.Error("copilotPending should remain true on a capable host")
		}
		if !result.copilotHostChecked || !result.copilotHostCapable {
			t.Error("probe result should be recorded (checked=true, capable=true)")
		}
		if !result.copilotWaitStartTime.Equal(waitStart) {
			t.Errorf("copilotWaitStartTime should remain armed on a capable host, got %v want %v",
				result.copilotWaitStartTime, waitStart)
		}
	})

	t.Run("incapable host prevents PRInfoMsg from re-arming", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotHostChecked = true
		m.copilotHostCapable = false

		model, _ := m.Update(PRInfoMsg{
			Number:  1,
			Title:   "test",
			HeadSHA: "abc123",
		})
		result := model.(Model)

		if result.copilotPending {
			t.Error("PRInfoMsg must not arm the gate on a known-incapable host")
		}
		if !result.copilotWaitStartTime.IsZero() {
			t.Error("copilotWaitStartTime must stay zero on a known-incapable host")
		}
	})

	t.Run("incapable probe after checks complete quits immediately (probe/gate race)", func(t *testing.T) {
		// Review concern #2: the gate arms optimistically and the probe
		// disarms later. If checks finished while the probe was in flight,
		// the handleChecksUpdate quit block was suppressed by the pending
		// gate — the disarm must run the same completion check and quit
		// now, not wait for a next poll that will never fire.
		for _, tc := range []struct {
			name       string
			conclusion string
			wantExit   int
		}{
			{"success exits 0", "success", 0},
			{"failure exits 1", "failure", 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m := makeModel()
				m.waitForCopilot = true
				m.copilotPending = true // gate armed optimistically, probe in flight
				m.checkRuns = []ghclient.CheckRunInfo{{Status: "completed", Conclusion: tc.conclusion}}
				m.firstCheckSeenAt = time.Now().Add(-3 * time.Minute) // past startupGracePeriod
				m.peakCheckCount = 1
				m.rateLimitRemaining = 5000
				m.fetchReceived = true

				model, cmd := m.Update(CopilotProbeMsg{Capable: false})
				result := model.(Model)

				if result.copilotPending {
					t.Error("copilotPending should be false after the incapable probe")
				}
				if !result.checksComplete {
					t.Error("checksComplete should be set when checks had already finished at disarm")
				}
				if !result.quitting {
					t.Error("should quit when the probe disarms a gate that was the only exit blocker")
				}
				if result.exitCode != tc.wantExit {
					t.Errorf("exitCode = %d, want %d", result.exitCode, tc.wantExit)
				}
				if cmd == nil {
					t.Fatal("expected a tea.Quit command, got nil")
				}
				if _, ok := cmd().(tea.QuitMsg); !ok {
					t.Errorf("expected tea.QuitMsg, got %T", cmd())
				}
			})
		}
	})

	t.Run("incapable probe with checks still running does not quit", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.checkRuns = []ghclient.CheckRunInfo{{Status: "in_progress"}}
		m.firstCheckSeenAt = time.Now().Add(-3 * time.Minute)
		m.peakCheckCount = 1
		m.rateLimitRemaining = 5000
		m.fetchReceived = true

		model, cmd := m.Update(CopilotProbeMsg{Capable: false})
		result := model.(Model)

		if result.quitting {
			t.Error("must not quit when checks are still running; exit is governed by checks completion")
		}
		if result.copilotPending {
			t.Error("gate should still be disarmed on an incapable host")
		}
		if !result.copilotReviewComplete {
			t.Error("copilotReviewComplete should be set by the disarm")
		}
		if cmd != nil {
			t.Errorf("expected nil cmd, got %T", cmd())
		}
	})

	t.Run("incapable probe defers quit while averages fetches are pending", func(t *testing.T) {
		// Mirrors handleChecksUpdate: exitCode/checksComplete are set when
		// checks are done, but the actual quit waits for pending workflow
		// history fetches (the last JobAveragesPartialMsg finishes it).
		m := makeModel()
		m.waitForCopilot = true
		m.copilotPending = true
		m.checkRuns = []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}}
		m.firstCheckSeenAt = time.Now().Add(-3 * time.Minute)
		m.peakCheckCount = 1
		m.avgFetchPending = true
		m.pendingWorkflowFetch = map[int64]bool{456: true}
		m.rateLimitRemaining = 5000
		m.fetchReceived = true

		model, cmd := m.Update(CopilotProbeMsg{Capable: false})
		result := model.(Model)

		if !result.checksComplete {
			t.Error("checksComplete should be recorded when checks finished at disarm")
		}
		if result.quitting {
			t.Error("quit must be deferred while workflow history fetches are pending")
		}
		if cmd != nil {
			t.Errorf("expected nil cmd, got %T", cmd())
		}

		// The final fetch completion should finish the quit (the existing
		// JobAveragesPartialMsg handler's checksComplete path).
		model, _ = result.Update(JobAveragesPartialMsg{WorkflowID: 456, Averages: map[string]time.Duration{"build": time.Minute}})
		result = model.(Model)
		if !result.quitting {
			t.Error("the last averages fetch should complete the deferred quit")
		}
	})
}

// TestTickMsg_NoCopilotPollOnIncapableHost verifies the poll-dispatch
// condition excludes incapable hosts even when every other gate is open.
func TestTickMsg_NoCopilotPollOnIncapableHost(t *testing.T) {
	m := makeModel()
	m.waitForCopilot = true
	m.copilotPending = true
	m.copilotHostChecked = true
	m.copilotHostCapable = false
	m.rateLimitRemaining = 5000
	m.fetchReceived = true
	m.copilotPollStartTime = time.Now().Add(-30 * time.Second)
	m.copilotLastPoll = time.Time{}

	model, cmd := m.Update(TickMsg(time.Now()))
	result := model.(Model)
	if result.copilotTimedOut {
		t.Error("incapable host should not drive the timeout path (gate never armed)")
	}
	// Only the 2 baseline cmds (fetchCheckRuns + tick) — no copilot fetch.
	if n := countBatchedCmds(cmd); n != 2 {
		t.Errorf("incapable host should not dispatch copilot fetches; got %d cmds (want 2)", n)
	}
}

// countBatchedCmds executes a tea.Cmd and, if it returns a tea.BatchMsg,
// returns the number of batched commands. Returns 1 for a single (non-batch)
// command and 0 for nil.
func countBatchedCmds(cmd tea.Cmd) int {
	if cmd == nil {
		return 0
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		return len(batch)
	}
	return 1
}

func TestCopilotWaitAnchorReanchorsToCycleStart(t *testing.T) {
	t.Run("re-anchors wait/poll start to cycle start before first poll", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotInitialDelay = 15 * time.Second
		m.copilotMaxWait = 180 * time.Second

		// PRInfoMsg arms the gate with the time.Now() fallback.
		m.copilotPending = true
		m.copilotWaitStartTime = time.Now()
		m.copilotPollStartTime = time.Now().Add(m.copilotInitialDelay)

		// Recent cycle start (2s ago): inside the initial-delay window, so
		// the poll start re-anchors to cycle start + initial delay.
		cycleStart := time.Now().Add(-2 * time.Second)
		before := time.Now()
		model, _ := m.handleChecksUpdate(ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{{Status: "in_progress"}},
			CycleStartTime:     cycleStart,
			RateLimitRemaining: 5000,
		})
		result := model.(*Model)

		if !result.copilotWaitStartTime.Equal(cycleStart) {
			t.Errorf("copilotWaitStartTime = %v, want %v (real cycle start)", result.copilotWaitStartTime, cycleStart)
		}
		wantPollStart := cycleStart.Add(m.copilotInitialDelay)
		if !result.copilotPollStartTime.Equal(wantPollStart) {
			t.Errorf("copilotPollStartTime = %v, want %v", result.copilotPollStartTime, wantPollStart)
		}
		_ = before
	})

	t.Run("skips initial delay when cycle start predates it", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotInitialDelay = 15 * time.Second
		m.copilotMaxWait = 180 * time.Second

		m.copilotPending = true
		m.copilotWaitStartTime = time.Now()
		m.copilotPollStartTime = time.Now().Add(m.copilotInitialDelay)

		// Cycle started 5 minutes ago — already older than the 15s
		// initial-delay window. Any Copilot review request already exists
		// (or never will), so the first poll fires immediately instead of
		// waiting out the delay (issue #442). This is the attach-to-old-PR
		// case: without the skip, non-Copilot repos sit through the full
		// delay before the two-consecutive-not-requested rule can resolve.
		cycleStart := time.Now().Add(-5 * time.Minute)
		before := time.Now()
		model, _ := m.handleChecksUpdate(ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{{Status: "in_progress"}},
			CycleStartTime:     cycleStart,
			RateLimitRemaining: 5000,
		})
		result := model.(*Model)

		if !result.copilotWaitStartTime.Equal(cycleStart) {
			t.Errorf("copilotWaitStartTime = %v, want %v (real cycle start)", result.copilotWaitStartTime, cycleStart)
		}
		// Poll start is "now" (between before and after the update), not
		// cycleStart+delay.
		after := time.Now()
		if result.copilotPollStartTime.Before(before) || result.copilotPollStartTime.After(after) {
			t.Errorf("copilotPollStartTime = %v, want ~now (delay skipped for old cycle start)", result.copilotPollStartTime)
		}
	})

	t.Run("gate satisfied immediately when cycle start predates max-wait", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotInitialDelay = 15 * time.Second
		m.copilotMaxWait = 3 * time.Minute

		m.copilotPending = true
		m.copilotWaitStartTime = time.Now()
		m.copilotPollStartTime = time.Now().Add(m.copilotInitialDelay)

		// Cycle started 5 minutes ago — already older than the 3-minute
		// max-wait budget by the time gh-observer attached.
		cycleStart := time.Now().Add(-5 * time.Minute)
		model, _ := m.handleChecksUpdate(ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{{Status: "in_progress"}},
			CycleStartTime:     cycleStart,
			RateLimitRemaining: 5000,
		})
		result := model.(*Model)

		if !copilotGateSatisfied(result) {
			t.Error("copilotGateSatisfied should be true once the re-anchored wait start already exceeds copilot_max_wait")
		}
	})

	t.Run("does not re-anchor once a poll has already fired", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = true
		m.copilotInitialDelay = 15 * time.Second
		m.copilotMaxWait = 180 * time.Second

		fallbackWaitStart := time.Now()
		fallbackPollStart := fallbackWaitStart.Add(m.copilotInitialDelay)
		m.copilotPending = true
		m.copilotWaitStartTime = fallbackWaitStart
		m.copilotPollStartTime = fallbackPollStart
		m.copilotLastPoll = time.Now() // a Copilot poll has already gone out

		cycleStart := time.Now().Add(-5 * time.Minute)
		model, _ := m.handleChecksUpdate(ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{{Status: "in_progress"}},
			CycleStartTime:     cycleStart,
			RateLimitRemaining: 5000,
		})
		result := model.(*Model)

		if !result.copilotWaitStartTime.Equal(fallbackWaitStart) {
			t.Errorf("copilotWaitStartTime should stay at the fallback once polling has started, got %v, want %v",
				result.copilotWaitStartTime, fallbackWaitStart)
		}
		if !result.copilotPollStartTime.Equal(fallbackPollStart) {
			t.Errorf("copilotPollStartTime should stay at the fallback once polling has started, got %v, want %v",
				result.copilotPollStartTime, fallbackPollStart)
		}
	})

	t.Run("no-op when Copilot waiting is disabled", func(t *testing.T) {
		m := makeModel()
		m.waitForCopilot = false

		cycleStart := time.Now().Add(-5 * time.Minute)
		model, _ := m.handleChecksUpdate(ChecksUpdateMsg{
			CheckRuns:          []ghclient.CheckRunInfo{{Status: "in_progress"}},
			CycleStartTime:     cycleStart,
			RateLimitRemaining: 5000,
		})
		result := model.(*Model)

		if !result.copilotWaitStartTime.IsZero() {
			t.Errorf("copilotWaitStartTime should stay zero when Copilot waiting is disabled, got %v", result.copilotWaitStartTime)
		}
	})
}

func TestDetermineExitCode_Copilot(t *testing.T) {
	tests := []struct {
		name           string
		checks         []ghclient.CheckRunInfo
		copilotState   string
		waitForCopilot bool
		want           int
	}{
		{
			name:           "copilot changes_requested fails",
			checks:         []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}},
			copilotState:   "changes_requested",
			waitForCopilot: true,
			want:           1,
		},
		{
			name:           "copilot approved does not fail",
			checks:         []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}},
			copilotState:   "approved",
			waitForCopilot: true,
			want:           0,
		},
		{
			name:           "copilot disabled ignores state",
			checks:         []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "success"}},
			copilotState:   "changes_requested",
			waitForCopilot: false,
			want:           0,
		},
		{
			name:           "check failure takes precedence",
			checks:         []ghclient.CheckRunInfo{{Status: "completed", Conclusion: "failure"}},
			copilotState:   "approved",
			waitForCopilot: true,
			want:           1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := determineExitCode(tt.checks, tt.copilotState, tt.waitForCopilot)
			if got != tt.want {
				t.Errorf("determineExitCode() = %d, want %d", got, tt.want)
			}
		})
	}
}

// --- tea.Cmd constructor success paths (issue #530) ---
//
// fetchPRInfo and fetchCheckRuns build their clients from (token, host), so
// tests route a fake enterprise host at an httptest server via the
// GH_OBSERVER_API_URL override (ghclient.APIURLEnvOverride) — the same seam
// the runSnapshot tests in the root package use. REST routes arrive under
// /api/v3/ (go-github's enterprise URL layout); GraphQL at /graphql.

// fetchCmdHost is a fake enterprise host: never github.com (so the API URL
// override applies) and never a real hostname (so a test that forgets the
// override fails on connection, not on a real API call).
const fetchCmdHost = "ghe.example.com"

// TestFetchPRInfoCmdSuccess locks in the success path of the fetchPRInfo
// constructor: the emitted PRInfoMsg carries the PR number, title, and head
// SHA fetched over REST (the timing anchor deliberately does NOT ride this
// message — it arrives via ChecksUpdateMsg, issue #349).
func TestFetchPRInfoCmdSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/pulls/7") {
			t.Errorf("unexpected request to fake API: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"number": 7, "title": "Add widgets", "state": "open", "head": {"sha": "deadbeef"}}`))
	}))
	t.Cleanup(server.Close)
	t.Setenv(ghclient.APIURLEnvOverride, server.URL)

	cmd := fetchPRInfo(context.Background(), "test-token", fetchCmdHost, "owner", "repo", 7)
	msg := cmd()

	prMsg, ok := msg.(PRInfoMsg)
	if !ok {
		t.Fatalf("fetchPRInfo() emitted %T, want PRInfoMsg", msg)
	}
	if prMsg.Err != nil {
		t.Fatalf("PRInfoMsg.Err = %v, want nil", prMsg.Err)
	}
	if prMsg.Number != 7 {
		t.Errorf("PRInfoMsg.Number = %d, want 7", prMsg.Number)
	}
	if prMsg.Title != "Add widgets" {
		t.Errorf("PRInfoMsg.Title = %q, want %q", prMsg.Title, "Add widgets")
	}
	if prMsg.HeadSHA != "deadbeef" {
		t.Errorf("PRInfoMsg.HeadSHA = %q, want deadbeef", prMsg.HeadSHA)
	}
}

// TestFetchPRInfoCmdError covers the failure path: an unreachable API must
// surface as PRInfoMsg.Err, not as a panic or a zero-value success message.
func TestFetchPRInfoCmdError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Close() // unreachable from here on
	t.Setenv(ghclient.APIURLEnvOverride, server.URL)

	cmd := fetchPRInfo(context.Background(), "test-token", fetchCmdHost, "owner", "repo", 7)
	msg := cmd()

	prMsg, ok := msg.(PRInfoMsg)
	if !ok {
		t.Fatalf("fetchPRInfo() emitted %T, want PRInfoMsg", msg)
	}
	if prMsg.Err == nil {
		t.Error("PRInfoMsg.Err = nil, want the fetch error")
	}
}

// newGraphQLTestServer starts a fake GitHub API serving resp for GraphQL
// queries and failing loudly on any other route, asserting each query
// arrives as POST /graphql — the endpoint contract the
// GH_OBSERVER_API_URL override documents. The override is pointed at the
// server for the test's lifetime.
func newGraphQLTestServer(t *testing.T, resp string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "/graphql") || r.Method != http.MethodPost {
			t.Errorf("unexpected request to fake API: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(server.Close)
	t.Setenv(ghclient.APIURLEnvOverride, server.URL)
	return server
}

// fetchChecksGraphQL builds the GraphQL response the fetchCheckRuns cmd
// decodes: a head commit with pushedDate and one successful CheckRun
// context named "build", plus the PR createdAt. pushedDate/createdAt are
// the cycle-start anchor inputs (issue #518): the emitted ChecksUpdateMsg
// must carry max(pushedDate, createdAt) as CycleStartTime.
func fetchChecksGraphQL(t *testing.T, pushedAt, createdAt time.Time) string {
	t.Helper()
	commit := map[string]any{
		"pushedDate": pushedAt.UTC().Format(time.RFC3339),
		"statusCheckRollup": map[string]any{
			"contexts": map[string]any{
				"nodes": []any{map[string]any{
					"__typename":  "CheckRun",
					"name":        "build",
					"status":      "COMPLETED",
					"conclusion":  "SUCCESS",
					"startedAt":   time.Now().Add(-9 * time.Minute).UTC().Format(time.RFC3339),
					"completedAt": time.Now().Add(-8 * time.Minute).UTC().Format(time.RFC3339),
					"annotations": map[string]any{"nodes": []any{}},
					"checkSuite": map[string]any{
						"workflowRun": map[string]any{
							"databaseId": 111,
							"workflow":   map[string]any{"databaseId": 42, "name": "CI"},
						},
					},
				}},
				"pageInfo": map[string]any{"hasNextPage": false},
			},
		},
	}
	resp := map[string]any{
		"data": map[string]any{
			"repository": map[string]any{
				"pullRequest": map[string]any{
					"createdAt": createdAt.UTC().Format(time.RFC3339),
					"commits":   map[string]any{"nodes": []any{map[string]any{"commit": commit}}},
				},
			},
			"rateLimit": map[string]any{"limit": 5000, "remaining": 4999},
		},
	}
	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal GraphQL fixture: %v", err)
	}
	return string(b)
}

// TestFetchCheckRunsCmdSuccess locks in the success path of the
// fetchCheckRuns constructor: the emitted ChecksUpdateMsg carries the
// decoded check runs, the rate limit, and — the field #529 renamed —
// CycleStartTime, the later of the head push and the PR creation (issue
// #518).
func TestFetchCheckRunsCmdSuccess(t *testing.T) {
	t.Run("cycle start is the later of push and PR creation", func(t *testing.T) {
		// Fixture times are truncated to seconds: the anchor round-trips
		// through RFC3339, so sub-second precision would not survive.
		pushed := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
		created := time.Now().Add(-2 * time.Hour).Truncate(time.Second)

		newGraphQLTestServer(t, fetchChecksGraphQL(t, pushed, created))

		cmd := fetchCheckRuns(context.Background(), "test-token", fetchCmdHost, "owner", "repo", 7)
		msg := cmd()

		checksMsg, ok := msg.(ChecksUpdateMsg)
		if !ok {
			t.Fatalf("fetchCheckRuns() emitted %T, want ChecksUpdateMsg", msg)
		}
		if checksMsg.Err != nil {
			t.Fatalf("ChecksUpdateMsg.Err = %v, want nil", checksMsg.Err)
		}
		if !checksMsg.CycleStartTime.Equal(pushed) {
			t.Errorf("CycleStartTime = %v, want push time %v (push after creation: the later anchor wins, issue #518)", checksMsg.CycleStartTime, pushed)
		}
		assertFetchedChecks(t, checksMsg)
	})

	t.Run("PR creation clamps a stale push", func(t *testing.T) {
		// A push predating the PR (PR opened from an already-pushed
		// branch) must not drag the anchor into the past.
		pushed := time.Now().Add(-3 * time.Hour).Truncate(time.Second)
		created := time.Now().Add(-2 * time.Hour).Truncate(time.Second)

		newGraphQLTestServer(t, fetchChecksGraphQL(t, pushed, created))

		cmd := fetchCheckRuns(context.Background(), "test-token", fetchCmdHost, "owner", "repo", 7)
		msg := cmd()

		checksMsg, ok := msg.(ChecksUpdateMsg)
		if !ok {
			t.Fatalf("fetchCheckRuns() emitted %T, want ChecksUpdateMsg", msg)
		}
		if checksMsg.Err != nil {
			t.Fatalf("ChecksUpdateMsg.Err = %v, want nil", checksMsg.Err)
		}
		if !checksMsg.CycleStartTime.Equal(created) {
			t.Errorf("CycleStartTime = %v, want PR creation %v (creation clamps a push that predates the PR, issue #518)", checksMsg.CycleStartTime, created)
		}
	})
}

// assertFetchedChecks verifies the decoded ChecksUpdateMsg content beyond
// the anchor: the check-run fields (name, workflow, status/conclusion
// lowercased, workflow IDs) and the rate limit carried on the message.
func assertFetchedChecks(t *testing.T, msg ChecksUpdateMsg) {
	t.Helper()
	if len(msg.CheckRuns) != 1 {
		t.Fatalf("len(CheckRuns) = %d, want 1", len(msg.CheckRuns))
	}
	run := msg.CheckRuns[0]
	if run.Name != "build" {
		t.Errorf("CheckRuns[0].Name = %q, want build", run.Name)
	}
	if run.WorkflowName != "CI" {
		t.Errorf("CheckRuns[0].WorkflowName = %q, want CI", run.WorkflowName)
	}
	if run.Status != "completed" || run.Conclusion != "success" {
		t.Errorf("CheckRuns[0].Status/Conclusion = %q/%q, want completed/success (lowercased)", run.Status, run.Conclusion)
	}
	if run.WorkflowRunID != 111 || run.WorkflowID != 42 {
		t.Errorf("CheckRuns[0] IDs = %d/%d, want 111/42", run.WorkflowRunID, run.WorkflowID)
	}
	if run.StartedAt == nil || run.CompletedAt == nil {
		t.Errorf("CheckRuns[0] timestamps must be non-nil for a completed run: %+v", run)
	}
	if msg.RateLimitRemaining != 4999 {
		t.Errorf("RateLimitRemaining = %d, want 4999", msg.RateLimitRemaining)
	}
}

// TestFetchCheckRunsCmdError covers the failure path: an unreachable API
// must surface as ChecksUpdateMsg.Err.
func TestFetchCheckRunsCmdError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Close() // unreachable from here on
	t.Setenv(ghclient.APIURLEnvOverride, server.URL)

	cmd := fetchCheckRuns(context.Background(), "test-token", fetchCmdHost, "owner", "repo", 7)
	msg := cmd()

	checksMsg, ok := msg.(ChecksUpdateMsg)
	if !ok {
		t.Fatalf("fetchCheckRuns() emitted %T, want ChecksUpdateMsg", msg)
	}
	if checksMsg.Err == nil {
		t.Error("ChecksUpdateMsg.Err = nil, want the fetch error")
	}
}

func TestPresumedAveragesSortGate(t *testing.T) {
	// Claude review of PR #578, issue 1: presumed averages (DCO) land in
	// jobAverages on the first poll, but they must not activate
	// average-based ordering before real workflow history arrives — the
	// startup window keeps the pre-#574 elapsed ordering. Once real history
	// lands, presumed values participate like any other average.
	now := time.Now()
	names := func(checks []ghclient.CheckRunInfo) string {
		parts := make([]string, len(checks))
		for i, c := range checks {
			parts[i] = c.Name
		}
		return strings.Join(parts, ",")
	}
	// DCO is an external app check (off-site DetailsURL, no workflow IDs),
	// so ApplyPresumedAverages adopts the configured 1s for it. Elapsed
	// ordering would be build (30s) < DCO (4m) < unit (5m final).
	checks := []ghclient.CheckRunInfo{
		{Name: "DCO", AppName: "DCO", DetailsURL: "https://probot.github.io/apps/dco/",
			Status: "in_progress", StartedAt: ptrTime(now.Add(-4 * time.Minute))},
		{Name: "build", Status: "in_progress", StartedAt: ptrTime(now.Add(-30 * time.Second))},
		{Name: "unit", Status: "completed", StartedAt: ptrTime(now.Add(-10 * time.Minute)), CompletedAt: ptrTime(now.Add(-5 * time.Minute))},
	}

	m := makeModel()
	m.presumedAverages = map[string]time.Duration{"DCO": time.Second}

	// handleChecksUpdate has a pointer receiver and returns *Model (see the
	// value/pointer split note on Model.Update).
	updated, _ := m.handleChecksUpdate(ChecksUpdateMsg{CheckRuns: checks, RateLimitRemaining: 5000})
	result := updated.(*Model)

	// The presumed average was injected for the external DCO check (the
	// HistAvg column shows it)...
	if result.jobAverages["DCO"] != time.Second {
		t.Errorf("jobAverages[DCO] = %v, want presumed 1s", result.jobAverages["DCO"])
	}
	// ...but with no real history yet the sort stays elapsed-ascending:
	// presumed values alone must not open the average-based gate.
	if got := names(result.checkRuns); got != "build,DCO,unit" {
		t.Errorf("startup order = %q, want %q", got, "build,DCO,unit")
	}

	// Real history arrives for build; workflowAverages becomes non-empty
	// and the sort keys on averages — including DCO's presumed 1s. The
	// partial message is handled inline in update(), which returns Model
	// by value.
	model2, _ := result.Update(JobAveragesPartialMsg{
		WorkflowID: 456,
		Averages:   map[string]time.Duration{"build": 2 * time.Minute},
	})
	result2 := model2.(Model)

	if got := names(result2.checkRuns); got != "DCO,build,unit" {
		t.Errorf("post-history order = %q, want %q", got, "DCO,build,unit")
	}
}
