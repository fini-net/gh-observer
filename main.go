package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/fini-net/gh-observer/v4/internal/config"
	"github.com/fini-net/gh-observer/v4/internal/debug"
	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
	"github.com/fini-net/gh-observer/v4/internal/timing"
	"github.com/fini-net/gh-observer/v4/internal/tui"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func main() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

var quickFlag bool
var debugFlag bool
var repoFlag string

// repoFlagAutoSentinel is the NoOptDefVal for --repo: when the user passes
// --repo with no value, pflag fills repoFlag with this sentinel so we can
// distinguish "no value given (auto-detect)" from "value given explicitly".
//
// The required properties are (a) not parseable as "owner/repo" or a
// GitHub URL, and (b) not something a user would type on purpose. A single
// underscore "_" satisfies both: ParseRepoArg in internal/github/repo.go
// explicitly rejects all-underscore segments (see isAllUnderscoreSegment),
// so `gh-observer --repo _` errors cleanly as an invalid argument rather
// than being mistaken for auto-detect or treated as a literal owner/repo.
const repoFlagAutoSentinel = "_"

func init() {
	rootCmd.Flags().BoolVarP(&quickFlag, "quick", "q", false, "Skip fetching historical average runtimes")
	rootCmd.Flags().BoolVarP(&debugFlag, "debug", "d", false, "Log suppressed errors and internal state to a file")
	rootCmd.Flags().StringVar(&repoFlag, "repo", "", "Watch all active workflows on a repo persistently (owner/repo, host/owner/repo, or URL; bare --repo auto-detects from current git remote)")
	// Allow `--repo` with no value: pflag fills repoFlag with this sentinel
	// so resolveRepoArg can distinguish "no value given (auto-detect)" from
	// "value given explicitly". The sentinel must be not parseable as
	// owner/repo or a GitHub URL and not something a user would type on
	// purpose; ParseRepoArg explicitly rejects all-underscore segments so
	// "_" works and `--repo _` errors cleanly.
	rootCmd.Flags().Lookup("repo").NoOptDefVal = repoFlagAutoSentinel
}

var rootCmd = &cobra.Command{
	Use:   "gh-observer [PR_NUMBER | PR_URL | ACTIONS_RUN_URL]",
	Short: "Watch GitHub PR checks or Actions runs with runtime metrics",
	Long: `gh observer (invoked as gh-observer when installed via go install) is a
GitHub PR check watcher CLI tool that improves on 'gh pr checks --watch' by
showing runtime metrics, queue latency, and better handling of startup delays.

Supports watching checks on external repositories by passing a full PR URL:
  gh observer https://github.com/owner/repo/pull/123

Also supports watching GitHub Actions runs by passing a run URL:
  gh observer https://github.com/owner/repo/actions/runs/123456789

GitHub Enterprise URLs work with any hostname (issue #479). Authenticate first
with 'gh auth login --hostname <host>' or set GH_ENTERPRISE_TOKEN:
  gh observer https://github.example.com/owner/repo/pull/123
  gh observer https://github.example.com/owner/repo/actions/runs/123456789

Use --repo to persistently watch all active workflows on a repository:
  gh observer --repo              # auto-detect from current git remote
  gh observer --repo owner/repo
  gh observer --repo host/owner/repo
  gh observer --repo https://github.com/owner/repo
  gh observer --repo https://github.example.com/owner/repo

Hosts without an explicit URL or remote are resolved from GH_HOST (like the
gh CLI), defaulting to github.com.

If installed via go install rather than as a gh extension, replace
"gh observer" with "gh-observer" in the examples above.`,
	Args: cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		exitCode := run(cmd, args)
		os.Exit(exitCode)
	},
}

// runMode determines which mode the application is running in.
type runMode int

const (
	modePR   runMode = iota // Watch a PR's checks
	modeRun                 // Watch an Actions workflow run
	modeRepo                // Watch all active workflows on a repo persistently
)

// runArgs holds the parsed arguments for either mode.
type runArgs struct {
	mode     runMode
	host     string
	owner    string
	repo     string
	prNumber int
	runID    int64
}

