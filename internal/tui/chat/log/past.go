package log

import (
	"context"
	"fmt"

	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

const (
	pageSize   = 120  // How many stored messages of an earlier part load at a time.
	pageChars  = 4000 // How much of a long result loads with them. The reader has the rest.
	seekSize   = 500  // How many messages a search for one looks through at a time.
	pageBefore = 40   // How many messages show before the one a search led to.
)

// stretch is a run of stored messages of the whole conversation, across everything that was summarized.
type stretch struct {
	messages []*sessionsv1.Message
	from     int  // How many come before it.
	more     bool // More come after it.
	anchor   int64
	align    style.Align
}

// want says which stored messages to load.
type want struct {
	at     spot // The message to find, or none.
	before bool // Show what comes before the message rather than around it.
	from   int  // Where to start when no message is named.
	joins  int  // -1 puts them before those that show, and 1 after.
}

// past is an earlier part of the conversation that shows in place of the live transcript.
type past struct {
	stretch
	marked int64  // The message a search led to.
	seq    string // Changes with what shows.
	asked  int
	busy   bool

	load  func(want)
	leave func()
	at    spot
	live  int64 // The first stored message of the live transcript.

	earlier bool // Messages come before the live transcript, which can hold the whole conversation or only what followed the last summary.
}

func (p *past) shown() bool { return p.messages != nil }

// usePast is a hook that keeps the earlier part. A message the person asked to see is looked for when the live transcript does not have it.
func usePast(c *state.Ctx, chat thread.Chat) *past {
	kept := state.UseRef(c, stretch{})
	look := func(ctx context.Context, w *icebath.Client, ask want, tell func(stretch)) (link.Outcome, error) {
		sessions := sessionsv1connect.NewSessionServiceClient(link.ConnOf(ctx, w))
		page := func(from, most int) (*sessionsv1.PageResponse, error) {
			limit := int32(most)
			return sessions.Page(ctx, &sessionsv1.PageRequest{Id: ask.at.session, Profile: ask.at.profile, View: "display", IncludeLineage: true,
				Offset: int32(from), Limit: &limit, ToolPreviewChars: pageChars})
		}
		from, most := ask.from, pageSize
		if id := ask.at.message; id != 0 {
			at := -1
			for start := 0; at < 0; start += seekSize {
				got, err := page(start, seekSize)
				if err != nil {
					return link.Outcome{}, err
				}
				for i, m := range got.GetMessages() {
					if m.GetId() == id {
						at = start + i
						break
					}
				}
				if at < 0 && !got.GetHasMore() {
					return link.Judge(false, "This message is no longer part of the conversation.", ""), nil
				}
			}
			if from = max(at-pageBefore, 0); ask.before {
				from = max(at-pageSize, 0)
				if most = at - from; most == 0 {
					return link.Judge(false, "Nothing comes before this.", ""), nil
				}
			}
		}
		if from < 0 {
			most, from = most+from, 0
		}
		got, err := page(from, most)
		if err != nil {
			return link.Outcome{}, err
		}
		now, was := stretch{messages: got.GetMessages(), from: from, more: got.GetHasMore() || ask.before}, kept.Current
		switch {
		case ask.joins < 0 && len(was.messages) > 0:
			now.anchor, now.align = was.messages[0].GetId(), style.Start
			now.messages, now.more = append(now.messages, was.messages...), was.more
		case ask.joins > 0:
			now.messages, now.from = append(was.messages[:len(was.messages):len(was.messages)], now.messages...), was.from
		case ask.before && len(now.messages) > 0:
			now.anchor, now.align = now.messages[len(now.messages)-1].GetId(), style.End
		}
		tell(now)
		return link.Outcome{}, nil
	}
	job := link.Task(c, link.Job[want, stretch]{Name: "Look further back", Run: func(ctx context.Context, w *icebath.Client, ask want, tell func(stretch)) (link.Outcome, error) {
		out, err := look(ctx, w, ask, tell)
		if ctx.Err() != nil {
			return link.Outcome{}, nil // The person went back to the newest line.
		}
		return out, err
	}})
	p := &past{stretch: job.State(), marked: chat.At.Message, asked: chat.At.Seq, busy: job.Pending(), load: job.Run,
		at: spot{profile: chat.Profile, session: chat.ID}, leave: func() { job.Cancel(); job.Clear() }}
	p.seq = fmt.Sprint(p.from, " ", len(p.messages))
	state.UseLayoutEffect(c, func() state.Cleanup { kept.Current = p.stretch; return nil }, state.On(p.seq))

	now, has := chat.Now()
	held := false
	if has {
		for _, e := range now.Entries() {
			if id := e.Message.GetId(); id != 0 {
				if p.live == 0 {
					p.live = id
				}
				if held = id == p.marked; held {
					break
				}
			}
		}
	}
	continued := chat.State().GetRelation() == "continuation" || chat.State().GetCompressions() > 0
	first := link.Load(c, func(ctx context.Context, conn link.Conn) (int64, error) {
		if !continued || p.live == 0 {
			return p.live, nil
		}
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Page(ctx, &sessionsv1.PageRequest{Id: chat.ID, Profile: chat.Profile, View: "display", IncludeLineage: true, Limit: new(int32(1))})
		if err != nil || len(got.GetMessages()) == 0 {
			return 0, err
		}
		return got.GetMessages()[0].GetId(), nil
	}, chat.ID, chat.Profile, continued, p.live)
	// A failed read leaves the way back open, and taking it says what is wrong.
	start, known := first.Value()
	p.earlier = continued && p.live != 0 && (known && start != p.live || !known && first.Phase() == link.Broken)
	state.UseEffect(c, func() state.Cleanup {
		if has && p.marked != 0 && !held && !p.shown() {
			at := p.at
			at.message = p.marked
			p.load(want{at: at})
		}
		return nil
	}, state.On(has, p.marked, p.asked))
	return p
}

// older opens what comes before the live transcript.
func (p *past) older() {
	at := p.at
	at.message = p.live
	p.load(want{at: at, before: true})
}

// further loads the page a row at one end stands for.
func (p *past) further(r *row) {
	switch r.depth {
	case -1:
		p.load(want{at: p.at, from: p.from - pageSize, joins: -1})
	case 1:
		p.load(want{at: p.at, from: p.from + len(p.messages), joins: 1})
	default:
		p.leave()
	}
}

// around puts the ways on at both ends of the rows.
func (p *past) around(rows []*row) []*row {
	rows = append([]*row(nil), rows...)
	if p.from > 0 {
		rows[0] = &row{key: "earlier", kind: moreRow, depth: -1, text: "Earlier messages (" + grouped(p.from) + ")"}
	}
	if p.more {
		rows = append(rows, &row{key: "later", kind: moreRow, depth: 1, first: true, text: "Later messages"})
	}
	rows = append(rows, &row{key: "newest", kind: moreRow, text: "Back to the newest line"})
	return rows
}

// place returns the key of the row that shows the anchored message, or the turn it is folded into.
func (p *past) place(rows []*row) string {
	if p.anchor == 0 {
		return ""
	}
	key := ""
	for _, r := range rows {
		id := max(r.message.GetId(), r.result.GetId())
		if id != 0 && id <= p.anchor {
			key = r.key
		}
		if r.message.GetId() == p.anchor || r.result.GetId() == p.anchor {
			return r.key
		}
	}
	return key
}
