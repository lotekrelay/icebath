package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	hooksv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// hooksView is the view for the profile's hooks: the shell commands, hook folders and webhooks that run on the agent's events, their
// approvals, and the events that can trigger them.
func hooksView() View {
	return View{
		Target: "hooks", Also: []string{"hook"}, Title: "Hooks", Group: GroupExtend,
		About:  "Shell commands, hook folders and webhooks that run on the agent's events",
		Words:  "shell scripts webhooks events approval automation folders allowlist",
		Render: func(open Open) m.Node { return hooksPage(open) },
	}
}

// The hooks view's tabs.
const (
	hooksTabOverview = "overview"
	hooksTabShell    = "shell"
	hooksTabFolders  = "folders"
	hooksTabWebhooks = "webhooks"
	hooksTabEvents   = "events"
)

// The settings the hooks view turns on and off, and the section they belong to.
const (
	hooksSection    = "hooks.shell"
	hooksAutoAccept = "hooks.shell.auto_accept"
	hooksFoldersOn  = "hooks.shell.folders"
)

// hooksHeld is the part of the listing the view keeps.
type hooksHeld struct {
	// list is the listing as last sent, nil until the first one came
	list *hooksv1.ListResponse
	// broken says why the stream is down while it opens again, and gone why it stopped for good
	broken, gone string
}

// hooksTabProps are the parts that each tab in the hooks view draws.
type hooksTabProps struct {
	// open is how the view was opened
	open Open
	// profile is the profile the view acts on, the window's profile when blank
	profile string
	// tab is the tab that shows, item the key for the item to choose on it, and move shows another tab with an item chosen
	tab, item string
	move      func(tab, item string)
	// held is the listing as last sent
	held hooksHeld
	// ready says the listing came at least once
	ready bool
}

// hooksAsk reads the argument the view opens with, word by word like /hooks: an optional @profile, then a verb and its item.
func hooksAsk(argument string) (profile, tab, item string) {
	rest := strings.TrimSpace(argument)
	if after, ok := strings.CutPrefix(rest, "@"); ok {
		profile, rest, _ = strings.Cut(after, " ")
	}
	words := strings.Fields(rest)
	tab = hooksTabOverview
	if len(words) == 0 {
		return profile, tab, ""
	}
	second := ""
	if len(words) > 1 {
		second = words[1]
	}
	switch strings.ToLower(words[0]) {
	case "events", "event":
		return profile, hooksTabEvents, second
	case "folders", "folder":
		return profile, hooksTabFolders, second
	case "webhook", "webhooks", "add-webhook":
		if len(words) > 2 {
			return profile, hooksTabWebhooks, words[2]
		}
		return profile, hooksTabWebhooks, ""
	case "list", "ls", "add", "edit", "remove", "rm", "allow", "approve", "revoke", "test", "check":
		return profile, hooksTabShell, ""
	}
	return profile, tab, ""
}

// hooksPage follows the profile's hooks and draws the tab the user is on.
var hooksPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	profile, asked, item := hooksAsk(open.Argument)
	place, setPlace := m.UseState(c, [2]string{asked, item})
	held, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(hooksHeld)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		var mu sync.Mutex
		state := hooksHeld{}
		publish := func(change func(*hooksHeld)) {
			mu.Lock()
			change(&state)
			snapshot := state
			mu.Unlock()
			if snapshot.list != nil || snapshot.gone != "" {
				each(snapshot)
			}
		}
		return client.FollowHooks(ctx, &hooksv1.ListRequest{Profile: profile}, func(list *hooksv1.ListResponse) {
			publish(func(s *hooksHeld) { s.list, s.broken = list, "" })
		}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
			switch ev.Kind {
			case icebath.FollowBroke:
				publish(func(s *hooksHeld) { s.broken = app.Say(ev.Err) })
			case icebath.FollowResumed:
				publish(func(s *hooksHeld) { s.broken = "" })
			case icebath.FollowEnded:
				if ev.Err != nil && ctx.Err() == nil {
					publish(func(s *hooksHeld) { s.gone = app.Say(ev.Err) })
				}
			}
		}}).Stop
	}, profile)
	p := hooksTabProps{open: open, profile: profile, tab: place[0], item: place[1], held: held, ready: ready,
		move: func(tab, item string) { setPlace([2]string{tab, item}) }}
	var body m.Node
	switch p.tab {
	case hooksTabShell:
		body = hooksShell(p)
	case hooksTabFolders:
		body = hooksFolders(p)
	case hooksTabWebhooks:
		body = hooksWebhooks(p)
	case hooksTabEvents:
		body = hooksEvents(p)
	default:
		body = hooksOverview(p)
	}
	return m.Box(m.Props{Key: p.tab, Style: kit.Fill()}, body)
})

