package localmodels

import (
	"context"
	"strconv"

	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// serversPage lists the llama.cpp servers on the server's computer that icebath does not run. The start prop is the port for the
// initially selected server.
var serversPage = component.New(func(c *state.Ctx, start string) element.Node {
	env := kit.Use(c)
	d := desk{env}
	found := kit.UseQuery(c, func(ctx context.Context) (*llamacppv1.ServersResponse, error) {
		return d.models().Servers(ctx, &llamacppv1.ServersRequest{})
	})
	port := func(o *llamacppv1.Other) string { return strconv.Itoa(int(o.GetPort())) }
	at := state.UseMemo(c, func() pick { return newPick(start) }, state.OnMount)
	selected := useRow(c, at, found.Value.GetServers(), (*llamacppv1.Other).GetAddress, port)
	return kit.Body(kit.BodyProps{
		About: kit.T("Other llama.cpp servers on the server's computer, which a profile can use as providers."),
		Actions: []kit.Action{
			{Label: kit.T("Search again"), Key: "r", Do: found.Reload},
			{Label: kit.T("Choose ports to check"), Key: "g", Do: func() { env.Open(kit.SettingsView, portsKey) }},
		},
	}, kit.Load(found, func(r *llamacppv1.ServersResponse) element.Node {
		return kit.Table(kit.TableProps[*llamacppv1.Other]{
			Label: kit.T("Other servers"), Items: r.GetServers(), Key: (*llamacppv1.Other).GetAddress, Selected: selected,
			Empty: kit.T("No other llama.cpp server was found. If a server uses a different port, add that port in the settings."),
			Columns: []kit.Column[*llamacppv1.Other]{
				{Title: kit.T("Address"), Width: 28, Text: (*llamacppv1.Other).GetAddress},
				{Title: kit.T("Models"), Width: style.Fr(2), Text: func(o *llamacppv1.Other) string {
					if o.GetKeyed() {
						return kit.T("Needs a key")
					}
					return list(o.GetModels()...)
				}},
				{Title: kit.T("Provider"), Width: style.Fr(1), Quiet: true, Text: func(o *llamacppv1.Other) string {
					return kit.Or(o.GetProvider(), kit.T("Not added"))
				}},
			},
			OnOpen: func(o *llamacppv1.Other) { env.Show(o.GetAddress(), kit.Facts(serverFacts(o)...)) },
			Actions: func(o *llamacppv1.Other) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Add as a provider"), Key: "a", Primary: true, Hidden: o.GetProvider() != "",
						Run: func(ctx context.Context) error {
							added, err := d.providers().Add(ctx, &providerv1.AddRequest{
								Spec: o.GetSpec(), Title: o.GetTitle(), BaseUrl: o.GetAddress(), RequestId: requestID(),
							})
							if err != nil {
								return err
							}
							env.Notify(good, kit.T("Provider added"),
								kit.T("%s is a provider in this profile. You can choose its models for a session.", added.GetProvider().GetDisplayName()))
							found.Reload()
							return nil
						}},
					{Label: kit.T("Open the provider"), Key: "o", Hidden: o.GetProvider() == "", Do: func() { env.Open("providers", o.GetProvider()) }},
				}
			},
		})
	}))
})

// serverFacts lists another server's details.
func serverFacts(o *llamacppv1.Other) []kit.Fact {
	key := ""
	if o.GetKeyed() {
		key = kit.T("This server needs a key, so its models cannot be listed. Add the server, then give its provider the key.")
	}
	return []kit.Fact{
		{Label: kit.T("Kind"), Value: o.GetKind()},
		{Label: kit.T("Port"), Value: strconv.Itoa(int(o.GetPort()))},
		{Label: kit.T("Models"), Value: list(o.GetModels()...)},
		{Label: kit.T("In memory"), Value: list(o.GetLoaded()...)},
		{Label: kit.T("Key"), Value: key, Tone: style.Warning},
		{Label: kit.T("Provider"), Value: kit.Or(o.GetProvider(), kit.T("Not added to this profile"))},
	}
}
