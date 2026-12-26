package views

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	speechv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// voiceRecording is the largest recording of this computer the voice view sends to be written down, in bytes.
const voiceRecording = 64 << 20

// voiceServicesProps configure the list of voices, or the list of recognizers.
type voiceServicesProps struct {
	voiceProps
	// kind says which list: the voices that read aloud, or the recognizers that write speech down
	kind speechv1.Kind
}

// voiceServices lists the voices that read aloud, or the services that write speech down, and how ready each is. It chooses, sets
// up, configures and tries them, and adds, edits and removes programs the user wrote.
var voiceServices = m.Component(func(c *m.Ctx, p voiceServicesProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	lease, _ := m.UseStateInit(c, uuid.NewString)
	warm, setWarm := m.UseState(c, false)
	held := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		return func() {
			if !held.Current {
				return
			}
			go core.Call(app, func(ctx context.Context, conn core.Conn) (*speechv1.LeaseReply, error) {
				return speechv1connect.NewSpeechServiceClient(conn).Lease(ctx, &speechv1.LeaseRequest{Profile: p.profile, Lease: lease, Kind: p.kind})
			})
		}
	}, m.OnMount)

	speaking := p.kind == speechv1.Kind_KIND_VOICE
	reply := p.services.Value
	services, chosen, automatic, section := reply.GetRecognizers(), reply.GetRecognizer(), reply.GetAutomatic(), "stt"
	hindrance, enabled := p.reply.Value.GetRecognition().GetHindrance(), p.reply.Value.GetRecognition().GetEnabled()
	if speaking {
		services, chosen, automatic, section = reply.GetVoices(), reply.GetVoice(), reply.GetSpeaking(), "tts"
		hindrance, enabled = p.reply.Value.GetSpeaking().GetHindrance(), true
	}
	services = slices.Clone(services)
	slices.SortStableFunc(services, func(a, b *speechv1.Service) int { return cmp.Compare(voiceServiceRank(a), voiceServiceRank(b)) })
	done := p.reload

	actions := []kit.Action{
		{Key: "A", Title: w.T("automatic"), Off: off(chosen == "", w.T("icebath already picks the first service that is ready.")), Run: func() {
			run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
				_, err := speechv1connect.NewSpeechServiceClient(conn).Choose(ctx, &speechv1.ChooseRequest{Profile: p.profile, Kind: p.kind})
				return err
			}, done)
		}},
		{Key: "t", Title: w.T("try"), Off: off(hindrance != nil, hindrance.GetCause()), Run: func() {
			if speaking {
				voiceAskRead(nav, w, p.profile)
				return
			}
			nav.Ask(func(close func()) m.Node {
				return voiceDictation(voiceDictationProps{profile: p.profile, close: close})
			})
		}},
	}
	if !speaking {
		actions = append(actions,
			kit.Action{Key: "f", Title: w.T("transcribe a file"), Off: off(hindrance != nil, hindrance.GetCause()),
				Run: func() { voiceAskFile(nav, app, w, p.profile) }},
			kit.Action{Key: "space", Title: voiceIf(enabled, w.T("turn off")) + voiceIf(!enabled, w.T("turn on")), Run: func() {
				run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
					said, err := voiceSet(ctx, conn, p.profile, voiceSTTEnabled, !enabled)
					voiceSaid(app, said)
					return err
				}, done)
			}},
		)
	}
	warmTitle := w.T("warm up")
	if warm {
		warmTitle = w.T("release")
	}
	actions = append(actions,
		kit.Action{Key: "w", Title: warmTitle, Run: func() {
			active := !warm
			run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
				answer, err := speechv1connect.NewSpeechServiceClient(conn).Lease(ctx, &speechv1.LeaseRequest{Profile: p.profile, Lease: lease, Active: active,
					Kind: p.kind})
				if err != nil {
					return err
				}
				held.Current = answer.GetActive()
				setWarm(answer.GetActive())
				switch {
				case !active:
				case answer.GetError() != "":
					app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Voice"), Text: answer.GetError()})
				case answer.GetWarmed():
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Voice"), Text: w.T("%s is ready, with no cold start, after %s.",
						cmp.Or(answer.GetProvider(), w.T("The service")), kit.Took(time.Duration(answer.GetElapsedMs())*time.Millisecond))})
				}
				return nil
			})
		}},
		kit.Action{Key: "n", Title: w.T("add program"), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return voiceProgramAdd(voiceProgramProps{profile: p.profile, kind: p.kind, done: done, close: close})
			})
		}},
	)
	page := p.frame(w, nav, section, run.Busy, actions...)
	if !p.services.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: p.services.Problem == "", Problem: p.services.Problem}))
	}
	title, about := w.T("No voices"), w.T("A voice reads the agent's replies aloud. Add a program you wrote, or set up a service in the settings.")
	if !speaking {
		title, about = w.T("No speech services"), w.T("A speech service transcribes what you say. Add a program you wrote, or set up a service in the settings.")
	}

	return kit.Browse(kit.BrowseProps[*speechv1.Service]{
		Page:   page,
		ID:     "voice-" + section,
		Items:  services,
		Choose: cmp.Or(chosen, automatic),
		Empty: kit.EmptyProps{Title: title, About: about, Action: &kit.Action{Title: w.T("Add a program"), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return voiceProgramAdd(voiceProgramProps{profile: p.profile, kind: p.kind, done: done, close: close})
			})
		}}},
		Row: func(service *speechv1.Service) kit.Row {
			row := kit.Row{Key: service.GetName(), Title: kit.OneLine(cmp.Or(service.GetTitle(), service.GetName())), Note: service.GetState(),
				Tone: voiceStateTone(service.GetReady(), service.GetInUse()), Group: voiceServiceGroup(w, service),
				Find: service.GetName() + " " + service.GetAbout()}
			switch {
			case service.GetInUse():
				row.Badge = w.T("in use")
			case service.GetName() == chosen:
				row.Badge = w.T("chosen")
			case service.GetProgram():
				row.Badge = w.T("your program")
			}
			// The server's state may say the badge's words already, and then the row says them once.
			if strings.EqualFold(row.Badge, row.Note) {
				row.Badge = ""
			}
			return row
		},
		Detail: func(service *speechv1.Service) m.Node {
			return voiceServiceDetail(voiceServiceDetailProps{service: service, chosen: chosen})
		},
		Actions: func(service *speechv1.Service) []kit.Action {
			name, title := service.GetName(), kit.OneLine(cmp.Or(service.GetTitle(), service.GetName()))
			fix := voiceFix(voiceFixProps{nav: nav, app: app, w: w, run: run, copy: clip.Copy, profile: p.profile, kind: p.kind, title: title,
				section: service.GetSection(), setup: service.GetSetup(), hindrance: service.GetHindrance(), done: done})
			// A service that is not ready needs its fix before anything else, so that is what enter does there.
			use := kit.Action{Key: "enter", Title: w.T("use"), Main: true, Off: off(name == chosen, w.T("This service is chosen already.")), Run: func() {
				run.Do(w.T("Voice"), func(ctx context.Context, conn core.Conn) error {
					_, err := speechv1connect.NewSpeechServiceClient(conn).Choose(ctx, &speechv1.ChooseRequest{Profile: p.profile, Kind: p.kind,
						Service: name})
					return err
				}, done)
			}}
			fix.Quiet = fix.Off != ""
			first := []kit.Action{use}
			if fix.Run != nil {
				if service.GetHindrance() != nil && fix.Off == "" {
					// The fix keeps its own key beside enter, such as a for signing in.
					fix.Key, fix.Also, fix.Main = "enter", []string{fix.Key}, true
					use.Key, use.Main, use.Quiet = "", false, true
					first = []kit.Action{fix, use}
				} else {
					first = []kit.Action{use, fix}
				}
			}
			acts := append(first,
				kit.Action{Key: "v", Title: w.T("options"), Quiet: len(service.GetChoices()) == 0,
					Off: off(len(service.GetChoices()) == 0, w.T("This service has no options to pick from.")), Run: func() {
						voiceAskChoice(nav, w, p.profile, p.kind, service, done)
					}},
				kit.Action{Key: "o", Title: w.T("website"), Quiet: service.GetSetup().GetLink() == "",
					Off: off(service.GetSetup().GetLink() == "", w.T("This service does not give a website.")),
					Run: func() { nav.Link(service.GetSetup().GetLink()) }},
				kit.Action{Title: w.T("service settings"), Quiet: service.GetSection() == "",
					Off: off(service.GetSection() == "", w.T("This service has no settings section.")),
					Run: func() { nav.Setting(service.GetSection()) }},
			)
			if service.GetProgram() {
				acts = append(acts,
					kit.Action{Key: "e", Title: w.T("edit"), Off: off(len(service.GetFields()) == 0, w.T("This program has nothing to edit.")), Run: func() {
						nav.Ask(func(close func()) m.Node {
							return voiceProgramEdit(voiceProgramProps{profile: p.profile, kind: p.kind, service: service, done: done, close: close})
						})
					}},
					kit.Action{Key: "r", Title: w.T("rename"), Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", title), Value: name, Action: w.T("Rename"), Close: close,
								Submit: func(ctx context.Context, to string) error {
									_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.ProgramReply, error) {
										return speechv1connect.NewSpeechServiceClient(conn).ChangeProgram(ctx, &speechv1.ChangeProgramRequest{Profile: p.profile,
											Kind: p.kind, Name: name, Rename: strings.TrimSpace(to), RequestId: uuid.NewString()})
									})
									if err == nil {
										done()
									}
									return err
								}})
						})
					}},
					kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", title), Danger: true, Action: w.T("Remove"), Close: close,
								About: w.T("The program leaves the profile's settings. When it is chosen, icebath picks the first ready service again."),
								Run: func(ctx context.Context) error {
									_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.ProgramReply, error) {
										return speechv1connect.NewSpeechServiceClient(conn).RemoveProgram(ctx, &speechv1.RemoveProgramRequest{Profile: p.profile,
											Kind: p.kind, Name: name, RequestId: uuid.NewString()})
									})
									if err == nil {
										done()
									}
									return err
								}})
						})
					}},
				)
			}
			return acts
		},
	})
})

