package tui

import (
	"context"
	"fmt"
	"maps"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/fini-net/gh-observer/v4/internal/debug"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
	"github.com/google/go-github/v93/github"
)

// RunTickMsg is sent on each poll interval for run-watching mode.
type RunTickMsg time.Time

// RunInfoMsg contains run metadata.
type RunInfoMsg struct {
	RunInfo            ghclient.RunInfo
	RateLimitRemaining int
	Err                error
}

// RunJobsUpdateMsg contains updated job statuses for a workflow run.
type RunJobsUpdateMsg struct {
	Jobs               []ghclient.WorkflowJobInfo
	RateLimitRemaining int
	Err                error
}

// RunWorkflowsDiscoveredMsg is sent when workflow discovery completes for run mode.
type RunWorkflowsDiscoveredMsg struct {
	NewRunIDToWorkflowID map[int64]int64
	WorkflowIDsToFetch   []int64
	Err                  error
}

// RunJobAveragesPartialMsg is sent for each workflow that finishes history fetch in run mode.
type RunJobAveragesPartialMsg struct {
	WorkflowID int64
	Averages   map[string]time.Duration
	Err        error
}

// RunErrorMsg contains error information for run mode.
type RunErrorMsg struct {
	Err error
}

// Init initializes the run model.
func (m RunModel) Init() tea.Cmd {
	return tea.Batch(
		m.spinner.Tick,
		fetchRunInfo(m.ctx, m.client, m.token, m.host, m.owner, m.repo, m.runID),
		runTick(m.refreshInterval),
	)
}

// Update handles a message and then syncs the viewport on the model it
// returns, so the body the viewport bakes always reflects the post-message
// state (issue #554). Centralizing the sync here means no message path can
// forget it. The value/pointer split in the type switch matters: handlers
// with pointer receivers return *RunModel while inline paths return
// RunModel by value, and both the sync and the (possibly mutated) model
// must be the one handed back to the caller. syncViewport is a no-op until
// the first tea.WindowSizeMsg arrives.
func (m RunModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	switch v := model.(type) {
	case RunModel:
		v.syncViewport()
		return v, cmd
	case *RunModel:
		v.syncViewport()
		return v, cmd
	}
	return model, cmd
}

// update dispatches a message to the appropriate run-mode handler.
func (m RunModel) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			m.quitting = true
			return m, tea.Quit
		case "s":
			// The steps toggle (issue #659). Handled here, above the scroll
			// keymap, so the key is consumed rather than passed down. No
			// fetch: the jobs already polled carry their steps.
			m.showSteps = !m.showSteps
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

	case RunTickMsg:
		// Gate backoff on fetchReceived so the zero-value rateLimitRemaining
		// (0) before the first successful response doesn't suppress fetches.
		if m.fetchReceived && m.rateLimitRemaining < rateBackoffThreshold {
			debug.Log("rate limit backoff (run)", "remaining", m.rateLimitRemaining, "threshold", rateBackoffThreshold)
			return m, runTick(m.refreshInterval * 3)
		}
		return m, tea.Batch(
			fetchRunJobs(m.ctx, m.client, m.owner, m.repo, m.runID),
			runTick(m.refreshInterval),
		)

	case RunInfoMsg:
		if msg.Err != nil {
			m.err = msg.Err
			return m, tea.Quit
		}
		m.runInfo = msg.RunInfo
		m.runInfo.DisplayTitle = stripVariationSelectors(m.runInfo.DisplayTitle)
		m.runInfoLoaded = true
		// Fold the GraphQL rate-limit observation from the pushedDate
		// lookup into the model's accounting. Only mark fetchReceived
		// when we actually got a value, so the zero-value default (0)
		// doesn't suppress the first poll tick (see RunTickMsg handler).
		if msg.RateLimitRemaining > 0 {
			m.rateLimitRemaining = msg.RateLimitRemaining
			m.fetchReceived = true
		}
		return m, fetchRunJobs(m.ctx, m.client, m.owner, m.repo, m.runID)

	case RunJobsUpdateMsg:
		return m.handleRunJobsUpdate(msg)

	case RunWorkflowsDiscoveredMsg:
		return m.handleRunWorkflowsDiscovered(msg)

	case RunJobAveragesPartialMsg:
		return m.handleRunJobAveragesPartial(msg)

	case RunErrorMsg:
		m.err = msg.Err
		return m, nil
	}

	return m, nil
}

// syncViewport sizes the viewport to the space between the pinned header and
// footer and refreshes its content (issue #554). A no-op until the terminal
// size is known.
func (m *RunModel) syncViewport() {
	m.sync(m.renderHeader(), m.renderBody(), m.renderFooter())
}

