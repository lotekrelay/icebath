// Package lsp is the Language servers page of the Toolbox: the programs that check the files the agent edits, how each does, and the folders
// they may run in.
package lsp

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1/lspv1connect"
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

// readEvery is how often the page reads the servers again. No stream sends how they stand.
const readEvery = 3 * time.Second

// The settings the page leads to.
const (
	checkingKey = "tools.lsp.enabled"
	trustedKey  = "tools.trusted_workspaces"
	excludedKey = "tools.lsp.exclude_roots"
)

// Page returns the page.
func Page() shell.Page {
	return shell.Page{ID: "lsp", Title: "Language servers", Aliases: []string{"diagnostics of code", "gopls", "code checks"},
		Areas: []string{"tools.lsp"},
		View:  func(v shell.Visit) element.Node { return view(v) }}
}

var view = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	return ui.Parts("Language servers", kit.UseTabs(c, v, "servers", func(shell.Visit) string { return "servers" }),
		ui.Part{ID: "servers", Label: "Servers", Content: kit.Tab("servers", serverList(v))},
		ui.Part{ID: "folders", Label: "Folders", Content: kit.Tab("folders", folderList())},
		settingsform.Part("lsp", v))
})

func useStatus(c *state.Ctx) link.Data[*lspv1.StatusResponse] {
	now := link.Load(c, func(ctx context.Context, conn link.Conn) (*lspv1.StatusResponse, error) {
		return lspv1connect.NewLspServiceClient(conn).Status(ctx, &lspv1.StatusRequest{})
	})
	state.UseInterval(c, readEvery, now.Reload)
	return now
}

// The words of Server.state.
const (
	running   = "Running"
	installed = "Installed"
	missing   = "Not installed"
	off       = "Off"
	failed    = "Failed"
)

// The groups of the list, in its order.
var groups = []string{"Needs you", "In use", "Ready", "Turned off", "Not installed"}

func rank(s *lspv1.Server) int {
	switch {
	case s.GetState() == failed, len(s.GetSkipped()) > 0 && s.GetState() != off:
		return 0
	case s.GetState() == running:
		return 1
	case s.GetState() == installed:
		return 2
	case s.GetState() == off:
		return 3
	case s.GetAdded():
		return 0 // The person wants it, and its program is not there.
	}
	return 4
}

func row(all *lspv1.StatusResponse, s *lspv1.Server) ui.Row {
	r := ui.Row{Name: kit.Plain(s.GetId()), About: kit.Plain(cmp.Or(s.GetDescription(), s.GetCommand())), Status: s.GetState(),
		State: map[string]ui.State{running: ui.Good, failed: ui.Failed, off: ui.Off, missing: ui.Off}[s.GetState()]}
	switch {
	case s.GetState() == failed:
		r.About = "In " + strings.Join(kit.Plains(s.GetFailed()), ", ")
	case len(s.GetSkipped()) > 0 && s.GetState() != off:
		r.State, r.About, r.Status = ui.Attention, "Not in "+strings.Join(kit.Plains(s.GetSkipped()), ", "), "Folder not trusted"
	case s.GetState() == missing && s.GetAdded():
		r.State, r.About = ui.Attention, kit.Plain(s.GetInstall())
	case s.GetState() == running || s.GetState() == installed:
		if slices.ContainsFunc(all.GetWarnings(), func(w string) bool { return about(all, w) == s.GetId() }) {
			r.State = ui.Attention // It runs, and lacks something it checks with.
		}
	}
	return r
}

// turning turns a language server on or off.
type turning struct {
	id string
	on bool
}

// installing is what an install wrote, and what still keeps servers from it.
type installing struct {
	text  string
	needs []*lspv1.Need
	done  string
	err   string
}

// install follows an install of one server, or of every missing one for an empty ID, to its exit code.
func install(_ string, now installing, e *lspv1.InstallEvent) (installing, *link.Outcome) {
	switch kind := e.GetKind().(type) {
	case *lspv1.InstallEvent_Out:
		now.text += kit.Plain(strings.ReplaceAll(kind.Out, "\r", "\n"))
	case *lspv1.InstallEvent_Err:
		now.err = kit.Plain(kind.Err)
	case *lspv1.InstallEvent_Outcome:
		now.needs, now.done = kind.Outcome.GetNeeds(), kit.Plain(kind.Outcome.GetDone())
	case *lspv1.InstallEvent_ExitCode:
		if kind.ExitCode == 0 {
			out := link.Did(cmp.Or(now.done, "The language server is installed."))
			return now, &out
		}
		var why []string
		for _, n := range now.needs {
			why = append(why, kit.Plain(n.GetText()))
		}
		out := link.Outcome{Tone: link.Broke, Said: cmp.Or(now.err, strings.Join(why, "\n"), "The install failed, and the server did not say why."), Detail: now.done}
		if now.done != "" {
			out.Tone = link.Warned
		}
		return now, &out
	}
	return now, nil
}

