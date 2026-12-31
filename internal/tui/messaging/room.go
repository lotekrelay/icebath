package messaging

import (
	"cmp"
	"context"
	"os"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1/roomsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// tail is how many events of a room show at first, and how many each step back adds.
const tail = 60

// held is a room as its follower holds it.
type held struct {
	*icebath.RoomFollower
	state   *roomsv1.StateResponse
	uploads []*roomsv1.Upload
	gone    string
}

func useRoom(c *state.Ctx, id string) link.Data[held] {
	return link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.RoomFollower {
		return w.FollowRoom(ctx, &roomsv1.FollowRequest{Room: id, Tail: tail, Disbanded: true}, func(icebath.RoomChange) { changed() }, opts)
	}, func(f *icebath.RoomFollower) held {
		now := held{RoomFollower: f, state: f.State(), uploads: f.Uploads().GetUploads()}
		if gone, words := f.Gone(); gone {
			now.gone = cmp.Or(words, "The room is gone.")
		}
		return now
	}, id)
}

type roomProps struct {
	id     string
	limits *roomsv1.CapabilitiesResponse
}

// The parts of a room that open over its conversation.
const (
	partMembers = "members"
	partFiles   = "files"
	partPurpose = "purpose"
	partSharing = "sharing"
	partAttach  = "attach"
	partRename  = "rename"
)

// room is a room with its conversation, what waits in it, and everything that can be done with it.
var room = component.New(func(c *state.Ctx, p roomProps) element.Node {
	now := useRoom(c, p.id)
	return ui.Show(now, func(h held) element.Node {
		if h.state == nil {
			return ui.Status(ui.Attention, cmp.Or(h.gone, "The room is gone."))
		}
		return talk(talkProps{p, h})
	})
})

type talkProps struct {
	roomProps
	held
}

type settling struct {
	task                string
	generation, cancels int64
}

