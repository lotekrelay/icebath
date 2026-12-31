package automations

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1/loopsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// loops is the page of conversations that go on by themselves. A loop sends its message again and again, and a heartbeat sends it once the
// conversation was quiet for a while.
var loops = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "loops")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
		} else {
			show("loops")
		}
	})
	return ui.Parts("Loops", state.Bind(at, show), ui.Part{ID: "loops", Label: "Loops", Content: loopList(v)}, settingsform.Part("loops", v))
})

// kinds are what the two kinds of loop are called.
var kinds = map[string]string{"loop": "Loop", "heartbeat": "Heartbeat"}

func loopKey(l *loopsv1.Loop) string { return l.GetKind() + ":" + l.GetSession() }

func loopName(l *loopsv1.Loop) string {
	return first(cmp.Or(l.GetTitle(), l.GetPrompt(), l.GetSession()))
}

// loopState says how a loop stands, as a mark and a word.
func loopState(l *loopsv1.Loop) (ui.State, string) {
	switch {
	case l.GetRunning():
		return ui.Working, "running"
	case l.GetState() == "active" && l.GetDeferred():
		return ui.Attention, "waits for the goal"
	case l.GetState() == "active":
		return ui.Good, "active"
	case l.GetState() == "done":
		return ui.Off, "ended"
	}
	return ui.Off, l.GetState()
}

// openedLoop is a dialog of the Loops page: what it does, and the loop it is about.
type openedLoop struct {
	what string
	loop *loopsv1.Loop
}

// looped names a loop for an action, with what its question says.
type looped struct{ session, kind, title string }

