package voice

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// servicesProps are the props of servicesTab.
type servicesProps struct {
	desk desk
	rig  *rig
	part string
}

// useServices fetches the speech, transcription and live voice services, and the wake-word engines.
func useServices(c *state.Ctx, d desk, deps ...any) kit.Query[*speechv1.ServicesReply] {
	return kit.UseQuery(c, func(ctx context.Context) (*speechv1.ServicesReply, error) {
		return d.speech().Services(ctx, &speechv1.ServicesRequest{Profile: d.profile})
	}, append(deps, d.profile)...)
}

// servicesTab shows the speech, transcription and live voice services.
var servicesTab = component.New(func(c *state.Ctx, props servicesProps) element.Node {
	d := props.desk
	changes := useChanges(c, d)
	listed := useServices(c, d, changes)
	voice := useVoice(c, d, changes)
	reload := func() {
		listed.Reload()
		voice.Reload()
	}
	return kit.Load(listed, func(r *speechv1.ServicesReply) element.Node {
		part := func(kind speechv1.Kind) element.Node {
			return kindTab(kindProps{desk: d, rig: props.rig, kind: kind, listed: r, voice: voice.Value, reload: reload})
		}
		return kit.Tabs(props.part,
			kit.Tab{ID: partVoices, Label: kit.T("Speak"), Content: part(speechv1.Kind_KIND_VOICE)},
			kit.Tab{ID: partRecognizers, Label: kit.T("Transcribe"), Content: part(speechv1.Kind_KIND_RECOGNIZER)},
			kit.Tab{ID: partLive, Label: kit.T("Live voice"), Content: part(speechv1.Kind_KIND_TALKER)},
		)
	})
})

// kindProps are the props of kindTab.
type kindProps struct {
	desk   desk
	rig    *rig
	kind   speechv1.Kind
	listed *speechv1.ServicesReply
	voice  *speechv1.VoiceReply
	reload func()
}

// of returns the services for a kind, the profile's choice, and the automatic choice.
func of(r *speechv1.ServicesReply, kind speechv1.Kind) (services []*speechv1.Service, chosen, automatic string) {
	switch kind {
	case speechv1.Kind_KIND_VOICE:
		return r.GetVoices(), r.GetVoice(), r.GetSpeaking()
	case speechv1.Kind_KIND_RECOGNIZER:
		return r.GetRecognizers(), r.GetRecognizer(), r.GetAutomatic()
	}
	return r.GetTalkers(), r.GetTalker(), r.GetTalking()
}

