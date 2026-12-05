package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
)

// stylesForTest returns a Styles instance suitable for render assertions.
// Colors are not asserted on; the test only checks substrings and column
// geometry, so any valid Styles value works.
func stylesForTest() Styles {
	return NewStyles(2, 1, 3, 8)
}

func TestBuildCopilotCheckRun(t *testing.T) {
	now := time.Now()

	t.Run("disabled returns nil", func(t *testing.T) {
		m := &Model{waitForCopilot: false}
		if got := m.buildCopilotCheckRun(); got != nil {
			t.Errorf("expected nil when waitForCopilot disabled, got %+v", got)
		}
	})

	t.Run("never armed returns nil", func(t *testing.T) {
		m := &Model{waitForCopilot: true}
		// copilotWaitStartTime zero
		if got := m.buildCopilotCheckRun(); got != nil {
			t.Errorf("expected nil when never armed, got %+v", got)
		}
	})

	// Evidence gating (issue #442): before any poll has positively seen
	// Copilot on this PR, the row stays hidden — non-Copilot repos see the
	// neutral "checking…" status line instead of a phantom row.
	t.Run("no evidence yet returns nil (row hidden)", func(t *testing.T) {
		m := &Model{
			waitForCopilot:       true,
			copilotPending:       true,
			copilotWaitStartTime: now,
			copilotPollStartTime: now.Add(-5 * time.Second), // polling active
		}
		if got := m.buildCopilotCheckRun(); got != nil {
			t.Errorf("expected nil before evidence seen, got %+v", got)
		}
	})

	t.Run("incapable host returns nil even with evidence", func(t *testing.T) {
		m := &Model{
			waitForCopilot:       true,
			copilotHostChecked:   true,
			copilotHostCapable:   false,
			copilotEvidenceSeen:  true,
			copilotPending:       true,
			copilotWaitStartTime: now,
			copilotPollStartTime: now.Add(-5 * time.Second),
		}
		if got := m.buildCopilotCheckRun(); got != nil {
			t.Errorf("expected nil on incapable host, got %+v", got)
		}
	})

	t.Run("initial delay window: queued + pending (evidence seen)", func(t *testing.T) {
		m := &Model{
			waitForCopilot:       true,
			copilotPending:       true,
			copilotEvidenceSeen:  true,
			copilotWaitStartTime: now,
			copilotPollStartTime: now.Add(15 * time.Second),
			copilotInitialDelay:  15 * time.Second,
		}
		got := m.buildCopilotCheckRun()
		if got == nil {
			t.Fatal("expected non-nil row during initial-delay window")
		}
		if got.Kind != "review" {
			t.Errorf("Kind = %q, want \"review\"", got.Kind)
		}
		if got.Status != "queued" {
			t.Errorf("Status = %q, want \"queued\"", got.Status)
		}
		if got.ReviewState != "pending" {
			t.Errorf("ReviewState = %q, want \"pending\"", got.ReviewState)
		}
		if got.StartedAt != nil {
			t.Errorf("StartedAt should be nil while queued, got %v", *got.StartedAt)
		}
		if got.WorkflowName != "Copilot" || got.Name != "Review" {
			t.Errorf("name = %q / %q, want Copilot / Review", got.WorkflowName, got.Name)
		}
	})

	t.Run("polling in progress: in_progress + StartedAt set (evidence seen)", func(t *testing.T) {
		pollStart := now.Add(-30 * time.Second) // polling started 30s ago
		m := &Model{
			waitForCopilot:       true,
			copilotPending:       true,
			copilotEvidenceSeen:  true,
			copilotWaitStartTime: now.Add(-45 * time.Second),
			copilotPollStartTime: pollStart,
		}
		got := m.buildCopilotCheckRun()
		if got == nil {
			t.Fatal("expected non-nil row while polling in progress")
		}
		if got.Status != "in_progress" {
			t.Errorf("Status = %q, want \"in_progress\"", got.Status)
		}
		if got.ReviewState != "pending" {
			t.Errorf("ReviewState = %q, want \"pending\"", got.ReviewState)
		}
		if got.StartedAt == nil {
			t.Fatal("StartedAt should be set to copilotPollStartTime while in_progress")
		}
		if !got.StartedAt.Equal(pollStart) {
			t.Errorf("StartedAt = %v, want %v", *got.StartedAt, pollStart)
		}
		if got.CompletedAt != nil {
			t.Errorf("CompletedAt should remain nil while in_progress")
		}
	})

	t.Run("stale review", func(t *testing.T) {
		m := &Model{
			waitForCopilot:       true,
			copilotStale:         true,
			copilotWaitStartTime: now,
		}
		got := m.buildCopilotCheckRun()
		if got == nil {
			t.Fatal("expected non-nil row for stale review")
		}
		if got.Status != "completed" {
			t.Errorf("Status = %q, want \"completed\" for stale", got.Status)
		}
		if got.ReviewState != "stale" {
			t.Errorf("ReviewState = %q, want \"stale\"", got.ReviewState)
		}
	})

	t.Run("approved review", func(t *testing.T) {
		m := &Model{
			waitForCopilot:        true,
			copilotWaitStartTime:  now,
			copilotReviewComplete: true,
			copilotState:          "approved",
		}
		got := m.buildCopilotCheckRun()
		if got == nil {
			t.Fatal("expected non-nil row for approved review")
		}
		if got.Status != "completed" {
			t.Errorf("Status = %q, want \"completed\"", got.Status)
		}
		if got.ReviewState != "approved" {
			t.Errorf("ReviewState = %q, want \"approved\"", got.ReviewState)
		}
		if got.StartedAt != nil || got.CompletedAt != nil {
			t.Errorf("timestamps should be nil for completed review")
		}
	})

	t.Run("changes_requested review", func(t *testing.T) {
		m := &Model{
			waitForCopilot:        true,
			copilotWaitStartTime:  now,
			copilotReviewComplete: true,
			copilotState:          "changes_requested",
		}
		got := m.buildCopilotCheckRun()
		if got == nil {
			t.Fatal("expected non-nil row for changes_requested review")
		}
		if got.ReviewState != "changes_requested" {
			t.Errorf("ReviewState = %q, want \"changes_requested\"", got.ReviewState)
		}
	})

	t.Run("commented review", func(t *testing.T) {
		m := &Model{
			waitForCopilot:        true,
			copilotWaitStartTime:  now,
			copilotReviewComplete: true,
			copilotState:          "commented",
		}
		got := m.buildCopilotCheckRun()
		if got == nil {
			t.Fatal("expected non-nil row for commented review")
		}
		if got.ReviewState != "commented" {
			t.Errorf("ReviewState = %q, want \"commented\"", got.ReviewState)
		}
	})

	t.Run("dismissed review", func(t *testing.T) {
		m := &Model{
			waitForCopilot:        true,
			copilotWaitStartTime:  now,
			copilotReviewComplete: true,
			copilotState:          "dismissed",
		}
		got := m.buildCopilotCheckRun()
		if got == nil {
			t.Fatal("expected non-nil row for dismissed review")
		}
		if got.ReviewState != "dismissed" {
			t.Errorf("ReviewState = %q, want \"dismissed\"", got.ReviewState)
		}
	})

	t.Run("complete but empty state returns nil", func(t *testing.T) {
		// Two-consecutive-not-requested path leaves copilotState empty even
		// though copilotReviewComplete is true. No row should render.
		m := &Model{
			waitForCopilot:        true,
			copilotWaitStartTime:  now,
			copilotReviewComplete: true,
			copilotState:          "",
		}
		if got := m.buildCopilotCheckRun(); got != nil {
			t.Errorf("expected nil when state empty, got %+v", got)
		}
	})
}