var loopList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words, chat := link.Words(c), useChat(c)
	useClock(c)
	dialogs, open := state.UseState(c, openedLoop{})
	shut := func() { open(openedLoop{}) }
	data := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*loopsv1.ListResponse), opts icebath.FollowOptions) error {
		return w.FollowLoops(ctx, nil, emit, opts).Wait()
	})
	value, _ := data.Value()
	want := useAimed(c, v, value, func(wanted string) (string, string) {
		for _, l := range value.GetLoops() {
			if l.GetSession() == wanted || loopKey(l) == wanted {
				return loopKey(l), loopName(l)
			}
		}
		return "", ""
	})
	act := func(name string, ask func(looped) *link.Question, call func(ctx context.Context, loops loopsv1connect.LoopsServiceClient, r *loopsv1.LoopRequest) (*loopsv1.ChangeResponse, error)) link.Doing[looped, struct{}] {
		return link.Do(c, link.Act[looped]{Name: name, Ask: ask, Call: func(ctx context.Context, conn link.Conn, l looped) (link.Outcome, error) {
			done, err := call(ctx, loopsv1connect.NewLoopsServiceClient(conn), &loopsv1.LoopRequest{Session: l.session, Kind: l.kind})
			return link.Did(done.GetMessage()), err
		}})
	}
	pause := act("Pause", nil, func(ctx context.Context, loops loopsv1connect.LoopsServiceClient, r *loopsv1.LoopRequest) (*loopsv1.ChangeResponse, error) {
		return loops.Pause(ctx, r)
	})
	resume := act("Resume", nil, func(ctx context.Context, loops loopsv1connect.LoopsServiceClient, r *loopsv1.LoopRequest) (*loopsv1.ChangeResponse, error) {
		return loops.Resume(ctx, r)
	})
	stop := act("Stop", nil, func(ctx context.Context, loops loopsv1connect.LoopsServiceClient, r *loopsv1.LoopRequest) (*loopsv1.ChangeResponse, error) {
		return loops.Stop(ctx, r)
	})
	remove := act("Remove", func(l looped) *link.Question {
		return &link.Question{Title: "Remove the " + l.kind + " of " + l.title + "?", Text: "A wakeup that runs now is stopped. The conversation stays.", Yes: "Remove", Danger: true}
	}, func(ctx context.Context, loops loopsv1connect.LoopsServiceClient, r *loopsv1.LoopRequest) (*loopsv1.ChangeResponse, error) {
		return loops.Remove(ctx, r)
	})

	add := ui.Can("New loop", "n", func() { open(openedLoop{what: "loop"}) })
	page := []ui.Command{add, ui.Can("New heartbeat", "b", func() { open(openedLoop{what: "heartbeat"}) })}
	var dialog element.Node
	switch dialogs.what {
	case "loop", "heartbeat":
		dialog = loopForm(loopFormProps{kind: dialogs.what, loop: dialogs.loop, shut: shut, made: want})
	case "history":
		dialog = history(historyProps{title: loopName(dialogs.loop), origin: loopOrigin(dialogs.loop), shut: shut})
	case "folders":
		dialog = folders(foldersProps{loop: dialogs.loop, shut: shut})
	}
	return ui.Show(data, func(r *loopsv1.ListResponse) element.Node {
		var trouble element.Node
		if r.GetProblem() != "" {
			trouble = ui.Status(ui.Failed, r.GetProblem())
		}
		return ui.Page([]element.Node{ui.Buttons(false, page...)}, trouble, ui.Browse(ui.Browser[*loopsv1.Loop]{Label: "Loops", Items: r.GetLoops(), Key: loopKey, Page: page,
			Row: func(l *loopsv1.Loop) ui.Row {
				mark, status := loopState(l)
				if l.GetNext() != nil && l.GetState() == "active" && !l.GetRunning() {
					status = away(words, l.GetNext())
				}
				return ui.Row{State: mark, Name: loopName(l), About: cmp.Or(kinds[l.GetKind()], l.GetKind()) + ", " + l.GetCadence(), Status: status}
			},
			Text: func(l *loopsv1.Loop) string { return l.GetPrompt() + " " + l.GetState() },
			Commands: func(l *loopsv1.Loop) []ui.Command {
				named := looped{l.GetSession(), l.GetKind(), loopName(l)}
				do := func(label, key, what string) ui.Command {
					return ui.Can(label, key, func() { open(openedLoop{what, l}) })
				}
				commands := []ui.Command{do("Its rounds", "v", "history"), ui.Can("Open the conversation", "o", func() { chat(l.GetSession()) })}
				for _, action := range l.GetActions() {
					switch action {
					case "pause":
						commands = append(commands, ui.Do("Pause", "p", pause, named))
					case "resume":
						label := "Resume"
						if l.GetState() == "done" {
							label = "Start again"
						}
						commands = append(commands, ui.Do(label, "u", resume, named))
					case "stop":
						commands = append(commands, ui.Do("Stop", "x", stop, named))
					case "writable":
						commands = append(commands, do("Change", "e", l.GetKind()), do("Folders", "f", "folders"))
					case "remove":
						commands = append(commands, ui.Do("Remove", "d", remove, named))
					}
				}
				return commands
			},
			Detail: func(l *loopsv1.Loop) element.Node { return loopDetail(loopProps{words, l}) },
			Empty:  ui.Empty("Nothing repeats", "A loop sends the same message to a conversation again and again until it is done. A heartbeat sends one once the conversation was quiet for a while.", add),
		}), dialog)
	})
})

func loopOrigin(l *loopsv1.Loop) origin {
	return origin{l.GetKind(), l.GetSession(), fmt.Sprint(l.GetRuns(), l.GetRunning(), l.GetLast().AsTime().UnixMilli())}
}

type loopProps struct {
	words *lang.Language
	loop  *loopsv1.Loop
}

