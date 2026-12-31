package chats_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/chats"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// start opens the conversation with this package's parts where the page has them, a plain transcript and a plain message field.
func start(t *testing.T, model *harness.Model, o harness.Options) *harness.Rig {
	t.Helper()
	fill := o.Prepare
	if fill != nil || model != nil {
		o.Prepare = func(dir string, conn link.Conn) {
			if model != nil {
				model.Connect(t, conn)
			}
			if fill != nil {
				fill(dir, conn)
			}
		}
	}
	o.Places = []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Sheets: map[link.Need]shell.Sheet{link.NeedModel: setup.Needed}, Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, Console: true, Targets: thread.Targets,
		View: func(v shell.Visit) element.Node { return thread.Page(v, func() element.Node { return body() }) }}}}}
	return harness.Start(t, o)
}

var body = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	var main, panel element.Node
	if main = plain(); chat.ID == "" && len(chat.Out) == 0 {
		main = chats.Begin()
	}
	switch chat.Panel {
	case thread.Chats:
		panel = component.Col(ui.Filling(component.Props{Key: "chats"}), chats.Chats())
	case thread.Recap:
		panel = component.Col(ui.Filling(component.Props{Key: "recap"}), chats.Recap())
	}
	field := component.InputProps{}
	field.Label, field.AutoFocus, field.Ref = "Message", true, chat.Field
	field.Value = state.Bind(chat.Draft.Get().Text, func(text string) { chat.Draft.Set(thread.Draft{Text: text}) })
	field.OnSubmit = func(text string) {
		chat.Draft.Set(thread.Draft{})
		chat.Send(thread.Sending{Text: text})
	}
	field.OnKeyDown = func(ev *event.KeyEvent) {
		if ev.Key == event.KeyUp && chat.Draft.Get().Empty() {
			chat.Enter()
			ev.PreventDefault()
		}
	}
	recap := ui.Can("Recap", "alt+x", func() { chat.Show(thread.Recap, "") })
	recap.Global = true
	ui.UseCommands(c, recap)
	return component.Col(component.Props{Style: ui.Fill},
		component.Row(ui.Filling(component.Props{Key: "middle", Gap: 3, AlignItems: style.Stretch}),
			element.Activity(panel == nil || chat.Wide, component.Col(ui.Filling(component.Props{FlexGrow: 1.4}), main)), panel),
		component.Col(component.Props{Key: "edge", FlexShrink: style.Off}, chats.Lost()),
		component.Col(component.Props{Key: "composer", FlexShrink: style.Off}, component.Input(field)))
})

var plain = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	now, has := chat.Now()
	if !has {
		return ui.Quiet("opening")
	}
	lines := []element.Node{ui.Quiet("TRANSCRIPT " + chat.ID)}
	if chat.At.Message != 0 {
		lines = append(lines, ui.Quiet(fmt.Sprint("SHOWS MESSAGE ", chat.At.Message)))
	}
	for i, e := range now.Entries() {
		lines = append(lines, component.Text(e.Message.GetText()+e.Notice, style.Style{TextWrap: style.WrapWord}).Key(fmt.Sprint(i)))
	}
	return component.Col(component.Props{Style: ui.Fill}, lines...)
})

func service(conn link.Conn) sessionsv1connect.SessionServiceClient {
	return sessionsv1connect.NewSessionServiceClient(conn)
}

// told is a stored conversation of a test: an ID, a title, how long ago it was used, and what was said in turns.
type told struct {
	id, title string
	ago       time.Duration
	folder    string
	said      []string
	change    func(*sessionsv1.Session)
}

// keep stores conversations as an import does, which leaves them without a window that holds them.
func keep(t *testing.T, conn link.Conn, all ...told) {
	t.Helper()
	if most := 500; len(all) > most { // As many as one import takes.
		keep(t, conn, all[most:]...)
		all = all[:most]
	}
	request := &sessionsv1.ImportRequest{}
	for _, one := range all {
		at := time.Now().Add(-one.ago)
		s := &sessionsv1.Session{Id: one.id, Title: one.title, TitleSource: "user", Directory: one.folder, Source: "tui", Created: timestamppb.New(at), Updated: timestamppb.New(at), Read: timestamppb.New(at.Add(time.Hour))}
		if one.change != nil {
			one.change(s)
		}
		transcript := &sessionsv1.Transcript{Session: s}
		for i, text := range one.said {
			role := sessionsv1.Role_ROLE_USER
			if i%2 == 1 {
				role = sessionsv1.Role_ROLE_ASSISTANT
			}
			transcript.Messages = append(transcript.Messages, &sessionsv1.Message{Role: role, Text: text, Time: timestamppb.New(at.Add(time.Duration(i) * time.Second))})
		}
		request.Transcripts = append(request.Transcripts, transcript)
	}
	if _, err := service(conn).Import(background(t), request); err != nil {
		t.Fatal(err)
	}
}