// kindTab lists the services for one kind and shows the profile's choice.
var kindTab = component.New(func(c *state.Ctx, props kindProps) element.Node {
	d, r, kind := props.desk, props.rig, props.kind
	warm := state.Use(c, r.warm)[kind]
	services, chosen, automatic := of(props.listed, kind)
	title := func(name string) string {
		for _, s := range services {
			if s.GetName() == name {
				return s.GetTitle()
			}
		}
		return name
	}
	picked := kit.T("Automatic picks the first service that is ready, but no service is ready yet.")
	switch {
	case chosen != "":
		picked = kit.T("You chose %s.", title(chosen))
	case automatic != "":
		picked = kit.T("Automatic picks %s.", title(automatic))
	}
	load := kit.T("Load ahead of time")
	if warm {
		load = kit.T("Allow unloading")
	}
	program := kind != speechv1.Kind_KIND_TALKER
	actions := []kit.Action{
		{Label: kit.T("Use automatic"), Key: "u", Disabled: chosen == "",
			Run: func(ctx context.Context) error { return d.choose(ctx, kind, "", props.reload) }},
		{Label: kit.T("Add a program"), Key: "n", Hidden: !program, Do: func() { d.addProgram(kind, props.reload) }},
		{Label: load, Key: "l", Run: func(ctx context.Context) error { return r.lease(ctx, d, kind, !warm) }},
	}
	section := "tts"
	switch kind {
	case speechv1.Kind_KIND_RECOGNIZER:
		section = "stt"
		if props.voice != nil {
			actions = append(actions, d.flip(kit.T("Turn transcription on"), kit.T("Turn transcription off"), "o", keyHear,
				props.voice.GetRecognition().GetEnabled()))
		}
	case speechv1.Kind_KIND_TALKER:
		section = "voice.live"
		if props.voice != nil {
			next, label := "live", kit.T("Run voice chats with a live voice")
			if props.voice.GetMode().GetChatMode() == "live" {
				next, label = "chained", kit.T("Run voice chats step by step")
			}
			actions = append(actions, kit.Action{Label: label, Key: "o", Run: func(ctx context.Context) error { return d.set(ctx, label, keyChatMode, next) }})
		}
		actions = append(actions, kit.Action{Label: kit.T("Answer a WebRTC offer"), Key: "c", Do: d.converse})
	}
	if program {
		actions = append(actions, kit.Action{Label: kit.T("Direct use"), Key: "i", Do: func() {
			d.env.Push(kit.T("Direct use of the services"), routesPage(d))
		}})
	}
	actions = append(actions, d.settings(section), kit.Action{Label: kit.T("Reload"), Key: "r", Do: props.reload})

	var standing element.Node
	if kind == speechv1.Kind_KIND_TALKER {
		standing = talkStanding(d)
	}
	return stack(toolbar(actions), kit.Quiet(picked), standing,
		kit.Table(kit.TableProps[*speechv1.Service]{
			Label: kindWords(kind), Items: services, Key: (*speechv1.Service).GetName, Filter: len(services) > 12,
			Empty: kit.T("There are no services to show."),
			Columns: []kit.Column[*speechv1.Service]{
				{Title: kit.T("Service"), Width: 22, Text: (*speechv1.Service).GetTitle},
				{Title: kit.T("State"), Width: 18, Text: (*speechv1.Service).GetState, Tone: serviceTone},
				{Title: kit.T("Runs"), Width: 13, Text: serviceKind},
				{Title: kit.T("About"), Width: style.Fr(1), Quiet: true, Text: (*speechv1.Service).GetAbout},
			},
			OnOpen: func(s *speechv1.Service) {
				d.env.Push(s.GetTitle(), servicePage(servicePageProps{desk: d, kind: kind, name: s.GetName()}))
			},
			Actions: func(s *speechv1.Service) []kit.Action { return d.serviceActions(kind, s, chosen, props.reload, nil) },
		}))
})

// kindWords returns the heading for a service kind.
func kindWords(kind speechv1.Kind) string {
	switch kind {
	case speechv1.Kind_KIND_VOICE:
		return kit.T("Speech services")
	case speechv1.Kind_KIND_RECOGNIZER:
		return kit.T("Transcription services")
	}
	return kit.T("Live voice services")
}

// serviceTone returns the tone for a service's state.
func serviceTone(s *speechv1.Service) style.Tone {
	switch {
	case s.GetInUse():
		return style.Success
	case s.GetReady():
		return style.Primary
	}
	return style.Neutral
}

// serviceKind says where a service runs.
func serviceKind(s *speechv1.Service) string {
	switch {
	case s.GetProgram():
		return kit.T("Your program")
	case s.GetLocal():
		return kit.T("On the server")
	}
	return kit.T("Online")
}

// choose switches the profile to a service. An empty service means the automatic choice.
func (d desk) choose(ctx context.Context, kind speechv1.Kind, service string, done func()) error {
	answer, err := d.speech().Choose(ctx, &speechv1.ChooseRequest{Profile: d.profile, Kind: kind, Service: service})
	if err == nil {
		d.env.Notify(style.Success, kindWords(kind), kit.T("Chosen: %s.", kit.Or(answer.GetService(), kit.T("Automatic"))))
		done()
	}
	return err
}

