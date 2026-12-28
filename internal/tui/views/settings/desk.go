package settings

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/protodoc"
)

// desk is the context for a part of the view: the Env and the profile to show. An empty profile means the window's profile.
type desk struct {
	env     *kit.Env
	profile string
}

// api returns the settings service client.
func (d desk) api() configv1connect.ConfigServiceClient {
	return configv1connect.NewConfigServiceClient(d.env.Conn())
}

// useChanges calls changed whenever the value for one of keys changes, no matter who changed it. A key can also identify a whole
// section.
func useChanges(c *state.Ctx, d desk, keys []string, changed func()) {
	told := kit.UseStream(c, func(ctx context.Context, emit func(int)) error {
		n := 0
		err := d.env.Client.FollowSettings(ctx, d.profile, keys, func([]icebath.Change) {
			// The first call reports the current values.
			n++
			emit(n)
		})
		if ctx.Err() != nil {
			return nil
		}
		return err
	}, d.profile, keys)
	state.UseEffect(c, func() state.Cleanup {
		if told.Value > 1 {
			changed()
		}
		return nil
	}, state.On(told.Value))
}

// save writes values in one request and calls done after they are saved. If the server requires the user's consent, save asks for it
// with the consent text or the server's own message, and then saves again.
func (d desk) save(ctx context.Context, title, consent string, values []icebath.SettingValue, done func()) error {
	return d.consented(ctx, title, consent, func(ctx context.Context, yes bool) (string, error) {
		if len(values) == 1 {
			encoded, err := icebath.EncodeValue(values[0].Value)
			if err != nil {
				return "", err
			}
			answer, err := d.api().Set(ctx, &configv1.SetRequest{
				Profile: d.profile, Key: values[0].Key, Value: encoded, Tag: values[0].Tag, Consented: yes,
			})
			return answer.GetNote(), err
		}
		answer, err := d.env.Client.SaveSettings(ctx, icebath.SettingsSave{Profile: d.profile, Values: values, Consented: yes})
		if err != nil {
			return "", err
		}
		return answer.Note, nil
	}, done)
}

// put saves text that the user typed, which the server reads according to the setting's kind. A bare number uses the unit in tag.
func (d desk) put(ctx context.Context, title, key, text, tag string, done func()) error {
	return d.consented(ctx, title, "", func(ctx context.Context, yes bool) (string, error) {
		answer, err := d.api().Put(ctx, &configv1.PutRequest{Profile: d.profile, Key: key, Value: text, Tag: tag, Consented: yes})
		if err != nil {
			return "", err
		}
		note := joined(answer.GetNote(), answer.GetWarning())
		if note == "" {
			note = kit.T("Saved in %s.", answer.GetDestination())
		}
		return note, nil
	}, done)
}

// consented makes a write that returns a note for the user. If the server refuses it because consent is missing, consented asks the
// user and repeats the write after they agree.
func (d desk) consented(ctx context.Context, title, consent string, write func(ctx context.Context, yes bool) (string, error), done func()) error {
	finish := func(note string) {
		d.env.Notify(style.Success, title, kit.Or(note, kit.T("Saved.")))
		if done != nil {
			done()
		}
	}
	note, err := write(ctx, false)
	if refusal, ok := icebath.RefusalOf(err); ok && refusal.Marked(icebath.DetailConfigConsent) {
		d.env.Confirm(kit.Confirmation{
			Title: title, Body: kit.Or(consent, refusal.Message), Tone: style.Warning, Yes: kit.T("Turn it on"), No: kit.T("Leave it off"),
			Run: func(ctx context.Context) error {
				note, err := write(ctx, true)
				if err == nil {
					finish(note)
				}
				return err
			},
		})
		return nil
	}
	if err == nil {
		finish(note)
	}
	return err
}

// resetting returns the values that set a setting back to its default, including the other settings that its picker sets.
func resetting(s *configv1.Setting) []icebath.SettingValue {
	values := []icebath.SettingValue{{Key: s.GetKey(), Value: icebath.Encoded(icebath.ResetValue)}}
	for _, key := range s.GetPicker().GetBeside() {
		values = append(values, icebath.SettingValue{Key: key, Value: icebath.Encoded(icebath.ResetValue)})
	}
	return values
}

