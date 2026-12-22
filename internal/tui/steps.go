package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
	"github.com/fini-net/gh-observer/v4/internal/timing"
	"github.com/mattn/go-runewidth"
)

// This file holds the workflow-steps pieces shared by the three interactive
// modes' `s` toggle: rendering a job's steps beneath it (issues #651, #659)
// and, for the GraphQL-sourced PR checks of PR and repo mode, looking those
// steps up by check-run node ID. Run mode needs no lookup: the REST jobs
// response already carries every job's steps.

// stepsHints is the scroll-hint list for a mode with the steps toggle: the
// scroll keys first, then the toggle, since those are the keys beyond
// quitting that such a mode has.
var stepsHints = []string{"j/k scroll", "s steps", "^f/^b page", "^d/^u half", "gg/G top/bottom", "q quit"}

// stepsQuitHint is the footer's one-line hint while the view fits the
// terminal, naming the steps toggle along with quitting; when the view
// scrolls, scrollHint's key list mentions the same key instead.
func stepsQuitHint(showSteps bool) string {
	if showSteps {
		return "Press s to hide steps, q to quit"
	}
	return "Press s to show steps, q to quit"
}

// maxStepsShown caps how many of a job's steps are listed under it. A job
// with more shows the ones that matter now (stepWindow) rather than its
// first ones.
const maxStepsShown = 30

// renderSteps renders a job's workflow steps beneath its row, each line
// starting with indent: each step with its icon, name, and duration, in the
// styles jobs use. omitted counts the job's earliest steps that were never
// fetched. Returns "" for a job with no steps (third-party check runs,
// commit statuses), leaving such jobs rendered exactly as without the
// toggle. Callers decide whether steps are showing.
func renderSteps(styles Styles, steps []ghclient.StepInfo, omitted int, indent string, widths stepColumnWidths) string {
	if len(steps) == 0 {
		return ""
	}
	start, end, earlier, later := stepWindow(steps, omitted, maxStepsShown)

	var b strings.Builder
	if earlier > 0 {
		b.WriteString(renderStepsNote(styles, indent, fmt.Sprintf("… %d step%s earlier", earlier, pluralS(earlier))))
	}
	for _, step := range steps[start:end] {
		b.WriteString(renderStep(styles, step, indent, widths))
	}
	if later > 0 {
		b.WriteString(renderStepsNote(styles, indent, fmt.Sprintf("… %d more step%s", later, pluralS(later))))
	}
	return b.String()
}

// renderStepsNote renders a line standing in for steps left out of the list.
func renderStepsNote(styles Styles, indent, text string) string {
	return indent + styles.Queued.Render(text) + "\n"
}

// stepWindow picks which of a job's steps to list when there are more than
// limit of them. A job's steps run in order, so while it runs they read
// "finished, finished, …, the one running now, the ones yet to run". That
// step in progress and everything after it are what the viewer wants, so
// the window keeps them and gives up the oldest finished steps first; when
// the steps yet to run fill the window on their own, it starts at the step
// in progress. A job that has finished shows its last steps, unless a
// failed step falls outside them, in which case the window ends at that
// failure.
//
// omitted is the number of the job's earliest steps that were never
// fetched (CheckRunSteps.Omitted). The results are the window's bounds in
// steps and how many steps lie before it and after it, fetched or not.
func stepWindow(steps []ghclient.StepInfo, omitted, limit int) (start, end, before, after int) {
	n := len(steps)
	before = omitted
	if n <= limit {
		return 0, n, before, 0
	}
	if cur := slices.IndexFunc(steps, func(s ghclient.StepInfo) bool {
		return s.Status != "completed"
	}); cur >= 0 {
		if n-cur <= limit {
			start = n - limit
			return start, n, before + start, 0
		}
		return cur, cur + limit, before + cur, n - (cur + limit)
	}
	end = n
	if failed := slices.IndexFunc(steps, func(s ghclient.StepInfo) bool {
		return s.Status == "completed" && ghclient.FailureConclusion(s.Conclusion)
	}); failed >= 0 && failed < n-limit {
		end = failed + 1
	}
	start = max(end-limit, 0)
	return start, end, before + start, n - end
}

