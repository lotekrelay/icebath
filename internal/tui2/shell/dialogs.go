package shell

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"time"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// help lists the keys that work here, those of the page first.
var help = component.New(func(c *state.Ctx, w *window) element.Node {
	open := state.Use(c, w.open).help
	page := state.Use(c, w.history).at().page.Title
	all := slices.DeleteFunc(ui.Commands(c), func(k component.Command) bool { return len(k.Keys) == 0 })
	// Help opens over what the window has open and leaves it there, so its keys can be read.
	show := func(on bool) { w.open.Update(func(o overlays) overlays { o.help = on; return o }) }
	for i := range all {
		all[i].Group = cmp.Or(all[i].Group, page)
		if run := all[i].Run; run != nil {
			all[i].Run = func() {
				state.FlushSync(func() { show(false) }) // A command that is clicked here works where the person was.
				run()
			}
		}
	}
	slices.SortStableFunc(all, func(a, b component.Command) int {
		return cmp.Compare(btoi(a.Group == everywhere), btoi(b.Group == everywhere))
	})
	all = append(all, component.Command{Label: "Close or go back", Keys: []string{"esc"}, Group: everywhere},
		component.Command{Label: "Stop, or quit", Keys: []string{"ctrl+c"}, Group: everywhere})
	return ui.Overview(component.DialogProps{Title: "Keys", Width: style.Clamp(40, style.Full-6, 84), Open: state.Bind(open, show)},
		component.HelpBar(component.HelpBarProps{Commands: all, Expanded: state.Bind(true, nil)}))
})

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// said shows the text of a command that no page takes, in a window without a conversation.
var said = component.New(func(c *state.Ctx, w *window) element.Node {
	a := state.Use(c, w.open).answer
	if a == nil {
		return nil
	}
	return ui.Dialog(component.DialogProps{Title: a.title, Width: style.Clamp(40, style.Full-6, 96), Open: state.Bind(true, func(bool) { w.open.Set(overlays{}) })},
		component.Markdown(component.MarkdownProps{Content: cmp.Or(a.text, "The command said nothing."), OnLinkClick: w.link.Follow}))
})

// question asks what an action of the person wants confirmed. A question that comes after the person went on to something else waits in
// the header until they open it.
var question = component.New(func(c *state.Ctx, w *window) element.Node {
	asked := state.Use(c, w.link.Asked())
	opened := state.Use(c, w.open).request
	at := slices.IndexFunc(asked, func(a link.Asked) bool { return !a.Late || opened == questionKey(a) })
	if at < 0 {
		return nil
	}
	q := asked[at]
	tone := style.Primary
	if q.Danger {
		tone = style.Danger
	}
	reply := func(yes bool) {
		q.Answer(yes)
		w.open.Update(func(o overlays) overlays { o.request = ""; return o })
	}
	return ui.Dialog(component.DialogProps{Key: questionKey(q), Label: q.Title, NoClose: true, Width: style.Clamp(32, style.Full-6, 72),
		Open: state.Bind(true, func(bool) { reply(false) })},
		component.Confirm(component.ConfirmProps{Title: q.Title, Yes: cmp.Or(q.Yes, "Go ahead"), No: "Cancel", Tone: tone, OnSubmit: reply},
			component.Text(q.Text, ui.Prose, style.Style{Padding: style.Edges{Bottom: 1}})))
})

func questionKey(a link.Asked) string { return "question:" + strconv.FormatUint(a.ID, 10) }

// sheet shows what an action needs of the person first. Without a sheet for it, or once the person went on to something else, it is a
// notice that leads there.
var sheet = component.New(func(c *state.Ctx, w *window) element.Node {
	wanted := state.Use(c, w.link.Wanted())
	var draw Sheet
	if wanted != nil && !wanted.Late {
		draw = w.registry.sheets[wanted.Need]
	}
	state.UseEffect(c, func() state.Cleanup {
		if wanted == nil || draw != nil {
			return nil
		}
		notice := link.Notice{ID: "wanted", Tone: link.Broke, Title: "Sign-in needed", Body: wanted.Text}
		target := "providers"
		if wanted.Need == link.NeedModel {
			notice.Title, target = "No model to use", "model"
		}
		if page, ok := w.registry.Target(target); ok {
			notice.Label, notice.Run = "Open "+page.Title, func() { Nav{w}.Open(target, "") }
		}
		w.link.Tell(notice)
		w.link.Settle()
		return nil
	}, state.On(wanted, draw == nil))
	if draw == nil {
		return nil
	}
	done := func(settled bool) {
		w.link.Settle()
		if settled && wanted.Retry != nil {
			wanted.Retry()
		}
	}
	return ui.Dialog(component.DialogProps{Label: wanted.Text, Width: style.Clamp(40, style.Full-6, 84), Open: state.Bind(true, func(bool) { done(false) })},
		draw(*wanted, done))
})

