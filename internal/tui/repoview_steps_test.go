package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
	"github.com/mattn/go-runewidth"
)

// Tests for the steps toggle in repo mode (issue #651).

var keyS = tea.KeyPressMsg(tea.Key{Text: "s", Code: 's'})

// lookupAnswers is what a steps lookup sent while its checks were in the
// given state reports: what it found for each node ID named.
func lookupAnswers(status string, found map[string]ghclient.CheckRunSteps) map[string]stepsAnswer {
	answers := make(map[string]stepsAnswer, len(found))
	for id, result := range found {
		answers[id] = stepsAnswer{CheckRunSteps: result, lookedUpAs: status}
	}
	return answers
}

func TestStepsAnswersPairResultsWithTheirState(t *testing.T) {
	found := map[string]ghclient.CheckRunSteps{
		"CR_run":  {Steps: makeSteps("s", "in_progress")},
		"CR_done": {Steps: makeSteps("s", "completed"), Omitted: 3},
		"CR_odd":  {}, // found, but not something this lookup asked about
	}
	targets := []stepsTarget{
		{nodeID: "CR_run", status: "in_progress"},
		{nodeID: "CR_done", status: "completed"},
		{nodeID: "CR_unanswered", status: "completed"}, // its request failed
	}

	answers := stepsAnswers(found, targets)
	if len(answers) != 2 {
		t.Fatalf("answers = %d, want 2 (only what was found for the checks asked about)", len(answers))
	}
	if got := answers["CR_run"]; got.lookedUpAs != "in_progress" || len(got.Steps) != 1 {
		t.Errorf("answer for the running check = %+v, want its steps and the state it was asked in", got)
	}
	if got := answers["CR_done"]; got.lookedUpAs != "completed" || got.Omitted != 3 {
		t.Errorf("answer for the finished check = %+v, want 3 steps left out and the state it was asked in", got)
	}
	if _, ok := answers["CR_unanswered"]; ok {
		t.Error("a check the lookup got nothing for has an answer")
	}
	if _, ok := answers["CR_odd"]; ok {
		t.Error("a check the lookup never asked about has an answer")
	}
}

func TestStaleStepsAnswerIsIgnored(t *testing.T) {
	// Two lookups for one job can be in flight at once: one sent while it
	// was running, one sent after a poll showed it had finished. An
	// answer sent for the job as it was running must not decide what the
	// finished job shows, whichever arrives last.
	now := time.Now()
	running := makeSteps("running", "completed", "in_progress", "pending")
	final := makeSteps("final", "completed", "completed", "completed")
	stale := RepoStepsUpdateMsg{Steps: lookupAnswers("in_progress", map[string]ghclient.CheckRunSteps{"CR_1": {Steps: running}})}
	fresh := RepoStepsUpdateMsg{Steps: lookupAnswers("completed", map[string]ghclient.CheckRunSteps{"CR_1": {Steps: final}})}
	finished := RepoChecksUpdateMsg{PRData: map[int]ghclient.PRCheckData{1: {Number: 1, Title: "One", CheckRuns: []ghclient.CheckRunInfo{finishedCheck(now)}}}}

	// A running job whose steps were fetched, then a poll showing it has
	// finished, which sends a second lookup for its final steps.
	started := func(t *testing.T) *RepoModel {
		t.Helper()
		m := makeRepoModelForRender()
		m.showSteps = true
		m.fetchReceived = true
		m.rateLimitRemaining = 4000
		job := ghclient.CheckRunInfo{
			Name: "build", WorkflowName: "CI", Status: "in_progress", CheckRunNodeID: "CR_1",
			StartedAt: ptrTime(now.Add(-2 * time.Minute)), Steps: running, StepsFetched: true,
		}
		m.prs = map[int]PRViewData{1: {Title: "One", CycleStartTime: now, CheckRuns: []ghclient.CheckRunInfo{job}}}
		newModel, cmd := m.Update(finished)
		if cmd == nil {
			t.Fatal("no lookup was sent for the job after it finished")
		}
		return repoModelFrom(t, newModel)
	}
	apply := func(t *testing.T, m *RepoModel, msg tea.Msg) *RepoModel {
		t.Helper()
		return repoModelFrom(t, func() tea.Model {
			newModel, _ := m.Update(msg)
			return newModel
		}())
	}
	jobSteps := func(m *RepoModel) (steps []ghclient.StepInfo, fetched bool) {
		cr := m.prs[1].CheckRuns[0]
		return cr.Steps, cr.StepsFetched
	}
	wantSteps := func(t *testing.T, m *RepoModel, want []ghclient.StepInfo, wantFetched bool, when string) {
		t.Helper()
		steps, fetched := jobSteps(m)
		var names, wantNames []string
		for _, s := range steps {
			names = append(names, s.Name)
		}
		for _, s := range want {
			wantNames = append(wantNames, s.Name)
		}
		if fetched != wantFetched || !slices.Equal(names, wantNames) {
			t.Errorf("%s: showing %v, fetched %v; want %v, fetched %v", when, names, fetched, wantNames, wantFetched)
		}
	}

	t.Run("the answer for the running job arrives after the one for the finished job", func(t *testing.T) {
		m := apply(t, apply(t, started(t), fresh), stale)
		wantSteps(t, m, final, true, "after both answers")
		if _, cmd := m.Update(finished); cmd != nil {
			t.Error("a finished job with its final steps was looked up again")
		}
	})

	t.Run("the answer for the running job arrives before the one for the finished job", func(t *testing.T) {
		m := started(t)
		m = apply(t, m, stale)
		wantSteps(t, m, running, false, "after the stale answer alone")
		m = apply(t, m, fresh)
		wantSteps(t, m, final, true, "after the fresh answer")
	})

	t.Run("a failed lookup for the finished job leaves it to be asked again", func(t *testing.T) {
		m := apply(t, apply(t, started(t), stale), RepoStepsUpdateMsg{Err: errors.New("502 Bad Gateway")})
		wantSteps(t, m, running, false, "after the failure")
		if _, cmd := m.Update(finished); cmd == nil {
			t.Error("the finished job was not looked up again on the next poll")
		}
	})

	t.Run("an answer still applies while the job stays in the state it was asked about", func(t *testing.T) {
		m := repoModelFrom(t, makeRepoModelForRender())
		m.fetchReceived = true
		m.prs = map[int]PRViewData{1: {Title: "One", CheckRuns: []ghclient.CheckRunInfo{
			{Name: "build", WorkflowName: "CI", Status: "in_progress", CheckRunNodeID: "CR_1"},
		}}}
		m = apply(t, m, stale)
		wantSteps(t, m, running, true, "for a job still running")
	})
}