func run(cmd *cobra.Command, args []string) int {
	ctx := context.Background()

	if debugFlag {
		if err := debug.Enable(); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to enable debug logging: %v\n", err)
			return 1
		}
		defer debug.Close()
		fmt.Fprintf(os.Stderr, "Debug log: %s\n", debug.LogPath())
	}

	repoMode := cmd.Flags().Changed("repo")
	bareRepoFlag := repoMode && repoFlag == repoFlagAutoSentinel

	// Validate flag combinations early.
	//
	// With NoOptDefVal set on --repo, a bare token after `--repo` is not
	// consumed by the flag (only `--repo=VALUE` is). So accept the form
	// `gh-observer --repo owner/repo` by treating a single trailing
	// positional as the repo value when --repo was given bare. The
	// `--repo=VALUE` form still rejects positionals.
	if bareRepoFlag && len(args) == 1 {
		repoFlag = args[0]
		args = nil
	}
	if repoMode && len(args) > 0 {
		fmt.Fprintf(os.Stderr, "Error: --repo flag cannot be used with positional arguments\n")
		return 1
	}
	if repoMode && quickFlag {
		fmt.Fprintf(os.Stderr, "Error: --repo flag cannot be used with --quick\n")
		return 1
	}
	if repoMode && !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintf(os.Stderr, "Error: --repo flag requires an interactive terminal\n")
		return 1
	}

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load config: %v\n", err)
		return 1
	}

	// Create styles
	styles := tui.NewStyles(
		cfg.Colors.Success,
		cfg.Colors.Failure,
		cfg.Colors.Running,
		cfg.Colors.Queued,
	)

	// Handle repo mode up front: it has its own arg resolution and entry point.
	if repoMode {
		host, owner, repo, err := resolveRepoArg(repoFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		if host == "" {
			host = ghclient.DefaultHost()
		}
		// Early token check: fail fast on hosts without credentials (e.g.
		// a typo'd enterprise hostname) instead of failing mid-poll.
		if _, err := ghclient.GetTokenForHost(host); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		return runRepoMode(ctx, cfg, styles, host, owner, repo)
	}

	// Parse arguments
	parsed, err := parseArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}

	// Get GitHub token for the resolved host. This also serves as an early
	// check: a host we can't authenticate against (typo'd enterprise
	// hostname, host without credentials) fails fast before the TUI starts.
	token, err := ghclient.GetTokenForHost(parsed.host)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get GitHub token: %v\n", err)
		return 1
	}

	switch parsed.mode {
	case modePR:
		return runPRMode(ctx, token, parsed, cfg, styles)
	case modeRun:
		return runActionsMode(ctx, token, parsed, cfg, styles)
	default:
		fmt.Fprintf(os.Stderr, "Unknown mode\n")
		return 1
	}
}

// resolveRepoArg resolves the host, owner, and repo from the --repo flag
// value. If the value is empty or the auto-detect sentinel (passed by pflag
// when --repo is given with no value), it auto-detects the current repo from
// the git remote. Otherwise it parses the value as owner/repo,
// host/owner/repo, or a GitHub URL. The returned host is empty when the
// argument carried no host; the caller fills it from DefaultHost().
func resolveRepoArg(val string) (string, string, string, error) {
	if val != "" && val != repoFlagAutoSentinel {
		return ghclient.ParseRepoArg(val)
	}
	host, owner, repo, err := ghclient.GetCurrentRepo()
	if err != nil {
		return "", "", "", fmt.Errorf("failed to detect current repo: %v\nUse --repo owner/repo to specify explicitly", err)
	}
	return host, owner, repo, nil
}