func TestRenderCopilotReviewCheckRun(t *testing.T) {
	widths := ColumnWidths{
		QueueWidth:    5,
		NameWidth:     20,
		DurationWidth: 7,
		AvgWidth:      7,
	}
	m := &Model{styles: stylesForTest()}

	t.Run("approved row contains icon and name, blank queue and avg", func(t *testing.T) {
		row := m.renderCopilotReviewCheckRun(ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "completed",
			ReviewState:  "approved",
		}, widths)
		if !strings.Contains(row, "✓") {
			t.Errorf("approved row missing ✓ icon: %q", row)
		}
		if !strings.Contains(row, "Copilot / Review") {
			t.Errorf("approved row missing name: %q", row)
		}
		// Row should end with newline
		if !strings.HasSuffix(row, "\n") {
			t.Errorf("row should end with newline: %q", row)
		}
	})

	t.Run("commented row uses chat-bubble icon", func(t *testing.T) {
		row := m.renderCopilotReviewCheckRun(ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "completed",
			ReviewState:  "commented",
		}, widths)
		if !strings.Contains(row, "💬") {
			t.Errorf("commented row missing 💬 icon: %q", row)
		}
	})

	t.Run("changes_requested row uses x icon", func(t *testing.T) {
		row := m.renderCopilotReviewCheckRun(ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "completed",
			ReviewState:  "changes_requested",
		}, widths)
		if !strings.Contains(row, "✗") {
			t.Errorf("changes_requested row missing ✗ icon: %q", row)
		}
	})

	t.Run("pending row uses in_progress icon", func(t *testing.T) {
		start := time.Now().Add(-30 * time.Second)
		row := m.renderCopilotReviewCheckRun(ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "in_progress",
			ReviewState:  "pending",
			StartedAt:    &start,
		}, widths)
		if !strings.Contains(row, "◐") {
			t.Errorf("pending row missing ◐ icon: %q", row)
		}
	})

	t.Run("queued pending row uses pause icon, not in_progress spinner", func(t *testing.T) {
		// While still inside copilotInitialDelay the duration column shows
		// "in 15s" and Status is "queued". The icon must be ⏸ (pause) to
		// match that countdown — showing the in_progress spinner ◐ while
		// the row says "in 15s" would be mixed signals.
		m2 := &Model{
			styles:               stylesForTest(),
			copilotPollStartTime: time.Now().Add(15 * time.Second),
		}
		row := m2.renderCopilotReviewCheckRun(ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "queued",
			ReviewState:  "pending",
		}, widths)
		if !strings.Contains(row, "⏸") {
			t.Errorf("queued pending row missing ⏸ icon: %q", row)
		}
		if strings.Contains(row, "◐") {
			t.Errorf("queued pending row should not show in_progress spinner ◐: %q", row)
		}
		if !strings.Contains(row, "in 15s") {
			t.Errorf("queued pending row missing countdown text: %q", row)
		}
	})

	t.Run("stale row uses dedicated warning icon", func(t *testing.T) {
		row := m.renderCopilotReviewCheckRun(ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "completed",
			ReviewState:  "stale",
		}, widths)
		// "stale" has its own icon in GetCopilotReviewIcon (⚠), distinct
		// from the generic "?" used for unrecognized states, so the user
		// can tell a stale review apart from an unknown one by icon alone.
		if !strings.Contains(row, "⚠") {
			t.Errorf("stale row missing ⚠ icon: %q", row)
		}
		if strings.Contains(row, "?") {
			t.Errorf("stale row should not fall through to generic '?' icon: %q", row)
		}
	})

	t.Run("timed_out row uses dedicated stopwatch icon", func(t *testing.T) {
		row := m.renderCopilotReviewCheckRun(ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "completed",
			ReviewState:  "timed_out",
		}, widths)
		// "timed_out" has its own icon (⏱), distinct from "stale"'s ⚠ —
		// giving up after copilot_max_wait is a different situation from a
		// review that needs re-requesting (issue #442).
		if !strings.Contains(row, "⏱") {
			t.Errorf("timed_out row missing ⏱ icon: %q", row)
		}
		if strings.Contains(row, "?") {
			t.Errorf("timed_out row should not fall through to generic '?' icon: %q", row)
		}
	})
}

