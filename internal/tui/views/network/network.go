// Package network has the views for connecting icebath with other programs: the relay that serves the profile's providers to other
// applications, NeMo Relay and its plugins, and the remote icebath peers and their runs.
package network

import (
	"context"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	group := kit.T("System")
	return []kit.View{
		{
			ID: "relay", Title: kit.T("Relay"), Group: group,
			About:    kit.T("Let other applications use your providers through icebath"),
			Keywords: []string{"api", "openai", "anthropic", "key", "client", "application", "proxy"},
			Render:   func(arg string) element.Node { return relayView(arg) },
		},
		{
			ID: "nemorelay", Title: kit.T("NeMo Relay"), Group: group,
			About:    kit.T("Plugins that read and change prompts, replies and tool calls"),
			Keywords: []string{"nemo", "nvidia", "plugins", "guardrails", "runtime"},
			Render:   func(arg string) element.Node { return nemoView(arg) },
		},
		{
			ID: "peers", Title: kit.T("Peers"), Group: group,
			About:    kit.T("Other icebath servers, and the prompts that run on them"),
			Keywords: []string{"remote", "server", "run", "instance"},
			Render:   func(arg string) element.Node { return peersView(arg) },
		},
	}
}

// split splits a view's argument into a verb, which is the first word in lower case, and the remaining words.
func split(arg string) (verb string, rest []string) {
	words := strings.Fields(arg)
	if len(words) == 0 {
		return "", nil
	}
	return strings.ToLower(words[0]), words[1:]
}

// word returns the word at index i without its surrounding quotes, or an empty string when i is out of range.
func word(words []string, i int) string {
	if i >= len(words) {
		return ""
	}
	return strings.Trim(words[i], `"'`)
}

// useAsked adds a manual refresh to a followed answer. The refreshed answer shows until the follower has a newer answer.
func useAsked[R any](c *state.Ctx, live kit.Query[*R], ask func(ctx context.Context) (*R, error)) (kit.Query[*R], func(ctx context.Context) error) {
	type answer struct {
		over, got *R
	}
	asked, setAsked := state.UseState(c, answer{})
	over := live.Value
	if asked.got != nil && asked.over == over {
		live.Value, live.Loaded, live.Err = asked.got, true, nil
	}
	return live, func(ctx context.Context) error {
		got, err := ask(ctx)
		if err == nil {
			setAsked(answer{over: over, got: got})
		}
		return err
	}
}

// useRow keeps a table's selected row. Until the user moves, that is the row with the key start. If no row has the selected key, the
// first row is selected.
func useRow[R any](c *state.Ctx, items []R, key func(R) string, start string) state.Binding[string] {
	selected, choose := state.UseState(c, start)
	for _, item := range items {
		if strings.EqualFold(key(item), selected) {
			return state.Bind(key(item), choose)
		}
	}
	if len(items) == 0 {
		return state.Bind("", choose)
	}
	return state.Bind(key(items[0]), choose)
}

// once runs fn the first time ready is true. It does not run fn again when the page above the component closes.
func once(c *state.Ctx, ready bool, fn func()) {
	ran := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if ready && !ran.Current {
			ran.Current = true
			fn()
		}
		return nil
	}, state.On(ready))
}

// column is a column of nodes that fills the remaining room.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// stack puts banners and lines below each other without empty lines between them. It returns nil when every child is nil.
func stack(children ...element.Node) element.Node {
	shown := make([]element.Node, 0, len(children))
	for _, child := range children {
		if child != nil {
			shown = append(shown, child)
		}
	}
	if len(shown) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, shown...)
}

// scroll puts nodes below each other in a scrolling area that fills the remaining room.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Focusable: true}},
		component.Col(component.Props{Gap: 1}, children...))
}

// lead focuses the table in content as soon as it appears, so that the arrow keys work right away. If the focus is on a tab, it stays
// there, so that the user can move through the tabs with the keyboard.
func lead(content element.Node) element.Node {
	return leading(content)
}