// finishedCheck is a job that has completed, for checks updates in tests.
func finishedCheck(now time.Time) ghclient.CheckRunInfo {
	return ghclient.CheckRunInfo{
		Name: "build", WorkflowName: "CI", Status: "completed", Conclusion: "success",
		CheckRunNodeID: "CR_1", StartedAt: ptrTime(now.Add(-2 * time.Minute)), CompletedAt: ptrTime(now),
	}
}

// makeSteps builds steps named "<prefix> <n>", one per status given. A
// completed step takes a second; a running one started a minute ago; one
// that has not run has no times.
func makeSteps(prefix string, statuses ...string) []ghclient.StepInfo {
	now := time.Now()
	steps := make([]ghclient.StepInfo, len(statuses))
	for i, status := range statuses {
		step := ghclient.StepInfo{Name: fmt.Sprintf("%s %d", prefix, i+1), Status: status}
		switch status {
		case "completed":
			started := now.Add(-time.Duration(len(statuses)-i) * time.Minute)
			step.StartedAt, step.CompletedAt = ptrTime(started), ptrTime(started.Add(time.Second))
			step.Conclusion = "success"
		case "in_progress":
			step.StartedAt = ptrTime(now.Add(-time.Minute))
		}
		steps[i] = step
	}
	return steps
}

// statusList returns n copies of status.
func statusList(status string, n int) []string {
	list := make([]string, n)
	for i := range list {
		list[i] = status
	}
	return list
}

func TestStepWindow(t *testing.T) {
	// Each case is described by the steps' statuses, built here.
	tests := []struct {
		name                  string
		statuses              []string
		failAt                int // 1-based step made to fail once complete
		omitted               int
		wantStart, wantEnd    int
		wantBefore, wantAfter int
	}{
		{
			name:     "fewer than the limit shows them all",
			statuses: statusList("completed", 5),
			wantEnd:  5,
		},
		{
			// Steps 1-10 finished, 11 is running, 12-35 are waiting.
			name:       "a running job keeps the step in progress and the ones after it, giving up the oldest finished steps first",
			statuses:   append(append(statusList("completed", 10), "in_progress"), statusList("pending", 24)...),
			wantStart:  5,
			wantEnd:    35,
			wantBefore: 5,
		},
		{
			// Steps 1-3 finished, 4 is running, 5-60 are waiting: more
			// waiting steps than fit.
			name:       "when the steps yet to run fill the list on their own, it starts at the step in progress",
			statuses:   append(append(statusList("completed", 3), "in_progress"), statusList("pending", 56)...),
			wantStart:  3,
			wantEnd:    33,
			wantBefore: 3,
			wantAfter:  27,
		},
		{
			name:       "a finished job shows its last steps",
			statuses:   statusList("completed", 45),
			wantStart:  15,
			wantEnd:    45,
			wantBefore: 15,
		},
		{
			name:      "a finished job with an early failure ends its list at that failure",
			statuses:  statusList("completed", 45),
			failAt:    5,
			wantEnd:   5,
			wantAfter: 40,
		},
		{
			name:       "a failure within the last steps moves nothing",
			statuses:   statusList("completed", 45),
			failAt:     30,
			wantStart:  15,
			wantEnd:    45,
			wantBefore: 15,
		},
		{
			name:       "steps never fetched count as earlier steps",
			statuses:   statusList("completed", 10),
			omitted:    12,
			wantEnd:    10,
			wantBefore: 12,
		},
		{
			name:       "steps never fetched and steps dropped from the front are both counted",
			statuses:   statusList("completed", 40),
			omitted:    50,
			wantStart:  10,
			wantEnd:    40,
			wantBefore: 60,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			steps := makeSteps("step", tt.statuses...)
			if tt.failAt > 0 {
				steps[tt.failAt-1].Conclusion = "failure"
			}
			start, end, before, after := stepWindow(steps, tt.omitted, maxStepsShown)
			if start != tt.wantStart || end != tt.wantEnd || before != tt.wantBefore || after != tt.wantAfter {
				t.Errorf("stepWindow() = (%d, %d, %d, %d), want (%d, %d, %d, %d)",
					start, end, before, after, tt.wantStart, tt.wantEnd, tt.wantBefore, tt.wantAfter)
			}
			if end < start || start < 0 || end > len(steps) || end-start > maxStepsShown {
				t.Errorf("window [%d, %d) is not a valid list of at most %d of %d steps", start, end, maxStepsShown, len(steps))
			}
		})
	}
}