var talk = component.New(func(c *state.Ctx, p talkProps) element.Node {
	l, words, here := state.Use(c, link.Current), link.Words(c), state.Use(c, ui.Here)
	r, status := p.state.GetRoom(), p.state.GetRoom().GetStatus()
	named := naming(r.GetMembers())
	over := r.GetDisbanded() != nil || p.gone != ""
	part, open := state.UseState(c, "")
	shut := func() { open("") }
	answering, answer := state.UseState(c, "") // The request that is open.
	_, redraw := state.UseState(c, 0)

	stop, disband := useStop(c), useDisband(c)
	earlier := link.Do(c, link.Act[int64]{Name: "Read earlier events", Call: func(ctx context.Context, _ link.Conn, _ int64) (link.Outcome, error) {
		all, err := p.Earlier(ctx, tail)
		redraw(len(p.Events()))
		if err == nil && len(all) == 0 {
			return link.Outcome{Tone: link.Note, Said: "This is where the room began."}, nil
		}
		return link.Outcome{}, err
	}})
	retry := link.Do(c, link.Act[settling]{Name: "Try the reply again", Call: func(ctx context.Context, conn link.Conn, s settling) (link.Outcome, error) {
		_, err := roomsv1connect.NewRoomsServiceClient(conn).Retry(ctx, &roomsv1.RetryRequest{Room: p.id, Task: s.task, Generation: s.generation, Cancels: s.cancels})
		return link.Did("It runs again."), err
	}})
	discard := link.Do(c, link.Act[settling]{Name: "Go on without the reply", Call: func(ctx context.Context, conn link.Conn, s settling) (link.Outcome, error) {
		_, err := roomsv1connect.NewRoomsServiceClient(conn).Discard(ctx, &roomsv1.DiscardRequest{Room: p.id, Task: s.task, Generation: s.generation, Cancels: s.cancels})
		return link.Did("The discussion goes on without it."), err
	}})
	on := link.Do(c, link.Act[string]{Name: "Let the discussion go on", Call: func(ctx context.Context, conn link.Conn, discussion string) (link.Outcome, error) {
		_, err := roomsv1connect.NewRoomsServiceClient(conn).Continue(ctx, &roomsv1.ContinueRequest{Room: p.id, Discussion: discussion})
		return link.Outcome{}, err
	}})
	withdraw := link.Do(c, link.Act[string]{Name: "Take the file out", Call: func(ctx context.Context, conn link.Conn, upload string) (link.Outcome, error) {
		_, err := roomsv1connect.NewRoomsServiceClient(conn).Withdraw(ctx, &roomsv1.WithdrawRequest{Room: p.id, Upload: upload})
		return link.Outcome{}, err
	}})
	attach := link.Task(c, link.Job[string, struct{}]{Name: "Add the file", Run: func(ctx context.Context, w *icebath.Client, path string, _ func(struct{})) (link.Outcome, error) {
		_, err := w.UploadRoomFile(ctx, link.In(ctx, ""), p.id, path)
		return link.Outcome{}, err
	}})
	send := link.Do(c, link.Act[*roomsv1.SendRequest]{Name: "Send the message", Inline: true, Call: func(ctx context.Context, conn link.Conn, m *roomsv1.SendRequest) (link.Outcome, error) {
		_, err := roomsv1connect.NewRoomsServiceClient(conn).Send(ctx, m)
		return link.Outcome{}, err
	}})

	// What waits for the person stands above the field. It never opens by itself.
	var waits []element.Node
	var commands []ui.Command
	var asks []*roomsv1.Approval
	for _, a := range status.GetApprovals() {
		if a.GetChoice() == "" {
			asks = append(asks, a)
		}
	}
	for i, a := range asks {
		k := ui.Can("Answer "+named(a.GetMember()), map[bool]string{true: "a"}[i == 0], func() { answer(a.GetTask() + a.GetRequest()) })
		commands = append(commands, k)
		waits = append(waits, component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, ui.Status(ui.Attention, named(a.GetMember())+" asks: "+flat(cmp.Or(a.GetTitle(), a.GetReason(), a.GetCommand()))), ui.Button(k, false)))
	}
	for _, one := range status.GetPending() {
		who := "The room could not get ready."
		if one.GetMember() != "" {
			who = named(one.GetMember()) + " has not replied."
		}
		at := settling{one.GetTask(), one.GetGeneration(), one.GetCancels()}
		var can []ui.Command
		if one.GetRetry() {
			can = append(can, ui.Do("Try again", "", retry, at))
		}
		if one.GetDiscard() {
			can = append(can, ui.Do("Go on without it", "", discard, at))
		}
		waits = append(waits, component.Row(component.Props{ColumnGap: 2, FlexWrap: style.On}, ui.Status(ui.Attention, clean(who+" "+cmp.Or(one.GetReasonWords(), one.GetReason()))), ui.Buttons(false, can...)))
	}
	if pause := status.GetPause(); pause.GetPaused() {
		k := ui.Do("Let it go on", "", on, pause.GetDiscussion())
		k.Disabled = pause.GetGrants() >= pause.GetMost()
		waits = append(waits, component.Row(component.Props{ColumnGap: 2, FlexWrap: style.On}, ui.Status(ui.Attention, "The discussion paused at its limit. It went on "+words.Number(int(pause.GetGrants()))+" of "+words.Number(int(pause.GetMost()))+" times."), ui.Button(k, false)))
	}
	if status.GetError() != "" {
		waits = append(waits, ui.Status(ui.Failed, clean(status.GetError())))
	}
	if p.gone != "" {
		waits = append(waits, ui.Status(ui.Attention, clean(p.gone)))
	}
	for _, u := range p.uploads {
		waits = append(waits, component.Row(component.Props{Key: u.GetUpload(), Gap: 2}, ui.Quiet("Goes with your next message: "+flat(u.GetFile().GetName())+", "+words.Size(float64(u.GetFile().GetSize())), ui.Line), ui.Button(ui.Do("Take it out", "", withdraw, u.GetUpload()), false)))
	}
	if attach.Pending() {
		waits = append(waits, ui.Status(ui.Working, "Adding the file."))
	}

	bar := []ui.Command{}
	if status.GetWorking() && !over {
		bar = append(bar, ui.Do("Stop", "s", stop, p.id))
	}
	bar = append(bar, ui.Can("Members", "m", func() { open(partMembers) }), ui.Can("Files", "f", func() { open(partFiles) }), ui.Can("Sharing", "h", func() { open(partSharing) }))
	if !over {
		bar = append(bar, ui.Can("Purpose", "p", func() { open(partPurpose) }), ui.Can("Add a file", "t", func() { open(partAttach) }), ui.Can("Rename", "r", func() { open(partRename) }), ui.Do("Disband", "x", disband, r))
	}
	events := p.Events()
	if len(events) > 0 && events[0].GetSeq() > 1 {
		bar = append(bar, ui.Do("Earlier", "e", earlier, events[0].GetSeq()))
	}
	ui.UseCommands(c, append(commands, bar...)...)

	log := said(l, words, events, r.GetMembers())
	if !slices.ContainsFunc(events, func(e *roomsv1.Event) bool { return e.GetMessage() != nil }) && !over {
		log = append(log, ui.Quiet("Nobody said anything yet. Everybody who is asked answers you. Put @ and a handle in a message to ask one of them.", ui.Prose))
	}
	var field element.Node = ui.Quiet("This room is over. What was said stays readable for a while.")
	if !over {
		who := make([]string, 0, len(r.GetMembers())+2)
		for _, m := range r.GetMembers() {
			who = append(who, m.GetHandle())
		}
		var files []*roomsv1.File
		for _, u := range p.uploads {
			files = append(files, u.GetFile())
		}
		field = writing(writingProps{label: "Message " + flat(r.GetName()), handles: append(who, p.limits.GetReservedHandles()...), bare: len(files) > 0, send: func(ctx context.Context, text string) error {
			return send.Submit(ctx, &roomsv1.SendRequest{Room: p.id, Text: text, Files: files})
		}})
	}
	mark, word := standing(r)
	return element.Fragment(component.Col(ui.Filling(component.Props{Gap: 1}),
		component.Col(component.Props{FlexShrink: off}, component.Row(component.Props{ColumnGap: 3, FlexWrap: style.On}, ui.Status(mark, word), seats(r, status.GetTasks())), ui.Buttons(false, bar...)),
		component.ScrollView(component.ScrollViewProps{Label: "What was said", Style: ui.Fill, FollowEnd: true, Role: "log"}, component.Col(component.Props{Gap: 1, FlexShrink: off}, log...)),
		component.Col(component.Props{FlexShrink: off}, append(waits, field)...)),
		roomPart(partProps{talkProps: p, part: part, over: over, shut: shut, attach: attach, renamed: func(name string) {
			// The header names what is open, so the room is opened again under its new name.
			here.Back()
			enter(here, "room", p.id, flat(name))
		}}), openAsk(asks, answering, p.id, named, func() { answer("") }))
})

