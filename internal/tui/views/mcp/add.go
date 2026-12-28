package mcp

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// add adds a server as a task. When the server reports that something is missing, such as a token or a value, the user is asked for it
// and the add runs again with the answer. After the server is added, done is called with its name.
func (d desk) add(title string, request *mcpv1.AddRequest, done func(name string)) {
	request = proto.CloneOf(request)
	request.Profile = d.profile
	d.env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		d.locate(ctx, request)
		for {
			ended, err := d.addOnce(ctx, log, request)
			if err != nil {
				return err
			}
			if ended.GetAdded() {
				tellAdded(log, ended)
				changed()
				if done != nil {
					done(ended.GetName())
				}
				return nil
			}
			for _, issue := range ended.GetIssues() {
				log.Say(style.Warning, issue)
			}
			log.Progress("", 0, 0)
			if !d.amend(ctx, request, ended) {
				return errors.New(ended.GetError())
			}
			log.Say(style.Warning, ended.GetError())
			log.Line(kit.T("Trying again with your answer."))
		}
	}})
}

// locate records in a request where the user's browser runs, for a sign-in that the add starts.
func (d desk) locate(ctx context.Context, request *mcpv1.AddRequest) {
	switch {
	case icebath.RemoteShell():
		request.Remote = true
	case d.env.Client.BrowserElsewhere(ctx):
		request.Remote, request.Relay = true, true
	default:
		request.Here, request.Relay = true, true
	}
}

// addOnce runs an add to its end, including any sign-in.
func (d desk) addOnce(ctx context.Context, log *kit.Log, request *mcpv1.AddRequest) (*mcpv1.AddDone, error) {
	name := kit.Or(request.GetName(), request.GetEntry())
	log.Progress(kit.T("Checking and connecting to %s", name), 0, 0)
	stream, err := d.api().Add(ctx, request)
	if err != nil {
		return nil, err
	}
	var ended *mcpv1.AddDone
	end := func() {}
	defer func() { end() }()
	err = kit.Each(stream, func(event *mcpv1.AddEvent) {
		if step := event.GetSignIn(); step != nil {
			end()
			log.Line(kit.T("%s asks you to sign in before it is saved.", name))
			log.Progress(kit.T("Waiting for the sign-in"), 0, 0)
			end = d.follow(ctx, name, step)
		}
		if event.GetDone() != nil {
			ended = event.GetDone()
		}
	})
	if err == nil && ended == nil {
		err = errors.New(kit.T("The server stopped before it reported a result. Nothing was added."))
	}
	return ended, err
}

// tellAdded logs the result of a successful add.
func tellAdded(log *kit.Log, ended *mcpv1.AddDone) {
	switch {
	case !ended.GetEnabled():
		log.Say(style.Warning, kit.T("Saved %s, turned off.", ended.GetName()))
	case ended.GetTools() > 0:
		log.Say(style.Success, kit.N(ended.GetTools(), "Added %s, which offers %d tool.", "Added %s, which offers %d tools.",
			ended.GetName(), ended.GetTools()))
	default:
		log.Say(style.Success, kit.T("Added %s.", ended.GetName()))
	}
	if ended.GetNotice() != "" {
		log.Line(ended.GetNotice())
	}
	log.Quiet(kit.T("New sessions have its tools. Open sessions get them when the servers are reconnected."))
}

// Answers to a refused add.
const (
	giveToken = "token"
	giveOAuth = "oauth"
	keepOff   = "keep"
)

// amend asks the user how to fix a refused add and updates the request. It reports whether to try again.
func (d desk) amend(ctx context.Context, request *mcpv1.AddRequest, ended *mcpv1.AddDone) bool {
	name := ended.GetName()
	switch ended.GetClass() {
	case "values_required":
		values, ok := waitValues(ctx, d.env, kit.T("Values for %s", name), ended.GetError(), kit.T("Install"), ended.GetMissing())
		if !ok {
			return false
		}
		if request.Values == nil {
			request.Values = map[string]string{}
		}
		for key, value := range values {
			request.Values[key] = value
		}
		return true
	case "auth_required":
		if request.GetUrl() == "" {
			return false
		}
		given, ok := wait(ctx, d.env, kit.T("Sign in to %s", name), func(answer func(tokenAnswer)) element.Node {
			return tokenForm(tokenProps{about: ended.GetError(), answer: answer})
		})
		if !ok {
			return false
		}
		request.Auth, request.Token = "header", given.token
		if given.oauth {
			request.Auth, request.Token = "oauth", ""
		}
		return true
	case "connect_failed", "server_start_failed", "missing_credentials":
		if request.GetKeepWhenUnreachable() || request.GetEntry() != "" {
			return false
		}
		if ask(ctx, d.env, kit.T("Could not connect to %s", name), ended.GetError(),
			option{label: kit.T("Do not add it")}, option{label: kit.T("Save it turned off"), value: keepOff, tone: style.Primary}) != keepOff {
			return false
		}
		request.KeepWhenUnreachable = true
		return true
	}
	return false
}

