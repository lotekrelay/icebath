package kit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/pkg/lang"
	"github.com/lotekrelay/icebath/v2/pkg/safetext"
)

var userHome = sync.OnceValue(func() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
})

// Clean returns text that is safe to show on a terminal: without escape sequences, control characters and hidden characters.
func Clean(text string) string {
	return safetext.SanitizeDisplay(text)
}

// OneLine returns text on one line: cleaned, with every run of white space turned into one space.
func OneLine(text string) string {
	return strings.Join(strings.Fields(Clean(text)), " ")
}

// Tilde returns path with the user's home folder written as "~".
func Tilde(path string) string {
	if path == "" {
		return ""
	}
	home := userHome()
	if home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
		return "~" + string(filepath.Separator) + rest
	}
	return path
}

// Short returns a compact count such as 950, 1.2k, 48k, or 3.1M.
func Short(n int64) string {
	if n < 0 {
		return "-" + shortUint(uint64(-n))
	}
	return shortUint(uint64(n))
}

func shortUint(n uint64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d", n)
	case n < 10_000:
		return trimZero(fmt.Sprintf("%.1f", float64(n)/1000)) + "k"
	case n < 1_000_000:
		return fmt.Sprintf("%dk", n/1000)
	case n < 10_000_000:
		return trimZero(fmt.Sprintf("%.1f", float64(n)/1_000_000)) + "M"
	}
	return fmt.Sprintf("%dM", n/1_000_000)
}

// trimZero drops a trailing ".0".
func trimZero(text string) string {
	return strings.TrimSuffix(text, ".0")
}

// Cost returns an amount of money in US dollars, with more digits the smaller it is, and nothing when the amount is zero or less.
func Cost(amount float64) string {
	switch {
	case amount <= 0:
		return ""
	case amount < 0.01:
		return "<$0.01"
	case amount < 10:
		return fmt.Sprintf("$%.2f", amount)
	}
	return fmt.Sprintf("$%.0f", amount)
}

// Took returns a length of time in its shortest form, such as 0.4s, 12s, 3m 05s or 2h 10m.
func Took(length time.Duration) string {
	switch {
	case length < 0:
		return ""
	case length < 10*time.Second:
		return fmt.Sprintf("%.1fs", length.Seconds())
	case length < time.Minute:
		return fmt.Sprintf("%ds", int(length.Seconds()))
	case length < time.Hour:
		return fmt.Sprintf("%dm %02ds", int(length.Minutes()), int(length.Seconds())%60)
	}
	return fmt.Sprintf("%dh %02dm", int(length.Hours()), int(length.Minutes())%60)
}

// Since returns how long ago at was in the window's language, such as "3 minutes ago", and nothing when at is the zero time.
func Since(w *lang.Language, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	gone := time.Since(at)
	if gone < time.Minute {
		return w.T("just now")
	}
	return w.Ago(gone)
}

// At returns the time of a stamp the server sent, in this computer's time zone. A nil stamp gives the zero time. The server sends
// every time in UTC, and the window's language formats a time in the zone the time has, so a time from the server goes through At
// before it is shown.
func At(stamp *timestamppb.Timestamp) time.Time {
	if stamp == nil {
		return time.Time{}
	}
	return stamp.AsTime().Local()
}

// Day returns at's day in the words a list or a fact uses: today, yesterday or tomorrow, the weekday within a week either way, and
// the date beyond that.
func Day(w *lang.Language, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	local := at.In(now.Location())
	switch {
	case !local.Before(today.AddDate(0, 0, 7)) && local.Year() == now.Year():
		return w.DayMonth(local)
	case !local.Before(today.AddDate(0, 0, 7)):
		return w.MonthYear(local)
	case !local.Before(today.AddDate(0, 0, 2)):
		return w.Day(local)
	case !local.Before(today.AddDate(0, 0, 1)):
		return w.T("Tomorrow")
	case !local.Before(today):
		return w.T("Today")
	case !local.Before(today.AddDate(0, 0, -1)):
		return w.T("Yesterday")
	case !local.Before(today.AddDate(0, 0, -6)):
		return w.Day(local)
	case local.Year() == now.Year():
		return w.DayMonth(local)
	}
	return w.MonthYear(local)
}
