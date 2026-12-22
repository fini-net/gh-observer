package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
	"github.com/mattn/go-runewidth"
)

// Tests for the steps toggle in PR and run mode (issue #659). The shared
// rendering and lookup helpers are covered by repoview_steps_test.go.

// makePRStepsModel is a PR-mode model past its first poll, ready to quit
// as soon as its checks complete: --quick skips history, and no Copilot
// gate holds exit.
func makePRStepsModel() *Model {
	m := makeModel()
	m.styles = stylesForTest()
	m.prTitle = "Steps PR"
	m.prNumber = 1
	m.noAvg = true
	m.fetchReceived = true
	m.firstCheckSeenAt = time.Now().Add(-time.Minute)
	return m
}

// prUpdate sends msg through Update and returns the resulting model.
func prUpdate(t *testing.T, m *Model, msg tea.Msg) *Model {
	t.Helper()
	m, _ = prUpdateCmd(t, m, msg)
	return m
}

// prUpdateCmd is prUpdate that also returns the command.
func prUpdateCmd(t *testing.T, m *Model, msg tea.Msg) (*Model, tea.Cmd) {
	t.Helper()
	newModel, cmd := m.Update(msg)
	return prModelFrom(t, newModel), cmd
}

// isQuit reports whether cmd, run, quits the program. Batches are searched.
func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	switch msg := cmd().(type) {
	case tea.QuitMsg:
		return true
	case tea.BatchMsg:
		for _, c := range msg {
			if isQuit(c) {
				return true
			}
		}
	}
	return false
}

func TestPRStepsToggle(t *testing.T) {
	running := ghclient.CheckRunInfo{Name: "build", Status: "in_progress", CheckRunNodeID: "CR_build"}

	t.Run("toggles and looks up steps at once", func(t *testing.T) {
		m := makePRStepsModel()
		m.checkRuns = []ghclient.CheckRunInfo{running}

		newModel, cmd := m.Update(keyS)
		pm := prModelFrom(t, newModel)
		if !pm.showSteps {
			t.Fatal("s did not turn steps on")
		}
		if cmd == nil {
			t.Error("turning steps on sent no lookup")
		}
		if pm.stepsLookupsInFlight != 1 {
			t.Errorf("lookups in flight = %d, want 1", pm.stepsLookupsInFlight)
		}

		newModel, cmd = pm.Update(keyS)
		if pm = prModelFrom(t, newModel); pm.showSteps {
			t.Error("a second s did not turn steps off")
		}
		if cmd != nil {
			t.Error("turning steps off sent a command")
		}
	})

	t.Run("no lookup while backing off", func(t *testing.T) {
		m := makePRStepsModel()
		m.checkRuns = []ghclient.CheckRunInfo{running}
		m.rateLimitRemaining = rateBackoffThreshold - 1
		if _, cmd := m.Update(keyS); cmd != nil {
			t.Error("a lookup was sent while backing off")
		}
	})

	t.Run("no lookup for checks without node IDs", func(t *testing.T) {
		m := makePRStepsModel()
		m.checkRuns = []ghclient.CheckRunInfo{{Name: "DCO", Status: "completed", Conclusion: "success"}}
		if _, cmd := m.Update(keyS); cmd != nil {
			t.Error("a lookup was sent with nothing to look up")
		}
	})

	t.Run("steps off sends no lookups on poll", func(t *testing.T) {
		m := makePRStepsModel()
		m = prUpdate(t, m, ChecksUpdateMsg{CheckRuns: []ghclient.CheckRunInfo{running}, RateLimitRemaining: 5000})
		if m.stepsLookupsInFlight != 0 {
			t.Errorf("lookups in flight = %d with steps hidden, want 0", m.stepsLookupsInFlight)
		}
	})
}

