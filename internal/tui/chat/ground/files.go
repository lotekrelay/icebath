package ground

import (
	"bytes"
	"cmp"
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1/workspacev1connect"
	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// files browses the folder of the conversation.
var files = component.New(func(c *state.Ctx, where link.Data[place]) element.Node {
	return ui.Show(where, func(at place) element.Node { return browser(at).Key(at.folder) })
})

// item is a file or a folder a command works on.
type item struct {
	path   string
	folder bool
}

// useAttach is a hook that puts a file or a folder into the message as a reference, written the way the server reads it back.
func useAttach(c *state.Ctx) link.Doing[item, struct{}] {
	chat := state.Use(c, thread.Current)
	return link.Do(c, link.Act[item]{Name: "Attach to the message", Call: func(ctx context.Context, conn link.Conn, i item) (link.Outcome, error) {
		written, err := referencesv1connect.NewReferencesServiceClient(conn).Reference(ctx, &referencesv1.ReferenceRequest{Path: i.path, Folder: i.folder})
		if err == nil {
			chat.Insert(written.GetText() + " ")
		}
		return link.Outcome{}, err
	}})
}

var browser = component.New(func(c *state.Ctx, here place) element.Node {
	chat := state.Use(c, thread.Current)
	at, enter := state.UseState(c, here.folder)
	from, leave := state.UseState(c, "") // What the person came up from, so the cursor stands on it.
	in := scope(chat)
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*workspacev1.ListResponse, error) {
		return workspacev1connect.NewWorkspaceServiceClient(conn).List(ctx, &workspacev1.ListRequest{Scope: in, Path: at, Hidden: []string{".git", ".DS_Store"}})
	}, in.GetProfile(), in.GetSessionId(), in.GetFolder(), at)
	fresh := useFresh(c, listed, chat.Busy(), chat.About)
	walk := func(to string) { leave(at); enter(to) }
	return component.Col(ui.Filling(component.Props{}), ui.Quiet(tilde(at, here.home), ui.Line, style.Style{FlexShrink: style.Off}),
		ui.Show(fresh, func(l *workspacev1.ListResponse) element.Node {
			return entries(entriesProps{all: l.GetEntries(), at: l.GetPath(), from: from, place: here, walk: walk, reload: listed.Reload})
		}))
})

type entriesProps struct {
	all      []*workspacev1.Entry
	at, from string
	place    place
	walk     func(to string)
	reload   func()
}

var entries = component.New(func(c *state.Ctx, p entriesProps) element.Node {
	chat := state.Use(c, thread.Current)
	list := state.UseRef(c, component.ListHandle{})
	selected, choose := state.UseState(c, p.from)
	naming, name := state.UseState(c, item{})
	attach := useAttach(c)
	ui.UseArrival(c, func() ui.Target { return list.Current })
	useReturn(c, list)
	index := slices.IndexFunc(p.all, func(e *workspacev1.Entry) bool { return e.GetPath() == selected })
	if index < 0 && len(p.all) > 0 {
		index = 0
	}
	up := ui.Can("Up", "u", func() { p.walk(parent(p.at)) })
	up.Disabled = parent(p.at) == p.at
	can := []ui.Command{up}
	key := ""
	if index >= 0 {
		one := item{p.all[index].GetPath(), p.all[index].GetFolder()}
		key = one.path
		rename := ui.Can("Rename", "r", func() { name(one) })
		rename.Disabled = !p.place.renames
		can = []ui.Command{ui.Do("Attach", "a", attach, one), rename, up}
	}
	ui.UseCommands(c, can...)
	body := note("Files", "This folder is empty.")
	if len(p.all) > 0 {
		body = component.List(component.ListProps[*workspacev1.Entry]{Ref: list, Label: "Files", Items: p.all, ItemKey: (*workspacev1.Entry).GetPath, ItemText: (*workspacev1.Entry).GetName, Style: ui.Fill, ScrollMargin: 1,
			Selected: state.Bind(key, choose), Filter: component.Filter{Show: len(p.all) > 12, Placeholder: "Filter the folder"},
			OnKeyDown: func(ev *event.KeyEvent) {
				if (ev.Matches("backspace") || ev.Matches("left")) && ev.Target == ev.CurrentTarget && !up.Disabled {
					ev.PreventDefault()
					up.Run()
				}
			},
			OnActivate: func(e component.Entry[*workspacev1.Entry]) {
				if e.Item.GetFolder() {
					p.walk(e.Key)
				} else {
					chat.Show(thread.Folder, atFile+e.Key)
				}
			},
			Render: func(e component.Entry[*workspacev1.Entry]) element.Node {
				if e.Item.GetFolder() {
					return component.Text(e.Item.GetName()+"/", ui.Line, style.Style{Attrs: style.Bold})
				}
				return component.Text(e.Item.GetName(), ui.Line)
			}})
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}), body,
		renaming(renamingProps{item: naming, done: func(to string) {
			name(item{})
			list.Current.Focus()
			if to != "" {
				choose(to)
				p.reload()
			}
		}}), foot(can...))
})

