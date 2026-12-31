package extensions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// quote writes text as a YAML value on one line that stays text.
func quote(text string) (string, error) {
	quoted, err := json.Marshal(text)
	return string(quoted), err
}

type sourceProps struct {
	all  []*extensionsv1.Extension
	from string // What was asked for, which is fetched at once.
	shut func()
	made func(name string)
}

// source asks where an extension comes from, and then shows its review.
var source = component.New(func(c *state.Ctx, p sourceProps) element.Node {
	from, write := state.UseState(c, p.from)
	ref, writeRef := state.UseState(c, "")
	asked, ask := state.UseState(c, p.from != "")
	send := func() {
		if strings.TrimSpace(from) != "" {
			ask(true)
		}
	}
	if asked {
		return kit.Reading("Install an extension", p.shut, reviewing(reviewProps{all: p.all, name: strings.TrimSpace(from), ref: strings.TrimSpace(ref), shut: p.shut, made: p.made, back: func() { ask(false) }}))
	}
	yes := ui.Can("Fetch and review", "", send)
	yes.Disabled = strings.TrimSpace(from) == ""
	return kit.Reading("Install an extension", p.shut, component.Col(component.Props{Gap: 1},
		ui.Quiet("The server fetches the extension and scans it. You read what it may do before anything is installed.", ui.Prose),
		component.Input(component.InputProps{Label: "Where it is", AutoFocus: true, Hint: "A name in the catalog, owner/repository, a git address, or a folder on the server's computer.",
			Value: state.Bind(from, write), OnSubmit: func(string) { send() }}),
		component.Input(component.InputProps{Label: "Branch, tag or commit", Hint: "Leave it empty for the newest.", Value: state.Bind(ref, writeRef), OnSubmit: func(string) { send() }}),
		ui.Buttons(true, yes)))
})

type reviewProps struct {
	update bool   // It is for an extension that is installed.
	name   string // The extension, or where a new one comes from.
	ref    string
	all    []*extensionsv1.Extension // Those that are installed, to tell what a new version of one may do that it could not.
	shut   func()
	made   func(name string) // It is installed.
	back   func()            // Goes back to where it comes from. Nil for an update.
}

// installing is a review the person agreed to.
type installing struct {
	token  string
	anyway bool
}