// voiceServiceRank orders speech services: the one in use, the ready ones, then the ones that need setup.
func voiceServiceRank(service *speechv1.Service) int {
	switch {
	case service.GetInUse():
		return 0
	case service.GetReady():
		return 1
	}
	return 2
}

// voiceServiceGroup returns a speech service's group heading.
func voiceServiceGroup(w *lang.Language, service *speechv1.Service) string {
	if service.GetReady() || service.GetInUse() {
		return w.T("Ready")
	}
	return w.T("Needs setup")
}

// voiceServiceDetailProps configure a speech service's detail.
type voiceServiceDetailProps struct {
	// service is the service, and chosen the service the settings name
	service *speechv1.Service
	chosen  string
}

// voiceServiceDetail draws what a speech service is, how ready it is, what it needs, its options, and the fields in a program the
// user wrote.
var voiceServiceDetail = m.Component(func(c *m.Ctx, p voiceServiceDetailProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	service := p.service
	setup := service.GetSetup()
	runs := w.T("Online")
	if service.GetLocal() {
		runs = w.T("On the server's computer")
	}
	var keys []string
	for _, key := range setup.GetKeys() {
		if slices.Contains(setup.GetSet(), key) {
			keys = append(keys, w.T("%s, set", key))
		} else {
			keys = append(keys, w.T("%s, not set", key))
		}
	}
	extra := setup.GetExtra()
	switch {
	case extra == "":
	case setup.GetUnsupported() != "":
		extra = w.T("%s, which cannot run here. %s", extra, setup.GetUnsupported())
	case setup.GetInstalled():
		extra = w.T("%s, installed", extra)
	default:
		extra = w.T("%s, not installed", extra)
	}
	var absent []string
	for _, program := range setup.GetAbsent() {
		absent = append(absent, strings.TrimSpace(program.GetName()+": "+program.GetInstall()))
	}
	facts := []kit.Fact{
		{Name: w.T("State"), Value: service.GetState(), Tone: voiceStateTone(service.GetReady(), service.GetInUse())},
		{Name: w.T("Held back by"), Value: service.GetHindrance().GetCause(), Tone: core.ToneWarn},
		{Name: w.T("Missing"), Value: service.GetMissing(), Tone: core.ToneWarn},
		{Name: w.As("verb", "Runs"), Value: runs},
		{Name: w.T("Chosen"), Value: llamacppYes(w, service.GetName() == p.chosen)},
		{Name: w.T("Cost"), Value: setup.GetBadge()},
		{Name: w.As("credential", "Keys"), Value: w.List(keys...)},
		{Name: w.T("Signs in with"), Value: setup.GetSignIn()},
		{Name: w.T("Python packages"), Value: extra},
		{Name: w.T("Programs it needs"), Value: w.List(setup.GetPrograms()...)},
		{Name: w.T("Website"), Value: setup.GetLink(), Code: true},
		{Name: w.T("Service"), Value: service.GetName(), Code: true},
	}
	var options []kit.Fact
	for _, choice := range service.GetChoices() {
		options = append(options, kit.Fact{Name: kit.OneLine(cmp.Or(choice.GetTitle(), choice.GetSetting())), Value: cmp.Or(choice.GetValue(), w.T("default"))})
	}
	var fields []kit.Fact
	for _, field := range service.GetFields() {
		value := field.GetShown()
		if field.GetSecret() && field.GetValue() != "" {
			value = w.As("state", "set")
		}
		fields = append(fields, kit.Fact{Name: kit.OneLine(cmp.Or(field.GetTitle(), field.GetKey())), Value: value, Code: true})
	}
	// The detail's sheets share one name column, so their values start in one column.
	width := kit.FactsWidth(facts, options, fields)
	nodes := []m.Node{
		kit.Heading(th, kit.OneLine(cmp.Or(service.GetTitle(), service.GetName())), service.GetAbout()),
		kit.FactsWide(facts, width),
	}
	if part := kit.Part(th, w.T("Programs to install on the server's computer"), kit.Items(th, core.ToneWarn, absent...)); part != nil {
		nodes = append(nodes, part)
	}
	if len(options) > 0 {
		nodes = append(nodes, kit.Part(th, w.T("Options"), kit.FactsWide(options, width)))
	}
	if len(fields) > 0 {
		nodes = append(nodes, kit.Part(th, w.T("Program"), kit.FactsWide(fields, width)))
	}
	if part := kit.Part(th, w.T("More settings"), kit.Items(th, core.ToneInfo, service.GetSettings()...)); part != nil {
		nodes = append(nodes, part)
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
})

// voiceAskChoice asks which speech service option to change when the service has several, then shows that option's values.
func voiceAskChoice(nav kit.Nav, w *lang.Language, profile string, kind speechv1.Kind, service *speechv1.Service, done func()) {
	choices := service.GetChoices()
	if len(choices) == 1 {
		voiceAskValue(nav, profile, kind, service, choices[0], done)
		return
	}
	nav.Ask(func(close func()) m.Node {
		options := make([]kit.Option, 0, len(choices))
		for _, choice := range choices {
			options = append(options, kit.Option{Value: choice.GetSetting(), Title: kit.OneLine(cmp.Or(choice.GetTitle(), choice.GetSetting())),
				About: kit.OneLine(choice.GetAbout()), Badge: kit.OneLine(choice.GetValue())})
		}
		return kit.Pick(kit.PickProps{Title: w.T("%s options", kit.OneLine(cmp.Or(service.GetTitle(), service.GetName()))), Options: options, Close: close,
			Submit: func(_ context.Context, setting string) error {
				for _, choice := range choices {
					if choice.GetSetting() == setting {
						voiceAskValue(nav, profile, kind, service, choice, done)
					}
				}
				return nil
			}})
	})
}

// voiceAskValue shows the values a speech service option takes.
func voiceAskValue(nav kit.Nav, profile string, kind speechv1.Kind, service *speechv1.Service, choice *speechv1.Choice, done func()) {
	nav.Ask(func(close func()) m.Node {
		return voiceValues(voiceValuesProps{profile: profile, kind: kind, service: service.GetName(), choice: choice, done: done, close: close})
	})
}

// voiceValuesProps configure the picker for one option's value.
type voiceValuesProps struct {
	// profile is the profile to change the setting in, empty to change the window's profile
	profile string
	// kind and service point at the speech service, and choice is its option
	kind    speechv1.Kind
	service string
	choice  *speechv1.Choice
	// done hears that the value changed, and close closes the picker
	done, close func()
}

// voiceValues lists the values a speech service's option takes, in the service's order, and saves the value the user picks or types.
var voiceValues = m.Component(func(c *m.Ctx, p voiceValuesProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*speechv1.ValuesReply, error) {
		return speechv1connect.NewSpeechServiceClient(conn).Values(ctx, &speechv1.ValuesRequest{Profile: p.profile, Kind: p.kind, Service: p.service,
			Setting: p.choice.GetSetting()})
	}, nil)
	options := make([]kit.Option, 0, len(listed.Value.GetValues()))
	for _, value := range listed.Value.GetValues() {
		options = append(options, kit.Option{Value: value.GetValue(), Title: kit.OneLine(cmp.Or(value.GetTitle(), value.GetValue())),
			About: kit.OneLine(value.GetAbout())})
	}
	problem := cmp.Or(listed.Problem, listed.Value.GetError())
	if problem == "" && listed.Ready && len(options) == 0 {
		problem = w.T("The service does not list values for this option. Type a value to use it.")
	}
	return kit.Pick(kit.PickProps{
		Title: kit.OneLine(cmp.Or(p.choice.GetTitle(), p.choice.GetSetting())), Options: options, Current: p.choice.GetValue(), Custom: true,
		Loading: !listed.Ready && listed.Problem == "", Problem: problem, Close: p.close,
		Submit: func(ctx context.Context, value string) error {
			said, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) {
				return voiceSet(ctx, conn, p.profile, p.choice.GetSetting(), value)
			})
			if err == nil {
				voiceSaid(app, said)
				p.done()
			}
			return err
		},
	})
})

