package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	checkpointsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/checkpoints/v1/checkpointsv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	toolsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// rollbackShown is how many diff lines a checkpoint's detail pane draws before it points to the whole diff.
const rollbackShown = 400

// rollbackView is the checkpoints view: the file checkpoints for the shown session's project, and the store that keeps all the
// profile's checkpoints.
func rollbackView() View {
	return View{
		Target: "rollback", Also: []string{"checkpoints"}, Title: "Checkpoints",
		About: "Bring back files from a checkpoint saved before the agent changed them", Group: GroupSession,
		Words:  "rollback restore undo revert snapshot files diff prune",
		Render: func(open Open) m.Node { return rollbackPage(open) },
	}
}

// rollbackAsked is what a /rollback or /checkpoints argument asks the view to do.
type rollbackAsked struct {
	// tab is the tab the view opens on
	tab string
	// pick is the place in the list, counted from 1, or the hash of the checkpoint to choose
	pick string
	// diff opens the whole diff of the chosen checkpoint, and restore asks to restore it
	diff, restore bool
	// file is the one file to restore, and all overwrites the user's own edits too
	file string
	all  bool
	// profile is the profile an "@profile" prefix names, and verb is the /checkpoints verb to start with
	profile, verb string
}

// rollbackParse reads the request in a /rollback argument ("list", "diff N", "N [file] [--all]") or a /checkpoints argument
// ("[@profile] status", "prune", "clear", "clear-legacy"). Opening via /checkpoints defaults to the store tab.
func rollbackParse(name, argument string) rollbackAsked {
	asked := rollbackAsked{tab: "list"}
	if strings.EqualFold(name, "checkpoints") {
		asked.tab = "store"
	}
	words := strings.Fields(argument)
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, asked.tab, words = strings.TrimPrefix(words[0], "@"), "store", words[1:]
	}
	var kept []string
	for _, word := range words {
		switch strings.ToLower(word) {
		case "--all", "--force":
			asked.all = true
		default:
			kept = append(kept, word)
		}
	}
	if len(kept) == 0 {
		return asked
	}
	switch first := strings.ToLower(kept[0]); first {
	case "list", "ls":
		asked.tab = "list"
	case "diff":
		asked.tab, asked.diff = "list", true
		if len(kept) > 1 {
			asked.pick = kept[1]
		}
	case "status":
		asked.tab = "store"
	case "prune", "clear", "clear-legacy":
		asked.tab, asked.verb = "store", first
	default:
		if asked.tab == "list" {
			asked.pick, asked.restore, asked.file = kept[0], true, strings.Join(kept[1:], " ")
		}
	}
	return asked
}

// rollbackProps are the inputs for each of the view's tabs.
type rollbackProps struct {
	// open is how the view was opened, and asked what its argument asks for
	open  Open
	asked rollbackAsked
	// tabs are the view's tabs, tab the one that shows and onTab switches to another
	tabs  []kit.Tab
	tab   string
	onTab func(string)
}

// rollbackPage draws the tab the user is on: the checkpoints for the shown session's project, or the checkpoint store.
var rollbackPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	parsed := m.UseMemo(c, func() rollbackAsked { return rollbackParse(open.Name, open.Argument) }, open.Name, open.Argument)
	tab, setTab := m.UseState(c, parsed.tab)
	// first says the user has not switched tabs yet, so the tab the argument opened still acts on what the argument asks for.
	first, setFirst := m.UseState(c, true)
	asked := parsed
	if !first {
		asked = rollbackAsked{profile: parsed.profile, tab: tab}
	}
	onTab := func(id string) {
		setFirst(false)
		setTab(id)
	}
	props := rollbackProps{open: open, asked: asked, tab: tab, onTab: onTab,
		tabs: []kit.Tab{{ID: "list", Title: w.T("This project")}, {ID: "store", Title: w.T("Every project")}}}
	if tab == "store" {
		return rollbackStore(props)
	}
	return rollbackList(props)
})

// rollbackAt returns the time at gives, and the zero time when at is nil.
func rollbackAt(at *timestamppb.Timestamp) time.Time {
	return kit.At(at)
}

// rollbackStamp says the date and time at gives, and nothing when at is nil.
func rollbackStamp(w *lang.Language, at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	return w.When(kit.At(at))
}

// rollbackFind returns the checkpoint pick names: by its place in the list counted from 1, or by its hash or the start of it.
func rollbackFind(checkpoints []*checkpointsv1.Checkpoint, pick string) *checkpointsv1.Checkpoint {
	pick = strings.TrimSpace(pick)
	if pick == "" {
		return nil
	}
	if n, err := strconv.Atoi(pick); err == nil {
		if n >= 1 && n <= len(checkpoints) {
			return checkpoints[n-1]
		}
		return nil
	}
	for _, checkpoint := range checkpoints {
		if strings.HasPrefix(checkpoint.GetHash(), strings.ToLower(pick)) || strings.EqualFold(checkpoint.GetShort(), pick) {
			return checkpoint
		}
	}
	return nil
}

