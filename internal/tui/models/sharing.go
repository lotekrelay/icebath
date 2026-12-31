package models

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	relayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1/relayv1connect"
	proxyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/proxy/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/proxy/v1/proxyv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The settings that turn sharing on and off, as the relay's and the sign-in proxy's services name them.
const (
	relaySetting    = "relay.enabled"
	proxySetting    = "signin_proxy.enabled"
	upstreamSetting = "signin_proxy.upstream"
)

// written is a setting to write.
type written struct{ key, value string }

// sharing lets other programs use the providers: through the relay, each program with a key of its own, or through the sign-in proxy.
var sharing = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "relay")
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch {
		case settingsform.Asked(v):
			show(settingsform.ID)
		case v.Target == "signin-proxy":
			show("proxy")
		default:
			show("relay")
		}
	})
	return ui.Parts("Share with other apps", state.Bind(at, show),
		ui.Part{ID: "relay", Label: "Relay", Content: relay()},
		ui.Part{ID: "proxy", Label: "Sign-in proxy", Content: proxy()},
		settingsform.Part("relay", v))
})

// useSwitch is a hook that writes a setting of the page. The server refuses to turn sharing on until the person agreed to its own words about
// it, which link asks for.
func useSwitch(c *state.Ctx, done func()) link.Doing[written, struct{}] {
	return link.Do(c, link.Act[written]{Name: "Save the setting", Done: func(written, link.Outcome) { done() },
		Call: func(ctx context.Context, conn link.Conn, w written) (link.Outcome, error) {
			saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: w.key, Value: w.value, Consented: link.Consented(ctx)})
			return link.Did(saved.GetNote()), err
		}})
}

// turned is the command that turns a setting to the other side.
func turned(save link.Doing[written, struct{}], on bool, key string) ui.Command {
	label := "Turn on"
	if on {
		label = "Turn off"
	}
	return ui.Do(label, "t", save, written{key, strconv.FormatBool(!on)})
}

// useCopy is a hook that puts text on the clipboard and says so. what names the text.
func useCopy(c *state.Ctx) func(what, text string) {
	program, l := state.Use(c, app.Current), state.Use(c, link.Current)
	return func(what, text string) {
		if err := program.Clipboard().Write(text); err != nil {
			l.Tell(link.Notice{ID: "copy", Tone: link.Warned, Title: "Not copied", Body: "The terminal does not let programs use the clipboard. Select the text instead."})
			return
		}
		l.Tell(link.Notice{ID: "copy", Title: "Copied", Body: "The " + what + " is on the clipboard."})
	}
}

// key is the key of a program, which the server shows once.
type key struct{ program, text string }