// voiceProgramProps configure the forms for a speech program the user wrote.
type voiceProgramProps struct {
	// profile is the program's profile, empty when the program belongs to the window's profile
	profile string
	// kind says whether the program reads aloud or writes speech down, and service is the program, nil when the form adds a program
	kind    speechv1.Kind
	service *speechv1.Service
	// done hears that the program changed, and close closes the form
	done, close func()
}

// voiceProgramAdd asks for a program's name and command, for a program the user wrote that reads aloud or writes speech down, and
// adds the program.
var voiceProgramAdd = m.Component(func(c *m.Ctx, p voiceProgramProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	// The command has to point at the files icebath gives it, so the form says which files and shows a command that does so.
	title, about := w.T("New voice program"), w.T("A program you wrote that reads text aloud, run as a shell command on the server's computer.")
	hint := w.T("my-tts --in {text_path} --out {output_path}")
	help := w.T("It reads the text from {text_path} and writes the sound to {output_path}. It may also use {format}, {voice}, {model} and {speed}. " +
		"icebath checks that the command runs before it adds the program.")
	if p.kind == speechv1.Kind_KIND_RECOGNIZER {
		title, about = w.T("New speech program"), w.T("A program you wrote that transcribes speech, run as a shell command on the server's computer.")
		hint = w.T("my-stt {input_path}")
		help = w.T("It reads the recording at {input_path} and prints the words, or writes them to {output_path}. It may also use {output_dir}, " +
			"{format}, {language} and {model}. icebath checks that the command runs before it adds the program.")
	}
	return kit.Form(kit.FormProps{
		Title: title, About: about, Action: w.T("Add"), Close: p.close,
		Fields: []kit.Field{
			{Key: "name", Label: w.T("Name"), Hint: w.T("my-program"), Needed: true, Help: w.T("The program's name in the list of services.")},
			{Key: "command", Label: w.T("Command"), Hint: hint, Needed: true, Help: help},
		},
		Submit: func(ctx context.Context, values map[string]string) error {
			_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.ProgramReply, error) {
				return speechv1connect.NewSpeechServiceClient(conn).AddProgram(ctx, &speechv1.AddProgramRequest{Profile: p.profile, Kind: p.kind,
					Name: strings.TrimSpace(values["name"]), Command: strings.TrimSpace(values["command"]), RequestId: uuid.NewString()})
			})
			if err == nil {
				p.done()
			}
			return err
		},
	})
})

