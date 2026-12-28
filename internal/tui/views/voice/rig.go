package voice

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// rig is everything this program hears and says: its conversation, its dictation, the text it reads aloud and its wake-word listener.
// It lasts as long as the program, so a conversation continues while the user looks at the chat.
type rig struct {
	env     *kit.Env
	id      string // Lease name for the services this program keeps loaded
	talking *state.Store[talking]
	typing  *state.Store[dictating]
	reading *state.Store[reading]
	waking  *state.Store[waking]
	setup   *state.Store[setup]
	warm    *state.Store[map[speechv1.Kind]bool]
	views   atomic.Int32
	asked   chan func()
}

// setup is the configuration for the next conversation, dictation or reading: this computer's devices, and the settings the user
// overrides.
type setup struct {
	microphone, speaker device
	start               *speechv1.VoiceStart
	transport           icebath.VoiceTransport
	endless             bool // A dictation continues until the user ends it
	files               bool // Text is read aloud from whole audio files
}

// device is the user's choice of a microphone or a speaker on this computer. The zero value means the system's default device.
type device struct{ value, name string }

// rigs maps each Env to its rig.
var rigs sync.Map

// rigOf returns a program's rig.
func rigOf(env *kit.Env) *rig {
	if found, ok := rigs.Load(env); ok {
		return found.(*rig)
	}
	made := &rig{
		env: env, id: "tui-" + uuid.NewString(), talking: state.NewStore(talking{}), typing: state.NewStore(dictating{}), reading: state.NewStore(reading{}),
		waking: state.NewStore(waking{}), setup: state.NewStore(setup{start: &speechv1.VoiceStart{}}),
		warm: state.NewStore(map[speechv1.Kind]bool{}), asked: make(chan func(), 64),
	}
	found, taken := rigs.LoadOrStore(env, made)
	if !taken {
		go made.work()
		context.AfterFunc(env.Life(), func() { rigs.Delete(env) })
	}
	return found.(*rig)
}

// work runs the queued work in order until the program ends.
func (r *rig) work() {
	for {
		select {
		case do := <-r.asked:
			do()
		case <-r.env.Life().Done():
			return
		}
	}
}

// ask queues work to run in the background after the work already in the queue. A failure shows in a toast.
func (r *rig) ask(title string, do func() error) {
	select {
	case r.asked <- func() { r.env.Fail(title, do()) }:
	case <-r.env.Life().Done():
	}
}

// show counts a view that shows the rig, until the returned function is called.
func (r *rig) show() state.Cleanup {
	r.views.Add(1)
	return func() { r.views.Add(-1) }
}

// follow opens a conversation's new session in the chat if no session is open there. If the voice view is showing, it stays on top.
func (r *rig) follow(session, profile string) {
	if session == "" || r.env.Session().ID != "" {
		return
	}
	shown := r.views.Load() > 0
	r.env.OpenSession(session, profile)
	if shown {
		r.env.Open(viewID, "")
	}
}

// chooseDevice asks for a microphone or a speaker on this computer and passes the choice to take.
func (r *rig) chooseDevice(title, standard string, list func() ([]icebath.AudioDevice, error), take func(device)) {
	r.env.Go(title, func(context.Context) error {
		found, err := list()
		if err != nil {
			return err
		}
		options := []kit.Choice{{Label: standard, About: kit.T("The system's default device")}}
		names := map[string]string{}
		for _, one := range found {
			names[one.Value] = one.Name
			badge := ""
			if one.Default {
				badge = kit.T("Default")
			}
			options = append(options, kit.Choice{Value: one.Value, Label: one.Name, About: one.Host, Badge: badge})
		}
		r.env.Choose(kit.Choosing{Title: title, Options: options, Pick: func(_ context.Context, value string) error {
			take(device{value: value, name: names[value]})
			return nil
		}})
		return nil
	})
}

// chooseMicrophone asks which microphone to use on this computer.
func (r *rig) chooseMicrophone() {
	r.chooseDevice(kit.T("This computer's microphone"), kit.T("Default microphone"), icebath.Microphones, func(d device) {
		r.setup.Update(func(s setup) setup { s.microphone = d; return s })
	})
}

// chooseSpeaker asks which speaker to use on this computer.
func (r *rig) chooseSpeaker() {
	r.chooseDevice(kit.T("This computer's speaker"), kit.T("Default speaker"), icebath.Speakers, func(d device) {
		r.setup.Update(func(s setup) setup { s.speaker = d; return s })
	})
}

// devices returns the names of the microphone and the speaker in use on this computer.
func (s setup) devices() (microphone, speaker string) {
	return kit.Or(s.microphone.name, s.microphone.value, kit.T("Default microphone")),
		kit.Or(s.speaker.name, s.speaker.value, kit.T("Default speaker"))
}

// notify shows a toast about the rig when the user is looking at something else.
func (r *rig) notify(tone style.Tone, title, body string) {
	if r.views.Load() == 0 {
		r.env.Notify(tone, title, body)
	}
}
