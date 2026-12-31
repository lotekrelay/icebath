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
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// staging is a skill to fetch and scan.
type staging struct {
	from      string // An address, a registry's name for it, or a folder.
	name      string // For a skill that brings no name.
	reinstall bool   // It takes the place of the one that is installed.
	force     bool   // It is installed although the scan advises against it.
}

// installedWords is what an install that worked says.
const installedWords = "It is installed."

// staged is how far an install is.
type staged struct {
	log       []kit.Said
	outcome   skillsv1.Outcome
	pending   *skillsv1.Pending
	forceable bool
}

// install fetches a skill, shows what the scan says about it whole, and installs it once the person agreed.
var install = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	nav, tell := state.Use(c, shell.Current), kit.UseTell(c)
	settledID := state.UseRef(c, "") // The staged skill the server took, which leaving no longer discards.
	want, set := state.UseState(c, staging{})
	category, choose := state.UseState(c, "")

	fetch := link.Task(c, link.Job[staging, staged]{Name: "Fetch a skill", Inline: true, Done: func(s staging, out link.Outcome) {
		if out.Said != installedWords {
			return
		}
		p.made(s.from)
		if !s.force { // What the scan said against it stays on screen.
			tell("Install a skill", out)
			p.shut()
		}
	},
		Ask: func(s staging) *link.Question {
			if !s.force {
				return nil
			}
			return &link.Question{Title: "Install it despite the scan?", Text: "The scan found risky patterns, listed above. The agent follows what a skill says and runs its scripts.", Yes: "Install it anyway", Danger: true}
		},
		Run: link.Drain(func(ctx context.Context, conn link.Conn, s staging) (icebath.Stream[skillsv1.StageResponse], error) {
			return skillsv1connect.NewSkillsServiceClient(conn).Stage(ctx, &skillsv1.StageRequest{Scope: p.scope(), Identifier: s.from, Name: s.name, Reinstall: s.reinstall, Force: s.force})
		}, func(s staging, now staged, m *skillsv1.StageResponse) (staged, *link.Outcome) {
			now.log = heard(now.log, m.GetLine())
			if !m.GetDone() {
				return now, nil
			}
			now.outcome, now.pending, now.forceable = m.GetOutcome(), m.GetPending(), m.GetForceable()
			switch now.outcome {
			case skillsv1.Outcome_OUTCOME_STAGED, skillsv1.Outcome_OUTCOME_NEEDS_NAME:
				return now, &link.Outcome{}
			case skillsv1.Outcome_OUTCOME_INSTALLED:
				return now, &link.Outcome{Said: installedWords}
			case skillsv1.Outcome_OUTCOME_FAILED:
				return now, &link.Outcome{Tone: link.Broke, Said: cmp.Or(worst(now.log), "It was not installed.")}
			}
			return now, &link.Outcome{Tone: link.Note, Said: "Nothing changed."}
		})})
	now := fetch.State()
	name := now.pending.GetName()
	commit := link.Task(c, link.Job[string, []kit.Said]{Name: "Install a skill", Inline: true, Done: func(id string, out link.Outcome) {
		settledID.Current = id
		tell("Install a skill", out)
		p.shut()
		p.made(want.from)
	},
		Run: link.Drain(func(ctx context.Context, conn link.Conn, id string) (icebath.Stream[skillsv1.CommitResponse], error) {
			return skillsv1connect.NewSkillsServiceClient(conn).Commit(ctx, &skillsv1.CommitRequest{Scope: p.scope(), Id: id, Category: category})
		}, func(_ string, log []kit.Said, m *skillsv1.CommitResponse) ([]kit.Said, *link.Outcome) {
			log = heard(log, m.GetLine())
			switch {
			case !m.GetDone():
				return log, nil
			case m.GetOutcome() == skillsv1.Outcome_OUTCOME_INSTALLED:
				return log, &link.Outcome{Said: kit.Plain(name) + " is installed."}
			}
			return log, &link.Outcome{Tone: link.Broke, Said: cmp.Or(worst(log), "It was not installed.")}
		})})
	discard := link.Do(c, link.Act[string]{Name: "Discard a skill", Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		_, err := skillsv1connect.NewSkillsServiceClient(conn).Discard(ctx, &skillsv1.DiscardRequest{Scope: p.scope(), Id: id})
		return link.Outcome{Tone: link.Note, Said: "The skill was not installed. What was fetched is deleted."}, err
	}})
	share := link.Do(c, link.Act[string]{Name: "Use a folder", Done: func(string, link.Outcome) { p.again(); p.shut() },
		Call: func(ctx context.Context, conn link.Conn, folder string) (link.Outcome, error) {
			done, err := changeFolders(ctx, conn, func(held []string) []string {
				if slices.Contains(held, folder) {
					return held
				}
				return append(held, folder)
			})
			return link.Outcome{Said: "The skills in " + kit.Plain(folder) + " load now.", Detail: done.GetNote()}, err
		}})

	_, tried := fetch.Outcome()
	_, settled := commit.Outcome()
	waits := tried && now.outcome == skillsv1.Outcome_OUTCOME_STAGED && !settled && !commit.Pending()
	leave := state.UseRef(c, func() {})
	state.UseLayoutEffect(c, func() state.Cleanup {
		leave.Current = func() {
			fetch.Cancel()
			if waits && settledID.Current != now.pending.GetId() {
				discard.Run(now.pending.GetId())
			}
		}
		return nil
	}, state.OnCommit)
	state.UseEffect(c, func() state.Cleanup { return func() { leave.Current() } }, state.OnMount)

	start := func(s staging) {
		if s.from = strings.TrimSpace(s.from); s.from != "" {
			set(s)
			fetch.Run(s)
		}
	}
	switch {
	case fetch.Pending() || commit.Pending():
		return telling(tellingProps{"What the install says", watched(fetch, commit), nil, "Fetching and scanning"})
	case waits:
		var where element.Node
		if now.pending.GetAskCategory() && len(now.pending.GetCategories()) > 0 {
			options := []component.Choice[string]{kit.Option("", "None", "")}
			for _, name := range now.pending.GetCategories() {
				options = append(options, kit.Option(name, kit.Plain(name), ""))
			}
			where = kit.Choose("Category", "", state.Bind(category, choose), nil, options...)
		}
		id := now.pending.GetId()
		about := []string{id, now.pending.GetName()}
		for _, line := range now.log {
			about = append(about, line.Text)
		}
		// The keyboard is on the whole of it, so Enter answers nothing.
		return component.Col(component.Props{Gap: 1, MinHeight: style.Zero}, where, component.Col(component.Props{Gap: 1, MinHeight: style.Zero, Role: "group", Label: "What the scan says", Focusable: true, AutoFocus: true, TabIndex: -1}, shell.Judge(shell.Judged{About: strings.Join(about, "\x00"), Body: []element.Node{kit.Log(now.log)}, Grants: map[string]bool{"y": true},
			Commands: []ui.Command{ui.Do("Install "+kit.Plain(now.pending.GetName()), "y", commit, id), ui.Can("Do not install", "n", p.shut)}})))
	case tried && now.outcome == skillsv1.Outcome_OUTCOME_NEEDS_NAME:
		return naming(namingProps{address: now.pending.GetUrl(), send: func(name string) { start(staging{from: want.from, name: name, reinstall: want.reinstall}) }})
	case settled || tried:
		log := append(slices.Clip(now.log), commit.State()...)
		out, _ := fetch.Outcome()
		if settled {
			out, _ = commit.Outcome()
		}
		if out.Text() == "" { // The person did not agree in the end.
			out.Said = "It was not installed."
		}
		return ended(endedProps{log: log, out: out, folder: isFolder(want.from) && !now.forceable, commands: afterwards(want, now, out, settled, start, afterDesk{
			shut: p.shut, again: func() { fetch.Clear(); commit.Clear() }, share: share.Run, folders: func() { p.shut(); nav.Setting(folders) }})})
	}
	return sourceForm(sourceProps{from: want.from, send: func(from string) { start(staging{from: from}) }})
})

