package programs

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type catalogProps struct {
	shared
	newer state.Binding[map[string]*packagesv1.Newer] // What the last lookups found, by program.
}

// The groups of the list, in order.
const (
	needs     = "Needs attention"
	outdated  = "Newer version"
	installed = "Installed"
	absent    = "Not installed"
	never     = "Not for this computer"
)

var groups = []string{needs, outdated, installed, absent, never}

// program is a program with what else the page knows about it.
type program struct {
	*packagesv1.Program
	newer *packagesv1.Newer
	last  *packagesv1.Step // The failed step that is the newest thing a run did to it.
}

// onDisk reports whether the server has files of the program, broken or not.
func (p program) onDisk() bool {
	switch p.GetState() {
	case packagesv1.State_STATE_CURRENT, packagesv1.State_STATE_OUTDATED, packagesv1.State_STATE_BROKEN:
		return true
	}
	return false
}

// missing reports whether the profile needs the program and the computer lacks it.
func (p program) missing() bool {
	return p.GetState() == packagesv1.State_STATE_ABSENT && p.GetUsed() && !p.GetOptional() && !p.GetPython() && !p.GetProvided() ||
		p.GetState() == packagesv1.State_STATE_SYSTEM && p.GetSystem() == ""
}

// moves reports whether the last lookup found something newer than what the server pins now.
func (p program) moves() bool {
	return p.newer.GetNewest() != "" && (p.newer.GetRebuilt() || p.newer.GetNewest() != p.GetPinned())
}

func (p program) group() string {
	switch {
	case p.missing(), p.GetState() == packagesv1.State_STATE_BROKEN, p.GetState() == packagesv1.State_STATE_OUTDATED:
		return needs
	case p.GetState() == packagesv1.State_STATE_UNSUPPORTED:
		return never
	case p.moves():
		return outdated
	case p.onDisk(), p.GetState() == packagesv1.State_STATE_SYSTEM, p.GetProvided():
		return installed
	}
	return absent
}

func (p program) row(words *lang.Language) ui.Row {
	row := ui.Row{Name: p.GetTitle(), About: p.GetAbout()}
	switch p.GetState() {
	case packagesv1.State_STATE_CURRENT:
		row.State, row.Status = ui.Good, cmp.Or(p.GetVersion(), "installed")
		if p.GetKept() {
			row.Status = words.Size(float64(p.GetSize()))
		}
	case packagesv1.State_STATE_OUTDATED:
		row.State, row.Status = ui.Attention, "outdated"
	case packagesv1.State_STATE_BROKEN:
		row.State, row.Status = ui.Failed, "broken"
	case packagesv1.State_STATE_ABSENT:
		row.State, row.Status = ui.Off, "not installed"
		switch {
		case p.missing():
			row.State, row.Status = ui.Attention, "missing"
		case p.GetProvided():
			row.State, row.Status = ui.Good, "from the system"
		case p.GetRemoved():
			row.Status = "removed"
		}
	case packagesv1.State_STATE_UNSUPPORTED:
		row.State, row.Status = ui.Off, "no build"
	case packagesv1.State_STATE_SYSTEM:
		row.State, row.Status = ui.Good, "from the system"
		if p.GetSystem() == "" {
			row.State, row.Status = ui.Attention, "missing"
		}
	default:
		row.Status = "unknown"
	}
	if p.moves() && p.group() == outdated {
		row.State, row.Status = ui.Attention, p.newer.GetNewest()+" is out"
	}
	return row
}

// labels name the verbs of a program's actions on their buttons.
var labels = map[string]string{install: "Install", check: "Check", update: "Update", pin: "Pin", reset: "Reset pin", remove: "Remove",
	env: "Variables", clean: "Clean up"}

// keysOf are the keys of the verbs.
var keysOf = map[string]string{install: "i", check: "c", update: "u", pin: "p", reset: "r", remove: "d", env: "e"}

// meanwhile is what the server does for a program that a feature keeps running.
const meanwhile = "A feature that keeps it running stops it for the run, and starts it again after."

// answer is what a question about one program answered.
type answer struct {
	of    string
	env   map[string]string
	found *packagesv1.ResolveResponse
}