// relay turns the relay on and off and manages the programs that have a key for it.
var relay = component.View(func(c *state.Ctx) element.Node {
	words, copying := link.Words(c), useCopy(c)
	given, give := state.UseState(c, key{})
	form, edit := state.UseState[*relayv1.Client](c, nil)
	listing, list := state.UseState(c, false)
	now := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*relayv1.StatusResponse), opts icebath.FollowOptions) error {
		return w.FollowRelay(ctx, nil, emit, opts).Wait()
	})
	save := useSwitch(c, func() {})
	renew := link.Do(c, link.Act[string]{Name: "Give a new key",
		Ask: func(name string) *link.Question {
			return &link.Question{Title: "Give " + name + " a new key?", Text: "The key it has stops working at once. The new one is shown once.", Yes: "Give a new key", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			made, err := relayv1connect.NewRelayServiceClient(conn).RenewClient(ctx, &relayv1.ClientRequest{Name: name})
			if err == nil {
				give(key{name, made.GetKey()})
			}
			return link.Outcome{}, err
		}})
	remove := link.Do(c, link.Act[string]{Name: "Remove the program",
		Ask: func(name string) *link.Question {
			return &link.Question{Title: "Remove " + name + "?", Text: "Its key stops working at once, and what it used is no longer counted here.", Yes: "Remove", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			_, err := relayv1connect.NewRelayServiceClient(conn).RemoveClient(ctx, &relayv1.ClientRequest{Name: name})
			return link.Outcome{}, err
		}})
	return signin.Steady("relay", now, func(r *relayv1.StatusResponse) element.Node {
		mark, word := listening(r.GetEnabled(), r.GetListening(), r.GetStarting())
		add := ui.Can("Add a program", "a", func() { edit(&relayv1.Client{}) })
		page := []ui.Command{turned(save, r.GetEnabled(), relaySetting), ui.Can("Copy the address", "y", func() { copying("address", r.GetBaseUrl()) }),
			ui.Can("Models", "v", func() { list(true) }), add}
		var trouble, dialog element.Node
		if r.GetProblem() != "" {
			trouble = ui.Status(ui.Failed, r.GetProblem())
		}
		switch {
		case given.text != "":
			dialog = signin.Frame("The key of "+given.program, func() { give(key{}) }, component.Col(component.Props{Gap: 1},
				component.Text("Copy it now. The server keeps no copy, so this is the only time it shows.", ui.Prose), component.Text(given.text, style.Style{TextWrap: style.WrapChar}),
				signin.Buttons(true, ui.Can("Copy the key", "", func() { copying("key", given.text) }), ui.Can("Close", "", func() { give(key{}) }))))
		case form != nil:
			dialog = programForm(programProps{of: form, offered: r.GetProviders(), shut: func() { edit(nil) }, made: func(k key) { edit(nil); give(k) }})
		case listing:
			dialog = signin.Frame("Models the programs can name", func() { list(false) }, relayed())
		}
		return ui.Page([]element.Node{ui.Status(mark, "Relay: "+strings.ToLower(word)), ui.Quiet(r.GetBaseUrl()), ui.Buttons(false, page...)}, trouble,
			ui.Browse(ui.Browser[*relayv1.Client]{Label: "Programs", Items: r.GetClients(), Key: (*relayv1.Client).GetName, Page: page,
				Row: func(a *relayv1.Client) ui.Row {
					return ui.Row{Name: a.GetName(), About: strconv.FormatInt(a.GetRequests(), 10) + " requests, " + dollars(a.GetCost()), Status: used(words, a)}
				},
				Commands: func(a *relayv1.Client) []ui.Command {
					return []ui.Command{ui.Can("Change its limits", "e", func() { edit(a) }), ui.Do("Give a new key", "k", renew, a.GetName()), ui.Do("Remove", "d", remove, a.GetName())}
				},
				Detail: func(a *relayv1.Client) element.Node {
					limit := "None"
					if a.GetLimit() > 0 {
						limit = strconv.Itoa(int(a.GetLimit())) + " requests a minute"
					}
					facts := []ui.Fact{{Label: "Limit", Value: limit}, {Label: "Providers it may use", Value: cmp.Or(strings.Join(titlesOf(r.GetProviders(), a.GetProviders()), ", "), "Every one the relay offers")},
						{Label: "Requests", Value: strconv.FormatInt(a.GetRequests(), 10)}, {Label: "Tokens", Value: setup.Count(a.GetInput()) + " in, " + setup.Count(a.GetOutput()) + " out"},
						{Label: "Estimated cost", Value: dollars(a.GetCost())}}
					if a.GetRefused() > 0 {
						facts[2].State, facts[2].Notes = ui.Attention, []string{strconv.FormatInt(a.GetRefused(), 10) + " were refused, by its limit or by a provider."}
					}
					return ui.Sheet(facts...)
				},
				Empty: ui.Empty("No program has a key", "Another program on this computer reaches your providers through the relay, with a key of its own.", add)}), dialog)
	})
})

func used(words *lang.Language, a *relayv1.Client) string {
	if a.GetLast() == nil {
		return "never used"
	}
	return "used " + words.Ago(time.Since(a.GetLast().AsTime()))
}

// titlesOf returns the titles of the providers that names holds.
func titlesOf(all []*relayv1.Provider, names []string) []string {
	titles := slices.Clone(names)
	for i, name := range names {
		for _, p := range all {
			if p.GetName() == name {
				titles[i] = cmp.Or(p.GetTitle(), name)
			}
		}
	}
	return titles
}

