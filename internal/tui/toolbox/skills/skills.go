// Package skills is the Skills page of the Toolbox: every skill the agent can load, the changes to skills that wait for the person, where
// skills come from, and the upkeep of the ones the agent wrote.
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
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "skills", Title: "Skills", Aliases: []string{"upkeep", "curator", "design packs", "install a skill"},
		Targets: []string{"curator", "design"},
		Areas:   []string{"skills", "curator", "auxiliary.curator"},
		View:    func(v shell.Visit) element.Node { return view(v) }}
}

// The tabs besides the settings.
const (
	main   = "main"
	upkeep = "upkeep"
)

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at := kit.UseTabs(c, v, main, func(v shell.Visit) string {
		switch v.Target {
		case "curator":
			return upkeep
		case "design":
			return settingsform.ID // Each pack is turned on by a setting.
		}
		return main
	})
	return ui.Parts("Skills", at,
		ui.Part{ID: main, Label: "Skills", Content: kit.Tab(main, library(v))},
		ui.Part{ID: upkeep, Label: "Upkeep", Content: kit.Tab(upkeep, tending())},
		settingsform.Part("skills", v))
})

// item is a row of the list: a change that waits for the person, or a skill.
type item struct {
	write *skillsv1.Waiting
	skill *skillsv1.Skill
}

// waitingMark starts the key of a change that waits. No skill has a name with a colon and a space in it.
const waitingMark = "waiting: "

func (i item) key() string {
	if i.write != nil {
		return waitingMark + i.write.GetId()
	}
	return i.skill.GetName()
}

func (i item) group() string {
	if i.write != nil {
		return "Waiting for you"
	}
	return kit.Plain(i.skill.GetCategoryTitle())
}

// open is which dialog of the page is open, and what it is about: a skill, a change or a folder.
type open struct{ dialog, name string }

