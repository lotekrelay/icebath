package extensions

import (
	"cmp"
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// marks say how serious the server calls a standing.
var marks = map[extensionsv1.Severity]ui.State{extensionsv1.Severity_SEVERITY_FINE: ui.Good, extensionsv1.Severity_SEVERITY_IDLE: ui.Off,
	extensionsv1.Severity_SEVERITY_HEED: ui.Attention, extensionsv1.Severity_SEVERITY_BROKEN: ui.Failed}

// turning turns an extension on or off.
type turning struct {
	name string
	on   bool
}

// removal takes an extension away, with what it stored when all is set.
type removal struct {
	name string
	all  bool
}

// open is which dialog is open, and what it is about.
type open struct{ dialog, name string }

// installed lists the extensions of the profile, those that need the person first.
var installed = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	nav, tell := state.Use(c, shell.Current), kit.UseTell(c)
	dialog, show := state.UseState(c, open{})
	shut := func() { show(open{}) }
	now := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*extensionsv1.ListResponse), opts icebath.FollowOptions) error {
		return w.FollowExtensions(ctx, icebath.ListFollow{Pause: opts.Pause, PauseMost: opts.PauseMost, Events: opts.Events}, emit)
	})
	turn := link.Do(c, link.Act[turning]{Name: "Turn an extension on or off", Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
		done, err := extensionsv1connect.NewExtensionServiceClient(conn).Turn(ctx, &extensionsv1.TurnRequest{Name: t.name, On: t.on})
		if !t.on {
			return link.Did(kit.Plain(t.name) + " is off."), err
		}
		return activated(kit.Plain(t.name)+" is on.", done.GetActivation()), err
	}})
	restart := link.Do(c, link.Act[string]{Name: "Restart an extension", Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		_, err := extensionsv1connect.NewExtensionServiceClient(conn).Restart(ctx, &extensionsv1.RestartRequest{Name: name})
		return link.Did(kit.Plain(name) + " runs again."), err
	}})
	verify := link.Do(c, link.Act[string]{Name: "Verify an extension", Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		done, err := extensionsv1connect.NewExtensionServiceClient(conn).Verify(ctx, &extensionsv1.VerifyRequest{Name: name})
		return link.Judge(done.GetOk(), kit.Plain(cmp.Or(done.GetReason(), "The files of "+name+" are the ones that were installed.")), ""), err
	}})
	remove := link.Do(c, link.Act[removal]{Name: "Remove an extension", Inline: true, Call: func(ctx context.Context, conn link.Conn, r removal) (link.Outcome, error) {
		_, err := extensionsv1connect.NewExtensionServiceClient(conn).Remove(ctx, &extensionsv1.RemoveRequest{Name: r.name, Purge: r.all})
		return link.Did(kit.Plain(r.name) + " is removed."), err
	}})
	check := link.Do(c, link.Act[struct{}]{Name: "Check for updates", Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := extensionsv1connect.NewExtensionServiceClient(conn).CheckUpdates(ctx, &extensionsv1.CheckUpdatesRequest{})
		return checked(done), err
	}})

	all, ready := now.Value()
	aim := kit.UseAim(c, v, ready, func(said string) (string, string) {
		words := strings.Fields(said)
		if len(words) == 2 && words[0] == "install" && v.Target == "extensions" {
			show(open{"install", words[1]})
			return "", ""
		}
		for _, e := range all.GetExtensions() {
			if slices.Contains(words, e.GetName()) {
				return e.GetName(), kit.Plain(e.GetTitle())
			}
		}
		return "", ""
	})
	page := []ui.Command{ui.Can("Install", "i", func() { show(open{dialog: "install"}) }), ui.Do("Check for updates", "c", check, struct{}{}),
		ui.Can("Update all", "a", func() { show(open{dialog: "updates"}) }), ui.UseInBrowser(c, "Catalog and packs", "w", "extensions", "")}
	ui.UseCommands(c, page...) // The buttons on top show before the list arrived, so their keys work then too.
	var safe element.Node
	if all.GetSafe() {
		safe = ui.Status(ui.Attention, "The profile runs in safe mode, so no extension loads.")
	}
	list := ui.Show(now, func(all *extensionsv1.ListResponse) element.Node {
		return ui.Browse(ui.Browser[*extensionsv1.Extension]{Label: "Extensions", Items: sorted(all.GetExtensions()), Key: (*extensionsv1.Extension).GetName, Row: row,
			Text:   func(e *extensionsv1.Extension) string { return e.GetName() + " " + strings.Join(e.GetTags(), " ") },
			Detail: func(e *extensionsv1.Extension) element.Node { return detail(e).Key(e.GetName()) },
			Commands: func(e *extensionsv1.Extension) []ui.Command {
				return commands(e, desk{turn: turn, restart: restart, verify: verify, show: func(dialog string) { show(open{dialog, e.GetName()}) }, settings: nav.Setting})
			},
			Empty: ui.Empty("No extensions", "An extension adds tools, commands, widgets or services to icebath.", page[0])})
	})
	var shown element.Node
	at := slices.IndexFunc(all.GetExtensions(), func(e *extensionsv1.Extension) bool { return e.GetName() == dialog.name })
	switch {
	case dialog.dialog == "install":
		shown = source(sourceProps{all: all.GetExtensions(), from: dialog.name, shut: shut, made: aim})
	case dialog.dialog == "update":
		shown = kit.Reading("Update "+dialog.name, shut, reviewing(reviewProps{all: all.GetExtensions(), update: true, name: dialog.name, shut: shut, made: aim}))
	case dialog.dialog == "updates":
		shown = kit.Reading("Update every extension", shut, updates(updatesProps{all: all.GetExtensions(), shut: shut, review: func(name string) { show(open{"update", name}) }}))
	case dialog.dialog == "remove" && at >= 0:
		shown = removing(all.GetExtensions()[at], shut, remove, tell)
	case dialog.dialog == "values" && at >= 0:
		shown = values(valuesProps{all.GetExtensions()[at], shut})
	}
	return element.Fragment(ui.Page([]element.Node{ui.Buttons(false, page...)}, safe, list), shown)
})

