package views

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	memoryv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/memory/v1/memoryv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// memoryView shows the note changes that wait for approval, the agent's note files with their entries, and the memory services.
func memoryView() View {
	return View{
		Target: "memory", Title: "Memory", About: "Note changes waiting for approval, the agent's notes, and the memory service beside them",
		Group: GroupWorkspace, Words: "notes remember recall user approval pending service erase",
		Render: func(open Open) m.Node { return memoryPage(open) },
	}
}

// The memory view's tabs, by their IDs.
const (
	memoryTabWaiting  = "waiting"
	memoryTabNotes    = "notes"
	memoryTabServices = "services"
)

// memoryAsked is what the argument the memory view opens with asks for.
type memoryAsked struct {
	// profile is the profile to act in, and the window's profile when it is empty
	profile string
	// tab is the tab to show, empty to pick a tab once the state is read, and choose is the key to choose in it
	tab, choose string
}

// memoryParse reads what /memory was given: an optional @profile, then one of its verbs with the words after it.
func memoryParse(argument string) memoryAsked {
	var asked memoryAsked
	words := strings.Fields(argument)
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) == 0 {
		return asked
	}
	first := ""
	if len(words) > 1 {
		first = words[1]
	}
	switch strings.ToLower(words[0]) {
	case memoryTabWaiting, "pending", "approval", "mode":
		asked.tab = memoryTabWaiting
	case "approve", "apply", "reject", "deny", "drop":
		asked.tab, asked.choose = memoryTabWaiting, first
	case memoryTabServices, "providers", "setup", "use":
		asked.tab = memoryTabServices
		if first != "" {
			asked.choose = "service:" + first
		}
	default:
		asked.tab = memoryTabNotes
	}
	return asked
}

// memoryJump is the tab the memory view shows, the item it chooses there, and how often the user was sent somewhere.
type memoryJump struct {
	tab, choose string
	n           int
}

// memoryFrame is what the memory view gives each of its tabs.
type memoryFrame struct {
	// profile is the profile the view acts in, and the window's profile when it is empty
	profile string
	// page is the frame around the tab, and choose the key to choose when the tab opens
	page   kit.PageProps
	choose string
	// state is the profile's notes, the changes that wait and the memory services
	state kit.Load[*memoryv1.StateResponse]
}

// memoryPage draws the memory view: the tab the user chose, under one frame with the tabs.
var memoryPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	asked := memoryParse(open.Argument)
	jump, setJump := m.UseState(c, memoryJump{tab: cmp.Or(asked.tab, memoryTabNotes), choose: asked.choose})
	// Mark pending changes as looked on mount when opening directly to waiting or default view (which switches to waiting if pending exist).
	marked := m.UseRef(c, asked.tab == "" || asked.tab == memoryTabWaiting)
	state := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*memoryv1.StateResponse, error) {
		return memoryv1connect.NewMemoryServiceClient(conn).State(ctx, &memoryv1.StateRequest{Profile: asked.profile, Looked: marked.Current})
	}, nil, asked.profile)
	// With nothing named, the view opens on notes, and switches to waiting changes when any are pending without refetching.
	m.UseEffect(c, func() m.Cleanup {
		if asked.tab == "" && state.Ready && len(state.Value.GetPending()) > 0 && jump.n == 0 {
			setJump(memoryJump{tab: memoryTabWaiting, n: 1})
		}
		return nil
	}, state.Ready)
	held := state.Value
	entries := 0
	for _, target := range held.GetTargets() {
		entries += len(target.GetEntries())
	}
	tabs := []kit.Tab{
		{ID: memoryTabNotes, Title: w.As("memo", "Notes"), Count: entries},
		{ID: memoryTabWaiting, Title: w.T("Waiting"), Count: len(held.GetPending())},
		{ID: memoryTabServices, Title: w.T("Services")},
	}
	title := w.As("agent", "Memory")
	if asked.profile != "" {
		title = w.T("Memory in %s", asked.profile)
	}
	frame := memoryFrame{profile: asked.profile, choose: jump.choose, state: state,
		page: kit.PageProps{Title: title, Tabs: tabs, Tab: jump.tab, Close: open.Close, Busy: state.Loading && state.Ready,
			OnTab: func(id string) {
				setJump(memoryJump{tab: id, n: jump.n + 1})
				if id == memoryTabWaiting && !marked.Current {
					marked.Current = true
					state.Reload()
				}
			},
			Actions: []kit.Action{
				{Key: "R", Title: w.T("refresh"), Run: state.Reload},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("memory") }},
			}},
	}
	var body m.Node
	switch jump.tab {
	case memoryTabWaiting:
		body = memoryWaitingTab(frame)
	case memoryTabServices:
		body = memoryServicesTab(frame)
	default:
		body = memoryNotesTab(frame)
	}
	return m.Fragment(body).Key(jump.tab + ":" + strconv.Itoa(jump.n))
})

// memoryAt returns the time a timestamp gives, and the zero time for a timestamp that was never set or was recorded as the epoch.
func memoryAt(stamp *timestamppb.Timestamp) time.Time {
	if stamp.GetSeconds() == 0 && stamp.GetNanos() == 0 {
		return time.Time{}
	}
	return kit.At(stamp)
}

// memoryWhen returns the date and the time a timestamp gives, and nothing when the timestamp was never set.
func memoryWhen(w *lang.Language, stamp *timestamppb.Timestamp) string {
	at := memoryAt(stamp)
	if at.IsZero() {
		return ""
	}
	return w.When(at)
}

// memoryTell tells the user what the server said about a change to the notes or to the memory service.
func memoryTell(app *core.App, tone core.Tone, text string) {
	if strings.TrimSpace(text) != "" {
		app.Notify(core.Note{Tone: tone, Title: app.Words.Get().As("agent", "Memory"), Text: text})
	}
}

// memoryTitles returns the titles of the note files by their names.
func memoryTitles(held *memoryv1.StateResponse) map[string]string {
	titles := map[string]string{}
	for _, target := range held.GetTargets() {
		titles[target.GetName()] = cmp.Or(target.GetTitle(), target.GetName())
	}
	return titles
}

// memoryOrigin words where a waiting note change came from.
func memoryOrigin(w *lang.Language, origin string) string {
	if origin == "review" {
		return w.T("A review in the background")
	}
	return w.T("The agent")
}