// reviewing fetches an extension, shows all of what it may do and what the scan says, and installs it once the person read that and agreed.
// Leaving it discards the review.
var reviewing = component.New(func(c *state.Ctx, p reviewProps) element.Node {
	given := state.UseBinding(c, state.Default(map[string]string{}))
	review, keep := state.UseState[*extensionsv1.Review](c, nil)
	tell, taken := kit.UseTell(c), state.UseRef(c, false) // The server took the review, so leaving no longer discards it.
	fetch := link.Do(c, link.Act[struct{}]{Name: "Fetch an extension", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		extensions := extensionsv1connect.NewExtensionServiceClient(conn)
		var r *extensionsv1.Review
		var err error
		if p.update {
			r, err = extensions.Update(ctx, &extensionsv1.UpdateRequest{Name: p.name})
		} else {
			r, err = extensions.Inspect(ctx, &extensionsv1.InspectRequest{Source: p.name, Ref: p.ref})
		}
		if err == nil {
			keep(r)
		}
		return link.Outcome{}, err
	}})
	install := link.Do(c, link.Act[installing]{Name: "Install an extension", Inline: true, Done: func(_ installing, out link.Outcome) {
		tell("Install an extension", out)
		p.shut()
		p.made(review.GetName())
	},
		Ask: func(i installing) *link.Question {
			if !i.anyway {
				return nil
			}
			return &link.Question{Title: "Install it despite the scan?", Text: "The scan calls what it found dangerous. An extension runs code on the server's computer.", Yes: "Install it anyway", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, i installing) (link.Outcome, error) {
			done, err := extensionsv1connect.NewExtensionServiceClient(conn).Install(ctx, &extensionsv1.InstallRequest{Token: i.token, Values: given.Get(), Anyway: i.anyway})
			taken.Current = true
			if err != nil {
				return link.Outcome{}, err
			}
			e := done.GetExtension()
			return activated(kit.Plain(strings.TrimSpace(cmp.Or(e.GetTitle(), e.GetName())+" "+e.GetVersion()))+" is installed.", done.GetActivation()), nil
		}})
	cancel := link.Do(c, link.Act[string]{Name: "Discard a review", Call: func(ctx context.Context, conn link.Conn, token string) (link.Outcome, error) {
		_, err := extensionsv1connect.NewExtensionServiceClient(conn).Cancel(ctx, &extensionsv1.CancelRequest{Token: token})
		return link.Outcome{}, err
	}})
	out, tried := install.Outcome()
	declined := tried && errors.Is(out.Err, context.Canceled) // The person did not agree after all, so the review stands.
	spent := tried && !declined                               // The server took the review, also for an install that failed.
	leave := state.UseRef(c, func() {})
	state.UseLayoutEffect(c, func() state.Cleanup {
		leave.Current = func() {
			fetch.Cancel()
			if review != nil && !spent && !taken.Current && !install.Pending() {
				cancel.Run(review.GetToken())
			}
		}
		return nil
	}, state.OnCommit)
	state.UseEffect(c, func() state.Cleanup {
		fetch.Run(struct{}{})
		return func() { leave.Current() }
	}, state.OnMount)

	shut := ui.Can("Close", "x", p.shut)
	switch {
	case install.Pending():
		return working("It is installed and started")
	case spent && out.Err != nil:
		return over(overProps{out, []ui.Command{ui.Can("Fetch it again", "r", func() { keep(nil); taken.Current = false; install.Clear(); fetch.Run(struct{}{}) }), shut}})
	case spent:
		return over(overProps{out, []ui.Command{shut}})
	case review == nil:
		if _, failed := fetch.Outcome(); failed {
			why, _ := fetch.Outcome()
			again := ui.Do("Try again", "r", fetch, struct{}{})
			all := []ui.Command{again, shut}
			if p.back != nil {
				all = []ui.Command{ui.Can("Change where it is", "b", p.back), again, shut}
			}
			return over(overProps{why, all})
		}
		return working("The server fetches and scans it")
	}
	yes := ui.Do("Install", "y", install, installing{review.GetToken(), false})
	switch {
	case review.GetDangerous():
		yes = ui.Do("Install despite the scan", "y", install, installing{review.GetToken(), true})
	case review.GetReplaces():
		yes.Label = "Update"
	}
	var ask element.Node
	if len(review.GetMissing()) > 0 {
		ask = kit.Section("Values it needs", fields(review.GetMissing(), given, false))
	}
	var held *extensionsv1.Extension
	if at := slices.IndexFunc(p.all, func(e *extensionsv1.Extension) bool { return e.GetName() == review.GetName() }); at >= 0 {
		held = p.all[at]
	}
	// The review as text holds every part of it that shows, and what is new in it goes by what the installed one may do.
	// The keyboard is on the whole of it, so Enter answers nothing.
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero, Role: "group", Label: "What it may do", Focusable: true, AutoFocus: true, TabIndex: -1}, shell.Judge(shell.Judged{About: review.String() + "\x00" + held.GetRuntime() + "\x00" + strings.Join(held.GetGrants(), "\x00"), Body: judged(held, review), Grants: map[string]bool{"y": true},
		Commands: []ui.Command{yes, ui.Can("Do not install", "n", p.shut)}}), ask)
})

func working(doing string) element.Node {
	return component.Spinner(component.SpinnerProps{Label: doing})
}

type overProps struct {
	out      link.Outcome
	commands []ui.Command
}

// over shows how something ended, with what can be done then.
var over = component.New(func(c *state.Ctx, p overProps) element.Node {
	ui.UseCommands(c, p.commands...)
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		component.ScrollView(component.ScrollViewProps{Label: "How it went", AutoFocus: true, Style: ui.Fill}, ui.Status(ui.StateOf(p.out.Tone), p.out.Text())), ui.Buttons(false, p.commands...))
})

