package kit

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/protodoc"
)

// FormProps are the props for Form.
type FormProps struct {
	Message  proto.Message                                         // The message to fill in. The form edits a copy.
	Hide     []string                                              // Field paths to leave out, such as "scope.profile"
	Only     []string                                              // Names of the top-level fields to show. If it is empty, all fields show.
	Labels   map[string]string                                     // Replacement field names, by path
	Hints    map[string]string                                     // Replacement help texts, by path
	Choices  map[string][]Choice                                   // Options to offer in text fields, by path
	Secret   []string                                              // Text fields with a hidden value, by path
	Lines    []string                                              // Text fields with several lines, by path
	Profile  bool                                                  // Shows the profile field. By default it is hidden, and the window's profile is used.
	Yes      string                                                // Label for the submit button. Empty means "Send".
	Tone     style.Tone                                            // Tone for the submit button, and for the dialog that Ask shows
	OnSubmit func(ctx context.Context, filled proto.Message) error // Receives the message. The form shows the error it returns.
	OnCancel func()                                                // Called by the cancel button. If it is nil, there is no cancel button.
	OnSent   func()                                                // Called after a successful submit
}

// Form edits a server message field by field: a switch for a toggle, a list of options for an enum, a text field for text or a
// number, and JSON for anything that does not have a simpler input. Each field shows its comment from the server's protocol as help
// text. With it, a view can ask for a call's input without a hand-written form.
func Form(props FormProps) *element.Element {
	return form(props)
}

// Ask shows a Form in a dialog, which closes after a successful submit.
func (e *Env) Ask(title string, props FormProps) {
	e.Dialog(Dialog{Title: title, Tone: props.Tone, Width: 84, Body: func(shut func()) element.Node {
		props.OnCancel = shut
		sent := props.OnSent
		props.OnSent = func() {
			shut()
			if sent != nil {
				sent()
			}
		}
		return Form(props)
	}})
}

// draft is a message while a form edits it.
type draft struct {
	message protoreflect.Message
	raw     map[string]string // Text in the fields that are edited as text, by path, exactly as typed
	wrong   map[string]string // Error in that text, by path
	picked  map[string]string // Selected member in each oneof, by path
	files   map[string]protoreflect.FieldDescriptor
}

var form = component.New(func(c *state.Ctx, props FormProps) element.Node {
	env := Use(c)
	d := state.UseMemo(c, func() *draft {
		return &draft{
			message: proto.Clone(props.Message).ProtoReflect(),
			raw:     map[string]string{}, wrong: map[string]string{}, picked: map[string]string{},
			files: map[string]protoreflect.FieldDescriptor{},
		}
	}, state.OnMount)
	_, touch := state.UseReducer(c, func(n int, _ struct{}) int { return n + 1 }, 0)
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")

	send := func() {
		if busy {
			return
		}
		for _, path := range sortedKeys(d.wrong) {
			setFailed(d.wrong[path])
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			err := d.finish()
			if err == nil && props.OnSubmit != nil {
				err = props.OnSubmit(env.life, proto.Clone(d.message.Interface()))
			}
			setBusy(false)
			if err != nil {
				setFailed(Said(err))
				return
			}
			if props.OnSent != nil {
				props.OnSent()
			}
		}()
	}
	b := &formBuilder{props: props, draft: d, touch: func() { touch(struct{}{}) }, send: send}
	fields := b.fields(d.message, "")
	var status element.Node
	switch {
	case busy:
		status = component.Spinner(component.SpinnerProps{Props: component.Props{Label: T("Working")}})
	case failed != "":
		status = Banner(style.Danger, failed)
	}
	var cancel element.Node
	if props.OnCancel != nil {
		cancel = component.Button(component.ButtonProps{Props: component.Props{
			Label: T("Cancel"), Style: style.Style{Height: 1}, Listeners: listen(props.OnCancel),
		}})
	}
	if len(fields) == 0 {
		fields = []element.Node{Quiet(T("There is nothing to fill in."))}
	}
	filled := component.Col(component.Props{Gap: 1}, fields...)
	if state.Use(c, within) != 0 {
		// In a dialog, the fields scroll within the terminal's height, so that the error and the buttons are always visible.
		room := state.Use(c, app.Viewport).H - 9
		if status != nil {
			room -= 4
		}
		// The focus goes to the first field and skips the scroll box around it.
		filled = component.ScrollView(component.ScrollViewProps{Props: component.Props{
			TabIndex: -1, Style: style.Style{MaxHeight: style.Cells(max(room, 4))},
		}}, filled)
	}
	all := append([]element.Node{filled}, status,
		component.Row(component.Props{Gap: 1, JustifyContent: style.End, FlexShrink: style.Off},
			cancel,
			component.Button(component.ButtonProps{Props: component.Props{
				Label: or(props.Yes, T("Send")), Disabled: busy, Listeners: listen(send),
				Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: props.Tone}},
			}}),
		),
	)
	return component.Col(component.Props{Gap: 1}, all...)
})