var catalog = component.New(func(c *state.Ctx, p catalogProps) element.Node {
	nav, terminal, here := state.Use(c, shell.Current), state.Use(c, app.Current), state.Use(c, ui.Here)
	pinning, pinTo := state.UseState(c, "")
	known, know := state.UseState(c, answer{})
	also, hold := state.UseState[*packagesv1.UpdatesResponse](c, nil)
	reading, read := state.UseState(c, "")

	look := link.Do(c, link.Act[string]{Name: "Look for newer versions", Inline: true, Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		request := &packagesv1.UpdatesRequest{}
		if name != "" {
			request.Names = []string{name}
		}
		found, err := packagesv1connect.NewPackageServiceClient(conn).Updates(ctx, request)
		if err != nil {
			return link.Outcome{}, err
		}
		p.newer.Update(func(all map[string]*packagesv1.Newer) map[string]*packagesv1.Newer {
			if all = maps.Clone(all); name == "" || all == nil {
				all = map[string]*packagesv1.Newer{}
			}
			delete(all, name)
			for _, one := range found.GetPrograms() {
				all[one.GetName()] = one
			}
			return all
		})
		if name == "" {
			hold(found)
		}
		return looked(name, found), nil
	}})
	// A run makes what a lookup said out of date.
	state.UseEffect(c, func() state.Cleanup {
		if p.run.Pending() {
			look.Clear()
		}
		return nil
	}, state.On(p.run.Pending()))
	ask := link.Do(c, link.Act[string]{Name: "Show the variables", Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		given, err := packagesv1connect.NewPackageServiceClient(conn).Env(ctx, &packagesv1.EnvRequest{Names: []string{name}})
		if err == nil && len(given.GetEnv()) == 0 {
			return link.Outcome{Tone: link.Note, Said: name + " needs no variables of its own."}, nil
		}
		if err == nil {
			know(answer{of: name, env: given.GetEnv()})
		}
		return link.Outcome{}, err
	}})
	find := link.Do(c, link.Act[string]{Name: "Find where it runs from", Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		found, err := packagesv1connect.NewPackageServiceClient(conn).Resolve(ctx, &packagesv1.ResolveRequest{Program: name})
		if err == nil {
			know(answer{of: name, found: found})
		}
		return link.Outcome{}, err
	}})
	keep := link.Do(c, link.Act[string]{Name: "Copy the variables", Call: func(_ context.Context, _ link.Conn, text string) (link.Outcome, error) {
		if err := terminal.Clipboard().Write(text); err != nil {
			return link.Outcome{Tone: link.Warned, Said: "The terminal does not let programs use the clipboard."}, nil
		}
		return link.Did("The variables are on the clipboard."), nil
	}})

	list, _ := p.listed.Value()
	past, _ := p.history.Value()
	items := arrange(list, p.newer.Get(), past)
	pageCommands := []ui.Command{ui.Do("Newer versions", "o", look, ""), ui.Do("Check all", "shift+c", p.run, work{verb: check})}
	if lacking := lacking(items); len(lacking) > 0 {
		pageCommands = append(pageCommands, ui.Do("Install missing", "shift+i", p.run, work{verb: install, title: "Install what this profile needs?",
			text: "The server downloads and installs " + p.words.List(lacking...) + "."}))
	}
	if changes := changes(p.words, items, also); len(changes) > 0 {
		pageCommands = append(pageCommands, ui.Do("Update all", "shift+u", p.run, work{verb: update, title: "Update everything for every profile on this computer?",
			text: strings.Join(changes, "\n") + "\nA feature that keeps one of them running stops it for the run, and starts it again after."}))
	}

	commands := func(i program) []ui.Command {
		var all []ui.Command
		for _, a := range i.GetActions() {
			w := work{verb: a.GetVerb(), name: i.GetName(), title: a.GetConfirm(), text: a.GetAbout() + "."}
			if i.onDisk() && a.GetConfirm() != "" && !i.GetKept() {
				w.text += " " + meanwhile
			}
			label, known := labels[a.GetVerb()]
			k := ui.Do(label, keysOf[a.GetVerb()], p.run, w)
			switch {
			case !known:
				k = ui.Can(a.GetVerb(), "", func() { nav.Say("/programs " + a.GetVerb() + " " + i.GetName()) })
			case a.GetVerb() == env:
				k = ui.Do(label, keysOf[env], ask, i.GetName())
			case a.GetVerb() == pin:
				k = ui.Can(label, keysOf[pin], func() { pinTo(i.GetName()) })
				k.Disabled = p.run.Pending()
			}
			k.Description = a.GetAbout()
			all = append(all, k)
		}
		if i.last.GetLog() != "" {
			all = append(all, ui.Can("Log", "l", func() { read(i.last.GetLog()) }))
		}
		if i.onDisk() && !i.GetKept() {
			again := ui.Do("Install again", "g", p.run, work{verb: install, name: i.GetName(), again: true, title: "Install " + i.GetTitle() + " again?",
				text: "The server downloads and installs it again although it is there. " + meanwhile})
			all = append(all, again)
		}
		if len(i.GetActions()) > 0 && !i.GetKept() {
			all = append(all, ui.Do("Newest version", "n", look, i.GetName()))
		}
		if !i.GetPython() && !i.GetKept() {
			all = append(all, ui.Do("Runs from", "f", find, i.GetName()))
		}
		if known.of == i.GetName() && len(known.env) > 0 {
			all = append(all, ui.Do("Copy variables", "y", keep, exported(known.env)))
		}
		if _, ok := nav.Registry().Area(i.GetSection()); ok && i.GetSection() != "" {
			all = append(all, ui.Can("Settings", "s", func() { nav.Setting(i.GetSection()) }))
		}
		return all
	}
	var dialogs []element.Node
	if at := slices.IndexFunc(items, func(i program) bool { return i.GetName() == pinning }); at >= 0 {
		dialogs = append(dialogs, pinDialog(pinProps{program: items[at].Program, run: p.run, close: func() { pinTo("") }}))
	}
	if reading != "" {
		dialogs = append(dialogs, logDialog(logProps{path: reading, close: func() { read("") }}))
	}
	var asking element.Node
	if name, going := look.On(); going {
		asking = ui.Status(ui.Working, "Asking where "+cmp.Or(name, "each program")+" comes from for its newest version. This can take a minute.")
	}
	// In a narrow window an open program has the page to itself.
	folded := style.Style{FlexShrink: style.Off, FlexWrap: style.On}
	if here.Item != "" {
		folded.When = style.When{style.MaxWidth(95): {Display: style.DisplayNone}}
	}
	return ui.Page(nil, append([]element.Node{
		component.Row(component.Props{Style: style.Merge(folded, style.Style{ColumnGap: 2})}, counts(items, p.listed.Phase()), ui.Buttons(false, pageCommands...)),
		p.panel, asking, ui.Outcome(look), ui.Show(p.listed, func([]*packagesv1.Program) element.Node {
			return ui.Browse(ui.Browser[program]{
				Label: "Programs", Items: items, Key: func(i program) string { return i.GetName() }, Page: pageCommands, Commands: commands, Group: program.group,
				Row:    func(i program) ui.Row { return i.row(p.words) },
				Text:   func(i program) string { return i.GetName() + " " + i.GetFeature() },
				Detail: func(i program) element.Node { return detail(p.words, i, known) },
			})
		})}, dialogs...)...)
})

