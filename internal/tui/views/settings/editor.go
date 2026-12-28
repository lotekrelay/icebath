package settings

import (
	"context"
	"errors"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// openSetting opens a setting for editing: a table's entries as a page, and anything else in a dialog.
func (d desk) openSetting(all *catalog, s *configv1.Setting, done func()) {
	if s.GetKind() == configv1.Kind_KIND_TABLE {
		d.env.Push(s.GetTitle(), tablePage(tableProps{desk: d, key: s.GetKey(), done: done}))
		return
	}
	d.edit(all, s, false, done)
}

// openKey opens the setting or table entry with a key, along with the pages that lead to it.
func (d desk) openKey(all *catalog, key string, done func()) {
	if s := all.setting(key); s != nil {
		d.openSetting(all, s, done)
		return
	}
	table, rest := all.tableOf(key)
	if table == nil {
		return
	}
	d.openSetting(all, table, done)
	if hasFields(table) {
		d.env.Push(rest[0], entryPage(entryProps{desk: d, table: table.GetKey(), name: rest[0], open: key, done: done}))
		return
	}
	if s := all.find(key); s != nil {
		d.openSetting(all, s, done)
	}
}

// edit shows a setting's editor in a dialog. It edits the plain value, or the YAML from the settings file if written is set.
func (d desk) edit(all *catalog, s *configv1.Setting, written bool, done func()) {
	d.env.Dialog(kit.Dialog{Title: s.GetTitle(), Width: 84, Body: func(shut func()) element.Node {
		return fenced(nil, editor(editorProps{desk: d, all: all, given: s, written: written, done: done, shut: shut}))
	}})
}

// fenced keeps plain keys that are pressed inside a dialog from reaching the page behind it, because the page's actions use such keys
// too. The function takes sees each key first and reports whether it used the key.
func fenced(takes func(ev *event.KeyEvent) bool, children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Style{Gap: 1, MinHeight: style.Zero}, Listeners: event.Listeners{Handlers: event.Handlers{
		OnKeyDown: func(ev *event.KeyEvent) {
			if ev.DefaultPrevented() {
				return
			}
			if takes != nil && takes(ev) {
				ev.PreventDefault()
				ev.StopPropagation()
				return
			}
			if ev.Key == event.KeyRune && ev.Mod&^event.ModShift == 0 {
				ev.StopPropagation()
			}
		},
	}}}, children...)
}

type editorProps struct {
	desk
	all     *catalog
	given   *configv1.Setting
	written bool
	done    func() // Called after the setting is changed
	shut    func()
}

// editor loads the setting's current state, including choices that the server has to look up on its computer, and shows its form.
var editor = component.New(func(c *state.Ctx, props editorProps) element.Node {
	key := props.given.GetKey()
	fresh := kit.UseQuery(c, func(ctx context.Context) (*configv1.GetResponse, error) {
		if props.all.setting(key) != nil {
			return props.api().Get(ctx, &configv1.GetRequest{Profile: props.profile, Key: key})
		}
		// The server does not list an entry's value as a setting, so the value is read from its table.
		table, _ := props.all.tableOf(key)
		answer, err := props.api().Get(ctx, &configv1.GetRequest{Profile: props.profile, Key: table.GetKey()})
		if err != nil {
			return nil, err
		}
		held := &catalog{settings: map[string]*configv1.Setting{strings.ToLower(table.GetKey()): answer.GetSetting()}}
		if s := held.find(key); s != nil {
			return &configv1.GetResponse{Setting: s, Mask: answer.GetMask()}, nil
		}
		return nil, errors.New(kit.T("%s is no longer in the settings.", props.given.GetTitle()))
	}, key, props.profile)
	return kit.Load(fresh, func(r *configv1.GetResponse) element.Node {
		form := formProps{editorProps: props, setting: r.GetSetting(), mask: r.GetMask()}
		if props.written {
			return writtenForm(form)
		}
		return settingForm(form)
	})
})

type formProps struct {
	editorProps
	setting *configv1.Setting
	mask    string // Text shown instead of a stored secret
}