// finish fills in the parts of the message that are only set when the form is sent: the contents of the chosen files, and the
// request ID.
func (d *draft) finish() error {
	for path, fd := range d.files {
		name := strings.TrimSpace(d.raw[path])
		if name == "" {
			continue
		}
		if strings.HasPrefix(name, "~") {
			if home, err := os.UserHomeDir(); err == nil {
				name = filepath.Join(home, strings.TrimPrefix(name, "~"))
			}
		}
		content, err := os.ReadFile(name)
		if err != nil {
			return errors.New(T("The file %s could not be read: %s.", name, err.Error()))
		}
		d.owner(path).Set(fd, protoreflect.ValueOfBytes(content))
	}
	prune(d.message)
	// Each submit is a separate request. If the user changes a refused request and sends it again, it must not get the first answer
	// back.
	if fd := d.message.Descriptor().Fields().ByName("request_id"); fd != nil && fd.Kind() == protoreflect.StringKind && !fd.IsList() {
		d.message.Set(fd, protoreflect.ValueOfString(uuid.NewString()))
	}
	return nil
}

// prune removes the nested messages that the form created to show their fields and that are still empty, so that the server does
// not mistake an empty message for a real request. A oneof member stays, because picking it is a choice, and so does a message
// without fields, which a switch sets.
func prune(m protoreflect.Message) {
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if fd.Message() == nil || fd.IsList() || fd.IsMap() || !m.Has(fd) || wellKnown(fd.Message()) {
			continue
		}
		inner := m.Get(fd).Message()
		prune(inner)
		if od := fd.ContainingOneof(); od != nil && !od.IsSynthetic() {
			continue
		}
		if fd.Message().Fields().Len() > 0 && proto.Size(inner.Interface()) == 0 {
			m.Clear(fd)
		}
	}
}

// owner returns the message that contains the field at a path, and creates the messages along the path.
func (d *draft) owner(path string) protoreflect.Message {
	m := d.message
	parts := strings.Split(path, ".")
	for _, name := range parts[:len(parts)-1] {
		fd := m.Descriptor().Fields().ByName(protoreflect.Name(name))
		if fd == nil || fd.Message() == nil || fd.IsList() || fd.IsMap() {
			return m
		}
		m = m.Mutable(fd).Message()
	}
	return m
}

// formBuilder creates a form's inputs.
type formBuilder struct {
	props FormProps
	draft *draft
	touch func()
	send  func()
}

// fields returns an input for each visible field in a message.
func (b *formBuilder) fields(m protoreflect.Message, path string) []element.Node {
	var out []element.Node
	fields := m.Descriptor().Fields()
	seen := map[protoreflect.Name]bool{}
	for i := range fields.Len() {
		fd := fields.Get(i)
		at := join(path, string(fd.Name()))
		if b.hidden(at, path == "", fd) {
			continue
		}
		if od := fd.ContainingOneof(); od != nil && !od.IsSynthetic() {
			if !seen[od.Name()] {
				seen[od.Name()] = true
				out = append(out, b.oneof(m, od, path)...)
			}
			continue
		}
		out = append(out, b.field(m, fd, at))
	}
	return out
}

// hidden reports whether the form leaves a field out.
func (b *formBuilder) hidden(at string, top bool, fd protoreflect.FieldDescriptor) bool {
	for _, h := range b.props.Hide {
		if h == at {
			return true
		}
	}
	if top {
		switch fd.Name() {
		case "request_id":
			return true
		case "profile":
			return !b.props.Profile
		}
		if len(b.props.Only) > 0 {
			for _, o := range b.props.Only {
				if o == string(fd.Name()) {
					return false
				}
			}
			return true
		}
	}
	return false
}

