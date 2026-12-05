package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
	"github.com/fini-net/gh-observer/v4/internal/timing"
	"github.com/mattn/go-runewidth"
	"github.com/muesli/termenv"
)

// ColumnWidths holds pre-calculated column widths for aligned rendering
type ColumnWidths struct {
	QueueWidth    int // Right-aligned queue latency
	NameWidth     int // Left-aligned check name
	DurationWidth int // Right-aligned duration
	AvgWidth      int // Right-aligned historical average
}

// maxCheckNameWidth caps the left-aligned name column. Shared by
// CalculateColumnWidths and widenForCopilotRow so the two paths can't
// drift on the cap and produce different geometries for the same row.
const maxCheckNameWidth = 60

// copilotRowKind is the Kind discriminator for synthetic Copilot review
// rows. Shared by renderCheckRun (which dispatches on it) and
// buildCopilotCheckRun (which sets it) so the two call sites can't drift
// on the literal string — same rationale as maxCheckNameWidth above.
const copilotRowKind = "review"

// FormatQueueLatency returns the queue time text or placeholder. The
// cycleStartTime parameter is the PR's cycle start anchor — the later of
// the head commit's push time and the PR's creation time (issue #518), not
// the commit-author time: for a queued check this shows "how long since the
// cycle began" (a stand-in for "how long until the check starts"), and for
// a started check it backs the QueueLatency calculation (check.StartedAt -
// cycleStart) which represents how long GitHub took to start the check
// after the CI cycle began.
func FormatQueueLatency(check ghclient.CheckRunInfo, cycleStartTime time.Time) string {
	if check.Status == "queued" {
		if !cycleStartTime.IsZero() {
			return timing.FormatDuration(time.Since(cycleStartTime))
		}
		return "-"
	}

	queueLatency := timing.QueueLatency(cycleStartTime, check)
	if queueLatency > 0 {
		return timing.FormatDuration(queueLatency)
	}
	return "-"
}

// FormatDuration returns the duration/runtime text or placeholder
func FormatDuration(check ghclient.CheckRunInfo) string {
	switch check.Status {
	case "completed":
		duration := timing.FinalDuration(check)
		if duration > 0 {
			return timing.FormatDuration(duration)
		}
		return "-"
	case "in_progress":
		runtime := timing.Runtime(check)
		if runtime > 0 {
			return timing.FormatDuration(runtime)
		}
		return "-"
	default:
		return "-"
	}
}

// GetCheckIcon returns the appropriate icon for a check run based on status and conclusion
func GetCheckIcon(status, conclusion string) string {
	switch status {
	case "completed":
		switch conclusion {
		case "success":
			return "✓"
		case "failure":
			return "✗"
		case "cancelled":
			return "⊗"
		case "skipped":
			return "⊘"
		case "timed_out":
			return "⏱"
		case "action_required":
			return "!"
		default:
			return "?"
		}
	case "in_progress":
		return "◐"
	case "queued", "waiting":
		return "⏸"
	default:
		return "?"
	}
}

// GetCopilotReviewIcon returns the icon for a Copilot review row.
//
// Reviews are a distinct concept from check runs, so this is separate
// from GetCheckIcon (issue #409). The terminal-state icons (✓/✗/💬/⊘/⚠)
// are keyed on review state, but the pending sub-states need to
// distinguish queued (still inside copilotInitialDelay, duration column
// shows "in 15s") from in_progress (actively polling) — keying only on
// ReviewState would show the in-progress spinner ◐ while the countdown
// reads "in 15s", which is mixed signals. So pending rows fall through
// to a status check: queued → ⏸, in_progress → ◐ (matching GetCheckIcon).
func GetCopilotReviewIcon(state, status string) string {
	switch state {
	case "approved":
		return "✓"
	case "changes_requested":
		return "✗"
	case "commented":
		return "💬"
	case "dismissed":
		return "⊘"
	case "stale":
		return "⚠"
	case "timed_out":
		return "⏱"
	case "pending":
		if status == "queued" {
			return "⏸"
		}
		return "◐"
	default:
		return "?"
	}
}

// newAltScreenView wraps content in a tea.View with AltScreen enabled. Every
// View() return path must use this (not tea.NewView directly) — bubbletea v2
// diffs AltScreen between frames and toggles terminal mode on any mismatch,
// so an inconsistent branch would flicker the terminal in and out of the
// alternate screen buffer instead of fixing issue #451's stale-frame bug.
func newAltScreenView(content string) tea.View {
	v := tea.NewView(content)
	v.AltScreen = true
	return v
}

// stripVariationSelectors removes U+FE0E (text presentation) and U+FE0F
// (emoji presentation) variation selectors from s. These modifier codepoints
// attach to a preceding base character (e.g. ☑ U+2611 + VS16 = ☑️) and can
// cause gh-observer's own width calculation (go-runewidth) to disagree with
// bubbletea's internal width/grapheme handling, producing off-by-one column
// errors during partial-line redraw (issue #451). This is a local
// mitigation, not a fix to either width library.
func stripVariationSelectors(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '︎' || r == '️' {
			return -1
		}
		return r
	}, s)
}

