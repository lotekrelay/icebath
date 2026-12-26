package ui

import (
	"cmp"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// measure is the widest the conversation's column of text grows, which keeps its lines short enough to read.
const measure = 104

// chatProps configure the conversation.
type chatProps struct {
	app    *core.App
	router *router
	// draft is text to put into the message field, and draftSeq changes with each one
	draft    string
	draftSeq uint64
	// add is text to put into the message field where the caret is, and addSeq changes with each one
	add    string
	addSeq uint64
	// covered says a view or a dialog lies over the conversation
	covered bool
	// details shows the session's details beside the conversation
	details bool
	// leaving says the user asked once to quit, and leave asks to quit
	leaving bool
	leave   func()
}

// browsed is what the keys act on while the user reads the transcript.
type browsed struct {
	on       bool
	kind     itemKind
	foldable bool
}

// chat draws the conversation: its heading, its transcript, the prompts that wait, the message field and the status row under it.
var chat = m.Component(func(c *m.Ctx, p chatProps) m.Node {
	app := p.app
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	shown := m.UseStore(c, app.Shown)
	link := m.UseStore(c, app.Link)
	ready := m.UseStore(c, app.Ready)
	prefs := m.UseStore(c, app.Prefs)
	offer := m.UseStore(c, app.Offer)
	widgets := m.UseStore(c, app.Widgets)

	var state *agentv1.State
	if shown.T != nil {
		state = shown.T.State()
	}
	reading, setReading := m.UseState(c, browsed{})
	edit, setEdit := m.UseState[*sessionsv1.Message](c, nil)
	pageRef := m.UseRef[func(int) bool](c, nil)
	// The message being edited belongs to its own session, so switching sessions drops the edit.
	m.UseEffect(c, func() m.Cleanup {
		setEdit(nil)
		return nil
	}, shown.ID)

	hasTranscript := false
	var body m.Node
	switch {
	case link.Phase != core.Connected:
		body = connecting(connectingProps{link: link})
	case shown.ID == "" && len(shown.Unsent) == 0 && len(shown.Lines) == 0:
		body = welcome(welcomeProps{app: app, router: p.router})
	default:
		hasTranscript = true
		body = transcript(transcriptProps{app: app, router: p.router, shown: shown, reasoning: prefs.Reasoning,
			edit: setEdit, pageRef: pageRef,
			chose: func(kind itemKind, canFold, on bool) { setReading(browsed{on: on, kind: kind, foldable: canFold}) }})
	}

	shows := false
	for _, open := range widgets.Open {
		shows = shows || !open.Modal()
	}
	column := m.NewStyle().WPct(100).MaxW(measure).SelfAlign(m.AlignCenter)
	talk := m.Col(m.Props{Style: m.NewStyle().Flex(1).MinW(0).HPct(100).PadXY(2, 0)},
		m.Box(m.Props{Style: column.Fixed()}, chatHeader(th, w, p.router, shown, state, app.Folder, offer)),
		m.Box(m.Props{Style: column.Fixed()}, banner(bannerProps{app: app, router: p.router, shown: shown, link: link})),
		m.Col(m.Props{Style: m.NewStyle().Flex(1).MinH(0).WPct(100)}, body),
		m.Col(m.Props{Style: column.Fixed()},
			dock(dockProps{app: app, shown: shown, covered: p.covered}),
			working(workingProps{app: app, shown: shown}),
			voiceBar(voiceProps{app: app}),
			composer(composerProps{app: app, router: p.router, shown: shown, draft: p.draft, draftSeq: p.draftSeq, add: p.add, addSeq: p.addSeq,
				covered: p.covered, canBrowse: hasTranscript,
				page: func(dir int) bool {
					if pageRef.Current != nil {
						return pageRef.Current(dir)
					}
					return false
				},
				edit: edit, endEdit: func() { setEdit(nil) }, leave: p.leave}),
			chatFooter(footerProps{router: p.router, shown: shown, state: state, ready: ready, reading: reading, leaving: p.leaving}),
		),
	)
	if !p.details && !shows {
		return talk
	}
	return m.Row(m.Props{Style: m.NewStyle().Flex(1).MinW(0).HPct(100)}, talk,
		details(detailsProps{app: app, router: p.router, shown: shown, facts: p.details}))
})

// chatHeader draws the row over the transcript: what the conversation is called, and where it works. An update that waits shows
// beside it as one quiet word.
func chatHeader(th m.Theme, w *lang.Language, router *router, shown core.Shown, state *agentv1.State, folder, offer string) m.Node {
	title := w.T("New conversation")
	if shown.T != nil && shown.T.Title() != "" {
		title = kit.OneLine(shown.T.Title())
	} else if shown.ID != "" {
		title = w.T("Untitled")
	}
	where := folder
	if dir := state.GetDirectory(); dir != "" {
		where = dir
	}
	place := kit.Tilde(where)
	if project := state.GetProject(); project != "" {
		place = project + "  " + place
	}
	cells := []m.Node{
		m.Text(title, kit.Line().Bold().FGColor(th.FGHighlight).Shrink(1).MinW(0)),
		m.Spacer(),
	}
	if offer != "" {
		cells = append(cells, kit.Press(w.T("update to %s", offer), kit.Line().FGColor(th.Primary), func() { router.open("update", "") }))
	}
	cells = append(cells, m.Text(place, kit.Line().FGColor(th.FGSecondary).Shrink(2).MinW(0)))
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(1, 0, 1, 0).GapAll(2)}, cells...)
}

