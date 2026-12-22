# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Repository Purpose

gh-observer is a GitHub PR check watcher and Actions run monitor that improves on `gh pr checks --watch` by showing runtime metrics, queue latency, and better handling of startup delays. Built as a Go application with a TUI (Terminal User Interface) using Bubbletea. It supports watching both PR checks (by PR number or PR URL) and standalone Actions workflow runs (by run URL).

## Development Workflow

This repo uses `just` for all development tasks (recipes imported from `.just/`):

### DCO Compliance

Every commit **must** include a `Signed-off-by:` trailer to satisfy the Developer Certificate of Origin (DCO) policy. Use `git commit -s`. See [CONTRIBUTING.md](.github/CONTRIBUTING.md).

### Common commands

- `just build` - Build binary and install locally as gh extension
- `just branch <name>` - Create feature branch (`$USER/YYYY-MM-DD-<name>`)
- `just pr` - Create PR, push, and watch checks
- `just again` - Push changes, update PR description, watch GHAs (most common iterative workflow)
- `just merge` - Squash merge PR, delete branch, return to main
- `just release v1.0.0` - Create release tag; GHA builds cross-platform binaries automatically
- `just release_status` - Audit the latest release: workflow runs, signature-bundle pairing, and local cosign verification (host-platform binary by default, a named binary, or `all`)

### Testing

- `just test` or `go test ./...` - Run all unit tests
- `just cover` - Run tests with a coverage profile and per-function summary
- `go test ./internal/timing/...` - Run a specific package's tests

The TUI and live GitHub API interactions are tested manually via `just build` against a real PR.

### README animations