// sorted puts what does not run first, then what needs a look, then the rest in the server's order.
func sorted(all []*extensionsv1.Extension) []*extensionsv1.Extension {
	order := map[extensionsv1.Severity]int{extensionsv1.Severity_SEVERITY_BROKEN: -2, extensionsv1.Severity_SEVERITY_HEED: -1}
	return slices.SortedStableFunc(slices.Values(all), func(a, b *extensionsv1.Extension) int { return order[a.GetSeverity()] - order[b.GetSeverity()] })
}

// trouble is why an extension does not run as it should, in the server's words.
func trouble(e *extensionsv1.Extension) string {
	switch {
	case e.GetProblem() != "":
		return kit.Plain(e.GetProblem())
	case e.GetStanding() == extensionsv1.Standing_STANDING_FAILED:
		return kit.Plain(cmp.Or(e.GetFailed(), "It stopped without a word."))
	case e.GetStanding() == extensionsv1.Standing_STANDING_NEEDS_VALUES:
		return "It needs a value for " + kit.Plain(strings.Join(e.GetMissing(), ", "))
	}
	return ""
}

func row(e *extensionsv1.Extension) ui.Row {
	return ui.Row{State: marks[e.GetSeverity()], Name: kit.Plain(cmp.Or(e.GetTitle(), e.GetName())), About: cmp.Or(trouble(e), kit.Plain(e.GetDescription())), Status: e.GetStandingLabel()}
}

// desk is what the commands of an extension work with.
type desk struct {
	turn            link.Doing[turning, struct{}]
	restart, verify link.Doing[string, struct{}]
	show            func(dialog string)
	settings        func(key string) bool
}

