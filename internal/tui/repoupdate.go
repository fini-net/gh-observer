package tui

import (
	"context"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/fini-net/gh-observer/v4/internal/debug"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
)

// RepoTickMsg is sent on each repo-mode poll interval.
type RepoTickMsg time.Time

// RepoChecksUpdateMsg carries PR check data from the batched GraphQL query.
type RepoChecksUpdateMsg struct {
	PRData             map[int]ghclient.PRCheckData
	RateLimitRemaining int
	Err                error
}

// RepoRunsUpdateMsg carries standalone (non-PR) workflow runs from REST.
type RepoRunsUpdateMsg struct {
	Runs               []ghclient.BranchRunData
	RateLimitRemaining int
	Err                error
}

// stepsAnswer is what one steps lookup found for a check run, and the
// state that check run was in when the lookup was sent (issue #651).
type stepsAnswer struct {
	ghclient.CheckRunSteps
	lookedUpAs string
}

// RepoStepsUpdateMsg carries the workflow steps of PR checks, looked up by
// node ID while the steps toggle is on (issue #651). Standalone runs' jobs
// need no lookup: the REST jobs response already carries their steps.
type RepoStepsUpdateMsg struct {
	Steps              map[string]stepsAnswer
	RateLimitRemaining int
	Err                error
}

// Init kicks off the spinner, the first PR fetch, the first standalone-runs
// fetch, and the tick that drives subsequent polls.
func (m RepoModel) Init() tea.Cmd {
	return tea.Batch(
		m.spinner.Tick,
		fetchRepoCheckRuns(m.ctx, m.token, m.host, m.owner, m.repo),
		fetchRepoRuns(m.ctx, m.token, m.host, m.owner, m.repo, m.fadeWindow()),
		repoTick(m.refreshInterval),
	)
}

// Update handles a message and then syncs the viewport on the model it
// returns, so the body the viewport bakes always reflects the post-message
// state. Centralizing the sync here means no message path can forget it.
// The value/pointer split in the type switch matters: handlers with pointer
// receivers return *RepoModel while inline paths return RepoModel by
// value, and both the sync and the (possibly mutated) model must be the
// one handed back to the caller. syncViewport is a no-op until the first
// tea.WindowSizeMsg arrives.
func (m RepoModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	switch v := model.(type) {
	case RepoModel:
		v.syncViewport()
		return v, cmd
	case *RepoModel:
		v.syncViewport()
		return v, cmd
	}
	return model, cmd
}

// update dispatches a message to the appropriate repo-mode handler.
func (m RepoModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "s":
			// The steps toggle (issue #651). Handled here, above the scroll
			// keymap, so the key is consumed rather than passed down.
			m.showSteps = !m.showSteps
			if m.showSteps && !m.inRateLimitBackoff() {
				// Show steps as soon as they can be fetched rather than
				// after the next poll. Skipped while backing off: a lookup
				// now would spend quota the backoff is saving.
				return m, m.fetchStepsCmd()
			}
			return m, nil
		}
		return m, m.handleKey(msg)

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case RepoTickMsg:
		// Rate-limit backoff: triple the interval when quota is critically low.
		// Gate on fetchReceived so the zero-value rateLimitRemaining (0) before
		// the first successful response doesn't pin us in backoff forever and
		// suppress the fetch commands that would clear that initial state.
		if m.inRateLimitBackoff() {
			debug.Log("rate limit backoff (repo)", "remaining", m.rateLimitRemaining, "threshold", rateBackoffThreshold)
			return m, repoTick(m.refreshInterval * 3)
		}
		cmds := []tea.Cmd{
			fetchRepoCheckRuns(m.ctx, m.token, m.host, m.owner, m.repo),
			fetchRepoRuns(m.ctx, m.token, m.host, m.owner, m.repo, m.fadeWindow()),
			repoTick(m.refreshInterval),
		}
		return m, tea.Batch(cmds...)

	case RepoChecksUpdateMsg:
		return m.handleRepoChecksUpdate(msg)

	case RepoRunsUpdateMsg:
		return m.handleRepoRunsUpdate(msg)

	case RepoStepsUpdateMsg:
		return m.handleRepoStepsUpdate(msg)
	}

	return m, nil
}

// inRateLimitBackoff reports whether polling is slowed because the rate
// limit remaining is critically low.
func (m RepoModel) inRateLimitBackoff() bool {
	return m.fetchReceived && m.rateLimitRemaining < rateBackoffThreshold
}

