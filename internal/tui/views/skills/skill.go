package skills

import (
	"context"
	"strings"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// pushedSkill is a skill's page on top of the list. It closes when the skill is removed.
var pushedSkill = component.New(func(c *state.Ctx, name string) element.Node {
	env := kit.Use(c)
	return skillPage(skillProps{name: name, tab: tabText, leave: func() { env.Back() }})
})

// skillProps are the props of skillPage.
type skillProps struct {
	name  string
	tab   string // Initial tab
	leave func() // Called after the skill is removed
}

// skillPage shows the version of a skill that the agent loads, with every available action.
var skillPage = component.New(func(c *state.Ctx, props skillProps) element.Node {
	env := kit.Use(c)
	listed := useSkills(c)
	shown := useAsk(c, func(ctx context.Context) (*skillsv1.ShowResponse, error) {
		return service(env).Show(ctx, &skillsv1.ShowRequest{Scope: scopeOf(env), Name: props.name, Surface: kit.Surface})
	}, props.name)
	if r, refused := icebath.RefusalOf(shown.Err); refused && r.Code == connect.CodeNotFound && !shown.Loaded {
		return kit.Empty(r.Message)
	}
	return kit.Load(shown, func(r *skillsv1.ShowResponse) element.Node {
		s := r.GetSkill()
		words, tone := standing(s)
		tabs := []kit.Tab{
			{ID: tabText, Label: kit.T("Instructions"), Content: skillText(r.GetContent())},
			{ID: tabDetails, Label: kit.T("Details"), Badge: count(len(r.GetFindings())), Content: skillDetails(r)},
		}
		if s.GetSource() == "builtin" {
			tabs = append(tabs, kit.Tab{ID: tabChanges, Label: kit.T("Edits"), Content: editsPage(s.GetName())})
		}
		return kit.Body(kit.BodyProps{Group: kit.T("This skill"),
			Actions: skillActions(env, s, listed.Value.GetSurfaces(), true, props.leave)},
			component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.Strong(s.GetName()), kit.Badge(words, tone), kit.Badge(sourceWords(s.GetSource()), style.Neutral),
				kit.Badge(marks(s), style.Warning)),
			kit.Tabs(props.tab, tabs...),
		)
	})
})

// skillText shows a skill's Markdown text without the fields at the start, which the details show.
func skillText(content string) element.Node {
	if rest, ok := strings.CutPrefix(content, "---\n"); ok {
		if _, body, ok := strings.Cut(rest, "\n---\n"); ok {
			content = body
		}
	}
	return scroll(component.Selectable(component.SelectableProps{},
		component.Markdown(component.MarkdownProps{Content: strings.TrimSpace(content)})))
}

// skillDetails shows a skill's source, usage, requirements and problems.
func skillDetails(r *skillsv1.ShowResponse) element.Node {
	s := r.GetSkill()
	command := s.GetCommandNote()
	if s.GetCommand() != "" {
		command = "/" + s.GetCommand()
	}
	trust, tone := trustWords(s.GetTrust())
	last := kit.T("Never")
	if s.GetLastActivity() != nil {
		last = kit.Ago(local(s.GetLastActivity()))
	}
	sets := make([]string, len(s.GetPythonSets()))
	for i, p := range s.GetPythonSets() {
		sets[i] = kit.T("%s: not installed", p.GetTitle())
		switch {
		case p.GetInstalled():
			sets[i] = kit.T("%s: installed", p.GetTitle())
		case p.GetUnsupported() != "":
			sets[i] = p.GetTitle() + ": " + p.GetUnsupported()
		}
	}
	var findings element.Node
	if len(r.GetFindings()) > 0 {
		lines := make([]element.Node, len(r.GetFindings()))
		for i, f := range r.GetFindings() {
			tone := style.Warning
			if f.GetSeverity() == "error" {
				tone = style.Danger
			}
			lines[i] = component.Row(component.Props{Key: kit.Number(i), Gap: 1},
				kit.Badge(kit.Humanize(f.GetSeverity()), tone), component.Text(f.GetMessage(), kit.Fill))
		}
		findings = kit.Section(kit.T("Suggestions for the text"), lines...)
	}
	return scroll(
		component.Text(s.GetDescription()),
		kit.Facts(
			kit.Fact{Label: kit.T("Not ready"), Value: notReady(r), Tone: style.Warning},
			kit.Fact{Label: kit.T("Turned off in"), Value: names(s.GetDisabledOn())},
			kit.Fact{Label: kit.T("Command"), Value: command},
			kit.Fact{Label: kit.T("Category"), Value: s.GetCategoryTitle()},
			kit.Fact{Label: kit.T("Trust"), Value: trust, Tone: tone},
			kit.Fact{Label: kit.T("Last used"), Value: last},
			kit.Fact{Label: kit.T("Used"), Value: kit.T("%s times, read %s times, changed %s times", kit.Number(s.GetUseCount()),
				kit.Number(s.GetViewCount()), kit.Number(s.GetPatchCount()))},
			kit.Fact{Label: kit.T("Tags"), Value: names(r.GetTags())},
			kit.Fact{Label: kit.T("Related skills"), Value: names(r.GetRelated())},
			kit.Fact{Label: kit.T("Python sets"), Value: strings.Join(sets, "\n")},
			kit.Fact{Label: kit.T("File"), Value: s.GetPath()},
			kit.Fact{Label: kit.T("Other files"), Value: strings.Join(r.GetFiles(), "\n")},
		),
		findings,
		blueprint(r),
	)
}

