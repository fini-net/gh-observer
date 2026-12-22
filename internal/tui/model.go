// Package tui implements gh-observer's Bubbletea terminal UI for its three
// modes: watching a PR's checks, watching a standalone Actions run, and the
// persistent repo dashboard.
package tui

import (
	"context"
	"time"

	"charm.land/bubbles/v2/spinner"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
)

// Model holds the application state
type Model struct {
	ctx      context.Context
	token    string
	host     string
	owner    string
	repo     string
	prNumber int

	// PR metadata
	prTitle        string
	headSHA        string
	cycleStartTime time.Time

	// Check runs
	checkRuns []ghclient.CheckRunInfo

	// Rate limiting
	rateLimitRemaining int
	// fetchReceived is true after the first successful API response that
	// populated rateLimitRemaining. Before that, rateLimitRemaining is the
	// Go zero value (0) and the view must not render a misleading
	// "[Rate limit: 0 remaining]" indicator or trigger backoff.
	fetchReceived bool

	// UI state
	spinner         spinner.Model
	startTime       time.Time
	lastUpdate      time.Time
	refreshInterval time.Duration
	styles          Styles

	// Scrolling for check tables taller than the terminal (issue #554).
	// Embedded so the shared scrollState methods (scrollable, scrollHint,
	// ...) promote onto Model like they were its own.
	scrollState

	// Exit tracking
	exitCode int
	quitting bool

	// Error state
	err error

	// Feature flags
	enableLinks bool

	// showSteps is the steps toggle (issue #659): when on, each check's
	// workflow steps render under it, looked up by node ID after every
	// checks poll. Off by default, so API usage and the view are unchanged
	// until the user presses `s`.
	showSteps bool
	// stepsLookupsInFlight counts steps lookups sent and not yet answered.
	// Auto-quit waits for it to reach zero so the final frame (reprinted
	// into scrollback) shows each job's finished steps, not a moment-old
	// snapshot of them.
	stepsLookupsInFlight int
	// stepsErr is the last steps lookup's error, shown in the footer
	// rather than replacing the screen the way m.err does: steps are
	// extra detail, and the checks above them are still good.
	stepsErr   error
	stepsErrAt time.Time

	// Historical job averages (incrementally updated as new workflows appear)
	jobAverages             map[string]time.Duration
	workflowAverages        map[int64]map[string]time.Duration
	advSecMatchWorkflow     map[string]int64
	runIDToWorkflowID       map[int64]int64
	fetchedWorkflowIDs      map[int64]bool
	pendingWorkflowFetch    map[int64]bool
	dispatchedWorkflowFetch map[int64]bool
	avgFetchPending         bool
	avgFetchStartTime       time.Time
	avgFetchLastDuration    time.Duration
	avgFetchErr             error
	noAvg                   bool
	firstCheckSeenAt        time.Time

	// Set when all checks complete; used to defer quit until avgFetchDone
	checksComplete bool

	// Premature exit prevention (issue #236)
	expectedCheckCount int
	peakCheckCount     int

	// Tracks which check runs we've already triggered discovery for,
	// so we can re-trigger when new jobs appear.
	seenCheckKeys map[string]bool

	// historyFetchCompleted is true after at least one discovery cycle
	// has finished (all pending workflow fetches resolved).
	historyFetchCompleted bool

	// Presumed historical averages for external GitHub App checks (e.g. DCO)
	// that can never have real Actions history. Injected into jobAverages by
	// handleChecksUpdate on each refresh so the HistAvg column shows a value
	// (e.g. "1s") instead of blank. Configured via config.yaml's
	// presumed_averages map.
	presumedAverages map[string]time.Duration

	// Copilot code review detection (issue #409). PR mode only — run mode
	// has no reviews object to query. copilotPending gates exit; copilotStale
	// surfaces a warning. copilotWaitStartTime is initially set to PRInfoMsg
	// time (a fallback) and copilotMaxWait bounds the total wall-clock wait
	// before timing out and proceeding. copilotPollStartTime is initially set
	// to that fallback time + initialDelay and gates when the first Copilot
	// review poll may fire (gives GitHub time to create the review request
	// after a push). Both are re-anchored to the real cycle start time
	// (m.cycleStartTime — the later of push and PR creation, issue #518) in
	// handleChecksUpdate as soon as it's known and no poll has fired yet, so
	// copilot_max_wait is measured "since the CI cycle began" like queue
	// latency, not "since gh-observer attached".
	waitForCopilot        bool
	copilotMaxWait        time.Duration
	copilotPollInterval   time.Duration
	copilotInitialDelay   time.Duration
	copilotState          string
	copilotStale          bool
	copilotPending        bool
	copilotWaitStartTime  time.Time
	copilotPollStartTime  time.Time
	copilotLastPoll       time.Time
	copilotNotReqStreak   int
	copilotReviewComplete bool
	// copilotTimedOut is set when copilot_max_wait elapses while a review is
	// still pending (requested but never submitted). Unlike copilotStale (a
	// review exists but targets a stale commit), this means gh-observer gave
	// up waiting entirely — it independently caps the poll loop and row
	// display, not just program exit (issue #442).
	copilotTimedOut bool
	// copilotEvidenceSeen is true once any poll has seen positive evidence
	// of Copilot on this PR (a review request or a review, including stale
	// ones). Until then the synthetic Copilot row stays hidden — non-Copilot
	// repos see a "checking for Copilot…" status line instead of a phantom
	// queued/in-progress row (issue #442). The two-consecutive-
	// not-requested rule resolves the gate on the same schedule either way;
	// this only affects what is displayed pre-evidence.
	copilotEvidenceSeen bool
	// copilotHostChecked is true once the host capability probe has
	// resolved. copilotHostCapable is its result: false means the host has no
	// Copilot reviewer app at all (e.g. GitHub Enterprise Server without
	// Copilot code review), so the gate is never armed, no probe fetches
	// fire, and no Copilot row renders (issue #442).
	copilotHostChecked bool
	copilotHostCapable bool
}