// openAsk is the request that is open, nil when none is or it no longer waits.
func openAsk(asks []*roomsv1.Approval, open, room string, named func(string) string, shut func()) element.Node {
	for _, a := range asks {
		if a.GetTask()+a.GetRequest() == open {
			return approval(approvalProps{room, a, named(a.GetMember()), shut})
		}
	}
	return nil
}

type partProps struct {
	talkProps
	part    string
	over    bool
	shut    func()
	attach  link.Doing[string, struct{}]
	renamed func(name string)
}

// roomPart is what is open over the conversation of a room.
func roomPart(p partProps) element.Node {
	r := p.state.GetRoom()
	switch p.part {
	case partMembers:
		return box("Members of "+flat(r.GetName()), p.shut, members(p))
	case partFiles:
		return box("Files in "+flat(r.GetName()), p.shut, shelf(p))
	case partPurpose:
		return box("What "+flat(r.GetName())+" is for", p.shut, purpose(p))
	case partSharing:
		return box("Who has "+flat(r.GetName()), p.shut, sharing(p))
	case partRename:
		return box("Rename "+flat(r.GetName()), p.shut, renameRoom(renameProps{r, p.shut, p.renamed}))
	case partAttach:
		dir, _ := os.UserHomeDir()
		return box("Add a file from this computer", p.shut, component.FilePicker(component.FilePickerProps{Dir: state.Default(dir), Pick: component.PickFiles, ShowSize: true,
			Field: component.Field[string]{Props: component.Props{AutoFocus: true, Height: 14}, Value: state.Bind("", func(path string) {
				if path != "" {
					p.shut()
					p.attach.Run(path)
				}
			})}}))
	}
	return nil
}

// sentences joins sentences.
func sentences(all ...string) string { return strings.Join(some(all...), " ") }
