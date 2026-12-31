// Package asks shows what waits for the person at the live edge of the conversation, and what helps after a failure.
//
// Three rules keep an answer from being given by accident. Nothing here takes the focus or a letter: the front request is answered with
// Alt and a number, in the order of what it offers, and Alt+0 always says no. The front request is held by its key, so what the person
// looks at never changes under them, and for a moment after it did change no answer counts. What allows something waits until all of
// what it allows was on screen.
//
// A request of this conversation, or of none, stands open above the message field. One of another conversation is a line that opens over
// the page. The kinds are drawn in files of their own, and [frame] draws what they share.
package asks

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// pause is how long answers count for nothing after what they mean changed.
const pause = 400 * time.Millisecond

// item is a request as the conversation shows it.
type item struct {
	link.Request
	id    string // Names the request. It stays the same while the session goes on under another ID.
	part  string // The question of a batch that is asked now.
	stage string // How far the request is, which changes what its numbers mean.
	here  bool   // It belongs to this conversation or to none, so it stands open.
	where string // Whose it is when it is not this conversation's.
	held  bool   // Another window holds the session, so the server takes no answer from this one.
}

// meaning names what the numbers of an item do. Answers wait for a moment after it changes.
func (i item) meaning() string {
	if i.id == "" {
		return ""
	}
	return i.id + "\n" + i.part + "\n" + i.stage
}

// gather returns what waits, that of this conversation first. The account that ran out in this conversation is left to [Trouble].
func gather(waiting []link.Request, live []*agentv1.LiveSession, chat thread.Chat) []item {
	known := map[string]bool{} // What the followed session says waits in it, whichever ID the request came with.
	if now, has := chat.Now(); has {
		for _, a := range now.Approvals() {
			known["approval:"+a.GetId()] = true
		}
		if q := now.Questions(); q.GetId() != "" {
			known["questions:"+q.GetId()] = true
		}
	}
	var own, loose, others []item
	seen := map[string]bool{}
	for _, r := range waiting {
		i := item{Request: r, id: r.Key}
		switch {
		case r.Approval != nil:
			i.id = "approval:" + r.Approval.GetId()
		case r.Questions != nil:
			i.id = "questions:" + r.Questions.GetId()
			i.part = asked(r.Questions).GetId()
		case r.Connection != nil:
			i.stage = stage(r.Connection)
		case r.Sudo != nil:
			i.stage = r.Sudo.GetCommand()
		}
		mine := chat.ID != "" && r.Session == chat.ID || known[i.id]
		if seen[i.id] || mine && r.Account != nil {
			continue
		}
		seen[i.id] = true
		at := slices.IndexFunc(live, func(s *agentv1.LiveSession) bool { return s.GetSessionId() == r.Session })
		fenced := r.Approval != nil || r.Questions != nil || r.Account != nil
		switch {
		case mine:
			i.Session, i.Profile, i.here = chat.ID, chat.Profile, true
			i.held = fenced && !chat.Mine()
			own = append(own, i)
		case r.Session == "":
			i.here, i.where = true, "outside any conversation"
			loose = append(loose, i)
		default:
			i.where = "another conversation"
			if at >= 0 {
				i.where = cmp.Or(live[at].GetTitle(), i.where)
				i.held = fenced && !live[at].GetMine() && !live[at].GetShared()
			}
			others = append(others, i)
		}
	}
	return slices.Concat(own, loose, others)
}

// useWaiting is a hook that returns what waits.
func useWaiting(c *state.Ctx) []item {
	l := state.Use(c, link.Current)
	return gather(state.Use(c, l.Waiting()), state.Use(c, l.Ongoing()), state.Use(c, thread.Current))
}

// useStill is a hook that reports whether answers count: what they mean has not changed for a moment.
func useStill(c *state.Ctx, meaning string) bool {
	came, come := state.UseState(c, false)
	state.UseLayoutEffect(c, func() state.Cleanup { come(true); return nil }, state.OnMount)
	if !came {
		meaning = ""
	}
	return state.UseDebounce(c, meaning, pause) == meaning && came
}

// Asks shows the requests that wait, each answered with a key while the person types.
func Asks() element.Node { return asksView() }