// sortAverages returns the averages SortRunJobs should key in_progress jobs
// on: nil until real workflow history has arrived, then the full
// m.jobAverages (presumed entries included). Mirrors Model.sortAverages in
// update.go: m.workflowAverages only gains entries from
// RunJobAveragesPartialMsg, so --quick, a rate-limited or errored fetch, and
// the window before history lands all keep the pre-#574 elapsed ordering.
// The HistAvg column still shows presumed values from m.jobAverages.
func (m *RunModel) sortAverages() map[string]time.Duration {
	if len(m.workflowAverages) == 0 {
		return nil
	}
	return m.jobAverages
}

// handleRunJobsUpdate processes job status updates.
func (m *RunModel) handleRunJobsUpdate(msg RunJobsUpdateMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.err = msg.Err
		return m, nil
	}

	m.jobs = msg.Jobs
	// Inject presumed historical durations for external GitHub App checks
	// (e.g. DCO). Run mode jobs are almost always real Actions jobs, but we
	// apply the same logic for consistency. Idempotent — real history wins.
	// Runs before SortRunJobs so presumed averages also feed the running-job
	// ordering once real history has activated it (issue #574).
	ghclient.ApplyPresumedAverages(m.jobAverages, ghclient.WorkflowJobInfoToCheckRuns(msg.Jobs), m.presumedAverages, m.host)
	SortRunJobs(m.jobs, m.sortAverages())
	m.rateLimitRemaining = msg.RateLimitRemaining
	m.fetchReceived = true
	m.lastUpdate = time.Now()
	m.err = nil

	debug.Log("run jobs update", "count", len(msg.Jobs), "rate_limit_remaining", msg.RateLimitRemaining)

	newJobs := hasNewRunJobs(msg.Jobs, m.seenJobKeys)
	markRunJobsSeen(msg.Jobs, m.seenJobKeys)

	var cmds []tea.Cmd

	allComplete := ghclient.AllJobsComplete(msg.Jobs)

	// Trigger history discovery if we have new jobs and haven't fetched yet
	if newJobs && !m.noAvg && !m.avgFetchPending && m.rateLimitRemaining >= minRateLimitForFetch {
		checkRuns := ghclient.WorkflowJobInfoToCheckRuns(msg.Jobs)
		if len(checkRuns) > 0 {
			m.avgFetchPending = true
			m.avgFetchStartTime = time.Now()
			cmds = append(cmds, discoverRunWorkflows(m.ctx, m.client, m.owner, m.repo, checkRuns, m.runIDToWorkflowID, m.fetchedWorkflowIDs))
		}
	}

	if allComplete {
		m.exitCode = ghclient.DetermineRunExitCode(m.jobs)
		m.jobsComplete = true
		if !m.avgFetchPending && len(m.pendingWorkflowFetch) == 0 {
			m.quitting = true
			cmds = append(cmds, tea.Quit)
		}
	}

	return m, tea.Batch(cmds...)
}

// handleRunWorkflowsDiscovered processes workflow discovery results for run mode.
func (m *RunModel) handleRunWorkflowsDiscovered(msg RunWorkflowsDiscoveredMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.avgFetchPending = false
		m.avgFetchErr = msg.Err
		if m.jobsComplete && len(m.pendingWorkflowFetch) == 0 {
			m.quitting = true
			return m, tea.Quit
		}
		return m, nil
	}

	maps.Copy(m.runIDToWorkflowID, msg.NewRunIDToWorkflowID)

	var workflowCmds []tea.Cmd
	for _, wfID := range msg.WorkflowIDsToFetch {
		if !m.dispatchedWorkflowFetch[wfID] {
			m.pendingWorkflowFetch[wfID] = true
			m.dispatchedWorkflowFetch[wfID] = true
			workflowCmds = append(workflowCmds, fetchRunWorkflowHistory(m.ctx, m.client, m.owner, m.repo, wfID))
		}
	}

	if len(workflowCmds) == 0 {
		m.avgFetchPending = false
		m.historyFetchCompleted = true
		if len(m.pendingWorkflowFetch) == 0 {
			m.avgFetchLastDuration = time.Since(m.avgFetchStartTime)
		}
	}

	if m.jobsComplete && len(m.pendingWorkflowFetch) == 0 {
		m.quitting = true
		return m, tea.Quit
	}

	return m, tea.Batch(workflowCmds...)
}

