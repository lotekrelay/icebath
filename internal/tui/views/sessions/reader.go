package sessions

import (
	"context"
	"slices"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Transcript views that the server can page through.
const (
	viewShown  = "display"
	viewActive = "active"
	viewAll    = "all"
)

const (
	pageSize   = 60  // Messages per page
	toolRunes  = 800 // Characters to load per tool result. The message's page shows the complete result.
	pagesAhead = 20  // Maximum number of pages to read after a prompt to reach a search match
)

// transcriptProps are the props for transcript.
type transcriptProps struct {
	sessionProps
	at   *readPlace[readShape]
	from int64 // Prompt ID to start at, or 0 to start at the end
	hit  int64 // Message ID to select after that prompt, or 0 to select the prompt
}

// startingAt returns the props for a transcript on its own page. The transcript starts at the prompt from and selects the message hit.
func startingAt(of sessionProps, from, hit int64) transcriptProps {
	return transcriptProps{sessionProps: of, from: from, hit: hit, at: newReadPlace(readShape{view: viewShown, chain: true})}
}

// readPlace is the user's position in a session's messages, together with the messages that were read.
type readPlace[S any] struct {
	shape    *state.Store[S]        // Which messages to show
	read     *state.Store[*reading] // Messages read so far, or nil to start over
	selected *state.Store[string]   // The selected message's key
}

// newReadPlace returns the place for a reader that has not read any messages yet.
func newReadPlace[S any](shape S) *readPlace[S] {
	return &readPlace[S]{shape: state.NewStore(shape), read: state.NewStore((*reading)(nil)), selected: state.NewStore("")}
}

// useReading returns a reader's messages and calls begin to read the first page. The again function starts over, and the add function
// wraps a turn that adds a page.
func useReading[S any](c *state.Ctx, at *readPlace[S], begin func(ctx context.Context) (*reading, error)) (
	read kit.Query[*reading], again func(), add func(turn func(ctx context.Context, r *reading) (*reading, error)) func(ctx context.Context) error,
) {
	read = kit.UseQuery(c, func(ctx context.Context) (*reading, error) {
		if r := at.read.Get(); r != nil {
			return r, nil
		}
		r, err := begin(ctx)
		if err == nil {
			at.read.Set(r)
		}
		return r, err
	})
	again = func() {
		at.read.Set(nil)
		read.Reload()
	}
	useReload(c, again, state.Use(c, at.shape))
	add = func(turn func(ctx context.Context, r *reading) (*reading, error)) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			from := read.Value
			next, err := turn(ctx, from)
			if err != nil {
				return err
			}
			// If the user has started over in the meantime, the old page is dropped.
			if at.read.Get() == from {
				next.grown = true
				at.read.Set(next)
				read.Reload()
			}
			return nil
		}
	}
	return read, again, add
}

// reading has consecutive messages from a transcript, with the positions for loading the pages around them.
type reading struct {
	items    []*sessionsv1.Message
	cursor   string // Cursor for loading the next page, or empty if there are no more pages
	hasOlder bool
	newer    int32 // Number of messages before the next newer page
	hasNewer bool
	total    int32  // Number of messages in the whole transcript, or 0 if unknown
	revision int64  // The stored messages' revision
	note     string // A note to show above the messages
	grown    bool   // More pages were added after the first read
}

// readShape selects the transcript that a reader shows.
type readShape struct {
	view  string // One of the views above
	chain bool   // Also reads the conversation's earlier parts
}

// page requests one transcript page.
func (p transcriptProps) page(ctx context.Context, env *kit.Env, shape readShape, set func(*sessionsv1.PageRequest)) (
	*sessionsv1.PageResponse, error,
) {
	request := &sessionsv1.PageRequest{
		Id: p.id, Profile: p.profile, View: shape.view, Limit: new(int32(pageSize)), IncludeLineage: shape.chain, ToolPreviewChars: toolRunes,
	}
	set(request)
	return stored(env).Page(ctx, request)
}

