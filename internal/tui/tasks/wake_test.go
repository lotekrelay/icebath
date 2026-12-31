package tasks

import (
	"testing"
	"time"

	verifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

func TestWakes(t *testing.T) {
	now := time.Date(2026, 12, 30, 16, 0, 0, 0, time.Local)
	for text, want := range map[string]time.Time{
		"":                    {},
		"90m":                 now.Add(90 * time.Minute),
		"in 2h":               now.Add(2 * time.Hour),
		"3d":                  now.AddDate(0, 0, 3),
		"1w":                  now.AddDate(0, 0, 7),
		"17:30":               time.Date(2026, 12, 30, 17, 30, 0, 0, time.Local),
		"9:00":                time.Date(2026, 12, 31, 9, 0, 0, 0, time.Local), // It has passed today.
		"Tomorrow":            time.Date(2026, 12, 31, 9, 0, 0, 0, time.Local),
		"tomorrow at 14:15":   time.Date(2026, 12, 31, 14, 15, 0, 0, time.Local),
		"2027-01-15":          time.Date(2027, 1, 15, 9, 0, 0, 0, time.Local),
		"2027-01-15  14:30":   time.Date(2027, 1, 15, 14, 30, 0, 0, time.Local),
		"2027-01-15 at 14:30": time.Date(2027, 1, 15, 14, 30, 0, 0, time.Local),
	} {
		if got, err := wakes(text, now); err != nil || !got.Equal(want) {
			t.Errorf("%q is %v, %v, and not %v.", text, got, err, want)
		}
	}
	for _, text := range []string{"soon", "2020-01-01 10:00", "today 9:00", "-2h", "0d", "2027-13-40", "tomorrow 25:00", "w", "d"} {
		if got, err := wakes(text, now); err == nil {
			t.Errorf("%q was taken as %v.", text, got)
		}
	}
}

// A run that ran nothing, or whose server says it did not pass, is never told as a pass.
func TestVerdict(t *testing.T) {
	one := int32(1)
	for name, x := range map[string]struct {
		report *verifyv1.Report
		tone   link.Tone
	}{
		"passed":         {&verifyv1.Report{Ok: true, Phases: []*verifyv1.Phase{{Command: "true", Ok: true}}}, link.Good},
		"nothing ran":    {&verifyv1.Report{Ok: true}, link.Warned},
		"a command":      {&verifyv1.Report{Phases: []*verifyv1.Phase{{Command: "false", ExitCode: &one}}}, link.Broke},
		"out of time":    {&verifyv1.Report{Phases: []*verifyv1.Phase{{Command: "sleep", TimedOut: true}}}, link.Broke},
		"no answer":      {&verifyv1.Report{Readiness: &verifyv1.Readiness{Url: "http://127.0.0.1:1"}}, link.Broke},
		"not ok, no why": {&verifyv1.Report{Phases: []*verifyv1.Phase{{Command: "true", Ok: true}}}, link.Broke},
	} {
		if got := verdict(x.report); got.Tone != x.tone || got.Text() == "" {
			t.Errorf("%s is told as %v: %q", name, got.Tone, got.Text())
		}
	}
}
