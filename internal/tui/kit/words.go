package kit

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/rpcerr"
)

// spoken is the window's language, or nil for English.
var spoken atomic.Pointer[lang.Language]

// texts contains the English key for every text the client has used so far. The client sends them to the server for translators.
var texts sync.Map

// Speak sets the language for the client's own text. Nil means English.
func Speak(l *lang.Language) {
	spoken.Store(l)
}

// Language returns the language for the client's own text.
func Language() *lang.Language {
	if l := spoken.Load(); l != nil {
		return l
	}
	return lang.English()
}

// T returns english in the window's language, with args formatted into its verbs like in fmt. All text that the client shows goes
// through T or N.
func T(english string, args ...any) string {
	texts.LoadOrStore(english, struct{}{})
	return Language().T(english, args...)
}

// N returns one or other in the window's language, depending on count, as in N(n, "%d job", "%d jobs", n).
func N(count any, one, other string, args ...any) string {
	texts.LoadOrStore(lang.Key(other, one, "", true, false), struct{}{})
	return Language().N(count, one, other, args...)
}

// Texts returns the keys for all text used so far, sorted.
func Texts() []string {
	var all []string
	texts.Range(func(key, _ any) bool {
		all = append(all, key.(string))
		return true
	})
	slices.Sort(all)
	return all
}

// Said returns the text to show for err: the server's own sentence if it refused a call, or the error in the window's language.
func Said(err error) string {
	if err == nil {
		return ""
	}
	return rpcerr.In(Language(), err)
}

// When returns a time with its date in the window's language, or a dash if t is not set.
func When(t time.Time) string {
	if t.IsZero() || t.Unix() <= 0 {
		return "-"
	}
	return Language().When(here(t))
}

// here converts a time that a server sent without a time zone, which Go reads as UTC, to this computer's time zone. A time that was
// deliberately put into another zone stays in that zone.
func here(t time.Time) time.Time {
	if t.Location() == time.UTC {
		return t.Local()
	}
	return t
}

// Short returns a time in as few words as possible: only the time of day for today, the day and the time for this year, and the
// date for any other year. It fits into a table column. It returns a dash if t is not set.
func Short(t time.Time) string {
	if t.IsZero() || t.Unix() <= 0 {
		return "-"
	}
	t = here(t)
	now := time.Now().In(t.Location())
	switch {
	case t.Year() == now.Year() && t.YearDay() == now.YearDay():
		return Language().Clock(t)
	case t.Year() == now.Year():
		return Language().DayMonth(t) + ", " + Language().Clock(t)
	}
	return Language().Date(t)
}

// Ago returns how long ago t was, such as "3 minutes ago", or a dash if t is not set.
func Ago(t time.Time) string {
	if t.IsZero() || t.Unix() <= 0 {
		return "-"
	}
	d := time.Since(t)
	if d < 0 {
		return Language().When(t)
	}
	if d < time.Second {
		return T("just now")
	}
	return Language().Ago(d)
}

// Span returns a duration in words.
func Span(d time.Duration) string {
	return Language().Span(d)
}

// Size returns a number of bytes as a readable size.
func Size(bytes float64) string {
	return Language().Size(bytes)
}

// Number returns a number with the digit grouping for the window's language.
func Number(x any) string {
	return Language().Number(x)
}

// Epoch converts a time that a server sent as a number. The number's size shows whether it counts seconds, milliseconds,
// microseconds or nanoseconds since 1970. Zero means no time.
func Epoch(n int64) time.Time {
	switch {
	case n <= 0:
		return time.Time{}
	case n < 1e11:
		return time.Unix(n, 0)
	case n < 1e14:
		return time.UnixMilli(n)
	case n < 1e17:
		return time.UnixMicro(n)
	}
	return time.Unix(0, n)
}
