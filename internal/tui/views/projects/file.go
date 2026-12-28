package projects

import (
	"bytes"
	"context"
	"encoding/hex"
	"path"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"connectrpc.com/connect/v2"

	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Limits for reading and showing a file.
const (
	readWhole = 1 << 20   // Largest file to read at once. A larger file is streamed in parts of this size.
	readColor = 256 << 10 // Largest text to show with syntax colors
	readImage = 8 << 20   // Largest picture to show
	readHex   = 4 << 10   // Number of bytes to show from a file that is not text
	editMost  = 4 << 20   // Largest file to open in the editor
)

// fileProps are fileView's props.
type fileProps struct {
	scope *workspacev1.Scope
	path  string
	mark  int // A new value reloads the file
}

// content is the part of a file that was read.
type content struct {
	stat *workspacev1.StatResponse
	data []byte
}

// whole reports whether the entire file was read.
func (f *content) whole() bool {
	return int64(len(f.data)) >= f.stat.GetSize()
}

// partly keeps the part of a large file that was already read, so that the next read continues after it.
type partly struct {
	mu   sync.Mutex
	last *content
}

// isPicture reports whether a file has a supported picture format.
func isPicture(file string) bool {
	switch strings.ToLower(path.Ext(slashed(file))) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	}
	return false
}

// readFile reads a file and passes its content to emit. It reads a small file in one call. It streams a large file until it has want
// bytes, and continues after the part in kept.
func readFile(ctx context.Context, env *kit.Env, scope *workspacev1.Scope, file string, want int64, kept *partly, emit func(*content)) error {
	client := workspaceService(env)
	stat, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: scope, Path: file})
	if err != nil {
		return err
	}
	most := int64(readWhole)
	if isPicture(file) {
		most = readImage
	}
	if stat.GetSize() <= most {
		read, err := client.Read(ctx, &workspacev1.ReadRequest{Scope: scope, Path: file, MaxBytes: most})
		if err != nil {
			return err
		}
		stat.Size = read.GetSize()
		emit(&content{stat: stat, data: read.GetData()})
		return nil
	}
	var data []byte
	kept.mu.Lock()
	if last := kept.last; last != nil && last.stat.GetPath() == stat.GetPath() && last.stat.GetStamp() == stat.GetStamp() {
		data = bytes.Clone(last.data)
	}
	kept.mu.Unlock()
	if left := min(want, stat.GetSize()) - int64(len(data)); left > 0 {
		stream, err := client.Stream(ctx, &workspacev1.StreamRequest{Scope: scope, Path: file, Offset: int64(len(data)), Length: &left})
		if err != nil {
			return err
		}
		if err := kit.Each(stream, func(r *workspacev1.StreamResponse) { data = append(data, r.GetChunk()...) }); err != nil {
			return err
		}
	}
	got := &content{stat: stat, data: data}
	kept.mu.Lock()
	kept.last = got
	kept.mu.Unlock()
	emit(got)
	return nil
}

// isText reports whether data is text, or the start of a text.
func isText(data []byte) bool {
	if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
		return false
	}
	// A part can end in the middle of a character.
	for cut := 0; cut < utf8.UTFMax && cut < len(data); cut++ {
		if utf8.Valid(data[:len(data)-cut]) {
			return true
		}
	}
	return len(data) == 0
}

// fileView shows a file: text with syntax colors, a picture, or raw bytes for anything else.
var fileView = component.New(func(c *state.Ctx, props fileProps) element.Node {
	env := kit.Use(c)
	want, setWant := state.UseState(c, int64(readWhole))
	kept := state.UseMemo(c, func() *partly { return &partly{} }, state.OnMount)
	read := kit.UseStream(c, func(ctx context.Context, emit func(*content)) error {
		return readFile(ctx, env, props.scope, props.path, want, kept, emit)
	}, props.path, props.mark, want)
	return kit.Load(read, func(f *content) element.Node {
		if f == nil {
			return kit.Loading("")
		}
		head := joined(baseOf(props.path), kit.Size(float64(f.stat.GetSize())))
		var more element.Node
		if !f.whole() && isText(f.data) {
			more = component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.Quiet(kit.T("Showing the first %s.", kit.Size(float64(len(f.data))))),
				kit.Buttons(kit.Action{Label: kit.T("Show more"), Disabled: read.Pending, Do: func() { setWant(int64(len(f.data)) + readWhole) }}),
			)
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.Edges{Left: 1}})},
			kit.Strong(head), more, contentView(contentProps{file: f, path: props.path}))
	})
})

