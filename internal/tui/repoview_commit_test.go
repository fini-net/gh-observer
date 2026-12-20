package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
	"github.com/mattn/go-runewidth"
)

// Tests for the branch → commit → jobs layout of the standalone section
// (issue #621).

func TestFormatCommitDuration(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name string
		runs []ghclient.BranchRunData
		want string
	}{
		{
			name: "no timestamps",
			runs: []ghclient.BranchRunData{{Status: "in_progress"}},
			want: "-",
		},
		{
			name: "running commit is elapsed since its first run started",
			runs: []ghclient.BranchRunData{
				{Status: "in_progress", RunStartedAt: now.Add(-5 * time.Minute)},
				{Status: "in_progress", RunStartedAt: now.Add(-2 * time.Minute)},
			},
			want: "5m 0s",
		},
		{
			name: "queued run that has not started counts from its creation",
			runs: []ghclient.BranchRunData{
				{Status: "queued", CreatedAt: now.Add(-30 * time.Second)},
				{Status: "in_progress", RunStartedAt: now.Add(-10 * time.Second)},
			},
			want: "30s",
		},
		{
			name: "completed commit is first start to last finish",
			runs: []ghclient.BranchRunData{
				{Status: "completed", Conclusion: "success", RunStartedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-7 * time.Minute)},
				{Status: "completed", Conclusion: "success", RunStartedAt: now.Add(-8 * time.Minute), UpdatedAt: now.Add(-5 * time.Minute)},
			},
			want: "5m 0s",
		},
		{
			name: "running commit is still elapsed even when an earlier run finished",
			runs: []ghclient.BranchRunData{
				{Status: "completed", Conclusion: "success", RunStartedAt: now.Add(-10 * time.Minute), UpdatedAt: now.Add(-4 * time.Minute)},
				{Status: "in_progress", RunStartedAt: now.Add(-9 * time.Minute)},
			},
			want: "10m 0s",
		},
		{
			name: "completed commit with no completion time",
			runs: []ghclient.BranchRunData{
				{Status: "completed", Conclusion: "success", RunStartedAt: now.Add(-3 * time.Minute)},
			},
			want: "-",
		},
		{
			name: "start in the future",
			runs: []ghclient.BranchRunData{
				{Status: "in_progress", RunStartedAt: now.Add(1 * time.Hour)},
			},
			want: "-",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatCommitDuration(tt.runs); got != tt.want {
				t.Errorf("formatCommitDuration() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCommitGroupNewerThan(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	commit := func(sha string, earliest time.Time) commitGroup {
		return commitGroup{sha: sha, earliest: earliest}
	}

	tests := []struct {
		name string
		a, b commitGroup
		want bool
	}{
		{"later creation first", commit("zzzz", t0.Add(2*time.Minute)), commit("aaaa", t0), true},
		{"earlier creation last", commit("aaaa", t0), commit("zzzz", t0.Add(2*time.Minute)), false},
		{"same creation breaks tie on SHA", commit("aaaa", t0), commit("zzzz", t0), true},
		{"same creation loses tie on SHA", commit("zzzz", t0), commit("aaaa", t0), false},
		{"no creation time sorts last", commit("aaaa", time.Time{}), commit("zzzz", t0), false},
		{"known creation sorts first", commit("zzzz", t0), commit("aaaa", time.Time{}), true},
		{"neither has a creation time, lower SHA first", commit("aaaa", time.Time{}), commit("zzzz", time.Time{}), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.a.newerThan(tt.b); got != tt.want {
				t.Errorf("newerThan() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestTruncateToWidth(t *testing.T) {
	tests := []struct {
		name string
		s    string
		max  int
		want string
	}{
		{name: "under limit unchanged", s: "CI / build", max: 20, want: "CI / build"},
		{name: "over limit truncated with ellipsis", s: "CI / a-very-long-job-name-here", max: 12, want: "CI / a-very…"},
		{name: "no workflow name over limit", s: "a-very-long-job-name-here", max: 10, want: "a-very-lo…"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := truncateToWidth(tt.s, tt.max)
			if got != tt.want {
				t.Errorf("truncateToWidth() = %q, want %q", got, tt.want)
			}
			if runewidth.StringWidth(got) > tt.max {
				t.Errorf("width = %d exceeds max %d", runewidth.StringWidth(got), tt.max)
			}
		})
	}
}

func TestCalculateBranchRunColumnWidths(t *testing.T) {
	longLabel := "SomeWorkflow / a-job-name-that-is-quite-long-and-exceeds-the-default"
	completedJob := ghclient.CheckRunInfo{
		Status:      "completed",
		StartedAt:   ptrTime(time.Now().Add(-1 * time.Hour)),
		CompletedAt: ptrTime(time.Now()),
	}

	t.Run("empty rows returns minimums", func(t *testing.T) {
		w := calculateBranchRunColumnWidths(nil)
		if w.nameWidth != 20 || w.durationWidth != 5 {
			t.Errorf("got %+v, want minimums (20, 5)", w)
		}
	})

	t.Run("short label stays at name minimum", func(t *testing.T) {
		w := calculateBranchRunColumnWidths([]branchJobRow{{label: "CI / build"}})
		if w.nameWidth != 20 {
			t.Errorf("nameWidth = %d, want 20", w.nameWidth)
		}
	})

	t.Run("long label grows to fit", func(t *testing.T) {
		w := calculateBranchRunColumnWidths([]branchJobRow{{label: "CI / build"}, {label: longLabel}})
		want := min(runewidth.StringWidth(longLabel), 60)
		if w.nameWidth != want {
			t.Errorf("nameWidth = %d, want %d", w.nameWidth, want)
		}
	})

	t.Run("oversize label capped at max", func(t *testing.T) {
		w := calculateBranchRunColumnWidths([]branchJobRow{{label: strings.Repeat("x", 100)}})
		if w.nameWidth != 60 {
			t.Errorf("nameWidth = %d, want capped at 60", w.nameWidth)
		}
	})

	t.Run("event suffix counts toward the label width", func(t *testing.T) {
		label := "govulncheck / scan (schedule)"
		w := calculateBranchRunColumnWidths([]branchJobRow{{label: label}})
		if w.nameWidth != runewidth.StringWidth(label) {
			t.Errorf("nameWidth = %d, want %d", w.nameWidth, runewidth.StringWidth(label))
		}
	})

	t.Run("duration width grows for long durations", func(t *testing.T) {
		w := calculateBranchRunColumnWidths([]branchJobRow{{job: completedJob}})
		if w.durationWidth <= 5 {
			t.Errorf("durationWidth = %d, want > 5", w.durationWidth)
		}
	})

	t.Run("waiting row sizes the name column but not the duration column", func(t *testing.T) {
		w := calculateBranchRunColumnWidths([]branchJobRow{
			{job: ghclient.CheckRunInfo{Status: "queued"}, label: "A very long workflow name indeed", waiting: true},
			{job: completedJob},
		})
		if want := runewidth.StringWidth("A very long workflow name indeed"); w.nameWidth != want {
			t.Errorf("nameWidth = %d, want %d", w.nameWidth, want)
		}
		if want := runewidth.StringWidth(formatBranchJobDuration(completedJob)); w.durationWidth != want {
			t.Errorf("durationWidth = %d, want %d (the longest real duration)", w.durationWidth, want)
		}
	})
}

func TestGroupStandaloneRuns(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	m := RepoModel{
		standaloneRuns: []ghclient.BranchRunData{
			{RunID: 31, HeadBranch: "main", HeadSHA: "aaaa", CreatedAt: t0.Add(4 * time.Minute)},
			{RunID: 10, HeadBranch: "dev", HeadSHA: "cccc"},
			{RunID: 30, HeadBranch: "main", HeadSHA: "aaaa", CreatedAt: t0.Add(3 * time.Minute)},
			{RunID: 12, HeadBranch: "", HeadSHA: "dddd"},
			{RunID: 20, HeadBranch: "main", HeadSHA: "bbbb", CreatedAt: t0.Add(1 * time.Minute)},
			{RunID: 11, HeadBranch: "", HeadSHA: "dddd"},
		},
	}

	var got []string
	for _, branch := range m.groupStandaloneRuns() {
		for _, commit := range branch.Commits {
			got = append(got, fmt.Sprintf("%s/%s %v", branch.Name, commit.sha, runIDs(commit.runs)))
		}
	}

	// Branches alphabetical (an empty label groups under "(unknown)"),
	// commits newest first by their earliest run's creation time, and a
	// commit's runs by run ID.
	want := []string{
		"(unknown)/dddd [11 12]",
		"dev/cccc [10]",
		"main/aaaa [30 31]",
		"main/bbbb [20]",
	}
	if !slices.Equal(got, want) {
		t.Errorf("groups = %v, want %v", got, want)
	}
}

func runIDs(runs []ghclient.BranchRunData) []int64 {
	var ids []int64
	for _, run := range runs {
		ids = append(ids, run.RunID)
	}
	return ids
}

func TestRenderStandaloneRunsSection(t *testing.T) {
	m := makeRepoModelForRender()
	now := time.Now()

	m.standaloneRuns = []ghclient.BranchRunData{
		{
			RunID:        101,
			DisplayTitle: "Nightly build",
			HeadBranch:   "main",
			HeadSHA:      "1111111111",
			Event:        "schedule",
			Status:       "in_progress",
			RunStartedAt: now.Add(-5 * time.Minute),
			Jobs: []ghclient.CheckRunInfo{
				{Name: "nightly-test", WorkflowName: "Nightly", Status: "in_progress", StartedAt: ptrTime(now.Add(-4 * time.Minute))},
			},
		},
		{
			RunID:        102,
			DisplayTitle: "Manual dispatch",
			HeadBranch:   "dev",
			HeadSHA:      "2222222222",
			Event:        "push",
			Status:       "queued",
		},
		{
			RunID:        103,
			DisplayTitle: "",
			WorkflowName: "Fallback WF",
			HeadBranch:   "dev",
			HeadSHA:      "3333333333",
			Status:       "completed",
			Conclusion:   "success",
			RunStartedAt: now.Add(-2 * time.Minute),
		},
	}

	var b strings.Builder
	m.renderStandaloneRunsSection(&b)
	out := stripANSI(b.String())

	// One row per commit, named by its short SHA: the schedule run by its
	// title with the event kept, the push run by its subject alone, and a
	// run with no title by its workflow name.
	for _, want := range []string{
		"Branch: main",
		"Branch: dev",
		"1111111 Nightly build (schedule)",
		"2222222 Manual dispatch",
		"3333333 Fallback WF",
		"Nightly / nightly-test",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q, got:\n%s", want, out)
		}
	}
	if strings.Contains(out, "(push)") {
		t.Errorf("push event should not be annotated, got:\n%s", out)
	}
	if n := strings.Count(out, "Waiting for jobs..."); n != 1 {
		t.Errorf("Waiting for jobs... appears %d times, want 1 (only the queued commit), got:\n%s", n, out)
	}
	// The placeholder names the run it stands for.
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, waitingForJobsText) && !strings.Contains(line, "Manual dispatch") {
			t.Errorf("waiting row should name its run, got %q", line)
		}
	}
}

func TestRenderCommitHeader(t *testing.T) {
	m := makeRepoModelForRender()
	sha := "0123456789abcdef"
	pushRun := func(title string) []ghclient.BranchRunData {
		return []ghclient.BranchRunData{{DisplayTitle: title, Event: "push", Status: "completed", Conclusion: "success"}}
	}

	tests := []struct {
		name        string
		runs        []ghclient.BranchRunData
		wantSubstr  string
		wantMissing string
	}{
		{
			name:        "push event not annotated",
			runs:        pushRun("Commit run"),
			wantSubstr:  "0123456 Commit run",
			wantMissing: "(push)",
		},
		{
			name:       "workflow_dispatch event annotated",
			runs:       []ghclient.BranchRunData{{DisplayTitle: "Dispatched run", Event: "workflow_dispatch", Status: "completed", Conclusion: "success"}},
			wantSubstr: "0123456 Dispatched run (workflow_dispatch)",
		},
		{
			name:       "variation selectors stripped from title",
			runs:       pushRun("Title ☑️"),
			wantSubstr: "0123456 Title ☑",
		},
		{
			name:        "long subject truncated",
			runs:        pushRun(strings.Repeat("x", 80)),
			wantSubstr:  "…",
			wantMissing: strings.Repeat("x", maxCommitTitleWidth+1),
		},
		{
			name:        "only the subject line is shown",
			runs:        pushRun("Fix the frobnicator\n\nLong body"),
			wantSubstr:  "0123456 Fix the frobnicator",
			wantMissing: "Long body",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b strings.Builder
			m.renderCommitHeader(&b, commitGroup{sha: sha, runs: tt.runs})
			out := stripANSI(b.String())
			if !strings.Contains(out, tt.wantSubstr) {
				t.Errorf("output missing %q, got:\n%s", tt.wantSubstr, out)
			}
			if tt.wantMissing != "" && strings.Contains(out, tt.wantMissing) {
				t.Errorf("output should not contain %q, got:\n%s", tt.wantMissing, out)
			}
		})
	}
}