// voiceProgramEdit asks for the fields in a program the user wrote, and saves the fields the user changed.
var voiceProgramEdit = m.Component(func(c *m.Ctx, p voiceProgramProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	settings := p.service.GetFields()
	fields := make([]kit.Field, 0, len(settings))
	first := map[string]string{}
	for _, setting := range settings {
		key := voiceFieldName(setting)
		field := kit.Field{Key: key, Label: kit.OneLine(cmp.Or(setting.GetTitle(), key)), Help: setting.GetDescription(), Value: voiceFieldText(setting)}
		switch {
		case setting.GetSecret():
			field.Kind, field.Value, field.Hint = kit.FieldSecret, "", w.T("Leave blank to keep it")
		case setting.GetKind() == configv1.Kind_KIND_TOGGLE:
			field.Kind = kit.FieldToggle
		}
		first[key] = field.Value
		fields = append(fields, field)
	}
	return kit.Form(kit.FormProps{
		Title: w.T("Edit %s", kit.OneLine(cmp.Or(p.service.GetTitle(), p.service.GetName()))), Action: w.T("Save"), Close: p.close, Fields: fields,
		Submit: func(ctx context.Context, values map[string]string) error {
			for _, setting := range settings {
				key := voiceFieldName(setting)
				typed := values[key]
				if typed == first[key] || setting.GetSecret() && typed == "" {
					continue
				}
				value, err := voiceFieldValue(setting, typed)
				if err != nil {
					return err
				}
				_, err = core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.ProgramReply, error) {
					return speechv1connect.NewSpeechServiceClient(conn).ChangeProgram(ctx, &speechv1.ChangeProgramRequest{Profile: p.profile, Kind: p.kind,
						Name: p.service.GetName(), Field: key, Value: value, RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
			}
			p.done()
			return nil
		},
	})
})

// voiceFieldName returns the name of a program's field: the last segment of its key.
func voiceFieldName(setting *configv1.Setting) string {
	segments := icebath.KeySegments(setting.GetKey())
	if len(segments) == 0 {
		return setting.GetKey()
	}
	return segments[len(segments)-1]
}

// voiceFieldText returns the text the user edits for a program field: the plain text for a single value, and the raw value for a list
// or a mapping.
func voiceFieldText(setting *configv1.Setting) string {
	switch setting.GetKind() {
	case configv1.Kind_KIND_LIST, configv1.Kind_KIND_TABLE:
		return setting.GetValue()
	}
	return icebath.ValueText(setting.GetValue())
}

// voiceFieldValue writes what the user typed into a program field in the setting value grammar: text quoted, and a number, a
// duration, a toggle, a list or a mapping as typed. A blank text resets the field.
func voiceFieldValue(setting *configv1.Setting, typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return icebath.ResetValue, nil
	}
	switch setting.GetKind() {
	case configv1.Kind_KIND_NUMBER, configv1.Kind_KIND_DURATION, configv1.Kind_KIND_TOGGLE, configv1.Kind_KIND_LIST, configv1.Kind_KIND_TABLE:
		return typed, nil
	}
	return icebath.EncodeValue(typed)
}

// voiceAskRead asks for a text and reads it aloud with the profile's voice on this computer's speaker.
func voiceAskRead(nav kit.Nav, w *lang.Language, profile string) {
	nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Try the voice"), Value: w.T("Hello. This is how replies sound when they are read aloud."),
			Action: w.As("verb", "Read aloud"), Close: close,
			About: w.T("The profile's voice reads the text on this computer's speaker."),
			Submit: func(_ context.Context, text string) error {
				if strings.TrimSpace(text) == "" {
					return errors.New(w.T("Type something to read first."))
				}
				nav.Ask(func(close func()) m.Node {
					return voiceRead(voiceReadProps{profile: profile, text: text, close: close})
				})
				return nil
			}})
	})
}

