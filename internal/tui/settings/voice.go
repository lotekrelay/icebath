package settings

import (
	"cmp"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// voice sets up speech: what speaks and what listens, the wake word, the sound of the server's computer, and every setting of them.
var voice = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "services")
	shell.UseVisit(c, v, func(v shell.Visit) {
		word, _, _ := strings.Cut(v.Argument, " ")
		switch {
		case v.Target == "speech.wake" || v.Target == "voice" && word == "wake":
			show("wake")
		case settingsform.Asked(v):
			show(settingsform.ID)
		default:
			show("services")
		}
	})
	return ui.Parts("Voice", state.Bind(at, show), ui.Part{ID: "services", Label: "Services", Content: services()}, ui.Part{ID: "wake", Label: "Wake word", Content: wake()},
		ui.Part{ID: "sound", Label: "Sound", Content: sound()}, settingsform.Part("voice", v))
})

// speech is everything the Services tab reads at once.
type speech struct {
	*speechv1.ServicesReply
	own map[speechv1.Kind][]string // The programs the person added, by what they do.
}

// programs names the setting that keeps the programs a person added, by what they do.
var programs = map[speechv1.Kind]string{speechv1.Kind_KIND_VOICE: "tts.providers", speechv1.Kind_KIND_RECOGNIZER: "stt.providers"}

// useSpeech is a hook that reads the speech services with how each is doing.
func useSpeech(c *state.Ctx) link.Data[speech] {
	return link.Load(c, func(ctx context.Context, conn link.Conn) (speech, error) {
		all, err := speechv1connect.NewSpeechServiceClient(conn).Services(ctx, &speechv1.ServicesRequest{})
		if err != nil {
			return speech{}, err
		}
		own := map[speechv1.Kind][]string{}
		for kind, setting := range programs {
			table, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: setting})
			if err != nil {
				return speech{}, err
			}
			value, _ := icebath.DecodeValue(table.GetSetting().GetValue())
			entries, _ := value.(map[string]any)
			for name := range entries {
				own[kind] = append(own[kind], name)
			}
		}
		return speech{all, own}, nil
	})
}

// provider is a line of the Services tab: a service, or the choice to let the server pick one.
type provider struct {
	*speechv1.Service
	kind   speechv1.Kind
	chosen bool   // The profile names it.
	picks  string // For the automatic choice, the title of what it picks now.
	serves bool   // It is what works now: the chosen one, or the one the automatic choice picks.
	own    bool   // The person added it as a program.
}

func (p provider) key() string { return p.kind.String() + "/" + p.GetName() }

// group says what a kind of service does.
var group = map[speechv1.Kind]string{speechv1.Kind_KIND_VOICE: "Speaks", speechv1.Kind_KIND_RECOGNIZER: "Listens", speechv1.Kind_KIND_TALKER: "Holds a live conversation"}

// providers lists the services of each kind, the automatic choice first.
func (s speech) providers() []provider {
	var all []provider
	add := func(kind speechv1.Kind, services []*speechv1.Service, chosen, automatic string) {
		auto := provider{kind: kind, chosen: chosen == ""}
		for _, one := range services {
			if one.GetName() == automatic {
				auto.picks = one.GetTitle()
			}
		}
		all = append(all, auto)
		for _, one := range services {
			all = append(all, provider{Service: one, kind: kind, chosen: chosen == one.GetName(), serves: one.GetName() == cmp.Or(chosen, automatic), own: slices.Contains(s.own[kind], one.GetName())})
		}
	}
	add(speechv1.Kind_KIND_VOICE, s.GetVoices(), s.GetVoice(), s.GetSpeaking())
	add(speechv1.Kind_KIND_RECOGNIZER, s.GetRecognizers(), s.GetRecognizer(), s.GetAutomatic())
	add(speechv1.Kind_KIND_TALKER, s.GetTalkers(), s.GetTalker(), s.GetTalking())
	return all
}

