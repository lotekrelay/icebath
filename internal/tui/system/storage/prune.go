package storage

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// found is what a deletion would delete, and the one thing it can delete: the conversations it lists by their IDs, as long as they
// still fit the filter they were found with.
type found struct {
	filter   *sessionsv1.Filter // Nil when the chats nobody used were looked for.
	unused   float64            // Chats nobody used in this many days.
	began    time.Time          // When the look began, which the age of the unused ones counts from.
	summary  string
	sessions []*sessionsv1.Session
	estimate *sessionsv1.PruneEstimate
	owned    int
	pinned   int
	skipped  int
}

func (f *found) ids() []string {
	all := make([]string, len(f.sessions))
	for i, s := range f.sessions {
		all[i] = s.GetId()
	}
	return all
}

// request returns the request that deletes what was found and nothing else.
func (f *found) request() *sessionsv1.PruneRequest {
	if f.filter == nil {
		// The server takes no IDs here. The age grows with the time since the look, so the moment it counts from stays the same.
		days := f.unused + time.Since(f.began).Hours()/24
		return &sessionsv1.PruneRequest{NeverActiveDays: &days}
	}
	chosen := proto.CloneOf(f.filter)
	chosen.Ids = f.ids()
	return &sessionsv1.PruneRequest{Filter: chosen}
}

// look finds what a filter would delete and measures it.
func look(ctx context.Context, conn link.Conn, f *found) (*found, error) {
	sessions := sessionsv1connect.NewSessionServiceClient(conn)
	f.began = time.Now()
	request := &sessionsv1.PruneRequest{Filter: f.filter, DryRun: true}
	if f.filter == nil {
		request.NeverActiveDays = &f.unused
	}
	got, err := sessions.Prune(ctx, request)
	if err != nil {
		return nil, err
	}
	f.sessions, f.owned, f.pinned, f.skipped = got.GetSessions(), int(got.GetOwned()), int(got.GetPinned()), len(got.GetSkipped())
	if len(f.sessions) == 0 {
		return f, nil
	}
	measure := f.request()
	measure.Estimate, measure.Whole = true, true
	measured, err := sessions.Prune(ctx, measure)
	f.estimate = measured.GetEstimate()
	return f, err
}

const lost = "What they held cannot be brought back, unless you saved them first."

