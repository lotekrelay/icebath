package network

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	relayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// clientNamed returns the relay client with a name, ignoring letter case, or nil.
func clientNamed(r *relayv1.StatusResponse, name string) *relayv1.Client {
	for _, client := range r.GetClients() {
		if strings.EqualFold(client.GetName(), name) {
			return client
		}
	}
	return nil
}

// relayClientsProps are the props of relayClients.
type relayClientsProps struct {
	relay *relayv1.StatusResponse
	start string // Name of the client to select first
}

// relayClients is the table of applications that have a key.
var relayClients = component.New(func(c *state.Ctx, props relayClientsProps) element.Node {
	env := kit.Use(c)
	clients := props.relay.GetClients()
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Add a client"), Key: "a", Primary: true, Do: func() { askClient(env, props.relay, nil, clientDraft{}) }},
	}}, lead(kit.Table(kit.TableProps[*relayv1.Client]{
		Label: kit.T("Clients"), Items: clients, Key: (*relayv1.Client).GetName, Filter: len(clients) > 8,
		Selected: useRow(c, clients, (*relayv1.Client).GetName, props.start),
		Empty:    kit.T("No application has a key yet. Add a client for each application that may use your providers."),
		Columns: []kit.Column[*relayv1.Client]{
			{Title: kit.T("Client"), Width: style.Fr(2), Text: (*relayv1.Client).GetName},
			{Title: kit.T("Providers"), Width: style.Fr(2), Quiet: true, Text: allowed},
			{Title: kit.T("Limit"), Width: 13, Text: func(client *relayv1.Client) string { return limitText(client.GetLimit(), true) }},
			{Title: kit.T("Requests"), Width: 11, Align: style.End, Text: func(client *relayv1.Client) string { return kit.Number(client.GetRequests()) }},
			{Title: kit.T("Tokens"), Width: 10, Align: style.End, Text: func(client *relayv1.Client) string { return kit.Number(tokens(client)) }},
			{Title: kit.T("Last request"), Width: 16, Text: func(client *relayv1.Client) string { return kit.Ago(at(client.GetLast())) }},
		},
		OnOpen:  func(client *relayv1.Client) { openClient(env, client.GetName()) },
		Actions: func(client *relayv1.Client) []kit.Action { return clientActions(env, props.relay, client, nil) },
	})))
})

// allowed says which providers a client may use.
func allowed(client *relayv1.Client) string {
	if len(client.GetProviders()) == 0 {
		return kit.T("All")
	}
	return strings.Join(client.GetProviders(), ", ")
}

// limitText says how many requests a client may send. The few argument selects a short text for a table column.
func limitText(limit int32, few bool) string {
	switch {
	case limit <= 0:
		return kit.T("No limit")
	case few:
		return kit.T("%d a minute", limit)
	}
	return kit.N(limit, "%d request a minute", "%d requests a minute", limit)
}

// tokens returns how many tokens a client has read and written.
func tokens(client *relayv1.Client) int64 {
	return client.GetInput() + client.GetCacheRead() + client.GetOutput()
}

