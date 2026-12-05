package tui

import (
	"strings"
	"testing"
	"time"

	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
)

func TestGetCheckIcon(t *testing.T) {
	tests := []struct {
		name       string
		status     string
		conclusion string
		want       string
	}{
		{"completed success", "completed", "success", "✓"},
		{"completed failure", "completed", "failure", "✗"},
		{"completed cancelled", "completed", "cancelled", "⊗"},
		{"completed skipped", "completed", "skipped", "⊘"},
		{"completed timed_out", "completed", "timed_out", "⏱"},
		{"completed action_required", "completed", "action_required", "!"},
		{"completed unknown conclusion", "completed", "unknown", "?"},
		{"in_progress", "in_progress", "", "◐"},
		{"queued", "queued", "", "⏸"},
		{"unknown status", "unknown", "", "?"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := GetCheckIcon(tt.status, tt.conclusion)
			if got != tt.want {
				t.Errorf("GetCheckIcon(%q, %q) = %q, want %q", tt.status, tt.conclusion, got, tt.want)
			}
		})
	}
}

func TestFormatCheckName(t *testing.T) {
	tests := []struct {
		name  string
		check ghclient.CheckRunInfo
		want  string
	}{
		{
			name: "with workflow name",
			check: ghclient.CheckRunInfo{
				WorkflowName: "CI",
				Name:         "test",
			},
			want: "CI / test",
		},
		{
			name: "without workflow name",
			check: ghclient.CheckRunInfo{
				WorkflowName: "",
				Name:         "legacy-check",
			},
			want: "legacy-check",
		},
		{
			name: "empty names",
			check: ghclient.CheckRunInfo{
				WorkflowName: "",
				Name:         "",
			},
			want: "",
		},
		{
			name: "workflow with special characters",
			check: ghclient.CheckRunInfo{
				WorkflowName: "Build & Deploy",
				Name:         "deploy-prod",
			},
			want: "Build & Deploy / deploy-prod",
		},
		{
			name: "GHAS code scanning check",
			check: ghclient.CheckRunInfo{
				WorkflowName: "Code scanning",
				Name:         "Checkov",
			},
			want: "Code scanning / Checkov",
		},
		{
			name: "GHAS check with AppName fallback",
			check: ghclient.CheckRunInfo{
				AppName: "GitHub Code Scanning",
				Name:    "analyze",
			},
			want: "GitHub Code Scanning / analyze",
		},
		{
			name: "WorkflowName takes priority over AppName",
			check: ghclient.CheckRunInfo{
				WorkflowName: "CI",
				AppName:     "GitHub Actions",
				Name:        "test",
			},
			want: "CI / test",
		},
		{
			name: "third-party app with AppName",
			check: ghclient.CheckRunInfo{
				AppName: "Bridgecrew",
				Name:    "Checkov",
			},
			want: "Bridgecrew / Checkov",
		},
		{
			name: "no workflow or app name",
			check: ghclient.CheckRunInfo{
				Name: "legacy-check",
			},
			want: "legacy-check",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatCheckName(tt.check)
			if got != tt.want {
				t.Errorf("FormatCheckName() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestStripVariationSelectors(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "VS16 emoji presentation selector removed",
			in:   "☑️ Ready",
			want: "☑ Ready",
		},
		{
			name: "VS15 text presentation selector removed",
			in:   "☑︎ Ready",
			want: "☑ Ready",
		},
		{
			name: "plain emoji without variation selector is unchanged",
			in:   "🚀 deploy",
			want: "🚀 deploy",
		},
		{
			name: "plain ASCII is unchanged",
			in:   "add renovate with 14-day cooldown, fixes #14",
			want: "add renovate with 14-day cooldown, fixes #14",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stripVariationSelectors(tt.in)
			if got != tt.want {
				t.Errorf("stripVariationSelectors(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestFormatCheckNameWithTruncate(t *testing.T) {
	tests := []struct {
		name     string
		check    ghclient.CheckRunInfo
		maxWidth int
		want     string
	}{
		{
			name: "no truncation needed",
			check: ghclient.CheckRunInfo{
				WorkflowName: "CI",
				Name:         "test",
			},
			maxWidth: 20,
			want:     "CI / test",
		},
		{
			name: "truncation needed",
			check: ghclient.CheckRunInfo{
				WorkflowName: "CI",
				Name:         "very-long-job-name-here",
			},
			maxWidth: 15,
			want:     "CI / very-long…",
		},
		{
			name: "exact fit",
			check: ghclient.CheckRunInfo{
				WorkflowName: "CI",
				Name:         "test",
			},
			maxWidth: 10,
			want:     "CI / test",
		},
		{
			name: "very small width",
			check: ghclient.CheckRunInfo{
				WorkflowName: "CI",
				Name:         "test",
			},
			maxWidth: 5,
			want:     "CI /…",
		},
		{
			name: "CJK characters in job name no truncation",
			check: ghclient.CheckRunInfo{
				WorkflowName: "CI",
				Name:         "ビルド",
			},
			maxWidth: 20,
			want:     "CI / ビルド",
		},
		{
			name: "CJK characters in job name truncation",
			check: ghclient.CheckRunInfo{
				WorkflowName: "CI",
				Name:         "テストビルド",
			},
			maxWidth: 10,
			want:     "CI / テス…",
		},
		{
			name: "emoji in job name no truncation",
			check: ghclient.CheckRunInfo{
				WorkflowName: "Build",
				Name:         "🚀 deploy",
			},
			maxWidth: 20,
			want:     "Build / 🚀 deploy",
		},
		{
			name: "emoji in job name truncation",
			check: ghclient.CheckRunInfo{
				WorkflowName: "Build",
				Name:         "🚀 deploy-prod",
			},
			maxWidth: 15,
			want:     "Build / 🚀 dep…",
		},
		{
			name: "CJK workflow name truncation",
			check: ghclient.CheckRunInfo{
				WorkflowName: "検証ワークフロー",
				Name:         "テスト",
			},
			maxWidth: 10,
			want:     "検証ワー…",
		},
		{
			name: "no workflow CJK truncation",
			check: ghclient.CheckRunInfo{
				WorkflowName: "",
				Name:         "ビルドテスト実行",
			},
			maxWidth: 5,
			want:     "ビル…",
		},
		{
			name: "AppName fallback no truncation",
			check: ghclient.CheckRunInfo{
				AppName: "GitHub Code Scanning",
				Name:    "analyze",
			},
			maxWidth: 30,
			want:     "GitHub Code Scanning / analyze",
		},
		{
			name: "AppName fallback truncation",
			check: ghclient.CheckRunInfo{
				AppName: "GitHub Code Scanning",
				Name:    "very-long-job-name-here",
			},
			maxWidth: 28,
			want:     "GitHub Code Scanning / very…",
		},
		{
			name: "WorkflowName priority over AppName in truncation",
			check: ghclient.CheckRunInfo{
				WorkflowName: "CI",
				AppName:     "GitHub Actions",
				Name:        "very-long-job-name-here",
			},
			maxWidth: 15,
			want:     "CI / very-long…",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatCheckNameWithTruncate(tt.check, tt.maxWidth)
			if got != tt.want {
				t.Errorf("FormatCheckNameWithTruncate() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFormatAvg(t *testing.T) {
	check := ghclient.CheckRunInfo{Name: "my-job"}

	t.Run("nil map", func(t *testing.T) {
		got := FormatAvg(check, nil)
		if got != "--" {
			t.Errorf("FormatAvg() = %q, want %q", got, "--")
		}
	})

	t.Run("missing key", func(t *testing.T) {
		got := FormatAvg(check, map[string]time.Duration{"other-job": 5 * time.Minute})
		if got != "--" {
			t.Errorf("FormatAvg() = %q, want %q", got, "--")
		}
	})

	t.Run("zero duration", func(t *testing.T) {
		got := FormatAvg(check, map[string]time.Duration{"my-job": 0})
		if got != "0s" {
			t.Errorf("FormatAvg() = %q, want %q", got, "0s")
		}
	})

	t.Run("valid duration", func(t *testing.T) {
		got := FormatAvg(check, map[string]time.Duration{"my-job": 2*time.Minute + 30*time.Second})
		if got != "2m 30s" {
			t.Errorf("FormatAvg() = %q, want %q", got, "2m 30s")
		}
	})

	t.Run("AdvSec check with aliased average", func(t *testing.T) {
		advSecCheck := ghclient.CheckRunInfo{Name: "CodeQL", AppName: "GitHub Advanced Security"}
		averages := map[string]time.Duration{"CodeQL": 2 * time.Minute}
		got := FormatAvg(advSecCheck, averages)
		if got != "2m 0s" {
			t.Errorf("FormatAvg() = %q, want %q", got, "2m 0s")
		}
	})
}

func TestBuildNameColumnCJK(t *testing.T) {
	widths := ColumnWidths{NameWidth: 20}
	check := ghclient.CheckRunInfo{
		WorkflowName: "CI",
		Name:         "ビルド",
	}
	got := BuildNameColumn(check, widths, false)
	// "CI / ビルド" has display width 11, so 9 padding spaces
	want := "CI / ビルド         "
	if got != want {
		t.Errorf("BuildNameColumn() = %q, want %q", got, want)
	}
}

func TestFormatAlignedColumnsCJK(t *testing.T) {
	widths := ColumnWidths{
		QueueWidth:    5,
		NameWidth:     10,
		DurationWidth: 5,
		AvgWidth:      5,
	}
	queueCol, nameCol, durationCol, avgCol := FormatAlignedColumns("30s", "ビルド", "1m", "--", widths)
	// "ビルド" has display width 6, NameWidth=10, padding=4
	if nameCol != "ビルド    " {
		t.Errorf("nameCol = %q, want %q", nameCol, "ビルド    ")
	}
	// "30s" = 3 display cells, QueueWidth=5, padding=2
	if queueCol != "  30s" {
		t.Errorf("queueCol = %q, want %q", queueCol, "  30s")
	}
	// "1m" = 2 display cells, DurationWidth=5, padding=3
	if durationCol != "   1m" {
		t.Errorf("durationCol = %q, want %q", durationCol, "   1m")
	}
	// "--" = 2 display cells, AvgWidth=5, padding=3
	if avgCol != "   --" {
		t.Errorf("avgCol = %q, want %q", avgCol, "   --")
	}
}

func TestCalculateColumnWidthsCJK(t *testing.T) {
	now := time.Now()
	started := now.Add(-5 * time.Minute)
	inProgressStarted := now.Add(-2 * time.Minute)
	checks := []ghclient.CheckRunInfo{
		{Name: "ビルドテスト実行チェックを確認するプロセス", Status: "completed", Conclusion: "success", StartedAt: &started, CompletedAt: &now},
		{Name: "deploy", WorkflowName: "🚀配信ワークフロー実行プロセス", Status: "in_progress", StartedAt: &inProgressStarted},
	}
	widths := CalculateColumnWidths(checks, time.Time{}, nil)

	// "🚀配信ワークフロー実行プロセス / deploy" has display width 39
	// "ビルドテスト実行チェックを確認するプロセス" has display width 42, capped at maxNameWidth=60
	// max of these display widths is 42
	if widths.NameWidth != 42 {
		t.Errorf("NameWidth = %d, want 42", widths.NameWidth)
	}
}

func TestFormatDescriptionCJK(t *testing.T) {
	widths := ColumnWidths{
		QueueWidth:    5,
		NameWidth:     10,
		DurationWidth: 5,
		AvgWidth:      5,
	}
	// totalWidth = 5+1+1+10+2+5+2+5 = 31, maxLen = 27
	// Display width of the CJK string is 58, truncated to 27 display cells
	got := FormatDescription("テスト実行の詳細説明を入力してくださいここに追加情報ですよ", widths)
	want := "テスト実行の詳細説明を入力…"
	if got != want {
		t.Errorf("FormatDescription() = %q, want %q", got, want)
	}
}

func TestSortCheckRunsByAverage(t *testing.T) {
	// Issue #574: once historical averages are available, in_progress rows
	// order by expected finish (average duration) instead of elapsed runtime,
	// with no-average running jobs following the ones that have an average.
	now := time.Now()

	// A slow integration suite that just started, a lint job nearing its
	// (short) expected finish, a unit job that completed in 15m, and a
	// queued deploy. Under the pre-#574 elapsed ordering the fresh
	// integration floats to the top because it started last.
	newChecks := func() []ghclient.CheckRunInfo {
		return []ghclient.CheckRunInfo{
			{Name: "integration", Status: "in_progress", StartedAt: ptrTime(now.Add(-5 * time.Second))},
			{Name: "lint", Status: "in_progress", StartedAt: ptrTime(now.Add(-40 * time.Second))},
			{Name: "unit", Status: "completed", StartedAt: ptrTime(now.Add(-20 * time.Minute)), CompletedAt: ptrTime(now.Add(-5 * time.Minute))},
			{Name: "deploy", Status: "queued"},
		}
	}
	names := func(checks []ghclient.CheckRunInfo) string {
		parts := make([]string, len(checks))
		for i, c := range checks {
			parts[i] = c.Name
		}
		return strings.Join(parts, ",")
	}

	t.Run("averages present: running jobs ordered by historical average", func(t *testing.T) {
		checks := newChecks()
		avgs := map[string]time.Duration{"integration": 12 * time.Minute, "lint": 30 * time.Second}
		SortCheckRuns(checks, avgs)
		if got, want := names(checks), "lint,integration,unit,deploy"; got != want {
			t.Errorf("order = %q, want %q", got, want)
		}
	})

	t.Run("partially present: no-average running job follows jobs with averages", func(t *testing.T) {
		checks := newChecks()
		avgs := map[string]time.Duration{"lint": 30 * time.Second}
		SortCheckRuns(checks, avgs)
		// integration has no average: band 1, after the completed unit job
		// despite having the smallest elapsed runtime.
		if got, want := names(checks), "lint,unit,integration,deploy"; got != want {
			t.Errorf("order = %q, want %q", got, want)
		}
	})

	t.Run("nil map keeps pre-#574 elapsed ordering", func(t *testing.T) {
		checks := newChecks()
		SortCheckRuns(checks, nil)
		if got, want := names(checks), "integration,lint,unit,deploy"; got != want {
			t.Errorf("order = %q, want %q", got, want)
		}
	})

	t.Run("empty map behaves like nil", func(t *testing.T) {
		checks := newChecks()
		SortCheckRuns(checks, map[string]time.Duration{})
		if got, want := names(checks), "integration,lint,unit,deploy"; got != want {
			t.Errorf("order = %q, want %q", got, want)
		}
	})
}

func TestSortKeyDuration(t *testing.T) {
	// Direct unit twin of TestRunJobSortKeyDuration (run mode): the two
	// helpers are documented mirrors, so they get mirrored tests to make
	// any divergence visible. The negative-duration clamps in particular
	// are unit-level behavior the order-level SortCheckRuns tests can't
	// observe: a clamped key of 0 and an unclamped negative key often
	// produce the same order, so only calling the helper can prove the
	// clamp ran.
	now := time.Now()

	t.Run("completed with duration", func(t *testing.T) {
		check := ghclient.CheckRunInfo{
			Status:      "completed",
			StartedAt:   ptrTime(now.Add(-2 * time.Minute)),
			CompletedAt: ptrTime(now.Add(-1 * time.Minute)),
		}
		band, d := sortKeyDuration(check, nil)
		if band != 0 || d != time.Minute {
			t.Errorf("sortKeyDuration() = (%d, %v), want (0, 1m)", band, d)
		}
	})

	t.Run("completed missing timestamps yields zero", func(t *testing.T) {
		band, d := sortKeyDuration(ghclient.CheckRunInfo{Status: "completed"}, nil)
		if band != 0 || d != 0 {
			t.Errorf("sortKeyDuration() = (%d, %v), want (0, 0)", band, d)
		}
	})

	t.Run("completed with negative final duration clamps to zero", func(t *testing.T) {
		// clock skew: a completed check whose CompletedAt predates its
		// StartedAt would otherwise key band 0 by a negative duration
		// and sort before every on-time completed check.
		check := ghclient.CheckRunInfo{
			Status:      "completed",
			StartedAt:   ptrTime(now),
			CompletedAt: ptrTime(now.Add(-2 * time.Minute)),
		}
		band, d := sortKeyDuration(check, nil)
		if band != 0 || d != 0 {
			t.Errorf("sortKeyDuration() = (%d, %v), want (0, 0)", band, d)
		}
	})

	t.Run("in_progress with startedAt, nil averages keys elapsed in band 0", func(t *testing.T) {
		check := ghclient.CheckRunInfo{
			Status:    "in_progress",
			StartedAt: ptrTime(now.Add(-90 * time.Second)),
		}
		band, d := sortKeyDuration(check, nil)
		if band != 0 || d <= 0 {
			t.Errorf("sortKeyDuration() = (%d, %v), want (0, positive)", band, d)
		}
	})

	t.Run("in_progress missing startedAt yields zero", func(t *testing.T) {
		band, d := sortKeyDuration(ghclient.CheckRunInfo{Status: "in_progress"}, nil)
		if band != 0 || d != 0 {
			t.Errorf("sortKeyDuration() = (%d, %v), want (0, 0)", band, d)
		}
	})

	t.Run("in_progress with future startedAt clamps runtime to zero", func(t *testing.T) {
		// clock skew: a check whose start timestamp lands in the future
		// yields a negative time.Since; clamping keeps it at 0 instead
		// of keying it before checks that started first.
		check := ghclient.CheckRunInfo{
			Status:    "in_progress",
			StartedAt: ptrTime(now.Add(2 * time.Minute)),
		}
		band, d := sortKeyDuration(check, nil)
		if band != 0 || d != 0 {
			t.Errorf("sortKeyDuration() = (%d, %v), want (0, 0)", band, d)
		}
	})

	t.Run("queued falls to band 2", func(t *testing.T) {
		band, d := sortKeyDuration(ghclient.CheckRunInfo{Status: "queued"}, nil)
		if band != 2 || d != 0 {
			t.Errorf("sortKeyDuration(queued) = (%d, %v), want (2, 0)", band, d)
		}
	})

	t.Run("in_progress with average keys band 0 by average (issue #574)", func(t *testing.T) {
		check := ghclient.CheckRunInfo{
			Status:    "in_progress",
			Name:      "build",
			StartedAt: ptrTime(now.Add(-90 * time.Second)),
		}
		band, d := sortKeyDuration(check, map[string]time.Duration{"build": 12 * time.Minute})
		if band != 0 || d != 12*time.Minute {
			t.Errorf("sortKeyDuration() = (%d, %v), want (0, 12m)", band, d)
		}
	})

	t.Run("in_progress with negative average clamps to zero", func(t *testing.T) {
		// a corrupt negative average must not key the job before every
		// on-time job in band 0 - the clamp leaves it at 0.
		check := ghclient.CheckRunInfo{
			Status:    "in_progress",
			Name:      "build",
			StartedAt: ptrTime(now.Add(-90 * time.Second)),
		}
		band, d := sortKeyDuration(check, map[string]time.Duration{"build": -5 * time.Minute})
		if band != 0 || d != 0 {
			t.Errorf("sortKeyDuration() = (%d, %v), want (0, 0)", band, d)
		}
	})

	t.Run("in_progress without average keys band 1 by elapsed (issue #574)", func(t *testing.T) {
		check := ghclient.CheckRunInfo{
			Status:    "in_progress",
			Name:      "new-job",
			StartedAt: ptrTime(now.Add(-90 * time.Second)),
		}
		band, d := sortKeyDuration(check, map[string]time.Duration{"build": time.Minute})
		if band != 1 || d <= 0 || d >= 2*time.Minute {
			t.Errorf("sortKeyDuration() = (%d, %v), want (1, ~90s elapsed)", band, d)
		}
	})

	t.Run("empty averages map keeps pre-#574 elapsed key in band 0", func(t *testing.T) {
		check := ghclient.CheckRunInfo{
			Status:    "in_progress",
			Name:      "build",
			StartedAt: ptrTime(now.Add(-90 * time.Second)),
		}
		band, d := sortKeyDuration(check, map[string]time.Duration{})
		if band != 0 || d <= 0 || d >= 2*time.Minute {
			t.Errorf("sortKeyDuration() = (%d, %v), want (0, ~90s elapsed)", band, d)
		}
	})
}