// handleRunJobAveragesPartial processes history fetch results for run mode.
func (m *RunModel) handleRunJobAveragesPartial(msg RunJobAveragesPartialMsg) (tea.Model, tea.Cmd) {
	delete(m.pendingWorkflowFetch, msg.WorkflowID)
	m.fetchedWorkflowIDs[msg.WorkflowID] = true

	if msg.Err == nil && msg.Averages != nil {
		maps.Copy(m.jobAverages, msg.Averages)
		m.workflowAverages[msg.WorkflowID] = msg.Averages

		// Newly merged averages change the expected finish order of running
		// jobs — re-sort so the reorder shows without waiting for the next
		// poll (issue #574). workflowAverages now holds this workflow, so
		// sortAverages returns the map.
		SortRunJobs(m.jobs, m.sortAverages())
	}

	if len(m.pendingWorkflowFetch) == 0 {
		m.avgFetchPending = false
		m.historyFetchCompleted = true
		m.avgFetchLastDuration = time.Since(m.avgFetchStartTime)
		if msg.Err == nil {
			m.avgFetchErr = nil
		}
		if m.jobsComplete {
			m.quitting = true
			return m, tea.Quit
		}
	}

	return m, nil
}

// runTick creates a command that sends a RunTickMsg after duration d.
func runTick(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg {
		return RunTickMsg(t)
	})
}

// fetchRunInfo fetches workflow run metadata.
func fetchRunInfo(ctx context.Context, client *github.Client, token, host, owner, repo string, runID int64) tea.Cmd {
	return func() tea.Msg {
		runInfo, rateLimit, err := ghclient.FetchRunInfo(ctx, client, token, host, owner, repo, runID)
		if err != nil {
			return RunInfoMsg{Err: err}
		}

		return RunInfoMsg{
			RunInfo:            *runInfo,
			RateLimitRemaining: rateLimit,
		}
	}
}

// fetchRunJobs fetches the jobs for a workflow run.
func fetchRunJobs(ctx context.Context, client *github.Client, owner, repo string, runID int64) tea.Cmd {
	return func() tea.Msg {
		jobs, rateLimit, err := ghclient.FetchRunJobs(ctx, client, owner, repo, runID)
		if err != nil {
			return RunJobsUpdateMsg{Err: err}
		}

		return RunJobsUpdateMsg{
			Jobs:               jobs,
			RateLimitRemaining: rateLimit,
		}
	}
}

// discoverRunWorkflows resolves workflow IDs from job data for history fetching.
func discoverRunWorkflows(ctx context.Context, client *github.Client, owner, repo string, checkRuns []ghclient.CheckRunInfo, knownRunIDToWorkflowID map[int64]int64, knownFetchedWorkflowIDs map[int64]bool) tea.Cmd {
	return func() tea.Msg {
		newRunIDToWorkflowID, workflowIDsToFetch, err := ghclient.DiscoverWorkflows(ctx, client, owner, repo, checkRuns, knownRunIDToWorkflowID, knownFetchedWorkflowIDs)
		if err != nil {
			return RunWorkflowsDiscoveredMsg{Err: err}
		}
		return RunWorkflowsDiscoveredMsg{
			NewRunIDToWorkflowID: newRunIDToWorkflowID,
			WorkflowIDsToFetch:   workflowIDsToFetch,
		}
	}
}

// fetchRunWorkflowHistory fetches historical job durations for a single workflow.
func fetchRunWorkflowHistory(ctx context.Context, client *github.Client, owner, repo string, workflowID int64) tea.Cmd {
	return func() tea.Msg {
		averages, err := ghclient.FetchWorkflowHistory(ctx, client, owner, repo, workflowID)
		if err != nil {
			return RunJobAveragesPartialMsg{WorkflowID: workflowID, Err: err}
		}
		return RunJobAveragesPartialMsg{
			WorkflowID: workflowID,
			Averages:   averages,
		}
	}
}

// hasNewRunJobs returns true if any jobs in the update are new.
func hasNewRunJobs(jobs []ghclient.WorkflowJobInfo, seen map[string]bool) bool {
	for _, job := range jobs {
		key := runJobKey(job)
		if !seen[key] {
			return true
		}
	}
	return false
}

// markRunJobsSeen records all job keys as seen.
func markRunJobsSeen(jobs []ghclient.WorkflowJobInfo, seen map[string]bool) {
	for _, job := range jobs {
		seen[runJobKey(job)] = true
	}
}

// runJobKey returns a unique key for a job.
func runJobKey(job ghclient.WorkflowJobInfo) string {
	if job.RunID > 0 {
		return fmt.Sprintf("run:%d:%s", job.RunID, job.Name)
	}
	return fmt.Sprintf("name:%s", job.Name)
}