// useDelete deletes what was found, once the person agreed to its count. While another process writes to the store the server refuses,
// and the same deletion runs again after that. There is no way around it: the server does not read PruneRequest.force.
func useDelete(c *state.Ctx, done func()) link.Doing[*found, struct{}] {
	words := link.Words(c)
	return link.Do(c, link.Act[*found]{Name: "Delete conversations", Inline: true, Done: func(*found, link.Outcome) { done() },
		Ask: func(f *found) *link.Question {
			count := counted(words, len(f.sessions), "one conversation", "%d conversations")
			return &link.Question{Title: "Delete " + count + "?", Text: f.measured(words) + "\n" + lost, Yes: "Delete " + count, Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, f *found) (link.Outcome, error) {
			if f.filter == nil {
				again, err := look(ctx, conn, &found{unused: f.request().GetNeverActiveDays()})
				if err != nil {
					return link.Outcome{}, err
				}
				if slices.ContainsFunc(again.ids(), func(id string) bool { return !slices.Contains(f.ids(), id) }) {
					return link.Judge(false, "Nothing was deleted, because other chats fit now than the ones that were listed.", "Look at the list again."), nil
				}
			}
			request := f.request()
			request.RequestId = rand.Text()
			got, err := sessionsv1connect.NewSessionServiceClient(conn).Prune(ctx, request)
			if err != nil {
				return link.Outcome{}, err
			}
			return told(words, f, got), nil
		}})
}

// told says what a deletion did and what it left, and why.
func told(words *lang.Language, f *found, got *sessionsv1.PruneResponse) link.Outcome {
	out := link.Outcome{Said: "Deleted " + counted(words, len(got.GetSessions()), "one conversation", "%d conversations") + "."}
	if stored := int(got.GetDeleted()); stored > len(got.GetSessions()) {
		out.Said = "Deleted " + counted(words, len(got.GetSessions()), "one conversation", "%d conversations") + ", which " + counted(words, stored, "one stored session", "%d stored sessions") + " held."
	}
	var left []string
	add := func(n int, one, many string) {
		if n > 0 {
			left = append(left, counted(words, n, one, many))
		}
	}
	if got.GetVacuumed() {
		left = append(left, "The database was compacted.")
	}
	add(int(got.GetRoutes()), "One chat app route went with them.", "%d chat app routes went with them.")
	whole := len(left)
	add(len(got.GetSkipped()), "One stayed, because it works on something now.", "%d stayed, because they work on something now.")
	add(int(got.GetPinned()), "One stayed, because it is pinned.", "%d stayed, because they are pinned.")
	add(int(got.GetOwned())-len(got.GetSkipped()), "One stayed, because another process has it open.", "%d stayed, because another process has them open.")
	if rest := len(f.sessions) - len(got.GetSessions()); rest > 0 && len(left) == whole {
		add(rest, "One no longer fit, so it stayed or was gone already.", "%d no longer fit, so they stayed or were gone already.")
	}
	if got.GetStoppedEarly() {
		left = append(left, "It stopped early, because another process kept writing to the store. Delete the rest once that is over.")
	}
	if len(left) > whole {
		out.Tone = link.Warned
	}
	if len(got.GetSessions()) == 0 {
		out.Tone, out.Said = link.Warned, "Nothing was deleted."
	}
	out.Detail = strings.Join(left, "\n")
	return out
}

// measured says how much would go.
func (f *found) measured(words *lang.Language) string {
	stored, size := int(f.estimate.GetPrunable()), words.Size(float64(f.estimate.GetPrunableBytes()))
	text := "They hold " + size + " of messages"
	if len(f.sessions) == 1 {
		text = "It holds " + size + " of messages"
	}
	if stored > len(f.sessions) {
		text += " in " + counted(words, stored, "one stored session", "%d stored sessions") + ", with their earlier parts and subagents"
	}
	return text + "."
}

// autoKey is the setting that has the server delete old conversations by itself.
const autoKey = "sessions.auto_prune"

// The things a person can look for.
const (
	fitting = "fitting"
	unused  = "unused"
)

// prunePart finds the conversations that can go, lists them, and deletes exactly those.
var prunePart = component.View(func(c *state.Ctx) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	f := useFilter(c, sessionsv1.FilterUse_FILTER_USE_DELETE)
	what, setWhat := state.UseState(c, fitting)
	days, setDays := state.UseState(c, 7.0)
	open, setOpen := state.UseState(c, false)
	age := state.UseDebounce(c, days, typingPause)
	filter, ready := f.filter()
	summary := ""
	if read, _ := f.read.Value(); read != nil {
		summary = read.GetSummary()
	}
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*found, error) {
		if what == unused {
			return look(ctx, conn, &found{unused: age})
		}
		if !ready {
			return nil, nil
		}
		return look(ctx, conn, &found{filter: filter, summary: summary})
	}, what, age, filter, ready, summary).On(c, link.TopicSessions)
	remove := useDelete(c, listed.Reload)
	byItself := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(string), opts icebath.FollowOptions) error {
		return w.FollowSettings(ctx, "", []string{autoKey}, func(changes []icebath.Change) {
			for _, change := range changes {
				if change.JSON == "true" {
					emit("Automatic cleanup is on and deletes old conversations as the server starts.")
				} else {
					emit("Old conversations stay until you delete them here, because automatic cleanup is off.")
				}
			}
		}, opts)
	})

	// What the list shows is about what the form says only once both agree.
	now, _ := listed.Value()
	current := now != nil && listed.Phase() == link.Ready && !listed.Refreshing()
	if what == unused {
		current = current && now.filter == nil && now.unused == days
	} else {
		current = current && ready && now.filter == filter
	}
	begin := ui.Can("Delete", "d", nil)
	if current && len(now.sessions) > 0 {
		begin = ui.Do("Delete "+counted(words, len(now.sessions), "one", "these %d"), "d", remove, now)
	}
	begin.Disabled = begin.Disabled || !current || len(now.sessions) == 0
	commands := []ui.Command{begin}
	if _, ok := nav.Registry().Area(autoKey); ok {
		commands = append(commands, ui.Can("Automatic cleanup", "i", func() { nav.Setting(autoKey) }))
	}

	return component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node {
		return element.New(renderPrune, pruneProps{wide: size.W >= 110, f: f, what: state.Bind(what, setWhat), days: state.Bind(days, setDays), listed: listed, current: current,
			commands: commands, remove: remove, byItself: byItself, open: open, show: setOpen})
	})
})

type pruneProps struct {
	wide     bool
	f        filtering
	what     state.Binding[string]
	days     state.Binding[float64]
	listed   link.Data[*found]
	current  bool
	commands []ui.Command
	remove   link.Doing[*found, struct{}]
	open     bool
	show     func(bool)
	byItself link.Data[string] // Whether the server deletes old conversations by itself, in a sentence.
}

