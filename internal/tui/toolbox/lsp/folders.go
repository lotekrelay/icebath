package lsp

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"

	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1/lspv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// folder is a folder language servers run in, skip or stay out of.
type folder struct {
	path                        string
	runs, skips, broke          []string // The servers that run there, skip it, or failed in it.
	skipped, trusted, forbidden bool
}

// folders gathers what the status says about each folder, those that wait for the person first.
func folders(all *lspv1.StatusResponse) []*folder {
	var items []*folder
	of := func(path string) *folder {
		if at := slices.IndexFunc(items, func(f *folder) bool { return f.path == path }); at >= 0 {
			return items[at]
		}
		items = append(items, &folder{path: path})
		return items[len(items)-1]
	}
	for _, path := range all.GetSkipped() {
		of(path).skipped = true
	}
	for _, p := range all.GetUntrustedSkipped() {
		f := of(p.GetRoot())
		f.skips = append(f.skips, kit.Plain(p.GetServer()))
	}
	for _, p := range all.GetBroken() {
		f := of(p.GetRoot())
		f.broke = append(f.broke, kit.Plain(p.GetServer()))
	}
	for _, c := range all.GetClients() {
		if f := of(c.GetRoot()); c.GetState() == "error" {
			f.broke = append(f.broke, kit.Plain(c.GetServer()))
		} else {
			f.runs = append(f.runs, kit.Plain(c.GetServer()))
		}
	}
	for _, path := range all.GetTrustedWorkspaces() {
		of(path).trusted = true
	}
	for _, pattern := range all.GetExcludeRoots() {
		of(pattern).forbidden = true
	}
	return items
}

func (f *folder) row() ui.Row {
	r := ui.Row{Name: kit.Plain(f.path)}
	switch {
	case f.skipped:
		r.State, r.Status, r.About = ui.Attention, "Not trusted", "Skipped by "+strings.Join(f.skips, ", ")
	case len(f.broke) > 0:
		r.State, r.Status, r.About = ui.Failed, "Failed", strings.Join(f.broke, ", ")
	case len(f.runs) > 0:
		r.State, r.Status, r.About = ui.Good, "Checked", strings.Join(f.runs, ", ")
	case f.forbidden:
		r.State, r.Status, r.About = ui.Off, "Left out", "No language server runs there"
	case f.trusted:
		r.Status, r.About = "Trusted", "Nothing runs there now"
	}
	return r
}

// folderList shows the folders by what language servers do there.
var folderList = component.View(func(c *state.Ctx) element.Node {
	nav := state.Use(c, shell.Current)
	now := useStatus(c)
	trust := useTrust(c, now.Reload)
	return ui.Show(now, func(all *lspv1.StatusResponse) element.Node {
		setting := func(label, key, name string) []ui.Command {
			if _, ok := nav.Registry().Area(name); !ok {
				return nil
			}
			return []ui.Command{ui.Can(label, key, func() { nav.Setting(name) })}
		}
		page := append(setting("Trusted folders", "s", trustedKey), setting("Folders to leave out", "l", excludedKey)...)
		return ui.Browse(ui.Browser[*folder]{Label: "Folders", Items: folders(all), Key: func(f *folder) string { return f.path }, Row: (*folder).row, Page: page,
			Commands: func(f *folder) []ui.Command {
				switch {
				case f.skipped:
					label := "Trust it"
					if len(all.GetSkipped()) > 1 {
						label = "Trust every skipped folder"
					}
					return []ui.Command{ui.Do(label, "u", trust, strings.Join(all.GetSkipped(), "\n"))}
				case f.forbidden:
					return setting("Change what is left out", "e", excludedKey)
				case f.trusted:
					return setting("Change what is trusted", "e", trustedKey)
				}
				return nil
			},
			Detail: func(f *folder) element.Node {
				var facts kit.Facts
				facts.Mark(ui.Good, "Checked by", strings.Join(f.runs, ", "))
				facts.Mark(ui.Failed, "Failed here", strings.Join(f.broke, ", "))
				facts.Mark(ui.Attention, "Skipped by", strings.Join(f.skips, ", "), "They run a folder's own tools and settings, so they stay out until you trust it.")
				if f.trusted {
					facts.Add("Trust", "You trust it")
				}
				if f.forbidden {
					facts.Add("Left out", "By your settings")
				}
				return ui.Sheet(facts...)
			},
			Empty: ui.Empty("No folders", "Language servers start with the first edit of a file they check. The folder of the file shows here then.", ui.Can("Read them again", "r", now.Reload))})
	})
})

// server is a language server of the person's own.
type server struct{ name, command, types string }

type addProps struct {
	shut func()
	made func(id string)
}

// addForm adds a language server of the person's own.
var addForm = component.New(func(c *state.Ctx, p addProps) element.Node {
	save := link.Do(c, link.Act[server]{Name: "Add the language server", Call: func(ctx context.Context, conn link.Conn, s server) (link.Outcome, error) {
		_, err := lspv1connect.NewLspServiceClient(conn).Add(ctx, &lspv1.AddRequest{Name: s.name, Command: s.command, Types: s.types, RequestId: rand.Text()})
		return link.Outcome{}, err
	}})
	return kit.Ask(kit.AskProps[server]{Title: "Add a language server", Yes: "Add", Shut: p.shut,
		About: "A program on the server's computer that speaks the Language Server Protocol on its input and output. You trust it by adding it, and it runs in the folders you trust.",
		Send: func(ctx context.Context, s server) error {
			err := save.Submit(ctx, s)
			if err == nil {
				p.made(strings.TrimSpace(s.name))
			}
			return err
		},
		Fields: func(s state.Binding[server]) element.Node {
			return component.Col(component.Props{Gap: 1},
				kit.Entry{Label: "Name", Example: "my-server", First: true, Needed: true, Hint: "Small letters, digits, - and _."}.In(s.Field(func(s *server) *string { return &s.name })),
				kit.Entry{Label: "Command", Example: "gopls serve", Needed: true}.In(s.Field(func(s *server) *string { return &s.command })),
				kit.Entry{Label: "Files", Example: ".go, .mod", Needed: true, Hint: "The endings of the files it checks, or whole file names."}.In(s.Field(func(s *server) *string { return &s.types })))
		}})
})