// memoryWaitingTab lists the note changes that wait for the user's approval, each showing what it changes, and approves and rejects them.
var memoryWaitingTab = m.Component(func(c *m.Ctx, f memoryFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	held := f.state.Value
	pending := held.GetPending()
	titles := memoryTitles(held)
	client := func(conn core.Conn) memoryv1connect.MemoryServiceClient {
		return memoryv1connect.NewMemoryServiceClient(conn)
	}
	decide := func(ctx context.Context, conn core.Conn, id string, approve bool) (string, error) {
		request := &memoryv1.PendingRequest{Profile: f.profile, Id: id, RequestId: uuid.NewString()}
		var answer *memoryv1.ChangeResponse
		var err error
		if approve {
			answer, err = client(conn).Approve(ctx, request)
		} else {
			answer, err = client(conn).Reject(ctx, request)
		}
		return answer.GetMessage(), err
	}
	every := func(approve bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			var said []string
			for _, staged := range pending {
				text, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) {
					return decide(ctx, conn, staged.GetId(), approve)
				})
				switch {
				case core.Code(err) == connect.CodeNotFound:
				case err != nil:
					f.state.Reload()
					return err
				default:
					said = append(said, text)
				}
			}
			f.state.Reload()
			memoryTell(app, core.ToneGood, strings.Join(said, " "))
			return nil
		}
	}
	approval := func() { nav.Setting("memory.write_approval") }

	page := f.page
	if f.state.Ready {
		page.Note = w.T("Note changes apply without asking")
		if held.GetApproval() {
			page.Note = w.T("Note changes wait for your approval")
		}
	}
	page.Busy = page.Busy || run.Busy
	page.Actions = append([]kit.Action{
		{Key: "A", Title: w.T("approve all"), Off: off(len(pending) == 0, w.T("No change is waiting.")), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Approve every waiting change?"), Action: w.T("Approve all"), Close: close,
					About: w.T("Each change is written to its note file, oldest first. A change that cannot be written stays here and says why."),
					Run:   every(true)})
			})
		}},
		{Key: "D", Title: w.T("reject all"), Off: off(len(pending) == 0, w.T("No change is waiting.")), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Reject every waiting change?"), Danger: true, Action: w.T("Reject all"), Close: close,
					About: w.T("The changes are dropped, and nothing is written to the notes."), Run: every(false)})
			})
		}},
		{Key: "a", Title: w.T("approval setting"), Run: approval},
	}, f.page.Actions...)
	empty := kit.EmptyProps{Loading: !f.state.Ready && f.state.Problem == "", Problem: f.state.Problem, Title: w.T("No note change is waiting"),
		About: w.T("When the agent changes its notes where nobody can approve the change at once, such as in a scheduled job or a review, the change waits here.")}
	if f.state.Ready && !held.GetApproval() {
		empty.About = w.T("The agent changes its notes without asking right now. Turn approval on to review each change before it is written.")
		empty.Action = &kit.Action{Title: w.T("Ask before note changes"), Run: approval}
	}
	return kit.Browse(kit.BrowseProps[*memoryv1.Staged]{
		Page: page, ID: "memory-waiting", Items: pending, Choose: f.choose, Empty: empty,
		Row: func(staged *memoryv1.Staged) kit.Row {
			title, badge := memoryGist(w, staged)
			return kit.Row{Key: staged.GetId(), Title: title, Note: cmp.Or(titles[staged.GetTarget()], staged.GetTarget()), Badge: badge,
				Tone: core.ToneWarn, Find: staged.GetId()}
		},
		Detail: func(staged *memoryv1.Staged) m.Node {
			file := cmp.Or(titles[staged.GetTarget()], staged.GetTarget())
			var diffs []m.Node
			for n, change := range staged.GetChanges() {
				diffs = append(diffs, m.DiffView(m.DiffViewProps{Old: change.GetBefore(), New: change.GetAfter(), WordDiff: true, ContextLines: -1,
					Style: m.NewStyle().WPct(100)}).Key("change:"+strconv.Itoa(n)))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, w.T("Change to %s", file), memoryOrigin(w, staged.GetOrigin())),
				kit.Facts([]kit.Fact{
					{Name: w.As("noun", "Change"), Value: staged.GetId(), Code: true},
					{Name: w.T("Note file"), Value: file},
					{Name: w.As("sender", "From"), Value: memoryOrigin(w, staged.GetOrigin())},
					{Name: w.T("Proposed"), Value: memoryWhen(w, staged.GetCreated())},
				}),
				kit.Part(th, w.T("The change"), diffs...),
			)
		},
		Actions: func(staged *memoryv1.Staged) []kit.Action {
			id := staged.GetId()
			return []kit.Action{
				{Key: "enter", Title: w.T("approve"), Main: true, Run: func() {
					run.Do(w.As("agent", "Memory"), func(ctx context.Context, conn core.Conn) error {
						said, err := decide(ctx, conn, id, true)
						if err == nil {
							memoryTell(app, core.ToneGood, said)
						}
						return err
					}, f.state.Reload)
				}},
				{Key: "d", Title: w.T("reject"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Reject this change?"), Danger: true, Action: w.T("Reject"), Close: close,
							About: w.T("The change is dropped, and nothing is written to the notes."),
							Run: func(ctx context.Context) error {
								said, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) { return decide(ctx, conn, id, false) })
								if err == nil {
									memoryTell(app, core.ToneGood, said)
									f.state.Reload()
								}
								return err
							}})
					})
				}},
				{Key: "c", Title: w.T("copy ID"), Run: func() {
					clip.Copy(id)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.As("agent", "Memory"), Text: w.T("Copied %s.", id), Key: "memory-copy"})
				}},
			}
		},
	})
})

// memoryGist returns a line that says what a waiting note change does, and a short tag for the kind of change.
func memoryGist(w *lang.Language, staged *memoryv1.Staged) (string, string) {
	changes := staged.GetChanges()
	if len(changes) == 0 {
		return staged.GetId(), ""
	}
	first := changes[0]
	badge := w.As("noun", "edit")
	switch {
	case first.GetBefore() == "":
		badge = w.As("state", "new")
	case first.GetAfter() == "":
		badge = w.T("removal")
	}
	if len(changes) > 1 {
		badge = w.N(len(changes), "%d change", "%d changes", len(changes))
	}
	return kit.OneLine(cmp.Or(first.GetAfter(), first.GetBefore())), badge
}

// memoryNote is one row in the notes tab: a note file, or one entry in it.
type memoryNote struct {
	target *memoryv1.Target
	// entry is where the entry comes in the file, -1 for the file itself
	entry int
}

// memoryNoteKey returns what tells a notes tab row from the others.
func memoryNoteKey(note memoryNote) string {
	if note.entry < 0 {
		return "file:" + note.target.GetName()
	}
	return note.target.GetName() + ":" + strconv.Itoa(note.entry)
}