// syncViewport sizes the viewport to the space between the pinned header and
// footer and refreshes its content. A no-op until the terminal size is known.
func (m *RepoModel) syncViewport() {
	m.sync(m.renderHeader(), m.renderBody(), m.renderFooter())
}

// handleRepoChecksUpdate applies fade-out filtering to PR checks and stores
// the surviving PRs in m.prs. A PR stays visible while it has at least one
// active (in_progress/queued) check, or a completed check whose CompletedAt
// is within the configured fade window (fadeSuccess or fadeFailure).
//
// Transient fetch errors (e.g. 504 Gateway Timeout) are non-fatal: the last
// good m.prs is preserved on screen, the error is surfaced via
// m.fetchErrChecks for the view to render as a status line, and polling
// continues. Only the PR-checks error is touched here; the standalone-runs
// error (m.fetchErrRuns) is managed by handleRepoRunsUpdate so a success
// from one source cannot mask an ongoing error from the other.
func (m *RepoModel) handleRepoChecksUpdate(msg RepoChecksUpdateMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.fetchErrChecks = msg.Err
		m.fetchErrChecksAt = time.Now()
		debug.Log("repo checks fetch error", "err", msg.Err)
		return m, nil
	}

	// Take the minimum across sources, but accept the first observed value
	// so the zero default doesn't pin rateLimitRemaining at 0 forever (which
	// would trigger permanent rate-limit backoff and show "0 remaining").
	// Mirrors handleRepoRunsUpdate so neither source can raise the value
	// past what the other already observed. Absent rate limits (enterprise
	// hosts with rate limiting disabled) are normalized at the source layer
	// (see normalizeRateLimit), so a 0 reaching here is a real exhausted
	// quota and is honored.
	if !m.fetchReceived || msg.RateLimitRemaining < m.rateLimitRemaining {
		m.rateLimitRemaining = msg.RateLimitRemaining
	}
	m.lastUpdate = time.Now()
	m.fetchErrChecks = nil
	m.fetchErrChecksAt = time.Time{}
	m.fetchReceived = true

	now := time.Now()
	// Steps are fetched apart from this query, so what is known about
	// them is carried over from the checks this update replaces
	// (issue #651).
	held := m.stepsHeld()
	activePRs := make(map[int]PRViewData)

	for prNum, prData := range msg.PRData {
		checkRuns := prData.CheckRuns
		// Repo mode never fetches workflow history (no HistAvg column), so
		// there are no averages to sort by — nil keeps in_progress rows on
		// the elapsed-runtime ordering (issue #574).
		SortCheckRuns(checkRuns, nil)

		var visible []ghclient.CheckRunInfo
		for _, cr := range checkRuns {
			if cr.Status == "in_progress" || cr.Status == "queued" || cr.Status == "waiting" {
				visible = append(visible, cr)
				continue
			}
			if cr.Status != "completed" {
				continue
			}
			fadeTimeout := m.fadeSuccess
			if ghclient.FailureConclusion(cr.Conclusion) {
				fadeTimeout = m.fadeFailure
			}
			if cr.CompletedAt != nil && now.Sub(*cr.CompletedAt) < fadeTimeout {
				visible = append(visible, cr)
			}
		}

		if len(visible) == 0 {
			continue
		}
		for i := range visible {
			prev, ok := held[visible[i].CheckRunNodeID]
			if !ok {
				continue
			}
			visible[i].Steps, visible[i].StepsOmitted = prev.Steps, prev.StepsOmitted
			// Steps are answered for a job in the state it was in. While
			// its state is unchanged the answer stands; when it changes,
			// as when a running job finishes, the job is looked up once
			// more, so it doesn't show the steps of a moment ago for good.
			visible[i].StepsFetched = prev.StepsFetched && prev.Status == visible[i].Status
		}
		view := PRViewData{
			Title:          stripVariationSelectors(prData.Title),
			CheckRuns:      visible,
			CycleStartTime: prData.CycleStartTime,
			HeadSHA:        prData.HeadSHA,
		}
		// Preserve extras carried over from the last runs-poll so they
		// don't flicker out between runs ticks. dedupeAndAttachExtraJobs
		// will refresh them on the next RepoRunsUpdateMsg.
		if prev, ok := m.prs[prNum]; ok {
			view.ExtraCheckRuns = prev.ExtraCheckRuns
		}
		activePRs[prNum] = view
	}

	m.prs = activePRs

	debug.Log("repo checks update", "total_prs", len(msg.PRData), "active_prs", len(activePRs),
		"rate_limit_remaining", msg.RateLimitRemaining)

	// With steps showing, each refresh of the checks is followed by a
	// lookup of the steps they lack, so new checks get theirs without
	// waiting for the next poll and no second timer is needed.
	return m, m.fetchStepsCmd()
}