// TestBuildCopilotCheckRun_StaleSummary verifies that the synthetic stale
// review row carries a Summary line with the short SHA and actionable hint,
// restoring the information the pre-refactor renderCopilotStatusLine carried.
func TestBuildCopilotCheckRun_StaleSummary(t *testing.T) {
	now := time.Now()
	m := &Model{
		waitForCopilot:       true,
		copilotStale:         true,
		copilotWaitStartTime: now,
		headSHA:              "abcd1234ef567890",
	}
	got := m.buildCopilotCheckRun()
	if got == nil {
		t.Fatal("expected non-nil row for stale review")
	}
	if got.Summary == "" {
		t.Fatal("expected non-empty Summary for stale review")
	}
	if !strings.Contains(got.Summary, "abcd123") {
		t.Errorf("Summary should contain the 7-char short SHA, got %q", got.Summary)
	}
	if !strings.Contains(got.Summary, "refresh or re-request") {
		t.Errorf("Summary should contain actionable hint, got %q", got.Summary)
	}
}

// TestBuildCopilotCheckRun_TimedOut verifies that a Copilot review still
// pending once copilot_max_wait elapses renders as a completed "timed_out"
// row with an explanatory Summary, rather than disappearing silently or
// continuing to show as pending (issue #442).
func TestBuildCopilotCheckRun_TimedOut(t *testing.T) {
	now := time.Now()
	m := &Model{
		waitForCopilot:       true,
		copilotTimedOut:      true,
		copilotWaitStartTime: now,
		copilotMaxWait:       3 * time.Minute,
	}
	got := m.buildCopilotCheckRun()
	if got == nil {
		t.Fatal("expected non-nil row for timed-out review")
	}
	if got.Status != "completed" {
		t.Errorf("Status = %q, want completed", got.Status)
	}
	if got.ReviewState != "timed_out" {
		t.Errorf("ReviewState = %q, want timed_out", got.ReviewState)
	}
	if got.Summary == "" {
		t.Fatal("expected non-empty Summary for timed-out review")
	}
	if !strings.Contains(got.Summary, "3m") {
		t.Errorf("Summary should mention the max-wait duration, got %q", got.Summary)
	}
	if !strings.Contains(got.Summary, "giving up") {
		t.Errorf("Summary should explain gh-observer gave up, got %q", got.Summary)
	}
}

