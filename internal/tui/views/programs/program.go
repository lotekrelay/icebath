package programs

import (
	"context"
	"strings"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// verbLabel returns the button label and the key for one of the server's verbs.
func verbLabel(verb string) (label, key string) {
	switch verb {
	case "install":
		return kit.T("Install"), "i"
	case "check":
		return kit.T("Check"), "c"
	case "update":
		return kit.T("Update"), "u"
	case "pin":
		return kit.T("Pin a version"), "p"
	case "reset":
		return kit.T("Reset the version"), "s"
	case "remove":
		return kit.T("Remove"), "d"
	case "env":
		return kit.T("Variables"), "v"
	}
	return "", ""
}

// actions returns the actions that the server offers for a program, each with the server's confirmation question.
func (d desk) actions(p *packagesv1.Program) []kit.Action {
	var all []kit.Action
	for i, offered := range p.GetActions() {
		label, key := verbLabel(offered.GetVerb())
		if label == "" {
			continue
		}
		a := kit.Action{Label: label, Key: key, Primary: i == 0, Confirm: offered.GetConfirm(), Do: d.verb(p, offered)}
		switch offered.GetVerb() {
		case "remove":
			a.Primary, a.Tone = false, style.Danger
		case "pin":
			// The confirmation question follows after the user enters a version.
			a.Confirm = ""
		}
		all = append(all, a)
	}
	return all
}

// verb returns the function that runs an action.
func (d desk) verb(p *packagesv1.Program, offered *packagesv1.Action) func() {
	name, title := p.GetName(), p.GetTitle()
	names := []string{name}
	switch offered.GetVerb() {
	case "install":
		return func() { d.install(kit.T("Install %s", title), &packagesv1.InstallRequest{Names: names}) }
	case "check":
		return func() {
			d.run(kit.T("Check %s", title), func(ctx context.Context) (events, error) {
				return d.client().Check(ctx, &packagesv1.CheckRequest{Profile: d.profile, Names: names})
			})
		}
	case "update":
		return func() { d.update(kit.T("Update %s", title), names) }
	case "pin":
		return func() { d.askVersion(p, offered.GetConfirm()) }
	case "reset":
		return func() { d.pin(kit.T("Reset %s", title), name, "") }
	case "remove":
		return func() {
			d.run(kit.T("Remove %s", title), func(ctx context.Context) (events, error) {
				return d.client().Remove(ctx, &packagesv1.RemoveRequest{Profile: d.profile, Names: names})
			})
		}
	}
	return func() {
		d.env.Push(kit.T("%s variables", title), kit.Body(kit.BodyProps{}, variables(variablesProps{desk: d, names: names})))
	}
}

// update starts updating the named programs. Without names, it updates everything.
func (d desk) update(title string, names []string) {
	d.run(title, func(ctx context.Context) (events, error) {
		return d.client().Update(ctx, &packagesv1.UpdateRequest{Profile: d.profile, Names: names})
	})
}

// pin sets the program version for every profile. An empty version restores the build's version.
func (d desk) pin(title, name, version string) {
	d.run(title, func(ctx context.Context) (events, error) {
		return d.client().Pin(ctx, &packagesv1.PinRequest{Profile: d.profile, Name: name, Version: version})
	})
}

// askVersion asks for the version to pin a program to, and then asks the server's confirmation question, if any.
func (d desk) askVersion(p *packagesv1.Program, question string) {
	d.env.Prompt(kit.Prompt{
		Title: kit.T("Pin %s", p.GetTitle()), Label: kit.T("Version"), Value: kit.Or(p.GetPinned(), p.GetVersion()), Yes: kit.T("Pin"),
		Hint: kit.T("Every profile on this computer will use this version. If the program is installed, it is installed again with this version."),
		Submit: func(_ context.Context, version string) error {
			version = strings.TrimSpace(version)
			start := func() { d.pin(kit.T("Pin %s to %s", p.GetTitle(), version), p.GetName(), version) }
			if question == "" {
				start()
				return nil
			}
			d.env.Confirm(kit.Confirmation{Title: kit.T("Pin %s", p.GetTitle()), Body: question, Run: func(context.Context) error {
				start()
				return nil
			}})
			return nil
		},
	})
}

// programProps are the props of programPage.
type programProps struct {
	desk
	name string
}

// programPage shows one program's state, actions and details.
var programPage = component.New(func(c *state.Ctx, props programProps) element.Node {
	d := props.desk
	listed := useList(c, d)
	newer := useAsk[packagesv1.UpdatesResponse](c)
	return kit.Load(listed, func(r *packagesv1.ListResponse) element.Node {
		var p *packagesv1.Program
		for _, one := range r.GetPrograms() {
			if strings.EqualFold(one.GetName(), props.name) || strings.EqualFold(one.GetTitle(), props.name) {
				p = one
				break
			}
		}
		if p == nil {
			return kit.Empty(kit.T("There is no program named \"%s\".", props.name))
		}
		words, tone := standing(p)
		var note element.Node
		if p.GetNote() != "" {
			note = kit.Banner(style.Warning, p.GetNote())
		}
		actions := append(d.actions(p),
			kit.Action{Label: kit.T("Check for a newer version"), Key: "w", Hidden: p.GetKept() || p.GetState() == packagesv1.State_STATE_SYSTEM ||
				p.GetState() == packagesv1.State_STATE_UNSUPPORTED, Do: func() {
				newer.put(func(ctx context.Context) (*packagesv1.UpdatesResponse, error) {
					return d.client().Updates(ctx, &packagesv1.UpdatesRequest{Profile: d.profile, Names: []string{p.GetName()}})
				})
			}},
			kit.Action{Label: kit.T("Find its command"), Key: "x", Hidden: p.GetPython() || p.GetKept(), Do: func() {
				d.env.Push(kit.T("%s command", p.GetTitle()), kit.Body(kit.BodyProps{},
					found(foundProps{desk: d, program: p.GetName()})))
			}},
			kit.Action{Label: kit.T("Settings"), Key: "g", Hidden: p.GetSection() == "", Do: func() {
				d.env.Open(kit.SettingsView, p.GetSection())
			}},
			kit.Action{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		)
		var asked element.Node
		if newer.now.busy || newer.now.err != nil || newer.now.value != nil {
			asked = kit.Section(kit.T("Newer versions"), newer.show("", kit.T("Checking for a newer version"), newest))
		}
		return kit.Body(kit.BodyProps{About: p.GetAbout(), Group: kit.T("This program"), Actions: actions},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.Strong(p.GetTitle()), kit.Badge(words, tone), kit.Quiet(p.GetFeature())),
			note,
			scroll(asked, kit.Facts(programFacts(p)...), offers(p)),
		)
	})
})

// newest shows the changes that updating one program would make.
func newest(r *packagesv1.UpdatesResponse) element.Node {
	var facts []kit.Fact
	for _, n := range r.GetPrograms() {
		words, tone := newerWords(n)
		facts = append(facts, kit.Fact{Label: n.GetName(), Value: words, Tone: tone})
	}
	facts = append(facts, extraFacts(r)...)
	if len(facts) == 0 {
		return kit.Toned(kit.T("There is no newer version."), style.Success)
	}
	return kit.Facts(facts...)
}

// programFacts returns a program's details.
func programFacts(p *packagesv1.Program) []kit.Fact {
	kind := kit.T("Program")
	switch {
	case p.GetPython():
		kind = kit.T("Python packages")
	case p.GetKept():
		kind = kit.T("Files kept by its feature")
	}
	var role string
	switch {
	case p.GetKept():
	case p.GetDefault():
		role = kit.T("It is installed along with everything icebath needs, unless you remove it.")
	case p.GetOptional():
		role = kit.T("It is installed when something needs it or you ask for it.")
	default:
		role = kit.T("icebath needs it.")
	}
	facts := []kit.Fact{
		{Label: kit.T("Name"), Value: p.GetName()},
		{Label: kit.T("Kind"), Value: kind},
		{Label: kit.T("Installed version"), Value: p.GetVersion()},
		{Label: kit.T("Pinned version"), Value: p.GetPinned()},
		{Label: kit.T("Version of this build"), Value: p.GetBuild()},
		{Label: kit.T("Location"), Value: p.GetSystem()},
		{Label: kit.T("When it is installed"), Value: role},
		{Label: kit.T("Used by this profile"), Value: yes(p.GetUsed())},
		{Label: kit.T("Used by other profiles"), Value: yes(p.GetShared())},
		{Label: kit.T("Removed by you"), Value: yes(p.GetRemoved())},
		{Label: kit.T("Needed by"), Value: strings.Join(p.GetNeededBy(), ", ")},
		{Label: kit.T("Newer than this build"), Value: yes(p.GetUpdated())},
		{Label: kit.T("Comes with icebath"), Value: yes(p.GetProvided()), Hint: kit.T("The system package that installed icebath includes it.")},
		{Label: kit.T("Not supported"), Value: p.GetUnsupported(), Tone: style.Warning},
	}
	if p.GetKept() {
		facts = append(facts, kit.Fact{Label: kit.T("Size"), Value: kit.Size(float64(p.GetSize()))})
	}
	return facts
}

// offers describes each of a program's actions.
func offers(p *packagesv1.Program) element.Node {
	var facts []kit.Fact
	for _, a := range p.GetActions() {
		if label, _ := verbLabel(a.GetVerb()); label != "" {
			facts = append(facts, kit.Fact{Label: label, Value: a.GetAbout() + "."})
		}
	}
	if len(facts) == 0 {
		return nil
	}
	return kit.Section(kit.T("Available actions"), kit.Facts(facts...))
}
