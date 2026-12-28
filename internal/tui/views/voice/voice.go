// Package voice has the views for speech and audio: voice conversations with the agent, dictation and reading aloud, the speech
// services and the wake word, the bot that joins Google Meet calls, and Spotify playback.
package voice

import (
	"strings"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// viewID is the voice view's ID.
const viewID = "voice"

// Views returns this package's views.
func Views() []kit.View {
	return []kit.View{
		{
			ID: viewID, Title: kit.T("Voice"), Group: kit.T("Voice"),
			About: kit.T("Talk with the agent, dictate, and choose what speaks and listens"),
			Keywords: []string{
				"speech", "recognition", "wake", "microphone", "speaker", "dictation", "talk", "listen", "transcribe", "tts", "stt",
			},
			Render: func(arg string) element.Node { return root(arg) },
		},
		{
			ID: "meet", Title: kit.T("Meetings"), Group: kit.T("Voice"),
			About:    kit.T("Send a bot to a Google Meet call to take notes and to speak"),
			Keywords: []string{"google meet", "call", "transcript", "notes", "bot"},
			Render:   func(arg string) element.Node { return meetings(arg) },
		},
		{
			ID: "spotify", Title: kit.T("Spotify"), Group: kit.T("Voice"),
			About:    kit.T("See and control what plays on Spotify"),
			Keywords: []string{"music", "song", "player", "playlist", "podcast"},
			Render:   func(arg string) element.Node { return spotify(arg) },
		},
	}
}

// Tab IDs in the voice view, and the parts of its services tab.
const (
	tabTalk     = "talk"
	tabDictate  = "dictate"
	tabServices = "services"
	tabWake     = "wake"
	tabServer   = "server"
	tabOpen     = "open"
	tabSound    = "sound"

	partVoices      = "voices"
	partRecognizers = "recognizers"
	partLive        = "live"
)

// place is where the view opens.
type place struct {
	Profile string // Profile to show. Empty means the window's profile.
	Tab     string // Tab to open
	Part    string // Part of the services tab
}

// parse parses the view's argument: an optional @profile, then the part to open.
func parse(arg string) place {
	profile, rest := splitAt(arg)
	at := place{Profile: profile, Tab: tabTalk, Part: partVoices}
	word, _, _ := strings.Cut(rest, " ")
	switch strings.ToLower(word) {
	case "speech", "speaking", "tts", "voices":
		at.Tab = tabServices
	case "recognition", "stt", "recognizers":
		at.Tab, at.Part = tabServices, partRecognizers
	case "live":
		at.Tab, at.Part = tabServices, partLive
	case "wake":
		at.Tab = tabWake
	case "here":
		at.Tab = tabServer
	case "dictate", "dictation", "read":
		at.Tab = tabDictate
	case "conversations", "open":
		at.Tab = tabOpen
	case "microphones", "speakers", "sound", "devices":
		at.Tab = tabSound
	}
	return at
}

// splitAt splits a leading @name from an argument and returns the name and the rest.
func splitAt(arg string) (name, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	name, rest, _ = strings.Cut(arg[1:], " ")
	return name, strings.TrimSpace(rest)
}

// root is the view for voice conversations and speech services.
var root = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at := parse(arg)
	r := rigOf(env)
	d := desk{env: env, profile: at.Profile}
	state.UseEffect(c, r.show, state.OnMount)
	var about element.Node
	if at.Profile != "" {
		about = kit.Quiet(kit.T("You are viewing the profile %s.", at.Profile))
	}
	return kit.Body(kit.BodyProps{}, about, kit.Tabs(at.Tab,
		kit.Tab{ID: tabTalk, Label: kit.T("Talk"), Content: talkTab(talkProps{desk: d, rig: r})},
		kit.Tab{ID: tabDictate, Label: kit.T("Dictation"), Content: dictateTab(dictateProps{desk: d, rig: r})},
		kit.Tab{ID: tabServices, Label: kit.T("Services"), Content: servicesTab(servicesProps{desk: d, rig: r, part: at.Part})},
		kit.Tab{ID: tabWake, Label: kit.T("Wake word"), Content: wakeTab(wakeProps{desk: d, rig: r})},
		kit.Tab{ID: tabServer, Label: kit.T("Server"), Content: serverTab(d)},
		kit.Tab{ID: tabOpen, Label: kit.T("Open"), Content: openTab(d)},
		kit.Tab{ID: tabSound, Label: kit.T("Sound"), Content: soundTab(soundProps{desk: d, rig: r})},
	))
})