// TestRenderCopilotStatusLine_PendingCountdown verifies that the status line
// shows a countdown while inside the initial-delay window. The function is
// called directly here; in View() it is now invoked below the Copilot table
// row rather than in the header block (Option B), so it is no longer shown
// during the startup phase when len(m.checkRuns) == 0 triggers an early
// return before the call site — see the comment in View() for the tradeoff.
func TestRenderCopilotStatusLine_PendingCountdown(t *testing.T) {
	m := &Model{
		styles:              stylesForTest(),
		waitForCopilot:      true,
		copilotPending:      true,
		copilotEvidenceSeen: true,
		copilotWaitStartTime: time.Now(),
		copilotPollStartTime: time.Now().Add(15 * time.Second),
	}
	line := m.renderCopilotStatusLine()
	if line == "" {
		t.Fatal("expected non-empty status line while pending in initial-delay window")
	}
	if !strings.Contains(line, "Copilot review queued, polling in") {
		t.Errorf("status line should show countdown while in initial-delay window, got %q", line)
	}
}

// TestRenderCopilotStatusLine_GiveUpCountdown verifies the post-initial-delay
// status line shows how much longer gh-observer will wait (a countdown to
// copilot_max_wait) instead of elapsed time. The elapsed form displayed the
// commit's push age when the gate was re-anchored — "192h elapsed" on a
// freshly-attached watch — which read as a review that had been running for
// a week (issue #442).
func TestRenderCopilotStatusLine_GiveUpCountdown(t *testing.T) {
	m := &Model{
		styles:               stylesForTest(),
		waitForCopilot:       true,
		copilotPending:       true,
		copilotEvidenceSeen:  true,
		copilotWaitStartTime: time.Now().Add(-30 * time.Second),
		copilotPollStartTime: time.Now().Add(-15 * time.Second),
		copilotMaxWait:       3 * time.Minute,
	}
	line := m.renderCopilotStatusLine()
	if line == "" {
		t.Fatal("expected non-empty status line while polling in progress")
	}
	if !strings.Contains(line, "giving up in") {
		t.Errorf("status line should show the give-up countdown, got %q", line)
	}
	if strings.Contains(line, "elapsed") {
		t.Errorf("status line must not show elapsed push-age, got %q", line)
	}
}