// hooksFrame returns the hooks view's frame on the tab p shows, with that tab's actions.
func hooksFrame(w *lang.Language, p hooksTabProps, busy bool, actions []kit.Action) kit.PageProps {
	list := p.held.list
	note := ""
	switch {
	case p.held.gone != "":
		note = w.T("Updates stopped. %s", p.held.gone)
	case p.held.broken != "":
		note = w.T("Reconnecting. %s", p.held.broken)
	case list.GetPending() > 0:
		note = w.N(list.GetPending(), "%d waits for approval", "%d wait for approval", list.GetPending())
	case list.GetAcceptAll():
		note = w.T("Everything runs without approval")
	}
	if p.profile != "" {
		note = strings.TrimSpace(w.T("Profile %s", p.profile) + "  " + note)
	}
	return kit.PageProps{Title: w.T("Hooks"), Note: note, Busy: busy, Close: p.open.Close, Actions: actions, Tab: p.tab,
		OnTab: func(id string) { p.move(id, "") },
		Tabs: []kit.Tab{
			{ID: hooksTabOverview, Title: w.T("Overview"), Count: int(list.GetPending())},
			{ID: hooksTabShell, Title: w.T("Shell hooks"), Count: len(list.GetHooks())},
			{ID: hooksTabFolders, Title: w.T("Folders"), Count: len(list.GetFolders())},
			{ID: hooksTabWebhooks, Title: w.T("Webhooks"), Count: len(list.GetWebhooks())},
			{ID: hooksTabEvents, Title: w.T("Events")},
		}}
}

// hooksCommon returns the actions that every tab in the hooks view offers: approving everything that waits, and the settings.
func hooksCommon(w *lang.Language, nav kit.Nav, app *core.App, p hooksTabProps) []kit.Action {
	list := p.held.list
	return []kit.Action{
		{Key: "A", Title: w.T("approve all"), Main: list.GetPending() > 0, Off: off(list.GetPending() == 0, w.T("Nothing waits for approval.")),
			Run: func() { hooksAccept(nav, w, app, p.profile, list) }},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(hooksSection) }},
	}
}