type renamingProps struct {
	item item
	done func(to string) // Gets the new path, empty when nothing was renamed.
}

// renaming asks for a new name in the row under a list or a file, and draws nothing while nothing is renamed.
func renaming(p renamingProps) element.Node {
	if p.item.path == "" {
		return nil
	}
	return renameField(p).Key(p.item.path)
}

var renameField = component.New(func(c *state.Ctx, p renamingProps) element.Node {
	chat := state.Use(c, thread.Current)
	typed, setTyped := state.UseState(c, base(p.item.path))
	rename := link.Do(c, link.Act[string]{Name: "Rename", Inline: true, Call: func(ctx context.Context, conn link.Conn, to string) (link.Outcome, error) {
		done, err := workspacev1connect.NewWorkspaceServiceClient(conn).Rename(ctx, &workspacev1.RenameRequest{Scope: scope(chat), Path: p.item.path, Name: to, RequestId: request()})
		if err == nil {
			p.done(done.GetPath())
		}
		return link.Outcome{}, err
	}})
	return component.Col(component.Props{FlexShrink: style.Off, Listeners: event.Listeners{Handlers: onEsc(func() { p.done("") })}},
		component.Input(component.InputProps{Prefix: "New name  ", TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Tooltip: "New name", AutoFocus: true}, Value: state.Bind(typed, setTyped)},
			OnSubmit: func(to string) {
				if to = strings.TrimSpace(to); to == "" || to == base(p.item.path) {
					p.done("")
				} else {
					rename.Run(to)
				}
			}}}), ui.Outcome(rename))
})

// readMost is the largest file the panel shows whole, and readStart how much it shows of a larger one when asked.
const (
	readMost  = 2 << 20
	readStart = 64 << 10
)

// content is a file as it was read.
type content struct {
	path  string // With links resolved.
	size  int64
	stamp string // Changes when the file changes.
	text  string
	kind  kind
}

type kind uint8

const (
	text   kind = iota
	binary      // It holds something other than text.
	large       // It was not read, for its size.
	start       // text is only its beginning.
	mixed       // Text whose lines end in more than one way, which an editor here would even out.
)

// readFile reads a file, or says why it is not for reading. A large one is read only from its start, when asked.
func readFile(ctx context.Context, conn link.Conn, in *workspacev1.Scope, path string, some bool) (content, error) {
	files := workspacev1connect.NewWorkspaceServiceClient(conn)
	at, err := files.Stat(ctx, &workspacev1.StatRequest{Scope: in, Path: path})
	if err != nil {
		return content{}, err
	}
	out := content{path: at.GetPath(), size: at.GetSize(), stamp: at.GetStamp()}
	ask := &workspacev1.ReadRequest{Scope: in, Path: at.GetPath(), MaxBytes: readMost}
	if at.GetSize() > readMost {
		out.kind = large
		if !some || at.GetSize() > 16<<20 {
			return out, nil
		}
		ask.MaxBytes, ask.Limit = 16<<20, new(int64(readStart))
		out.kind = start
	}
	got, err := files.Read(ctx, ask)
	if err != nil {
		return content{}, err
	}
	data := got.GetData()
	if out.kind == start { // The last character may be cut in two.
		for cut := 0; cut < utf8.UTFMax && !utf8.Valid(data) && len(data) > 0; cut++ {
			data = data[:len(data)-1]
		}
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		out.kind = binary
		return out, nil
	}
	out.text = string(data)
	if returns := strings.Count(out.text, "\r"); out.kind == text && returns > 0 && (returns != strings.Count(out.text, "\r\n") || returns != strings.Count(out.text, "\n")) {
		out.kind = mixed
	}
	return out, nil
}