func (p provider) row() ui.Row {
	if p.Service == nil {
		row := ui.Row{Name: "Automatic", About: "The server picks one that is ready", Status: "picks " + p.picks}
		if p.picks == "" {
			row.State, row.Status = ui.Attention, "none is ready"
		}
		if p.chosen {
			row.Status = "in use, " + row.Status
			if p.picks != "" {
				row.State = ui.Good
			}
		}
		return row
	}
	row := ui.Row{State: ui.Off, Name: p.GetTitle(), About: p.GetAbout(), Status: p.GetState()}
	switch {
	case p.GetReady() && p.serves:
		row.State = ui.Good
	case p.GetReady():
		row.State = ui.Plain
	case p.chosen:
		row.State = ui.Attention
	}
	return row
}

func (p provider) detail() element.Node {
	if p.Service == nil {
		return ui.Sheet(ui.Fact{Label: "Picks now", Value: cmp.Or(p.picks, "Nothing, because no service is ready")})
	}
	var facts []ui.Fact
	add := func(at ui.State, label, value string, notes ...string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: value, State: at, Notes: slices.DeleteFunc(notes, func(note string) bool { return note == "" })})
		}
	}
	where := "At the service"
	if p.GetLocal() {
		where = "On the server's computer"
	}
	add(ui.Attention, "Keeps it from working", cmp.Or(p.GetHindrance().GetCause(), p.GetMissing()), p.GetHindrance().GetInstall())
	add(ui.Plain, "What it is", p.GetAbout(), p.GetSetup().GetBadge())
	add(ui.Plain, "Runs", where)
	for _, choice := range p.GetChoices() {
		add(ui.Plain, choice.GetTitle(), cmp.Or(choice.GetValue(), "Its own default"), choice.GetAbout())
	}
	setup := p.GetSetup()
	if len(setup.GetKeys()) > 0 {
		at, value := ui.Off, "Not set"
		if len(setup.GetSet()) > 0 {
			at, value = ui.Good, "Set in "+strings.Join(setup.GetSet(), ", ")
		}
		add(at, "Key", value, "It reads "+strings.Join(setup.GetKeys(), " or ")+".")
	}
	if setup.GetSignIn() != "" {
		add(ui.Plain, "Sign-in", cmp.Or(setup.GetSignInProvider(), "Not set up"), "It uses a sign-in with "+setup.GetSignIn()+".")
	}
	if setup.GetExtra() != "" {
		at, value := ui.Off, "Not installed"
		if setup.GetInstalled() {
			at, value = ui.Good, "Installed"
		}
		add(at, "Package set", value, setup.GetExtra(), setup.GetUnsupported())
	}
	for _, absent := range setup.GetAbsent() {
		add(ui.Attention, "Missing program", absent.GetName(), absent.GetInstall())
	}
	add(ui.Plain, "Help", setup.GetLink())
	return ui.Sheet(facts...)
}

// pick names a service of a kind, empty for the automatic choice.
type pick struct {
	kind speechv1.Kind
	name string
}

// dialog says which dialog of the Services tab is open, and about what.
type dialog struct {
	form   string
	at     provider
	choice *speechv1.Choice
}