// draft is a form's unsaved input: typed text that the server reads according to the setting's kind, or an encoded value.
type draft struct {
	typed bool
	text  string
	tag   string
	value string
}

// useCheck asks the server to check a draft after the user stops typing. It does not check an untouched form.
func useCheck(c *state.Ctx, d desk, key string, now draft, touched bool) kit.Query[*configv1.ValidateResponse] {
	rested := state.UseDebounce(c, now, typing)
	return kit.UseQuery(c, func(ctx context.Context) (*configv1.ValidateResponse, error) {
		if !touched {
			return nil, nil
		}
		request := &configv1.ValidateRequest{Profile: d.profile, Key: key, Tag: rested.tag}
		if rested.typed {
			request.Input = &configv1.ValidateRequest_Text{Text: rested.text}
		} else {
			request.Input = &configv1.ValidateRequest_Value{Value: rested.value}
		}
		return d.api().Validate(ctx, request)
	}, key, d.profile, rested, touched)
}

// savesWith returns listeners that save a form when Ctrl+S is pressed anywhere in it.
func savesWith(save func()) event.Listeners {
	return event.Listeners{Handlers: event.Handlers{OnKeyDown: func(ev *event.KeyEvent) {
		if ev.Matches("ctrl+s") && !ev.DefaultPrevented() {
			ev.PreventDefault()
			ev.StopPropagation()
			if !ev.Repeat {
				save()
			}
		}
	}}}
}

// checked shows the server's verdict on a draft.
func checked(q kit.Query[*configv1.ValidateResponse]) element.Node {
	r := q.Value
	switch {
	case q.Err != nil:
		return kit.Toned(kit.Said(q.Err), style.Danger)
	case r == nil:
		return nil
	case r.GetRefusal() == icebath.DetailConfigConsent:
		return kit.Toned(kit.T("You will be asked to agree before this is turned on."), style.Warning)
	case r.GetProblem() != "":
		return kit.Toned(r.GetProblem(), style.Danger)
	case r.GetShown() != "":
		return kit.Toned(kit.T("This will be saved as: %s", r.GetShown()), style.Success)
	}
	return nil
}

// sending is a dialog's write: whether it is in progress, and why it was refused.
type sending struct {
	busy    bool
	err     error
	setBusy func(bool)
	setErr  func(error)
	env     *kit.Env
}

func useSending(c *state.Ctx) sending {
	busy, setBusy := state.UseState(c, false)
	err, setErr := state.UseState[error](c, nil)
	return sending{busy: busy, err: err, setBusy: setBusy, setErr: setErr, env: kit.Use(c)}
}

// run makes the write in the background. An error stays visible until the next write.
func (s sending) run(write func(ctx context.Context) error) {
	if s.busy {
		return
	}
	s.setBusy(true)
	s.setErr(nil)
	go func() {
		err := write(s.env.Life())
		s.setBusy(false)
		s.setErr(err)
	}()
}

// refused shows why a write was refused, in the server's words, and offers help if the cause is known.
func (d desk) refused(err error, s *configv1.Setting, shut func()) element.Node {
	if err == nil {
		return nil
	}
	hint := ""
	var help []kit.Action
	if refusal, ok := icebath.RefusalOf(err); ok {
		switch {
		case refusal.Marked(icebath.DetailConfigCustom):
			help = append(help, leaving(d.feature(s.GetDomain(), s.GetSlash()), shut))
		case refusal.Marked(icebath.DetailConfigMasked):
			hint = kit.T("Type the whole secret, or close this to keep the stored secret.")
		case refusal.Marked(icebath.DetailConfigPhantom):
			hint = kit.T("If a name contains a dot, write the dot as \"\\.\".")
		case refusal.Marked(icebath.DetailConfigUnreadable):
			help = append(help, leaving(kit.Action{Label: kit.T("Open the settings files"), Do: func() { d.open(partFiles) }}, shut))
		case refusal.Marked(icebath.DetailConfigProfileGone):
			hint = kit.T("Choose another profile to continue.")
			if v, _, ok := d.env.Find("profiles", ""); ok {
				help = append(help, leaving(kit.Action{Label: v.Title, Do: func() {
					d.env.Refresh()
					d.env.Open(v.ID, "")
				}}, shut))
			}
		case refusal.Marked(icebath.DetailConfigWide):
			hint = kit.T("To change this setting, use a connection that covers every profile.")
		}
	}
	return component.Col(component.Props{},
		kit.Banner(style.Danger, kit.Said(err)), kit.Quiet(hint), kit.Buttons(help...))
}

