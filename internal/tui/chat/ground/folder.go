package ground

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1/workspacev1connect"
	worktreesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1/worktreesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// atFile is the argument of the folder panel that opens a file.
const atFile = "file:"

// folderView shows where the conversation works and the files there, in two tabs, and over them the file that is open.
var folderView = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	tab, show := state.UseState(c, "place")
	path, open := strings.CutPrefix(chat.About, atFile)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if open || chat.About == "files" {
			show("files")
		}
		return nil
	}, state.On(chat.About))
	place := usePlace(c)
	var over element.Node
	if open {
		over = fileView(fileProps{path, place}).Key(path)
	}
	return element.Fragment(over, element.Activity(!open, component.Col(component.Props{Style: ui.Fill}, ui.Parts("Folder", state.Bind(tab, show),
		ui.Part{ID: "place", Label: "Folder", Content: placeView(place)},
		ui.Part{ID: "files", Label: "Files", Content: files(place)}))))
})

// place is where the conversation works.
type place struct {
	folder, home, terminal string
	local, renames         bool
	root, branch           string // The git repository around the folder, empty outside of one.
	trouble                string // Why git could not be asked.
}

// usePlace is a hook that asks where the conversation works, or where a new one would.
func usePlace(c *state.Ctx) link.Data[place] {
	chat := state.Use(c, thread.Current)
	in := scope(chat)
	return useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) (place, error) {
		files := workspacev1connect.NewWorkspaceServiceClient(conn)
		at, err := files.Where(ctx, &workspacev1.WhereRequest{Scope: in})
		if err != nil {
			return place{}, err
		}
		now := place{folder: at.GetFolder(), home: at.GetHome(), terminal: at.GetTerminal(), local: at.GetLocal(), renames: at.GetRenames()}
		git, err := files.Git(ctx, &workspacev1.GitRequest{Scope: in, Path: at.GetFolder()})
		if err != nil {
			now.trouble = link.Sentence(err)
		}
		now.root, now.branch = git.GetRoot(), git.GetBranch()
		return now, nil
	}, in.GetProfile(), in.GetSessionId(), in.GetFolder()), chat.State().GetDirectory(), chat.Busy())
}

// repairing is what a call of Workdir may change.
type repairing struct{ heal, follow bool }

// placeView shows the folder, the shell's own folder, git and the worktrees, and repairs or changes the folder.
var placeView = component.New(func(c *state.Ctx, where link.Data[place]) element.Node {
	chat := state.Use(c, thread.Current)
	picking, pick := state.UseState(c, false)
	work := useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) (*agentv1.WorkdirResponse, error) {
		if chat.ID == "" {
			return nil, nil
		}
		return agentv1connect.NewAgentServiceClient(conn).Workdir(ctx, &agentv1.WorkdirRequest{SessionId: chat.ID, Profile: chat.Profile})
	}, chat.ID, chat.Profile), chat.State().GetDirectory(), chat.Busy())
	repair := link.Do(c, link.Act[repairing]{Name: "Move the conversation", Inline: true, Done: func(repairing, link.Outcome) { work.Reload(); where.Reload() },
		Call: func(ctx context.Context, conn link.Conn, r repairing) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).Workdir(ctx, &agentv1.WorkdirRequest{SessionId: chat.ID, Profile: chat.Profile, Heal: r.heal, Follow: r.follow})
			if err != nil {
				return link.Outcome{}, err
			}
			return link.Judge(done.GetMoved(), done.GetSaid(), ""), nil
		}})
	now, _ := work.Value()
	home, _ := where.Value()
	change := ui.Can("Change folder", "c", func() { pick(true) })
	change.Disabled = !chat.Mine()
	can := []ui.Command{change}
	if now != nil && !now.GetExists() {
		fix := ui.Do("Repair", "r", repair, repairing{heal: true})
		fix.Description = "Moves the conversation to the nearest folder that exists."
		can = append([]ui.Command{fix}, can...)
	}
	if shell := now.GetShellDirectory(); shell != "" && shell != now.GetDirectory() && now.GetExists() {
		follow := ui.Do("Follow the shell", "f", repair, repairing{follow: true})
		follow.Description = "Moves the conversation to the worktree its commands settled in."
		can = append(can, follow)
	}
	ui.UseCommands(c, can...)
	move := func(folder string) {
		if chat.ID == "" {
			chat.Start.Update(func(s thread.Start) thread.Start { s.Directory = folder; return s })
		} else {
			chat.Say("/cd " + folder)
		}
	}
	return ui.Page(nil,
		sheet("Folder", ui.Show(work, func(w *agentv1.WorkdirResponse) element.Node { return facts(workFacts(w, home)) }),
			ui.Show(where, func(p place) element.Node { return facts(gitFacts(p, chat.ID == "")) }), worktrees()),
		ui.Outcome(repair), foot(can...),
		picker(pickerProps{open: picking, close: func() { pick(false) }, start: cmp.Or(now.GetDirectory(), home.folder), home: home.home, pick: move}))
})

