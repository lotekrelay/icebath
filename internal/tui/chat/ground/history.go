package ground

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/log"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// What the argument of the history panel opens.
const (
	atMessage    = "at:"
	atNumber     = "message " // Then the number /rewind gives the message.
	atCheckpoint = "checkpoint:"
	checkpointed = "checkpoints"
	storage      = "storage"
)

// historyView shows the person's messages and the checkpoints in two tabs, and over them what is open: the conversation at a message, a
// checkpoint, or the store of the checkpoints.
var historyView = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	tab, show := state.UseState(c, "messages")
	message, reading := strings.CutPrefix(chat.About, atMessage)
	number, numbered := strings.CutPrefix(chat.About, atNumber)
	hash, saved := strings.CutPrefix(chat.About, atCheckpoint)
	stored := chat.About == storage
	state.UseLayoutEffect(c, func() state.Cleanup {
		if chat.About != "" && !reading && !numbered {
			show(checkpointed)
		}
		return nil
	}, state.On(chat.About))
	if chat.ID == "" {
		return note("History", "This conversation has no messages yet. What you send shows here, and you can go back to any of it.")
	}
	var over element.Node
	switch {
	case reading:
		id, _ := strconv.ParseInt(message, 10, 64)
		over = reader(id).Key(chat.About)
	case numbered:
		over = readerOf(number).Key(chat.About)
	case saved:
		over = checkpointPage(wanted{hash: hash}).Key(chat.About)
	case stored:
		over = storePage()
	case chat.About != "" && chat.About != checkpointed:
		if ref, file, one := rollbackOf(chat.About); one {
			over = referred(wanted{ref, file}).Key(chat.About)
		}
	}
	return element.Fragment(over, element.Activity(over == nil, component.Col(component.Props{Style: ui.Fill}, ui.Parts("History", state.Bind(tab, show),
		ui.Part{ID: "messages", Label: "Your messages", Content: messages()},
		ui.Part{ID: checkpointed, Label: "Checkpoints", Content: checkpoints()}))))
})

// said is a message of the person, somewhere in the conversation and what it continues.
type said struct {
	id      int64
	here    bool   // The model still reads it, so the conversation can go back to it.
	session string // The session that stores it.
	at      time.Time
	text    string
	whole   bool // text is all of it, and not a preview.
	media   bool // Something other than text went with it.
	later   int  // How many messages of the person came after it.
}

// useSaid is a hook that reads the person's messages, the oldest first.
func useSaid(c *state.Ctx) link.Data[[]said] {
	chat := state.Use(c, thread.Current)
	entries := 0
	if talk, has := chat.Now(); has {
		entries = len(talk.Entries())
	}
	return useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) ([]said, error) {
		return readSaid(ctx, conn, chat.Profile, chat.ID)
	}, chat.ID, chat.Profile), entries, chat.Busy())
}

// readSaid joins the timeline, which covers every continuation, with the prompts the session can go back to, which carry the whole text.
func readSaid(ctx context.Context, conn link.Conn, profile, id string) ([]said, error) {
	sessions := sessionsv1connect.NewSessionServiceClient(conn)
	var all []said
	for after, more := int64(0), true; more; {
		page, err := sessions.Timeline(ctx, &sessionsv1.TimelineRequest{Id: id, Profile: profile, After: after})
		if err != nil {
			return nil, err
		}
		for _, e := range page.GetEntries() {
			if !e.GetSummary() {
				all = append(all, said{id: e.GetMessage(), session: e.GetSessionId(), at: e.GetTime().AsTime().Local(), text: e.GetPreview()})
			}
		}
		after, more = page.GetNext(), page.GetMore() && page.GetNext() > after
	}
	prompts, err := sessions.Prompts(ctx, &sessionsv1.PromptsRequest{Id: id, Profile: profile, Limit: int32(len(all) + 1)})
	if err != nil {
		return nil, err
	}
	return joined(all, prompts.GetPrompts()), nil
}

