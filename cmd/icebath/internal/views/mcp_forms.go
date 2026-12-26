package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// mcpAddCommand asks for a server that the server host starts as a command, and adds it. prior is an add that failed, and the
// form fills in its answers again. said is why it failed. back shows the step before the form, and nil leaves the form without a Back.
func mcpAddCommand(nav kit.Nav, w *lang.Language, profile string, prior *mcpv1.AddRequest, said string, then func(name string),
	back func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("Add a server that runs as a command"), Action: w.T("Add"), Close: close, Back: mcpBack(close, back),
			About: cmp.Or(said, w.T("icebath starts the command on the server host and talks MCP with it over standard input and output.")),
			Fields: []kit.Field{
				{Key: "name", Label: w.T("Name"), Hint: w.T("notes"), Value: prior.GetName(), Needed: true,
					Help: w.T("Lowercase letters, digits, - and _.")},
				{Key: "command", Label: w.T("Command"), Hint: "program --stdio", Value: mcpCommandLine(prior.GetCommand(), prior.GetArgs()),
					Needed: true, Help: w.T("The program and its arguments. Put an argument with spaces in quotes.")},
				{Key: "env", Label: w.T("Variables"), Kind: kit.FieldLong, Value: mcpPairs(prior.GetEnv()),
					Help: w.T("One NAME=value on each line. A value may reference a saved value as ${NAME}.")},
				{Key: "include", Label: w.T("Tools to turn on"), Value: strings.Join(prior.GetInclude(), " "),
					Help: w.T("Tool names separated by spaces. Leave it blank to turn on every tool it offers.")},
				{Key: "timeout", Label: w.T("Seconds to wait for its first answer"), Hint: "15", Value: mcpSeconds(prior.GetConnectTimeout())},
				{Key: "keep", Label: w.T("Save it turned off when it does not answer"), Kind: kit.FieldToggle,
					Value: mcpBool(prior.GetKeepWhenUnreachable())},
				{Key: "replace", Label: w.T("Replace a server with the same name"), Kind: kit.FieldToggle, Value: mcpBool(prior.GetReplace())},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				words, err := mcpSplit(w, values["command"])
				if err != nil {
					return err
				}
				if len(words) == 0 {
					return errors.New(w.T("Give the command that starts the server."))
				}
				env, err := mcpParsePairs(w, values["env"])
				if err != nil {
					return err
				}
				timeout, err := mcpParseSeconds(w, values["timeout"])
				if err != nil {
					return err
				}
				mcpAdd(nav, w, &mcpv1.AddRequest{Profile: profile, Name: strings.TrimSpace(values["name"]), Command: words[0], Args: words[1:],
					Env: env, Include: mcpNames(values["include"]), ConnectTimeout: timeout, KeepWhenUnreachable: values["keep"] == "true",
					Replace: values["replace"] == "true"}, nil, then)
				return nil
			},
		})
	})
}