// voiceReadProps configure the dialog that reads a text aloud.
type voiceReadProps struct {
	// profile is the profile with the voice that reads, empty to use the window's profile
	profile string
	// text is what it reads
	text string
	// close closes the dialog, which stops the reading
	close func()
}

// voiceRead reads a text aloud on this computer's speaker while the server synthesizes the speech, and says how the reading went.
// Closing the dialog stops the reading.
var voiceRead = m.Component(func(c *m.Ctx, p voiceReadProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	devices := m.UseStoreSelect(c, app.Prefs, voiceChosen)
	state, setState := m.UseState(c, 0)
	problem, setProblem := m.UseState(c, "")
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			client := app.Client()
			if client == nil {
				setProblem(app.Say(core.ErrOffline))
				setState(3)
				return
			}
			speech, err := client.ReadAloud(ctx, p.text, icebath.SpeechOptions{Profile: p.profile, Session: app.Shown.Get().ID,
				Speaker: devices.speaker})
			if err != nil {
				if ctx.Err() == nil {
					setProblem(app.Say(err))
					setState(3)
				}
				return
			}
			setState(1)
			<-speech.Done()
			if ctx.Err() != nil {
				return
			}
			if err := speech.Err(); err != nil {
				setProblem(app.Say(err))
				setState(3)
				return
			}
			setState(2)
		}()
		return cancel
	}, m.OnMount)
	words := []string{w.T("Asking the server to speak"), w.T("Reading aloud"), w.T("Read to the end"), w.T("The reading stopped")}
	ink := th.FGSecondary
	switch state {
	case 2:
		ink = th.Success
	case 3:
		ink = th.Error
	}
	rows := []m.Node{kit.Quiet(th, p.text), m.Text(words[state], m.NewStyle().FGColor(ink))}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	label := w.T("Stop")
	if state >= 2 {
		label = w.T("Close")
	}
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Try the voice"), Width: kit.DialogWidth(win.W, 64), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "voice-read-close", Label: label, Variant: m.ButtonSolid, Compact: true, AutoFocus: true, OnClick: p.close})),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// voiceDictationProps configure the dialog that transcribes what the user says.
type voiceDictationProps struct {
	// profile is the profile with the speech service that transcribes speech, empty to use the window's profile
	profile string
	// close closes the dialog, which drops the dictation
	close func()
}