// bannerProps configure the row that reports news about the connection.
type bannerProps struct {
	app    *core.App
	router *router
	shown  core.Shown
	link   core.Link
}

// banner draws one row under the heading while something about the connection needs saying: the server restarts, the session's
// stream is down, the session is gone, or the window works on another server than the profile asks for.
var banner = m.Component(func(c *m.Ctx, p bannerProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	says, tone := "", core.ToneWarn
	var hint kit.Hint
	switch {
	case p.link.Phase != core.Connected:
	case p.link.Restarting:
		says = w.T("Server is restarting. Your conversation will resume shortly.")
	case p.shown.Gone != "":
		says, tone = p.shown.Gone, core.ToneError
		hint = kit.Hint{Key: "ctrl+n", Does: w.T("new conversation"), Run: func() { p.router.home(); p.app.New() }}
	case p.shown.Broken != "":
		says = w.T("Reconnecting to the session. %s", p.shown.Broken)
	case p.link.Reach.Fell != "":
		says, tone = cmp.Or(p.link.Reach.Why, w.T("Using the local server for now.")), core.ToneInfo
		if p.link.Reach.Answers {
			hint = kit.Hint{Key: "", Does: w.T("move back"), Run: func() { p.router.open("server", "") }}
		}
	}
	if says == "" {
		return nil
	}
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(0, 0, 1, 0).PadXY(1, 0).GapAll(2)},
		m.Row(m.Props{Style: m.NewStyle().H(1).GapAll(1).Flex(1).MinW(0)},
			kit.Dot(th, tone), m.Text(kit.OneLine(says), kit.Line().FGColor(th.FG).Flex(1).MinW(0))),
		kit.Hints(th, hint),
	)
})

// footerProps configure the row under the message field.
type footerProps struct {
	router  *router
	shown   core.Shown
	state   *agentv1.State
	ready   *agentv1.ChatResponse
	reading browsed
	leaving bool
}

// chatFooter draws the row under the message field: the model that answers and how full its context is, and the keys worth
// knowing right now.
var chatFooter = m.Component(func(c *m.Ctx, p footerProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	router, state, ready := p.router, p.state, p.ready
	model, effort := state.GetModel(), state.GetReasoningEffort()
	if model == "" {
		model, effort = ready.GetModel(), ready.GetEffort()
	}
	var left []m.Node
	if model != "" {
		left = append(left, kit.Press(shortModel(model), kit.Line().FGColor(th.FG), func() { router.open("model", "") }).Key("model"))
		if effort != "" {
			left = append(left, kit.Press(effort, kit.Line().FGColor(th.FGSecondary), func() { router.open("reasoning", "") }).Key("effort"))
		}
	} else if ready != nil && !ready.GetReady() {
		left = append(left, kit.Press(w.T("No model yet"), kit.Line().FGColor(th.Warning),
			func() { router.open("providers", ready.GetUnreadyProvider()) }).Key("model"))
	}
	if limit := state.GetContextMax(); limit > 0 {
		share := float64(state.GetContextUsed()) / float64(limit)
		left = append(left,
			m.Row(m.Props{Key: "context", Style: m.NewStyle().H(1).Fixed().GapAll(1).CursorShape(m.MouseShapePointer),
				OnClick: func(*m.MouseEvent) { router.open("context", "") }},
				kit.Meter(th, share, 8),
				m.Text(fmt.Sprintf("%d%%", int(share*100+0.5)), kit.Line().FGColor(th.FGSecondary)),
			))
	}
	if cost := kit.Cost(state.GetCost()); cost != "" {
		left = append(left, m.Text(cost, kit.Line().FGColor(th.FGSecondary)).Key("cost"))
	}
	if state.GetYolo() {
		left = append(left, m.Text(w.As("state", "approvals off"), kit.Line().FGColor(th.Warning)).Key("yolo"))
	}
	var hints []kit.Hint
	switch {
	case p.leaving:
		hints = []kit.Hint{{Key: "ctrl+c", Does: w.T("again to quit")}}
	case p.reading.on:
		hints = []kit.Hint{{Key: "↑↓", Does: w.As("navigation", "move")}}
		if p.reading.foldable {
			hints = append(hints, kit.Hint{Key: "enter", Does: w.T("expand")})
		}
		if p.reading.kind == itemUser {
			hints = append(hints, kit.Hint{Key: "e", Does: w.T("edit")}, kit.Hint{Key: "b", Does: w.T("branch")})
		}
		hints = append(hints, kit.Hint{Key: "c", Does: w.T("copy")}, kit.Hint{Key: "esc", Does: w.T("back")})
	default:
		hints = []kit.Hint{
			{Key: "ctrl+k", Does: w.T("search"), Run: func() { router.palette("") }},
			{Key: "f2", Does: w.T("browse"), Run: router.openHub},
			{Key: "f1", Does: w.T("keys"), Run: func() { router.store.Update(func(at route) route { at.Keys = true; return at }) }},
		}
	}
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(0, 1, 1, 1).GapAll(2)},
		m.Row(m.Props{Style: m.NewStyle().H(1).GapAll(2).Shrink(1).MinW(0).Clip()}, left...),
		m.Spacer(),
		kit.Hints(th, hints...),
	)
})

