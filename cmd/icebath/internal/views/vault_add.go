package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	vaultv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/vault/v1/vaultv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// Field keys: an item's name and site, a login's identifier, and the field that picks how a login signs in.
const (
	vaultLabel          = "label"
	vaultOrigin         = "origin"
	vaultIdentifier     = "identifier"
	vaultIdentifierType = "identifier_type"
)

// vaultAdd adds an item to the profile's own vault: the user picks the kind, then answers the steps the kind asks its fields in, and the
// last step saves the item. done hears that an item was saved.
func vaultAdd(nav kit.Nav, app *core.App, w *lang.Language, profile string, listed *vaultv1.ListResponse, done func()) {
	kinds := listed.GetKinds()
	if len(kinds) == 1 {
		vaultStep(nav, app, w, profile, listed, kinds[0], 0, map[string]string{}, done, nil)
		return
	}
	options := make([]kit.Option, 0, len(kinds))
	for _, kind := range kinds {
		options = append(options, kit.Option{Value: kind.GetKind(), Title: cmp.Or(kind.GetTitle(), kind.GetKind()), About: kind.GetAbout()})
	}
	// pick asks for the kind of item. Going back from a kind's first step asks again.
	var pick func()
	pick = func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("New item"), Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					for _, kind := range kinds {
						if kind.GetKind() == value {
							vaultStep(nav, app, w, profile, listed, kind, 0, map[string]string{}, done, pick)
						}
					}
					return nil
				}})
		})
	}
	pick()
}

// vaultFields returns, by key, each field that items of kind have: their name and their site, then the kind's fields.
func vaultFields(listed *vaultv1.ListResponse, kind *vaultv1.Kind) map[string]*vaultv1.Field {
	fields := map[string]*vaultv1.Field{}
	for _, field := range listed.GetItemFields() {
		fields[field.GetKey()] = field
	}
	for _, field := range kind.GetFields() {
		fields[field.GetKey()] = field
	}
	return fields
}

// vaultSteps returns the steps that ask for the fields items of kind have, and a single step with every field when the kind comes
// without steps.
func vaultSteps(listed *vaultv1.ListResponse, kind *vaultv1.Kind) []*vaultv1.Step {
	if steps := kind.GetSteps(); len(steps) > 0 {
		return steps
	}
	keys := make([]string, 0, len(listed.GetItemFields())+len(kind.GetFields()))
	for _, field := range listed.GetItemFields() {
		keys = append(keys, field.GetKey())
	}
	for _, field := range kind.GetFields() {
		keys = append(keys, field.GetKey())
	}
	return []*vaultv1.Step{{Keys: keys}}
}

