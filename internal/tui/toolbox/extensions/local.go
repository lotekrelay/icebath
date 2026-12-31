package extensions

import (
	"cmp"
	"context"
	"slices"
	"strings"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1/extensionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// found is an extension of a project, or a folder in a project that was passed over.
type found struct {
	extension *extensionsv1.ProjectExtension
	refused   *extensionsv1.ProjectRefused
	elsewhere bool // It is in another project than the one looked at.
}

func (f found) key() string {
	return cmp.Or(f.extension.GetDir(), f.refused.GetDir())
}

func (f found) group() string {
	if f.elsewhere {
		return "Decided in other projects"
	}
	return "This project"
}

// waits reports whether the extension waits for the person's word.
func (f found) waits() bool {
	return f.extension.GetState() == "waiting" || f.extension.GetState() == "changed"
}

// change is a decision about an extension of a project.
type change struct {
	verb, folder, dir string
}

func (x change) send(ctx context.Context, conn link.Conn) (link.Outcome, error) {
	extensions := extensionsv1connect.NewExtensionServiceClient(conn)
	var err error
	said := ""
	switch x.verb {
	case "allow", "deny":
		_, err = extensions.AllowProject(ctx, &extensionsv1.ProjectExtensionRequest{Folder: x.folder, Dir: x.dir, On: x.verb == "allow"})
		said = map[string]string{"allow": "It is allowed as its files are now. A change to them asks again.", "deny": "It is not allowed. A change to its files asks again."}[x.verb]
	case "on", "off":
		_, err = extensions.TurnProject(ctx, &extensionsv1.TurnProjectRequest{Dir: x.dir, On: x.verb == "on"})
		said = "It is " + x.verb + "."
	case "forget":
		_, err = extensions.ForgetProject(ctx, &extensionsv1.ProjectExtensionRequest{Folder: x.folder, Dir: x.dir})
		said = "The decision is forgotten. The next session in the project asks again."
	}
	return link.Did(said), err
}

// local lists the extensions a project brings, those that wait for the person first, and what was decided in other projects.
var local = component.View(func(c *state.Ctx) element.Node {
	nav, start := state.Use(c, shell.Current), kit.UseFolder(c)
	chosen, choose := state.UseState(c, "")
	folder := cmp.Or(chosen, start)
	dialog, show := state.UseState(c, open{})
	shut := func() { show(open{}) }
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*extensionsv1.ProjectsResponse, error) {
		return extensionsv1connect.NewExtensionServiceClient(conn).Projects(ctx, &extensionsv1.ProjectsRequest{Folder: folder})
	}, folder).On(c, "extensions", link.TopicSessions)
	act := link.Do(c, link.Act[change]{Name: "Project extension", Done: func(change, link.Outcome) { now.Reload() },
		Call: func(ctx context.Context, conn link.Conn, x change) (link.Outcome, error) { return x.send(ctx, conn) }})

	look := ui.Can("Look in a folder", "f", func() { show(open{dialog: "folder"}) })
	page := []ui.Command{look, ui.UseInBrowser(c, "Their settings", "w", "extensions", "project")}
	ui.UseCommands(c, page...) // The buttons on top show before the list arrived, so their keys work then too.
	// The list of another folder takes the place of all that was here, so it gets the keyboard as it comes.
	here, looked := state.Use(c, ui.Here), state.UseRef(c, folder)
	state.UseEffect(c, func() state.Cleanup {
		if looked.Current != folder {
			looked.Current = folder
			here.Come()
		}
		return nil
	}, state.On(folder))
	list := ui.Show(now, func(r *extensionsv1.ProjectsResponse) element.Node {
		return ui.Browse(ui.Browser[found]{Label: "Project extensions", Items: founds(r), Key: found.key, Group: found.group, Row: foundRow, Detail: foundDetail,
			Commands: func(f found) []ui.Command {
				do := func(label, key, verb string) ui.Command {
					return ui.Do(label, key, act, change{verb, folder, f.extension.GetDir()})
				}
				switch {
				case f.extension == nil || f.extension.GetState() == "broken":
					return nil
				case f.waits():
					return []ui.Command{ui.Can("Read and decide", "", func() { show(open{"judge", f.extension.GetDir()}) })}
				case f.extension.GetState() == "on":
					return []ui.Command{do("Turn off", "t", "off"), do("Forget the decision", "x", "forget")}
				}
				return []ui.Command{do("Turn on", "t", "on"), do("Forget the decision", "x", "forget")}
			},
			Empty: ui.Empty("No project extensions", "A project can bring extensions in its .icebath/plugins folder. None is in "+cmp.Or(kit.Plain(folder), "a folder you named")+".", look)})
	})
	r, _ := now.Value()
	var off, shown element.Node
	if now.Phase() == link.Ready && !r.GetOn() {
		off = component.Row(component.Props{Gap: 2}, ui.Status(ui.Off, "Extensions of projects are turned off."), ui.Button(ui.Can("The setting", "", func() { nav.Setting("extensions.projects") }), false))
	}
	switch dialog.dialog {
	case "folder":
		shown = kit.Ask(kit.AskProps[string]{Title: "Look in a folder", Yes: "Look", Start: folder, Shut: shut,
			Fields: func(v state.Binding[string]) element.Node {
				return kit.Entry{Label: "Project folder on the server's computer", First: true, Needed: true}.In(v)
			},
			Send: func(_ context.Context, at string) error { choose(strings.TrimSpace(at)); return nil }})
	case "judge":
		if at := slices.IndexFunc(r.GetExtensions(), func(e *extensionsv1.ProjectExtension) bool { return e.GetDir() == dialog.name }); at >= 0 {
			shown = deciding(decidingProps{of: r.GetExtensions()[at], folder: folder, shut: shut, again: now.Reload})
		}
	}
	return element.Fragment(ui.Page([]element.Node{ui.Buttons(false, page...), ui.Quiet(kit.Plain(cmp.Or(r.GetRoot(), folder)), ui.Line)}, off, list), shown)
})