// leaving returns an action that first closes its dialog.
func leaving(a kit.Action, shut func()) kit.Action {
	do := a.Do
	a.Key = ""
	a.Do = func() {
		shut()
		do()
	}
	return a
}

// open opens the settings view for the same profile.
func (d desk) open(arg string) {
	if d.profile != "" {
		arg = "@" + d.profile + " " + arg
	}
	d.env.Open(kit.SettingsView, arg)
}

// settingForm shows a setting with the control for its kind.
var settingForm = component.New(func(c *state.Ctx, props formProps) element.Node {
	s := props.setting
	kind := s.GetKind()
	text, setText := state.UseState(c, startText(s))
	on, setOn := state.UseState(c, icebath.ValueText(s.GetValue()) == "true")
	items, setItems := state.UseState(c, startItems(s))
	touched, setTouched := state.UseState(c, false)
	send := useSending(c)

	fixed := s.GetCustom() || s.GetLocked() != ""
	choices := kind != configv1.Kind_KIND_TOGGLE && !s.GetSecret() &&
		(s.GetPicks() != "" || len(s.GetOptions()) > 0 || len(s.GetNames()) > 0)
	number := kind == configv1.Kind_KIND_NUMBER || kind == configv1.Kind_KIND_DURATION

	now, wrong := draft{typed: number, text: text, tag: s.GetInputTag()}, error(nil)
	switch {
	case number:
	case kind == configv1.Kind_KIND_TOGGLE:
		now.value, wrong = icebath.EncodeValue(on)
	case kind == configv1.Kind_KIND_LIST:
		now.value, wrong = icebath.EncodeValue(items)
	default:
		now.value, wrong = icebath.EncodeValue(text)
	}
	if !number {
		now.text, now.tag = "", ""
	}
	pick := choices && kind != configv1.Kind_KIND_LIST
	verdict := useCheck(c, props.desk, s.GetKey(), now, touched && !pick && !fixed)

	finish := func() {
		props.shut()
		if props.done != nil {
			props.done()
		}
	}
	save := func() {
		if fixed || pick || wrong != nil {
			return
		}
		send.run(func(ctx context.Context) error {
			if number {
				return props.put(ctx, s.GetTitle(), s.GetKey(), text, s.GetInputTag(), finish)
			}
			return props.save(ctx, s.GetTitle(), s.GetConsent(), []icebath.SettingValue{{Key: s.GetKey(), Value: icebath.Encoded(now.value)}}, finish)
		})
	}
	touch := func(next string) {
		setText(next)
		setTouched(true)
	}

	var control element.Node
	switch {
	case fixed:
		control = component.Text(s.GetShown())
	case kind == configv1.Kind_KIND_TOGGLE:
		control = component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Label: s.GetTitle(), AutoFocus: true}, Hint: rules(s),
			Value: state.Bind(on, func(next bool) {
				setOn(next)
				setTouched(true)
			}),
		}})
	case kind == configv1.Kind_KIND_LIST:
		control = itemList(itemsProps{
			desk: props.desk, setting: s, items: items, choices: choices,
			set: func(next []any) {
				setItems(next)
				setTouched(true)
			},
		})
	case pick:
		control = choose(chooseProps{
			desk: props.desk, setting: s, current: []string{icebath.ValueText(s.GetValue())}, blank: true,
			pick: func(o *configv1.Option) {
				send.run(func(ctx context.Context) error {
					return props.save(ctx, s.GetTitle(), s.GetConsent(), picked(s, o), finish)
				})
			},
		})
	default:
		control = textInput(textProps{desk: props.desk, setting: s, mask: props.mask, value: text, set: touch, submit: save})
	}

	var failed error
	if failed = send.err; failed == nil {
		failed = wrong
	}
	return component.Col(component.Props{Style: style.Style{Gap: 1, MinHeight: style.Zero}, Listeners: savesWith(save)},
		description(s),
		standing(s),
		control,
		checked(verdict),
		props.refused(failed, s, props.shut),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End, FlexShrink: style.Off, FlexWrap: style.On},
			busyMark(send.busy),
			kit.Buttons(
				leavingIf(props.feature(s.GetDomain(), s.GetSlash()), props.shut, fixed),
				after(props.resetAction(s, props.all, finish)),
				kit.Action{Label: kit.T("Close"), Do: props.shut},
				kit.Action{Label: kit.T("Save"), Key: "ctrl+s", Primary: true, Tone: style.Primary, Hidden: fixed || pick, Disabled: send.busy, Do: save},
			),
		),
		// The facts come last, so that a low window cuts off the facts and not the buttons.
		knowledge(props),
	)
})

