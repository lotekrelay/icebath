package settings

import (
	"cmp"
	"context"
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
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// waking is everything the Wake word tab reads at once.
type waking struct {
	*speechv1.WakeStatusReply
	services *speechv1.ServicesReply
}

// engine is a line of the Wake word tab: what can listen for the phrase, or the choice to let the server pick.
type engine struct {
	*speechv1.WakeEngine
	chosen bool
	picks  string
}

func (e engine) key() string { return cmp.Or(e.GetName(), "auto") }

func (e engine) row() ui.Row {
	if e.WakeEngine == nil {
		row := ui.Row{Name: "Automatic", About: "The server picks the listener", Status: "picks " + cmp.Or(e.picks, "none")}
		if e.chosen {
			row.State, row.Status = ui.Good, "in use, "+row.Status
		}
		return row
	}
	row := ui.Row{State: ui.Off, Name: e.GetTitle(), About: e.GetAbout(), Status: e.GetState()}
	switch {
	case e.GetInUse():
		row.State = ui.Good
	case e.GetReady():
		row.State = ui.Plain
	case e.chosen:
		row.State = ui.Attention
	}
	return row
}

func (e engine) detail() element.Node {
	if e.WakeEngine == nil {
		return ui.Sheet(ui.Fact{Label: "Picks now", Value: cmp.Or(e.picks, "Nothing")})
	}
	yes := func(on bool) (ui.State, string) {
		if on {
			return ui.Good, "Yes"
		}
		return ui.Off, "No"
	}
	var facts []ui.Fact
	if e.GetCause() != "" {
		facts = append(facts, ui.Fact{Label: "Cannot listen", Value: e.GetCause(), State: ui.Attention, Notes: slices.DeleteFunc([]string{e.GetFix()}, func(s string) bool { return s == "" })})
	}
	facts = append(facts, ui.Fact{Label: "What it is", Value: e.GetAbout()})
	add := func(label string, on bool, notes ...string) {
		at, word := yes(on)
		facts = append(facts, ui.Fact{Label: label, Value: word, State: at, Notes: notes})
	}
	add("Runs on this system", e.GetSupported())
	add("Installed", e.GetInstalled())
	if e.GetKeyEnv() != "" {
		add("Has its key", e.GetKeyed(), "It reads "+e.GetKeyEnv()+".")
	}
	if e.GetModelNeeded() {
		add("Has its model file", e.GetModel())
	}
	add("Hears any phrase", e.GetOpen())
	return ui.Sheet(facts...)
}

var wake = component.View(func(c *state.Ctx) element.Node {
	l, nav := state.Use(c, link.Current), state.Use(c, shell.Current)
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (waking, error) {
		service := speechv1connect.NewSpeechServiceClient(conn)
		status, err := service.WakeStatus(ctx, &speechv1.WakeStatusRequest{ClientCapture: true})
		if err != nil {
			return waking{}, err
		}
		all, err := service.Services(ctx, &speechv1.ServicesRequest{})
		return waking{status, all}, err
	})
	again := read.Reload
	form, show := state.UseState(c, "")
	about, set := state.UseState(c, engine{})
	turn := link.Do(c, link.Act[bool]{Name: "Turn the wake word on or off", Done: func(bool, link.Outcome) { again() }, Call: func(ctx context.Context, conn link.Conn, on bool) (link.Outcome, error) {
		value, err := icebath.EncodeValue(on)
		if err != nil {
			return link.Outcome{}, err
		}
		saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: "wake_word.enabled", Value: value, Consented: link.Consented(ctx)})
		return link.Did(saved.GetNote()), err
	}})
	use := link.Do(c, link.Act[string]{Name: "Choose the listener", Done: func(string, link.Outcome) { again() }, Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		_, err := speechv1connect.NewSpeechServiceClient(conn).SetWake(ctx, &speechv1.SetWakeRequest{Provider: &name})
		return link.Outcome{}, err
	}})
	phrase := link.Do(c, link.Act[string]{Name: "Change the phrase", Inline: true, Done: func(string, link.Outcome) { again(); show("") }, Call: func(ctx context.Context, conn link.Conn, words string) (link.Outcome, error) {
		words = strings.TrimSpace(words)
		_, err := speechv1connect.NewSpeechServiceClient(conn).SetWake(ctx, &speechv1.SetWakeRequest{Phrase: &words})
		return link.Outcome{}, err
	}})
	install := link.Task(c, link.Job[string, string]{Name: "Install the listener", Inline: true, Done: func(string, link.Outcome) { again() }, Run: link.Drain(
		func(ctx context.Context, conn link.Conn, name string) (icebath.Stream[speechv1.InstallEngineEvent], error) {
			return speechv1connect.NewSpeechServiceClient(conn).InstallEngine(ctx, &speechv1.InstallEngineRequest{Engine: name})
		},
		func(_ string, step string, e *speechv1.InstallEngineEvent) (string, *link.Outcome) {
			switch {
			case e.GetError() != "":
				return step, &link.Outcome{Tone: link.Broke, Said: e.GetError()}
			case e.GetDone():
				return step, &link.Outcome{Said: "The listener is installed."}
			case e.GetInstall() != nil:
				return step, nil // The error that follows says that it was declined.
			}
			return cmp.Or(e.GetStep(), step), nil
		})})
	devices := link.Keep(c, "chat.voice", pair{}).Get()
	listen := link.Task(c, link.Job[string, string]{Name: "Listen for the phrase", Inline: true, Run: listenOnce})
	open := link.Do(c, link.Act[string]{Name: "Open the page", Call: func(ctx context.Context, _ link.Conn, address string) (link.Outcome, error) {
		return link.Outcome{}, l.Browse(ctx, address)
	}})

	now, _ := read.Value()
	var box element.Node
	switch form {
	case "phrase":
		box = ask(entry{title: "Wake phrase", about: "What you say to have icebath listen.", label: "Phrase", yes: "Save", start: now.GetPhrase(), hint: "An empty text brings back the default phrase.", blank: true, send: phrase.Submit, close: func() { show("") }})
	case "key":
		box = key(keyProps{name: about.GetKeyEnv(), about: "The access key of " + about.GetTitle() + ".", secret: true, close: func() { show("") }, done: again})
	}
	return component.Col(component.Props{Style: ui.Fill}, ui.Show(read, func(w waking) element.Node {
		engines := []engine{{chosen: w.services.GetEngine() == ""}}
		for _, e := range w.services.GetEngines() {
			if e.GetName() == w.services.GetWaking() {
				engines[0].picks = e.GetTitle()
			}
			engines = append(engines, engine{WakeEngine: e, chosen: e.GetName() == w.services.GetEngine() || slices.Contains(e.GetAliases(), w.services.GetEngine())})
		}
		flip := ui.Do("Turn it on", "o", turn, true)
		if w.GetEnabled() {
			flip = ui.Do("Turn it off", "o", turn, false)
		}
		page := []ui.Command{flip, ui.Can("Change the phrase", "p", func() { show("phrase") }), ui.Do("Listen for it once", "l", listen, devices.Microphone)}
		if listen.Pending() {
			page = append(page, ui.Can("Stop", "shift+x", listen.Cancel))
		}
		var going element.Node
		if step := install.State(); install.Pending() {
			going = component.Spinner(component.SpinnerProps{Label: cmp.Or(step, "Installing")})
		} else if listen.Pending() {
			going = component.Spinner(component.SpinnerProps{Label: cmp.Or(listen.State(), "Starting to listen")})
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), component.Col(component.Props{FlexShrink: style.Off}, standing(w), ui.Buttons(false, page...)), going, ui.Outcome(install), ui.Outcome(listen),
			ui.Browse(ui.Browser[engine]{Label: "listeners", Items: engines, Key: engine.key, Row: engine.row, Detail: engine.detail, Page: page, Commands: func(e engine) []ui.Command {
				pick := ui.Do("Use it", "", use, e.key())
				pick.Disabled = pick.Disabled || e.chosen
				commands := []ui.Command{pick}
				if e.WakeEngine == nil {
					return commands
				}
				if !e.GetInstalled() && e.GetSupported() || e.GetFetches() && !e.GetReady() {
					commands = append(commands, ui.Do("Install it", "m", install, e.GetName()))
				}
				if e.GetKeyEnv() != "" {
					commands = append(commands, ui.Can("Set the key", "k", func() { set(e); show("key") }))
				}
				if e.GetKeyLink() != "" {
					commands = append(commands, ui.Do("Get a key", "g", open, e.GetKeyLink()))
				}
				if to := cmp.Or(e.GetModelSetting(), e.GetSection()); to != "" {
					commands = append(commands, ui.Can("Its settings", "i", func() { nav.Setting(to) }))
				}
				return commands
			}}))
	}), box)
})

