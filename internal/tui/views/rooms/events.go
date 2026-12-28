package rooms

import (
	"slices"
	"strings"
	"time"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// entry is one item in the conversation: a log event and the tools used for it.
type entry struct {
	event *roomsv1.Event
	tools *roomsv1.Tools
	apart bool // Leaves an empty line above the entry, to set messages and replies apart
}

// entries returns the conversation's entries for the events. If steps is true, it includes events that rarely matter to a reader, such
// as the start of a reply.
func entries(events []*roomsv1.Event, steps bool) []entry {
	used, replies := map[string]*roomsv1.Tools{}, map[string]bool{}
	for _, e := range events {
		if t := e.GetTools(); t != nil {
			used[t.GetReply()] = t
		}
		if e.GetReply() != nil {
			replies[e.GetId()] = true
		}
	}
	out, spoke := make([]entry, 0, len(events)), false
	for _, e := range events {
		quiet := e.GetStart() != nil || e.GetSettlement() != nil && !e.GetSettlement().GetPassed() ||
			e.GetTools() != nil && replies[e.GetTools().GetReply()] || e.GetActivity().GetStatus() == "settled"
		if quiet && !steps {
			continue
		}
		_, _, said := speech(e)
		apart := len(out) > 0 && (said || spoke)
		out, spoke = append(out, entry{event: e, tools: used[e.GetId()], apart: apart}), said
	}
	return out
}

// speech returns the text and files in a message or a reply. Said reports whether the event is a message or a reply.
func speech(e *roomsv1.Event) (text string, files []*roomsv1.File, said bool) {
	switch {
	case e.GetMessage() != nil:
		return e.GetMessage().GetText(), e.GetMessage().GetFiles(), true
	case e.GetReply() != nil:
		return e.GetReply().GetText(), e.GetReply().GetFiles(), true
	}
	return "", nil, false
}

// speaker returns the name of the message's or reply's author.
func speaker(e *roomsv1.Event, known cast) string {
	if r := e.GetReply(); r != nil {
		id := r.GetCoordinates().GetMember()
		if known[id] == nil {
			return kit.Or(e.GetActor().GetName(), id)
		}
		return known.name(id)
	}
	return actorName(e.GetActor())
}

// actorName returns the display name for someone who wrote in a room or changed it.
func actorName(a *roomsv1.Actor) string {
	if a.GetId() == "local" {
		return kit.T("You")
	}
	return kit.Or(a.GetName(), a.GetProfile(), a.GetId())
}

// memberTones are the colors that distinguish a room's members.
var memberTones = []style.Tone{style.Success, style.Secondary, style.Warning}

// speakerTone returns the color for the author of a message or a reply.
func speakerTone(e *roomsv1.Event, members []*roomsv1.Member) style.Tone {
	if e.GetMessage() != nil {
		return style.Primary
	}
	at := slices.IndexFunc(members, func(m *roomsv1.Member) bool { return m.GetId() == e.GetReply().GetCoordinates().GetMember() })
	if at < 0 {
		return style.Neutral
	}
	return memberTones[at%len(memberTones)]
}

// happened describes an event in a sentence and returns the matching tone.
func happened(e *roomsv1.Event, known cast) (string, style.Tone) {
	who := actorName(e.GetActor())
	// because adds the server's reason to a sentence.
	because := func(said, reason string) string { return strings.TrimSpace(said + " " + sentence(reason)) }
	switch p := e.GetPayload().(type) {
	case *roomsv1.Event_Message:
		return p.Message.GetText(), style.Neutral
	case *roomsv1.Event_Reply:
		return p.Reply.GetText(), style.Neutral
	case *roomsv1.Event_Start:
		name := known.name(p.Start.GetCoordinates().GetMember())
		if n := p.Start.GetGeneration(); n > 1 {
			return kit.T("%s starts its reply again, attempt %d.", name, n), style.Neutral
		}
		return kit.T("%s starts a reply.", name), style.Neutral
	case *roomsv1.Event_Settlement:
		name := known.name(p.Settlement.GetCoordinates().GetMember())
		if p.Settlement.GetPassed() {
			return kit.T("%s has nothing to add.", name), style.Neutral
		}
		return kit.T("%s has replied.", name), style.Neutral
	case *roomsv1.Event_Failure:
		return because(because(kit.T("%s could not reply.", known.name(p.Failure.GetCoordinates().GetMember())), p.Failure.GetReasonWords()),
			p.Failure.GetError()), style.Danger
	case *roomsv1.Event_Cancellation:
		said := kit.T("%s's reply was stopped.", known.name(p.Cancellation.GetCoordinates().GetMember()))
		if p.Cancellation.GetReason() == "stopped" {
			return said, style.Warning // The reason does not add anything
		}
		return because(said, p.Cancellation.GetReasonWords()), style.Warning
	case *roomsv1.Event_Deferral:
		return because(kit.T("%s's reply is postponed.", known.name(p.Deferral.GetCoordinates().GetMember())),
			p.Deferral.GetReasonWords()), style.Warning
	case *roomsv1.Event_Creation:
		return kit.T("%s created the room %s with %s.", who, p.Creation.GetName(), list(known.names(p.Creation.GetMembers()))), style.Neutral
	case *roomsv1.Event_Renaming:
		return kit.T("%s renamed the room to %s.", who, p.Renaming.GetName()), style.Neutral
	case *roomsv1.Event_Disbanding:
		return kit.T("%s disbanded the room.", who), style.Danger
	case *roomsv1.Event_Halt:
		return kit.T("The replies were stopped."), style.Warning
	case *roomsv1.Event_Activity:
		if p.Activity.GetStatus() == "bounded" {
			return because(kit.T("The discussion pauses."), p.Activity.GetReasonWords()), style.Warning
		}
		return because(kit.T("The discussion is over."), p.Activity.GetReasonWords()), style.Neutral
	case *roomsv1.Event_Continuation:
		return kit.T("The discussion continues for the %s time.", kit.Language().Ordinal(int(p.Continuation.GetGrant()))), style.Neutral
	case *roomsv1.Event_Outage:
		return because(kit.T("The replies could not be prepared."), p.Outage.GetError()), style.Danger
	case *roomsv1.Event_Claim:
		if p.Claim.GetPromoted() {
			return because(kit.T("%s took over the room from its copy, replacing %s.", p.Claim.GetAuthority(), p.Claim.GetPrevious()),
				p.Claim.GetReason()), style.Warning
		}
		return kit.T("%s became the room's host, replacing %s.", p.Claim.GetAuthority(), p.Claim.GetPrevious()), style.Warning
	case *roomsv1.Event_Loss:
		return kit.T("%s took over the room from %s.", p.Loss.GetAuthority(), p.Loss.GetPrevious()), style.Warning
	case *roomsv1.Event_Settings:
		return configured(who, p.Settings, known), style.Neutral
	case *roomsv1.Event_Membership:
		return reseated(who, p.Membership), style.Neutral
	case *roomsv1.Event_Routed:
		switch {
		case p.Routed.GetFallback():
			return kit.T("icebath could not pick who answers, so every member does."), style.Warning
		case p.Routed.GetEveryone():
			return kit.T("Every member answers."), style.Neutral
		}
		return kit.T("icebath picked who answers: %s.", list(known.names(p.Routed.GetMembers()))), style.Neutral
	case *roomsv1.Event_Assignment:
		lead := known.name(p.Assignment.GetLead())
		if p.Assignment.GetFallback() {
			return kit.T("The lead, %s, answers.", lead), style.Neutral
		}
		return kit.T("The lead, %s, picked who answers: %s.", lead, list(known.names(p.Assignment.GetMembers()))), style.Neutral
	case *roomsv1.Event_Tools:
		return kit.T("%s used %s.", known.name(p.Tools.GetMember()), toolWords(p.Tools)), style.Neutral
	}
	return kit.Humanize(e.GetKind()), style.Neutral
}

// configured describes a change to a room's settings.
func configured(who string, s *roomsv1.ContextSet, known cast) string {
	said := kit.T("%s changed the room's settings.", who)
	if s.GetPurpose() != "" {
		said += " " + sentence(kit.T("Its purpose: %s", s.GetPurpose()))
	}
	if s.GetRouting() == "lead" {
		return said + " " + kit.T("The lead, %s, picks who answers.", known.name(s.GetLead()))
	}
	return said + " " + kit.T("Who answers: %s.", routingWords(s.GetRouting()))
}

// reseated describes a change to a room's members: who joined and who left.
func reseated(who string, change *roomsv1.MembersChanged) string {
	without := func(all, others []*roomsv1.Member) []string {
		return memberNames(slices.DeleteFunc(slices.Clone(all), func(m *roomsv1.Member) bool {
			return slices.ContainsFunc(others, func(o *roomsv1.Member) bool { return o.GetId() == m.GetId() })
		}))
	}
	joined, left := without(change.GetMembers(), change.GetPrevious()), without(change.GetPrevious(), change.GetMembers())
	said := kit.T("%s changed the members.", who)
	if len(joined) == 0 && len(left) == 0 {
		return said + " " + kit.T("The members are %s.", list(memberNames(change.GetMembers())))
	}
	if len(joined) > 0 {
		said += " " + kit.T("Joined: %s.", list(joined))
	}
	if len(left) > 0 {
		said += " " + kit.T("Left: %s.", list(left))
	}
	return said
}

// toolWords lists the tools used for a reply, with their durations and failures.
func toolWords(t *roomsv1.Tools) string {
	calls := make([]string, 0, len(t.GetTools())+1)
	for _, use := range t.GetTools() {
		took := kit.Span(time.Duration(use.GetSeconds() * float64(time.Second)))
		switch {
		case use.GetFailed() && use.Seconds != nil:
			calls = append(calls, kit.T("%s (failed after %s)", use.GetName(), took))
		case use.GetFailed():
			calls = append(calls, kit.T("%s (failed)", use.GetName()))
		case use.Seconds != nil:
			calls = append(calls, kit.T("%s (%s)", use.GetName(), took))
		default:
			calls = append(calls, use.GetName())
		}
	}
	if n := t.GetOmitted(); n > 0 {
		calls = append(calls, kit.N(n, "%d more", "%d more", n))
	}
	return list(calls)
}

// fileWords lists file names with their sizes.
func fileWords(files []*roomsv1.File) string {
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = kit.T("%s (%s)", f.GetName(), kit.Size(float64(f.GetSize())))
	}
	return list(names)
}
