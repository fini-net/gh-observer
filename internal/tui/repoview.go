package tui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
	"github.com/fini-net/gh-observer/v4/internal/timing"
	"github.com/mattn/go-runewidth"
)

// View renders the repo-watch state: a repo header, a summary line, PR groups
// (each with its checks), standalone branch-run groups, the rate-limit
// indicator, an optional non-fatal fetch-error status line, and the quit hint.
//
// Repo mode is persistent: transient fetch errors (e.g. 504 Gateway Timeout)
// do NOT replace the screen. The last good state stays on screen and the
// error is surfaced as a red status line so the user knows something is wrong
// while polling continues and self-heals when the API returns.
func (m RepoModel) View() tea.View {
	if m.height == 0 {
		return newAltScreenView(m.renderHeader() + m.renderBody() + m.renderFooter())
	}
	return newAltScreenView(m.renderHeader() + m.viewport.View() + "\n" + strings.TrimSuffix(m.renderFooter(), "\n"))
}

// renderHeader renders the pinned repo header and summary line.
func (m RepoModel) renderHeader() string {
	var b strings.Builder

	utcTime := time.Now().UTC().Format("15:04:05 UTC")
	timeSinceUpdate := time.Since(m.lastUpdate)

	repoHeader := m.styles.Header.Render(fmt.Sprintf("%s/%s", m.owner, m.repo))
	prCount := len(m.prs)
	branchRunCount := len(m.standaloneRuns)

	summaryParts := []string{
		fmt.Sprintf("%d active PR%s", prCount, pluralS(prCount)),
	}
	if branchRunCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("%d branch run%s", branchRunCount, pluralS(branchRunCount)))
	}
	summaryParts = append(summaryParts, fmt.Sprintf("Updated %s ago", timing.FormatDuration(timeSinceUpdate)))
	summaryLine := strings.Join(summaryParts, "  •  ")

	fmt.Fprintf(&b, "%s %s\n", repoHeader, utcTime)
	fmt.Fprintf(&b, "%s\n", summaryLine)
	b.WriteString("\n")

	return b.String()
}

// renderBody renders the scrollable PR groups and standalone branch runs.
func (m RepoModel) renderBody() string {
	var b strings.Builder

	if len(m.prs) == 0 && len(m.standaloneRuns) == 0 {
		fmt.Fprintf(&b, "%s ", m.spinner.View())
		b.WriteString(m.styles.Running.Render("No active PRs or branch runs..."))
		b.WriteString("\n\n")
	} else {
		for _, prNum := range m.sortedPRNumbers() {
			m.renderPRGroup(&b, prNum, m.prs[prNum])
		}
		if len(m.standaloneRuns) > 0 {
			m.renderStandaloneRunsSection(&b)
		}
	}

	return b.String()
}

// renderFooter renders the pinned status lines and key hint.
func (m RepoModel) renderFooter() string {
	var b strings.Builder

	// Two-tier rate-limit indicator: red under minRateLimitForFetch, yellow
	// under rateWarningThreshold. Only render once we've actually received a
	// response — before that, rateLimitRemaining is the Go zero value (0) and
	// showing "[Rate limit: 0 remaining]" in red would be misleading.
	if m.fetchReceived {
		if m.rateLimitRemaining < minRateLimitForFetch {
			b.WriteString(m.styles.Failure.Render(fmt.Sprintf("  [Rate limit: %d remaining]", m.rateLimitRemaining)))
			b.WriteString("\n")
		} else if m.rateLimitRemaining < rateWarningThreshold {
			b.WriteString(m.styles.Running.Render(fmt.Sprintf("  [Rate limit: %d remaining]", m.rateLimitRemaining)))
			b.WriteString("\n")
		}
	}

	// Non-fatal fetch error status line. The last good state remains on
	// screen above this line; polling continues and the relevant source's
	// line clears on its next success. The fetch sources (GraphQL PR
	// checks, REST standalone runs, and the steps lookup) track errors
	// independently so a success from one cannot mask an ongoing error
	// from another. Render whichever source's error is most recent,
	// prefixed by the source.
	var err error
	var errAt time.Time
	var source string
	for _, s := range []struct {
		err    error
		at     time.Time
		source string
	}{
		{m.fetchErrChecks, m.fetchErrChecksAt, "PR checks"},
		{m.fetchErrRuns, m.fetchErrRunsAt, "Repo runs"},
		{m.fetchErrSteps, m.fetchErrStepsAt, "Steps"},
	} {
		if s.err != nil && (err == nil || s.at.After(errAt)) {
			err, errAt, source = s.err, s.at, s.source
		}
	}
	if err != nil {
		errText := truncateFetchError(err.Error(), 70)
		age := timing.FormatDuration(time.Since(errAt))
		b.WriteString(m.styles.Failure.Render(fmt.Sprintf("  [%s fetch error: %s — %s ago]", source, errText, age)))
		b.WriteString("\n")
	}

	b.WriteString("\n")

	if !m.quitting {
		if m.scrollable() {
			b.WriteString(m.scrollHint())
			b.WriteString("\n")
		} else {
			b.WriteString(m.quitHint())
			b.WriteString("\n")
		}
	}

	return b.String()
}