// description shows what a setting does, or nothing if the setting has no description.
func description(s *configv1.Setting) element.Node {
	if s.GetDescription() == "" && s.GetHelp() == "" {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, component.Text(kit.Or(s.GetDescription(), s.GetTitle())), kit.Quiet(s.GetHelp()))
}

// after turns a list's action into a dialog button. The button has no key, and it is hidden when there is nothing to do.
func after(a kit.Action) kit.Action {
	a.Key, a.Hidden = "", a.Hidden || a.Disabled
	return a
}

// leavingIf is like leaving, but hides the action unless want is set.
func leavingIf(a kit.Action, shut func(), want bool) kit.Action {
	if a.Hidden || !want {
		return kit.Action{Hidden: true}
	}
	a.Primary = true
	return leaving(a, shut)
}

func busyMark(busy bool) element.Node {
	if !busy {
		return nil
	}
	return component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Saving")}})
}

// startText returns the initial text for a setting's field.
func startText(s *configv1.Setting) string {
	if s.GetKind() == configv1.Kind_KIND_NUMBER || s.GetKind() == configv1.Kind_KIND_DURATION {
		// If zero means that no value is set, the field starts empty and its placeholder shows the words for that.
		if s.GetEmpty() && s.GetShown() == s.GetZero() {
			return ""
		}
		return s.GetInput()
	}
	return icebath.ValueText(s.GetValue())
}

// startItems returns a list setting's items.
func startItems(s *configv1.Setting) []any {
	decoded, err := icebath.DecodeValue(s.GetValue())
	if err != nil {
		return nil
	}
	items, _ := decoded.([]any)
	return items
}

// picked returns the values that a choice saves: its own value, and the values it sets for other settings.
func picked(s *configv1.Setting, o *configv1.Option) []icebath.SettingValue {
	if o == nil {
		return resetting(s)
	}
	values := []icebath.SettingValue{{Key: s.GetKey(), Value: o.GetValue()}}
	for key, value := range o.GetSets() {
		values = append(values, icebath.SettingValue{Key: key, Value: icebath.Encoded(value)})
	}
	return values
}

// standing shows a setting's special status before the user changes it: locked, managed elsewhere, or not valid.
func standing(s *configv1.Setting) element.Node {
	switch {
	case s.GetLocked() != "":
		return kit.Banner(style.Warning, s.GetLocked())
	case s.GetCustom() && s.GetDomain().GetLabel() != "":
		return kit.Banner(style.Secondary, kit.T("This is managed with: %s. Change it there.", s.GetDomain().GetLabel()))
	case s.GetCustom():
		return kit.Banner(style.Secondary, kit.T("Change this setting in the feature that owns it."))
	case s.GetInvalid():
		return kit.Banner(style.Danger, kit.T("The current value is not valid, so the default is used instead."))
	case s.GetSource() == configv1.Source_SOURCE_ENVIRONMENT && !s.GetSecret():
		// The server itself stores a secret in a variable, so saving a secret updates that variable.
		return kit.Banner(style.Warning, kit.T("The environment variable %s sets this value. It overrides the value you save here.", s.GetVariable()))
	}
	return nil
}