var services = component.View(func(c *state.Ctx) element.Node {
	l, nav := state.Use(c, link.Current), state.Use(c, shell.Current)
	read := useSpeech(c)
	opened, show := state.UseState(c, dialog{})
	choose := link.Do(c, link.Act[pick]{Name: "Choose the service", Done: func(pick, link.Outcome) { read.Reload() }, Call: func(ctx context.Context, conn link.Conn, p pick) (link.Outcome, error) {
		_, err := speechv1connect.NewSpeechServiceClient(conn).Choose(ctx, &speechv1.ChooseRequest{Kind: p.kind, Service: p.name})
		return link.Outcome{}, err
	}})
	remove := link.Do(c, link.Act[pick]{Name: "Remove the program", Done: func(pick, link.Outcome) { read.Reload() },
		Ask: func(p pick) *link.Question {
			return &link.Question{Title: "Remove " + p.name + "?", Text: "The server forgets the program and its settings. When it is in use, the server picks another service by itself.", Yes: "Remove", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, p pick) (link.Outcome, error) {
			_, err := speechv1connect.NewSpeechServiceClient(conn).RemoveProgram(ctx, &speechv1.RemoveProgramRequest{Kind: p.kind, Name: p.name, RequestId: rand.Text()})
			return link.Outcome{}, err
		}})
	open := link.Do(c, link.Act[string]{Name: "Open the page", Call: func(ctx context.Context, _ link.Conn, address string) (link.Outcome, error) {
		return link.Outcome{}, l.Browse(ctx, address)
	}})

	close := func() { show(dialog{}) }
	var form element.Node
	switch at := opened.at; opened.form {
	case "values":
		form = values(valuesProps{at.kind, at.GetName(), opened.choice, close, read.Reload})
	case "key":
		form = key(keyProps{name: at.GetSetup().GetKeys()[0], about: "The key of " + at.GetTitle() + ".", secret: true, close: close, done: read.Reload})
	case "add":
		form = addProgram(programProps{close: close, done: read.Reload})
	case "rename":
		form = changeProgram(programProps{pick{at.kind, at.GetName()}, "", close, read.Reload})
	case "command":
		form = changeProgram(programProps{pick{at.kind, at.GetName()}, "command", close, read.Reload})
	case "recording":
		form = recording(close)
	}
	return component.Col(component.Props{Style: ui.Fill}, ui.Show(read, func(all speech) element.Node {
		return ui.Browse(ui.Browser[provider]{Label: "services", Items: all.providers(), Key: provider.key, Group: func(p provider) string { return group[p.kind] }, Row: provider.row, Detail: provider.detail,
			Page: []ui.Command{ui.Can("Add a program", "n", func() { show(dialog{form: "add"}) }), ui.Can("Transcribe a recording", "t", func() { show(dialog{form: "recording"}) })},
			Commands: func(p provider) []ui.Command {
				use := ui.Do("Use it", "", choose, pick{p.kind, p.GetName()})
				use.Disabled = use.Disabled || p.chosen
				commands := []ui.Command{use}
				for i, choice := range p.GetChoices() {
					hint := ""
					if i == 0 {
						hint = "c"
					}
					commands = append(commands, ui.Can("Change: "+choice.GetTitle(), hint, func() { show(dialog{"values", p, choice}) }))
				}
				if len(p.GetChoices()) > 0 {
					commands = append(commands, ui.Can("All its settings", "i", func() { nav.Setting(p.GetChoices()[0].GetSetting()) }))
				}
				setup := p.GetSetup()
				if len(setup.GetKeys()) > 0 {
					commands = append(commands, ui.Can("Set the key", "p", func() { show(dialog{form: "key", at: p}) }))
				}
				if setup.GetLink() != "" {
					commands = append(commands, ui.Do("Open its help", "g", open, setup.GetLink()))
				}
				if line := p.GetHindrance().GetInstall(); strings.HasPrefix(line, "/") {
					commands = append(commands, ui.Can("Install it", "m", func() { nav.Say(line) }))
				}
				if _, ok := nav.Registry().Target("providers"); ok && setup.GetSignIn() != "" {
					commands = append(commands, ui.Can("Sign in", "s", func() { nav.Open("providers", cmp.Or(setup.GetSignInProvider(), setup.GetSignIn())) }))
				}
				if p.own {
					commands = append(commands, ui.Can("Rename", "e", func() { show(dialog{form: "rename", at: p}) }), ui.Can("Change its command", "d", func() { show(dialog{form: "command", at: p}) }),
						ui.Do("Remove it", "x", remove, pick{p.kind, p.GetName()}))
				}
				return commands
			}})
	}), form)
})

type valuesProps struct {
	kind    speechv1.Kind
	service string
	choice  *speechv1.Choice
	close   func()
	done    func()
}

// values picks one of the values a service offers for a setting of it, such as its voice.
var values = component.New(func(c *state.Ctx, p valuesProps) element.Node {
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*speechv1.ValuesReply, error) {
		return speechv1connect.NewSpeechServiceClient(conn).Values(ctx, &speechv1.ValuesRequest{Kind: p.kind, Service: p.service, Setting: p.choice.GetSetting()})
	}, p.kind, p.service, p.choice.GetSetting())
	save := link.Do(c, link.Act[string]{Name: "Change " + p.choice.GetTitle(), Inline: true, Done: func(string, link.Outcome) { p.done(); p.close() },
		Call: func(ctx context.Context, conn link.Conn, value string) (link.Outcome, error) {
			text, err := icebath.EncodeValue(value)
			if err != nil {
				return link.Outcome{}, err
			}
			saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: p.choice.GetSetting(), Value: text, Consented: link.Consented(ctx)})
			return link.Did(saved.GetNote()), err
		}})
	return ui.Dialog(component.DialogProps{Title: p.choice.GetTitle(), Width: style.Clamp(40, style.Full-6, 76), Open: state.Bind(true, func(bool) { p.close() })},
		component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, ui.Quiet(p.choice.GetAbout(), ui.Prose), ui.Outcome(save), ui.Show(listed, func(all *speechv1.ValuesReply) element.Node {
			if len(all.GetValues()) == 0 {
				return ui.Status(ui.Attention, cmp.Or(all.GetError(), "The service offers no values to pick from. Type one in its settings."))
			}
			var failed element.Node
			if all.GetError() != "" {
				failed = ui.Status(ui.Attention, all.GetError())
			}
			return component.Col(component.Props{MinHeight: style.Zero}, failed, component.List(component.ListProps[*speechv1.Value]{Label: p.choice.GetTitle(), AutoFocus: true, Items: all.GetValues(), MaxHeight: 12, MinHeight: 3,
				ItemKey: (*speechv1.Value).GetValue, ItemText: func(v *speechv1.Value) string { return cmp.Or(v.GetTitle(), v.GetValue()) + " " + v.GetAbout() }, Selected: state.Default(p.choice.GetValue()),
				Filter: component.Filter{Show: len(all.GetValues()) > 12}, OnActivate: func(e component.Entry[*speechv1.Value]) { save.Run(e.Key) },
				Render: func(e component.Entry[*speechv1.Value]) element.Node {
					return component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero}, component.Text(cmp.Or(e.Item.GetTitle(), e.Item.GetValue()), ui.Line, style.Style{MinWidth: 20, FlexShrink: style.Off, MaxWidth: style.Full / 2}),
						ui.Quiet(e.Item.GetAbout(), ui.Line, style.Style{FlexGrow: 1, FlexBasis: style.Zero}))
				}}))
		})))
})

