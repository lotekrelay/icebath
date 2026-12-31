package tasks

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1/projectsv1connect"

	projectsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/projects/v1"
	worktreesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/worktrees/v1/worktreesv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// worktrees are the checkouts of their own that conversations and workers use: what each one holds, and what becomes of it.
var worktrees = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	here := state.Use(c, ui.Here)
	at, turn := state.UseState(c, "trees")
	chosen, choose := state.UseState(c, "")
	over, open, shut := useLid[treeSheet](c)
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch {
		case settingsform.Asked(v):
			turn(settingsform.ID)
		case filepath.IsAbs(v.Argument):
			turn("trees")
			choose(v.Argument)
		case v.Argument == "mine":
			turn("talks")
		case v.Argument != "":
			turn("trees")
			here.Open("trees:"+v.Argument, v.Argument)
		default:
			turn("trees")
		}
	})
	known := link.Load(c, func(ctx context.Context, conn link.Conn) (*projectsv1.ListResponse, error) {
		return projectsv1connect.NewProjectServiceClient(conn).List(ctx, &projectsv1.ListRequest{})
	}).On(c, projectsTopic)
	repos := reposOf(known)
	folder := chosen
	if folder == "" && len(repos) > 0 {
		folder = repos[0]
	}
	audit := link.Load(c, func(ctx context.Context, conn link.Conn) (*worktreesv1.AuditResponse, error) {
		if folder == "" {
			return nil, nil
		}
		return worktreesv1connect.NewWorktreeServiceClient(conn).Audit(ctx, &worktreesv1.AuditRequest{Directory: folder})
	}, folder)
	state.UseInterval(c, 3*readEvery, audit.Reload)
	shell.UseCarry(c, func() shell.Carry { return shell.Carry{Argument: folder} })
	d := treeDesk{folder: folder, repos: repos, audit: audit, open: open, shut: shut, choose: func(f string) { here.Come(); choose(f) }, show: func(key, name string) { here.Open("trees:"+key, name) }}
	var above element.Node
	if over != nil {
		above = element.Fragment(d.sheets(over.of)).Key(over.key)
	}
	return element.Fragment(ui.Parts("Worktrees", state.Bind(at, turn),
		ui.Part{ID: "trees", Label: "Worktrees", Content: within(here, "trees", trees(d))},
		ui.Part{ID: "archives", Label: "Archives", Content: within(here, "archives", archives(d))},
		ui.Part{ID: "talks", Label: "By conversation", Content: within(here, "talks", owned(d))},
		settingsform.Part("worktrees", v)), above)
})

// reposOf returns the main folders of the projects, the default project first.
func reposOf(known link.Data[*projectsv1.ListResponse]) []string {
	all, _ := known.Value()
	var folders []string
	for _, project := range all.GetProjects() {
		for i, f := range project.GetFolders() {
			switch {
			case f.GetMissing():
			case i == 0 && project.GetId() == all.GetActive():
				folders = slices.Insert(folders, 0, f.GetPath())
			default:
				folders = append(folders, f.GetPath())
			}
		}
	}
	return folders
}

// treeDesk is the repository on screen, and what can be opened over it.
type treeDesk struct {
	folder string
	repos  []string
	audit  link.Data[*worktreesv1.AuditResponse]
	open   func(treeSheet)
	shut   func()
	choose func(folder string)
	show   func(key, name string)
}

// treeSheet is a form over the page.
type treeSheet struct {
	kind    string
	tree    *worktreesv1.Tree
	name    string
	session string // The conversation that owns the tree, empty when the server knows.
	archive *worktreesv1.Archive
	again   func()
}

func (d treeDesk) sheets(at treeSheet) element.Node {
	p := treeProps{d, at, d.shut}
	switch at.kind {
	case "new":
		return newTree(p)
	case "repo":
		return chooseRepo(p)
	case "settle":
		return settleTree(p)
	case "enter":
		return enterTree(p)
	case "prune":
		return cleanUp(p)
	case "restore":
		return restoreTree(p)
	case "finish":
		return finishAll(p)
	}
	return nil
}

type treeProps struct {
	d    treeDesk
	at   treeSheet
	shut func()
}