// memoryNotesTab lists the agent's note files with their entries under them, and adds, edits, removes and erases notes.
var memoryNotesTab = m.Component(func(c *m.Ctx, f memoryFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	life := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		return cancel
	}, m.OnMount)
	mountCtx := func() context.Context {
		if life.Current != nil {
			return life.Current
		}
		return app.Context()
	}
	held := f.state.Value
	var notes []memoryNote
	for _, target := range held.GetTargets() {
		notes = append(notes, memoryNote{target: target, entry: -1})
		for n := range target.GetEntries() {
			notes = append(notes, memoryNote{target: target, entry: n})
		}
	}
	client := func(conn core.Conn) memoryv1connect.MemoryServiceClient {
		return memoryv1connect.NewMemoryServiceClient(conn)
	}
	add := func(target string) {
		var options []kit.Option
		for _, file := range held.GetTargets() {
			options = append(options, kit.Option{Value: file.GetName(), Title: cmp.Or(file.GetTitle(), file.GetName()), About: kit.OneLine(file.GetAbout())})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("New note"), Action: w.T("Add"), Close: close,
				About: w.T("The agent reads its notes at the start of every session."),
				Fields: []kit.Field{
					{Key: "text", Label: w.As("memo", "Note"), Kind: kit.FieldLong, Needed: true, Hint: w.T("Prefers short answers with the command first")},
					{Key: "target", Label: w.T("Note file"), Kind: kit.FieldChoice, Value: cmp.Or(target, memoryFirst(held)), Options: options},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*memoryv1.ChangeResponse, error) {
						return client(conn).Add(ctx, &memoryv1.AddRequest{Profile: f.profile, Target: values["target"],
							Text: strings.TrimSpace(values["text"]), RequestId: uuid.NewString()})
					})
					if err == nil {
						memoryTell(app, core.ToneGood, answer.GetMessage())
						f.state.Reload()
					}
					return err
				}})
		})
	}

	page := f.page
	page.Note = w.T("The memory tool is off for the agent")
	if held.GetTool() {
		page.Note = w.T("The agent reads and writes these notes")
	}
	// Every row adds a note to its own file, so the page has no separate key for a new note.
	page.Actions = append([]kit.Action{
		{Key: "D", Title: w.T("erase all"), Danger: true, Run: func() { memoryErase(mountCtx(), app, nav, w, f, "all", "") }},
	}, f.page.Actions...)
	return kit.Browse(kit.BrowseProps[memoryNote]{
		Page: page, ID: "memory-notes", Items: notes, Choose: f.choose,
		Empty: kit.EmptyProps{Loading: !f.state.Ready && f.state.Problem == "", Problem: f.state.Problem, Title: w.T("No note files"),
			About: w.T("This profile does not keep notes for the agent. A hosted profile keeps its memory in its sandbox.")},
		Row: func(note memoryNote) kit.Row {
			target := note.target
			if note.entry < 0 {
				row := kit.Row{Key: memoryNoteKey(note), Title: cmp.Or(target.GetTitle(), target.GetName()),
					Note: w.T("%s of %s characters", w.Number(target.GetUsed()), w.Number(target.GetLimit())),
					Tone: memoryFullness(target), Badge: w.N(len(target.GetEntries()), "%d note", "%d notes", len(target.GetEntries()))}
				if !target.GetEnabled() {
					row.Badge, row.Dim, row.Plain = w.T("off"), true, true
				}
				return row
			}
			text := target.GetEntries()[note.entry]
			return kit.Row{Key: memoryNoteKey(note), Title: kit.OneLine(text), Note: kit.Since(w, memoryWritten(target, note.entry)), Depth: 1,
				Plain: true, Dim: !target.GetEnabled(), Find: text}
		},
		Detail: func(note memoryNote) m.Node {
			target := note.target
			file := cmp.Or(target.GetTitle(), target.GetName())
			if note.entry < 0 {
				share := 0.0
				if target.GetLimit() > 0 {
					share = float64(target.GetUsed()) / float64(target.GetLimit())
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, file, target.GetAbout()),
					kit.Facts([]kit.Fact{
						{Name: w.T("State"), Value: w.OnOff(target.GetEnabled()), Tone: memoryOnTone(target.GetEnabled())},
						{Name: w.As("memo", "Notes"), Value: w.Number(len(target.GetEntries()))},
						{Name: w.T("Size"), Value: w.T("%s of %s characters", w.Number(target.GetUsed()), w.Number(target.GetLimit())),
							Tone: memoryFullness(target)},
						{Name: w.T("File"), Value: kit.Tilde(target.GetPath()), Code: true},
					}),
					m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(2)},
						kit.Meter(th, share, 32),
						m.Text(w.T("%s%% full", w.Number(int(share*100+0.5))), kit.Line().FGColor(th.FGSecondary))),
				)
			}
			written := ""
			if at := memoryWritten(target, note.entry); !at.IsZero() {
				written = w.T("Written %s", w.When(at))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, file, written),
				m.Text(kit.Clean(target.GetEntries()[note.entry]), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)),
			)
		},
		Actions: func(note memoryNote) []kit.Action {
			target := note.target
			name, file := target.GetName(), cmp.Or(target.GetTitle(), target.GetName())
			if note.entry < 0 {
				acts := []kit.Action{
					{Key: "n", Title: w.T("new note"), Main: true, Run: func() { add(name) }},
					{Key: "d", Title: w.T("erase"), Danger: true, Run: func() { memoryErase(mountCtx(), app, nav, w, f, name, file) }},
				}
				if path := target.GetPath(); path != "" {
					acts = append(acts, kit.Action{Key: "c", Title: w.T("copy path"), Run: func() {
						clip.Copy(path)
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.As("agent", "Memory"), Text: w.T("Copied the file path."), Key: "memory-copy"})
					}})
				}
				return acts
			}
			text := target.GetEntries()[note.entry]
			return []kit.Action{
				{Key: "e", Title: w.T("edit"), Main: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Form(kit.FormProps{Title: w.T("Edit the note"), Action: w.T("Save"), Close: close,
							Fields: []kit.Field{{Key: "text", Label: w.As("memo", "Note"), Kind: kit.FieldLong, Value: text,
								Help: w.T("Leave it blank to remove the note.")}},
							Submit: func(ctx context.Context, values map[string]string) error {
								written := strings.TrimSpace(values["text"])
								edit := func(ctx context.Context) error {
									answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*memoryv1.ChangeResponse, error) {
										return client(conn).Edit(ctx, &memoryv1.EditRequest{Profile: f.profile, Target: name, Entry: text, Text: written,
											RequestId: uuid.NewString()})
									})
									if err == nil {
										memoryTell(app, core.ToneGood, answer.GetMessage())
										f.state.Reload()
									}
									return err
								}
								if written != "" {
									return edit(ctx)
								}
								nav.Ask(func(close func()) m.Node {
									return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove this note?"), Detail: kit.OneLine(text), Danger: true,
										Action: w.T("Remove"), Close: close, About: w.T("The agent no longer reads it in its sessions."), Run: edit})
								})
								return nil
							}})
					})
				}},
				{Key: "n", Title: w.T("new note"), Run: func() { add(name) }},
				{Key: "c", Title: w.T("copy"), Run: func() {
					clip.Copy(text)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.As("agent", "Memory"), Text: w.T("Copied the note."), Key: "memory-copy"})
				}},
				{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove this note?"), Detail: kit.OneLine(text), Danger: true, Action: w.T("Remove"),
							Close: close, About: w.T("The agent no longer reads it in its sessions."),
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*memoryv1.ChangeResponse, error) {
									return client(conn).Remove(ctx, &memoryv1.RemoveRequest{Profile: f.profile, Target: name, Entry: text,
										RequestId: uuid.NewString()})
								})
								if err == nil {
									memoryTell(app, core.ToneGood, answer.GetMessage())
									f.state.Reload()
								}
								return err
							}})
					})
				}},
			}
		},
	})
})