func TestRenderBranchRunJob(t *testing.T) {
	m := makeRepoModelForRender()
	now := time.Now()
	done := func(conclusion string) ghclient.CheckRunInfo {
		return ghclient.CheckRunInfo{
			Status:      "completed",
			Conclusion:  conclusion,
			StartedAt:   ptrTime(now.Add(-2 * time.Minute)),
			CompletedAt: ptrTime(now.Add(-1 * time.Minute)),
		}
	}

	rows := []branchJobRow{
		{job: func() ghclient.CheckRunInfo { j := done("failure"); j.Name, j.WorkflowName = "build", "CI"; return j }(), label: "CI / build"},
		{job: func() ghclient.CheckRunInfo { j := done("success"); j.Name, j.WorkflowName = "test", "CI"; return j }(), label: "CI / test"},
		{job: ghclient.CheckRunInfo{Name: "scan", WorkflowName: "govulncheck", Status: "queued"}, label: "govulncheck / scan (schedule)"},
	}

	widths := calculateBranchRunColumnWidths(rows)
	for i, row := range rows {
		line := stripANSI(m.renderBranchRunJob(row, widths))
		if !strings.HasSuffix(line, "\n") {
			t.Errorf("row %d should end with newline", i)
		}
		if !strings.Contains(line, row.label) {
			t.Errorf("row %d missing label %q, got %q", i, row.label, line)
		}
	}
}