// parseArgs determines whether the argument is a PR number, PR URL, or Actions run URL.
func parseArgs(args []string) (runArgs, error) {
	if len(args) == 0 {
		// Auto-detect PR from current branch
		prNumber, host, owner, repo, err := ghclient.GetCurrentPRWithRepo()
		if err != nil {
			if ghclient.IsJujutsu() {
				return runArgs{}, fmt.Errorf("failed to detect PR in jj (Jujutsu) repo: %v\n\nHint: In a jj repo, you may need to:\n  1. Pass an explicit PR number: gh observer 123\n  2. Pass a PR URL: gh observer https://github.com/owner/repo/pull/123\n  3. Enable colocated mode: jj git colocation enable", err)
			}
			return runArgs{}, fmt.Errorf("failed to detect PR: %v\nMake sure you're on a PR branch or provide a PR number or URL", err)
		}
		return runArgs{mode: modePR, host: host, owner: owner, repo: repo, prNumber: prNumber}, nil
	}

	arg := args[0]

	// Try PR URL first
	if host, owner, repo, prNumber, err := ghclient.ParsePRURL(arg); err == nil {
		return runArgs{mode: modePR, host: host, owner: owner, repo: repo, prNumber: prNumber}, nil
	}

	// Try Actions run URL
	if host, owner, repo, runID, err := ghclient.ParseActionsRunURL(arg); err == nil {
		return runArgs{mode: modeRun, host: host, owner: owner, repo: repo, runID: runID}, nil
	}

	// Try numeric PR number
	if n, convErr := strconv.Atoi(arg); convErr == nil {
		prNumber, host, owner, repo, err := ghclient.GetPRWithRepo(n)
		if err != nil {
			return runArgs{}, fmt.Errorf("failed to get PR #%d: %v", n, err)
		}
		return runArgs{mode: modePR, host: host, owner: owner, repo: repo, prNumber: prNumber}, nil
	}

	return runArgs{}, fmt.Errorf("invalid PR number, PR URL, or Actions run URL: %s", arg)
}

// runPRMode handles watching a PR's checks.
func runPRMode(ctx context.Context, token string, parsed runArgs, cfg *config.Config, styles tui.Styles) int {
	host, owner, repo, prNumber := parsed.host, parsed.owner, parsed.repo, parsed.prNumber

	// Check if running in a terminal
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		return runSnapshot(ctx, token, host, owner, repo, prNumber, cfg.EnableLinks, quickFlag, cfg.PresumedAveragesDurations(), cfg.WaitForCopilot)
	}

	// Create model
	model := tui.NewModel(ctx, token, host, owner, repo, prNumber, cfg.RefreshInterval, styles, cfg.EnableLinks, quickFlag, cfg.PresumedAveragesDurations(), cfg.WaitForCopilot, cfg.CopilotMaxWait, cfg.CopilotPollInterval, cfg.CopilotInitialDelay)

	// Run TUI
	p := tea.NewProgram(model)
	finalModel, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error running TUI: %v\n", err)
		return 1
	}

	printFinalFrame(finalModel)
	if m, ok := finalModel.(tui.Model); ok {
		return m.ExitCode()
	}

	return 0
}

// runActionsMode handles watching an Actions workflow run.
func runActionsMode(ctx context.Context, token string, parsed runArgs, cfg *config.Config, styles tui.Styles) int {
	host, owner, repo, runID := parsed.host, parsed.owner, parsed.repo, parsed.runID

	// Check if running in a terminal
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		return runRunSnapshot(ctx, token, host, owner, repo, runID, cfg.EnableLinks, quickFlag, cfg.PresumedAveragesDurations())
	}

	// Create run model
	model := tui.NewRunModel(ctx, token, host, owner, repo, runID, cfg.RefreshInterval, styles, cfg.EnableLinks, quickFlag, cfg.PresumedAveragesDurations())

	// Run TUI
	p := tea.NewProgram(model)
	finalModel, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error running TUI: %v\n", err)
		return 1
	}

	printFinalFrame(finalModel)
	if m, ok := finalModel.(tui.RunModel); ok {
		return m.ExitCode()
	}

	return 0
}

