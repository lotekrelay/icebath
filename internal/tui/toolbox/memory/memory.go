// Package memory is the Memory page of the Toolbox: what the agent keeps about the person and the work, the changes to it that wait, what
// it learned over time, and the outside service that remembers beside it.
package memory

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1/memoryv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "memory", Title: "Memory", Aliases: []string{"notes", "journey", "what the agent learned", "forget"},
		Targets: []string{"journey"},
		Areas:   []string{"memory", "auxiliary.background_review", "auxiliary.memory_query_rewrite"},
		View:    func(v shell.Visit) element.Node { return view(v) }}
}

// The tabs besides the settings.
const (
	notes   = "main"
	journey = "journey"
	service = "service"
)

// readEvery is how often the memory is read again. The server tells no one when the agent writes a note.
const readEvery = 10 * time.Second

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*memoryv1.StateResponse, error) {
		return memoryv1connect.NewMemoryServiceClient(conn).State(ctx, &memoryv1.StateRequest{Looked: true})
	}).On(c, link.TopicSessions)
	state.UseInterval(c, readEvery, now.Reload)
	at := kit.UseTabs(c, v, notes, func(v shell.Visit) string {
		switch {
		case v.Target == journey:
			return journey
		case strings.Contains(v.Argument, "service") || strings.HasPrefix(v.Argument, "setup"):
			return service
		}
		return notes
	})
	return ui.Parts("Memory", at,
		ui.Part{ID: notes, Label: "Notes", Content: kit.Tab(notes, kept(keptProps{now}))},
		ui.Part{ID: journey, Label: "Journey", Content: kit.Tab(journey, learned())},
		ui.Part{ID: service, Label: "Memory service", Content: kit.Tab(service, services(keptProps{now}))},
		settingsform.Part("memory", v))
})

type keptProps struct {
	now link.Data[*memoryv1.StateResponse]
}

// note is a row of the notes: a change that waits, or an entry of one of the files.
type note struct {
	wait    *memoryv1.Staged
	file    *memoryv1.Target
	entry   string
	written *timestamppb.Timestamp
}

// key names a note the way the server names it in the journey, so both clients and both tabs call it the same.
func (n note) key() string {
	if n.wait != nil {
		return "waiting:" + n.wait.GetId()
	}
	sum := sha256.Sum256([]byte(n.entry))
	return n.file.GetName() + ":" + hex.EncodeToString(sum[:6])
}

func (n note) group() string {
	if n.wait != nil {
		return "Waiting for you"
	}
	return n.file.GetTitle()
}

// correction is an entry and what takes its place.
type correction struct{ file, entry, text string }

// open is which dialog is open, and on what.
type open struct {
	dialog string
	note   note
}

