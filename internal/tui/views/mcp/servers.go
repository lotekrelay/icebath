package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// serversProps are the props of serversTab.
type serversProps struct {
	desk   desk
	listed *mcpv1.ListResponse
	row    string // Server to select first
}

// serversTab lists the profile's servers.
var serversTab = component.New(func(c *state.Ctx, props serversProps) element.Node {
	d, env := props.desk, props.desk.env
	session := kit.UseSession(c)
	selected, choose := state.UseState(c, props.row)
	servers := props.listed.GetServers()
	var waiting []string
	saved := false
	for _, s := range servers {
		if s.GetOauth() && s.GetEnabled() && !s.GetSignedIn() {
			waiting = append(waiting, s.GetName())
		}
		saved = saved || s.GetSignedIn()
	}
	actions := []kit.Action{
		{Label: kit.T("Add a server"), Key: "a", Primary: true, Do: func() { openAdd(d) }},
		{Label: kit.T("Add from settings"), Key: "n", Do: func() { openEditor(d, "", "") }},
		{Label: kit.T("Copy from this window's profile"), Hidden: d.profile == "", Do: func() { d.adopt(props.listed) }},
		{Label: kit.T("Reconnect the servers"), Key: "r", Disabled: len(servers) == 0, Do: func() { d.reconnectAll(session.ID, props.listed.GetRev()) }},
		{Label: kit.T("Sign in to all"), Hidden: len(waiting) < 2, Do: func() { d.signInAll(waiting, "") }},
		{Label: kit.T("Sign out of all"), Tone: style.Danger, Hidden: !saved,
			Confirm: kit.T("Remove the saved sign-ins for all MCP servers? The agent cannot use those servers until you sign in again."),
			Run:     func(ctx context.Context) error { return d.signOut(ctx, "") }},
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: actions},
		component.Responsive(component.Props{Key: "servers", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*mcpv1.Server]{
				{Title: kit.T("Server"), Width: style.Fr(2), Text: (*mcpv1.Server).GetName},
				{Title: kit.T("State"), Width: 16, Text: (*mcpv1.Server).GetShown, Tone: standing},
				{Title: kit.T("Tools"), Width: 9, Align: style.End, Text: func(s *mcpv1.Server) string { return kit.Number(s.GetTools()) }},
				{Title: kit.T("Reached at"), Width: style.Fr(4), Text: reach, Quiet: true},
			}
			if size.W >= 96 {
				columns = append(columns, kit.Column[*mcpv1.Server]{Title: kit.T("The agent may use"), Width: style.Fr(2), Text: filterWords, Quiet: true})
			}
			return kit.Table(kit.TableProps[*mcpv1.Server]{
				Label: kit.T("MCP servers"), Items: servers, Key: (*mcpv1.Server).GetName, Filter: len(servers) > 8, Columns: columns,
				Selected: state.Bind(selected, choose),
				Empty:    kit.T("There are no MCP servers. Add a server by its command or its address, or install an entry from the catalog."),
				OnOpen: func(s *mcpv1.Server) {
					env.Push(s.GetName(), serverPage(serverPageProps{desk: d, name: s.GetName()}))
				},
				Actions: func(s *mcpv1.Server) []kit.Action { return d.serverActions(s, false, nil) },
			})
		}),
	)
})

