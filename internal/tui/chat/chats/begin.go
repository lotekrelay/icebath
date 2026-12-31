package chats

import (
	"context"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

const (
	recentMost = 6  // How many conversations of the folder, and of the profile, an empty one offers.
	markFrom   = 24 // The height from which the wordmark shows.
)

var begin = component.View(func(c *state.Ctx) element.Node {
	return component.Responsive(component.Props{Style: ui.Fill}, func(size style.Size) element.Node {
		return start(startProps{wide: size.W >= oneFrom, tall: size.H >= markFrom})
	})
})

type startProps struct{ wide, tall bool }

// start offers what a person most likely comes for: what needs them, the conversation they left, and the recent ones. It never takes
// the keyboard from the message field. Up in the empty field leads into it, and a letter typed in it goes to the field.
var start = component.New(func(c *state.Ctx, p startProps) element.Node {
	chat, l, words := state.Use(c, thread.Current), state.Use(c, link.Current), link.Words(c)
	view := state.UseRef(c, component.ListHandle{})
	selected, choose := state.UseState(c, "")
	folder, last := chat.Start.Get().Directory, useLast(c).Get()

	carry := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.ContinueResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Continue(ctx, &sessionsv1.ContinueRequest{Folder: folder, Last: last.ID})
	}, folder, last.ID).On(c, link.TopicSessions)
	near := link.Load(c, func(ctx context.Context, conn link.Conn) (listing, error) {
		if folder == "" {
			return listing{}, nil
		}
		return list(ctx, conn, &sessionsv1.Filter{Folder: folder, Limit: recentMost + 1})
	}, folder).On(c, link.TopicSessions)
	far := link.Load(c, func(ctx context.Context, conn link.Conn) (listing, error) {
		return list(ctx, conn, &sessionsv1.Filter{Limit: 2*recentMost + 1})
	}).On(c, link.TopicSessions)

	// The window has a sheet that leads to a model that answers. It runs this again once the person is through, and then there is one.
	connects := link.Do(c, link.Act[string]{Name: "Connect a model", Done: func(string, link.Outcome) { chat.Knobs.Reload() },
		Call: func(ctx context.Context, conn link.Conn, profile string) (link.Outcome, error) {
			knobs, err := agentv1connect.NewAgentServiceClient(conn).Chat(ctx, &agentv1.ChatRequest{Profile: profile})
			if err != nil || knobs.GetReady() {
				return link.Outcome{}, err
			}
			return link.Outcome{Tone: link.Broke, Said: knobs.GetUnready(), Need: link.NeedModel}, nil
		}})

	next, _ := useLatest(c, carry)
	here, _ := useLatest(c, near)
	everywhere, has := useLatest(c, far)
	live, waiting := state.Use(c, l.Ongoing()), state.Use(c, l.Waiting())
	now := time.Now()
	var items []row
	add := func(group string, most int, all []row) {
		for _, r := range all {
			if most > 0 && parentOf(items, r.key) < 0 {
				r.group, r.depth, r.dated = group, 0, false
				items = append(items, r)
				most--
			}
		}
	}
	rows := func(sessions []*sessionsv1.Session) []row {
		return roll{listed: sessions, live: live, waiting: waiting}.rows(words, now)
	}
	all := rows(everywhere.sessions)
	add(needsYou, recentMost, slices.DeleteFunc(slices.Clone(all), func(r row) bool { return r.state != ui.Attention }))
	if s := next.GetSession(); s != nil {
		one := roll{live: live, waiting: waiting}.facts().judge(words, known(s, here.sessions, everywhere.sessions))
		add("Continue", 1, []row{one})
	}
	listed := func(sessions []*sessionsv1.Session) []row {
		return slices.DeleteFunc(slices.Clone(rows(sessions)), func(r row) bool {
			return !slices.ContainsFunc(sessions, func(s *sessionsv1.Session) bool { return s.GetId() == r.key })
		})
	}
	elsewhere := "Recent"
	if len(here.sessions) > 0 {
		add("Recent in this folder", recentMost, listed(here.sessions))
		elsewhere = "Recent elsewhere"
	}
	add(elsewhere, recentMost, listed(everywhere.sessions))
	// Nothing is chosen until the person comes to the list, so it does not look like it has the keyboard.
	inside := state.Use(c, element.WatchState(view)).Has(style.FocusWithin)
	if parentOf(items, selected) < 0 && len(items) > 0 {
		selected = items[0].key
	}
	marked := ""
	if inside {
		marked = selected
	}

	enter := func() { view.Current.Focus() }
	state.UseImperativeHandle(c, state.Ref[thread.Transcript](chat.Log), func() thread.Transcript {
		return thread.Transcript{Enter: enter, Scroll: func(int) { enter() }, End: func() {}}
	}, state.OnCommit)

	var parts []element.Node
	if p.tall {
		parts = append(parts, wordmark())
	}
	if knobs, known := chat.Knobs.Value(); known && !knobs.GetReady() {
		connect := ui.Do("Connect a model", "", connects, chat.Profile)
		parts = append(parts, component.Row(component.Props{ColumnGap: 2, FlexWrap: style.On, FlexShrink: style.Off, AlignItems: style.Center}, ui.Status(ui.Attention, knobs.GetUnready()), ui.Button(connect, true)))
	}
	for what, err := range map[string]error{"The conversation to go on with could not be read.": carry.Err(), "The recent conversations could not be read.": firstOf(far.Err(), near.Err())} {
		if err != nil {
			parts = append(parts, component.Row(component.Props{Key: what, Gap: 2, FlexShrink: style.Off}, ui.Status(ui.Failed, what+" "+link.Sentence(err)),
				ui.Button(ui.Can("Try again", "", func() { carry.Reload(); near.Reload(); far.Reload() }), false)))
		}
	}
	if has && len(items) == 0 {
		parts = append(parts, component.Col(component.Props{FlexShrink: style.Off}, component.Text("Write what you want done.", ui.Prose),
			ui.Quiet("/ lists the commands, @ names a file, and ! runs a shell line. Your conversations will be listed here.", ui.Prose)))
	}
	if len(items) > 0 {
		props := component.ListProps[row]{Ref: view, Label: "Recent conversations", Items: items, Selected: state.Bind(marked, choose),
			ItemKey: func(r row) string { return r.key }, ItemText: func(r row) string { return named(r.Session) }, Group: func(r row) string { return r.group },
			OnActivate: func(e component.Entry[row]) { chat.Open(e.Item.GetProfile(), e.Item.GetId()) },
			RowHeight:  func(r row, _ int) int { return tall(r, p.wide) },
			OnKeyDown: func(ev *event.KeyEvent) {
				typed := ev.Text
				if typed == "" && ev.Key == event.KeyRune {
					typed = string(ev.Rune)
				}
				switch {
				case ev.Mod&^event.ModShift == 0 && typed != "" && ev.Key == event.KeyRune:
					chat.Insert(typed)
				case ev.Key == event.KeyEscape, ev.Key == event.KeyDown && selected == items[len(items)-1].key:
					chat.Field.Current.Focus()
				default:
					return
				}
				ev.PreventDefault()
				ev.StopPropagation()
			},
			Render: func(e component.Entry[row]) element.Node {
				return line(lineProps{row: e.Item, wide: p.wide, now: now, here: folder})
			}}
		props.Style = ui.Fill
		parts = append(parts, component.List(props))
	}
	return component.Col(ui.Filling(component.Props{Gap: 1, MaxWidth: 132}), parts...)
})