type fileProps struct {
	path  string
	place link.Data[place]
}

// fileView shows a file, and edits, renames and attaches it.
var fileView = component.New(func(c *state.Ctx, p fileProps) element.Node {
	chat := state.Use(c, thread.Current)
	in := scope(chat)
	some, more := state.UseState(c, false)
	read := link.Load(c, func(ctx context.Context, conn link.Conn) (content, error) {
		return readFile(ctx, conn, in, p.path, some)
	}, in.GetProfile(), in.GetSessionId(), in.GetFolder(), p.path, some)
	at, _ := p.place.Value()
	inside := strings.TrimPrefix(strings.TrimPrefix(p.path, at.folder), "/")
	return component.Col(component.Props{Style: ui.Fill}, ui.Title(cmp.Or(inside, p.path), ui.Line, style.Style{FlexShrink: style.Off}),
		ui.Show(read, func(f content) element.Node {
			return fileBody(bodyProps{file: f, shown: p.path, renames: at.renames, reload: read.Reload, begin: func() { more(true) }})
		}))
})

type bodyProps struct {
	file    content
	shown   string // The path the panel was opened with, before links were resolved.
	renames bool
	reload  func()
	begin   func() // Reads the beginning of a large file.
}

// saving is a new text for a file.
type saving struct {
	text  string
	stamp string // The stamp of the file as the person began to edit it.
	over  bool   // Newer changes to the file are overwritten.
}

