// Package memory has the views for the agent's memory and files. They show its notes and memory services, the journey with its skills
// and notes over time, the file checkpoints, and the temporary files it made.
package memory

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1/memoryv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	group := kit.T("Agent")
	return []kit.View{
		{
			ID: "memory", Title: kit.T("Memory"), Group: group,
			About:    kit.T("The agent's notes and memory services"),
			Keywords: []string{"notes", "remember", "approve", "pending", "retaindb", "byterover"},
			Render:   func(arg string) element.Node { return memoryView(parseMemory(arg)) },
		},
		{
			ID: "journey", Title: kit.T("Journey"), Group: group,
			About:    kit.T("The agent's skills and notes over time"),
			Aliases:  []string{"learning", "memory-graph"},
			Keywords: []string{"skills", "notes", "timeline", "learned", "history"},
			Render:   func(arg string) element.Node { return journeyView(parseJourney(arg)) },
		},
		{
			ID: "rollback", Title: kit.T("Checkpoints"), Group: group,
			About:    kit.T("Restore files to how they were before the agent changed them"),
			Aliases:  []string{"checkpoints"},
			Keywords: []string{"restore", "undo", "diff", "snapshot", "files"},
			Render:   func(arg string) element.Node { return rollbackView(parseRollback(arg)) },
		},
		{
			ID: "disk-cleanup", Title: kit.T("Disk cleanup"), Group: group,
			About:    kit.T("The agent's temporary files and when they are deleted"),
			Keywords: []string{"temporary", "files", "space", "delete", "track"},
			Render:   func(arg string) element.Node { return diskView(parseDisk(arg)) },
		},
	}
}

// notes returns the memory client.
func notes(env *kit.Env) memoryv1connect.MemoryServiceClient {
	return memoryv1connect.NewMemoryServiceClient(env.Conn())
}

// profileOf splits an argument such as "@work status" into its profile name and the rest. The name is empty if the argument does not
// start with a profile.
func profileOf(arg string) (profile, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	profile, rest, _ = strings.Cut(arg[1:], " ")
	return profile, strings.TrimSpace(rest)
}

// verbOf returns an argument's first word in lower case, and the rest of the argument.
func verbOf(arg string) (verb, rest string) {
	verb, rest, _ = strings.Cut(strings.TrimSpace(arg), " ")
	return strings.ToLower(verb), strings.TrimSpace(rest)
}

// wordOf returns the first word of text, and the rest of the text. If text starts with a quoted phrase, the whole phrase counts as
// the first word.
func wordOf(text string) (word, rest string) {
	text = strings.TrimSpace(text)
	if text != "" && (text[0] == '"' || text[0] == '\'') {
		if end := strings.IndexByte(text[1:], text[0]); end >= 0 {
			return text[1 : end+1], strings.TrimSpace(text[end+2:])
		}
	}
	word, rest, _ = strings.Cut(text, " ")
	return word, strings.TrimSpace(rest)
}

// short returns a time in a form that fits a column, or a dash if at is nil.
func short(at *timestamppb.Timestamp) string {
	if at == nil {
		return "-"
	}
	return kit.Short(at.AsTime())
}

// when returns a time followed by its age, or an empty string if the time is not set.
func when(at *timestamppb.Timestamp) string {
	if at == nil || at.GetSeconds() <= 0 {
		return ""
	}
	return kit.T("%s, %s", kit.When(at.AsTime()), kit.Ago(at.AsTime()))
}

// badge returns the count to show on a tab, or an empty string if n is zero.
func badge(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// line returns text as a single line.
func line(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// stack shows children below each other and fills the remaining room.
func stack(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll shows children below each other, fills the remaining room, and scrolls when they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// fitting calls render and passes true if the available room is wide. A table can leave out its less important columns when the room
// is narrow.
func fitting(render func(wide bool) element.Node) element.Node {
	return component.Responsive(component.Props{Key: "fitting", Style: kit.Fill}, func(size style.Size) element.Node {
		return render(size.W >= 96)
	})
}

// columns returns a table's columns. When the table is not wide, it leaves out the columns with a title in extra.
func columns[R any](wide bool, all []kit.Column[R], extra ...string) []kit.Column[R] {
	if wide {
		return all
	}
	return slices.DeleteFunc(all, func(col kit.Column[R]) bool { return slices.Contains(extra, col.Title) })
}

// told shows the server's message about a successful change in a toast.
func told(env *kit.Env, title, said string) {
	env.Notify(style.Success, title, said)
}

// sending is the state of a dialog's background work. It records whether the work is running and why it failed.
type sending struct {
	busy   bool
	failed string
	run    func(work func(ctx context.Context) error) // Starts work in the background, unless other work is still running
}

// useSending returns the background work state for a dialog that stays open when its work fails.
func useSending(c *state.Ctx) sending {
	env := kit.Use(c)
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	return sending{busy: busy, failed: failed, run: func(work func(ctx context.Context) error) {
		if busy {
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			err := work(env.Life())
			setBusy(false)
			setFailed(kit.Said(err))
		}()
	}}
}

// status shows a spinner while the work is running, or the error if it failed.
func (s sending) status() element.Node {
	switch {
	case s.busy:
		return component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Working")}})
	case s.failed != "":
		return kit.Banner(style.Danger, s.failed)
	}
	return nil
}

// footer shows the work's status and the dialog's buttons.
func (s sending) footer(actions ...kit.Action) element.Node {
	for i := range actions {
		actions[i].Disabled = actions[i].Disabled || s.busy
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, s.status(),
		component.Row(component.Props{JustifyContent: style.End}, kit.Buttons(actions...)))
}

// useShows reports whether the component is still mounted. Background work checks it before it moves the user to another page.
func useShows(c *state.Ctx) *atomic.Bool {
	shows := state.UseMemo(c, func() *atomic.Bool { return new(atomic.Bool) }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		shows.Store(true)
		return func() { shows.Store(false) }
	}, state.OnMount)
	return shows
}

// useReload calls reload whenever one of values changes after the component mounts. A query that depended on the values directly would
// drop its answer and start over, and the content on the screen would lose its scroll position and selection.
func useReload(c *state.Ctx, reload func(), values ...any) {
	first := state.UseRef(c, true)
	state.UseEffect(c, func() state.Cleanup {
		if first.Current {
			first.Current = false
			return nil
		}
		reload()
		return nil
	}, state.On(values...))
}