func TestStepWindowKeepsTheRunningStep(t *testing.T) {
	// Whatever the shape of a running job, the window holds the step in
	// progress, and every step after it unless they alone overflow the list.
	for _, finished := range []int{0, 1, 5, 29, 30, 31, 60, 120} {
		for _, waiting := range []int{0, 1, 10, 28, 29, 30, 80} {
			statuses := append(append(statusList("completed", finished), "in_progress"), statusList("pending", waiting)...)
			start, end, _, _ := stepWindow(makeSteps("s", statuses...), 0, maxStepsShown)
			if running := finished; running < start || running >= end {
				t.Errorf("%d finished + running + %d waiting: window [%d, %d) drops the running step %d", finished, waiting, start, end, running)
			}
			if waiting < maxStepsShown && end != len(statuses) {
				t.Errorf("%d finished + running + %d waiting: window [%d, %d) drops waiting steps that would fit", finished, waiting, start, end)
			}
		}
	}
}

func TestStepColumnWidths(t *testing.T) {
	now := time.Now()
	step := func(name string, startedAgo time.Duration) ghclient.CheckRunInfo {
		s := ghclient.StepInfo{Name: name, Status: "completed", Conclusion: "success"}
		if startedAgo > 0 {
			s.StartedAt, s.CompletedAt = ptrTime(now.Add(-startedAgo)), ptrTime(now)
		}
		return ghclient.CheckRunInfo{Steps: []ghclient.StepInfo{s}}
	}

	if w := calculateStepColumnWidths(nil); w.nameWidth != 20 || w.durationWidth != 5 {
		t.Errorf("no steps: widths = %+v, want the minimums (20, 5)", w)
	}
	// Steps of every check in the group share the columns.
	w := calculateStepColumnWidths([]ghclient.CheckRunInfo{
		step("Short", 0),
		step(strings.Repeat("n", 45), 0),
		{Steps: []ghclient.StepInfo{{Name: "PENDING", Status: "pending"}, {Name: "Running", Status: "in_progress", StartedAt: ptrTime(now.Add(-90 * time.Minute))}}},
		step(strings.Repeat("w", 80), time.Hour),
	})
	if want := 60; w.nameWidth != want { // the 80-cell name is capped
		t.Errorf("nameWidth = %d, want %d", w.nameWidth, want)
	}
	if want := runewidth.StringWidth(formatStepDuration(ghclient.StepInfo{Status: "in_progress", StartedAt: ptrTime(now.Add(-90 * time.Minute))})); w.durationWidth != want {
		t.Errorf("durationWidth = %d, want %d, the widest duration (a step with no duration does not count)", w.durationWidth, want)
	}
}