// arrange puts what needs the person first. Within a group the server's order stays.
func arrange(list []*packagesv1.Program, newer map[string]*packagesv1.Newer, past []*packagesv1.Run) []program {
	last := map[string]*packagesv1.Step{}
	for _, run := range past {
		for _, step := range slices.Backward(run.GetSteps()) {
			if last[step.GetName()] == nil {
				last[step.GetName()] = step
			}
		}
	}
	items := make([]program, len(list))
	for i, p := range list {
		items[i] = program{Program: p, newer: newer[p.GetName()]}
		if step := cmp.Or(last[p.GetName()], last[p.GetTitle()]); step != nil && !step.GetOk() {
			items[i].last = step
		}
	}
	slices.SortStableFunc(items, func(a, b program) int {
		return cmp.Compare(slices.Index(groups, a.group()), slices.Index(groups, b.group()))
	})
	return items
}

// lacking names what an install of everything would install: what is required and what comes by default, where it is not there.
func lacking(items []program) []string {
	var all []string
	for _, i := range items {
		if i.GetState() == packagesv1.State_STATE_ABSENT && !i.GetProvided() && (i.missing() || i.GetDefault() && !i.GetRemoved()) {
			all = append(all, i.GetTitle())
		}
	}
	return all
}

// changes says what an update of everything would do, one line for each part of it.
func changes(words *lang.Language, items []program, also *packagesv1.UpdatesResponse) []string {
	var all, pins, chosen []string
	for _, i := range items {
		if i.moves() && i.GetBuild() != "" && i.GetPinned() != i.GetBuild() {
			chosen = append(chosen, i.GetTitle())
		}
		switch {
		case !i.moves():
		case !i.onDisk():
			pins = append(pins, i.GetTitle())
		case i.newer.GetRebuilt():
			all = append(all, i.GetTitle()+" "+i.newer.GetNewest()+" is downloaded again, because it was published again.")
		default:
			all = append(all, i.GetTitle()+" goes from "+cmp.Or(i.newer.GetPinned(), i.GetVersion())+" to "+i.newer.GetNewest()+".")
		}
	}
	if len(pins) > 0 {
		all = append(all, "What is not installed gets a newer pin and no download: "+words.List(pins...)+".")
	}
	if len(chosen) > 0 {
		all = append(all, "The pins somebody chose move too: "+words.List(chosen...)+".")
	}
	if sets := also.GetSets(); len(sets) > 0 {
		all = append(all, "These Python packages are brought up to date: "+words.List(sets...)+".")
	}
	if n := len(also.GetEnvironments()); n > 0 {
		all = append(all, words.N(n, "1 package of this profile's own Python environments is upgraded.", "%d packages of this profile's own Python environments are upgraded.", n))
	}
	return all
}