func (p treeProps) again() {
	p.d.audit.Reload()
	if p.at.again != nil {
		p.at.again()
	}
}

// noRepo stands in place of the worktrees while there is no repository to look at.
func (d treeDesk) noRepo() element.Node { return noRepo(d) }

var noRepo = component.New(func(c *state.Ctx, d treeDesk) element.Node {
	find := ui.Can("Choose the repository", "r", func() { d.open(treeSheet{kind: "repo"}) })
	ui.UseCommands(c, find)
	return ui.Empty("Which repository?", "A worktree is a second checkout on a branch of its own, so an agent works without touching your files. Name a folder inside a git repository.",
		find)
})

// days says how long ago a worktree was worked in.
func days(words *lang.Language, n float64) string {
	if n < 1 {
		return "today"
	}
	return counted(words, int(n), "day ago", "days ago")
}

// verdicts are the words for what a cleanup would do with a worktree.
var verdicts = map[string]struct {
	at   ui.State
	word string
}{"keep": {ui.Good, "stays"}, "reap": {ui.Off, "can go"}, "reap-keep-branch": {ui.Off, "can go, its branch stays"}, "reap-archive": {ui.Attention, "can be archived"}}

var trees = component.New(func(c *state.Ctx, d treeDesk) element.Node {
	here, words := state.Use(c, ui.Here), link.Words(c)
	add := ui.Can("New worktree", "n", func() { d.open(treeSheet{kind: "new"}) })
	page := []ui.Command{add, ui.Can("Another repository", "r", func() { d.open(treeSheet{kind: "repo"}) }), ui.Can("Clean up", "p", func() { d.open(treeSheet{kind: "prune"}) }),
		ui.UseInBrowser(c, "Branches and other checkouts", "w", "worktrees", d.folder)}
	return ui.Show(d.audit, func(a *worktreesv1.AuditResponse) element.Node {
		if a == nil {
			return d.noRepo()
		}
		browse := ui.Browse(ui.Browser[*worktreesv1.TreeRecord]{Label: "Worktrees", Items: a.GetTrees(), Key: (*worktreesv1.TreeRecord).GetName,
			Row: func(t *worktreesv1.TreeRecord) ui.Row {
				v := verdicts[t.GetVerdict()]
				return ui.Row{State: v.at, Name: flat(t.GetName()), About: flat(cmp.Or(t.GetBranch(), "no branch")), Status: cmp.Or(v.word, t.GetVerdict())}
			},
			Page: page,
			Commands: func(t *worktreesv1.TreeRecord) []ui.Command {
				tree := &worktreesv1.Tree{Path: t.GetPath(), Branch: t.GetBranch(), Repo: a.GetRepo()}
				return []ui.Command{ui.Can("Settle it", "", func() { d.open(treeSheet{kind: "settle", tree: tree, name: flat(t.GetName())}) }),
					ui.Can("Move a conversation into it", "c", func() { d.open(treeSheet{kind: "enter", tree: tree, name: flat(t.GetName())}) })}
			},
			Detail: func(t *worktreesv1.TreeRecord) element.Node {
				return treeView(treeViewProps{t, a.GetRepo(), words}).Key(t.GetPath())
			},
			Empty: ui.Empty("No worktrees", "A worktree is a second checkout on a branch of its own, so an agent works without touching your files.", add)})
		shown := page
		if len(a.GetTrees()) == 0 {
			shown = page[1:]
		}
		return component.Col(component.Props{Style: ui.Fill}, ui.Quiet("In "+flat(a.GetRepo()), ui.Line, firm), footed(here, browse, shown...))
	})
})

type treeViewProps struct {
	t     *worktreesv1.TreeRecord
	repo  string
	words *lang.Language
}

