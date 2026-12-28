package programs

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1/lspv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// lspSettings is the settings section for the language servers.
const lspSettings = "tools.lsp"

// bench is the context shared by all parts of the language server view.
type bench struct {
	env     *kit.Env
	profile string // The profile given in the view's argument. Empty means the window's profile.
}

// client returns a client for the language server service.
func (b bench) client() lspv1connect.LspServiceClient {
	return lspv1connect.NewLspServiceClient(b.env.Conn())
}

// serverOf returns the profile and the language server given in the argument to /lsp. An empty ID means all language servers.
func serverOf(arg string) (profile, id string) {
	profile, words := aim(arg)
	if len(words) == 0 {
		return profile, ""
	}
	switch strings.ToLower(words[0]) {
	case "status", "install-all", "stop", "add", "trust":
		return profile, ""
	case "install", "which", "remove", "on", "off":
		if len(words) > 1 {
			return profile, words[1]
		}
		return profile, ""
	}
	return profile, words[0]
}

// useServers fetches the language servers' status, and fetches it again after every change made in this program.
func useServers(c *state.Ctx, b bench) kit.Query[*lspv1.StatusResponse] {
	listed := kit.UseQuery(c, func(ctx context.Context) (*lspv1.StatusResponse, error) {
		return b.client().Status(ctx, &lspv1.StatusRequest{Profile: b.profile})
	}, b.profile)
	useChanges(c, listed.Reload)
	return listed
}

// servers is the language server view. It shows all language servers, or only the server given in its argument.
var servers = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	profile, start := serverOf(arg)
	id, setID := state.UseState(c, start)
	b := bench{env: env, profile: profile}
	listed := useServers(c, b)
	if id != "" {
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
			{Label: kit.T("All language servers"), Key: "b", Do: func() { setID("") }},
		}}, serverPage(serverProps{bench: b, id: id}))
	}
	r := listed.Value
	return kit.Body(kit.BodyProps{
		About: kit.T("Language servers run on the server's computer and check the code the agent writes."),
		Actions: []kit.Action{
			{Label: kit.T("Add your own"), Key: "a", Do: b.add},
			{Label: kit.T("Install all"), Key: "n", Primary: true, Do: func() {
				b.install(kit.T("Install all language servers"), &lspv1.InstallRequest{All: true})
			}},
			{Label: kit.T("Stop all"), Key: "s", Disabled: len(r.GetClients()) == 0,
				Confirm: kit.T("Stop every running language server? They start again after the next edit."),
				Run: func(ctx context.Context) error {
					answer, err := b.client().Stop(ctx, &lspv1.StopRequest{Profile: b.profile, RequestId: uuid.NewString()})
					if err == nil {
						changed()
						env.Done(kit.N(answer.GetStopped(), "%d language server was stopped", "%d language servers were stopped", answer.GetStopped()))
					}
					return err
				}},
			{Label: kit.T("Trust the skipped folders"), Key: "t", Tone: style.Warning, Disabled: len(r.GetSkipped()) == 0,
				Confirm: kit.T("Trust %s? The language servers then run the projects' own tools from there.", list(r.GetSkipped())),
				Run: func(ctx context.Context) error {
					answer, err := b.client().Trust(ctx, &lspv1.TrustRequest{Profile: b.profile, RequestId: uuid.NewString()})
					if err == nil {
						changed()
						env.Notify(style.Success, kit.T("The folders are trusted"), list(answer.GetFolders()))
					}
					return err
				}},
			{Label: kit.T("Settings"), Key: "g", Do: func() { env.Open(kit.SettingsView, lspSettings) }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		},
	},
		profileNote(profile),
		kit.Load(listed, func(r *lspv1.StatusResponse) element.Node {
			return fill(lspNotes(r), serverTable(b, r), lspFacts(r))
		}),
	)
})

