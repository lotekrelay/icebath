package server

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/lotekrelay/icebath/v2/internal/config"
	"github.com/lotekrelay/icebath/v2/internal/sessions"
)

// Automations shows the loop and heartbeat of a session in its control snapshot and applies their control actions.
type Automations struct {
	loops *Loops
}

// Automating returns the session registrant that exposes the loops and heartbeats that loops keeps to session controls.
func Automating(loops *Loops) Automations {
	return Automations{loops: loops}
}

// Stores returns no stores, because this registrant only describes automations.
func (Automations) Stores() map[string]sessions.Store { return nil }

// Automations returns the active loop and heartbeat for session (loop first) along with the last modification timestamp, including
// removals. Entries still held by an earlier session in the compression lineage while a wakeup runs count as belonging to session. If
// loops.json cannot be read, Automations returns an empty slice so the snapshot still reports the session goal, while status and control
// calls surface the read error.
func (a Automations) Automations(ctx context.Context, cfg *config.Config, session string) ([]sessions.Automation, time.Time, error) {
	sets, err := a.loops.storeOf(cfg).Load()
	if err != nil {
		log.Warn().Str("session", session).Err(err).Msg("Could not read loops for the session controls")
		return nil, time.Time{}, nil
	}
	if len(sets) == 0 {
		return nil, time.Time{}, nil
	}
	held, found, err := a.loops.viewed(ctx, cfg, session)
	if err != nil {
		return nil, time.Time{}, err
	}
	changed := time.Time{}
	for _, id := range []string{session, held.loop, held.beat} {
		if set := sets[id]; id != "" && set != nil && set.Changed.After(changed) {
			changed = set.Changed
		}
	}
	used := usedAt(found)
	var out []sessions.Automation
	if loop := held.set.Loop; loop != nil {
		entry := a.loops.entriesOf(ctx, held.at(KindLoop, session), found.GetTitle(), &Set{Loop: loop}, used)[0]
		times, budget := loop.limit()
		out = append(out, sessions.Automation{Kind: KindLoop, Prompt: loop.Prompt, Status: loop.Status, Cadence: loop.cadence(),
			Interval: loop.Interval, Runs: loop.Fired, Times: times, Until: loop.Until, Created: loop.Created,
			Last: loop.Last, Next: entry.Next(), Reason: loop.Reason, Running: loop.Awaiting, Deferred: entry.Deferred,
			Actions: controlsOf(loop.Status), Mode: loop.Mode, Delay: loop.Delay, Budget: budget, Quiet: loop.Quiet})
	}
	if beat := held.set.Heartbeat; beat != nil {
		entry := a.loops.entriesOf(ctx, held.at(KindHeartbeat, session), found.GetTitle(), &Set{Heartbeat: beat}, used)[0]
		out = append(out, sessions.Automation{Kind: KindHeartbeat, Prompt: beat.Prompt, Status: beat.Status,
			Cadence: beat.cadence(), Interval: beat.Interval, Runs: beat.Count, Created: beat.Created,
			Last: beat.Last, Next: entry.Next(), Reason: beat.Reason, Running: beat.Awaiting, Deferred: entry.Deferred,
			Actions: controlsOf(beat.Status),
			// A heartbeat waits its interval of inactivity and delivers only its final reply.
			Delay: beat.Interval, Quiet: true})
	}
	return out, changed, nil
}

// Automate pauses, resumes, stops, or removes the loop or heartbeat of session. It returns sessions.ErrNoAutomation for any other
// kind.
func (a Automations) Automate(ctx context.Context, cfg *config.Config, session, kind, action string) (string, error) {
	if kind != KindLoop && kind != KindHeartbeat {
		return "", sessions.ErrNoAutomation
	}
	verb := control(action)
	if strings.TrimSpace(action) == "" || verb == "" || verb == verbStatus || verb == verbHelp {
		return "", fmt.Errorf("The control action %s.%s is not known. Use %s.pause, %s.resume, %s.stop, or %s.remove.", kind, action, kind,
			kind, kind, kind)
	}
	return a.loops.Control(ctx, cfg, session, kind, verb)
}