func TestFormatStepDuration(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name string
		step ghclient.StepInfo
		want string
	}{
		{name: "completed", step: ghclient.StepInfo{Status: "completed", StartedAt: ptrTime(now.Add(-2 * time.Minute)), CompletedAt: ptrTime(now.Add(-1 * time.Minute))}, want: "1m 0s"},
		{name: "completed without times", step: ghclient.StepInfo{Status: "completed"}, want: "-"},
		{name: "in progress", step: ghclient.StepInfo{Status: "in_progress", StartedAt: ptrTime(now.Add(-2 * time.Minute))}, want: "2m 0s"},
		{name: "in progress without a start", step: ghclient.StepInfo{Status: "in_progress"}, want: "-"},
		{name: "pending", step: ghclient.StepInfo{Status: "pending"}, want: ""},
		{name: "queued", step: ghclient.StepInfo{Status: "queued"}, want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatStepDuration(tt.step); got != tt.want {
				t.Errorf("formatStepDuration() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStepIcon(t *testing.T) {
	tests := []struct {
		status, conclusion, want string
	}{
		{"completed", "success", "✓"},
		{"completed", "failure", "✗"},
		{"completed", "skipped", "⊘"},
		{"in_progress", "", "◐"},
		{"pending", "", "·"},
		{"queued", "", "·"},
	}

	for _, tt := range tests {
		t.Run(tt.status+" "+tt.conclusion, func(t *testing.T) {
			if got := stepIcon(ghclient.StepInfo{Status: tt.status, Conclusion: tt.conclusion}); got != tt.want {
				t.Errorf("stepIcon() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRenderSteps(t *testing.T) {
	m := makeRepoModelForRender()
	check := ghclient.CheckRunInfo{
		Name:           "test",
		WorkflowName:   "CI",
		Status:         "in_progress",
		CheckRunNodeID: "CR_1",
		Steps: []ghclient.StepInfo{
			{Name: "Set up job", Status: "completed", Conclusion: "success", StartedAt: ptrTime(time.Now().Add(-9 * time.Second)), CompletedAt: ptrTime(time.Now().Add(-7 * time.Second))},
			{Name: "Checkout", Status: "completed", Conclusion: "success"},
			{Name: "Run go test", Status: "in_progress", StartedAt: ptrTime(time.Now().Add(-107 * time.Second))},
			{Name: "Upload coverage", Status: "pending"},
		},
	}
	widths := calculateStepColumnWidths([]ghclient.CheckRunInfo{check})

	t.Run("hidden unless toggled on", func(t *testing.T) {
		if got := m.renderSteps(check, widths); got != "" {
			t.Errorf("renderSteps() = %q with steps hidden, want none", got)
		}
		m.showSteps = true
		if got := m.renderSteps(check, widths); got == "" {
			t.Error("renderSteps() = none with steps shown")
		}
	})

	t.Run("each step shows its icon, name, and duration", func(t *testing.T) {
		m.showSteps = true
		out := stripANSI(m.renderSteps(check, widths))
		rows := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(rows) != 4 {
			t.Fatalf("rendered %d step rows, want 4, got:\n%s", len(rows), out)
		}

		want := []struct{ icon, name, duration string }{
			{"✓", "Set up job", "2s"},
			{"✓", "Checkout", "-"},
			{"◐", "Run go test", "1m 47s"},
			{"·", "Upload coverage", ""},
		}
		for i, w := range want {
			lead := "      " + w.icon + " " + w.name
			row := strings.TrimRight(rows[i], " ")
			switch {
			case !strings.HasPrefix(rows[i], lead):
				t.Errorf("step %d rendered %q, want it to start with %q", i, rows[i], lead)
			case w.duration == "" && row != lead:
				t.Errorf("a step that has not run should show only its icon and name, got %q", rows[i])
			case w.duration != "" && !strings.HasSuffix(row, " "+w.duration):
				t.Errorf("step %d rendered %q, want it to end with %q", i, rows[i], w.duration)
			}
		}

		// The three steps with durations end at the same column, and the
		// names start at the same one.
		if len(rows[0]) != len(rows[1]) || len(rows[1]) != len(rows[2]) {
			t.Errorf("durations are not lined up on the right:\n%s", out)
		}
		for i, name := range []string{"Set up job", "Checkout", "Run go test", "Upload coverage"} {
			if at := strings.Index(rows[i], name); at != len("      ")+len(want[i].icon)+1 {
				t.Errorf("step %q starts at column %d, not aligned with the others:\n%s", name, at, out)
			}
		}
	})

	t.Run("a check without steps renders none", func(t *testing.T) {
		m.showSteps = true
		plain := check
		plain.Steps = nil
		if got := m.renderSteps(plain, widths); got != "" {
			t.Errorf("renderSteps() = %q for a check with no steps, want none", got)
		}
	})

	t.Run("a failed step stands out the way a failed job does", func(t *testing.T) {
		m.showSteps = true
		now := time.Now()
		failed := check
		failed.Steps = []ghclient.StepInfo{
			{Name: "Set up job", Status: "completed", Conclusion: "success", StartedAt: ptrTime(now.Add(-9 * time.Second)), CompletedAt: ptrTime(now.Add(-7 * time.Second))},
			{Name: "Run golangci-lint", Status: "completed", Conclusion: "failure", StartedAt: ptrTime(now.Add(-7 * time.Second)), CompletedAt: ptrTime(now.Add(-4 * time.Second))},
			{Name: "Publish results", Status: "completed", Conclusion: "skipped"},
		}
		raw := strings.Split(strings.TrimSuffix(m.renderSteps(failed, calculateStepColumnWidths([]ghclient.CheckRunInfo{failed})), "\n"), "\n")
		if len(raw) != 3 {
			t.Fatalf("rendered %d step rows, want 3", len(raw))
		}
		for i, want := range []string{"✓ Set up job", "✗ Run golangci-lint", "⊘ Publish results"} {
			if row := strings.TrimSpace(stripANSI(raw[i])); !strings.HasPrefix(row, want) {
				t.Errorf("step %d rendered %q, want it to start with %q", i, row, want)
			}
		}
		// Like a job row, only a failed step's name is drawn in the failure
		// style; the others' names carry no styling of their own.
		if failedStyles, okStyles := len(ansiPattern.FindAllString(raw[1], -1)), len(ansiPattern.FindAllString(raw[0], -1)); failedStyles <= okStyles {
			t.Errorf("a failed step's row has %d style spans and a successful one's %d; the failed name should add one", failedStyles, okStyles)
		}
	})

	t.Run("a long job lists its latest steps and says what it left out", func(t *testing.T) {
		m.showSteps = true
		long := check
		long.Steps = makeSteps("old", statusList("completed", 45)...)
		out := stripANSI(m.renderSteps(long, calculateStepColumnWidths([]ghclient.CheckRunInfo{long})))
		if !strings.Contains(out, "… 15 steps earlier") {
			t.Errorf("missing the note on earlier steps, got:\n%s", out)
		}
		if strings.Contains(out, "old 15 ") || !strings.Contains(out, "old 45") {
			t.Errorf("should list steps 16 to 45, got:\n%s", out)
		}
		if strings.Contains(out, "more steps") {
			t.Errorf("no steps are left to run, got:\n%s", out)
		}
	})

	t.Run("steps fetched incompletely are counted with those dropped", func(t *testing.T) {
		m.showSteps = true
		partial := check
		partial.Steps = makeSteps("late", statusList("completed", 40)...)
		partial.StepsOmitted = 50
		out := stripANSI(m.renderSteps(partial, calculateStepColumnWidths([]ghclient.CheckRunInfo{partial})))
		if !strings.Contains(out, "… 60 steps earlier") {
			t.Errorf("missing the note counting both the unfetched and the dropped steps, got:\n%s", out)
		}
	})

	t.Run("steps still waiting beyond the list are noted", func(t *testing.T) {
		m.showSteps = true
		busy := check
		busy.Steps = append(append(makeSteps("done", statusList("completed", 3)...), makeSteps("now", "in_progress")...), makeSteps("later", statusList("pending", 56)...)...)
		out := stripANSI(m.renderSteps(busy, calculateStepColumnWidths([]ghclient.CheckRunInfo{busy})))
		if !strings.Contains(out, "… 27 more steps") {
			t.Errorf("missing the note on later steps, got:\n%s", out)
		}
		if !strings.Contains(out, "now 1") {
			t.Errorf("the running step should be listed, got:\n%s", out)
		}
	})
}

func TestRenderStepsUnderJobsOfBothSections(t *testing.T) {
	m := makeRepoModelForRender()
	m.showSteps = true
	now := time.Now()
	steps := makeSteps("s", "completed", "in_progress", "pending")

	m.prs = map[int]PRViewData{
		1: {
			Title:          "One",
			CycleStartTime: now,
			CheckRuns:      []ghclient.CheckRunInfo{{Name: "build", WorkflowName: "CI", Status: "in_progress", StartedAt: ptrTime(now), Steps: steps}},
			ExtraCheckRuns: []ghclient.CheckRunInfo{{Name: "review", WorkflowName: "Copilot", Status: "in_progress"}},
		},
	}
	m.standaloneRuns = []ghclient.BranchRunData{
		{RunID: 1, HeadBranch: "main", HeadSHA: "abc1234567", Event: "push", WorkflowName: "CI", DisplayTitle: "Fix a bug", Status: "in_progress", RunStartedAt: now,
			Jobs: []ghclient.CheckRunInfo{{Name: "test", WorkflowName: "CI", Status: "in_progress", StartedAt: ptrTime(now), Steps: steps}}},
	}

	var pr strings.Builder
	m.renderPRGroup(&pr, 1, m.prs[1])
	prOut := stripANSI(pr.String())
	if !strings.Contains(prOut, "CI / build") || !strings.Contains(prOut, "s 1") || strings.Count(prOut, "s 2") != 1 {
		t.Errorf("PR group should show the steps of the one job that has them, and only under it, got:\n%s", prOut)
	}
	if strings.Index(prOut, "s 3") < strings.Index(prOut, "Copilot / review") {
		t.Errorf("a check with no steps should not gain step rows above it, got:\n%s", prOut)
	}

	var branch strings.Builder
	m.renderStandaloneRunsSection(&branch)
	branchOut := stripANSI(branch.String())
	if !strings.Contains(branchOut, "CI / test") || strings.Count(branchOut, "s 2") != 1 {
		t.Errorf("commit group should show the job's steps under it, got:\n%s", branchOut)
	}
}

func TestRepoUpdateStepsToggle(t *testing.T) {
	now := time.Now()
	withRunningCheck := func() RepoModel {
		m := makeRepoModelForRender()
		m.fetchReceived = true
		m.rateLimitRemaining = 4000
		m.prs = map[int]PRViewData{
			1: {Title: "One", CycleStartTime: now, CheckRuns: []ghclient.CheckRunInfo{
				{Name: "build", WorkflowName: "CI", Status: "in_progress", CheckRunNodeID: "CR_1", StartedAt: ptrTime(now)},
			}},
		}
		return m
	}
	t.Run("off by default, on after s, off after s again", func(t *testing.T) {
		m := withRunningCheck()
		if m.showSteps {
			t.Fatal("steps should be hidden by default")
		}
		rm := pressKeys(t, &m, keyS)
		if !rm.showSteps {
			t.Error("steps should show after pressing s")
		}
		if rm = pressKeys(t, rm, keyS); rm.showSteps {
			t.Error("steps should hide after pressing s again")
		}
	})

	t.Run("turning steps on fetches them at once", func(t *testing.T) {
		m := withRunningCheck()
		newModel, cmd := m.Update(keyS)
		if cmd == nil {
			t.Error("Update returned no command on turning steps on, want a steps fetch")
		}
		if rm := repoModelFrom(t, newModel); rm.quitting || rm.viewport.YOffset() != 0 {
			t.Errorf("s should neither quit nor scroll (quitting=%v, offset=%d)", rm.quitting, rm.viewport.YOffset())
		}
	})

	t.Run("turning steps off fetches nothing", func(t *testing.T) {
		m := withRunningCheck()
		m.showSteps = true
		if _, cmd := m.Update(keyS); cmd != nil {
			t.Errorf("Update returned a command on turning steps off, want none")
		}
	})

	t.Run("no immediate fetch while backing off for the rate limit", func(t *testing.T) {
		m := withRunningCheck()
		m.rateLimitRemaining = 5
		newModel, cmd := m.Update(keyS)
		if cmd != nil {
			t.Errorf("Update returned a command during rate-limit backoff, want none")
		}
		if rm := repoModelFrom(t, newModel); !rm.showSteps {
			t.Error("the toggle should still switch steps on")
		}
	})

	t.Run("nothing to fetch when no check can be looked up or all have been answered", func(t *testing.T) {
		m := withRunningCheck()
		m.prs[1] = PRViewData{Title: "One", CheckRuns: []ghclient.CheckRunInfo{{Name: "status", Status: "in_progress"}}}
		if _, cmd := m.Update(keyS); cmd != nil {
			t.Errorf("Update returned a command with nothing to look up, want none")
		}
		m = withRunningCheck()
		done := &m.prs[1].CheckRuns[0]
		done.Status = "completed"
		done.CheckRunNodeID = "CR_1"
		// Answered by the lookup: it has steps, or none to have.
		for _, steps := range [][]ghclient.StepInfo{makeSteps("s", "completed"), {}} {
			done.Steps, done.StepsFetched = steps, true
			if _, cmd := m.Update(keyS); cmd != nil {
				t.Errorf("Update returned a command though the finished check has %d steps and was already looked up, want none", len(steps))
			}
		}
		if _, cmd := m.Update(keyS); cmd != nil {
			t.Errorf("Update returned a command though every check has its steps, want none")
		}
	})
}

func TestRepoStepsTargets(t *testing.T) {
	now := time.Now()
	m := makeRepoModelForRender()
	m.prs = map[int]PRViewData{
		1: {Title: "One", CycleStartTime: now, CheckRuns: []ghclient.CheckRunInfo{
			{Name: "running", Status: "in_progress", CheckRunNodeID: "CR_running", Steps: makeSteps("s", "in_progress")},
			{Name: "finished, looked up, with steps", Status: "completed", Conclusion: "success", CheckRunNodeID: "CR_loaded", Steps: makeSteps("s", "completed"), StepsFetched: true},
			{Name: "finished, looked up, no steps to have", Status: "completed", Conclusion: "success", CheckRunNodeID: "CR_no_steps", StepsFetched: true},
			{Name: "finished, has steps but not from a lookup", Status: "completed", Conclusion: "success", CheckRunNodeID: "CR_unmarked", Steps: makeSteps("s", "completed")},
			{Name: "finished, no steps yet", Status: "completed", Conclusion: "success", CheckRunNodeID: "CR_unloaded"},
			{Name: "commit status", Status: "queued"},
		}, ExtraCheckRuns: []ghclient.CheckRunInfo{
			{Name: "extra", Status: "in_progress", CheckRunNodeID: "CR_extra"},
		}},
	}

	// Running checks are asked about every time; finished ones once,
	// whatever the answer was; the last one here has not been answered.
	var got []string
	for _, target := range m.stepsTargets() {
		got = append(got, target.nodeID+" ("+target.status+")")
	}
	want := []string{"CR_running (in_progress)", "CR_unmarked (completed)", "CR_unloaded (completed)"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("stepsTargets() = %v, want %v", got, want)
	}
}

func TestRepoChecksUpdateCarriesStepsAndFetchesMissingOnes(t *testing.T) {
	now := time.Now()
	steps := makeSteps("s", "completed", "in_progress", "pending")
	check := func() ghclient.CheckRunInfo {
		return ghclient.CheckRunInfo{
			Name: "build", WorkflowName: "CI", Status: "completed", Conclusion: "success",
			CheckRunNodeID: "CR_1", StartedAt: ptrTime(now.Add(-time.Minute)), CompletedAt: ptrTime(now),
		}
	}
	update := RepoChecksUpdateMsg{
		PRData: map[int]ghclient.PRCheckData{1: {Number: 1, Title: "One", CheckRuns: []ghclient.CheckRunInfo{check()}}},
	}

	t.Run("steps already fetched survive the next checks update", func(t *testing.T) {
		m := makeRepoModelForRender()
		m.showSteps = true
		loaded := check()
		loaded.Steps, loaded.StepsOmitted, loaded.StepsFetched = steps, 3, true
		m.prs = map[int]PRViewData{1: {Title: "One", CheckRuns: []ghclient.CheckRunInfo{loaded}}}

		newModel, _ := m.Update(update)
		rm := repoModelFrom(t, newModel)
		got := rm.prs[1].CheckRuns[0]
		if len(got.Steps) != len(steps) || got.StepsOmitted != 3 || !got.StepsFetched {
			t.Errorf("after checks update: %d steps, omitted %d, fetched %v; want %d steps, 3 omitted, and fetched, carried over",
				len(got.Steps), got.StepsOmitted, got.StepsFetched, len(steps))
		}
		if _, cmd := rm.Update(RepoChecksUpdateMsg{PRData: map[int]ghclient.PRCheckData{
			1: {Number: 1, Title: "One", CheckRuns: []ghclient.CheckRunInfo{check()}},
		}}); cmd != nil {
			t.Error("a finished check already answered was looked up again after the next checks update")
		}
	})

	t.Run("each checks update is followed by a lookup of the steps lacking, only while steps show", func(t *testing.T) {
		m := makeRepoModelForRender()
		if _, cmd := m.Update(update); cmd != nil {
			t.Error("Update returned a fetch command with steps hidden, want none")
		}
		m.showSteps = true
		if _, cmd := m.Update(update); cmd == nil {
			t.Error("Update returned no command with steps shown, want a steps fetch")
		}
	})
}

func TestFinishedJobGetsItsFinalSteps(t *testing.T) {
	// Steps found while a job is running are a snapshot of it in motion.
	// When the job finishes, they must not pass for its final steps.
	now := time.Now()
	m := makeRepoModelForRender()
	m.showSteps = true
	m.fetchReceived = true
	m.rateLimitRemaining = 4000
	job := func(status string) ghclient.CheckRunInfo {
		cr := ghclient.CheckRunInfo{
			Name: "build", WorkflowName: "CI", Status: status, CheckRunNodeID: "CR_1",
			StartedAt: ptrTime(now.Add(-2 * time.Minute)),
		}
		if status == "completed" {
			cr.Conclusion, cr.CompletedAt = "success", ptrTime(now)
		}
		return cr
	}
	running, finished := job("in_progress"), job("completed")
	running.Steps, running.StepsFetched = makeSteps("s", "completed", "in_progress", "pending"), true
	final := makeSteps("s", "completed", "completed", "completed")
	checks := func(check ghclient.CheckRunInfo) RepoChecksUpdateMsg {
		return RepoChecksUpdateMsg{PRData: map[int]ghclient.PRCheckData{1: {Number: 1, Title: "One", CheckRuns: []ghclient.CheckRunInfo{check}}}}
	}
	m.prs = map[int]PRViewData{1: {Title: "One", CycleStartTime: now, CheckRuns: []ghclient.CheckRunInfo{running}}}

	// Still running: nothing new to look up beyond the usual refresh.
	newModel, _ := m.Update(checks(running))
	rm := repoModelFrom(t, newModel)
	if !rm.prs[1].CheckRuns[0].StepsFetched {
		t.Error("a running job that was answered should stay answered while it runs")
	}

	// The job finishes: its final steps are looked up, and until they
	// arrive the last snapshot stays on screen rather than vanishing.
	newModel, cmd := rm.Update(checks(finished))
	rm = repoModelFrom(t, newModel)
	if cmd == nil {
		t.Error("no steps lookup followed a job finishing; it would keep showing its last running steps")
	}
	if got := rm.prs[1].CheckRuns[0]; !got.StepsFetched && len(got.Steps) != len(running.Steps) {
		t.Errorf("while the final steps are fetched: %d steps shown, want the %d of the last snapshot", len(got.Steps), len(running.Steps))
	}
	newModel, _ = rm.Update(RepoStepsUpdateMsg{Steps: lookupAnswers("completed", map[string]ghclient.CheckRunSteps{"CR_1": {Steps: final}})})
	rm = repoModelFrom(t, newModel)
	if got := rm.prs[1].CheckRuns[0]; !got.StepsFetched || len(got.Steps) != len(final) {
		t.Errorf("after the lookup: %d steps, fetched %v; want the job's %d final steps", len(got.Steps), got.StepsFetched, len(final))
	}

	// A finished job that has been answered is not asked about again.
	if _, cmd := rm.Update(checks(finished)); cmd != nil {
		t.Error("a finished job was looked up again after it already got its final steps")
	}
}

func TestReRunJobIsLookedUpAfresh(t *testing.T) {
	// Re-running a job replaces its check runs, so the job comes back
	// under a new node ID with nothing carried over from the old one.
	now := time.Now()
	m := makeRepoModelForRender()
	m.showSteps = true
	m.fetchReceived = true
	m.rateLimitRemaining = 4000
	old := ghclient.CheckRunInfo{
		Name: "build", WorkflowName: "CI", Status: "completed", Conclusion: "success",
		CheckRunNodeID: "CR_old", StartedAt: ptrTime(now.Add(-3 * time.Minute)), CompletedAt: ptrTime(now.Add(-2 * time.Minute)),
		Steps: makeSteps("s", "completed"), StepsFetched: true,
	}
	again := ghclient.CheckRunInfo{
		Name: "build", WorkflowName: "CI", Status: "in_progress",
		CheckRunNodeID: "CR_new", StartedAt: ptrTime(now),
	}
	m.prs = map[int]PRViewData{1: {Title: "One", CycleStartTime: now, CheckRuns: []ghclient.CheckRunInfo{old}}}

	newModel, cmd := m.Update(RepoChecksUpdateMsg{PRData: map[int]ghclient.PRCheckData{
		1: {Number: 1, Title: "One", CheckRuns: []ghclient.CheckRunInfo{again}},
	}})
	got := repoModelFrom(t, newModel).prs[1].CheckRuns[0]
	if cmd == nil {
		t.Error("the re-run job's steps were not looked up")
	}
	if len(got.Steps) != 0 || got.StepsFetched {
		t.Errorf("the re-run job inherited %d steps, fetched %v, from the check run it replaced; want none", len(got.Steps), got.StepsFetched)
	}
}

func TestRepoStepsUpdate(t *testing.T) {
	now := time.Now()
	steps := makeSteps("s", "completed", "in_progress")
	m := makeRepoModelForRender()
	m.fetchReceived = true
	m.rateLimitRemaining = 4000
	m.fetchErrSteps = errors.New("old failure")
	m.fetchErrStepsAt = now.Add(-time.Minute)
	m.prs = map[int]PRViewData{
		1: {Title: "One", CycleStartTime: now, CheckRuns: []ghclient.CheckRunInfo{
			{Name: "build", WorkflowName: "CI", Status: "in_progress", CheckRunNodeID: "CR_1", StartedAt: ptrTime(now)},
			{Name: "lint", WorkflowName: "CI", Status: "in_progress", CheckRunNodeID: "CR_2", StartedAt: ptrTime(now)},
		}},
	}

	newModel, cmd := m.Update(RepoStepsUpdateMsg{
		Steps:              lookupAnswers("in_progress", map[string]ghclient.CheckRunSteps{"CR_1": {Steps: steps, Omitted: 2}}),
		RateLimitRemaining: 3900,
	})
	rm := repoModelFrom(t, newModel)
	if cmd != nil {
		t.Error("a steps update should return no command")
	}
	build := rm.prs[1].CheckRuns[0]
	if len(build.Steps) != len(steps) || build.StepsOmitted != 2 {
		t.Errorf("steps of the matched check = %d, omitted %d; want %d and 2", len(build.Steps), build.StepsOmitted, len(steps))
	}
	if lint := rm.prs[1].CheckRuns[1]; len(lint.Steps) != 0 {
		t.Errorf("a check the lookup did not cover gained %d steps", len(lint.Steps))
	}
	if rm.rateLimitRemaining != 3900 {
		t.Errorf("rate limit = %d, want 3900 (the lowest seen)", rm.rateLimitRemaining)
	}
	if rm.fetchErrSteps != nil {
		t.Errorf("a successful lookup should clear the steps error, got %v", rm.fetchErrSteps)
	}

	t.Run("what a partly failed lookup found is applied", func(t *testing.T) {
		m := makeRepoModelForRender()
		m.fetchReceived = true
		m.rateLimitRemaining = 4000
		m.prs = map[int]PRViewData{1: {Title: "One", CycleStartTime: now, CheckRuns: []ghclient.CheckRunInfo{
			{Name: "build", WorkflowName: "CI", Status: "in_progress", CheckRunNodeID: "CR_1", StartedAt: ptrTime(now)},
			{Name: "lint", WorkflowName: "CI", Status: "in_progress", CheckRunNodeID: "CR_2", StartedAt: ptrTime(now)},
		}}}
		newModel, _ := m.Update(RepoStepsUpdateMsg{
			Steps: lookupAnswers("in_progress", map[string]ghclient.CheckRunSteps{"CR_1": {Steps: steps}}),
			Err:   errors.New("failed to fetch steps for 1 of 4 requests"),
		})
		rm := repoModelFrom(t, newModel)
		build, lint := rm.prs[1].CheckRuns[0], rm.prs[1].CheckRuns[1]
		if len(build.Steps) != len(steps) || !build.StepsFetched {
			t.Errorf("the check whose request succeeded has %d steps, fetched %v; want %d steps, fetched", len(build.Steps), build.StepsFetched, len(steps))
		}
		if len(lint.Steps) != 0 || lint.StepsFetched {
			t.Errorf("the check whose request failed has %d steps, fetched %v; want none, not fetched, so the next poll asks again", len(lint.Steps), lint.StepsFetched)
		}
		if rm.fetchErrSteps == nil {
			t.Error("the failure of the other request should still be reported")
		}
	})

	t.Run("a failed lookup keeps the steps on screen and reports the error", func(t *testing.T) {
		newModel, _ := rm.Update(RepoStepsUpdateMsg{Err: errors.New("502 Bad Gateway")})
		rm := repoModelFrom(t, newModel)
		if len(rm.prs[1].CheckRuns[0].Steps) != len(steps) {
			t.Error("a failed lookup should leave the steps already on screen in place")
		}
		if rm.fetchErrSteps == nil {
			t.Fatal("a failed lookup should record its error")
		}
		if out := stripANSI(rm.renderFooter()); !strings.Contains(out, "[Steps fetch error: 502 Bad Gateway") {
			t.Errorf("footer missing the steps error line, got:\n%s", out)
		}
	})

	t.Run("the most recent error of any source is the one shown", func(t *testing.T) {
		newer := *rm
		newer.fetchErrChecks = errors.New("graphql boom")
		newer.fetchErrChecksAt = now.Add(time.Second)
		if out := stripANSI(newer.renderFooter()); !strings.Contains(out, "PR checks fetch error: graphql boom") || strings.Contains(out, "502") {
			t.Errorf("footer should show the newer checks error alone, got:\n%s", out)
		}
	})
}

func TestRepoFooterMentionsStepsKey(t *testing.T) {
	m := makeRepoModelForRender()
	if got, want := m.quitHint(), "Press s to show steps, q to quit"; got != want {
		t.Errorf("quitHint() = %q, want %q", got, want)
	}
	m.showSteps = true
	if got, want := m.quitHint(), "Press s to hide steps, q to quit"; got != want {
		t.Errorf("quitHint() with steps on = %q, want %q", got, want)
	}

	m = makeRepoModelForRender()
	m.width = 80
	if got, want := m.scrollHint(), "j/k scroll • s steps • ^f/^b page • ^d/^u half • gg/G top/bottom • q quit  [Top]"; got != want {
		t.Errorf("scrollHint() = %q, want %q", got, want)
	}
	// The two hints replace each other in the footer, so they must take
	// the same number of rows or the viewport's size would oscillate.
	m.lastUpdate = time.Now()
	m.fetchReceived = true
	m.rateLimitRemaining = 4000
	m.prs = map[int]PRViewData{1: {Title: "One", CheckRuns: []ghclient.CheckRunInfo{{Status: "in_progress", Name: "build"}}}}
	m.showSteps = false
	plain := stripANSI(m.renderFooter())
	m.showSteps = true
	shown := stripANSI(m.renderFooter())
	if strings.Count(plain, "\n") != strings.Count(shown, "\n") {
		t.Errorf("the footer takes %d rows with steps hidden and %d shown", strings.Count(plain, "\n"), strings.Count(shown, "\n"))
	}
	// Narrow enough that the hints must be dropped to keep the ruler.
	m.width = 20
	if !strings.Contains(m.scrollHint(), "[Top]") {
		t.Errorf("the ruler should survive a narrow terminal, got %q", m.scrollHint())
	}
}

func TestRepoStepsToggleKeepsScrollPositionSane(t *testing.T) {
	// Ten PRs of three lines each in a ten-line viewport; PR 1's job gains
	// forty steps, so showing steps makes the body much taller.
	m := makeScrollModel(t, 10)
	m.prs[1].CheckRuns[0].Steps = makeSteps("s", statusList("completed", 40)...)

	rm := pressKeys(t, m, keyS)
	if got, want := rm.viewport.YOffset(), 0; got != want {
		t.Fatalf("showing steps moved the view from the top to offset %d", got)
	}

	rm = pressKeys(t, rm, keyShiftG)
	atBottom := rm.viewport.YOffset()
	if !rm.viewport.AtBottom() {
		t.Fatal("G should reach the bottom of the longer view")
	}

	rm = pressKeys(t, rm, keyS)
	if got := rm.viewport.YOffset(); got > atBottom {
		t.Errorf("hiding steps left the view at offset %d, past the %d it had with them shown", got, atBottom)
	}
	if !rm.viewport.AtBottom() {
		t.Errorf("hiding steps left the view at offset %d, not at the bottom of the shorter content", rm.viewport.YOffset())
	}
}