// rollbackDiffed is the diff the view read, and the checkpoint it read it for.
type rollbackDiffed struct {
	// hash is the checkpoint, and diff what changed since it
	hash string
	diff *checkpointsv1.DiffResponse
}

// rollbackFile is the part of a diff that changes one file.
type rollbackFile struct {
	// name is the file's path in the project
	name string
	// patch is the file's unified diff, including its header
	patch string
	// lines counts the lines of patch
	lines int
}

// rollbackFiles splits a diff into its files. It reads the lines the server classified when it sent them, so a line inside a hunk
// that looks like a file header is never taken for one, and the diff text otherwise.
func rollbackFiles(diff *checkpointsv1.DiffResponse) []rollbackFile {
	type line struct {
		header bool
		text   string
	}
	var lines []line
	for _, each := range diff.GetLines() {
		lines = append(lines, line{header: each.GetKind() == toolsv1.DiffLineKind_DIFF_LINE_KIND_HEADER, text: each.GetText()})
	}
	if len(lines) == 0 {
		for _, text := range strings.Split(strings.TrimRight(diff.GetDiff(), "\n"), "\n") {
			lines = append(lines, line{header: strings.HasPrefix(text, "diff --git "), text: text})
		}
	}
	var files []rollbackFile
	var patch strings.Builder
	flush := func() {
		if len(files) > 0 {
			files[len(files)-1].patch = patch.String()
		}
		patch.Reset()
	}
	for _, each := range lines {
		if each.header && strings.HasPrefix(each.text, "diff --git ") {
			flush()
			name := strings.TrimPrefix(each.text, "diff --git ")
			if at := strings.LastIndex(name, " b/"); at >= 0 {
				name = name[at+3:]
			}
			files = append(files, rollbackFile{name: strings.TrimPrefix(name, "a/")})
		}
		if len(files) == 0 {
			if strings.TrimSpace(each.text) == "" {
				continue
			}
			files = append(files, rollbackFile{})
		}
		if each.header && strings.HasPrefix(each.text, "+++ ") && files[len(files)-1].name == "" {
			files[len(files)-1].name = strings.TrimPrefix(strings.TrimPrefix(each.text, "+++ "), "b/")
		}
		patch.WriteString(each.text + "\n")
		files[len(files)-1].lines++
	}
	flush()
	return files
}

// rollbackDiffs draws the files a diff changes, each as its own diff, up to limit lines in all, and says how many files it left out.
// A limit of 0 draws every file.
func rollbackDiffs(th m.Theme, w *lang.Language, diff *checkpointsv1.DiffResponse, limit int) []m.Node {
	files := rollbackFiles(diff)
	nodes := make([]m.Node, 0, len(files)+2)
	if stat := strings.TrimRight(diff.GetStat(), "\n"); stat != "" {
		nodes = append(nodes, kit.Block(th, rollbackDedent(stat)))
	}
	drawn := 0
	for n, file := range files {
		if limit > 0 && drawn > 0 && drawn+file.lines > limit {
			left := len(files) - n
			nodes = append(nodes, kit.Quiet(th, w.N(left, "%d more file is in the whole diff.", "%d more files are in the whole diff.", left)))
			break
		}
		drawn += file.lines
		nodes = append(nodes, m.DiffView(m.DiffViewProps{Unified: file.patch, FileName: file.name, WordDiff: true,
			Style: m.NewStyle().WPct(100)}).Key("diff:"+strconv.Itoa(n)+":"+file.name))
	}
	return nodes
}

// rollbackDedent strips leading spaces from each line of a diff stat so lines align even when the server trimmed the first line.
func rollbackDedent(text string) string {
	lines := strings.Split(text, "\n")
	for n, line := range lines {
		lines[n] = strings.TrimLeft(line, " ")
	}
	return strings.Join(lines, "\n")
}