type programProps struct {
	at    pick
	field string // The field to change, empty for the name.
	close func()
	done  func()
}

// added is a program of the person that speaks or listens.
type added struct {
	kind          speechv1.Kind
	name, command string
}

// addProgram adds a command of the person's own as a voice or a recognizer.
var addProgram = component.New(func(c *state.Ctx, p programProps) element.Node {
	add := link.Do(c, link.Act[added]{Name: "Add the program", Inline: true, Done: func(added, link.Outcome) { p.done(); p.close() }, Call: func(ctx context.Context, conn link.Conn, a added) (link.Outcome, error) {
		_, err := speechv1connect.NewSpeechServiceClient(conn).AddProgram(ctx, &speechv1.AddProgramRequest{Kind: a.kind, Name: strings.TrimSpace(a.name), Command: strings.TrimSpace(a.command), RequestId: rand.Text()})
		return link.Outcome{}, err
	}})
	kinds := []component.Choice[speechv1.Kind]{{Item: component.Item{Label: group[speechv1.Kind_KIND_VOICE]}, Value: speechv1.Kind_KIND_VOICE}, {Item: component.Item{Label: group[speechv1.Kind_KIND_RECOGNIZER]}, Value: speechv1.Kind_KIND_RECOGNIZER}}
	return ui.Dialog(component.DialogProps{Title: "Add a program", Width: style.Clamp(40, style.Full-6, 76), Open: state.Bind(true, func(bool) { p.close() })},
		component.Form(component.FormProps[added]{Action: add.Submit, Field: component.Field[added]{Value: state.Default(added{kind: speechv1.Kind_KIND_VOICE})}, Render: func(a state.Binding[added]) element.Node {
			text := func(label, hint string, first bool, at func(*added) *string) element.Node {
				return component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: label, AutoFocus: first}, Hint: hint, Required: true, Value: a.Field(at)}}})
			}
			return component.Col(component.Props{Gap: 1}, text("Name", "", true, func(a *added) *string { return &a.name }),
				ui.Select(component.SelectProps[speechv1.Kind]{Choices: component.Choices[speechv1.Kind]{Options: kinds}, Field: component.Field[speechv1.Kind]{Props: component.Props{Label: "What it does"}, Value: a.Field(func(a *added) *speechv1.Kind { return &a.kind })}}),
				text("Command", "It runs on the server's computer.", false, func(a *added) *string { return &a.command }),
				component.Row(component.Props{}, component.Button(component.ButtonProps{Label: "Add", Submit: true})))
		}}))
})

