package messaging

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Two icebaths are paired once each has the address and the key of the other. One line of text carries both: it is made on one side and
// pasted on the other, and icebath-web reads and writes the same line.
const pairMark = "icebath-pair:"

// invitation is what one icebath tells another to be reached.
type invitation struct{ address, profile, key string }

func (i invitation) line() string {
	text, _ := json.Marshal([]string{i.address, i.profile, i.key}) // Strings always marshal.
	return pairMark + base64.RawURLEncoding.EncodeToString(text)
}

// readInvitation reads the line another icebath made.
func readInvitation(text string) (invitation, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), pairMark)
	if !ok {
		return invitation{}, false
	}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(rest, "="))
	var parts []string
	if err != nil || json.Unmarshal(data, &parts) != nil || len(parts) != 3 {
		return invitation{}, false
	}
	return invitation{parts[0], parts[1], parts[2]}, true
}

// reached is how other icebaths reach this profile.
type reached struct {
	invitation
	end    *mcpv1.EndpointResponse
	public bool // The person gave the server a public address.
}

func useReached(c *state.Ctx) link.Data[reached] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (reached, error) {
		end, err := mcpv1connect.NewMcpServiceClient(conn).Endpoint(ctx, &mcpv1.EndpointRequest{})
		if err != nil {
			return reached{}, err
		}
		peers, err := peersv1connect.NewPeersServiceClient(conn).List(ctx, &peersv1.ListRequest{})
		now := reached{end: end, public: peers.GetReachedAt() != "", invitation: invitation{key: end.GetKey()}}
		for _, address := range []string{end.GetUrl(), end.GetLocalUrl()} {
			at, wrong := url.Parse(address)
			if address == "" || wrong != nil {
				continue
			}
			before, after, _ := strings.Cut(at.Path, "/p/")
			now.profile, _, _ = strings.Cut(after, "/")
			at.Path, at.RawPath = before, ""
			now.address = at.String()
			break
		}
		if now.public {
			now.address = peers.GetReachedAt()
		}
		return now, err
	})
}

type inviteProps struct{ shut func() }

