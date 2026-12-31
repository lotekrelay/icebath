package settings

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// useUnset is a hook that removes a value from the keys file or a leftover key from the settings.
func useUnset(c *state.Ctx, done func()) link.Doing[string, struct{}] {
	return link.Do(c, link.Act[string]{Name: "Remove a value", Done: func(string, link.Outcome) { done() },
		Call: func(ctx context.Context, conn link.Conn, key string) (link.Outcome, error) {
			settings := configv1connect.NewConfigServiceClient(conn)
			// A variable can stand for a setting that protects the person. The server says so for an empty value as it does for none.
			said, _ := settings.Validate(ctx, &configv1.ValidateRequest{Key: key, Input: &configv1.ValidateRequest_Value{Value: "''"}})
			needs := said.GetRefusal() == icebath.DetailConfigConsent
			if !link.Consented(ctx) {
				text := "The server forgets the value. Keep a copy of it if you need it again."
				if needs {
					text = said.GetProblem()
				}
				return link.Outcome{Ask: &link.Question{Title: "Remove " + key + "?", Text: text, Yes: "Remove", Danger: true}}, nil
			}
			gone, err := settings.Unset(ctx, &configv1.UnsetRequest{Key: key, Consented: needs, RequestId: rand.Text()})
			switch {
			case err != nil:
				return link.Outcome{}, err
			case !gone.GetFound():
				return link.Outcome{Tone: link.Warned, Said: cmp.Or(gone.GetNote(), "The server found no value of "+key+" to remove.")}, nil
			}
			return link.Outcome{Said: "Removed " + key + " from " + gone.GetDestination() + ".", Detail: gone.GetNote()}, nil
		}})
}

type keyProps struct {
	name, about string
	secret      bool
	close       func()
	done        func()
}

// key asks for the value of a variable and saves it in the profile's keys file.
var key = component.New(func(c *state.Ctx, p keyProps) element.Node {
	l := state.Use(c, link.Current)
	save := link.Do(c, link.Act[string]{Name: "Save " + p.name, Inline: true, Call: func(ctx context.Context, conn link.Conn, value string) (link.Outcome, error) {
		saved, err := configv1connect.NewConfigServiceClient(conn).Put(ctx, &configv1.PutRequest{Key: p.name, Value: value, Consented: link.Consented(ctx)})
		out := link.Outcome{Said: "Saved " + saved.GetKey() + " in " + saved.GetDestination() + ".", Detail: saved.GetNote()}
		if saved.GetWarning() != "" {
			out.Tone, out.Next = link.Warned, saved.GetWarning()
		}
		return out, err
	}, Done: func(_ string, out link.Outcome) {
		l.Tell(link.Notice{ID: "variable", Tone: out.Tone, Title: p.name, Body: out.Text()})
		p.done()
		p.close()
	}})
	return ask(entry{title: p.name, about: p.about, label: "Value", yes: "Save", hint: "Kept in the keys file of this profile.", secret: p.secret, send: save.Submit, close: p.close})
})

// variable is an environment variable in the list, under the heading it stands in.
type variable struct {
	*configv1.Variable
	group string
}

const (
	missing = "Needed by a setting"
	present = "Set"
	absent  = "Not set"
)

// variables lists the environment variables that settings and providers read, those that need something first.
var variables = component.View(func(c *state.Ctx) element.Node {
	l := state.Use(c, link.Current)
	checked := useChecks(c)
	unset := useUnset(c, checked.Reload)
	setting, set := state.UseState[*configv1.Variable](c, nil)
	open := link.Do(c, link.Act[string]{Name: "Open the page", Call: func(ctx context.Context, _ link.Conn, address string) (link.Outcome, error) {
		return link.Outcome{}, l.Browse(ctx, address)
	}})
	var form element.Node
	if setting != nil {
		form = key(keyProps{name: setting.GetName(), about: cmp.Or(setting.GetPrompt(), setting.GetAbout()), secret: setting.GetSecret(), close: func() { set(nil) }, done: checked.Reload})
	}
	return component.Col(component.Props{Style: ui.Fill}, ui.Show(checked, func(all *configv1.CheckResponse) element.Node {
		groups := map[string][]variable{}
		add := func(from []*configv1.Variable, otherwise string) {
			for _, v := range from {
				group := otherwise
				if v.GetSet() {
					group = present
				}
				groups[group] = append(groups[group], variable{v, group})
			}
		}
		add(all.GetRequired(), missing)
		add(all.GetOptional(), absent)
		return ui.Browse(ui.Browser[variable]{Label: "variables", Items: slices.Concat(groups[missing], groups[present], groups[absent]),
			Key: func(v variable) string { return v.GetName() }, Group: func(v variable) string { return v.group },
			Text: func(v variable) string { return v.GetKind() + " " + strings.Join(v.GetSettings(), " ") },
			Row: func(v variable) ui.Row {
				at := map[string]ui.State{missing: ui.Attention, present: ui.Good, absent: ui.Off}[v.group]
				word := map[string]string{missing: "missing", present: "set", absent: "not set"}[v.group]
				return ui.Row{State: at, Name: v.GetName(), About: v.GetAbout(), Status: word}
			},
			Detail: func(v variable) element.Node {
				var facts []ui.Fact
				if about := cmp.Or(v.GetAbout(), v.GetPrompt()); about != "" {
					facts = append(facts, ui.Fact{Label: "What for", Value: about})
				}
				if v.GetSecret() {
					facts = append(facts, ui.Fact{Label: "Kind", Value: "A key or a password", Notes: []string{"Its value never shows here."}})
				}
				if v.GetKind() != "" {
					facts = append(facts, ui.Fact{Label: "Provider", Value: v.GetKind()})
				}
				if len(v.GetSettings()) > 0 {
					facts = append(facts, ui.Fact{Label: "Used by", Value: strings.Join(v.GetSettings(), ", ")})
				}
				return ui.Sheet(facts...)
			},
			Commands: func(v variable) []ui.Command {
				label := "Set it"
				if v.GetSet() {
					label = "Replace it"
				}
				commands := []ui.Command{ui.Can(label, "", func() { set(v.Variable) })}
				if v.GetSet() {
					commands = append(commands, ui.Do("Remove it", "x", unset, v.GetName()))
				}
				if v.GetSignupUrl() != "" {
					commands = append(commands, ui.Do("Get a key", "g", open, v.GetSignupUrl()))
				}
				return commands
			},
			Empty: ui.Empty("No variables", "No setting and no provider reads one.", ui.Can("Read them again", "", checked.Reload))})
	}), form)
})
