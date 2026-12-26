package views

import (
	"cmp"
	"context"
	"strings"
	"sync/atomic"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	skillsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// skillsTaskLines is how many lines a hub task keeps to show.
const skillsTaskLines = 600

// skillsEnd is how a hub task run ended.
type skillsEnd struct {
	// said is the sentence the run ended with, in the window's language, and good says the run did what it was asked
	said string
	good bool
	// staged are the installs that wait for the user to confirm them
	staged []*skillsv1.Pending
	// named is the install that waits for the user to give the skill a name
	named *skillsv1.Pending
	// forceable says the run failed, and running it again with force can get past what stopped it
	forceable bool
}

// skillsTaskProps describe a hub task dialog.
type skillsTaskProps struct {
	// title says what the task does, in the window's language
	title string
	// scope is the profile and the folder the task acts in
	scope *skillsv1.Scope
	// run runs the task once and gives each line the server tells to tell. name and force are what the user gave for a second run
	run func(ctx context.Context, conn core.Conn, tell func(*skillsv1.Line), name string, force bool) (skillsEnd, error)
	// done hears that the task changed the profile's skills
	done func()
	// close closes the dialog
	close func()
}

// skillsTry is one hub task run: its number, what the user gave for it, and whether it installs the staged skills.
type skillsTry struct {
	n      int
	name   string
	force  bool
	commit bool
}

// skillsTold is one line a hub task told, with its tone.
type skillsTold struct {
	text string
	tone skillsv1.Tone
}

// skillsTask runs a hub task, such as an install, an update or an import, and shows each line it tells in the tone the server gave
// it. When the task ends with skills waiting for the user, it asks the user what comes next: to install the scanned skills or drop
// them, to give the name a skill installs under, or to install anyway.
var skillsTask = m.Component(func(c *m.Ctx, p skillsTaskProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	win := m.UseWindowSize(c)
	told, setTold := m.UseUpdater(c, []skillsTold(nil))
	try, setTry := m.UseState(c, skillsTry{})
	running, setRunning := m.UseState(c, true)
	end, setEnd := m.UseState(c, skillsEnd{})
	problem, setProblem := m.UseState(c, "")
	name, setName := m.UseState(c, "")
	category, setCategory := m.UseState(c, "")
	settled := m.UseRef(c, new(atomic.Bool))

	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		tell := func(line *skillsv1.Line) {
			for _, part := range strings.Split(strings.TrimRight(line.GetText(), "\n"), "\n") {
				setTold(func(held []skillsTold) []skillsTold {
					next := append(append(make([]skillsTold, 0, len(held)+1), held...), skillsTold{text: kit.Clean(part), tone: line.GetTone()})
					return next[max(0, len(next)-skillsTaskLines):]
				})
			}
		}
		staged, into := end.staged, category
		go func() {
			conn, err := app.Conn()
			var ended skillsEnd
			if err == nil {
				if try.commit {
					ended, err = skillsCommit(ctx, conn, p.scope, staged, into, tell, w)
				} else {
					ended, err = p.run(ctx, conn, tell, try.name, try.force)
				}
			}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				setProblem(app.Say(err))
				setRunning(false)
				return
			}
			if len(ended.staged) == 1 {
				setCategory(ended.staged[0].GetCategory())
			}
			settled.Current.Store(len(ended.staged) == 0)
			setEnd(ended)
			setRunning(false)
			if ended.good && p.done != nil {
				p.done()
			}
		}()
		return cancel
	}, try.n)

	// leave closes the dialog, and drops the scanned installs the user did not confirm, which would wait on the server otherwise.
	leave := func() {
		if !settled.Current.Swap(true) && len(end.staged) > 0 {
			staged := end.staged
			go func() {
				conn, err := app.Conn()
				if err != nil {
					app.Fail(w.T("Skills"), err)
					return
				}
				client := skillsv1connect.NewSkillsServiceClient(conn)
				for _, pending := range staged {
					if _, err := client.Discard(app.Context(), &skillsv1.DiscardRequest{Scope: p.scope, Id: pending.GetId()}); err != nil {
						app.Fail(w.T("Skills"), err)
					}
				}
			}()
		}
		p.close()
	}
	again := func(next skillsTry) {
		next.n = try.n + 1
		setProblem("")
		setRunning(true)
		setTry(next)
	}

	button := func(id, label string, variant m.ButtonVariant, role m.ColorRole, focus bool, click func()) m.Node {
		return m.Button(m.ButtonProps{ID: "skills-task-" + id, Label: label, Variant: variant, Role: role, Compact: true, AutoFocus: focus,
			OnClick: click})
	}
	row := func(nodes ...m.Node) m.Node {
		return m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)}, nodes...)
	}
	say := func(text string, ink m.Color) m.Node {
		return m.Text(text, m.NewStyle().FGColor(ink).WrapMode(m.WrapWord).Flex(1).MinW(0))
	}
	var foot m.Node
	switch {
	case running:
		foot = row(m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Working")}), m.Spacer(),
			button("stop", w.T("Stop"), m.ButtonFlat, m.RoleDanger, false, leave))
	case problem != "":
		foot = row(say(problem, th.Error), button("close", w.T("Close"), m.ButtonSolid, m.RoleDefault, true, leave))
	case len(end.staged) > 0:
		text := w.T("The scan is done. Install the skill?")
		if len(end.staged) > 1 {
			text = w.N(len(end.staged), "%d skill waits for you to confirm it.", "%d skills wait for you to confirm them.", len(end.staged))
		}
		nodes := []m.Node{say(text, th.FG)}
		if first := end.staged[0]; len(end.staged) == 1 && first.GetAskCategory() && len(first.GetCategories()) > 0 {
			choices := []m.Choice[string]{{Label: w.T("No category"), Value: ""}}
			for _, option := range first.GetCategories() {
				choices = append(choices, m.Choice[string]{Label: option, Value: option})
			}
			nodes = append(nodes, m.Select(m.SelectProps[string]{ID: "skills-task-category", Options: choices, Value: &category, Compact: true,
				Placeholder: w.T("Category"), OnChange: setCategory}))
		}
		nodes = append(nodes,
			button("discard", w.T("Discard"), m.ButtonFlat, m.RoleDanger, false, leave),
			button("install", w.T("Install"), m.ButtonSolid, m.RolePrimary, true, func() {
				settled.Current.Store(true)
				again(skillsTry{commit: true})
			}))
		foot = row(nodes...)
	case end.named != nil:
		install := func() {
			if strings.TrimSpace(name) != "" {
				again(skillsTry{name: strings.TrimSpace(name), force: try.force})
			}
		}
		foot = m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, m.Text(end.said, m.NewStyle().FGColor(th.FG).WrapMode(m.WrapWord)), row(
			m.Input(m.InputProps{ID: "skills-task-name", AutoFocus: true, Value: &name, Placeholder: w.T("Name for the skill"),
				OnChange: setName, OnSubmit: func(string) { install() }, Style: m.NewStyle().Flex(1).MinW(0)}),
			button("close", w.T("Close"), m.ButtonFlat, m.RoleDefault, false, leave),
			button("named", w.T("Install"), m.ButtonSolid, m.RolePrimary, false, install)))
	case end.forceable:
		foot = row(say(end.said, th.Warning),
			button("close", w.T("Close"), m.ButtonFlat, m.RoleDefault, true, leave),
			button("force", w.T("Install anyway"), m.ButtonSolid, m.RoleDanger, false, func() { again(skillsTry{name: try.name, force: true}) }))
	default:
		ink := th.Success
		if !end.good {
			ink = th.Error
		}
		foot = row(say(cmp.Or(end.said, w.As("state", "Done")), ink), button("close", w.T("Close"), m.ButtonSolid, m.RoleDefault, true, leave))
	}

	lines := make([]string, len(told))
	for n, line := range told {
		lines[n] = line.text
	}
	highlight := func(at int, text string) []m.StyleRange {
		if at < 0 || at >= len(told) || text == "" {
			return nil
		}
		style, ok := skillsToneStyle(th, told[at].tone)
		if !ok {
			return nil
		}
		return []m.StyleRange{{Start: 0, End: len(text), Style: style}}
	}
	return m.Dialog(m.DialogProps{Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 100), OnClose: leave, HideClose: true, Footer: foot},
		m.Stream(m.StreamProps{ID: "skills-task-lines", Lines: lines, SoftWrap: true, Highlights: highlight,
			Style: m.NewStyle().WPct(100).H(max(4, min(len(lines)+1, win.H-14)))}))
})