// memoryFirst returns the name of the first note file, which a new note goes to unless the user picks another.
func memoryFirst(held *memoryv1.StateResponse) string {
	if targets := held.GetTargets(); len(targets) > 0 {
		return targets[0].GetName()
	}
	return ""
}

// memoryWritten returns when an entry in a note file was written, and the zero time when that was not recorded.
func memoryWritten(target *memoryv1.Target, entry int) time.Time {
	if written := target.GetWritten(); entry >= 0 && entry < len(written) {
		return memoryAt(written[entry])
	}
	return time.Time{}
}

// memoryFullness returns a note file's tone by how full it is.
func memoryFullness(target *memoryv1.Target) core.Tone {
	if target.GetLimit() <= 0 {
		return core.ToneGood
	}
	switch share := float64(target.GetUsed()) / float64(target.GetLimit()); {
	case share >= 0.9:
		return core.ToneError
	case share >= 0.75:
		return core.ToneWarn
	}
	return core.ToneGood
}

// memoryOnTone returns the tone for a state that is on or off.
func memoryOnTone(on bool) core.Tone {
	if on {
		return core.ToneGood
	}
	return core.ToneInfo
}

// memoryErase previews which note files will be erased and erases them after confirmation. target is "all", or one note file name
// with its title.
func memoryErase(ctx context.Context, app *core.App, nav kit.Nav, w *lang.Language, f memoryFrame, target, title string) {
	erase := func(ctx context.Context, preview bool) (*memoryv1.ResetResponse, error) {
		conn, err := app.Conn()
		if err != nil {
			return nil, err
		}
		return memoryv1connect.NewMemoryServiceClient(conn).Reset(ctx, &memoryv1.ResetRequest{Profile: f.profile, Target: target,
			Preview: preview, RequestId: uuid.NewString()})
	}
	go func() {
		preview, err := erase(ctx, true)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			app.Fail(w.As("agent", "Memory"), err)
			return
		}
		if len(preview.GetErased()) == 0 {
			memoryTell(app, core.ToneInfo, cmp.Or(preview.GetMessage(), w.T("There is nothing to erase.")))
			return
		}
		var lines []string
		for _, erased := range preview.GetErased() {
			lines = append(lines, w.T("%s: %s, %s", cmp.Or(erased.GetTitle(), erased.GetTarget()),
				w.N(erased.GetEntries(), "%d note", "%d notes", erased.GetEntries()), w.Size(float64(erased.GetBytes()))))
		}
		question := w.T("Erase every note file?")
		if title != "" {
			question = w.T("Erase %s?", title)
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: question, Detail: strings.Join(lines, "\n"), Danger: true, Action: w.T("Erase"), Close: close,
				About: w.T("The notes are deleted for good, and the agent starts these files again with nothing in them."),
				Run: func(ctx context.Context) error {
					answer, err := erase(ctx, false)
					if err == nil {
						memoryTell(app, core.ToneGood, answer.GetMessage())
						f.state.Reload()
					}
					return err
				}})
		})
	}()
}

// memoryChoice is one row in the services tab: only the built-in notes, a memory service, or a service the profile could add.
type memoryChoice struct {
	service *memoryv1.Service
	offer   *memoryv1.Offer
}

// memoryChoiceKey returns what tells a services tab row from the others.
func memoryChoiceKey(choice memoryChoice) string {
	switch {
	case choice.service != nil:
		return "service:" + choice.service.GetName()
	case choice.offer != nil:
		return "offer:" + choice.offer.GetName()
	}
	return "notes"
}