// runRepoMode handles persistent watching of all active workflows on a repo.
// It is always interactive (snapshot mode is rejected earlier in run()).
func runRepoMode(ctx context.Context, cfg *config.Config, styles tui.Styles, host, owner, repo string) int {
	token, err := ghclient.GetTokenForHost(host)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get GitHub token: %v\n", err)
		return 1
	}

	model := tui.NewRepoModel(
		ctx, token, host, owner, repo,
		cfg.RepoRefreshInterval, styles, cfg.EnableLinks,
		cfg.FadeSuccess, cfg.FadeFailure,
	)

	p := tea.NewProgram(model)
	finalModel, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error running TUI: %v\n", err)
		return 1
	}

	printFinalFrame(finalModel)

	// RepoModel.Update can return either a value or pointer RepoModel
	// (the per-message handlers use pointer receivers), so assert on the
	// ExitCode method rather than a concrete type to handle both forms.
	type exitCoder interface {
		ExitCode() int
	}
	if ec, ok := finalModel.(exitCoder); ok {
		return ec.ExitCode()
	}

	return 0
}

// printFinalFrame re-renders the final model state to stdout once the
// program has quit. Alt-screen mode (used to fix #451's stale-frame
// corruption) restores the pre-launch screen content on exit, so without
// this the completed run's summary would vanish instead of landing in
// scrollback.
//
// Models that scroll (issue #554) implement FullView so the reprint is the
// complete, unclipped body rather than View()'s scrolled window — the
// whole point of the reprint is the completed-run summary, and PR/run mode
// auto-quit wherever the user last scrolled.
func printFinalFrame(finalModel tea.Model) {
	if fv, ok := finalModel.(interface{ FullView() string }); ok {
		fmt.Print(fv.FullView())
		return
	}
	fmt.Print(finalModel.View().Content)
}

// runSnapshot prints a one-time snapshot of PR check status (non-interactive mode)
func runSnapshot(ctx context.Context, token, host, owner, repo string, prNumber int, enableLinks bool, quick bool, presumedAverages map[string]time.Duration, waitForCopilot bool) int {
	client, err := ghclient.NewClientFromToken(token, host)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to create GitHub client: %v\n", err)
		return 1
	}

	prInfo, err := ghclient.FetchPRInfo(ctx, client, owner, repo, prNumber)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to fetch PR info: %v\n", err)
		return 1
	}

	checkRuns, cycleStart, _, err := ghclient.FetchCheckRunsGraphQL(ctx, token, host, owner, repo, prNumber)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to fetch check runs: %v\n", err)
		return 1
	}

	fmt.Printf("PR #%d: %s\n\n", prNumber, prInfo.Title)

	if len(checkRuns) == 0 {
		if !cycleStart.IsZero() {
			sinceStart := time.Since(cycleStart)
			fmt.Printf("No checks found (started %s ago)\n", timing.FormatDuration(sinceStart))
		} else {
			fmt.Println("No checks found")
		}
		fmt.Println("Checks may still be starting up or not configured for this PR")
		return 0
	}

	var jobAverages map[string]time.Duration
	if !quick {
		avgs, _, _, err := ghclient.FetchJobAverages(ctx, client, owner, repo, checkRuns, nil, nil)
		if err == nil {
			jobAverages = avgs
		}
	}

	if jobAverages == nil {
		jobAverages = make(map[string]time.Duration)
	}
	ghclient.ApplyPresumedAverages(jobAverages, checkRuns, presumedAverages, host)

	widths := tui.CalculateColumnWidths(checkRuns, cycleStart, jobAverages)

	headerQueue, headerName, headerDuration, headerAvg := tui.FormatHeaderColumns(widths)
	fmt.Printf("%s   %s  %s  %s\n\n", headerQueue, headerName, headerDuration, headerAvg)

	exitCode := 0
	for _, check := range checkRuns {
		nameCol := tui.BuildNameColumn(check, widths, enableLinks)
		queueText := tui.FormatQueueLatency(check, cycleStart)
		durationText := tui.FormatDuration(check)
		avgText := tui.FormatAvg(check, jobAverages)
		icon := tui.GetCheckIcon(check.Status, check.Conclusion)

		queueCol, _, durationCol, avgCol := tui.FormatAlignedColumns(queueText, tui.FormatCheckNameWithTruncate(check, widths.NameWidth), durationText, avgText, widths)

		fmt.Printf("%s %s %s  %s  %s\n", queueCol, icon, nameCol, durationCol, avgCol)

		if check.Status == "completed" {
			if ghclient.FailureConclusion(check.Conclusion) {
				exitCode = 1
			}
		}
	}

	// Copilot review snapshot (issue #409). The host capability probe runs
	// first: an incapable host (e.g. GitHub Enterprise Server without
	// Copilot code review) prints a single explanatory line instead of
	// querying for reviews that cannot exist there (issue #442).
	if waitForCopilot {
		if !ghclient.CopilotReviewerExistsOnHost(ctx, token, host) {
			fmt.Println("Copilot: not available on this host")
		} else {
			review, _, copilotErr := ghclient.FetchCopilotReview(ctx, token, host, owner, repo, prNumber, prInfo.HeadSHA)
			if copilotErr != nil {
				fmt.Printf("Copilot: unavailable (%v)\n", copilotErr)
			} else if review.NotRequested && !review.Stale {
				fmt.Println("Copilot: not requested")
			} else if review.Stale {
				fmt.Println("Copilot: stale (review targets old commit)")
			} else if review.Pending {
				fmt.Println("Copilot: in progress")
			} else {
				fmt.Printf("Copilot: %s\n", review.State)
				if ghclient.CopilotReviewFails(review.State) {
					exitCode = 1
				}
			}
		}
	}

	return exitCode
}

