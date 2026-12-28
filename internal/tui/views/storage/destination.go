package storage

import (
	"context"
	"errors"
	"maps"
	"slices"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// sending is an upload's destination and the values for its fields.
type sending struct {
	name   string            // Destination name. Empty means the first destination that accepts the format.
	values map[string]string // Entered values by field key
	keep   bool              // Saves the values on the server for later uploads
}

// useDestinations fetches the upload destinations for sessions and trajectories.
func useDestinations(c *state.Ctx, profile string) kit.Query[*sessionsv1.DestinationsResponse] {
	env := kit.Use(c)
	return kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.DestinationsResponse, error) {
		return stored(env).Destinations(ctx, &sessionsv1.DestinationsRequest{Profile: profile})
	})
}

// taking returns the destinations that accept a format.
func taking(all []*sessionsv1.Destination, format string) []*sessionsv1.Destination {
	var out []*sessionsv1.Destination
	for _, d := range all {
		if slices.Contains(d.GetFormats(), format) {
			out = append(out, d)
		}
	}
	return out
}

// to returns the chosen destination from all. It falls back to the first destination, and returns nil when all is empty.
func (s sending) to(all []*sessionsv1.Destination) *sessionsv1.Destination {
	for _, d := range all {
		if d.GetName() == s.name {
			return d
		}
	}
	if len(all) > 0 {
		return all[0]
	}
	return nil
}

// missing returns an error for the first required destination field that is empty.
func (s sending) missing(d *sessionsv1.Destination) error {
	for _, f := range d.GetFields() {
		if f.GetNeeded() && !f.GetSaved() && s.values[f.GetKey()] == "" {
			return errors.New(kit.T("Fill in \"%s\" first.", f.GetTitle()))
		}
	}
	return nil
}

// filled returns the values for a destination and whether to save them. Empty fields are omitted, so the server uses its saved values.
func (s sending) filled(d *sessionsv1.Destination) (values map[string]string, keep bool) {
	values = map[string]string{}
	for _, f := range d.GetFields() {
		if v := s.values[f.GetKey()]; v != "" {
			values[f.GetKey()] = v
			keep = keep || s.keep && f.GetKeeps()
		}
	}
	return values, keep
}

// destinationFields returns the controls for choosing a destination and filling in its fields.
func destinationFields(all []*sessionsv1.Destination, now sending, set func(sending)) []element.Node {
	chosen := now.to(all)
	if chosen == nil {
		return []element.Node{kit.Quiet(kit.T("No server extension can upload this format."))}
	}
	options := make([]component.Choice[string], len(all))
	for i, d := range all {
		options[i] = component.Choice[string]{Item: component.Item{Label: d.GetTitle(), Description: d.GetAbout()}, Value: d.GetName()}
	}
	out := []element.Node{component.Select(component.SelectProps[string]{
		Field: component.Field[string]{
			Props: component.Props{Key: "destination", Label: kit.T("Upload to")}, Hint: chosen.GetAbout(),
			Value: state.Bind(chosen.GetName(), func(next string) {
				now.name = next
				set(now)
			}),
		},
		Choices: component.Choices[string]{Options: options},
	})}
	keeps := false
	for _, f := range chosen.GetFields() {
		keeps = keeps || f.GetKeeps()
		put := func(value string) {
			next := maps.Clone(now.values)
			if next == nil {
				next = map[string]string{}
			}
			next[f.GetKey()] = value
			now.values = next
			set(now)
		}
		props := component.Props{Key: "field:" + f.GetKey(), Label: f.GetTitle()}
		if f.GetToggle() {
			out = append(out, component.Switch(component.ToggleProps{Field: component.Field[bool]{
				Props: props, Hint: f.GetAbout(),
				Value: state.Bind(now.values[f.GetKey()] == "true", func(on bool) {
					if on {
						put("true")
					} else {
						put("")
					}
				}),
			}}))
			continue
		}
		in := component.InputProps{TextField: component.TextField{Field: component.Field[string]{
			Props: props, Hint: f.GetAbout(), Required: f.GetNeeded() && !f.GetSaved(), Value: state.Bind(now.values[f.GetKey()], put),
		}}}
		if f.GetSaved() {
			in.Placeholder = kit.T("Leave empty to use the saved value")
		}
		if f.GetSecret() {
			in.Mask = '•'
		}
		out = append(out, component.Input(in))
	}
	if keeps {
		out = append(out, component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Key: "keep", Label: kit.T("Save this for later uploads")},
			Hint:  kit.T("The server saves it in the profile's keys file."),
			Value: state.Bind(now.keep, func(on bool) {
				now.keep = on
				set(now)
			}),
		}}))
	}
	return out
}

// uploadProps are the props of uploadBody.
type uploadProps struct {
	profile, format string
	start           sending
	send            func(to *sessionsv1.Destination, values map[string]string, keep bool)
	shut            func()
}

// askUpload asks where to upload something in a format and passes the answer to props.send.
func askUpload(env *kit.Env, title string, props uploadProps) {
	env.Dialog(kit.Dialog{Title: title, Width: 84, Body: func(shut func()) element.Node {
		props.shut = shut
		return uploadBody(props)
	}})
}

var uploadBody = component.New(func(c *state.Ctx, props uploadProps) element.Node {
	listed := useDestinations(c, props.profile)
	now, set := state.UseState(c, props.start)
	failed, setFailed := state.UseState(c, "")
	all := taking(listed.Value.GetDestinations(), props.format)
	return component.Col(component.Props{Gap: 1},
		kit.Load(listed, func(*sessionsv1.DestinationsResponse) element.Node {
			return focused(component.Col(component.Props{Gap: 1}, destinationFields(all, now, set)...))
		}),
		said(style.Danger, failed),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End},
			component.Button(component.ButtonProps{Label: kit.T("Cancel"), Height: 1, OnClick: kit.Clicked(props.shut)}),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: kit.T("Upload"), Disabled: len(all) == 0,
				Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
				Listeners: kit.OnClick(func() {
					to := now.to(all)
					if err := now.missing(to); err != nil {
						setFailed(err.Error())
						return
					}
					values, keep := now.filled(to)
					props.shut()
					props.send(to, values, keep)
				}),
			}}),
		),
	)
})