// oneof returns the input that picks one of several fields, followed by the picked field's input.
func (b *formBuilder) oneof(m protoreflect.Message, od protoreflect.OneofDescriptor, path string) []element.Node {
	at := join(path, string(od.Name()))
	picked := b.draft.picked[at]
	if set := m.WhichOneof(od); set != nil {
		picked = string(set.Name())
	}
	options := []component.Choice[string]{{Item: component.Item{ID: "none", Label: T("None")}, Value: ""}}
	for i := range od.Fields().Len() {
		fd := od.Fields().Get(i)
		if b.hidden(join(path, string(fd.Name())), false, fd) {
			continue
		}
		options = append(options, component.Choice[string]{
			Item:  component.Item{Label: b.label(join(path, string(fd.Name())), fd), Description: brief(protodoc.For(fd))},
			Value: string(fd.Name()),
		})
	}
	out := []element.Node{component.Select(component.SelectProps[string]{
		Field: component.Field[string]{
			Props: component.Props{Label: or(b.props.Labels[at], Humanize(string(od.Name())))},
			Hint:  or(b.props.Hints[at], brief(protodoc.For(od))),
			Value: state.Bind(picked, func(next string) {
				if set := m.WhichOneof(od); set != nil {
					m.Clear(set)
				}
				b.draft.picked[at] = next
				if fd := od.Fields().ByName(protoreflect.Name(next)); fd != nil && fd.Message() != nil {
					m.Mutable(fd)
				}
				b.touch()
			}),
		},
		Choices: component.Choices[string]{Options: options},
	})}
	if fd := od.Fields().ByName(protoreflect.Name(picked)); fd != nil {
		out = append(out, b.field(m, fd, join(path, picked)))
	}
	return out
}

// label returns a field's name in the form.
func (b *formBuilder) label(at string, fd protoreflect.FieldDescriptor) string {
	return or(b.props.Labels[at], Humanize(string(fd.Name())))
}

// hint returns a field's help text.
func (b *formBuilder) hint(at string, fd protoreflect.FieldDescriptor) string {
	return or(b.props.Hints[at], brief(protodoc.For(fd)))
}