func TestAggregateStatus(t *testing.T) {
	job := func(status, conclusion string) ghclient.CheckRunInfo {
		return ghclient.CheckRunInfo{Status: status, Conclusion: conclusion}
	}
	success := job("completed", "success")

	tests := []struct {
		name           string
		runs           []ghclient.BranchRunData
		wantStatus     string
		wantConclusion string
	}{
		{
			name:       "no runs",
			runs:       nil,
			wantStatus: "queued",
		},
		{
			name:           "all jobs succeeded",
			runs:           []ghclient.BranchRunData{{Status: "completed", Conclusion: "success", Jobs: []ghclient.CheckRunInfo{success, success}}},
			wantStatus:     "completed",
			wantConclusion: "success",
		},
		{
			name:           "a failed job outranks one still running",
			runs:           []ghclient.BranchRunData{{Status: "in_progress", Jobs: []ghclient.CheckRunInfo{job("completed", "failure"), job("in_progress", "")}}},
			wantStatus:     "completed",
			wantConclusion: "failure",
		},
		{
			name:           "timed out job",
			runs:           []ghclient.BranchRunData{{Status: "completed", Conclusion: "failure", Jobs: []ghclient.CheckRunInfo{job("completed", "timed_out")}}},
			wantStatus:     "completed",
			wantConclusion: "timed_out",
		},
		{
			name:           "action required job",
			runs:           []ghclient.BranchRunData{{Status: "completed", Conclusion: "action_required", Jobs: []ghclient.CheckRunInfo{job("completed", "action_required")}}},
			wantStatus:     "completed",
			wantConclusion: "action_required",
		},
		{
			name:       "running job after successful ones",
			runs:       []ghclient.BranchRunData{{Status: "in_progress", Jobs: []ghclient.CheckRunInfo{success, job("in_progress", "")}}},
			wantStatus: "in_progress",
		},
		{
			name:       "queued job after successful ones",
			runs:       []ghclient.BranchRunData{{Status: "queued", Jobs: []ghclient.CheckRunInfo{success, job("queued", "")}}},
			wantStatus: "queued",
		},
		{
			name:           "failed run whose jobs have not loaded",
			runs:           []ghclient.BranchRunData{{Status: "completed", Conclusion: "failure"}},
			wantStatus:     "completed",
			wantConclusion: "failure",
		},
		{
			name:       "queued run with no jobs",
			runs:       []ghclient.BranchRunData{{Status: "queued"}},
			wantStatus: "queued",
		},
		{
			name:       "in-progress run with no jobs",
			runs:       []ghclient.BranchRunData{{Status: "in_progress"}},
			wantStatus: "in_progress",
		},
		{
			name:           "all jobs skipped",
			runs:           []ghclient.BranchRunData{{Status: "completed", Conclusion: "skipped", Jobs: []ghclient.CheckRunInfo{job("completed", "skipped")}}},
			wantStatus:     "completed",
			wantConclusion: "skipped",
		},
		{
			name:           "skipped and neutral jobs don't spoil a success",
			runs:           []ghclient.BranchRunData{{Status: "completed", Conclusion: "success", Jobs: []ghclient.CheckRunInfo{success, job("completed", "skipped"), job("completed", "neutral")}}},
			wantStatus:     "completed",
			wantConclusion: "success",
		},
		{
			name: "a skipped workflow doesn't spoil a successful sibling",
			runs: []ghclient.BranchRunData{
				{Status: "completed", Conclusion: "success", Jobs: []ghclient.CheckRunInfo{success}},
				{Status: "completed", Conclusion: "skipped", Jobs: []ghclient.CheckRunInfo{job("completed", "skipped")}},
			},
			wantStatus:     "completed",
			wantConclusion: "success",
		},
		{
			name:           "neutral when nothing succeeded, was skipped, or failed",
			runs:           []ghclient.BranchRunData{{Status: "completed", Conclusion: "neutral", Jobs: []ghclient.CheckRunInfo{job("completed", "neutral")}}},
			wantStatus:     "completed",
			wantConclusion: "neutral",
		},
		{
			name:           "cancelled outranks skipped",
			runs:           []ghclient.BranchRunData{{Status: "completed", Conclusion: "cancelled", Jobs: []ghclient.CheckRunInfo{job("completed", "skipped"), job("completed", "cancelled")}}},
			wantStatus:     "completed",
			wantConclusion: "cancelled",
		},
		{
			name:           "cancelled outranks success",
			runs:           []ghclient.BranchRunData{{Status: "completed", Conclusion: "cancelled", Jobs: []ghclient.CheckRunInfo{success, job("completed", "cancelled")}}},
			wantStatus:     "completed",
			wantConclusion: "cancelled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, conclusion := aggregateStatus(tt.runs)
			if status != tt.wantStatus || conclusion != tt.wantConclusion {
				t.Errorf("aggregateStatus() = (%q, %q), want (%q, %q)", status, conclusion, tt.wantStatus, tt.wantConclusion)
			}
		})
	}
}