// treeView is what a worktree holds and why a cleanup would leave or take it.
var treeView = component.New(func(c *state.Ctx, p treeViewProps) element.Node {
	t := p.t
	facts := []ui.Fact{}
	add := func(label, value string, notes ...string) {
		if value != "" {
			facts = append(facts, ui.Fact{Label: label, Value: value, Notes: some(notes...)})
		}
	}
	add("Folder", flat(t.GetPath()))
	add("Branch", flat(t.GetBranch()))
	add("Last worked in", days(p.words, t.GetAgeDays()))
	if t.SizeMb != nil {
		add("Size", p.words.Size(float64(t.GetSizeMb())*1e6))
	}
	add("Made for", flat(strings.Join(some(t.GetKind(), t.GetOwner()), ", ")))
	if t.GetManaged() {
		add("Looked after", "by its owner", "A cleanup leaves it alone.")
	}
	for i, file := range t.GetUntracked() {
		if i == 10 {
			add(" ", "and "+p.words.Number(len(t.GetUntracked())-i)+" more")
			break
		}
		add(map[bool]string{true: "New files", false: " "}[i == 0], flat(file))
	}
	v := verdicts[t.GetVerdict()]
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, treeState(stateProps{&worktreesv1.Tree{Path: t.GetPath(), Branch: t.GetBranch(), Repo: p.repo}, ""}),
		ui.Status(v.at, "In a cleanup it "+cmp.Or(v.word, t.GetVerdict())+": "+flat(t.GetReason())+"."), ui.Sheet(facts...))
})

type stateProps struct {
	tree    *worktreesv1.Tree
	session string
}

// treeState says what a worktree holds this moment that is nowhere else, and whether something works in it.
var treeState = component.New(func(c *state.Ctx, p stateProps) element.Node {
	held := link.Load(c, func(ctx context.Context, conn link.Conn) (*worktreesv1.StateResponse, error) {
		return worktreesv1connect.NewWorktreeServiceClient(conn).State(ctx, &worktreesv1.StateRequest{Tree: p.tree, SessionId: p.session})
	}, p.tree.GetPath(), p.tree.GetBranch(), p.tree.GetRepo(), p.session)
	state.UseInterval(c, readEvery, held.Reload)
	return ui.Show(held, func(s *worktreesv1.StateResponse) element.Node {
		at, word := ui.Good, "Nothing in it would be lost."
		switch s.GetState() {
		case "dirty":
			at, word = ui.Attention, "It has uncommitted changes."
		case "unpushed":
			at, word = ui.Attention, "It has commits that are not pushed."
		}
		var busy element.Node
		if s.GetInUse() {
			busy = ui.Status(ui.Working, "Something works in it now.")
		}
		return component.Col(component.Props{FlexShrink: style.Off}, ui.Status(at, word), busy)
	})
})

// ways are what settling a worktree can do, as SettleRequest.choice says it. The first one leaves it to the server.
var ways = []component.Choice[string]{
	choice("", "By the server's rule", "It goes when that loses nothing: no uncommitted changes, every commit pushed, and nobody else in it. Otherwise it stays."),
	choice("keep", "Keep it", "It stays, whatever it holds."),
	choice("archive", "Archive it", "Its work is saved, new files included, and it goes. It can be brought back. It stays while a program works in it."),
	choice("discard", "Discard it", "It goes with its changes and its branch. They cannot be brought back."),
}

// how is the choice of what becomes of a worktree.
func how(value state.Binding[string]) element.Node {
	return component.RadioGroup(component.RadioGroupProps[string]{Field: component.Field[string]{Props: component.Props{Label: "What becomes of it", AutoFocus: true}, Value: value}, Choices: component.Choices[string]{Options: ways, Render: func(o component.Entry[component.Choice[string]]) element.Node {
		return component.Col(component.Props{Style: ui.Fill}, component.Text(o.Item.Label), ui.Quiet(o.Item.Description, ui.Prose))
	}}})
}

// told joins what the server says of a change, without the check mark it starts with, since the notice has one.
func told(lines []string) string {
	all := make([]string, len(lines))
	for i, line := range lines {
		all[i] = safe(strings.TrimPrefix(line, "✓ "))
	}
	return strings.Join(all, "\n")
}

