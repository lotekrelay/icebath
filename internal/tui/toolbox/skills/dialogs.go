package skills

import (
	"cmp"
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

type dialogProps struct {
	open   open
	all    *skillsv1.ListResponse
	writes []*skillsv1.Waiting
	folder string
	shut   func()
	again  func()
	made   func(from string) // A skill was just installed, from an address or by a name that ends in its own.
}

func (p dialogProps) scope() *skillsv1.Scope { return &skillsv1.Scope{Directory: p.folder} }

// dialogs draws the dialog that is open.
func dialogs(p dialogProps) element.Node {
	name := kit.Plain(p.open.name)
	switch p.open.dialog {
	case "install":
		return kit.Reading("Install a skill", p.shut, install(p))
	case "write":
		return writeDialog(p)
	case "update":
		title := "Update every installed skill"
		if name != "" {
			title = "Update " + name
		}
		return kit.Reading(title, p.shut, update(p))
	case "audit":
		title := "Scan every installed skill"
		if name != "" {
			title = "Scan " + name
		}
		return kit.Reading(title, p.shut, audit(p))
	case "diff":
		return kit.Reading("What you changed in "+name, p.shut, changes(p))
	case "apps":
		return apps(p)
	case "trust":
		return trust(p)
	}
	return nil
}

// seeds turns the adding of built-in skills on or off.
type seeds struct {
	out    bool // The server no longer adds them.
	remove bool // The ones the person has not changed go too.
}

// send asks with what the server says it would remove before it removes anything.
func (s seeds) send(ctx context.Context, conn link.Conn, scope *skillsv1.Scope) (link.Outcome, error) {
	skills := skillsv1connect.NewSkillsServiceClient(conn)
	if s.remove && !link.Consented(ctx) {
		would, err := skills.OptOut(ctx, &skillsv1.OptOutRequest{Scope: scope, Out: true, Remove: true, Dry: true})
		if err != nil {
			return link.Outcome{}, err
		}
		text := "No built-in skill would be removed."
		if len(would.GetRemoved()) > 0 {
			text = "This removes " + kit.Plain(strings.Join(would.GetRemoved(), ", ")) + "."
		}
		return link.Outcome{Ask: &link.Question{Title: "Remove the built-in skills?", Text: text + keptWords(would.GetKept()), Yes: "Remove them", Danger: true}}, nil
	}
	done, err := skills.OptOut(ctx, &skillsv1.OptOutRequest{Scope: scope, Out: s.out, Remove: s.remove, Sync: !s.out})
	if err != nil {
		return link.Outcome{}, err
	}
	out := link.Did(kit.Plain(done.GetMessage()))
	if len(done.GetRemoved()) > 0 {
		out.Detail = "Removed: " + kit.Plain(strings.Join(done.GetRemoved(), ", ")) + "."
	}
	out.Detail = strings.TrimSpace(out.Detail + keptWords(done.GetKept()))
	return synced(out, done.GetSynced()), nil
}

func keptWords(all []*skillsv1.KeptSkill) string {
	if len(all) == 0 {
		return ""
	}
	lines := make([]string, len(all))
	for i, k := range all {
		lines[i] = kit.Plain(k.GetName() + ": " + k.GetReason())
	}
	return "\n\nThese stay:\n" + strings.Join(lines, "\n")
}

// menuDesk is what the rows of the menu run.
type menuDesk struct {
	updateAll, scan, trust, reload, record, restore func()
	seed                                            func(seeds)
}

func choices(all *skillsv1.ListResponse, d menuDesk) []kit.Choice {
	rows := []kit.Choice{
		{Label: "Update every installed skill", About: "Takes each newer version that passes the scan. A skill you edited stays as it is.", Run: d.updateAll},
		{Label: "Scan every installed skill", About: "Looks for risky patterns in the files as they are now.", Run: d.scan},
		{Label: "Trust a project's skills", About: "Chooses the project folders whose skills load in sessions there.", Run: d.trust},
		{Label: "Reload skills", About: "Reads the skill folders again and says which commands came and went.", Run: d.reload},
		{Label: "Record official skills", About: "Notes official optional skills you copied by hand as installed, so they get updates.", Run: d.record},
		{Label: "Put official skills back", About: "Restores the official copies. Yours move to a backup folder.", Run: d.restore},
	}
	if all.GetOptedOut() {
		return append(rows, kit.Choice{Label: "Add built-in skills again", About: "The server adds the built-in skills now and keeps them up to date.", Run: func() { d.seed(seeds{}) }})
	}
	return append(rows, kit.Choice{Label: "Stop adding built-in skills", About: "The ones that are here stay.", Run: func() { d.seed(seeds{out: true}) }},
		kit.Choice{Label: "Remove built-in skills", About: "Stops adding them and removes the ones you have not changed. It asks first.", Run: func() { d.seed(seeds{out: true, remove: true}) }})
}

// said turns a line of the server into one of a log.
func said(l *skillsv1.Line) kit.Said {
	out := kit.Said{Text: l.GetText()}
	switch l.GetTone() {
	case skillsv1.Tone_TONE_DETAIL:
		out.Quiet = true
	case skillsv1.Tone_TONE_HEADING:
		out.Head = true
	case skillsv1.Tone_TONE_GOOD:
		out.State = ui.Good
	case skillsv1.Tone_TONE_WARN:
		out.State = ui.Attention
	case skillsv1.Tone_TONE_BAD:
		out.State = ui.Failed
	}
	return out
}

// heard adds a line to a log, and nothing for a message without one.
func heard(log []kit.Said, l *skillsv1.Line) []kit.Said {
	if l == nil {
		return log
	}
	return append(slices.Clip(log), said(l))
}

// worst is why work failed: the last line that says so.
func worst(log []kit.Said) string {
	for i := len(log) - 1; i >= 0; i-- {
		if log[i].State == ui.Failed {
			return kit.Plain(log[i].Text)
		}
	}
	return ""
}

// work is long work to look at.
type work struct {
	log   []kit.Said
	says  element.Node // How it went.
	stop  func()
	still bool // It runs.
}

func workOf(d link.Doing[working, []kit.Said]) work {
	return work{log: d.State(), says: ui.Outcome(d), stop: d.Cancel, still: d.Pending()}
}

type tellingProps struct {
	label    string
	work     work
	commands []ui.Command // What can be done once it is over.
	doing    string       // What it does while it runs.
}

// working is work on a skill, or on every one.
type working struct {
	name string
	hard bool // The person's edits are overwritten by an update, and a scan also reads how scripts load code.
}

// telling shows work as it goes, with its lines, how it went and what can be done then.
var telling = component.New(func(c *state.Ctx, p tellingProps) element.Node {
	commands := p.commands
	var busy element.Node
	if p.work.still {
		commands = []ui.Command{ui.Can("Stop", "s", p.work.stop)}
		busy = component.Spinner(component.SpinnerProps{Label: p.doing})
	}
	ui.UseCommands(c, commands...)
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		component.ScrollView(component.ScrollViewProps{Label: p.label, AutoFocus: true, FollowEnd: true, Style: ui.Fill}, kit.Log(p.work.log)),
		busy, p.work.says, ui.Buttons(false, commands...))
})

