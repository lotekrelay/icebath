package signin

import (
	"cmp"
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1/llamacppv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

// addressSetting is the setting of a sign-in that gives the server address of the provider it adds (provider.v1.Spec.needs_address).
const addressSetting = "base_url"

// ConnectProps configures a [Connect].
type ConnectProps struct {
	Done  func(provider string) // Runs with the name of the provider that is connected now.
	First []ui.Command          // Rows above the kinds of provider, such as running a model on this computer.
	Back  func()                // Leaves the choice of a provider. Nil shows no way back.
}

// Connect connects a model provider from nothing: what the server found on its computer first, then every kind of provider it knows, then
// the address and the sign-in the chosen kind needs.
func Connect(p ConnectProps) element.Node { return connect(p) }

// offer is a row of [Connect].
type offer struct {
	key, group, title, about, status string
	first                            *ui.Command
	spec                             *providerv1.Spec
	at                               string // The address of a server that was found.
}

var connect = component.New(func(c *state.Ctx, p ConnectProps) element.Node {
	profile := Within(c)
	specs := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*providerv1.Spec, error) {
		all, err := providerv1connect.NewProviderServiceClient(conn).Specs(ctx, &providerv1.SpecsRequest{Profile: profile})
		return all.GetSpecs(), err
	}, profile)
	found := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*llamacppv1.Other, error) {
		all, err := llamacppv1connect.NewLocalModelsServiceClient(conn).Servers(ctx, &llamacppv1.ServersRequest{Profile: profile})
		return all.GetServers(), err
	}, profile)
	chosen, choose := state.UseState[*providerv1.Spec](c, nil)
	add := link.Do(c, link.Act[added]{Name: "Add the provider", Inline: true, Call: func(ctx context.Context, conn link.Conn, a added) (link.Outcome, error) {
		done, err := providerv1connect.NewProviderServiceClient(conn).Add(ctx, &providerv1.AddRequest{Profile: profile, Spec: a.spec, Title: a.title, BaseUrl: a.address})
		if err == nil {
			p.Done(done.GetProvider().GetName())
		}
		return link.Outcome{}, err
	}})
	if chosen != nil {
		return kind(kindProps{spec: chosen, done: p.Done, back: func() { choose(nil) }})
	}
	return Steady("kinds", specs, func(all []*providerv1.Spec) element.Node {
		others, _ := found.Value()
		return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, ui.Outcome(add), offers(offersProps{
			all: offersOf(p.First, all, others), busy: add, back: p.Back,
			pick: func(o offer) {
				switch {
				case o.first != nil:
					o.first.Run()
				case o.at != "":
					add.Run(added{spec: o.spec.GetName(), title: o.title, address: o.at})
				case o.spec.GetSkipsCredentials() && !o.spec.GetNeedsAddress():
					add.Run(added{spec: o.spec.GetName()})
				default:
					choose(o.spec)
				}
			}}))
	})
})

// added is a provider to add without a sign-in.
type added struct{ spec, title, address string }

// offersOf puts what can be connected into rows: first, then the servers that were found, then the kinds of provider in the server's order.
func offersOf(first []ui.Command, specs []*providerv1.Spec, others []*llamacppv1.Other) []offer {
	var all []offer
	for i := range first {
		all = append(all, offer{key: "first:" + first[i].Label, title: first[i].Label, about: first[i].Description, first: &first[i]})
	}
	for _, o := range others {
		if o.GetProvider() != "" {
			continue // The profile has it already.
		}
		about := o.GetAddress()
		if n := len(o.GetModels()); n > 0 {
			about += ", serves " + strings.Join(o.GetModels()[:min(n, 3)], ", ")
		}
		row := offer{key: "at:" + o.GetAddress(), group: "Running on the icebath computer", title: cmp.Or(o.GetTitle(), o.GetKind()), about: about,
			spec: &providerv1.Spec{Name: o.GetSpec()}, at: o.GetAddress()}
		if o.GetKeyed() {
			row.status = "needs a key"
		}
		all = append(all, row)
	}
	for _, s := range specs {
		if !s.GetUsable() {
			continue
		}
		row := offer{key: s.GetName(), group: s.GetGroupTitle(), title: s.GetDisplayName(), about: s.GetDescription(), spec: s}
		if s.GetDetectedSource() != "" {
			row.status = "found in " + s.GetDetectedSource()
		} else if len(s.GetProviders()) > 0 {
			row.status = "added"
		}
		all = append(all, row)
	}
	return all
}