// begin reads the first page, which is either the page at the starting prompt or the newest page.
func (p transcriptProps) begin(ctx context.Context, env *kit.Env, shape readShape) (*reading, error) {
	note := ""
	if p.from > 0 {
		at, err := stored(env).Jump(ctx, &sessionsv1.JumpRequest{
			Id: p.id, Profile: p.profile, Message: p.from, Limit: pageSize, ToolPreviewChars: toolRunes,
		})
		if err != nil {
			return nil, err
		}
		if at.GetFound() {
			r := &reading{
				items: at.GetMessages(), cursor: at.GetNextCursor(), hasOlder: at.GetHasOlder(),
				newer: at.GetOffset() + at.GetReturned(), hasNewer: at.GetHasNewer(), total: at.GetTotal(),
			}
			for range pagesAhead {
				if p.hit == 0 || !r.hasNewer || r.has(p.hit) {
					break
				}
				if r, err = p.ahead(ctx, env, shape, r); err != nil {
					return nil, err
				}
			}
			return r, nil
		}
		note = kit.T("That message is no longer in the transcript, so you see the end of the transcript instead.")
	}
	last, err := p.page(ctx, env, shape, func(r *sessionsv1.PageRequest) { r.Latest = true })
	if err != nil {
		return nil, err
	}
	return &reading{items: last.GetMessages(), cursor: last.GetNextCursor(), hasOlder: last.GetHasMore(), note: note}, nil
}

// behind adds the page before the messages that were read.
func (p transcriptProps) behind(ctx context.Context, env *kit.Env, shape readShape, r *reading) (*reading, error) {
	more, err := p.page(ctx, env, shape, func(q *sessionsv1.PageRequest) { q.Latest, q.Before = true, r.cursor })
	if err != nil {
		return nil, err
	}
	next := *r
	next.items = slices.Concat(more.GetMessages(), r.items)
	next.cursor, next.hasOlder = more.GetNextCursor(), more.GetHasMore()
	return &next, nil
}

// ahead adds the page after the messages that were read.
func (p transcriptProps) ahead(ctx context.Context, env *kit.Env, shape readShape, r *reading) (*reading, error) {
	more, err := p.page(ctx, env, shape, func(q *sessionsv1.PageRequest) { q.Offset = r.newer })
	if err != nil {
		return nil, err
	}
	next := *r
	next.items = slices.Concat(r.items, more.GetMessages())
	next.newer, next.hasNewer = r.newer+int32(len(more.GetMessages())), more.GetHasMore()
	return &next, nil
}

// has reports whether a message was read.
func (r *reading) has(id int64) bool {
	return slices.ContainsFunc(r.items, func(m *sessionsv1.Message) bool { return m.GetId() == id })
}

// transcript shows a session page by page, starting at its end or at one of its prompts.
var transcript = component.New(func(c *state.Ctx, props transcriptProps) element.Node {
	env := kit.Use(c)
	shape := props.at.shape
	looks := state.Use(c, shape)
	read, again, add := useReading(c, props.at, func(ctx context.Context) (*reading, error) { return props.begin(ctx, env, shape.Get()) })
	now := read.Value
	// A transcript that starts at its end follows the session until the user loads more pages.
	useChanged(c, props.id, func() {
		if r := props.at.read.Get(); props.from == 0 && (r == nil || !r.grown) {
			again()
		}
	})
	behind := func(ctx context.Context, r *reading) (*reading, error) { return props.behind(ctx, env, shape.Get(), r) }
	ahead := func(ctx context.Context, r *reading) (*reading, error) { return props.ahead(ctx, env, shape.Get(), r) }
	about := ""
	if now != nil {
		about = kit.N(len(now.items), "Showing %d message.", "Showing %d messages.", len(now.items))
		if now.total > 0 {
			about = kit.T("Showing %d of %d messages.", len(now.items), now.total)
		}
		about = viewSaid(looks) + " " + about
	}
	return kit.Body(kit.BodyProps{
		About: about, Plain: true, Group: kit.T("Transcript"),
		Actions: []kit.Action{
			{Label: kit.T("Older messages"), Key: "[", Disabled: now == nil || !now.hasOlder, Run: add(behind)},
			{Label: kit.T("Newer messages"), Key: "]", Hidden: props.from == 0, Disabled: now == nil || !now.hasNewer, Run: add(ahead)},
			{Label: kit.T("Change view"), Key: "v", Hidden: props.from > 0, Do: func() { pickView(env, shape) }},
			{Label: kit.T("This part only"), Key: "w", Hidden: props.from > 0 || !looks.chain, Do: func() {
				shape.Update(func(s readShape) readShape { s.chain = false; return s })
			}},
			{Label: kit.T("Whole conversation"), Key: "w", Hidden: props.from > 0 || looks.chain, Do: func() {
				shape.Update(func(s readShape) readShape { s.chain = true; return s })
			}},
			{Label: kit.T("Reload"), Key: "r", Do: again},
			{Label: kit.T("Open in the chat"), Key: "c", Hidden: props.from == 0, Do: openSession(env, props.id, props.profile)},
		},
	}, kit.Load(read, func(*reading) element.Node {
		var note element.Node
		if now.note != "" {
			note = kit.Banner(style.Warning, now.note)
		}
		return column(note, focused(messages(messagesProps{
			sessionProps: props.sessionProps, items: now.items, selected: props.at.selected, end: props.from == 0,
			first: []int64{props.hit, props.from},
		})))
	}))
})