// field returns the input for one field.
func (b *formBuilder) field(m protoreflect.Message, fd protoreflect.FieldDescriptor, at string) element.Node {
	label, hint := b.label(at, fd), b.hint(at, fd)
	props := component.Props{Key: at, Label: label}
	switch {
	case fd.IsMap():
		return b.text(m, fd, at, label, hint, true, mapCodec(fd))
	case fd.IsList() && fd.Kind() == protoreflect.EnumKind:
		chosen := make([]int32, m.Get(fd).List().Len())
		for i := range chosen {
			chosen[i] = int32(m.Get(fd).List().Get(i).Enum())
		}
		return component.MultiSelect(component.MultiSelectProps[int32]{
			Field: component.Field[[]int32]{
				Props: props, Hint: hint,
				Value: state.Bind(chosen, func(next []int32) {
					list := m.Mutable(fd).List()
					list.Truncate(0)
					for _, n := range next {
						list.Append(protoreflect.ValueOfEnum(protoreflect.EnumNumber(n)))
					}
					b.touch()
				}),
			},
			Choices: component.Choices[int32]{Options: enumChoices(fd.Enum(), false)},
		})
	case fd.IsList():
		return b.text(m, fd, at, label, hint, true, listCodec(fd))
	}
	switch fd.Kind() {
	case protoreflect.BoolKind:
		if fd.HasPresence() {
			state3 := 0
			if m.Has(fd) {
				state3 = 2
				if m.Get(fd).Bool() {
					state3 = 1
				}
			}
			return component.Select(component.SelectProps[int]{
				Field: component.Field[int]{
					Props: props, Hint: hint,
					Value: state.Bind(state3, func(next int) {
						switch next {
						case 0:
							m.Clear(fd)
						default:
							m.Set(fd, protoreflect.ValueOfBool(next == 1))
						}
						b.touch()
					}),
				},
				Choices: component.Choices[int]{Options: []component.Choice[int]{
					{Item: component.Item{Label: T("Not set")}, Value: 0},
					{Item: component.Item{Label: T("Yes")}, Value: 1},
					{Item: component.Item{Label: T("No")}, Value: 2},
				}},
			})
		}
		return component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: props, Hint: hint,
			Value: state.Bind(m.Get(fd).Bool(), func(next bool) {
				m.Set(fd, protoreflect.ValueOfBool(next))
				b.touch()
			}),
		}})
	case protoreflect.EnumKind:
		return component.Select(component.SelectProps[int32]{
			Field: component.Field[int32]{
				Props: props, Hint: hint,
				Value: state.Bind(int32(m.Get(fd).Enum()), func(next int32) {
					m.Set(fd, protoreflect.ValueOfEnum(protoreflect.EnumNumber(next)))
					b.touch()
				}),
			},
			Choices: component.Choices[int32]{
				Options: enumChoices(fd.Enum(), true), Filter: component.Filter{Show: fd.Enum().Values().Len() > 10},
			},
		})
	case protoreflect.StringKind:
		value := state.Bind(m.Get(fd).String(), func(next string) {
			if next == "" && fd.HasPresence() {
				m.Clear(fd)
			} else {
				m.Set(fd, protoreflect.ValueOfString(next))
			}
			b.touch()
		})
		if options := b.props.Choices[at]; len(options) > 0 {
			choices := make([]component.Choice[string], 0, len(options)+1)
			choices = append(choices, component.Choice[string]{Item: component.Item{ID: "none", Label: T("None")}, Value: ""})
			for _, o := range options {
				choices = append(choices, component.Choice[string]{
					Item: component.Item{
						Label: or(o.Label, o.Value), Description: o.About, Badge: o.Badge, Group: o.Group, Disabled: o.Disabled,
					},
					Value: o.Value,
				})
			}
			return component.Select(component.SelectProps[string]{
				Field: component.Field[string]{Props: props, Hint: hint, Value: value},
				Choices: component.Choices[string]{
					Options: choices, Filter: component.Filter{Show: len(choices) > 8},
					OnCustom: func(typed string) { value.Set(typed) },
				},
			})
		}
		field := component.TextField{
			Field:    component.Field[string]{Props: props, Hint: hint, Value: value},
			OnSubmit: func(string) { b.send() },
		}
		if contains(b.props.Lines, at) || longText[string(fd.Name())] {
			field.OnSubmit = nil
			return component.TextArea(component.TextAreaProps{TextField: field, Rows: 3, MaxRows: 12})
		}
		in := component.InputProps{TextField: field}
		if contains(b.props.Secret, at) || secretText(string(fd.Name())) {
			in.Mask = '•'
		}
		return component.Input(in)
	case protoreflect.BytesKind:
		b.draft.files[at] = fd
		return component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: props, Hint: or(hint, T("The path to a file on this computer.")),
				Value: state.Bind(b.draft.raw[at], func(next string) {
					b.draft.raw[at] = next
					b.touch()
				}),
			},
			Placeholder: T("Path to a file on this computer"),
			OnSubmit:    func(string) { b.send() },
		}})
	case protoreflect.MessageKind, protoreflect.GroupKind:
		switch {
		case wellKnown(fd.Message()):
			return b.text(m, fd, at, label, hint, jsonKind(fd.Message()), messageCodec(fd))
		case fd.Message().Fields().Len() == 0:
			return component.Switch(component.ToggleProps{Field: component.Field[bool]{
				Props: props, Hint: hint,
				Value: state.Bind(m.Has(fd), func(next bool) {
					if next {
						m.Mutable(fd)
					} else {
						m.Clear(fd)
					}
					b.touch()
				}),
			}})
		}
		inner := b.fields(m.Mutable(fd).Message(), at)
		if len(inner) == 0 {
			return nil
		}
		return component.Col(component.Props{
			Key: at, Gap: 1, Padding: style.Edges{Left: 1},
			Border: style.Border{Frame: style.FrameRounded, Title: label},
		}, append([]element.Node{Quiet(hint)}, inner...)...)
	}
	return b.text(m, fd, at, label, hint, false, scalarCodec(fd))
}

// codec converts a field to and from the text that the user edits.
type codec struct {
	show  func(m protoreflect.Message) string
	take  func(m protoreflect.Message, text string) error
	place string // Placeholder that shows the expected format
}