// quitHint is the footer's one-line hint while the view fits the terminal.
// It names the steps toggle (issue #651) along with quitting; when the view
// scrolls, scrollHint's key list mentions the same key instead.
func (m RepoModel) quitHint() string {
	if m.showSteps {
		return "Press s to hide steps, q to quit"
	}
	return "Press s to show steps, q to quit"
}

// truncateFetchError shortens an error message to fit within maxWidth terminal
// display cells, appending an ellipsis if truncation occurs. GitHub 504 errors
// embed a large HTML body that would otherwise span many terminal lines.
func truncateFetchError(s string, maxWidth int) string {
	if runewidth.StringWidth(s) <= maxWidth {
		return s
	}
	return runewidth.Truncate(s, maxWidth, "…")
}

// renderPRGroup renders a single PR's header and its (already fade-filtered) checks.
// CheckRuns (GraphQL-sourced) and ExtraCheckRuns (REST-sourced extras like
// Copilot, attached by dedupeAndAttachExtraJobs) are merged for display. Extras
// are fade-filtered at the runs-poll, so no second fade pass is needed here.
func (m RepoModel) renderPRGroup(b *strings.Builder, prNum int, prData PRViewData) {
	prHeader := m.styles.Header.Render(fmt.Sprintf("PR #%d: %s", prNum, prData.Title))
	b.WriteString(prHeader)
	b.WriteString("\n")

	merged := make([]ghclient.CheckRunInfo, 0, len(prData.CheckRuns)+len(prData.ExtraCheckRuns))
	merged = append(merged, prData.CheckRuns...)
	merged = append(merged, prData.ExtraCheckRuns...)
	if len(merged) == 0 {
		b.WriteString("  No checks\n\n")
		return
	}

	// nil averages: repo mode has no historical averages, so running rows
	// keep the elapsed-runtime ordering (issue #574).
	SortCheckRuns(merged, nil)
	widths := CalculateColumnWidths(merged, prData.CycleStartTime, nil)
	stepWidths := calculateStepColumnWidths(merged)

	for _, check := range merged {
		line := m.renderRepoCheckRun(check, prData.CycleStartTime, widths)
		b.WriteString(line)
		b.WriteString(m.renderSteps(check, stepWidths))
	}

	b.WriteString("\n")
}

// renderRepoCheckRun renders one PR check row, indented two spaces under the PR header.
// Reuses display.go helpers (no HistAvg column — jobAverages is nil in repo mode).
func (m RepoModel) renderRepoCheckRun(check ghclient.CheckRunInfo, cycleStartTime time.Time, widths ColumnWidths) string {
	nameCol := BuildNameColumn(check, widths, m.enableLinks)
	queueText := FormatQueueLatency(check, cycleStartTime)
	durationText := FormatDuration(check)
	avgText := FormatAvg(check, nil)

	icon := GetCheckIcon(check.Status, check.Conclusion)
	style := styleForCheck(check.Status, check.Conclusion, m.styles)

	queueCol, _, durationCol, avgCol := FormatAlignedColumns(queueText, FormatCheckNameWithTruncate(check, widths.NameWidth), durationText, avgText, widths)

	styledIcon := style.Render(icon)
	styledDuration := style.Render(durationCol)
	styledAvg := style.Render(avgCol)

	styledName := nameCol
	if check.Conclusion == "failure" || check.Conclusion == "timed_out" {
		styledName = style.Render(nameCol)
	}

	return "  " + queueCol + " " + styledIcon + " " + styledName + "  " + styledDuration + "  " + styledAvg + "\n"
}

