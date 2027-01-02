package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type goalsData struct {
	Rev    uint64
	Asked  uint64 // last request sent
	Got    uint64 // request the list came from
	Loaded bool
	Err    string
	Goals  []*agentv1.Goal
}

// goalForm names the session a goal is being set for, with the goal it replaces if there is one.
type goalForm struct {
	SessionID        string
	Title            string
	Goal             *agentv1.Goal
	AllowPickSession bool
}

// goalsPanelProps configures the Goals section of the Tasks view.
type goalsPanelProps struct {
	Runtime        *rt.Runtime
	Viewport       style.Size
	RefreshRev     uint64
	InitialSession string
	Inline         bool
	OnClearInitial func()
	OnNavigate     func(nav.Route)
	OnNotice       func(string)
}

// goalsPanel lists the standing goals of the profile's sessions and opens their detail and set dialogs.
var goalsPanel = component.New(func(c *state.Ctx, p goalsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(goalsData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	showEnded, setShowEnded := state.UseState(c, false)
	openID, setOpenID := state.UseState(c, "")
	form, setForm := state.UseState[*goalForm](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		if p.InitialSession != "" {
			setOpenID(p.InitialSession)
			if p.OnClearInitial != nil {
				p.OnClearInitial()
			}
		}
		return nil
	}, state.On(p.InitialSession))

	state.UseEffect(c, func() state.Cleanup {
		setOpenID("")
		setForm(nil)
		return nil
	}, state.On(shellSnap.Profile))

	updateData := func(fn func(*goalsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Agent == nil {
			updateData(func(d *goalsData) { d.Loaded = true })
			return
		}
		var asked uint64
		updateData(func(d *goalsData) {
			d.Asked++
			asked = d.Asked
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Agent.Goals(bg, &agentv1.GoalsRequest{All: true})
			updateData(func(d *goalsData) {
				if asked < d.Got {
					return
				}
				d.Got = asked
				d.Loaded = true
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Err = ""
				d.Goals = resp.GetGoals()
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, shellSnap.Profile, p.RefreshRev))

	// Goals are stored on their sessions, so a session change is a goal change.
	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		sf := cli.FollowSessions(p.Runtime.Ctx(), func(*sessionsv1.WatchResponse) { reload() }, icebath.FollowOptions{})
		return func() { sf.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile))

	svcs := p.Runtime.Services()
	active, paused, ended := 0, 0, 0
	var open *agentv1.Goal
	for _, g := range data.Goals {
		switch {
		case !goalHeld(g):
			ended++
		case g.GetStatus() == "paused":
			paused++
		default:
			active++
		}
		if g.GetSessionId() == openID {
			open = g
		}
	}

	var acts []element.Node
	if ended > 0 {
		lbl := "Show ended"
		if showEnded {
			lbl = "Hide ended"
		}
		acts = append(acts, kit.SecondaryBtn("goals-ended", lbl, style.ToneAuto, func() { setShowEnded(!showEnded) }))
	}
	if p.OnNavigate != nil {
		acts = append(acts, kit.SecondaryBtn("goals-settings", "Settings", style.ToneAuto, func() {
			p.OnNavigate(nav.ResolveConfigRoute("agent.goals", "agent"))
		}))
	}
	if svcs != nil && svcs.Agent != nil {
		openGoalForm := func() {
			sid := p.Runtime.ActiveSessionID()
			title := p.Runtime.SessionStore.Get().Title
			if sid == "" && len(shellSnap.Sessions) > 0 {
				sid = shellSnap.Sessions[0].GetId()
				title = shellSnap.Sessions[0].GetTitle()
			}
			if sid == "" {
				if p.OnNotice != nil {
					p.OnNotice("Create a chat session first")
				}
				return
			}
			for _, sess := range shellSnap.Sessions {
				if title == "" && sess.GetId() == sid {
					title = sess.GetTitle()
				}
			}
			next := &goalForm{SessionID: sid, Title: title, AllowPickSession: true}
			for _, g := range data.Goals {
				if g.GetSessionId() == sid && goalHeld(g) {
					next.Goal = g
				}
			}
			setForm(next)
		}
		if p.Inline {
			acts = append(acts, kit.SecondaryBtn("goals-set", "+ Set goal", style.ToneAuto, openGoalForm))
		} else {
			acts = append(acts, kit.PrimaryBtn("goals-set", "Set goal", style.Primary, openGoalForm))
		}
	}

	rows := []element.Node{kit.SectionHead(t, "Goals", fmt.Sprintf("%d active · %d paused", active, paused), acts...)}
	if data.Err != "" {
		rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	var goalRows []element.Node
	for _, g := range data.Goals {
		if !goalHeld(g) && !showEnded {
			continue
		}
		sid := g.GetSessionId()
		title := g.GetSessionTitle()
		if title == "" {
			title = sid
		}
		desc := []string{goalMeta(g), title}
		if n := len(g.GetSubgoals()); n > 0 {
			desc = append(desc, countOf(n, "subgoal"))
		}
		if n := len(g.GetGates()); n > 0 {
			desc = append(desc, countOf(n, "gate"))
		}
		var rowActs []element.Node
		if p.OnNavigate != nil && sid != "" {
			rowActs = append(rowActs, kit.SecondaryBtn("goal-chat-"+sid, "Open chat", style.ToneAuto, func() {
				boardOpenChat(p.Runtime, p.OnNavigate, sid)
			}))
		}
		rowActs = append(rowActs, kit.SecondaryBtn("goal-open-"+sid, "Details", style.ToneAuto, func() { setOpenID(sid) }))
		goalRows = append(goalRows, kit.DotListRow(t, goalDot(t, g), shortLine(g.GetText(), 100), "", strings.Join(desc, " · "), rowActs...))
	}
	switch {
	case !data.Loaded:
		rows = append(rows, kit.LoadingRow(t, "Loading goals..."))
	case len(goalRows) > 0:
		rows = append(rows, kit.GroupCard(t, "", "", nil, goalRows...))
	case data.Err == "":
		rows = append(rows, kit.EmptyState(t, "No goals", "The agent keeps working in a session until its goal is met.", nil))
	}

	var mainNode element.Node
	if p.Inline {
		mainNode = component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
	} else {
		mainNode = kit.ScrollBody(false, rows...)
	}
	nodes := []element.Node{mainNode}
	if open != nil {
		nodes = append(nodes, goalDialog(goalDialogProps{
			Runtime:  p.Runtime,
			Viewport: p.Viewport,
			Goal:     open,
			ListRev:  data.Got,
			OnChange: reload,
			OnReplace: func(g *agentv1.Goal) {
				setForm(&goalForm{SessionID: g.GetSessionId(), Title: g.GetSessionTitle(), Goal: g})
			},
			OnNavigate: p.OnNavigate,
			OnClose:    func() { setOpenID("") },
			OnNotice:   p.OnNotice,
		}).Key("goal-dialog-"+openID))
	}
	if form != nil {
		nodes = append(nodes, goalFormDialog(goalFormProps{
			Runtime:  p.Runtime,
			Viewport: p.Viewport,
			Form:     form,
			Goals:    data.Goals,
			OnClose:  func() { setForm(nil) },
			OnDone:   reload,
			OnNotice: p.OnNotice,
		}))
	}
	return element.Fragment(nodes...)
})

// goalFormProps configures the dialog that sets or replaces a session's goal.
type goalFormProps struct {
	Runtime  *rt.Runtime
	Viewport style.Size
	Form     *goalForm
	Goals    []*agentv1.Goal
	OnClose  func()
	OnDone   func()
	OnNotice func(string)
}

func goalInitialText(g *agentv1.Goal) string {
	if g == nil {
		return ""
	}
	initial := g.GetText()
	for _, term := range g.GetContract() {
		// The server reads "stop when:" for the term it titles "Stop when blocked".
		initial += "\n" + strings.TrimSuffix(strings.ToLower(term.GetTitle()), " blocked") + ": " + strings.Join(strings.Fields(term.GetText()), " ")
	}
	return initial
}

// goalFormDialog sets a session's standing goal, optionally drafting its contract and keeping the parts of the one it replaces.
var goalFormDialog = component.New(func(c *state.Ctx, p goalFormProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sessionID, setSessionID := state.UseState(c, p.Form.SessionID)
	goalText, setGoalText := state.UseState(c, goalInitialText(p.Form.Goal))
	draft, setDraft := state.UseState(c, false)
	keep, setKeep := state.UseState(c, true)
	busy, setBusy := state.UseState(c, false)
	errText, setErrText := state.UseState(c, "")
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelSubmit := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}
	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelSubmit() }
	}, state.OnMount)
	closeForm := func() {
		cancelSubmit()
		p.OnClose()
	}

	activeGoal := p.Form.Goal
	if p.Form.AllowPickSession && sessionID != p.Form.SessionID {
		activeGoal = nil
		for _, g := range p.Goals {
			if g.GetSessionId() == sessionID && goalHeld(g) {
				activeGoal = g
				break
			}
		}
	}
	replaces := goalHeld(activeGoal)

	onSessionPick := func(nextSID string) {
		setSessionID(nextSID)
		if p.Form.AllowPickSession {
			var found *agentv1.Goal
			for _, g := range p.Goals {
				if g.GetSessionId() == nextSID && goalHeld(g) {
					found = g
					break
				}
			}
			if found != nil && strings.TrimSpace(goalText) == "" {
				setGoalText(goalInitialText(found))
			}
		}
	}

	submit := func() {
		svcs := p.Runtime.Services()
		txt := strings.TrimSpace(goalText)
		if sessionID == "" {
			setErrText("Select a session first")
			return
		}
		if txt == "" || busy || svcs == nil || svcs.Agent == nil {
			return
		}
		setBusy(true)
		setErrText("")
		cancelSubmit()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 90*time.Second)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Agent.SetGoal(bg, &agentv1.SetGoalRequest{
				SessionId: sessionID,
				Text:      txt,
				Draft:     draft,
				Keep:      replaces && keep,
				RequestId: rand.Text(),
			})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				p.OnNotice(cmp.Or(lastPart(resp.GetSaid()), "Goal set"))
			}
			p.OnDone()
			p.OnClose()
		}()
	}

	var body []element.Node
	if p.Form.AllowPickSession && len(shellSnap.Sessions) > 0 {
		var opts []component.Choice[string]
		foundCurrent := false
		for _, s := range shellSnap.Sessions {
			if s.GetId() == sessionID {
				foundCurrent = true
			}
			lbl := cmp.Or(s.GetTitle(), s.GetId())
			if s.GetId() == p.Runtime.ActiveSessionID() {
				lbl += " (active)"
			}
			opts = append(opts, component.Choice[string]{Item: component.Item{ID: s.GetId(), Label: lbl}, Value: s.GetId()})
		}
		if !foundCurrent && sessionID != "" {
			opts = append([]component.Choice[string]{{Item: component.Item{ID: sessionID, Label: cmp.Or(p.Form.Title, sessionID)}, Value: sessionID}}, opts...)
		}
		body = append(body, boardField(t, "Session", boardSelect("goal-form-session", sessionID, onSessionPick, opts, style.Full)))
	}
	body = append(body,
		boardField(t, "Goal", boardAutoTextArea("goal-form-text", goalText, func(v string) {
			if errText != "" {
				setErrText("")
			}
			setGoalText(v)
		}, "What the agent should achieve...", 4, 8, true, busy, true, false, submit)),
		component.Text("A line like \"verify: go test ./...\" becomes a contract term", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		kit.SettingRow(t, "Draft contract", "", "Generate contract terms from the goal", component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "goal-form-draft", Disabled: busy},
				Value: state.Bind(draft, setDraft),
			},
		}), false),
	)
	title := "Set goal"
	if replaces {
		title = "Replace goal"
		body = append(body, kit.SettingRow(t, "Keep subgoals and gates", "", "Also preserves existing contract terms not replaced above", component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "goal-form-keep", Disabled: busy},
				Value: state.Bind(keep, setKeep),
			},
		}), false))
	}
	if busy {
		lbl := "Setting goal..."
		if draft {
			lbl = "Drafting contract..."
		}
		body = append(body, kit.LoadingRow(t, lbl))
	}
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	subtitle := p.Form.Title
	for _, s := range shellSnap.Sessions {
		if s.GetId() == sessionID {
			subtitle = cmp.Or(s.GetTitle(), s.GetId())
			break
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "goal-form-dialog",
		Title:    title,
		Subtitle: subtitle,
		MaxWidth: 72,
		Height:   boardCompactHeight(p.Viewport, 32),
		OnClose:  closeForm,
		Actions: []element.Node{
			kit.SecondaryBtn("goal-form-cancel", "Cancel", style.ToneAuto, closeForm),
			kit.PrimaryBtn("goal-form-submit", title, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

// goalHeld reports whether the goal is active or paused, the states in which it can be changed.
func goalHeld(g *agentv1.Goal) bool {
	return g.GetStatus() == "active" || g.GetStatus() == "paused"
}

func goalDot(t style.Theme, g *agentv1.Goal) style.Color {
	switch g.GetStatus() {
	case "active":
		return t.Primary
	case "paused":
		return t.Warning
	case "done":
		return t.Success
	}
	return t.FGDisabled
}

func goalMeta(g *agentv1.Goal) string {
	status := g.GetStatus()
	if status == "active" && g.GetWaiting() != "" {
		status = "waiting"
	}
	if g.GetMaxTurns() <= 0 {
		return fmt.Sprintf("%s · %s", status, kit.Plural(int(g.GetTurnsUsed()), "turn", "turns"))
	}
	return fmt.Sprintf("%s · %d of %d turns", status, g.GetTurnsUsed(), g.GetMaxTurns())
}

func countOf(n int, noun string) string {
	return kit.Plural(n, noun, noun+"s")
}

// shortLine folds s onto one line of at most limit characters.
func shortLine(s string, limit int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > limit {
		return strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return string(r)
}

// firstPart returns the first paragraph of a server confirmation, without the slash command hints that follow it.
func firstPart(said string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(said), "\n\n")
	return first
}

// lastPart returns the last paragraph of a server confirmation, where it says why work could not start.
func lastPart(said string) string {
	said = strings.TrimSpace(said)
	return strings.TrimSpace(said[strings.LastIndex(said, "\n\n")+1:])
}
