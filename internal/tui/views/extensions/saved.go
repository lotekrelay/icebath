package extensions

import (
	"bytes"
	"context"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// savedPage is the number of session messages to search at a time.
const savedPage = 200

// savedRow is a file from a session's tool result.
type savedRow struct {
	file    *toolsv1.SavedFile
	message *sessionsv1.Message
}

// savedRows is the saved files in a session's newest messages.
type savedRows struct {
	rows []savedRow
	more bool // The session has older messages
}

// savedTab lists the files that tools in the chat's session saved on the server, and lets the user read any other saved file by its
// path.
var savedTab = component.New(func(c *state.Ctx, d desk) element.Node {
	session := kit.UseSession(c)
	most, setMost := state.UseState(c, savedPage)
	found := kit.UseQuery(c, func(ctx context.Context) (*savedRows, error) {
		if session.ID == "" {
			return nil, nil
		}
		limit := int32(most)
		answer, err := sessionsv1connect.NewSessionServiceClient(d.env.Conn()).Page(ctx, &sessionsv1.PageRequest{
			Id: session.ID, Profile: session.Profile, View: "all", Limit: &limit, Latest: true, IncludeLineage: true,
		})
		if err != nil {
			return nil, err
		}
		out := &savedRows{more: answer.GetHasMore()}
		for _, m := range answer.GetMessages() {
			for _, f := range m.GetResult().GetSaved() {
				out.rows = append(out.rows, savedRow{file: f, message: m})
			}
		}
		slices.Reverse(out.rows)
		return out, nil
	}, session.ID, session.Profile, most)
	read := func(request *toolsv1.SavedRequest) {
		d.env.Push(path.Base(request.GetPath()), savedReader(savedReaderProps{desk: d, session: request.GetSessionId(),
			profile: request.GetProfile(),
			message: request.GetMessage(), path: request.GetPath(), offset: request.GetOffset(), limit: request.GetLimit()}))
	}
	about := kit.T("The chat does not have a session yet. To read a file from another session, enter the session, the message " +
		"and the path.")
	if session.ID != "" {
		about = kit.T("Files that tools in this chat's session saved on the server, such as output that was too large to show.")
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Saved output"), About: about, Actions: []kit.Action{
		{Label: kit.T("Read by path"), Key: "p", Do: func() {
			d.env.Ask(kit.T("Read a saved output"), kit.FormProps{
				Message: &toolsv1.SavedRequest{Profile: kit.Or(d.profile, session.Profile), SessionId: session.ID}, Yes: kit.T("Read"),
				Labels: map[string]string{"session_id": kit.T("Session"), "message": kit.T("Message"), "path": kit.T("Path"),
					"offset": kit.T("Start at"), "limit": kit.T("Maximum to read")},
				Hints: map[string]string{
					"session_id": kit.T("The session where the tool ran. Enter its ID."),
					"message":    kit.T("The number of the message with the tool's result."),
					"path":       kit.T("The path from the tool's result."),
					"offset":     kit.T("Bytes to skip at the start."),
					"limit":      kit.T("Bytes to read. Leave it empty to read the rest of the file."),
				},
				OnSubmit: func(_ context.Context, m proto.Message) error { read(m.(*toolsv1.SavedRequest)); return nil },
			})
		}},
		{Label: kit.T("Search older messages"), Key: "m", Hidden: found.Value == nil || !found.Value.more,
			Do: func() { setMost(most + 2*savedPage) }},
		{Label: kit.T("Reload"), Key: "r", Hidden: session.ID == "", Do: found.Reload},
	}}, kit.Load(found, func(r *savedRows) element.Node {
		var rows []savedRow
		if r != nil {
			rows = r.rows
		}
		return kit.Table(kit.TableProps[savedRow]{
			Label: kit.T("Saved outputs"), Items: rows,
			Empty: kit.T("No saved output was found in the searched messages."),
			Key: func(s savedRow) string {
				return strconv.FormatInt(s.message.GetId(), 10) + "\n" + s.file.GetField() + "\n" + s.file.GetPath()
			},
			Columns: []kit.Column[savedRow]{
				{Title: kit.T("When"), Width: 16, Text: func(s savedRow) string { return short(s.message.GetTime()) }},
				{Title: kit.T("Tool"), Width: style.Fr(1), Text: func(s savedRow) string { return s.message.GetToolName() }},
				{Title: kit.T("Kind"), Width: 10, Text: func(s savedRow) string { return kit.Enum(s.file.GetKind()) }},
				{Title: kit.T("Characters"), Width: 12, Align: style.End,
					Text: func(s savedRow) string { return count(int(s.file.GetChars())) }},
				{Title: kit.T("Path"), Width: style.Fr(3), Quiet: true, Text: func(s savedRow) string { return s.file.GetPath() }},
			},
			OnOpen: func(s savedRow) {
				read(&toolsv1.SavedRequest{Profile: session.Profile, SessionId: session.ID, Message: s.message.GetId(),
					Path: s.file.GetPath()})
			},
		})
	}))
})