// memoryServicesTab lists the memory services this profile can use beside its notes and the services it could add, and chooses and
// sets up the service the user picks.
var memoryServicesTab = m.Component(func(c *m.Ctx, f memoryFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	held := f.state.Value
	choices := []memoryChoice{{}}
	for _, service := range held.GetServices() {
		choices = append(choices, memoryChoice{service: service})
	}
	for _, offer := range held.GetOffers() {
		choices = append(choices, memoryChoice{offer: offer})
	}
	active := held.GetService()
	page := f.page
	page.Note = w.T("Built-in notes only")
	for _, service := range held.GetServices() {
		if service.GetName() == active || service.GetActive() {
			page.Note = w.T("%s beside the notes", cmp.Or(service.GetTitle(), service.GetName()))
		}
	}
	builtin := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Use the built-in notes only?"), Action: w.T("Use the notes only"), Close: close,
				About: w.T("The memory service stops recalling and saving beside the notes. Its settings stay for later."),
				Run:   func(ctx context.Context) error { return memorySetupRun(ctx, app, w, f, "", nil) }})
		})
	}
	return kit.Browse(kit.BrowseProps[memoryChoice]{
		Page: page, ID: "memory-services", Items: choices, Choose: f.choose,
		Empty: kit.EmptyProps{Loading: !f.state.Ready && f.state.Problem == "", Problem: f.state.Problem, Title: w.T("No memory services")},
		Row: func(choice memoryChoice) kit.Row {
			switch {
			case choice.service != nil:
				service := choice.service
				row := kit.Row{Key: memoryChoiceKey(choice), Title: cmp.Or(service.GetTitle(), service.GetName()), Note: service.GetHint(),
					Plain: true, Group: w.T("Services"), Find: service.GetName() + " " + service.GetAbout()}
				if service.GetActive() || service.GetName() == active {
					row.Plain, row.Tone, row.Badge = false, core.ToneGood, w.T("in use")
					if service.GetLacks() != "" {
						row.Tone, row.Badge = core.ToneWarn, w.T("not ready")
					}
				}
				return row
			case choice.offer != nil:
				offer := choice.offer
				row := kit.Row{Key: memoryChoiceKey(choice), Title: cmp.Or(offer.GetTitle(), offer.GetName()), Note: w.T("can be installed"),
					Plain: true, Dim: true, Group: w.T("Services this profile could add"), Find: offer.GetName()}
				if offer.GetOff() {
					row.Note = w.T("installed and turned off")
				}
				return row
			}
			row := kit.Row{Key: memoryChoiceKey(choice), Title: w.T("Built-in notes only"), Note: w.T("No service beside the notes"), Plain: true,
				Group: w.T("Services")}
			if active == "" {
				row.Plain, row.Tone, row.Badge = false, core.ToneGood, w.T("in use")
			}
			return row
		},
		Detail: func(choice memoryChoice) m.Node {
			switch {
			case choice.service != nil:
				service := choice.service
				program := ""
				if service.GetProgram() != "" {
					program = service.GetProgram() + "  " + w.T("not installed yet")
					if service.GetInstalled() {
						program = service.GetProgram() + "  " + w.T("installed")
					}
				}
				var fields []kit.Fact
				for _, field := range service.GetFields() {
					fact := kit.Fact{Name: cmp.Or(field.GetTitle(), field.GetKey())}
					switch {
					case field.GetSecret() && field.GetSet():
						fact.Value, fact.Tone = w.T("Saved"), core.ToneGood
					case field.GetSet():
						fact.Value = cmp.Or(field.GetValue(), w.T("Saved"))
					default:
						fact.Value, fact.Tone = w.T("Not set up yet"), core.ToneWarn
					}
					fields = append(fields, fact)
				}
				var settings m.Node
				switch {
				case len(fields) > 0:
					settings = kit.Part(th, w.T("Settings"), kit.Facts(fields))
				case len(service.GetSettings()) > 0:
					settings = kit.Part(th, w.T("Settings"), kit.Items(th, core.ToneInfo, service.GetSettings()...))
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(service.GetTitle(), service.GetName()), service.GetAbout()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Name"), Value: service.GetName(), Code: true},
						{Name: w.T("Setup"), Value: service.GetHint()},
						{Name: w.T("Needs"), Value: service.GetLacks(), Tone: core.ToneWarn},
						{Name: w.T("Program"), Value: program},
						{Name: w.T("Site"), Value: service.GetSite(), Code: true},
						{Name: w.T("Tools"), Value: w.List(service.GetTools()...)},
					}),
					settings,
				)
			case choice.offer != nil:
				offer := choice.offer
				about := w.T("Installing it adds the service to this profile.")
				if offer.GetOff() {
					about = w.T("It is installed, and turned off for this profile.")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(offer.GetTitle(), offer.GetName()), about),
					kit.Facts([]kit.Fact{
						{Name: w.T("Name"), Value: offer.GetName(), Code: true},
						{Name: w.T("Command"), Value: offer.GetInstall(), Code: true},
					}),
				)
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, w.T("Built-in notes only"), w.T("The agent keeps its notes in this profile's note files, with no memory service beside them.")))
		},
		Actions: func(choice memoryChoice) []kit.Action {
			switch {
			case choice.service != nil:
				service := choice.service
				inUse := service.GetActive() || service.GetName() == active
				use := kit.Action{Key: "enter", Title: w.T("use"), Main: true, Run: func() { memorySetup(app, nav, w, f, service) }}
				if inUse {
					use.Title = w.T("set up")
				}
				acts := []kit.Action{use}
				if inUse {
					acts = append(acts, kit.Action{Key: "d", Title: w.T("stop using"), Danger: true, Run: builtin})
				}
				if site := service.GetSite(); site != "" {
					acts = append(acts, kit.Action{Key: "o", Title: w.T("open site"), Run: func() { nav.Link(site) }})
				}
				return acts
			case choice.offer != nil:
				offer := choice.offer
				title := w.T("install")
				if offer.GetOff() {
					title = w.T("turn on")
				}
				line := offer.GetInstall()
				return []kit.Action{{Key: "enter", Title: title, Main: true, Off: off(line == "", w.T("There is no command for it.")),
					Run: func() { nav.Command(line) }}}
			}
			return []kit.Action{{Key: "enter", Title: w.T("use"), Main: true, Off: off(active == "", w.T("Only the built-in notes are in use already.")),
				Run: builtin}}
		},
	})
})

// memorySetup asks for a memory service's settings, or only for a go ahead when it needs nothing more, and chooses the service.
func memorySetup(app *core.App, nav kit.Nav, w *lang.Language, f memoryFrame, service *memoryv1.Service) {
	name, title := service.GetName(), cmp.Or(service.GetTitle(), service.GetName())
	about := service.GetAbout()
	if program := service.GetProgram(); program != "" && !service.GetInstalled() {
		about = strings.TrimSpace(about + " " + w.T("Its program %s is installed first.", program))
	}
	if len(service.GetFields()) == 0 {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Use %s?", title), Detail: service.GetHint(), About: about, Action: w.T("Use"), Close: close,
				Run: func(ctx context.Context) error { return memorySetupRun(ctx, app, w, f, name, nil) }})
		})
		return
	}
	fields := make([]kit.Field, 0, len(service.GetFields()))
	for _, field := range service.GetFields() {
		entry := kit.Field{Key: field.GetKey(), Label: cmp.Or(field.GetTitle(), field.GetKey()), Help: field.GetAbout(), Value: field.GetValue()}
		if field.GetSecret() {
			entry.Kind, entry.Value = kit.FieldSecret, ""
			if field.GetSet() {
				entry.Hint = w.T("Saved. Leave it blank to keep it.")
			}
		}
		fields = append(fields, entry)
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Set up %s", title), About: about, Fields: fields, Action: w.T("Use"), Close: close,
			Submit: func(ctx context.Context, values map[string]string) error {
				given := map[string]string{}
				for _, field := range service.GetFields() {
					value := values[field.GetKey()]
					if field.GetSecret() && strings.TrimSpace(value) == "" {
						continue
					}
					if !field.GetSecret() && value == field.GetValue() {
						continue
					}
					given[field.GetKey()] = value
				}
				return memorySetupRun(ctx, app, w, f, name, given)
			}})
	})
}

// memorySetupRun chooses the memory service with the given settings, or only the built-in notes for an empty name, and tells the user
// what the service still needs.
func memorySetupRun(ctx context.Context, app *core.App, w *lang.Language, f memoryFrame, name string, values map[string]string) error {
	answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*memoryv1.SetupResponse, error) {
		return memoryv1connect.NewMemoryServiceClient(conn).Setup(ctx, &memoryv1.SetupRequest{Profile: f.profile, Service: name, Values: values,
			RequestId: uuid.NewString()})
	})
	if err != nil {
		return err
	}
	said := answer.GetMessage()
	if installed := answer.GetInstalled(); installed != "" {
		said = strings.TrimSpace(said + " " + w.T("Installed %s.", installed))
	}
	if missing := answer.GetMissing(); len(missing) > 0 {
		memoryTell(app, core.ToneWarn, strings.TrimSpace(said+" "+w.T("It still needs %s.", w.List(missing...))))
	} else {
		memoryTell(app, core.ToneGood, said)
	}
	f.state.Reload()
	return nil
}

// journeyView shows what the agent learned over time: the skills it wrote and the notes it saved, with how they link and when each
// came.
func journeyView() View {
	return View{
		Target: "journey", Also: []string{"learning", "memory-graph"}, Title: "Learning journey",
		About: "The skills the agent wrote and the notes it saved, over time", Group: GroupWorkspace,
		Words:  "learned timeline history graph skills notes",
		Render: func(open Open) m.Node { return journeyPage(open) },
	}
}

// The journey view's tabs, by their IDs. A tab for one kind of node is the kind after journeyTabKind.
const (
	journeyTabAll      = "all"
	journeyTabTimeline = "timeline"
	journeyTabKind     = "kind:"
)