// judged is all a person has to see before an extension is installed: what is new about it, what the scan says, what it may do and what it is.
func judged(held *extensionsv1.Extension, r *extensionsv1.Review) []element.Node {
	var body []element.Node
	var more, may []kit.Said
	if r.GetWidened() {
		body = append(body, ui.Status(ui.Attention, "This version may do more than the one that is installed."))
		if more, may = grown(held, r); len(more) > 0 {
			body = append(body, kit.Section("What is new", kit.Log(more)))
		} else {
			body = append(body, ui.Quiet("Its permissions read the same as before, so the change is in how an MCP server or a sign-in it brings is set up.", ui.Prose))
		}
	}
	switch {
	case r.GetDangerous():
		body = append(body, ui.Status(ui.Failed, "The scan calls it dangerous."))
	case r.GetCaution():
		body = append(body, ui.Status(ui.Attention, "The scan found something to look at."))
	case r.GetReport() == "":
		body = append(body, ui.Quiet("The server reports nothing risky in its files. It looks only while the scan is on in Settings.", ui.Prose))
	}
	if r.GetReport() != "" {
		body = append(body, component.Text(kit.Plain(r.GetReport()), ui.Prose))
	}
	if !r.GetWidened() {
		for i, grant := range r.GetGrants() {
			said := kit.Said{Text: "- " + grant}
			if i == 0 && r.GetRuntime() == "program" { // The server puts what a program may do first: everything.
				said = kit.Said{Text: grant, State: ui.Attention}
			}
			may = append(may, said)
		}
	}
	if r.GetTier() == "" {
		may = append(may, kit.Said{Text: "Nobody at icebath looked at it.", State: ui.Attention})
	}
	if len(r.GetGrants()) == 0 {
		may = append(may, kit.Said{Text: "It asks for nothing."})
	}
	title := "What it may do"
	if len(more) > 0 {
		title = "What it may do as before"
	}
	if len(may) > 0 {
		body = append(body, kit.Section(title, kit.Log(may)))
	}
	if len(r.GetNotes()) > 0 {
		notes := make([]kit.Said, len(r.GetNotes()))
		for i, n := range r.GetNotes() {
			notes[i] = kit.Said{Text: n, State: ui.Attention}
		}
		body = append(body, kit.Section("What to know", kit.Log(notes)))
	}
	var f kit.Facts
	f.Add("Name", strings.TrimSpace(r.GetTitle()+" "+r.GetVersion()), r.GetDescription())
	if r.GetReplaces() {
		f.Add("Takes the place of", cmp.Or(r.GetReplacedVersion(), "The one that is installed"))
	}
	f.Add("From", r.GetUrl(), short(r.GetCommit()))
	f.Add("Trust", r.GetTier())
	if r.GetBuilds() {
		f.Add("Built here", "Its Go source is compiled as it is installed.")
	}
	f.Add("Author", r.GetAuthor())
	f.Add("License", r.GetLicense())
	f.Add("Goes with", strings.Join(r.GetWorks(), ", "))
	return append(body, ui.Sheet(f...))
}

type updatesProps struct {
	all    []*extensionsv1.Extension
	shut   func()
	review func(name string)
}

// updates plans the update of every extension, shows what would move and what would not, and applies it. Every outcome shows, also the ones
// that need a review of their own.
var updates = component.New(func(c *state.Ctx, p updatesProps) element.Node {
	plan, keep := state.UseState[*extensionsv1.UpdateAllResponse](c, nil)
	from, hold := state.UseState(c, map[string]string{})  // The version each had when this opened.
	next, offer := state.UseState(c, map[string]string{}) // The version the catalog has of each.
	run := link.Do(c, link.Act[bool]{Name: "Update every extension", Inline: true, Call: func(ctx context.Context, conn link.Conn, apply bool) (link.Outcome, error) {
		done, err := extensionsv1connect.NewExtensionServiceClient(conn).UpdateAll(ctx, &extensionsv1.UpdateAllRequest{Apply: apply})
		if err != nil {
			return link.Outcome{}, err
		}
		if !apply {
			hold(versions(p.all))
			offer(offered(ctx, conn, done.GetMovable()))
		}
		keep(done)
		return updated(done, apply), nil
	}})
	state.UseEffect(c, func() state.Cleanup { run.Run(false); return nil }, state.OnMount)
	var all []ui.Command
	if n := len(plan.GetMovable()); n > 0 && len(plan.GetOutcomes()) == 0 {
		all = append(all, ui.Do("Update them", "y", run, true))
	}
	needs := ""
	for _, o := range plan.GetOutcomes() {
		if o.GetStatus() == "review" && needs == "" {
			needs = o.GetName()
		}
	}
	if needs != "" {
		all = append(all, ui.Can("Review "+kit.Plain(needs), "u", func() { p.review(needs) }))
	}
	all = append(all, ui.Can("Close", "x", p.shut))
	ui.UseCommands(c, all...)
	var busy element.Node
	if run.Pending() {
		busy = working("The server asks each source")
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}), component.ScrollView(component.ScrollViewProps{Label: "The updates", AutoFocus: true, Style: ui.Fill}, kit.Stack(planned(plan, from, next, versions(p.all))...)),
		busy, ui.Outcome(run), ui.Buttons(false, all...))
})

