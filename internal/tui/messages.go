package tui

import (
	"time"

	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
)

// TickMsg is sent on each poll interval
type TickMsg time.Time

// PRInfoMsg contains PR metadata. HeadCommitTime was previously sourced from
// the REST commit fetch in FetchPRInfo; that fetch has been removed (issue
// #349) and the timing anchor now arrives via ChecksUpdateMsg from the
// GraphQL check-runs query, which selects pushedDate and PR createdAt in
// the same round-trip and combines them (issue #518).
type PRInfoMsg struct {
	Number  int
	Title   string
	HeadSHA string
	Err     error
}

// ChecksUpdateMsg contains updated check runs. CycleStartTime carries the
// PR's cycle start anchor — the later of the head commit's push time
// (pushedDate, with committedDate fallback) and the PR's creation time —
// sourced from the same GraphQL query that produced CheckRuns (issue #518).
// Callers use it for the "Started Xs ago" header and the queue-latency
// column.
type ChecksUpdateMsg struct {
	CheckRuns          []ghclient.CheckRunInfo
	CycleStartTime     time.Time
	RateLimitRemaining int
	Err                error
}

// ErrorMsg contains error information
type ErrorMsg struct {
	Err error
}

// WorkflowsDiscoveredMsg is sent when workflow discovery completes
type WorkflowsDiscoveredMsg struct {
	NewRunIDToWorkflowID map[int64]int64
	WorkflowIDsToFetch   []int64
	Err                  error
}

// JobAveragesPartialMsg is sent for each workflow that finishes history fetch
type JobAveragesPartialMsg struct {
	WorkflowID int64
	Averages   map[string]time.Duration
	Err        error
}

// CopilotReviewMsg carries the Copilot code review state for the PR's HEAD
// commit. Copilot reviews live in PullRequest.reviews (not
// StatusCheckRollup.Contexts), so they require a separate fetch path and
// their own message type (issue #409).
type CopilotReviewMsg struct {
	State              string
	Stale              bool
	Pending            bool
	NotRequested       bool
	RateLimitRemaining int
	Err                error
}

// CopilotProbeMsg carries the result of the one-shot host capability probe:
// does the Copilot reviewer GitHub App exist on this host at all? Absent
// hosts (e.g. GitHub Enterprise Server without Copilot code review) never
// arm the Copilot gate and never render the Copilot row (issue #442).
type CopilotProbeMsg struct {
	Capable bool
}
