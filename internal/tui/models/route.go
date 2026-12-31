package models

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The settings this page writes: the model new chats start on, which the guards ask about, and the models that stand in for it.
const (
	primarySetting   = "agent.model"
	fallbacksSetting = "agent.fallback_providers"
)

// stop is one stop of the route a message takes: the default model, or a model that stands in for it. A retired model is one of them too.
type stop struct {
	at      int    // Its place among the fallbacks, -1 for the default.
	name    string // The model as the settings write it.
	retired *providerv1.RetiredModel
}

// keysOf returns a key for each stop. A fallback keeps its key as it moves, so it stays open and selected.
func keysOf(stops []stop) map[stop]string {
	keys, seen := map[stop]string{}, map[string]int{}
	for _, s := range stops {
		key := s.name
		if s.at < 0 {
			key = "default"
		}
		if seen[key]++; seen[key] > 1 {
			key += "#" + strconv.Itoa(seen[key])
		}
		keys[s] = key
	}
	return keys
}

// chain is a list of fallbacks to save, one name per line, so the action can compare it.
type chain string

func chainOf(names []string) chain { return chain(strings.Join(names, "\n")) }

func namesOf(c chain) []string {
	return strings.FieldsFunc(string(c), func(r rune) bool { return r == '\n' })
}

// route shows which model answers new chats and which stand in for it, in order.
var route = component.View(func(c *state.Ctx) element.Node {
	picking, pick := state.UseState(c, "")
	listed := useProviders(c)
	fallbacks := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func([]string), opts icebath.FollowOptions) error {
		return w.FollowSettings(ctx, "", []string{fallbacksSetting}, func(changes []icebath.Change) {
			for _, change := range changes {
				var names []string
				_ = json.Unmarshal([]byte(change.JSON), &names) // A value that is not a list is one the server refuses to use too.
				emit(names)
			}
		}, opts)
	})
	retired := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*providerv1.RetiredModel, error) {
		all, err := providerv1connect.NewProviderServiceClient(conn).Retired(ctx, &providerv1.RetiredRequest{})
		return all.GetModels(), err
	}).On(c, topic)
	save := link.Do(c, link.Act[chain]{Name: "Save the fallbacks", Inline: true, Call: func(ctx context.Context, conn link.Conn, names chain) (link.Outcome, error) {
		value, err := icebath.EncodeValue(namesOf(names))
		if err != nil {
			return link.Outcome{}, err
		}
		_, err = configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: fallbacksSetting, Value: value, Consented: link.Consented(ctx)})
		return link.Outcome{}, err
	}})
	// A change shows at once and is saved behind it. One made while an earlier one is being saved waits for it, so no key is lost.
	live, _ := fallbacks.Value()
	wish, want := state.UseState[*chain](c, nil)
	sent := state.UseRef[*chain](c, nil)
	state.UseEffect(c, func() state.Cleanup {
		if wish == nil || save.Pending() {
			return nil
		}
		if sent.Current != wish {
			sent.Current = wish
			save.Run(*wish)
			return nil
		}
		// What the server holds shows again once it has the change, or refused it.
		if out, over := save.Outcome(); over && (!out.OK() || chainOf(live) == *wish) {
			want(nil)
		}
		return nil
	}, state.On(wish, save.Pending(), chainOf(live)))
	change := func(names []string) { next := chainOf(names); want(&next) }
	move := link.Do(c, link.Act[replacing]{Name: "Replace the model", Done: func(replacing, link.Outcome) { retired.Reload(); listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, r replacing) (link.Outcome, error) {
			done, err := providerv1connect.NewProviderServiceClient(conn).MoveRetired(ctx, &providerv1.MoveRetiredRequest{Key: r.key, Model: r.model, To: r.to})
			return link.Did(done.GetSaid()), err
		}})
	return signin.Steady("providers", listed, func(all *providerv1.ListResponse) element.Node {
		return signin.Steady("fallbacks", fallbacks, func(names []string) element.Node {
			if wish != nil {
				names = namesOf(*wish)
			}
			stops := []stop{{at: -1}}
			if all.GetPrimaryModel() != "" {
				stops[0].name = all.GetPrimaryProvider() + ":" + all.GetPrimaryModel()
			}
			for i, name := range names {
				stops = append(stops, stop{at: i, name: name})
			}
			gone, _ := retired.Value()
			for _, r := range gone {
				if i := slices.IndexFunc(stops, func(s stop) bool { return s.retired == nil && s.name == r.GetProvider()+":"+r.GetModel() }); i >= 0 {
					stops[i].retired = r
				} else {
					stops = append(stops, stop{at: len(names), name: r.GetProvider() + ":" + r.GetModel(), retired: r})
				}
			}
			keys := keysOf(stops)
			swapped := func(i, j int) []string {
				next := slices.Clone(names)
				next[i], next[j] = next[j], next[i]
				return next
			}
			choose, add := ui.Can("Choose the default model", "m", func() { pick("default") }), ui.Can("Add a fallback", "a", func() { pick("fallback") })
			var dialog element.Node
			shut := func() { pick("") }
			switch picking {
			case "default":
				dialog = signin.Frame("Model for new chats", shut, setup.Model(setup.ModelProps{Setting: primarySetting, Done: func() { shut(); listed.Reload() }}))
			case "fallback":
				dialog = signin.Frame("Add a fallback", shut, fallback(fallbackProps{all: all, has: append(slices.Clone(names), stops[0].name), pick: func(name string) {
					shut()
					change(append(slices.Clone(names), name))
				}}))
			}
			return ui.Page(nil, ui.Outcome(save), broken(retired), ui.Browse(ui.Browser[stop]{Label: "Models in the order they are tried", Items: stops,
				Key: func(s stop) string { return keys[s] }, Page: []ui.Command{choose, add},
				Row: func(s stop) ui.Row {
					row := ui.Row{State: ui.Good, Name: cmp.Or(modelOf(s.name), "No model chosen"), About: "through " + titleOf(all, providerOf(s.name)), Status: "fallback " + strconv.Itoa(s.at+1)}
					switch {
					case s.at < 0:
						row.Status = "default"
					case s.at >= len(names):
						row.Status = "used by " + s.retired.GetWhere()
					}
					if wish != nil && s.at >= 0 && s.at < len(names) {
						row.State, row.Status = ui.Working, row.Status+", saving"
					}
					if s.name == "" {
						row.State, row.About = ui.Attention, ""
					}
					if s.retired != nil {
						row.State = ui.Attention
						if s.retired.GetGone() {
							row.State = ui.Failed
						}
					}
					return row
				},
				Detail: func(s stop) element.Node {
					about := "It answers when the models above it fail or reach their limit."
					switch {
					case s.retired != nil:
						return component.Text(s.retired.GetText(), ui.Prose)
					case s.at < 0 && s.name == "":
						about = "Choose a model, and new chats start on it."
					case s.at < 0:
						about = "New chats start on it. You can still switch a single chat to another model."
					}
					return component.Text(about, ui.Prose)
				},
				Commands: func(s stop) []ui.Command {
					var out []ui.Command
					for i, to := range s.retired.GetSuggestions() {
						if i < 3 {
							out = append(out, ui.Do("Use "+to+" instead", strconv.Itoa(i+7), move, replacing{s.retired.GetKey(), s.retired.GetModel(), to}))
						}
					}
					if s.at < 0 {
						return append(out, choose, add)
					}
					if s.at >= len(names) {
						return out
					}
					if s.at > 0 {
						out = append(out, ui.Can("Try it earlier", "shift+k", func() { change(swapped(s.at, s.at-1)) }))
					}
					if s.at < len(names)-1 {
						out = append(out, ui.Can("Try it later", "shift+j", func() { change(swapped(s.at, s.at+1)) }))
					}
					return append(out, ui.Can("Remove", "d", func() { change(slices.Delete(slices.Clone(names), s.at, s.at+1)) }), add)
				}}), dialog)
		})
	})
})

