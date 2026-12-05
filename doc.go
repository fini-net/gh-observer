// gh-observer watches GitHub pull request checks and Actions workflow runs
// from the terminal. It improves on `gh pr checks --watch` by showing queue
// latency, runtime, and ETA estimates from historical job durations, and by
// handling the startup delay before checks first appear.
//
// It is normally installed as a gh CLI extension:
//
//	gh extension install fini-net/gh-observer
//
// or with go install:
//
//	go install github.com/fini-net/gh-observer/v4@latest
//
// Usage:
//
//	gh observer                    # watch the current branch's PR
//	gh observer 123                # watch PR #123 in the current repo
//	gh observer <PR URL>           # watch a PR in any repo
//	gh observer <Actions run URL>  # watch a standalone workflow run
//	gh observer --repo [owner/repo] # dashboard of all active PRs and runs
//
// Flags:
//
//	-q, --quick   skip fetching historical averages (no ETA, faster startup)
//	-d, --debug   log internal state to a file under the system temp dir
//	--repo        persistent repo dashboard; bare --repo uses the git remote
//
// In a terminal it runs an interactive TUI that exits when all checks
// finish. When stdout is not a terminal it prints a single plain-text
// snapshot. The exit code is 0 when every check passed and 1 when any check
// failed or an error occurred.
//
// Settings live in ~/.config/gh-observer/config.yaml.
package main