const day = 24 * time.Hour

func usual() []told {
	return []told{
		{id: "20260101_000001_aaaaaa", title: "Fix the flaky upload test", ago: 40 * time.Minute, folder: "/srv/upload", said: []string{"The upload test fails one run in five. Find out why.", "The test shares a temp dir with TestResume, so the two race."}},
		{id: "20260101_000002_bbbbbb", title: "Plan the garden", ago: 2 * time.Hour, folder: "/srv/garden", said: []string{"What grows in the shade?", "Ferns and hostas both like the shade."}},
		{id: "20260101_000003_cccccc", title: "Release notes", ago: day + 2*time.Hour, folder: "/srv/upload", said: []string{"Write the release notes for the sprocket.", "The sprocket release adds two gears."}},
		{id: "20260101_000004_dddddd", title: "Quarterly numbers", ago: 9 * day, folder: "/srv/books", said: []string{"Add up the quarter.", "The quarter closed at 41 thousand."}},
	}
}

func get(t *testing.T, conn link.Conn, id string) *sessionsv1.Session {
	t.Helper()
	got, err := service(conn).Get(background(t), &sessionsv1.GetRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSession()
}

func all(t *testing.T, conn link.Conn) []*sessionsv1.Session {
	t.Helper()
	listed, err := service(conn).List(background(t), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{IncludeArchived: true, IncludeChildren: true, IncludeEmpty: true}})
	if err != nil {
		t.Fatal(err)
	}
	return listed.GetSessions()
}

func set(t *testing.T, conn link.Conn, key, value string) {
	t.Helper()
	if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: key, Value: value, Consented: true}); err != nil {
		t.Fatal(err)
	}
}

// pick searches the list for words and leaves the focus on the row it found.
func pick(r *harness.Rig, words string) {
	r.T.Helper()
	r.Keys("/")
	r.Type(words)
	r.Keys("enter")
	r.Until("the row "+words, func() bool { return r.Focus() == "listbox Conversations" && selected(r) == words })
}

// selected returns the label of the selected row of the list that has the focus.
func selected(r *harness.Rig) string {
	at := r.Focused()
	for _, h := range r.Find(utility.Query{Role: "option", State: style.Selected}) {
		if at.Contains(h) {
			return h.Label()
		}
	}
	return ""
}

func TestListLooksRight(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			o.Prepare = func(_ string, conn link.Conn) {
				keep(t, conn, usual()...)
			}
			r := start(t, nil, o)
			r.See("Plan the garden")
			r.Shot("begin-" + name)
			r.Keys("alt+l")
			r.See("Yesterday")
			if at := r.Focus(); at != "listbox Conversations" {
				t.Fatalf("The list should have the focus, not %s.", at)
			}
			r.Shot("list-" + name)
			r.Keys("/")
			r.Type("shade")
			r.See("Said in a conversation")
			r.Shot("search-" + name)
			r.Keys("esc", "x")
			r.See("Copy its ID")
			r.Shot("menu-" + name)
			r.Keys("esc", "e")
			r.See("Training")
			r.Shot("export-" + name)
			r.Keys("esc", "r")
			r.Shot("rename-" + name)
			r.Keys("esc", "shift+a")
			r.Shot("idle-" + name)
			r.Keys("esc", "i")
			r.Shot("import-" + name)
			r.Keys("esc", "esc")
			r.Until("the field", func() bool { return r.Focus() == "textbox Message" })
			r.Keys("up")
			r.Until("the recent ones", func() bool { return r.Focus() == "listbox Recent conversations" })
			r.Shot("begin-focus-" + name)
			r.Type("hi")
			r.Until("the letters in the field", func() bool { return r.Focus() == "textbox Message" && r.Shows("hi") })
		})
	}
}