// clientActions returns the actions for a client. After removing the client, they call leave.
func clientActions(env *kit.Env, r *relayv1.StatusResponse, client *relayv1.Client, leave func()) []kit.Action {
	name := client.GetName()
	return []kit.Action{
		{Label: kit.T("Edit"), Key: "e", Do: func() { askClient(env, r, client, clientDraft{}) }},
		{Label: kit.T("New key"), Key: "n", Tone: style.Warning,
			Confirm: kit.T("Make a new key for %s? Its old key stops working at once, so the application needs the new key.", name),
			Run: func(ctx context.Context) error {
				answer, err := relayService(env).RenewClient(ctx, &relayv1.ClientRequest{Name: name, RequestId: uuid.NewString()})
				if err == nil {
					showKey(env, r, name, answer.GetKey())
				}
				return err
			}},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove %s? Its key stops working at once, and its usage counts are lost.", name),
			Run: func(ctx context.Context) error {
				_, err := relayService(env).RemoveClient(ctx, &relayv1.ClientRequest{Name: name, RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				env.Done(kit.T("%s is removed", name))
				if leave != nil {
					leave()
				}
				return nil
			}},
	}
}

// openClient opens a client's page.
func openClient(env *kit.Env, name string) {
	env.Push(name, clientPage(name))
}

// clientPage shows a client's permissions and usage, and updates while the client uses the relay.
var clientPage = component.New(func(c *state.Ctx, name string) element.Node {
	env := kit.Use(c)
	relay, _ := useRelay(c)
	client := clientNamed(relay.Value, name)
	var actions []kit.Action
	if client != nil {
		actions = clientActions(env, relay.Value, client, func() { env.Back() })
	}
	return kit.Body(kit.BodyProps{Actions: actions}, kit.Load(relay, func(r *relayv1.StatusResponse) element.Node {
		if client == nil {
			return kit.Empty(kit.T("The relay has no client named %s.", name))
		}
		last := kit.T("Never")
		if client.GetLast() != nil {
			last = when(client.GetLast())
		}
		return scroll(
			kit.Section(kit.T("Permissions"), kit.Facts(
				kit.Fact{Label: kit.T("Providers"), Value: allowed(client)},
				kit.Fact{Label: kit.T("Limit"), Value: limitText(client.GetLimit(), false)},
				kit.Fact{Label: kit.T("Base URL"), Value: r.GetBaseUrl()},
			)),
			kit.Section(kit.T("Usage"), kit.Facts(
				kit.Fact{Label: kit.T("Requests"), Value: kit.Number(client.GetRequests())},
				kit.Fact{Label: kit.T("Refused requests"), Value: kit.Number(client.GetRefused()), Hint: kit.T("Refused by the limit or by a provider.")},
				kit.Fact{Label: kit.T("Tokens read"), Value: kit.Number(client.GetInput())},
				kit.Fact{Label: kit.T("Tokens from a cache"), Value: kit.Number(client.GetCacheRead())},
				kit.Fact{Label: kit.T("Tokens written"), Value: kit.Number(client.GetOutput())},
				kit.Fact{Label: kit.T("Tokens for reasoning"), Value: kit.Number(client.GetReasoning())},
				kit.Fact{Label: kit.T("Estimated cost"), Value: fmt.Sprintf("$%.4f", client.GetCost()),
					Hint: kit.T("Includes only models with a known price.")},
				kit.Fact{Label: kit.T("Last request"), Value: last},
				kit.Fact{Label: kit.T("Added"), Value: when(client.GetMade())},
			)),
		)
	}))
})

// clientDraft is the client form's current input.
type clientDraft struct {
	name      string
	providers []string
	limit     float64
}

// clientFormProps are the props of clientForm.
type clientFormProps struct {
	relay  *relayv1.StatusResponse
	client *relayv1.Client // Client to edit, or nil to add a new client
	draft  clientDraft
	shut   func()
}

// askClient asks for a new client's name and permissions, or for changes to an existing client.
func askClient(env *kit.Env, r *relayv1.StatusResponse, client *relayv1.Client, draft clientDraft) {
	title := kit.T("Add a client")
	if client != nil {
		title = kit.T("Edit %s", client.GetName())
		draft = clientDraft{name: client.GetName(), providers: client.GetProviders(), limit: float64(client.GetLimit())}
	}
	env.Dialog(kit.Dialog{Title: title, Width: 76, Body: func(shut func()) element.Node {
		return clientForm(clientFormProps{relay: r, client: client, draft: draft, shut: shut})
	}})
}

// clientForm edits a new client's name, a client's allowed providers and its request limit.
var clientForm = component.New(func(c *state.Ctx, props clientFormProps) element.Node {
	env := kit.Use(c)
	draft, setDraft := state.UseState(c, props.draft)
	sends := useSending(c, props.shut)
	edit := func(change func(d *clientDraft)) {
		change(&draft)
		setDraft(draft)
	}
	send := func() {
		sends.run(func(ctx context.Context) error { return saveClient(ctx, env, props, draft) })
	}
	var name element.Node
	if props.client == nil {
		name = component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: kit.T("Name"), AutoFocus: true}, Required: true,
				Hint:  kit.T("The application's name: up to 40 letters, digits, dots, dashes or underscores."),
				Value: state.Bind(draft.name, func(next string) { edit(func(d *clientDraft) { d.name = next }) }),
			},
			OnSubmit: func(string) { send() },
		}})
	}
	yes := kit.T("Add")
	if props.client != nil {
		yes = kit.T("Save")
	}
	return fenced(
		name,
		clientProviders(props.relay, draft, func(next []string) { edit(func(d *clientDraft) { d.providers = next }) }),
		component.NumberInput(component.NumberInputProps{
			Number: component.Number{Field: component.Field[float64]{
				Props: component.Props{Label: kit.T("Requests per minute"), AutoFocus: props.client != nil},
				Hint:  kit.T("How many requests the client may send in a minute. 0 means unlimited."),
				Value: state.Bind(draft.limit, func(next float64) { edit(func(d *clientDraft) { d.limit = next }) }),
			}, Max: 1_000_000},
		}),
		sends.footer(yes, send),
	)
})