// FormatCheckName formats the check name as "Workflow / Job", "App / Job", or just "Job"
func FormatCheckName(check ghclient.CheckRunInfo) string {
	if check.WorkflowName != "" {
		return fmt.Sprintf("%s / %s", check.WorkflowName, check.Name)
	}
	if check.AppName != "" {
		return fmt.Sprintf("%s / %s", check.AppName, check.Name)
	}
	return check.Name
}

// FormatCheckNameWithTruncate formats the check name and truncates if needed
func FormatCheckNameWithTruncate(check ghclient.CheckRunInfo, maxWidth int) string {
	name := FormatCheckName(check)
	if runewidth.StringWidth(name) <= maxWidth {
		return name
	}

	prefix := ""
	if check.WorkflowName != "" {
		prefix = check.WorkflowName + " / "
	} else if check.AppName != "" {
		prefix = check.AppName + " / "
	}

	if prefix != "" {
		prefixWidth := runewidth.StringWidth(prefix)

		if prefixWidth >= maxWidth {
			return runewidth.Truncate(name, maxWidth, "…")
		}

		remainingWidth := maxWidth - prefixWidth
		jobName := check.Name
		if runewidth.StringWidth(jobName) <= remainingWidth {
			return prefix + jobName
		}
		return prefix + runewidth.Truncate(jobName, remainingWidth, "…")
	}

	return runewidth.Truncate(name, maxWidth, "…")
}

// FormatLink wraps text in an OSC 8 terminal hyperlink
func FormatLink(url, text string) string {
	if url == "" {
		return text
	}
	return termenv.Hyperlink(url, text)
}

// BuildNameColumn returns a left-aligned name column of exactly widths.NameWidth
// terminal display cells. If enableLinks is true and the check has a DetailsURL, the
// visible text is wrapped in an OSC 8 hyperlink; padding spaces are appended outside
// the link so that display-width measurement stays accurate for the rest of the line.
func BuildNameColumn(check ghclient.CheckRunInfo, widths ColumnWidths, enableLinks bool) string {
	name := FormatCheckNameWithTruncate(check, widths.NameWidth)
	paddingLen := max(widths.NameWidth-runewidth.StringWidth(name), 0)
	padding := strings.Repeat(" ", paddingLen)
	if enableLinks && check.DetailsURL != "" {
		return FormatLink(check.DetailsURL, name) + padding
	}
	return name + padding
}

// FormatAvg returns the historical average duration for a job, or "--" if unavailable.
func FormatAvg(check ghclient.CheckRunInfo, jobAverages map[string]time.Duration) string {
	if jobAverages == nil {
		return "--"
	}
	avg, ok := jobAverages[check.Name]
	if !ok {
		return "--"
	}
	return timing.FormatDuration(avg)
}

// CalculateColumnWidths scans all check runs and determines max width for each column
func CalculateColumnWidths(checkRuns []ghclient.CheckRunInfo, cycleStartTime time.Time, jobAverages map[string]time.Duration) ColumnWidths {
	const (
		minNameWidth = 20
		minTimeWidth = 5
	)

	widths := ColumnWidths{
		QueueWidth:    minTimeWidth,
		NameWidth:     minNameWidth,
		DurationWidth: minTimeWidth,
		AvgWidth:      minTimeWidth,
	}

	for _, check := range checkRuns {
		queueText := FormatQueueLatency(check, cycleStartTime)
		if runewidth.StringWidth(queueText) > widths.QueueWidth {
			widths.QueueWidth = runewidth.StringWidth(queueText)
		}

		name := FormatCheckName(check)
		nameLen := runewidth.StringWidth(name)
		if nameLen > widths.NameWidth && nameLen <= maxCheckNameWidth {
			widths.NameWidth = nameLen
		} else if nameLen > maxCheckNameWidth {
			widths.NameWidth = maxCheckNameWidth
		}

		durationText := FormatDuration(check)
		if runewidth.StringWidth(durationText) > widths.DurationWidth {
			widths.DurationWidth = runewidth.StringWidth(durationText)
		}

		avgText := FormatAvg(check, jobAverages)
		if runewidth.StringWidth(avgText) > widths.AvgWidth {
			widths.AvgWidth = runewidth.StringWidth(avgText)
		}
	}

	return widths
}

// FormatAlignedColumns formats the four columns with proper padding
func FormatAlignedColumns(queueText, nameText, durationText, avgText string, widths ColumnWidths) (string, string, string, string) {
	queuePadding := max(widths.QueueWidth-runewidth.StringWidth(queueText), 0)
	queueCol := strings.Repeat(" ", queuePadding) + queueText

	namePadding := max(widths.NameWidth-runewidth.StringWidth(nameText), 0)
	nameCol := nameText + strings.Repeat(" ", namePadding)

	durationPadding := max(widths.DurationWidth-runewidth.StringWidth(durationText), 0)
	durationCol := strings.Repeat(" ", durationPadding) + durationText

	avgPadding := max(widths.AvgWidth-runewidth.StringWidth(avgText), 0)
	avgCol := strings.Repeat(" ", avgPadding) + avgText

	return queueCol, nameCol, durationCol, avgCol
}

