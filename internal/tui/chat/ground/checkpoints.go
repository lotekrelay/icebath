package ground

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1/checkpointsv1connect"
	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1/workspacev1connect"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// enabledKey is the setting that has the server save checkpoints.
const enabledKey = "tools.checkpoints.enabled"

// useCheckpoints is a hook that reads the checkpoints of the conversation's project, the newest first.
func useCheckpoints(c *state.Ctx) link.Data[*checkpointsv1.ListResponse] {
	chat := state.Use(c, thread.Current)
	return useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) (*checkpointsv1.ListResponse, error) {
		return checkpointsv1connect.NewCheckpointServiceClient(conn).List(ctx, &checkpointsv1.ListRequest{SessionId: chat.ID, Profile: chat.Profile})
	}, chat.ID, chat.Profile), chat.Busy(), chat.State().GetDirectory(), chat.About)
}

// checkpoints lists the saved states of the project.
var checkpoints = component.View(func(c *state.Ctx) element.Node {
	all := useCheckpoints(c)
	return ui.Show(all, func(l *checkpointsv1.ListResponse) element.Node {
		if !l.GetEnabled() {
			return checkpointsOff(offProps{l.GetProfile(), all.Reload})
		}
		return checkpointList(l)
	})
})

type offProps struct {
	profile string
	reload  func()
}

// checkpointsOff offers to turn the checkpoints on.
var checkpointsOff = component.New(func(c *state.Ctx, p offProps) element.Node {
	on := link.Do(c, link.Act[struct{}]{Name: "Turn checkpoints on", Inline: true, Done: func(struct{}, link.Outcome) { p.reload() },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: enabledKey, Value: "true", Profile: p.profile, Consented: link.Consented(ctx)})
			return link.Did(done.GetNote()), err
		}})
	turn := ui.Do("Turn them on", "a", on, struct{}{})
	ui.UseCommands(c, turn)
	return component.Col(component.Props{Gap: 1}, ui.Empty("Checkpoints are off", "With checkpoints, the server saves the files of the project before the agent changes them, and you can bring any of it back. This turns them on for the profile "+p.profile+".", turn), ui.Outcome(on))
})

var checkpointList = component.New(func(c *state.Ctx, l *checkpointsv1.ListResponse) element.Node {
	chat, words := state.Use(c, thread.Current), link.Words(c)
	selected, choose := state.UseState(c, "")
	store := ui.Can("Storage", "s", func() { chat.Show(thread.History, storage) })
	store.Description = "How much room checkpoints take, and clearing out old ones."
	all := l.GetCheckpoints()
	if len(all) == 0 {
		return noCheckpoints(emptyProps{l.GetDirectory(), l.GetRefusal(), store})
	}
	open := func(hash string) { chat.Show(thread.History, atCheckpoint+hash) }
	at := cmp.Or(selected, all[0].GetHash())
	look := ui.Can("What changed", "enter", func() { open(at) })
	look.Description = "Shows what changed since the checkpoint, and restores it."
	return component.Col(ui.Filling(component.Props{Gap: 1}), refusal(l),
		checkpointRows(rowsProps{all, words, state.Bind(at, choose), open}), checkpointFoot(footProps{look, store}))
})

type emptyProps struct {
	directory, refusal string
	store              ui.Command
}

// noCheckpoints says why there is none, and offers another folder where the server never saves one.
var noCheckpoints = component.New(func(c *state.Ctx, p emptyProps) element.Node {
	chat := state.Use(c, thread.Current)
	ui.UseCommands(c, p.store)
	where := link.Load(c, func(ctx context.Context, conn link.Conn) (*workspacev1.WhereResponse, error) {
		return workspacev1connect.NewWorkspaceServiceClient(conn).Where(ctx, &workspacev1.WhereRequest{Scope: scope(chat)})
	}, chat.ID, chat.Profile, p.directory)
	at, _ := where.Value()
	switch why := neverSaved(p.directory, at); {
	case p.refusal != "":
		return ui.Empty("No checkpoints yet", p.refusal, p.store)
	case why != "":
		change := ui.Can("Choose another folder", "", func() { chat.Show(thread.Folder, "") })
		return component.Col(component.Props{Gap: 1}, ui.Empty("No checkpoints here", why, change), foot(p.store))
	case where.Phase() == link.Loading:
		return component.Spinner(component.SpinnerProps{Label: "Loading"})
	}
	why := "The server saves one before the agent changes files in " + p.directory + ", unless it holds too many files."
	if at.GetHome() == "" {
		why += " It never saves the home folder of its account as a whole."
	}
	return ui.Empty("No checkpoints yet", why, p.store)
})