var update = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	run := link.Task(c, link.Job[working, []kit.Said]{Name: "Update skills", Inline: true, Done: func(working, link.Outcome) { p.again() },
		Ask: func(w working) *link.Question {
			if !w.hard {
				return nil
			}
			return &link.Question{Title: "Overwrite your edits?", Text: "The new version takes the place of the files you changed. Your edits are lost.", Yes: "Overwrite", Danger: true}
		},
		Run: link.Drain(func(ctx context.Context, conn link.Conn, w working) (icebath.Stream[skillsv1.UpdateResponse], error) {
			return skillsv1connect.NewSkillsServiceClient(conn).Update(ctx, &skillsv1.UpdateRequest{Scope: p.scope(), Name: w.name, Force: w.hard})
		}, func(_ working, log []kit.Said, m *skillsv1.UpdateResponse) ([]kit.Said, *link.Outcome) {
			log = heard(log, m.GetLine())
			switch {
			case !m.GetDone():
				return log, nil
			case !m.GetOk():
				return log, &link.Outcome{Tone: link.Broke, Said: cmp.Or(worst(log), "Not every update worked.")}
			case slices.ContainsFunc(log, func(s kit.Said) bool { return s.State == ui.Attention }):
				return log, &link.Outcome{Tone: link.Warned, Said: "It ended with the warnings above."}
			}
			return log, &link.Outcome{Said: "It is done."}
		})})
	state.UseEffect(c, func() state.Cleanup { run.Run(working{name: p.open.name}); return nil }, state.OnMount)
	return telling(tellingProps{"What the update says", workOf(run), []ui.Command{ui.Do("Update over my edits", "o", run, working{p.open.name, true}), ui.Can("Close", "x", p.shut)}, "Looking for updates"})
})