// commands is what can be done with an extension, what its standing calls for first.
func commands(e *extensionsv1.Extension, d desk) []ui.Command {
	name := e.GetName()
	label := "Turn off"
	if !e.GetOn() {
		label = "Turn on"
	}
	turn, again := ui.Do(label, "t", d.turn, turning{name, !e.GetOn()}), ui.Do("Restart", "r", d.restart, name)
	update, give := ui.Can("Review the update", "u", func() { d.show("update") }), ui.Can("Give its values", "e", func() { d.show("values") })
	var all []ui.Command
	code := e.GetRuntime() != "" && e.GetOn() && e.GetProblem() == ""
	switch e.GetStanding() {
	case extensionsv1.Standing_STANDING_FAILED:
		all = append(all, again, turn)
	case extensionsv1.Standing_STANDING_NEEDS_VALUES:
		all = append(all, give, turn)
	case extensionsv1.Standing_STANDING_OUTDATED:
		all = append(all, update, turn)
	default:
		all = append(all, turn)
	}
	has := func(k ui.Command) bool {
		return slices.ContainsFunc(all, func(o ui.Command) bool { return o.Label == k.Label })
	}
	if code && !has(again) {
		all = append(all, again)
	}
	if len(e.GetMissing()) > 0 && !has(give) {
		all = append(all, give)
	}
	if !has(update) {
		update.Label = "Fetch again"
		if e.GetUpdate() != nil {
			update.Label = "Review the update"
		}
		all = append(all, update)
	}
	if e.GetSettings() != "" {
		all = append(all, ui.Can("Its settings", "g", func() { d.settings(e.GetSettings()) }))
	}
	return append(all, ui.Do("Verify", "v", d.verify, name), ui.Can("Remove", "x", func() { d.show("remove") }))
}

// activated is the outcome of turning an extension on: what it brings now, or why it did not load. A failure to load comes inside an answer
// that worked.
func activated(said string, a *extensionsv1.Activation) link.Outcome {
	if a.GetFailed() != "" {
		return link.Outcome{Tone: link.Broke, Said: "It did not load. " + kit.Plain(a.GetFailed()), Next: "Correct what it says, then restart the extension."}
	}
	out := link.Did(said)
	var lines []string
	add := func(label string, names []string) {
		if len(names) > 0 {
			lines = append(lines, label+": "+kit.Plain(strings.Join(names, ", ")))
		}
	}
	add("Commands", a.GetCommands())
	add("Hooks", a.GetHooks())
	add("Chat apps", a.GetApps())
	add("Languages", a.GetLocales())
	add("Skills", a.GetSkills())
	add("Tools, from the next reply on", a.GetTools())
	for _, s := range a.GetServers() {
		if !s.GetConnected() {
			out.Tone = link.Warned
			lines = append(lines, "MCP server "+kit.Plain(s.GetName()+" did not connect: "+s.GetError()))
		} else {
			lines = append(lines, "MCP server "+kit.Plain(s.GetName())+" is connected")
		}
	}
	out.Detail = strings.Join(lines, "\n")
	return out
}

func checked(r *extensionsv1.CheckUpdatesResponse) link.Outcome {
	names := make([]string, len(r.GetUpdates()))
	for i, u := range r.GetUpdates() {
		names[i] = kit.Plain(u.GetName())
	}
	out := link.Did("Every extension that could be checked is up to date.")
	if len(names) > 0 {
		out.Said = "Updates are ready for " + strings.Join(names, ", ") + "."
	}
	if r.GetError() != "" {
		out.Tone, out.Detail = link.Warned, "The catalog could not be read: "+kit.Plain(r.GetError())
	}
	return out
}

// detail shows an extension: why it does not run, what it is and may do, and its sign-ins.
var detail = component.New(func(c *state.Ctx, e *extensionsv1.Extension) element.Node {
	words, l := link.Words(c), state.Use(c, link.Current)
	var why, home element.Node
	if said := trouble(e); said != "" {
		why = ui.Status(marks[e.GetSeverity()], said)
	}
	if e.GetHomepage() != "" {
		home = ui.Buttons(false, ui.Can("Open its site ↗", "h", func() { l.Follow(e.GetHomepage()) }))
	}
	return kit.Stack(why, component.Text(kit.Plain(e.GetDescription()), ui.Prose), signIns(e.GetName()), ui.Sheet(facts(words, e)...), home)
})

