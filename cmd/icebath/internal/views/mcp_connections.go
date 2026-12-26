package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// connectionsView is the view listing the connection prompts the agent opened: what it asked to connect in the shown session and in
// the profile's other sessions, and what each server, plugin or skill waits for.
func connectionsView() View {
	return View{
		Target: "connections", Title: "Connection prompts", Group: GroupExtend,
		About:  "Servers, plugins and skills the agent asked to connect, and the state of each",
		Words:  "mcp connect plugins skills sign in approve waiting",
		Render: func(open Open) m.Node { return connectionsPage(open) },
	}
}

// connectionsKept is how many ended prompts the view keeps to show how they ended.
const connectionsKept = 8

// connectionsHeld is the part of the prompts the view keeps.
type connectionsHeld struct {
	// open are the prompts that wait, in the order they opened
	open []*mcpv1.Operation
	// ended are the prompts that ended while the view showed, the newest first
	ended []*mcpv1.Operation
	// broken says why the stream is down while it opens again, and gone why it stopped for good
	broken, gone string
}

// connectionsItem is one row in the view: a prompt's row, or a prompt that offers servers and has no rows.
type connectionsItem struct {
	// op is the prompt
	op *mcpv1.Operation
	// target is the row, or nil when the item is a prompt that offers servers
	target *mcpv1.Target
	// ended says the prompt ended
	ended bool
}

// key tells the item apart from every other item in the view.
func (i connectionsItem) key() string {
	return i.op.GetId() + "\x00" + i.target.GetName()
}

