package security

import (
	"context"

	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// backendSetting is the setting key for the place where commands run.
const backendSetting = "terminal.backend"

// places makes the server calls for the view that shows where commands can run.
type places struct {
	env     *kit.Env
	profile string
	folder  string            // Folder on the server's computer that can contain project settings for a place
	pulse   *state.Store[int] // Incremented after every change
}

func (p places) client() terminalv1connect.BackendServiceClient {
	return terminalv1connect.NewBackendServiceClient(p.env.Conn())
}

// use fetches the places, and fetches them again after every change.
func (p places) use(c *state.Ctx) kit.Query[*terminalv1.BackendsResponse] {
	listed := kit.UseQuery(c, func(ctx context.Context) (*terminalv1.BackendsResponse, error) {
		return p.client().Backends(ctx, &terminalv1.BackendsRequest{Profile: p.profile, Folder: p.folder})
	}, p.profile, p.folder)
	useAgain(c, listed.Reload, state.Use(c, p.pulse))
	return listed
}

// prepare gets a place ready and shows the output in a log.
func (p places) prepare(b *terminalv1.Backend) {
	p.env.Task(kit.Task{
		Title: kit.T("Prepare %s", b.GetTitle()),
		Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Getting the place ready"), 0, 0)
			stream, err := p.client().Prepare(ctx, &terminalv1.PrepareRequest{Backend: b.GetName(), Profile: p.profile, Folder: p.folder})
			if err != nil {
				return err
			}
			wrong := ""
			if err := kit.Each(stream, func(r *terminalv1.PrepareResponse) {
				if r.GetLine() != "" {
					log.Raw(r.GetLine())
				}
				if r.GetDone() {
					wrong = r.GetError()
				}
			}); err != nil {
				return err
			}
			if wrong != "" {
				return failed(log, wrong)
			}
			log.Say(style.Success, kit.T("%s is prepared.", b.GetTitle()))
			return nil
		},
		Done: func(error) { beat(p.pulse) },
	})
}

// actions returns the actions for a place.
func (p places) actions(b *terminalv1.Backend) []kit.Action {
	question := kit.T("Run the agent's commands on \"%s\", starting with the next command?", b.GetTitle())
	if !b.GetReady() {
		question += " " + kit.T("It is not ready: %s", kit.Or(b.GetWhy(), b.GetState()))
	}
	return []kit.Action{
		{Label: kit.T("Run commands here"), Key: "u", Primary: true, Disabled: b.GetSelected(), Confirm: question, Tone: style.Warning,
			Run: func(ctx context.Context) error {
				answer, err := p.client().Use(ctx, &terminalv1.UseRequest{Backend: b.GetName(), Profile: p.profile, Folder: p.folder})
				if err != nil {
					return err
				}
				tone := style.Success
				if answer.GetHeld() {
					tone = style.Warning
				}
				beat(p.pulse)
				p.env.Notify(tone, kit.T("Where commands run"), answer.GetNote())
				return nil
			}},
		{Label: kit.T("Prepare it"), Key: "p", Hidden: !b.GetPrepares(),
			Confirm: kit.Or(b.GetReadies(), kit.T("Get this place ready before its first command?")),
			Do:      func() { p.prepare(b) }},
		{Label: kit.T("Its settings"), Key: "s", Hidden: b.GetSection() == "", Do: func() { p.env.Open(kit.SettingsView, b.GetSection()) }},
	}
}

// standing returns a place's state and its tone.
func standing(b *terminalv1.Backend) (string, style.Tone) {
	switch {
	case b.GetReady():
		return b.GetState(), style.Success
	case b.GetMissing():
		return b.GetState(), style.Danger
	}
	return b.GetState(), style.Warning
}