// library lists the changes that wait and then every skill by category.
var library = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words, nav, folder := link.Words(c), state.Use(c, shell.Current), kit.UseFolder(c)
	scope := &skillsv1.Scope{Directory: folder}
	dialog, show := state.UseState(c, open{})
	shut := func() { show(open{}) }
	checks, setChecks := state.UseState(c, map[string]string{})

	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*skillsv1.ListResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).List(ctx, &skillsv1.ListRequest{Scope: &skillsv1.Scope{Directory: folder}, Surface: icebath.KindTUI})
	}, folder).On(c, "skills")
	held := link.Load(c, func(ctx context.Context, conn link.Conn) (*skillsv1.WaitingResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).Waiting(ctx, &skillsv1.WaitingRequest{Scope: &skillsv1.Scope{Directory: folder}})
	}, folder).On(c, "skills", link.TopicSessions)
	state.UseInterval(c, waitingEvery, held.Reload) // The server tells no one that a change came to wait.
	again := func() { listed.Reload(); held.Reload() }

	toggle := link.Do(c, link.Act[turning]{Name: "Turn a skill on or off", Done: func(turning, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
			return t.send(ctx, conn, scope)
		}})
	uninstall := link.Do(c, link.Act[string]{Name: "Uninstall", Done: func(string, link.Outcome) { listed.Reload() },
		Ask: func(name string) *link.Question {
			return &link.Question{Title: "Uninstall " + kit.Plain(name) + "?", Text: "The server deletes the skill's folder. You can install it again from where it came.", Yes: "Uninstall", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			done, err := skillsv1connect.NewSkillsServiceClient(conn).Uninstall(ctx, &skillsv1.UninstallRequest{Scope: scope, Name: name})
			return link.Judge(done.GetOk(), kit.Plain(done.GetMessage()), ""), err
		}})
	reset := link.Do(c, link.Act[resetting]{Name: "Reset a skill", Done: func(resetting, link.Outcome) { listed.Reload() }, Ask: resetting.question,
		Call: func(ctx context.Context, conn link.Conn, r resetting) (link.Outcome, error) {
			done, err := skillsv1connect.NewSkillsServiceClient(conn).Reset(ctx, &skillsv1.ResetRequest{Scope: scope, Name: r.name, Restore: r.restore})
			return synced(link.Did(kit.Plain(done.GetMessage())), done.GetSynced()), err
		}})
	leave := link.Do(c, link.Act[string]{Name: "Stop using a folder", Done: func(string, link.Outcome) { listed.Reload() }, Ask: leaving, Call: leaveFolder})
	check := link.Do(c, link.Act[struct{}]{Name: "Check for updates",
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := skillsv1connect.NewSkillsServiceClient(conn).Check(ctx, &skillsv1.CheckRequest{Scope: scope})
			if err != nil {
				return link.Outcome{}, err
			}
			found := map[string]string{}
			for _, s := range done.GetSkills() {
				found[s.GetName()] = s.GetStatus()
			}
			setChecks(found)
			return checked(done.GetSkills()), nil
		}})
	reload := link.Do(c, link.Act[struct{}]{Name: "Reload skills", Done: func(struct{}, link.Outcome) { again() },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := skillsv1connect.NewSkillsServiceClient(conn).Reload(ctx, &skillsv1.ReloadRequest{Scope: scope})
			out := link.Did(words.N(int(done.GetTotal()), "%s skill command is ready.", "%s skill commands are ready.", words.Number(done.GetTotal())))
			out.Detail = strings.TrimSpace(commandNames("Added: ", done.GetAdded()) + "\n" + commandNames("Removed: ", done.GetRemoved()))
			return out, err
		}})
	repair := link.Do(c, link.Act[bool]{Name: "Repair official skills", Done: func(bool, link.Outcome) { listed.Reload() },
		Ask: func(restore bool) *link.Question {
			if !restore {
				return nil
			}
			return &link.Question{Title: "Put the official copies back?", Text: "Your copies of official optional skills are replaced with the official ones. A copy that differs moves to a backup folder first.", Yes: "Put them back", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, restore bool) (link.Outcome, error) {
			done, err := skillsv1connect.NewSkillsServiceClient(conn).Repair(ctx, &skillsv1.RepairRequest{Scope: scope, Restore: restore})
			return repaired(done), err
		}})
	seeding := link.Do(c, link.Act[seeds]{Name: "Built-in skills", Done: func(seeds, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, s seeds) (link.Outcome, error) {
			return s.send(ctx, conn, scope)
		}})

	all, ready := listed.Value()
	writes, _ := held.Value()
	aim := kit.UseAim(c, v, ready, func(said string) (string, string) {
		for _, s := range all.GetSkills() { // The words are a command's, such as "show pdf", or where a new skill came from.
			if slices.Contains(strings.FieldsFunc(said, func(r rune) bool { return r == ' ' || r == '/' }), s.GetName()) {
				return s.GetName(), kit.Plain(s.GetName())
			}
		}
		return "", ""
	})
	page := []ui.Command{
		ui.Can("Install", "i", func() { show(open{dialog: "install"}) }),
		ui.Do("Check for updates", "v", check, struct{}{}),
		ui.Can("More", "m", func() { show(open{dialog: "more"}) }),
		ui.UseInBrowser(c, "Search and publish", "w", "skills", ""),
	}
	ui.UseCommands(c, page...) // The buttons on top show before the list arrived, so their keys work then too.
	to := func(name string) func() { return func() { show(open{dialog: name}) } }
	list := ui.Show(listed, func(all *skillsv1.ListResponse) element.Node {
		return ui.Browse(ui.Browser[item]{Label: "Skills", Items: items(all, writes.GetWrites()), Key: item.key, Group: item.group,
			Commands: func(i item) []ui.Command {
				if i.write != nil {
					return []ui.Command{ui.Can("Read and decide", "", func() { show(open{"write", i.write.GetId()}) })}
				}
				return skillDesk{toggle: toggle, uninstall: uninstall, reset: reset, leave: leave, checks: checks, use: nav.Say,
					show: func(dialog string) { show(open{dialog, i.skill.GetName()}) }}.commands(i.skill)
			},
			Row: func(i item) ui.Row { return row(i, checks) },
			Text: func(i item) string {
				return i.skill.GetCommand() + " " + origins[i.skill.GetSource()] + " " + i.group()
			},
			Detail: func(i item) element.Node { return detail(detailProps{i, all.GetSurfaces(), folder}).Key(i.key()) },
			Empty:  ui.Empty("No skills", "A skill is a set of instructions the agent loads for one kind of task.", page[0])})
	})
	var shown element.Node
	switch dialog.dialog {
	case "more":
		shown = kit.Menu("Skills", shut, choices(all, menuDesk{updateAll: to("update"), scan: to("audit"), trust: to("trust"),
			reload: func() { reload.Run(struct{}{}) }, record: func() { repair.Run(false) }, restore: func() { repair.Run(true) }, seed: seeding.Run})...)
	case "":
	default:
		shown = dialogs(dialogProps{open: dialog, all: all, writes: writes.GetWrites(), folder: folder, shut: shut, again: again, made: func(name string) { again(); aim(name) }})
	}
	return element.Fragment(ui.Page([]element.Node{ui.Buttons(false, page...), standing(all)}, broken("The changes that wait could not be read. ", held), list), shown)
})