// updated says how an update of every extension went. One that failed, or that waits for a review, is no success.
func updated(r *extensionsv1.UpdateAllResponse, applied bool) link.Outcome {
	var out link.Outcome
	count := map[string]int{}
	for _, o := range r.GetOutcomes() {
		count[o.GetStatus()]++
		if o.GetActivation().GetFailed() != "" {
			count["failed"]++
		}
	}
	switch {
	case count["failed"] > 0:
		out = link.Outcome{Tone: link.Broke, Said: "Not every update worked. What failed says why."}
	case count["review"] > 0:
		out = link.Outcome{Tone: link.Warned, Said: "Some updates want more than before, so they wait for your review."}
	case applied:
		out = link.Did("Every update was made.")
	case len(r.GetMovable()) == 0 && len(r.GetSkipped()) == 0:
		out = link.Outcome{Tone: link.Note, Said: "Every extension is up to date."}
	case len(r.GetMovable()) == 0:
		out = link.Outcome{Tone: link.Note, Said: "No update can be made by itself."}
	}
	if r.GetError() != "" {
		out.Tone, out.Detail = max(out.Tone, link.Warned), "The catalog could not be read: "+kit.Plain(r.GetError())
	}
	return out
}

// versions are the versions of the extensions by name.
func versions(all []*extensionsv1.Extension) map[string]string {
	out := map[string]string{}
	for _, e := range all {
		out[e.GetName()] = e.GetVersion()
	}
	return out
}

// offered asks the catalog which version each planned update from it brings, since a plan names commits alone. What it does not answer stays
// out, and the plan itself says why the catalog could not be read.
func offered(ctx context.Context, conn link.Conn, planned []*extensionsv1.PlannedUpdate) map[string]string {
	out := map[string]string{}
	if !slices.ContainsFunc(planned, func(m *extensionsv1.PlannedUpdate) bool { return m.GetSource() == "catalog" }) {
		return out
	}
	catalog, err := extensionsv1connect.NewExtensionServiceClient(conn).Catalog(ctx, &extensionsv1.CatalogRequest{})
	if err != nil {
		return out
	}
	for _, m := range planned {
		for _, e := range catalog.GetEntries() {
			if m.GetSource() == "catalog" && e.GetName() == m.GetName() {
				out[m.GetName()] = e.GetVersion()
			}
		}
	}
	return out
}

// planned shows the plan, or how it went. from has the versions before it, next those of the catalog, and now those that are installed.
func planned(r *extensionsv1.UpdateAllResponse, from, next, now map[string]string) []element.Node {
	var parts []element.Node
	part := func(title string, lines []kit.Said) {
		if len(lines) > 0 {
			parts = append(parts, kit.Section(title, kit.Log(lines)))
		}
	}
	var lines []kit.Said
	for _, o := range r.GetOutcomes() {
		mark := map[string]ui.State{"updated": ui.Good, "current": ui.Good, "review": ui.Attention, "failed": ui.Failed}[o.GetStatus()]
		text := o.GetName() + ": " + o.GetStatus()
		detail := o.GetDetail()
		if was, is := from[o.GetName()], now[o.GetName()]; o.GetStatus() == "updated" && was != "" && is != "" {
			detail = "" // The server names the commits.
			if was != is {
				detail = kit.Plain(was) + " to " + kit.Plain(is)
			}
		}
		if detail != "" {
			text += ", " + detail
		}
		if why := o.GetActivation().GetFailed(); why != "" {
			mark, text = ui.Failed, text+". It did not load: "+why
		}
		lines = append(lines, kit.Said{Text: text, State: mark})
	}
	part("What happened", lines)
	lines = nil
	if len(r.GetOutcomes()) == 0 {
		for _, m := range r.GetMovable() {
			lines = append(lines, kit.Said{Text: m.GetName() + ": " + moved(m.GetSource(), from[m.GetName()], next[m.GetName()], m.GetFrom(), m.GetTo())})
		}
	}
	part("Ready to update", lines)
	lines = nil
	for _, s := range r.GetSkipped() {
		lines = append(lines, kit.Said{Text: s.GetName() + ": " + s.GetReason(), State: ui.Attention})
	}
	part("Left as they are", lines)
	return parts
}