// workFacts says where commands run, and what is wrong with it.
func workFacts(w *agentv1.WorkdirResponse, at place) element.Node {
	if w == nil {
		return ui.Quiet("A new conversation starts here.", ui.Prose)
	}
	folder := ui.Fact{Label: "Folder", Value: cmp.Or(tilde(w.GetDirectory(), at.home), "None")}
	if !w.GetExists() {
		folder.State, folder.Notes = ui.Failed, []string{w.GetSaid()}
	}
	facts := []ui.Fact{folder}
	if inside := w.GetTerminalDirectory(); inside != "" && inside != w.GetDirectory() {
		facts = append(facts, ui.Fact{Label: "There it is", Value: inside})
	}
	shell := ui.Fact{Label: "The shell is in", Value: tilde(w.GetShellDirectory(), at.home)}
	switch {
	case w.GetShellDirectory() == "":
		shell.Value = "No command ran yet"
	case w.GetShellDirectory() == w.GetDirectory():
		shell.Value = "The same folder"
	}
	runs := map[string]string{"local": "On the server's computer", "container": "In a container", "remote": "On another computer"}[w.GetPlace()]
	return ui.Sheet(append(facts, shell, ui.Fact{Label: "Commands run", Value: cmp.Or(runs, w.GetPlace()), Notes: []string{"Backend " + w.GetBackend()}})...)
}

// gitFacts says which repository and branch the folder is in.
func gitFacts(p place, fresh bool) element.Node {
	var facts []ui.Fact
	if fresh {
		facts = append(facts, ui.Fact{Label: "Folder", Value: tilde(p.folder, p.home)}, ui.Fact{Label: "Commands run", Value: "Backend " + p.terminal})
	}
	switch {
	case p.trouble != "":
		facts = append(facts, ui.Fact{Label: "Git", Value: "Could not be asked", State: ui.Attention, Notes: []string{p.trouble}})
	case p.root == "":
		facts = append(facts, ui.Fact{Label: "Git", Value: "Not in a repository", State: ui.Off})
	default:
		facts = append(facts, ui.Fact{Label: "Repository", Value: tilde(p.root, p.home)}, ui.Fact{Label: "Branch", Value: cmp.Or(p.branch, "None, a commit is checked out")})
	}
	return ui.Sheet(facts...)
}

// lane is a worktree of the conversation or of one of its subagents, with what git says about it.
type lane struct {
	path, branch string
	who          string // Whose it is.
	gone         bool   // Its folder was removed. It comes back when the conversation goes on.
	state        string // "dirty", "unpushed", or empty for one that holds no unsaved work.
	in           bool   // A process or another conversation works in it.
	failed       string // Why its state is not known.
}

// lanes is the worktrees, and why the server keeps what git says about them from this window, as it does from one on another computer.
type lanes struct {
	all     []lane
	refused string
}

