package safety

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"

	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// stores is the page of the stores the server loads API keys from. It shows what each holds by name. No value ever reaches it: the server
// sends none, and what is typed in its dialogs goes to the server once and is forgotten with the dialog.
var stores = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "stores")
	trail := state.Use(c, ui.Here)
	shell.UseVisit(c, v, func(v shell.Visit) {
		if asked(v) {
			show(settings)
		} else {
			show("stores")
			if name := named(v.Argument, "status", "sync", "order", "list"); name != "" {
				trail.Open(held{store: &secretsv1.Source{Name: name}}.key(), name)
			}
		}
	})
	return frame(ui.Parts("API key sources", state.Bind(at, show),
		ui.Part{ID: "stores", Label: "Stores", Content: sources()},
		settingsPart("secrets", v)))
})

// held is a line of the list: a store, or a variable it fills.
type held struct {
	store     *secretsv1.Source
	place     int    // When the store is asked, counted from 1.
	name      string // The variable, empty for the store itself.
	state     ui.State
	word      string
	reference string // Where a mapped store reads it.
}

func (h held) key() string { return h.store.GetName() + "/" + h.name }

// heldBy lists what a store holds, by name, with what became of each at the last load.
func heldBy(s *secretsv1.Source, place int) []held {
	all := []held{}
	add := func(names []string, state ui.State, word string) {
		for _, name := range names {
			h := held{store: s, place: place, name: name, state: state, word: word}
			if at := slices.IndexFunc(s.GetBindings(), func(b *secretsv1.Binding) bool { return b.GetVariable() == name }); at >= 0 {
				h.reference = s.GetBindings()[at].GetReference()
			}
			all = append(all, h)
		}
	}
	add(s.GetApplied(), ui.Good, "loaded")
	add(s.GetExisting(), ui.Plain, "set elsewhere already")
	add(s.GetClaimed(), ui.Plain, "another store gives it")
	add(s.GetProtected(), ui.Off, "icebath keeps it")
	add(s.GetInvalid(), ui.Failed, "not a valid name")
	for _, b := range s.GetBindings() {
		if slices.ContainsFunc(all, func(h held) bool { return h.name == b.GetVariable() }) {
			continue
		}
		h := held{store: s, place: place, name: b.GetVariable(), state: ui.Attention, word: "not loaded", reference: b.GetReference()}
		if !s.GetEnabled() {
			h.state, h.word = ui.Off, "the store is off"
		}
		all = append(all, h)
	}
	return all
}

func storeState(s *secretsv1.Source) (ui.State, string) {
	switch {
	case !s.GetEnabled():
		return ui.Off, "off"
	case s.GetError() != "":
		return ui.Failed, "failed"
	case s.GetNeeds() != "":
		return ui.Attention, s.GetNeeds()
	case s.GetFills() == 1:
		return ui.Good, "1 key"
	}
	return ui.Good, fmt.Sprintf("%d keys", s.GetFills())
}

// The changes of a store, as its actions take them. They name the store, so a page that changed meanwhile acts on what the person saw.
type (
	turnStore struct {
		name, label string
		on          bool
	}
	dropKey   struct{ name, label, variable string }
	dropToken struct{ name, label, file string }
	arrange   struct{ names, labels string } // One per line, in the order to ask.
)

// opened is the dialog that is open, and for which line.
type opened struct {
	what string
	held held
}