// neverSaved says why the server saves no checkpoint of a folder, and is empty for one it saves. It skips the top of the file system and the
// home folder of the account it runs under, and the answer of List has no word about it. at is where the conversation works, nil while that is
// not known, and its home is that of the server's account when the files are on the server's computer.
func neverSaved(directory string, at *workspacev1.WhereResponse) string {
	below := " What the agent changes in a folder below it is saved with that folder."
	switch {
	case directory == "":
		return ""
	case parent(directory) == directory:
		return "The server saves no checkpoint of " + directory + ", because it holds everything on the computer." + below
	case at.GetLocal() && at.GetHome() != "" && strings.TrimRight(at.GetHome(), `/\`) == directory:
		return "The server saves no checkpoint of the home folder, because it holds too much." + below
	}
	return ""
}

func refusal(l *checkpointsv1.ListResponse) element.Node {
	if l.GetRefusal() == "" {
		return nil
	}
	return ui.Status(ui.Attention, l.GetRefusal())
}

type rowsProps struct {
	all      []*checkpointsv1.Checkpoint
	words    *lang.Language
	selected state.Binding[string]
	open     func(hash string)
}

var checkpointRows = component.New(func(c *state.Ctx, p rowsProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	useReturn(c, list)
	return component.List(component.ListProps[*checkpointsv1.Checkpoint]{Ref: list, Label: "Checkpoints", Items: p.all, ItemKey: (*checkpointsv1.Checkpoint).GetHash,
		ItemText: (*checkpointsv1.Checkpoint).GetReason, Selected: p.selected, Style: ui.Fill, ScrollMargin: 1,
		Group:      func(k *checkpointsv1.Checkpoint) string { return dayOf(p.words, k.GetWhen().AsTime().Local()) },
		OnActivate: func(e component.Entry[*checkpointsv1.Checkpoint]) { p.open(e.Key) },
		Render: func(e component.Entry[*checkpointsv1.Checkpoint]) element.Node {
			return component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero},
				ui.Quiet(p.words.Clock(e.Item.GetWhen().AsTime().Local()), style.Style{Width: 8, FlexShrink: style.Off, TextWrap: style.WrapNone}),
				component.Text(e.Item.GetReason(), ui.Line, ui.Fill), ui.Quiet(changeOf(p.words, e.Item), style.Style{FlexShrink: style.Off, TextWrap: style.WrapNone}))
		}})
})

// changeOf says what a checkpoint holds that the one before it did not.
func changeOf(words *lang.Language, k *checkpointsv1.Checkpoint) string {
	if k.GetFiles() == 0 {
		return ""
	}
	return count(words, int64(k.GetFiles()), "file", "files") + " +" + words.Number(k.GetInsertions()) + " -" + words.Number(k.GetDeletions())
}

type footProps struct{ look, store ui.Command }

// checkpointFoot is the row under the checkpoints. The list itself takes Enter.
var checkpointFoot = component.New(func(c *state.Ctx, p footProps) element.Node {
	ui.UseCommands(c, p.store)
	return foot(p.look, p.store)
})

// change is a file that differs between a checkpoint and the present.
type change struct {
	path           string
	patch          string
	added, removed int
	fresh          bool // It did not exist at the checkpoint, so a restore deletes it.
	gone           bool // It exists no more, so a restore brings it back.
}

// changesOf splits a diff into its files. The server says of each line whether it is a header, which the text of a file cannot pass for.
func changesOf(d *checkpointsv1.DiffResponse) []change {
	lines := d.GetLines()
	if len(lines) == 0 && d.GetDiff() != "" { // A diff without a hunk, such as of binary files, holds headers alone.
		for line := range strings.SplitSeq(strings.TrimSuffix(d.GetDiff(), "\n"), "\n") {
			lines = append(lines, &toolsv1.DiffLine{Kind: toolsv1.DiffLineKind_DIFF_LINE_KIND_HEADER, Text: line})
		}
	}
	var all []change
	for _, line := range lines {
		text := line.GetText()
		if line.GetKind() == toolsv1.DiffLineKind_DIFF_LINE_KIND_HEADER && strings.HasPrefix(text, "diff --git ") {
			all = append(all, change{path: headerPath(text)})
		}
		if len(all) == 0 {
			continue
		}
		now := &all[len(all)-1]
		now.patch += text + "\n"
		switch line.GetKind() {
		case toolsv1.DiffLineKind_DIFF_LINE_KIND_ADDED:
			now.added++
		case toolsv1.DiffLineKind_DIFF_LINE_KIND_REMOVED:
			now.removed++
		case toolsv1.DiffLineKind_DIFF_LINE_KIND_HEADER:
			switch {
			case strings.HasPrefix(text, "new file mode"):
				now.fresh = true
			case strings.HasPrefix(text, "deleted file mode"):
				now.gone = true
			}
		}
	}
	return all
}

// headerPath returns the path of a "diff --git a/x b/x" line. Git quotes a name with special characters like a Go string, and both names
// are the same, since a checkpoint's diff follows no renames.
func headerPath(line string) string {
	names := strings.TrimPrefix(line, "diff --git ")
	if strings.HasPrefix(names, `"`) {
		if quoted, err := strconv.QuotedPrefix(names); err == nil {
			if name, err := strconv.Unquote(quoted); err == nil {
				return strings.TrimPrefix(name, "a/")
			}
		}
	}
	return strings.TrimPrefix(names[:len(names)/2], "a/")
}

// restoring is a restore the person asked for.
type restoring struct {
	hash  string // The checkpoint.
	file  string // The one file, empty for the project.
	all   bool   // Files the person changed go back too.
	title string // The question.
	text  string // What it means.
}

// restored is what the last restore did, for undoing it.
type restored struct{ safety, file string }

// wanted is the checkpoint a page shows, and the file it was opened for.
type wanted struct{ hash, file string }

// rollbackOf reads the argument of /rollback: "diff 2", "2" or "1a2b3c4d docs/a.md --all". one is false for a list. An empty ref with
// one set is the oldest checkpoint, which "diff" alone compares with.
func rollbackOf(argument string) (ref, file string, one bool) {
	words := slices.DeleteFunc(strings.Fields(argument), func(w string) bool { return strings.HasPrefix(w, "--") })
	if len(words) == 0 {
		return "", "", false
	}
	switch strings.ToLower(words[0]) {
	case "list", "ls":
		return "", "", false
	case "diff":
		return strings.Join(words[1:min(len(words), 2)], ""), "", true
	}
	return words[0], strings.Join(words[1:], " "), true
}

// referred shows the checkpoint a command named by its number in the list or the start of its ID.
var referred = component.New(func(c *state.Ctx, w wanted) element.Node {
	found := useCheckpoints(c)
	return ui.Show(found, func(l *checkpointsv1.ListResponse) element.Node {
		all := l.GetCheckpoints()
		if !l.GetEnabled() {
			return checkpointsOff(offProps{l.GetProfile(), found.Reload})
		}
		if len(all) == 0 {
			return checkpointList(l)
		}
		at := slices.IndexFunc(all, func(k *checkpointsv1.Checkpoint) bool { return strings.HasPrefix(k.GetHash(), strings.ToLower(w.hash)) })
		if w.hash == "" {
			at = len(all) - 1
		} else if n, err := strconv.Atoi(w.hash); err == nil && n >= 1 && n <= len(all) && w.hash[0] != '0' {
			at = n - 1
		}
		if at < 0 {
			return sheet("Checkpoints", ui.Status(ui.Attention, "There is no checkpoint "+w.hash+" of this project. Esc goes back, and the list of checkpoints shows what there is."))
		}
		return pinned(wanted{all[at].GetHash(), w.file})
	})
})

// pinned stays on the checkpoint it began with, while a restore gives the ones in the list other numbers.
var pinned = component.New(func(c *state.Ctx, w wanted) element.Node {
	first, _ := state.UseState(c, w)
	return checkpointPage(first)
})

// checkpointPage shows what changed since a checkpoint, file by file, and restores all of it or one file.
var checkpointPage = component.New(func(c *state.Ctx, w wanted) element.Node {
	hash := w.hash
	chat, words := state.Use(c, thread.Current), link.Words(c)
	all := useCheckpoints(c)
	last, keep := state.UseState(c, restored{})
	diff := useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) (*checkpointsv1.DiffResponse, error) {
		return checkpointsv1connect.NewCheckpointServiceClient(conn).Diff(ctx, &checkpointsv1.DiffRequest{SessionId: chat.ID, Profile: chat.Profile, Checkpoint: hash})
	}, chat.ID, chat.Profile, hash), chat.Busy())
	restore := link.Do(c, link.Act[restoring]{Name: "Restore files", Inline: true, Done: func(restoring, link.Outcome) { diff.Reload(); all.Reload() },
		Ask: func(r restoring) *link.Question {
			return &link.Question{Title: r.title, Text: r.text, Yes: "Restore", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, r restoring) (link.Outcome, error) {
			done, err := checkpointsv1connect.NewCheckpointServiceClient(conn).Restore(ctx, &checkpointsv1.RestoreRequest{SessionId: chat.ID, Profile: chat.Profile, Checkpoint: r.hash, File: r.file, All: r.all, RequestId: request()})
			if err != nil {
				return link.Outcome{}, err
			}
			keep(restored{done.GetSafety(), done.GetFile()})
			return restoredOutcome(words, done), nil
		}})
	list, _ := all.Value()
	at := slices.IndexFunc(list.GetCheckpoints(), func(k *checkpointsv1.Checkpoint) bool { return k.GetHash() == hash })
	title, when := "Checkpoint "+hash[:min(8, len(hash))], ""
	if at >= 0 {
		title, when = list.GetCheckpoints()[at].GetReason(), words.When(list.GetCheckpoints()[at].GetWhen().AsTime().Local())
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		component.Col(component.Props{FlexShrink: style.Off}, ui.Title(title, ui.Line), ui.Quiet(strings.TrimPrefix(when+", what changed since then", ", "), ui.Line)),
		ui.Outcome(restore),
		ui.Show(diff, func(d *checkpointsv1.DiffResponse) element.Node {
			return changesView(changesProps{changes: changesOf(d), hash: hash, when: when, busy: chat.Busy(), restore: restore, last: last, file: w.file})
		}))
})

