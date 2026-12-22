# gh observer

OpenSSF:
[![OpenSSF Scorecard](https://img.shields.io/ossf-scorecard/github.com/fini-net/gh-observer?label=scorecard)](https://scorecard.dev/viewer/?uri=github.com/fini-net/gh-observer)
[![OpenSSF Best Practices](https://img.shields.io/cii/level/12633?label=best%20practices)](https://www.bestpractices.dev/projects/12633)
[![OpenSSF Silver progress](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fwww.bestpractices.dev%2Fprojects%2F12633.json&query=%24.badge_percentage_1&suffix=%25&label=silver&color=silver)](https://www.bestpractices.dev/projects/12633?criteria_level=1)
[![OpenSSF Baseline](https://www.bestpractices.dev/projects/12633/baseline)](https://www.bestpractices.dev/projects/12633)

GitHub:
![GitHub Issues](https://img.shields.io/github/issues/fini-net/gh-observer)
![GitHub Pull Requests](https://img.shields.io/github/issues-pr/fini-net/gh-observer)
![GitHub License](https://img.shields.io/github/license/fini-net/gh-observer)
![GitHub watchers](https://img.shields.io/github/watchers/fini-net/gh-observer)

Coverage/Golang:
[![codecov](https://codecov.io/gh/fini-net/gh-observer/graph/badge.svg)](https://codecov.io/gh/fini-net/gh-observer)
[![Go Reference](https://pkg.go.dev/badge/github.com/fini-net/gh-observer/v4.svg)](https://pkg.go.dev/github.com/fini-net/gh-observer/v4)
[![Mentioned in Awesome Go](https://awesome.re/mentioned-badge.svg)](https://github.com/avelino/awesome-go#continuous-integration)

A GitHub PR check, Actions run, and repo watcher that improves on
`gh pr checks --watch` by showing runtime metrics, queue latency, and better
handling of startup delays. It can also persistently watch all active
workflows across a repository with `--repo`.

![project banner: abstract representation of code flowing through a pull request, using interconnected nodes and lines.](docs/gh-observer-banner.jpeg)

## Why?

The existing `gh pr checks --watch` doesn't show how long checks have been
running, doesn't handle the 30-90s startup delay well, and doesn't show queue
latency. This creates anxiety when watching CI runs - "is it stuck or just
slow?"

### How is this different from gh-dash?

[gh-dash](https://github.com/dlvhdr/gh-dash) is a dashboard for your GitHub
work: a configurable view of pull requests, issues, and notifications across
all your repositories, where you can review, diff, approve, and merge.
gh-observer does one thing: it watches the checks of a single pull request, a
single Actions run, or everything active in one repository, and shows how long
each job has been running, how long it waited in GitHub's queue, and how that
compares to its recent history. Use gh-dash when the question is "what needs
my attention across my projects?" and gh-observer when it's "is this job stuck
or just slow?"

The two work well together. gh-dash can launch gh-observer on the pull request
under the cursor with a custom keybinding:

```yaml
keybindings:
  prs:
    - key: O
      name: gh observer
      command: gh observer https://github.com/{{.RepoName}}/pull/{{.PrNumber}}
```

<details>
<summary>Side-by-side comparison</summary>

| Capability | gh-dash | gh-observer |
| --- | --- | --- |
| What it is | Dashboard of PRs, issues, and notifications across repos | Watcher for the checks of one PR, one Actions run, or a repo's active runs |
| Per-check status | ✓ | ✓ |
| Elapsed time and final duration | — | ✓ |
| Queue latency | — | ✓ |
| Historical averages and expected finish time | — | ✓ |
| Inline failure annotations | — | ✓ |
| Before checks have started | Pending count, including required checks that haven't reported | Elapsed-time message ("GitHub typically takes 30-90s to queue jobs") |
| When everything finishes | Desktop notification (`w`) | Quits and returns an exit code (PR and run modes) |
| Exit code for scripts and CI | — (needs a TTY) | ✓ |
| Actions runs with no PR | — | ✓ |
| Review and merge actions (diff, approve, comment, checkout, merge, …) | ✓ | — |
| Approve workflows awaiting approval | ✓ (`V`) | — |
| Refresh | Timer (30 minutes by default) or `r` | Every 5s (configurable; 30s in repo mode) |

Based on gh-dash v4.28.0 (December 2026).

</details>

## Features

- ⏱️ **Runtime metrics** - Shows elapsed time: `3m 52s` tells you exactly how
  long checks have been running
- ⏳ **Queue latency** - Displays wait time: `15s` shows how long GitHub queued
  the job before starting, measured from when the CI cycle began (the later of
  the head commit's push and the PR's creation, so a PR opened from an
  already-pushed branch doesn't read misleadingly old)
- 🔄 **Real-time updates** - Auto-refreshes every 5s (configurable) without
  manual polling
- ⚡ **Startup phases** - Helpful messages like "Waiting for Actions to
  start..." during the 30-90s GitHub delay
- 🔧 **Actions run watching** - Monitor any GitHub Actions workflow run by
  URL, not just PR checks
- 🔭 **Repo watcher** - `--repo` persistently monitors all active workflows
  across a repo (PR checks grouped per PR plus standalone branch runs), with
  completed checks fading out after configurable windows
- 🛡️ **Rate limits** - Backs off automatically when approaching API limits to
  avoid interruptions (refresh interval triples below 10 remaining)
- 📊 **Historical averages** - Shows average runtime for each job based on
  recent completed runs, so you know if things are taking longer than usual;
  once fetched, running jobs also sort by expected finish instead of elapsed
  time, so the jobs due to finish first float to the top and stay put while
  they run (until then, or with `--quick`, rows sort by elapsed time)
- 👣 **Workflow steps** - Press `s` in any interactive mode to see which step
  each job is on and how long each step took
- ⚡ **`--quick` mode** - Skip the historical averages fetch when you just want
  a fast snapshot
- ✅ **CI-friendly** - Returns exit codes (0=success, 1=failure) for script
  automation

## Example Output

```ShellOutput
PR #123: Add new feature

Startup Phase (37s elapsed):
  ⏳ Waiting for Actions to start...
  💡 GitHub typically takes 30-90s to queue jobs after PR creation

PR #5: 🔶 [claude] /init 21:04:15 UTC
Updated 0s ago  •  Started 43h 8m 11s ago

Startup   Workflow/Job                                Duration   Avg

  15s ✗ MarkdownLint / lint                             5s        6s
   .github:13 - Failed with exit code: 1
   CLAUDE.md:100 - Lists should be surrounded by blank lines: CLAUDE.md:100 MD032/blanks-around-lists Lists should be surr

  15s ✓ Auto Assign / run                               5s        4s
  15s ✓ CUE Validation / verify                         6s        7s
  15s ✓ Checkov / scan                                 27s       31s
  15s ✓ Claude Code Review / claude-review          3m 52s   4m 10s
  15s ✓ Lint GitHub Actions workflows / actionlint      8s        9s
  39s ✓ Checkov                                         2s        2s

Press s to show steps, q to quit
```

## Example Animations

Thanks to [asciinema](https://asciinema.org/) we can show you how our extension
looks in practice.  You can compare to [old animations](docs/OldAnimations.md) to
see how we have evolved.

### PR that was already merged

![animation of checking the GHA status on a merged PR](docs/gh-observer-merged-pr2.gif)

This shows in real-time (not accelerated) how it goes when you check out a
PR that is already merged.

### PR in remote repo that was already merged

Running `gh observer https://github.com/MartinDelille/nautilus/pull/13` results in:

![animation of checking the GHA status on a merged PR in a remote repo](docs/gh-observer-uncloned-repo.gif)

Again in real-time, but now checking out a PR on a repo that we do not
have cloned locally.  Note: it requires the full URL.

### PR that was just created

![animation of watching checks after creating a PR](docs/gh-observer-active-pr.gif)

This was sped up 2x.  In this example, the Super-Linter check fails,
illustrating how error log output is integrated alongside the list of jobs.
The same run appears at 10x speed in the descriptions example below.

### PR that was just created with GHAs that use descriptions

![animation of watching checks after creating a PR with GHAs that use descriptions](docs/gh-observer-descriptions2.gif)

The [Super-Linter](https://github.com/super-linter/super-linter) and a few other
GitHub Actions utilize the description field to convey success or failure.  Our
extension doesn't show descriptions for successful checks and displays them for
cases with errors to be consistent with the GitHub Actions that make it easier
to show the right bit of the logs.  Since we don't try to show the logs for
super-linter, you're "stuck" clicking on the title of the job in your terminal
and it will open up in your favorite web browser.

This was sped up 10x.

## Installation

### Install precompiled binary

The easiest way to install gh-observer is as a GitHub CLI extension:

```bash
gh extension install fini-net/gh-observer
```

This installs a precompiled binary for your platform - no Go toolchain required. To install a specific version:

```bash
gh extension install fini-net/gh-observer --pin v1.0.0
```

### Or install via Homebrew

If you use [Homebrew](https://brew.sh), a cask in the
[chicks-net tap](https://github.com/chicks-net/homebrew-chicks) runs the
`gh` extension install for you and lets `brew` keep track of it:

```bash
brew install chicks-net/chicks/gh-observer
```

It installs the `gh` CLI as a dependency and gives you the same `gh observer`
command, so pick whichever install method you prefer. The cask installs
whatever `gh extension install` ships that day, so `brew upgrade gh-observer`
and `gh extension upgrade observer` both bring the latest release, and
`brew uninstall gh-observer` removes the extension.

Homebrew 6 and later ask before it loads anything from a tap that is not one of
its own. Installing by the full name is enough: it prompts once, and answering
`y` trusts this cask alone:

```ShellOutput
$ brew install chicks-net/chicks/gh-observer
Homebrew will trust and load this cask.
  chicks-net/chicks/gh-observer
==> Do you want to proceed with the trust change? [y/n]
```

To skip the prompt, trust the whole tap first. That allows Homebrew to run code
from every formula and cask there, now and later:

```bash
brew trust --tap chicks-net/chicks
```

Homebrew also prints a deprecation warning saying that the cask's
`postflight` hook is outdated. It is harmless; the tap follows it as
[chicks-net/homebrew-chicks#77](https://github.com/chicks-net/homebrew-chicks/issues/77).

If `gh observer` is already installed from somewhere else, such as a local
build, remove it first with `gh extension remove observer`. Two extensions
cannot provide the same command, so the install stops otherwise.

### Or install via go install

If you prefer installing via Go:

```bash
go install github.com/fini-net/gh-observer/v4@latest
```

### Or build from source

To build from source:

```bash
git clone https://github.com/fini-net/gh-observer.git
cd gh-observer
just build
```

## Upgrading

How you upgrade depends on how you installed gh-observer:

```bash
# If installed as a gh extension (recommended)
gh extension upgrade observer

# To upgrade all your gh extensions at once
gh extension upgrade --all

# If installed with Homebrew, which upgrades the gh extension
brew upgrade gh-observer

# If installed via go install
go install github.com/fini-net/gh-observer/v4@latest
```

If you installed as a gh extension with `--pin` to a specific version, `gh
extension upgrade` keeps you on that pinned version. To move to a newer
release, install the new version explicitly:

```bash
gh extension install fini-net/gh-observer --pin v1.1.0 --force
```

Upgrades are in-place and configuration (`~/.config/gh-observer/config.yaml`)
is backward compatible - no migration steps needed. If an upgrade fails or
leaves a broken install behind, `gh extension install fini-net/gh-observer
--force` reinstalls the latest release cleanly.

If you built from source, pull the latest changes and rebuild:

```bash
cd gh-observer
git pull
just build
```

## Usage

### Auto-detect PR from current branch

```bash
gh observer
```

### Watch specific PR in current repo

```bash
gh observer 123
```

### Watch external PR by URL

You can watch checks on any public PR by passing the full URL - no need to clone the repo:

```bash
gh observer https://github.com/StackExchange/dnscontrol/pull/3941
```

This works for any GitHub PR URL and is useful for:

- Reviewing checks on a colleague's PR in another repo
- Monitoring upstream dependencies before merging
- Following CI status on projects you don't have cloned locally

### GitHub Enterprise support

GitHub Enterprise URLs work with any hostname (issue #479):

```bash
# PR on a GitHub Enterprise instance
gh observer https://github.example.com/owner/repo/pull/123

# Actions run on a GitHub Enterprise instance
gh observer https://github.example.com/owner/repo/actions/runs/456

# Repo mode with host/owner/repo or URL form
gh observer --repo github.example.com/owner/repo
gh observer --repo https://github.example.com/owner/repo
```

Running `gh observer` inside an enterprise checkout auto-detects the host from
the `gh pr view` URL, and `gh observer --repo` (bare) detects it from the git
remote. For host-less arguments (a bare PR number or `owner/repo` slug), the
host comes from the `GH_HOST` environment variable (like the `gh` CLI),
defaulting to github.com.

Authentication follows the gh CLI's resolution order:

1. `GH_TOKEN` / `GITHUB_TOKEN` for github.com (or the `GH_HOST` host)
2. `GH_ENTERPRISE_TOKEN` / `GITHUB_ENTERPRISE_TOKEN` for enterprise hosts
3. `gh auth token --hostname <host>` (log in once with `gh auth login --hostname`)

Caveat: `GH_ENTERPRISE_TOKEN` / `GITHUB_ENTERPRISE_TOKEN` are host-agnostic —
the value is sent as a Bearer credential to *any* non-github.com host, not just
the enterprise host you configured it for. This mirrors go-gh's own env-var
semantics, but since hosts can come from arbitrary pasted URLs, avoid exporting
these env vars on machines where untrusted URLs get pasted; prefer
`gh auth login --hostname`, which binds credentials to a specific host.
The API override env vars (see Limitations below) have the same multi-host
shape: `GH_OBSERVER_API_URL` redirects both endpoint families and
`GH_OBSERVER_GRAPHQL_URL` redirects GraphQL alone — token included — for
*every* non-github.com host, so only set them on machines where that's
true, and never point them at anything that isn't yours.

Limitations: API endpoints are derived from the host, mirroring the gh
CLI's go-gh library: `*.ghe.com` tenants (GitHub Enterprise Cloud) use the
`api.<host>` subdomain convention; every other enterprise host — GitHub
Enterprise Server and custom domains — uses the path-based endpoints GHES
documents (`https://<host>/api/v3` and `https://<host>/api/graphql`). For
hosts whose API lives elsewhere — e.g. a GHES install that serves only
the `api.<host>` subdomain form, or a reverse proxy — set
`GH_OBSERVER_API_URL`: every non-github.com host then gets REST at
`<url>/` (go-github appends `api/v3/` unless the base already ends in
`/api/v3`) and GraphQL at `<url>/graphql`. `GH_OBSERVER_GRAPHQL_URL`
overrides just the GraphQL endpoint and wins over what the API override
derives, so the pair can express split layouts like GHES behind a proxy:
`GH_OBSERVER_API_URL=https://ghe.example.com` plus
`GH_OBSERVER_GRAPHQL_URL=https://ghe.example.com/api/graphql`. Override
values must be `https`, or plain `http` on a loopback host, since the
bearer token rides every request to the override targets. Invalid values
are ignored with a debug log (`--debug`), and the public host is never
redirected. Hostnames with ports are not supported in arguments, though
the override URLs may carry one (tests rely on that).

### Watch an Actions workflow run

You can also watch any GitHub Actions workflow run by passing its URL. This is
useful for monitoring CI triggered by a merge to main, a scheduled workflow,
or a `workflow_dispatch` event - things that aren't tied to a PR:

```bash
gh observer https://github.com/fini-net/gh-observer/actions/runs/25856656092
```

The display shows each job in the run with runtime metrics and historical
averages, just like PR mode but without the queue latency column:

```ShellOutput
fini-net/gh-observer: CI  15:04:05 UTC
Updated 5s ago  •  Pushed 2m ago

    Workflow/Job                                ThisRun   HistAvg

✓ CI / test                                      1m 30s    1m 25s
◐ CI / lint                                        45s        --
✗ CI / deploy                                    2m 10s    1m 50s

Press s to show steps, q to quit
```

The header shows the repo name, the run's display title, and how long ago
the head commit was pushed (or when the run was created if commit info is
unavailable). Exit code follows the same convention: 0 if all jobs succeed,
1 if any job fails.

### Watch all active workflows on a repo

`--repo` opens a persistent overview of every active workflow on a repository.
It shows open PRs (each with its checks grouped underneath) alongside
standalone non-PR workflow runs (post-merge, scheduled, or `workflow_dispatch`)
grouped by branch and commit. Completed checks fade out of the view after a
configurable window so the screen stays focused on what's still active. Repo
mode is always interactive — it keeps running until you quit with `q`/`ctrl+c`
and never auto-exits.

```bash
# Auto-detect owner/repo from the current git remote's origin URL
gh observer --repo

# Explicit owner/repo slug
gh observer --repo owner/repo

# Or a full GitHub URL
gh observer --repo https://github.com/owner/repo
```

Bare `--repo` also accepts a trailing positional, so `gh observer --repo owner/repo`
works (only `--repo=VALUE` rejects positionals). `--repo` cannot be combined
with `--quick` and requires an interactive terminal — snapshot mode is rejected
since a persistent watcher has no one-shot output.

```ShellOutput
fini-net/gh-observer  15:04:05 UTC
3 active PRs  •  2 branch runs  •  Updated 4s ago

PR #142: Refactor token handling
  15s ✓ CUE Validation / verify                        6s         -
  15s ✓ Lint GitHub Actions workflows / actionlint     8s         -
  12s ◐ Claude Code Review / claude-review           1m 32s       -

PR #138: Fix fade-out window edge case
  2m  ✓ CI / test                                    1m 40s       -
  1m  ✗ CI / lint                                       45s       -

PR #137: Update docs
  3m  ✓ MarkdownLint / lint                              5s        -

Branch: main
  ◐ 6af31c2 Refactor token handling                     9m 02s
    ✓ CI / build                                        1m 20s
    ✓ CI / deploy                                          50s
    ◐ Release / publish (workflow_dispatch)              1m 05s

Press s to show steps, q to quit
```

PR groups show each check's queue latency, runtime, and historical average
(when available). Standalone runs are grouped by branch and then by commit:
one row per head commit, showing the worst status of its jobs, the short SHA,
the commit subject, and the time across its runs, with the jobs of every
workflow that ran on that commit indented below. A run that was not
triggered by a push (scheduled, dispatched, and so on) is named by its
workflow and keeps its event as an annotation. A commit fades out as a unit
once all of its runs have finished. Transient fetch errors (e.g. 504
Gateway Timeout) do not replace the screen: the last good state stays
visible with a red error line so polling can self-heal.

Press `s` to list the steps within each job, under the jobs of PR groups and
commits alike — see [Show the steps within each job](#show-the-steps-within-each-job).

### Show the steps within each job

Sometimes "it's running" isn't enough, and you want to know whether that
four-minute job is stuck on `npm ci` again or is finally in the tests. Press
`s` in any of the three interactive modes to list the steps under each job:
which step a job has reached, how long each step took or has been running,
and which steps are still waiting. Press `s` again to hide them.

```ShellOutput
  15s ◐ CI / test                                    1m 12s    1m 25s
        ✓ Set up job                        1s
        ✓ Run actions/checkout@v4           2s
        ✓ Run actions/setup-go@v5           9s
        ◐ Run go test ./...             1m 00s
        · Post Run actions/checkout@v4
        · Complete job
  15s ✓ DCO                                              2s        2s
```

A job with more than 30 steps shows the step in progress and the steps
after it, leaving out its earliest finished steps and noting how many.
Checks that have no steps (third-party apps like DCO, commit statuses, the
Copilot review row) look the same either way.

Steps are hidden by default because they aren't free in every mode:

- **Run mode** gets them for nothing — the jobs it already polls carry
  their steps, so toggling costs no extra API requests.
- **PR mode and repo mode** look PR checks' steps up separately: with steps
  showing, each refresh of the checks is followed by one extra GraphQL
  request for every fifty checks whose steps still need looking up (those
  running, and finished ones the first time).

When PR mode finishes on its own with steps showing, it waits for that last
lookup before exiting, so the summary left in your scrollback shows each
job's final steps rather than a snapshot from a few seconds earlier. A
failed steps lookup doesn't replace the screen; it shows up as a red line
in the footer and the next poll tries again.

### Scroll through long output

All three interactive modes pin the header to the top of the screen and the
footer to the bottom. When the content between them doesn't fit — a PR with
many check runs (failure summaries and error annotations add several lines
per failed check), a run with a large job matrix, a repo dashboard with many
PR and branch groups, or any of those with steps showing — it scrolls with
vim-style keys (see the [keyboard reference](#keyboard-reference)). While the
content overflows, the footer swaps its plain quit hint for a vim-style
`Top`/`Bot`/percentage position plus as many key hints as fit the terminal
width. When PR or run mode finishes on its own, the completed summary lands
in scrollback in full rather than just the visible window.

### Keyboard reference

Every key works in all three interactive modes (PR, run, and `--repo`).
Snapshot mode (piped output or CI) has no keyboard and ignores all of this.

| Key(s)                                            | Action                                                                |
| ------------------------------------------------- | --------------------------------------------------------------------- |
| `q`, `ctrl+c`                                     | Quit                                                                  |
| `s`                                               | Show or hide the [steps in each job](#show-the-steps-within-each-job) |
| `j` / `k`, `↓` / `↑`                              | Scroll down / up one line                                             |
| `ctrl+f` / `ctrl+b`, `f` / `b`, `pgdown` / `pgup` | Scroll down / up one page                                             |
| `space`                                           | Scroll down one page                                                  |
| `ctrl+d` / `ctrl+u`, `d` / `u`                    | Scroll down / up half a page                                          |
| `G` / `gg`, `end` / `home`                        | Jump to the bottom / top                                              |

The scroll keys only do anything once the content is taller than the
terminal; until then the footer just says `Press s to show steps, q to quit`.
PR and run mode also quit by themselves once every check has finished, and
`--repo` keeps running until you press `q`.

### Skip historical averages for a faster snapshot

If you just want a quick look without waiting for the historical averages
fetch, use `--quick` (or `-q`):

```bash
gh observer --quick
gh observer -q 123
```

This skips the extra API calls for historical job runtimes and prints
immediately. Useful when you're in a hurry or don't have the API budget
to spare. `--quick` cannot be combined with `--repo`.

### Use in CI pipelines

Our primary focus is on improving the interactive experience, but we also
set the `exit` code for the process in a potentially useful way.

```bash
# Wait for PR checks to complete and exit with their status
gh observer && echo "All checks passed!"

# Wait for an Actions run to complete and exit with job status
gh observer https://github.com/owner/repo/actions/runs/123456789 && echo "All jobs passed!"
```

## Configuration

Create `~/.config/gh-observer/config.yaml` to customize settings:

```yaml
# Refresh interval for polling GitHub API (single PR/run mode)
refresh_interval: 5s

# Refresh interval for repo mode (--repo flag)
repo_refresh_interval: 30s

# How long completed checks remain visible before fading out (repo mode)
fade_success: 15m  # Successful checks disappear after 15 minutes
fade_failure: 30m  # Failed checks disappear after 30 minutes

# Color codes for terminal output (ANSI 256-color palette)
colors:
  success: 10  # Green - completed successfully
  failure: 9   # Red - completed with failure
  running: 11  # Yellow - currently in progress
  queued: 8    # Gray - waiting to start
```

See `.config.example.yaml` for reference.

## Authentication

gh observer uses GitHub authentication in this order:

1. `GITHUB_TOKEN` environment variable
2. `gh` CLI authentication (`gh auth token`)

Make sure you have either set up.

## Supported Platforms

Precompiled binaries are available for:

- **macOS**: Intel (amd64) and Apple Silicon (arm64)
- **Linux**: x86-64 (amd64) and ARM64
- **Windows**: x86-64 (amd64)

All binaries include supply chain security attestations for verification.

## Verifying Release Assets

Every release includes three independent mechanisms for verifying the integrity
and authenticity of downloaded binaries. You can use any combination of these
methods.

### Option 1: GitHub Build Attestations (recommended)

This is the simplest method and verifies that the binary was built by our
release workflow on GitHub's infrastructure:

```bash
gh attestation verify darwin-arm64 --owner fini-net
```

Replace `darwin-arm64` with the binary matching your platform. Available
binaries: `darwin-amd64`, `darwin-arm64`, `linux-amd64`, `linux-arm64`,
`freebsd-amd64`, `freebsd-arm64`, `windows-amd64.exe`, `windows-arm64.exe`.

### Option 2: Cosign Signatures (keyless)

Each binary is signed using Sigstore keyless signing. The signature, signing
certificate, and transparency-log entry are bundled into a single
`.sigstore.json` file. To verify a binary against its bundle:

```bash
cosign verify-blob darwin-arm64 \
  --bundle darwin-arm64.sigstore.json \
  --certificate-identity https://github.com/fini-net/gh-observer/.github/workflows/release.yml@refs/tags/v1.0.0 \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

Replace `v1.0.0` with the release version you are verifying. The
`.sigstore.json` files are available on the
[releases page](https://github.com/fini-net/gh-observer/releases). Releases
up to and including v4.1 name the bundle `<binary>.bundle`; the verify
command is identical with `--bundle <binary>.bundle`.

The release workflow runs this same verification against every binary before
uploading anything, so a release only ships with signatures that verify.

### Option 3: SLSA Provenance

Each release includes a `.intoto.jsonl` provenance attestation generated by the
[SLSA GitHub Generator](https://github.com/slsa-framework/slsa-github-generator),
providing SLSA Build Level 3 guarantees. This attestation is non-forgeable proof
of the build origin and can be verified using the
`slsa-verifier` tool:

```bash
slsa-verifier verify-artifact darwin-arm64 \
  --provenance-path gh-observer.intoto.jsonl \
  --source-uri github.com/fini-net/gh-observer \
  --builder-id https://github.com/slsa-framework/slsa-github-generator/.github/workflows/generator_generic_slsa3.yml
```

### Verifying Checksums Manually

You can also verify SHA-256 checksums directly. Download the checksums from the
release assets and compare:

```bash
sha256sum -c checksums.txt
```

### Verifying the Release Author

To verify the identity of the person or process that authored the release:

1. **Check the release tag commit** - View the author and DCO signature on the
   commit the release tag points to:

   ```bash
   git log -1 --format='Author: %an <%ae>%nSigned-off-by: %(trailers:key=Signed-off-by)' v1.8.0
   ```

2. **Check the GitHub release author** - Each release on the
   [releases page](https://github.com/fini-net/gh-observer/releases) shows the
   GitHub username of the maintainer who created it.

3. **Verify build attestations** - Confirms the binary was produced by the
   authorized release workflow (see Option 1 above).

See [Verifying Release Author Identity](.github/SECURITY.md#verifying-release-author-identity)
in the security policy for full details.

## Known Limitation: Live Logs for Slow Jobs

We'd love to show you live (non-error) logs while your jobs are still running —
especially for jobs that take over a minute. Unfortunately, the
[GitHub Actions API no longer returns logs in real-time](https://github.com/orgs/community/discussions/154834).
The logs endpoint returns a 404 while a job is in progress and only serves logs
after the job completes. This makes streaming or tailing job logs via the API
impossible today.

Multiple attempts to work around this (see
[#127](https://github.com/fini-net/gh-observer/issues/127)) have confirmed
there is no viable alternative. GitLab supports this; GitHub does not (yet).

If live job logs would help your workflow, please
[upvote and comment on the community discussion](https://github.com/orgs/community/discussions/154834)
to let GitHub know this matters. The more voices, the more likely we'll get a
real-time log streaming API.

## Testing

All major changes (including new features, bug fixes, and behavior changes)
must add or update tests that verify the changed functionality. Tests run
automatically in CI on every push to `main` and on every pull request (via the
[CI workflow](.github/workflows/ci.yml)). They also run locally before creating
a PR (via the `just pr` hook).

### Running tests locally

```bash
# Run all unit tests
just test
# Or equivalently
go test ./...

# Run a specific package
go test ./internal/timing/...
go test ./internal/github/...
go test ./internal/tui/...
go test ./internal/config/...
go test ./internal/debug/...
```

### What the tests cover

Unit tests cover timing calculations (queue latency, runtime, duration
formatting), GitHub API parsing (GraphQL check runs, REST workflow runs,
history fetching, PR URL and Actions run URL parsing), TUI logic (display
formatting, state updates, exit codes for both PR and run modes),
configuration loading, and debug logging. TUI rendering and live GitHub API
interactions are tested manually by running `just build` and pointing
the binary at a real PR or Actions run URL.

## Development

This project uses [just](https://github.com/casey/just) for task automation:

```bash
# Build the binary and install locally as gh extension
just build

# Run on current PR
gh observer

# Create a PR
just pr

# Merge a PR
just merge
```

## Architecture

Built with:

- [Bubbletea](https://github.com/charmbracelet/bubbletea) - TUI framework
- [Bubbles](https://github.com/charmbracelet/bubbles) - TUI components (spinner, scrolling viewport)
- [Lipgloss](https://github.com/charmbracelet/lipgloss) - Terminal styling
- [go-github](https://github.com/google/go-github) - GitHub API client
- [Viper](https://github.com/spf13/viper) - Configuration management

gh-observer is listed among the Charm-powered
[Development Tools in charm-in-the-wild](https://github.com/charm-and-friends/charm-in-the-wild#development-tools),
the community roundup of apps built with Charm libraries.

The application has three execution modes: PR mode (watch a pull request's
checks), run mode (watch a standalone Actions workflow run), and repo mode
(`--repo`, which persistently watches all active workflows across a repo via
a batched GraphQL query capped at the 10 most-recently-updated open PRs plus
a REST fetch of standalone workflow runs, applying fade-out filtering to
completed checks).

See `CLAUDE.md` for detailed implementation notes.  Read the [linear walkthrough](docs/linear-walkthrough.md)
to get a detailed walkthrough of the code and to learn why some
of the design choices were made.  See [Design Documentation](docs/DESIGN.md)
for a comprehensive description of all actors, actions, and data flows
within the system.

## Contributing

- [Code of Conduct](.github/CODE_OF_CONDUCT.md)
- [Contributing Guide](.github/CONTRIBUTING.md) includes a step-by-step guide to our
  [development process](.github/CONTRIBUTING.md#development-process).

## Support & Security

- [Getting Support](.github/SUPPORT.md)
- [Security Policy](.github/SECURITY.md) (including [release support scope and end-of-life policy](.github/SECURITY.md#release-support))