// contentProps are contentView's props.
type contentProps struct {
	file *content
	path string
}

// contentView draws the part of a file that was read. It renders the content only once, because decoding a picture and coloring a
// text take time.
var contentView = component.New(func(c *state.Ctx, props contentProps) element.Node {
	return state.UseMemo(c, func() element.Node {
		f, name := props.file, baseOf(props.path)
		switch {
		case len(f.data) == 0:
			return kit.Empty(kit.T("The file is empty."))
		case isPicture(props.path) && f.whole():
			return kit.Picture(f.data, name, kit.Fill)
		case !isText(f.data):
			return component.Col(component.Props{Style: kit.Fill},
				kit.Quiet(kit.T("This is not a text file. Its first bytes are shown here.")),
				component.ScrollView(component.ScrollViewProps{Props: component.Props{Label: name, Style: kit.Fill}},
					component.Text(strings.TrimRight(hex.Dump(f.data[:min(len(f.data), readHex)]), "\n"), style.Style{TextWrap: style.WrapNone})),
			)
		case len(f.data) > readColor:
			return longText(string(f.data))
		}
		return component.CodeBlock(component.CodeBlockProps{
			Props: component.Props{
				Focusable: true, Label: name,
				Style: style.Merge(kit.Fill, style.Style{Overflow: style.OverflowScroll, Surface: style.Surface{Material: style.Plain}}),
			},
			Lines: component.Lines{LineNumbers: true},
			Code:  text.ExpandTabs(string(f.data), 4), Language: name,
			Header: element.Fragment(), // The file name is already shown above
		})
	}, state.On(props.file, props.path))
})

// longText shows a text of any length as a list of lines. It draws only the visible lines.
var longText = component.New(func(c *state.Ctx, said string) element.Node {
	theme := state.Use(c, app.Theme)
	lines := state.UseMemo(c, func() []string {
		return strings.Split(strings.TrimSuffix(strings.ReplaceAll(text.ExpandTabs(said, 4), "\r\n", "\n"), "\n"), "\n")
	}, state.On(said))
	wide := len(strconv.Itoa(len(lines)))
	return component.List(component.ListProps[string]{
		Collection: component.Collection[string]{
			Props: component.Props{Label: kit.T("Lines"), Style: kit.Fill}, Items: lines,
			ItemText: func(line string) string { return line },
			Filter:   component.Filter{Show: true, Placeholder: kit.T("Find lines")},
		},
		Render: func(e component.Entry[string]) element.Node {
			return component.Row(component.Props{Gap: 1},
				component.Text(strconv.Itoa(e.Index+1), style.Style{
					Width: style.Cells(wide), TextAlign: style.End, FlexShrink: style.Off, Ink: style.Ink{FG: theme.FGSecondary},
				}),
				component.Text(e.Item, style.Style{TextWrap: style.WrapTruncate, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}),
			)
		},
	})
})

// editorProps are editor's props.
type editorProps struct {
	scope  *workspacev1.Scope
	path   string
	fresh  bool // The file does not exist yet
	drafts *drafts
	saved  func(path string)
}

// source is a file's state when the editor opens.
type source struct {
	text  string
	stamp string // Empty for a file that does not exist yet
	crlf  bool   // The file has Windows line endings, which are restored when it is saved
	kept  bool   // The text has earlier changes that were not saved
}

// editor is the page for editing a file. It keeps unsaved changes until the user saves or discards them, even while the page is
// closed.
var editor = component.New(func(c *state.Ctx, props editorProps) element.Node {
	env := kit.Use(c)
	client := workspaceService(env)
	read := kit.UseQuery(c, func(ctx context.Context) (*source, error) {
		stat, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: props.scope, Path: props.path})
		out := &source{}
		switch {
		case props.fresh && connect.CodeOf(err) == connect.CodeNotFound:
		case err != nil:
			return nil, err
		default:
			got, err := client.Read(ctx, &workspacev1.ReadRequest{Scope: props.scope, Path: props.path, MaxBytes: editMost})
			if err != nil {
				return nil, err
			}
			if !isText(got.GetData()) || !utf8.Valid(got.GetData()) {
				return nil, errorSaid(kit.T("This is not a text file, so you cannot edit it here."))
			}
			out.text, out.stamp = string(got.GetData()), stat.GetStamp()
			if strings.Contains(out.text, "\r\n") {
				out.text, out.crlf = strings.ReplaceAll(out.text, "\r\n", "\n"), true
			}
		}
		if d, ok := props.drafts.get(props.path); ok {
			out.text, out.stamp, out.kept = d.text, d.stamp, true
		}
		return out, nil
	}, props.path)
	return kit.Load(read, func(s *source) element.Node {
		if s == nil {
			return kit.Loading("")
		}
		return editorBody(editorBodyProps{editorProps: props, source: s})
	})
})