func renderPrune(c *state.Ctx, p pruneProps) element.Node {
	commands := p.commands
	fits := p.what.Get() == fitting
	switch {
	case fits && p.wide:
		commands = append(slices.Clone(commands), ui.Can("Start over", "r", p.f.reset))
	case fits:
		commands = append([]ui.Command{ui.Can("Conditions", "c", func() { p.show(true) })}, commands...)
	}
	ui.UseCommands(c, commands...)
	choice := ui.Select(component.SelectProps[string]{Label: "Look for", FlexShrink: style.Off, Value: p.what, Options: []component.Choice[string]{
		{Label: "Conversations that fit conditions", Value: fitting}, {Label: "Chat app chats nobody wrote in", Value: unused}}})
	var form element.Node
	switch {
	case !fits:
		form = component.NumberInput(component.NumberInputProps{Number: component.Number{Field: component.Field[float64]{Props: component.Props{Label: "Older than, in days", Width: 24},
			Value: p.days}, Max: 3650}})
	case p.wide:
		form = conditionsForm(p.f)
	}
	var said element.Node
	if fits {
		said = p.f.words()
	} else {
		said = ui.Quiet("Chats of chat apps that were opened and never got a message.", ui.Prose)
	}
	results := component.Col(ui.Filling(component.Props{Gap: 1}), said, ui.Buttons(false, commands...), ui.Outcome(p.remove), ui.Show(p.listed, func(f *found) element.Node {
		if f == nil {
			return nil
		}
		return matches(matching{f, p.current})
	}), ui.Show(p.byItself, func(text string) element.Node { return ui.Quiet(text, ui.Prose, style.Style{FlexShrink: style.Off}) }))
	if !p.wide {
		return component.Col(ui.Filling(component.Props{Gap: 1}), component.Row(component.Props{Gap: 2, FlexShrink: style.Off, AlignItems: style.End}, choice, form), results,
			conditionsDialog(p.f, p.open && fits, func() { p.show(false) }))
	}
	return component.Row(ui.Filling(component.Props{Gap: 3, AlignItems: style.Stretch}),
		component.Col(component.Props{Gap: 1, Width: 46, FlexShrink: style.Off}, choice, form), results)
}

type matching struct {
	*found
	current bool // The form says the same as what was looked for.
}

// matches lists what would go, with what stays although it fits.
var matches = component.New(func(c *state.Ctx, p matching) element.Node {
	words, f := link.Words(c), p.found

	if !p.current {
		return component.Spinner(component.SpinnerProps{Label: "Looking"})
	}
	var stays []element.Node
	add := func(n int, one, many string) {
		if n > 0 {
			stays = append(stays, ui.Quiet(counted(words, n, one, many), ui.Prose))
		}
	}
	if !f.filter.GetIncludePinned() {
		add(f.pinned, "One more fits and stays, because it is pinned.", "%d more fit and stay, because they are pinned.")
	}
	add(f.skipped, "One more fits and stays, because it works on something now.", "%d more fit and stay, because they work on something now.")
	add(f.owned-f.skipped, "One more fits and stays, because an icebath process has it open.", "%d more fit and stay, because icebath processes have them open.")
	if len(f.sessions) == 0 {
		return component.Col(component.Props{Gap: 1, FlexGrow: 1}, component.Col(component.Props{}, ui.Title("Nothing to delete"),
			ui.Quiet("No conversation fits, so nothing would go. Change the conditions to find others.", ui.Prose)), component.Col(component.Props{}, stays...))
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		component.Col(component.Props{FlexShrink: style.Off}, append([]element.Node{component.Row(component.Props{Gap: 2, MinWidth: style.Zero},
			ui.Title(counted(words, len(f.sessions), "One conversation would go", "%d conversations would go"), ui.Line), ui.Quiet(f.measured(words), ui.Line, ui.Fill))}, stays...)...),
		goingTable(f.sessions))
})

// goingTable is the main list of the tab, which has the keyboard when the person comes. Enter opens a conversation, to look at it first.
var goingTable = component.New(func(c *state.Ctx, all []*sessionsv1.Session) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	table := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return table.Current })
	return sessionTable(words, "Conversations that would go", table, all, func(s *sessionsv1.Session) { nav.Chat(s.GetProfile(), s.GetId()) })
})

// sessionTable lists conversations on one line each. Enter opens one.
func sessionTable(words *lang.Language, label string, ref state.Ref[component.ListHandle], all []*sessionsv1.Session, open func(*sessionsv1.Session)) element.Node {
	type entry = component.Entry[*sessionsv1.Session]
	text := func(at func(*sessionsv1.Session) string, styles ...style.Style) func(entry) element.Node {
		return func(e entry) element.Node { return component.Text(at(e.Item), append(styles, ui.Line)...) }
	}
	return component.Table(component.TableProps[*sessionsv1.Session]{Label: label, Ref: ref, Items: all, Style: ui.Fill, ItemKey: (*sessionsv1.Session).GetId, ItemText: called,
		OnActivate: func(e entry) { open(e.Item) },
		Columns: []component.Column[*sessionsv1.Session]{{Title: "Conversation", Width: style.Fr(1), Cell: text(called)},
			{Title: "Last used", Width: 13, Cell: text(func(s *sessionsv1.Session) string { return words.Ago(time.Since(used(s))) })},
			{Title: "From", Width: 9, Cell: text(func(s *sessionsv1.Session) string { return archive.Clean(s.GetSource()) })},
			{Title: "Messages", Width: 8, Align: style.End, Cell: text(func(s *sessionsv1.Session) string { return words.Number(s.GetMessages()) })}}})
}

// called is the title of a conversation, or how it began.
func called(s *sessionsv1.Session) string {
	return cmp.Or(archive.Clean(s.GetTitle()), archive.Clean(s.GetPreview()), s.GetId())
}

func used(s *sessionsv1.Session) time.Time {
	if s.GetUpdated() != nil {
		return s.GetUpdated().AsTime()
	}
	return s.GetCreated().AsTime()
}