type changesProps struct {
	changes    []change
	hash, when string
	busy       bool
	restore    link.Doing[restoring, struct{}]
	last       restored
	file       string // The file it was opened for, empty for the first one.
}

// whatKept is true of every restore, and said before it.
const whatKept = "The files as they are now are saved as a new checkpoint first, so you can undo this. Files too large for a checkpoint, unreadable ones and repositories inside the project were never saved, so they stay as they are."

var changesView = component.New(func(c *state.Ctx, p changesProps) element.Node {
	words := link.Words(c)
	selected, choose := state.UseState(c, p.file)
	at := max(slices.IndexFunc(p.changes, func(f change) bool { return f.path == selected }), 0)
	var can []ui.Command
	if len(p.changes) > 0 {
		one := p.changes[at]
		file := ui.Do("This file", "f", p.restore, restoring{hash: p.hash, file: one.path, title: "Restore " + base(one.path) + "?", text: fateOf(one) + " Every change since then goes, yours included.\n\n" + whatKept})
		file.Description = "Puts " + one.path + " back as it was."
		whole := ui.Do("Everything", "a", p.restore, restoring{hash: p.hash, title: "Restore the project?", text: fatesOf(words, p.changes) + "\n\nFiles that you changed yourself stay as they are.\n\n" + whatKept})
		whole.Description = "Puts back what the agent changed since then."
		over := ui.Do("My changes too", "m", p.restore, restoring{hash: p.hash, all: true, title: "Restore the project and your own changes?", text: fatesOf(words, p.changes) + "\n\nThis includes files that you changed yourself.\n\n" + whatKept})
		over.Description = "Puts back everything, also what you changed yourself."
		can = append(can, file, whole, over)
	}
	if p.last.safety != "" {
		undo := ui.Do("Undo the restore", "u", p.restore, restoring{hash: p.last.safety, file: p.last.file, all: p.last.file == "", title: "Undo the restore?", text: "The files go back to how they were right before it.\n\n" + whatKept})
		can = append(can, undo)
	}
	for i := range can {
		if p.busy {
			can[i].Disabled, can[i].Description = true, "A reply is running and may change the same files. Stop it first."
		}
	}
	ui.UseCommands(c, can...)
	if len(p.changes) == 0 {
		return component.Col(ui.Filling(component.Props{Gap: 1}), note("What changed", "The files are as they were at this checkpoint."), foot(can...))
	}
	one := p.changes[at]
	body := element.Node(component.DiffView(component.DiffViewProps{Patch: one.patch, FileName: one.path, WordDiff: true}))
	if one.added+one.removed == 0 {
		body = ui.Quiet("This file has no lines to compare. It is binary, empty, or only its permissions changed.", ui.Prose)
	}
	return component.Col(ui.Filling(component.Props{Gap: 1, When: style.When{style.MaxHeight(14): {Gap: style.Zero}}}),
		changeList(changeListProps{p.changes, words, state.Bind(one.path, choose)}),
		component.ScrollView(component.ScrollViewProps{Key: one.path, Label: "Changes of " + one.path, Focusable: true, Style: ui.Fill}, body),
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Quiet("Restore", style.Style{FlexShrink: style.Off}), component.Col(component.Props{Style: style.Style{MinWidth: style.Zero}}, foot(can...))))
})