// mcpAddAddress asks for a server that answers MCP at an address, and adds it. prior is an add that failed, and the form fills in
// its answers again. said is why it failed. back shows the step before the form, and nil leaves the form without a Back.
func mcpAddAddress(nav kit.Nav, w *lang.Language, profile string, prior *mcpv1.AddRequest, said string, then func(name string),
	back func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("Add a server at an address"), Action: w.T("Add"), Close: close, Back: mcpBack(close, back),
			About: cmp.Or(said, w.T("icebath connects to the address once to check it, and signs in first when the server asks for it.")),
			Fields: []kit.Field{
				{Key: "name", Label: w.T("Name"), Hint: w.T("tracker"), Value: prior.GetName(), Needed: true,
					Help: w.T("Lowercase letters, digits, - and _.")},
				{Key: "url", Label: w.T("Address"), Hint: "https://", Value: prior.GetUrl(), Needed: true},
				{Key: "auth", Label: w.T("How it signs in"), Kind: kit.FieldChoice, Value: prior.GetAuth(), Options: []kit.Option{
					{Value: "", Title: w.T("Find out"), About: w.T("Connect once, and ask for a key when the server refuses")},
					{Value: "oauth", Title: w.T("Sign in with OAuth"), About: w.T("Sign in through the browser before it is saved")},
					{Value: "header", Title: w.T("A key"), About: w.T("Send the key below as a bearer token")},
				}},
				{Key: "token", Label: w.As("credential", "Key"), Kind: kit.FieldSecret, Value: prior.GetToken(),
					Help: w.T("The key or token the server asks for. Leave it blank to use a key saved for a server with this name.")},
				{Key: "flow", Label: w.T("Sign-in through"), Kind: kit.FieldChoice, Value: prior.GetFlow(), Options: []kit.Option{
					{Value: "", Title: w.T("The server's choice")},
					{Value: "browser", Title: w.T("The browser")},
					{Value: "device", Title: w.T("A code to enter on any device")},
				}},
				{Key: "include", Label: w.T("Tools to turn on"), Value: strings.Join(prior.GetInclude(), " "),
					Help: w.T("Tool names separated by spaces. Leave it blank to turn on every tool it offers.")},
				{Key: "timeout", Label: w.T("Seconds to wait for its first answer"), Hint: "15", Value: mcpSeconds(prior.GetConnectTimeout())},
				{Key: "keep", Label: w.T("Save it turned off when it does not answer"), Kind: kit.FieldToggle,
					Value: mcpBool(prior.GetKeepWhenUnreachable())},
				{Key: "replace", Label: w.T("Replace a server with the same name"), Kind: kit.FieldToggle, Value: mcpBool(prior.GetReplace())},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				timeout, err := mcpParseSeconds(w, values["timeout"])
				if err != nil {
					return err
				}
				auth := values["auth"]
				token := strings.TrimSpace(values["token"])
				if auth == "header" && token == "" {
					return errors.New(w.T("Give the key the server takes."))
				}
				mcpAdd(nav, w, &mcpv1.AddRequest{Profile: profile, Name: strings.TrimSpace(values["name"]), Url: strings.TrimSpace(values["url"]),
					Auth: auth, Token: token, Flow: values["flow"], Include: mcpNames(values["include"]), ConnectTimeout: timeout,
					KeepWhenUnreachable: values["keep"] == "true", Replace: values["replace"] == "true"}, nil, then)
				return nil
			},
		})
	})
}

// mcpBack returns what a form's Back does: it closes the form and shows the step before it. Without a step before, the form has no Back.
func mcpBack(close, back func()) func() {
	if back == nil {
		return nil
	}
	return func() {
		close()
		back()
	}
}

// mcpAdd runs the add req in a dialog that shows its sign-in and how it ended, and offers to ask again for what a failed add lacked.
// entry is the catalog entry that req installs. It is nil when the user describes the server.
func mcpAdd(nav kit.Nav, w *lang.Language, req *mcpv1.AddRequest, entry *mcpv1.Entry, then func(name string)) {
	title := w.T("Adding %s", cmp.Or(req.GetName(), req.GetEntry()))
	if req.GetEntry() != "" {
		title = w.T("Installing %s", cmp.Or(req.GetName(), req.GetEntry()))
	}
	nav.Ask(func(close func()) m.Node {
		return mcpSignin(mcpSigninProps{Title: title, Profile: req.GetProfile(), Add: req, Done: func() { then(cmp.Or(req.GetName(), req.GetEntry())) },
			Close: close,
			Again: func(done *mcpv1.AddDone) {
				said := strings.TrimSpace(strings.Join(append([]string{done.GetError()}, done.GetIssues()...), "\n"))
				switch {
				case req.GetEntry() != "" && entry != nil:
					mcpInstall(nav, w, req.GetProfile(), entry, req, done.GetMissing(), said, then)
				case req.GetUrl() != "":
					mcpAddAddress(nav, w, req.GetProfile(), req, said, then, nil)
				default:
					mcpAddCommand(nav, w, req.GetProfile(), req, said, then, nil)
				}
			}})
	})
}