var loopDetail = component.New(func(c *state.Ctx, p loopProps) element.Node {
	words, l := p.words, p.loop
	session, kind := l.GetSession(), l.GetKind()
	status := link.Load(c, func(ctx context.Context, conn link.Conn) (string, error) {
		got, err := loopsv1connect.NewLoopsServiceClient(conn).Status(ctx, &loopsv1.LoopRequest{Session: session, Kind: kind})
		return got.GetMessage(), err
	}, session, kind, loopOrigin(l).seen, l.GetState(), l.GetNext().AsTime().UnixMilli())
	var parts []element.Node
	mark, word := loopState(l)
	if l.GetReason() != "" {
		parts = append(parts, component.Col(component.Props{}, ui.Status(ui.Attention, map[bool]string{true: "It ended: ", false: "It is paused: "}[l.GetState() == "done"]+reveal(l.GetReason()))))
	}
	parts = append(parts, ui.Show(status, func(said string) element.Node { return ui.Quiet(reveal(said), ui.Prose) }))
	var facts sheet
	facts.mark(mark, "State", word)
	facts.add("Repeats", l.GetCadence())
	next := at(words, l.GetNext())
	if next == "" && l.GetState() != "active" {
		next = "None"
	}
	facts.add("Next round", next)
	facts.add("Last round", at(words, l.GetLast()))
	rounds := words.Number(int(l.GetRuns()))
	if l.GetTimes() > 0 {
		rounds += " of " + words.Number(int(l.GetTimes()))
	}
	limit := ""
	if l.GetBudget() {
		limit = "The settings pause it there."
	}
	facts.add("Rounds", rounds, limit)
	facts.add("Ends when", reveal(l.GetUntil()))
	if l.GetQuiet() {
		facts.add("In a linked chat", "Only the last reply of each round is sent")
	}
	facts.add("May write to", reveal(strings.Join(l.GetWritable(), ", ")))
	facts.add("Set by", reveal(l.GetSetBy()))
	facts.add("Set", at(words, l.GetCreated()))
	parts = append(parts, ui.Sheet(facts...), part("What it sends", prose(l.GetPrompt())), part("Last rounds", past(pastProps{words, loopOrigin(l)})))
	return stack(parts...)
})

type loopFormProps struct {
	kind string
	loop *loopsv1.Loop // The one to change, nil for a new one.
	shut func()
	made func(key string)
}

// cycle is a loop or a heartbeat while the person writes it.
type cycle struct {
	session, every, prompt, until string
	times                         int32
	later, forever                bool
}