type savedReaderProps struct {
	desk
	session, profile string
	message          int64
	path             string
	offset, limit    int64
}

// savedRead is the part of a saved file that has been read.
type savedRead struct {
	data    []byte
	size    int64 // Size of the whole file
	kind    string
	done    bool
	expired string // Explains why the file no longer exists
}

// savedReader reads a saved file and shows it as text or as a picture.
var savedReader = component.New(func(c *state.Ctx, props savedReaderProps) element.Node {
	d := props.desk
	read := kit.UseStream(c, func(ctx context.Context, emit func(*savedRead)) error {
		stream, err := d.tools().Saved(ctx, &toolsv1.SavedRequest{Profile: props.profile, SessionId: props.session, Message: props.message,
			Path: props.path, Offset: props.offset, Limit: props.limit})
		if err != nil {
			return err
		}
		var now savedRead
		return kit.Each(stream, func(part *toolsv1.SavedResponse) {
			next := now
			next.data = append(now.data, part.GetData()...)
			next.size, next.kind = max(now.size, part.GetSize()), kit.Or(now.kind, part.GetMimeType())
			next.done, next.expired = part.GetDone(), part.GetExpired()
			now = next
			emit(&next)
		})
	}, props.session, props.profile, props.message, props.path, props.offset, props.limit)
	text := state.UseMemo(c, func() []string {
		if read.Value == nil || !read.Value.done || !utf8.Valid(read.Value.data) {
			return nil
		}
		return strings.Split(strings.ReplaceAll(strings.TrimRight(string(read.Value.data), "\n"), "\r\n", "\n"), "\n")
	}, state.On(read.Value))
	now := read.Value
	whole := now != nil && now.done && now.expired == ""
	return kit.Body(kit.BodyProps{About: props.path, Actions: []kit.Action{
		{Label: kit.T("Copy the text"), Key: "y", Disabled: !whole || text == nil, Do: func() { d.env.Copy(string(now.data)) }},
		{Label: kit.T("Save on this computer"), Key: "s", Disabled: !whole,
			Do: func() { saveHere(d.env, path.Base(props.path), now.data) }},
	}}, kit.Load(read, func(r *savedRead) element.Node {
		switch {
		case r == nil:
			return kit.Loading("")
		case r.expired != "":
			return kit.Empty(r.expired)
		case !r.done:
			return kit.Loading(kit.T("%s of %s read", kit.Size(float64(len(r.data))), kit.Size(float64(r.size))))
		case strings.HasPrefix(r.kind, "image/"):
			return pictureFile(pictureFileProps{data: r.data, label: path.Base(props.path)})
		case text != nil:
			return column(kit.Quiet(kit.T("%s, %s", kit.Size(float64(r.size)), r.kind)),
				component.Stream(component.StreamProps{Props: component.Props{Label: kit.T("Saved output"), Style: kit.Fill}, Content: text,
					ANSI: true, Search: component.Filter{Show: true}, Lines: component.Lines{LineNumbers: true}}))
		}
		return kit.Empty(kit.T("This file (%s, %s) cannot be shown as text. Save it on this computer to open it.",
			kit.Size(float64(r.size)), r.kind))
	}))
})