// renderStandaloneRunsSection renders standalone (non-PR) workflow runs as
// branch → commit → jobs (issue #621): a "Branch: name" header, then one row
// per head commit, then every job from every run on that commit.
func (m RepoModel) renderStandaloneRunsSection(b *strings.Builder) {
	for _, branch := range m.groupStandaloneRuns() {
		m.renderBranchGroup(b, branch)
	}
}

// renderBranchGroup renders a "Branch: name" header followed by its commits
// (newest first), each with the jobs of all its runs.
func (m RepoModel) renderBranchGroup(b *strings.Builder, branch branchGroup) {
	b.WriteString(m.styles.Header.Render(fmt.Sprintf("Branch: %s", branch.Name)))
	b.WriteString("\n")

	for _, commit := range branch.Commits {
		m.renderCommitHeader(b, commit)

		rows := commit.jobRows()
		widths := calculateBranchRunColumnWidths(rows)
		jobs := make([]ghclient.CheckRunInfo, len(rows))
		for i, row := range rows {
			jobs[i] = row.job
		}
		stepWidths := calculateStepColumnWidths(jobs)
		for _, row := range rows {
			b.WriteString(m.renderBranchRunJob(row, widths))
			b.WriteString(m.renderSteps(row.job, stepWidths))
		}
	}

	b.WriteString("\n")
}

// renderCommitHeader renders the commit row: icon, short SHA, title and the
// time across the commit's runs, indented two spaces under the branch header.
func (m RepoModel) renderCommitHeader(b *strings.Builder, commit commitGroup) {
	status, conclusion := aggregateStatus(commit.runs)
	icon := GetCheckIcon(status, conclusion)
	style := styleForCheck(status, conclusion, m.styles)

	sha := commit.sha
	switch {
	case len(sha) > shortSHALength:
		sha = sha[:shortSHALength]
	case sha == "":
		sha = "(no commit)"
	}

	// Stripped at render time, not at ingestion, for the same reason as PR
	// titles: the run data is read fresh from ghclient each render.
	text := sha
	if title := commit.title(); title != "" {
		text += " " + runewidth.Truncate(stripVariationSelectors(title), maxCommitTitleWidth, "…")
	}

	fmt.Fprintf(b, "  %s %s  %s\n", style.Render(icon), style.Render(text),
		style.Render(formatCommitDuration(commit.runs)))
}

// branchGroup is one "Branch:" section of the standalone runs.
type branchGroup struct {
	Name    string
	Commits []commitGroup
}

// commitGroup is every standalone run that shares one head commit, plus the
// ordering key. earliest is the earliest CreatedAt among the runs (zero when
// none reports one), so commits sort newest first.
type commitGroup struct {
	sha      string
	runs     []ghclient.BranchRunData
	earliest time.Time
}

// shortSHALength is how many characters of a head SHA the commit row shows.
const shortSHALength = 7

// maxCommitTitleWidth caps the commit row's title, in terminal cells, so a
// long subject can't push the duration off the right edge of the screen.
const maxCommitTitleWidth = 60