// mcpInstall asks for the values a catalog entry needs, and installs it. prior is an install that failed, and the form fills in its
// answers again. missing are the values it still lacked, and said is why it failed. An entry without values to ask for only asks whether to
// install it.
func mcpInstall(nav kit.Nav, w *lang.Language, profile string, entry *mcpv1.Entry, prior *mcpv1.AddRequest, missing []*mcpv1.EnvSpec,
	said string, then func(name string)) {
	name := entry.GetName()
	specs := mcpSpecs(entry.GetRequires(), missing)
	// An entry without values to ask for still explains what installing does before running anything on the server host.
	if len(specs) == 0 && prior == nil && !entry.GetInstalled() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Install %s?", name), Detail: kit.OneLine(entry.GetDescription()),
				About: mcpInstallWords(w, entry), Action: w.T("Install"), Close: close,
				Run: func(context.Context) error {
					mcpAdd(nav, w, &mcpv1.AddRequest{Profile: profile, Entry: name}, entry, then)
					return nil
				}})
		})
		return
	}
	fields := mcpSpecFields(w, specs, prior.GetValues())
	fields = append(fields,
		kit.Field{Key: "name", Label: w.T("Name"), Hint: name, Value: prior.GetName(),
			Help: w.T("Leave it blank to save it as %s.", name)},
		kit.Field{Key: "include", Label: w.T("Tools to turn on"), Value: strings.Join(prior.GetInclude(), " "),
			Help: cmp.Or(off(len(entry.GetDefaultEnabled()) > 0, w.T("Leave it blank for what the catalog turns on: %s.",
				w.List(entry.GetDefaultEnabled()...))), w.T("Tool names separated by spaces. Leave it blank for every tool it offers."))},
		kit.Field{Key: "replace", Label: w.T("Replace a server with the same name"), Kind: kit.FieldToggle,
			Value: mcpBool(prior.GetReplace() || entry.GetInstalled())},
	)
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("Install %s", name), Action: w.T("Install"), Close: close, Fields: fields,
			About: cmp.Or(said, strings.TrimSpace(kit.OneLine(entry.GetDescription())+" "+mcpInstallWords(w, entry))),
			Submit: func(_ context.Context, values map[string]string) error {
				mcpAdd(nav, w, &mcpv1.AddRequest{Profile: profile, Entry: name, Name: strings.TrimSpace(values["name"]),
					Values: mcpSpecValues(specs, values), Include: mcpNames(values["include"]), Replace: values["replace"] == "true"}, entry, then)
				return nil
			},
		})
	})
}

// mcpInstallWords explains what installing a catalog entry does on the server host: what it clones, runs, or connects to.
func mcpInstallWords(w *lang.Language, entry *mcpv1.Entry) string {
	switch {
	case entry.GetFromSource():
		return w.T("icebath clones its source into a new folder on the server host, runs its setup steps there, and starts it.")
	case entry.GetUrl() != "" && entry.GetAuth() == "oauth":
		return w.T("icebath connects to %s and signs in through your browser before saving the server.", entry.GetUrl())
	case entry.GetUrl() != "":
		return w.T("icebath connects to %s once to check it before saving the server.", entry.GetUrl())
	case entry.GetCommand() != "":
		return w.T("icebath runs %s on the server host, which may download the program first.", mcpCommandLine(entry.GetCommand(), entry.GetArgs()))
	}
	return ""
}

// mcpSpecs returns the values an entry asks for followed by the missing ones it does not list, each once.
func mcpSpecs(requires, missing []*mcpv1.EnvSpec) []*mcpv1.EnvSpec {
	specs := slices.Clone(requires)
	for _, spec := range missing {
		if !slices.ContainsFunc(specs, func(held *mcpv1.EnvSpec) bool { return held.GetName() == spec.GetName() }) {
			specs = append(specs, spec)
		}
	}
	return specs
}

