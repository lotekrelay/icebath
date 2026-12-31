package mcp

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
)

// How a server at an address signs in, as McpService.Add names it.
const (
	asks   = ""
	header = "header"
	oauth  = "oauth"
)

// adding is a server the person adds.
type adding struct {
	name, line   string // The line is a command or an address.
	auth, token  string
	variables    string // The names of the variables a command gets.
	values       filled // Their values.
	keep, resets bool   // Save it turned off when it does not answer. Replace the server that has the name.
}

// remote reports whether the line is an address.
func (a adding) remote() bool {
	line := strings.ToLower(strings.TrimSpace(a.line))
	return strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://")
}

// attempt is one try to add a server. It forgets the secrets once they are sent.
type attempt struct {
	adding
	browser struct{ remote, relay, here bool } // Where the person's browser is, for a sign-in.
}

func (a *attempt) request() (*mcpv1.AddRequest, error) {
	r := &mcpv1.AddRequest{Name: strings.TrimSpace(a.name), Replace: a.resets, KeepWhenUnreachable: a.keep, Remote: a.browser.remote, Relay: a.browser.relay, Here: a.browser.here}
	if a.remote() {
		r.Url, r.Auth = strings.TrimSpace(a.line), a.auth
		if a.auth == header {
			r.Token = a.token
		}
		return r, nil
	}
	words, err := strs.Shell(a.line)
	if err != nil || len(words) == 0 {
		return nil, link.Outcome{Tone: link.Broke, Said: "The command cannot be read. Close each quote it opens."}
	}
	r.Command, r.Args = words[0], words[1:]
	r.Env = map[string]string{}
	for _, name := range listed(a.variables) {
		r.Env[name] = "${" + name + "}"
	}
	return r, nil
}

// add adds a server. The values of its variables are saved with the profile's keys first, so its settings only refer to them, and those that
// were new go again when the server was not added.
func add(kept []string) func(ctx context.Context, w *icebath.Client, a *attempt, tell func(*signinv1.Step)) (link.Outcome, error) {
	return func(ctx context.Context, w *icebath.Client, a *attempt, tell func(*signinv1.Step)) (link.Outcome, error) {
		tell(nil)
		defer func() { a.token = ""; clear(a.values.by) }()
		switch {
		case icebath.RemoteShell():
			a.browser.remote = true
		case w.BrowserElsewhere(ctx):
			a.browser.remote, a.browser.relay = true, true
		default:
			a.browser.here, a.browser.relay = true, true
		}
		if _, err := a.request(); err != nil {
			return link.Outcome{}, err
		}
		client := mcpv1connect.NewMcpServiceClient(link.ConnOf(ctx, w))
		var saved []string
		undo := func() {
			for _, name := range saved {
				_, _ = client.SetValue(context.WithoutCancel(ctx), &mcpv1.SetValueRequest{Name: name})
			}
		}
		if !a.remote() {
			for _, name := range listed(a.variables) {
				if a.values.by[name] == "" {
					continue
				}
				if _, err := client.SetValue(ctx, &mcpv1.SetValueRequest{Name: name, Value: a.values.by[name]}); err != nil {
					undo()
					return link.Outcome{}, err
				}
				if !slices.Contains(kept, name) {
					saved = append(saved, name)
				}
			}
		}
		out, err := link.Drain(func(ctx context.Context, conn link.Conn, a *attempt) (icebath.Stream[mcpv1.AddEvent], error) {
			request, err := a.request()
			if err != nil {
				return nil, err
			}
			return mcpv1connect.NewMcpServiceClient(conn).Add(ctx, request)
		}, func(_ *attempt, now *signinv1.Step, event *mcpv1.AddEvent) (*signinv1.Step, *link.Outcome) {
			if event.GetSignIn() != nil {
				return event.GetSignIn(), nil
			}
			out := added(event.GetDone())
			return now, &out
		})(ctx, w, a, tell)
		if err != nil || !out.OK() {
			undo()
		}
		return out, err
	}
}

// added is how the server says that adding ended.
func added(d *mcpv1.AddDone) link.Outcome {
	if !d.GetAdded() {
		return link.Outcome{Tone: link.Broke, Said: kit.Plain(d.GetError()), Detail: strings.Join(kit.Plains(d.GetIssues()), "\n"), Field: d.GetClass()}
	}
	out := link.Outcome{Said: kit.Plain(d.GetName()) + " is added.", Detail: kit.Plain(d.GetNotice())}
	if !d.GetEnabled() {
		out.Tone = link.Warned
	}
	return out
}