// looked says what a lookup of newer versions found. One that failed never reads as up to date.
func looked(name string, found *packagesv1.UpdatesResponse) link.Outcome {
	var moves, failures int
	why := ""
	for _, one := range found.GetPrograms() {
		if one.GetFailure() != "" {
			failures++
			why = cmp.Or(why, safetext.CleanText(one.GetFailure()))
		} else {
			moves++
		}
	}
	var out link.Outcome
	if len(found.GetHeld()) > 0 {
		out.Tone, out.Detail = link.Note, "Held back until they are older: "+strings.Join(found.GetHeld(), ", ")+"."
	}
	switch {
	case failures > 0 && moves == 0:
		out.Tone, out.Said = link.Broke, "No newer version could be looked up. "+why
		if name != "" {
			out.Said = "The newest version of " + name + " could not be looked up. " + why
		}
	case failures > 0:
		out.Tone, out.Said = link.Warned, fmt.Sprintf("%s could be looked up, and %s could not. %s", counted(moves, "newer version"), counted(failures, "program"), why)
	case moves > 0:
		out.Said = "Found " + counted(moves, "newer version") + "."
		if name != "" {
			out.Said = name + " " + found.GetPrograms()[0].GetNewest() + " is out."
		}
	case len(found.GetSets()) > 0 && name != "":
		out.Tone, out.Said = link.Note, "An update looks up the newest Python packages of "+name+" itself."
	case len(found.GetSets())+len(found.GetEnvironments()) > 0:
		out.Tone, out.Said = link.Note, "The programs have their newest versions. Python packages can be brought up to date."
	case name != "":
		out.Said = name + " has its newest version."
	default:
		out.Said = "Every program has its newest version."
	}
	return out
}