// standing says in a line or two whether the wake word listens, and what to fix when it cannot.
func standing(w waking) element.Node {
	at, words := ui.Off, "Off. The phrase is \""+w.GetPhrase()+"\"."
	switch {
	case w.GetEnabled() && w.GetAvailable():
		at, words = ui.Good, "On. Say \""+w.GetPhrase()+"\"."
	case w.GetEnabled():
		at, words = ui.Attention, "On, and it cannot listen yet. The phrase is \""+w.GetPhrase()+"\"."
	}
	var hint, held element.Node
	if text := cmp.Or(w.GetHint(), w.GetReadiness().GetFix()); text != "" {
		hint = ui.Quiet(text, ui.Prose)
	}
	if w.GetOwnerSurface() != "" && !w.GetOwnedByCaller() {
		held = ui.Quiet("Another window listens for it now, of the kind "+w.GetOwnerSurface()+".", ui.Prose)
	}
	return component.Col(component.Props{FlexShrink: style.Off}, ui.Status(at, words), hint, held)
}

// pair names the microphone and the speaker of this computer that the window's voice uses, as the conversation keeps them. Empty is the
// computer's own choice.
type pair struct{ Microphone, Speaker string }

// listenOnce listens until the phrase is heard once: on the microphone of the server's computer, or on this computer's when the server
// has none or the settings say so.
func listenOnce(ctx context.Context, w *icebath.Client, microphone string, tell func(string)) (link.Outcome, error) {
	heard := make(chan string, 1)
	listener, err := w.ListenForWake(ctx, icebath.WakeOptions{Microphone: microphone, Events: func(e *speechv1.Armed) {
		if e.GetDetected() != nil {
			select {
			case heard <- e.GetDetected().GetPhrase():
			default:
			}
		}
	}})
	if err != nil {
		return link.Outcome{}, err
	}
	defer listener.Close()
	tell("Listening. Say the phrase.")
	select {
	case phrase := <-heard:
		return link.Did("Heard \"" + phrase + "\"."), nil
	case <-listener.Done():
		return link.Outcome{Tone: link.Broke, Said: "The listener stopped before it heard the phrase."}, listener.Err()
	case <-ctx.Done():
		return link.Outcome{}, ctx.Err()
	}
}