// knowledge shows facts about a setting, such as its source, its default and its scope.
func knowledge(props formProps) element.Node {
	s, all := props.setting, props.all
	facts := []kit.Fact{
		{Label: kit.T("In use"), Value: s.GetShown()},
		{Label: kit.T("Set by"), Value: sourceText(s)},
		{Label: kit.T("Default"), Value: s.GetDefaultShown()},
	}
	for _, key := range s.GetPicker().GetBeside() {
		if other := all.setting(key); other != nil {
			facts = append(facts, kit.Fact{Label: kit.T("Set together"), Value: other.GetTitle() + ": " + other.GetShown()})
		}
	}
	facts = append(facts,
		kit.Fact{Label: kit.T("Falls back to"), Value: fromText(s, all)},
		kit.Fact{Label: kit.T("Takes effect"), Value: applyText(s)},
		kit.Fact{Label: kit.T("Applies to"), Value: all.scope(s.GetScope()).GetTitle(), Hint: all.scope(s.GetScope()).GetDescription()},
	)
	if s.GetWide() {
		facts = append(facts, kit.Fact{Label: kit.T("Affects"), Value: kit.T("The whole server"), Tone: style.Warning})
	}
	if s.GetSlash() != "" {
		facts = append(facts, kit.Fact{Label: kit.T("Command"), Value: "/" + s.GetSlash()})
	}
	return kit.Facts(append(facts,
		kit.Fact{Label: kit.T("Skill"), Value: s.GetSkill()},
		kit.Fact{Label: kit.T("Allowed for everyone"), Value: freeText(s)},
		kit.Fact{Label: kit.T("Variables"), Value: strings.Join(s.GetEnv(), ", ")},
		kit.Fact{Label: kit.T("Key"), Value: s.GetKey()},
	)...)
}

type textProps struct {
	desk
	setting *configv1.Setting
	mask    string
	value   string
	set     func(string)
	submit  func()
}

// textInput is the input for text, a secret, a number or a duration.
func textInput(props textProps) element.Node {
	s := props.setting
	number := s.GetKind() == configv1.Kind_KIND_NUMBER || s.GetKind() == configv1.Kind_KIND_DURATION
	field := component.TextField{
		Field: component.Field[string]{
			Props: component.Props{Label: s.GetTitle(), AutoFocus: true}, Hint: rules(s), Value: state.Bind(props.value, props.set),
		},
		Placeholder: s.GetZero(),
		OnSubmit:    func(string) { props.submit() },
	}
	if s.GetSecret() {
		field.Hint = joined(field.Hint, kit.T("Enter ${NAME} to use a variable from the keys file instead of the secret."))
		field.Value = state.Bind(props.value, func(next string) {
			// The mask represents the whole stored secret, so typed text replaces it.
			if props.mask != "" && next != props.mask {
				next = strings.ReplaceAll(next, props.mask[:len("•")], "")
			}
			props.set(next)
		})
		in := component.InputProps{TextField: field}
		if !strings.HasPrefix(props.value, "$") {
			in.Mask = '•'
		}
		return component.Input(in)
	}
	var browse element.Node
	if path := s.GetPath(); path != nil && icebath.SameComputer(props.env.Client.Reach().Server) {
		browse = kit.Buttons(kit.Action{Label: kit.T("Browse"), Do: func() {
			props.env.PickFile(kit.FilePick{
				Title: s.GetTitle(), Folder: path.GetKind() == configv1.PathKind_PATH_KIND_FOLDER,
				Pick: func(_ context.Context, chosen string) error {
					props.set(chosen)
					return nil
				},
			})
		}})
	}
	if number || s.GetPath() != nil || len(s.GetStarts()) > 0 {
		in := component.InputProps{TextField: field, Suggestions: s.GetStarts()}
		if number {
			in.Suffix = s.GetInputTag()
		}
		return component.Col(component.Props{}, component.Input(in), browse)
	}
	field.Hint = joined(field.Hint, kit.T("Enter saves, Shift+Enter starts a new line, and Ctrl+G opens your editor."))
	return component.TextArea(component.TextAreaProps{
		TextField: field, Rows: 1, MaxRows: 8, SubmitOnEnter: true, ExternalEditor: true,
		OnEditorError: func(err error) { props.env.Fail(s.GetTitle(), err) },
	})
}