// groupStandaloneRuns groups the standalone runs by branch, then by head
// commit (issue #621). Branches are alphabetical, commits newest first (by
// the earliest CreatedAt among their runs, then by SHA so the order is
// stable), and a commit's runs by run ID, i.e. the order GitHub created
// them. A missing branch label groups under "(unknown)"; a missing SHA
// groups all such runs into one commit.
func (m RepoModel) groupStandaloneRuns() []branchGroup {
	branches := make(map[string]map[string]*commitGroup)
	var names []string
	for _, run := range m.standaloneRuns {
		name := run.HeadBranch
		if name == "" {
			name = "(unknown)"
		}
		commits, ok := branches[name]
		if !ok {
			commits = make(map[string]*commitGroup)
			branches[name] = commits
			names = append(names, name)
		}
		commit, ok := commits[run.HeadSHA]
		if !ok {
			commit = &commitGroup{sha: run.HeadSHA}
			commits[run.HeadSHA] = commit
		}
		commit.runs = append(commit.runs, run)
		if !run.CreatedAt.IsZero() && (commit.earliest.IsZero() || run.CreatedAt.Before(commit.earliest)) {
			commit.earliest = run.CreatedAt
		}
	}
	sort.Strings(names)

	groups := make([]branchGroup, 0, len(names))
	for _, name := range names {
		group := branchGroup{Name: name}
		for _, commit := range branches[name] {
			sort.SliceStable(commit.runs, func(i, j int) bool {
				return commit.runs[i].RunID < commit.runs[j].RunID
			})
			group.Commits = append(group.Commits, *commit)
		}
		sort.SliceStable(group.Commits, func(i, j int) bool {
			return group.Commits[i].newerThan(group.Commits[j])
		})
		groups = append(groups, group)
	}
	return groups
}

// newerThan reports whether commit c should be listed before commit o: the
// one with the more recent earliest run creation first, then the lower SHA,
// with commits that have no creation time (only fixtures) sorting last.
func (c commitGroup) newerThan(o commitGroup) bool {
	switch {
	case c.earliest.IsZero() && o.earliest.IsZero():
		return c.sha < o.sha
	case c.earliest.IsZero():
		return false
	case o.earliest.IsZero():
		return true
	case !c.earliest.Equal(o.earliest):
		return c.earliest.After(o.earliest)
	default:
		return c.sha < o.sha
	}
}

// titledFromPush reports whether the commit is named after one of its push
// runs, whose DisplayTitle is the commit's subject line.
func (c commitGroup) titledFromPush() bool {
	for _, run := range c.runs {
		if run.Event == "push" && firstLine(run.DisplayTitle) != "" {
			return true
		}
	}
	return false
}

// title returns the commit row's title: the commit subject when a push run
// supplies one, otherwise the workflow names of its runs with their events
// (e.g. "govulncheck (schedule)") — DisplayTitle is the commit message only
// for push events; for scheduled, dispatched and issue-triggered runs it is
// the workflow's name, a branch, or an issue's title. Names and events are
// each listed once, in the order their runs appear.
func (c commitGroup) title() string {
	if c.titledFromPush() {
		for _, run := range c.runs {
			if run.Event == "push" {
				if subject := firstLine(run.DisplayTitle); subject != "" {
					return subject
				}
			}
		}
	}

	var names, events []string
	for _, run := range c.runs {
		name := run.WorkflowName
		if name == "" {
			name = run.DisplayTitle
		}
		if name = firstLine(name); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
		// A push is never annotated, whichever row it ends up naming.
		if event := run.Event; event != "" && event != "push" && !slices.Contains(events, event) {
			events = append(events, event)
		}
	}
	title := strings.Join(names, ", ")
	if len(events) > 0 {
		title += fmt.Sprintf(" (%s)", strings.Join(events, ", "))
	}
	return title
}

// jobRows lists the rows under the commit in display order. A commit named
// after a push loses its runs' event annotations, so runs on the same commit
// triggered another way (a nightly schedule on main's head, a workflow run
// when an issue is opened) carry their event on each of their rows instead,
// e.g. "govulncheck / scan (schedule)". An active run whose jobs have not
// arrived yet gets one waiting row naming the run, so a queued workflow is
// never invisible just because the commit's other runs have jobs.
func (c commitGroup) jobRows() []branchJobRow {
	annotate := c.titledFromPush()
	var rows []branchJobRow
	for _, run := range c.runs {
		suffix := ""
		if annotate && run.Event != "push" && run.Event != "" {
			suffix = fmt.Sprintf(" (%s)", run.Event)
		}
		for _, job := range run.Jobs {
			rows = append(rows, branchJobRow{job: job, label: formatBranchJobName(job) + suffix})
		}
		if len(run.Jobs) == 0 && isActiveBranchRun(run.Status) {
			name := run.WorkflowName
			if name == "" {
				name = run.DisplayTitle
			}
			rows = append(rows, branchJobRow{
				job:     ghclient.CheckRunInfo{Status: run.Status, Conclusion: run.Conclusion},
				label:   firstLine(name) + suffix,
				waiting: true,
			})
		}
	}
	return rows
}