// mcpSpecFields returns the form fields that ask for values, each filled with its earlier value or its default.
func mcpSpecFields(w *lang.Language, specs []*mcpv1.EnvSpec, prior map[string]string) []kit.Field {
	fields := make([]kit.Field, 0, len(specs)+3)
	for _, spec := range specs {
		value, held := prior[spec.GetName()]
		if !held {
			value = spec.GetDefault()
		}
		help := spec.GetName()
		if !spec.GetRequired() {
			help = w.T("%s, which it can do without", spec.GetName())
		}
		kind := kit.FieldText
		if spec.GetSecret() {
			kind = kit.FieldSecret
		}
		fields = append(fields, kit.Field{Key: "value:" + spec.GetName(), Label: cmp.Or(spec.GetPrompt(), spec.GetName()), Help: help,
			Kind: kind, Value: value, Needed: spec.GetRequired()})
	}
	return fields
}

// mcpSpecValues returns the values the user gave in a form mcpSpecFields asked with, by variable name.
func mcpSpecValues(specs []*mcpv1.EnvSpec, values map[string]string) map[string]string {
	given := map[string]string{}
	for _, spec := range specs {
		if value := values["value:"+spec.GetName()]; value != "" {
			given[spec.GetName()] = value
		}
	}
	return given
}

// mcpReach asks how a server is reached, a command, an address, or an address it signs in to, and changes it.
func mcpReach(nav kit.Nav, w *lang.Language, app *core.App, profile string, server *mcpv1.Server, then func()) {
	name := server.GetName()
	way := "command"
	switch {
	case server.GetUrl() != "" && server.GetOauth():
		way = "signin"
	case server.GetUrl() != "":
		way = "address"
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("How icebath reaches %s", name), Action: w.T("Save"), Close: close,
			About: w.T("Saving drops the settings that only the other way uses."),
			Fields: []kit.Field{
				{Key: "way", Label: w.T("Reached by"), Kind: kit.FieldChoice, Value: way, Options: []kit.Option{
					{Value: "command", Title: w.T("A command"), About: w.T("A local program run by the server")},
					{Value: "address", Title: w.T("An address"), About: w.T("A server that answers MCP over HTTP")},
					{Value: "signin", Title: w.T("An address it signs in to"), About: w.T("A server at an address that signs in with OAuth")},
				}},
				{Key: "command", Label: w.T("Command"), Value: mcpCommandLine(server.GetCommand(), server.GetArgs()),
					Help: w.T("For a command: the program and its arguments. Put an argument with spaces in quotes.")},
				{Key: "url", Label: w.T("Address"), Hint: "https://", Value: server.GetUrl(), Help: w.T("For an address.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				req := &mcpv1.ReconnectRequest{Profile: profile, Name: name, Way: values["way"]}
				if req.Way == "command" {
					words, err := mcpSplit(w, values["command"])
					if err != nil {
						return err
					}
					if len(words) == 0 {
						return errors.New(w.T("Give the command that starts the server."))
					}
					req.Command, req.Args = words[0], words[1:]
				} else {
					req.Url = strings.TrimSpace(values["url"])
					if req.Url == "" {
						return errors.New(w.T("Give the server address."))
					}
				}
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.ReconnectResponse, error) {
					return mcpService(conn).Reconnect(ctx, req)
				})
				if err != nil {
					return err
				}
				if issues := answer.GetIssues(); len(issues) > 0 {
					return errors.New(strings.Join(issues, "\n"))
				}
				if req.Way == "signin" {
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("MCP servers"), Key: "mcp",
						Text: w.T("%s now uses OAuth. Sign in to connect it.", name)})
				}
				then()
				return nil
			},
		})
	})
}

