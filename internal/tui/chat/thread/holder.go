package thread

import (
	"cmp"
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// kinds are the words for the kinds of window the server tells apart.
var kinds = map[string]string{"webapp": "A browser", "desktop": "The desktop app", "mobile": "A phone", "cli": "A command line", icebath.KindTUI: "Another terminal"}

// useBar is a hook that puts into chat why no message goes to a conversation, where the server says that it is not because a connected window holds
// it. A window that lost its connection can come back for its conversations for a while, and the state comes again when that time is over.
func useBar(c *state.Ctx, chat *Chat) {
	s, words := chat.State(), link.Words(c)
	bar := s.GetWriteBar()
	foreign := bar == sessionsv1.WriteBar_WRITE_BAR_SERVER
	stored := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.Session, error) {
		if !foreign {
			return nil, nil
		}
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: chat.ID, Profile: chat.Profile})
		return got.GetSession(), err
	}, foreign, chat.ID, chat.Profile)
	switch bar {
	case sessionsv1.WriteBar_WRITE_BAR_CLAIMED:
		chat.barred = "The window that had this conversation lost its connection and can come back for it until " + words.Clock(s.GetClaimedUntil().AsTime().Local()) + "."
	case sessionsv1.WriteBar_WRITE_BAR_PROCESS:
		chat.barred = "Another icebath process has this conversation open."
	case sessionsv1.WriteBar_WRITE_BAR_SERVER:
		kept, _ := stored.Value()
		chat.barred = "This conversation takes no messages from a window."
		if whose := cmp.Or(kept.GetRelationTitle(), kept.GetSourceTitle(), named(cmp.Or(kept.GetSurface(), kept.GetSource()))); kept.GetRelation() == "subagent" {
			chat.barred = "This conversation belongs to a subagent."
		} else if whose != "" {
			chat.barred = "This conversation belongs to " + whose + "."
		}
	}
}

// named writes the name of a surface as a name: "Telegram".
func named(surface string) string {
	if surface == "" {
		return ""
	}
	return strings.ToUpper(surface[:1]) + strings.ReplaceAll(surface[1:], "_", " ")
}

// Held says why this window may not write to the conversation, in a sentence. holder is what [UseHolder] returned.
func (h Chat) Held(holder string) string {
	if h.barred != "" {
		return h.barred
	}
	return holder + " has this conversation open."
}

// Free reports whether no connected window holds the conversation although this one may not write to it.
func (h Chat) Free() bool { return h.barred != "" }

// UseHolder is a hook that says who holds the conversation when this window may not write to it, such as "A browser", and nothing while it may.
// The server names the kinds of the windows that show a conversation and not which of them holds it, so with more than one other it is "Another
// window".
func UseHolder(c *state.Ctx) string {
	chat := state.Use(c, Current)
	held := !chat.Mine()
	seen := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*serverv1.Viewer, error) {
		if !held {
			return nil, nil
		}
		got, err := serverv1connect.NewServerServiceClient(conn).Viewers(ctx, &serverv1.ViewersRequest{Profile: chat.Profile, SessionId: chat.ID})
		return got.GetViewers(), err
	}, held, chat.ID, chat.Profile, chat.State().GetHolder())
	if !held {
		return ""
	}
	all, _ := seen.Value()
	if words := kinds[other(all)]; words != "" {
		return words
	}
	return "Another window"
}

// other returns the kind of the one window that shows the conversation beside this one, empty when there is none or more than one.
func other(all []*serverv1.Viewer) string {
	kind, others, own := "", 0, false
	for _, v := range all {
		if v.GetKind() == icebath.KindTUI && !own {
			own = true // One of the terminals is this window.
			continue
		}
		kind, others = v.GetKind(), others+1
	}
	if others != 1 {
		return ""
	}
	return kind
}