// tail returns the last lines of what an install wrote.
func tail(text string, n int) string {
	lines := slices.DeleteFunc(strings.Split(text, "\n"), func(line string) bool { return strings.TrimSpace(line) == "" })
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}

// useTrust is a hook that trusts every folder the servers skipped. It works on their names, one per line, which its question shows.
func useTrust(c *state.Ctx, done func()) link.Doing[string, struct{}] {
	return link.Do(c, link.Act[string]{Name: "Trust the folders", Done: func(string, link.Outcome) { done() },
		Ask: func(named string) *link.Question {
			return &link.Question{Title: "Trust these folders?", Text: "Language servers run in them, with the tools and settings the folders bring themselves, which can be any program.\n" + kit.Plain(named), Yes: "Trust them", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, named string) (link.Outcome, error) {
			client := lspv1connect.NewLspServiceClient(conn)
			now, err := client.Status(ctx, &lspv1.StatusRequest{})
			if err != nil {
				return link.Outcome{}, err
			}
			// Trust takes whatever was skipped by now, which must not be more than the person read.
			known := strings.Split(named, "\n")
			for _, folder := range now.GetSkipped() {
				if !slices.Contains(known, folder) {
					return link.Outcome{Tone: link.Broke, Said: "Another folder was skipped as you answered: " + kit.Plain(folder) + ".", Next: "Look at the list again."}, nil
				}
			}
			trusted, err := client.Trust(ctx, &lspv1.TrustRequest{RequestId: rand.Text()})
			return link.Outcome{Said: "Trusted from now on:", Detail: strings.Join(kit.Plains(trusted.GetFolders()), "\n")}, err
		}})
}

var serverList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	adding, add := state.UseState(c, false)
	now := useStatus(c)
	got, ready := now.Value()
	turn := link.Do(c, link.Act[turning]{Name: "Turn the language server on or off", Done: func(turning, link.Outcome) { now.Reload() },
		Call: func(ctx context.Context, conn link.Conn, t turning) (link.Outcome, error) {
			_, err := lspv1connect.NewLspServiceClient(conn).Turn(ctx, &lspv1.TurnRequest{Server: t.id, On: t.on})
			return link.Outcome{}, err
		}})
	restart := link.Do(c, link.Act[struct{}]{Name: "Restart the language servers", Done: func(struct{}, link.Outcome) { now.Reload() },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := lspv1connect.NewLspServiceClient(conn).Stop(ctx, &lspv1.StopRequest{RequestId: rand.Text()})
			if done.GetStopped() == 0 {
				return link.Outcome{Tone: link.Note, Said: "No language server was running. Each starts with the next edit of a file it checks."}, err
			}
			return link.Did(words.N(int(done.GetStopped()), "Stopped %s language server. It starts again with the next edit of a file it checks.",
				"Stopped %s language servers. Each starts again with the next edit of a file it checks.", words.Number(done.GetStopped()))), err
		}})
	which := link.Do(c, link.Act[string]{Name: "Where it is", Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		at, err := lspv1connect.NewLspServiceClient(conn).Which(ctx, &lspv1.WhichRequest{Server: id})
		if err == nil && at.GetPath() == "" {
			return link.Outcome{Tone: link.Warned, Said: kit.Plain(id) + " is not on the server's computer."}, nil
		}
		return link.Outcome{Said: kit.Plain(id) + " runs this program:", Detail: kit.Plain(at.GetPath())}, err
	}})
	remove := link.Do(c, link.Act[removing]{Name: "Remove", Ask: removing.question, Done: func(removing, link.Outcome) { now.Reload() },
		Call: func(ctx context.Context, conn link.Conn, r removing) (link.Outcome, error) {
			_, err := lspv1connect.NewLspServiceClient(conn).Remove(ctx, &lspv1.RemoveRequest{Server: r.id, RequestId: rand.Text()})
			if !r.added {
				return link.Did(kit.Plain(r.id) + " is as icebath brings it."), err
			}
			return link.Did("Removed " + kit.Plain(r.id) + "."), err
		}})
	var absent []string
	for _, s := range got.GetServers() {
		if s.GetInstallable() && s.GetState() == missing {
			absent = append(absent, kit.Plain(s.GetId()))
		}
	}
	get := link.Task(c, link.Job[string, installing]{Name: "Install a language server", Inline: true, Done: func(string, link.Outcome) { now.Reload() },
		Ask: func(id string) *link.Question {
			if id != "" {
				return nil
			}
			return &link.Question{Title: "Install every missing language server?", Text: "This downloads " + words.Number(len(absent)) + " programs: " + strings.Join(absent, ", ") + ".", Yes: "Install all"}
		},
		Run: link.Drain(func(ctx context.Context, conn link.Conn, id string) (icebath.Stream[lspv1.InstallEvent], error) {
			return lspv1connect.NewLspServiceClient(conn).Install(ctx, &lspv1.InstallRequest{Server: id, All: id == "", RequestId: rand.Text()})
		}, install)})
	trust := useTrust(c, now.Reload)
	skipped := strings.Join(got.GetSkipped(), "\n")

	aim := kit.UseAim(c, v, ready, func(words string) (string, string) {
		for _, s := range got.GetServers() {
			if slices.Contains(strings.Fields(words), s.GetId()) {
				return s.GetId(), kit.Plain(s.GetId())
			}
		}
		return "", ""
	})
	again := ui.Do("Restart", "r", restart, struct{}{})
	again.Description = "Stops every language server. Each starts with the next edit of a file it checks."
	page := []ui.Command{ui.Can("Add one", "a", func() { add(true) })}
	if len(absent) > 1 {
		page = append(page, ui.Do("Install all missing", "shift+i", get, ""))
	}
	if _, ok := nav.Registry().Area(checkingKey); ok && ready && !got.GetChecking() {
		page = append(page, ui.Can("Turn checks on", "c", func() { nav.Setting(checkingKey) }))
	}

	var dialog element.Node
	if adding {
		dialog = addForm(addProps{shut: func() { add(false) }, made: func(id string) { now.Reload(); aim(id) }})
	}
	return element.Fragment(ui.Show(now, func(all *lspv1.StatusResponse) element.Node {
		servers := slices.Clone(all.GetServers())
		slices.SortStableFunc(servers, func(a, b *lspv1.Server) int { return cmp.Compare(rank(a), rank(b)) })
		return ui.Page([]element.Node{ui.Buttons(false, page...)}, notes(all), progress(nav, get), ui.Browse(ui.Browser[*lspv1.Server]{Label: "Language servers", Items: servers, Key: (*lspv1.Server).GetId, Row: func(s *lspv1.Server) ui.Row { return row(all, s) }, Page: page,
			Group: func(s *lspv1.Server) string { return groups[rank(s)] },
			Text:  func(s *lspv1.Server) string { return strings.Join(s.GetExtensions(), " ") },
			Commands: func(s *lspv1.Server) []ui.Command {
				var all []ui.Command
				if len(s.GetSkipped()) > 0 && s.GetState() != off {
					all = append(all, ui.Do("Trust the skipped folders", "u", trust, skipped))
				}
				if s.GetState() == failed {
					all = append(all, again)
				}
				if s.GetState() == missing && s.GetInstallable() {
					all = append(all, ui.Do("Install", "i", get, s.GetId()))
				}
				if s.GetState() == off {
					all = append(all, ui.Do("Turn on", "o", turn, turning{s.GetId(), true}))
				} else {
					all = append(all, ui.Do("Turn off", "o", turn, turning{s.GetId(), false}))
				}
				all = append(all, ui.Do("Where it is", "p", which, s.GetId()))
				if s.GetState() == running {
					all = append(all, again)
				}
				label := "As icebath brings it"
				if s.GetAdded() {
					label = "Remove"
				}
				return append(all, ui.Do(label, "d", remove, removing{s.GetId(), s.GetAdded()}))
			},
			Detail: func(s *lspv1.Server) element.Node { return detail(all, s) }}))
	}), dialog)
})