// settled is how settling went, in the server's words. One that stays although it was to go is worth knowing.
func settled(lines []string, choice string, all ...*worktreesv1.Settled) link.Outcome {
	out := link.Did(told(lines))
	for _, s := range all {
		if s.GetOutcome() == "kept" && choice != "keep" {
			out.Tone = link.Warned
			if s.GetReason() != "" && !strings.Contains(out.Said, s.GetReason()) {
				out.Detail = "It stays: " + flat(s.GetReason()) + "."
			}
		}
	}
	if out.Text() == "" {
		out.Said = "It is settled."
	}
	return out
}

var settleTree = component.New(func(c *state.Ctx, p treeProps) element.Node {
	l := state.Use(c, link.Current)
	settle := link.Do(c, link.Act[string]{Name: "Settle the worktree", Done: func(_ string, out link.Outcome) { p.again(); p.shut(); say(l, "Settle the worktree", true, out) },
		Ask: func(choice string) *link.Question {
			if choice != "discard" {
				return nil
			}
			return &link.Question{Title: "Discard " + p.at.name + "?", Yes: "Discard it", Danger: true, Text: ways[3].Description}
		},
		Call: func(ctx context.Context, conn link.Conn, choice string) (link.Outcome, error) {
			done, err := worktreesv1connect.NewWorktreeServiceClient(conn).Settle(ctx, &worktreesv1.SettleRequest{Tree: p.at.tree, Choice: choice, SessionId: p.at.session, RequestId: request()})
			if err != nil {
				return link.Outcome{}, err
			}
			return settled(done.GetLines(), choice, done.GetSettled()), nil
		}})
	return dialog(dialogProps[string]{title: "Settle " + p.at.name, yes: "Settle it", shut: p.shut,
		submit: func(ctx context.Context, choice string) error {
			if err := settle.Submit(ctx, choice); err != nil {
				return stayed(err)
			}
			return nil
		},
		fields: func(choice state.Binding[string]) element.Node {
			return component.Col(component.Props{Gap: 1}, treeState(stateProps{p.at.tree, p.at.session}), how(choice))
		}})
})

var enterTree = component.New(func(c *state.Ctx, p treeProps) element.Node {
	l := state.Use(c, link.Current)
	enter := link.Do(c, link.Act[string]{Name: "Move the conversation", Done: func(_ string, out link.Outcome) { p.again(); p.shut(); say(l, "Move the conversation", true, out) },
		Call: func(ctx context.Context, conn link.Conn, session string) (link.Outcome, error) {
			if session == "" {
				return link.Outcome{Tone: link.Broke, Said: "Choose a conversation."}, nil
			}
			done, err := worktreesv1connect.NewWorktreeServiceClient(conn).Enter(ctx, &worktreesv1.EnterRequest{SessionId: session, Tree: p.at.tree, RequestId: request()})
			return link.Did(told(done.GetLines())), err
		}})
	return dialog(dialogProps[string]{title: "Move a conversation into " + p.at.name, about: "Its commands and its files are in the worktree from then on, and the worktree is settled when the conversation ends.", yes: "Move it", shut: p.shut, submit: enter.Submit,
		fields: func(session state.Binding[string]) element.Node {
			return conversation(conversationProps{label: "Conversation", first: true, value: session})
		}})
})

// treeForm is a worktree to make.
type treeForm struct{ name, session string }

var newTree = component.New(func(c *state.Ctx, p treeProps) element.Node {
	l := state.Use(c, link.Current)
	make := link.Do(c, link.Act[treeForm]{Name: "Make the worktree", Done: func(_ treeForm, out link.Outcome) { say(l, "Make the worktree", true, out) },
		Call: func(ctx context.Context, conn link.Conn, f treeForm) (link.Outcome, error) {
			service, name := worktreesv1connect.NewWorktreeServiceClient(conn), strings.TrimSpace(f.name)
			var lines []string
			if f.session != "" {
				done, err := service.Open(ctx, &worktreesv1.OpenRequest{SessionId: f.session, Name: name, RequestId: request()})
				if err != nil {
					return link.Outcome{}, err
				}
				lines = done.GetLines()
			} else {
				done, err := service.Create(ctx, &worktreesv1.CreateRequest{Directory: p.d.folder, Name: name, RequestId: request()})
				if err != nil {
					return link.Outcome{}, err
				}
				lines = done.GetLines()
			}
			p.again()
			p.shut()
			return link.Did(told(lines)), nil
		}})
	return dialog(dialogProps[treeForm]{title: "New worktree", about: "It is made in " + flat(p.d.folder) + ", or where the conversation works.", yes: "Make it", start: treeForm{session: p.at.session}, shut: p.shut, submit: make.Submit, fields: func(f state.Binding[treeForm]) element.Node {
		return component.Col(component.Props{Gap: 1}, entry{label: "Name", example: "made up for you", hint: "Its folder and its branch are named after it.", first: true}.draw(f.Field(func(f *treeForm) *string { return &f.name })),
			conversation(conversationProps{label: "Conversation that works in it", none: "None yet", hint: "It moves into the worktree at once.", value: f.Field(func(f *treeForm) *string { return &f.session })}))
	}})
})