// stepsHeld returns the visible PR checks the steps lookup has answered,
// keyed by the check run's node ID, so what it found can outlive the checks
// update that next replaces them.
func (m RepoModel) stepsHeld() map[string]ghclient.CheckRunInfo {
	held := make(map[string]ghclient.CheckRunInfo)
	for _, pr := range m.prs {
		for _, cr := range pr.CheckRuns {
			if cr.CheckRunNodeID != "" && cr.StepsFetched {
				held[cr.CheckRunNodeID] = cr
			}
		}
	}
	return held
}

// stepsTarget is a PR check to look up the steps of, and the state that
// check is in.
type stepsTarget struct {
	nodeID, status string
}

// fetchStepsCmd returns a lookup of the steps the view is missing, or nil
// when steps are hidden or nothing visible lacks them.
func (m RepoModel) fetchStepsCmd() tea.Cmd {
	if !m.showSteps {
		return nil
	}
	targets := m.stepsTargets()
	if len(targets) == 0 {
		return nil
	}
	return fetchRepoSteps(m.ctx, m.token, m.host, targets)
}

// stepsTargets lists the PR checks whose steps to look up, each with the
// state it is in: those still queued or running, whose steps change as the
// job advances, and completed ones the lookup has not answered for yet. A
// completed check is asked about once, whether it turned out to have steps
// or not: a third-party app's check run has none, and asking again on every
// poll could not change that. Checks without a node ID (commit statuses,
// and PR mode's checks) are skipped, as are extras under a PR, which come
// from the REST jobs path with their steps already.
func (m RepoModel) stepsTargets() []stepsTarget {
	var targets []stepsTarget
	for _, prNum := range m.sortedPRNumbers() {
		for _, cr := range m.prs[prNum].CheckRuns {
			if cr.CheckRunNodeID == "" {
				continue
			}
			if cr.Status == "completed" && cr.StepsFetched {
				continue
			}
			targets = append(targets, stepsTarget{nodeID: cr.CheckRunNodeID, status: cr.Status})
		}
	}
	return targets
}

// handleRepoStepsUpdate stores the steps found for the visible PR checks,
// matched by node ID, and marks each check it has an answer for. Checks the
// lookup did not cover (no longer visible, or replaced since) keep what
// they have.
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
//
// A failed lookup is non-fatal. It is made of several requests, so what
// the ones that succeeded found is still applied, and only the checks
// whose request failed are left for the next poll's lookup. The error is
// surfaced via m.fetchErrSteps for the footer.
func (m *RepoModel) handleRepoStepsUpdate(msg RepoStepsUpdateMsg) (tea.Model, tea.Cmd) {
	// The minimum across sources, as in the other two handlers. A steps
	// lookup only ever follows a successful checks update, so the zero
	// default before the first response has been replaced by now.
	if msg.RateLimitRemaining < m.rateLimitRemaining {
		m.rateLimitRemaining = msg.RateLimitRemaining
	}

	for prNum, pr := range m.prs {
		for i, cr := range pr.CheckRuns {
			answer, ok := msg.Steps[cr.CheckRunNodeID]
			if !ok || answer.lookedUpAs != cr.Status {
				continue
			}
			cr.Steps, cr.StepsOmitted, cr.StepsFetched = answer.Steps, answer.Omitted, true
			pr.CheckRuns[i] = cr
		}
		m.prs[prNum] = pr
	}

	if msg.Err != nil {
		m.fetchErrSteps = msg.Err
		m.fetchErrStepsAt = time.Now()
		debug.Log("repo steps fetch error", "err", msg.Err, "check_runs_found", len(msg.Steps))
		return m, nil
	}
	m.fetchErrSteps = nil
	m.fetchErrStepsAt = time.Time{}

	debug.Log("repo steps update", "check_runs", len(msg.Steps),
		"rate_limit_remaining", msg.RateLimitRemaining)

	return m, nil
}