// notReady returns why a skill does not work, or an empty string if it works.
func notReady(r *skillsv1.ShowResponse) string {
	switch r.GetReadiness() {
	case "", "available":
		return r.GetSetupNote()
	case "unsupported":
		return kit.Or(r.GetSetupNote(), kit.T("It does not work on the server's computer."))
	}
	return kit.Or(r.GetSetupNote(), kit.T("It needs to be set up first."))
}

// blueprint shows the scheduled job that a skill declares, or an error if the job cannot be read.
func blueprint(r *skillsv1.ShowResponse) element.Node {
	b := r.GetBlueprint()
	switch {
	case r.GetBlueprintError() != "":
		return kit.Section(kit.T("Scheduled job"), kit.Banner(style.Danger, r.GetBlueprintError()))
	case b == nil:
		return nil
	}
	return kit.Section(kit.T("Scheduled job"), kit.Facts(
		kit.Fact{Label: kit.T("Schedule"), Value: b.GetSchedule()},
		kit.Fact{Label: kit.T("Delivers to"), Value: b.GetDeliver()},
		kit.Fact{Label: kit.T("Prompt"), Value: b.GetPrompt()},
		kit.Fact{Label: kit.T("Script only"), Value: yes(b.GetNoAgent())},
		kit.Fact{Label: kit.T("Model"), Value: b.GetModel()},
		kit.Fact{Label: kit.T("Provider"), Value: b.GetProvider()},
		kit.Fact{Label: kit.T("Toolsets"), Value: names(b.GetToolsets())},
	))
}

// editsPage shows how the profile's copy of a built-in skill differs from the original.
var editsPage = component.New(func(c *state.Ctx, name string) element.Node {
	env := kit.Use(c)
	differs := useAsk(c, func(ctx context.Context) (*skillsv1.DiffResponse, error) {
		return service(env).Diff(ctx, &skillsv1.DiffRequest{Scope: scopeOf(env), Name: name})
	}, name)
	return kit.Load(differs, func(r *skillsv1.DiffResponse) element.Node {
		if len(r.GetFiles()) == 0 {
			return kit.Empty(kit.T("%s has not been edited.", name))
		}
		files := make([]file, len(r.GetFiles()))
		for i, f := range r.GetFiles() {
			files[i] = file{path: f.GetPath(), kind: f.GetStatus(), diff: f.GetDiff()}
		}
		return filesView(files)
	})
})

// diffPage shows the result for /skills diff: a waiting change if ref is its ID, or the edits to the built-in skill named ref.
var diffPage = component.New(func(c *state.Ctx, ref string) element.Node {
	env := kit.Use(c)
	waits := useAsk(c, func(ctx context.Context) (*skillsv1.WaitingResponse, error) {
		return service(env).Waiting(ctx, &skillsv1.WaitingRequest{Scope: scopeOf(env)})
	})
	if waits.Pending && !waits.Loaded {
		return kit.Loading("")
	}
	for _, w := range waits.Value.GetWrites() {
		if w.GetId() == ref {
			return waitingTab(ref)
		}
	}
	return editsPage(ref)
})
