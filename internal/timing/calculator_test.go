package timing

import (
	"testing"
	"time"

	ghclient "github.com/fini-net/gh-observer/v4/internal/github"
)

func TestQueueLatency(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name        string
		commitTime  time.Time
		check       ghclient.CheckRunInfo
		wantSeconds int
		wantZero    bool
	}{
		{
			name:       "nil StartedAt returns zero",
			commitTime: now,
			check: ghclient.CheckRunInfo{
				StartedAt: nil,
			},
			wantZero: true,
		},
		{
			name:       "zero commitTime returns zero",
			commitTime: time.Time{},
			check: ghclient.CheckRunInfo{
				StartedAt: new(now.Add(30 * time.Second)),
			},
			wantZero: true,
		},
		{
			name:       "normal latency calculation",
			commitTime: now,
			check: ghclient.CheckRunInfo{
				StartedAt: new(now.Add(45 * time.Second)),
			},
			wantSeconds: 45,
		},
		{
			name:       "zero latency when check starts immediately",
			commitTime: now,
			check: ghclient.CheckRunInfo{
				StartedAt: new(now),
			},
			wantSeconds: 0,
		},
		{
			name:       "long latency",
			commitTime: now,
			check: ghclient.CheckRunInfo{
				StartedAt: new(now.Add(5 * time.Minute)),
			},
			wantSeconds: 300,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := QueueLatency(tt.commitTime, tt.check)
			if tt.wantZero {
				if got != 0 {
					t.Errorf("QueueLatency() = %v, want 0", got)
				}
				return
			}
			gotSeconds := int(got.Seconds())
			if gotSeconds != tt.wantSeconds {
				t.Errorf("QueueLatency() = %v seconds, want %v seconds", gotSeconds, tt.wantSeconds)
			}
		})
	}
}

func TestRuntime(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name     string
		check    ghclient.CheckRunInfo
		wantZero bool
	}{
		{
			name: "non in_progress status returns zero",
			check: ghclient.CheckRunInfo{
				Status:    "completed",
				StartedAt: new(now.Add(-1 * time.Minute)),
			},
			wantZero: true,
		},
		{
			name: "nil StartedAt returns zero",
			check: ghclient.CheckRunInfo{
				Status:    "in_progress",
				StartedAt: nil,
			},
			wantZero: true,
		},
		{
			name: "queued status returns zero",
			check: ghclient.CheckRunInfo{
				Status:    "queued",
				StartedAt: new(now),
			},
			wantZero: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Runtime(tt.check)
			if tt.wantZero {
				if got != 0 {
					t.Errorf("Runtime() = %v, want 0", got)
				}
				return
			}
		})
	}
}