// relayed lists the model names a program sends to the relay.
var relayed = component.View(func(c *state.Ctx) element.Node {
	names := state.UseRef(c, component.ListHandle{})
	copying := useCopy(c)
	all := link.Load(c, func(ctx context.Context, conn link.Conn) ([]string, error) {
		got, err := relayv1connect.NewRelayServiceClient(conn).Models(ctx, &relayv1.ModelsRequest{})
		return got.GetModels(), err
	})
	return signin.Steady("relayed", all, func(all []string) element.Node {
		if len(all) == 0 {
			return ui.Status(ui.Attention, "The relay offers no model. Connect a provider first.")
		}
		return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, ui.Quiet("Enter copies the name.", ui.Line), signin.ArrivingList(names, component.ListProps[string]{Collection: component.Collection[string]{
			Props: component.Props{Label: "Models", MinHeight: style.Cells(min(len(all)+1, 12))}, Ref: names, Items: all, Selected: state.Default(all[0]),
			ItemKey: func(s string) string { return s }, ItemText: func(s string) string { return s }, Filter: component.Filter{Show: len(all) > 8, Placeholder: "Press / to search"},
			OnActivate: func(e component.Entry[string]) { copying("name", e.Item) }},
			Render: func(e component.Entry[string]) element.Node { return component.Text(e.Item, ui.Line) }}))
	})
})

// arrivingInput is a field that takes the keyboard as it appears.
var arrivingInput = component.New(func(c *state.Ctx, p component.TextField) element.Node {
	input := state.UseRef(c, component.TextHandle{})
	ui.UseArrival(c, func() ui.Target { return input.Current })
	p.Ref = input
	return component.Input(component.InputProps{TextField: p})
})

// program is what the form for a program holds.
type program struct {
	name, limit string
	providers   []string
}

type programProps struct {
	of      *relayv1.Client // The program to change. One without a name is a new one.
	offered []*relayv1.Provider
	shut    func()
	made    func(key) // Runs with the key of a new program.
}

// programForm adds a program to the relay, or changes what one may use.
func programForm(p programProps) element.Node {
	title := "Limits of " + p.of.GetName()
	if p.of.GetName() == "" {
		title = "Add a program"
	}
	return signin.Frame(title, p.shut, programFields(p))
}

var programFields = component.New(func(c *state.Ctx, p programProps) element.Node {
	fresh := p.of.GetName() == ""
	title, first := "Change the limits", program{limit: strconv.Itoa(int(p.of.GetLimit())), providers: p.of.GetProviders()}
	if fresh {
		title, first.limit = "Add the program", ""
	}
	save := link.Do(c, link.Act[program]{Name: title, Inline: true, Call: func(ctx context.Context, conn link.Conn, a program) (link.Outcome, error) {
		limit, err := perMinute(a.limit)
		if err != nil {
			return link.Outcome{}, err
		}
		service := relayv1connect.NewRelayServiceClient(conn)
		if !fresh {
			if _, err = service.UpdateClient(ctx, &relayv1.UpdateClientRequest{Name: p.of.GetName(), Limit: &limit, ReplaceProviders: true, Providers: a.providers}); err == nil {
				p.shut()
			}
			return link.Outcome{}, err
		}
		made, err := service.AddClient(ctx, &relayv1.AddClientRequest{Name: strings.TrimSpace(a.name), Limit: limit, Providers: a.providers})
		if err == nil {
			p.made(key{strings.TrimSpace(a.name), made.GetKey()})
		}
		return link.Outcome{}, err
	}})
	options := make([]component.Choice[string], len(p.offered))
	for i, o := range p.offered {
		options[i] = component.Choice[string]{Item: component.Item{ID: o.GetName(), Label: cmp.Or(o.GetTitle(), o.GetName())}, Value: o.GetName()}
	}
	return component.Form(component.FormProps[program]{Field: component.Field[program]{Value: state.Default(first)}, Action: save.Submit,
		Render: func(a state.Binding[program]) element.Node {
			limit := component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Requests a minute"}, Hint: "Empty or 0 sets no limit.", Value: a.Field(func(a *program) *string { return &a.limit }),
				Validate: func(text string) error { _, err := perMinute(text); return err }}}
			var name, which element.Node
			if fresh {
				name = arrivingInput(component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Name of the program"}, Required: true, Value: a.Field(func(a *program) *string { return &a.name })}})
			}
			minute := arrivingInput(limit) // The first of the two on screen takes the keyboard.
			if fresh {
				minute = component.Input(component.InputProps{TextField: limit})
			}
			if len(options) > 0 {
				which = component.MultiSelect(component.MultiSelectProps[string]{Choices: component.Choices[string]{Options: options},
					Field: component.Field[[]string]{Props: component.Props{Label: "Providers it may use", MinHeight: 3, MaxHeight: 8}, Hint: "None marked allows every one.", Value: a.Field(func(a *program) *[]string { return &a.providers })}})
			}
			return component.Col(component.Props{Gap: 1, MinHeight: style.Zero},
				name, minute, which,
				component.Row(component.Props{Gap: 1, FlexShrink: off}, component.Button(component.ButtonProps{Label: "Save", Submit: true, Material: style.Solid, Tone: style.Primary, State: style.Busy.If(save.Pending())}),
					ui.Button(ui.Can("Cancel", "", p.shut), false)))
		}})
})