// rollbackList lists the checkpoints for the shown session's project, newest first, each with the changes since it was saved, and
// restores the project, or a single file in it, to one of them.
var rollbackList = m.Component(func(c *m.Ctx, p rollbackProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	id := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	busy := m.UseStoreSelect(c, app.Shown, func(s core.Shown) bool { return s.Busy() })
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*checkpointsv1.ListResponse, error) {
		if id == "" {
			return nil, nil
		}
		return checkpointsv1connect.NewCheckpointServiceClient(conn).List(ctx, &checkpointsv1.ListRequest{SessionId: id})
	}, nil, id, busy)
	chosen, setChosen := m.UseState(c, "")
	diffed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (rollbackDiffed, error) {
		if id == "" || chosen == "" {
			return rollbackDiffed{}, nil
		}
		diff, err := checkpointsv1connect.NewCheckpointServiceClient(conn).Diff(ctx, &checkpointsv1.DiffRequest{SessionId: id, Checkpoint: chosen})
		return rollbackDiffed{hash: chosen, diff: diff}, err
	}, nil, id, chosen)
	// continued is the newest session in the window's folder, which the view offers to continue while no session is open.
	continued := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*sessionsv1.ContinueResponse, error) {
		if id != "" {
			return nil, nil
		}
		return sessionsv1connect.NewSessionServiceClient(conn).Continue(ctx, &sessionsv1.ContinueRequest{Folder: app.Folder})
	}, nil, id)
	acted := m.UseRef(c, false)

	checkpoints := listed.Value.GetCheckpoints()
	directory := listed.Value.GetDirectory()
	refusal := listed.Value.GetRefusal()
	named := func(checkpoint *checkpointsv1.Checkpoint) string {
		return cmp.Or(checkpoint.GetReason(), checkpoint.GetShort())
	}
	restore := func(checkpoint *checkpointsv1.Checkpoint, file string, all bool) {
		hash, short := checkpoint.GetHash(), cmp.Or(checkpoint.GetShort(), checkpoint.GetHash())
		title := w.T("Restore checkpoint %s?", short)
		about := w.T("The project's files return to their state at this checkpoint. Files you edited yourself since then are kept.")
		switch {
		case file != "":
			title = w.T("Restore %s from checkpoint %s?", file, short)
			about = w.T("The file returns to its state at this checkpoint, and changes made since then are lost.")
		case all:
			title = w.T("Restore every file from checkpoint %s?", short)
			about = w.T("Every file returns to its state at this checkpoint, including files you edited yourself.")
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: title, Detail: named(checkpoint), About: about, Danger: true, Action: w.T("Restore"),
				Close: close,
				Run: func(ctx context.Context) error {
					restored, err := core.Call(app, func(_ context.Context, conn core.Conn) (*checkpointsv1.RestoreResponse, error) {
						return checkpointsv1connect.NewCheckpointServiceClient(conn).Restore(ctx, &checkpointsv1.RestoreRequest{SessionId: id,
							Checkpoint: hash, File: file, All: all, RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					listed.Reload()
					nav.Ask(func(close func()) m.Node {
						return rollbackDone(rollbackDoneProps{session: id, restored: restored, close: close, done: listed.Reload})
					})
					return nil
				}})
		})
	}
	pickFile := func(checkpoint *checkpointsv1.Checkpoint) {
		nav.Ask(func(close func()) m.Node {
			return rollbackFilePick(rollbackFilePickProps{session: id, checkpoint: checkpoint.GetHash(), close: close,
				picked: func(file string) { restore(checkpoint, file, false) }})
		})
	}
	whole := func(checkpoint *checkpointsv1.Checkpoint) {
		nav.Ask(func(close func()) m.Node {
			return rollbackWhole(rollbackWholeProps{session: id, checkpoint: checkpoint.GetHash(),
				title: w.T("Changed since %s", named(checkpoint)), close: close})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !listed.Ready || id == "" {
			return nil
		}
		acted.Current = true
		checkpoint := rollbackFind(checkpoints, p.asked.pick)
		if checkpoint == nil && p.asked.diff && len(checkpoints) > 0 {
			checkpoint = checkpoints[len(checkpoints)-1]
		}
		if checkpoint == nil {
			return nil
		}
		setChosen(checkpoint.GetHash())
		switch {
		case p.asked.diff:
			whole(checkpoint)
		case p.asked.restore:
			restore(checkpoint, p.asked.file, p.asked.all && p.asked.file == "")
		}
		return nil
	}, listed.Ready, id)

	page := kit.PageProps{
		Title: w.T("Checkpoints"), Close: p.open.Close, Tabs: p.tabs, Tab: p.tab, OnTab: p.onTab,
		Busy: listed.Loading && listed.Ready, Note: kit.Tilde(directory),
		Actions: []kit.Action{
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.checkpoints") }},
			{Key: "R", Title: w.T("refresh"), Run: listed.Reload},
		},
	}
	empty := kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "" && id != "", Problem: cmp.Or(listed.Problem, refusal),
		Title: w.T("No checkpoints yet"),
		About: w.T("The agent saves the project's files here before it changes them, so you can bring them back.")}
	last := continued.Value.GetSession()
	switch {
	case id == "" && last.GetId() != "":
		sid := last.GetId()
		empty = kit.EmptyProps{Title: w.T("No session is open"),
			About: w.T("Checkpoints belong to the folder a session works in. The newest session in this folder, \"%s\", was last used %s.",
				kit.OneLine(cmp.Or(last.GetTitle(), last.GetPreview(), w.T("Untitled"))), kit.Since(w, rollbackAt(last.GetUpdated()))),
			Action: &kit.Action{Title: w.T("Continue that session"), Run: func() { nav.Session(sid) }}}
	case id == "":
		empty = kit.EmptyProps{Title: w.T("No session yet"),
			About:  w.T("Checkpoints belong to the folder a session works in. Send a message, and the agent saves one before it changes files."),
			Action: &kit.Action{Title: w.T("Write a message"), Run: nav.Home}}
	case listed.Ready && !listed.Value.GetEnabled():
		empty = kit.EmptyProps{Title: w.T("Checkpoints are off"),
			About:  w.T("Turn them on, and the agent saves the project's files before it changes them."),
			Action: &kit.Action{Title: w.T("Open the settings"), Run: func() { nav.Setting("tools.checkpoints") }}}
	}
	if !listed.Ready || id == "" {
		return kit.Page(page, kit.Empty(empty))
	}
	return kit.Browse(kit.BrowseProps[*checkpointsv1.Checkpoint]{
		Page: page, ID: "rollback", Items: checkpoints, Empty: empty,
		Choose: rollbackFind(checkpoints, p.asked.pick).GetHash(),
		Chosen: func(checkpoint *checkpointsv1.Checkpoint) { setChosen(checkpoint.GetHash()) },
		Row: func(checkpoint *checkpointsv1.Checkpoint) kit.Row {
			at := rollbackAt(checkpoint.GetWhen())
			row := kit.Row{Key: checkpoint.GetHash(), Title: kit.OneLine(named(checkpoint)), Note: kit.Since(w, at), Group: kit.Day(w, at),
				Find: checkpoint.GetShort()}
			if files := checkpoint.GetFiles(); files > 0 {
				row.Badge = w.N(files, "%d file", "%d files", files)
			}
			return row
		},
		Detail: func(checkpoint *checkpointsv1.Checkpoint) m.Node {
			at := rollbackAt(checkpoint.GetWhen())
			changed := ""
			if files := checkpoint.GetFiles(); files > 0 {
				parts := []string{w.N(files, "%d file", "%d files", files)}
				if n := checkpoint.GetInsertions(); n > 0 {
					parts = append(parts, w.N(n, "%d line added", "%d lines added", n))
				}
				if n := checkpoint.GetDeletions(); n > 0 {
					parts = append(parts, w.N(n, "%d line removed", "%d lines removed", n))
				}
				changed = strings.Join(parts, ", ")
			}
			var since m.Node
			diff := diffed.Value.diff
			switch {
			case diffed.Problem != "" && !diffed.Loading:
				since = m.Text(diffed.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
			case diffed.Value.hash != checkpoint.GetHash() || diffed.Loading:
				since = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
			case strings.TrimSpace(diff.GetDiff()) == "":
				since = kit.Quiet(th, w.T("No file changed since this checkpoint."))
			default:
				since = m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rollbackDiffs(th, w, diff, rollbackShown)...)
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, named(checkpoint), strings.TrimSpace(rollbackStamp(w, checkpoint.GetWhen())+"  "+kit.Since(w, at))),
				kit.Facts([]kit.Fact{
					{Name: w.T("Checkpoint"), Value: checkpoint.GetShort(), Code: true},
					{Name: w.T("Changes"), Value: changed},
				}),
				kit.Part(th, w.T("Changed since then"), since),
			)
		},
		Actions: func(checkpoint *checkpointsv1.Checkpoint) []kit.Action {
			blocked := off(refusal != "", refusal)
			return []kit.Action{
				{Key: "enter", Title: w.T("restore"), Main: true, Danger: true, Off: blocked, Run: func() { restore(checkpoint, "", false) }},
				{Key: "f", Title: w.T("restore a file"), Off: blocked, Run: func() { pickFile(checkpoint) }},
				{Key: "a", Title: w.T("restore all"), Danger: true, Off: blocked, Run: func() { restore(checkpoint, "", true) }},
				{Key: "o", Title: w.T("whole diff"), Run: func() { whole(checkpoint) }},
				{Key: "c", Title: w.T("copy hash"), Quiet: true, Run: func() { clip.Copy(checkpoint.GetHash()) }},
			}
		},
	})
})