// sandboxView shows the places where commands can run. Its argument is [@profile] [status | list | use <place> | <place>].
var sandboxView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	profile, rest := splitProfile(arg)
	wanted, ref := splitVerb(rest)
	if wanted == "use" {
		wanted = ref
	}
	p := places{env: env, profile: profile, folder: serverFolder(env, kit.UseSession(c)), pulse: usePulse(c)}
	listed := p.use(c)
	return kit.Body(kit.BodyProps{
		About: kit.T("The agent's commands run on the server's computer, or in a sandbox that isolates them from it."),
		Actions: []kit.Action{
			{Label: kit.T("Check again"), Key: "r", Disabled: listed.Pending, Do: listed.Reload},
			{Label: kit.T("Command settings"), Key: "o", Do: func() { env.Open(kit.SettingsView, "terminal") }},
		},
	},
		aboutProfile(profile),
		kit.Load(listed, func(r *terminalv1.BackendsResponse) element.Node {
			held := ""
			if r.GetVariable() != "" {
				held = kit.T("The environment variable %s sets where commands run and overrides your choice here.", r.GetVariable())
			}
			rows := r.GetBackends()
			if wanted == "" || wanted == "status" || wanted == "list" {
				for _, b := range rows {
					if b.GetSelected() {
						wanted = b.GetName()
					}
				}
			}
			return column(banners(style.Warning, held), lead(kit.Table(kit.TableProps[*terminalv1.Backend]{
				Label: kit.T("Places"), Items: rows, Key: (*terminalv1.Backend).GetName,
				Selected: startRow(rows, (*terminalv1.Backend).GetName, wanted),
				Empty:    kit.T("The server does not have a place to run commands."),
				Columns: []kit.Column[*terminalv1.Backend]{
					{Title: kit.T("In use"), Width: 9, Text: func(b *terminalv1.Backend) string {
						if b.GetSelected() {
							return kit.T("Yes")
						}
						return ""
					}, Tone: func(*terminalv1.Backend) style.Tone { return style.Primary }},
					{Title: kit.T("Place"), Width: style.Fr(1), Text: (*terminalv1.Backend).GetTitle},
					{Title: kit.T("State"), Width: 12,
						Text: func(b *terminalv1.Backend) string { word, _ := standing(b); return word },
						Tone: func(b *terminalv1.Backend) style.Tone { _, tone := standing(b); return tone }},
					{Title: kit.T("About"), Width: style.Fr(3), Quiet: true, Text: func(b *terminalv1.Backend) string {
						return kit.Or(b.GetWhy(), b.GetAbout())
					}},
				},
				OnOpen: func(b *terminalv1.Backend) {
					env.Push(b.GetTitle(), placePage(placeProps{places: p, name: b.GetName()}))
				},
				Actions: p.actions,
			})))
		}),
	)
})

type placeProps struct {
	places places
	name   string
}

// placePage shows a place and all its checks.
var placePage = component.New(func(c *state.Ctx, props placeProps) element.Node {
	listed := props.places.use(c)
	return kit.Load(listed, func(r *terminalv1.BackendsResponse) element.Node {
		for _, b := range r.GetBackends() {
			if b.GetName() == props.name {
				return placeBody(placeBodyProps{places: props.places, place: b})
			}
		}
		return kit.Empty(kit.T("The server no longer has this place."))
	})
})

type placeBodyProps struct {
	places places
	place  *terminalv1.Backend
}

var placeBody = component.New(func(c *state.Ctx, props placeBodyProps) element.Node {
	env, b := kit.Use(c), props.place
	state, tone := standing(b)
	parts := []element.Node{kit.Facts(
		kit.Fact{Label: kit.T("State"), Value: state, Tone: tone},
		kit.Fact{Label: kit.T("Why"), Value: b.GetWhy()},
		kit.Fact{Label: kit.T("In use"), Value: yesNo(b.GetSelected())},
		kit.Fact{Label: kit.T("Description"), Value: b.GetAbout()},
		kit.Fact{Label: kit.T("Preparation"), Value: b.GetReadies()},
		kit.Fact{Label: kit.T("Name"), Value: b.GetName()},
	)}
	for _, check := range b.GetChecks() {
		result, tone := kit.T("Passed"), style.Success
		if !check.GetOk() {
			result, tone = kit.T("Failed"), style.Danger
		}
		var fix element.Node
		if check.GetSetting() != "" {
			fix = kit.Buttons(kit.Action{Label: kit.T("Open the setting %s", check.GetSetting()),
				Do: func() { env.Open(kit.SettingsView, check.GetSetting()) }})
		}
		parts = append(parts, kit.Section(check.GetLabel(), kit.Facts(
			kit.Fact{Label: kit.T("Check"), Value: result, Tone: tone},
			kit.Fact{Label: kit.T("State"), Value: check.GetState()},
			kit.Fact{Label: kit.T("Details"), Value: check.GetDetail()},
			kit.Fact{Label: kit.T("How to fix it"), Value: check.GetFix()},
		), fix))
	}
	return kit.Body(kit.BodyProps{Actions: props.places.actions(b), Group: kit.T("This place"), Scroll: true}, parts...)
})
