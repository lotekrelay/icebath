package memory

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Memory view tabs.
const (
	tabNotes    = "notes"
	tabWaiting  = "waiting"
	tabServices = "services"
)

// memoryPlace is the part of the view that a /memory argument opens.
type memoryPlace struct {
	tab   string
	ref   string // Pending change's ID, or a service name
	erase string // Note files to offer to erase, if any
}

// parseMemory reads the /memory argument. The command makes its changes before the view opens, so the view only shows the part that
// the command changed.
func parseMemory(arg string) memoryPlace {
	verb, rest := verbOf(arg)
	switch verb {
	case "pending", "approval", "mode":
		return memoryPlace{tab: tabWaiting}
	case "approve", "apply", "reject", "deny", "drop":
		return memoryPlace{tab: tabWaiting, ref: rest}
	case "services", "providers":
		return memoryPlace{tab: tabServices}
	case "setup", "use":
		name, _, _ := strings.Cut(rest, " ")
		return memoryPlace{tab: tabServices, ref: name}
	case "reset", "erase":
		words := strings.Fields(strings.ToLower(rest))
		switch {
		case len(words) == 0:
			return memoryPlace{tab: tabNotes, erase: eraseAll}
		case words[len(words)-1] == "confirm":
			return memoryPlace{tab: tabNotes}
		}
		return memoryPlace{tab: tabNotes, erase: words[0]}
	}
	return memoryPlace{tab: tabNotes}
}

// memoryView shows the notes, the pending note changes and the memory services.
var memoryView = component.New(func(c *state.Ctx, at memoryPlace) element.Node {
	env := kit.Use(c)
	// The agent writes its notes while it replies, so they reload when a reply starts and when it ends.
	held := kit.UseQuery(c, func(ctx context.Context) (*memoryv1.StateResponse, error) {
		return notes(env).State(ctx, &memoryv1.StateRequest{})
	})
	useReload(c, held.Reload, kit.UseSession(c).Busy)
	// The effect runs again after a page above this page closes, but the question must appear only once.
	asked := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if at.erase != "" && !asked.Current {
			asked.Current = true
			erase(env, at.erase, held.Reload)
		}
		return nil
	}, state.OnMount)
	return kit.Body(kit.BodyProps{
		About:   kit.T("The agent remembers these notes from one session to the next."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: held.Reload}},
	},
		kit.Load(held, func(r *memoryv1.StateResponse) element.Node {
			total := 0
			for _, t := range r.GetTargets() {
				total += len(t.GetEntries())
			}
			props := memoryProps{state: r, reload: held.Reload, at: at}
			return kit.Tabs(at.tab,
				kit.Tab{ID: tabNotes, Label: kit.T("Notes"), Badge: badge(total), Content: notesTab(props)},
				kit.Tab{ID: tabWaiting, Label: kit.T("Waiting for approval"), Badge: badge(len(r.GetPending())), Content: waitingTab(props)},
				kit.Tab{ID: tabServices, Label: kit.T("Memory services"), Content: servicesTab(props)},
			)
		}),
	)
})

// memoryProps are the memory tabs' props.
type memoryProps struct {
	state  *memoryv1.StateResponse
	reload func()
	at     memoryPlace
}

// note is an entry in one of the note files.
type note struct {
	target  *memoryv1.Target
	text    string
	written *timestamppb.Timestamp // When the note was written, or nil if unknown
	key     string
}

// notesOf returns the entries from every note file.
func notesOf(targets []*memoryv1.Target) []note {
	var all []note
	for _, t := range targets {
		for i, entry := range t.GetEntries() {
			n := note{target: t, text: entry, key: t.GetName() + "/" + strconv.Itoa(i)}
			if at := t.GetWritten(); i < len(at) && at[i].GetSeconds() > 0 {
				n.written = at[i]
			}
			all = append(all, n)
		}
	}
	return all
}