// writtenForm edits a value exactly as written in the settings file: any YAML, with its references and masked secrets.
var writtenForm = component.New(func(c *state.Ctx, props formProps) element.Node {
	s := props.setting
	text, setText := state.UseStateFunc(c, func() string { return laidOut(s.GetValue()) })
	touched, setTouched := state.UseState(c, false)
	send := useSending(c)
	encoded, wrong := onOneLine(text)
	verdict := useCheck(c, props.desk, s.GetKey(), draft{value: encoded}, touched && wrong == nil)
	finish := func() {
		props.shut()
		if props.done != nil {
			props.done()
		}
	}
	save := func() {
		if wrong != nil {
			return
		}
		send.run(func(ctx context.Context) error {
			return props.save(ctx, s.GetTitle(), s.GetConsent(), []icebath.SettingValue{{Key: s.GetKey(), Value: icebath.Encoded(encoded)}}, finish)
		})
	}
	said := checked(verdict)
	if wrong != nil {
		said = kit.Toned(kit.Said(wrong), style.Danger)
	}
	return component.Col(component.Props{Style: style.Style{Gap: 1, MinHeight: style.Zero}, Listeners: savesWith(save)},
		kit.Quiet(kit.T("This is the value as written in the settings file. ${NAME} means a variable, and a masked secret keeps its stored value.")),
		component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: s.GetTitle(), AutoFocus: true}, Hint: kit.T("Alt+Enter saves, and Ctrl+G opens your editor."),
					Value: state.Bind(text, func(next string) {
						setText(next)
						setTouched(true)
					}),
				},
				Placeholder: s.GetZero(), OnSubmit: func(string) { save() },
			},
			Rows: 6, MaxRows: 14, ExternalEditor: true, OnEditorError: func(err error) { props.env.Fail(s.GetTitle(), err) },
		}),
		said,
		props.refused(send.err, s, props.shut),
		component.Row(component.Props{Gap: 1, JustifyContent: style.End, FlexShrink: style.Off},
			busyMark(send.busy),
			kit.Buttons(
				kit.Action{Label: kit.T("Close"), Do: props.shut},
				kit.Action{Label: kit.T("Save"), Key: "ctrl+s", Primary: true, Tone: style.Primary, Disabled: send.busy || wrong != nil, Do: save},
			),
		),
	)
})

// onOneLine reads YAML with any number of lines and writes it as the single line that the server accepts. Blank text becomes
// icebath.BlankValue.
func onOneLine(text string) (string, error) {
	decoded, err := icebath.DecodeValue(text)
	if err != nil {
		return "", errors.New(kit.T("This is not valid YAML: %s", strings.TrimSpace(firstLine(err.Error()))))
	}
	if strings.TrimSpace(text) == "" {
		return icebath.BlankValue, nil
	}
	return icebath.EncodeValue(decoded)
}

// firstLine returns the message from a YAML error, without the YAML text.
func firstLine(said string) string {
	if at := strings.LastIndex(said, "is not valid YAML: "); at >= 0 {
		said = said[at+len("is not valid YAML: "):]
	}
	said, _, _ = strings.Cut(said, "\n")
	return said
}

// laidOut writes a value with parts over several lines, the usual layout in a settings file.
func laidOut(value string) string {
	decoded, err := icebath.DecodeValue(value)
	if err != nil {
		return value
	}
	switch decoded.(type) {
	case map[string]any, []any:
		return strings.TrimRight(block(decoded, ""), "\n")
	}
	return value
}
