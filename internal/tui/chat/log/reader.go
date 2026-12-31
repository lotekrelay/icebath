package log

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// aboutOf returns what the reader is opened with for a row: the ID of the stored message, or of the call when its result is not stored
// yet. It is empty for a row that has nothing more to read.
func aboutOf(r *row) string {
	m := r.message
	switch r.kind {
	case callRow:
		if m = r.result; m == nil {
			return ""
		}
		if m.GetId() == 0 {
			return "call:" + m.GetToolCallId()
		}
	case askedRow, answerRow, summaryRow, eventRow, heardRow, saidRow, steerRow:
		if lines(r.text, proseWidth) <= longAnswer && len(m.GetMedia()) == 0 {
			return "" // All of it shows.
		}
	default:
		return ""
	}
	if m.GetId() == 0 {
		return ""
	}
	return strconv.FormatInt(m.GetId(), 10)
}

// Reader shows one long result from start to end.
func Reader() element.Node { return readerView() }

var readerView = component.View(func(c *state.Ctx) element.Node {
	chat := state.Use(c, thread.Current)
	return reading(chat.About).Key(chat.About)
})

// reading finds what the reader was opened for in the transcript and asks the server for the whole of it.
var reading = component.New(func(c *state.Ctx, about string) element.Node {
	chat := state.Use(c, thread.Current)
	id, _ := strconv.ParseInt(about, 10, 64)
	callID, isCall := strings.CutPrefix(about, "call:")
	var here *sessionsv1.Message
	var call *sessionsv1.ToolCall
	if now, has := chat.Now(); has {
		for _, e := range now.Entries() {
			if m := e.Message; m != nil && (id != 0 && m.GetId() == id || isCall && m.GetToolCallId() == callID) {
				here = m
			}
		}
		if here.GetToolCallId() != "" {
			for _, e := range now.Entries() {
				for _, made := range e.Message.GetToolCalls() {
					if made.GetId() == here.GetToolCallId() {
						call = made
					}
				}
			}
		}
	}
	id = max(id, here.GetId())
	whole := link.Load(c, func(ctx context.Context, conn link.Conn) (*sessionsv1.Message, error) {
		if id == 0 {
			return nil, nil
		}
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Expand(ctx, &sessionsv1.ExpandRequest{Id: chat.ID, Profile: chat.Profile, Message: id, Lineage: true})
		return got.GetMessage(), err
	}, chat.ID, chat.Profile, id)
	// What the transcript has shows until the whole of it arrived, stays when that fails, and is all there is of a message that is not stored
	// yet.
	m, has := whole.Value()
	if id == 0 || m == nil {
		m = here
	}
	if m == nil {
		_, open := chat.Now()
		switch {
		case isCall && (!open || chat.Busy()):
			return ui.Status(ui.Working, "The result has not arrived yet.")
		case id != 0 && !has:
			return ui.Show(whole, func(*sessionsv1.Message) element.Node { return nil })
		}
		return ui.Status(ui.Attention, "This message is no longer part of the conversation.")
	}
	var fault element.Node
	if err := whole.Err(); err != nil {
		fault = ui.Status(ui.Failed, "This is what the transcript has of it. "+link.Sentence(err))
	}
	return component.Col(component.Props{Style: ui.Fill}, fault, document(documentProps{m, call}).Key(strconv.FormatInt(m.GetId(), 10)))
})

type documentProps struct {
	message *sessionsv1.Message
	call    *sessionsv1.ToolCall
}

// load is how far a saved file was read.
type load struct {
	path    string
	data    []byte
	size    int64
	mime    string
	expired string
}