// notices hands what the client has to say to matrix, which shows and keeps it. A notice of a failure stays until it is dismissed. While a
// dialog has the keyboard none is shown: it could cover what the person is asked to confirm. What came meanwhile shows once the dialog closed.
var notices = component.New(func(c *state.Ctx, w *window) element.Node {
	waiting := state.Use(c, w.link.Notices())
	toasts, asked := state.Use(c, component.Toasts), useDialog(c)
	state.UseEffect(c, func() state.Cleanup {
		if len(waiting) == 0 || asked {
			return nil
		}
		for _, n := range w.link.TakeNotices() {
			toasts.Push(toast(toasts, n))
		}
		return nil
	}, state.On(len(waiting), asked))
	return nil
})

// useDialog is a hook that reports whether a dialog is open or still has the keyboard. One that lost the focus for a moment is open, and one
// that closed hands the keyboard back a moment later.
func useDialog(c *state.Ctx) bool {
	open, holds := ui.UseCovered(c), state.Use(c, state.Select(app.ActiveElement, ui.InDialog))
	return open || holds
}

func toast(toasts component.ToastHandle, n link.Notice) component.Toast {
	t := component.Toast{Notification: app.Notification{ID: n.ID, Title: n.Title, Body: n.Body}}
	switch n.Tone {
	case link.Good:
		t.Tone = style.Success
	case link.Warned:
		t.Tone, t.Duration = style.Warning, 12*time.Second
	case link.Broke:
		t.Tone, t.Duration = style.Danger, -1
	}
	if n.Run != nil {
		t.Duration = -1
		t.Action = ui.Button(ui.Can(n.Label, "", func() {
			if n.ID != "" {
				toasts.Dismiss(n.ID)
			}
			n.Run()
		}), false)
	}
	return t
}

// switcher says where the window works and moves it to another profile, or back to the server the profile saved.
var switcher = component.New(func(c *state.Ctx, w *window) element.Node {
	open := state.Use(c, w.open).switcher
	return ui.Dialog(component.DialogProps{Title: "Profile and server", Width: style.Clamp(40, style.Full-6, 72),
		Open: state.Bind(open, func(on bool) { w.open.Set(overlays{switcher: on}) })}, profiles(w))
})

var profiles = component.New(func(c *state.Ctx, w *window) element.Node {
	server := state.Use(c, w.link.Server())
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*profilev1.ListResponse, error) {
		return profilev1connect.NewProfileServiceClient(conn).List(ctx, &profilev1.ListRequest{})
	})
	done := func() { w.open.Set(overlays{}) }
	move := link.Do(c, link.Act[string]{Name: "Switch profile", Inline: true, Done: func(string, link.Outcome) { done() }, Call: func(ctx context.Context, _ link.Conn, name string) (link.Outcome, error) {
		return link.Outcome{}, w.link.Switch(ctx, name)
	}})
	back := link.Do(c, link.Act[struct{}]{Name: "Go back to the saved server", Inline: true, Done: func(struct{}, link.Outcome) { done() }, Call: func(ctx context.Context, _ link.Conn, _ struct{}) (link.Outcome, error) {
		return link.Outcome{}, w.link.Return(ctx)
	}})
	facts := []ui.Fact{{Label: "Server", Value: server.Name(), State: ui.Good}, {Label: "Version", Value: cmp.Or(server.Version, "Development build")}}
	if server.Remote() {
		facts[0].Value = server.Reach.Server
	}
	if !server.Connected {
		facts[0].State, facts[0].Notes = ui.Failed, []string{server.Trouble}
	}
	var home element.Node
	if server.Reach.Fell != "" {
		facts = append(facts, ui.Fact{Label: "Saved server", Value: server.Reach.Fell, State: ui.Attention, Notes: []string{server.Reach.Why}})
		again := ui.Do("Go back to the saved server", "", back, struct{}{})
		again.Disabled = !server.Reach.Answers
		home = ui.Buttons(false, again)
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, ui.Sheet(facts...), home, ui.Outcome(back), ui.Outcome(move),
		ui.Show(listed, func(all *profilev1.ListResponse) element.Node {
			return component.List(component.ListProps[*profilev1.Profile]{Label: "Profiles", AutoFocus: true, Items: all.GetProfiles(), MaxHeight: 12, MinHeight: 3,
				ItemKey: (*profilev1.Profile).GetName, ItemText: (*profilev1.Profile).GetName, Selected: state.Default(server.Profile),
				OnActivate: func(e component.Entry[*profilev1.Profile]) {
					if e.Key != server.Profile {
						move.Run(e.Key)
					} else {
						done()
					}
				},
				Render: func(e component.Entry[*profilev1.Profile]) element.Node {
					mark, about := ui.Plain, e.Item.GetDescription()
					switch on, busy := move.On(); {
					case busy && on == e.Key:
						mark = ui.Working
					case e.Key == server.Profile:
						mark, about = ui.Good, "In use here"
					case e.Item.GetUnusable() != "":
						mark, about = ui.Failed, e.Item.GetUnusable()
					}
					return component.Row(component.Props{Gap: 1, FlexGrow: 1}, ui.Mark(mark), component.Text(e.Key, style.Style{Width: 20, FlexShrink: style.Off}, ui.Line),
						ui.Quiet(about, ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}))
				}})
		}))
})