// changeProgram renames a program of the person, or changes the command it runs.
var changeProgram = component.New(func(c *state.Ctx, p programProps) element.Node {
	setting := icebath.EntryKey(programs[p.at.kind], p.at.name, "command")
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.GetResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: setting})
	}, setting)
	change := link.Do(c, link.Act[string]{Name: "Change the program", Inline: true, Done: func(string, link.Outcome) { p.done(); p.close() }, Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
		request := &speechv1.ChangeProgramRequest{Kind: p.at.kind, Name: p.at.name, RequestId: rand.Text()}
		if p.field == "" {
			request.Rename = strings.TrimSpace(text)
		} else {
			value, err := icebath.EncodeValue(strings.TrimSpace(text))
			if err != nil {
				return link.Outcome{}, err
			}
			request.Field, request.Value = p.field, value
		}
		_, err := speechv1connect.NewSpeechServiceClient(conn).ChangeProgram(ctx, request)
		return link.Outcome{}, err
	}})
	if p.field == "" {
		return ask(entry{title: "Rename " + p.at.name, label: "New name", yes: "Rename", start: p.at.name, send: change.Submit, close: p.close})
	}
	return loaded(now, p.close, func(got *configv1.GetResponse) element.Node {
		return ask(entry{title: "Command of " + p.at.name, label: "Command", yes: "Save", start: icebath.ValueText(got.GetSetting().GetValue()), hint: "It runs on the server's computer.", send: change.Submit, close: p.close})
	})
})

// recording has the recognizer in use write down a recording of this computer, which shows whether it works without a microphone.
var recording = component.New(func(c *state.Ctx, close func()) element.Node {
	hear := link.Do(c, link.Act[string]{Name: "Transcribe a recording", Inline: true, Call: func(ctx context.Context, conn link.Conn, path string) (link.Outcome, error) {
		path = onDisk(path)
		audio, err := os.ReadFile(path)
		if err != nil {
			return link.Outcome{Tone: link.Broke, Said: "The recording cannot be read on this computer.", Detail: err.Error()}, nil
		}
		heard, err := speechv1connect.NewSpeechServiceClient(conn).Transcribe(ctx, &speechv1.TranscribeRequest{Audio: audio, Format: strings.TrimPrefix(filepath.Ext(path), "."), RequestId: rand.Text()})
		by := ""
		if heard.GetProvider() != "" {
			by = "Heard by " + heard.GetProvider() + "."
		}
		switch {
		case err != nil:
			return link.Outcome{}, err
		case !heard.GetSuccess():
			return link.Outcome{Tone: link.Broke, Said: cmp.Or(heard.GetError(), "The recognizer did not say why it failed."), Detail: by}, nil
		case heard.GetNoSpeech() || heard.GetFiltered() || heard.GetText() == "":
			return link.Outcome{Tone: link.Warned, Said: "The recognizer heard no words in it.", Detail: by}, nil
		}
		return link.Outcome{Said: heard.GetText(), Detail: by}, nil
	}})
	return ui.Dialog(component.DialogProps{Title: "Transcribe a recording", Width: style.Clamp(40, style.Full-6, 76), Open: state.Bind(true, func(bool) { close() })},
		component.Form(component.FormProps[string]{Field: component.Field[string]{Value: state.Default("")}, Action: func(ctx context.Context, path string) error {
			_ = hear.Submit(ctx, path) // The outcome shows under the field, good or bad.
			return nil
		}, Render: func(path state.Binding[string]) element.Node {
			var going element.Node
			if hear.Pending() {
				going = component.Spinner(component.SpinnerProps{Label: "Listening to it"})
			}
			return component.Col(component.Props{Gap: 1}, component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: "Recording on this computer", AutoFocus: true}, Hint: "Such as a .wav file", Required: true, Value: path}}}),
				going, ui.Outcome(hear), component.Row(component.Props{}, component.Button(component.ButtonProps{Label: "Transcribe", Submit: true})))
		}}))
})