// invite makes the line another icebath is paired with, and says what it lets that one do.
var invite = component.New(func(c *state.Ctx, p inviteProps) element.Node {
	nav, copied := state.Use(c, shell.Current), useCopy(c)
	open, show := state.UseState(c, false)
	now, limits := useReached(c), useLimits(c)
	renew := link.Do(c, link.Act[string]{Name: "Replace the key", Inline: true, Done: func(string, link.Outcome) { now.Reload() }, Ask: func(string) *link.Question {
		return &link.Question{Title: "Replace the key of this profile?", Text: "Every icebath and every program that uses the key now is cut off until it gets the new one.", Yes: "Replace it", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, variable string) (link.Outcome, error) {
		_, err := configv1connect.NewConfigServiceClient(conn).Unset(ctx, &configv1.UnsetRequest{Key: variable, Consented: link.Consented(ctx)})
		return link.Did("The old key works no more. This line has the new one."), err
	}})
	can, _ := limits.Value()
	return ui.Show(now, func(now reached) element.Node {
		switch {
		case now.end.GetWithheld() != "":
			return arrivingButtons(ui.Status(ui.Attention, now.end.GetWithheld()), ui.Can("Close", "", p.shut))
		case now.address == "":
			why := now.end.GetProblem()
			if why == "" {
				why = "This server listens on no address, so no other icebath reaches it."
			}
			return arrivingButtons(ui.Status(ui.Attention, why), ui.Can("Set the public address", "", func() { p.shut(); nav.Setting("server.public_url") }), ui.Can("Close", "", p.shut))
		}
		line, word := pairMark+strings.Repeat("•", 24), "Show it"
		if open {
			line, word = now.line(), "Hide it"
		}
		var far, seat element.Node
		if !now.public {
			far = ui.Quiet("This icebath has no public address, so another computer may not reach the address in the line.", ui.Prose)
		}
		if at := can.GetLink(); at != nil {
			seat = ui.Status(ui.Good, "Rooms of the other icebath can seat this profile as a member.")
			if !at.GetEnabled() {
				seat = ui.Status(ui.Off, strings.Join(some("Rooms of the other icebath cannot seat this profile yet.", at.GetReasonWords(), at.GetAdvice()), " "))
			}
		}
		return body("Let another icebath in", component.Text("Paste this line on the other icebath, under Messaging, Other icebaths, Pair with one. For work in both directions, pair this one with the other the same way.", ui.Prose),
			component.Text(line, style.Style{TextWrap: style.WrapChar}),
			arrivingButtons(nil, ui.Can("Copy the line", "", func() { copied("the line", now.line()) }), ui.Can(word, "", func() { show(!open) }), ui.Do("Replace the key", "", renew, now.end.GetKeyVariable()), ui.Can("Close", "", p.shut)),
			ui.Outcome(renew), ui.Status(ui.Attention, "Whoever has this line can use the agent of this profile as you do. It does not run out by itself: it works until you replace the key."),
			facts(ui.Fact{Label: "Address", Value: now.address}, ui.Fact{Label: "Profile", Value: now.profile}, ui.Fact{Label: "Key kept in", Value: now.end.GetKeyVariable()}), far, seat)
	})
})

type pairProps struct {
	of   *peersv1.Peer // The icebath whose pairing changes. Nil pairs with a new one.
	shut func()
	done func(name string)
}

type pairing struct {
	line, name, address, profile, key, note string
	known                                   bool
}

// check has the server look at each value before any is saved, by the rules of the table it keeps the pairings in. It returns what is wrong
// by field.
func (a pairing) check(ctx context.Context, conn link.Conn) (map[string]string, error) {
	service, found := configv1connect.NewConfigServiceClient(conn), map[string]string{}
	all, err := service.List(ctx, &configv1.ListRequest{})
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(all.GetSettings(), func(x *configv1.Setting) bool { return within(x, "peers") && len(x.GetEntry().GetFields()) > 0 })
	if at < 0 {
		return found, nil // The save itself says what is wrong.
	}
	name := strings.TrimSpace(a.name)
	if a.known {
		name = "new" // The server judges the values the same under a name that is free.
	}
	key, entry := icebath.EntryKey(all.GetSettings()[at].GetKey(), name), map[string]string{}
	// One value after the other joins the entry, so the first the server refuses is the one that is wrong.
	for _, one := range []struct{ field, text string }{{"url", a.address}, {"profile", a.profile}, {"note", a.note}} {
		if one.text = strings.TrimSpace(one.text); one.text == "" {
			continue
		}
		entry[one.field] = one.text
		value, err := icebath.EncodeValue(entry)
		if err != nil {
			return nil, err
		}
		said, err := service.Validate(ctx, &configv1.ValidateRequest{Key: key, Input: &configv1.ValidateRequest_Value{Value: value}})
		if err != nil {
			return nil, err
		}
		if said.GetProblem() != "" {
			found[one.field] = said.GetProblem()
			if one.field == "url" {
				break // Nothing else is judged without an address.
			}
			delete(entry, one.field)
		}
	}
	return found, nil
}

// pair pairs with another icebath from the line it made, or from its address and key.
var pair = component.New(func(c *state.Ctx, p pairProps) element.Node {
	wrong, tell := state.UseState(c, map[string]string{})
	save := link.Do(c, link.Act[pairing]{Name: "Pair with it", Inline: true, Call: func(ctx context.Context, conn link.Conn, a pairing) (link.Outcome, error) {
		found, err := a.check(ctx, conn)
		if err != nil {
			return link.Outcome{}, err
		}
		if tell(found); len(found) > 0 {
			return link.Outcome{Tone: link.Broke, Said: unsaved(len(found))}, nil
		}
		done, err := peersv1connect.NewPeersServiceClient(conn).Save(ctx, &peersv1.SaveRequest{Key: strings.TrimSpace(a.key),
			Peer: &peersv1.Peer{Name: strings.TrimSpace(a.name), Url: strings.TrimSpace(a.address), Profile: strings.TrimSpace(a.profile), Note: strings.TrimSpace(a.note)}})
		if code := connect.CodeOf(err); err != nil && (code == connect.CodeInvalidArgument || code == connect.CodeFailedPrecondition) {
			// The other values passed, so the refusal is about the key or the name.
			at := "name"
			if a.known || strings.ContainsAny(strings.TrimSpace(a.key), " \t") {
				at = "key"
			}
			tell(map[string]string{at: link.Sentence(err)})
			return link.Outcome{Tone: link.Broke, Said: unsaved(1)}, nil
		}
		if err == nil {
			p.done(done.GetPeer().GetName())
		}
		return link.Outcome{}, err
	}})
	yes, first := "Pair", pairing{}
	if p.of != nil {
		yes, first = "Save", pairing{known: true, name: p.of.GetName(), address: p.of.GetUrl(), profile: p.of.GetProfile(), note: p.of.GetNote()}
	}
	return component.Form(component.FormProps[pairing]{Field: component.Field[pairing]{Value: state.Default(first)}, Action: save.Submit, Render: func(a state.Binding[pairing]) element.Node {
		at := a.Get()
		line := component.InputProps{Label: "Pairing line", Placeholder: pairMark + "...", Mask: '•', Hint: "On the other icebath open Messaging, Other icebaths, and choose Let another one in.", Value: state.Bind(at.line, func(text string) {
			a.Update(func(now pairing) pairing {
				if now.line = text; now.line != "" {
					if i, ok := readInvitation(text); ok {
						now.address, now.profile, now.key = i.address, i.profile, i.key
					}
				}
				return now
			})
		})}
		if at.line != "" {
			if _, ok := readInvitation(at.line); ok {
				line.Hint = "It is read. The address, the profile and the key come from it."
			} else {
				line.Err = errors.New("That is not a pairing line. Paste all of it, or fill in the fields below.")
			}
		}
		name := field("Name here", "What you call it, in lowercase letters, digits, - and _.", a.Field(func(a *pairing) *string { return &a.name }))
		name.Required = true
		address := field("Address", "", a.Field(func(a *pairing) *string { return &a.address }))
		address.Required, address.Placeholder = true, "https://"
		key := field("Its key", "The API key of the profile there. It is kept on the server and never shown again.", a.Field(func(a *pairing) *string { return &a.key }))
		key.Mask = '•'
		if p.of.GetKeyed() {
			key.Placeholder = "Set. Type to replace it"
		}
		profile := field("Profile there", "It may stay empty for the one it starts with.", a.Field(func(a *pairing) *string { return &a.profile }))
		note := field("Note", "", a.Field(func(a *pairing) *string { return &a.note }))
		for at, input := range map[string]*component.InputProps{"name": &name, "url": &address, "profile": &profile, "note": &note, "key": &key} {
			if wrong[at] != "" {
				input.Err = errors.New(wrong[at])
			}
		}
		var top, called element.Node
		if p.of == nil {
			top, called = arriving(line), component.Input(name)
		} else {
			called = ui.Quiet("It is called " + p.of.GetName() + " here.")
		}
		return formed(yes, ends(went(save), sends(sendsProps{yes: yes, busy: save.Pending(), shut: p.shut})), top, called, component.Input(address), component.Input(profile),
			component.Input(key), component.Input(note))
	}})
})