// journeyAsked is what the argument the journey view opens with asks for.
type journeyAsked struct {
	// profile is the profile to act in, and the window's profile when it is empty
	profile string
	// kind is the word that names a kind of node to keep to, query is the words to look for in every node, and node is the node to choose
	kind, query, node string
	// timeline asks for the timeline
	timeline bool
}

// journeyParse reads what /journey was given: an optional @profile, then one of its verbs with the words after it.
func journeyParse(argument string) journeyAsked {
	var asked journeyAsked
	words := strings.Fields(argument)
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) == 0 {
		return asked
	}
	verb, rest := strings.ToLower(words[0]), words[1:]
	switch verb {
	case "", "list", "ls", journeyTabAll:
	case journeyTabTimeline:
		asked.timeline = true
	case "find", "search":
		asked.query = strings.Join(rest, " ")
	case "show", "view", "edit", "delete", "remove", "rm":
		if len(rest) > 0 {
			asked.node = rest[0]
		}
	default:
		asked.kind = verb
	}
	return asked
}

// journeyJump is the tab the journey view shows, the node it chooses there, and how often the user was sent somewhere.
type journeyJump struct {
	tab, choose string
	n           int
	// from is where the user was before an action sent them here, and where the way back goes. A switch of tab leaves it nil
	from *journeyJump
}

// journeyResolve returns which node a word names, by its ID: the node's ID, a skill's name, or the start of one ID.
func journeyResolve(nodes []*memoryv1.Node, word string) string {
	word = strings.TrimSpace(word)
	if word == "" {
		return ""
	}
	for _, node := range nodes {
		if node.GetId() == word || node.GetId() == "skill:"+word {
			return node.GetId()
		}
	}
	found := ""
	for _, node := range nodes {
		if strings.HasPrefix(node.GetId(), word) || strings.EqualFold(node.GetName(), word) {
			if found != "" {
				return ""
			}
			found = node.GetId()
		}
	}
	return found
}

// journeyPage draws what the agent learned, by kind and over time, with the full text of the node the user chose.
var journeyPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	asked := journeyParse(open.Argument)
	start := journeyTabAll
	if asked.timeline {
		start = journeyTabTimeline
	}
	jump, setJump := m.UseState(c, journeyJump{tab: start})
	query, setQuery := m.UseState(c, asked.query)
	kind := strings.TrimPrefix(jump.tab, journeyTabKind)
	if !strings.HasPrefix(jump.tab, journeyTabKind) {
		kind = ""
	}
	journey := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*memoryv1.JourneyResponse, error) {
		return memoryv1connect.NewMemoryServiceClient(conn).Journey(ctx, &memoryv1.JourneyRequest{Profile: asked.profile, Kind: kind, Query: query})
	}, []string{"skills"}, asked.profile, kind, query)
	held := journey.Value
	// Once the journey is read, the kind and the node the argument names open on their tab.
	m.UseEffect(c, func() m.Cleanup {
		if !journey.Ready || jump.n > 0 {
			return nil
		}
		next := journeyJump{tab: jump.tab, n: 1}
		for _, each := range held.GetNodeKinds() {
			if asked.kind != "" && (strings.EqualFold(asked.kind, each.GetKind()) || strings.EqualFold(asked.kind, each.GetTitle()) ||
				strings.EqualFold(asked.kind, each.GetKind()+"s")) {
				next.tab = journeyTabKind + each.GetKind()
			}
		}
		next.choose = journeyResolve(held.GetNodes(), asked.node)
		if next.tab != jump.tab || next.choose != "" {
			setJump(next)
		}
		return nil
	}, journey.Ready)

	chosen, setChosen := m.UseState(c, jump.choose)
	reading := m.UseDebounce(c, chosen, 150*time.Millisecond)
	text := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (journeyText, error) {
		if reading == "" || jump.tab == journeyTabTimeline {
			return journeyText{}, nil
		}
		answer, err := memoryv1connect.NewMemoryServiceClient(conn).Node(ctx, &memoryv1.NodeRequest{Profile: asked.profile, Id: reading})
		return journeyText{id: reading, text: answer.GetText(), skill: answer.GetSkill()}, err
	}, []string{"skills"}, asked.profile, reading, jump.tab)

	// The kind tabs count the nodes that the last unfiltered read found, so the counts stay while a tab keeps to one kind.
	counted := m.UseRef(c, map[string]int{})
	if kind == "" && journey.Ready && !journey.Loading {
		fresh := map[string]int{}
		for _, node := range held.GetNodes() {
			fresh[node.GetKind()]++
		}
		counted.Current = fresh
	}
	tabs := []kit.Tab{{ID: journeyTabAll, Title: w.T("Everything")}}
	for _, each := range held.GetNodeKinds() {
		tabs = append(tabs, kit.Tab{ID: journeyTabKind + each.GetKind(), Title: cmp.Or(each.GetTitle(), each.GetKind()), Count: counted.Current[each.GetKind()]})
	}
	tabs = append(tabs, kit.Tab{ID: journeyTabTimeline, Title: w.T("Timeline"), Count: len(held.GetEvents())})
	find := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Find on the journey"), Value: query, Hint: w.T("docker deploy"), Action: w.T("Find"), Close: close,
				About: w.T("Matches skills and notes containing every word in their name, text, category, or linked skills. Leave blank to show everything."),
				Submit: func(_ context.Context, words string) error {
					setQuery(strings.TrimSpace(words))
					return nil
				}})
		})
	}
	title := w.T("Learning journey")
	if asked.profile != "" {
		title = w.T("Learning journey in %s", asked.profile)
	}
	// The way back leaves a tab an action sent the user to for the tab they came from, and leaves the view from anywhere else.
	back := open.Close
	if jump.from != nil {
		back = func() {
			before := *jump.from
			before.n = jump.n + 1
			setJump(before)
		}
	}
	page := kit.PageProps{Title: title, Tabs: tabs, Tab: jump.tab, Close: back, Busy: journey.Loading && journey.Ready,
		OnTab: func(id string) { setJump(journeyJump{tab: id, n: jump.n + 1}) },
		Actions: []kit.Action{
			{Key: "f", Title: w.T("find"), Run: find},
			{Key: "R", Title: w.T("refresh"), Run: func() {
				journey.Reload()
				text.Reload()
			}},
		}}
	if query != "" {
		page.Actions = append(page.Actions, kit.Action{Key: "x", Title: w.T("show everything"), Run: func() { setQuery("") }})
	}
	happenings := map[string]string{}
	for _, happening := range held.GetHappenings() {
		happenings[happening.GetKind()] = cmp.Or(happening.GetTitle(), happening.GetKind())
	}
	var body m.Node
	if jump.tab == journeyTabTimeline {
		body = journeyTimeline(journeyTimelineProps{held: held, page: page, query: query, happenings: happenings, loaded: journey, choose: jump.choose,
			open: func(id, here string) {
				setJump(journeyJump{tab: journeyTabAll, choose: id, n: jump.n + 1, from: &journeyJump{tab: jump.tab, choose: here, from: jump.from}})
			}})
	} else {
		body = journeyNodes(journeyNodesProps{held: held, page: page, query: query, kind: kind, happenings: happenings, loaded: journey,
			text: text, choose: jump.choose, chosen: setChosen, profile: asked.profile, app: app, nav: nav, w: w, th: th, clip: clip.Copy})
	}
	return m.Fragment(body).Key(jump.tab + ":" + strconv.Itoa(jump.n) + ":" + query)
})