// vaultStep asks for the fields in step at, while the user adds an item of kind, keeping in values the answers to earlier steps, and
// saves the item after the last step. Back and esc go to the step before, and from the first step to start, or close the form when
// start is nil.
func vaultStep(nav kit.Nav, app *core.App, w *lang.Language, profile string, listed *vaultv1.ListResponse, kind *vaultv1.Kind, at int,
	values map[string]string, done, start func()) {
	steps := vaultSteps(listed, kind)
	if at >= len(steps) {
		return
	}
	step := steps[at]
	fields := vaultFields(listed, kind)
	asked := make([]kit.Field, 0, len(step.GetKeys()))
	for _, key := range step.GetKeys() {
		asked = append(asked, vaultField(w, fields, key, values))
	}
	last := at == len(steps)-1
	action := w.T("Next")
	if last {
		action = w.T("Save")
	}
	about := step.GetIntro()
	if len(steps) > 1 {
		about = strings.TrimSpace(w.T("Step %d of %d.", at+1, len(steps)) + " " + about)
	}
	noun := cmp.Or(kind.GetNoun(), strings.ToLower(kind.GetTitle()), kind.GetKind())
	nav.Ask(func(close func()) m.Node {
		var back func()
		switch {
		case at > 0:
			back = func() {
				close()
				vaultStep(nav, app, w, profile, listed, kind, at-1, values, done, start)
			}
		case start != nil:
			back = func() {
				close()
				start()
			}
		}
		return kit.Form(kit.FormProps{
			Title: w.T("New %s", noun), About: about, Fields: asked, Action: action, Close: close, Back: back,
			Submit: func(ctx context.Context, typed map[string]string) error {
				next := maps.Clone(values)
				for key, value := range typed {
					next[key] = value
				}
				if origin, asks := typed[vaultOrigin]; asks {
					site, err := vaultSite(w, origin)
					if err != nil {
						return err
					}
					next[vaultOrigin] = site
				}
				if !last {
					vaultStep(nav, app, w, profile, listed, kind, at+1, next, done, start)
					return nil
				}
				rest := map[string]string{}
				for key, value := range next {
					if key != vaultLabel && key != vaultOrigin && strings.TrimSpace(value) != "" {
						rest[key] = value
					}
				}
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*vaultv1.AddResponse, error) {
					return vaultv1connect.NewVaultServiceClient(conn).Add(ctx, &vaultv1.AddRequest{Profile: profile, Kind: kind.GetKind(),
						Label: strings.TrimSpace(next[vaultLabel]), Origin: strings.TrimSpace(next[vaultOrigin]), Values: rest,
						RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Vault"), Text: cmp.Or(answer.GetNote(), w.T("Saved %s.", answer.GetItem().GetLabel())),
					Key: "vault"})
				done()
				return nil
			},
		})
	})
}

// vaultField returns how a form asks for the field key: a choice among its values, a masked line for a secret, or a line of text. A
// login's identifier field takes its title from the way of signing in that the user picked.
func vaultField(w *lang.Language, fields map[string]*vaultv1.Field, key string, values map[string]string) kit.Field {
	field := fields[key]
	asked := kit.Field{Key: key, Label: cmp.Or(field.GetTitle(), key), Help: field.GetAbout(), Needed: field.GetRequired(), Value: values[key]}
	if key == vaultIdentifier {
		for _, choice := range fields[vaultIdentifierType].GetChoices() {
			if choice.GetValue() == values[vaultIdentifierType] && choice.GetTitle() != "" {
				asked.Label = choice.GetTitle()
			}
		}
	}
	switch {
	case len(field.GetChoices()) > 0:
		asked.Kind = kit.FieldChoice
		for _, choice := range field.GetChoices() {
			asked.Options = append(asked.Options, kit.Option{Value: choice.GetValue(), Title: cmp.Or(choice.GetTitle(), choice.GetValue())})
		}
		if asked.Value == "" && field.GetRequired() {
			asked.Value = field.GetChoices()[0].GetValue()
		}
	case field.GetSecret():
		asked.Kind = kit.FieldSecret
	case key == vaultOrigin:
		asked.Hint = "https://"
	}
	return asked
}

// vaultSite returns the site an item is filled on, in the form the vault accepts: an address the user wrote without its start gets https://,
// and an address that starts another way is refused, since the vault fills items on websites only.
func vaultSite(w *lang.Language, origin string) (string, error) {
	origin = strings.TrimSpace(origin)
	low := strings.ToLower(origin)
	switch {
	case origin == "" || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "http://"):
		return origin, nil
	case !strings.Contains(origin, "://"):
		return "https://" + origin, nil
	}
	return "", errors.New(w.T("Write the site as a web address that starts with https://, such as https://example.com."))
}

// vaultChangeProps configure the picker that chooses a vault item field to change.
type vaultChangeProps struct {
	// profile is the profile with the vault, empty to use the window profile
	profile string
	// handle is the item handle, and title is its name for people
	handle, title string
	// fields are the fields every item has: its name and its site
	fields []*vaultv1.Field
	// done hears what the vault said about the change
	done func(note string)
	// close closes the picker
	close func()
}