// renderStep renders one step row: icon, name, and duration, with the name
// and duration columns aligned by widths across the steps of the group.
// A step that has not run has no duration.
func renderStep(styles Styles, step ghclient.StepInfo, indent string, widths stepColumnWidths) string {
	style := styleForCheck(step.Status, step.Conclusion, styles)

	nameText := truncateToWidth(step.Name, widths.nameWidth)
	namePad := max(widths.nameWidth-runewidth.StringWidth(nameText), 0)
	nameCol := nameText + strings.Repeat(" ", namePad)

	durationText := formatStepDuration(step)
	durationPad := max(widths.durationWidth-runewidth.StringWidth(durationText), 0)
	durationCol := strings.Repeat(" ", durationPad) + durationText

	styledName := nameCol
	if ghclient.FailureConclusion(step.Conclusion) {
		styledName = style.Render(nameCol)
	}

	return indent + style.Render(stepIcon(step)) + " " + styledName + "  " + style.Render(durationCol) + "\n"
}

// stepIcon is a step's icon: the check-run icon for a step that has started
// or finished, and a dot for one that has not run yet.
func stepIcon(step ghclient.StepInfo) string {
	switch step.Status {
	case "completed", "in_progress":
		return GetCheckIcon(step.Status, step.Conclusion)
	default:
		return "·"
	}
}

// formatStepDuration returns a step's running time or how long it took;
// "-" when the step has started but its time is unknown, and "" for a
// step that has not run.
func formatStepDuration(step ghclient.StepInfo) string {
	switch step.Status {
	case "completed":
		if step.StartedAt != nil && step.CompletedAt != nil {
			if took := step.CompletedAt.Sub(*step.StartedAt); took > 0 {
				return timing.FormatDuration(took)
			}
		}
		return "-"
	case "in_progress":
		if step.StartedAt != nil {
			if elapsed := time.Since(*step.StartedAt); elapsed > 0 {
				return timing.FormatDuration(elapsed)
			}
		}
		return "-"
	default:
		return ""
	}
}

// stepColumnWidths holds widths for the two-column step layout.
type stepColumnWidths struct {
	nameWidth     int
	durationWidth int
}

// Bounds of the step name and duration columns.
const (
	minStepNameWidth     = 20
	maxStepNameWidth     = 60
	minStepDurationWidth = 5
)

// newStepColumnWidths returns the narrowest step layout; fit widens it.
func newStepColumnWidths() stepColumnWidths {
	return stepColumnWidths{nameWidth: minStepNameWidth, durationWidth: minStepDurationWidth}
}

// fit widens the columns to hold steps, so the steps under every job of a
// group line up. Durations of steps that have not run are blank and don't
// count.
func (w *stepColumnWidths) fit(steps []ghclient.StepInfo) {
	for _, step := range steps {
		nameLen := runewidth.StringWidth(step.Name)
		switch {
		case nameLen > maxStepNameWidth:
			w.nameWidth = maxStepNameWidth
		case nameLen > w.nameWidth:
			w.nameWidth = nameLen
		}
		if d := runewidth.StringWidth(formatStepDuration(step)); d > w.durationWidth {
			w.durationWidth = d
		}
	}
}

// calculateStepColumnWidths sizes the step columns for a group of checks.
func calculateStepColumnWidths(checks []ghclient.CheckRunInfo) stepColumnWidths {
	widths := newStepColumnWidths()
	for _, check := range checks {
		widths.fit(check.Steps)
	}
	return widths
}

// stepsAnswer is what one steps lookup found for a check run, and the
// state that check run was in when the lookup was sent (issue #651).
type stepsAnswer struct {
	ghclient.CheckRunSteps
	lookedUpAs string
}

// StepsUpdateMsg carries the workflow steps of PR checks, looked up by node
// ID while the steps toggle is on (issue #651). PR mode and repo mode both
// receive it; run mode's jobs, and repo mode's standalone runs, need no
// lookup: the REST jobs response already carries their steps.
type StepsUpdateMsg struct {
	Steps              map[string]stepsAnswer
	RateLimitRemaining int
	Err                error
}

// stepsTarget is a PR check to look up the steps of, and the state that
// check is in.
type stepsTarget struct {
	nodeID, status string
}