// chooseRepo takes a folder and shows the repository it is in.
var chooseRepo = component.New(func(c *state.Ctx, p treeProps) element.Node {
	look := link.Do(c, link.Act[string]{Name: "Show the repository", Call: func(ctx context.Context, conn link.Conn, folder string) (link.Outcome, error) {
		folder = strings.TrimSpace(folder)
		got, err := worktreesv1connect.NewWorktreeServiceClient(conn).Status(ctx, &worktreesv1.StatusRequest{Directory: folder})
		if err != nil {
			return link.Outcome{}, err
		}
		if got.GetRepo() == "" {
			return link.Outcome{Tone: link.Broke, Said: safe(folder) + " is not in a git repository."}, nil
		}
		p.d.choose(got.GetRepo())
		p.shut()
		return link.Outcome{}, nil
	}})
	return dialog(dialogProps[string]{title: "Which repository?", yes: "Show it", start: p.d.folder, shut: p.shut, submit: look.Submit, fields: func(folder state.Binding[string]) element.Node {
		return entry{label: "Folder on the server's computer", example: "/home/me/project", hint: "Any folder inside the repository. The folders of your projects are suggested.", first: true, needed: true, suggest: p.d.repos}.draw(folder)
	}})
})

// sweep is what a cleanup takes.
type sweep struct {
	branches, idle bool
	days           string
}

func (s sweep) request(folder string) (*worktreesv1.PruneRequest, error) {
	request := &worktreesv1.PruneRequest{Directory: folder, TreesOnly: !s.branches, Sweep: s.idle}
	if text := strings.TrimSpace(s.days); text != "" {
		n, err := strconv.ParseFloat(text, 64)
		if err != nil || n < 0 {
			return nil, errors.New("Write a number of days, such as 7.")
		}
		request.OlderThan = &n
	}
	return request, nil
}