func TestCommitTitle(t *testing.T) {
	tests := []struct {
		name string
		runs []ghclient.BranchRunData
		want string
	}{
		{
			name: "push subject names the commit, whatever else ran on it",
			runs: []ghclient.BranchRunData{
				{Event: "schedule", WorkflowName: "Nightly"},
				{Event: "push", DisplayTitle: "Fix the frobnicator"},
			},
			want: "Fix the frobnicator",
		},
		{
			name: "without a push run, workflow names and events are listed once each",
			runs: []ghclient.BranchRunData{
				{Event: "schedule", WorkflowName: "Nightly"},
				{Event: "schedule", WorkflowName: "Nightly"},
				{Event: "issues", WorkflowName: "Triage"},
			},
			want: "Nightly, Triage (schedule, issues)",
		},
		{
			name: "title stands in for a missing workflow name",
			runs: []ghclient.BranchRunData{{Event: "schedule", DisplayTitle: "govulncheck"}},
			want: "govulncheck (schedule)",
		},
		{
			name: "push run with no subject falls back to workflow names",
			runs: []ghclient.BranchRunData{
				{Event: "push"},
				{Event: "schedule", WorkflowName: "Nightly"},
			},
			want: "Nightly (schedule)",
		},
		{
			name: "nothing to name it by",
			runs: []ghclient.BranchRunData{{Event: "push"}},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (commitGroup{runs: tt.runs}).title(); got != tt.want {
				t.Errorf("title() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCommitJobRows(t *testing.T) {
	scan := ghclient.CheckRunInfo{Name: "scan", WorkflowName: "govulncheck"}

	tests := []struct {
		name        string
		runs        []ghclient.BranchRunData
		want        []string
		wantWaiting []string
	}{
		{
			name: "commit named after a push carries other events on their job rows",
			runs: []ghclient.BranchRunData{
				{Event: "push", DisplayTitle: "Fix the frobnicator", Jobs: []ghclient.CheckRunInfo{{Name: "build", WorkflowName: "CI"}}},
				{Event: "schedule", Jobs: []ghclient.CheckRunInfo{scan}},
			},
			want: []string{"CI / build", "govulncheck / scan (schedule)"},
		},
		{
			name: "commit named after a subjectless push keeps job rows plain",
			runs: []ghclient.BranchRunData{
				{Event: "push", Jobs: []ghclient.CheckRunInfo{{Name: "build", WorkflowName: "CI"}}},
				{Event: "schedule", Jobs: []ghclient.CheckRunInfo{scan}},
			},
			want: []string{"CI / build", "govulncheck / scan"},
		},
		{
			name: "commit not named after a push keeps job rows plain",
			runs: []ghclient.BranchRunData{
				{Event: "schedule", Jobs: []ghclient.CheckRunInfo{scan}},
			},
			want: []string{"govulncheck / scan"},
		},
		{
			name: "active run with no jobs gets a waiting row naming it",
			runs: []ghclient.BranchRunData{
				{Event: "push", DisplayTitle: "Fix the frobnicator", Jobs: []ghclient.CheckRunInfo{{Name: "build", WorkflowName: "CI"}}},
				{Event: "issues", WorkflowName: "Triage", Status: "queued"},
			},
			want:        []string{"CI / build", "Triage (issues)"},
			wantWaiting: []string{"Triage (issues)"},
		},
		{
			name: "finished run with no jobs adds no row",
			runs: []ghclient.BranchRunData{
				{Event: "push", DisplayTitle: "Fix the frobnicator", Status: "completed", Conclusion: "success"},
			},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := (commitGroup{runs: tt.runs}).jobRows()
			var got, waiting []string
			for _, row := range rows {
				got = append(got, row.label)
				if row.waiting {
					waiting = append(waiting, row.label)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("jobRows() labels = %v, want %v", got, tt.want)
			}
			if !slices.Equal(waiting, tt.wantWaiting) {
				t.Errorf("waiting rows = %v, want %v", waiting, tt.wantWaiting)
			}
		})
	}
}