// hooksOverview draws the overview tab: how many hooks, folders and webhooks the profile has, what waits for approval, whether
// approval is automatic and folders load, and the settings that hold hooks that never run.
var hooksOverview = m.Component(func(c *m.Ctx, p hooksTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	list := p.held.list
	actions := append([]kit.Action{
		{Key: "space", Title: hooksAutoWord(w, list.GetAcceptAll()), Run: func() {
			if list.GetAcceptAll() {
				hooksSet(run, app, w, p.profile, hooksAutoAccept, false)
				return
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Run every hook without approval?"), Danger: true, Action: w.T("Turn it on"), Close: close,
					About: w.T("Each hook and hook folder runs its command on the host without asking first, including any added or " +
						"changed later. Turn it on only for hooks you trust."),
					Run: func(ctx context.Context) error { return hooksSetNow(ctx, app, w, p.profile, hooksAutoAccept, true) }})
			})
		}},
		{Key: "F", Title: hooksFoldersWord(w, list.GetFoldersOn()), Run: func() {
			hooksSet(run, app, w, p.profile, hooksFoldersOn, !list.GetFoldersOn())
		}},
		{Key: "v", Title: w.T("check all"), Off: off(len(list.GetHooks()) == 0, w.T("There are no shell hooks to check.")),
			Run: func() { hooksCheck(nav, w, list, p.profile, "", "") }},
	}, hooksCommon(w, nav, app, p)...)
	var body m.Node
	switch {
	case !p.ready:
		body = kit.Empty(kit.EmptyProps{Loading: true})
	case list == nil:
		body = kit.Empty(kit.EmptyProps{Problem: p.held.gone})
	default:
		var waiting []string
		for _, hook := range list.GetHooks() {
			if hook.GetPending() || hook.GetApproval() == hooksv1.Approval_APPROVAL_CHANGED {
				waiting = append(waiting, hooksEventTitle(list, hook.GetEvent())+"  "+kit.OneLine(hook.GetCommand())+"  "+hook.GetState())
			}
		}
		for _, folder := range list.GetFolders() {
			if folder.GetPending() || folder.GetApproval() == hooksv1.Approval_APPROVAL_CHANGED {
				waiting = append(waiting, w.T("Folder %s", cmp.Or(folder.GetTitle(), folder.GetName()))+"  "+folder.GetState())
			}
		}
		var failing []string
		for _, hook := range list.GetHooks() {
			if hook.GetFailing() || !hook.GetRunnable() {
				failing = append(failing, hooksEventTitle(list, hook.GetEvent())+"  "+kit.OneLine(hook.GetCommand()))
			}
		}
		for _, folder := range list.GetFolders() {
			if folder.GetFailing() || folder.GetProblem() != "" {
				failing = append(failing, w.T("Folder %s", cmp.Or(folder.GetTitle(), folder.GetName())))
			}
		}
		auto, autoTone := w.T("Off. A new or changed hook waits for your approval."), core.ToneGood
		if list.GetAcceptAll() {
			auto, autoTone = w.T("On. Every hook runs without your approval."), core.ToneWarn
		}
		var roots []string
		for _, root := range list.GetRoots() {
			roots = append(roots, kit.Tilde(root))
		}
		ignored := ""
		if keys := list.GetIgnored(); len(keys) > 0 {
			ignored = w.T("Hooks under %s never run, because no shell hook runs on those events. Move them to an event that takes shell hooks.",
				w.List(keys...))
		}
		body = kit.Scroll("hooks-overview",
			kit.Heading(th, w.T("Hooks in this profile"), w.T("Commands, folders and webhooks that run when the agent does something, for example "+
				"before it calls a tool. A hook that runs a command waits for your approval before it first runs.")),
			kit.Facts([]kit.Fact{
				{Name: w.T("Shell hooks"), Value: w.Number(len(list.GetHooks()))},
				{Name: w.T("Hook folders"), Value: w.Number(len(list.GetFolders()))},
				{Name: w.T("Webhooks"), Value: w.Number(len(list.GetWebhooks()))},
				{Name: w.T("Waiting for approval"), Value: hooksCount(w, list.GetPending()), Tone: core.ToneWarn},
				{Name: w.T("Automatic approval"), Value: auto, Tone: autoTone},
				{Name: w.T("Hook folders load"), Value: w.OnOff(list.GetFoldersOn())},
			}),
			kit.Part(th, w.T("Never runs"), kit.Quiet(th, ignored)),
			kit.Part(th, w.T("Waiting for approval"), kit.Items(th, core.ToneWarn, waiting...)),
			kit.Part(th, w.T("Failing or cannot run"), kit.Items(th, core.ToneError, failing...)),
			kit.Part(th, w.T("Where hook folders are found"), kit.Items(th, core.ToneInfo, roots...)),
			kit.Buttons("hooks-overview-act", actions...),
		)
	}
	return kit.Page(hooksFrame(w, p, run.Busy, actions), body)
})

