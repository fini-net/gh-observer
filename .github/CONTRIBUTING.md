# Contributing to this project

This has started as a personal project, but I am doing it publicly on github
with the hope that it is helpful to some folks.  If you notice something that
could be better, please file an [issue](../../../issues).

## Other docs

Please review the [Contributor Covenant](CODE_OF_CONDUCT.md) to understand our
base expectations for participation.

There is a [Security Policy](SECURITY.md) for security-related issues.

## Reporting problems

Please file a [github issue](../../../issues) with a clear summary of your problem.
Output samples and exact error messages will help in debugging.

Please paste text into the bug report rather than taking a screen shot
unless a screen shot is the only way to convey your problem.

## Developer Certificate of Origin (DCO)

To ensure that all contributors are legally authorized to submit their
contributions, this project requires every commit to include a `Signed-off-by:`
trailer.  This applies to every commit, not just PR merge commits.

Use `git commit -s` to automatically append the trailer:

```bash
git commit -s -m "your commit message"
```

This asserts that you agree to the **Developer Certificate of Origin, version
1.1**:

> By making a contribution to this project, I certify that:
>
> 1. The contribution was created in whole or in part by me and I have the
>    right to submit it under the open source license indicated in the file; or
> 2. The contribution is based upon previous work that, to the best of my
>    knowledge, is covered under an appropriate open source license and I have
>    the right under that license to submit that work with modifications,
>    whether created in whole or in part by me, under the same open source
>    license (unless I am permitted to submit under a different license); or
> 3. The contribution was provided directly to me by some other person who
>    certified (1), (2) or (3) and I have not modified it.
> 4. I understand and agree that this project and the contribution are public
>    and that a record of the contribution (including all personal information
>    I submit with it) is maintained indefinitely and may be redistributed
>    consistent with this project or the open source license(s) involved.