// serviceActions returns a service's actions. If moved is set, they call it with a program's new name after a rename, and with an empty
// name after a removal.
func (d desk) serviceActions(kind speechv1.Kind, s *speechv1.Service, chosen string, done func(), moved func(to string)) []kit.Action {
	actions := []kit.Action{
		{Label: kit.T("Use it"), Key: "a", Primary: true, Disabled: chosen == s.GetName(),
			Run: func(ctx context.Context) error { return d.choose(ctx, kind, s.GetName(), done) }},
		d.fix(s, done),
		{Label: kit.T("Set the key"), Key: "k", Hidden: len(s.GetSetup().GetKeys()) == 0 || s.GetHindrance().GetLack() == speechv1.Lack_LACK_KEY,
			Do: func() { d.setKey(s.GetSetup().GetKeys(), s.GetSetup().GetLink(), done) }},
	}
	if s.GetProgram() {
		actions = append(actions,
			kit.Action{Label: kit.T("Rename"), Key: "m", Do: func() { d.renameProgram(kind, s.GetName(), done, moved) }},
			kit.Action{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
				Confirm: kit.T("Remove the program %s? Its command and settings are deleted, and icebath stops using it.", s.GetTitle()),
				Run: func(ctx context.Context) error {
					err := d.removeProgram(ctx, kind, s.GetName(), done)
					if err == nil && moved != nil {
						moved("")
					}
					return err
				}})
	}
	return actions
}

// fix is the action that provides what a service is missing. It is hidden when nothing is missing, or when this program cannot provide
// it.
func (d desk) fix(s *speechv1.Service, done func()) kit.Action {
	h, setup := s.GetHindrance(), s.GetSetup()
	fix := kit.Action{Key: "f", Primary: true}
	switch h.GetLack() {
	case speechv1.Lack_LACK_KEY:
		fix.Label = kit.T("Set the key")
		fix.Do = func() { d.setKey(setup.GetKeys(), setup.GetLink(), done) }
	case speechv1.Lack_LACK_SIGN_IN:
		fix.Label = kit.T("Sign in")
		fix.Do = func() {
			subject := icebath.SignInSubject{Kind: icebath.SignInProviderKind, Name: setup.GetSignIn()}
			if setup.GetSignInProvider() != "" {
				subject = icebath.SignInSubject{Kind: icebath.SignInProvider, Name: setup.GetSignInProvider()}
			}
			d.env.SignIn(kit.SignIn{Title: s.GetTitle(), Subject: subject, Done: func(*icebath.SignedIn) { done() }})
		}
	case speechv1.Lack_LACK_INSTALL:
		fix.Label, fix.Hidden = kit.T("Install"), h.GetInstall() == ""
		fix.Do = func() { d.command(kit.T("Install %s", s.GetTitle()), h.GetInstall(), done) }
	case speechv1.Lack_LACK_PROGRAM:
		fix.Label = kit.T("How to install it")
		fix.Do = func() { d.howToInstall(s) }
	case speechv1.Lack_LACK_SETUP:
		fix.Label = kit.T("Set up")
		fix.Do = d.settings(kit.Or(s.GetSection(), firstOf(s.GetSettings()), "voice")).Do
	case speechv1.Lack_LACK_SWITCH:
		fix.Label = kit.T("Turn transcription on")
		fix.Run = func(ctx context.Context) error { return d.set(ctx, fix.Label, keyHear, true) }
	default:
		fix.Hidden = true
	}
	return fix
}

// firstOf returns the first text, or an empty string.
func firstOf(texts []string) string {
	if len(texts) == 0 {
		return ""
	}
	return texts[0]
}

// command runs a slow slash command as a task and calls done when it ends.
func (d desk) command(title, line string, done func()) {
	d.env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		log.Quiet(line)
		log.Progress(kit.T("The server is working on it"), 0, 0)
		answer, err := d.env.Command(ctx, line)
		if err != nil {
			return err
		}
		log.Line(answer.GetOutput())
		return nil
	}, Done: func(error) { done() }})
}

// howToInstall shows the commands that install a service's missing programs on the server's computer.
func (d desk) howToInstall(s *speechv1.Service) {
	command := s.GetHindrance().GetInstall()
	if command == "" {
		lines := make([]string, 0, len(s.GetSetup().GetAbsent()))
		for _, p := range s.GetSetup().GetAbsent() {
			lines = append(lines, kit.Or(p.GetInstall(), p.GetName()))
		}
		command = strings.Join(lines, "\n")
	}
	d.env.Show(s.GetTitle(), component.Col(component.Props{Gap: 1},
		component.Text(s.GetHindrance().GetCause()),
		component.Text(kit.T("Run this on the server's computer, then reload the list.")),
		component.CodeBlock(component.CodeBlockProps{Code: command, Language: "sh"}),
		kit.Buttons(kit.Action{Label: kit.T("Copy"), Primary: true, Do: func() { d.env.Copy(command) }}),
	))
}

