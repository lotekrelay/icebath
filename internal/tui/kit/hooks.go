package kit

import (
	"context"
	"errors"
	icebath "github.com/lotekrelay/icebath-server/v2"
	"sync/atomic"
)

// Hooks are the functions that the chat and the window provide to the views.
type Hooks struct {
	OpenSession   func(id, profile string)                     // Shows a session in the chat
	NewSession    func()                                       // Clears the chat's session, so that the next message starts a new session
	Send          func(text string)                            // Sends a message or a slash command to the chat's session, as if the user had typed it
	SwitchProfile func(ctx context.Context, name string) error // Switches the window to another profile
	Draft         func(text string)                            // Adds text to the chat's message field, after the text that is already there
	Spoke         func(own, id string)                         // Called after the window's language changes to id. The argument own is the window's own choice, or empty if it uses its profile's language.
}

// hooks stores an Env's Hooks.
type hooks struct {
	bound atomic.Pointer[Hooks]
	own   atomic.Pointer[string] // The window's own language choice
}

// Bind gives the Env the functions that the chat and the window provide.
func (e *Env) Bind(h Hooks) {
	e.hooks.bound.Store(&h)
}

// OpenSession shows a session in the chat and closes every page. An empty profile means the window's profile.
func (e *Env) OpenSession(id, profile string) {
	if h := e.hooks.bound.Load(); h != nil && h.OpenSession != nil {
		h.OpenSession(id, profile)
	}
	e.Home()
}

// NewSession clears the chat's session and shows the chat, so that the next message starts a new session.
func (e *Env) NewSession() {
	if h := e.hooks.bound.Load(); h != nil && h.NewSession != nil {
		h.NewSession()
	}
	e.Home()
}

// Send sends a message or a slash command to the chat's session, as if the user had typed it there.
func (e *Env) Send(text string) {
	if h := e.hooks.bound.Load(); h != nil && h.Send != nil {
		h.Send(text)
	}
}

// SwitchProfile switches the window to another profile. Every view then shows that profile.
func (e *Env) SwitchProfile(ctx context.Context, name string) error {
	h := e.hooks.bound.Load()
	if h == nil || h.SwitchProfile == nil {
		return errors.New(T("This window cannot change its profile."))
	}
	return h.SwitchProfile(ctx, name)
}

// SpeakIn switches the window to the language with the given ID, regardless of its profile's language. An empty ID returns to the
// profile's language. The server decides, and grants the requested language if the profile has it. The choice lasts while the
// program runs, on every server it connects to.
func (e *Env) SpeakIn(ctx context.Context, id string) (icebath.Picked, error) {
	picked, err := e.Client.PickLanguage(ctx, id)
	if err != nil {
		return picked, err
	}
	words, err := e.Client.Words(ctx, picked.ID)
	if err != nil {
		return picked, err
	}
	Speak(words)
	own := ""
	if picked.By == icebath.PickedOwn {
		own = picked.ID
	}
	e.hooks.own.Store(&own)
	if h := e.hooks.bound.Load(); h != nil && h.Spoke != nil {
		h.Spoke(own, picked.ID)
	}
	e.Refresh()
	return picked, nil
}

// OwnLanguage returns the language ID that the window chose for itself, or an empty string while the window uses its profile's
// language.
func (e *Env) OwnLanguage() string {
	if own := e.hooks.own.Load(); own != nil {
		return *own
	}
	return ""
}

// Draft adds text to the chat's message field, after the text that is already there, for the user to send.
func (e *Env) Draft(text string) {
	if h := e.hooks.bound.Load(); h != nil && h.Draft != nil {
		h.Draft(text)
	}
}