var fileBody = component.New(func(c *state.Ctx, p bodyProps) element.Node {
	chat, words, here := state.Use(c, thread.Current), link.Words(c), state.Use(c, ui.Here)
	host := state.UseRef[*element.Host](c, nil)
	naming, name := state.UseState(c, false)
	editing, edit := state.UseState(c, false)
	crlf := strings.Contains(p.file.text, "\r\n") && p.file.kind == text
	plain := p.file.text
	if crlf {
		plain = strings.ReplaceAll(plain, "\r\n", "\n")
	}
	base0 := state.UseBinding(c, state.Default(saving{text: plain, stamp: p.file.stamp})) // What the person started from.
	draft := state.UseBinding(c, state.Default(plain))
	changed := draft.Get() != base0.Get().text
	// A newer read replaces the draft unless the person changed it.
	state.UseEffect(c, func() state.Cleanup {
		if !changed {
			base0.Set(saving{text: plain, stamp: p.file.stamp})
			draft.Set(plain)
		}
		return nil
	}, state.On(p.file.stamp))
	attach := useAttach(c)
	save := link.Do(c, link.Act[saving]{Name: "Save the file", Inline: true, Call: func(ctx context.Context, conn link.Conn, s saving) (link.Outcome, error) {
		files := workspacev1connect.NewWorkspaceServiceClient(conn)
		if !s.over {
			now, err := files.Stat(ctx, &workspacev1.StatRequest{Scope: scope(chat), Path: p.file.path})
			if err != nil {
				return link.Outcome{}, err
			}
			if now.GetStamp() != s.stamp {
				return link.Outcome{Tone: link.Broke, Said: "The file changed since you opened it, so nothing was saved.", Next: "Overwrite the newer version, or drop your text and read it again."}, nil
			}
		}
		text := s.text
		if crlf {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		done, err := files.Write(ctx, &workspacev1.WriteRequest{Scope: scope(chat), Path: p.file.path, Text: text})
		if err != nil {
			return link.Outcome{}, err
		}
		now, err := files.Stat(ctx, &workspacev1.StatRequest{Scope: scope(chat), Path: p.file.path})
		if err != nil {
			return link.Outcome{}, err
		}
		base0.Set(saving{text: s.text, stamp: now.GetStamp()})
		return link.Did("Saved, " + words.Size(float64(done.GetSize())) + "."), nil
	}, Done: func(saving, link.Outcome) { p.reload() }})
	out, over := save.Outcome()
	stale := over && !out.OK() && out.Next != ""

	write := ui.Can("Edit", "e", func() { edit(true) })
	switch {
	case p.file.kind == mixed:
		write.Disabled, write.Description = true, "Its lines end in more than one way, which editing here would even out."
	case p.file.kind != text:
		write.Disabled = true
	}
	if changed {
		write.Label = "Go on editing"
	}
	rename := ui.Can("Rename", "r", func() { name(true) })
	rename.Disabled = !p.renames || changed
	drop := ui.Can("Drop my changes", "d", func() {
		base0.Set(saving{text: plain, stamp: p.file.stamp})
		draft.Set(plain)
		save.Clear()
		edit(false)
		p.reload()
	})
	can := []ui.Command{write, ui.Do("Attach", "a", attach, item{path: p.shown}), rename}
	keep := ui.Do("Save", "ctrl+s", save, saving{text: draft.Get(), stamp: base0.Get().stamp})
	keep.Global = true
	keep.Disabled = keep.Disabled || !changed
	force := ui.Do("Overwrite it", "o", save, saving{text: draft.Get(), over: true})
	switch {
	case editing:
		can = []ui.Command{keep, ui.Can("Done", "", func() { edit(false) })}
	case changed:
		can = append([]ui.Command{keep}, append(can, drop)...)
	case p.file.kind == large && p.file.size <= 16<<20:
		can = append(can, ui.Can("Read its beginning", "b", p.begin))
	}
	if stale && changed {
		if editing { // The letter would go into the text, so while the person edits these are buttons alone.
			force.Keys, drop.Keys = nil, nil
			can = append(can, force, drop)
		} else {
			can = append(can, force)
		}
	}
	ui.UseCommands(c, can...)
	useBody(c, editing || naming, host)

	var body element.Node
	switch {
	case p.file.kind == large:
		body = ui.Quiet("This file is "+words.Size(float64(p.file.size))+", too large to show whole.", ui.Prose)
	case p.file.kind == binary:
		body = ui.Quiet("This file is binary, "+words.Size(float64(p.file.size))+". There is no text to show.", ui.Prose)
	case draft.Get() == "":
		body = ui.Quiet("This file is empty.")
	default:
		body = component.CodeBlock(component.CodeBlockProps{Code: draft.Get(), Language: base(p.shown), Header: element.Fragment(), Lines: component.Lines{LineNumbers: true}, Props: component.Props{FlexShrink: style.Off}})
	}
	if editing {
		body = editor(editorProps{text: draft, name: p.shown, close: func() { edit(false) }})
	} else {
		body = component.ScrollView(component.ScrollViewProps{Ref: host, Label: base(p.shown), Focusable: true, Style: ui.Fill}, body)
	}
	note := words.Size(float64(p.file.size))
	switch {
	case changed:
		note += ", your changes are not saved"
	case p.file.kind == start:
		note = "The first " + words.Size(readStart) + " of " + note
	}
	moved := item{}
	if naming {
		moved.path = p.file.path
		if p.file.path != p.shown {
			moved.path = p.shown // A link is renamed itself, not what it points to.
		}
	}
	return component.Col(ui.Filling(component.Props{Gap: 1, When: style.When{style.MaxHeight(16): {Gap: style.Zero}}}),
		ui.Quiet(note, ui.Line, style.Style{FlexShrink: style.Off}), component.Col(component.Props{Style: ui.Fill}, body), ui.Outcome(save),
		renaming(renamingProps{item: moved, done: func(to string) {
			name(false)
			if to != "" {
				here.Back()
				chat.Show(thread.Folder, atFile+to)
			}
		}}), foot(can...))
})

// useBody is a hook that puts the focus on the text of a file as it opens, and again once the editor over it closes.
func useBody(c *state.Ctx, covered bool, host *state.RefObject[*element.Host]) {
	ui.UseArrival(c, func() ui.Target { return host.Current })
	was := state.UseRef(c, covered)
	state.UseLayoutEffect(c, func() state.Cleanup {
		if was.Current && !covered {
			host.Current.Focus()
		}
		was.Current = covered
		return nil
	}, state.On(covered))
}

type editorProps struct {
	text  state.Binding[string]
	name  string
	close func()
}

// editor is the text of a file in a field. Esc leaves it and keeps the text.
var editor = component.New(func(c *state.Ctx, p editorProps) element.Node {
	return component.Col(component.Props{Style: ui.Fill, Listeners: event.Listeners{Handlers: onEsc(p.close)}},
		component.Responsive(component.Props{Style: ui.Fill}, func(room style.Size) element.Node {
			return component.TextArea(component.TextAreaProps{Rows: max(room.H, 1), Lines: component.Lines{LineNumbers: true}, ExternalEditor: true,
				TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Tooltip: base(p.name), AutoFocus: true}, Value: p.text}}})
		}))
})