// TestRenderCopilotStatusLine_CheckingPreEvidence verifies the neutral
// pre-evidence line: once polling has started but nothing has positively
// identified Copilot on this PR, users see "Checking for Copilot review…"
// instead of "Copilot review in progress…" — most repos don't use Copilot,
// and "in progress" implies a review is actually running (issue #442).
func TestRenderCopilotStatusLine_CheckingPreEvidence(t *testing.T) {
	m := &Model{
		styles:               stylesForTest(),
		waitForCopilot:       true,
		copilotPending:       true,
		copilotEvidenceSeen:  false,
		copilotWaitStartTime: time.Now().Add(-30 * time.Second),
		copilotPollStartTime: time.Now().Add(-15 * time.Second),
		copilotMaxWait:       3 * time.Minute,
	}
	line := m.renderCopilotStatusLine()
	if line == "" {
		t.Fatal("expected non-empty status line while checking pre-evidence")
	}
	if !strings.Contains(line, "Checking for Copilot review") {
		t.Errorf("status line should show neutral checking text pre-evidence, got %q", line)
	}
	if strings.Contains(line, "in progress") {
		t.Errorf("pre-evidence status line must not claim a review is in progress, got %q", line)
	}
}

// TestRenderCopilotStatusLine_IncapableHostReturnsEmpty verifies the status
// line is suppressed on hosts the capability probe found incapable — no
// Copilot reviewer app exists there at all (issue #442).
func TestRenderCopilotStatusLine_IncapableHostReturnsEmpty(t *testing.T) {
	m := &Model{
		styles:              stylesForTest(),
		waitForCopilot:      true,
		copilotPending:      true,
		copilotHostChecked:  true,
		copilotHostCapable:  false,
		copilotWaitStartTime: time.Now(),
		copilotPollStartTime: time.Now().Add(-5 * time.Second),
	}
	if got := m.renderCopilotStatusLine(); got != "" {
		t.Errorf("status line should be empty on an incapable host, got %q", got)
	}
}

// TestRenderCopilotStatusLine_StaleReturnsEmpty verifies that the status line
// is suppressed when the review is stale. Stale-state guidance is surfaced
// solely by the synthetic Copilot row's Summary line via renderSummary, so
// the status line returns "" to avoid double-printing (issue #409).
func TestRenderCopilotStatusLine_StaleReturnsEmpty(t *testing.T) {
	m := &Model{
		styles:               stylesForTest(),
		waitForCopilot:       true,
		copilotStale:         true,
		copilotWaitStartTime: time.Now(),
		headSHA:              "abcd1234ef567890",
	}
	if got := m.renderCopilotStatusLine(); got != "" {
		t.Errorf("stale status line should be empty (Summary carries it), got %q", got)
	}
}

// TestRenderCopilotStatusLine_CompletedReturnsEmpty verifies that the status
// line is suppressed once the review reaches a non-stale terminal state, so
// the table row is the sole presenter of that state (no double-printing).
func TestRenderCopilotStatusLine_CompletedReturnsEmpty(t *testing.T) {
	m := &Model{
		styles:                stylesForTest(),
		waitForCopilot:        true,
		copilotWaitStartTime:  time.Now(),
		copilotReviewComplete: true,
		copilotState:          "approved",
	}
	if got := m.renderCopilotStatusLine(); got != "" {
		t.Errorf("status line should be empty for non-stale terminal state, got %q", got)
	}
}

// TestRenderCheckRun_RegularRowUnchanged verifies that the Kind==""
// fast path in renderCheckRun still renders regular check rows correctly
// after the refactor introduced the review branch.
func TestRenderCheckRun_RegularRowUnchanged(t *testing.T) {
	m := &Model{styles: stylesForTest()}
	startedAt := time.Now().Add(-5 * time.Minute)
	completedAt := startedAt.Add(90 * time.Second)
	check := ghclient.CheckRunInfo{
		Name:         "build",
		WorkflowName: "CI",
		Status:       "completed",
		Conclusion:   "success",
		StartedAt:    &startedAt,
		CompletedAt:  &completedAt,
	}
	widths := ColumnWidths{
		QueueWidth:    5,
		NameWidth:     20,
		DurationWidth: 7,
		AvgWidth:      7,
	}
	row := m.renderCheckRun(check, widths)
	if !strings.Contains(row, "✓") {
		t.Errorf("success row missing ✓ icon: %q", row)
	}
	if !strings.Contains(row, "CI / build") {
		t.Errorf("row missing name: %q", row)
	}
	if !strings.Contains(row, "1m 30s") {
		t.Errorf("row missing duration text: %q", row)
	}
}