func counted(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// counts is the page's one line about the list.
func counts(items []program, phase link.Phase) element.Node {
	if phase == link.Loading {
		return nil
	}
	var broken, waiting, ready int
	for _, i := range items {
		switch {
		case i.GetState() == packagesv1.State_STATE_BROKEN:
			broken++
		case i.group() == needs:
			waiting++
		}
		if i.onDisk() {
			ready++
		}
	}
	var parts []element.Node
	if broken > 0 {
		parts = append(parts, ui.Status(ui.Failed, fmt.Sprintf("%d broken", broken)))
	}
	if waiting > 0 {
		parts = append(parts, ui.Status(ui.Attention, fmt.Sprintf("%d missing or outdated", waiting)))
	}
	parts = append(parts, ui.Quiet(fmt.Sprintf("%d installed", ready)))
	return component.Row(component.Props{Gap: 2}, parts...)
}

// detail shows where a program stands, what can be done with it in the server's words, and what was asked about it.
func detail(words *lang.Language, i program, known answer) element.Node {
	var parts []element.Node
	add := func(nodes ...element.Node) { parts = append(parts, nodes...) }
	block := func(title string, facts ...ui.Fact) {
		add(component.Col(component.Props{FlexShrink: style.Off}, ui.Heading(title), ui.Sheet(facts...)))
	}
	add(component.Text(i.GetAbout()+".", ui.Prose))
	if note := i.GetNote(); note != "" {
		add(ui.Status(i.row(words).State, note))
	}
	if i.last != nil {
		add(ui.Status(ui.Failed, words.Ago(since(i.last.GetAt()))+": "+reason(i.last)))
	}
	if why := i.newer.GetFailure(); why != "" {
		add(ui.Status(ui.Failed, "The newest version could not be looked up. "+safetext.CleanText(why)))
	}
	var facts []ui.Fact
	fact := func(label, value string, notes ...string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: value, Notes: notes})
		}
	}
	fact("For", i.GetFeature())
	fact("Installed", i.GetVersion())
	if i.moves() {
		fact("Newest", i.newer.GetNewest())
	}
	fact("Pinned", i.GetPinned())
	if i.GetBuild() != i.GetPinned() {
		fact("Pinned by icebath", i.GetBuild())
	}
	if i.GetUpdated() {
		fact("Packages", "Newer than the ones this icebath pins")
	}
	fact("On this computer at", i.GetSystem())
	if i.GetKept() {
		fact("On disk", words.Size(float64(i.GetSize())))
	}
	switch {
	case i.GetUsed() && i.GetShared():
		fact("Used by", "This profile and others")
	case i.GetUsed():
		fact("Used by", "This profile")
	case i.GetShared():
		fact("Used by", "Other profiles")
	}
	fact("Needed by", words.List(i.GetNeededBy()...))
	if len(facts) > 0 {
		add(ui.Sheet(facts...))
	}
	if i.onDisk() && !i.GetKept() {
		add(ui.Quiet(meanwhile, ui.Prose))
	}
	if known.of == i.GetName() && len(known.env) > 0 {
		add(variables(known.env))
	}
	if known.of == i.GetName() && known.found != nil {
		block("Where it runs from", places(known.found)...)
	}
	if actions := i.GetActions(); len(actions) > 0 {
		all := make([]ui.Fact, len(actions))
		for n, a := range actions {
			all[n] = ui.Fact{Label: cmp.Or(labels[a.GetVerb()], a.GetVerb()), Value: a.GetAbout()}
		}
		block("What you can do", all...)
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, parts...)
}

// places lists where the server looked for a command, in its order.
func places(found *packagesv1.ResolveResponse) []ui.Fact {
	all := []ui.Fact{{Label: "Runs", Value: found.GetPath(), State: ui.Good}}
	if found.GetPath() == "" {
		all[0].Value, all[0].State = "Nowhere, because no place has it", ui.Attention
	}
	for _, at := range found.GetCandidates() {
		source, folder, known := strings.Cut(at.GetSource(), ":")
		label := map[string]string{"explicit": "The path given", "PATH": "On PATH", "store": "From icebath", "known_dir": "Tool folder"}[source]
		f := ui.Fact{Label: cmp.Or(label, at.GetSource()), Value: at.GetValue(), State: ui.Off, Notes: []string{"Not there"}}
		if at.GetPresent() {
			f.State, f.Notes = ui.Good, nil
		}
		if at.GetExcluded() != "" {
			f.State, f.Notes = ui.Attention, []string{at.GetExcluded()}
		}
		if known && !strings.HasPrefix(at.GetValue(), folder) {
			f.Notes = append(f.Notes, folder)
		}
		all = append(all, f)
	}
	return all
}