// rollbackDoneProps are the inputs for the report on a finished restore.
type rollbackDoneProps struct {
	// session is the session with the restored project
	session string
	// restored is what the restore did
	restored *checkpointsv1.RestoreResponse
	// close closes the dialog, and done hears that the restore was undone
	close, done func()
}

// rollbackDone says what a restore did: the files it wrote, removed and left unchanged, and why. It undoes the restore when the
// server kept a copy of the files from just before it.
var rollbackDone = m.Component(func(c *m.Ctx, p rollbackDoneProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	life := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		return cancel
	}, m.OnMount)
	restored := p.restored
	undo := func() {
		if busy {
			return
		}
		setBusy(true)
		setProblem("")
		safety := restored.GetSafety()
		ctx := life.Current
		if ctx == nil {
			ctx = app.Context()
		}
		go func() {
			conn, err := app.Conn()
			if err == nil {
				_, err = checkpointsv1connect.NewCheckpointServiceClient(conn).Restore(ctx, &checkpointsv1.RestoreRequest{SessionId: p.session,
					Checkpoint: safety, All: true, RequestId: uuid.NewString()})
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setBusy(false)
				setProblem(app.Say(err))
				return
			}
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Checkpoints"), Text: w.T("The files are back to how they were before the restore."),
				Key: "rollback"})
			p.done()
			p.close()
		}()
	}
	kept := ""
	if !restored.GetSafe() {
		kept = w.T("Your own edits since the checkpoint were overwritten too.")
	}
	rows := []m.Node{
		kit.Facts([]kit.Fact{
			{Name: w.T("Folder"), Value: kit.Tilde(restored.GetDirectory()), Code: true},
			{Name: w.T("Why it was saved"), Value: restored.GetReason()},
			{Name: w.T("File"), Value: restored.GetFile(), Code: true},
			{Name: w.T("Written"), Value: w.N(len(restored.GetRestored()), "%d file", "%d files", len(restored.GetRestored()))},
			{Name: w.T("Removed"), Value: rollbackCount(w, restored.GetDeleted())},
		}),
		kit.Quiet(th, kept),
		kit.Part(th, w.T("Left as you changed them"), kit.Items(th, core.ToneWarn, restored.GetKeptEdits()...)),
		kit.Part(th, w.T("Left since they were too large or unreadable when saved"), kit.Items(th, core.ToneWarn, restored.GetKeptOversize()...)),
		kit.Part(th, w.T("Left since a link or a mount sits above them"), kit.Items(th, core.ToneWarn, restored.GetLinked()...)),
		kit.Part(th, w.T("Could not be removed"), kit.Items(th, core.ToneError, restored.GetFailedDeletes()...)),
		kit.Part(th, w.T("Removed, since the checkpoint does not have them"), kit.Items(th, core.ToneInfo, restored.GetDeleted()...)),
	}
	if restored.GetSafety() == "" {
		rows = append(rows, kit.Quiet(th, w.T("No checkpoint has the files as they were right before the restore, so it cannot be undone.")))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	buttons := []m.Node{}
	if restored.GetSafety() != "" {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "rollback-undo", Label: w.T("Undo the restore"), Variant: m.ButtonFlat,
			Role: m.RoleDanger, Compact: true, Loading: busy, OnClick: undo}))
	}
	buttons = append(buttons, m.Button(m.ButtonProps{ID: "rollback-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true,
		AutoFocus: true, OnClick: p.close}))
	return m.Dialog(m.DialogProps{
		Open: true, Title: w.T("Restored checkpoint %s", restored.GetRestoredTo()), Width: kit.DialogWidth(win.W, 84), OnClose: p.close,
		HideClose: true,
		Footer:    m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)}, buttons...),
	}, m.ScrollView(m.ScrollViewProps{Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})