- `just gifs` - Re-record the automatable demo scenarios (newest merged non-bot PR, remote-repo URL) and re-render all four README GIFs at the speeds README.md documents; needs network + gh auth
- `just cast-merged-pr [pr]` - Record the merged-PR scenario to `.cache/merged-pr.cast` (renovate/dependabot authors skipped; red non-blocking checks are tolerated)
- `just cast-uncloned-repo [url]` - Record the remote-PR scenario to `.cache/uncloned-repo.cast` (default: the nautilus URL the README documents)
- `just gif <target> [speed] [cast]` - Re-render one README GIF; targets `merged-pr2` (1x), `uncloned-repo` (1x), `active-pr` (2x), `descriptions2` (10x); `active-pr` pulls the newest `.cache/pr*.cast` recording, `descriptions2` the newest one showing super-linter; casts sourced from `.cache/` are archived to `docs/` next to their GIF (headless recordings borrow the committed cast's theme), and `docs/dev-process.gif` (template asset) is never touched

CI (`ci.yml`) also uploads the coverage profile to [codecov.io/gh/fini-net/gh-observer](https://codecov.io/gh/fini-net/gh-observer) (README badge). The upload authenticates with a short-lived GitHub OIDC token (codecov action `use_oidc: true`, job-level `id-token: write` permission) — no static token secret is involved, so don't go hunting for the retired org-level `ORG_CODECOV_TOKEN` secret in fini-net Settings → Secrets and variables → Actions.

### Code quality

Pre-commit hooks via `.pre-commit-config.yaml`: `golangci-lint`, `shellcheck`, `gitleaks`, standard hooks. CI also runs `zizmor` (GHA security linting, config in `.github/zizmor.yml`).

**Super-Linter failures are intentional — leave them alone.** `.github/workflows/super-linter.yml` posts one `--> Linted: <LANGUAGE>` commit status per linter, and several of them (currently BASH, BASH_EXEC, NATURAL_LANGUAGE, and SPELL_CODESPELL) fail on every PR and on `main` on purpose. They give gh-observer a reliable source of red, non-blocking checks to display while dogfooding it on its own PRs (and they feed the `descriptions2` README GIF). The `super-linter` job itself still succeeds. When reviewing a PR's checks, treat these statuses as expected: don't report them as problems, don't investigate their logs, don't "fix" the files they flag, and don't file issues to clean them up. Only a failure of the `super-linter` job itself, or a new linter status turning red, is worth mentioning.

## Architecture

### High-level structure

gh-observer follows a clean architecture with distinct layers:

1. **`main.go`** - Cobra CLI, config loading, mode selection. `--repo` is validated and dispatched to `runRepoMode()` before argument parsing; otherwise `parseArgs()` detects PR number, PR URL, or Actions run URL → sets `runMode` enum (`modePR`, `modeRun`, or `modeRepo`)
2. **`internal/github/`** - GitHub API (REST + GraphQL). Covers checks, PRs, runs, repos, GraphQL queries, and history fetching
3. **`internal/tui/`** - Bubbletea TUI (Elm Architecture). PR mode: `model.go`/`update.go`/`view.go`. Run mode: `runmodel.go`/`runupdate.go`/`runview.go`. Repo mode: `repomodel.go`/`repoupdate.go`/`repoview.go`. Shared: `display.go`, `styles.go`, `messages.go`, `constants.go`, `steps.go` (the `s` steps toggle's rendering and node-ID steps lookup, used by all three modes — run mode renders the steps its REST jobs already carry, while PR and repo mode look PR checks' steps up via `FetchCheckRunSteps` after each checks poll; PR mode's auto-quit waits on `stepsLookupsInFlight` so the final frame shows finished steps), `scroll.go` (embedded `scrollState` — all three modes scroll output taller than the terminal between a pinned header and footer via a viewport, with the key handling and sizing centralized; each mode's `Update` is a thin wrapper that syncs the viewport on whatever model the inner `update` returns, and the auto-quitting PR/run modes implement `FullView()` so the quit-time scrollback reprint in `main.go` is unclipped)
4. **`internal/config/`** - Viper config from `~/.config/gh-observer/config.yaml`; see `.config.example.yaml`
5. **`internal/timing/`** - Queue latency, runtime, and duration calculations
6. **`internal/debug/`** - `slog`-based debug logging to `os.TempDir()/gh-observer-debug/` (enabled via `--debug`/`-d`)

### Execution modes

**Input type**:

- **PR mode** (from `parseArgs()`) - Watches checks on a PR; accepts PR number, PR URL, or auto-detects from current branch
- **Run mode** (from `parseArgs()`) - Watches jobs in a standalone Actions run URL. No queue latency column (run-mode rows have no commit push event to reference). The "Pushed Xs ago" header uses `RunInfo.HeadPushedTime`, sourced from a GraphQL `Repository.object(oid:) ... on Commit` `pushedDate` lookup (with `committedDate` and REST `head_commit.timestamp` fallbacks) — see issue #349.
- **Repo mode** (from `--repo` flag, dispatched before `parseArgs()`) - Persistent dashboard watching all active PRs' checks plus standalone branch runs; completed checks fade out after `fade_success`/`fade_failure`. Never auto-quits (only `q`/`ctrl+c`); `ExitCode()` always returns 0. Interactive-only (no snapshot). Polls on its own `repo_refresh_interval` (default 30s).

**Output type** (from `term.IsTerminal(os.Stdout.Fd())`):

- **Interactive** (terminal) - Bubbletea TUI, live updates, auto-quits when all checks complete (repo mode is the exception: persistent)
- **Snapshot** (piped/CI) - Single-shot plain text output, exits with check status code

### TUI message flow

Key async message sequence for PR mode:

1. `PRInfoMsg` arrives → head SHA known → start polling checks
2. After `historyFetchDelay` (10s) and with rate limit > `minRateLimitForFetch` (100): dispatch `DiscoverWorkflows()`
3. `WorkflowsDiscoveredMsg` → dispatch parallel `FetchWorkflowHistory()` per workflow
4. `JobAveragesPartialMsg` per workflow → merge into ETA estimates
5. `allChecksComplete()` → `determineExitCode()` → quit

Run mode follows the same pattern with `RunInfoMsg` / `JobsUpdateMsg`.

### GraphQL architecture

`internal/github/graphql.go` fetches check runs via a single query:

```text
Repository → PullRequest → Commits → StatusCheckRollup → CheckRun
  → CheckSuite → WorkflowRun → Workflow → Name
```

Check names display as "Workflow Name / Job Name". Failed checks include inline error annotations (first 5 per check via GraphQL). Status/conclusion values normalized to lowercase. Supports cursor-based pagination for PRs with >100 status contexts.

### Historical job averages (ETA)

`internal/github/history.go` uses a two-phase incremental approach:

- **Phase 1: `DiscoverWorkflows()`** - Resolves run IDs from check URLs → workflow IDs; incremental cache (`knownRunIDToWorkflowID`, `knownFetchedWorkflowIDs`) avoids redundant calls
- **Phase 2: `FetchWorkflowHistory()`** - Parallel fetch of recent completed runs per workflow, averaging job durations per job name
- `--quick`/`-q` flag skips this entirely (faster startup, no ETA)
- Legacy monolithic `FetchJobAverages()` still available for snapshot mode

### Key timing calculations (`internal/timing/calculator.go`)

- **Queue latency**: `check.StartedAt - cycleStartTime` (how long GitHub took to queue after the CI cycle began). `cycleStartTime` is the later of the head commit's `pushedDate` (with `committedDate` fallback) and the PR's `createdAt` (issue #518), sourced from the same GraphQL query as the checks; the creation time clamps a push that predates the PR (a PR opened from an already-pushed branch, or a stale `committedDate` from a rebase). The Actions REST API exposes only the committer timestamp, not the push time.
- **Runtime**: `time.Now() - check.StartedAt` (in_progress only)
- **Final duration**: `check.CompletedAt - check.StartedAt`

### Rate limit handling

`ChecksUpdateMsg` carries `RateLimitRemaining`. When remaining < `rateBackoffThreshold` (10), refresh interval triples. History fetch gated at `minRateLimitForFetch` (100).

### Jujutsu (jj) VCS compatibility

`IsJujutsu()` walks up from cwd for a `.jj/` directory. When detected, `SetGITDirForJJ()` runs `jj git root` and sets `GIT_DIR` on `gh pr view` commands so they can find the branch in non-colocated repos. Detection and root path are cached via `sync.Once`.

### Exit codes

- **0** - All checks passed
- **1** - Any check failed (`failure`, `timed_out`, or `action_required`), or execution error

### Release workflow

`just release v1.0.0` creates the GitHub release tag. Pushing a `v*` tag triggers `.github/workflows/release.yml`, which builds cross-platform binaries via `gh-extension-precompile`, signs each with keyless cosign (one `<binary>.sigstore.json` Sigstore bundle per binary, verified in-CI before upload), and generates SLSA Level 3 provenance. Binaries are named `<os>-<arch>` (e.g., `darwin-arm64`) — **not** `<repo>_<version>_<os>-<arch>`. The signing, verification, and SLSA steps glob on this pattern; a rename that misses a glob fails the release loudly (the verify step requires a `.sigstore.json` bundle for every binary).

The module path is `github.com/fini-net/gh-observer/v4`. Go's semantic import versioning requires the major-version suffix to match the tags: without it the module proxy ignores every v2+ tag, so `go install ...@latest` and pkg.go.dev silently stayed on v0.9.1 until the suffix was added. A future `v5.0.0` tag needs `go.mod`, every internal import, the README `go install` lines and Go Reference badge, and the VEX product purl (`.just/vex.just`, `vex/generate-vex.sh`) moved to `/v5` first. Package docs on pkg.go.dev come from `doc.go` (the command) and the `// Package` comments on each `internal/` package. pkg.go.dev only discovers versions through index.golang.org, which only lists versions someone has requested from the module proxy, so release.yml's `announce-go-proxy` job requests each new tag from proxy.golang.org and POSTs to `pkg.go.dev/fetch/...` (module path read from `go.mod`); without it, a fresh tag can sit unindexed until someone happens to `go install` it.

`just release_status` re-checks the latest release locally: it fails loudly if any binary lacks its `.sigstore.json` (or legacy `.bundle`) signature bundle — the failure mode #521 exposed — and then runs the documented `cosign verify-blob` verification against assets downloaded from the release page, with the identity regexp derived from the repo remote so derived repos and forks verify their own releases. It targets the host-platform binary by default, a named binary via `just release_status darwin-arm64`, or every binary via `just release_status all`. Auxiliary assets (checksums, SBOMs) are listed but not signature-audited — only the `<os>-<arch>` binaries that release.yml signs are. Missing cosign exits 0 with a distinct "verification SKIPPED" status; a failed verification exits non-zero.

## Important implementation notes

- PR detection: `gh pr view` + JSON parsing; supports both SSH (`git@github.com:owner/repo.git`) and HTTPS remote formats
- GraphQL for check runs (single query gets workflow names); REST for PR metadata
- Enterprise API endpoints derive from the host via `APIURLsForHost`, mirroring go-gh (the gh CLI's library): `api.<host>` for `*.ghe.com` tenants, path-based `/api/v3` + `/api/graphql` for everything else; `GH_OBSERVER_API_URL` overrides both endpoints and `GH_OBSERVER_GRAPHQL_URL` overrides GraphQL alone (https only, or loopback http) — the pair also serves as the test seam that lets httptest-based tests in the root package and `internal/tui` reach host-based client construction (issue #530)
- Network errors during polling are non-fatal (stored in `m.err`, polling continues)
- Startup phase: TUI shows "Startup Phase" message while waiting for checks (typically 30-90s after PR creation)
- `.repo.toml` configures repo metadata for Claude/Copilot review just recipes
- `.opencode/` directory provides OpenCode AI editor integration