// serverActions returns the actions for a server. The servers table shows the common actions, and the server's page shows all of them.
// After the server is removed, leave is called.
func (d desk) serverActions(s *mcpv1.Server, all bool, leave func()) []kit.Action {
	name := s.GetName()
	remove := func(purge bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			answer, err := d.api().Remove(ctx, &mcpv1.RemoveRequest{Profile: d.profile, Name: name, Purge: purge})
			if err != nil {
				return err
			}
			if answer.GetRemoved() {
				d.env.Done(kit.T("%s is removed", name))
			} else {
				d.env.Notify(style.Success, kit.T("Your changes to %s are removed", name), kit.T("The server itself stays because it comes with an extension."))
			}
			changed()
			if leave != nil && answer.GetRemoved() {
				leave()
			}
			return nil
		}
	}
	removing := kit.Action{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Run: remove(false),
		Confirm: kit.T("Remove %s? Its settings, its sign-in and its event subscriptions are deleted.", name)}
	if s.GetExtension() != "" {
		removing.Label = kit.T("Discard my changes")
		removing.Confirm = kit.T("Discard your changes to %s and its sign-in? The server comes with the extension %s and stays.", name, s.GetExtension())
	}
	turn := kit.Action{Label: kit.T("Turn on"), Key: "o", Primary: all && !s.GetEnabled(), Run: d.enabling(name, true)}
	if s.GetEnabled() {
		turn = kit.Action{Label: kit.T("Turn off"), Key: "o", Run: d.enabling(name, false)}
	}
	return []kit.Action{
		{Label: kit.T("Test"), Key: "t", Primary: all && s.GetEnabled(), Do: func() { d.test(name) }},
		{Label: kit.T("Test with values"), Hidden: !all, Do: func() { d.testWith(name) }},
		turn,
		{Label: kit.T("Sign in"), Key: "s", Hidden: !s.GetOauth(), Do: func() { d.signIn(name, "") }},
		{Label: kit.T("Sign in with a code"), Hidden: !all || !s.GetOauth(), Do: func() { d.signIn(name, "device") }},
		{Label: kit.T("Sign out"), Tone: style.Danger, Hidden: !all || !s.GetSignedIn(),
			Confirm: kit.T("Remove the saved sign-in for %s? The agent cannot use the server until you sign in again.", name),
			Run:     func(ctx context.Context) error { return d.signOut(ctx, name) }},
		{Label: kit.T("Save a key"), Key: "k", Do: func() { d.saveKey(s) }},
		{Label: kit.T("Change the connection"), Key: "c", Hidden: !all, Do: func() { d.reconnect(s) }},
		{Label: kit.T("Edit the settings"), Key: "e", Do: func() { openEditor(d, name, s.GetSettings()) }},
		removing,
		{Label: kit.T("Remove with its folder"), Tone: style.Danger, Hidden: !all || s.GetExtension() != "", Run: remove(true),
			Confirm: kit.T("Remove %s and its install folder? Everything in that folder is deleted.", name)},
	}
}

// enabling returns a function that turns a server on or off.
func (d desk) enabling(name string, on bool) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if _, err := d.api().Enable(ctx, &mcpv1.EnableRequest{Profile: d.profile, Name: name, Enabled: on}); err != nil {
			return err
		}
		changed()
		said := kit.T("%s is turned off", name)
		if on {
			said = kit.T("%s is turned on", name)
		}
		d.env.Notify(style.Success, said, kit.T("Open sessions get the change with their next message."))
		return nil
	}
}

// adopt copies a server from the window's profile to the desk's profile. Turning on a server that a profile does not have copies it.
func (d desk) adopt(here *mcpv1.ListResponse) {
	d.env.Go(kit.T("Copy a server"), func(ctx context.Context) error {
		theirs, err := d.api().List(ctx, &mcpv1.ListRequest{})
		if err != nil {
			return err
		}
		var options []kit.Choice
		for _, s := range theirs.GetServers() {
			if s.GetExtension() == "" && serverOf(here, s.GetName()) == nil {
				options = append(options, kit.Choice{Value: s.GetName(), About: reach(s)})
			}
		}
		if len(options) == 0 {
			return errors.New(kit.T("This profile already has every server from the window's profile."))
		}
		d.env.Choose(kit.Choosing{Title: kit.T("Copy a server to %s", d.profile), Options: options, Pick: func(ctx context.Context, name string) error {
			return d.enabling(name, true)(ctx)
		}})
		return nil
	})
}

// reconnect asks for a server's new connection and saves it.
func (d desk) reconnect(s *mcpv1.Server) {
	way := "command"
	switch {
	case s.GetOauth():
		way = "signin"
	case s.GetUrl() != "":
		way = "address"
	}
	d.env.Ask(kit.T("Change the connection for %s", s.GetName()), kit.FormProps{
		Message: &mcpv1.ReconnectRequest{
			Profile: d.profile, Name: s.GetName(), Way: way, Command: s.GetCommand(), Args: s.GetArgs(), Url: s.GetUrl(),
		},
		Only: []string{"way", "command", "args", "url"}, Yes: kit.T("Save"), Tone: style.Primary,
		Labels: map[string]string{"way": kit.T("Connection type"), "args": kit.T("Arguments"), "url": kit.T("Address")},
		Hints: map[string]string{
			"way":     kit.T("Settings that only apply to the other type are removed."),
			"command": kit.T("For a command: only the program."), "args": kit.T("For a command: one per line."),
			"url": kit.T("For an address, with or without a sign-in."),
		},
		Choices: map[string][]kit.Choice{"way": {
			{Value: "command", Label: kit.T("A command on the server's computer")}, {Value: "address", Label: kit.T("An address")},
			{Value: "signin", Label: kit.T("An address that signs in with OAuth")},
		}},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*mcpv1.ReconnectRequest)
			answer, err := d.api().Reconnect(ctx, request)
			if err == nil {
				err = refused(answer.GetIssues())
			}
			if err != nil {
				return err
			}
			changed()
			d.env.Notify(style.Success, kit.T("The connection is changed"), reach(answer.GetServer()))
			return nil
		},
	})
}