func facts(words *lang.Language, e *extensionsv1.Extension) []ui.Fact {
	var f kit.Facts
	f.Add("Version", e.GetVersion())
	if u := e.GetUpdate(); u != nil {
		f.Mark(ui.Attention, "Update", moved(e.GetSource(), e.GetVersion(), "", u.GetFrom(), u.GetTo()), "Checked "+kit.Away(words, u.GetChecked()))
	}
	runs := map[string]string{"program": "As a program with your permissions", "wasm": "In a sandbox inside icebath", "": "It has no code of its own"}[e.GetRuntime()]
	if e.GetRunning() {
		runs += ", running now"
	}
	f.Add("Runs", runs)
	for _, a := range e.GetAdds() {
		names := slices.Clone(a.GetNames())
		if a.GetSlash() {
			for i := range names {
				names[i] = "/" + names[i]
			}
		}
		f.Add("Adds: "+a.GetNoun(), strings.Join(names, ", "))
	}
	for i, grant := range e.GetGrants() {
		label := ""
		if i == 0 {
			label = "It may"
		}
		f.Add(label, grant)
	}
	f.Mark(ui.Attention, "Values it lacks", strings.Join(e.GetMissing(), ", "))
	f.Add("From", strings.TrimSpace(e.GetUrl()+" "+e.GetRef()), short(e.GetCommit()))
	f.Add("Author", e.GetAuthor())
	f.Add("License", e.GetLicense())
	f.Add("Goes with", strings.Join(e.GetWorks(), ", "))
	f.Add("In packs", strings.Join(e.GetPacks(), ", "))
	f.Add("Installed", kit.At(words, e.GetInstalled()))
	f.Add("Updated", kit.At(words, e.GetUpdated()))
	return f
}

// short is the start of a commit or a digest, which is enough to tell two apart.
func short(id string) string {
	if len(id) > 20 && !strings.ContainsAny(id, " .") {
		return id[:12]
	}
	return id
}

// signIns shows each account an extension uses, with its sign-in. It shows nothing for an extension without one.
var signIns = component.New(func(c *state.Ctx, name string) element.Node {
	words := link.Words(c)
	at, choose := state.UseState(c, icebath.SignInSubject{})
	all := signin.List(c, "", icebath.SignInExtension)
	out := signin.UseSignOut(c, "", kit.Plain(name), all.Reload)
	renew := signin.UseRenew(c, "", all.Reload)
	if all.Err() != nil {
		return ui.Show(all, func([]*signinv1.SignIn) element.Node { return nil })
	}
	listed, _ := all.Value()
	var parts []element.Node
	var keys []ui.Command
	for _, s := range listed {
		if !strings.HasPrefix(s.GetSubject().GetName(), name+":") {
			continue
		}
		subject := icebath.SignInSubject{Kind: s.GetSubject().GetKind(), Name: s.GetSubject().GetName(), Account: s.GetSubject().GetAccount()}
		first := "s"
		if len(parts) > 0 {
			first = ""
		}
		var do []ui.Command
		if mark, _ := signin.State(s); mark != ui.Good {
			enter := ui.Can("Sign in", first, func() { choose(subject) })
			enter.Disabled = s.GetUnready() != "" // The facts say what has to be there first.
			do = append(do, enter)
		} else if s.GetRenews() {
			do = append(do, ui.Do("Renew", "", renew, subject))
		}
		if s.GetSignsOut() && s.GetState() != signinv1.State_STATE_SIGNED_OUT {
			do = append(do, ui.Do("Sign out", "", out, subject))
		}
		keys = append(keys, do...)
		parts = append(parts, component.Col(component.Props{Key: subject.Name}, ui.Heading(kit.Plain(s.GetTitle())), ui.Sheet(signin.Facts(words, s)...), ui.Buttons(false, do...)))
	}
	ui.UseCommands(c, keys...)
	if at != (icebath.SignInSubject{}) {
		parts = append(parts, signin.Dialog(signin.DialogProps{Title: "Sign in for " + kit.Plain(name), Close: func() { choose(icebath.SignInSubject{}) },
			Props: signin.Props{Subject: at, Done: func(*icebath.SignedIn) { all.Reload() }}}))
	}
	if len(parts) == 0 {
		return nil
	}
	return kit.Stack(parts...)
})