Pull requests missing `Signed-off-by:` on any commit will be flagged by the
[DCO GitHub App](https://github.com/apps/dco) and cannot be merged until the
trailers are added.

To fix a missing trailer on the most recent commit:

```bash
git commit --amend -s
```

To fix multiple commits, use an interactive rebase with `git rebase -i` and
add `-s` to each pick line, or use `git filter-repo` for broader
history fixes.

## Testing

**Test policy:** All major changes to this project (including new features, bug
fixes, and behavior changes) must add or update tests that verify the changed
functionality. Pull requests for major changes without corresponding test
updates may be asked to add tests before merging.

Please run the tests before submitting a pull request. The `just pr` command
runs tests automatically, but you can also run them directly:

```bash
# Run all unit tests
just test
# Or equivalently
go test ./...

# Run tests with a coverage profile and per-function summary
just cover

# Run a specific package
go test ./internal/timing/...
go test ./internal/github/...
go test ./internal/tui/...
go test ./internal/config/...
go test ./internal/debug/...
```

Tests also run automatically in CI on every push to `main` and every pull
request via the [`ci.yml`](workflows/ci.yml) workflow, which also uploads
coverage to [Codecov](https://codecov.io/gh/fini-net/gh-observer). If CI
tests fail on your PR, please address the failures before requesting review.

### What the tests cover

Unit tests cover timing calculations (queue latency, runtime, duration
formatting), GitHub API parsing (GraphQL check runs, REST workflow runs,
history fetching, PR URL and Actions run URL parsing), TUI logic (display
formatting, state updates, exit codes for both PR and run modes),
configuration loading, and debug logging. When adding new functionality or
changing existing behavior, add or update the corresponding test cases in the
same package (e.g., changes to `internal/timing/calculator.go` should have
tests in `internal/timing/calculator_test.go`).

TUI rendering and live GitHub API interactions are tested manually by running
`just build` and pointing the binary at a real PR or Actions run URL.

## Building and running locally

`just build` compiles the binary and installs your working copy as the
`gh observer` extension, replacing any released version you had installed:

```bash
# Build the binary and install locally as gh extension
just build

# Run it on the current branch's PR
gh observer
```

To go back to the released version afterward, run
`gh extension remove observer` and then
`gh extension install fini-net/gh-observer`.

## Contributing code

- Major changes should probably be discussed in an [issue](../../../issues) first.
- Fork the repo on github.
- Make a branch in your branch on your repo.
- Add commits with good commit messages (use `git commit -s` to include the DCO trailer).
- Open a pull request on github.
- Check the github actions on your PR to see if there's anything to fix.

## Development requirements

- `just`
- `gh` - github CLI
- `bash`

## Coding standards

Go code follows the standard Go conventions: gofmt formatting and the
style guidance in Effective Go
(<https://go.dev/doc/effective_go>). Contributions are expected to be
gofmt-clean; this is enforced automatically by golangci-lint in
pre-commit and CI, along with a broader linter set. Shell scripts must
pass shellcheck.

## Architecture

Built with:

- [Bubbletea](https://github.com/charmbracelet/bubbletea) - TUI framework
- [Bubbles](https://github.com/charmbracelet/bubbles) - TUI components (spinner, scrolling viewport)
- [Lipgloss](https://github.com/charmbracelet/lipgloss) - Terminal styling
- [go-github](https://github.com/google/go-github) - GitHub API client
- [Viper](https://github.com/spf13/viper) - Configuration management

The application has three execution modes: PR mode (watch a pull request's
checks), run mode (watch a standalone Actions workflow run), and repo mode
(`--repo`, which persistently watches all active workflows across a repo via
a batched GraphQL query capped at the 10 most-recently-updated open PRs plus
a REST fetch of standalone workflow runs, applying fade-out filtering to
completed checks).

Where to read more:

- [`CLAUDE.md`](../CLAUDE.md) has detailed implementation notes.
- The [linear walkthrough](../docs/linear-walkthrough.md) walks through the
  code in order and explains why some of the design choices were made.
- The [Design Documentation](../docs/DESIGN.md) describes all actors,
  actions, and data flows within the system.

## Development process

![dev-process animation](../docs/dev-process.gif)

The [justfile](../justfile) is used for centralizing snippets for build
and development purposes.

The full development cycle works via the command line.

1. Starting with a cloned repo, run `just branch $some-name`
1. Make some changes and make sure your last commit message conveys your
   overall purpose.
1. Run `just pr` and it will create a PR based on your last commit message.
1. Optionally, you can make other commits or update the PR description.
1. Finally, `just merge` will merge the PR with squashed commit history and
   cleaned up branches locally and remotely.  You'll end up with a repo back
   on `main` (release) branch with the latest `git pull`ed.

Run `just` anywhere in the repo to see which subcommands are available here.
You should get a more colorful version of this:

```bash
% just
just --list
Available recipes:
    [Claude Code]
    claude_permissions_check # Check Claude Code permissions structure
    claude_permissions_sort  # Sort Claude Code permissions in canonical order

    [Copilot]
    copilot_pick             # Interactive Copilot suggestion picker
    copilot_refresh          # Request a new Copilot review on current PR
    copilot_rollback         # Restore from Copilot backup

    [Process]
    again                    # push changes, update PR description, and watch GHAs
    branch branchname        # start a new branch
    claude_review            # Claude's latest PR code review
    merge                    # merge PR and return to starting point
    pr                       # PR create v5.4
    pr_checks                # watch GHAs then check for Copilot suggestions
    pr_update                # update the Done section of PR description with current commits
    pr_verify                # add or append to Verify section from stdin
    prweb                    # view PR in web browser
    release rel_version      # make a release
    release_age              # check how long ago the last release was
    sync                     # escape from branch, back to starting point

    [Template Maintenance]
    checksums_diff filepath  # Show diff between local and latest template version
    checksums_generate       # Generate versioned checksums from git history (template-repo only)
    cue-sync-from-github     # sync description and topics from GitHub API into .repo.toml
    update_from_template     # Update .just modules from template-repo (derived repos only)

    [Testing/Automation]
    checksums_verify         # Verify local .just files against template versions
    pr_body_test             # test PR body update logic
    repo_toml_check          # check if generated shell file is up-to-date
    repo_toml_generate       # generate shell variables from .repo.toml
    template_sync_test       # test template sync logic

    [Testing/Compliance]
    compliance_check         # our own repo compliance check
    cue-verify               # use Cue to verify /.repo.toml validity and flag configuration
    shellcheck               # run shellcheck on all bash scripts in just recipes

    [Utility]
    clean_template           # clean debris out of template
    list                     # list recipes (default works without naming it)
    utcdate                  # print UTC date in ISO format
Your justfile is waiting for more scripts and snippets
```