// tokenAnswer is how the user wants to sign in to an address: with a token or with OAuth.
type tokenAnswer struct {
	token string
	oauth bool
}

// tokenProps are the props of tokenForm.
type tokenProps struct {
	about  string
	answer func(tokenAnswer)
}

// tokenForm asks for an address's token and offers a sign-in with OAuth instead.
var tokenForm = component.New(func(c *state.Ctx, props tokenProps) element.Node {
	token, setToken := state.UseState(c, "")
	send := func() {
		if strings.TrimSpace(token) != "" {
			props.answer(tokenAnswer{token: token})
		}
	}
	return component.Col(component.Props{Gap: 1}, component.Text(props.about),
		component.Input(component.InputProps{Mask: '•', TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("API key or token"), AutoFocus: true}, Value: state.Bind(token, setToken),
				Hint: kit.T("It is saved in the profile's keys file."),
			},
			OnSubmit: func(string) { send() },
		}}),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End},
			button(kit.T("Sign in with OAuth"), style.ToneAuto, func() { props.answer(tokenAnswer{oauth: true}) }),
			button(kit.T("Use the token"), style.Primary, send),
		))
})

// adding is the content of the form for a new server, exactly as typed.
type adding struct {
	Name    string
	Address bool   // The server is at an address. If false, a command starts it.
	Command string // Program that starts the server
	Args    string // The program's arguments, one per line
	Env     string // The program's variables, NAME=value on each line
	URL     string
	Auth    string // Sign-in for an address: "" to detect it, "header" or "oauth"
	Token   string
	Flow    string // OAuth sign-in method: "", "browser" or "device"
	Timeout string // Time limit for the first connection, in seconds
	Include string // Tools to turn on, one per line. Empty means all.
	Replace bool
	Keep    bool
}

// request builds the request from the form's content.
func (a adding) request() (*mcpv1.AddRequest, error) {
	r := &mcpv1.AddRequest{
		Name: strings.TrimSpace(a.Name), Include: trimmed(a.Include), Replace: a.Replace, KeepWhenUnreachable: a.Keep,
	}
	if r.Name == "" {
		return nil, errors.New(kit.T("Give the server a name."))
	}
	if text := strings.TrimSpace(a.Timeout); text != "" {
		seconds, err := strconv.ParseFloat(text, 64)
		if err != nil || seconds <= 0 {
			return nil, errors.New(kit.T("Enter the time limit as a number of seconds, such as 30."))
		}
		r.ConnectTimeout = seconds
	}
	if a.Address {
		r.Url, r.Auth = strings.TrimSpace(a.URL), a.Auth
		switch a.Auth {
		case giveOAuth:
			r.Flow = a.Flow
		case "header":
			r.Token = a.Token
		}
		if r.Url == "" {
			return nil, errors.New(kit.T("Enter the server's address."))
		}
		return r, nil
	}
	r.Command, r.Args = strings.TrimSpace(a.Command), lines(a.Args)
	if r.Command == "" {
		return nil, errors.New(kit.T("Enter the command that starts the server."))
	}
	env, err := pairs(a.Env)
	r.Env = env
	return r, err
}

// trimmed returns the non-empty lines in a text, without surrounding spaces.
func trimmed(text string) []string {
	all := lines(text)
	for i := range all {
		all[i] = strings.TrimSpace(all[i])
	}
	return all
}

// openAdd opens the form for a new server.
func openAdd(d desk) {
	d.env.Push(kit.T("Add a server"), addForm(addProps{desk: d, leave: func() { d.env.Back() }}))
}

// addProps are the props of addForm.
type addProps struct {
	desk  desk
	leave func() // Closes the form
}