// waitingForJobsText stands in for a duration while a run has no jobs yet.
const waitingForJobsText = "Waiting for jobs..."

// aggregateStatus folds a commit's runs and their jobs into the synthetic
// status/conclusion pair its row is drawn with, so the row reuses
// GetCheckIcon and styleForCheck. It is worst-of: any failed run or job;
// otherwise running; otherwise queued. Once everything has completed it
// is cancelled if anything was; success if any job succeeded — a
// conditionally skipped job or a path-filtered workflow doesn't take the
// ✓ away from a commit whose other jobs passed; otherwise skipped if
// anything was, then neutral. A job's own conclusion is more telling than
// its run's (a timed-out job reads "failure" at the run level), so a
// failure seen on a job is reported over one seen on a run.
func aggregateStatus(runs []ghclient.BranchRunData) (string, string) {
	var all, jobFailures statusTally
	for _, run := range runs {
		all.see(run.Status, run.Conclusion)
		for _, job := range run.Jobs {
			all.see(job.Status, job.Conclusion)
			jobFailures.see(job.Status, job.Conclusion)
		}
	}
	return all.result(jobFailures.failure)
}

// statusTally is a running summary of the statuses and conclusions seen so
// far, from which aggregateStatus picks its worst-of result.
type statusTally struct {
	failure   string // the first failure conclusion seen
	cancelled bool
	succeeded bool
	skipped   bool
	neutral   bool
	running   bool
	queued    bool
}

// see records one status and its conclusion (empty while not completed).
func (t *statusTally) see(status, conclusion string) {
	switch status {
	case "completed":
		switch {
		case ghclient.FailureConclusion(conclusion):
			if t.failure == "" {
				t.failure = conclusion
			}
		case conclusion == "cancelled":
			t.cancelled = true
		case conclusion == "success", conclusion == "":
			t.succeeded = true
		case conclusion == "skipped":
			t.skipped = true
		default:
			t.neutral = true
		}
	case "in_progress":
		t.running = true
	default:
		t.queued = true
	}
}

// result returns the worst-of status/conclusion pair for what was seen, an
// empty tally being queued. A preferred failure (one seen on a job) is
// reported over the tally's own.
func (t statusTally) result(preferredFailure string) (string, string) {
	failure := preferredFailure
	if failure == "" {
		failure = t.failure
	}
	switch {
	case failure != "":
		return "completed", failure
	case t.running:
		return "in_progress", ""
	case t.queued:
		return "queued", ""
	case t.cancelled:
		return "completed", "cancelled"
	case t.succeeded:
		return "completed", "success"
	case t.skipped:
		return "completed", "skipped"
	case t.neutral:
		return "completed", "neutral"
	default:
		return "queued", ""
	}
}

// formatCommitDuration returns the time across a commit's runs: elapsed
// since its first run started while any is still queued or running, and the
// total from that start to when its last run finished once all have
// completed. Queued runs that have not started count from their creation.
// "-" when no timestamp is known, or the time is not positive.
func formatCommitDuration(runs []ghclient.BranchRunData) string {
	var start, end time.Time
	active := false
	for _, run := range runs {
		at := run.RunStartedAt
		if at.IsZero() {
			at = run.CreatedAt
		}
		if !at.IsZero() && (start.IsZero() || at.Before(start)) {
			start = at
		}
		if isActiveBranchRun(run.Status) {
			active = true
		} else if finished := runCompletionTime(run); finished.After(end) {
			end = finished
		}
	}
	if start.IsZero() {
		return "-"
	}
	if !active && !end.IsZero() {
		if total := end.Sub(start); total > 0 {
			return timing.FormatDuration(total)
		}
		return "-"
	}
	if runtime := time.Since(start); runtime > 0 {
		return timing.FormatDuration(runtime)
	}
	return "-"
}