// perMinute reads a limit the person typed, where nothing means none.
func perMinute(text string) (int32, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil || n < 0 {
		return 0, errors.New("The limit is a whole number, or empty for none.")
	}
	return int32(n), nil
}

// proxy turns the sign-in proxy on and off and chooses the sign-in it uses.
var proxy = component.View(func(c *state.Ctx) element.Node {
	copying := useCopy(c)
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*proxyv1.StatusResponse, error) {
		return proxyv1connect.NewSignInProxyServiceClient(conn).Status(ctx, &proxyv1.StatusRequest{})
	}).On(c, topic)
	state.UseInterval(c, readEvery, now.Reload)
	save := useSwitch(c, now.Reload)
	p, knows := now.Value()
	commands := []ui.Command{turned(save, p.GetEnabled(), proxySetting), ui.Can("Copy the address", "y", func() { copying("address", p.GetBaseUrl()) })}
	if !knows {
		commands = nil // Until the server said how it stands, there is nothing to turn.
	}
	ui.UseCommands(c, commands...)
	return signin.Steady("proxy", now, func(p *proxyv1.StatusResponse) element.Node {
		mark, word := listening(p.GetEnabled(), p.GetListening(), false)
		facts := []ui.Fact{{Label: "Sign-in proxy", Value: word, State: mark, Notes: some(p.GetProblem())}, {Label: "Address for the programs", Value: p.GetBaseUrl()}}
		var picks []ui.Command
		for _, o := range p.GetOffers() {
			f := ui.Fact{Label: cmp.Or(o.GetLabel(), o.GetUpstream().GetTitle()), Value: "Signed in", State: ui.Good}
			if !o.GetReady() {
				f.Value, f.State, f.Notes = "Not signed in", ui.Off, some(o.GetRemedy())
			}
			if o.GetUpstream().GetName() == p.GetUpstream().GetName() {
				f.Value += ", in use"
			} else if o.GetReady() {
				picks = append(picks, ui.Do("Use "+f.Label, "", save, written{upstreamSetting, o.GetUpstream().GetName()}))
			}
			facts = append(facts, f)
		}
		return scrolled("Sign-in proxy", ui.Quiet("One local address that sends requests with your own provider sign-in, whatever key the program gives.", ui.Prose),
			signin.Buttons(false, commands...), ui.Sheet(facts...), ui.Buttons(false, picks...))
	})
})

// listening says how something that listens for other programs does.
func listening(on, listens, starting bool) (ui.State, string) {
	switch {
	case !on:
		return ui.Off, "Off"
	case listens:
		return ui.Good, "On"
	case starting:
		return ui.Working, "Starting"
	}
	return ui.Failed, "On, but it does not listen"
}

func some(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return []string{text}
}