// addForm is the page for adding a server by its command or its address.
var addForm = component.New(func(c *state.Ctx, props addProps) element.Node {
	d := props.desk
	form := state.UseBinding(c, state.Default(adding{}))
	failed, setFailed := state.UseState(c, "")
	// The page closes itself only if it is still open.
	shows := state.UseMemo(c, func() *atomic.Bool { return new(atomic.Bool) }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		shows.Store(true)
		return func() { shows.Store(false) }
	}, state.OnMount)
	a := form.Get()
	send := func() {
		request, err := a.request()
		if err != nil {
			setFailed(err.Error())
			return
		}
		setFailed("")
		d.add(kit.T("Add %s", request.GetName()), request, func(string) {
			if shows.Load() {
				props.leave()
			}
		})
	}
	var problem element.Node
	if failed != "" {
		problem = kit.Banner(style.Danger, failed)
	}
	text := func(label, hint, place string, at func(*adding) *string) element.Node {
		return component.Input(component.InputProps{TextField: component.TextField{
			Field:       component.Field[string]{Props: component.Props{Key: label, Label: label}, Hint: hint, Value: form.Field(at)},
			Placeholder: place, OnSubmit: func(string) { send() },
		}})
	}
	area := func(label, hint, place string, at func(*adding) *string) element.Node {
		return component.TextArea(component.TextAreaProps{Rows: 2, MaxRows: 8, TextField: component.TextField{
			Field:       component.Field[string]{Props: component.Props{Key: label, Label: label}, Hint: hint, Value: form.Field(at)},
			Placeholder: place, OnSubmit: func(string) { send() },
		}})
	}
	toggle := func(label, hint string, at func(*adding) *bool) element.Node {
		return component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Key: label, Label: label}, Hint: hint, Value: form.Field(at),
		}})
	}
	choose := func(label, hint string, at func(*adding) *string, options ...kit.Choice) element.Node {
		return selecting(label, hint, form.Field(at), options...)
	}
	fields := []element.Node{
		text(kit.T("Name"), kit.T("Lowercase letters, digits, dashes and underscores."), "github", func(a *adding) *string { return &a.Name }),
		component.Select(component.SelectProps[bool]{
			Field: component.Field[bool]{
				Props: component.Props{Key: "kind", Label: kit.T("Connection type")}, Value: form.Field(func(a *adding) *bool { return &a.Address }),
			},
			Choices: component.Choices[bool]{Options: []component.Choice[bool]{
				{Item: component.Item{ID: "command", Label: kit.T("A command on the server's computer")}},
				{Item: component.Item{ID: "address", Label: kit.T("An address")}, Value: true},
			}},
		}),
	}
	if a.Address {
		fields = append(fields,
			text(kit.T("Address"), "", "https://example.com/mcp", func(a *adding) *string { return &a.URL }),
			choose(kit.T("Sign-in"), kit.T("\"Detect automatically\" asks you for a token when the address requires it."),
				func(a *adding) *string { return &a.Auth },
				kit.Choice{Label: kit.T("Detect automatically")}, kit.Choice{Value: "header", Label: kit.T("With a token")},
				kit.Choice{Value: giveOAuth, Label: kit.T("With OAuth")}))
		switch a.Auth {
		case "header":
			fields = append(fields, component.Input(component.InputProps{Mask: '•', TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Key: "token", Label: kit.T("API key or token")}, Value: form.Field(func(a *adding) *string { return &a.Token }),
					Hint: kit.T("If you leave it empty, the token saved earlier for a server with this name is used."),
				},
				OnSubmit: func(string) { send() },
			}}))
		case giveOAuth:
			fields = append(fields, choose(kit.T("Sign-in method"), "", func(a *adding) *string { return &a.Flow }, flows()...))
		}
	} else {
		fields = append(fields,
			text(kit.T("Command"), kit.T("Only the program. Its arguments go below."), "npx", func(a *adding) *string { return &a.Command }),
			area(kit.T("Arguments"), "", kit.T("One per line"), func(a *adding) *string { return &a.Args }),
			area(kit.T("Variables"), kit.T("${NAME} refers to a value saved under \"Values\"."), "NAME=value", func(a *adding) *string { return &a.Env }))
	}
	fields = append(fields,
		area(kit.T("Only these tools"), kit.T("If you leave it empty, every tool is on."), kit.T("One per line"), func(a *adding) *string { return &a.Include }),
		text(kit.T("Time limit"), kit.T("Seconds to wait for the first connection. If you leave it empty, the limit from the settings applies."), "15",
			func(a *adding) *string { return &a.Timeout }),
		toggle(kit.T("Replace a server with this name"), "", func(a *adding) *bool { return &a.Replace }),
		toggle(kit.T("Save it even if the connection fails"), kit.T("It is then saved but turned off."), func(a *adding) *bool { return &a.Keep }),
	)
	return kit.Body(kit.BodyProps{
		About: kit.T("The connection is tested once before the server is saved. The catalog has servers that are ready to install."),
		Actions: []kit.Action{
			{Label: kit.T("Add"), Key: "ctrl+s", Global: true, Primary: true, Tone: style.Primary, Do: send},
			{Label: kit.T("Cancel"), Do: props.leave},
		},
	}, problem, component.Col(component.Props{Key: "fields", Style: kit.Fill}, scroll(fields...)))
})

// flows returns the OAuth sign-in methods.
func flows() []kit.Choice {
	return []kit.Choice{
		{Label: kit.T("The server's default method")}, {Value: "browser", Label: kit.T("In a browser")},
		{Value: "device", Label: kit.T("With a code, on any computer")},
	}
}

// selecting returns a field for choosing one of the options.
func selecting(label, hint string, value state.Binding[string], options ...kit.Choice) element.Node {
	choices := make([]component.Choice[string], len(options))
	for i, o := range options {
		choices[i] = component.Choice[string]{
			Item: component.Item{ID: kit.Or(o.Value, "default"), Label: kit.Or(o.Label, o.Value), Description: o.About}, Value: o.Value,
		}
	}
	return component.Select(component.SelectProps[string]{
		Field:   component.Field[string]{Props: component.Props{Key: label, Label: label}, Hint: hint, Value: value},
		Choices: component.Choices[string]{Options: choices, Filter: component.Filter{Show: len(choices) > 8}},
	})
}