var leading = component.New(func(c *state.Ctx, content element.Node) element.Node {
	program := state.Use(c, app.Current)
	inside := state.UseRef(c, element.FragmentHandle{})
	state.UseEffect(c, func() state.Cleanup {
		if program == nil {
			return nil
		}
		if on := program.Read(app.ActiveElement); on == nil || on.Role() != "tab" {
			inside.Current.Focus()
		}
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, content)
})

// fenced keeps plain keys pressed in a dialog from reaching the page behind it, because that page's actions use plain keys too.
func fenced(children ...element.Node) element.Node {
	return component.Col(component.Props{
		Style: style.Style{Gap: 1, MinHeight: style.Zero},
		Listeners: event.Listeners{Handlers: event.Handlers{OnKeyDown: func(ev *event.KeyEvent) {
			if !ev.DefaultPrevented() && ev.Key == event.KeyRune && ev.Mod&^event.ModShift == 0 {
				ev.StopPropagation()
			}
		}}},
	}, children...)
}

// sending is the state of a form in a dialog: whether the form is being saved, and why the server refused it.
type sending struct {
	env       *kit.Env
	busy      bool
	failed    string
	setBusy   func(busy bool)
	setFailed func(why string)
	shut      func()
}

// useSending returns the state for a form in a dialog. Calling shut closes the dialog.
func useSending(c *state.Ctx, shut func()) sending {
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	return sending{env: kit.Use(c), busy: busy, failed: failed, setBusy: setBusy, setFailed: setFailed, shut: shut}
}

// run saves in the background. The dialog closes on success and shows the error on failure.
func (s sending) run(save func(ctx context.Context) error) {
	if s.busy {
		return
	}
	s.setBusy(true)
	s.setFailed("")
	go func() {
		err := save(s.env.Life())
		s.setBusy(false)
		if err != nil {
			s.setFailed(kit.Said(err))
			return
		}
		s.shut()
	}()
}

// footer is the bottom of the form: the progress or the error, and the buttons to cancel and to save.
func (s sending) footer(yes string, save func()) element.Node {
	var status element.Node
	switch {
	case s.busy:
		status = component.Spinner(component.SpinnerProps{Label: kit.T("Working")})
	case s.failed != "":
		status = kit.Banner(style.Danger, s.failed)
	}
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
		status,
		component.Row(component.Props{Gap: 1, JustifyContent: style.End},
			component.Button(component.ButtonProps{Label: kit.T("Cancel"), Height: 1, OnClick: kit.Clicked(s.shut)}),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: yes, Disabled: s.busy, Listeners: kit.OnClick(save),
				Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
			}}),
		),
	)
}

// at converts a server time to local time. It returns the zero time when t is nil.
func at(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime().Local()
}

// when returns a time with its date and how long ago it was, or an empty string when t is nil.
func when(t *timestamppb.Timestamp) string {
	if t == nil {
		return ""
	}
	return kit.T("%s, %s", kit.When(at(t)), kit.Ago(at(t)))
}

// count returns n as text for a tab's badge, or an empty string when n is zero.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// changeList changes a setting that contains a list of names. It reads the current list, passes it to change and saves the result. It
// returns the server's note about the save.
func changeList(ctx context.Context, env *kit.Env, key string, change func(now []string) []string) (string, error) {
	client := configv1connect.NewConfigServiceClient(env.Conn())
	got, err := client.Get(ctx, &configv1.GetRequest{Key: key})
	if err != nil {
		return "", err
	}
	value, err := icebath.DecodeValue(got.GetSetting().GetValue())
	if err != nil {
		return "", err
	}
	var now []string
	if items, ok := value.([]any); ok {
		for _, item := range items {
			if name, ok := item.(string); ok {
				now = append(now, name)
			}
		}
	}
	next := change(now)
	if next == nil {
		next = []string{}
	}
	encoded, err := icebath.EncodeValue(next)
	if err != nil {
		return "", err
	}
	saved, err := client.Set(ctx, &configv1.SetRequest{Key: key, Value: encoded})
	return saved.GetNote(), err
}
