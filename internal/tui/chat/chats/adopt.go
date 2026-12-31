package chats

import (
	"context"
	"slices"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/log"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

const (
	foreignPage = 50 // How many conversations of another program the list reads at a time.
	previewPage = 40 // How many messages of one show at a time.
)

type adoptProps struct{ leave func() }

// adopt takes over a conversation another program on the server's computer keeps: which program, which conversation, and what is in it.
var adopt = component.New(func(c *state.Ctx, p adoptProps) element.Node {
	from, choose := state.UseState(c, "")
	programs := link.Load(c, func(ctx context.Context, conn link.Conn) ([]program, error) {
		sessions := sessionsv1connect.NewSessionServiceClient(conn)
		known, err := sessions.Importers(ctx, &sessionsv1.ImportersRequest{})
		all := make([]program, len(known.GetImporters()))
		for i, one := range known.GetImporters() {
			// A folder that cannot be read says why in its own tab.
			first, failed := sessions.Importable(ctx, &sessionsv1.ImportableRequest{Importer: one.GetName(), Limit: 1})
			all[i] = program{one, failed == nil && len(first.GetSessions()) == 0 && first.GetNextOffset() == 0}
		}
		return all, err
	})
	return ui.Show(programs, func(all []program) element.Node {
		if len(all) == 0 {
			return component.Col(component.Props{Gap: 1, AlignItems: style.Start}, ui.Quiet("The server knows no other program whose conversations it can read.", ui.Prose), ui.Button(ui.Can("Close", "", p.leave), false))
		}
		panels := make([]component.Panel, len(all))
		at := from
		if at == "" { // The first program that keeps any is the one the person most likely comes for.
			at = all[max(0, slices.IndexFunc(all, func(one program) bool { return !one.none }))].GetName()
		}
		for i, one := range all {
			badge := ""
			if one.none {
				badge = "none"
			}
			panels[i] = component.Panel{Item: component.Item{ID: one.GetName(), Label: one.GetTitle(), Badge: badge}, Content: foreign(foreignProps{one.Importer, from == "", p.leave})}
		}
		return component.Tabs(component.TabsProps{Label: "Programs", Panels: panels, Selected: state.Bind(at, choose), Style: style.Style{Gap: 1, MinHeight: style.Zero}})
	})
})

// program is another program whose conversations the server can read.
type program struct {
	*sessionsv1.Importer
	none bool // It keeps no conversation.
}

type foreignProps struct {
	from  *sessionsv1.Importer
	first bool // It shows because the dialog opened, so its list takes the focus. A person who goes through the tabs keeps it there.
	leave func()
}

// found is what an importer lists.
type found struct {
	sessions   []*sessionsv1.Importable
	next       int32
	unreadable int32
	folder     string
	host       string
}

// foreign lists the conversations of one program, the newest first, and shows the one the person chose before it is taken over.
var foreign = component.New(func(c *state.Ctx, p foreignProps) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	view := state.UseRef(c, component.ListHandle{})
	want := state.UseMemo(c, func() *state.Store[int] { return state.NewStore(foreignPage) }, state.OnMount)
	reading, read := state.UseState[*sessionsv1.Importable](c, nil)
	chosen, choose := state.UseState(c, "")
	back := state.UseRef(c, false) // The person comes back from a conversation, to the list.
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (found, error) {
		var all found
		for {
			got, err := sessionsv1connect.NewSessionServiceClient(conn).Importable(ctx, &sessionsv1.ImportableRequest{Importer: p.from.GetName(), Limit: foreignPage, Offset: all.next})
			if err != nil {
				return found{}, err
			}
			all.sessions, all.unreadable = append(all.sessions, got.GetSessions()...), all.unreadable+got.GetUnreadable()
			all.next, all.folder, all.host = got.GetNextOffset(), got.GetFolder(), got.GetHost()
			if all.next == 0 || len(all.sessions) >= want.Get() {
				return all, nil
			}
		}
	}, p.from.GetName())
	take := link.Do(c, link.Act[string]{Name: "Take over the conversation", Inline: true, Call: func(ctx context.Context, conn link.Conn, handle string) (link.Outcome, error) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Adopt(ctx, &sessionsv1.AdoptRequest{Handle: handle, Importer: p.from.GetName()})
		if err != nil {
			return link.Outcome{}, err
		}
		if got.GetSessionId() == "" {
			return link.Judge(false, "More than one program could have written this conversation, so it was not taken over.", ""), nil
		}
		p.leave()
		chat.Open(got.GetProfile(), got.GetSessionId())
		return link.Outcome{}, nil
	}})
	if reading != nil {
		return preview(previewProps{p.from, reading, take, func() { take.Clear(); back.Current = true; read(nil) }})
	}
	return ui.Show(listed, func(all found) element.Node {
		if len(all.sessions) == 0 {
			return component.Col(component.Props{Gap: 1, AlignItems: style.Start}, ui.Quiet(p.from.GetTitle()+" keeps no conversation in "+tilde(all.folder)+" on "+all.host+".", ui.Prose), unreadable(all),
				ui.Button(ui.Can("Look again", "", listed.Reload), false))
		}
		now, chosen := time.Now(), chosen
		if chosen == "" {
			chosen = all.sessions[0].GetHandle()
		}
		props := component.ListProps[*sessionsv1.Importable]{Ref: view, Label: "Conversations of " + p.from.GetTitle(), AutoFocus: p.first || back.Current, Items: all.sessions, MaxHeight: 20, MinHeight: 4, ScrollMargin: 1,
			ItemKey: (*sessionsv1.Importable).GetHandle, ItemText: (*sessionsv1.Importable).GetTitle,
			Filter:     component.Filter{Show: true, Placeholder: "Filter by name"},
			Selected:   state.Bind(chosen, choose),
			OnActivate: func(e component.Entry[*sessionsv1.Importable]) { read(e.Item) },
			OnRange: func(_, end int) {
				if all.next != 0 && end >= len(all.sessions)-5 && !listed.Refreshing() {
					want.Update(func(n int) int { return max(n, len(all.sessions)+foreignPage) })
					listed.Reload()
				}
			},
			RowHeight: func(*sessionsv1.Importable, int) int { return 2 },
			Render: func(e component.Entry[*sessionsv1.Importable]) element.Node {
				s := e.Item
				return component.Col(component.Props{FlexGrow: 1, MinWidth: style.Zero},
					component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, component.Text(oneLine(s.GetTitle()), ui.Line, ui.Fill), ui.Quiet(moment(words, s.GetModified(), now, false), style.Style{FlexShrink: style.Off})),
					ui.Quiet(count(words, int(s.GetMessages()), "message", "messages")+" · "+tilde(s.GetDirectory()), ui.Line))
			}}
		return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, component.List(props), unreadable(all),
			ui.Quiet("From "+tilde(all.folder)+" on "+all.host+". Enter shows a conversation before you take it over.", ui.Prose))
	})
})