type offersProps struct {
	all  []offer
	busy link.Doing[added, struct{}]
	pick func(offer)
	back func()
}

var offers = component.New(func(c *state.Ctx, p offersProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	query, ask := state.UseState(c, "")
	name := UseSearch(c, true)
	ui.UseArrival(c, func() ui.Target { return list.Current })
	all := matching(p.all, query)
	first := ""
	if len(all) > 0 {
		first = all[0].key
	}
	selected, choose := state.UseState(c, first)
	if !slices.ContainsFunc(all, func(o offer) bool { return o.key == selected }) {
		selected = first
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		component.List(component.ListProps[offer]{Collection: component.Collection[offer]{
			Props: component.Props{ID: name, Label: "What to connect", Style: style.Style{MinHeight: 6, FlexGrow: 1, FlexBasis: style.Zero}}, Ref: list, Items: all,
			ItemKey: func(o offer) string { return o.key }, ItemText: func(o offer) string { return o.title }, Selected: state.Bind(selected, choose),
			Filter:     component.Filter{Show: true, Placeholder: "Press / to search", Query: state.Bind(query, ask), Manual: true},
			OnActivate: func(e component.Entry[offer]) { p.pick(e.Item) }},
			Group: func(o offer) string {
				if query != "" {
					return ""
				}
				return o.group
			},
			Render: func(e component.Entry[offer]) element.Node {
				mark := ui.Mark(ui.Plain)
				if on, going := p.busy.On(); going && on.spec == e.Item.spec.GetName() && on.address == e.Item.at {
					mark = ui.Mark(ui.Working)
				}
				return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, mark,
					component.Text(e.Item.title, ui.Line, style.Style{Width: style.Clamp(14, style.Pct(34), 26), FlexShrink: style.Off}),
					ui.Quiet(e.Item.about, ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}),
					ui.Quiet(e.Item.status, ui.Line, style.Style{FlexShrink: style.Off, MaxWidth: style.Pct(30)}))
			}}), back(p.back))
})

// matching returns the offers that hold every word of the query, those that hold them in their title first.
func matching(all []offer, query string) []offer {
	words := strings.Fields(strings.ToLower(query))
	holds := func(text string) bool {
		text = strings.ToLower(text)
		return !slices.ContainsFunc(words, func(word string) bool { return !strings.Contains(text, word) })
	}
	if len(words) == 0 {
		return all
	}
	var titled, rest []offer
	for _, o := range all {
		if holds(o.title) {
			titled = append(titled, o)
		} else if holds(strings.Join(append([]string{o.title, o.about}, o.spec.GetAliases()...), " ")) {
			rest = append(rest, o)
		}
	}
	return append(titled, rest...)
}

type kindProps struct {
	spec *providerv1.Spec
	done func(string)
	back func()
}