// viewSaid describes the messages that a reader shows.
func viewSaid(s readShape) string {
	switch s.view {
	case viewActive:
		return kit.T("These are the messages the model uses.")
	case viewAll:
		return kit.T("These are all messages in the session, including messages that were taken back.")
	}
	return kit.T("This is the conversation that the chat shows.")
}

// pickView asks which messages to show.
func pickView(env *kit.Env, shape *state.Store[readShape]) {
	env.Choose(kit.Choosing{
		Title: kit.T("Which messages to show"),
		Options: []kit.Choice{
			{Value: viewShown, Label: kit.T("The conversation"), About: kit.T("The messages in the chat")},
			{Value: viewActive, Label: kit.T("Model context"), About: kit.T("The messages that count for the next reply, after summaries")},
			{Value: viewAll, Label: kit.T("Everything"), About: kit.T("Includes messages that were taken back or summarized")},
		},
		Pick: func(_ context.Context, view string) error {
			shape.Update(func(s readShape) readShape { s.view = view; return s })
			return nil
		},
	})
}

// storeShape selects how to read the stored messages.
type storeShape struct {
	oldest   bool // Reads forward from the oldest message instead of backward from the newest
	pictures bool // Loads pictures with the messages
}

// storedProps are the props for storedMessages.
type storedProps struct {
	sessionProps
	at *readPlace[storeShape]
}

// storedMessages shows a session's messages directly from the store, including the handoffs that a summary leaves for the model.
var storedMessages = component.New(func(c *state.Ctx, props storedProps) element.Node {
	env := kit.Use(c)
	shape, looks := props.at.shape, state.Use(c, props.at.shape)
	page := func(ctx context.Context, from *reading) (*reading, error) {
		s := shape.Get()
		answer, err := stored(env).Stored(ctx, &sessionsv1.StoredRequest{
			Id: props.id, Profile: props.profile, Cursor: from.cursor, Latest: !s.oldest, InlineImages: s.pictures,
		})
		if err != nil {
			return nil, err
		}
		next := &reading{
			items: answer.GetMessages(), cursor: answer.GetNextCursor(), hasOlder: answer.GetHasMore(), revision: answer.GetRevision(),
		}
		switch {
		case from.cursor == "":
		case answer.GetRestarted():
			next.note = kit.T("The stored messages have changed since the last page, so reading started over.")
		case s.oldest:
			next.items = slices.Concat(from.items, next.items)
		default:
			next.items = slices.Concat(next.items, from.items)
		}
		return next, nil
	}
	read, again, add := useReading(c, props.at, func(ctx context.Context) (*reading, error) { return page(ctx, &reading{}) })
	now := read.Value
	about := kit.T("These are the messages in the store, including the handoffs that a summary leaves for the model.")
	if now != nil {
		about += " " + kit.N(len(now.items), "Showing %d message at revision %d.", "Showing %d messages at revision %d.", len(now.items), now.revision)
	}
	next := kit.Action{Label: kit.T("Older messages"), Key: "[", Disabled: now == nil || !now.hasOlder || now.cursor == ""}
	turn := kit.Action{Label: kit.T("Start from oldest"), Key: "w"}
	if looks.oldest {
		// Reading forward never ends because the same cursor also finds messages that are added later.
		next = kit.Action{Label: kit.T("Newer messages"), Key: "]", Disabled: now == nil}
		turn.Label = kit.T("Start from newest")
	}
	next.Run = add(page)
	turn.Do = func() { shape.Update(func(s storeShape) storeShape { s.oldest = !s.oldest; return s }) }
	pictures := kit.Action{Label: kit.T("Show pictures"), Key: "p", Do: func() {
		shape.Update(func(s storeShape) storeShape { s.pictures = !s.pictures; return s })
	}}
	if looks.pictures {
		pictures.Label = kit.T("Hide pictures")
	}
	return kit.Body(kit.BodyProps{
		About: about, Plain: true, Group: kit.T("Stored messages"),
		Actions: []kit.Action{next, turn, pictures, {Label: kit.T("Reload"), Key: "r", Do: again}},
	}, kit.Load(read, func(*reading) element.Node {
		var note element.Node
		if now.note != "" {
			note = kit.Banner(style.Warning, now.note)
		}
		return column(note, focused(messages(messagesProps{
			sessionProps: props.sessionProps, items: now.items, selected: props.at.selected, end: !looks.oldest,
		})))
	}))
})