// worktrees lists the worktrees the conversation and its subagents work in.
var worktrees = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	found := useFresh(c, link.Load(c, func(ctx context.Context, conn link.Conn) (lanes, error) {
		if chat.ID == "" {
			return lanes{}, nil
		}
		listed, err := agentv1connect.NewAgentServiceClient(conn).Worktrees(ctx, &agentv1.WorktreesRequest{SessionId: chat.ID, Profile: chat.Profile})
		if err != nil {
			return lanes{}, err
		}
		var out lanes
		trees := worktreesv1connect.NewWorktreeServiceClient(conn)
		owned, err := trees.Owned(ctx, &worktreesv1.OwnedRequest{SessionId: chat.ID, Profile: chat.Profile})
		if connect.CodeOf(err) == connect.CodePermissionDenied {
			out.refused = link.Sentence(err)
		} else if err != nil {
			return lanes{}, err
		}
		for _, t := range owned.GetTrees() {
			who := "Made for this conversation"
			if t.GetBase() != "" {
				who += " from " + t.GetBase()
			}
			out.all = append(out.all, lane{path: t.GetTree().GetPath(), branch: t.GetTree().GetBranch(), who: who, gone: !t.GetPresent(), state: t.GetState()})
		}
		for _, t := range listed.GetWorktrees() {
			who := "This conversation works in it"
			if within := chat.State().GetDirectory(); within != t.GetPath() && !strings.HasPrefix(within, t.GetPath()+"/") {
				who = "This conversation worked in it before"
			}
			if t.GetSubagentId() != "" {
				who = "Subagent: " + goalOf(t.GetGoal())
			} else if slices.ContainsFunc(out.all, func(l lane) bool { return l.path == t.GetPath() }) {
				continue
			}
			one := lane{path: t.GetPath(), branch: t.GetBranch(), who: who}
			if out.refused != "" {
				out.all = append(out.all, one)
				continue
			}
			now, err := trees.State(ctx, &worktreesv1.StateRequest{Tree: &worktreesv1.Tree{Path: t.GetPath(), Branch: t.GetBranch(), Repo: t.GetRepo()}, SessionId: chat.ID, Profile: chat.Profile})
			if err != nil {
				one.failed = link.Sentence(err)
			}
			one.state, one.in = now.GetState(), now.GetInUse()
			out.all = append(out.all, one)
		}
		return out, nil
	}, chat.ID, chat.Profile), chat.State().GetDirectory(), chat.Busy())
	return ui.Show(found, func(found lanes) element.Node {
		if len(found.all) == 0 {
			return facts()
		}
		rows := make([]element.Node, len(found.all))
		for i, l := range found.all {
			mark, word := ui.Good, "nothing unsaved"
			switch {
			case found.refused != "":
				mark, word = ui.Plain, ""
			case l.gone:
				mark, word = ui.Off, "removed, made again when the conversation goes on"
			case l.failed != "":
				mark, word = ui.Attention, l.failed
			case l.state == "dirty":
				mark, word = ui.Attention, "uncommitted changes"
			case l.state == "unpushed":
				mark, word = ui.Attention, "commits not pushed"
			}
			if l.in {
				word += ", something runs in it"
			}
			var state element.Node
			if word != "" {
				state = component.Text(capital(word), ui.Prose)
			}
			rows[i] = component.Row(component.Props{Key: l.path + l.who, Gap: 1, FlexShrink: style.Off}, ui.Mark(mark), component.Col(component.Props{Style: ui.Fill},
				component.Text(cmp.Or(l.branch, base(l.path)), ui.Line), state, ui.Quiet(l.path, ui.Line), ui.Quiet(l.who, ui.Line)))
		}
		if found.refused != "" {
			rows = append(rows, ui.Quiet(found.refused, ui.Prose))
		}
		return facts(group("Worktrees", rows...))
	})
})