// mcpFilter asks which of a server's tools its filter lets the agent use, by names and patterns, and saves the filter.
func mcpFilter(nav kit.Nav, w *lang.Language, app *core.App, profile string, server *mcpv1.Server, then func()) {
	name := server.GetName()
	mode, listed := "all", ""
	switch {
	case server.GetIncluded():
		mode, listed = "include", strings.Join(server.GetInclude(), " ")
	case len(server.GetExclude()) > 0:
		mode, listed = "exclude", strings.Join(server.GetExclude(), " ")
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("Filter the tools on %s", name), Action: w.T("Save"), Close: close,
			About: w.T("Filter tools by name or pattern, or pick tools individually from the server."),
			Fields: []kit.Field{
				{Key: "mode", Label: w.T("The agent may use"), Kind: kit.FieldChoice, Value: mode, Options: []kit.Option{
					{Value: "all", Title: w.T("Every tool")},
					{Value: "include", Title: w.T("Only the tools listed")},
					{Value: "exclude", Title: w.T("Every tool but those listed")},
				}},
				{Key: "list", Label: w.T("Tools"), Value: listed, Hint: w.T("Names or patterns"),
					Help: w.T("Tool names or patterns with *, separated by spaces.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				req := &mcpv1.SetFilterRequest{Profile: profile, Name: name, Mode: values["mode"], Values: mcpNames(values["list"])}
				if req.Mode == "all" {
					req.Mode, req.Values, req.Clear = "", nil, true
				}
				_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.SetFilterResponse, error) {
					return mcpService(conn).SetFilter(ctx, req)
				})
				if err == nil {
					then()
				}
				return err
			},
		})
	})
}

// mcpKey asks for a server's API key and saves it, pointing the server's settings at it.
func mcpKey(nav kit.Nav, w *lang.Language, app *core.App, profile string, server *mcpv1.Server, then func()) {
	name := server.GetName()
	about := w.T("icebath keeps the key in the profile's keys file and gives it to the server as a variable.")
	if server.GetUrl() != "" {
		about = w.T("icebath keeps the key in the profile's keys file and sends it to the server as a bearer token.")
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("Save a key for %s", name), Action: w.T("Save"), Close: close, About: about,
			Fields: []kit.Field{
				{Key: "value", Label: w.As("credential", "Key"), Kind: kit.FieldSecret, Needed: true},
				{Key: "variable", Label: w.T("Saved as"), Hint: w.T("Leave it blank for the usual name"),
					Help: w.T("The variable that keeps the key. The settings reference the variable as ${NAME} and never hold the key.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.SaveKeyResponse, error) {
					return mcpService(conn).SaveKey(ctx, &mcpv1.SaveKeyRequest{Profile: profile, Name: name, Value: strings.TrimSpace(values["value"]),
						EnvVar: strings.TrimSpace(values["variable"])})
				})
				if err != nil {
					return err
				}
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("MCP servers"), Key: "mcp",
					Text: w.T("Saved the key for %s as %s.", name, answer.GetEnvVar())})
				then()
				return nil
			},
		})
	})
}

// mcpServerValues asks for the values a server's settings reference, the missing ones first, and saves those the user gives.
func mcpServerValues(nav kit.Nav, w *lang.Language, app *core.App, profile string, server *mcpv1.Server, then func()) {
	names := slices.Clone(server.GetValues())
	missing := server.GetMissing()
	slices.SortStableFunc(names, func(a, b string) int {
		return mcpRank(slices.Contains(missing, b)) - mcpRank(slices.Contains(missing, a))
	})
	fields := make([]kit.Field, 0, len(names))
	for _, name := range names {
		help := w.T("Set. Leave it blank to keep it.")
		if slices.Contains(missing, name) {
			help = w.T("Not set yet.")
		}
		fields = append(fields, kit.Field{Key: name, Label: name, Kind: kit.FieldSecret, Help: help})
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("Values for %s", server.GetName()), Action: w.T("Save"), Close: close, Fields: fields,
			About: w.T("Its settings reference these values as ${NAME}. icebath keeps them in the profile's keys file."),
			Submit: func(ctx context.Context, values map[string]string) error {
				saved := 0
				for _, name := range names {
					value := values[name]
					if value == "" {
						continue
					}
					if _, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.SetValueResponse, error) {
						return mcpService(conn).SetValue(ctx, &mcpv1.SetValueRequest{Profile: profile, Name: name, Value: value})
					}); err != nil {
						return err
					}
					saved++
				}
				if saved == 0 {
					return errors.New(w.T("Type at least one value."))
				}
				then()
				return nil
			},
		})
	})
}