// setKey asks for an access key and saves it under the name the service expects.
func (d desk) setKey(names []string, link string, done func()) {
	ask := func(name string) {
		hint := kit.T("The key is saved in the profile's keys file as %s.", name)
		if link != "" {
			hint = joined(hint, kit.T("Get a key at %s.", link))
		}
		title := kit.T("Set the key")
		d.env.Prompt(kit.Prompt{Title: title, Label: kit.T("Key"), Secret: true, Hint: hint, Yes: kit.T("Save"),
			Submit: func(ctx context.Context, key string) error {
				err := d.set(ctx, title, name, strings.TrimSpace(key))
				if err == nil {
					done()
				}
				return err
			}})
	}
	if len(names) == 1 {
		ask(names[0])
		return
	}
	options := make([]kit.Choice, len(names))
	for i, n := range names {
		options[i] = kit.Choice{Value: n}
	}
	d.env.Choose(kit.Choosing{Title: kit.T("Choose a key"), Options: options, Pick: func(_ context.Context, name string) error {
		ask(name)
		return nil
	}})
}

// lease loads the service in use for a kind ahead of time, or lets the server unload it again.
func (r *rig) lease(ctx context.Context, d desk, kind speechv1.Kind, hold bool) error {
	answer, err := d.speech().Lease(ctx, &speechv1.LeaseRequest{
		Profile: d.profile, Kind: kind, Active: hold, Lease: r.id,
	})
	if err != nil {
		return err
	}
	r.warm.Update(func(held map[speechv1.Kind]bool) map[speechv1.Kind]bool {
		next := map[speechv1.Kind]bool{kind: hold && answer.GetError() == ""}
		for k, on := range held {
			if k != kind {
				next[k] = on
			}
		}
		return next
	})
	name := kit.Or(answer.GetProvider(), kindWords(kind))
	switch {
	case answer.GetError() != "":
		d.env.Notify(style.Warning, name, answer.GetError())
	case !hold:
		d.env.Notify(style.Success, name, kit.T("It unloads when nothing else needs it."))
	case answer.GetWarmed():
		d.env.Notify(style.Success, name, kit.T("It is loaded and answers without a delay. Loading took %s.", seconds(float64(answer.GetElapsedMs())/1000)))
	default:
		d.env.Notify(style.Neutral, name, kit.T("There is nothing to load ahead of time."))
	}
	return nil
}

// servicePageProps are the props of servicePage.
type servicePageProps struct {
	desk desk
	kind speechv1.Kind
	name string
}