var audit = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	run := link.Task(c, link.Job[working, []kit.Said]{Name: "Scan skills", Inline: true,
		Run: link.Drain(func(ctx context.Context, conn link.Conn, w working) (icebath.Stream[skillsv1.AuditResponse], error) {
			return skillsv1connect.NewSkillsServiceClient(conn).Audit(ctx, &skillsv1.AuditRequest{Scope: p.scope(), Name: w.name, Deep: w.hard})
		}, func(_ working, log []kit.Said, m *skillsv1.AuditResponse) ([]kit.Said, *link.Outcome) {
			log = heard(log, m.GetLine())
			switch {
			case !m.GetDone():
				return log, nil
			case !m.GetOk() || worst(log) != "":
				return log, &link.Outcome{Tone: link.Broke, Said: cmp.Or(worst(log), "The scan did not run.")}
			}
			return log, &link.Outcome{Tone: link.Note, Said: "The scan ran. What it found stands above."}
		})})
	state.UseEffect(c, func() state.Cleanup { run.Run(working{name: p.open.name}); return nil }, state.OnMount)
	return telling(tellingProps{"What the scan found", workOf(run), []ui.Command{ui.Do("Read the scripts closer", "d", run, working{p.open.name, true}), ui.Can("Close", "x", p.shut)}, "Scanning"})
})

// changes shows what the person changed in a built-in skill, file by file.
var changes = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	diff := link.Load(c, func(ctx context.Context, conn link.Conn) (*skillsv1.DiffResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).Diff(ctx, &skillsv1.DiffRequest{Scope: p.scope(), Name: p.open.name})
	}, p.open.name).On(c, "skills")
	shut := ui.Can("Close", "x", p.shut)
	ui.UseCommands(c, shut)
	return component.Col(ui.Filling(component.Props{Gap: 1}), component.ScrollView(component.ScrollViewProps{Label: "Your changes", AutoFocus: true, Style: ui.Fill},
		ui.Show(diff, func(r *skillsv1.DiffResponse) element.Node {
			if len(r.GetFiles()) == 0 {
				return ui.Status(ui.Plain, "It is the same as the built-in one.")
			}
			files := make([]element.Node, len(r.GetFiles()))
			for i, f := range r.GetFiles() {
				var body element.Node
				if f.GetDiff() != "" {
					body = kit.Stack(patches(f.GetDiff())...)
				}
				if files[i] = body; body == nil {
					files[i] = kit.Section(kit.Plain(f.GetPath()), ui.Quiet(map[string]string{"added": "You added this file.", "removed": "You removed this file.", "binary": "It differs, and it is no text."}[f.GetStatus()]))
				}
			}
			return kit.Stack(files...)
		})), ui.Buttons(false, shut))
})