// known returns the listed form of a conversation, which says more about it, and the conversation itself when no list has it.
func known(s *sessionsv1.Session, lists ...[]*sessionsv1.Session) *sessionsv1.Session {
	for _, all := range lists {
		if i := slices.IndexFunc(all, func(o *sessionsv1.Session) bool { return o.GetId() == s.GetId() }); i >= 0 {
			return all[i]
		}
	}
	return s
}

func firstOf(all ...error) error {
	for _, err := range all {
		if err != nil {
			return err
		}
	}
	return nil
}

// letters is the wordmark, with the bar that parts it.
var letters = [3][2]string{{"╻┏━╸┏━╸", "┏┓ ┏━┓╺┳╸╻ ╻"}, {"┃┃  ┣╸ ", "┣┻┓┣━┫ ┃ ┣━┫"}, {"╹┗━╸┗━╸", "┗━┛╹ ╹ ╹ ╹ ╹"}}

// wordmark is the name of the program in three lines.
var wordmark = component.View(func(c *state.Ctx) element.Node {
	t := state.Use(c, app.Theme)
	var spans []text.Span
	for i, one := range letters {
		end := "\n"
		if i == len(letters)-1 {
			end = ""
		}
		spans = append(spans, text.Span{Text: one[0], Ink: style.Ink{FG: t.Primary}}, text.Span{Text: " ┃ ", Ink: style.Ink{FG: t.Secondary}}, text.Span{Text: strings.TrimRight(one[1], " ") + end, Ink: style.Ink{FG: t.FGHighlight}})
	}
	return component.RichText(component.Props{TextWrap: style.WrapNone, FlexShrink: style.Off, Label: "icebath"}, spans...)
})