// servicePage shows a service: its requirements, its values, and a program's fields.
var servicePage = component.New(func(c *state.Ctx, props servicePageProps) element.Node {
	d, kind := props.desk, props.kind
	name, setName := state.UseState(c, props.name)
	listed := useServices(c, d, useChanges(c, d))
	return kit.Load(listed, func(r *speechv1.ServicesReply) element.Node {
		services, chosen, _ := of(r, kind)
		var s *speechv1.Service
		for _, one := range services {
			if one.GetName() == name {
				s = one
			}
		}
		if s == nil {
			return kit.Empty(kit.T("The server no longer has a service named %s.", name))
		}
		moved := func(to string) {
			if to == "" {
				d.env.Back()
				return
			}
			setName(to)
		}
		actions := d.serviceActions(kind, s, chosen, listed.Reload, moved)
		if s.GetSection() != "" {
			actions = append(actions, d.settings(s.GetSection()))
		}
		if link := s.GetSetup().GetLink(); link != "" {
			actions = append(actions, kit.Action{Label: kit.T("Open the service's page"), Key: "o", Do: func() { d.env.OpenLink(link) }})
		}
		var values, fields element.Node
		if len(s.GetChoices()) > 0 {
			values = kit.Section(kit.T("Values"), kit.Table(kit.TableProps[*speechv1.Choice]{
				Label: kit.T("Values"), Items: s.GetChoices(), Key: (*speechv1.Choice).GetSetting, Rows: 6, NoSort: true,
				Columns: []kit.Column[*speechv1.Choice]{
					{Title: kit.T("Value"), Width: 18, Text: (*speechv1.Choice).GetTitle},
					{Title: kit.T("Set to"), Width: style.Fr(1), Text: func(v *speechv1.Choice) string { return kit.Or(v.GetValue(), kit.T("The service decides")) }},
					{Title: kit.T("About"), Width: style.Fr(1), Quiet: true, Text: (*speechv1.Choice).GetAbout},
				},
				OnOpen: func(v *speechv1.Choice) { d.chooseValue(kind, s, v, listed.Reload) },
				Actions: func(v *speechv1.Choice) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Change"), Key: "c", Primary: true, Do: func() { d.chooseValue(kind, s, v, listed.Reload) }},
						{Label: kit.T("Reset"), Key: "z", Disabled: v.GetValue() == "", Run: func(ctx context.Context) error {
							err := d.set(ctx, v.GetTitle(), v.GetSetting(), nil)
							if err == nil {
								listed.Reload()
							}
							return err
						}},
					}
				},
			}))
		}
		if len(s.GetFields()) > 0 {
			fields = kit.Section(kit.T("Program"), programFields(programProps{desk: d, kind: kind, service: s, reload: listed.Reload}))
		}
		return kit.Body(kit.BodyProps{About: s.GetAbout(), Actions: actions}, scroll(serviceFacts(s), values, fields))
	})
})

// serviceFacts lists a service's details and requirements.
func serviceFacts(s *speechv1.Service) element.Node {
	setup := s.GetSetup()
	missing := make([]string, 0, len(setup.GetAbsent()))
	for _, p := range setup.GetAbsent() {
		missing = append(missing, p.GetName())
	}
	packages, tone := "", style.Neutral
	if setup.GetExtra() != "" {
		packages, tone = kit.T("%s, installed", setup.GetExtra()), style.Success
		if !setup.GetInstalled() {
			packages, tone = kit.T("%s, not installed", setup.GetExtra()), style.Warning
		}
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("State"), Value: s.GetState(), Tone: serviceTone(s)},
		kit.Fact{Label: kit.T("Missing"), Value: hindranceWords(s.GetHindrance()), Tone: style.Warning},
		kit.Fact{Label: kit.T("Runs"), Value: serviceKind(s)},
		kit.Fact{Label: kit.T("Cost"), Value: setup.GetBadge()},
		kit.Fact{Label: kit.T("Accepted keys"), Value: strings.Join(setup.GetKeys(), ", ")},
		kit.Fact{Label: kit.T("Saved keys"), Value: strings.Join(setup.GetSet(), ", "), Tone: style.Success},
		kit.Fact{Label: kit.T("Signs in with"), Value: kit.Or(setup.GetSignInProvider(), setup.GetSignIn())},
		kit.Fact{Label: kit.T("Packages"), Value: packages, Tone: tone},
		kit.Fact{Label: kit.T("Cannot be installed"), Value: setup.GetUnsupported(), Tone: style.Danger},
		kit.Fact{Label: kit.T("Required programs"), Value: strings.Join(setup.GetPrograms(), ", ")},
		kit.Fact{Label: kit.T("Missing programs"), Value: strings.Join(missing, ", "), Tone: style.Warning},
		kit.Fact{Label: kit.T("Page"), Value: setup.GetLink()},
	)
}

// chooseValue asks for a service setting's value. The user can pick an offered value or type another value.
func (d desk) chooseValue(kind speechv1.Kind, s *speechv1.Service, v *speechv1.Choice, done func()) {
	d.env.Dialog(kit.Dialog{Title: kit.Or(v.GetTitle(), v.GetSetting()), Width: 78, Body: func(shut func()) element.Node {
		return valuesBody(valuesProps{desk: d, kind: kind, service: s.GetName(), choice: v, done: done, shut: shut})
	}})
}