// NewModel creates a new TUI model
func NewModel(ctx context.Context, token, host, owner, repo string, prNumber int, refreshInterval time.Duration, styles Styles, enableLinks bool, noAvg bool, presumedAverages map[string]time.Duration, waitForCopilot bool, copilotMaxWait, copilotPollInterval, copilotInitialDelay time.Duration) Model {
	s := spinner.New(spinner.WithSpinner(spinner.Dot))

	scroll := newScrollState()
	scroll.hints = stepsHints

	return Model{
		ctx:                     ctx,
		token:                   token,
		host:                    host,
		owner:                   owner,
		repo:                    repo,
		prNumber:                prNumber,
		spinner:                 s,
		startTime:               time.Now(),
		lastUpdate:              time.Now(),
		refreshInterval:         refreshInterval,
		styles:                  styles,
		scrollState:             scroll,
		enableLinks:             enableLinks,
		noAvg:                   noAvg,
		jobAverages:             make(map[string]time.Duration),
		workflowAverages:        make(map[int64]map[string]time.Duration),
		advSecMatchWorkflow:     make(map[string]int64),
		runIDToWorkflowID:       make(map[int64]int64),
		fetchedWorkflowIDs:      make(map[int64]bool),
		pendingWorkflowFetch:    make(map[int64]bool),
		dispatchedWorkflowFetch: make(map[int64]bool),
		seenCheckKeys:           make(map[string]bool),
		presumedAverages:        presumedAverages,
		waitForCopilot:          waitForCopilot,
		copilotMaxWait:          copilotMaxWait,
		copilotPollInterval:     copilotPollInterval,
		copilotInitialDelay:     copilotInitialDelay,
	}
}

// ExitCode returns the exit code for the program
func (m Model) ExitCode() int {
	return m.exitCode
}