// removing removes a server the person added, or what they changed about one that icebath brings.
type removing struct {
	id    string
	added bool
}

func (r removing) question() *link.Question {
	if r.added {
		return &link.Question{Title: "Remove " + kit.Plain(r.id) + "?", Text: "It leaves the settings and no longer checks files. The program itself stays.", Yes: "Remove", Danger: true}
	}
	return &link.Question{Title: "Forget your settings of " + kit.Plain(r.id) + "?", Text: "Its command, its options and whether it is on go back to what icebath brings.", Yes: "Forget them", Danger: true}
}

// about returns the ID of the server a warning begins with, empty for a warning about none of them.
func about(all *lspv1.StatusResponse, warning string) string {
	first, _, _ := strings.Cut(warning, " ")
	for _, s := range all.GetServers() {
		if s.GetId() == strings.TrimSuffix(first, ":") {
			return s.GetId()
		}
	}
	return ""
}

// notes says what holds for every server.
func notes(all *lspv1.StatusResponse) element.Node {
	var said []element.Node
	if !all.GetChecking() {
		said = append(said, ui.Status(ui.Off, "Checks after an edit are off, so no language server runs."))
	}
	if all.GetExcludeRootsInvalid() {
		said = append(said, ui.Status(ui.Failed, "The setting of folders to leave out cannot be read, so no server runs in any folder."))
	}
	for _, w := range all.GetWarnings() {
		if about(all, w) != "" {
			continue // Its server shows it.
		}
		said = append(said, ui.Status(ui.Attention, kit.Plain(w)))
	}
	if len(said) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, said...)
}