// firstLine returns the first line of s, trimmed.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(line)
}

// branchJobRow is one row of a commit group's job list: either a job with
// the label it renders under, normally "Workflow / Job" (formatBranchJobName),
// or — when waiting is set — a stand-in for an active run whose jobs have
// not arrived yet, labelled with the run's name.
type branchJobRow struct {
	job     ghclient.CheckRunInfo
	label   string
	waiting bool
}

// renderBranchRunJob renders a single job row under a commit row, indented
// four spaces, with its name and duration columns aligned by widths. A
// waiting row shows "Waiting for jobs..." in place of a duration.
func (m RepoModel) renderBranchRunJob(row branchJobRow, widths branchRunColumnWidths) string {
	job := row.job
	icon := GetCheckIcon(job.Status, job.Conclusion)
	style := styleForCheck(job.Status, job.Conclusion, m.styles)

	nameText := truncateToWidth(row.label, widths.nameWidth)
	namePad := max(widths.nameWidth-runewidth.StringWidth(nameText), 0)
	nameCol := nameText + strings.Repeat(" ", namePad)

	durationText := formatBranchJobDuration(job)
	if row.waiting {
		durationText = waitingForJobsText
	}
	durationPad := max(widths.durationWidth-runewidth.StringWidth(durationText), 0)
	durationCol := strings.Repeat(" ", durationPad) + durationText

	styledIcon := style.Render(icon)
	styledDuration := style.Render(durationCol)

	styledName := nameCol
	if job.Conclusion == "failure" || job.Conclusion == "timed_out" {
		styledName = style.Render(nameCol)
	}

	return "    " + styledIcon + " " + styledName + "  " + styledDuration + "\n"
}

// maxStepsShown caps how many of a job's steps are listed under it. A job
// with more shows the ones that matter now (stepWindow) rather than its
// first ones.
const maxStepsShown = 30

// renderSteps renders a check's workflow steps beneath its job row, six
// spaces in, when the steps toggle is on (issue #651): each step with its
// icon, name, and duration, in the styles jobs use. Returns "" when steps
// are hidden or the check has none (third-party check runs, commit
// statuses), leaving such checks rendered exactly as without the toggle.
func (m RepoModel) renderSteps(check ghclient.CheckRunInfo, widths stepColumnWidths) string {
	if !m.showSteps || len(check.Steps) == 0 {
		return ""
	}
	start, end, earlier, later := stepWindow(check.Steps, check.StepsOmitted, maxStepsShown)

	var b strings.Builder
	if earlier > 0 {
		b.WriteString(m.renderStepsNote(fmt.Sprintf("… %d step%s earlier", earlier, pluralS(earlier))))
	}
	for _, step := range check.Steps[start:end] {
		b.WriteString(m.renderStep(step, widths))
	}
	if later > 0 {
		b.WriteString(m.renderStepsNote(fmt.Sprintf("… %d more step%s", later, pluralS(later))))
	}
	return b.String()
}

// renderStepsNote renders a line standing in for steps left out of the list.
func (m RepoModel) renderStepsNote(text string) string {
	return "      " + m.styles.Queued.Render(text) + "\n"
}