// vaultChange lets the user pick a vault item field, then asks for its new value: a choice for a field with values, a masked line
// for a secret, and a line of text with the current value otherwise.
var vaultChange = m.Component(func(c *m.Ctx, p vaultChangeProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	read := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*vaultv1.ItemResponse, error) {
		return vaultv1connect.NewVaultServiceClient(conn).Item(ctx, &vaultv1.ItemRequest{Profile: p.profile, Handle: p.handle})
	}, nil, p.profile, p.handle)
	values := vaultValues(read.Value, p.fields)
	options := make([]kit.Option, 0, len(values))
	for _, value := range values {
		field := value.GetField()
		badge := ""
		if field.GetSecret() {
			badge = w.T("secret")
		}
		options = append(options, kit.Option{Value: field.GetKey(), Title: cmp.Or(field.GetTitle(), field.GetKey()), About: vaultShown(w, value),
			Badge: badge})
	}
	return kit.Pick(kit.PickProps{Title: w.T("Change %s", p.title), Options: options, Loading: !read.Ready && read.Problem == "",
		Problem: read.Problem, Close: p.close,
		Submit: func(_ context.Context, key string) error {
			for _, value := range values {
				if value.GetField().GetKey() == key {
					vaultEdit(nav, app, w, p.profile, p.handle, value, p.done)
				}
			}
			return nil
		}})
})

// vaultValues returns each item field with its value: the name and the site first, then the kind's fields.
func vaultValues(read *vaultv1.ItemResponse, every []*vaultv1.Field) []*vaultv1.Value {
	if read == nil {
		return nil
	}
	held := map[string]bool{}
	for _, value := range read.GetValues() {
		held[value.GetField().GetKey()] = true
	}
	values := make([]*vaultv1.Value, 0, len(read.GetValues())+len(every))
	for _, field := range every {
		if held[field.GetKey()] {
			continue
		}
		current := ""
		switch field.GetKey() {
		case vaultLabel:
			current = read.GetItem().GetLabel()
		case vaultOrigin:
			current = read.GetItem().GetOrigin()
		}
		values = append(values, &vaultv1.Value{Field: field, Value: current, Set: current != ""})
	}
	return append(values, read.GetValues()...)
}

// vaultEdit asks for a new value for one vault item field and changes the field. done hears what the vault said.
func vaultEdit(nav kit.Nav, app *core.App, w *lang.Language, profile, handle string, value *vaultv1.Value, done func(string)) {
	field := value.GetField()
	key := field.GetKey()
	title := cmp.Or(field.GetTitle(), key)
	change := func(ctx context.Context, typed string) error {
		if key == vaultOrigin {
			site, err := vaultSite(w, typed)
			if err != nil {
				return err
			}
			typed = site
		}
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*vaultv1.AddResponse, error) {
			return vaultv1connect.NewVaultServiceClient(conn).Change(ctx, &vaultv1.ChangeRequest{Profile: profile, Handle: handle, Field: key,
				Value: typed})
		})
		if err == nil {
			done(answer.GetNote())
		}
		return err
	}
	if len(field.GetChoices()) > 0 {
		options := make([]kit.Option, 0, len(field.GetChoices()))
		for _, choice := range field.GetChoices() {
			options = append(options, kit.Option{Value: choice.GetValue(), Title: cmp.Or(choice.GetTitle(), choice.GetValue())})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Change %s", title), Options: options, Current: value.GetValue(), Close: close,
				Submit: func(ctx context.Context, picked string) error { return change(ctx, picked) }})
		})
		return
	}
	about := field.GetAbout()
	current := value.GetValue()
	if field.GetSecret() {
		current = ""
		about = strings.TrimSpace(about + " " + w.T("What you type replaces the saved value."))
	}
	if !field.GetRequired() {
		about = strings.TrimSpace(about + " " + w.T("Leave it blank to clear it."))
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Change %s", title), About: about, Value: current, Secret: field.GetSecret(),
			Action: w.As("verb", "Change"), Close: close,
			Submit: func(ctx context.Context, typed string) error {
				if !field.GetSecret() {
					typed = strings.TrimSpace(typed)
				}
				if typed == "" && field.GetRequired() {
					return errors.New(w.T("%s is needed.", title))
				}
				return change(ctx, typed)
			}})
	})
}