type changeListProps struct {
	changes  []change
	words    *lang.Language
	selected state.Binding[string]
}

var changeList = component.New(func(c *state.Ctx, p changeListProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	ui.UseArrival(c, func() ui.Target { return list.Current })
	return component.List(component.ListProps[change]{Ref: list, Label: "Changed files", Items: p.changes, ItemKey: func(f change) string { return f.path }, ItemText: func(f change) string { return f.path }, Selected: p.selected,
		Style: short(len(p.changes)),
		Render: func(e component.Entry[change]) element.Node {
			how := ""
			if e.Item.fresh {
				how = "new"
			} else if e.Item.gone {
				how = "deleted"
			}
			return component.Row(component.Props{Gap: 1, FlexGrow: 1, MinWidth: style.Zero}, component.Text(e.Item.path, ui.Line, ui.Fill), ui.Quiet(how, style.Style{FlexShrink: style.Off}),
				number("+"+p.words.Number(e.Item.added), 6), number("-"+p.words.Number(e.Item.removed), 6))
		}})
})

// fateOf says what a restore does to one file.
func fateOf(f change) string {
	switch {
	case f.fresh:
		return f.path + " did not exist then, so it is deleted."
	case f.gone:
		return f.path + " was deleted since then, so it comes back."
	}
	return f.path + " goes back to how it was then."
}

