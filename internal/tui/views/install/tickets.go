package install

import (
	"context"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	installv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/install/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// interactive is the purpose for a ticket that works in every profile, so its request does not include a profile.
const interactive = "interactive"

// ticketsTab lists the available purposes for a helper program's ticket and makes tickets. Its argument lists the profiles that the
// server serves.
var ticketsTab = component.New(func(c *state.Ctx, profiles []string) element.Node {
	env := kit.Use(c)
	purposes := kit.UseQuery(c, func(ctx context.Context) (*installv1.PurposesResponse, error) {
		return daemon(env).Purposes(ctx, &installv1.PurposesRequest{})
	})
	return kit.Load(purposes, func(r *installv1.PurposesResponse) element.Node {
		return column(
			kit.Quiet(kit.T("A ticket lets a helper program connect to the server once, within %s. It has the same rights as this window.",
				seconds(r.GetExpiresInSeconds()))),
			lead(kit.Table(kit.TableProps[string]{
				Label: kit.T("Tickets"), Items: r.GetPurposes(), Key: func(p string) string { return p },
				Columns: []kit.Column[string]{
					{Title: kit.T("Purpose"), Width: 26, Text: func(p string) string { return p }},
					{Title: kit.T("Allows the helper to"), Width: style.Fr(1), Quiet: true, Text: purposeAbout},
				},
				OnOpen: func(p string) { makeTicket(env, p, profiles) },
				Actions: func(p string) []kit.Action {
					return []kit.Action{{Label: kit.T("Make a ticket"), Key: "m", Primary: true, Do: func() { makeTicket(env, p, profiles) }}}
				},
			})),
			kit.Quiet(kit.T("Ticket protocol version %d.", r.GetProtocol())),
		)
	})
})

// purposeAbout describes the access that a ticket's purpose gives to a program.
func purposeAbout(purpose string) string {
	switch purpose {
	case interactive:
		return kit.T("Do everything a client can do, in every profile")
	case "native-http":
		return kit.T("Use one profile's HTTP API")
	case "native-profile-create":
		return kit.T("Create one profile")
	case "native-profile-registry":
		return kit.T("Rename or delete one profile")
	}
	return ""
}

// makeTicket asks for the ticket's details, makes the ticket and shows it.
func makeTicket(env *kit.Env, purpose string, profiles []string) {
	mint := func(ctx context.Context, request *installv1.TicketRequest) error {
		ticket, err := daemon(env).Ticket(ctx, request)
		if err == nil {
			showTicket(env, purpose, ticket)
		}
		return err
	}
	if purpose == interactive {
		env.Confirm(kit.Confirmation{
			Title: kit.T("Make a ticket"), Tone: style.Warning, Yes: kit.T("Make ticket"), No: kit.T("Cancel"),
			Body: kit.T("Make a ticket for a helper program? Anyone who has it can connect once and use every profile the same way you can."),
			Run: func(ctx context.Context) error {
				return mint(ctx, &installv1.TicketRequest{Purpose: purpose, RequestId: uuid.NewString()})
			},
		})
		return
	}
	choices := make([]kit.Choice, len(profiles))
	for i, p := range profiles {
		choices[i] = kit.Choice{Value: p}
	}
	env.Ask(kit.T("Make a ticket"), kit.FormProps{
		Message: &installv1.TicketRequest{Purpose: purpose}, Hide: []string{"purpose"}, Profile: true, Yes: kit.T("Make ticket"),
		Labels:  map[string]string{"profile": kit.T("Profile")},
		Hints:   map[string]string{"profile": kit.T("The ticket works only for this profile. Leave it empty to use this window's profile.")},
		Choices: map[string][]kit.Choice{"profile": choices},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			return mint(ctx, m.(*installv1.TicketRequest))
		},
	})
}

// showTicket shows a ticket with a button to copy it. The ticket is not saved anywhere.
func showTicket(env *kit.Env, purpose string, ticket *installv1.TicketResponse) {
	env.Dialog(kit.Dialog{Title: kit.T("Ticket"), Width: 84, Body: func(shut func()) element.Node {
		return component.Col(component.Props{Gap: 1},
			kit.Banner(style.Warning, kit.T("The ticket works once and expires %s after it was made. It is not shown again.",
				seconds(ticket.GetExpiresInSeconds()))),
			kit.Facts(
				kit.Fact{Label: kit.T("Ticket"), Value: ticket.GetTicket()},
				kit.Fact{Label: kit.T("Purpose"), Value: purpose},
				kit.Fact{Label: kit.T("Profile"), Value: kit.Or(ticket.GetProfile(), kit.T("Every profile"))},
				kit.Fact{Label: kit.T("Server run ID"), Value: ticket.GetInstance()},
			),
			kit.Buttons(
				kit.Action{Label: kit.T("Copy the ticket"), Primary: true, Do: func() { env.Copy(ticket.GetTicket()) }},
				kit.Action{Label: kit.T("Close"), Do: shut},
			),
		)
	}})
}

// seconds formats a number of seconds with its unit.
func seconds(n int32) string {
	return kit.N(n, "%d second", "%d seconds", n)
}