// collectHeldSteps adds the checks the steps lookup has answered to held,
// keyed by the check run's node ID, so what it found can outlive the
// checks update that next replaces them.
func collectHeldSteps(held map[string]ghclient.CheckRunInfo, checks []ghclient.CheckRunInfo) {
	for _, cr := range checks {
		if cr.CheckRunNodeID != "" && cr.StepsFetched {
			held[cr.CheckRunNodeID] = cr
		}
	}
}

// carryOverSteps copies what is known about steps from held onto the fresh
// checks of a poll, which never carry steps themselves. Steps are answered
// for a job in the state it was in. While its state is unchanged the answer
// stands; when it changes, as when a running job finishes, the job is
// looked up once more, so it doesn't show the steps of a moment ago for
// good.
func carryOverSteps(checks []ghclient.CheckRunInfo, held map[string]ghclient.CheckRunInfo) {
	for i := range checks {
		prev, ok := held[checks[i].CheckRunNodeID]
		if !ok {
			continue
		}
		checks[i].Steps, checks[i].StepsOmitted = prev.Steps, prev.StepsOmitted
		checks[i].StepsFetched = prev.StepsFetched && prev.Status == checks[i].Status
	}
}

// appendStepsTargets adds the checks whose steps to look up, each with the
// state it is in: those still queued or running, whose steps change as the
// job advances, and completed ones the lookup has not answered for yet. A
// completed check is asked about once, whether it turned out to have steps
// or not: a third-party app's check run has none, and asking again on
// every poll could not change that. Checks without a node ID (commit
// statuses, the synthetic Copilot row) are skipped.
func appendStepsTargets(targets []stepsTarget, checks []ghclient.CheckRunInfo) []stepsTarget {
	for _, cr := range checks {
		if cr.CheckRunNodeID == "" {
			continue
		}
		if cr.Status == "completed" && cr.StepsFetched {
			continue
		}
		targets = append(targets, stepsTarget{nodeID: cr.CheckRunNodeID, status: cr.Status})
	}
	return targets
}

// applyStepsAnswers stores the steps a lookup found on the checks it
// answered for, matched by node ID, and marks each one answered. Checks the
// lookup did not cover keep what they have.
//
// An answer describes a check run in the state it was in when asked about.
// Should the check have changed state since, as when a running job has
// finished, the answer is out of date for it and is ignored: applying it
// would leave a finished job showing the steps of a moment ago and mark it
// answered, so that its final steps were never fetched. A lookup for the
// job in its new state was sent when its state changed, or follows on the
// next poll. Answers for a check still in the state they were asked about
// are applied whatever order they arrive in: for a job still running the
// newest is only a poll away, and for one that has finished they are the
// same.
func applyStepsAnswers(checks []ghclient.CheckRunInfo, answers map[string]stepsAnswer) {
	for i, cr := range checks {
		answer, ok := answers[cr.CheckRunNodeID]
		if !ok || answer.lookedUpAs != cr.Status {
			continue
		}
		checks[i].Steps, checks[i].StepsOmitted, checks[i].StepsFetched = answer.Steps, answer.Omitted, true
	}
}

// fetchSteps looks up the workflow steps of PR checks by their node IDs
// (issue #651).
func fetchSteps(ctx context.Context, token, host string, targets []stepsTarget) tea.Cmd {
	return func() tea.Msg {
		nodeIDs := make([]string, len(targets))
		for i, target := range targets {
			nodeIDs[i] = target.nodeID
		}
		found, rateLimit, err := ghclient.FetchCheckRunSteps(ctx, token, host, nodeIDs)
		return StepsUpdateMsg{
			Steps:              stepsAnswers(found, targets),
			RateLimitRemaining: rateLimit,
			Err:                err,
		}
	}
}

// stepsAnswers pairs what a lookup found for each check with the state
// that check was in when the lookup was sent. A check the lookup got no
// answer for, such as one whose request failed, has no entry.
func stepsAnswers(found map[string]ghclient.CheckRunSteps, targets []stepsTarget) map[string]stepsAnswer {
	answers := make(map[string]stepsAnswer, len(found))
	for _, target := range targets {
		result, ok := found[target.nodeID]
		if !ok {
			continue
		}
		answers[target.nodeID] = stepsAnswer{CheckRunSteps: result, lookedUpAs: target.status}
	}
	return answers
}