// loopForm sets a loop or a heartbeat on a conversation. Setting one replaces the one of the same kind that is there.
var loopForm = component.New(func(c *state.Ctx, p loopFormProps) element.Node {
	l := state.Use(c, link.Current)
	was := p.loop
	start := cycle{session: was.GetSession(), prompt: was.GetPrompt(), until: was.GetUntil()}
	if was.GetIntervalSeconds() > 0 {
		start.every = fmt.Sprintf("%gs", was.GetIntervalSeconds())
	}
	if !was.GetBudget() {
		start.times, start.forever = was.GetTimes(), was != nil && was.GetTimes() == 0
	}
	kind, folders := p.kind, was.GetWritable()
	save := link.Do(c, link.Act[cycle]{Name: "Start it", Call: func(ctx context.Context, conn link.Conn, v cycle) (link.Outcome, error) {
		service := loopsv1connect.NewLoopsServiceClient(conn)
		var done *loopsv1.ChangeResponse
		var err error
		if kind == "heartbeat" {
			done, err = service.SetHeartbeat(ctx, &loopsv1.SetHeartbeatRequest{Session: v.session, Every: strings.TrimSpace(v.every), Prompt: v.prompt, Writable: folders, RequestId: rand.Text()})
		} else {
			done, err = service.SetLoop(ctx, &loopsv1.SetLoopRequest{Session: v.session, Every: strings.TrimSpace(v.every), Prompt: v.prompt, Times: v.times, Until: strings.TrimSpace(v.until), Writable: folders,
				Later: v.later, Forever: v.forever, RequestId: rand.Text()})
		}
		if err != nil {
			return quoted(err, map[string]string{"every": v.every})
		}
		return link.Did(done.GetMessage()), nil
	}, Done: func(v cycle, out link.Outcome) {
		l.Tell(link.Notice{Tone: out.Tone, Title: kinds[kind] + " set", Body: out.Text()})
		p.shut()
		p.made(kind + ":" + v.session)
	}})
	title := "New " + kind
	if was != nil {
		title = "Change the " + kind + " of " + loopName(was)
	}
	return dialog(title, p.shut, func() element.Node {
		return component.Form(component.FormProps[cycle]{Field: component.Field[cycle]{Value: state.Default(start)}, Action: save.Submit, Render: func(v state.Binding[cycle]) element.Node {
			fields := []element.Node{}
			if was == nil {
				fields = append(fields, conversation(conversationProps{value: v.Field(func(v *cycle) *string { return &v.session })}))
			}
			fields = append(fields, component.TextArea(component.TextAreaProps{TextField: component.TextField{Placeholder: "Check whether the build is green, and fix it when it is not", Field: component.Field[string]{
				Props: component.Props{Label: "What it sends", AutoFocus: was != nil}, Required: true, Value: v.Field(func(v *cycle) *string { return &v.prompt })}}, Rows: 3, MaxRows: 8, ExternalEditor: true}))
			if kind == "heartbeat" {
				return component.Col(component.Props{Gap: 1}, append(fields, component.Input(component.InputProps{TextField: component.TextField{Placeholder: "30m", Field: component.Field[string]{Props: component.Props{Label: "After a quiet time of"}, Required: true, Err: refusal(save, "every"),
					Hint: "It starts over whenever the conversation is used.", Value: v.Field(func(v *cycle) *string { return &v.every })}}}), submit("Start it"))...)
			}
			fields = append(fields, input("Every", "The agent paces itself", "Such as 5m or 2h.", v.Field(func(v *cycle) *string { return &v.every }), refusal(save, "every")),
				input("Until", "", "What has to be true for it to end, in your words. It is checked after each round.", v.Field(func(v *cycle) *string { return &v.until }), nil),
				more(count("Rounds at most", "0 takes the limit of the settings.", v.Field(func(v *cycle) *int32 { return &v.times }), 0, 100000),
					check("No limit from the settings", "It goes on until it is stopped or ends itself.", v.Field(func(v *cycle) *bool { return &v.forever })),
					check("Wait before the first round", "It otherwise starts as soon as the conversation is idle.", v.Field(func(v *cycle) *bool { return &v.later }))), submit("Start it"))
			return component.Col(component.Props{Gap: 1}, fields...)
		}})
	})
})

type foldersProps struct {
	loop *loopsv1.Loop
	shut func()
}

// folders changes which folders the rounds of a loop may write to without asking.
var folders = component.New(func(c *state.Ctx, p foldersProps) element.Node {
	l, session, kind := state.Use(c, link.Current), p.loop.GetSession(), p.loop.GetKind()
	was := p.loop.GetWritable()
	save := link.Do(c, link.Act[string]{Name: "Save the folders", Done: func(_ string, out link.Outcome) {
		l.Tell(link.Notice{Tone: out.Tone, Title: "Folders saved", Body: out.Text()})
		p.shut()
	}, Ask: func(text string) *link.Question {
		wider := slices.DeleteFunc(lines(text), func(f string) bool { return slices.Contains(was, f) })
		if len(wider) == 0 {
			return nil
		}
		return &link.Question{Title: "Let its rounds write there?", Text: "The agent changes files in these folders without asking, also while nobody watches:\n" + reveal(strings.Join(wider, "\n")), Yes: "Let it write", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
		done, err := loopsv1connect.NewLoopsServiceClient(conn).SetWritable(ctx, &loopsv1.SetWritableRequest{Session: session, Kind: kind, Writable: lines(text)})
		return link.Did(done.GetMessage()), err
	}})
	return asks(askProps{title: "Folders of " + loopName(p.loop), about: "Its rounds may change files in these folders without asking, besides the folder of the conversation.", label: "One folder on each line", hint: "Whole paths on the server's computer. Ctrl+Enter saves.",
		start: strings.Join(was, "\n"), holder: "/home/me/notes", yes: "Save", blank: true, long: true, send: save.Submit, shut: p.shut})
})