// skillsToneStyle returns how a hub line of a tone looks, and false when the line is plain.
func skillsToneStyle(th m.Theme, tone skillsv1.Tone) (m.Style, bool) {
	switch tone {
	case skillsv1.Tone_TONE_HEADING:
		return m.NewStyle().Bold().FGColor(th.FGHighlight), true
	case skillsv1.Tone_TONE_DETAIL:
		return m.NewStyle().FGColor(th.FGSecondary), true
	case skillsv1.Tone_TONE_GOOD:
		return m.NewStyle().FGColor(th.Success), true
	case skillsv1.Tone_TONE_WARN:
		return m.NewStyle().FGColor(th.Warning), true
	case skillsv1.Tone_TONE_BAD:
		return m.NewStyle().FGColor(th.Error), true
	case skillsv1.Tone_TONE_NOTE:
		return m.NewStyle().FGColor(th.Primary), true
	}
	return m.Style{}, false
}

// skillsCommit installs the scanned installs, each into category when one install waits and category is set, and into the category it
// was scanned for otherwise.
func skillsCommit(ctx context.Context, conn core.Conn, scope *skillsv1.Scope, staged []*skillsv1.Pending, category string,
	tell func(*skillsv1.Line), w *lang.Language) (skillsEnd, error) {
	client := skillsv1connect.NewSkillsServiceClient(conn)
	installed := 0
	for _, pending := range staged {
		into := ""
		if len(staged) == 1 {
			into = category
		}
		stream, err := client.Commit(ctx, &skillsv1.CommitRequest{Scope: scope, Id: pending.GetId(), Category: into})
		if err != nil {
			return skillsEnd{}, err
		}
		last, err := skillsReceive(stream.Receive, tell, skillsCut(w))
		_ = stream.Close()
		if err != nil {
			return skillsEnd{}, err
		}
		if last.GetOutcome() == skillsv1.Outcome_OUTCOME_INSTALLED {
			installed++
		}
	}
	if installed < len(staged) {
		return skillsEnd{good: installed > 0, said: w.T("Installed %d of %d skills. The lines above say why the rest were not.",
			installed, len(staged))}, nil
	}
	return skillsEnd{good: true, said: w.N(installed, "Installed the skill. New sessions load it.", "Installed %d skills. New sessions load them.",
		installed)}, nil
}

