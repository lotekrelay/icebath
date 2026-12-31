package storage

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// foreign is a conversation of another program: the handle of a listed one, or the path a person typed.
type foreign struct{ handle, path, importer string }

const (
	importPage  = 50 // Conversations read at a time.
	previewPage = 40 // Messages of a preview read at a time.
)

// shelf is what the other program keeps, as far as it was read.
type shelf struct {
	sessions   []*sessionsv1.Importable
	folder     string
	host       string
	more       bool
	unreadable int
}

// adoptPart lists the conversations another program keeps on the server's computer, shows what is in one, and imports it.
var adoptPart = component.View(func(c *state.Ctx) element.Node {
	importers := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Importer, error) {
		sessions := sessionsv1connect.NewSessionServiceClient(conn)
		all, err := sessions.Importers(ctx, &sessionsv1.ImportersRequest{})
		if err != nil {
			return nil, err
		}
		// The first program that keeps conversations there comes first, since most people use one of them.
		sorted := all.GetImporters()
		for i, p := range sorted {
			page, err := sessions.Importable(ctx, &sessionsv1.ImportableRequest{Importer: p.GetName(), Limit: 1})
			if err != nil {
				return nil, err
			}
			if len(page.GetSessions()) > 0 {
				return slices.Insert(slices.Delete(sorted, i, i+1), 0, p), nil
			}
		}
		return sorted, nil
	})
	return ui.Show(importers, func(all []*sessionsv1.Importer) element.Node {
		if len(all) == 0 {
			return ui.Quiet("This server knows no other program whose conversations it can import.")
		}
		return adoptFrom(all)
	})
})

var adoptFrom = component.New(func(c *state.Ctx, importers []*sessionsv1.Importer) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	from, setFrom := state.UseState(c, importers[0].GetName())
	pages, setPages := state.UseState(c, 1)
	typing, typed := state.UseState(c, false)
	done, note := state.UseState(c, map[string]string{}) // The conversation each handle became.
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (shelf, error) {
		var all shelf
		offset := int32(0)
		for range pages {
			page, err := sessionsv1connect.NewSessionServiceClient(conn).Importable(ctx, &sessionsv1.ImportableRequest{Importer: from, Limit: importPage, Offset: offset})
			if err != nil {
				return all, err
			}
			all.sessions, all.unreadable = append(all.sessions, page.GetSessions()...), all.unreadable+int(page.GetUnreadable())
			all.folder, all.host, offset = page.GetFolder(), page.GetHost(), page.GetNextOffset()
			if all.more = offset > 0; !all.more {
				break
			}
		}
		return all, nil
	}, from, pages)
	adopt := link.Do(c, link.Act[foreign]{Name: "Import the conversation", Inline: true, Call: func(ctx context.Context, conn link.Conn, p foreign) (link.Outcome, error) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Adopt(ctx, &sessionsv1.AdoptRequest{Handle: p.handle, Path: p.path, Importer: p.importer})
		if err != nil {
			return link.Outcome{}, err
		}
		if choices := got.GetChoices(); len(choices) > 0 {
			return unsure(choices), nil
		}
		note(with(done, cmp.Or(p.handle, p.path), got.GetSessionId()))
		if got.GetBefore() {
			return link.Outcome{Tone: link.Note, Said: "This conversation was imported before, so nothing was added."}, nil
		}
		return link.Outcome{Said: "The conversation of " + got.GetTitle() + " is in profile " + got.GetProfile() + "."}, nil
	}})

	options := make([]component.Choice[string], len(importers))
	for i, p := range importers {
		options[i] = component.Choice[string]{Label: p.GetTitle(), Description: archive.Clean(p.GetFolder()), Value: p.GetName()}
	}
	byPath := ui.Can("Import a file by its path", "p", func() { adopt.Clear(); typed(true) })
	further := ui.Can("Show more", "m", func() { setPages(pages + 1) })
	bar := []element.Node{ui.Select(component.SelectProps[string]{Label: "From", FlexShrink: style.Off, Width: 26, Options: options, Value: state.Bind(from, func(next string) {
		setFrom(next)
		setPages(1)
	})})}
	var below []element.Node
	if s, ok := listed.Value(); ok {
		text := "Read from " + archive.Clean(s.folder) + " on " + archive.Clean(cmp.Or(s.host, "the server's computer")) + ", where the server runs. Nothing there changes."
		if s.unreadable > 0 {
			text += " " + counted(words, s.unreadable, "One file there could not be read or holds no messages.", "%d files there could not be read or hold no messages.")
		}
		bar = append(bar, ui.Quiet(text, ui.Prose, ui.Fill))
		if len(s.sessions) > 0 {
			below = append(below, ui.Button(byPath, false))
		}
		if s.more {
			below = append(below, ui.Button(further, false), ui.Quiet(counted(words, len(s.sessions), "One conversation so far, the newest first.", "%d conversations so far, the newest first."), ui.Line))
		}
	}
	body := ui.Show(listed, func(s shelf) element.Node {
		page := []ui.Command{byPath}
		if s.more {
			page = append(page, further)
		}
		return ui.Browse(ui.Browser[*sessionsv1.Importable]{Label: "Conversations to import", Items: s.sessions, Page: page, Key: (*sessionsv1.Importable).GetHandle,
			Row: func(i *sessionsv1.Importable) ui.Row {
				row := ui.Row{Name: cmp.Or(archive.Clean(i.GetTitle()), archive.Clean(i.GetExcerpt()), "Untitled"), Status: words.Ago(time.Since(i.GetModified().AsTime()))}
				if done[i.GetHandle()] != "" {
					row.State, row.Status = ui.Good, "imported"
				}
				return row
			},
			Text: func(i *sessionsv1.Importable) string { return i.GetDirectory() + " " + i.GetExcerpt() },
			Commands: func(i *sessionsv1.Importable) []ui.Command {
				if id := done[i.GetHandle()]; id != "" {
					return []ui.Command{ui.Can("Open it", "o", func() { nav.Chat("", id) })}
				}
				return []ui.Command{ui.Do("Import", "u", adopt, foreign{handle: i.GetHandle(), importer: from})}
			},
			Detail: func(i *sessionsv1.Importable) element.Node {
				return preview(previewProps{of: foreign{handle: i.GetHandle(), importer: from}, directory: i.GetDirectory(), modified: words.When(i.GetModified().AsTime().Local()),
					known: func(id string) { note(with(done, i.GetHandle(), id)) }})
			},
			Empty: ui.Empty("No conversations", "This program keeps none in "+archive.Clean(s.folder)+" on the server's computer.", byPath)})
	})
	var result element.Node
	if !typing {
		result = ui.Outcome(adopt)
	}
	return ui.Page([]element.Node{component.Row(component.Props{Gap: 2, FlexGrow: 1, MinWidth: style.Zero}, bar...)}, result, body, component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, below...),
		dialog("Import a file by its path", 76, typing, func() { typed(false) }, pathForm(pathProps{importers: importers, adopt: adopt, done: func() { typed(false) }})))
})