// connectionsPage follows the connection prompts in all the profile's sessions, the shown session first, and answers them row by
// row: it connects a row with the values it needs, skips it, opens and finishes its sign-in, runs it again, and ends the prompt.
var connectionsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	sessions := m.UseStore(c, app.Sessions)
	held, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(connectionsHeld)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		var mu sync.Mutex
		state := connectionsHeld{}
		publish := func(change func(*connectionsHeld)) {
			mu.Lock()
			change(&state)
			snapshot := connectionsHeld{open: slices.Clone(state.open), ended: slices.Clone(state.ended), broken: state.broken, gone: state.gone}
			mu.Unlock()
			each(snapshot)
		}
		return client.FollowConnections(ctx, &mcpv1.WatchRequest{}, func(op *mcpv1.Operation, ended bool) {
			publish(func(s *connectionsHeld) {
				same := func(held *mcpv1.Operation) bool { return held.GetId() == op.GetId() }
				if ended {
					s.open = slices.DeleteFunc(s.open, same)
					s.ended = append([]*mcpv1.Operation{op}, slices.DeleteFunc(s.ended, same)...)
					s.ended = s.ended[:min(len(s.ended), connectionsKept)]
					return
				}
				if at := slices.IndexFunc(s.open, same); at >= 0 {
					s.open[at] = op
					return
				}
				s.open = append(s.open, op)
			})
		}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
			switch ev.Kind {
			case icebath.FollowOpened, icebath.FollowResumed:
				publish(func(s *connectionsHeld) { s.broken = "" })
			case icebath.FollowBroke:
				publish(func(s *connectionsHeld) { s.broken = app.Say(ev.Err) })
			case icebath.FollowEnded:
				if ev.Err != nil && ctx.Err() == nil {
					publish(func(s *connectionsHeld) { s.gone = app.Say(ev.Err) })
				}
			}
		}}).Stop
	})

	titles := map[string]string{}
	for _, session := range sessions.Rows {
		titles[session.GetId()] = kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview()))
	}
	group := func(op *mcpv1.Operation, ended bool) string {
		switch {
		case ended:
			return w.T("Ended")
		case op.GetSession() == shown && shown != "":
			return w.T("This session")
		}
		return w.T("Session %s", cmp.Or(titles[op.GetSession()], op.GetSession()))
	}
	var items []connectionsItem
	add := func(op *mcpv1.Operation, ended bool) {
		if op.GetDisplay() != nil || len(op.GetTargets()) == 0 {
			items = append(items, connectionsItem{op: op, ended: ended})
			return
		}
		for _, target := range op.GetTargets() {
			items = append(items, connectionsItem{op: op, target: target, ended: ended})
		}
	}
	openOps := slices.Clone(held.open)
	slices.SortStableFunc(openOps, func(a, b *mcpv1.Operation) int {
		return mcpRank(b.GetSession() == shown) - mcpRank(a.GetSession() == shown)
	})
	for _, op := range openOps {
		add(op, false)
	}
	for _, op := range held.ended {
		add(op, true)
	}
	choose := ""
	if name := strings.TrimSpace(open.Argument); name != "" {
		for _, item := range items {
			if choose == "" && item.target.GetName() == name {
				choose = item.key()
			}
		}
	}

	respond := func(op *mcpv1.Operation, answers []*mcpv1.TargetAnswer, settle bool, said string) {
		run.Do(w.T("Connection prompt"), func(ctx context.Context, _ core.Conn) error { return app.Respond(ctx, op, answers, settle, said) })
	}
	// approve connects the rows of op, asking first for the values they need.
	approve := func(op *mcpv1.Operation, targets []*mcpv1.Target) {
		var fields []kit.Field
		for _, target := range targets {
			for _, spec := range target.GetRequired() {
				kind := kit.FieldText
				if spec.GetSecret() {
					kind = kit.FieldSecret
				}
				label := cmp.Or(spec.GetPrompt(), spec.GetName())
				if len(targets) > 1 {
					label = target.GetName() + ": " + label
				}
				fields = append(fields, kit.Field{Key: target.GetName() + "\x00" + spec.GetName(), Label: label, Help: spec.GetName(), Kind: kind,
					Value: spec.GetDefault(), Needed: spec.GetRequired()})
			}
		}
		answers := func(values map[string]string) []*mcpv1.TargetAnswer {
			out := make([]*mcpv1.TargetAnswer, 0, len(targets))
			for _, target := range targets {
				env := map[string]string{}
				for _, spec := range target.GetRequired() {
					if value := values[target.GetName()+"\x00"+spec.GetName()]; value != "" {
						env[spec.GetName()] = value
					}
				}
				out = append(out, &mcpv1.TargetAnswer{Name: target.GetName(), Status: "approved", Env: env})
			}
			return out
		}
		if len(fields) == 0 {
			respond(op, answers(nil), false, "")
			return
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Values to connect with"), Action: w.T("Connect"), Close: close, Fields: fields,
				About: w.T("These values are needed to connect. They are kept with the profile's values."),
				Submit: func(ctx context.Context, values map[string]string) error {
					return app.Respond(ctx, op, answers(values), false, "")
				}})
		})
	}
	failedOf := func(op *mcpv1.Operation) []string {
		var names []string
		for _, target := range op.GetTargets() {
			if state := target.GetState(); state == "failed" || state == "not_connected" {
				names = append(names, target.GetName())
			}
		}
		return names
	}
	waitingOf := func(op *mcpv1.Operation) []*mcpv1.Target {
		var waiting []*mcpv1.Target
		for _, target := range op.GetTargets() {
			if !target.GetResolved() {
				waiting = append(waiting, target)
			}
		}
		return waiting
	}

	note := ""
	switch {
	case held.gone != "":
		note = w.T("Updates stopped. %s", held.gone)
	case held.broken != "":
		note = w.T("Reconnecting. %s", held.broken)
	case len(held.open) > 0:
		note = w.N(len(held.open), "%d prompt waits", "%d prompts wait", len(held.open))
	}
	return kit.Browse(kit.BrowseProps[connectionsItem]{
		Page: kit.PageProps{Title: w.T("Connection prompts"), Note: note, Close: open.Close, Busy: run.Busy,
			Actions: []kit.Action{
				{Key: "m", Title: w.T("servers"), Run: func() { nav.Open("mcp", "") }},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.mcp") }},
			}},
		ID:     "connections",
		Items:  items,
		Choose: choose,
		Wide:   true,
		Empty: kit.EmptyProps{Loading: !ready && held.gone == "", Problem: held.gone, Title: w.T("Nothing waits to connect"),
			About:  w.T("When the agent asks to connect an MCP server, a plugin or a skill, what it asked for and what each part waits for shows here."),
			Action: &kit.Action{Title: w.T("MCP servers"), Run: func() { nav.Open("mcp", "") }}},
		Row: func(item connectionsItem) kit.Row {
			op, target := item.op, item.target
			if target == nil {
				return kit.Row{Key: item.key(), Title: w.T("Servers on offer"), Note: w.List(op.GetDisplay().GetSuggested()...),
					Group: group(op, item.ended), Tone: core.ToneWarn, Dim: item.ended, Badge: connectionsSettledWord(w, op.GetSettled())}
			}
			row := kit.Row{Key: item.key(), Title: target.GetName(), Group: group(op, item.ended), Dim: item.ended,
				Note:  kit.OneLine(cmp.Or(target.GetPhase(), target.GetDetail(), connectionsStateWords(w, target.GetState()))),
				Badge: connectionsKindWord(w, target.GetKind()), Tone: connectionsTone(target.GetState()),
				Busy: !item.ended && target.GetState() == "initiated", Find: target.GetAction() + " " + op.GetAction()}
			return row
		},
		Detail: func(item connectionsItem) m.Node {
			return connectionsDetail(th, w, item, cmp.Or(titles[item.op.GetSession()], item.op.GetSession()), item.op.GetSession() == shown)
		},
		Actions: func(item connectionsItem) []kit.Action {
			op, target := item.op, item.target
			showSession := kit.Action{Key: "S", Title: w.T("show the session"), Off: off(op.GetSession() == "" || op.GetSession() == shown,
				w.T("This session is already open.")), Run: func() { nav.Session(op.GetSession()) }}
			if item.ended {
				return []kit.Action{showSession}
			}
			settle := kit.Action{Key: "f", Title: w.T("stop waiting"), Run: func() { respond(op, nil, true, "") }}
			check := kit.Action{Key: "C", Title: w.T("check again"), Run: func() {
				run.Do(w.T("Connection prompt"), func(ctx context.Context, conn core.Conn) error {
					_, err := mcpService(conn).Wake(ctx, &mcpv1.WakeRequest{Id: op.GetId(), Session: op.GetSession()})
					return err
				})
			}}
			if target == nil {
				suggested := op.GetDisplay().GetSuggested()
				return []kit.Action{
					{Key: "enter", Title: w.T("add a server"), Main: true, Run: func() { nav.Open("mcp", "") }},
					{Key: "i", Title: w.T("install one"), Off: off(len(suggested) == 0, w.T("There is no suggested server.")), Run: func() {
						if len(suggested) == 1 {
							nav.Open("mcp", "install "+suggested[0])
							return
						}
						options := make([]kit.Option, 0, len(suggested))
						for _, name := range suggested {
							options = append(options, kit.Option{Value: name, Title: name})
						}
						nav.Ask(func(close func()) m.Node {
							return kit.Pick(kit.PickProps{Title: w.T("Install a server the agent suggests"), Options: options, Close: close,
								Submit: func(_ context.Context, name string) error {
									nav.Open("mcp", "install "+name)
									return nil
								}})
						})
					}},
					{Key: "w", Title: w.T("answer in words"), Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Prompt(kit.PromptProps{Title: w.T("What to tell the agent"), Action: w.T("Send"), Close: close,
								About: w.T("Your reply ends the prompt, and the agent reads it instead of a selection."),
								Submit: func(ctx context.Context, said string) error {
									if strings.TrimSpace(said) == "" {
										return errors.New(w.T("Type what to tell the agent."))
									}
									return app.Respond(ctx, op, nil, false, strings.TrimSpace(said))
								}})
						})
					}},
					settle, check, showSession,
				}
			}
			name := target.GetName()
			resolved := off(target.GetResolved(), w.T("It needs nothing more from you."))
			link, signin := target.GetConnectUrl(), target.GetSignin()
			failed := failedOf(op)
			waiting := waitingOf(op)
			return []kit.Action{
				{Key: "enter", Title: w.T("connect"), Main: true, Off: resolved, Run: func() { approve(op, []*mcpv1.Target{target}) }},
				{Key: "x", Title: w.T("skip"), Off: resolved, Run: func() {
					respond(op, []*mcpv1.TargetAnswer{{Name: name, Status: "skipped"}}, false, "")
				}},
				{Title: w.T("skip and say why"), Off: resolved, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: w.T("Skip %s", name), Action: w.T("Skip"), Close: close,
							About: w.T("The agent reads why you skipped it."),
							Submit: func(ctx context.Context, why string) error {
								return app.Respond(ctx, op, []*mcpv1.TargetAnswer{{Name: name, Status: "skipped", Detail: strings.TrimSpace(why)}}, false, "")
							}})
					})
				}},
				{Key: "o", Title: w.T("open the sign-in"), Off: off(link == "", w.T("There is no sign-in to open.")), Run: func() { nav.Link(link) }},
				{Key: "c", Title: w.T("copy the sign-in address"), Off: off(link == "", w.T("There is no sign-in address to copy.")), Run: func() {
					mcpCopy(app, clip, link, w.T("Copied sign-in URL to clipboard."))
				}},
				{Key: "p", Title: w.T("paste where the browser ended"), Off: off(signin == "", w.T("There is no sign-in to finish.")), Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: w.T("Finish the sign-in to %s", name), Action: w.T("Send"), Close: close,
							Hint:  "http://127.0.0.1/...",
							About: w.T("When the browser ends on an address it cannot open, copy that address from the browser and paste it here."),
							Submit: func(ctx context.Context, pasted string) error {
								if strings.TrimSpace(pasted) == "" {
									return errors.New(w.T("Paste the address the browser ended on."))
								}
								return app.Callback(ctx, signin, strings.TrimSpace(pasted))
							}})
					})
				}},
				{Key: "t", Title: w.T("try again"), Off: off(!slices.Contains(failed, name), w.T("It did not fail.")), Run: func() {
					run.Do(w.T("Connection prompt"), func(ctx context.Context, _ core.Conn) error { return app.Retry(ctx, op, []string{name}) })
				}},
				{Key: "a", Title: w.T("connect all"), Off: off(len(waiting) == 0, w.T("Nothing in the prompt waits for you.")),
					Run: func() { approve(op, waiting) }},
				{Key: "T", Title: w.T("try all failed again"), Off: off(len(failed) == 0, w.T("Nothing in the prompt failed.")), Run: func() {
					run.Do(w.T("Connection prompt"), func(ctx context.Context, _ core.Conn) error { return app.Retry(ctx, op, failed) })
				}},
				settle, check, showSession,
			}
		},
	})
})