// broken says that something beside the list could not be read, so its absence never passes for none.
func broken[T any](what string, d link.Data[T]) element.Node {
	if d.Err() == nil {
		return nil
	}
	return component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, ui.Status(ui.Failed, what+link.Sentence(d.Err())), ui.Button(ui.Can("Try again", "", d.Reload), false))
}

// standing says what keeps skills away here, which is worth a line only when something does.
func standing(all *skillsv1.ListResponse) element.Node {
	switch {
	case all.GetProject() != "" && !all.GetProjectTrusted() && all.GetProjectSkills() > 0:
		return ui.Status(ui.Attention, "This project has skills you do not trust yet. See More.")
	case all.GetRemote() != "":
		return ui.Quiet("Commands run on " + kit.Plain(all.GetRemote()))
	case all.GetOptedOut():
		return ui.Quiet("Built-in skills are not added")
	}
	return nil
}

// items puts what waits first, then the skills in the order of the server's categories.
func items(all *skillsv1.ListResponse, writes []*skillsv1.Waiting) []item {
	order := map[string]int{}
	for i, category := range all.GetCategories() {
		order[category.GetName()] = i
	}
	skills := slices.SortedStableFunc(slices.Values(all.GetSkills()), func(a, b *skillsv1.Skill) int {
		return cmp.Or(cmp.Compare(order[a.GetCategory()], order[b.GetCategory()]), strings.Compare(a.GetName(), b.GetName()))
	})
	rows := make([]item, 0, len(writes)+len(skills))
	for _, write := range writes {
		rows = append(rows, item{write: write})
	}
	for _, skill := range skills {
		rows = append(rows, item{skill: skill})
	}
	return rows
}

func row(i item, checks map[string]string) ui.Row {
	if w := i.write; w != nil {
		return ui.Row{State: ui.Attention, Name: kit.Plain(cmp.Or(strings.Join(w.GetSkills(), ", "), w.GetAction())), About: kit.Plain(w.GetSummary()), Status: "Waits"}
	}
	s := i.skill
	r := ui.Row{State: ui.Good, Name: kit.Plain(s.GetName()), About: kit.Plain(s.GetDescription()), Status: s.GetShown()}
	if !on(s) {
		r.State = ui.Off
	}
	if told, ok := statuses[checks[s.GetName()]]; ok {
		r.State, r.Status = told.state, told.word
	}
	return r
}

// on reports whether a skill is on in this window.
func on(s *skillsv1.Skill) bool {
	return s.GetEssential() || s.GetEnabled() && !slices.Contains(s.GetDisabledOn(), icebath.KindTUI)
}

// statuses are the answers of an update check that need the person, with the word for a row and what they mean.
var statuses = map[string]struct {
	state       ui.State
	tone        link.Tone
	word, means string
}{
	"update_available": {ui.Attention, link.Note, "Update", "an update is available"},
	"unavailable":      {ui.Attention, link.Warned, "Source gone", "its source did not answer or no longer has it"},
	"orphaned":         {ui.Failed, link.Broke, "Folder gone", "its folder is gone"},
	"invalid_install":  {ui.Failed, link.Broke, "Broken install", "its install record names a folder it may not use"},
}

// checked sums an update check up, with every skill that needs the person.
func checked(all []*skillsv1.UpdateCheck) link.Outcome {
	if len(all) == 0 {
		return link.Outcome{Tone: link.Note, Said: "No skill here came from a place that has updates."}
	}
	var lines []string
	tone := link.Good
	for _, s := range all {
		if told, ok := statuses[s.GetStatus()]; ok {
			lines, tone = append(lines, kit.Plain(s.GetName())+": "+told.means), max(tone, told.tone)
		}
	}
	if len(lines) == 0 {
		return link.Did("Every installed skill is up to date.")
	}
	return link.Outcome{Tone: tone, Said: "Not every installed skill is up to date.", Detail: strings.Join(lines, "\n")}
}

func commandNames(label string, all []*skillsv1.Command) string {
	if len(all) == 0 {
		return ""
	}
	names := make([]string, len(all))
	for i, k := range all {
		names[i] = "/" + kit.Plain(k.GetName())
	}
	return label + strings.Join(names, ", ")
}