// apps chooses the apps a skill is on in.
var apps = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	at := slices.IndexFunc(p.all.GetSkills(), func(s *skillsv1.Skill) bool { return s.GetName() == p.open.name })
	tell := kit.UseTell(c)
	save := link.Do(c, link.Act[*[]turning]{Name: "Choose apps", Inline: true,
		Done: func(_ *[]turning, out link.Outcome) { p.again(); tell("Choose apps", out) },
		Call: func(ctx context.Context, conn link.Conn, all *[]turning) (link.Outcome, error) {
			var out link.Outcome
			for _, t := range *all {
				one, err := t.send(ctx, conn, p.scope())
				if err != nil {
					return out, err
				}
				out.Tone, out.Said = max(out.Tone, one.Tone), strings.TrimSpace(out.Said+"\n"+one.Said)
			}
			return out, nil
		}})
	if at < 0 {
		return nil
	}
	s := p.all.GetSkills()[at]
	var options []component.Choice[string]
	var start []string
	for _, app := range p.all.GetSurfaces() {
		options = append(options, kit.Option(app.GetName(), app.GetTitle(), ""))
		if !slices.Contains(s.GetDisabledOn(), app.GetName()) {
			start = append(start, app.GetName())
		}
	}
	about := "The apps this skill is on in."
	if !s.GetEnabled() {
		about = "This skill is off everywhere. These are the apps it is on in once you turn it on."
	}
	return kit.Ask(kit.AskProps[[]string]{Title: "Apps for " + kit.Plain(s.GetName()), About: about, Yes: "Save", Start: start, Shut: p.shut,
		Fields: func(v state.Binding[[]string]) element.Node {
			return component.MultiSelect(component.MultiSelectProps[string]{Choices: component.Choices[string]{Options: options},
				Field: component.Field[[]string]{Props: component.Props{Label: "On in", AutoFocus: true, MaxHeight: 8}, Value: v}})
		},
		Send: func(ctx context.Context, picked []string) error {
			var moved []turning
			for _, o := range options {
				if on := slices.Contains(picked, o.Value); on != slices.Contains(start, o.Value) {
					moved = append(moved, turning{s.GetName(), on, o.Value})
				}
			}
			if len(moved) == 0 {
				return nil
			}
			return save.Submit(ctx, &moved)
		}})
})

// trust lists the project folders whose skills load, and takes another one.
var trust = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	set := link.Do(c, link.Act[trusting]{Name: "Trust a project", Inline: true, Done: func(trusting, link.Outcome) { p.again() }, Ask: trusting.question,
		Call: func(ctx context.Context, conn link.Conn, t trusting) (link.Outcome, error) {
			done, err := skillsv1connect.NewSkillsServiceClient(conn).Trust(ctx, &skillsv1.TrustRequest{Scope: p.scope(), Path: t.path, Untrust: t.untrust})
			out := link.Judge(done.GetOk(), kit.Plain(done.GetSaid()), "")
			if done.GetOk() && !done.GetChanged() {
				out.Tone = link.Note
			}
			return out, err
		}})
	start := ""
	if !p.all.GetProjectTrusted() {
		start = p.all.GetProject()
	}
	path, write := state.UseState(c, start)
	send := func() {
		if at := strings.TrimSpace(path); at != "" {
			set.Run(trusting{path: at})
		}
	}
	yes := ui.Can("Trust it", "", send)
	yes.Busy, yes.Disabled = set.Pending(), strings.TrimSpace(path) == ""
	rows := make([]element.Node, len(p.all.GetTrusted()))
	for i, at := range p.all.GetTrusted() {
		rows[i] = component.Row(component.Props{Key: at, Gap: 1}, ui.Mark(ui.Good), component.Text(kit.Plain(at), style.Style{FlexGrow: 1, FlexBasis: style.Zero, TextWrap: style.WrapChar}),
			ui.Button(ui.Do("Stop trusting", "", set, trusting{at, true}), false))
	}
	if len(rows) == 0 {
		rows = []element.Node{ui.Quiet("No project is trusted yet.")}
	}
	return ui.Dialog(component.DialogProps{Title: "Skills of projects", Width: style.Clamp(40, style.Full-4, 96), Open: state.Bind(true, func(bool) { p.shut() })},
		component.Col(component.Props{Gap: 1},
			ui.Quiet("A project can bring skills in its .icebath/skills and .agents/skills folders. They load in sessions there once you trust the project.", ui.Prose),
			component.Input(component.InputProps{Label: "Project folder on the server's computer", AutoFocus: true, Value: state.Bind(path, write), OnSubmit: func(string) { send() }}),
			ui.Buttons(true, yes), ui.Outcome(set), kit.Section("Trusted", rows...)))
})

type trusting struct {
	path    string
	untrust bool
}

func (t trusting) question() *link.Question {
	if t.untrust {
		return nil
	}
	return &link.Question{Title: "Trust the skills of this project?", Text: "The agent follows what the skills in " + kit.Plain(t.path) + " say, also those that someone adds to the project later.", Yes: "Trust them", Danger: true}
}
