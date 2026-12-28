package storage

import (
	"context"
	"strings"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// sessionPartProps are the props of sessionPart.
type sessionPartProps struct {
	k      *knowing
	render func(id, profile string) *element.Element // Returns the content for a session
	none   bool                                      // The part also has content without a session
}

// sessionPart is an insights tab about a single session: the chat's session or another chosen session.
var sessionPart = component.New(func(c *state.Ctx, props sessionPartProps) element.Node {
	env := kit.Use(c)
	chat, picked := kit.UseSession(c), state.Use(c, props.k.session)
	id, profile, title := picked.id, props.k.profile, picked.title
	if id == "" && props.k.profile == "" {
		id, profile, title = chat.ID, chat.Profile, kit.Or(chat.Title, kit.T("The chat's session"))
	}
	var content element.Node
	if id == "" && !props.none {
		content = kit.Empty(kit.T("The chat has no session yet. Choose a session to see it here."))
	} else {
		content = component.Col(component.Props{Key: profile + "/" + id, Style: kit.Fill}, props.render(id, profile))
	}
	if id == "" {
		title = ""
		if props.none {
			title = kit.T("Inventory for a new session")
		}
	}
	return kit.Body(kit.BodyProps{Plain: true, About: title, Actions: []kit.Action{
		{Label: kit.T("Choose a session"), Key: "s", Do: func() {
			pickSession(env, kit.T("Which session"), props.k.profile, func(_ context.Context, s *sessionsv1.Session) error {
				props.k.session.Set(chosenOf(s))
				return nil
			})
		}},
		{Label: kit.T("The chat's session"), Key: "c", Hidden: picked.id == "", Do: func() { props.k.session.Set(chosen{}) }},
	}}, content)
})

// aboutSession identifies a session.
type aboutSession struct {
	id, profile string
}

// recapPage shows the recent activity in a session.
func recapPage(id, profile string) *element.Element {
	return recap(aboutSession{id: id, profile: profile})
}

var recap = component.New(func(c *state.Ctx, props aboutSession) element.Node {
	env := kit.Use(c)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.RecapResponse, error) {
		return stored(env).Recap(ctx, &sessionsv1.RecapRequest{Id: props.id, Profile: props.profile})
	}, props.id, props.profile)
	return kit.Body(kit.BodyProps{Group: kit.T("This session"), Actions: []kit.Action{
		{Label: kit.T("Open in the chat"), Key: "o", Do: func() { env.OpenSession(props.id, props.profile) }},
		{Label: kit.T("Copy the recap"), Key: "y", Disabled: !read.Loaded, Do: func() { env.Copy(read.Value.GetText()) }},
		{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
	}},
		kit.Load(read, func(r *sessionsv1.RecapResponse) element.Node {
			most := int32(0)
			for _, t := range r.GetTools() {
				most = max(most, t.GetCalls())
			}
			tools := make([]kit.Fact, len(r.GetTools()))
			for i, t := range r.GetTools() {
				tools[i] = kit.Fact{Label: t.GetName(), Node: barLine(int64(t.GetCalls()), int64(most), kit.Number(t.GetCalls()))}
			}
			var used, files element.Node
			if len(tools) > 0 {
				used = kit.Section(kit.T("Recently used tools"), kit.Facts(tools...))
			}
			if len(r.GetFiles()) > 0 {
				files = kit.Section(kit.T("Recently touched files"), component.Text(strings.Join(r.GetFiles(), "\n")))
			}
			return scroll(
				kit.Facts(
					kit.Fact{Label: kit.T("Session"), Value: kit.Or(line(r.GetTitle()), props.id)},
					kit.Fact{Label: kit.T("Messages"), Value: kit.T("%d from you, %d from the agent, %d tool results", r.GetUserTurns(),
						r.GetAssistantTurns(), r.GetToolResults())},
					kit.Fact{Label: kit.T("Covered"), Value: kit.T("The latest %d from you and %d from the agent", r.GetRecentUserTurns(), r.GetRecentAssistantTurns())},
					kit.Fact{Label: kit.T("Your last message"), Value: r.GetLastAsk()},
					kit.Fact{Label: kit.T("Last reply"), Value: r.GetLastReply()},
				),
				used, files,
				kit.Section(kit.T("Recap as text"), kit.Quiet(r.GetText())),
			)
		}),
	)
})

// inventoryPage shows the model, tools and skills available to a session, or to a new session when id is empty.
func inventoryPage(id, profile string) *element.Element {
	return inventory(aboutSession{id: id, profile: profile})
}