// variables shows each variable over its value, since both can be long.
func variables(env map[string]string) element.Node {
	lines := []element.Node{ui.Heading("Variables it needs outside icebath")}
	kept := false
	for _, name := range slices.Sorted(maps.Keys(env)) {
		value := safetext.CleanText(env[name])
		if secret(name, value) {
			value, kept = "Hidden, because it looks like a secret.", true
		}
		lines = append(lines, component.Text(name), component.Row(component.Props{Padding: style.Edges{Left: 2}}, ui.Quiet(value, style.Style{TextWrap: style.WrapWord})))
	}
	if kept {
		lines = append(lines, ui.Quiet("Copy variables copies what is hidden too.", ui.Prose))
	}
	return component.Col(component.Props{FlexShrink: style.Off}, lines...)
}

// secret reports whether a variable seems to hold a secret: its name says so, or its value is an address with a password.
func secret(name, value string) bool {
	for _, word := range strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool { return r == '_' || r == '-' || r == '.' }) {
		switch word {
		case "TOKEN", "SECRET", "PASSWORD", "PASSWD", "PASS", "PASSPHRASE", "KEY", "APIKEY", "CREDENTIAL", "CREDENTIALS", "AUTH", "COOKIE":
			return true
		}
	}
	address, err := url.Parse(value)
	return err == nil && address.User != nil
}

// exported writes variables one to a line, as an environment file takes them.
func exported(env map[string]string) string {
	var out strings.Builder
	for _, name := range slices.Sorted(maps.Keys(env)) {
		fmt.Fprintf(&out, "%s=%s\n", name, env[name])
	}
	return out.String()
}

type pinProps struct {
	program *packagesv1.Program
	run     runs
	close   func()
}

// pinDialog takes the version to pin. It stays open until the server took it, and shows how the run goes meanwhile.
var pinDialog = component.New(func(c *state.Ctx, p pinProps) element.Node {
	name := p.program.GetName()
	hint := "Pinned now: " + cmp.Or(p.program.GetPinned(), "nothing") + "."
	if p.program.GetBuild() != "" {
		hint += " This icebath pins " + p.program.GetBuild() + "."
	}
	var going element.Node
	if p.run.Pending() {
		going = ui.Status(ui.Working, cmp.Or(safetext.CleanText(p.run.State().now.GetText()), "Pinning "+name))
	}
	return ui.Dialog(component.DialogProps{Title: "Pin " + p.program.GetTitle(), Width: style.Clamp(40, style.Full-6, 72), Open: state.Bind(true, func(bool) { p.close() })},
		component.Text("Every profile on this computer uses the pinned version. It is installed right away when the program is installed.", ui.Prose),
		component.Form(component.FormProps[string]{Action: func(ctx context.Context, version string) error {
			err := p.run.Submit(ctx, work{verb: pin, name: name, version: version})
			if err == nil {
				p.close()
			}
			return err
		}, Render: func(version state.Binding[string]) element.Node {
			return component.Col(component.Props{Gap: 1, Padding: style.Edges{Top: 1}},
				component.Input(component.InputProps{Label: "Version", Required: true, AutoFocus: true, Value: version, Hint: hint}), going,
				component.Row(component.Props{Gap: 1}, component.Button(component.ButtonProps{Label: "Pin it", Submit: true, Material: style.Solid, Tone: style.Primary}),
					ui.Button(ui.Can("Cancel", "", p.close), false)))
		}}))
})

type logProps struct {
	path  string
	close func()
}

// logDialog shows the whole log of a failed step.
var logDialog = component.New(func(c *state.Ctx, p logProps) element.Node {
	log := link.Load(c, func(ctx context.Context, conn link.Conn) (string, error) {
		read, err := packagesv1connect.NewPackageServiceClient(conn).Log(ctx, &packagesv1.LogRequest{Path: p.path})
		return read.GetText(), err
	}, p.path)
	text, has := log.Value()
	if !has {
		return ui.Dialog(component.DialogProps{Title: "Log of the failure", Width: style.Clamp(40, style.Full-6, 72), Open: state.Bind(true, func(bool) { p.close() })},
			ui.Show(log, func(string) element.Node { return nil }))
	}
	var said progress
	said.say(text, packagesv1.Tone_TONE_UNSPECIFIED)
	return reader(readerProps{title: "Log of the failure", lines: said.lines, quiet: "The log is empty.", close: p.close})
})