// afterDesk is what can be done once an install ended.
type afterDesk struct {
	shut, again, folders func()
	share                func(folder string)
}

// afterwards offers what helps after an install ended the way it did.
func afterwards(want staging, now staged, out link.Outcome, settled bool, start func(staging), d afterDesk) []ui.Command {
	var all []ui.Command
	switch {
	case now.forceable && now.outcome == skillsv1.Outcome_OUTCOME_UNSPECIFIED:
		all = append(all, ui.Can("Install it over the one here", "o", func() { start(staging{from: want.from, name: want.name, reinstall: true}) }))
	case now.forceable:
		all = append(all, ui.Can("Install it anyway", "o", func() {
			start(staging{from: want.from, name: want.name, reinstall: want.reinstall, force: true})
		}))
	case isFolder(want.from):
		all = append(all, ui.Can("Use the folder where it is", "o", func() { d.share(want.from) }), ui.Can("All shared folders", "g", d.folders))
	}
	if !out.OK() || !settled {
		all = append(all, ui.Can("Try another", "b", d.again))
	}
	return append(all, ui.Can("Close", "x", d.shut))
}

// isFolder reports whether the person typed a path of the server's computer.
func isFolder(from string) bool {
	return strings.HasPrefix(from, "/") || strings.HasPrefix(from, "~") || strings.HasPrefix(from, `\\`) || len(from) > 2 && from[1] == ':' && (from[2] == '\\' || from[2] == '/')
}