// rollbackCount counts the files in paths, and says nothing when paths is empty.
func rollbackCount(w *lang.Language, paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return w.N(len(paths), "%d file", "%d files", len(paths))
}

// rollbackFilePickProps are the inputs for the picker that chooses the one file to restore.
type rollbackFilePickProps struct {
	// session and checkpoint identify the source checkpoint for the restored file
	session, checkpoint string
	// picked hears the file the user picked, and close closes the picker
	picked func(file string)
	close  func()
}

// rollbackFilePick lets the user pick the one file to restore: one of the files that changed since the checkpoint, or any path they
// type.
var rollbackFilePick = m.Component(func(c *m.Ctx, p rollbackFilePickProps) m.Node {
	w := kit.UseWords(c)
	diffed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*checkpointsv1.DiffResponse, error) {
		return checkpointsv1connect.NewCheckpointServiceClient(conn).Diff(ctx, &checkpointsv1.DiffRequest{SessionId: p.session,
			Checkpoint: p.checkpoint})
	}, nil, p.session, p.checkpoint)
	files := rollbackFiles(diffed.Value)
	options := make([]kit.Option, 0, len(files))
	for _, file := range files {
		if file.name != "" {
			options = append(options, kit.Option{Value: file.name, Title: file.name,
				Badge: w.N(file.lines, "%d line", "%d lines", file.lines)})
		}
	}
	return kit.Pick(kit.PickProps{
		Title: w.T("Restore which file"), Options: options, Custom: true, Loading: !diffed.Ready && diffed.Problem == "",
		Problem: diffed.Problem, Close: p.close,
		Submit: func(_ context.Context, file string) error {
			if strings.TrimSpace(file) == "" {
				return errors.New(w.T("Type the file's path in the project."))
			}
			p.picked(strings.TrimSpace(file))
			return nil
		},
	})
})

// rollbackWholeProps are the inputs for a checkpoint's whole diff.
type rollbackWholeProps struct {
	// session and checkpoint identify the checkpoint, and title says what the diff shows
	session, checkpoint, title string
	// close closes the dialog
	close func()
}

// rollbackWhole draws every change in the project since a checkpoint, file by file, in a dialog that scrolls.
var rollbackWhole = m.Component(func(c *m.Ctx, p rollbackWholeProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	diffed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*checkpointsv1.DiffResponse, error) {
		return checkpointsv1connect.NewCheckpointServiceClient(conn).Diff(ctx, &checkpointsv1.DiffRequest{SessionId: p.session,
			Checkpoint: p.checkpoint})
	}, nil, p.session, p.checkpoint)
	var body m.Node
	switch {
	case !diffed.Ready:
		body = kit.Empty(kit.EmptyProps{Loading: diffed.Problem == "", Problem: diffed.Problem})
	case strings.TrimSpace(diffed.Value.GetDiff()) == "":
		body = kit.Quiet(th, w.T("No file changed since this checkpoint."))
	default:
		body = m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rollbackDiffs(th, w, diffed.Value, 0)...)
	}
	return m.Dialog(m.DialogProps{Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 140), OnClose: p.close},
		m.ScrollView(m.ScrollViewProps{ID: "rollback-whole", Focusable: true, AutoFocus: true,
			Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-8))}, body))
})