// joined marks the messages the model still reads and gives them their whole text. all is the oldest first. The prompts name a message a
// summary kept by another ID than the timeline does, and neither gives the other's, so the time it was sent at is what both have.
func joined(all []said, prompts []*sessionsv1.Prompt) []said {
	by := map[time.Time]*sessionsv1.Prompt{}
	for _, p := range prompts {
		by[p.GetTime().AsTime()] = p
	}
	for i := range all {
		all[i].later = len(all) - 1 - i
		if p := by[all[i].at.UTC()]; p != nil {
			all[i].text, all[i].whole, all[i].media, all[i].here = p.GetText(), true, p.GetMedia(), true
		}
	}
	return all
}

// useMessage is a hook that returns what can be done with a message: go back to it, branch from it, copy it.
func useMessage(c *state.Ctx) func(m said) []ui.Command {
	chat, words, program := state.Use(c, thread.Current), link.Words(c), state.Use(c, app.Current)
	back := link.Do(c, link.Act[said]{Name: "Go back to the message", Ask: func(m said) *link.Question { return rewindQuestion(words, m) },
		Call: func(context.Context, link.Conn, said) (link.Outcome, error) { return link.Outcome{}, nil },
		Done: func(m said, _ link.Outcome) { chat.Write(thread.Draft{Text: m.text, Edits: m.id}) }})
	branch := link.Task(c, link.Job[said, thread.Draft]{Name: "Branch from the message", Run: func(ctx context.Context, w *icebath.Client, m said, _ func(thread.Draft)) (link.Outcome, error) {
		text, err := wholeText(ctx, link.ConnOf(ctx, w), chat.Profile, m)
		if err != nil {
			return link.Outcome{}, err
		}
		session, err := w.Reread(m.session, link.In(ctx, chat.Profile))(ctx)
		if err != nil {
			return link.Outcome{}, err
		}
		made, err := thread.Branch(ctx, w, session, m.id)
		if err != nil {
			return link.Outcome{}, err
		}
		chat.OpenWith(chat.Profile, made.GetId(), thread.Draft{Text: text})
		return link.Did("This is a new conversation with everything before that message. Its text waits in the message field."), nil
	}})
	copied := link.Do(c, link.Act[said]{Name: "Copy the message", Call: func(ctx context.Context, conn link.Conn, m said) (link.Outcome, error) {
		text, err := wholeText(ctx, conn, chat.Profile, m)
		if err == nil {
			err = program.Clipboard().Write(text)
		}
		return link.Did("The message is on the clipboard."), err
	}})
	return func(m said) []ui.Command {
		rewind := ui.Do("Go back", "e", back, m)
		rewind.Description = "Its text returns to the message field, and what came after it goes once you send."
		switch {
		case !m.here:
			rewind.Disabled, rewind.Description = true, "This message was summarized, so the conversation cannot go back to it. Branch from it to go on from there."
		case chat.Busy():
			rewind.Disabled, rewind.Description = true, "A reply is running. Stop it first."
		case !chat.Mine():
			rewind.Disabled, rewind.Description = true, "Another window writes to this conversation."
		}
		split := ui.Do("Branch", "b", branch, m)
		split.Description = "A new conversation with everything before this message."
		return []ui.Command{rewind, split, ui.Do("Copy", "c", copied, m)}
	}
}

// rewindQuestion says what going back to a message means, before anything happens.
func rewindQuestion(words *lang.Language, m said) *link.Question {
	goes := "the message and its reply leave the conversation"
	if m.later > 0 {
		goes = "the message, its reply and everything after it leave the conversation, " + count(words, int64(m.later), "later message", "later messages") + " of yours included"
	}
	text := "Its text returns to the message field for you to change. Once you send it, " + goes + ".\n\nNothing goes before you send. Files the agent changed stay as they are. The checkpoints can bring them back."
	if m.media {
		text += "\n\nThe images that went with the message do not come back. Attach them again."
	}
	return &link.Question{Title: "Go back to the message of " + words.Clock(m.at) + "?", Text: text, Yes: "Go back"}
}

// wholeText returns the full text of a message. The timeline gives only the start of one that was summarized.
func wholeText(ctx context.Context, conn link.Conn, profile string, m said) (string, error) {
	if m.whole {
		return m.text, nil
	}
	got, err := sessionsv1connect.NewSessionServiceClient(conn).Jump(ctx, &sessionsv1.JumpRequest{Id: m.session, Profile: profile, Message: m.id, Limit: 1})
	if err != nil {
		return "", err
	}
	if len(got.GetMessages()) == 0 {
		return "", link.Judge(false, "The message is no longer stored.", "")
	}
	first := got.GetMessages()[0]
	return cmp.Or(first.GetShown(), first.GetText()), nil
}

