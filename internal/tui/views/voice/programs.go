package voice

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// addProgram asks for a speech or transcription program on the server's computer and adds it.
func (d desk) addProgram(kind speechv1.Kind, done func()) {
	hint := kit.T("The program turns a text into a sound file. Example: say -f {input_path} -o {output_path}")
	if kind == speechv1.Kind_KIND_RECOGNIZER {
		hint = kit.T("The program prints the words in a recording. Example: whisper-cli -nt -f {input_path}")
	}
	d.env.Ask(kit.T("Add a program"), kit.FormProps{
		Message: &speechv1.AddProgramRequest{Profile: d.profile, Kind: kind}, Only: []string{"name", "command"}, Yes: kit.T("Add"),
		Labels: map[string]string{"name": kit.T("Name"), "command": kit.T("Command")},
		Hints:  map[string]string{"name": kit.T("Lowercase letters, digits, - and _."), "command": hint},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.speech().AddProgram(ctx, m.(*speechv1.AddProgramRequest))
			if err == nil {
				d.env.Notify(style.Success, answer.GetName(), kit.T("The program was added. Choose \"Use it\" to switch to it."))
				done()
			}
			return err
		},
	})
}

// renameProgram asks for a program's new name and passes it to renamed, if renamed is set.
func (d desk) renameProgram(kind speechv1.Kind, name string, done func(), renamed func(to string)) {
	d.env.Prompt(kit.Prompt{Title: kit.T("Rename %s", name), Label: kit.T("Name"), Value: name, Yes: kit.T("Rename"),
		Submit: func(ctx context.Context, to string) error {
			answer, err := d.speech().ChangeProgram(ctx, &speechv1.ChangeProgramRequest{
				Profile: d.profile, Kind: kind, Name: name, Rename: to, RequestId: uuid.NewString(),
			})
			if err != nil {
				return err
			}
			if renamed != nil {
				renamed(answer.GetName())
			}
			d.env.Notify(style.Success, answer.GetName(), kit.T("The program was renamed."))
			done()
			return nil
		}})
}

// removeProgram removes a program.
func (d desk) removeProgram(ctx context.Context, kind speechv1.Kind, name string, done func()) error {
	answer, err := d.speech().RemoveProgram(ctx, &speechv1.RemoveProgramRequest{
		Profile: d.profile, Kind: kind, Name: name, RequestId: uuid.NewString(),
	})
	if err != nil {
		return err
	}
	said := kit.T("The program was removed.")
	if answer.GetChosen() {
		said = kit.T("The program was removed, and the service is picked automatically again.")
	}
	d.env.Notify(style.Success, name, said)
	done()
	return nil
}

// programProps are the props of programFields.
type programProps struct {
	desk    desk
	kind    speechv1.Kind
	service *speechv1.Service
	reload  func()
}

// programFields lists a program's fields for editing.
var programFields = component.New(func(_ *state.Ctx, props programProps) element.Node {
	return kit.Table(kit.TableProps[*configv1.Setting]{
		Label: kit.T("Program"), Items: props.service.GetFields(), Key: (*configv1.Setting).GetKey, Rows: 12, NoSort: true,
		Columns: []kit.Column[*configv1.Setting]{
			{Title: kit.T("Field"), Width: 14, Text: (*configv1.Setting).GetTitle},
			{Title: kit.T("Set to"), Width: style.Fr(1), Text: (*configv1.Setting).GetShown},
			{Title: kit.T("About"), Width: style.Fr(1), Quiet: true, Text: (*configv1.Setting).GetDescription},
		},
		OnOpen: props.edit,
		Actions: func(f *configv1.Setting) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Edit"), Key: "e", Primary: true, Do: func() { props.edit(f) }},
				{Label: kit.T("Reset the field"), Key: "x", Disabled: f.GetValue() == "" || f.GetNeed(),
					Run: func(ctx context.Context) error { return props.change(ctx, f, icebath.Encoded("null")) }},
			}
		},
	})
})

// change sets one of the program's fields to another value.
func (p programProps) change(ctx context.Context, f *configv1.Setting, value any) error {
	encoded, err := icebath.EncodeValue(value)
	if err != nil {
		return err
	}
	_, err = p.desk.speech().ChangeProgram(ctx, &speechv1.ChangeProgramRequest{
		Profile: p.desk.profile, Kind: p.kind, Name: p.service.GetName(), Field: f.GetKey(), Value: encoded, RequestId: uuid.NewString(),
	})
	if err == nil {
		p.desk.env.Notify(style.Success, f.GetTitle(), kit.T("Saved."))
		p.reload()
	}
	return err
}

// edit asks for a field's value with an input that fits the field's kind.
func (p programProps) edit(f *configv1.Setting) {
	env := p.desk.env
	choices := f.GetOptions()
	if f.GetKind() == configv1.Kind_KIND_TOGGLE {
		env.Choose(kit.Choosing{Title: f.GetTitle(), Options: []kit.Choice{
			{Value: "true", Label: kit.T("On")}, {Value: "false", Label: kit.T("Off")},
		}, Pick: func(ctx context.Context, value string) error { return p.change(ctx, f, value == "true") }})
		return
	}
	if len(choices) > 0 {
		options := make([]kit.Choice, len(choices))
		for i, o := range choices {
			options[i] = kit.Choice{Value: o.GetValue(), Label: o.GetTitle(), About: o.GetDescription()}
		}
		env.Choose(kit.Choosing{Title: f.GetTitle(), Options: options,
			Pick: func(ctx context.Context, value string) error { return p.change(ctx, f, value) }})
		return
	}
	hint := joined(f.GetDescription(), f.GetHelp())
	start := f.GetValue()
	var value func(text string) any
	switch f.GetKind() {
	case configv1.Kind_KIND_NUMBER, configv1.Kind_KIND_DURATION, configv1.Kind_KIND_TABLE:
		if f.GetUnit() != "" {
			hint = joined(hint, kit.T("The unit is %s.", f.GetUnit()))
		}
		value = func(text string) any { return icebath.Encoded(strings.TrimSpace(text)) }
	case configv1.Kind_KIND_LIST:
		hint = joined(hint, kit.T("Write each entry on its own line."))
		start = strings.Join(icebath.ValueList(f.GetValue()), "\n")
		value = func(text string) any {
			return strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })
		}
	default:
		start = icebath.ValueText(f.GetValue())
		value = func(text string) any { return text }
	}
	env.Prompt(kit.Prompt{Title: f.GetTitle(), Label: f.GetTitle(), Value: start, Hint: hint, Yes: kit.T("Save"), Optional: !f.GetNeed(),
		Lines: f.GetKind() == configv1.Kind_KIND_LIST || f.GetKind() == configv1.Kind_KIND_TABLE,
		Submit: func(ctx context.Context, text string) error {
			if strings.TrimSpace(text) == "" {
				return p.change(ctx, f, icebath.Encoded("null"))
			}
			return p.change(ctx, f, value(text))
		}})
}