// handleRepoRunsUpdate applies fade-out to standalone runs and stores the
// survivors in m.standaloneRuns. Runs are always kept while active. Once
// every run on a commit has completed, the commit fades as a unit
// (fadeRunsByCommit, issue #621) so one push's workflows can't vanish one
// at a time. Runs whose commit belongs to a tracked PR keep the older
// per-run rule — a completed run stays while RunStartedAt is within the
// fade window — because their leftover jobs are attached under the PR, not
// shown as a commit group.
//
// After fade-out, dedupeAndAttachExtraJobs reconciles the runs against the PR
// section (issue #331): jobs whose (HeadSHA, WorkflowName, Name) already appear
// in a tracked PR's CheckRuns are dropped from the standalone view, and any
// leftover "extra" jobs (e.g. Copilot) the PR GraphQL query missed are attached
// under their matching PR so they render in the PR group instead of a separate
// branch section. Runs whose commit matches no tracked PR stay standalone.
//
// Transient fetch errors are non-fatal: the last good m.standaloneRuns is
// preserved, the error is surfaced via m.fetchErrRuns, and polling continues.
// Only the standalone-runs error is touched here; the PR-checks error
// (m.fetchErrChecks) is managed by handleRepoChecksUpdate so a success from
// one source cannot mask an ongoing error from the other.
func (m *RepoModel) handleRepoRunsUpdate(msg RepoRunsUpdateMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.fetchErrRuns = msg.Err
		m.fetchErrRunsAt = time.Now()
		debug.Log("repo runs fetch error", "err", msg.Err)
		return m, nil
	}

	// Take the minimum across sources, but accept the first observed value
	// so the zero default doesn't pin rateLimitRemaining at 0 forever (which
	// would trigger permanent rate-limit backoff and show "0 remaining").
	// Absent rate limits (enterprise hosts with rate limiting disabled) are
	// normalized at the source layer (see normalizeRateLimit), so a 0
	// reaching here is a real exhausted quota and is honored.
	if !m.fetchReceived || msg.RateLimitRemaining < m.rateLimitRemaining {
		m.rateLimitRemaining = msg.RateLimitRemaining
	}
	m.lastUpdate = time.Now()
	m.fetchErrRuns = nil
	m.fetchErrRunsAt = time.Time{}
	m.fetchReceived = true

	now := time.Now()
	var prOwned, standalone []ghclient.BranchRunData
	for _, run := range msg.Runs {
		if m.prByHeadSHA(run.HeadSHA) == 0 {
			// Standalone commit. Every active or completed run is kept for
			// now: whether this commit has faded is a decision about all of
			// its runs together, made below.
			if isActiveBranchRun(run.Status) || run.Status == "completed" {
				standalone = append(standalone, run)
			}
			continue
		}

		// The commit is a tracked PR's head: its leftover jobs hang under
		// that PR, so the run fades on its own, as before #621.
		if isActiveBranchRun(run.Status) {
			prOwned = append(prOwned, run)
			continue
		}
		if run.Status != "completed" {
			continue
		}
		fadeTimeout := m.fadeSuccess
		if ghclient.FailureConclusion(run.Conclusion) {
			fadeTimeout = m.fadeFailure
		}
		if !run.RunStartedAt.IsZero() && now.Sub(run.RunStartedAt) < fadeTimeout {
			prOwned = append(prOwned, run)
		}
	}

	visible := make([]ghclient.BranchRunData, 0, len(prOwned)+len(standalone))
	visible = append(visible, prOwned...)
	visible = append(visible, fadeRunsByCommit(standalone, now, m.fadeSuccess, m.fadeFailure)...)
	m.standaloneRuns = m.dedupeAndAttachExtraJobs(visible)

	debug.Log("repo runs update", "total", len(msg.Runs), "visible", len(visible),
		"standalone", len(m.standaloneRuns),
		"rate_limit_remaining", msg.RateLimitRemaining)

	return m, nil
}

// isActiveBranchRun returns true for statuses that should always be shown.
func isActiveBranchRun(status string) bool {
	switch status {
	case "in_progress", "queued", "waiting", "pending":
		return true
	}
	return false
}