// variable is what the name of an environment variable looks like.
var variable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// adder adds a server by its command or its address. It stays open with what was typed until the server has it, and shows the sign-in the server
// asks for on the way.
var adder = component.New(func(c *state.Ctx, p formProps) element.Node {
	tell := kit.UseTell(c)
	run := link.Task(c, link.Job[*attempt, *signinv1.Step]{Name: "Add the server", Inline: true, Run: add(p.kept)})
	shut := func() { run.Cancel(); p.shut() }
	return kit.Ask(kit.AskProps[adding]{Title: "Add an MCP server", Yes: "Add", Shut: shut,
		Send: func(ctx context.Context, a adding) error {
			a.values = filled{maps.Clone(a.values.by)}
			name := strings.TrimSpace(a.name)
			if err := run.Submit(ctx, &attempt{adding: a}); err != nil {
				return err
			}
			p.made(name)
			tell("Server added", link.Did(kit.Plain(name)+" is among your servers. New messages can use its tools once it is connected."))
			return nil
		},
		Fields: func(a state.Binding[adding]) element.Node {
			if step := run.State(); step != nil && run.Pending() {
				return signin.Follow(signin.FollowProps{Step: step})
			}
			return adderFields(p, a)
		}})
})

func adderFields(p formProps, a state.Binding[adding]) element.Node {
	now := a.Get()
	fields := []element.Node{
		kit.Entry{Label: "Command or address", Example: "npx -y @modelcontextprotocol/server-github, or https://mcp.example.com/mcp", First: true, Needed: true,
			Hint: "A command runs on the server's computer. An address starts with http:// or https://."}.In(a.Field(func(a *adding) *string { return &a.line })),
		kit.Entry{Label: "Name", Example: "github", Needed: true, Hint: "Small letters, digits, - and _."}.In(a.Field(func(a *adding) *string { return &a.name })),
	}
	if slices.ContainsFunc(p.all, func(s *mcpv1.Server) bool { return s.GetName() == strings.TrimSpace(now.name) }) {
		fields = append(fields, kit.Tick("Replace the server that has this name", "Its settings and its tool filter go.", a.Field(func(a *adding) *bool { return &a.resets })))
	}
	switch {
	case now.remote():
		fields = append(fields, kit.Choose("Sign-in", "", a.Field(func(a *adding) *string { return &a.auth }), nil,
			kit.Option(asks, "None, or let the server say", "It is asked, and says when it needs one"), kit.Option(header, "A key or token", "Sent as a bearer token"),
			kit.Option(oauth, "Sign in in the browser", "With OAuth, before the server is saved")))
		if now.auth == header {
			fields = append(fields, kit.Entry{Label: "Key or token", Secret: true, Hint: "Saved with the profile's keys. Empty takes one saved for this name before."}.In(a.Field(func(a *adding) *string { return &a.token })))
		}
	case strings.TrimSpace(now.line) != "":
		fields = append(fields, kit.Entry{Label: "Variables it needs", Example: "GITHUB_TOKEN, GITHUB_HOST", Hint: "Their names, with a comma between them. A field for each value follows.",
			Check: func(text string) error {
				for _, name := range listed(text) {
					if !variable.MatchString(name) {
						return link.Outcome{Said: name + " cannot name a variable. Type names alone here, of letters, digits and _."}
					}
				}
				return nil
			}}.In(a.Field(func(a *adding) *string { return &a.variables })))
		for _, name := range listed(now.variables) {
			if !variable.MatchString(name) {
				continue
			}
			field := kit.Entry{Label: name, Secret: true, Hint: "Saved with the profile's keys."}
			if slices.Contains(p.kept, name) {
				field.Example, field.Hint = "Saved", "Left empty, the saved value stays. A new one replaces it for every server."
			}
			fields = append(fields, component.Col(component.Props{Key: name}, field.In(at(a.Field(func(a *adding) *filled { return &a.values }), name))))
		}
	}
	return component.Col(component.Props{Gap: 1}, append(fields, kit.Tick("Keep it when it does not answer", "It is then saved turned off.", a.Field(func(a *adding) *bool { return &a.keep })))...)
}
