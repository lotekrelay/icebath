package memory

import (
	"cmp"
	"context"
	"slices"
	"strings"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1/memoryv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// source is where memory can come from besides the notes: a service, one that could be added, or nothing but the notes.
type source struct {
	service *memoryv1.Service
	offer   *memoryv1.Offer
}

func (s source) key() string {
	return cmp.Or(s.service.GetName(), s.offer.GetName(), "notes only")
}

func (s source) group() string {
	if s.offer != nil {
		return "Extensions that add one"
	}
	return "Ready to choose"
}

// chosen is a service with the values of its settings. It is a pointer to a map, so an action can compare it.
type chosen struct {
	service string
	values  *map[string]string
}

// services lists the outside memory services, with the one in use first.
var services = component.New(func(c *state.Ctx, p keptProps) element.Node {
	nav, tell := state.Use(c, shell.Current), kit.UseTell(c)
	filling, fill := state.UseState(c, "")
	choose := link.Do(c, link.Act[chosen]{Name: "Choose a memory service", Inline: true,
		Done: func(_ chosen, out link.Outcome) { p.now.Reload(); tell("Memory service", out) },
		Call: func(ctx context.Context, conn link.Conn, x chosen) (link.Outcome, error) {
			request := &memoryv1.SetupRequest{Service: x.service}
			if x.values != nil {
				request.Values = *x.values
			}
			done, err := memoryv1connect.NewMemoryServiceClient(conn).Setup(ctx, request)
			out := link.Did(kit.Plain(done.GetMessage()))
			if len(done.GetMissing()) > 0 {
				out.Tone = link.Warned
			}
			return out, err
		}})
	var shown element.Node
	at, _ := p.now.Value()
	if i := slices.IndexFunc(at.GetServices(), func(s *memoryv1.Service) bool { return s.GetName() == filling }); i >= 0 {
		shown = setup(at.GetServices()[i], func() { fill("") }, choose)
	}
	return element.Fragment(component.Col(ui.Filling(component.Props{Gap: 1}),
		ui.Quiet("A memory service recalls what fits a conversation, beside the notes the agent reads every time. One can be in use at a time.", ui.Prose), ui.Outcome(choose),
		ui.Show(p.now, func(at *memoryv1.StateResponse) element.Node {
			return ui.Browse(ui.Browser[source]{Label: "Memory services", Items: sources(at), Key: source.key, Group: source.group,
				Row:    func(s source) ui.Row { return sourceRow(at, s) },
				Detail: func(s source) element.Node { return sourceDetail(s) },
				Commands: func(s source) []ui.Command {
					switch {
					case s.offer != nil:
						label, verb := "Install", "install "
						if s.offer.GetOff() {
							label, verb = "Turn on", "on "
						}
						return []ui.Command{ui.Can(label, "i", func() {
							if !nav.Open("extensions", verb+s.offer.GetName()) {
								nav.Say(s.offer.GetInstall())
							}
						})}
					case s.service == nil && at.GetService() == "":
						return nil
					case s.service == nil:
						return []ui.Command{ui.Do("Use the notes alone", "u", choose, chosen{})}
					}
					label := "Use it"
					if s.service.GetActive() {
						label = "Set it up"
					}
					if len(s.service.GetFields()) == 0 {
						if s.service.GetActive() {
							return nil
						}
						return []ui.Command{ui.Do(label, "u", choose, chosen{service: s.service.GetName()})}
					}
					return []ui.Command{ui.Can(label, "u", func() { fill(s.service.GetName()) })}
				}})
		})), shown)
})

func sources(at *memoryv1.StateResponse) []source {
	all := []source{{}}
	for _, s := range at.GetServices() {
		if s.GetActive() {
			all = append([]source{{service: s}}, all...)
		} else {
			all = append(all, source{service: s})
		}
	}
	for _, o := range at.GetOffers() {
		all = append(all, source{offer: o})
	}
	return all
}

func sourceRow(at *memoryv1.StateResponse, s source) ui.Row {
	switch {
	case s.offer != nil:
		status := "Not installed"
		if s.offer.GetOff() {
			status = "Turned off"
		}
		return ui.Row{State: ui.Off, Name: kit.Plain(cmp.Or(s.offer.GetTitle(), s.offer.GetName())), Status: status}
	case s.service == nil:
		r := ui.Row{State: ui.Off, Name: "The notes alone", About: "No outside service"}
		if at.GetService() == "" {
			r.State, r.Status = ui.Good, "In use"
		}
		return r
	}
	r := ui.Row{State: ui.Off, Name: kit.Plain(s.service.GetTitle()), About: kit.Plain(s.service.GetAbout()), Status: s.service.GetHint()}
	if s.service.GetActive() {
		if r.State, r.Status = ui.Good, "In use"; s.service.GetLacks() != "" {
			r.State, r.Status, r.About = ui.Failed, "Not ready", kit.Plain(s.service.GetLacks())
		}
	}
	return r
}

func sourceDetail(s source) element.Node {
	var facts kit.Facts
	switch {
	case s.offer != nil:
		facts.Add("What it is", "An extension that brings a memory service")
		facts.Add("Command", s.offer.GetInstall())
		return ui.Sheet(facts...)
	case s.service == nil:
		facts.Add("What it is", "The agent has its two files of notes and nothing else.")
		return ui.Sheet(facts...)
	}
	x := s.service
	facts.Mark(ui.Attention, "Still needs", x.GetLacks())
	facts.Add("What it is", x.GetAbout())
	facts.Add("Setup", x.GetHint())
	facts.Add("Site", x.GetSite())
	if x.GetProgram() != "" {
		mark, word := ui.Good, x.GetProgram()+", installed"
		if !x.GetInstalled() {
			mark, word = ui.Off, x.GetProgram()+", installed when you choose the service"
		}
		facts.Mark(mark, "Program", word)
	}
	facts.Add("Tools it gives the agent", strings.Join(x.GetTools(), ", "))
	for _, f := range x.GetFields() {
		value := f.GetValue()
		if f.GetSecret() && f.GetSet() {
			value = "Set"
		}
		facts.Add(f.GetTitle(), cmp.Or(value, "Not set"), f.GetAbout())
	}
	return ui.Sheet(facts...)
}

// setup asks for the settings of a service and chooses it. A secret that is set stays as it is when its field is left empty.
func setup(s *memoryv1.Service, shut func(), choose link.Doing[chosen, struct{}]) element.Node {
	start := map[string]string{}
	for _, f := range s.GetFields() {
		start[f.GetKey()] = f.GetValue()
	}
	about := kit.Plain(s.GetAbout())
	if s.GetProgram() != "" && !s.GetInstalled() {
		about += " The server installs its program " + kit.Plain(s.GetProgram()) + " now, which can take a while."
	}
	return kit.Ask(kit.AskProps[map[string]string]{Title: "Use " + kit.Plain(s.GetTitle()), About: about, Yes: "Use it", Start: start, Shut: shut,
		Fields: func(v state.Binding[map[string]string]) element.Node {
			rows := make([]element.Node, len(s.GetFields()))
			for i, f := range s.GetFields() {
				hint := kit.Plain(f.GetAbout())
				if f.GetSecret() && f.GetSet() {
					hint = strings.TrimSpace(hint + " It is set. Leave this empty to keep it.")
				}
				rows[i] = kit.Entry{Label: kit.Plain(f.GetTitle()), Hint: hint, First: i == 0, Secret: f.GetSecret()}.In(state.Bind(v.Get()[f.GetKey()], func(text string) {
					v.Update(func(all map[string]string) map[string]string {
						next := map[string]string{f.GetKey(): text}
						for key, value := range all {
							if key != f.GetKey() {
								next[key] = value
							}
						}
						return next
					})
				}))
			}
			return component.Col(component.Props{Gap: 1}, rows...)
		},
		Send: func(ctx context.Context, now map[string]string) error {
			values := map[string]string{}
			for key, value := range now {
				if value != start[key] {
					values[key] = value
				}
			}
			return choose.Submit(ctx, chosen{s.GetName(), &values})
		}})
}