// skillsStage returns what a task runs to scan a hub skill and install it, or keep it for the user to confirm.
func skillsStage(w *lang.Language, scope *skillsv1.Scope, request *skillsv1.StageRequest) func(context.Context, core.Conn,
	func(*skillsv1.Line), string, bool) (skillsEnd, error) {
	return func(ctx context.Context, conn core.Conn, tell func(*skillsv1.Line), name string, force bool) (skillsEnd, error) {
		asked := &skillsv1.StageRequest{Scope: scope, Identifier: request.GetIdentifier(), Category: request.GetCategory(),
			Name: cmp.Or(name, request.GetName()), Force: force || request.GetForce(), Source: request.GetSource(),
			Reinstall: request.GetReinstall()}
		stream, err := skillsv1connect.NewSkillsServiceClient(conn).Stage(ctx, asked)
		if err != nil {
			return skillsEnd{}, err
		}
		defer stream.Close()
		last, err := skillsReceive(stream.Receive, tell, skillsCut(w))
		if err != nil {
			return skillsEnd{}, err
		}
		switch last.GetOutcome() {
		case skillsv1.Outcome_OUTCOME_INSTALLED:
			return skillsEnd{good: true, said: w.T("Installed the skill. New sessions load it.")}, nil
		case skillsv1.Outcome_OUTCOME_STAGED:
			return skillsEnd{staged: []*skillsv1.Pending{last.GetPending()}}, nil
		case skillsv1.Outcome_OUTCOME_NEEDS_NAME:
			return skillsEnd{named: last.GetPending(), said: w.T("The skill at this address has no usable name. Give it a name and install it again.")}, nil
		case skillsv1.Outcome_OUTCOME_FAILED:
			return skillsEnd{forceable: last.GetForceable() && !asked.GetForce(),
				said: w.T("The skill was not installed. The lines above say why.")}, nil
		}
		return skillsEnd{good: true, said: w.T("Nothing changed. The lines above say why.")}, nil
	}
}

// skillsInstall shows the task that installs a hub skill.
func skillsInstall(nav kit.Nav, w *lang.Language, scope *skillsv1.Scope, request *skillsv1.StageRequest, done func()) {
	title := w.T("Install %s", request.GetIdentifier())
	if request.GetReinstall() {
		title = w.T("Reinstall %s", request.GetIdentifier())
	}
	nav.Ask(func(close func()) m.Node {
		return skillsTask(skillsTaskProps{title: title, scope: scope, run: skillsStage(w, scope, request), done: done, close: close})
	})
}