// unset removes a key from the settings or a variable from the keys file, and shows the location in a toast.
func (d desk) unset(ctx context.Context, title, key string, done func()) error {
	answer, err := d.api().Unset(ctx, &configv1.UnsetRequest{Profile: d.profile, Key: key, RequestId: uuid.NewString()})
	if err != nil {
		return err
	}
	said, tone := kit.T("Removed from %s.", answer.GetDestination()), style.Success
	if !answer.GetFound() {
		said, tone = kit.T("There was nothing to remove."), style.Neutral
	}
	d.env.Notify(tone, title, joined(said, answer.GetNote()))
	if done != nil {
		done()
	}
	return nil
}

// joined joins sentences into one text and skips empty ones.
func joined(sentences ...string) string {
	return strings.Join(slices.DeleteFunc(sentences, func(s string) bool { return s == "" }), " ")
}

// feature returns the action that opens the feature that manages a setting or a section: the view for its slash command or its domain.
// If there is no such view, the action runs the slash command or offers the service's calls. It is hidden when the setting or section
// is not managed.
func (d desk) feature(domain *configv1.Domain, slash string) kit.Action {
	label := kit.Or(domain.GetLabel(), slash)
	act := kit.Action{Label: kit.T("Open %s", label), Key: "o"}
	for _, target := range targets(domain, slash) {
		if v, _, ok := d.env.Find(target, ""); ok && v.ID != kit.SettingsView {
			act.Do = func() { d.env.Open(target, domain.GetResource()) }
			return act
		}
	}
	switch {
	case slash != "":
		act.Label = kit.T("Run /%s", slash)
		act.Do = func() { d.env.RunCommand("/" + slash) }
	case len(domain.GetRpcs()) > 0:
		act.Label = kit.T("Change with %s", label)
		act.Do = func() { d.calls(domain) }
	default:
		act.Hidden = true
	}
	return act
}

// targets returns the possible names for a domain's view, most likely first.
func targets(domain *configv1.Domain, slash string) []string {
	var names []string
	add := func(name string) {
		if name != "" {
			names = append(names, name, strings.ReplaceAll(name, "_", "-"))
		}
	}
	add(slash)
	id := domain.GetDomain()
	add(id)
	add(strings.TrimSuffix(id, "s"))
	if at := strings.LastIndexByte(id, '.'); at >= 0 {
		add(id[at+1:])
		add(id[:at])
	}
	return names
}

// calls lets the user make one of the service calls that manage a domain. It shows a form for the request, and then the answer.
func (d desk) calls(domain *configv1.Domain) {
	methods := map[string]protoreflect.MethodDescriptor{}
	var options []kit.Choice
	for _, service := range kit.Services() {
		if string(service.FullName()) != domain.GetService() {
			continue
		}
		for _, name := range domain.GetRpcs() {
			if m := service.Methods().ByName(protoreflect.Name(name)); m != nil && !m.IsStreamingClient() {
				methods[name] = m
				options = append(options, kit.Choice{Value: name, Label: kit.Humanize(spaced(name)), About: protodoc.For(m)})
			}
		}
	}
	d.env.Choose(kit.Choosing{
		Title: domain.GetLabel(), Options: options,
		Pick: func(_ context.Context, name string) error {
			d.call(kit.Humanize(spaced(name)), methods[name])
			return nil
		},
	})
}

// call asks for a call's request fields, makes the call, and shows its answer.
func (d desk) call(title string, method protoreflect.MethodDescriptor) {
	d.env.Ask(title, kit.FormProps{
		Message: kit.NewMessage(method.Input()),
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			if fd := m.ProtoReflect().Descriptor().Fields().ByName("profile"); fd != nil && d.profile != "" {
				m.ProtoReflect().Set(fd, protoreflect.ValueOfString(d.profile))
			}
			if method.IsStreamingServer() {
				d.env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
					return d.env.Call(ctx, method, m, log.Event)
				}})
				return nil
			}
			return d.env.Call(ctx, method, m, func(answer proto.Message) { d.env.Show(title, kit.DetailOf(answer)) })
		},
	})
}

// spaced returns a call's name with a "_" between its words, as in Save_Quick_Command.
func spaced(name string) string {
	var b strings.Builder
	for i, r := range name {
		if i > 0 && r >= 'A' && r <= 'Z' {
			b.WriteByte('_')
		}
		b.WriteRune(r)
	}
	return b.String()
}