func TestPRChecksUpdateCarriesSteps(t *testing.T) {
	m := makePRStepsModel()
	m.showSteps = true
	m.checkRuns = []ghclient.CheckRunInfo{{
		Name: "build", Status: "in_progress", CheckRunNodeID: "CR_build",
		Steps: makeSteps("s", "completed", "in_progress"), StepsFetched: true,
	}}

	// The poll's checks never carry steps; what was known carries over.
	m = prUpdate(t, m, ChecksUpdateMsg{
		CheckRuns:          []ghclient.CheckRunInfo{{Name: "build", Status: "in_progress", CheckRunNodeID: "CR_build"}},
		RateLimitRemaining: 5000,
	})
	if got := len(m.checkRuns[0].Steps); got != 2 {
		t.Fatalf("steps after poll = %d, want 2 carried over", got)
	}
	// A running job is looked up again on every poll.
	if m.stepsLookupsInFlight != 1 {
		t.Errorf("lookups in flight = %d, want 1", m.stepsLookupsInFlight)
	}
}

func TestPRQuitWaitsForFinalSteps(t *testing.T) {
	m := makePRStepsModel()
	m.showSteps = true
	m.checkRuns = []ghclient.CheckRunInfo{{
		Name: "build", Status: "in_progress", CheckRunNodeID: "CR_build",
		Steps: makeSteps("s", "completed", "in_progress"), StepsFetched: true,
	}}
	done := time.Now()
	finished := ghclient.CheckRunInfo{
		Name: "build", Status: "completed", Conclusion: "success", CheckRunNodeID: "CR_build",
		StartedAt: ptrTime(done.Add(-time.Minute)), CompletedAt: &done,
	}

	m, cmd := prUpdateCmd(t, m, ChecksUpdateMsg{CheckRuns: []ghclient.CheckRunInfo{finished}, RateLimitRemaining: 5000})
	if !m.checksComplete {
		t.Fatal("checks did not complete")
	}
	if m.quitting {
		t.Fatal("quit before the final steps lookup answered")
	}
	if m.stepsLookupsInFlight != 1 {
		t.Fatalf("lookups in flight = %d, want 1 for the finished job", m.stepsLookupsInFlight)
	}
	if cmd == nil {
		t.Fatal("no lookup sent for the finished job")
	}

	m, cmd = prUpdateCmd(t, m, StepsUpdateMsg{
		Steps: lookupAnswers("completed", map[string]ghclient.CheckRunSteps{
			"CR_build": {Steps: makeSteps("s", "completed", "completed")},
		}),
		RateLimitRemaining: 4999,
	})
	if !m.quitting || !isQuit(cmd) {
		t.Error("did not quit once the final steps arrived")
	}
	if got := m.checkRuns[0].Steps[1].Status; got != "completed" {
		t.Errorf("final step status = %q, want completed", got)
	}
}

func TestPRQuitUnchangedWithStepsHidden(t *testing.T) {
	m := makePRStepsModel()
	done := time.Now()
	finished := ghclient.CheckRunInfo{
		Name: "build", Status: "completed", Conclusion: "success", CheckRunNodeID: "CR_build",
		StartedAt: ptrTime(done.Add(-time.Minute)), CompletedAt: &done,
	}
	m, cmd := prUpdateCmd(t, m, ChecksUpdateMsg{CheckRuns: []ghclient.CheckRunInfo{finished}, RateLimitRemaining: 5000})
	if !m.quitting || !isQuit(cmd) {
		t.Error("did not quit at once with steps hidden")
	}
}

func TestPRStepsLookupErrorIsNonFatal(t *testing.T) {
	m := makePRStepsModel()
	m.showSteps = true
	m.stepsLookupsInFlight = 1
	m.checkRuns = []ghclient.CheckRunInfo{{Name: "build", Status: "in_progress", CheckRunNodeID: "CR_build"}}

	m = prUpdate(t, m, StepsUpdateMsg{Err: errors.New("502 Bad Gateway"), RateLimitRemaining: 4000})
	if m.err != nil {
		t.Errorf("a steps error replaced the screen: m.err = %v", m.err)
	}
	if m.stepsLookupsInFlight != 0 {
		t.Errorf("lookups in flight = %d after the answer, want 0", m.stepsLookupsInFlight)
	}
	out := stripANSI(m.FullView())
	if !strings.Contains(out, "Steps fetch error: 502 Bad Gateway") {
		t.Errorf("footer missing the steps error, got:\n%s", out)
	}
	if !strings.Contains(out, "build") {
		t.Errorf("checks no longer shown, got:\n%s", out)
	}

	// The next successful lookup clears it.
	m.stepsLookupsInFlight = 1
	m = prUpdate(t, m, StepsUpdateMsg{RateLimitRemaining: 4000})
	if m.stepsErr != nil {
		t.Errorf("stepsErr = %v after a successful lookup, want nil", m.stepsErr)
	}
}

