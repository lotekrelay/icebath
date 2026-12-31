package messaging

import (
	"cmp"
	"strings"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// naming returns what a member is called, from its ID.
func naming(members []*roomsv1.Member) func(id string) string {
	return func(id string) string {
		for _, m := range members {
			if m.GetId() == id {
				return "@" + flat(m.GetHandle())
			}
		}
		if id == "" {
			return "A member"
		}
		return "@" + flat(id)
	}
}

// by is who made something happen.
func by(e *roomsv1.Event) string { return author(e.GetActor()) }

func author(a *roomsv1.Actor) string {
	if a.GetKind() == "user" && a.GetId() == "local" {
		return "You" // The person here. The name is the one of their profile.
	}
	return flat(cmp.Or(a.GetName(), a.GetId(), "Somebody"))
}

// happened is the one quiet line of an event: how it went and what it says. ok is false for an event that shows another way, such as a
// message, and for one there is nothing to say about.
func happened(words *lang.Language, e *roomsv1.Event, named func(string) string) (mark ui.State, text string, ok bool) {
	several := func(ids []string) string {
		all := make([]string, len(ids))
		for i, id := range ids {
			all[i] = named(id)
		}
		return words.List(all...)
	}
	say := func(parts ...string) (ui.State, string, bool) {
		return ui.Plain, clean(strings.Join(some(parts...), " ")), true
	}
	bad := func(parts ...string) (ui.State, string, bool) {
		return ui.Failed, clean(strings.Join(some(parts...), " ")), true
	}
	switch x := e.GetPayload().(type) {
	case *roomsv1.Event_Settlement:
		if x.Settlement.GetPassed() {
			return say(named(x.Settlement.GetCoordinates().GetMember()), "had nothing to add.")
		}
	case *roomsv1.Event_Failure:
		return bad(named(x.Failure.GetCoordinates().GetMember()), "could not reply.", x.Failure.GetReasonWords(), x.Failure.GetError())
	case *roomsv1.Event_Cancellation:
		return say(named(x.Cancellation.GetCoordinates().GetMember()), "was stopped.", x.Cancellation.GetReasonWords())
	case *roomsv1.Event_Deferral:
		return say(named(x.Deferral.GetCoordinates().GetMember()), "replies later.", x.Deferral.GetReasonWords())
	case *roomsv1.Event_Creation:
		return say(by(e), "made the room with", several(x.Creation.GetMembers())+".")
	case *roomsv1.Event_Renaming:
		return say(by(e), "named the room", x.Renaming.GetName()+".")
	case *roomsv1.Event_Disbanding:
		return say(by(e), "disbanded the room.")
	case *roomsv1.Event_Halt:
		return say(by(e), "stopped the replies.")
	case *roomsv1.Event_Activity:
		return say(cmp.Or(x.Activity.GetReasonWords(), map[bool]string{true: "The discussion paused at its limit.", false: "The discussion ended."}[x.Activity.GetStatus() == "bounded"]))
	case *roomsv1.Event_Continuation:
		return say(by(e), "let the discussion go on.")
	case *roomsv1.Event_Outage:
		return bad("The room could not get ready.", x.Outage.GetReasonWords(), x.Outage.GetError())
	case *roomsv1.Event_Claim:
		if x.Claim.GetPromoted() {
			return say("The room has another host now.", x.Claim.GetReason())
		}
	case *roomsv1.Event_Loss:
		return say("Another icebath took the room over.")
	case *roomsv1.Event_Settings:
		return say(by(e), "changed what the room is for and who answers.")
	case *roomsv1.Event_Membership:
		return say(by(e), "changed the members:", words.List(handles(x.Membership.GetMembers())...)+".")
	case *roomsv1.Event_Routed:
		if x.Routed.GetEveryone() || x.Routed.GetFallback() {
			return say("Everybody answers this one.")
		}
		return say("This one goes to", several(x.Routed.GetMembers())+".")
	case *roomsv1.Event_Assignment:
		if x.Assignment.GetFallback() {
			return say(named(x.Assignment.GetLead()), "answers this one.")
		}
		return say(named(x.Assignment.GetLead()), "gave it to", several(x.Assignment.GetMembers())+".")
	}
	return ui.Plain, "", false
}

// said draws the events of a room in order: what people and members wrote, and a quiet line for everything else.
func said(l *link.Link, words *lang.Language, events []*roomsv1.Event, members []*roomsv1.Member) []element.Node {
	named := naming(members)
	tools := map[string]*roomsv1.Tools{} // By the reply they were used for.
	for _, e := range events {
		if e.GetTools() != nil {
			tools[e.GetTools().GetReply()] = e.GetTools()
		}
	}
	head := func(name string, e *roomsv1.Event, more ...string) element.Node {
		at := ""
		if e.GetAt() != nil {
			at = words.Clock(e.GetAt().AsTime().Local())
		}
		return component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, ui.Title(name, ui.Line), ui.Quiet(strings.Join(some(append([]string{at}, more...)...), ", "), ui.Line))
	}
	var all []element.Node
	for _, e := range events {
		var body []element.Node
		switch {
		case e.GetMessage() != nil:
			wait := ""
			if e.GetSeq() == 0 {
				wait = "waits for the host"
			}
			body = []element.Node{head(by(e), e, wait), component.Text(clean(e.GetMessage().GetText()), ui.Prose), attached(words, e.GetMessage().GetFiles(), "")}
		case e.GetReply() != nil:
			used := ""
			if t := tools[e.GetId()]; t != nil {
				names := make([]string, len(t.GetTools()))
				for i, one := range t.GetTools() {
					if names[i] = flat(one.GetName()); one.GetFailed() {
						names[i] += " (failed)"
					}
				}
				used = "used " + words.List(names...)
				if t.GetOmitted() > 0 {
					used += " and " + words.Number(int(t.GetOmitted())) + " more"
				}
			}
			alone := ""
			if len(e.GetReply().GetTo()) > 0 {
				names := make([]string, len(e.GetReply().GetTo()))
				for i, id := range e.GetReply().GetTo() {
					names[i] = named(id)
				}
				alone = " for " + words.List(names...) + " alone"
			}
			body = []element.Node{head(named(e.GetReply().GetCoordinates().GetMember()), e, used)}
			if e.GetReply().GetText() != "" {
				body = append(body, prose(l, e.GetReply().GetText()))
			}
			body = append(body, attached(words, e.GetReply().GetFiles(), alone))
		default:
			mark, text, ok := happened(words, e, named)
			if !ok {
				continue
			}
			body = []element.Node{component.Row(component.Props{Gap: 1, MinWidth: style.Zero}, ui.Mark(mark), ui.Quiet(text, ui.Prose))}
		}
		all = append(all, component.Col(component.Props{Key: e.GetId(), FlexShrink: off, MaxWidth: 100}, body...))
	}
	return all
}

// attached names the files of a message.
func attached(words *lang.Language, files []*roomsv1.File, alone string) element.Node {
	if len(files) == 0 {
		return nil
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = flat(f.GetName()) + " (" + words.Size(float64(f.GetSize())) + ")"
	}
	return ui.Quiet("With "+words.List(names...)+alone+". Files saves it.", ui.Prose)
}