// messages lists the person's messages under their days, with the cursor on the newest.
var messages = component.View(func(c *state.Ctx) element.Node {
	return ui.Show(useSaid(c), func(all []said) element.Node {
		if len(all) == 0 {
			return note("Your messages", "This conversation has no messages of yours.")
		}
		return messageList(all)
	})
})

func (m said) key() string { return strconv.FormatInt(m.id, 10) }

var messageList = component.New(func(c *state.Ctx, all []said) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	list := state.UseRef(c, component.ListHandle{})
	newest := all[len(all)-1].key()
	selected, choose := state.UseState(c, newest)
	commands := useMessage(c)
	ui.UseArrival(c, func() ui.Target { return list.Current })
	useReturn(c, list)
	at := slices.IndexFunc(all, func(m said) bool { return m.key() == selected })
	if at < 0 {
		at = len(all) - 1
	}
	open := func(m said) { chat.Show(thread.History, atMessage+m.key()) }
	look := ui.Can("Read", "enter", func() { open(all[at]) })
	look.Description = "Shows the conversation from this message on."
	can := append([]ui.Command{look}, commands(all[at])...)
	ui.UseCommands(c, can[1:]...)
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		component.List(component.ListProps[said]{Ref: list, Label: "Your messages", Items: all, ItemKey: said.key, ItemText: func(m said) string { return m.text }, ScrollMargin: 1, FollowEnd: true,
			Selected: state.Bind(all[at].key(), choose), Style: ui.Fill, Group: func(m said) string { return dayOf(words, m.at) }, Filter: component.Filter{Show: len(all) > 8, Placeholder: "Filter your messages"},
			OnActivate: func(e component.Entry[said]) { open(e.Item) },
			Render: func(e component.Entry[said]) element.Node {
				text := element.Node(component.Text(oneLine(e.Item.text), ui.Line, ui.Fill))
				if !e.Item.here {
					text = ui.Quiet(oneLine(e.Item.text), ui.Line, ui.Fill)
				}
				return component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero}, ui.Quiet(words.Clock(e.Item.at), style.Style{Width: 8, FlexShrink: style.Off, TextWrap: style.WrapNone}), text)
			}}),
		aboutMessage(words, all[at]), foot(can...))
})

// aboutMessage shows more of the selected message than its line has room for.
func aboutMessage(words *lang.Language, m said) element.Node {
	note := ""
	switch {
	case !m.here:
		note = "Summarized since. The model reads the summary in its place."
	case m.media:
		note = "Sent with an attachment."
	}
	var about element.Node
	if note != "" {
		about = ui.Quiet(note, ui.Prose)
	}
	return component.Col(component.Props{FlexShrink: style.Off, When: style.When{style.MaxHeight(14): {Display: style.DisplayNone}}},
		component.Box(component.Props{MaxHeight: 3, Overflow: style.OverflowHidden}, component.Text(m.text, ui.Prose)), about)
}

// dayOf names the day of a time.
func dayOf(words *lang.Language, at time.Time) string {
	now := time.Now()
	switch at.Format(time.DateOnly) {
	case now.Format(time.DateOnly):
		return "Today"
	case now.AddDate(0, 0, -1).Format(time.DateOnly):
		return "Yesterday"
	}
	return words.Date(at)
}

// readerOf opens the reader at the message /rewind gives a number, which counts the person's messages in this session from the oldest.
var readerOf = component.New(func(c *state.Ctx, number string) element.Node {
	chat := state.Use(c, thread.Current)
	return ui.Show(useSaid(c), func(all []said) element.Node {
		own := slices.DeleteFunc(slices.Clone(all), func(m said) bool { return m.session != chat.ID })
		n, err := strconv.Atoi(strings.TrimSpace(number))
		if err != nil || n < 1 || n > len(own) {
			return sheet("History", ui.Status(ui.Attention, "There is no message "+number+" of yours in this conversation. Esc goes back to the ones there are."))
		}
		return reader(own[n-1].id).Key(own[n-1].key())
	})
})

// pageOf is how many messages the reader reads at a time.
const pageOf = 40