// sources lists the stores in the order they are asked, each with the variables it fills.
var sources = component.View(func(c *state.Ctx) element.Node {
	l := state.Use(c, link.Current)
	at, open := state.UseState(c, opened{})
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (*secretsv1.SourcesResponse, error) {
		return secretsv1connect.NewSecretServiceClient(conn).Sources(ctx, &secretsv1.SourcesRequest{})
	})
	useChanges(c, list.Reload, "secrets.sources")
	reload := link.Do(c, link.Act[struct{}]{Name: "Load the stores again", Inline: true, Done: func(struct{}, link.Outcome) { list.Reload() },
		Ask: func(struct{}) *link.Question {
			return &link.Question{Title: "Load every store again?", Text: "What the stores hold now becomes the environment of this profile, in place of what they gave at the last load.", Yes: "Load them"}
		},
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			now, err := secretsv1connect.NewSecretServiceClient(conn).Reload(ctx, &secretsv1.ReloadRequest{})
			var failed []string
			for _, s := range now.GetSources() {
				if s.GetEnabled() && s.GetError() != "" {
					failed = append(failed, s.GetLabel()+": "+joined(s.GetError(), s.GetRemedy()))
				}
			}
			if len(failed) > 0 {
				return link.Outcome{Tone: link.Warned, Said: "Not every store could be loaded.", Detail: strings.Join(failed, "\n")}, err
			}
			return link.Did("Every store that is on was loaded again."), err
		}})
	turn := link.Do(c, link.Act[turnStore]{Name: "Turn a store on or off", Done: func(turnStore, link.Outcome) { list.Reload() },
		Ask: func(t turnStore) *link.Question {
			if t.on {
				return &link.Question{Title: "Load keys from " + t.label + "?", Text: "What it holds becomes part of the environment of this profile, and the agent's tools can use it.", Yes: "Turn it on", Danger: true}
			}
			return &link.Question{Title: "Turn " + t.label + " off?", Text: "The keys that come from it are missing from then on. Its settings and its token stay.", Yes: "Turn it off", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, t turnStore) (link.Outcome, error) {
			done, err := secretsv1connect.NewSecretServiceClient(conn).Switch(ctx, &secretsv1.SwitchRequest{Name: t.name, On: t.on})
			return link.Did(done.GetNote()), err
		}})
	test := link.Do(c, link.Act[string]{Name: "Test the store", Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		done, err := secretsv1connect.NewSecretServiceClient(conn).Check(ctx, &secretsv1.CheckRequest{Name: name})
		return checked(done), err
	}})
	forget := link.Do(c, link.Act[dropToken]{Name: "Remove the token", Done: func(dropToken, link.Outcome) { list.Reload() },
		Ask: func(d dropToken) *link.Question {
			return &link.Question{Title: "Remove the token of " + d.label + "?", Text: "It is removed from " + d.file + ". It cannot be shown or brought back.", Yes: "Remove it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, d dropToken) (link.Outcome, error) {
			done, err := secretsv1connect.NewSecretServiceClient(conn).Forget(ctx, &secretsv1.ForgetRequest{Name: d.name, RequestId: rand.Text()})
			return link.Did(done.GetNote()), err
		}})
	unbind := link.Do(c, link.Act[dropKey]{Name: "Stop loading a key", Done: func(dropKey, link.Outcome) { list.Reload() },
		Ask: func(d dropKey) *link.Question {
			return &link.Question{Title: "Stop loading " + d.variable + "?", Text: "What needs it goes without it. The item in " + d.label + " stays.", Yes: "Stop loading it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, d dropKey) (link.Outcome, error) {
			done, err := secretsv1connect.NewSecretServiceClient(conn).Unbind(ctx, &secretsv1.UnbindRequest{Name: d.name, Variable: d.variable, RequestId: rand.Text()})
			return link.Did(done.GetNote()), err
		}})
	order := link.Do(c, link.Act[arrange]{Name: "Change the order", Done: func(arrange, link.Outcome) { list.Reload() },
		Ask: func(a arrange) *link.Question {
			return &link.Question{Title: "Ask the stores in this order?", Text: a.labels + "\nWhen two stores have the same key, the one that is asked first gives it.", Yes: "Use this order", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, a arrange) (link.Outcome, error) {
			done, err := secretsv1connect.NewSecretServiceClient(conn).Reorder(ctx, &secretsv1.ReorderRequest{Names: strings.Split(a.names, "\n")})
			return link.Did(done.GetNote()), err
		}})

	page := []ui.Command{ui.Do("Load them again", "r", reload, struct{}{})}
	var dialog element.Node
	dialogs := storeProps{store: at.held.store, held: at.held, close: func() { open(opened{}) }, done: list.Reload}
	switch at.what {
	case "set up":
		dialog = setStore(dialogs)
	case "token":
		dialog = saveToken(dialogs)
	case "key":
		dialog = mapKey(dialogs)
	case "preview":
		dialog = nextLoad(dialogs)
	}
	return element.Fragment(ui.Show(list, func(now *secretsv1.SourcesResponse) element.Node {
		var items []held
		for i, s := range now.GetSources() {
			items = append(items, held{store: s, place: i + 1})
			items = append(items, heldBy(s, i+1)...)
		}
		var conflicts []element.Node
		for _, line := range now.GetConflicts() {
			conflicts = append(conflicts, ui.Status(ui.Attention, line))
		}
		return ui.Page([]element.Node{ui.Buttons(false, page...)}, told(append(conflicts, ui.Outcome(reload))...), ui.Browse(ui.Browser[held]{
			Label: "Stores", Items: items, Page: page, Key: held.key,
			Text: func(h held) string { return h.store.GetLabel() },
			Row: func(h held) ui.Row {
				if h.name != "" {
					return ui.Row{State: h.state, Name: h.name, About: "from " + h.store.GetLabel(), Status: h.word}
				}
				s, word := storeState(h.store)
				return ui.Row{State: s, Name: h.store.GetLabel(), About: fmt.Sprintf("store %d", h.place), Status: word}
			},
			Commands: func(h held) []ui.Command {
				s := h.store
				mapped := s.GetShape() == "mapped"
				if h.name != "" {
					if !mapped || h.reference == "" {
						return nil
					}
					return []ui.Command{ui.Can("Change it", "e", func() { open(opened{"key", h}) }), ui.Do("Stop loading it", "delete", unbind, dropKey{s.GetName(), s.GetLabel(), h.name})}
				}
				label := "Turn it on"
				if s.GetEnabled() {
					label = "Turn it off"
				}
				all := []ui.Command{ui.Can("Set it up", "s", func() { open(opened{"set up", h}) }), ui.Do(label, "o", turn, turnStore{s.GetName(), s.GetLabel(), !s.GetEnabled()}), ui.Do("Test it", "t", test, s.GetName())}
				if mapped {
					all = append(all, ui.Can("Add a key", "n", func() { open(opened{"key", h}) }))
				}
				all = append(all, ui.Can("See the next load", "p", func() { open(opened{"preview", h}) }))
				if s.GetTokenEnv() != "" {
					all = append(all, ui.Can("Save a token", "a", func() { open(opened{"token", h}) }))
					if s.GetTokenSet() {
						all = append(all, ui.Do("Remove the token", "delete", forget, dropToken{s.GetName(), s.GetLabel(), s.GetEnvPath()}))
					}
				}
				for _, step := range []struct {
					label, key string
					by         int
				}{{"Ask it earlier", "[", -1}, {"Ask it later", "]", 1}} {
					if to, can := moved(now.GetSources(), h.place-1, step.by); can {
						all = append(all, ui.Do(step.label, step.key, order, to))
					}
				}
				if s.GetDocs() != "" {
					all = append(all, ui.Can("Open its guide ↗", "g", func() { l.Follow(s.GetDocs()) }))
				}
				return all
			},
			Detail: func(h held) element.Node { return h.detail() },
			Empty:  ui.Empty("No secret stores", "The server offers none.", page[0]),
		}))
	}), dialog)
})

// moved returns the order with one store asked earlier or later. It returns false where the server would not keep it: stores that map each
// key are always asked before the others.
func moved(all []*secretsv1.Source, at, by int) (arrange, bool) {
	to := at + by
	if to < 0 || to >= len(all) || all[to].GetShape() != all[at].GetShape() {
		return arrange{}, false
	}
	next := slices.Clone(all)
	next[at], next[to] = next[to], next[at]
	var names, labels []string
	for i, s := range next {
		names, labels = append(names, s.GetName()), append(labels, fmt.Sprintf("%d. %s", i+1, s.GetLabel()))
	}
	return arrange{strings.Join(names, "\n"), strings.Join(labels, "\n")}, true
}

func (h held) detail() element.Node {
	s := h.store
	if h.name != "" {
		facts := []ui.Fact{{Label: "At the last load", Value: h.word, State: h.state}, {Label: "Store", Value: s.GetLabel()}}
		if h.reference != "" {
			facts = append(facts, ui.Fact{Label: "Comes from", Value: h.reference})
		}
		return detail(ui.Sheet(facts...), ui.Quiet("Its value is never shown here.", ui.Prose))
	}
	var parts []element.Node
	switch {
	case s.GetError() != "":
		parts = append(parts, ui.Status(ui.Failed, joined(s.GetError(), s.GetRemedy())))
	case s.GetLacks() != "":
		parts = append(parts, ui.Status(ui.Attention, s.GetLacks()))
	}
	for _, warning := range s.GetWarnings() {
		parts = append(parts, ui.Status(ui.Attention, warning))
	}
	how := "Everything in it is loaded under its own name."
	if s.GetShape() == "mapped" {
		how = "Each key is mapped to one item of the store."
	}
	st, word := storeState(s)
	facts := []ui.Fact{{Label: "State", Value: word, State: st}, {Label: "Asked", Value: fmt.Sprintf("Number %d", h.place)}}
	for _, f := range s.GetFacts() {
		facts = append(facts, ui.Fact{Label: f.GetLabel(), Value: f.GetValue()})
	}
	if s.GetTokenEnv() != "" {
		token := ui.Fact{Label: "Token", Value: "Not set", State: ui.Off, Notes: []string{"Read from " + s.GetTokenEnv() + ".", s.GetTokenHelp()}}
		if s.GetTokenSet() {
			token.Value, token.State = "Set", ui.Good
		}
		facts = append(facts, token)
	}
	return detail(append(parts, component.Text(how, ui.Prose), ui.Sheet(facts...))...)
}

// refusal is the outcome of a store that said no, in its words.
func refusal(r *secretsv1.Refusal, next string) link.Outcome {
	return link.Judge(false, r.GetText(), cmp.Or(r.GetRemedy(), next))
}

// checked is how the test of a store went.
func checked(done *secretsv1.CheckResponse) link.Outcome {
	switch {
	case done.GetSkipped() != "":
		return link.Outcome{Tone: link.Note, Said: done.GetSkipped(), Next: done.GetRemedy()}
	case !done.GetPassed():
		return refusal(done.GetRefusal(), done.GetRemedy())
	}
	said := "It works."
	if done.GetIdentity() != "" {
		said = "Signed in as " + done.GetIdentity() + "."
	}
	out := link.Outcome{Said: joined(said, done.GetNote()), Detail: strings.Join(done.GetWarnings(), "\n"), Next: done.GetRemedy()}
	if len(done.GetWarnings()) > 0 {
		out.Tone = link.Warned
	}
	return out
}