// editorBodyProps are editorBody's props.
type editorBodyProps struct {
	editorProps
	source *source
}

var editorBody = component.New(func(c *state.Ctx, props editorBodyProps) element.Node {
	env := kit.Use(c)
	client := workspaceService(env)
	value, setValue := state.UseState(c, props.source.text)
	stamp, setStamp := state.UseState(c, props.source.stamp)
	changed, setChanged := state.UseState(c, props.source.kept)
	saving, setSaving := state.UseState(c, false)
	// The user can keep typing during a save, so latest has the text from the moment the save finishes.
	latest := state.UseRef(c, value)
	latest.Current = value
	set := func(next string) {
		setValue(next)
		if next != value {
			setChanged(true)
			props.drafts.set(props.path, draft{text: next, stamp: stamp})
		}
	}
	write := func(ctx context.Context) error {
		setSaving(true)
		defer setSaving(false)
		text := value
		if props.source.crlf {
			text = strings.ReplaceAll(text, "\n", "\r\n")
		}
		answer, err := client.Write(ctx, &workspacev1.WriteRequest{Scope: props.scope, Path: props.path, Text: text})
		if err != nil {
			return err
		}
		stat, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: props.scope, Path: props.path})
		if err != nil {
			return err
		}
		setStamp(stat.GetStamp())
		if latest.Current == value {
			props.drafts.drop(props.path)
			setChanged(false)
		} else {
			props.drafts.set(props.path, draft{text: latest.Current, stamp: stat.GetStamp()})
		}
		env.Notify(style.Success, kit.T("Saved"), joined(answer.GetPath(), kit.Size(float64(answer.GetSize()))))
		if props.saved != nil {
			props.saved(props.path)
		}
		return nil
	}
	save := func(ctx context.Context) error {
		now, err := client.Stat(ctx, &workspacev1.StatRequest{Scope: props.scope, Path: props.path})
		switch {
		case connect.CodeOf(err) == connect.CodeNotFound:
			return write(ctx) // The file is new, or somebody deleted it and this save creates it again.
		case err != nil:
			return err
		case now.GetStamp() == stamp:
			return write(ctx)
		}
		question := kit.T("%s has changed since you opened it. Saving replaces its current content with your text.", props.path)
		if stamp == "" {
			question = kit.T("The file %s already exists. Saving replaces it with your text.", props.path)
		}
		env.Confirm(kit.Confirmation{Title: kit.T("Replace the file"), Body: question, Tone: style.Danger, Yes: kit.T("Replace"), Run: write})
		return nil
	}
	standing := kit.T("Saved")
	switch {
	case saving:
		standing = kit.T("Saving")
	case changed:
		standing = kit.T("Unsaved changes")
	case stamp == "":
		standing = kit.T("New file")
	}
	var kept element.Node
	if props.source.kept && changed {
		kept = kit.Banner(style.Neutral, kit.T("These are your earlier changes. They are not saved yet."))
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Editor"), Actions: []kit.Action{
		{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: saving || !changed && stamp != "", Run: save},
		{Label: kit.T("Discard changes"), Tone: style.Danger, Hidden: !changed,
			Confirm: kit.T("Discard your changes to %s? The file keeps its last saved content.", baseOf(props.path)),
			Do: func() {
				props.drafts.drop(props.path)
				env.Back()
			}},
		{Label: kit.T("Close"), Do: func() { env.Back() }},
	}},
		short(joined(props.path, standing, kit.T("Ctrl+G opens it in your own editor"))),
		kept,
		component.TextArea(component.TextAreaProps{
			TextField: component.TextField{Field: component.Field[string]{
				Props: component.Props{
					Label: kit.T("File content"), AutoFocus: true, Style: style.Merge(kit.Fill, style.Style{TextWrap: style.WrapNone}),
				},
				Value: state.Bind(value, set),
			}},
			Lines: component.Lines{LineNumbers: true}, Rows: 3, ExternalEditor: true,
			OnEditorError: func(err error) { env.Notify(style.Danger, kit.T("Your editor could not be opened"), kit.Said(err)) },
		}),
	)
})
