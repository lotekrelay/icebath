package programs

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// useList fetches the programs, and fetches them again after every run.
func useList(c *state.Ctx, d desk) kit.Query[*packagesv1.ListResponse] {
	listed := kit.UseQuery(c, func(ctx context.Context) (*packagesv1.ListResponse, error) {
		return d.client().List(ctx, &packagesv1.ListRequest{Profile: d.profile})
	}, d.profile)
	useChanges(c, listed.Reload)
	return listed
}

// standing describes a program's state on the server's computer.
func standing(p *packagesv1.Program) (string, style.Tone) {
	switch p.GetState() {
	case packagesv1.State_STATE_ABSENT:
		if p.GetRemoved() {
			return kit.T("Removed"), style.Neutral
		}
		return kit.T("Not installed"), style.Neutral
	case packagesv1.State_STATE_CURRENT:
		if p.GetKept() {
			return kit.T("Stored"), style.Success
		}
		return kit.T("Installed"), style.Success
	case packagesv1.State_STATE_OUTDATED:
		return kit.T("Outdated"), style.Warning
	case packagesv1.State_STATE_BROKEN:
		return kit.T("Broken"), style.Danger
	case packagesv1.State_STATE_UNSUPPORTED:
		return kit.T("Unsupported"), style.Neutral
	case packagesv1.State_STATE_SYSTEM:
		if p.GetSystem() == "" {
			return kit.T("Missing"), style.Warning
		}
		return kit.T("On this system"), style.Success
	}
	return kit.T("Unknown"), style.Neutral
}

// here reports whether a program is on the server's computer, in any state.
func here(p *packagesv1.Program) bool {
	switch p.GetState() {
	case packagesv1.State_STATE_CURRENT, packagesv1.State_STATE_OUTDATED, packagesv1.State_STATE_BROKEN:
		return true
	case packagesv1.State_STATE_SYSTEM:
		return p.GetSystem() != ""
	}
	return false
}

// tally summarizes the number of programs and their states in one line.
func tally(programs []*packagesv1.Program) string {
	there, old, broken := 0, 0, 0
	for _, p := range programs {
		if here(p) {
			there++
		}
		switch p.GetState() {
		case packagesv1.State_STATE_OUTDATED:
			old++
		case packagesv1.State_STATE_BROKEN:
			broken++
		}
	}
	said := kit.T("%d of %d programs are on the server's computer.", there, len(programs))
	if old > 0 {
		said += " " + kit.N(old, "%d is outdated.", "%d are outdated.", old)
	}
	if broken > 0 {
		said += " " + kit.N(broken, "%d is broken.", "%d are broken.", broken)
	}
	return said
}

// listProps are the props of listTab.
type listProps struct {
	desk
	programs []*packagesv1.Program
	reload   func()
}

// listTab is the program table, with actions for each program and for all of them.
var listTab = component.New(func(c *state.Ctx, props listProps) element.Node {
	d := props.desk
	present, setPresent := state.UseState(c, false)
	selected, choose := state.UseState(c, "")
	shown := props.programs
	narrow := kit.Action{Label: kit.T("Show only installed"), Key: "f", Do: func() { setPresent(true) }}
	if present {
		shown = nil
		for _, p := range props.programs {
			if here(p) {
				shown = append(shown, p)
			}
		}
		narrow = kit.Action{Label: kit.T("Show all"), Key: "f", Do: func() { setPresent(false) }}
	}
	actions := append(d.wide(), narrow, kit.Action{Label: kit.T("Reload"), Key: "r", Do: props.reload})
	return kit.Body(kit.BodyProps{Plain: true, Actions: actions},
		kit.Quiet(tally(props.programs)),
		component.Responsive(component.Props{Key: "programs", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*packagesv1.Program]{
				{Title: kit.T("State"), Width: 14, Text: func(p *packagesv1.Program) string { return first(standing(p)) },
					Tone: func(p *packagesv1.Program) style.Tone { return second(standing(p)) }},
				{Title: kit.T("Program"), Width: style.Fr(3), Text: (*packagesv1.Program).GetTitle},
				{Title: kit.T("Version"), Width: 14, Text: func(p *packagesv1.Program) string {
					if p.GetKept() && p.GetSize() > 0 {
						return kit.Size(float64(p.GetSize()))
					}
					return kit.Or(p.GetVersion(), "-")
				}},
				{Title: kit.T("Used by"), Width: style.Fr(2), Text: (*packagesv1.Program).GetFeature},
			}
			if size.W >= 96 {
				columns = append(columns, kit.Column[*packagesv1.Program]{Title: kit.T("Description"), Width: style.Fr(4), Quiet: true,
					Text: (*packagesv1.Program).GetAbout})
			}
			return kit.Table(kit.TableProps[*packagesv1.Program]{
				Label: kit.T("Programs"), Group: kit.T("This program"), Items: shown, Key: (*packagesv1.Program).GetName,
				Selected: state.Bind(selected, choose), Filter: true, Columns: columns,
				Empty:   kit.T("No programs are installed. \"Install missing programs\" installs everything icebath needs."),
				OnOpen:  func(p *packagesv1.Program) { d.open(p.GetName(), p.GetTitle()) },
				Actions: d.actions,
			})
		}),
	)
})