// lspNotes shows whether the checks are on and any problems that keep a server from working.
func lspNotes(r *lspv1.StatusResponse) element.Node {
	var all []element.Node
	if !r.GetChecking() {
		all = append(all, kit.Banner(style.Warning, kit.T("The checks are off. \"Settings\" turns them on.")))
	}
	if len(r.GetSkipped()) > 0 {
		all = append(all, kit.Banner(style.Warning, kit.T("Skipped because they are not trusted: %s.", list(r.GetSkipped()))))
	}
	if r.GetExcludeRootsInvalid() {
		all = append(all, kit.Banner(style.Danger,
			kit.T("The setting for excluded folders is not a list, so every folder is skipped. You can fix it in \"Settings\".")))
	}
	for _, w := range r.GetWarnings() {
		all = append(all, kit.Banner(style.Warning, clean(w)))
	}
	if len(all) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// lspFacts summarizes how the checks work.
func lspFacts(r *lspv1.StatusResponse) element.Node {
	waits := kit.T("Up to %s for the edited file", seconds(r.GetWaitTimeout()))
	if r.GetWaitMode() == "full" {
		waits = kit.T("Up to %s for the whole project", seconds(r.GetWaitTimeout()))
	}
	missing := kit.T("Installed when a file needs them")
	if !r.GetInstallWhenNeeded() {
		missing = kit.T("Not used until you install them")
	}
	again := kit.T("Only after a restart")
	if r.GetBrokenRetrySeconds() > 0 {
		again = kit.T("After %s", seconds(r.GetBrokenRetrySeconds()))
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Missing servers"), Value: missing},
		kit.Fact{Label: kit.T("Wait after an edit"), Value: waits,
			Hint: kit.T("If a server is still starting, the wait is up to %s.", seconds(r.GetWarmupTimeout()))},
		kit.Fact{Label: kit.T("Retry after a failure"), Value: again},
		kit.Fact{Label: kit.T("Trusted folders"), Value: list(r.GetTrustedWorkspaces())},
		kit.Fact{Label: kit.T("Excluded folders"), Value: list(r.GetExcludeRoots())},
	)
}

// off reports whether a language server is turned off.
func off(r *lspv1.StatusResponse, s *lspv1.Server) bool {
	return slices.Contains(r.GetDisabled(), s.GetId()) || s.GetState() == "Off"
}

// serverState describes a language server's state.
func serverState(s *lspv1.Server) (string, style.Tone) {
	switch s.GetState() {
	case "Running":
		return kit.T("Running"), style.Success
	case "Installed":
		return kit.T("Installed"), style.Success
	case "Not installed":
		return kit.T("Not installed"), style.Neutral
	case "Off":
		return kit.T("Off"), style.Warning
	case "Failed":
		return kit.T("Failed"), style.Danger
	}
	return s.GetState(), style.Neutral
}

// serverTable lists the language servers.
func serverTable(b bench, r *lspv1.StatusResponse) element.Node {
	return kit.Table(kit.TableProps[*lspv1.Server]{
		Label: kit.T("Language servers"), Group: kit.T("This language server"), Items: r.GetServers(), Key: (*lspv1.Server).GetId, Filter: true,
		Columns: []kit.Column[*lspv1.Server]{
			{Title: kit.T("State"), Width: 14, Text: func(s *lspv1.Server) string { return first(serverState(s)) },
				Tone: func(s *lspv1.Server) style.Tone { return second(serverState(s)) }},
			{Title: kit.T("Server"), Width: style.Fr(2), Text: (*lspv1.Server).GetId},
			{Title: kit.T("Files"), Width: style.Fr(2), Text: func(s *lspv1.Server) string { return strings.Join(s.GetExtensions(), " ") }},
			{Title: kit.T("Description"), Width: style.Fr(4), Quiet: true, Text: func(s *lspv1.Server) string {
				if s.GetAdded() {
					return kit.T("Your own: %s", s.GetCommand())
				}
				return s.GetDescription()
			}},
		},
		OnOpen: func(s *lspv1.Server) {
			b.env.Push(s.GetId(), serverPage(serverProps{bench: b, id: s.GetId()}))
		},
		Actions: func(s *lspv1.Server) []kit.Action { return b.actions(r, s) },
	})
}

// actions returns the actions for a language server.
func (b bench) actions(r *lspv1.StatusResponse, s *lspv1.Server) []kit.Action {
	id := s.GetId()
	turn := kit.Action{Label: kit.T("Turn off"), Key: "o", Run: func(ctx context.Context) error { return b.turn(ctx, id, false) }}
	if off(r, s) {
		turn = kit.Action{Label: kit.T("Turn on"), Key: "o", Run: func(ctx context.Context) error { return b.turn(ctx, id, true) }}
	}
	remove := kit.Action{
		Label: kit.T("Clear your settings"), Key: "d", Tone: style.Danger,
		Confirm: kit.T("Clear your settings for %s? It then uses icebath's defaults. Its program stays installed.", id),
	}
	if s.GetAdded() {
		remove.Label = kit.T("Remove")
		remove.Confirm = kit.T("Remove the language server %s and its command? Its files will no longer be checked.", id)
	}
	remove.Run = func(ctx context.Context) error {
		_, err := b.client().Remove(ctx, &lspv1.RemoveRequest{Profile: b.profile, Server: id, RequestId: uuid.NewString()})
		if err == nil {
			changed()
			b.env.Done(kit.T("The settings for %s were removed", id))
		}
		return err
	}
	return []kit.Action{
		{Label: kit.T("Install"), Key: "i", Hidden: !s.GetInstallable(), Do: func() {
			b.install(kit.T("Install %s", id), &lspv1.InstallRequest{Server: id})
		}},
		turn,
		{Label: kit.T("Find its program"), Key: "w", Run: func(ctx context.Context) error {
			answer, err := b.client().Which(ctx, &lspv1.WhichRequest{Profile: b.profile, Server: id})
			if err != nil {
				return err
			}
			said := kit.T("%s is not installed.", id)
			if answer.GetPath() != "" {
				said = kit.T("%s runs %s.", id, clean(answer.GetPath()))
			}
			b.env.Show(id, component.Text(said))
			return nil
		}},
		{Label: kit.T("Show the program"), Key: "p", Hidden: s.GetProgram() == "", Do: func() {
			argument := "show " + s.GetProgram()
			if b.profile != "" {
				argument = "@" + b.profile + " " + argument
			}
			b.env.Open("programs", argument)
		}},
		remove,
	}
}

// turn turns a language server on or off.
func (b bench) turn(ctx context.Context, id string, on bool) error {
	_, err := b.client().Turn(ctx, &lspv1.TurnRequest{Profile: b.profile, Server: id, On: on})
	if err != nil {
		return err
	}
	changed()
	if on {
		b.env.Done(kit.T("%s is on", id))
	} else {
		b.env.Done(kit.T("%s is off", id))
	}
	return nil
}

// add shows a form for a custom language server and adds the server.
func (b bench) add() {
	b.env.Ask(kit.T("Add a language server"), kit.FormProps{
		Message: &lspv1.AddRequest{}, Yes: kit.T("Add"),
		Labels: map[string]string{"name": kit.T("Name"), "command": kit.T("Command"), "types": kit.T("Files it checks")},
		Hints: map[string]string{
			"name":    kit.T("A name for the language server. It must not be in use already."),
			"command": kit.T("The command that starts it on the server's computer, such as mylsp --stdio."),
			"types":   kit.T("File extensions separated by commas, such as .foo, .bar."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*lspv1.AddRequest)
			request.Profile = b.profile
			if _, err := b.client().Add(ctx, request); err != nil {
				return err
			}
			changed()
			b.env.Done(kit.T("%s was added", request.GetName()))
			return nil
		},
	})
}

// serverProps are the props of serverPage.
type serverProps struct {
	bench
	id string
}

// serverPage shows one language server.
var serverPage = component.New(func(c *state.Ctx, props serverProps) element.Node {
	b := props.bench
	listed := useServers(c, b)
	return kit.Load(listed, func(r *lspv1.StatusResponse) element.Node {
		at := slices.IndexFunc(r.GetServers(), func(s *lspv1.Server) bool { return strings.EqualFold(s.GetId(), props.id) })
		if at < 0 {
			return kit.Empty(kit.T("There is no language server \"%s\".", props.id))
		}
		s := r.GetServers()[at]
		words, tone := serverState(s)
		return kit.Body(kit.BodyProps{About: s.GetDescription(), Group: kit.T("This language server"),
			Actions: append(b.actions(r, s), kit.Action{Label: kit.T("Reload"), Key: "r", Do: listed.Reload})},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(s.GetId()), kit.Badge(words, tone)),
			scroll(kit.Facts(serverFacts(r, s)...)),
		)
	})
})