// clientProviders is the field for choosing a client's allowed providers.
func clientProviders(r *relayv1.StatusResponse, draft clientDraft, set func(next []string)) element.Node {
	var options []component.Choice[string]
	add := func(name, title, note string) {
		options = append(options, component.Choice[string]{Item: component.Item{ID: name, Label: title, Badge: note}, Value: name})
	}
	for _, p := range r.GetProviders() {
		note := ""
		if !p.GetOffered() {
			note = kit.T("not offered")
		}
		add(p.GetName(), kit.Or(p.GetTitle(), p.GetName()), note)
	}
	// A provider that is missing from the profile stays in the list while the client has it, so that the user can remove it.
	for _, name := range draft.providers {
		if !slices.ContainsFunc(options, func(o component.Choice[string]) bool { return o.Value == name }) {
			add(name, name, kit.T("not in this profile"))
		}
	}
	if len(options) == 0 {
		return kit.Quiet(kit.T("This profile has no providers yet. The client may use every provider you add."))
	}
	return component.MultiSelect(component.MultiSelectProps[string]{
		Field: component.Field[[]string]{
			Props: component.Props{Label: kit.T("Providers"), Style: style.Style{MaxHeight: 8}},
			Hint:  kit.T("The providers the client may use. If you do not choose any, it may use all providers."),
			Value: state.Bind(draft.providers, set),
		},
		Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: len(options) > 8}},
	})
}

// saveClient adds the form's client and shows its key, or saves the changes to an existing client.
func saveClient(ctx context.Context, env *kit.Env, props clientFormProps, draft clientDraft) error {
	limit := int32(draft.limit)
	if props.client == nil {
		name := strings.TrimSpace(draft.name)
		answer, err := relayService(env).AddClient(ctx, &relayv1.AddClientRequest{
			Name: name, Providers: draft.providers, Limit: limit, RequestId: uuid.NewString(),
		})
		if err == nil {
			showKey(env, props.relay, name, answer.GetKey())
		}
		return err
	}
	request := &relayv1.UpdateClientRequest{Name: props.client.GetName()}
	if limit != props.client.GetLimit() {
		request.Limit = &limit
	}
	if !slices.Equal(draft.providers, props.client.GetProviders()) {
		request.ReplaceProviders, request.Providers = true, draft.providers
	}
	if request.Limit == nil && !request.ReplaceProviders {
		return nil
	}
	answer, err := relayService(env).UpdateClient(ctx, request)
	if err == nil {
		saved := answer.GetClient()
		env.Notify(style.Success, saved.GetName(), kit.T("Providers: %s. Limit: %s.", allowed(saved), limitText(saved.GetLimit(), false)))
	}
	return err
}

// showKey shows a client's key. The server returns the key only once.
func showKey(env *kit.Env, r *relayv1.StatusResponse, name, key string) {
	env.Dialog(kit.Dialog{Title: kit.T("Key for %s", name), Tone: style.Success, Width: 84, Body: func(shut func()) element.Node {
		var off element.Node
		if !r.GetEnabled() {
			off = kit.Banner(style.Warning, kit.T("The relay is off. The key works once you turn it on."))
		}
		return fenced(
			component.Text(kit.T("Copy the key and give it to the application. It is shown only once.")),
			component.Selectable(component.SelectableProps{}, kit.Facts(
				kit.Fact{Label: kit.T("Key"), Value: key, Tone: style.Success},
				kit.Fact{Label: kit.T("Base URL"), Value: r.GetBaseUrl()},
			)),
			off,
			component.Row(component.Props{Gap: 1, JustifyContent: style.End, FlexShrink: style.Off},
				component.Button(component.ButtonProps{Label: kit.T("Copy the base URL"), Height: 1,
					OnClick: kit.Clicked(func() { env.Copy(r.GetBaseUrl()) })}),
				component.Button(component.ButtonProps{Label: kit.T("Copy the key"), Height: 1, AutoFocus: true, Tone: style.Primary,
					OnClick: kit.Clicked(func() { env.Copy(key) })}),
				component.Button(component.ButtonProps{Label: kit.T("Close"), Height: 1, OnClick: kit.Clicked(shut)}),
			),
		)
	}})
}