// text returns a text input for a field that is edited as text. The text stays exactly as typed, and is stored in the message
// whenever it is a valid value.
func (b *formBuilder) text(m protoreflect.Message, fd protoreflect.FieldDescriptor, at, label, hint string, lines bool, k codec) element.Node {
	shown, typed := b.draft.raw[at]
	if !typed {
		shown = k.show(m)
	}
	field := component.TextField{
		Field: component.Field[string]{
			Props: component.Props{Key: at, Label: label}, Hint: hint,
			Value: state.Bind(shown, func(next string) {
				b.draft.raw[at] = next
				if err := k.take(m, next); err != nil {
					b.draft.wrong[at] = label + ": " + err.Error()
				} else {
					delete(b.draft.wrong, at)
				}
				b.touch()
			}),
		},
		Placeholder: k.place,
	}
	if wrong := b.draft.wrong[at]; wrong != "" {
		field.Err = errors.New(strings.TrimPrefix(wrong, label+": "))
	}
	if lines {
		return component.TextArea(component.TextAreaProps{TextField: field, Rows: 2, MaxRows: 10})
	}
	field.OnSubmit = func(string) { b.send() }
	return component.Input(component.InputProps{TextField: field})
}

// scalarCodec edits a number as digits. Empty text clears the field.
func scalarCodec(fd protoreflect.FieldDescriptor) codec {
	return codec{
		show: func(m protoreflect.Message) string {
			if !m.Has(fd) {
				return ""
			}
			return scalarText(fd, m.Get(fd))
		},
		take: func(m protoreflect.Message, text string) error {
			text = strings.TrimSpace(text)
			if text == "" {
				m.Clear(fd)
				return nil
			}
			v, err := parseScalar(fd, text)
			if err != nil {
				return err
			}
			m.Set(fd, v)
			return nil
		},
	}
}

// listCodec edits a list of texts or numbers with one item on each line. It edits a list of messages in JSON.
func listCodec(fd protoreflect.FieldDescriptor) codec {
	if fd.Message() != nil {
		return jsonCodec(fd, "[]", T("A JSON list, such as [{...}, {...}]"))
	}
	return codec{
		place: T("One on each line"),
		show: func(m protoreflect.Message) string {
			list := m.Get(fd).List()
			lines := make([]string, list.Len())
			for i := range lines {
				lines[i] = scalarText(fd, list.Get(i))
			}
			return strings.Join(lines, "\n")
		},
		take: func(m protoreflect.Message, text string) error {
			var values []protoreflect.Value
			for _, line := range strings.Split(text, "\n") {
				if fd.Kind() != protoreflect.StringKind {
					line = strings.TrimSpace(line)
				}
				line = strings.TrimRight(line, "\r")
				if line == "" {
					continue
				}
				v, err := parseScalar(fd, line)
				if err != nil {
					return err
				}
				values = append(values, v)
			}
			list := m.Mutable(fd).List()
			list.Truncate(0)
			for _, v := range values {
				list.Append(v)
			}
			return nil
		},
	}
}

// mapCodec edits a map of texts as lines in the form name=value, and any other map as a JSON object.
func mapCodec(fd protoreflect.FieldDescriptor) codec {
	if fd.MapKey().Kind() != protoreflect.StringKind || fd.MapValue().Kind() != protoreflect.StringKind {
		return jsonCodec(fd, "{}", T("A JSON object, such as {\"name\": ...}"))
	}
	return codec{
		place: T("name=value, one on each line"),
		show: func(m protoreflect.Message) string {
			var lines []string
			m.Get(fd).Map().Range(func(k protoreflect.MapKey, v protoreflect.Value) bool {
				lines = append(lines, k.String()+"="+v.String())
				return true
			})
			sort.Strings(lines)
			return strings.Join(lines, "\n")
		},
		take: func(m protoreflect.Message, text string) error {
			entries := map[string]string{}
			for _, line := range strings.Split(text, "\n") {
				line = strings.TrimRight(line, "\r")
				if strings.TrimSpace(line) == "" {
					continue
				}
				name, value, found := strings.Cut(line, "=")
				if !found || strings.TrimSpace(name) == "" {
					return errors.New(T("Write each line as name=value."))
				}
				entries[strings.TrimSpace(name)] = value
			}
			all := m.Mutable(fd).Map()
			all.Range(func(k protoreflect.MapKey, _ protoreflect.Value) bool {
				all.Clear(k)
				return true
			})
			for name, value := range entries {
				all.Set(protoreflect.ValueOfString(name).MapKey(), protoreflect.ValueOfString(value))
			}
			return nil
		},
	}
}