// shortModel returns a model's name without the vendor path in front of it.
func shortModel(model string) string {
	if at := strings.LastIndexByte(model, '/'); at >= 0 && at < len(model)-1 {
		return model[at+1:]
	}
	return model
}

// windowTitle returns the text shown in the terminal title bar.
func windowTitle(title, folder string) string {
	if title != "" {
		return kit.OneLine(title) + " · icebath"
	}
	if folder != "" {
		return filepath.Base(folder) + " · icebath"
	}
	return "icebath"
}

// connectingProps configure the wait for a server.
type connectingProps struct {
	link core.Link
}

// connecting draws the wait for a server, and why none was reached when the client gave up.
var connecting = m.Component(func(c *m.Ctx, p connectingProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	var inner m.Node
	if p.link.Phase == core.Failed {
		inner = m.VStack(
			m.Text(w.T("Could not start icebath"), m.NewStyle().Bold().FGColor(th.Error)),
			m.Text(p.link.Problem, m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
		).Gap(1)
	} else {
		inner = m.Spinner(m.SpinnerProps{Label: w.T("Starting icebath"), Role: m.RolePrimary})
	}
	return m.Col(m.Props{Style: kit.Fill().Justify(m.JustifyCenter).Align(m.AlignCenter)},
		m.Box(m.Props{Style: m.NewStyle().MaxW(72)}, inner))
})

// workingProps configure the row shown while a reply runs.
type workingProps struct {
	app   *core.App
	shown core.Shown
}

// working draws one row over the message field while a reply runs: what the agent does and for how long.
var working = m.Component(func(c *m.Ctx, p workingProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	shelling := p.shown.Shelling()
	busy := p.shown.Busy() || p.shown.Running > 0 || shelling
	elapsed, reset := m.UseStopwatch(c, busy, time.Second)
	m.UseEffect(c, func() m.Cleanup {
		if busy {
			reset()
		}
		return nil
	}, busy)
	if !busy {
		return nil
	}
	label := w.T("Working")
	if p.shown.T != nil {
		if activity := p.shown.T.Activity(); activity != "" {
			label = kit.OneLine(activity)
		} else if step := p.shown.T.Mixture(); step.GetLabel() != "" {
			label = kit.OneLine(step.GetLabel())
		}
	}
	stop := p.app.Stop
	switch {
	case shelling && (p.shown.T == nil || !p.shown.T.Busy()):
		label, stop = w.T("Running command"), p.app.StopShell
	case p.shown.T == nil || !p.shown.T.Busy():
		label = w.As("state", "Sending")
	}
	return m.Row(m.Props{Style: m.NewStyle().WPct(100).H(1).Fixed().MarginTRBL(0, 1, 0, 1).GapAll(2)},
		m.Spinner(m.SpinnerProps{Label: label, Role: m.RolePrimary, Kind: m.SpinnerMiniDot}),
		m.Text(kit.Took(elapsed.Truncate(time.Second)), kit.Line().FGColor(th.FGSecondary)),
		m.Spacer(),
		kit.Hints(th, kit.Hint{Key: "esc", Does: w.T("stop"), Run: stop}),
	)
})