// serverFacts returns a language server's details.
func serverFacts(r *lspv1.StatusResponse, s *lspv1.Server) []kit.Fact {
	safe := kit.T("Only in folders you trust")
	if s.GetUntrustedSafe() {
		safe = kit.T("In every folder")
	}
	facts := []kit.Fact{
		{Label: kit.T("Files"), Value: strings.Join(s.GetExtensions(), ", ")},
		{Label: kit.T("Runs"), Value: clean(s.GetPath())},
		{Label: kit.T("Your command"), Value: clean(s.GetCommand())},
		{Label: kit.T("How to install it"), Value: clean(s.GetInstall())},
		{Label: kit.T("Starts"), Value: safe},
		{Label: kit.T("Fallback for"), Value: s.GetStandsInFor()},
		{Label: kit.T("Runs in"), Value: strings.Join(s.GetRunning(), "\n"), Tone: style.Success},
		{Label: kit.T("Failed in"), Value: strings.Join(s.GetFailed(), "\n"), Tone: style.Danger},
		{Label: kit.T("Tries again in"), Value: s.GetRetry()},
		{Label: kit.T("Skipped, not trusted"), Value: strings.Join(s.GetSkipped(), "\n"), Tone: style.Warning},
		{Label: kit.T("Left to the main server"), Value: strings.Join(s.GetDeclined(), "\n")},
	}
	for _, client := range r.GetClients() {
		if client.GetServer() == s.GetId() {
			folders := append([]string{client.GetRoot()}, client.GetFolders()...)
			facts = append(facts, kit.Fact{Label: kit.T("Process"), Value: kit.T("%s in %s", kit.Humanize(client.GetState()), list(folders))})
		}
	}
	return facts
}

// install installs language servers as a task. If a setting blocks some of them, it offers to change that setting.
func (b bench) install(title string, request *lspv1.InstallRequest) {
	request = proto.Clone(request).(*lspv1.InstallRequest)
	request.Profile, request.RequestId = b.profile, uuid.NewString()
	var needs []*lspv1.Need
	b.env.Task(kit.Task{Title: title,
		Run: func(ctx context.Context, log *kit.Log) error {
			outcome, err := b.follow(ctx, log, request)
			needs = outcome.GetNeeds()
			return err
		},
		Done: func(error) {
			changed()
			if slices.ContainsFunc(needs, func(n *lspv1.Need) bool { return n.GetSetting() != "" }) {
				b.unblock(title, request, needs)
			}
		},
	})
}