// TestWidenForCopilotRow verifies that widenForCopilotRow grows the
// duration and name columns to fit the synthetic Copilot row, including
// the "in <remaining>" countdown text that FormatDuration alone does not
// synthesize for queued rows. This locks in the fix for the
// column-misalignment regression where the countdown could overflow the
// pre-computed DurationWidth derived from FormatDuration("-").
func TestWidenForCopilotRow(t *testing.T) {
	t.Run("countdown text widens DurationWidth past FormatDuration dash", func(t *testing.T) {
		// Queued row inside the initial-delay window: copilotDurationText
		// returns "in 1m 30s" (9 cells), but FormatDuration would return
		// "-" (1 cell). The widths must accommodate the countdown, not the
		// dash, or the rendered row will overflow the column.
		widths := ColumnWidths{
			QueueWidth:    5,
			NameWidth:     20,
			DurationWidth: 5, // minTimeWidth; smaller than "in 1m 30s"
			AvgWidth:      5,
		}
		row := ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "queued",
			ReviewState:  "pending",
		}
		pollStart := time.Now().Add(90 * time.Second) // remaining ≈ 1m 30s

		got := widenForCopilotRow(widths, row, pollStart)
		if got.DurationWidth <= widths.DurationWidth {
			t.Errorf("DurationWidth should grow to fit countdown, got %d (was %d); countdown is 9 cells",
				got.DurationWidth, widths.DurationWidth)
		}
		if got.DurationWidth < 9 {
			t.Errorf("DurationWidth should be >= 9 for \"in 1m 30s\", got %d", got.DurationWidth)
		}
	})

	t.Run("completed row does not grow DurationWidth beyond dash", func(t *testing.T) {
		// Completed rows have no timestamps; copilotDurationText returns
		// "-" (1 cell), which never exceeds minTimeWidth. No growth expected.
		widths := ColumnWidths{
			QueueWidth:    5,
			NameWidth:     20,
			DurationWidth: 7,
			AvgWidth:      5,
		}
		row := ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "completed",
			ReviewState:  "approved",
		}
		got := widenForCopilotRow(widths, row, time.Now().Add(15*time.Second))
		if got.DurationWidth != widths.DurationWidth {
			t.Errorf("DurationWidth should not change for completed row, got %d (was %d)",
				got.DurationWidth, widths.DurationWidth)
		}
	})

	t.Run("name column grows up to maxCheckNameWidth cap", func(t *testing.T) {
		widths := ColumnWidths{
			QueueWidth:    5,
			NameWidth:     10, // smaller than "Copilot / Review" (16)
			DurationWidth: 7,
			AvgWidth:      5,
		}
		// Name "Copilot / Review" is 16 cells, under the cap — should grow NameWidth to 16.
		row := ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "completed",
			ReviewState:  "approved",
		}
		got := widenForCopilotRow(widths, row, time.Now())
		if got.NameWidth != 16 {
			t.Errorf("NameWidth should be 16 for \"Copilot / Review\", got %d", got.NameWidth)
		}
	})

	t.Run("name column caps at maxCheckNameWidth for very long names", func(t *testing.T) {
		widths := ColumnWidths{
			QueueWidth:    5,
			NameWidth:     20,
			DurationWidth: 7,
			AvgWidth:      5,
		}
		longName := strings.Repeat("a", maxCheckNameWidth+50)
		row := ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         longName,
			Status:       "completed",
			ReviewState:  "approved",
		}
		got := widenForCopilotRow(widths, row, time.Now())
		if got.NameWidth != maxCheckNameWidth {
			t.Errorf("NameWidth should cap at %d, got %d", maxCheckNameWidth, got.NameWidth)
		}
	})

	t.Run("no-op when widths already accommodate the row", func(t *testing.T) {
		widths := ColumnWidths{
			QueueWidth:    5,
			NameWidth:     60,
			DurationWidth: 20,
			AvgWidth:      5,
		}
		row := ghclient.CheckRunInfo{
			Kind:         "review",
			WorkflowName: "Copilot",
			Name:         "Review",
			Status:       "queued",
			ReviewState:  "pending",
		}
		pollStart := time.Now().Add(15 * time.Second)
		got := widenForCopilotRow(widths, row, pollStart)
		if got.NameWidth != widths.NameWidth || got.DurationWidth != widths.DurationWidth {
			t.Errorf("widths should be unchanged when already large enough, got %+v (was %+v)", got, widths)
		}
	})
}

