// Package secrets provides the views for secrets: the secret stores that load API keys and other variables into a profile, with their
// step-by-step setup, and the vault with the accounts, cards and addresses that the agent fills into web pages. A secret is masked
// while the user types it, and the views never show a saved secret.
package secrets

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"

	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1/vaultv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{{
		ID: "secrets", Title: kit.T("Secret stores"), Group: kit.T("Safety"),
		About:    kit.T("Load API keys and other variables from a password manager or a command"),
		Aliases:  []string{onePassword, "bitwarden"},
		Keywords: []string{"keys", "tokens", "variables", "environment", "1password", "bitwarden", "password manager"},
		Render:   func(arg string) element.Node { return storesRoot(arg) },
	}, {
		ID: "vault", Title: kit.T("Vault"), Group: kit.T("Safety"),
		About:    kit.T("Accounts, cards and addresses that the agent fills into web pages without seeing them"),
		Keywords: []string{"passwords", "autofill", "logins", "accounts", "cards", "addresses", "password manager", "keychain"},
		Render:   func(arg string) element.Node { return vaultRoot(arg) },
	}}
}

// desk gives a view's parts their environment, their profile and a way to reload.
type desk struct {
	env     *kit.Env
	profile string // Profile for the view's calls. Empty means the window's profile.
	changed func() // Reloads the view's data after a change
}

// stores returns the secret stores client.
func (d desk) stores() secretsv1connect.SecretServiceClient {
	return secretsv1connect.NewSecretServiceClient(d.env.Conn())
}

// vault returns the vault client.
func (d desk) vault() vaultv1connect.VaultServiceClient {
	return vaultv1connect.NewVaultServiceClient(d.env.Conn())
}

// also returns a desk for a page above another page. A change there reloads both pages.
func (d desk) also(reload func()) desk {
	below := d.changed
	d.changed = func() {
		reload()
		if below != nil {
			below()
		}
	}
	return d
}

// done shows a change's result in a toast, with the server's note, and reloads the view.
func (d desk) done(title, note string) {
	d.env.Notify(style.Success, title, note)
	d.changed()
}

// settings opens a section's settings.
func (d desk) settings(section string) {
	if d.profile != "" {
		section = "@" + d.profile + " " + section
	}
	d.env.Open(kit.SettingsView, section)
}

// about shows the profile's name when a view is not about the window's profile.
func (d desk) about() element.Node {
	if d.profile == "" {
		return nil
	}
	return kit.Banner(style.Primary, kit.T("This view shows the profile %s.", d.profile))
}

// push opens a page above the current page, for the same profile.
func (d desk) push(title string, page element.Node) {
	d.env.Push(title, kit.Body(kit.BodyProps{}, d.about(), page))
}

// split returns an argument's words. Quoted text counts as a single word.
func split(text string) []string {
	var out []string
	var word strings.Builder
	var quote rune
	open := false
	for _, r := range text {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'' && !open:
			quote, open = r, true
		case unicode.IsSpace(r):
			if open {
				out = append(out, word.String())
				word.Reset()
			}
			open = false
		default:
			word.WriteRune(r)
			open = true
		}
	}
	if open {
		out = append(out, word.String())
	}
	return out
}

// profiled splits the profile from the start of an argument, as in "@work list".
func profiled(arg string) (profile, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	profile, rest, _ = strings.Cut(arg[1:], " ")
	return profile, strings.TrimSpace(rest)
}

// matches reports whether every search word appears in at least one of texts.
func matches(search string, texts ...string) bool {
	all := strings.ToLower(strings.Join(texts, " "))
	return !slices.ContainsFunc(strings.Fields(strings.ToLower(search)), func(word string) bool { return !strings.Contains(all, word) })
}

// joined joins sentences with spaces and skips empty ones.
func joined(sentences ...string) string {
	return strings.Join(slices.DeleteFunc(sentences, func(s string) bool { return s == "" }), " ")
}

// refused returns a store's refusal as an error with the server's text, or nil when r is nil.
func refused(r *secretsv1.Refusal) error {
	if r == nil {
		return nil
	}
	return errors.New(joined(r.GetText(), r.GetRemedy()))
}