// stepWindow picks which of a job's steps to list when there are more than
// limit of them. A job's steps run in order, so while it runs they read
// "finished,
// finished, …, the one running now, the ones yet to run". That step in
// progress and everything after it are what the viewer wants, so the window
// keeps them and gives up the oldest finished steps first; when the steps
// yet to run fill the window on their own, it starts at the step in
// progress. A job that has finished shows its last steps, unless a failed
// step falls outside them, in which case the window ends at that failure.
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
func (m RepoModel) renderStep(step ghclient.StepInfo, widths stepColumnWidths) string {
	style := styleForCheck(step.Status, step.Conclusion, m.styles)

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

	return "      " + style.Render(stepIcon(step)) + " " + styledName + "  " + style.Render(durationCol) + "\n"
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

// calculateStepColumnWidths scans the steps of a group's checks to size the
// name and duration columns, so the steps under every job line up. Durations
// of steps that have not run are blank and don't count.
func calculateStepColumnWidths(checks []ghclient.CheckRunInfo) stepColumnWidths {
	const (
		minNameWidth     = 20
		maxNameWidth     = 60
		minDurationWidth = 5
	)

	widths := stepColumnWidths{
		nameWidth:     minNameWidth,
		durationWidth: minDurationWidth,
	}
	for _, check := range checks {
		for _, step := range check.Steps {
			nameLen := runewidth.StringWidth(step.Name)
			switch {
			case nameLen > maxNameWidth:
				widths.nameWidth = maxNameWidth
			case nameLen > widths.nameWidth:
				widths.nameWidth = nameLen
			}
			if d := runewidth.StringWidth(formatStepDuration(step)); d > widths.durationWidth {
				widths.durationWidth = d
			}
		}
	}
	return widths
}

// styleForCheck returns the lipgloss style for a status/conclusion pair.
func styleForCheck(status, conclusion string, styles Styles) lipgloss.Style {
	switch status {
	case "completed":
		switch conclusion {
		case "success":
			return styles.Success
		case "failure", "timed_out":
			return styles.Failure
		case "action_required":
			return styles.Running
		default:
			return styles.Queued
		}
	case "in_progress":
		return styles.Running
	case "queued", "waiting":
		return styles.Queued
	default:
		return styles.Queued
	}
}

// formatBranchJobName formats a job name as "Workflow / Job" or "Job".
func formatBranchJobName(job ghclient.CheckRunInfo) string {
	if job.WorkflowName != "" {
		return fmt.Sprintf("%s / %s", job.WorkflowName, job.Name)
	}
	return job.Name
}

// truncateToWidth truncates s to maxWidth terminal cells with an ellipsis.
func truncateToWidth(s string, maxWidth int) string {
	if runewidth.StringWidth(s) <= maxWidth {
		return s
	}
	return runewidth.Truncate(s, maxWidth, "…")
}

// formatBranchJobDuration returns a display duration for a single job.
func formatBranchJobDuration(job ghclient.CheckRunInfo) string {
	switch job.Status {
	case "completed":
		if job.StartedAt != nil && job.CompletedAt != nil {
			d := job.CompletedAt.Sub(*job.StartedAt)
			if d > 0 {
				return timing.FormatDuration(d)
			}
		}
		return "-"
	case "in_progress":
		if job.StartedAt != nil {
			runtime := time.Since(*job.StartedAt)
			if runtime > 0 {
				return timing.FormatDuration(runtime)
			}
		}
		return "-"
	default:
		return "-"
	}
}

// branchRunColumnWidths holds widths for the two-column branch-run job layout.
type branchRunColumnWidths struct {
	nameWidth     int
	durationWidth int
}

// calculateBranchRunColumnWidths scans a commit's job rows to size the name
// and duration columns, so every job under the commit lines up.
func calculateBranchRunColumnWidths(rows []branchJobRow) branchRunColumnWidths {
	const (
		minNameWidth     = 20
		maxNameWidth     = 60
		minDurationWidth = 5
	)

	widths := branchRunColumnWidths{
		nameWidth:     minNameWidth,
		durationWidth: minDurationWidth,
	}

	for _, row := range rows {
		nameLen := runewidth.StringWidth(row.label)
		if nameLen > widths.nameWidth && nameLen <= maxNameWidth {
			widths.nameWidth = nameLen
		} else if nameLen > maxNameWidth {
			widths.nameWidth = maxNameWidth
		}

		// A waiting row's text overflows the duration column rather than
		// sizing it, so one queued run can't push every duration right.
		if row.waiting {
			continue
		}
		durationText := formatBranchJobDuration(row.job)
		if runewidth.StringWidth(durationText) > widths.durationWidth {
			widths.durationWidth = runewidth.StringWidth(durationText)
		}
	}

	return widths
}

// pluralS returns "s" when n != 1, else "".
func pluralS(n int) string {
	if n != 1 {
		return "s"
	}
	return ""
}
