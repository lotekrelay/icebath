// Package programs is the Programs page of System: the programs and Python packages the server downloads and runs on its computer, what
// can be done with each, what its runs did, and whether the files on disk are still what was installed.
package programs

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// View draws the page. An argument names a program to open, or one of the tabs in the words of /programs.
func View(v shell.Visit) element.Node { return page(v) }

var page = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	here, server := state.Use(c, ui.Here), state.Use(c, state.Use(c, link.Current).Server())
	at, show := state.UseState(c, "programs")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
			return
		}
		words := strings.Fields(v.Argument)
		if len(words) > 0 && strings.HasPrefix(words[0], "@") {
			words = words[1:]
		}
		if len(words) == 0 {
			show("programs")
			return
		}
		switch words[0] {
		case "history", "runs", "log":
			show("history")
		case "verify", "clean":
			show("files")
		case "list", "ls":
			show("programs")
		default:
			show("programs")
			name := words[len(words)-1]
			here.Open(name, name)
		}
	})
	return tabs(tabsProps{at: state.Bind(at, show), of: fmt.Sprint(server.Join, server.Profile), visit: v})
})

type tabsProps struct {
	at    state.Binding[string]
	of    string // The server and the profile, which what was looked up belongs to.
	visit shell.Visit
}

// lookup is what lookups of newer versions found, by program.
type lookup struct {
	of  string
	all map[string]*packagesv1.Newer
}

// shared is what the tabs have in common: what the server lists, the one run, and the way to its lines.
type shared struct {
	listed  link.Data[[]*packagesv1.Program]
	history link.Data[[]*packagesv1.Run]
	run     runs
	panel   element.Node
	words   *lang.Language
}

// followEvery is how often the page reads the runs again while one runs, here or in another window, which no stream sends.
const followEvery = 3 * time.Second

var tabs = component.New(func(c *state.Ctx, p tabsProps) element.Node {
	revealed, reveal := state.UseState(c, false)
	found := state.UseBinding(c, state.Default(lookup{}))
	newer := found.Map(func(l lookup) map[string]*packagesv1.Newer {
		if l.of != p.of {
			return nil
		}
		return l.all
	}, func(all map[string]*packagesv1.Newer) lookup { return lookup{p.of, all} })
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*packagesv1.Program, error) {
		all, err := packagesv1connect.NewPackageServiceClient(conn).List(ctx, &packagesv1.ListRequest{})
		return all.GetPrograms(), err
	})
	history := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*packagesv1.Run, error) {
		all, err := packagesv1connect.NewPackageServiceClient(conn).History(ctx, &packagesv1.HistoryRequest{})
		return all.GetRuns(), err
	})
	run := link.Task(c, link.Job[work, progress]{Name: "Programs", Inline: true, Ask: work.ask, Run: link.Drain(
		func(ctx context.Context, conn link.Conn, w work) (icebath.Stream[packagesv1.Event], error) {
			return w.open(ctx, conn)
		}, follow),
		Done: func(w work, _ link.Outcome) {
			if w.verb == update {
				newer.Update(func(all map[string]*packagesv1.Newer) map[string]*packagesv1.Newer {
					all = maps.Clone(all)
					maps.DeleteFunc(all, func(name string, _ *packagesv1.Newer) bool { return w.name == "" || name == w.name })
					return all
				})
			}
		}})
	// A run changes the list and the history also when it failed or was stopped, or was over before the page drew it.
	began := run.Began().UnixNano()
	seen := state.UseRef(c, began)
	state.UseEffect(c, func() state.Cleanup {
		if !run.Pending() && seen.Current != began {
			seen.Current = began
			listed.Reload()
			history.Reload()
		}
		return nil
	}, state.On(run.Pending(), began))
	past, _ := history.Value()
	every := time.Duration(0)
	if run.Pending() || slices.ContainsFunc(past, (*packagesv1.Run).GetRunning) {
		every = followEvery
	}
	state.UseInterval(c, every, func() {
		listed.Reload()
		history.Reload()
	})

	s := shared{listed: listed, history: history, run: run, words: link.Words(c), panel: panel(panelProps{run: run, reveal: func() { reveal(true) }})}
	var everything element.Node
	if revealed {
		everything = reader(readerProps{title: "What the run did", lines: run.State().lines, quiet: "The run has said nothing yet.", close: func() { reveal(false) }})
	}
	return element.Fragment(ui.Parts("Programs", p.at,
		ui.Part{ID: "programs", Label: "Programs", Content: catalog(catalogProps{shared: s, newer: newer}).Key(p.of)},
		ui.Part{ID: "history", Label: "History", Content: record(s)},
		ui.Part{ID: "files", Label: "Files on disk", Content: files(s).Key(p.of)},
		settingsform.Part("programs", p.visit)), everything)
})