// cleanUp shows what a cleanup would do before it does anything, branches included.
var cleanUp = component.New(func(c *state.Ctx, p treeProps) element.Node {
	l := state.Use(c, link.Current)
	type planned struct {
		of   sweep
		plan *worktreesv1.PruneResponse
	}
	plan, set := state.UseState[*planned](c, nil)
	look := link.Do(c, link.Act[sweep]{Name: "Plan the cleanup", Call: func(ctx context.Context, conn link.Conn, s sweep) (link.Outcome, error) {
		ask, err := s.request(p.d.folder)
		if err != nil {
			return link.Outcome{}, err
		}
		ask.DryRun = true
		done, err := worktreesv1connect.NewWorktreeServiceClient(conn).Prune(ctx, ask)
		if err == nil {
			set(&planned{s, done})
		}
		return link.Outcome{}, err
	}})
	prune := link.Do(c, link.Act[sweep]{Name: "Clean up", Inline: true, Done: func(_ sweep, out link.Outcome) { p.again(); p.shut(); say(l, "Clean up", true, out) },
		Call: func(ctx context.Context, conn link.Conn, s sweep) (link.Outcome, error) {
			ask, err := s.request(p.d.folder)
			if err != nil {
				return link.Outcome{}, err
			}
			ask.RequestId = request()
			done, err := worktreesv1connect.NewWorktreeServiceClient(conn).Prune(ctx, ask)
			if len(done.GetActions()) == 0 {
				return link.Did("Nothing had to go."), err
			}
			return link.Did(safe(strings.Join(done.GetActions(), "\n"))), err
		}})
	if plan == nil {
		return dialog(dialogProps[sweep]{title: "Clean up", about: "First you see what would go. Nothing is removed before you say so.", yes: "Show what would go", shut: p.shut, submit: look.Submit, fields: func(s state.Binding[sweep]) element.Node {
			return component.Col(component.Props{Gap: 1}, flag("Local branches that are merged go too", "", s.Field(func(s *sweep) *bool { return &s.branches })),
				flag("Archive idle worktrees with work in them", "Their work is saved first, as the server does from time to time.", s.Field(func(s *sweep) *bool { return &s.idle })),
				entry{label: "Only worktrees that are idle for this many days", example: "What the settings say", first: true}.draw(s.Field(func(s *sweep) *string { return &s.days })))
		}})
	}
	var gone, stay []element.Node
	for _, d := range plan.plan.GetSweep() {
		at := ui.Attention
		if strings.HasPrefix(d.GetAction(), "skip") {
			at = ui.Off
		}
		gone = append(gone, ui.Status(at, flat(d.GetName())+": "+strings.ReplaceAll(d.GetAction(), "-", " ")+", "+flat(d.GetReason())))
	}
	for _, action := range plan.plan.GetActions() {
		gone = append(gone, ui.Status(ui.Attention, flat(action)))
	}
	for _, t := range plan.plan.GetPreserved() {
		stay = append(stay, ui.Quiet(flat(t.GetName())+": "+flat(t.GetReason()), ui.Prose))
	}
	back := ui.Can("Back", "", func() { set(nil) })
	if len(gone) == 0 {
		return frame("Clean up", p.shut, component.Col(component.Props{Gap: 1}, ui.Status(ui.Good, "Nothing would go."), section("These stay for the work in them", stay...), ui.Buttons(false, back)))
	}
	return frame("What a cleanup does in "+plan.plan.GetRepo(), p.shut, component.Col(component.Props{Gap: 1}, component.Col(component.Props{}, gone...), section("These stay for the work in them", stay...), ui.Outcome(prune),
		ui.Buttons(false, back, ui.Do("Clean up now", "", prune, plan.of))))
})

// archives are the worktrees that went with their work saved.
var archives = component.New(func(c *state.Ctx, d treeDesk) element.Node {
	words := link.Words(c)
	return ui.Show(d.audit, func(a *worktreesv1.AuditResponse) element.Node {
		if a == nil {
			return d.noRepo()
		}
		other := ui.Can("Another repository", "r", func() { d.open(treeSheet{kind: "repo"}) })
		return ui.Browse(ui.Browser[*worktreesv1.Archive]{Page: []ui.Command{other}, Label: "Archives", Items: a.GetArchives(), Key: (*worktreesv1.Archive).GetRef,
			Row: func(x *worktreesv1.Archive) ui.Row {
				return ui.Row{Name: flat(x.GetName()), About: flat(x.GetBranch()), Status: ago(words, x.GetCreated())}
			},
			Commands: func(x *worktreesv1.Archive) []ui.Command {
				return []ui.Command{ui.Can("Bring it back", "", func() { d.open(treeSheet{kind: "restore", archive: x}) })}
			},
			Detail: func(x *worktreesv1.Archive) element.Node {
				facts := []ui.Fact{{Label: "Branch", Value: flat(x.GetBranch())}, {Label: "Was in", Value: flat(x.GetPath())}, {Label: "Archived for", Value: flat(x.GetReason())}}
				for _, s := range x.GetSkipped() {
					facts = append(facts, ui.Fact{Label: "Not saved", Value: flat(s.GetPath()), State: ui.Attention, Notes: []string{words.Size(float64(s.GetBytes())) + " is too large for an archive."}})
				}
				return ui.Sheet(facts...)
			},
			Empty: ui.Empty("No archives", "When a worktree with unsaved work is archived, its work waits here.", other)})
	})
})