// progress shows an install while it runs and how it ended, with the settings that lift what blocks it.
func progress(nav shell.Nav, get link.Doing[string, installing]) element.Node {
	_, over := get.Outcome()
	if !get.Pending() && !over {
		return nil
	}
	s := get.State()
	if get.Pending() {
		what, _ := get.On()
		return component.Col(component.Props{FlexShrink: style.Off}, component.Row(component.Props{Gap: 2}, ui.Status(ui.Working, "Installing "+cmp.Or(kit.Plain(what), "every missing language server")),
			ui.Button(ui.Can("Stop", "", get.Cancel), false)), ui.Quiet(tail(s.text, 3), ui.Line))
	}
	buttons := []ui.Command{}
	for _, n := range s.needs {
		if _, ok := nav.Registry().Area(n.GetSetting()); ok && n.GetSetting() != "" {
			buttons = append(buttons, ui.Can("Set "+n.GetSetting()+" to "+n.GetValue(), "", func() { nav.Setting(n.GetSetting()) }))
		}
	}
	return component.Col(component.Props{FlexShrink: style.Off}, ui.Outcome(get), ui.Buttons(false, append(buttons, ui.Can("Close", "", get.Clear))...))
}

func detail(all *lspv1.StatusResponse, s *lspv1.Server) element.Node {
	var facts kit.Facts
	at := row(all, s)
	retry := ""
	if s.GetRetry() != "" {
		retry = "It is tried again after " + s.GetRetry() + "."
	} else if len(s.GetFailed()) > 0 {
		retry = "It is not tried again until you restart the language servers."
	}
	for _, w := range all.GetWarnings() {
		if about(all, w) == s.GetId() {
			facts.Mark(ui.Attention, "Warning", w)
		}
	}
	facts.Mark(ui.Failed, "Failed in", strings.Join(s.GetFailed(), "\n"), retry)
	facts.Mark(ui.Attention, "Not in", strings.Join(s.GetSkipped(), "\n"), "You have not trusted these folders. Trust them, and it runs there.")
	for _, c := range all.GetClients() {
		if c.GetServer() == s.GetId() {
			mark := map[string]ui.State{"running": ui.Good, "starting": ui.Working, "error": ui.Failed}[c.GetState()]
			facts.Mark(mark, "Checks", strings.Join(append([]string{c.GetRoot()}, slices.DeleteFunc(slices.Clone(c.GetFolders()), func(f string) bool { return f == c.GetRoot() })...), "\n"), "It is "+c.GetState()+".")
		}
	}
	facts.Add("What it is", s.GetDescription())
	facts.Add("Files", strings.Join(s.GetExtensions(), " "))
	facts.Add("Command", s.GetCommand())
	facts.Add("Program", s.GetPath())
	facts.Mark(at.State, "To install it", s.GetInstall())
	facts.Add("Stands in for", s.GetStandsInFor())
	facts.Add("Left to another", strings.Join(s.GetDeclined(), "\n"), "These projects are set up for the server it stands in for.")
	if s.GetUntrustedSafe() {
		facts.Add("Folders you do not trust", "It is safe to run there")
	}
	return ui.Sheet(facts...)
}