// connectionsDetail draws a prompt row in full: the command or address it uses, its state and tools, and the prompt it
// belongs to. session is the prompt session's title, and here says the window shows it.
func connectionsDetail(th m.Theme, w *lang.Language, item connectionsItem, session string, here bool) m.Node {
	op, target := item.op, item.target
	if here {
		session = w.T("This session")
	}
	deadline := ""
	if at := mcpWhen(op.GetDeadline()); !at.IsZero() && !item.ended {
		deadline = w.T("At %s. The agent then uses the servers connected by that time.", w.Clock(at))
	}
	ended := connectionsSettledWords(w, op.GetSettled())
	if at := mcpWhen(op.GetSettledAt()); !at.IsZero() && ended != "" {
		ended = strings.TrimSpace(ended + "  " + w.When(at))
	}
	moved := ""
	if change := op.GetChange(); change.GetTarget() != "" {
		by := w.T("icebath")
		if change.GetActor() == "user" {
			by = w.T("you")
		}
		moved = w.T("%s went from %s to %s, moved by %s.", change.GetTarget(), connectionsStateWords(w, change.GetFrom()),
			connectionsStateWords(w, change.GetTo()), by)
		if detail := change.GetDetail(); detail != "" {
			moved += " " + detail
		}
	}
	asked := []kit.Fact{
		{Name: w.T("Session"), Value: session},
		{Name: w.T("The agent asked"), Value: op.GetAction()},
		{Name: w.T("Deadline"), Value: deadline},
		{Name: w.T("Ended"), Value: ended},
		{Name: w.T("Last change"), Value: moved},
		{Name: w.T("Tool call"), Value: op.GetToolCall(), Code: true},
	}
	if target == nil {
		prompt := kit.Part(th, w.T("The prompt"), kit.Facts(asked))
		return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Heading(th, w.T("The agent offers servers to connect"), op.GetAction()),
			kit.Part(th, w.T("It suggests"), kit.Items(th, core.ToneInfo, op.GetDisplay().GetSuggested()...)),
			kit.Quiet(th, w.T("Add or install a server for it, answer in words, or let it continue without a server.")),
			prompt,
		)
	}
	launch := target.GetLaunch()
	runs, reaches := "", ""
	switch launch.GetKind() {
	case "stdio":
		runs = launch.GetTarget()
	case "remote":
		reaches = launch.GetTarget()
	}
	var needs []string
	for _, spec := range target.GetRequired() {
		needs = append(needs, cmp.Or(spec.GetPrompt(), spec.GetName())+"  ("+spec.GetName()+")")
	}
	// The facts about the row and the facts about the prompt share one name column, so their values start in one column.
	facts := []kit.Fact{
		{Name: w.T("State"), Value: connectionsStateWords(w, target.GetState()), Tone: connectionsTone(target.GetState())},
		{Name: w.T("Kind"), Value: connectionsKindWord(w, target.GetKind())},
		{Name: w.As("verb", "Runs"), Value: runs, Code: true},
		{Name: w.T("Reaches"), Value: reaches, Code: true},
		{Name: w.T("Variables it gets"), Value: strings.Join(launch.GetEnv(), ", "), Code: true},
		{Name: w.T("Folder"), Value: kit.Tilde(launch.GetCwd()), Code: true},
		{Name: w.T("What happened"), Value: target.GetDetail()},
		{Name: w.T("Install step"), Value: target.GetPhase()},
		{Name: w.T("Sign-in address"), Value: target.GetConnectUrl(), Code: true},
		{Name: w.T("Listing its tools failed"), Value: target.GetDiscoveryError(), Tone: core.ToneError},
	}
	width := kit.FactsWidth(facts, asked)
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, target.GetName(), cmp.Or(target.GetAction(), op.GetAction())),
		kit.FactsWide(facts, width),
		kit.Part(th, w.T("What to do"), kit.Quiet(th, off(!target.GetResolved(), target.GetInstructions()))),
		kit.Part(th, w.T("Values it needs"), kit.Items(th, core.ToneWarn, needs...)),
		kit.Part(th, w.N(len(target.GetTools()), "%d offered tool", "%d offered tools", len(target.GetTools())),
			kit.Items(th, core.ToneGood, target.GetTools()...)),
		kit.Part(th, w.T("The prompt"), kit.FactsWide(asked, width)),
	)
}