var restoreTree = component.New(func(c *state.Ctx, p treeProps) element.Node {
	l := state.Use(c, link.Current)
	restore := link.Do(c, link.Act[string]{Name: "Bring the worktree back", Done: func(_ string, out link.Outcome) { p.again(); p.shut(); say(l, "Bring the worktree back", true, out) },
		Call: func(ctx context.Context, conn link.Conn, path string) (link.Outcome, error) {
			done, err := worktreesv1connect.NewWorktreeServiceClient(conn).Restore(ctx, &worktreesv1.RestoreRequest{Directory: p.d.folder, Name: p.at.archive.GetName(), Path: strings.TrimSpace(path), RequestId: request()})
			switch {
			case err != nil:
				return link.Outcome{}, err
			case done.GetError() != "":
				return link.Outcome{Tone: link.Broke, Said: safe(done.GetError())}, nil
			}
			out := link.Did("It is back in " + safe(done.GetPath()) + ", on " + safe(cmp.Or(done.GetBranch(), "no branch")) + ".")
			if done.GetDetached() {
				out.Tone, out.Detail = link.Warned, "Its branch moved or is checked out elsewhere, so no branch is checked out in it."
			}
			for _, s := range done.GetSkipped() {
				out.Tone, out.Next = link.Warned, strings.TrimSpace(out.Next+"\n"+flat(s.GetPath())+" was not in the archive.")
			}
			return out, nil
		}})
	return dialog(dialogProps[string]{title: "Bring " + p.at.archive.GetName() + " back", yes: "Bring it back", shut: p.shut, submit: restore.Submit, fields: func(path state.Binding[string]) element.Node {
		return entry{label: "Folder", example: flat(p.at.archive.GetPath()), hint: "Empty puts it where it was.", first: true}.draw(path)
	}})
})