// journeyText is the full text of a node on the journey, and whether it is a whole SKILL.md document.
type journeyText struct {
	id, text string
	skill    bool
}

// journeyBody returns a SKILL.md document without the front matter at its start. The detail shows those fields already, and Markdown
// would draw them as one run-on paragraph.
func journeyBody(document string) string {
	text := strings.ReplaceAll(strings.TrimPrefix(document, "\ufeff"), "\r\n", "\n")
	head, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return document
	}
	if rest, empty := strings.CutPrefix(head, "---\n"); empty {
		return strings.TrimLeft(rest, "\n")
	}
	if at := strings.Index(head, "\n---\n"); at >= 0 {
		return strings.TrimLeft(head[at+len("\n---\n"):], "\n")
	}
	if strings.HasSuffix(strings.TrimRight(head, "\n"), "\n---") {
		return ""
	}
	return document
}

// journeyNodesProps describe the list of learned skills and notes.
type journeyNodesProps struct {
	// held is the journey as read, loaded how its read went, and text the full text of the chosen node
	held   *memoryv1.JourneyResponse
	loaded kit.Load[*memoryv1.JourneyResponse]
	text   kit.Load[journeyText]
	// page is the frame around the list, query the words the journey keeps to, kind the kind of node it keeps to, and happenings
	// are the titles of the timeline's event kinds
	page       kit.PageProps
	query      string
	kind       string
	happenings map[string]string
	// choose is the node to choose when the list opens, and chosen hears the node the user chose
	choose string
	chosen func(string)
	// profile is the profile to act in
	profile string
	app     *core.App
	nav     kit.Nav
	w       *lang.Language
	th      m.Theme
	clip    func(text string)
}

// journeyNodes lists the learned skills and notes, newest first by month, and reads, edits and deletes them.
var journeyNodes = m.Component(func(c *m.Ctx, p journeyNodesProps) m.Node {
	app, nav, w, th := p.app, p.nav, p.w, p.th
	held := p.held
	categories := map[string]string{}
	for _, category := range held.GetCategories() {
		categories[category.GetName()] = cmp.Or(category.GetTitle(), category.GetName())
	}
	// The tabs count each kind, so the line beside the title says what the tabs do not: the links and the busiest categories.
	var notes []string
	if edges := held.GetEdges(); edges > 0 {
		notes = append(notes, w.N(edges, "%d link", "%d links", edges))
	}
	if p.kind == "skill" || len(held.GetNodeKinds()) == 1 {
		for _, category := range held.GetCategories()[:min(3, len(held.GetCategories()))] {
			notes = append(notes, w.T("%s in %s", w.Number(category.GetCount()), cmp.Or(category.GetTitle(), category.GetName())))
		}
	}
	if p.query != "" {
		notes = append(notes, w.T("matching %s", p.query))
	}
	page := p.page
	page.Note = strings.Join(notes, ", ")
	client := func(conn core.Conn) memoryv1connect.MemoryServiceClient {
		return memoryv1connect.NewMemoryServiceClient(conn)
	}
	reload := func() {
		p.loaded.Reload()
		p.text.Reload()
	}
	empty := kit.EmptyProps{Loading: !p.loaded.Ready && p.loaded.Problem == "", Problem: p.loaded.Problem, Title: w.T("Nothing learned yet"),
		About: w.T("As the agent saves notes and writes skills, they show here in the order it learned them.")}
	if p.query != "" {
		empty.Title, empty.About = w.T("Nothing matches %s", p.query), w.T("Try fewer words, or show everything again.")
	}
	return kit.Browse(kit.BrowseProps[*memoryv1.Node]{
		Page: page, ID: "journey-nodes", Items: held.GetNodes(), Choose: p.choose, Empty: empty,
		Chosen: func(node *memoryv1.Node) { p.chosen(node.GetId()) },
		Row: func(node *memoryv1.Node) kit.Row {
			at := memoryAt(node.GetWhen())
			group := w.T("Undated")
			if !at.IsZero() {
				group = w.MonthYear(at)
			}
			row := kit.Row{Key: node.GetId(), Title: kit.OneLine(node.GetName()), Note: node.GetKindTitle(), Plain: true, Group: group,
				Find: strings.Join(append([]string{node.GetDetail(), node.GetCategory()}, node.GetRelated()...), " ")}
			if p.kind != "" {
				row.Note = cmp.Or(categories[node.GetCategory()], node.GetCategory())
			}
			if node.GetKind() == "skill" {
				row.Plain, row.Tone = false, core.ToneGood
				switch node.GetState() {
				case "stale":
					row.Tone, row.Badge = core.ToneWarn, w.T("stale")
				case "archived":
					row.Plain, row.Dim, row.Badge = true, true, w.T("archived")
				default:
					if node.GetUses() > 0 {
						row.Badge = w.N(node.GetUses(), "%d use", "%d uses", node.GetUses())
					}
				}
			}
			return row
		},
		Detail: func(node *memoryv1.Node) m.Node {
			var happened []string
			for _, event := range held.GetEvents() {
				if event.GetNode() == node.GetId() {
					line := cmp.Or(strings.TrimSpace(event.GetWhat()), p.happenings[event.GetKind()], event.GetKind())
					if at := memoryAt(event.GetAt()); !at.IsZero() {
						line = w.T("%s: %s", w.Date(at), line)
					}
					happened = append(happened, line)
				}
			}
			var body m.Node
			switch read := p.text.Value; {
			case read.id == node.GetId() && read.skill:
				body = kit.Prose(journeyBody(read.text))
			case read.id == node.GetId():
				body = m.Text(kit.Clean(read.text), m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord))
			case p.text.Problem != "" && !p.text.Loading:
				body = m.Text(p.text.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
			default:
				body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Reading")})
			}
			state := ""
			if node.GetKind() == "skill" && node.GetState() != "" {
				state, _ = curatorState(w, node.GetState())
			}
			uses := ""
			if node.GetUses() > 0 {
				uses = w.N(node.GetUses(), "%d time", "%d times", node.GetUses())
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, node.GetName(), node.GetKindTitle()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Category"), Value: cmp.Or(categories[node.GetCategory()], node.GetCategory())},
					{Name: w.T("State"), Value: state},
					{Name: w.T("Learned"), Value: memoryWhen(w, node.GetWhen())},
					{Name: w.T("Used"), Value: uses},
					{Name: w.T("Pinned"), Value: skillsYes(w, node.GetPinned())},
					{Name: w.T("File"), Value: kit.Tilde(node.GetPath()), Code: true},
					{Name: w.T("ID"), Value: node.GetId(), Code: true},
				}),
				kit.Part(th, w.T("Linked skills"), kit.Items(th, core.ToneInfo, node.GetRelated()...)),
				kit.Part(th, w.T("On the timeline"), kit.Items(th, core.ToneInfo, happened...)),
				kit.Part(th, w.T("Text"), body),
			)
		},
		Actions: func(node *memoryv1.Node) []kit.Action {
			id, name, skill := node.GetId(), node.GetName(), node.GetKind() == "skill"
			read := p.text.Value
			loaded := read.id == id
			waits := off(!loaded, w.T("Still loading."))
			acts := []kit.Action{
				{Key: "enter", Title: w.T("read"), Main: true, Off: waits, Run: func() {
					nav.Ask(func(close func()) m.Node {
						if read.skill {
							return kit.Show(kit.ShowProps{Title: name, Prose: journeyBody(read.text), Close: close})
						}
						return kit.Show(kit.ShowProps{Title: name, Text: read.text, Close: close})
					})
				}},
				{Key: "e", Title: w.T("edit"), Off: waits, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Form(kit.FormProps{Title: w.T("Edit %s", name), Action: w.T("Save"), Close: close,
							Fields: []kit.Field{{Key: "text", Label: w.T("Text"), Kind: kit.FieldLong, Value: read.text, Needed: true}},
							Submit: func(ctx context.Context, values map[string]string) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*memoryv1.ChangeResponse, error) {
									return client(conn).EditNode(ctx, &memoryv1.EditNodeRequest{Profile: p.profile, Id: id, Text: values["text"],
										RequestId: uuid.NewString()})
								})
								if err == nil {
									memoryTell(app, core.ToneGood, answer.GetMessage())
									reload()
								}
								return err
							}})
					})
				}},
			}
			open := kit.Action{Key: "o", Title: w.T("open in memory"), Run: func() { nav.Open("memory", memoryTabNotes) }}
			if skill {
				open = kit.Action{Key: "o", Title: w.T("open in skills"), Run: func() { nav.Open("skills", name) }}
			}
			acts = append(acts, open)
			if loaded {
				acts = append(acts, kit.Action{Key: "c", Title: w.T("copy"), Run: func() {
					p.clip(read.text)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Journey"), Text: w.T("Copied the text."), Key: "journey-copy"})
				}})
			}
			question, about, action := w.T("Remove this note?"), w.T("The agent no longer reads it in its sessions."), w.T("Remove")
			if skill {
				question = w.T("Archive the skill %s?", name)
				about, action = w.T("The agent stops loading it. The curator can restore it from the archive."), w.T("Archive")
			}
			return append(acts, kit.Action{Key: "d", Title: strings.ToLower(action), Danger: true,
				Off: off(skill && node.GetPinned(), w.T("A pinned skill stays. Unpin it in the curator first.")),
				Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: question, Detail: kit.OneLine(name), About: about, Danger: true, Action: action, Close: close,
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*memoryv1.ChangeResponse, error) {
									return client(conn).DeleteNode(ctx, &memoryv1.DeleteNodeRequest{Profile: p.profile, Id: id, RequestId: uuid.NewString()})
								})
								if err == nil {
									memoryTell(app, core.ToneGood, answer.GetMessage())
									reload()
								}
								return err
							}})
					})
				}})
		},
	})
})