// document shows a message in full, and the files its result saved.
var document = component.New(func(c *state.Ctx, p documentProps) element.Node {
	chat, l, program := state.Use(c, thread.Current), state.Use(c, link.Current), state.Use(c, app.Current)
	m := p.message
	d := state.UseMemo(c, func() content { return documentOf(p, chat.State().GetDirectory()) }, state.On(m, p.call, chat.State().GetDirectory()))
	saved := m.GetResult().GetSaved()
	first := wholeOf(m.GetResult())
	if first == "" && len(d.pictures) > 0 && len(d.pictures[0].data) == 0 {
		first = d.pictures[0].path
	}
	if first != "" && m.GetId() == 0 {
		first = "" // The server gives a file for a stored message.
	}
	picked, pick := state.UseState(c, first)
	plain, look := state.UseState(c, false)
	numbers, count := state.UseState(c, d.number > 0)

	file := link.Task(c, link.Job[string, load]{Name: "Read the saved file", Inline: true, Run: func(ctx context.Context, w *icebath.Client, path string, tell func(load)) (link.Outcome, error) {
		read := link.Drain(func(ctx context.Context, conn link.Conn, path string) (icebath.Stream[toolsv1.SavedResponse], error) {
			return toolsv1connect.NewToolServiceClient(conn).Saved(ctx, &toolsv1.SavedRequest{Profile: chat.Profile, SessionId: chat.ID, Message: m.GetId(), Path: path})
		}, func(path string, now load, part *toolsv1.SavedResponse) (load, *link.Outcome) {
			now.path, now.data = path, append(now.data, part.GetData()...)
			now.size, now.mime, now.expired = max(now.size, part.GetSize()), cmp.Or(part.GetMimeType(), now.mime), part.GetExpired()
			switch {
			case now.expired != "":
				return now, &link.Outcome{Tone: link.Broke, Said: now.expired}
			case part.GetDone():
				return now, &link.Outcome{}
			}
			return now, nil
		})
		out, err := read(ctx, w, path, tell)
		if ctx.Err() != nil {
			return link.Outcome{}, nil // The person turned to something else.
		}
		return out, err
	}})
	// One file is read at a time, so another waits until the reading of the one before it stopped.
	asked := state.UseRef(c, "")
	state.UseEffect(c, func() state.Cleanup {
		switch {
		case asked.Current == picked:
		case file.Pending():
			file.Cancel()
		case picked != "":
			asked.Current = picked
			file.Run(picked)
		default:
			asked.Current = ""
		}
		return nil
	}, state.On(picked, file.Pending()))
	state.UseEffect(c, func() state.Cleanup { return file.Cancel }, state.OnMount)

	got := file.State()
	if got.path != picked {
		got = load{}
	}
	picture := strings.HasPrefix(got.mime, "image/")
	outcome, over := file.Outcome()
	// The saved whole of a structured result is JSON, which reads as what it holds.
	inside := state.UseMemo(c, func() *content {
		if picked == "" || picked != wholeOf(m.GetResult()) || !over || !outcome.OK() {
			return nil
		}
		value := parsed(string(got.data))
		if value == nil {
			return nil
		}
		all := contentOf(p.call, &sessionsv1.Message{Role: m.GetRole(), ToolName: m.GetToolName(), ToolCallId: m.GetToolCallId(), Failed: m.GetFailed(), Media: m.GetMedia(),
			Result: &toolsv1.ToolResult{Kind: m.GetResult().GetKind(), Error: m.GetResult().GetError(), Data: value}}, chat.State().GetDirectory())
		return &all
	}, state.On(picked, over, len(got.data), m))
	asFile := picked != "" && inside == nil
	if inside != nil {
		d = *inside
	}
	body := state.UseMemo(c, func() string {
		if asFile {
			if picture {
				return ""
			}
			return strings.TrimRight(strings.ToValidUTF8(string(got.data), "�"), "\n")
		}
		return d.whole()
	}, state.On(picked, asFile, len(got.data), picture, m, p.call))
	typed := !asFile && !d.terminal && (d.patch != "" || d.prose || d.items != nil || d.facts != nil || d.todos != nil || len(d.pictures) > 0 || d.language != "")

	all := ui.Can("Copy all", "c", func() {
		if err := program.Clipboard().Write(text.Strip(body)); err != nil {
			l.Tell(link.Notice{ID: "copy", Tone: link.Broke, Title: "Nothing was copied", Body: err.Error()})
			return
		}
		l.Tell(link.Notice{ID: "copy", Tone: link.Good, Title: "Copied", Body: plural(lineCount(body), "line")})
	})
	var commands []ui.Command
	if body != "" {
		commands = append(commands, all)
	}
	if typed {
		label := "As text, to search"
		if plain {
			label = "As it was"
		}
		commands = append(commands, ui.Can(label, "t", func() { look(!plain) }))
	}
	if body != "" && (!typed || plain) {
		label := "Number the lines"
		if numbers {
			label = "No numbers"
		}
		commands = append(commands, ui.Can(label, "n", func() { count(!numbers) }))
	}
	if picked != "" {
		commands = append(commands, ui.Can("What the agent got", "s", func() { pick("") }))
	}
	for i, f := range saved {
		if f.GetPath() != picked && m.GetId() != 0 && i < 9 {
			commands = append(commands, ui.Can(savedName(m.GetResult(), f), strconv.Itoa(i+1), func() { pick(f.GetPath()) }))
		}
	}
	about := label(p.call).GetPreview()
	open, links := useLinks(c, about+"\n"+body)
	commands = append(commands, open...)
	ui.UseCommands(c, commands...)

	title := cmp.Or(label(p.call).GetText(), worded(m.GetToolName()), map[sessionsv1.Role]string{sessionsv1.Role_ROLE_USER: "Your message", sessionsv1.Role_ROLE_ASSISTANT: "Answer"}[m.GetRole()], "Message")
	facts := []string{}
	if d.status != "" {
		facts = append(facts, d.status)
	}
	if picked != "" {
		facts = []string{savedName(m.GetResult(), fileAt(saved, picked))}
		if size := max(got.size, int64(len(got.data))); size > 0 {
			facts = append(facts, link.Words(c).Size(float64(size)))
		}
		if body != "" {
			facts = append(facts, plural(lineCount(body), "line"))
		}
	}
	var progress element.Node
	switch {
	case picked == "":
	case file.Pending():
		line := "Reading"
		if got.size > 0 {
			line += " " + strconv.Itoa(int(100*int64(len(got.data))/got.size)) + "%"
		}
		progress = ui.Status(ui.Working, line)
	case over && !outcome.OK():
		progress = ui.Status(ui.Failed, outcome.Text())
	}

	var shown element.Node
	switch {
	case picture && !file.Pending():
		shown = pane(title, pictureView(pictureProps{title, string(got.data), 0}))
	case asFile && over && !outcome.OK() && body == "":
	case typed && !plain:
		shown = pane(title, wholeView(share{d, ""}))
	case body == "" && asFile:
	default:
		shown = lineView(lineProps{body, numbers, d.number})
	}
	var subject element.Node
	if about != "" {
		subject = ui.Quiet(about, style.Style{MaxHeight: 2, Overflow: style.OverflowHidden, FlexShrink: style.Off})
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}),
		component.Col(component.Props{FlexShrink: style.Off, MinWidth: style.Zero},
			component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, ui.Title(title, ui.Line, ui.Fill), ui.Quiet(strings.Join(facts, " · "), ui.Line, style.Style{FlexShrink: style.Off})),
			subject, progress, keyLine(commands, true)), shown, links)
})

