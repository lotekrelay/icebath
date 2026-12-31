package mcp

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// formProps is what the dialogs about a server get.
type formProps struct {
	server *mcpv1.Server
	kept   []string // The names of the values the profile has.
	all    []*mcpv1.Server
	shut   func()
	done   func()            // Reads the servers again.
	made   func(name string) // Reads the servers again and opens a new one.
}

// filled is what the person typed into fields that have names.
type filled struct{ by map[string]string }

// at binds one of the fields.
func at(all state.Binding[filled], name string) state.Binding[string] {
	return state.Bind(all.Get().by[name], func(text string) {
		all.Update(func(f filled) filled {
			next := maps.Clone(f.by)
			if next == nil {
				next = map[string]string{}
			}
			next[name] = text
			return filled{next}
		})
	})
}

// valuesForm asks for the values a server's settings refer to. What is saved never shows.
var valuesForm = component.New(func(c *state.Ctx, p formProps) element.Node {
	tell := kit.UseTell(c)
	names := p.server.GetValues()
	save := link.Do(c, link.Act[*filled]{Name: "Save the values", Call: func(ctx context.Context, conn link.Conn, f *filled) (link.Outcome, error) {
		defer clear(f.by) // An action keeps what it worked on.
		for _, name := range names {
			if f.by[name] == "" {
				continue
			}
			if _, err := mcpv1connect.NewMcpServiceClient(conn).SetValue(ctx, &mcpv1.SetValueRequest{Name: name, Value: f.by[name]}); err != nil {
				return link.Outcome{}, err
			}
		}
		return link.Outcome{}, nil
	}})
	forget := link.Do(c, link.Act[string]{Name: "Forget the value", Done: func(string, link.Outcome) { p.done() },
		Ask: func(name string) *link.Question {
			return &link.Question{Title: "Forget " + kit.Plain(name) + "?", Text: "The value cannot be shown, so keep a copy if you need it again. Every server that refers to it goes without.", Yes: "Forget it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			_, err := mcpv1connect.NewMcpServiceClient(conn).SetValue(ctx, &mcpv1.SetValueRequest{Name: name})
			return link.Did("The server forgot " + kit.Plain(name) + "."), err
		}})
	return kit.Ask(kit.AskProps[filled]{Title: "Values of " + kit.Plain(p.server.GetName()), Yes: "Save", Shut: p.shut,
		About: "The server's settings refer to these by name. They are saved with the profile's keys, and a field you leave empty keeps what is saved.",
		Send: func(ctx context.Context, f filled) error {
			if !slices.ContainsFunc(names, func(name string) bool { return f.by[name] != "" }) {
				return errors.New("Fill in at least one value.")
			}
			err := save.Submit(ctx, &filled{maps.Clone(f.by)})
			if err == nil {
				p.done()
				tell("Values saved", link.Did(kit.Plain(p.server.GetName())+" gets them the next time it connects."))
			}
			return err
		},
		Fields: func(f state.Binding[filled]) element.Node {
			fields := make([]element.Node, 0, 2*len(names))
			for i, name := range names {
				hint, holder := "", ""
				var drop element.Node
				switch {
				case slices.Contains(p.kept, name):
					holder = "Saved"
					drop = ui.Buttons(false, ui.Do("Forget "+kit.Plain(name), "", forget, name))
				case !slices.Contains(p.server.GetMissing(), name):
					holder, hint = "Set in the environment", "The server's environment has it, and wins over what you save here."
				default:
					hint = "Not set, and the server needs it."
				}
				fields = append(fields, component.Col(component.Props{Key: name}, kit.Entry{Label: kit.Plain(name), Example: holder, Hint: hint, Secret: true, First: i == 0}.In(at(f, name)), drop))
			}
			return component.Col(component.Props{Gap: 1}, fields...)
		}})
})

// credential is a key on its way to a server.
type credential struct{ value, variable string }

// keyForm saves an API key or token for a server and has the server's settings send it.
var keyForm = component.New(func(c *state.Ctx, p formProps) element.Node {
	tell := kit.UseTell(c)
	save := link.Do(c, link.Act[*credential]{Name: "Save the key", Call: func(ctx context.Context, conn link.Conn, k *credential) (link.Outcome, error) {
		value := k.value
		k.value = ""
		saved, err := mcpv1connect.NewMcpServiceClient(conn).SaveKey(ctx, &mcpv1.SaveKeyRequest{Name: p.server.GetName(), Value: value, EnvVar: strings.TrimSpace(k.variable)})
		k.variable = saved.GetEnvVar()
		return link.Outcome{}, err
	}})
	about := "The server gets it as a bearer token with every request."
	if p.server.GetUrl() == "" {
		about = "The command gets it as an environment variable."
	}
	return kit.Ask(kit.AskProps[credential]{Title: "Key of " + kit.Plain(p.server.GetName()), About: about + " It is saved with the profile's keys, and never shows again.", Yes: "Save", Shut: p.shut,
		Send: func(ctx context.Context, k credential) error {
			sent := k
			err := save.Submit(ctx, &sent)
			if err == nil {
				p.done()
				tell("Key saved", link.Did(kit.Plain(p.server.GetName())+" uses the key, which is saved as "+kit.Plain(sent.variable)+"."))
			}
			return err
		},
		Fields: func(k state.Binding[credential]) element.Node {
			return component.Col(component.Props{Gap: 1},
				kit.Entry{Label: "Key or token", Secret: true, First: true, Needed: true}.In(k.Field(func(k *credential) *string { return &k.value })),
				kit.Entry{Label: "Variable", Example: "The server chooses one", Hint: "The name a local server reads the key by, such as GITHUB_TOKEN."}.In(k.Field(func(k *credential) *string { return &k.variable })))
		}})
})

// pattern is a filter of tools by name.
type pattern struct{ mode, names string }

// filterForm chooses the tools of a server by name and pattern, which also works while the server is not connected.
var filterForm = component.New(func(c *state.Ctx, p formProps) element.Node {
	save := link.Do(c, link.Act[pattern]{Name: "Save the filter", Call: func(ctx context.Context, conn link.Conn, f pattern) (link.Outcome, error) {
		names := listed(f.names)
		_, err := mcpv1connect.NewMcpServiceClient(conn).SetFilter(ctx, &mcpv1.SetFilterRequest{Name: p.server.GetName(), Mode: f.mode, Values: names, Clear: f.mode == "exclude" && len(names) == 0})
		return link.Outcome{}, err
	}})
	start := pattern{mode: "exclude", names: strings.Join(p.server.GetExclude(), ", ")}
	if p.server.GetIncluded() {
		start = pattern{mode: "include", names: strings.Join(p.server.GetInclude(), ", ")}
	}
	return kit.Ask(kit.AskProps[pattern]{Title: "Tools of " + kit.Plain(p.server.GetName()) + " by name", Yes: "Save", Start: start, Shut: p.shut,
		Send: func(ctx context.Context, f pattern) error {
			err := save.Submit(ctx, f)
			if err == nil {
				p.done()
			}
			return err
		},
		Fields: func(f state.Binding[pattern]) element.Node {
			hint := "Names with a comma between them. * stands for any letters, as in delete_*."
			if f.Get().mode == "include" && len(listed(f.Get().names)) == 0 {
				hint += " With no name, the agent gets none of the tools."
			}
			return component.Col(component.Props{Gap: 1},
				kit.Choose("The agent gets", "", f.Field(func(f *pattern) *string { return &f.mode }), nil, kit.Option("exclude", "Every tool but these", ""), kit.Option("include", "Only these tools", "")),
				kit.Entry{Label: "Tools", First: true, Hint: hint}.In(f.Field(func(f *pattern) *string { return &f.names })))
		}})
})

// listed reads names with commas between them.
func listed(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
}

// The ways to reach a server, as McpService.Reconnect names them.
const (
	byCommand = "command"
	byAddress = "address"
	bySignIn  = "signin"
)

// route is how a server is reached.
type route struct{ way, line string }

// reachForm changes how a server is reached. The settings that only the other way uses go.
var reachForm = component.New(func(c *state.Ctx, p formProps) element.Node {
	tell := kit.UseTell(c)
	name := p.server.GetName()
	masked := link.Load(c, func(ctx context.Context, conn link.Conn) (*mcpv1.Server, error) {
		got, err := mcpv1connect.NewMcpServiceClient(conn).Get(ctx, &mcpv1.GetRequest{Name: name})
		return got.GetServer(), err
	}, name)
	save := link.Do(c, link.Act[route]{Name: "Change how it is reached", Call: func(ctx context.Context, conn link.Conn, r route) (link.Outcome, error) {
		request := &mcpv1.ReconnectRequest{Name: name, Way: r.way, Url: strings.TrimSpace(r.line)}
		if r.way == byCommand {
			words, err := strs.Shell(r.line)
			if err != nil || len(words) == 0 {
				return link.Outcome{Tone: link.Broke, Said: "The command cannot be read. Close each quote it opens."}, nil
			}
			request.Url, request.Command, request.Args = "", words[0], words[1:]
		}
		done, err := mcpv1connect.NewMcpServiceClient(conn).Reconnect(ctx, request)
		if err == nil && len(done.GetIssues()) > 0 {
			return link.Outcome{Tone: link.Broke, Said: "Nothing changed.", Detail: strings.Join(kit.Plains(done.GetIssues()), "\n")}, nil
		}
		return link.Outcome{}, err
	}})
	seen, ready := masked.Value()
	if !ready {
		return kit.Reading("How "+kit.Plain(name)+" is reached", p.shut, ui.Show(masked, func(*mcpv1.Server) element.Node { return nil }))
	}
	// What holds a credential is not put in the field, where it would show. The person types it anew.
	start, hint := route{way: byAddress, line: p.server.GetUrl()}, ""
	switch {
	case p.server.GetUrl() == "":
		start = route{way: byCommand, line: strs.Quote(append([]string{p.server.GetCommand()}, p.server.GetArgs()...)...)}
	case p.server.GetOauth():
		start.way = bySignIn
	}
	if seen.GetUrl() != p.server.GetUrl() || seen.GetCommand() != p.server.GetCommand() || !slices.Equal(seen.GetArgs(), p.server.GetArgs()) {
		start.line, hint = "", " What is saved holds a credential, so it does not show here. Type all of it again."
	}
	return kit.Ask(kit.AskProps[route]{Title: "How " + kit.Plain(name) + " is reached", Yes: "Save", Start: start, Shut: p.shut,
		About: "Its tools, its trust and its limits stay. What only the other way uses, such as variables or headers, goes.",
		Send: func(ctx context.Context, r route) error {
			err := save.Submit(ctx, r)
			if err == nil {
				p.done()
				if r.way == bySignIn {
					tell("Saved", link.Did(kit.Plain(name)+" signs in with the browser. Sign in to connect it."))
				}
			}
			return err
		},
		Fields: func(r state.Binding[route]) element.Node {
			field := kit.Entry{Label: "Address", Example: "https://mcp.example.com/mcp", Hint: "It starts with http:// or https://." + hint, Needed: true}
			if r.Get().way == byCommand {
				field = kit.Entry{Label: "Command", Example: "npx -y @modelcontextprotocol/server-github", Hint: "It runs on the server's computer." + hint, Needed: true}
			}
			return component.Col(component.Props{Gap: 1},
				kit.Choose("Reached by", "", r.Field(func(r *route) *string { return &r.way }), nil, kit.Option(byCommand, "A command", "icebath starts it on the server's computer"),
					kit.Option(byAddress, "An address", "With a key, or without a sign-in"), kit.Option(bySignIn, "An address with a sign-in", "You sign in to it in the browser")),
				field.In(r.Field(func(r *route) *string { return &r.line })))
		}})
})