type pictureFileProps struct {
	data  []byte
	label string
}

// pictureFile shows a picture at the largest size that fits the room.
var pictureFile = component.New(func(c *state.Ctx, props pictureFileProps) element.Node {
	return component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
		return picture(pictureProps{data: bytes.Clone(props.data), label: props.label, room: size})
	})
})

// environment is the server's rules for a client's environment, and the variables this program sends under them.
type environment struct {
	host  string
	rules *toolsv1.ClientEnvRulesResponse
	sent  *icebath.Environment
}

// environmentTab shows which of this program's environment variables go to the server with a new session.
var environmentTab = component.New(func(c *state.Ctx, d desk) element.Node {
	asked := kit.UseQuery(c, func(ctx context.Context) (*environment, error) {
		host, _ := os.Hostname()
		rules, err := d.tools().ClientEnvRules(ctx, &toolsv1.ClientEnvRulesRequest{Profile: d.profile, ClientHost: host})
		if err != nil {
			return nil, err
		}
		sent, err := d.env.Client.Environment(ctx, d.profile)
		if err != nil {
			return nil, err
		}
		return &environment{host: host, rules: rules, sent: sent}, nil
	}, d.profile)
	return kit.Body(kit.BodyProps{
		Plain: true, Group: kit.T("Environment"),
		About: kit.T("A new session gets some of this program's environment variables, so that its commands can find your tools. " +
			"Secrets never leave this program."),
		Actions: []kit.Action{
			{Label: kit.T("Send other variables"), Key: "s", Do: func() { d.open(kit.SettingsView, "terminal.client_env_passthrough") }},
			{Label: kit.T("Reload"), Key: "r", Do: asked.Reload},
		},
	}, kit.Load(asked, func(e *environment) element.Node {
		names := make([]string, 0, len(e.sent.Env))
		for name := range e.sent.Env {
			names = append(names, name)
		}
		slices.Sort(names)
		where := kit.T("A different computer from the server. Only variables that change session behavior are sent.")
		if e.rules.GetLocal() {
			where = kit.T("The same computer as the server. Commands run with the tools from your environment.")
		}
		sent := kit.Or(list(names), kit.T("None"))
		var over, launched element.Node
		if e.sent.Over {
			over = kit.Banner(style.Warning, kit.T("This program has more variables to send than a session accepts, so it does not send any."))
		}
		if e.sent.Launched {
			launched = kit.Banner(style.Primary, kit.T("icebath started this program, so its sessions do not ask any questions."))
		}
		casing := kit.T("Case-sensitive")
		if e.rules.GetAnyCase() {
			casing = kit.T("Not case-sensitive")
		}
		return scroll(over, launched,
			kit.Section(kit.T("Sent by this program"), kit.Facts(
				kit.Fact{Label: kit.T("Computer"), Value: e.host},
				kit.Fact{Label: kit.T("Location"), Value: where},
				kit.Fact{Label: kit.T("Variables"), Value: sent},
			)),
			kit.Section(kit.T("Server rules"), kit.Facts(
				kit.Fact{Label: kit.T("Always sent"), Value: list(e.rules.GetBehaviour())},
				kit.Fact{Label: kit.T("Sent by name"), Value: list(e.rules.GetNames())},
				kit.Fact{Label: kit.T("Sent by prefix"), Value: list(e.rules.GetPrefixes())},
				kit.Fact{Label: kit.T("Treated as secret"), Value: list(e.rules.GetSecret()),
					Hint: kit.T("A variable is never sent if its name contains one of these.")},
				kit.Fact{Label: kit.T("Show that icebath started it"), Value: list(e.rules.GetLaunched())},
				kit.Fact{Label: kit.T("Variable names"), Value: casing},
				kit.Fact{Label: kit.T("Maximum variables"), Value: kit.Number(e.rules.GetMaxNames())},
				kit.Fact{Label: kit.T("Maximum total characters"), Value: kit.Number(e.rules.GetMaxChars())},
			)))
	}))
})