var asksView = component.View(func(c *state.Ctx) element.Node {
	chat, all := state.Use(c, thread.Current), useWaiting(c)
	picked, pick := state.UseState(c, "") // The request that stands open.
	opened, open := state.UseState(c, "") // The request of another conversation that is open over the page.
	inside, enter := state.UseState(c, "")
	fell := state.UseRef(c, false) // The focus went back to the message field because what had it was settled.

	// The server puts a connection prompt in front of the person only for a session a window follows the prompts of. What the stream says
	// reaches the queue of the link, which follows every session.
	prompts := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(string), opts icebath.FollowOptions) error {
		if chat.ID == "" {
			return nil
		}
		return w.FollowConnections(ctx, &mcpv1.WatchRequest{Session: chat.ID, Profile: chat.Profile}, func(op *mcpv1.Operation, _ bool) { emit(op.GetId()) }, opts).Wait()
	}, chat.ID, chat.Profile)

	find := func(id string) int { return slices.IndexFunc(all, func(i item) bool { return i.id == id }) }
	var front, over item
	if at := find(picked); at >= 0 && all[at].here {
		front = all[at]
	} else if len(all) > 0 && all[0].here {
		front = all[0]
	}
	if at := find(opened); at >= 0 {
		over = all[at]
	}
	state.UseLayoutEffect(c, func() state.Cleanup {
		pick(front.id)
		if over.id == "" {
			open("")
		}
		return nil
	}, state.On(front.id, over.id))

	still, stillOver := useStill(c, front.meaning()), useStill(c, over.meaning())
	state.UseEffect(c, func() state.Cleanup {
		if still {
			fell.Current = false
		}
		return nil
	}, state.On(still))
	// An Enter meant for what was just settled must not send the draft.
	app.UseEvents(c, event.Listeners{Capture: event.Handlers{OnKeyDown: func(ev *event.KeyEvent) {
		if fell.Current && !still && ev.Key == event.KeyEnter {
			ev.PreventDefault()
			ev.StopPropagation()
		}
	}}})

	first := ui.Can("Answer what waits in another conversation", "alt+g", func() { open(all[0].id) })
	first.Global, first.Disabled = true, front.id != "" || over.id != "" || len(all) == 0
	ui.UseCommands(c, first)

	var deaf element.Node
	if prompts.Phase() == link.Ended && prompts.Err() != nil {
		deaf = ui.Status(ui.Failed, "This window cannot ask you about servers the agent wants to connect. "+link.Sentence(prompts.Err()))
	}
	if len(all) == 0 {
		return deaf
	}
	var slip, sheet element.Node
	rest := all
	if front.id != "" {
		slip = request(asking{item: front, still: still, count: len(all), inside: inside == front.id, fell: fell, enter: func(in bool) {
			if in {
				enter(front.id)
				return
			}
			enter("")
			chat.Field.Current.Focus()
		}}).Key(front.id + front.part)
		rest = slices.DeleteFunc(slices.Clone(all), func(i item) bool { return i.id == front.id })
	}
	if over.id != "" {
		sheet = request(asking{item: over, still: stillOver, count: 1, inside: true, over: true, fell: fell, enter: func(bool) { open("") }}).Key("over " + over.id + over.part)
	}
	top := style.Cells(1)
	if chat.Low {
		top = style.Zero
	}
	return component.Col(component.Props{Role: "region", Label: "Waiting for you", FlexShrink: style.Off, Padding: style.Edges{Top: top}},
		deaf, slip, others(othersProps{all: rest, under: front.id != "", open: func(i item) {
			if i.here {
				pick(i.id)
				chat.Field.Current.Focus()
				return
			}
			open(i.id)
		}}), sheet)
})

type othersProps struct {
	all   []item
	under bool // They stand under an open request.
	open  func(item)
}

// others lists the requests that are not open, one line each.
var others = component.New(func(c *state.Ctx, p othersProps) element.Node {
	if len(p.all) == 0 {
		return nil
	}
	low, words := state.Use(c, thread.Current).Low, link.Words(c)
	about, most := "%s waiting for you", 5
	if p.under {
		about = "%s more waiting"
	}
	if low {
		most = 2
	}
	var head element.Node
	if low && p.under { // The first line of the open request counts them.
		most = 1
	} else {
		head = component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Mark(ui.Attention), ui.Quiet(words.N(len(p.all), about, about, words.Number(len(p.all))), ui.Line))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, head,
		component.List(component.ListProps[item]{Label: "Other requests", Items: p.all, ItemKey: func(i item) string { return i.id }, ItemText: brief,
			OnActivate: func(e component.Entry[item]) { p.open(e.Item) },
			MaxHeight:  style.Cells(most), FlexShrink: style.Off,
			Render: func(e component.Entry[item]) element.Node {
				var where element.Node
				if e.Item.where != "" {
					where = component.Text(reveal(e.Item.where), ui.Line, style.Style{MaxWidth: style.Full / 3, FlexShrink: style.Off})
				}
				return component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero}, where,
					ui.Quiet(brief(e.Item), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}), left(e.Item.Request), ui.Quiet("Open", ui.Line, style.Style{FlexShrink: style.Off}))
			}}))
})

// brief says what a request is about on one line.
func brief(i item) string {
	text := ""
	switch {
	case i.Approval != nil:
		text = cmp.Or(i.Approval.GetTitle(), "Allow "+cmp.Or(i.Approval.GetCommand(), i.Approval.GetReason()))
		if len(i.Approval.GetEdits()) > 0 {
			text = "Allow changes. " + i.Approval.GetReason()
		}
	case i.Questions != nil:
		text = heading(i.Questions) + ": " + asked(i.Questions).GetText()
	case i.Account != nil:
		text = i.Account.GetWords()
	case i.Sudo != nil:
		text = "Password for sudo: " + i.Sudo.GetCommand()
	case i.Secret != nil:
		text = i.Secret.GetSkill() + " needs " + i.Secret.GetVariable()
	case i.Code != nil:
		text = "One-time code from " + i.Code.GetSite()
	case i.Connection != nil:
		text = "Connect " + strings.Join(targets(i.Connection), ", ")
	case i.Device != nil:
		text = "Use this computer: " + i.Device.Summary
	}
	return reveal(strings.Join(strings.Fields(text), " "))
}