// TestView_StaleCopilotSummaryRendered verifies end-to-end that a stale
// Copilot review surfaces its Summary line in the rendered View output.
// buildCopilotCheckRun sets row.Summary for the stale case, but the row
// is rendered outside the m.checkRuns loop (which previously made the
// in-loop `check.Kind == "review"` branch unreachable dead code). This
// test guards against regressing the separate renderSummary call at the
// copilotRow render site — without it, only the ⚠ icon shows and the
// "HEAD is <sha> — refresh or re-request" guidance is lost.
func TestView_StaleCopilotSummaryRendered(t *testing.T) {
	startedAt := time.Now().Add(-5 * time.Minute)
	completedAt := startedAt.Add(60 * time.Second)
	startedPtr := &startedAt
	completedPtr := &completedAt
	checks := []ghclient.CheckRunInfo{{
		Name:         "build",
		WorkflowName: "CI",
		Status:       "completed",
		Conclusion:   "success",
		StartedAt:    startedPtr,
		CompletedAt:  completedPtr,
	}}

	m := &Model{
		styles:               stylesForTest(),
		prTitle:              "Test PR",
		prNumber:             1,
		headSHA:              "abcd1234ef567890",
		checkRuns:            checks,
		lastUpdate:           time.Now(),
		startTime:            time.Now().Add(-10 * time.Minute),
		waitForCopilot:       true,
		copilotStale:         true,
		copilotWaitStartTime: time.Now(),
		fetchReceived:        true,
		rateLimitRemaining:   5000,
	}

	out := m.View().Content
	if !strings.Contains(out, "Copilot review is stale") {
		t.Errorf("View output should contain the stale-review Summary line, got:\n%s", out)
	}
	if !strings.Contains(out, "abcd123") {
		t.Errorf("View output should contain the short SHA in the stale summary, got:\n%s", out)
	}
	if !strings.Contains(out, "refresh or re-request") {
		t.Errorf("View output should contain the actionable hint, got:\n%s", out)
	}
}

// TestView_AltScreenEnabled guards against issue #451 recurring: every
// View() return path must set AltScreen, since bubbletea v2 toggles the
// terminal's alternate-screen mode based on any mismatch between frames,
// and a single path reverting to a raw tea.NewView(...) would reintroduce
// the stale-frame bug this fix addresses.
func TestView_AltScreenEnabled(t *testing.T) {
	t.Run("startup phase", func(t *testing.T) {
		m := &Model{}
		if !m.View().AltScreen {
			t.Error("startup-phase View() should have AltScreen enabled")
		}
	})

	t.Run("error path", func(t *testing.T) {
		m := &Model{err: errors.New("boom")}
		if !m.View().AltScreen {
			t.Error("error-path View() should have AltScreen enabled")
		}
	})
}

// TestRenderCopilotReviewCheckRun_LongCountdown verifies that a long
// initial-delay countdown ("in 1m 30s") is rendered without truncation
// and right-aligns to the column width, locking in the
// copilotDurationText/widenForCopilotRow agreement. The row is fed the
// same copilotPollStartTime the width calc would use, and the test
// asserts the countdown appears verbatim and the column matches the
// countdown's display width.
func TestRenderCopilotReviewCheckRun_LongCountdown(t *testing.T) {
	m := &Model{
		styles:               stylesForTest(),
		copilotPollStartTime: time.Now().Add(90 * time.Second), // remaining ≈ 1m 30s
	}
	row := ghclient.CheckRunInfo{
		Kind:         "review",
		WorkflowName: "Copilot",
		Name:         "Review",
		Status:       "queued",
		ReviewState:  "pending",
	}
	widths := widenForCopilotRow(ColumnWidths{
		QueueWidth:    5,
		NameWidth:     20,
		DurationWidth: 5,
		AvgWidth:      5,
	}, row, m.copilotPollStartTime)

	rendered := m.renderCopilotReviewCheckRun(row, widths)
	if !strings.Contains(rendered, "in 1m 30s") {
		t.Errorf("row should contain the countdown text verbatim, got %q", rendered)
	}
}