func TestFinalDuration(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name        string
		check       ghclient.CheckRunInfo
		wantSeconds int
		wantZero    bool
	}{
		{
			name: "nil StartedAt returns zero",
			check: ghclient.CheckRunInfo{
				StartedAt:   nil,
				CompletedAt: new(now),
			},
			wantZero: true,
		},
		{
			name: "nil CompletedAt returns zero",
			check: ghclient.CheckRunInfo{
				StartedAt:   new(now),
				CompletedAt: nil,
			},
			wantZero: true,
		},
		{
			name: "both nil returns zero",
			check: ghclient.CheckRunInfo{
				StartedAt:   nil,
				CompletedAt: nil,
			},
			wantZero: true,
		},
		{
			name: "normal duration calculation",
			check: ghclient.CheckRunInfo{
				StartedAt:   new(now),
				CompletedAt: new(now.Add(2 * time.Minute)),
			},
			wantSeconds: 120,
		},
		{
			name: "short duration",
			check: ghclient.CheckRunInfo{
				StartedAt:   new(now),
				CompletedAt: new(now.Add(5 * time.Second)),
			},
			wantSeconds: 5,
		},
		{
			name: "long duration over an hour",
			check: ghclient.CheckRunInfo{
				StartedAt:   new(now),
				CompletedAt: new(now.Add(90 * time.Minute)),
			},
			wantSeconds: 5400,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FinalDuration(tt.check)
			if tt.wantZero {
				if got != 0 {
					t.Errorf("FinalDuration() = %v, want 0", got)
				}
				return
			}
			gotSeconds := int(got.Seconds())
			if gotSeconds != tt.wantSeconds {
				t.Errorf("FinalDuration() = %v seconds, want %v seconds", gotSeconds, tt.wantSeconds)
			}
		})
	}
}

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		name     string
		duration time.Duration
		want     string
	}{
		{
			name:     "zero duration",
			duration: 0,
			want:     "0s",
		},
		{
			name:     "negative duration",
			duration: -5 * time.Second,
			want:     "0s",
		},
		{
			name:     "seconds only",
			duration: 5 * time.Second,
			want:     "5s",
		},
		{
			name:     "seconds rounded down",
			duration: 5*time.Second + 400*time.Millisecond,
			want:     "5s",
		},
		{
			name:     "seconds rounded up",
			duration: 5*time.Second + 600*time.Millisecond,
			want:     "6s",
		},
		{
			name:     "minutes and seconds",
			duration: 2*time.Minute + 30*time.Second,
			want:     "2m 30s",
		},
		{
			name:     "minutes only (no seconds)",
			duration: 5 * time.Minute,
			want:     "5m 0s",
		},
		{
			name:     "hours minutes and seconds",
			duration: 1*time.Hour + 30*time.Minute + 45*time.Second,
			want:     "1h 30m 45s",
		},
		{
			name:     "hours only",
			duration: 2 * time.Hour,
			want:     "2h 0m 0s",
		},
		{
			name:     "large duration",
			duration: 3*time.Hour + 45*time.Minute + 15*time.Second,
			want:     "3h 45m 15s",
		},
		{
			name:     "exactly one minute",
			duration: 1 * time.Minute,
			want:     "1m 0s",
		},
		{
			name:     "exactly one hour",
			duration: 1 * time.Hour,
			want:     "1h 0m 0s",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatDuration(tt.duration)
			if got != tt.want {
				t.Errorf("FormatDuration(%v) = %q, want %q", tt.duration, got, tt.want)
			}
		})
	}
}

//nolint:unused // test helper for pointer time values
//go:fix inline
func ptrTime(t time.Time) *time.Time {
	return new(t)
}

func TestRunJobRuntime(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name     string
		startedAt *time.Time
		wantZero bool
	}{
		{
			name:     "nil StartedAt returns zero",
			startedAt: nil,
			wantZero:  true,
		},
		{
			name:     "valid StartedAt returns positive duration",
			startedAt: &now,
			wantZero:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RunJobRuntime(tt.startedAt)
			if tt.wantZero && got != 0 {
				t.Errorf("RunJobRuntime() = %v, want 0", got)
			}
			if !tt.wantZero && got <= 0 {
				t.Errorf("RunJobRuntime() = %v, want positive", got)
			}
		})
	}
}

func TestRunJobDuration(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name        string
		startedAt   *time.Time
		completedAt *time.Time
		wantSeconds int
		wantZero    bool
	}{
		{
			name:        "nil StartedAt returns zero",
			startedAt:   nil,
			completedAt: &now,
			wantZero:    true,
		},
		{
			name:        "nil CompletedAt returns zero",
			startedAt:   &now,
			completedAt: nil,
			wantZero:    true,
		},
		{
			name:        "both nil returns zero",
			startedAt:   nil,
			completedAt: nil,
			wantZero:    true,
		},
		{
			name:        "normal duration",
			startedAt:   &now,
			completedAt: ptrTime(now.Add(2 * time.Minute)),
			wantSeconds: 120,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := RunJobDuration(tt.startedAt, tt.completedAt)
			if tt.wantZero {
				if got != 0 {
					t.Errorf("RunJobDuration() = %v, want 0", got)
				}
				return
			}
			gotSeconds := int(got.Seconds())
			if gotSeconds != tt.wantSeconds {
				t.Errorf("RunJobDuration() = %v seconds, want %v seconds", gotSeconds, tt.wantSeconds)
			}
		})
	}
}