// valuesProps are the props of valuesBody.
type valuesProps struct {
	desk    desk
	kind    speechv1.Kind
	service string
	choice  *speechv1.Choice
	done    func()
	shut    func()
}

// valuesBody is the dialog content for choosing a service setting's value. The list is shown even while it loads, so it has the focus
// from the start.
var valuesBody = component.New(func(c *state.Ctx, props valuesProps) element.Node {
	d, v := props.desk, props.choice
	query, setQuery := state.UseState(c, "")
	failed, setFailed := state.UseState(c, "")
	listed := kit.UseQuery(c, func(ctx context.Context) (*speechv1.ValuesReply, error) {
		return d.speech().Values(ctx, &speechv1.ValuesRequest{Profile: d.profile, Kind: props.kind, Service: props.service, Setting: v.GetSetting()})
	})
	save := func(value string) {
		go func() {
			if err := d.set(d.env.Life(), kit.Or(v.GetTitle(), v.GetSetting()), v.GetSetting(), value); err != nil {
				setFailed(kit.Said(err))
				return
			}
			props.done()
			props.shut()
		}()
	}
	var above, custom, below element.Node
	switch {
	case listed.Err != nil:
		above = kit.Banner(style.Danger, kit.Said(listed.Err))
	case listed.Pending && !listed.Loaded:
		above = kit.Loading(kit.T("Asking the service"))
	case listed.Value.GetError() != "":
		above = kit.Banner(style.Warning, listed.Value.GetError())
	}
	if query != "" {
		custom = kit.Buttons(kit.Action{Label: kit.T("Use \"%s\"", query), Do: func() { save(query) }})
	}
	if failed != "" {
		below = kit.Banner(style.Danger, failed)
	}
	return component.Col(component.Props{Gap: 1, MinHeight: 6}, above,
		component.List(component.ListProps[*speechv1.Value]{
			Collection: component.Collection[*speechv1.Value]{
				Props: component.Props{Label: kit.T("Values"), AutoFocus: true, Style: style.Style{MaxHeight: 16, MinHeight: 3}},
				Items: listed.Value.GetValues(), ItemKey: (*speechv1.Value).GetValue,
				ItemText:   func(o *speechv1.Value) string { return o.GetTitle() + " " + o.GetValue() + " " + o.GetAbout() },
				Filter:     component.Filter{Show: true, Query: state.Bind(query, setQuery)},
				OnActivate: func(e component.Entry[*speechv1.Value]) { save(e.Item.GetValue()) },
			},
			Render: func(e component.Entry[*speechv1.Value]) element.Node {
				badge := ""
				if e.Item.GetValue() == v.GetValue() {
					badge = kit.T("Current")
				}
				return component.Row(component.Props{Gap: 1},
					component.Text(kit.Or(e.Item.GetTitle(), e.Item.GetValue()), style.Style{FlexShrink: style.Off}),
					kit.Badge(badge, style.Primary), kit.Quiet(e.Item.GetAbout()))
			},
		}), custom, below)
})

// talkStanding shows whether a live voice session can open, and how voice chats run.
var talkStanding = component.New(func(c *state.Ctx, d desk) element.Node {
	talk := kit.UseQuery(c, func(ctx context.Context) (*speechv1.TalkReply, error) {
		return d.speech().Talk(ctx, &speechv1.TalkRequest{Profile: d.profile})
	}, d.profile, useChanges(c, d))
	if !talk.Loaded {
		if talk.Err != nil {
			return kit.Banner(style.Danger, kit.Said(talk.Err))
		}
		return nil
	}
	t := talk.Value
	mode := kit.T("Step by step: record, transcribe, reply, speak")
	if t.GetMode() == "live" {
		mode = kit.T("A live voice model talks and passes each request to the agent")
	}
	return kit.Facts(
		kit.Fact{Label: kit.T("Voice chats run"), Value: mode},
		kit.Fact{Label: kit.T("A live session can open"), Value: yesNo(t.GetAvailable()), Tone: good(t.GetAvailable())},
		kit.Fact{Label: kit.T("Why not"), Value: kit.Or(t.GetReason(), t.GetHindrance().GetCause()), Tone: style.Warning},
		kit.Fact{Label: kit.T("Service"), Value: kit.Or(t.GetTitle(), t.GetService())},
		kit.Fact{Label: kit.T("Model"), Value: t.GetModel()},
		kit.Fact{Label: kit.T("Voice"), Value: t.GetVoice()},
	)
})

