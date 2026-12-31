package skills

import (
	"cmp"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"go.yaml.in/yaml/v3"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// waitingEvery is how often the changes that wait are read again.
const waitingEvery = 10 * time.Second

// turning turns a skill on or off, in one app or everywhere.
type turning struct {
	name string
	on   bool
	app  string // Empty for everywhere.
}

func (t turning) send(ctx context.Context, conn link.Conn, scope *skillsv1.Scope) (link.Outcome, error) {
	done, err := skillsv1connect.NewSkillsServiceClient(conn).Toggle(ctx, &skillsv1.ToggleRequest{Scope: scope, Names: []string{t.name}, Enabled: t.on, Surface: t.app})
	out := link.Did(kit.Plain(done.GetSaid()))
	if len(done.GetChanged()) == 0 {
		out.Tone = link.Note
	}
	return out, err
}

// resetting puts a built-in skill the person changed back under the server's care.
type resetting struct {
	name    string
	restore bool // The shipped copy takes the place of the person's.
}

func (r resetting) question() *link.Question {
	if !r.restore {
		return nil
	}
	return &link.Question{Title: "Put the built-in " + kit.Plain(r.name) + " back?", Text: "Your changes to it are lost. Read what you changed first if you want to keep any of it.", Yes: "Put it back", Danger: true}
}

// synced adds what a sync of the built-in skills could not do to an outcome.
func synced(out link.Outcome, s *skillsv1.Synced) link.Outcome {
	if problems := s.GetProblems(); len(problems) > 0 {
		out.Tone, out.Detail = link.Warned, strings.TrimSpace(out.Detail+"\n"+strings.Join(kit.Plains(problems), "\n"))
	}
	return out
}

func repaired(r *skillsv1.RepairResponse) link.Outcome {
	var lines []string
	add := func(label string, names []string) {
		if len(names) > 0 {
			lines = append(lines, kit.Plain(label+strings.Join(names, ", ")))
		}
	}
	add("Put back: ", r.GetRestored())
	add("Recorded as installed: ", r.GetBackfilled())
	add("Moved to "+r.GetBackupDir()+": ", r.GetBackedUp())
	if len(lines) == 0 {
		return link.Outcome{Tone: link.Note, Said: "There was nothing to repair."}
	}
	return link.Outcome{Said: "The official skills are repaired.", Detail: strings.Join(lines, "\n")}
}

// folders is the setting with the folders whose skills load where they are. The server installs from addresses alone, so this is the way
// in for a folder on its computer.
const folders = "skills.external_dirs"

// changeFolders writes the list of folders anew. References to variables in it stay as they were written.
func changeFolders(ctx context.Context, conn link.Conn, change func([]string) []string) (*configv1.SetResponse, error) {
	settings := configv1connect.NewConfigServiceClient(conn)
	now, err := settings.Get(ctx, &configv1.GetRequest{Key: folders})
	if err != nil {
		return nil, err
	}
	var held []string
	if err := yaml.Unmarshal([]byte(now.GetSetting().GetValue()), &held); err != nil {
		return nil, link.Outcome{Tone: link.Broke, Said: "The setting " + folders + " holds no list of folders. Correct it in Settings first.", Err: err}
	}
	next, err := json.Marshal(append([]string{}, change(held)...))
	if err != nil {
		return nil, err
	}
	return settings.Set(ctx, &configv1.SetRequest{Key: folders, Value: string(next), Consented: link.Consented(ctx)})
}

// holds reports whether path lies in folder or is it.
func holds(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

func leaving(string) *link.Question {
	return &link.Question{Title: "Stop using this skill's folder?", Text: "The skills in it are no longer loaded. Nothing in the folder is deleted.", Yes: "Stop using it"}
}

// leaveFolder takes the folder that holds a skill's file out of the setting.
func leaveFolder(ctx context.Context, conn link.Conn, file string) (link.Outcome, error) {
	gone := ""
	done, err := changeFolders(ctx, conn, func(held []string) []string {
		return slices.DeleteFunc(held, func(folder string) bool {
			if gone != "" || !holds(folder, file) {
				return false
			}
			gone = folder
			return true
		})
	})
	switch {
	case err != nil:
		return link.Outcome{}, err
	case gone == "":
		return link.Outcome{Tone: link.Broke, Said: "No folder in the setting is written as the start of " + kit.Plain(file) + ".", Next: "Take the folder out in the Settings tab, under Folders."}, nil
	}
	return link.Outcome{Said: "The skills in " + kit.Plain(gone) + " are no longer loaded.", Detail: done.GetNote()}, nil
}

// skillDesk is what the commands of a skill work with.
type skillDesk struct {
	toggle    link.Doing[turning, struct{}]
	uninstall link.Doing[string, struct{}]
	reset     link.Doing[resetting, struct{}]
	leave     link.Doing[string, struct{}]
	checks    map[string]string
	show      func(dialog string)
	use       func(line string)
}

// commands is what can be done with a skill. An update that waits comes first, and turning it on or off otherwise.
func (d skillDesk) commands(s *skillsv1.Skill) []ui.Command {
	name, label := s.GetName(), "Turn off"
	if !s.GetEnabled() {
		label = "Turn on"
	}
	turn := ui.Do(label, "t", d.toggle, turning{name: name, on: !s.GetEnabled()})
	if s.GetEssential() {
		turn = ui.Can("Always on", "t", nil)
		turn.Disabled, turn.Description = true, "The agent needs this skill to work"
	}
	all := []ui.Command{turn}
	if !s.GetEssential() {
		all = append(all, ui.Can("Choose apps", "a", func() { d.show("apps") }))
	}
	if s.GetCommand() != "" && on(s) {
		all = append(all, ui.Can("Use in chat", "s", func() { d.use("/" + s.GetCommand() + " ") }))
	}
	switch s.GetSource() {
	case "hub":
		update := ui.Can("Update", "u", func() { d.show("update") })
		if d.checks[name] == "update_available" {
			all = append([]ui.Command{update}, all...)
		} else {
			all = append(all, update)
		}
		all = append(all, ui.Can("Scan", "n", func() { d.show("audit") }), ui.Do("Uninstall", "x", d.uninstall, name))
	case "external":
		all = append(all, ui.Do("Stop using its folder", "x", d.leave, s.GetPath()))
	}
	if s.GetModified() {
		all = append(all, ui.Can("What you changed", "d", func() { d.show("diff") }), ui.Do("Keep mine", "e", d.reset, resetting{name: name}),
			ui.Do("Put the built-in one back", "r", d.reset, resetting{name: name, restore: true}))
	}
	return all
}

type detailProps struct {
	item     item
	surfaces []*skillsv1.Surface
	folder   string
}

// detail shows a skill, or why a change waits.
func detail(p detailProps) *element.Element {
	if p.item.write != nil {
		return writeDetail(p.item.write)
	}
	return skillDetail(p)
}

// skillDetail shows what stands in a skill's way, the facts, and what it tells the agent.
var skillDetail = component.New(func(c *state.Ctx, p detailProps) element.Node {
	words, l := link.Words(c), state.Use(c, link.Current)
	s := p.item.skill
	shown := link.Load(c, func(ctx context.Context, conn link.Conn) (*skillsv1.ShowResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).Show(ctx, &skillsv1.ShowRequest{Scope: &skillsv1.Scope{Directory: p.folder}, Name: s.GetName(), Surface: icebath.KindTUI})
	}, s.GetName(), p.folder).On(c, "skills")
	return ui.Show(shown, func(r *skillsv1.ShowResponse) element.Node {
		var ready, findings element.Node
		switch {
		case r.GetReadiness() == "unsupported":
			ready = ui.Status(ui.Failed, kit.Plain(cmp.Or(r.GetSetupNote(), "This skill does not work on the server's computer.")))
		case r.GetSetupNote() != "":
			ready = ui.Status(ui.Attention, kit.Plain(r.GetSetupNote()))
		}
		var facts kit.Facts
		if s.GetCommand() != "" {
			facts.Add("Command", "/"+s.GetCommand())
		}
		facts.Mark(ui.Attention, "Command", s.GetCommandNote())
		facts.Mark(ui.Off, "Off in", strings.Join(appTitles(p.surfaces, s.GetDisabledOn()), ", "))
		from := cmp.Or(origins[s.GetSource()], s.GetSource())
		if s.GetSource() == "hub" {
			from += ", " + s.GetTrust() + " trust"
		}
		if s.GetModified() {
			from += ", changed by you"
		}
		facts.Add("Comes from", from)
		facts.Add("The agent", usage(words, s.GetUseCount(), s.GetViewCount(), s.GetPatchCount()), kit.At(words, s.GetLastActivity()))
		var kept []string
		for word, holds := range map[string]bool{"pinned": s.GetPinned(), "locked": s.GetLocked()} {
			if holds {
				kept = append(kept, word)
			}
		}
		slices.Sort(kept)
		facts.Add("Upkeep", strings.Join(append(kept, slices.DeleteFunc([]string{s.GetState()}, func(s string) bool { return s == "" })...), ", "))
		for _, set := range s.GetPythonSets() {
			switch {
			case set.GetUnsupported() != "":
				facts.Mark(ui.Failed, "Needs Python", set.GetTitle(), set.GetUnsupported())
			case !set.GetInstalled():
				facts.Mark(ui.Attention, "Needs Python", set.GetTitle(), "It is not installed yet.")
			default:
				facts.Mark(ui.Good, "Needs Python", set.GetTitle())
			}
		}
		facts.Add("Files", strings.Join(r.GetFiles(), ", "))
		facts.Add("Where", cmp.Or(r.GetDir(), s.GetPath()))
		facts.Add("Goes with", strings.Join(r.GetRelated(), ", "))
		facts.Add("Tags", strings.Join(r.GetTags(), ", "))
		facts.Add("Offers a schedule", r.GetBlueprint().GetSchedule(), r.GetBlueprint().GetPrompt())
		facts.Mark(ui.Failed, "Its schedule", r.GetBlueprintError())
		if all := r.GetFindings(); len(all) > 0 {
			lines := make([]kit.Said, len(all))
			for i, f := range all {
				lines[i] = kit.Said{Text: f.GetSeverity() + ": " + f.GetMessage()}
			}
			findings = kit.Section("Advice on how it is written", kit.Log(lines))
		}
		return kit.Stack(ready, component.Text(kit.Plain(s.GetDescription()), ui.Prose), ui.Sheet(facts...), findings,
			instructions(r.GetContent(), l))
	})
})

// instructions shows all a skill tells the agent: the settings it starts with as they are written, and its text.
func instructions(content string, l *link.Link) element.Node {
	var head element.Node
	if rest, ok := strings.CutPrefix(content, "---\n"); ok {
		if settings, body, found := strings.Cut(rest, "\n---\n"); found {
			head, content = component.CodeBlock(component.CodeBlockProps{Code: kit.Plain(settings), Language: "yaml", TextWrap: style.WrapWord}), body
		}
	}
	return kit.Section("What it tells the agent", kit.Stack(head, component.Markdown(component.MarkdownProps{Content: kit.Plain(content), WrapCode: true, OnLinkClick: l.Follow})))
}

// usage says how often the agent used, read and changed a skill, and leaves out what it never did.
func usage(words *lang.Language, used, read, changed int64) string {
	var parts []string
	for _, x := range []struct {
		did string
		n   int64
	}{{"used it", used}, {"read it", read}, {"changed it", changed}} {
		if x.n > 0 {
			parts = append(parts, x.did+" "+words.N(int(x.n), "%s time", "%s times", words.Number(x.n)))
		}
	}
	if len(parts) == 0 {
		return "Never used it"
	}
	return words.Capital(words.List(parts...))
}

// origins say where a skill comes from, by the server's word for it.
var origins = map[string]string{"builtin": "Built in", "hub": "Installed", "local": "This profile", "project": "This project", "create_dir": "The folder for new skills",
	"external": "A shared folder", "plugin": "An extension"}

func appTitles(surfaces []*skillsv1.Surface, names []string) []string {
	var titles []string
	for _, s := range surfaces {
		if slices.Contains(names, s.GetName()) {
			titles = append(titles, s.GetTitle())
		}
	}
	return titles
}