// connectionsTone is how a prompt's row is doing, by its state.
func connectionsTone(state string) core.Tone {
	switch state {
	case "connected":
		return core.ToneGood
	case "failed", "not_connected":
		return core.ToneError
	case "pending", "initiated":
		return core.ToneWarn
	}
	return core.ToneInfo
}

// connectionsStateWords says a row's state in words.
func connectionsStateWords(w *lang.Language, state string) string {
	switch state {
	case "pending":
		return w.T("Waiting for you")
	case "initiated":
		return w.T("Connecting")
	case "connected":
		return w.T("Connected")
	case "skipped":
		return w.T("Skipped")
	case "failed":
		return w.T("Failed")
	case "not_connected":
		return w.T("Not connected")
	}
	return state
}

// connectionsKindWord says what a row connects, by its kind.
func connectionsKindWord(w *lang.Language, kind string) string {
	switch kind {
	case "mcp":
		return w.T("MCP server")
	case "plugin":
		return w.T("plugin")
	case "skill":
		return w.T("skill")
	}
	return kind
}

// connectionsSettledWord is an ended prompt's badge, by how it ended.
func connectionsSettledWord(w *lang.Language, settled string) string {
	if settled == "" {
		return ""
	}
	return w.T("ended")
}

// connectionsSettledWords says how a prompt ended, and nothing while it is open.
func connectionsSettledWords(w *lang.Language, settled string) string {
	switch settled {
	case "all_resolved":
		return w.T("Every row was answered.")
	case "continue":
		return w.T("The agent stopped waiting and used the connected servers.")
	case "deadline":
		return w.T("Time ran out, and the agent used the connected servers.")
	case "interrupt":
		return w.T("The reply was stopped.")
	}
	return settled
}