// converse takes another program's WebRTC offer and shows the live voice service's answer, which lets that program connect.
func (d desk) converse() {
	title := kit.T("Answer a WebRTC offer")
	d.env.Ask(title, kit.FormProps{
		Message: &speechv1.ConverseRequest{Profile: d.profile}, Lines: []string{"sdp"}, Yes: kit.T("Open the session"),
		Labels: map[string]string{"sdp": kit.T("Offer"), "history": kit.T("Earlier conversation")},
		Hints: map[string]string{
			"sdp": kit.T("The SDP offer from a program with its own WebRTC audio, such as a web page. The service's key stays on the server."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := d.speech().Converse(ctx, m.(*speechv1.ConverseRequest))
			if err != nil {
				return d.told(title, err)
			}
			d.env.Show(title, component.Col(component.Props{Gap: 1},
				kit.Facts(
					kit.Fact{Label: kit.T("Service"), Value: answer.GetService()},
					kit.Fact{Label: kit.T("Model"), Value: answer.GetModel()},
					kit.Fact{Label: kit.T("Session"), Value: answer.GetSession()},
				),
				kit.Buttons(kit.Action{Label: kit.T("Copy the answer"), Primary: true, Do: func() { d.env.Copy(answer.GetSdp()) }}),
				component.CodeBlock(component.CodeBlockProps{Code: answer.GetSdp()}),
			))
			return nil
		},
	})
}

// routesPage shows how a program can reach the services in use directly, with the profile's keys.
var routesPage = component.New(func(c *state.Ctx, d desk) element.Node {
	relay, setRelay := state.UseState(c, false)
	shown, setShown := state.UseState(c, false)
	routes := kit.UseQuery(c, func(ctx context.Context) (*speechv1.DirectReply, error) {
		return d.speech().Direct(ctx, &speechv1.DirectRequest{Profile: d.profile, Relay: relay})
	}, d.profile, relay)
	who, keys := kit.T("Ask as a web page"), kit.T("Show the keys")
	if relay {
		who = kit.T("Ask as this program")
	}
	if shown {
		keys = kit.T("Hide the keys")
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("If the settings allow it, a program can call the speech services directly. Otherwise, the server passes the audio on."),
		Actions: []kit.Action{
			{Label: who, Key: "w", Do: func() { setRelay(!relay) }},
			{Label: keys, Key: "k", Do: func() { setShown(!shown) }},
			d.settings("voice.client_direct"),
			{Label: kit.T("Reload"), Key: "r", Do: routes.Reload},
		},
	}, kit.Load(routes, func(r *speechv1.DirectReply) element.Node {
		return scroll(
			kit.Section(kit.T("Speech to text"), route(r.GetRecognition(), shown)),
			kit.Section(kit.T("Text to speech"), route(r.GetSpeaking(), shown)),
		)
	}))
})

// route shows how a program reaches a service.
func route(r *speechv1.Route, keys bool) element.Node {
	way := kit.T("Through the server")
	if r.GetDirect() {
		way = kit.T("Directly")
	}
	key := r.GetApiKey()
	if key != "" && !keys {
		key = strings.Repeat("•", 12)
	}
	rest := kit.DetailProps{Message: r, Skip: []string{"direct", "reason", "api_key"}}
	if r.GetProvider() == "" && r.GetWire() == "" {
		rest.Message = nil
	}
	return component.Col(component.Props{},
		kit.Facts(
			kit.Fact{Label: kit.T("How"), Value: way, Tone: good(r.GetDirect())},
			kit.Fact{Label: kit.T("Why"), Value: r.GetReason()},
			kit.Fact{Label: kit.T("Key"), Value: key},
		),
		kit.Detail(rest),
	)
}