func TestPRViewRendersSteps(t *testing.T) {
	m := makePRStepsModel()
	m.checkRuns = []ghclient.CheckRunInfo{{
		Name: "build", WorkflowName: "CI", Status: "in_progress", CheckRunNodeID: "CR_build",
		Steps: makeSteps("step", "completed", "in_progress", "queued"), StepsFetched: true,
	}}

	if out := stripANSI(m.FullView()); strings.Contains(out, "step 1") {
		t.Errorf("steps shown while hidden, got:\n%s", out)
	}
	if out := stripANSI(m.FullView()); !strings.Contains(out, "Press s to show steps, q to quit") {
		t.Errorf("footer missing the steps key, got:\n%s", out)
	}

	m.showSteps = true
	out := stripANSI(m.FullView())
	for _, name := range []string{"step 1", "step 2", "step 3"} {
		if !strings.Contains(out, name) {
			t.Errorf("view missing %q, got:\n%s", name, out)
		}
	}
	if !strings.Contains(out, "Press s to hide steps, q to quit") {
		t.Errorf("footer missing the hide-steps hint, got:\n%s", out)
	}

	// Steps sit under the check name: the step icon in the name's column.
	// Measured in display cells, since the check's icon is multi-byte.
	lines := strings.Split(out, "\n")
	var checkLine, stepLine string
	for _, line := range lines {
		switch {
		case strings.Contains(line, "CI / build"):
			checkLine = line
		case strings.Contains(line, "step 1"):
			stepLine = line
		}
	}
	nameCol := strings.Index(checkLine, "CI / build")
	if nameCol < 0 || stepLine == "" {
		t.Fatalf("check or step line missing, got:\n%s", out)
	}
	want := runewidth.StringWidth(checkLine[:nameCol])
	if got := len(stepLine) - len(strings.TrimLeft(stepLine, " ")); got != want {
		t.Errorf("step indent = %d, want %d (the check name's column)", got, want)
	}
}

func TestRunStepsToggle(t *testing.T) {
	m := makeRunModel()
	m.runInfoLoaded = true
	m.runInfo = ghclient.RunInfo{DisplayTitle: "Steps Run"}
	m.jobs = []ghclient.WorkflowJobInfo{{
		Name: "build", WorkflowName: "CI", Status: "in_progress",
		Steps: makeSteps("step", "completed", "in_progress"),
	}}

	if out := stripANSI(m.FullView()); strings.Contains(out, "step 1") {
		t.Errorf("steps shown while hidden, got:\n%s", out)
	}
	if out := stripANSI(m.FullView()); !strings.Contains(out, "Press s to show steps, q to quit") {
		t.Errorf("footer missing the steps key, got:\n%s", out)
	}

	newModel, cmd := m.Update(keyS)
	rm := runModelFrom(t, newModel)
	if !rm.showSteps {
		t.Fatal("s did not turn steps on")
	}
	if cmd != nil {
		t.Error("run mode's toggle sent a command; its jobs already carry steps")
	}
	out := stripANSI(rm.FullView())
	for _, name := range []string{"step 1", "step 2"} {
		if !strings.Contains(out, name) {
			t.Errorf("view missing %q, got:\n%s", name, out)
		}
	}
	if !strings.Contains(out, "Press s to hide steps, q to quit") {
		t.Errorf("footer missing the hide-steps hint, got:\n%s", out)
	}

	if rm = pressRunKeys(t, rm, keyS); rm.showSteps {
		t.Error("a second s did not turn steps off")
	}
}

func TestStepsKeyInScrollHints(t *testing.T) {
	pr := NewModel(t.Context(), "t", "", "o", "r", 1, time.Second, stylesForTest(), false, true, nil, false, 0, 0, 0)
	run := NewRunModel(t.Context(), "t", "", "o", "r", 1, time.Second, stylesForTest(), false, true, nil)
	for name, hints := range map[string][]string{"pr": pr.hints, "run": run.hints} {
		found := false
		for _, h := range hints {
			if h == "s steps" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s mode's scroll hints %v lack the steps key", name, hints)
		}
	}
}