// runRunSnapshot prints a one-time snapshot of Actions run status (non-interactive mode)
func runRunSnapshot(ctx context.Context, token, host, owner, repo string, runID int64, enableLinks bool, quick bool, presumedAverages map[string]time.Duration) int {
	client, err := ghclient.NewClientFromToken(token, host)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create GitHub client: %v\n", err)
		return 1
	}

	runInfo, _, err := ghclient.FetchRunInfo(ctx, client, token, host, owner, repo, runID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to fetch run info: %v\n", err)
		return 1
	}

	jobs, _, err := ghclient.FetchRunJobs(ctx, client, owner, repo, runID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to fetch jobs: %v\n", err)
		return 1
	}

	var timeSinceStr string
	if runInfo.HeadPushedTime != nil && !runInfo.HeadPushedTime.IsZero() {
		timeSinceStr = fmt.Sprintf("Pushed %s ago", timing.FormatDuration(time.Since(runInfo.HeadPushedTime.Time)))
	} else if runInfo.CreatedAt != nil && !runInfo.CreatedAt.IsZero() {
		timeSinceStr = fmt.Sprintf("Created %s ago", timing.FormatDuration(time.Since(runInfo.CreatedAt.Time)))
	}

	fmt.Printf("%s/%s: %s\n", owner, repo, runInfo.DisplayTitle)
	if timeSinceStr != "" {
		fmt.Println(timeSinceStr)
	}
	fmt.Println()

	if len(jobs) == 0 {
		fmt.Println("No jobs found")
		return 0
	}

	var jobAverages map[string]time.Duration
	if !quick {
		checkRuns := ghclient.WorkflowJobInfoToCheckRuns(jobs)
		avgs, _, _, err := ghclient.FetchJobAverages(ctx, client, owner, repo, checkRuns, nil, nil)
		if err == nil {
			jobAverages = avgs
		}
	}

	if jobAverages == nil {
		jobAverages = make(map[string]time.Duration)
	}
	ghclient.ApplyPresumedAverages(jobAverages, ghclient.WorkflowJobInfoToCheckRuns(jobs), presumedAverages, host)

	widths := tui.CalculateRunColumnWidths(jobs, jobAverages)

	headerName, headerDuration, headerAvg := tui.FormatRunHeaderColumns(widths)
	fmt.Printf("  %s  %s  %s\n\n", headerName, headerDuration, headerAvg)

	exitCode := 0
	for _, job := range jobs {
		nameCol := tui.BuildRunJobNameColumn(job, widths, enableLinks)
		durationText := tui.FormatRunJobDuration(job)
		avgText := tui.FormatRunJobAvg(job, jobAverages)
		icon := tui.GetCheckIcon(job.Status, job.Conclusion)

		fmt.Printf("%s %s  %s  %s\n", icon, nameCol, durationText, avgText)

		if job.Status == "completed" {
			if ghclient.FailureJobConclusion(job.Conclusion) {
				exitCode = 1
			}
		}
	}

	return exitCode
}