// hooksAccept asks whether to approve every hook and hook folder that waits, and approves them.
func hooksAccept(nav kit.Nav, w *lang.Language, app *core.App, profile string, list *hooksv1.ListResponse) {
	var waiting []string
	for _, hook := range list.GetHooks() {
		if hook.GetPending() {
			waiting = append(waiting, kit.OneLine(hook.GetCommand()))
		}
	}
	for _, folder := range list.GetFolders() {
		if folder.GetPending() {
			waiting = append(waiting, cmp.Or(folder.GetTitle(), folder.GetName()))
		}
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Approve everything that waits?"), Detail: w.List(waiting...), Action: w.T("Approve"),
			Close: close, About: w.T("Each runs its command on the host from now on. Approve only what you trust."),
			Run: func(ctx context.Context) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.AcceptResponse, error) {
					return hooksService(conn).Accept(ctx, &hooksv1.AcceptRequest{Profile: profile})
				})
				if err != nil {
					return err
				}
				said := answer.GetSaid()
				if answer.GetUnsaved() {
					said = strings.TrimSpace(said + " " + w.T("Some approvals last only until the server restarts, because the allowlist could not be written."))
				}
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Hooks"), Text: said, Key: "hooks"})
				return nil
			}})
	})
}

// hooksSet turns the setting key on or off in the background and tells the user when it fails.
func hooksSet(run kit.Run, app *core.App, w *lang.Language, profile, key string, on bool) {
	run.Do(w.T("Hooks"), func(ctx context.Context, _ core.Conn) error { return hooksSetNow(ctx, app, w, profile, key, on) })
}

// hooksSetNow turns the setting key on or off, and tells the user what the server noted about it.
func hooksSetNow(ctx context.Context, app *core.App, w *lang.Language, profile, key string, on bool) error {
	answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*configv1.SetResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Profile: profile, Key: key, Value: strconv.FormatBool(on)})
	})
	if err != nil {
		return err
	}
	said := ""
	switch {
	case key == hooksAutoAccept && on:
		said = w.T("Every hook runs without approval now.")
	case key == hooksAutoAccept:
		said = w.T("A new or changed hook waits for your approval again.")
	case on:
		said = w.T("Hook folders load now.")
	default:
		said = w.T("Hook folders no longer load.")
	}
	app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Hooks"), Text: strings.TrimSpace(said + " " + answer.GetNote()), Key: "hooks"})
	return nil
}

// hooksChanged tells the user what a change to hooks, hook folders or webhooks did, in the server's words.
func hooksChanged(app *core.App, w *lang.Language, answer *hooksv1.ChangeResponse) {
	said := answer.GetSaid()
	if answer.GetUnsaved() {
		said = strings.TrimSpace(said + " " + w.T("The approval lasts only until the server restarts, because the allowlist could not be written."))
	}
	if answer.GetRuns() {
		said = strings.TrimSpace(said + " " + w.T("It still runs, because automatic approval is on."))
	}
	if said != "" {
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Hooks"), Text: said, Key: "hooks"})
	}
}

// hooksChange runs one change to hooks in the background, and tells the user what it did or why it failed.
func hooksChange(run kit.Run, app *core.App, w *lang.Language,
	fn func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.ChangeResponse, error)) {
	run.Do(w.T("Hooks"), func(ctx context.Context, conn core.Conn) error {
		answer, err := fn(ctx, hooksService(conn))
		if err == nil {
			hooksChanged(app, w, answer)
		}
		return err
	})
}

// hooksCheck checks one shell hook, or every shell hook when event and command are blank, and shows the findings. list is the listing
// with the events' titles.
func hooksCheck(nav kit.Nav, w *lang.Language, list *hooksv1.ListResponse, profile, event, command string) {
	nav.Ask(func(close func()) m.Node {
		return kit.Task(kit.TaskProps{Title: w.T("Checking hooks"), Close: close,
			Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
				answer, err := hooksService(conn).Check(ctx, &hooksv1.CheckRequest{Profile: profile, Event: event, Command: command,
					RequestId: uuid.NewString()})
				if err != nil {
					return "", err
				}
				checks := answer.GetChecks()
				if len(checks) == 0 {
					return w.T("There are no shell hooks to check."), nil
				}
				problems := int32(0)
				for n, check := range checks {
					problems += check.GetProblems()
					if n > 0 {
						tell("")
					}
					for _, line := range hooksCheckLines(w, list, check) {
						tell(line)
					}
				}
				if problems > 0 {
					return "", errors.New(w.N(problems, "Found %d problem. Fix it before relying on these hooks.",
						"Found %d problems. Fix them before relying on these hooks.", problems))
				}
				return w.N(len(checks), "Checked %d hook. It passed.", "Checked %d hooks. All passed.", len(checks)), nil
			}})
	})
}