var kept = component.New(func(c *state.Ctx, p keptProps) element.Node {
	words, tell := link.Words(c), kit.UseTell(c)
	dialog, show := state.UseState(c, open{})
	shut := func() { show(open{}) }
	at, _ := p.now.Value()
	saved := func(title string) func(correction, link.Outcome) {
		return func(_ correction, out link.Outcome) { p.now.Reload(); tell(title, out) }
	}
	add := link.Do(c, link.Act[correction]{Name: "Add a note", Inline: true, Done: saved("Add a note"), Call: func(ctx context.Context, conn link.Conn, n correction) (link.Outcome, error) {
		done, err := memoryv1connect.NewMemoryServiceClient(conn).Add(ctx, &memoryv1.AddRequest{Target: n.file, Text: n.text})
		return link.Did(done.GetMessage()), err
	}})
	correct := link.Do(c, link.Act[correction]{Name: "Correct a note", Inline: true, Done: saved("Correct a note"), Call: func(ctx context.Context, conn link.Conn, n correction) (link.Outcome, error) {
		done, err := memoryv1connect.NewMemoryServiceClient(conn).Edit(ctx, &memoryv1.EditRequest{Target: n.file, Entry: n.entry, Text: n.text})
		return link.Did(done.GetMessage()), err
	}})
	forget := link.Do(c, link.Act[correction]{Name: "Forget a note", Done: func(correction, link.Outcome) { p.now.Reload() },
		Ask: func(n correction) *link.Question {
			return &link.Question{Title: "Forget this note?", Text: kit.Plain(n.entry), Yes: "Forget it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, n correction) (link.Outcome, error) {
			done, err := memoryv1connect.NewMemoryServiceClient(conn).Remove(ctx, &memoryv1.RemoveRequest{Target: n.file, Entry: n.entry})
			return link.Did(done.GetMessage()), err
		}})
	erase := link.Do(c, link.Act[string]{Name: "Erase the memory", Done: func(string, link.Outcome) { p.now.Reload() }, Call: erase})

	page := []ui.Command{ui.Can("Add a note", "a", func() { show(open{dialog: "add"}) }), ui.Can("Erase", "z", func() { show(open{dialog: "erase"}) })}
	ui.UseCommands(c, page...) // The buttons on top show before the list arrived, so their keys work then too.
	list := ui.Show(p.now, func(at *memoryv1.StateResponse) element.Node {
		return ui.Browse(ui.Browser[note]{Label: "Notes", Items: all(at), Key: note.key, Group: note.group,
			Row:  func(n note) ui.Row { return row(words, at, n) },
			Text: func(n note) string { return n.entry },
			Detail: func(n note) element.Node {
				if n.wait != nil {
					return kit.Stack(waitFacts(words, at, n.wait), changes(n.wait))
				}
				var facts kit.Facts
				if at := kit.At(words, n.written); at != kit.Away(words, n.written) {
					facts.Add("Written", at)
				}
				if !n.file.GetEnabled() {
					facts.Mark(ui.Off, "Used", "The agent does not read this file. Turn it on in Settings.")
				}
				return kit.Stack(whole(n.entry), ui.Sheet(facts...))
			},
			Commands: func(n note) []ui.Command {
				if n.wait != nil {
					return []ui.Command{ui.Can("Read and decide", "", func() { show(open{"wait", n}) })}
				}
				return []ui.Command{ui.Can("Correct", "e", func() { show(open{"correct", n}) }), ui.Do("Forget", "x", forget, correction{file: n.file.GetName(), entry: n.entry})}
			},
			Empty: ui.Empty("No notes", "The agent writes down what it should still know in a later conversation. You can tell it something yourself.", page[0])})
	})
	var shown element.Node
	switch dialog.dialog {
	case "add":
		start := correction{file: at.GetTargets()[0].GetName()}
		shown = kit.Ask(kit.AskProps[correction]{Title: "Add a note", About: "The agent reads its notes at the start of every conversation.", Yes: "Add", Start: start, Shut: shut, Send: add.Submit,
			Fields: func(v state.Binding[correction]) element.Node {
				options := make([]component.Choice[string], len(at.GetTargets()))
				for i, file := range at.GetTargets() {
					options[i] = kit.Option(file.GetName(), file.GetTitle(), file.GetAbout())
				}
				return kit.Stack(text("What it should know", v.Field(func(n *correction) *string { return &n.text })),
					kit.Choose("Where", place(words, at, v.Get().file), v.Field(func(n *correction) *string { return &n.file }), nil, options...))
			}})
	case "correct":
		n := dialog.note
		shown = kit.Ask(kit.AskProps[string]{Title: "Correct a note", Yes: "Save", Start: n.entry, Shut: shut,
			Send: func(ctx context.Context, now string) error {
				return correct.Submit(ctx, correction{n.file.GetName(), n.entry, now})
			},
			Fields: func(v state.Binding[string]) element.Node { return text("Note", v) }})
	case "erase":
		shown = kit.Menu("Erase", shut,
			kit.Choice{Label: "All notes", About: "Both files. The server says first what is lost.", Run: func() { erase.Run("all") }},
			kit.Choice{Label: "The agent's notes", About: "What it wrote about the work and this computer.", Run: func() { erase.Run("notes") }},
			kit.Choice{Label: "The notes about you", About: "What it wrote about who you are and how you work.", Run: func() { erase.Run("user") }})
	case "wait":
		shown = decide(decideProps{at: at, id: dialog.note.wait.GetId(), shut: shut, again: p.now.Reload})
	}
	return element.Fragment(ui.Page([]element.Node{ui.Buttons(false, page...), fill(words, at)}, list), shown)
})

// erase shows what the server says would be lost as the question, and erases once the person agreed.
func erase(ctx context.Context, conn link.Conn, what string) (link.Outcome, error) {
	preview := !link.Consented(ctx)
	done, err := memoryv1connect.NewMemoryServiceClient(conn).Reset(ctx, &memoryv1.ResetRequest{Target: what, Preview: preview})
	switch {
	case err != nil:
		return link.Outcome{}, err
	case preview && len(done.GetErased()) > 0:
		return link.Outcome{Ask: &link.Question{Title: "Erase these notes?", Text: kit.Plain(done.GetMessage()), Yes: "Erase", Danger: true}}, nil
	case preview:
		return link.Outcome{Tone: link.Note, Said: done.GetMessage()}, nil
	}
	return link.Did(kit.Plain(done.GetMessage())), nil
}

// text is a field for a note of any length, which has the keyboard as the form opens.
func text(label string, value state.Binding[string]) element.Node {
	return component.TextArea(component.TextAreaProps{Rows: 5, MaxRows: 10, ExternalEditor: true, TextField: component.TextField{Field: component.Field[string]{
		Props: component.Props{Label: label, AutoFocus: true}, Value: value, Hint: "Ctrl+Enter saves. Ctrl+G opens your editor.",
		Validate: func(text string) error {
			if strings.TrimSpace(text) == "" {
				return errors.New("It cannot be empty.")
			}
			return nil
		}}}})
}

func all(at *memoryv1.StateResponse) []note {
	var rows []note
	for _, wait := range at.GetPending() {
		rows = append(rows, note{wait: wait})
	}
	for _, file := range at.GetTargets() {
		for i, entry := range file.GetEntries() {
			n := note{file: file, entry: entry}
			if i < len(file.GetWritten()) {
				n.written = file.GetWritten()[i]
			}
			rows = append(rows, n)
		}
	}
	return rows
}

func row(words *lang.Language, at *memoryv1.StateResponse, n note) ui.Row {
	if n.wait != nil {
		return ui.Row{State: ui.Attention, Name: summary(words, at, n.wait), Status: "Waits"}
	}
	r := ui.Row{Name: brief(n.entry), Status: kit.Away(words, n.written)}
	if !n.file.GetEnabled() {
		r.State, r.Status = ui.Off, "Not read"
	}
	return r
}

// brief is the start of a note on one line, short enough for the header.
func brief(text string) string {
	const most = 64
	short := line(text)
	if len([]rune(short)) <= most {
		return short
	}
	short = string([]rune(short)[:most])
	if at := strings.LastIndexByte(short, ' '); at > most/2 {
		short = short[:at]
	}
	return short + "..."
}

// whole shows a note where its title does not show all of it.
func whole(text string) element.Node {
	if brief(text) == kit.Plain(text) {
		return nil
	}
	return component.Text(kit.Plain(text), ui.Prose)
}

// line is a text on one line.
func line(text string) string { return kit.Plain(strings.Join(strings.Fields(text), " ")) }

// near is how full a file is from which it is worth a warning.
const near = 0.9

// fill says how full each file is, in the characters the server counts.
func fill(words *lang.Language, at *memoryv1.StateResponse) element.Node {
	parts := make([]element.Node, 0, len(at.GetTargets()))
	for _, file := range at.GetTargets() {
		mark := ui.Plain
		if file.GetLimit() > 0 && float64(file.GetUsed()) >= near*float64(file.GetLimit()) {
			mark = ui.Attention
		}
		said := file.GetTitle() + " " + fullness(words, at, file.GetName())
		if !file.GetEnabled() {
			mark, said = ui.Off, said+", not read by the agent"
		}
		parts = append(parts, component.Row(component.Props{Key: file.GetName(), FlexShrink: style.Off}, ui.Status(mark, said)))
	}
	if len(at.GetTargets()) > 0 && !at.GetTool() {
		parts = append(parts, ui.Status(ui.Attention, "The agent has no memory tool here, so it writes no notes."))
	}
	return component.Row(component.Props{ColumnGap: 2, RowGap: style.Zero, FlexWrap: style.On}, parts...)
}

func fullness(words *lang.Language, at *memoryv1.StateResponse, name string) string {
	i := slices.IndexFunc(at.GetTargets(), func(f *memoryv1.Target) bool { return f.GetName() == name })
	if i < 0 {
		return ""
	}
	return words.Number(at.GetTargets()[i].GetUsed()) + " of " + words.Number(at.GetTargets()[i].GetLimit()) + " characters"
}

// place says how full a file is and where it lies.
func place(words *lang.Language, at *memoryv1.StateResponse, name string) string {
	for _, file := range at.GetTargets() {
		if file.GetName() == name {
			return fullness(words, at, name) + ", in " + kit.Plain(file.GetPath())
		}
	}
	return ""
}

func titleOf(at *memoryv1.StateResponse, name string) string {
	for _, file := range at.GetTargets() {
		if file.GetName() == name {
			return file.GetTitle()
		}
	}
	return name
}

// summary says what a change that waits does.
func summary(words *lang.Language, at *memoryv1.StateResponse, w *memoryv1.Staged) string {
	in := titleOf(at, w.GetTarget())
	if len(w.GetChanges()) != 1 {
		return words.N(len(w.GetChanges()), "%s change to ", "%s changes to ", words.Number(len(w.GetChanges()))) + in
	}
	switch x := w.GetChanges()[0]; {
	case x.GetBefore() == "":
		return "Add to " + in + ": " + brief(x.GetAfter())
	case x.GetAfter() == "":
		return "Forget from " + in + ": " + brief(x.GetBefore())
	default:
		return "Change in " + in + ": " + brief(x.GetBefore())
	}
}

// writers say who wrote a change, by the server's word for it.
var writers = map[string]string{"agent": "The agent, in a conversation", "foreground": "The agent, in a conversation", "review": "The agent, in a review after a conversation",
	"background_review": "The agent, in a review after a conversation"}

func waitFacts(words *lang.Language, at *memoryv1.StateResponse, w *memoryv1.Staged) element.Node {
	var facts kit.Facts
	facts.Add("In", titleOf(at, w.GetTarget()), fullness(words, at, w.GetTarget()))
	facts.Add("Written by", cmp.Or(writers[w.GetOrigin()], w.GetOrigin()))
	facts.Add("Since", kit.At(words, w.GetCreated()))
	return ui.Sheet(facts...)
}

// changes shows each change as the note before and after it.
func changes(w *memoryv1.Staged) element.Node {
	parts := make([]element.Node, len(w.GetChanges()))
	for i, x := range w.GetChanges() {
		what := "Changes a note"
		switch {
		case x.GetBefore() == "":
			what = "Adds a note"
		case x.GetAfter() == "":
			what = "Forgets a note"
		}
		parts[i] = kit.Section(what, component.DiffView(component.DiffViewProps{Old: kit.Plain(x.GetBefore()), New: kit.Plain(x.GetAfter()), NoGutter: true, WordDiff: true, TextWrap: style.WrapWord, ContextLines: 1000}))
	}
	return kit.Stack(parts...)
}

type decideProps struct {
	at    *memoryv1.StateResponse
	id    string
	shut  func()
	again func()
}

// decide shows a change that waits whole and takes the answer. One the server cannot apply goes on waiting, and says why.
var decide = component.New(func(c *state.Ctx, p decideProps) element.Node {
	words, tell := link.Words(c), kit.UseTell(c)
	answer := func(name string, call func(memoryv1connect.MemoryServiceClient, context.Context, *memoryv1.PendingRequest) (*memoryv1.ChangeResponse, error)) link.Act[string] {
		return link.Act[string]{Name: name, Inline: true, Done: func(_ string, out link.Outcome) { p.again(); p.shut(); tell(name, out) },
			Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
				done, err := call(memoryv1connect.NewMemoryServiceClient(conn), ctx, &memoryv1.PendingRequest{Id: id})
				return link.Did(kit.Plain(done.GetMessage())), err
			}}
	}
	approve := link.Do(c, answer("Approve a note", func(m memoryv1connect.MemoryServiceClient, ctx context.Context, r *memoryv1.PendingRequest) (*memoryv1.ChangeResponse, error) {
		return m.Approve(ctx, r)
	}))
	reject := link.Do(c, answer("Reject a note", func(m memoryv1connect.MemoryServiceClient, ctx context.Context, r *memoryv1.PendingRequest) (*memoryv1.ChangeResponse, error) {
		return m.Reject(ctx, r)
	}))
	i := slices.IndexFunc(p.at.GetPending(), func(w *memoryv1.Staged) bool { return w.GetId() == p.id })
	if i < 0 {
		return kit.Reading("Change to the notes", p.shut, component.Col(component.Props{Gap: 1}, ui.Status(ui.Plain, "This change no longer waits. It was answered or it ran out."), ui.Buttons(false, ui.Can("Close", "", p.shut))))
	}
	w := p.at.GetPending()[i]
	yes, no := ui.Do("Approve", "y", approve, w.GetId()), ui.Do("Reject", "n", reject, w.GetId())
	yes.Waits, no.Waits = yes.Waits || reject.Pending(), no.Waits || approve.Pending()
	// The keyboard is on the whole of it, so Enter answers nothing.
	return kit.Reading("Change to the notes", p.shut, component.Col(component.Props{Gap: 1, MinHeight: style.Zero, Role: "group", Label: "The change", Focusable: true, AutoFocus: true, TabIndex: -1}, shell.Judge(shell.Judged{About: w.String(), Grants: map[string]bool{"y": true},
		Body: []element.Node{waitFacts(words, p.at, w), changes(w)}, Commands: []ui.Command{yes, no}}), ui.Outcome(approve), ui.Outcome(reject)))
})