// with returns a copy of all that also holds value under key.
func with(all map[string]string, key, value string) map[string]string {
	next := map[string]string{}
	for k, v := range all {
		next[k] = v
	}
	next[key] = value
	return next
}

// unsure says that a file could be of several programs.
func unsure(choices []*sessionsv1.Importer) link.Outcome {
	names := make([]string, len(choices))
	for i, p := range choices {
		names[i] = p.GetTitle()
	}
	return link.Outcome{Tone: link.Broke, Said: "The file does not say which program wrote it, so nothing was imported.", Next: "Choose the program: " + strings.Join(names, ", ") + "."}
}

type previewProps struct {
	of        foreign
	directory string
	modified  string
	known     func(session string) // Gets the conversation that an earlier import made of it.
}

// preview shows what is in a conversation of another program, a page at a time.
var preview = component.New(func(c *state.Ctx, p previewProps) element.Node {
	words := link.Words(c)
	offset, setOffset := state.UseState(c, 0)
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.PreviewResponse, error) {
		return sessionsv1connect.NewSessionServiceClient(conn).Preview(ctx, &sessionsv1.PreviewRequest{Handle: p.of.handle, Importer: p.of.importer, Offset: int32(offset), Limit: previewPage})
	}, p.of.handle, offset)
	now, _ := read.Value()
	state.UseEffect(c, func() state.Cleanup {
		if now.GetImported() != "" {
			p.known(now.GetImported())
		}
		return nil
	}, state.On(now.GetImported()))
	return ui.Show(read, func(m *sessionsv1.PreviewResponse) element.Node {
		rows := []element.Node{ui.Sheet(ui.Fact{Label: "Messages", Value: words.Number(m.GetTotal())}, ui.Fact{Label: "Folder", Value: cmp.Or(archive.Clean(p.directory), "None")},
			ui.Fact{Label: "Last changed", Value: p.modified})}
		for i, message := range m.GetMessages() {
			who := "You"
			if message.GetRole() == sessionsv1.Role_ROLE_ASSISTANT {
				who = m.GetImporter().GetTitle()
			}
			rows = append(rows, component.Col(component.Props{Key: strconv.Itoa(int(m.GetOffset()) + i), FlexShrink: style.Off}, ui.Heading(who), component.Text(clean(message.GetText()), ui.Prose)))
		}
		var turn []ui.Command
		if m.GetOffset() > 0 {
			turn = append(turn, ui.Can("Earlier messages", "", func() { setOffset(max(0, offset-previewPage)) }))
		}
		if next := int(m.GetOffset()) + len(m.GetMessages()); next < int(m.GetTotal()) {
			turn = append(turn, ui.Can("Later messages", "", func() { setOffset(next) }))
		}
		return component.Col(component.Props{Gap: 1, FlexShrink: style.Off, MinWidth: style.Zero}, append(rows, ui.Buttons(false, turn...))...)
	})
})

type pathProps struct {
	importers []*sessionsv1.Importer
	adopt     link.Doing[foreign, struct{}]
	done      func()
}

// pathForm imports a file the server's lists do not show. It stays open when the file could be of several programs.
var pathForm = component.New(func(c *state.Ctx, p pathProps) element.Node {
	options := []component.Choice[string]{{Label: "Tell by the file"}}
	for _, i := range p.importers {
		options = append(options, component.Choice[string]{Label: i.GetTitle(), Value: i.GetName()})
	}
	return component.Form(component.FormProps[foreign]{Action: func(ctx context.Context, f foreign) error {
		f.path = strings.TrimSpace(f.path)
		if err := p.adopt.Submit(ctx, f); err != nil {
			return err
		}
		p.done()
		return nil
	}, Render: func(f state.Binding[foreign]) element.Node {
		return component.Col(component.Props{Gap: 1},
			component.Input(component.InputProps{Label: "File on the server's computer", Required: true, AutoFocus: true, Hint: "The file another program keeps a conversation in. It is only read.",
				Value: f.Field(func(f *foreign) *string { return &f.path })}),
			ui.Select(component.SelectProps[string]{Label: "Written by", Options: options, Value: f.Field(func(f *foreign) *string { return &f.importer })}),
			component.Row(component.Props{}, component.Button(component.ButtonProps{Label: "Import", Submit: true})))
	}})
})