// hooksCheckLines says what checking one hook found, a line for each finding, with its event by its title in list.
func hooksCheckLines(w *lang.Language, list *hooksv1.ListResponse, check *hooksv1.Checked) []string {
	lines := []string{check.GetCommand() + "  " + w.T("on %s", hooksEventTitle(list, check.GetEvent()))}
	if check.GetRunnable() {
		lines = append(lines, "  "+w.T("Its command can start."))
	} else {
		lines = append(lines, "  "+kit.OneLine(check.GetUnrunnable()))
	}
	switch {
	case check.GetAllowed() && !check.GetListed():
		lines = append(lines, "  "+w.T("Approved by automatic approval or until the server restarts."))
	case check.GetAllowed():
		lines = append(lines, "  "+hooksApproved(w, mcpWhen(check.GetApprovedAt())))
	default:
		lines = append(lines, "  "+w.T("Not approved, so it does not run."))
	}
	switch {
	case check.GetCompared() && check.GetChanged():
		lines = append(lines, "  "+w.T("The script changed after it was approved. Review the change, then approve it again."))
	case check.GetCompared():
		lines = append(lines, "  "+w.T("The script is unchanged since it was approved."))
	}
	run := check.GetRun()
	switch {
	case !check.GetAllowed():
		lines = append(lines, "  "+w.T("Its output was not checked, because it is not approved."))
	case run == nil:
	case run.GetTimedOut():
		lines = append(lines, "  "+w.T("It timed out after %s, with a limit of %s.", kit.Took(run.GetTook().AsDuration()),
			kit.Took(time.Duration(check.GetTimeout())*time.Second)))
	case run.GetError() != "":
		lines = append(lines, "  "+w.T("It did not start. %s", kit.OneLine(run.GetError())))
	case check.GetOutput() == "empty":
		lines = append(lines, "  "+w.T("It printed nothing, so it only observes.")+" "+hooksEnded(w, run))
	case check.GetOutput() == "json":
		lines = append(lines, "  "+w.T("It printed valid JSON.")+" "+hooksEnded(w, run))
	default:
		lines = append(lines, "  "+w.T("Its output is not valid JSON.")+" "+hooksEnded(w, run))
		if out := strings.TrimSpace(run.GetStdout()); out != "" {
			lines = append(lines, "  "+w.T("Output: %s", kit.OneLine(out)))
		}
	}
	return lines
}

// hooksTestProps are the parts of a hooks test.
type hooksTestProps struct {
	// title says what runs
	title string
	// run runs the test
	run func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.TestResponse, error)
}

// hooksTest runs hooks against a sample event in a task, and shows what each did.
func hooksTest(nav kit.Nav, w *lang.Language, t hooksTestProps) {
	nav.Ask(func(close func()) m.Node {
		return kit.Task(kit.TaskProps{Title: t.title, Close: close,
			Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
				answer, err := t.run(ctx, hooksService(conn))
				if err != nil {
					return "", err
				}
				runs := answer.GetRuns()
				if len(runs) == 0 {
					return w.T("No hook runs on that event."), nil
				}
				failed := 0
				for n, each := range runs {
					head := each.GetCommand()
					if tool := each.GetTool(); tool != "" {
						head += "  " + w.T("with the tool %s", tool)
					}
					if n > 0 {
						tell("")
					}
					tell(head)
					if skipped := each.GetSkipped(); skipped != "" {
						tell("  " + w.T("Skipped. %s", skipped))
						continue
					}
					run := each.GetRun()
					if run.GetError() != "" || run.GetTimedOut() || !run.GetExited() || run.GetExitCode() != 0 {
						failed++
					}
					for _, line := range hooksRunLines(w, run) {
						tell("  " + line)
					}
				}
				if failed > 0 {
					return "", errors.New(w.N(failed, "%d hook did not succeed.", "%d hooks did not succeed.", failed))
				}
				return w.N(len(runs), "Ran %d hook on a sample event.", "Ran %d hooks on a sample event.", len(runs)), nil
			}})
	})
}