// rollbackItem is one row in the store tab: the store as a whole, a project with checkpoints in the store, or an archive in the format
// used before the current store.
type rollbackItem struct {
	// project is the project, and archive the archive. Neither is set on the store's own row
	project *checkpointsv1.Project
	archive *checkpointsv1.Archive
}

// rollbackStore lists the contents of the profile's checkpoint store: the store itself, each project, and the archives in the old
// format, and prunes and clears it.
var rollbackStore = m.Component(func(c *m.Ctx, p rollbackProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	profile := p.asked.profile
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*checkpointsv1.StatusResponse, error) {
		return checkpointsv1connect.NewCheckpointServiceClient(conn).Status(ctx, &checkpointsv1.StatusRequest{Profile: profile})
	}, nil, profile)
	acted := m.UseRef(c, false)

	held := status.Value
	call := func(ctx context.Context, request *checkpointsv1.PruneRequest) (*checkpointsv1.PruneResponse, error) {
		request.Profile = profile
		return core.Call(app, func(_ context.Context, conn core.Conn) (*checkpointsv1.PruneResponse, error) {
			return checkpointsv1connect.NewCheckpointServiceClient(conn).Prune(ctx, request)
		})
	}
	confirm := func(retention, size *int32, confirmed []string, dry *checkpointsv1.PruneResponse) {
		lines := make([]string, 0, 4)
		if n := dry.GetStale(); n > 0 {
			lines = append(lines, w.N(n, "%d project or old archive inactive for %d days will be deleted.",
				"%d projects or old archives inactive for %d days will be deleted.", n, dry.GetRetentionDays()))
		}
		if n := dry.GetOrphans(); n > 0 {
			lines = append(lines, w.N(n, "%d project with a missing folder will be deleted.", "%d projects with missing folders will be deleted.", n))
		}
		if over := dry.GetOver(); over > 0 {
			lines = append(lines, w.T("Older checkpoints will be deleted until the store shrinks by %s and fits within %d MB.", w.Size(float64(over)),
				dry.GetMaxSizeMb()))
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Prune the checkpoints?"), Detail: strings.Join(lines, "\n"), Danger: true,
				About:  w.T("Files in deleted checkpoints cannot be brought back. Each project keeps its newest checkpoint."),
				Action: w.T("Prune"), Close: close,
				Run: func(ctx context.Context) error {
					pruned, err := call(ctx, &checkpointsv1.PruneRequest{RetentionDays: retention, MaxSizeMb: size, Confirmed: confirmed,
						RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					status.Reload()
					text, tone := w.T("Freed %s.", w.Size(float64(pruned.GetFreed()))), core.ToneGood
					if n := pruned.GetErrors(); n > 0 {
						text += " " + w.N(n, "%d deletion failed, and the server log says why.", "%d deletions failed, and the server log says why.", n)
						tone = core.ToneWarn
					}
					app.Notify(core.Note{Tone: tone, Title: w.T("Checkpoints"), Text: text, Key: "checkpoints"})
					return nil
				}})
		})
	}
	prune := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Prune checkpoints"), Action: w.T("Preview"), Close: close,
				About: w.T("Deletes the checkpoints for projects with nothing saved for a while, then more checkpoints, oldest first, until the store fits its size limit. You see what goes before anything is deleted."),
				Fields: []kit.Field{
					{Key: "days", Label: w.T("Days without a checkpoint"), Hint: "30",
						Help: w.T("Leave blank to use the profile setting. Set to 0 to keep projects regardless of age.")},
					{Key: "size", Label: w.T("Size limit in MB"), Hint: "500",
						Help: w.T("Leave blank to use the profile setting. Set to 0 for no size limit.")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					retention, err := rollbackNumber(w, values["days"], w.T("Days without a checkpoint"))
					if err != nil {
						return err
					}
					size, err := rollbackNumber(w, values["size"], w.T("Size limit in MB"))
					if err != nil {
						return err
					}
					dry, err := call(ctx, &checkpointsv1.PruneRequest{RetentionDays: retention, MaxSizeMb: size, DryRun: true})
					if err != nil {
						return err
					}
					if missing := dry.GetMissing(); len(missing) > 0 {
						nav.Ask(func(close func()) m.Node {
							options := make([]kit.Option, 0, len(missing))
							for _, project := range missing {
								options = append(options, kit.Option{Value: project.GetHash(), Title: kit.Tilde(project.GetWorkdir()),
									Badge: w.N(project.GetCommits(), "%d checkpoint", "%d checkpoints", project.GetCommits())})
							}
							return kit.Many(kit.ManyProps{
								Title: w.T("Delete projects with missing folders?"), Options: options, Action: w.T("Next"), Close: close,
								About: w.T("A folder on a drive, a share or a network that is not connected looks gone too. Mark only the projects you no longer have."),
								Submit: func(ctx context.Context, confirmed []string) error {
									again, err := call(ctx, &checkpointsv1.PruneRequest{RetentionDays: retention, MaxSizeMb: size,
										Confirmed: confirmed, DryRun: true})
									if err != nil {
										return err
									}
									if again.GetStale() == 0 && again.GetOrphans() == 0 && again.GetOver() == 0 {
										return errors.New(w.T("Nothing would be deleted. Mark a project, or close this and change the limits."))
									}
									confirm(retention, size, confirmed, again)
									return nil
								},
							})
						})
						return nil
					}
					if dry.GetStale() == 0 && dry.GetOrphans() == 0 && dry.GetOver() == 0 {
						return errors.New(w.T("Nothing would be deleted with these limits."))
					}
					confirm(retention, size, nil, dry)
					return nil
				},
			})
		})
	}
	wipe := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete every checkpoint?"), Danger: true, Action: w.T("Delete"), Close: close,
				Detail: w.T("%s in %s", w.Size(float64(held.GetTotalBytes())), kit.Tilde(held.GetBase())),
				About:  w.T("No file in any project can be brought back from a checkpoint afterwards."),
				Run: func(ctx context.Context) error {
					cleared, err := core.Call(app, func(_ context.Context, conn core.Conn) (*checkpointsv1.ClearResponse, error) {
						return checkpointsv1connect.NewCheckpointServiceClient(conn).Clear(ctx, &checkpointsv1.ClearRequest{Profile: profile,
							RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					status.Reload()
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Checkpoints"), Text: w.T("Freed %s.", w.Size(float64(cleared.GetFreed()))),
						Key: "checkpoints"})
					return nil
				}})
		})
	}
	legacy := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete old-format archives?"), Danger: true, Action: w.T("Delete"),
				Close: close,
				Detail: w.T("%s, %s", w.N(len(held.GetArchives()), "%d archive", "%d archives", len(held.GetArchives())),
					w.Size(float64(held.GetLegacyBytes()))),
				About: w.T("They contain checkpoints saved before the current store format and can no longer be restored."),
				Run: func(ctx context.Context) error {
					cleared, err := core.Call(app, func(_ context.Context, conn core.Conn) (*checkpointsv1.ClearLegacyResponse, error) {
						return checkpointsv1connect.NewCheckpointServiceClient(conn).ClearLegacy(ctx, &checkpointsv1.ClearLegacyRequest{
							Profile: profile, RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					status.Reload()
					text := w.N(cleared.GetDeleted(), "Deleted %d archive.", "Deleted %d archives.", cleared.GetDeleted()) + " " +
						w.T("Freed %s.", w.Size(float64(cleared.GetFreed())))
					tone := core.ToneGood
					if n := cleared.GetErrors(); n > 0 {
						tone = core.ToneWarn
						text += " " + w.N(n, "%d archive could not be deleted.", "%d archives could not be deleted.", n)
					}
					app.Notify(core.Note{Tone: tone, Title: w.T("Checkpoints"), Text: text, Key: "checkpoints"})
					return nil
				}})
		})
	}
	forget := func(project *checkpointsv1.Project) {
		hash := project.GetHash()
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete this project's checkpoints?"), Danger: true, Action: w.T("Delete"),
				Close: close, Detail: kit.Tilde(project.GetWorkdir()),
				About: w.T("Its folder is gone. If it is on a drive or a share that is not connected, its checkpoints cannot be brought back afterwards."),
				Run: func(ctx context.Context) error {
					pruned, err := call(ctx, &checkpointsv1.PruneRequest{RetentionDays: new(int32(0)), MaxSizeMb: new(int32(0)),
						Confirmed: []string{hash}, RequestId: uuid.NewString()})
					if err != nil {
						return err
					}
					status.Reload()
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Checkpoints"), Text: w.T("Freed %s.", w.Size(float64(pruned.GetFreed()))),
						Key: "checkpoints"})
					return nil
				}})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !status.Ready {
			return nil
		}
		acted.Current = true
		switch p.asked.verb {
		case "prune":
			prune()
		case "clear":
			wipe()
		case "clear-legacy":
			if len(held.GetArchives()) > 0 {
				legacy()
			}
		}
		return nil
	}, status.Ready)

	items := []rollbackItem{{}}
	for _, project := range held.GetProjects() {
		items = append(items, rollbackItem{project: project})
	}
	for _, archive := range held.GetArchives() {
		items = append(items, rollbackItem{archive: archive})
	}
	if !status.Ready {
		items = nil
	}
	note := ""
	if status.Ready {
		note = w.T("%s used", w.Size(float64(held.GetTotalBytes())))
		if profile != "" {
			note = w.T("%s used by %s", w.Size(float64(held.GetTotalBytes())), profile)
		}
	}
	return kit.Browse(kit.BrowseProps[rollbackItem]{
		Page: kit.PageProps{
			Title: w.T("Checkpoints"), Close: p.open.Close, Tabs: p.tabs, Tab: p.tab, OnTab: p.onTab, Note: note,
			Busy: status.Loading && status.Ready,
			Actions: []kit.Action{
				{Key: "p", Title: w.T("prune"), Run: prune},
				{Key: "D", Title: w.T("delete all"), Danger: true, Run: wipe,
					Off: off(held.GetTotalBytes() == 0 && len(held.GetProjects()) == 0, w.T("There are no checkpoints in the store."))},
				{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("tools.checkpoints") }},
				{Key: "R", Title: w.T("refresh"), Run: status.Reload},
			},
		},
		ID: "rollback-store", Items: items, Wide: true,
		Empty: kit.EmptyProps{Loading: !status.Ready && status.Problem == "", Problem: status.Problem},
		Row: func(item rollbackItem) kit.Row {
			switch {
			case item.project != nil:
				project := item.project
				row := kit.Row{Key: "project:" + project.GetHash(), Title: kit.Tilde(project.GetWorkdir()), Group: w.T("Projects"),
					Note: w.N(project.GetCommits(), "%d checkpoint", "%d checkpoints", project.GetCommits()), Tone: core.ToneGood}
				if !project.GetExists() {
					row.Tone, row.Badge, row.Group = core.ToneWarn, w.T("folder missing"), w.T("Missing folders")
				}
				return row
			case item.archive != nil:
				return kit.Row{Key: "archive:" + item.archive.GetName(), Title: item.archive.GetName(), Group: w.T("Old format"),
					Note: w.Size(float64(item.archive.GetBytes())), Dim: true, Plain: true}
			}
			return kit.Row{Key: "store", Title: w.T("The checkpoint store"), Note: w.Size(float64(held.GetTotalBytes())), Plain: true}
		},
		Detail: func(item rollbackItem) m.Node {
			switch {
			case item.project != nil:
				project := item.project
				state := w.T("Present")
				tone := core.ToneGood
				if !project.GetExists() {
					state, tone = w.T("Gone, or on a drive or share that is not connected"), core.ToneWarn
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.Tilde(project.GetWorkdir()), w.T("Last saved %s", kit.Since(w, rollbackAt(project.GetTouched())))),
					kit.Facts([]kit.Fact{
						{Name: w.T("Folder"), Value: state, Tone: tone},
						{Name: w.T("Checkpoints"), Value: w.Number(project.GetCommits())},
						{Name: w.T("First saved"), Value: rollbackStamp(w, project.GetCreated())},
						{Name: w.T("Last saved"), Value: rollbackStamp(w, project.GetTouched())},
					}),
				)
			case item.archive != nil:
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, item.archive.GetName(), w.T("Checkpoints saved before the current store")),
					kit.Facts([]kit.Fact{
						{Name: w.T("Size"), Value: w.Size(float64(item.archive.GetBytes()))},
						{Name: w.T("Last changed"), Value: rollbackStamp(w, item.archive.GetModified())},
					}),
				)
			}
			there := w.T("Present")
			if !held.GetExists() {
				there = w.T("Not made yet")
			}
			legacyBytes := ""
			if n := held.GetLegacyBytes(); n > 0 {
				legacyBytes = w.Size(float64(n))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, w.T("The checkpoint store"), kit.Tilde(held.GetBase())),
				kit.Facts([]kit.Fact{
					{Name: w.T("Profile"), Value: held.GetProfile()},
					{Name: w.T("Folder"), Value: kit.Tilde(held.GetBase()), Code: true},
					{Name: w.T("State"), Value: there},
					{Name: w.T("Store"), Value: w.Size(float64(held.GetStoreBytes()))},
					{Name: w.T("Old format"), Value: legacyBytes},
					{Name: w.T("In all"), Value: w.Size(float64(held.GetTotalBytes()))},
					{Name: w.T("Projects"), Value: w.Number(len(held.GetProjects()))},
				}),
				kit.Part(th, w.T("Size"), kit.Items(th, core.ToneWarn, held.GetFootprint())),
			)
		},
		Actions: func(item rollbackItem) []kit.Action {
			switch {
			case item.project != nil:
				project := item.project
				return []kit.Action{{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { forget(project) },
					Off: off(project.GetExists(), w.T("Individual deletion is only available for projects with missing folders. Use Prune to remove others."))}}
			case item.archive != nil:
				return []kit.Action{{Key: "d", Title: w.T("delete old format"), Danger: true, Run: legacy}}
			}
			return []kit.Action{{Key: "enter", Title: w.T("prune"), Main: true, Run: prune}}
		},
	})
})

// rollbackNumber reads a whole number the user typed for a limit, which is nil when they left it blank. name is the field's label in
// the error it returns.
func rollbackNumber(w *lang.Language, text, name string) (*int32, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil || n < 0 {
		return nil, errors.New(w.T("%s takes a whole number of 0 or more.", name))
	}
	return new(int32(n)), nil
}
