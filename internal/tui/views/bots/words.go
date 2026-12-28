package bots

import (
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Message statuses.
const (
	statusQueued    = "queued"
	statusRunning   = "running"
	statusSettled   = "settled"
	statusFailed    = "failed"
	statusCancelled = "cancelled"
	statusRefused   = "refused"
	statusAmbiguous = "ambiguous"
)

// reasonUnknown is the failure reason when the bot may already have acted on the message, so the message must not be sent again.
const reasonUnknown = "unknown_outcome"

// count formats a number for a badge. Zero returns an empty string.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}

// at converts a server timestamp. An unset timestamp returns the zero time.
func at(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

// line returns text on a single line.
func line(said string) string {
	return strings.Join(strings.Fields(said), " ")
}

// sum joins the parts that are not empty with commas.
func sum(parts ...string) string {
	var said []string
	for _, p := range parts {
		if p != "" {
			said = append(said, p)
		}
	}
	return strings.Join(said, ", ")
}

// handle returns a bot's handle with its @ sign.
func handle(name string) string {
	if name == "" {
		return ""
	}
	return "@" + name
}

// remote reports whether a bot runs on a peer or on another connection, where its session, title and roster entry are managed.
func remote(b *botsv1.Bot) bool {
	return b.GetPeer() != "" || b.GetLink() != ""
}

// placeOf describes where a bot runs.
func placeOf(b *botsv1.Bot) string {
	switch {
	case b.GetPeer() != "":
		return kit.T("Peer %s", b.GetPeer())
	case b.GetLink() != "":
		return kit.Or(b.GetLinkLabel(), b.GetLink())
	case b.GetSelf():
		return kit.T("Here, this profile")
	}
	return kit.T("Here")
}

// lively describes a bot session's activity. It returns an empty string for an idle session.
func lively(live string) (string, style.Tone) {
	switch live {
	case "working":
		return kit.T("Answering"), style.Primary
	case "waiting_approval":
		return kit.T("Waiting for approval"), style.Warning
	case "waiting_clarify":
		return kit.T("Waiting for an answer"), style.Warning
	case "paused":
		return kit.T("Paused"), style.Warning
	}
	return "", style.Neutral
}

// stateOf describes a bot's current activity. It returns an empty string for a bot elsewhere if its state is unknown.
func stateOf(b *botsv1.Bot) (string, style.Tone) {
	if remote(b) {
		switch {
		case b.Online == nil:
			return "", style.Neutral
		case b.GetOnline():
			return kit.T("Online"), style.Success
		}
		return kit.T("Offline"), style.Warning
	}
	standing := b.GetStanding()
	if standing.GetPaused() != nil {
		return kit.T("Loop guard until %s", kit.Short(at(standing.GetPaused()))), style.Warning
	}
	if said, tone := lively(b.GetChat().GetState()); said != "" {
		return said, tone
	}
	switch {
	case standing.GetRunning() > 0 || b.GetChat().GetBusy():
		return kit.T("Answering"), style.Primary
	case standing.GetWorking() != "":
		return kit.T("Working on %s", standing.GetWorking()), style.Primary
	}
	return kit.T("Idle"), style.Neutral
}

// ended reports whether a message has reached its final status.
func ended(m *botsv1.Message) bool {
	return m.GetStatus() != statusQueued && m.GetStatus() != statusRunning
}

// statusOf describes a message's status.
func statusOf(m *botsv1.Message) (string, style.Tone) {
	if !ended(m) && m.GetStop() != "" {
		return kit.T("Stopping"), style.Warning
	}
	switch m.GetStatus() {
	case statusQueued:
		if m.GetLink() != "" {
			return kit.T("Waiting for relay"), style.Secondary
		}
		return kit.T("Waiting"), style.Secondary
	case statusRunning:
		if said, tone := lively(m.GetState()); said != "" {
			return said, tone
		}
		if m.GetLink() != "" {
			return kit.T("Taken by relay"), style.Primary
		}
		return kit.T("Answering"), style.Primary
	case statusSettled:
		if m.GetSilent() {
			return kit.T("Read, nothing to add"), style.Success
		}
		return kit.T("Answered"), style.Success
	case statusFailed:
		return kit.T("Failed"), style.Danger
	case statusCancelled:
		return kit.T("Stopped"), style.Warning
	case statusRefused:
		return kit.T("Not delivered"), style.Danger
	case statusAmbiguous:
		return kit.T("Outcome unknown"), style.Warning
	}
	return kit.Humanize(m.GetStatus()), style.Neutral
}

// senderOf returns a message's sender.
func senderOf(m *botsv1.Message) string {
	switch m.GetFromKind() {
	case "bot", "peer":
		return handle(strings.TrimPrefix(m.GetFrom(), "@"))
	case "job":
		return kit.T("Job %s", m.GetFrom())
	}
	if m.GetAuthor() != "" {
		return kit.T("You") // A message written from a profile here comes from the user.
	}
	return m.GetFrom()
}

// kindOf returns a message's category. It returns an empty string for an ordinary message.
func kindOf(m *botsv1.Message) string {
	switch m.GetCategory() {
	case "", "message":
		return ""
	case "result":
		return kit.T("Result")
	case "failure":
		return kit.T("Failure report")
	case "answer":
		return kit.T("Answer")
	case "note":
		return kit.T("Note")
	}
	return kit.Humanize(m.GetCategory())
}

// whyOf explains why a message was not answered. It returns an empty string for an answered message. The server sends the reason as
// full sentences and sometimes an error too. For the general failure and stop reasons, the error is more specific and is shown alone.
func whyOf(reason, words, failed string) string {
	words, failed = strings.TrimSpace(words), strings.TrimSpace(failed)
	general := reason == "unknown" || reason == "stopped" || reason == "cancelled"
	if words == "" || failed == "" || general || strings.Contains(failed, words) {
		return kit.Or(failed, words)
	}
	return words + " " + failed
}

// resendable reports whether the server can send a message again. The message must have ended without an answer, must come from here,
// and must not be an answer or a note. If the bot may have acted on it already, it cannot be sent again.
func resendable(m *botsv1.Message) bool {
	switch {
	case !ended(m), m.GetStatus() == statusSettled, m.GetReason() == reasonUnknown:
		return false
	case m.GetCategory() == "answer", m.GetCategory() == "note", m.GetFromKind() == "peer":
		return false
	}
	return true
}

// deliveryOf describes a delivery's state.
func deliveryOf(d *botsv1.Delivery) (string, style.Tone) {
	switch d.GetState() {
	case "queued":
		return kit.T("Waiting"), style.Secondary
	case "claimed":
		return kit.T("Retrying soon"), style.Secondary
	case "working":
		return kit.T("Answering"), style.Primary
	case "waiting_on_you":
		if d.GetWaitingOn() == "approval" {
			return kit.T("Needs your approval"), style.Warning
		}
		return kit.T("Needs your answer"), style.Warning
	case "failed":
		switch d.GetReason() {
		case "stopped", "cancelled":
			return kit.T("Stopped"), style.Warning
		case reasonUnknown:
			return kit.T("Outcome unknown"), style.Warning
		}
		return kit.T("Failed"), style.Danger
	}
	return kit.Humanize(d.GetState()), style.Neutral
}