// open shows a program's page.
func (d desk) open(name, title string) {
	d.env.Push(kit.Or(title, name), programPage(programProps{desk: d, name: name}))
}

// wide returns the actions that apply to all programs at once.
func (d desk) wide() []kit.Action {
	return []kit.Action{
		{Label: kit.T("Install missing programs"), Key: "a", Primary: true, Do: func() {
			d.install(kit.T("Install missing programs"), &packagesv1.InstallRequest{})
		}},
		{Label: kit.T("Install with options"), Key: "o", Do: d.installForm},
		{Label: kit.T("Check all"), Key: "k", Do: func() {
			d.run(kit.T("Check all programs"), func(ctx context.Context) (events, error) {
				return d.client().Check(ctx, &packagesv1.CheckRequest{Profile: d.profile})
			})
		}},
		{Label: kit.T("Python environment"), Key: "y", Do: d.environmentForm},
		{Label: kit.T("Clean up"), Key: "l",
			Confirm: kit.T("Delete unused downloads and Python environments for every profile on this computer?"),
			Do: func() {
				d.run(kit.T("Clean up"), func(ctx context.Context) (events, error) {
					return d.client().Clean(ctx, &packagesv1.CleanRequest{Profile: d.profile})
				})
			}},
	}
}

// install starts an install. Its request gets an ID, so that the client can find the install again if the connection breaks.
func (d desk) install(title string, request *packagesv1.InstallRequest) {
	request = proto.Clone(request).(*packagesv1.InstallRequest)
	request.Profile = d.profile
	if request.GetRequestId() == "" {
		request.RequestId = uuid.NewString()
	}
	d.task(title, true, func(ctx context.Context) (events, error) { return d.client().Install(ctx, request) })
}

// targets are the systems available for staging programs.
var targets = []string{
	"win32-x64", "win32-arm64", "linux-x64", "linux-arm64", "linux-x64-musl", "linux-arm64-musl", "linux-arm64-bionic", "darwin-x64",
	"darwin-arm64", "linux-arm-bionic", "linux-x64-bionic", "linux-x86-bionic",
}

// installForm asks for the programs to install and the install options.
func (d desk) installForm() {
	systems := make([]kit.Choice, len(targets))
	for i, t := range targets {
		systems[i] = kit.Choice{Value: t}
	}
	d.env.Ask(kit.T("Install programs"), kit.FormProps{
		Message: &packagesv1.InstallRequest{}, Yes: kit.T("Install"),
		Labels: map[string]string{
			"names": kit.T("Programs"), "without": kit.T("Leave out"), "target": kit.T("For another system"),
			"trust": kit.T("Trust the recorded digests"), "again": kit.T("Install again"),
		},
		Hints: map[string]string{
			"names":   kit.T("Program names, one per line. Leave it empty to install everything icebath needs and the defaults you did not remove."),
			"without": kit.T("Default programs to leave out of this install and later ones, one per line. This only works when \"Programs\" is empty."),
			"target":  kit.T("Downloads the programs for that system without installing them on this one. Enter program names to use this."),
			"trust":   kit.T("Skips reading the installed programs' files again, which is faster."),
			"again":   kit.T("Installs the named programs again even if they work."),
		},
		Choices: map[string][]kit.Choice{"target": systems},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			d.install(kit.T("Install programs"), m.(*packagesv1.InstallRequest))
			return nil
		},
	})
}

// environmentForm asks for the contents of a separate Python environment, and prepares it.
func (d desk) environmentForm() {
	d.env.Ask(kit.T("Prepare a Python environment"), kit.FormProps{
		Message: &packagesv1.EnvironmentRequest{}, Yes: kit.T("Prepare"),
		Labels: map[string]string{
			"name": kit.T("Name"), "sets": kit.T("Python sets"), "requirements": kit.T("Packages"), "project": kit.T("Project folder"),
			"extras": kit.T("Project extras"), "groups": kit.T("Project dependency groups"),
		},
		Hints: map[string]string{
			"name":         kit.T("Letters, digits, dots, dashes and underscores. Using the same name again reuses the environment."),
			"sets":         kit.T("Python sets from the program list to take packages from, one per line."),
			"requirements": kit.T("Packages with their versions, such as requests>=2, one per line."),
			"project":      kit.T("A folder on the server's computer with a pyproject.toml and a uv.lock, used instead of sets and packages."),
			"extras":       kit.T("Only with a project folder, one per line."),
			"groups":       kit.T("Only with a project folder. Enter groups such as test, one per line."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			request := m.(*packagesv1.EnvironmentRequest)
			request.Profile = d.profile
			d.run(kit.T("Python environment %s", request.GetName()), func(ctx context.Context) (events, error) {
				return d.client().Environment(ctx, request)
			})
			return nil
		},
	})
}