// messageCodec edits a time as a date, a duration as text such as 90s, and free JSON as JSON.
func messageCodec(fd protoreflect.FieldDescriptor) codec {
	switch fd.Message().FullName() {
	case "google.protobuf.Timestamp":
		return codec{
			place: "2006-01-02 15:04",
			show: func(m protoreflect.Message) string {
				if !m.Has(fd) {
					return ""
				}
				ts := &timestamppb.Timestamp{}
				proto.Merge(ts, m.Get(fd).Message().Interface())
				return ts.AsTime().Local().Format("2006-01-02 15:04:05")
			},
			take: func(m protoreflect.Message, text string) error {
				text = strings.TrimSpace(text)
				if text == "" {
					m.Clear(fd)
					return nil
				}
				for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
					if at, err := time.ParseInLocation(layout, text, time.Local); err == nil {
						setMessage(m, fd, timestamppb.New(at))
						return nil
					}
				}
				return errors.New(T("Write a date and a time, such as 2026-03-01 14:30."))
			},
		}
	case "google.protobuf.Duration":
		return codec{
			place: "90s",
			show: func(m protoreflect.Message) string {
				if !m.Has(fd) {
					return ""
				}
				d := &durationpb.Duration{}
				proto.Merge(d, m.Get(fd).Message().Interface())
				return d.AsDuration().String()
			},
			take: func(m protoreflect.Message, text string) error {
				text = strings.TrimSpace(text)
				if text == "" {
					m.Clear(fd)
					return nil
				}
				d, err := time.ParseDuration(text)
				if err != nil {
					return errors.New(T("Write a length of time, such as 90s, 15m or 2h."))
				}
				setMessage(m, fd, durationpb.New(d))
				return nil
			},
		}
	}
	return jsonCodec(fd, "", T("JSON"))
}

// setMessage stores a well-known message in a field, regardless of the Go type that the field uses for it.
func setMessage(m protoreflect.Message, fd protoreflect.FieldDescriptor, value proto.Message) {
	target := m.NewField(fd).Message()
	raw, err := proto.Marshal(value)
	if err == nil {
		_ = proto.Unmarshal(raw, target.Interface())
	}
	m.Set(fd, protoreflect.ValueOfMessage(target))
}

// jsonCodec edits a field as JSON, in the protocol's JSON format.
func jsonCodec(fd protoreflect.FieldDescriptor, empty, place string) codec {
	return codec{
		place: place,
		show: func(m protoreflect.Message) string {
			if !m.Has(fd) {
				return ""
			}
			holder := m.New()
			holder.Set(fd, m.Get(fd))
			whole, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(holder.Interface())
			if err != nil {
				return ""
			}
			var parts map[string]json.RawMessage
			if json.Unmarshal(whole, &parts) != nil {
				return ""
			}
			var pretty strings.Builder
			if raw, ok := parts[string(fd.Name())]; ok {
				var value any
				if json.Unmarshal(raw, &value) == nil {
					if out, err := json.MarshalIndent(value, "", "  "); err == nil {
						pretty.Write(out)
					}
				}
			}
			return pretty.String()
		},
		take: func(m protoreflect.Message, text string) error {
			text = strings.TrimSpace(text)
			if text == "" || text == empty {
				m.Clear(fd)
				return nil
			}
			if !json.Valid([]byte(text)) {
				return errors.New(T("This is not valid JSON."))
			}
			holder := m.New()
			whole := fmt.Sprintf("{%q: %s}", string(fd.Name()), text)
			if err := (protojson.UnmarshalOptions{}).Unmarshal([]byte(whole), holder.Interface()); err != nil {
				return errors.New(T("The JSON does not fit this field: %s", strings.TrimPrefix(err.Error(), "proto: ")))
			}
			m.Set(fd, holder.Get(fd))
			return nil
		},
	}
}

// jsonKind reports whether a well-known message is edited as JSON over several lines.
func jsonKind(d protoreflect.MessageDescriptor) bool {
	switch d.FullName() {
	case "google.protobuf.Timestamp", "google.protobuf.Duration":
		return false
	}
	return true
}