// journeyTimelineProps describe the journey's timeline.
type journeyTimelineProps struct {
	// held is the journey as read, and loaded how its read went
	held   *memoryv1.JourneyResponse
	loaded kit.Load[*memoryv1.JourneyResponse]
	// page is the frame around the timeline, query the words the journey keeps to, and happenings are the titles of its event kinds
	page       kit.PageProps
	query      string
	happenings map[string]string
	// open shows the node id an event belongs to among the skills and notes, and here is the event the way back chooses again
	open func(id, here string)
	// choose is the event to choose when the timeline opens
	choose string
}

// journeyEvent is one event on the timeline, and where it comes among the events, which tells it from the others.
type journeyEvent struct {
	event *memoryv1.JourneyEvent
	at    int
}

// journeyTimeline lists what happened on the journey, newest first by month, and shows the skill or the note each event belongs to.
var journeyTimeline = m.Component(func(c *m.Ctx, p journeyTimelineProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	held := p.held
	events := make([]journeyEvent, 0, len(held.GetEvents()))
	for n, event := range held.GetEvents() {
		events = append(events, journeyEvent{event: event, at: n})
	}
	slices.Reverse(events)
	nodes := map[string]bool{}
	for _, node := range held.GetNodes() {
		nodes[node.GetId()] = true
	}
	counts := map[string]int{}
	for _, event := range held.GetEvents() {
		counts[event.GetKind()]++
	}
	var notes []string
	for _, happening := range held.GetHappenings() {
		if counts[happening.GetKind()] > 0 {
			notes = append(notes, w.T("%s: %s", cmp.Or(happening.GetTitle(), happening.GetKind()), w.Number(counts[happening.GetKind()])))
		}
	}
	if p.query != "" {
		notes = append(notes, w.T("matching %s", p.query))
	}
	page := p.page
	page.Note = strings.Join(notes, ", ")
	return kit.Browse(kit.BrowseProps[journeyEvent]{
		Page: page, ID: "journey-timeline", Items: events, Choose: p.choose,
		Empty: kit.EmptyProps{Loading: !p.loaded.Ready && p.loaded.Problem == "", Problem: p.loaded.Problem, Title: w.T("Nothing happened yet"),
			About: w.T("Each note the agent writes and each skill it learns, changes or tidies shows up here, newest first.")},
		Row: func(entry journeyEvent) kit.Row {
			event := entry.event
			at := memoryAt(event.GetAt())
			group := w.T("Undated")
			if !at.IsZero() {
				group = w.MonthYear(at)
			}
			return kit.Row{Key: strconv.Itoa(entry.at), Title: kit.OneLine(cmp.Or(event.GetName(), event.GetNode())), Note: kit.OneLine(event.GetWhat()),
				Badge: cmp.Or(p.happenings[event.GetKind()], event.GetKind()), Plain: true, Group: group}
		},
		Detail: func(entry journeyEvent) m.Node {
			event := entry.event
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(event.GetName(), event.GetNode()), event.GetWhat()),
				kit.Facts([]kit.Fact{
					{Name: w.T("What happened"), Value: cmp.Or(p.happenings[event.GetKind()], event.GetKind())},
					{Name: w.T("When"), Value: memoryWhen(w, event.GetAt())},
					{Name: w.T("ID"), Value: event.GetNode(), Code: true},
				}),
			)
		},
		Actions: func(entry journeyEvent) []kit.Action {
			id := entry.event.GetNode()
			return []kit.Action{{Key: "enter", Title: w.T("open"), Main: true, Off: off(id == "" || !nodes[id], w.T("The skill or note behind this event is no longer on the journey.")),
				Run: func() { p.open(id, strconv.Itoa(entry.at)) }}}
		},
	})
})