// kind connects one kind of provider: the address of its server where it has none of its own, then its sign-in.
var kind = component.New(func(c *state.Ctx, p kindProps) element.Node {
	profile := Within(c)
	address, setAddress := state.UseState(c, "")
	given, give := state.UseState(c, "")
	add := link.Do(c, link.Act[added]{Name: "Add the provider", Inline: true, Call: func(ctx context.Context, conn link.Conn, a added) (link.Outcome, error) {
		done, err := providerv1connect.NewProviderServiceClient(conn).Add(ctx, &providerv1.AddRequest{Profile: profile, Spec: a.spec, BaseUrl: a.address})
		if err == nil {
			p.done(done.GetProvider().GetName())
		}
		return link.Outcome{}, err
	}})
	var about element.Node
	if p.spec.GetDescription() != "" {
		about = ui.Quiet(p.spec.GetDescription(), ui.Prose)
	}
	head := component.Col(component.Props{FlexShrink: style.Off}, ui.Title(p.spec.GetDisplayName()), about)
	if p.spec.GetNeedsAddress() && given == "" {
		next := func() {
			if text := strings.TrimSpace(address); text != "" {
				give(text)
			}
		}
		return component.Col(component.Props{Gap: 1}, head,
			field(fieldProps{label: "Server address", hint: "The address its API answers at, such as http://127.0.0.1:8080/v1", value: state.Bind(address, setAddress), send: next}),
			ui.Buttons(false, ui.Can("Go on", "enter", next), ui.Can("Back", "", p.back)))
	}
	sign := Props{Subject: icebath.SignInSubject{Kind: icebath.SignInProviderKind, Name: p.spec.GetName()}, Back: p.back,
		Done: func(signed *icebath.SignedIn) { p.done(signed.SignIn.GetSubject().GetName()) }}
	if given != "" {
		sign.Settings, sign.Back = map[string]string{addressSetting: given}, func() { give("") }
	}
	if p.spec.GetSkipsCredentials() {
		plain := ui.Do("Connect without a key", "", add, added{spec: p.spec.GetName(), address: given})
		plain.Description = "For a server that asks for none"
		sign.Instead = []ui.Command{plain}
	}
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, head, ui.Outcome(add), Panel(sign))
})

// Needed is what the window shows when an action needs a sign-in: the subjects whose sign-in is missing or no longer works, then the
// sign-in itself. A place hands it to the window in shell.Place.Sheets.
func Needed(wanted link.Wanted, done func(settled bool)) element.Node {
	return Holding(In(wanted.Profile, needed(neededProps{wanted, done})))
}

type neededProps struct {
	link.Wanted
	done func(bool)
}

var needed = component.New(func(c *state.Ctx, p neededProps) element.Node {
	chosen, choose := state.UseState[*subjectRow](c, nil)
	kinds, showKinds := state.UseState(c, false)
	why := ui.Status(ui.Attention, cmp.Or(p.Text, "This needs a sign-in first."))
	listed := List(c, Within(c), "")
	return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, why, Steady("missing", listed, func(all []*signinv1.SignIn) element.Node {
		rows := missing(all)
		at := chosen
		if at == nil && len(rows) == 1 {
			at = &rows[0]
		}
		switch {
		case kinds || len(rows) == 0:
			return Connect(ConnectProps{Done: func(string) { p.done(true) }, Back: map[bool]func(){true: func() { showKinds(false) }}[len(rows) > 0]})
		case at != nil:
			var leave func()
			if len(rows) > 1 {
				leave = func() { choose(nil) }
			}
			return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, ui.Title(at.title),
				Panel(Props{Subject: at.subject, Done: func(*icebath.SignedIn) { p.done(true) }, Back: leave}))
		}
		return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, lacking(lackingProps{rows, func(r subjectRow) { choose(&r) }}),
			ui.Buttons(false, ui.Can("Connect another provider", "", func() { showKinds(true) })))
	}))
})

// subjectRow is a subject whose sign-in is missing.
type subjectRow struct {
	subject      icebath.SignInSubject
	title, about string
	state        ui.State
	word         string
}

type lackingProps struct {
	rows []subjectRow
	pick func(subjectRow)
}