func founds(r *extensionsv1.ProjectsResponse) []found {
	var all []found
	for _, e := range r.GetExtensions() {
		all = append(all, found{extension: e})
	}
	for _, x := range r.GetRefused() {
		all = append(all, found{refused: x})
	}
	slices.SortStableFunc(all, func(a, b found) int {
		rank := func(f found) int {
			switch {
			case f.waits():
				return 0
			case f.refused != nil || f.extension.GetState() == "broken":
				return 1
			}
			return 2
		}
		return rank(a) - rank(b)
	})
	for _, e := range r.GetAgreed() {
		all = append(all, found{extension: e, elsewhere: true})
	}
	return all
}

func foundRow(f found) ui.Row {
	if f.refused != nil {
		return ui.Row{State: ui.Failed, Name: kit.Plain(f.refused.GetDir()), About: kit.Plain(f.refused.GetWhy()), Status: "Passed over"}
	}
	e := f.extension
	mark := map[string]ui.State{"on": ui.Good, "off": ui.Off, "waiting": ui.Attention, "changed": ui.Attention, "broken": ui.Failed}[e.GetState()]
	about := kit.Plain(cmp.Or(e.GetDescription(), e.GetRoot()))
	if mark != ui.Good && e.GetWhy() != "" {
		about = kit.Plain(e.GetWhy())
	}
	return ui.Row{State: mark, Name: kit.Plain(cmp.Or(e.GetTitle(), e.GetName())), About: about, Status: e.GetState()}
}

func foundDetail(f found) element.Node {
	if f.refused != nil {
		return ui.Status(ui.Failed, kit.Plain(f.refused.GetWhy()))
	}
	return kit.Stack(ui.Sheet(projectFacts(f.extension)...), reviewLines(f.extension))
}

func projectFacts(e *extensionsv1.ProjectExtension) []ui.Fact {
	var f kit.Facts
	f.Add("Why", e.GetWhy())
	f.Add("What it is", e.GetDescription())
	f.Add("Version", e.GetVersion())
	f.Add("Folder", e.GetDir())
	f.Add("Project", e.GetRoot())
	if e.GetReplaces() {
		f.Mark(ui.Attention, "Takes the place of", "Your own extension "+e.GetName(), "In sessions of this project only.")
	}
	if e.GetRunning() {
		f.Mark(ui.Good, "Runs", "Now")
	}
	for _, s := range e.GetSettings() {
		f.Add(s.GetTitle(), s.GetValue())
	}
	return f
}

func reviewLines(e *extensionsv1.ProjectExtension) element.Node {
	if len(e.GetReview()) == 0 {
		return nil
	}
	lines := make([]kit.Said, len(e.GetReview()))
	for i, line := range e.GetReview() {
		lines[i] = kit.Said{Text: line}
	}
	return kit.Section("What it may do", kit.Log(lines))
}

type decidingProps struct {
	of     *extensionsv1.ProjectExtension
	folder string
	shut   func()
	again  func()
}

// deciding shows all an extension of a project may do before it is allowed.
var deciding = component.New(func(c *state.Ctx, p decidingProps) element.Node {
	tell := kit.UseTell(c)
	act := link.Do(c, link.Act[change]{Name: "Project extension", Inline: true, Done: func(_ change, out link.Outcome) { p.again(); p.shut(); tell("Project extension", out) },
		Call: func(ctx context.Context, conn link.Conn, x change) (link.Outcome, error) { return x.send(ctx, conn) }})
	e := p.of
	// The keyboard is on the whole of it, so Enter answers nothing.
	return kit.Reading(cmp.Or(e.GetTitle(), e.GetName()), p.shut, component.Col(component.Props{Gap: 1, MinHeight: style.Zero, Role: "group", Label: "What it may do", Focusable: true, AutoFocus: true, TabIndex: -1}, shell.Judge(shell.Judged{About: e.String(), Grants: map[string]bool{"y": true},
		Body:     []element.Node{ui.Status(ui.Attention, "It runs in sessions of this project, with what stands here."), reviewLines(e), ui.Sheet(projectFacts(e)...)},
		Commands: []ui.Command{ui.Do("Allow", "y", act, change{"allow", p.folder, e.GetDir()}), ui.Do("Do not allow", "n", act, change{"deny", p.folder, e.GetDir()})}}), ui.Outcome(act)))
})