// hooksRunLines says how one hook run went: how it ended, what it printed, and what icebath read from it.
func hooksRunLines(w *lang.Language, run *hooksv1.Run) []string {
	lines := []string{hooksEnded(w, run)}
	if run.GetTruncated() {
		lines = append(lines, w.T("Its output was cut at 1 MB."))
	}
	for _, stream := range []struct{ name, text string }{{w.T("Output"), run.GetStdout()}, {w.T("Errors"), run.GetStderr()}} {
		if text := strings.TrimRight(stream.text, "\n"); strings.TrimSpace(text) != "" {
			lines = append(lines, stream.name+":")
			for line := range strings.Lines(text) {
				lines = append(lines, "  "+strings.TrimRight(line, "\r\n"))
			}
		}
	}
	if directive := run.GetDirective(); directive != "" {
		lines = append(lines, w.T("icebath read the directive %s.", directive))
	} else {
		lines = append(lines, w.T("icebath ignores its output, so it has no effect."))
	}
	return lines
}

// hooksEnded says how a hook run ended and how long it took.
func hooksEnded(w *lang.Language, run *hooksv1.Run) string {
	took := kit.Took(run.GetTook().AsDuration())
	switch {
	case run.GetError() != "":
		return w.T("It did not start. %s", kit.OneLine(run.GetError()))
	case run.GetTimedOut():
		return w.T("It timed out after %s.", took)
	case !run.GetExited():
		return w.T("It stopped after %s with no exit code.", took)
	case run.GetExitCode() != 0:
		return w.T("It exited with code %d after %s.", run.GetExitCode(), took)
	}
	return w.T("It succeeded in %s.", took)
}

// hooksLastFacts are the facts about a hook's or a hook folder's recent runs.
func hooksLastFacts(w *lang.Language, last *hooksv1.LastRun) []kit.Fact {
	if last == nil {
		return []kit.Fact{{Name: w.T("Last run"), Value: w.T("It has not run yet.")}}
	}
	outcome := last.GetOutcome()
	tone := core.ToneGood
	switch outcome {
	case "ok":
		outcome = w.T("Worked")
	case "failed":
		outcome, tone = w.T("Failed"), core.ToneError
	case "timed_out":
		outcome, tone = w.T("Timed out"), core.ToneError
	}
	at := mcpWhen(last.GetAt())
	ran := outcome
	if !at.IsZero() {
		ran = strings.TrimSpace(outcome + "  " + kit.Since(w, at) + "  " + kit.Took(last.GetTook().AsDuration()))
	}
	return []kit.Fact{
		{Name: w.T("Last run"), Value: ran, Tone: tone},
		{Name: w.As("noun", "Runs"), Value: w.Number(last.GetRuns())},
		{Name: w.T("Failed in a row"), Value: hooksCount(w, last.GetFailures()), Tone: core.ToneError},
		{Name: w.T("Timed out in a row"), Value: hooksCount(w, last.GetLates()), Tone: core.ToneError},
		{Name: w.T("Last failure"), Value: strings.TrimSpace(last.GetFailure() + "  " + kit.Since(w, mcpWhen(last.GetFailedAt()))),
			Tone: core.ToneError},
	}
}

// hooksApprovalTone is the tone that a hook's or a hook folder's approval gives its mark.
func hooksApprovalTone(approval hooksv1.Approval, failing bool) core.Tone {
	switch {
	case failing || approval == hooksv1.Approval_APPROVAL_UNREADABLE:
		return core.ToneError
	case approval == hooksv1.Approval_APPROVAL_NOT_ALLOWED || approval == hooksv1.Approval_APPROVAL_CHANGED:
		return core.ToneWarn
	case approval == hooksv1.Approval_APPROVAL_ALLOWED || approval == hooksv1.Approval_APPROVAL_AUTOMATIC:
		return core.ToneGood
	}
	return core.ToneInfo
}