// fadeRunsByCommit drops standalone runs whose commit has faded from view,
// deciding per commit rather than per run (issue #621). A single push can
// start several workflows; fading their runs one at a time made a commit
// partially vanish, with its remaining jobs stripped of the context of the
// runs already gone. So the runs sharing a HeadSHA live and die together:
//
//   - a commit with any active run is kept whole, however long ago its
//     other runs completed;
//   - a commit whose runs have all completed is kept while less than one
//     fade window has passed since the LAST of them finished — the
//     failure window if any run failed, the success window otherwise.
//
// Input order is preserved, with a commit's runs kept adjacent. Runs with an
// empty HeadSHA share one group: REST always reports head_sha, so this only
// groups test fixtures that never set one. Only the runs that were fetched
// take part: FetchRepoWorkflowRuns returns active runs and runs created
// within the fade window, so an older finished sibling that has already
// dropped out of that query doesn't hold its commit on screen.
func fadeRunsByCommit(runs []ghclient.BranchRunData, now time.Time, fadeSuccess, fadeFailure time.Duration) []ghclient.BranchRunData {
	type commit struct {
		runs           []ghclient.BranchRunData
		active         bool
		failed         bool
		lastCompletion time.Time
	}
	var order []string
	groups := make(map[string]*commit)

	for _, run := range runs {
		sha := run.HeadSHA
		g, ok := groups[sha]
		if !ok {
			g = &commit{}
			groups[sha] = g
			order = append(order, sha)
		}
		g.runs = append(g.runs, run)
		if isActiveBranchRun(run.Status) {
			g.active = true
			continue
		}
		if ghclient.FailureConclusion(run.Conclusion) {
			g.failed = true
		}
		if finished := runCompletionTime(run); finished.After(g.lastCompletion) {
			g.lastCompletion = finished
		}
	}

	var visible []ghclient.BranchRunData
	for _, sha := range order {
		g := groups[sha]
		if g.active {
			visible = append(visible, g.runs...)
			continue
		}
		fadeTimeout := fadeSuccess
		if g.failed {
			fadeTimeout = fadeFailure
		}
		// A completed run with no timestamp at all (not from the API; only a
		// fixture) has nothing to measure the window from and is dropped.
		if !g.lastCompletion.IsZero() && now.Sub(g.lastCompletion) < fadeTimeout {
			visible = append(visible, g.runs...)
		}
	}
	return visible
}

// runCompletionTime returns when a completed run finished, as far as REST
// reports it: UpdatedAt, which is set when the run completes. It can move
// later (a re-run also makes the run active again, when its age no longer
// matters), so it is a close approximation rather than a guarantee.
// RunStartedAt is the fallback for runs from before the field was carried
// (fixtures); the zero time means unknown.
func runCompletionTime(run ghclient.BranchRunData) time.Time {
	if !run.UpdatedAt.IsZero() {
		return run.UpdatedAt
	}
	return run.RunStartedAt
}

// repoTick schedules the next RepoTickMsg after d.
func repoTick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return RepoTickMsg(t)
	})
}

// fetchRepoCheckRuns issues the batched GraphQL query for all open PRs.
func fetchRepoCheckRuns(ctx context.Context, token, host, owner, repo string) tea.Cmd {
	return func() tea.Msg {
		prData, rateLimit, err := ghclient.FetchRepoCheckRunsGraphQL(ctx, token, host, owner, repo)
		return RepoChecksUpdateMsg{
			PRData:             prData,
			RateLimitRemaining: rateLimit,
			Err:                err,
		}
	}
}

// fetchRepoSteps looks up the workflow steps of PR checks by their node IDs
// (issue #651).
func fetchRepoSteps(ctx context.Context, token, host string, targets []stepsTarget) tea.Cmd {
	return func() tea.Msg {
		nodeIDs := make([]string, len(targets))
		for i, target := range targets {
			nodeIDs[i] = target.nodeID
		}
		found, rateLimit, err := ghclient.FetchRepoCheckRunSteps(ctx, token, host, nodeIDs)
		return RepoStepsUpdateMsg{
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

// fetchRepoRuns fetches standalone (non-PR) workflow runs and enriches them
// with per-run jobs in a single command. Job enrichment failure is non-fatal:
// runs are still returned with empty Jobs so their headers can render.
func fetchRepoRuns(ctx context.Context, token, host, owner, repo string, fadeWindow time.Duration) tea.Cmd {
	return func() tea.Msg {
		client, err := ghclient.NewClientFromToken(token, host)
		if err != nil {
			return RepoRunsUpdateMsg{Err: err}
		}

		runs, rateLimit, err := ghclient.FetchRepoWorkflowRuns(ctx, client, owner, repo, fadeWindow)
		if err != nil {
			return RepoRunsUpdateMsg{Err: err}
		}

		enriched, rl2, err := ghclient.EnrichRepoRunsWithJobs(ctx, client, owner, repo, runs)
		if err != nil {
			debug.Log("enrich repo runs error", "err", err)
		}
		if rl2 < rateLimit {
			rateLimit = rl2
		}

		return RepoRunsUpdateMsg{
			Runs:               enriched,
			RateLimitRemaining: rateLimit,
		}
	}
}