func unreadable(all found) element.Node {
	if all.unreadable == 0 {
		return nil
	}
	files := "Some files there hold no messages or cannot be read."
	if all.unreadable == 1 {
		files = "One file there holds no messages or cannot be read."
	}
	return ui.Status(ui.Attention, files)
}

type previewProps struct {
	from *sessionsv1.Importer
	of   *sessionsv1.Importable
	take link.Doing[string, struct{}]
	back func()
}

// preview shows what is in a conversation of another program, the newest part first, before it is taken over.
var preview = component.New(func(c *state.Ctx, p previewProps) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	offset, turn := state.UseState(c, int32(-previewPage))
	button := state.UseRef(c, element.FragmentHandle{})
	got := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.PreviewResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Preview(ctx, &sessionsv1.PreviewRequest{Handle: p.of.GetHandle(), Importer: p.from.GetName(), Offset: offset, Limit: previewPage})
	}, p.of.GetHandle(), p.from.GetName(), offset)
	state.UseLayoutEffect(c, func() state.Cleanup { button.Current.Focus(); return nil }, state.OnMount)
	seen, _ := got.Value()
	act := ui.Do("Take it over", "", p.take, p.of.GetHandle())
	if seen.GetImported() != "" {
		act = ui.Can("Open it", "", func() { p.back(); chat.Hide(); chat.Open("", seen.GetImported()) })
	}
	first, last := int(seen.GetOffset())+1, int(seen.GetOffset())+len(seen.GetMessages())
	commands := []ui.Command{act}
	if first > 1 {
		commands = append(commands, ui.Can("Earlier", "", func() { turn(max(0, seen.GetOffset()-previewPage)) }))
	}
	if last < int(seen.GetTotal()) && last > 0 {
		commands = append(commands, ui.Can("Later", "", func() { turn(int32(last)) }))
	}
	commands = append(commands, ui.Can("Back to the list", "", p.back))
	status := count(words, int(p.of.GetMessages()), "message", "messages")
	if last > 0 {
		status = "Messages " + words.Number(first) + " to " + words.Number(last) + " of " + words.Number(int(seen.GetTotal()))
	}
	if seen.GetImported() != "" {
		status += ". It is in icebath already."
	}
	keys := component.Props{Gap: 1, MinHeight: style.Zero, OnKeyDown: func(ev *event.KeyEvent) {
		if ev.Key == event.KeyEscape || ev.Key == event.KeyBackspace {
			ev.PreventDefault()
			ev.StopPropagation()
			p.back()
		}
	}}
	return component.Col(keys,
		component.Col(component.Props{FlexShrink: style.Off}, ui.Title(oneLine(p.of.GetTitle()), ui.Line), ui.Quiet(strings.Join(slices.DeleteFunc([]string{tilde(p.of.GetDirectory()), status}, func(s string) bool { return s == "" }), " · "), ui.Prose)),
		ui.Show(got, func(r *sessionsv1.PreviewResponse) element.Node {
			return component.ScrollView(component.ScrollViewProps{Label: "Messages", FollowEnd: offset < 0, MaxHeight: 20, MinHeight: 4}, log.Messages(r.GetMessages()))
		}),
		element.FragmentWithRef(button, ui.Buttons(true, commands...)), ui.Outcome(p.take))
})