// owned are the worktrees of one conversation, which the server settles when the conversation ends.
var owned = component.New(func(c *state.Ctx, d treeDesk) element.Node {
	here := state.Use(c, ui.Here)
	nav, words := state.Use(c, shell.Current), link.Words(c)
	session, choose := state.UseState(c, "")
	sessions := talks(c)
	all, _ := sessions.Value()
	if session == "" && len(all) > 0 {
		session = all[0].GetId()
	}
	mine := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*worktreesv1.OwnedTree, error) {
		if session == "" {
			return nil, nil
		}
		got, err := worktreesv1connect.NewWorktreeServiceClient(conn).Owned(ctx, &worktreesv1.OwnedRequest{SessionId: session})
		return got.GetTrees(), err
	}, session)
	state.UseInterval(c, readEvery, mine.Reload) // A worktree is also made for it from the other tabs, and by the conversation itself.
	remake := link.Do(c, link.Act[string]{Name: "Make the worktree again", Done: func(string, link.Outcome) { mine.Reload(); d.audit.Reload() }, Call: func(ctx context.Context, conn link.Conn, session string) (link.Outcome, error) {
		done, err := worktreesv1connect.NewWorktreeServiceClient(conn).Recreate(ctx, &worktreesv1.RecreateRequest{SessionId: session, RequestId: request()})
		if err == nil && done.GetPath() == "" {
			return link.Outcome{Tone: link.Note, Said: "The worktree the conversation works in is there already."}, nil
		}
		return link.Did("It is back in " + safe(done.GetPath()) + "."), err
	}})
	if len(all) == 0 {
		return ui.Show(sessions, func([]*sessionsv1.Session) element.Node {
			return ui.Empty("No conversations", "The worktrees of a conversation show here once there is one.", ui.Can("Look again", "", sessions.Reload))
		})
	}
	bar := component.Row(component.Props{FlexShrink: style.Off}, component.Col(component.Props{Width: style.Clamp(30, style.Full, 70)}, conversation(conversationProps{label: "Conversation", value: state.Bind(session, choose)})))
	return component.Col(component.Props{Style: style.Merge(ui.Fill, style.Style{Gap: 1})}, bar, ui.Show(mine, func(trees []*worktreesv1.OwnedTree) element.Node {
		page := []ui.Command{ui.Can("Settle all of them", "s", func() { d.open(treeSheet{kind: "finish", session: session, again: mine.Reload}) }), ui.Can("Open the conversation", "o", func() { nav.Chat("", session) })}
		one := ui.Can("Make one for it", "n", func() { d.open(treeSheet{kind: "new", session: session, again: mine.Reload}) })
		list := ui.Browse(ui.Browser[*worktreesv1.OwnedTree]{Label: "Its worktrees", Items: trees, Key: func(t *worktreesv1.OwnedTree) string { return t.GetTree().GetPath() },
			Row: func(t *worktreesv1.OwnedTree) ui.Row {
				at, word := ui.Good, "nothing would be lost"
				switch {
				case !t.GetPresent():
					at, word = ui.Off, cmp.Or(flat(t.GetSettled().GetOutcome()), "gone")
				case t.GetState() == "dirty":
					at, word = ui.Attention, "uncommitted changes"
				case t.GetState() == "unpushed":
					at, word = ui.Attention, "commits not pushed"
				}
				return ui.Row{State: at, Name: flat(filepath.Base(t.GetTree().GetPath())), About: flat(t.GetTree().GetBranch()), Status: word}
			},
			Page: append(slices.Clone(page), one),
			Commands: func(t *worktreesv1.OwnedTree) []ui.Command {
				if !t.GetPresent() {
					return []ui.Command{ui.Do("Make it again", "", remake, session)}
				}
				return []ui.Command{ui.Can("Settle it", "", func() {
					d.open(treeSheet{kind: "settle", tree: t.GetTree(), name: flat(filepath.Base(t.GetTree().GetPath())), session: session, again: mine.Reload})
				})}
			},
			Detail: func(t *worktreesv1.OwnedTree) element.Node {
				facts := []ui.Fact{{Label: "Folder", Value: flat(t.GetTree().GetPath())}, {Label: "Branch", Value: flat(t.GetTree().GetBranch())}, {Label: "Made", Value: ago(words, t.GetMade()), Notes: some(map[bool]string{true: "The conversation started in it."}[t.GetStarted()])}}
				if t.GetBase() != "" {
					facts = append(facts, ui.Fact{Label: "Made from", Value: flat(t.GetBase())})
				}
				if s := t.GetSettled(); s != nil {
					facts = append(facts, ui.Fact{Label: "Settled", Value: words.Capital(flat(s.GetOutcome())) + ", " + ago(words, s.GetAt()), Notes: some(flat(s.GetReason()), flat(s.GetArchive()))})
				}
				return ui.Sheet(facts...)
			},
			Empty: ui.Empty("It has no worktree", "A conversation has a worktree when it started in one, or when one was made for it.", one)})
		if len(trees) == 0 {
			page = page[1:]
		}
		return footed(here, list, page...)
	}))
})

// finishAll settles every worktree of a conversation, as its end does.
var finishAll = component.New(func(c *state.Ctx, p treeProps) element.Node {
	l := state.Use(c, link.Current)
	finish := link.Do(c, link.Act[string]{Name: "Settle its worktrees", Done: func(_ string, out link.Outcome) { p.again(); p.shut(); say(l, "Settle its worktrees", true, out) },
		Ask: func(choice string) *link.Question {
			if choice != "discard" {
				return nil
			}
			return &link.Question{Title: "Discard every worktree of this conversation?", Yes: "Discard them", Danger: true, Text: "They go with their changes and their branches, which cannot be brought back."}
		},
		Call: func(ctx context.Context, conn link.Conn, choice string) (link.Outcome, error) {
			done, err := worktreesv1connect.NewWorktreeServiceClient(conn).Finish(ctx, &worktreesv1.FinishRequest{SessionId: p.at.session, Choice: choice, RequestId: request()})
			if err != nil {
				return link.Outcome{}, err
			}
			out := settled(done.GetLines(), choice)
			for _, t := range done.GetTrees() {
				if t.GetPending() {
					out.Tone, out.Next = link.Warned, "What has work in it stays until you say what becomes of it."
				}
			}
			return out, nil
		}})
	return dialog(dialogProps[string]{title: "Settle every worktree of this conversation", yes: "Settle them", shut: p.shut, submit: func(ctx context.Context, choice string) error {
		if err := finish.Submit(ctx, choice); err != nil {
			return stayed(err)
		}
		return nil
	}, fields: how})
})