var lacking = component.New(func(c *state.Ctx, p lackingProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	return component.List(component.ListProps[subjectRow]{Collection: component.Collection[subjectRow]{
		Props: component.Props{Label: "What needs a sign-in", MinHeight: style.Cells(min(len(p.rows), 6))}, Ref: list, Items: p.rows,
		ItemKey: func(r subjectRow) string { return r.subject.Kind + "/" + r.subject.Name }, ItemText: func(r subjectRow) string { return r.title },
		OnActivate: func(e component.Entry[subjectRow]) { p.pick(e.Item) }},
		Render: func(e component.Entry[subjectRow]) element.Node {
			return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, ui.Mark(e.Item.state), component.Text(e.Item.title, ui.Line, style.Style{Width: 26, FlexShrink: style.Off}),
				ui.Quiet(cmp.Or(e.Item.about, e.Item.word), ui.Line))
		}})
})

// missing returns the subjects a person has that cannot be used without a sign-in, those that worked before first. A kind of provider is
// not one: it is something to add.
func missing(all []*signinv1.SignIn) []subjectRow {
	var rows []subjectRow
	for _, s := range all {
		mark, word := State(s)
		lost := mark == ui.Failed || mark == ui.Attention
		if s.GetSubject().GetKind() == icebath.SignInProviderKind || !lost && !(mark == ui.Off && s.GetSubject().GetKind() == icebath.SignInProvider) {
			continue
		}
		rows = append(rows, subjectRow{subject: icebath.SignInSubject{Kind: s.GetSubject().GetKind(), Name: s.GetSubject().GetName()},
			title: s.GetTitle(), about: s.GetDetail(), state: mark, word: word})
	}
	slices.SortStableFunc(rows, func(a, b subjectRow) int { return cmp.Compare(order(a.state), order(b.state)) })
	return rows
}

func order(s ui.State) int { return slices.Index([]ui.State{ui.Failed, ui.Attention, ui.Off}, s) }

// AddressProps configures an [Address].
type AddressProps struct {
	Provider string // The configured provider.
	Now      string // Its address now.
	Done     func()
	Back     func()
}

// moved is a new address for a provider. key is the key for it, and keyed is set once the person was asked for one.
type moved struct {
	address, key string
	keyed        bool
}

// Address changes the address of a provider's server. It asks for the key again when the server wants one for the new address.
func Address(p AddressProps) element.Node { return addressForm(p) }

var addressForm = component.New(func(c *state.Ctx, p AddressProps) element.Node {
	profile := Within(c)
	to, set := state.UseState(c, moved{address: p.Now})
	why, ask := state.UseState(c, "")
	save := link.Do(c, link.Act[moved]{Name: "Change the address", Inline: true, Call: func(ctx context.Context, conn link.Conn, m moved) (link.Outcome, error) {
		request := &providerv1.SetAddressRequest{Profile: profile, Provider: p.Provider, Address: strings.TrimSpace(m.address)}
		if m.keyed {
			request.Key = &m.key
		}
		done, err := providerv1connect.NewProviderServiceClient(conn).SetAddress(ctx, request)
		switch {
		case err != nil:
			return link.Outcome{}, err
		case done.GetNeedsKey():
			ask("The key for " + done.GetFrom() + " is not sent to " + done.GetTo() + ". Give the key for the new address, or leave it empty when it needs none.")
			set(moved{address: m.address, keyed: true})
			return link.Outcome{}, nil
		}
		p.Done()
		return link.Did(done.GetSaid()), nil
	}})
	send := func() { save.Run(to) }
	parts := []element.Node{field(fieldProps{label: "Server address", busy: save.Pending(), later: to.keyed, value: state.Bind(to.address, func(text string) { set(moved{address: text}) }), send: send})}
	if to.keyed {
		parts = append(parts, component.Text(why, ui.Prose), field(fieldProps{label: "API key", secret: true, busy: save.Pending(),
			value: state.Bind(to.key, func(text string) { set(moved{to.address, text, true}) }), send: send}))
	}
	keep := ui.Can("Save", "enter", send)
	keep.Busy = save.Pending()
	return component.Col(component.Props{Gap: 1}, append(parts, ui.Outcome(save), ui.Buttons(true, keep, ui.Can("Back", "", p.Back)))...)
})