// replacing puts a model in the place of a retired one.
type replacing struct{ key, model, to string }

func providerOf(name string) string { provider, _, _ := strings.Cut(name, ":"); return provider }
func modelOf(name string) string    { _, model, _ := strings.Cut(name, ":"); return model }

// broken shows why something could not be read, and nothing while it could.
func broken[T any](d link.Data[T]) element.Node {
	if d.Err() == nil {
		return nil
	}
	return ui.Show(d, func(T) element.Node { return nil })
}

type fallbackProps struct {
	all  *providerv1.ListResponse
	has  []string
	pick func(string)
}

// fallback chooses a model that stands in for the default. The server's guards ask about it as about the default.
var fallback = component.New(func(c *state.Ctx, p fallbackProps) element.Node {
	words := link.Words(c)
	list := state.UseRef(c, component.ListHandle{})
	check := link.Do(c, link.Act[string]{Name: "Add the fallback", Inline: true, Done: func(name string, _ link.Outcome) { p.pick(name) },
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			_, asks, err := setup.Guarded(ctx, conn, "", providerOf(name), modelOf(name), fallbacksSetting)
			return link.Outcome{Ask: asks}, err
		}})
	return signin.Steady("models", setup.LoadModels(c, "", p.all.GetProviders()), func(all setup.Offered) element.Node {
		left := slices.DeleteFunc(slices.Clone(all.Models), func(m setup.Listed) bool { return slices.Contains(p.has, m.Key()) })
		if len(left) == 0 {
			return ui.Status(ui.Attention, strings.TrimSpace("There is no other model to fall back on. Connect another provider first. "+strings.Join(all.Notes, " ")))
		}
		return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, ui.Outcome(check), signin.ArrivingList(list, component.ListProps[setup.Listed]{Collection: component.Collection[setup.Listed]{
			Props: component.Props{Label: "Models", MinHeight: style.Cells(min(len(left)+1, 12))}, Ref: list, Items: left, ItemKey: setup.Listed.Key, Selected: state.Default(left[0].Key()),
			ItemText: func(m setup.Listed) string { return m.GetId() + " " + m.GetTitle() + " " + m.ProviderTitle },
			Filter:   component.Filter{Show: len(left) > 8, Placeholder: "Press / to search"}, OnActivate: func(e component.Entry[setup.Listed]) { check.Run(e.Key) }},
			Group:  func(m setup.Listed) string { return m.ProviderTitle },
			Render: func(e component.Entry[setup.Listed]) element.Node { return setup.ModelRow(words, ui.Plain, e.Item) }}))
	})
})