// column stacks nodes vertically in the remaining space.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll stacks nodes vertically in the remaining space and scrolls when they do not fit.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// banners shows a banner for each text that is not empty. It returns nil when all of them are empty.
func banners(tone style.Tone, said ...string) element.Node {
	var all []element.Node
	for _, s := range said {
		if s != "" {
			all = append(all, kit.Banner(tone, s))
		}
	}
	if len(all) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// toolbar shows actions as buttons and enables their keys. If the buttons need several rows, the rows
// follow each other without empty lines.
var toolbar = component.New(func(c *state.Ctx, actions []kit.Action) element.Node {
	env := kit.Use(c)
	kit.UseActions(c, kit.T("This view"), actions...)
	var buttons []element.Node
	for _, a := range actions {
		if a.Hidden {
			continue
		}
		look := style.Style{Height: 1, Surface: style.Surface{Material: style.Tint, Tone: a.Tone}}
		if a.Primary {
			look.Surface.Material = style.Solid
		}
		buttons = append(buttons, component.Button(component.ButtonProps{Props: component.Props{
			Label: a.Label, Tooltip: a.Key, Disabled: a.Disabled, Style: look, Listeners: kit.OnClick(func() { env.Run(a) }),
		}}).Key(a.Label))
	}
	return component.Row(component.Props{ColumnGap: 1, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off}, buttons...)
})

// useRow returns a table's selection. The first row is selected until the user moves, and again when the selected row is gone.
func useRow[R any](c *state.Ctx, items []R, key func(R) string) state.Binding[string] {
	selected, choose := state.UseState(c, "")
	if !slices.ContainsFunc(items, func(item R) bool { return key(item) == selected }) {
		selected = ""
		if len(items) > 0 {
			selected = key(items[0])
		}
	}
	return state.Bind(selected, choose)
}

// lead focuses the table in content when it first shows, so that the arrow keys and Enter work on it right away. A focused tab keeps
// the focus, so that the user can keep moving through the tabs with the keys.
var lead = component.New(func(c *state.Ctx, content element.Node) element.Node {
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

// stepProps are the props of stepper.
type stepProps struct {
	at, of  int                             // Index of the step, starting at 0, and the number of steps
	title   string                          // Step title
	intro   string                          // A sentence about the step
	content []element.Node                  // The step's fields
	next    func(ctx context.Context) error // Moves to the next step. An error shows below the fields.
	back    func()                          // Moves to the previous step
	leave   func()                          // Cancels the form
	yes     string                          // Label for the button to the next step. Empty means "Next".
}

// stepper shows a single step in a multi-step form, with buttons to move forward and back.
var stepper = component.New(func(c *state.Ctx, props stepProps) element.Node {
	env := kit.Use(c)
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	next := func() {
		if busy {
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			err := props.next(env.Life())
			setBusy(false)
			setFailed(kit.Said(err))
		}()
	}
	var status element.Node
	switch {
	case busy:
		status = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Working"), Style: style.Style{FlexShrink: style.Off}}})
	case failed != "":
		status = kit.Banner(style.Danger, failed)
	}
	content := append([]element.Node{kit.Quiet(props.intro)}, props.content...)
	return element.Provide(goOn, next, column(
		kit.Strong(kit.T("Step %d of %d: %s", props.at+1, props.of, props.title)),
		component.Col(component.Props{Key: "step " + strconv.Itoa(props.at), Style: kit.Fill}, scroll(content...)),
		status,
		toolbar([]kit.Action{
			{Label: kit.Or(props.yes, kit.T("Next")), Key: "ctrl+s", Global: true, Primary: true, Disabled: busy, Do: next},
			{Label: kit.T("Back"), Key: "ctrl+b", Global: true, Disabled: busy || props.at == 0, Do: func() {
				setFailed("")
				props.back()
			}},
			{Label: kit.T("Cancel"), Do: props.leave},
		}),
	))
})

// goOn is the function that Enter calls in a stepper field.
var goOn = state.NewContext(func() {})

// entryProps are the props of entry.
type entryProps struct {
	label, hint, place string
	secret, required   bool
	first              bool // Focused when it first shows
	value              state.Binding[string]
}

// entry is a text field in a stepper. Enter moves to the next step.
var entry = component.New(func(c *state.Ctx, props entryProps) element.Node {
	next := state.Use(c, goOn)
	in := component.InputProps{TextField: component.TextField{
		Field: component.Field[string]{
			Props: component.Props{Label: props.label, AutoFocus: props.first}, Hint: props.hint, Required: props.required, Value: props.value,
		},
		Placeholder: props.place, OnSubmit: func(string) { next() },
	}}
	if props.secret {
		in.Mask = '•'
	}
	return component.Input(in)
})