// window is a run of the messages a person sees, and where it stands among all of them.
type window struct {
	all        []*sessionsv1.Message
	start, end int // The run is all[start:end] of the conversation.
	total      int
	target     string // The UID of the message the reader was opened on.
}

// reader shows the conversation around one message, and reads on in both directions.
var reader = component.New(func(c *state.Ctx, id int64) element.Node {
	chat := state.Use(c, thread.Current)
	first := link.Load(c, func(ctx context.Context, conn link.Conn) (window, error) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Jump(ctx, &sessionsv1.JumpRequest{Id: chat.ID, Profile: chat.Profile, Message: id, Limit: pageOf, ToolPreviewChars: 2000})
		if err != nil {
			return window{}, err
		}
		if !got.GetFound() {
			return window{}, link.Judge(false, "This message is no longer in the conversation.", "")
		}
		return window{got.GetMessages(), int(got.GetOffset()), int(got.GetOffset() + got.GetReturned()), int(got.GetTotal()), got.GetMessages()[0].GetUid()}, nil
	}, id, chat.ID, chat.Profile)
	return ui.Show(first, func(w window) element.Node { return readerPage(readerProps{w, id}) })
})

type readerProps struct {
	first window
	id    int64
}

var readerPage = component.New(func(c *state.Ctx, p readerProps) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	now := state.UseBinding(c, state.Default(p.first))
	host := state.UseRef[*element.Host](c, nil)
	ui.UseArrival(c, func() ui.Target { return host.Current })
	read := link.Do(c, link.Act[bool]{Name: "Read more of the conversation", Inline: true, Call: func(ctx context.Context, conn link.Conn, older bool) (link.Outcome, error) {
		w := now.Get()
		from, most := w.end, pageOf
		if older {
			from = max(w.start-pageOf, 0)
			most = w.start - from
		}
		page, err := sessionsv1connect.NewSessionServiceClient(conn).Page(ctx, &sessionsv1.PageRequest{Id: chat.ID, Profile: chat.Profile, View: "display", IncludeLineage: true,
			Offset: int32(from), Limit: new(int32(most)), ToolPreviewChars: 2000})
		if err != nil {
			return link.Outcome{}, err
		}
		now.Update(func(w window) window {
			if older {
				w.all, w.start = append(slices.Clone(page.GetMessages()), w.all...), from
			} else {
				w.all, w.end = append(slices.Clip(w.all), page.GetMessages()...), from+len(page.GetMessages())
				w.total = max(w.total, w.end)
			}
			return w
		})
		return link.Outcome{}, nil
	}})
	w := now.Get()
	// Older messages go above what the person reads, so what they read keeps its place on screen.
	held := state.UseRef(c, 0)
	inside := state.UseRef[*element.Host](c, nil)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if added := len(w.all) - held.Current; held.Current > 0 && w.start < p.first.start && added > 0 {
			inside.Current.ScrollIntoView(style.Start)
		}
		held.Current = len(w.all)
		return nil
	}, state.On(w.start))

	older, newer := ui.Do("Older", "o", read, true), ui.Do("Newer", "n", read, false)
	older.Disabled, newer.Disabled = older.Disabled || w.start == 0, newer.Disabled || w.end >= w.total
	go2 := ui.Can("In the conversation", "t", func() { chat.OpenAt(chat.Profile, chat.ID, p.id) })
	go2.Description = "Scrolls the conversation to this message."
	ui.UseCommands(c, older, newer, go2)
	split := slices.IndexFunc(w.all, func(m *sessionsv1.Message) bool { return m.GetUid() == p.first.target })
	split = max(split, 0)
	return ui.Page(nil,
		ui.Quiet("Messages "+words.Number(w.start+1)+" to "+words.Number(w.end)+" of "+words.Number(w.total), style.Style{FlexShrink: style.Off}),
		component.ScrollView(component.ScrollViewProps{Ref: host, Label: "The conversation from here", Focusable: true, Style: ui.Fill},
			component.Col(component.Props{Key: "before", FlexShrink: style.Off}, log.Messages(w.all[:split])),
			component.Col(component.Props{Key: "from", Ref: inside, FlexShrink: style.Off}, log.Messages(w.all[split:]))),
		ui.Outcome(read), foot(older, newer, go2))
})