// voiceDictation hears this computer's microphone and shows what the server transcribes while the user talks, then the final words.
var voiceDictation = m.Component(func(c *m.Ctx, p voiceDictationProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	clip := m.UseClipboard(c)
	devices := m.UseStoreSelect(c, app.Prefs, voiceChosen)
	state, setState := m.UseState(c, 0)
	heard, setHeard := m.UseState(c, "")
	final, setFinal := m.UseState(c, (*speechv1.Transcript)(nil))
	problem, setProblem := m.UseState(c, "")
	dictation := m.UseRef(c, (*icebath.Dictation)(nil))
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		go func() {
			client := app.Client()
			if client == nil {
				setProblem(app.Say(core.ErrOffline))
				setState(3)
				return
			}
			started, err := client.Dictate(ctx, icebath.DictationOptions{Profile: p.profile, Session: app.Shown.Get().ID, Microphone: devices.microphone,
				Endpoint: true, Events: func(event *speechv1.Heard) {
					switch {
					case event.GetPartial() != "":
						setHeard(event.GetPartial())
					case event.GetEnded():
						setState(2)
					case event.GetFinal() != nil:
						setFinal(event.GetFinal())
					}
				}})
			if err != nil {
				if ctx.Err() == nil {
					setProblem(app.Say(err))
					setState(3)
				}
				return
			}
			dictation.Current = started
			setState(1)
			<-started.Done()
			if ctx.Err() != nil {
				return
			}
			if started.Transcript() == nil && started.Err() != nil {
				setProblem(app.Say(started.Err()))
				setState(3)
				return
			}
			setState(4)
		}()
		return cancel
	}, m.OnMount)
	words := []string{w.T("Opening the microphone"), w.T("Listening. Talk, then pause or press Done."), w.T("Transcribing"),
		w.T("The dictation stopped"), w.T("Transcribed")}
	rows := []m.Node{m.Text(words[state], m.NewStyle().FGColor(th.FGSecondary))}
	text := heard
	if final != nil {
		text = final.GetText()
	}
	if text != "" {
		rows = append(rows, m.Text(kit.Clean(text), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapWord)))
	}
	if final != nil {
		var notes []string
		if final.GetNoSpeech() {
			notes = append(notes, w.T("No speech was heard."))
		}
		if final.GetFiltered() {
			notes = append(notes, w.T("The words sounded like silence the recognizer made up, so icebath dropped them."))
		}
		if final.GetStopPhrase() {
			notes = append(notes, w.T("That is a stop phrase, which ends voice mode."))
		}
		if final.GetEcho() {
			notes = append(notes, w.T("That was the speaker's own echo, so it was dropped."))
		}
		if final.GetInstall() != nil {
			notes = append(notes, w.T("You declined to install %s, which the service needs.", final.GetInstall().GetProgram()))
		}
		rows = append(rows, kit.Facts([]kit.Fact{
			{Name: w.T("Transcribed by"), Value: final.GetProvider()},
			{Name: w.T("Pieces"), Value: voiceIf(final.GetSegments() > 1, w.Number(final.GetSegments()))},
			{Name: w.T("Failed"), Value: final.GetError(), Tone: core.ToneError},
		}))
		if items := kit.Items(th, core.ToneInfo, notes...); items != nil {
			rows = append(rows, items)
		}
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	footer := []m.Node{m.Spacer()}
	if state == 1 {
		footer = append(footer, m.Button(m.ButtonProps{ID: "voice-dictate-end", Label: w.As("button", "Done"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true,
			OnClick: func() {
				if d := dictation.Current; d != nil {
					go d.End()
				}
			}}))
	}
	if final.GetText() != "" {
		footer = append(footer, m.Button(m.ButtonProps{ID: "voice-dictate-copy", Label: w.T("Copy"), Variant: m.ButtonFlat, Compact: true,
			OnClick: func() { clip.Copy(final.GetText()) }}))
	}
	footer = append(footer, m.Button(m.ButtonProps{ID: "voice-dictate-close", Label: w.T("Close"), Variant: m.ButtonFlat, Compact: true,
		AutoFocus: state != 1, OnClick: p.close}))
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Test transcription"), Width: kit.DialogWidth(win.W, 72), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, footer...),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})

// voiceAskFile asks for a recording on this computer, sends it to be transcribed, and shows the words.
func voiceAskFile(nav kit.Nav, app *core.App, w *lang.Language, profile string) {
	nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Transcribe a recording"), Hint: "~/recording.wav", Action: w.T("Transcribe"), Close: close,
			About: w.T("A recording on this computer, such as a WAV, MP3 or M4A file. The profile's speech service transcribes it."),
			Submit: func(ctx context.Context, typed string) error {
				path := strings.TrimSpace(typed)
				if rest, ok := strings.CutPrefix(path, "~"); ok {
					if home, err := os.UserHomeDir(); err == nil {
						path = filepath.Join(home, rest)
					}
				}
				info, err := os.Stat(path)
				switch {
				case path == "":
					return errors.New(w.T("Type a recording's path."))
				case err != nil:
					return errors.New(w.T("This computer has no file at %s.", path))
				case info.IsDir():
					return errors.New(w.T("%s is a folder. Type a recording's path.", path))
				case info.Size() > voiceRecording:
					return errors.New(w.T("The recording is larger than %s.", w.Size(voiceRecording)))
				}
				audio, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*speechv1.Transcript, error) {
					return speechv1connect.NewSpeechServiceClient(conn).Transcribe(ctx, &speechv1.TranscribeRequest{Profile: profile, Audio: audio,
						Format: strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), "."), Session: app.Shown.Get().ID, RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				if !answer.GetSuccess() {
					return errors.New(cmp.Or(answer.GetError(), w.T("No speech service transcribed the recording.")))
				}
				text := answer.GetText()
				if answer.GetNoSpeech() || strings.TrimSpace(text) == "" {
					text = w.T("The recording has no speech in it.")
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("What %s says", filepath.Base(path)), Text: text, Close: close})
				})
				return nil
			}})
	})
}
