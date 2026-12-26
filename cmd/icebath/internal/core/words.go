package core

import (
	"context"
	"embed"
	"time"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// locales embeds the catalogs for the terminal client's own words, one file per language.
//
//go:embed locales
var locales embed.FS

// speak follows the window's active language, carrying the client's embedded catalogs to every server it reaches.
func (a *App) speak(c *icebath.Client) {
	var carry *icebath.Catalogs
	if catalogs, err := icebath.CatalogsIn(locales); err == nil {
		carry = &catalogs
	}
	for a.ctx.Err() == nil {
		ctx, cancel := context.WithCancel(a.ctx)
		a.mu.Lock()
		a.respeak = cancel
		a.mu.Unlock()
		speaking := icebath.Speaking{
			Own:   a.Prefs.Get().Language,
			Carry: carry,
			Spoken: func(_ icebath.Picked, words *lang.Language) {
				a.Words.Set(words)
				go a.syncChecks(c)
			},
		}
		_ = c.FollowLanguage(ctx, speaking)
		chose := ctx.Err() != nil
		cancel()
		if !chose {
			// The follower ended without the window choosing another language, so the next one waits a moment for the server.
			select {
			case <-a.ctx.Done():
			case <-time.After(3 * time.Second):
			}
		}
	}
}

// SetLanguage makes the window speak the language id from now on, regardless of the profile's language, and follow the profile again
// for an empty id. It answers with the language the window speaks after the change, which is another one when the profile has no
// catalog for id.
func (a *App) SetLanguage(ctx context.Context, id string) (*lang.Language, error) {
	c := a.client.Load()
	if c == nil {
		return nil, ErrOffline
	}
	picked, err := c.PickLanguage(ctx, id)
	if err != nil {
		return nil, err
	}
	words, err := c.Words(ctx, picked.ID)
	if err != nil {
		return nil, err
	}
	if id != "" && picked.By != icebath.PickedOwn {
		return words, nil
	}
	a.SetPrefs(func(p *Prefs) { p.Language = id })
	a.Words.Set(words)
	go a.syncChecks(c)
	a.mu.Lock()
	again := a.respeak
	a.mu.Unlock()
	if again != nil {
		again()
	}
	return words, nil
}

// SetYolo switches whether the sessions the window starts from now on begin with approvals off.
func (a *App) SetYolo(on bool) error {
	c := a.client.Load()
	if c == nil {
		return ErrOffline
	}
	c.SetYolo(on)
	a.Yolo.Set(on)
	return nil
}