// removing asks what goes with an extension, in a dialog whose first answer keeps what it stored.
func removing(e *extensionsv1.Extension, shut func(), remove link.Doing[removal, struct{}], tell func(string, link.Outcome)) element.Node {
	return kit.Ask(kit.AskProps[bool]{Title: "Remove " + kit.Plain(cmp.Or(e.GetTitle(), e.GetName())) + "?", About: "It stops now, and what it added goes with it. The conversations it took part in stay.",
		Yes: "Remove", Danger: true, Shut: shut,
		Fields: func(v state.Binding[bool]) element.Node {
			return kit.Tick("Delete its data and settings too", "What it stored on the server and what you set for it cannot be brought back.", v)
		},
		Send: func(ctx context.Context, all bool) error {
			if err := remove.Submit(ctx, removal{e.GetName(), all}); err != nil {
				return err
			}
			tell("Remove an extension", link.Did(kit.Plain(e.GetName())+" is removed."))
			return nil
		}})
}

type valuesProps struct {
	of   *extensionsv1.Extension
	shut func()
}

// values takes the values an extension lacks. The server keeps them with the profile's keys.
var values = component.New(func(c *state.Ctx, p valuesProps) element.Node {
	save := link.Do(c, link.Act[*map[string]string]{Name: "Give an extension its values", Inline: true, Call: func(ctx context.Context, conn link.Conn, given *map[string]string) (link.Outcome, error) {
		for _, name := range p.of.GetMissing() {
			if value := strings.TrimSpace((*given)[name]); value != "" {
				quoted, err := quote(value)
				if err != nil {
					return link.Outcome{}, err
				}
				if _, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: name, Value: quoted, Consented: link.Consented(ctx)}); err != nil {
					return link.Outcome{}, err
				}
			}
		}
		return link.Outcome{}, nil
	}})
	needs := make([]*extensionsv1.Need, len(p.of.GetMissing()))
	for i, name := range p.of.GetMissing() {
		needs[i] = &extensionsv1.Need{Name: name, Secret: true}
	}
	return kit.Ask(kit.AskProps[map[string]string]{Title: "Values for " + kit.Plain(p.of.GetTitle()), About: "The server keeps them with the profile's keys.", Yes: "Save", Start: map[string]string{}, Shut: p.shut,
		Fields: func(v state.Binding[map[string]string]) element.Node { return fields(needs, v, true) },
		Send:   func(ctx context.Context, given map[string]string) error { return save.Submit(ctx, &given) }})
})

// fields asks for the value of each variable an extension needs. The first one takes the keyboard when first is set.
func fields(needs []*extensionsv1.Need, v state.Binding[map[string]string], first bool) element.Node {
	rows := make([]element.Node, len(needs))
	for i, n := range needs {
		hint := kit.Plain(strings.TrimSpace(n.GetDescription() + " " + n.GetUrl()))
		rows[i] = kit.Entry{Label: kit.Plain(n.GetName()), Hint: hint, First: first && i == 0, Secret: n.GetSecret()}.In(state.Bind(v.Get()[n.GetName()], func(text string) {
			v.Update(func(all map[string]string) map[string]string {
				next := map[string]string{n.GetName(): text}
				for name, value := range all {
					if name != n.GetName() {
						next[name] = value
					}
				}
				return next
			})
		}))
	}
	return component.Col(component.Props{Gap: 1}, rows...)
}