// saveKey asks for a server's key and makes the server's settings refer to it.
func (d desk) saveKey(s *mcpv1.Server) {
	about := kit.T("It is saved in the profile's keys file, and the server gets it as a variable.")
	if s.GetUrl() != "" {
		about = kit.T("It is saved in the profile's keys file and sent as a bearer token.")
	}
	d.env.Ask(kit.T("Save a key for %s", s.GetName()), kit.FormProps{
		Message: &mcpv1.SaveKeyRequest{Profile: d.profile, Name: s.GetName()}, Only: []string{"value", "env_var"},
		Secret: []string{"value"}, Yes: kit.T("Save"), Tone: style.Primary,
		Labels: map[string]string{"value": kit.T("API key or token"), "env_var": kit.T("Variable")},
		Hints:  map[string]string{"value": about, "env_var": kit.T("The name for the key's variable. If you leave it empty, it is based on the server's name.")},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.api().SaveKey(ctx, m.(*mcpv1.SaveKeyRequest))
			if err != nil {
				return err
			}
			changed()
			d.env.Notify(style.Success, kit.T("The key is saved"), kit.T("The settings for %s refer to it as ${%s}.", s.GetName(), answer.GetEnvVar()))
			return nil
		},
	})
}

// Answers to the question before a reconnect.
const (
	reconnectOnce   = "once"
	reconnectAlways = "always"
)

// reconnectAll reconnects all of the profile's servers. The profile can require a confirmation first, which the user can turn off
// permanently.
func (d desk) reconnectAll(session, rev string) {
	if d.profile != "" {
		// The chat's session belongs to the window's profile.
		session = ""
	}
	d.env.Task(kit.Task{Title: kit.T("Reconnect the servers"), Run: func(ctx context.Context, log *kit.Log) error {
		request := &mcpv1.ReloadRequest{Profile: d.profile, Session: session, Rev: rev, Ask: true, RequestId: uuid.NewString()}
		log.Progress(kit.T("Connecting"), 0, 0)
		answer, err := d.api().Reload(ctx, request)
		if err != nil {
			return err
		}
		if answer.GetConfirmRequired() {
			log.Progress(kit.T("Waiting for your answer"), 0, 0)
			said := ask(ctx, d.env, kit.T("Reconnect the servers"), answer.GetMessage(),
				option{label: kit.T("Cancel")}, option{label: kit.T("Reconnect, and do not ask again"), value: reconnectAlways},
				option{label: kit.T("Reconnect"), value: reconnectOnce, tone: style.Primary})
			if said == "" {
				log.Line(kit.T("Nothing was reconnected."))
				return nil
			}
			request.Ask, request.Always, request.RequestId = false, said == reconnectAlways, uuid.NewString()
			log.Progress(kit.T("Connecting"), 0, 0)
			if answer, err = d.api().Reload(ctx, request); err != nil {
				return err
			}
		}
		changed()
		tellReload(log, answer)
		return nil
	}})
}

// tellReload logs the result of a reconnect.
func tellReload(log *kit.Log, r *mcpv1.ReloadResponse) {
	if r.GetCoalesced() {
		log.Line(kit.T("Another reconnect had just loaded these settings, so the servers were not reconnected again."))
	}
	each := func(tone style.Tone, label string, names []string) {
		if len(names) > 0 {
			log.Say(tone, label+": "+strings.Join(names, ", "))
		}
	}
	each(style.Success, kit.T("Reconnected"), r.GetReconnected())
	each(style.Success, kit.T("Added"), r.GetAdded())
	each(style.Neutral, kit.T("Removed"), r.GetRemoved())
	each(style.Danger, kit.T("Not connected"), r.GetFailed())
	if r.GetServers() == 0 {
		log.Line(kit.T("No server is connected."))
	} else {
		log.Line(kit.T("Tools ready: %d, from %d connected servers.", r.GetTools(), r.GetServers()))
	}
	each(style.Neutral, kit.T("Your session uses"), r.GetSessionServers())
}