var inventory = component.New(func(c *state.Ctx, props aboutSession) element.Node {
	env := kit.Use(c)
	surface, setSurface := state.UseState(c, "")
	folder, setFolder := state.UseState(c, "")
	cached, setCached := state.UseState(c, true)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.InventoryResponse, error) {
		where := folder
		if where == "" && props.id == "" {
			where = serverFolder(env)
		}
		return stored(env).Inventory(ctx, &sessionsv1.InventoryRequest{
			Id: props.id, Profile: props.profile, Directory: where, Platform: surface, Reconnect: cached,
		})
	}, props.id, props.profile, surface, folder, cached)
	return kit.Body(kit.BodyProps{Group: kit.T("Inventory"), Actions: []kit.Action{
		{Label: kit.T("Change the surface"), Key: "p", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Surface"), Label: kit.T("Name"), Value: surface, Placeholder: "telegram", Optional: true,
				Hint: kit.T("A client type or a chat app, such as webapp or telegram. If you leave it empty, the session's surface is used."),
				Submit: func(_ context.Context, value string) error {
					setSurface(strings.TrimSpace(value))
					return nil
				},
			})
		}},
		{Label: kit.T("Change the folder"), Key: "f", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Folder"), Label: kit.T("Folder on the server's computer"), Value: folder, Optional: true,
				Hint: kit.T("If you leave it empty, the session's folder is used."),
				Submit: func(_ context.Context, value string) error {
					setFolder(serverPath(env, value))
					return nil
				},
			})
		}},
		{Label: kit.T("Reload"), Key: "r", Do: func() {
			// The server would otherwise return its cached answer from the last few minutes.
			setCached(false)
			read.Reload()
		}},
	}},
		kit.Load(read, func(r *sessionsv1.InventoryResponse) element.Node {
			update := ""
			if r.UpdateBehind != nil && r.GetUpdateBehind() > 0 {
				update = kit.N(r.GetUpdateBehind(), "%d release behind. Update with %s.", "%d releases behind. Update with %s.",
					r.GetUpdateBehind(), kit.Or(r.GetUpdateCommand(), "/update"))
			}
			unknown := ""
			if names := r.GetUnknownToolsets(); len(names) > 0 {
				unknown = kit.T("These tool groups are set but nothing provides them: %s.", strings.Join(names, ", "))
			}
			window := ""
			if r.GetContextLength() > 0 {
				window = kit.T("%s tokens", kit.Number(r.GetContextLength()))
			}
			var prompt, off element.Node
			if all := r.GetWarnings(); len(all) > 0 {
				off = kit.Section(kit.T("Unavailable in this setup"), kit.Quiet(strings.Join(all, "\n")))
			}
			if r.GetSystemPrompt() != "" {
				prompt = kit.Section(kit.T("System prompt"), kit.Quiet(r.GetSystemPrompt()))
			}
			return scroll(
				said(style.Warning, unknown),
				kit.Facts(
					kit.Fact{Label: kit.T("Model"), Value: sum(r.GetModel(), r.GetProvider())},
					kit.Fact{Label: kit.T("Context window"), Value: window},
					kit.Fact{Label: kit.T("Folder"), Value: sum(r.GetDirectory(), r.GetBranch())},
					kit.Fact{Label: kit.T("Project"), Value: sum(r.GetProject().GetName(), r.GetProject().GetPath())},
					kit.Fact{Label: kit.T("Surface"), Value: r.GetPlatform()},
					kit.Fact{Label: "icebath", Value: sum(r.GetVersion(), r.GetReleaseDate())},
					kit.Fact{Label: kit.T("Update"), Value: update, Tone: style.Warning},
					kit.Fact{Label: kit.T("Tool groups"), Value: strings.Join(r.GetEnabledToolsets(), ", ")},
				),
				servers(r.GetMcpServers()),
				groups(kit.T("Tools (%d)", r.GetToolCount()), r.GetTools()),
				groups(kit.T("Skills"), r.GetSkills()),
				off,
				prompt,
			)
		}),
	)
})

// servers lists a session's MCP servers with their state.
func servers(all []*sessionsv1.InventoryServer) element.Node {
	if len(all) == 0 {
		return nil
	}
	facts := make([]kit.Fact, len(all))
	for i, s := range all {
		tone := style.ToneAuto
		switch s.GetStatus() {
		case "connected":
			tone = style.Success
		case "failed":
			tone = style.Danger
		}
		facts[i] = kit.Fact{Label: s.GetName(), Tone: tone,
			Value: sum(kit.Humanize(s.GetStatus()), kit.N(s.GetTools(), "%d tool", "%d tools", s.GetTools()), line(s.GetError()))}
	}
	return kit.Section(kit.T("MCP servers"), kit.Facts(facts...))
}

// groups lists named groups of things.
func groups(title string, all []*sessionsv1.InventoryGroup) element.Node {
	if len(all) == 0 {
		return nil
	}
	facts := make([]kit.Fact, len(all))
	for i, g := range all {
		facts[i] = kit.Fact{Label: kit.Or(g.GetName(), kit.T("Others")), Value: strings.Join(g.GetItems(), ", ")}
	}
	return kit.Section(title, kit.Facts(facts...))
}