// documentOf reads a message in full.
func documentOf(p documentProps, dir string) content {
	m := p.message
	if m.GetRole() == sessionsv1.Role_ROLE_TOOL {
		return contentOf(p.call, m, dir)
	}
	d := content{text: words(m), prose: m.GetRole() != sessionsv1.Role_ROLE_USER || m.GetSummary()}
	if m.GetRole() == sessionsv1.Role_ROLE_USER && !m.GetSummary() {
		d.text = cmp.Or(m.GetText(), d.text)
	}
	for i, media := range m.GetMedia() {
		if strings.HasPrefix(media.GetMimeType(), "image/") {
			d.pictures = append(d.pictures, picture{name: "Image " + strconv.Itoa(i+1), data: media.GetData()})
		}
	}
	d.status = linesOf(d.text)
	return d
}

func fileAt(all []*toolsv1.SavedFile, path string) *toolsv1.SavedFile {
	for _, f := range all {
		if f.GetPath() == path {
			return f
		}
	}
	return &toolsv1.SavedFile{Path: path}
}

// savedName says what a saved file holds.
func savedName(result *toolsv1.ToolResult, f *toolsv1.SavedFile) string {
	switch {
	case f.GetKind() == toolsv1.SavedKind_SAVED_KIND_REPEATED:
		return "The earlier output"
	case f.GetPath() == wholeOf(result):
		return "The whole output"
	}
	path := f.GetPath()
	return path[strings.LastIndexAny(path, `/\`)+1:]
}

// pane scrolls what is drawn as it was, and has the keyboard as the reader opens.
func pane(title string, body element.Node) element.Node {
	return paneView(paneProps{title}, body)
}

type paneProps struct{ title string }

var paneView = component.New(func(c *state.Ctx, p paneProps) element.Node {
	host := state.UseRef[*element.Host](c, nil)
	ui.UseArrival(c, func() ui.Target { return host.Current })
	props := component.ScrollViewProps{}
	props.Ref, props.Label, props.Style = host, p.title, ui.Fill
	return component.ScrollView(props, component.Selectable(component.SelectableProps{Props: component.Props{MinWidth: style.Zero, FlexShrink: style.Off}}, element.Children(c)...))
})

// wholeView draws all of a result.
var wholeView = component.New(func(c *state.Ctx, p share) element.Node {
	t, d := state.Use(c, app.Theme), &p.content
	var all []element.Node
	add := func(n element.Node) { all = append(all, n) }
	if d.fault != "" {
		add(component.Text(d.fault, ui.Prose, style.Style{FG: t.Danger}))
	}
	if d.patch != "" {
		add(diffView(d.patch, d.file))
	}
	switch {
	case d.text == "":
	case d.terminal:
		add(tail(tailProps{d.text, lineCount(d.text)}))
	case d.number > 0 || d.language != "":
		add(source(sourceProps{d.text, d.language, d.number, 0}))
	case d.prose:
		add(prose(proseProps{text: d.text}))
	default:
		add(component.Text(d.text, ui.Prose))
	}
	for _, i := range d.items {
		add(itemView(itemProps{i, 0}))
	}
	if d.facts != nil {
		add(ui.Sheet(d.facts...))
	}
	if d.todos != nil {
		add(todoLines(d.todos, 0))
	}
	for _, pic := range d.pictures {
		if len(pic.data) > 0 {
			add(pictureView(pictureProps{pic.name, string(pic.data), 24}))
		}
	}
	for _, note := range d.notes {
		add(ui.Quiet(note, ui.Prose))
	}
	return component.Col(component.Props{Gap: 1, MinWidth: style.Zero}, all...)
})

type lineProps struct {
	text    string
	numbers bool
	first   int // The number of the first line, when it is not 1.
}

// lineView shows lines with a search, from the first one.
var lineView = component.New(func(c *state.Ctx, p lineProps) element.Node {
	host := state.UseRef[*element.Host](c, nil)
	at, scroll := state.UseState(c, style.Point{Y: -1}) // A place other than the start makes the stream begin there and not at its end.
	ui.UseArrival(c, func() ui.Target { return host.Current })
	lines := state.UseMemo(c, func() []string { return strings.Split(p.text, "\n") }, state.On(p.text))
	props := component.StreamProps{Content: lines, ANSI: true, Search: component.Filter{Show: true, Placeholder: "Search with /, Enter goes to the next"}}
	props.Ref, props.Label, props.Scroll, props.TextWrap = host, "The whole text", state.Bind(at, scroll), style.WrapChar
	props.Style = style.Merge(ui.Fill, style.Style{TextWrap: style.WrapChar})
	if props.LineNumbers = p.numbers && p.first <= 1; p.numbers && p.first > 1 {
		props.Gutter = func(line int) element.Node {
			return ui.Quiet(strconv.Itoa(p.first+line), style.Style{Ornament: style.On})
		}
	}
	return component.Stream(props)
})