// notesTab shows how full the note files are and lists the notes in a table.
var notesTab = component.New(func(c *state.Ctx, props memoryProps) element.Node {
	env := kit.Use(c)
	files := make([]kit.Fact, 0, len(props.state.GetTargets())+1)
	for _, t := range props.state.GetTargets() {
		files = append(files, kit.Fact{Label: t.GetTitle(), Value: fullness(t), Tone: fullTone(t), Hint: t.GetAbout() + "\n" + t.GetPath()})
	}
	if !props.state.GetTool() {
		files = append(files, kit.Fact{Label: kit.T("Memory tool"), Tone: style.Warning,
			Value: kit.T("Off, so the agent cannot change its notes on its own.")})
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Notes"), Actions: []kit.Action{
		{Label: kit.T("Add a note"), Key: "a", Primary: true, Do: func() { addNote(env, props.state.GetTargets(), props.reload) }},
		{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, "memory") }},
		{Label: kit.T("Erase notes"), Key: "x", Tone: style.Danger, Do: func() { chooseErase(env, props.reload) }},
	}},
		kit.Facts(files...),
		kit.Table(kit.TableProps[note]{
			Label: kit.T("Notes"), Items: notesOf(props.state.GetTargets()), Key: func(n note) string { return n.key }, Filter: true,
			Empty: kit.T("There are no notes yet. The agent writes them as it learns, and you can add one yourself."),
			Columns: []kit.Column[note]{
				{Title: kit.T("File"), Width: 14, Text: func(n note) string { return n.target.GetTitle() }},
				{Title: kit.T("Note"), Width: style.Fr(1), Text: func(n note) string { return line(n.text) }},
				{Title: kit.T("Written"), Width: 17, Quiet: true, Text: func(n note) string { return short(n.written) }},
			},
			OnOpen: func(n note) { env.Push(n.target.GetTitle(), notePage(noteProps{note: n, reload: props.reload})) },
			Actions: func(n note) []kit.Action {
				return noteActions(env, n, props.reload)
			},
		}),
	)
})

// fullness describes how full a note file is, and whether the file is off.
func fullness(t *memoryv1.Target) string {
	used := kit.T("%s of %s characters used, %s", kit.Number(t.GetUsed()), kit.Number(t.GetLimit()),
		kit.N(len(t.GetEntries()), "%d note", "%d notes", len(t.GetEntries())))
	if !t.GetEnabled() {
		return kit.T("Off, so the agent does not read this file. %s.", used)
	}
	return used
}

// fullTone returns the color for a note file's fullness.
func fullTone(t *memoryv1.Target) style.Tone {
	if !t.GetEnabled() || t.GetLimit() > 0 && t.GetUsed()*10 >= t.GetLimit()*9 {
		return style.Warning
	}
	return style.Neutral
}

// noteProps are the props of notePage.
type noteProps struct {
	note
	reload func()
}

// notePage shows a whole note.
var notePage = component.New(func(c *state.Ctx, props noteProps) element.Node {
	env := kit.Use(c)
	// The server identifies a note by its text, so the page closes after a change because its note does not exist anymore.
	return kit.Body(kit.BodyProps{Group: kit.T("Note"), Actions: noteActions(env, props.note, func() {
		props.reload()
		env.Back()
	})},
		kit.Facts(
			kit.Fact{Label: kit.T("Kept in"), Value: props.target.GetTitle()},
			kit.Fact{Label: kit.T("Written"), Value: when(props.written)},
			kit.Fact{Label: kit.T("File"), Value: props.target.GetPath()},
		),
		scroll(component.Markdown(component.MarkdownProps{Content: props.text})),
	)
})