// watched is the fetch and then the install as one piece of work to look at.
func watched(fetch link.Doing[staging, staged], commit link.Doing[string, []kit.Said]) work {
	return work{log: append(slices.Clip(fetch.State().log), commit.State()...), stop: fetch.Cancel, still: fetch.Pending()}
}

type sourceProps struct {
	from string
	send func(string)
}

var sourceForm = component.New(func(c *state.Ctx, p sourceProps) element.Node {
	from, write := state.UseState(c, p.from)
	send := ui.Can("Fetch and scan", "", func() { p.send(from) })
	send.Disabled = strings.TrimSpace(from) == ""
	return component.Col(component.Props{Gap: 1},
		ui.Quiet("The server fetches the skill and scans it. You read what the scan says before anything is installed.", ui.Prose),
		component.Input(component.InputProps{Label: "Where it is", AutoFocus: true, Hint: "The address of a SKILL.md, owner/repository/path on GitHub, a name in a registry, or a folder on the server's computer.",
			Value: state.Bind(from, write), OnSubmit: p.send}),
		ui.Buttons(true, send), ui.InBrowser("Search the registries", "alt+s", "skills", ""))
})

type namingProps struct {
	address string
	send    func(string)
}

var naming = component.New(func(c *state.Ctx, p namingProps) element.Node {
	name, write := state.UseState(c, "")
	send := ui.Can("Go on", "", func() { p.send(name) })
	send.Disabled = strings.TrimSpace(name) == ""
	return component.Col(component.Props{Gap: 1}, ui.Status(ui.Attention, "The skill at "+kit.Plain(p.address)+" has no name of its own."),
		component.Input(component.InputProps{Label: "Name", AutoFocus: true, Hint: "Lowercase letters, digits, dashes and underscores.", Value: state.Bind(name, write), OnSubmit: p.send}), ui.Buttons(true, send))
})

type endedProps struct {
	log      []kit.Said
	out      link.Outcome
	folder   bool // It can be used where it is.
	commands []ui.Command
}

// ended shows how an install went, with all it said.
var ended = component.New(func(c *state.Ctx, p endedProps) element.Node {
	ui.UseCommands(c, p.commands...)
	said := p.out.Text()
	if !p.out.OK() && said == worst(p.log) { // The log above ends with the reason.
		said = "It was not installed."
	}
	var use element.Node
	if p.folder {
		use = ui.Quiet("The skills in the folder can load where they are. They are not scanned then, and a change to a file there counts at once.", ui.Prose)
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		component.ScrollView(component.ScrollViewProps{Label: "What the install said", AutoFocus: true, FollowEnd: true, Style: ui.Fill}, kit.Log(p.log)),
		ui.Status(ui.StateOf(p.out.Tone), said), use, ui.Buttons(false, p.commands...))
})