// hooksApprovalBadge is a short word for a hook's or a hook folder's approval.
func hooksApprovalBadge(w *lang.Language, approval hooksv1.Approval) string {
	switch approval {
	case hooksv1.Approval_APPROVAL_ALLOWED:
		return w.T("approved")
	case hooksv1.Approval_APPROVAL_NOT_ALLOWED:
		return w.T("waiting")
	case hooksv1.Approval_APPROVAL_CHANGED:
		return w.T("changed")
	case hooksv1.Approval_APPROVAL_AUTOMATIC:
		return w.As("state", "automatic")
	case hooksv1.Approval_APPROVAL_OFF:
		return w.T("off")
	case hooksv1.Approval_APPROVAL_UNREADABLE:
		return w.T("unreadable")
	}
	return ""
}

// hooksEventTitle returns the title of event in the listing, or its name.
func hooksEventTitle(list *hooksv1.ListResponse, event string) string {
	for _, point := range list.GetDescribed() {
		if point.GetName() == event && point.GetTitle() != "" && point.GetTitle() != event {
			return point.GetTitle()
		}
	}
	return event
}

// hooksEventTitles returns the titles of events in the listing, each event by its name when the listing has no title for it.
func hooksEventTitles(list *hooksv1.ListResponse, events []string) []string {
	titles := make([]string, 0, len(events))
	for _, event := range events {
		titles = append(titles, hooksEventTitle(list, event))
	}
	return titles
}

// hooksPoint returns the description of event, or nil when the listing has no description of it.
func hooksPoint(list *hooksv1.ListResponse, event string) *hooksv1.Point {
	at := slices.IndexFunc(list.GetDescribed(), func(point *hooksv1.Point) bool { return point.GetName() == event })
	if at < 0 {
		return nil
	}
	return list.GetDescribed()[at]
}

// hooksEventOptions returns the events for shell hooks as choices, by group.
func hooksEventOptions(w *lang.Language, list *hooksv1.ListResponse) []kit.Option {
	options := make([]kit.Option, 0, len(list.GetEvents()))
	for _, event := range list.GetEvents() {
		point := hooksPoint(list, event)
		badge := ""
		switch {
		case point.GetBlocking():
			badge = w.T("can block")
		case point.GetTool():
			badge = w.T("per tool")
		}
		options = append(options, kit.Option{Value: event, Title: cmp.Or(point.GetTitle(), event), About: kit.OneLine(point.GetAbout()),
			Group: cmp.Or(point.GetGroup(), w.T("Other events")), Badge: badge})
	}
	return options
}

// hooksApproved says that something is approved, with the time of the approval when the server knows it.
func hooksApproved(w *lang.Language, at time.Time) string {
	if at.IsZero() {
		return w.T("Approved.")
	}
	return w.T("Approved %s.", w.When(at))
}

// hooksCount says a count, and nothing when the count is zero.
func hooksCount(w *lang.Language, n int32) string {
	if n <= 0 {
		return ""
	}
	return w.Number(n)
}

// hooksSeconds writes a timeout for a form, and nothing when the timeout is the default.
func hooksSeconds(seconds int32) string {
	if seconds <= 0 {
		return ""
	}
	return strconv.Itoa(int(seconds))
}

// hooksParseSeconds reads a timeout a user typed in whole seconds or as a length such as 1m30s. A blank timeout is zero.
func hooksParseSeconds(w *lang.Language, typed string) (int32, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return 0, nil
	}
	if n, err := strconv.Atoi(typed); err == nil && n >= 0 {
		return int32(n), nil
	}
	if d, err := time.ParseDuration(typed); err == nil && d >= 0 {
		return int32(d / time.Second), nil
	}
	return 0, errors.New(w.T("Give the timeout as a whole number of seconds, such as 30."))
}

// hooksAutoWord is the title of the action that turns automatic approval on or off, by whether it is on.
func hooksAutoWord(w *lang.Language, on bool) string {
	if on {
		return w.T("ask before running")
	}
	return w.T("approve automatically")
}

// hooksFoldersWord is the title of the action that turns hook folders on or off, by whether they load.
func hooksFoldersWord(w *lang.Language, on bool) string {
	if on {
		return w.T("turn folders off")
	}
	return w.T("turn folders on")
}

// hooksService returns the hooks service at conn.
func hooksService(conn core.Conn) hooksv1connect.HooksServiceClient {
	return hooksv1connect.NewHooksServiceClient(conn)
}
