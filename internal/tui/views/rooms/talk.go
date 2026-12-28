package rooms

import (
	"context"
	"strconv"
	"time"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// logID is the conversation list's element ID, and fieldID is the message field's element ID.
const (
	logID   = "room-log"
	fieldID = "room-message"
)

// talkProps are the props of talkTab.
type talkProps struct {
	*followed
	draft    state.Binding[draft]
	steps    state.Binding[bool]   // Shows every step in a reply
	selected state.Binding[string] // Selected event
	show     func(tab string)      // Switches to another tab
}

// span is the range of conversation entries on the screen.
type span struct{ start, end int }

// talkTab shows a room's conversation. Below it are the items that need the user's attention and the message field.
var talkTab = component.New(func(c *state.Ctx, props talkProps) element.Node {
	env := kit.Use(c)
	r := props.room
	known := castOf(r.GetMembers(), props.events)
	shown := entries(props.events, props.steps.Get())
	log := state.UseRef(c, component.ListHandle{})
	field := state.UseRef(c, component.TextHandle{})
	at, setAt := state.UseState(c, span{start: 1})
	loading, setLoading := state.UseState(c, false)
	failed, setFailed := state.UseState(c, false)
	// The top entry at the time earlier events were requested. The list scrolls back to it after they load.
	top := state.UseRef(c, "")

	more := props.first() > 1 && !props.gone
	load := func() {
		if loading || !more {
			return
		}
		top.Current = ""
		if at.start == 0 && at.end < len(shown) && len(shown) > 0 {
			top.Current = keyOf(shown[0])
		}
		setLoading(true)
		setFailed(false)
		go func() {
			err := props.earlier(env.Life())
			setLoading(false)
			if err != nil {
				setFailed(true)
				env.Fail(kit.T("Load earlier events"), err)
			}
		}()
	}
	wait := time.Duration(-1)
	if more && !loading && !failed && at.start == 0 {
		wait = 150 * time.Millisecond
	}
	state.UseTimeout(c, wait, load)
	state.UseEffect(c, func() state.Cleanup {
		if top.Current != "" {
			log.Current.ScrollToItem(top.Current, style.Start)
			top.Current = ""
		}
		return nil
	}, state.On(props.first()))

	var current *entry
	for i := range shown {
		if keyOf(shown[i]) == props.selected.Get() {
			current = &shown[i]
		}
	}
	open := func(e entry) { env.Push(kit.T("Event"), eventPage(eventProps{entry: e, room: r, known: known})) }
	copied, spoken := "", ""
	var files []*roomsv1.File
	if current != nil {
		copied, _ = happened(current.event, known)
		_, files, _ = speech(current.event)
		if m := known[current.event.GetReply().GetCoordinates().GetMember()]; m != nil {
			spoken = m.GetHandle()
		}
	}
	steps := kit.Action{Label: kit.T("Show every step"), Key: "v", Do: func() { props.steps.Set(true) }}
	if props.steps.Get() {
		steps.Label, steps.Do = kit.T("Hide the steps"), func() { props.steps.Set(false) }
	}
	kit.UseActions(c, kit.T("Conversation"),
		kit.Action{Label: kit.T("Write"), Key: "w", Disabled: !live(r), Do: func() { field.Current.Focus() }},
		kit.Action{Label: kit.T("Reply to the member"), Key: "@", Disabled: spoken == "" || !live(r), Do: func() {
			props.draft.Update(func(d draft) draft { d.Text += "@" + spoken + " "; d.ID = ""; return d })
			field.Current.Focus()
		}},
		kit.Action{Label: kit.T("Attach a file"), Key: "u", Disabled: !live(r), Do: func() { pickUpload(env, r, props.draft) }},
		kit.Action{Label: kit.T("Save its files"), Key: "s", Disabled: len(files) == 0, Do: func() { saveFiles(env, r, files) }},
		kit.Action{Label: kit.T("Copy"), Key: "ctrl+y", Disabled: copied == "", Do: func() { env.Copy(copied) }},
		kit.Action{Label: kit.T("Earlier events"), Key: "[", Disabled: !more || loading, Do: load},
		steps,
	)

	var above element.Node
	if loading {
		above = component.Row(component.Props{Padding: style.XY(1, 0), FlexShrink: style.Off},
			component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Loading earlier events")}}))
	}
	var below element.Node
	if live(r) && !props.gone {
		below = composer(composerProps{room: r, uploads: props.uploads, draft: props.draft, field: field, leave: func() { log.Current.Focus() }})
	} else if !props.gone {
		below = kit.Quiet(closed(r))
	}
	return component.Col(component.Props{Style: kit.Fill},
		above,
		component.List(component.ListProps[entry]{
			Collection: component.Collection[entry]{
				Props: component.Props{ID: logID, Label: kit.T("Conversation"), Style: kit.Fill}, Ref: log,
				Items: shown, ItemKey: keyOf, Selected: props.selected, FollowEnd: true, ScrollMargin: 1,
				ItemText:   func(e entry) string { said, _ := happened(e.event, known); return said },
				OnActivate: func(e component.Entry[entry]) { open(e.Item) },
				OnRange:    func(start, end int) { setAt(span{start, end}) },
			},
			Render: func(e component.Entry[entry]) element.Node { return entryRow(e.Item, r, known) },
		}),
		attention(attentionProps{room: r, known: known, more: func() { props.show(tabWork) }}),
		below,
	)
})

// closed explains why nobody can write in a room from here.
func closed(r *roomsv1.Room) string {
	if r.GetDisbanded() != nil {
		return kit.T("The room was disbanded on %s. You can read its log for a while longer.", when(r.GetDisbanded()))
	}
	return kit.T("Another icebath hosts this room, and replies run there. Use that icebath to write in the room.")
}

// keyOf returns an entry's key in the list.
func keyOf(e entry) string {
	return strconv.FormatInt(e.event.GetSeq(), 10)
}

// entryRow draws a conversation entry: a message, a reply, or a line about another event.
func entryRow(e entry, r *roomsv1.Room, known cast) element.Node {
	text, files, said := speech(e.event)
	space := style.Edges{Left: 1, Right: 1}
	if e.apart {
		space.Top = 1
	}
	if !said {
		words, tone := happened(e.event, known)
		line := kit.Toned(words, tone)
		if tone == style.Neutral {
			line = kit.Quiet(words)
		}
		return component.Row(component.Props{Gap: 1, Padding: space},
			component.Box(component.Props{Style: kit.Fill}, line),
			component.Box(component.Props{FlexShrink: style.Off}, kit.Quiet(short(e.event.GetAt()))))
	}
	var body, carried, tools element.Node
	if text != "" {
		body = component.Markdown(component.MarkdownProps{Content: text})
	}
	if len(files) > 0 {
		words := kit.T("Files: %s", fileWords(files))
		if to := e.event.GetReply().GetTo(); len(to) > 0 {
			words = kit.T("Files for %s: %s", list(known.names(to)), fileWords(files))
		}
		carried = kit.Toned(words, style.Secondary)
	}
	if e.tools != nil {
		tools = kit.Quiet(kit.T("Used %s", toolWords(e.tools)))
	}
	about := short(e.event.GetAt())
	if thread := threadOf(e.event); thread != "" && thread != "main" {
		about = kit.T("%s, in the thread %s", about, thread)
	}
	return component.Col(component.Props{Padding: space},
		component.Row(component.Props{Gap: 1}, kit.Badge(speaker(e.event, known), speakerTone(e.event, r.GetMembers())), kit.Quiet(about)),
		body, carried, tools)
}

// threadOf returns the message's or reply's thread.
func threadOf(e *roomsv1.Event) string {
	return kit.Or(e.GetMessage().GetThread(), e.GetReply().GetCoordinates().GetThread())
}

// eventProps are the props of eventPage.
type eventProps struct {
	entry entry
	room  *roomsv1.Room
	known cast
}

// eventPage shows a log event in full.
var eventPage = component.New(func(c *state.Ctx, props eventProps) element.Node {
	env := kit.Use(c)
	e := props.entry.event
	text, files, said := speech(e)
	words, tone := happened(e, props.known)
	facts := []kit.Fact{{Label: kit.T("When"), Value: when(e.GetAt())}, {Label: kit.T("Number"), Value: kit.Number(e.GetSeq())}}
	var body element.Node = kit.Toned(words, tone)
	if said {
		facts = append([]kit.Fact{{Label: kit.T("From"), Value: speaker(e, props.known)}}, facts...)
		facts = append(facts, kit.Fact{Label: kit.T("Thread"), Value: threadOf(e)})
		body = component.Selectable(component.SelectableProps{}, component.Markdown(component.MarkdownProps{Content: text}))
	}
	if props.entry.tools != nil {
		facts = append(facts, kit.Fact{Label: kit.T("Tools"), Value: toolWords(props.entry.tools)})
	}
	if len(files) > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Files"), Value: fileWords(files)})
	}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Copy the text"), Key: "y", Do: func() { env.Copy(words) }},
		{Label: kit.T("Save the files"), Key: "s", Hidden: len(files) == 0, Do: func() { saveFiles(env, props.room, files) }},
	}}, scroll(kit.Facts(facts...), body,
		kit.Section(kit.T("Log entry"), kit.Detail(kit.DetailProps{Message: e, Skip: []string{"message.text", "reply.text"}}))))
})

// saveFiles asks for a folder on this computer and saves the room's files in it.
func saveFiles(env *kit.Env, r *roomsv1.Room, files []*roomsv1.File) {
	env.PickFile(kit.FilePick{Title: kit.T("Save in"), Folder: true, Pick: func(ctx context.Context, folder string) error {
		for _, f := range files {
			path, err := env.Client.SaveRoomFile(ctx, "", r.GetId(), f.GetId(), folder)
			if err != nil {
				return err
			}
			env.Notify(style.Success, kit.T("The file is saved"), path)
		}
		return nil
	}})
}