// FormatHeaderColumns formats the column headers with proper padding
func FormatHeaderColumns(widths ColumnWidths) (string, string, string, string) {
	queuePad := max(widths.QueueWidth-7, 0)
	headerQueue := strings.Repeat(" ", queuePad) + "Start"

	namePad := max(widths.NameWidth-12, 0)
	headerName := "Workflow/Job" + strings.Repeat(" ", namePad)

	durationPad := max(widths.DurationWidth-7, 0)
	headerDuration := strings.Repeat(" ", durationPad) + "ThisRun"

	avgPad := max(
		// "HistAvg" is 7 chars
		widths.AvgWidth-7, 0)
	headerAvg := strings.Repeat(" ", avgPad) + "HistAvg"

	return headerQueue, headerName, headerDuration, headerAvg
}

// FormatDescription truncates description to fit within the total visual width
func FormatDescription(description string, widths ColumnWidths) string {
	if description == "" {
		return ""
	}
	totalWidth := widths.QueueWidth + 1 + 1 + widths.NameWidth + 2 + widths.DurationWidth + 2 + widths.AvgWidth
	maxLen := max(totalWidth-4, 20)
	return runewidth.Truncate(description, maxLen, "…")
}

// SortCheckRuns sorts check runs with three criteria (issue #574):
// Primary: band, then duration ascending — completed jobs (final duration)
// and in_progress jobs with a historical average (average duration) share
// band 0, so the jobs expected to finish first float to the top and stay
// put while they run; in_progress jobs without an average follow in band 1
// keyed by elapsed runtime; queued and unknown statuses fall to band 2.
// While jobAverages is empty, in_progress rows keep their pre-#574
// elapsed-runtime key in band 0, so callers that pass nil (repo mode) or a
// gated map (Model.sortAverages — the historyFetchDelay startup window,
// --quick, or a rate-limited/errored fetch) keep the old ordering.
// Secondary: Status priority (in_progress > completed > queued > other)
// Tertiary: Job name alphabetically
func SortCheckRuns(checks []ghclient.CheckRunInfo, jobAverages map[string]time.Duration) {
	sort.Slice(checks, func(i, j int) bool {
		bi, di := sortKeyDuration(checks[i], jobAverages)
		bj, dj := sortKeyDuration(checks[j], jobAverages)
		if bi != bj {
			return bi < bj
		}
		if di != dj {
			return di < dj
		}
		si := statusPriority(checks[i].Status)
		sj := statusPriority(checks[j].Status)
		if si != sj {
			return si < sj
		}
		return FormatCheckName(checks[i]) < FormatCheckName(checks[j])
	})
}

// statusPriority returns a numeric priority for status sorting.
// Lower values appear first: in_progress (0) > completed (1) > queued (2) > other (3).
func statusPriority(status string) int {
	switch status {
	case "in_progress":
		return 0
	case "completed":
		return 1
	case "queued", "waiting":
		return 2
	default:
		return 3
	}
}

// sortKeyDuration returns a two-part key for sorting: a band and a
// duration. The band keeps the comparator a consistent total order while
// in_progress rows switch from elapsed runtime to historical average
// (issue #574): a running job with no average must sort after every
// running job that has one, and no single duration value can express that
// (averages can be arbitrarily large, elapsed times arbitrarily small —
// keying both by duration alone would also be intransitive once completed
// jobs mix in). Band 0: completed (final duration) and in_progress with an
// average (average duration), interleaved so completed rows keep their
// existing ordering. Band 1: in_progress without an average (elapsed
// runtime, the pre-#574 key). Band 2: queued/waiting/other — equal keys,
// so the status and name tiebreakers order them as before. An empty
// jobAverages keeps every in_progress row in band 0 keyed by elapsed
// runtime: exactly the pre-#574 behavior. Unknown or negative durations
// clamp to 0, matching the previous key.
func sortKeyDuration(check ghclient.CheckRunInfo, jobAverages map[string]time.Duration) (band int, duration time.Duration) {
	switch check.Status {
	case "completed":
		d := timing.FinalDuration(check)
		if d < 0 {
			d = 0
		}
		return 0, d
	case "in_progress":
		d := timing.Runtime(check)
		if d < 0 {
			d = 0
		}
		if len(jobAverages) == 0 {
			return 0, d
		}
		if avg, ok := jobAverages[check.Name]; ok {
			if avg < 0 {
				avg = 0
			}
			return 0, avg
		}
		return 1, d
	default:
		return 2, 0
	}
}