// scalarText returns a value as the text that the user edits.
func scalarText(fd protoreflect.FieldDescriptor, v protoreflect.Value) string {
	switch fd.Kind() {
	case protoreflect.StringKind:
		return v.String()
	case protoreflect.BoolKind:
		return strconv.FormatBool(v.Bool())
	case protoreflect.BytesKind:
		return base64.StdEncoding.EncodeToString(v.Bytes())
	case protoreflect.FloatKind, protoreflect.DoubleKind:
		return strconv.FormatFloat(v.Float(), 'g', -1, 64)
	case protoreflect.Uint32Kind, protoreflect.Uint64Kind, protoreflect.Fixed32Kind, protoreflect.Fixed64Kind:
		return strconv.FormatUint(v.Uint(), 10)
	case protoreflect.EnumKind:
		return strconv.Itoa(int(v.Enum()))
	}
	return strconv.FormatInt(v.Int(), 10)
}

// parseScalar parses typed text as a value for a field.
func parseScalar(fd protoreflect.FieldDescriptor, text string) (protoreflect.Value, error) {
	whole := errors.New(T("Write a whole number."))
	switch fd.Kind() {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(text), nil
	case protoreflect.BoolKind:
		on, err := strconv.ParseBool(text)
		if err != nil {
			return protoreflect.Value{}, errors.New(T("Write true or false."))
		}
		return protoreflect.ValueOfBool(on), nil
	case protoreflect.BytesKind:
		raw, err := base64.StdEncoding.DecodeString(text)
		if err != nil {
			return protoreflect.Value{}, errors.New(T("Write the bytes in base64."))
		}
		return protoreflect.ValueOfBytes(raw), nil
	case protoreflect.FloatKind:
		f, err := strconv.ParseFloat(text, 32)
		if err != nil {
			return protoreflect.Value{}, errors.New(T("Write a number."))
		}
		return protoreflect.ValueOfFloat32(float32(f)), nil
	case protoreflect.DoubleKind:
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return protoreflect.Value{}, errors.New(T("Write a number."))
		}
		return protoreflect.ValueOfFloat64(f), nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		n, err := strconv.ParseInt(text, 10, 32)
		if err != nil {
			return protoreflect.Value{}, whole
		}
		return protoreflect.ValueOfInt32(int32(n)), nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		n, err := strconv.ParseUint(text, 10, 32)
		if err != nil {
			return protoreflect.Value{}, whole
		}
		return protoreflect.ValueOfUint32(uint32(n)), nil
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		n, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			return protoreflect.Value{}, whole
		}
		return protoreflect.ValueOfUint64(n), nil
	case protoreflect.EnumKind:
		n, err := strconv.ParseInt(text, 10, 32)
		if err != nil {
			return protoreflect.Value{}, whole
		}
		return protoreflect.ValueOfEnum(protoreflect.EnumNumber(n)), nil
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return protoreflect.Value{}, whole
	}
	return protoreflect.ValueOfInt64(n), nil
}

// enumChoices returns an enum's values as options. The unspecified value becomes the option "Not set" if open is true, and is left
// out otherwise.
func enumChoices(ed protoreflect.EnumDescriptor, open bool) []component.Choice[int32] {
	var out []component.Choice[int32]
	for i := range ed.Values().Len() {
		v := ed.Values().Get(i)
		label := EnumText(v)
		if label == "" {
			if !open {
				continue
			}
			label = T("Not set")
		}
		out = append(out, component.Choice[int32]{
			Item:  component.Item{ID: string(v.Name()), Label: label, Description: brief(protodoc.For(v))},
			Value: int32(v.Number()),
		})
	}
	return out
}

// longText lists the names of text fields that have several lines.
var longText = map[string]bool{
	"text": true, "body": true, "content": true, "prompt": true, "instructions": true, "script": true, "description": true,
	"message": true, "notes": true, "note": true, "persona": true, "system_prompt": true, "template": true, "markdown": true,
}

// secretText reports whether a text field's name suggests that it contains a secret.
func secretText(name string) bool {
	for _, part := range []string{"password", "secret", "token", "api_key", "passphrase", "private_key"} {
		if strings.Contains(name, part) {
			return true
		}
	}
	return false
}

// brief returns as many of a comment's first sentences as fit below a field.
func brief(doc string) string {
	const most = 220
	if len(doc) <= most {
		return doc
	}
	cut := strings.LastIndex(doc[:most], ". ")
	if cut < 60 {
		return strings.TrimSpace(doc[:most-3]) + "..."
	}
	return doc[:cut+1]
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func contains(all []string, s string) bool {
	for _, a := range all {
		if a == s {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
