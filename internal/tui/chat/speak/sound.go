package speak

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath-server/v2/pkg/audio"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/state"
)

// Sound is what the window hears the person with and plays on. The zero Sound hears nothing and plays nothing, so nothing that needs one
// starts with it. [Computer] is the microphone and the speaker of this computer, and [Through] is an audio path of the caller's own.
type Sound struct {
	source   icebath.VoiceSource
	sink     icebath.VoiceSink
	formats  []*speechv1.AudioFormat
	computer bool
	devices  func() (devices, error) // The devices the person picks from. Nil when there is nothing to pick.
	window   *window
}

// window is what the whole window knows about its sound, on every page.
type window struct {
	open  *state.Store[map[*ear]bool] // The sources that hear the person now.
	shown *state.Store[bool]          // The conversation is on screen, where the strip says what the microphone does.
}

func newWindow() *window {
	return &window{open: state.NewStore(map[*ear]bool{}), shown: state.NewStore(false)}
}

// Computer returns the microphone and the speaker of this computer that the person chose in the voice panel.
func Computer() Sound { return Sound{computer: true, devices: installed, window: newWindow()} }

// Through returns a sound that hears source and plays on sink, which plays formats, the preferred first. It never touches a device of this
// computer.
func Through(source icebath.VoiceSource, sink icebath.VoiceSink, formats ...*speechv1.AudioFormat) Sound {
	return Sound{source: source, sink: sink, formats: formats, window: newWindow()}
}

// errDeaf and errMute are why a sound without a source or a sink starts nothing.
var (
	errDeaf = errors.New("This window has no microphone to hear you with.")
	errMute = errors.New("This window has no speaker to play on.")
)

// hear returns the source of the person's voice. It opens nothing until it is started, and the window knows while it is open. choice
// selects a microphone of this computer, as [icebath.AudioDevice.Value] does.
func (s Sound) hear(choice string) (icebath.VoiceSource, error) {
	source := s.source
	if source == nil {
		if !s.computer {
			return nil, errDeaf
		}
		microphone, err := audio.OpenMicrophone(device(choice))
		if err != nil {
			return nil, err
		}
		source = microphone
	}
	return &ear{source, s.window}, nil
}

// play returns the sink to play on. It is nil for the speaker of this computer, which the SDK opens.
func (s Sound) play() (icebath.VoiceSink, error) {
	if s.sink == nil && !s.computer {
		return nil, errMute
	}
	return s.sink, nil
}

// device turns a kept choice into what the audio package selects a device by.
func device(choice string) any {
	choice = strings.TrimSpace(choice)
	if choice == "" {
		return nil
	}
	if index, err := strconv.Atoi(choice); err == nil {
		return index
	}
	return choice
}

// devices are the microphones and the speakers a person picks from.
type devices struct{ microphones, speakers []icebath.AudioDevice }

// installed returns the devices of this computer without opening one.
func installed() (devices, error) {
	microphones, err := icebath.Microphones()
	if err != nil {
		return devices{}, err
	}
	speakers, err := icebath.Speakers()
	return devices{microphones, speakers}, err
}

// ear is a source that tells the window from before it opens until it is closed, so what the window says about the microphone is what
// the microphone does.
type ear struct {
	icebath.VoiceSource
	window *window
}

func (e *ear) Start(ctx context.Context) (<-chan []int16, error) {
	e.tell(true)
	blocks, err := e.VoiceSource.Start(ctx)
	if err != nil {
		e.tell(false)
		return nil, err
	}
	// A source that failed is not stopped, but the context of what heard it ends.
	context.AfterFunc(ctx, func() { e.tell(false) })
	return blocks, nil
}

func (e *ear) Stop() error {
	defer e.tell(false)
	return e.VoiceSource.Stop()
}

func (e *ear) tell(open bool) {
	e.window.open.Update(func(all map[*ear]bool) map[*ear]bool {
		if all[e] == open {
			return all
		}
		all = maps.Clone(all)
		if open {
			all[e] = true
		} else {
			delete(all, e)
		}
		return all
	})
}

// useOpen is a hook that reports whether the microphone is open.
func useOpen(c *state.Ctx, w *window) bool {
	return state.Use(c, state.Select(w.open, func(all map[*ear]bool) bool { return len(all) > 0 }))
}