// mcpRank is 1 for true and 0 for false, to sort by a condition.
func mcpRank(cond bool) int {
	if cond {
		return 1
	}
	return 0
}

// mcpLargeSchema is the size in characters from which the tool picker says how large a tool's description is.
const mcpLargeSchema = 2000

// mcpToolsProps are the parts of the tool picker for a server.
type mcpToolsProps struct {
	// Profile is the profile the server belongs to, the window's profile when blank, and Name is the server
	Profile, Name string
	// Done hears that the tools changed, and Close closes the picker
	Done, Close func()
}

// mcpTools lists every tool a server offers, marks the tools the agent may use, and turns tools on and off to match the marks.
var mcpTools = m.Component(func(c *m.Ctx, p mcpToolsProps) m.Node {
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	probe := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*mcpv1.ProbeResponse, error) {
		return mcpService(conn).Probe(ctx, &mcpv1.ProbeRequest{Profile: p.Profile, Name: p.Name, Live: true})
	}, nil, p.Profile, p.Name)
	title := w.T("Choose tools for %s", p.Name)
	tools := probe.Value.GetTools()
	if !probe.Ready || probe.Problem != "" || !probe.Value.GetOk() || len(tools) == 0 {
		problem := probe.Problem
		if probe.Ready && problem == "" {
			problem = strings.TrimSpace(probe.Value.GetError() + " " + probe.Value.GetNextStep())
			if probe.Value.GetOk() {
				problem = w.T("There are no tools on %s.", p.Name)
			}
		}
		return kit.Pick(kit.PickProps{Title: title, Loading: !probe.Ready && probe.Problem == "", Problem: problem, Close: p.Close,
			Submit: func(context.Context, string) error { return nil }})
	}
	options := make([]kit.Option, 0, len(tools))
	var chosen []string
	for _, tool := range tools {
		badge := ""
		switch hints := tool.GetHints(); {
		case hints.GetDestructive():
			badge = w.T("destructive")
		case hints.GetReadOnly():
			badge = w.T("read only")
		case hints.GetOpenWorld():
			badge = w.T("reaches out")
		}
		// A tool with a large description shows its size, since a large description uses much of the agent's context and is a reason to
		// leave the tool off.
		if size := probe.Value.GetSchemaChars()[tool.GetName()]; size >= mcpLargeSchema && badge == "" {
			badge = w.T("%s characters", kit.Short(int64(size)))
		}
		options = append(options, kit.Option{Value: tool.GetName(), Title: tool.GetName(), About: kit.OneLine(tool.GetDescription()), Badge: badge})
		if tool.GetEnabled() {
			chosen = append(chosen, tool.GetName())
		}
	}
	return kit.Many(kit.ManyProps{
		Title: title, Options: options, Chosen: chosen, Action: w.T("Save"), Close: p.Close,
		About: w.T("Select the tools the agent may use."),
		Submit: func(ctx context.Context, values []string) error {
			turned := map[string]bool{}
			for _, tool := range tools {
				if want := slices.Contains(values, tool.GetName()); want != tool.GetEnabled() {
					turned[tool.GetName()] = want
				}
			}
			if len(turned) == 0 {
				return nil
			}
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.SetToolsResponse, error) {
				return mcpService(conn).SetTools(ctx, &mcpv1.SetToolsRequest{Profile: p.Profile, Name: p.Name, Tools: turned})
			})
			if err != nil {
				return err
			}
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("MCP servers"), Key: "mcp",
				Text: w.T("%s of %s are on for new sessions.", w.Number(answer.GetOn()), w.N(answer.GetTotal(), "%d tool", "%d tools", answer.GetTotal()))})
			if p.Done != nil {
				p.Done()
			}
			return nil
		},
	})
})