// fatesOf says what a restore does to the files that changed.
func fatesOf(words *lang.Language, all []change) string {
	var back, gone []string
	for _, f := range all {
		if f.fresh {
			gone = append(gone, f.path)
		} else {
			back = append(back, f.path)
		}
	}
	var lines []string
	if len(back) > 0 {
		lines = append(lines, "Back to how they were: "+words.ListMore(6, back...)+".")
	}
	if len(gone) > 0 {
		lines = append(lines, "Deleted, because they did not exist then: "+words.ListMore(6, gone...)+".")
	}
	return strings.Join(lines, "\n")
}

// restoredOutcome says what a restore did and what it left alone.
func restoredOutcome(words *lang.Language, r *checkpointsv1.RestoreResponse) link.Outcome {
	var lines []string
	tell := func(what string, files []string) {
		if len(files) > 0 {
			lines = append(lines, what+words.ListMore(6, files...)+".")
		}
	}
	tell("Deleted: ", r.GetDeleted())
	tell("Kept with your changes: ", r.GetKeptEdits())
	tell("Left alone, too large or unreadable: ", r.GetKeptOversize())
	tell("Could not be deleted: ", r.GetFailedDeletes())
	tell("Left alone, behind a link or a mount: ", r.GetLinked())
	out := link.Outcome{}
	if len(r.GetFailedDeletes()) > 0 || len(r.GetKeptEdits()) > 0 {
		out.Tone = link.Warned
	}
	back := slices.DeleteFunc(slices.Clone(r.GetRestored()), func(f string) bool { return slices.Contains(r.GetDeleted(), f) })
	if len(back) == 0 && r.GetFile() != "" && len(r.GetDeleted()) == 0 { // The answer to a restore of one file names it there alone.
		back = []string{r.GetFile()}
	}
	switch {
	case r.GetSafety() == "":
		out.Tone, out.Said = link.Note, "Nothing was restored. The files already are as they were, or they have to stay as they are."
	case len(back) == 0:
		out.Said = "Restored checkpoint " + r.GetRestoredTo() + "."
	default:
		out.Said = "Restored " + words.ListMore(6, back...) + " to checkpoint " + r.GetRestoredTo() + "."
	}
	if r.GetSafety() != "" {
		lines = append(lines, "Checkpoint "+r.GetSafety()+" holds the files as they were before this.")
	}
	out.Detail = strings.Join(lines, "\n")
	return out
}