// noteActions returns a note's actions. They call done after a change.
func noteActions(env *kit.Env, n note, done func()) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Edit"), Key: "e", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Edit the note"), Label: kit.T("Note"), Value: n.text, Lines: true, Yes: kit.T("Save"),
				Hint: kit.T("Every new session reads this note. Press Ctrl+Enter to save it."),
				Submit: func(ctx context.Context, text string) error {
					answer, err := notes(env).Edit(ctx, &memoryv1.EditRequest{
						Target: n.target.GetName(), Entry: n.text, Text: text, RequestId: uuid.NewString(),
					})
					if err == nil {
						told(env, kit.T("Edit the note"), answer.GetMessage())
						done()
					}
					return err
				},
			})
		}},
		{Label: kit.T("Copy"), Key: "c", Do: func() { env.Copy(n.text) }},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove this note? The agent forgets it, and you cannot undo this.\n\n%s", clip(n.text, 300)),
			Run: func(ctx context.Context) error {
				answer, err := notes(env).Remove(ctx, &memoryv1.RemoveRequest{
					Target: n.target.GetName(), Entry: n.text, RequestId: uuid.NewString(),
				})
				if err == nil {
					told(env, kit.T("Remove the note"), answer.GetMessage())
					done()
				}
				return err
			}},
	}
}

// clip returns text as a single line. If it is longer than most characters, clip cuts it there and adds "...".
func clip(s string, most int) string {
	if all := []rune(line(s)); len(all) > most {
		return string(all[:most]) + "..."
	}
	return line(s)
}

// addNote asks for a note and its file.
func addNote(env *kit.Env, targets []*memoryv1.Target, done func()) {
	files := make([]kit.Choice, len(targets))
	first := ""
	for i, t := range targets {
		files[i] = kit.Choice{Value: t.GetName(), Label: t.GetTitle(), About: t.GetAbout()}
		if first == "" {
			first = t.GetName()
		}
	}
	env.Ask(kit.T("Add a note"), kit.FormProps{
		Message: &memoryv1.AddRequest{Target: first}, Only: []string{"target", "text"}, Lines: []string{"text"}, Yes: kit.T("Add"),
		Labels:  map[string]string{"target": kit.T("Keep it in"), "text": kit.T("Note")},
		Choices: map[string][]kit.Choice{"target": files},
		Hints: map[string]string{
			"target": kit.T("Notes about the work, or notes about you."),
			"text":   kit.T("One fact in a sentence or two works best, because every new session reads it."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := notes(env).Add(ctx, m.(*memoryv1.AddRequest))
			if err == nil {
				told(env, kit.T("Add a note"), answer.GetMessage())
				done()
			}
			return err
		},
	})
}

// Reset targets.
const (
	eraseAll   = "all"
	eraseNotes = "notes"
	eraseUser  = "user"
)

// chooseErase asks which notes to erase.
func chooseErase(env *kit.Env, done func()) {
	env.Choose(kit.Choosing{Title: kit.T("Erase notes"), Options: []kit.Choice{
		{Value: eraseNotes, Label: kit.T("The agent's notes"), About: kit.T("Facts it has learned about the work")},
		{Value: eraseUser, Label: kit.T("The notes about you"), About: kit.T("Who you are and how you work")},
		{Value: eraseAll, Label: kit.T("All notes"), About: kit.T("Both files")},
	}, Pick: func(ctx context.Context, target string) error { return askErase(ctx, env, target, done) }})
}

// erase runs askErase in the background.
func erase(env *kit.Env, target string, done func()) {
	env.Go(kit.T("Erase notes"), func(ctx context.Context) error { return askErase(ctx, env, target, done) })
}

// askErase shows which notes would be erased and erases them if the user confirms.
func askErase(ctx context.Context, env *kit.Env, target string, done func()) error {
	preview, err := notes(env).Reset(ctx, &memoryv1.ResetRequest{Target: target, Preview: true})
	if err != nil {
		return err
	}
	if len(preview.GetErased()) == 0 {
		env.Notify(style.Neutral, kit.T("Erase notes"), preview.GetMessage())
		return nil
	}
	env.Confirm(kit.Confirmation{
		Title: kit.T("Erase notes"), Body: preview.GetMessage(), Tone: style.Danger, Yes: kit.T("Erase"), No: kit.T("Keep them"),
		Run: func(ctx context.Context) error {
			answer, err := notes(env).Reset(ctx, &memoryv1.ResetRequest{Target: target, RequestId: uuid.NewString()})
			if err == nil {
				told(env, kit.T("Erase notes"), answer.GetMessage())
				done()
			}
			return err
		},
	})
	return nil
}
