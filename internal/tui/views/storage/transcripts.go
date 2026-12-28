package storage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// askTranscripts asks how to read the full transcripts for the export form's sessions, then opens them.
func askTranscripts(env *kit.Env, s *saving) {
	env.Ask(kit.T("View full transcripts"), kit.FormProps{
		Message: &sessionsv1.ExportRequest{Capped: true}, Only: []string{"lineage", "merged", "capped"}, Yes: kit.T("View"),
		Labels: map[string]string{
			"lineage": kit.T("Include earlier sessions"), "merged": kit.T("Whole conversations"), "capped": kit.T("Refuse very long sessions"),
		},
		Hints: map[string]string{
			"lineage": kit.T("A session that continues after a summary comes with its earlier sessions."),
			"merged":  kit.T("Each conversation becomes one transcript, with the messages from all of its sessions in order."),
			"capped":  kit.T("You can change the maximum length under \"Export limit\" in the settings."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*sessionsv1.ExportRequest)
			filter, err := s.filter(ctx, env)
			if err != nil {
				return err
			}
			if filter == nil {
				filter = &sessionsv1.Filter{IncludeArchived: true}
			}
			if f := s.form.Get(); f.take == takeOne {
				if f.session.id == "" {
					return errors.New(kit.T("Choose the session to export first."))
				}
				found, err := stored(env).Resolve(ctx, &sessionsv1.ResolveRequest{Ref: f.session.id, Profile: s.profile})
				if err != nil {
					return err
				}
				filter = &sessionsv1.Filter{Ids: []string{found.GetSession().GetId()}, IncludeArchived: true, IncludeHidden: true,
					IncludeChildren: true, IncludeEmpty: true}
			}
			filter.Profile = s.profile
			request.Filter = filter
			answer, err := stored(env).Export(ctx, request)
			if err != nil {
				return err
			}
			env.Push(kit.T("Full transcripts"), transcripts(transcriptsProps{all: answer.GetTranscripts(), selected: state.NewStore("")}))
			return nil
		},
	})
}

// transcriptsProps are the props of transcripts.
type transcriptsProps struct {
	all      []*sessionsv1.Transcript
	selected *state.Store[string]
}

// transcriptColumns returns the columns for a transcripts table.
func transcriptColumns() []kit.Column[*sessionsv1.Transcript] {
	return []kit.Column[*sessionsv1.Transcript]{
		{Title: kit.T("Session"), Width: style.Fr(3), Text: func(t *sessionsv1.Transcript) string { return titleOf(t.GetSession()) }},
		{Title: kit.T("Profile"), Width: 14, Text: func(t *sessionsv1.Transcript) string { return t.GetSession().GetProfile() }},
		{Title: kit.T("Messages"), Width: 11, Align: style.End, Text: func(t *sessionsv1.Transcript) string { return count(int64(len(t.GetMessages()))) }},
		{Title: kit.T("Size"), Width: 10, Align: style.End, Text: func(t *sessionsv1.Transcript) string { return kit.Size(float64(proto.Size(t))) }},
		{Title: kit.T("Last used"), Width: 18, Text: func(t *sessionsv1.Transcript) string { return kit.Short(usedAt(t.GetSession())) }},
	}
}

// transcriptKey returns a transcript's unique key.
func transcriptKey(t *sessionsv1.Transcript) string {
	return t.GetSession().GetProfile() + "/" + t.GetSession().GetId()
}

// transcripts lists the transcripts from an export. The user can read them, save them to this computer or copy them to a profile.
var transcripts = component.New(func(c *state.Ctx, props transcriptsProps) element.Node {
	env := kit.Use(c)
	selected := rowsOf(c, props.selected, props.all, transcriptKey)
	copyTo := func(all []*sessionsv1.Transcript) func() {
		return func() {
			env.Push(kit.T("Copy sessions"), incoming(incomingProps{all: all, at: newArriving(env, true)}))
		}
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Everything the server has about these sessions. You can save them to a file and import it on any icebath server."),
		Actions: []kit.Action{
			{Label: kit.T("Save all to this computer"), Key: "s", Primary: true, Disabled: len(props.all) == 0, Do: func() { saveTranscripts(env, props.all) }},
			{Label: kit.T("Copy all to a profile"), Key: "p", Disabled: len(props.all) == 0, Do: copyTo(props.all)},
		},
	},
		focused(kit.Table(kit.TableProps[*sessionsv1.Transcript]{
			Label: kit.T("Transcripts"), Items: props.all, Key: transcriptKey, Selected: selected, Filter: len(props.all) > 10,
			Empty: kit.T("No session matches."), Columns: transcriptColumns(),
			OnOpen: func(t *sessionsv1.Transcript) { openTranscript(env, t) },
			Actions: func(t *sessionsv1.Transcript) []kit.Action {
				one := []*sessionsv1.Transcript{t}
				return []kit.Action{
					{Label: kit.T("Save this transcript"), Key: "e", Do: func() { saveTranscripts(env, one) }},
					{Label: kit.T("Copy this transcript to a profile"), Key: "c", Do: copyTo(one)},
				}
			},
		})),
	)
})

// openTranscript shows a transcript on a separate page.
func openTranscript(env *kit.Env, t *sessionsv1.Transcript) {
	parts := []kit.Tab{{ID: "messages", Label: kit.T("Messages"), Content: focused(messages(t.GetMessages()))}}
	if t.GetSystemPrompt() != "" {
		parts = append(parts, kit.Tab{ID: "system", Label: kit.T("System prompt"),
			Content: focused(lines(kit.T("System prompt"), strings.Split(t.GetSystemPrompt(), "\n")))})
	}
	parts = append(parts, kit.Tab{ID: "about", Label: kit.T("About"), Content: scroll(
		kit.Facts(
			kit.Fact{Label: kit.T("Available tools"), Value: strings.Join(t.GetTools(), ", ")},
			kit.Fact{Label: kit.T("Included sessions"), Value: strings.Join(t.GetSegments(), ", ")},
		),
		kit.DetailOf(t.GetSession()),
	)})
	env.Push(titleOf(t.GetSession()), kit.Body(kit.BodyProps{}, tabs(tabsProps{at: state.NewStore("messages"), all: parts})))
}

// lines shows text line by line. The user can scroll, search, select and copy it.
func lines(label string, content []string) element.Node {
	return component.Stream(component.StreamProps{
		Props:   component.Props{Label: label, Style: style.Merge(kit.Fill, style.Style{TextWrap: style.WrapWord})},
		Content: content, ANSI: true, Search: component.Filter{Show: true},
	})
}

// messages shows a conversation's messages in order.
func messages(all []*sessionsv1.Message) element.Node {
	var out []string
	head := func(name string, m *sessionsv1.Message) {
		when := ""
		if m.GetTime() != nil {
			when = "  \x1b[2m" + kit.Short(at(m.GetTime())) + "\x1b[0m"
		}
		out = append(out, "\x1b[1m"+name+"\x1b[0m"+when)
	}
	add := func(content string) {
		if content = strings.TrimRight(text.Strip(content), "\n"); content != "" {
			out = append(out, strings.Split(content, "\n")...)
		}
	}
	for _, m := range all {
		switch m.GetRole() {
		case sessionsv1.Role_ROLE_USER:
			head(kit.T("You"), m)
		case sessionsv1.Role_ROLE_TOOL:
			head(kit.T("Result from %s", kit.Or(m.GetToolName(), kit.T("a tool"))), m)
		case sessionsv1.Role_ROLE_SYSTEM:
			head(kit.T("System"), m)
		default:
			head(kit.T("Agent"), m)
		}
		add(kit.Or(m.GetShown(), m.GetText()))
		for _, call := range m.GetToolCalls() {
			add(kit.T("Used %s with %s", call.GetName(), kit.Or(call.GetShown(), call.GetArguments())))
		}
		out = append(out, "")
	}
	if len(out) == 0 {
		return kit.Empty(kit.T("There are no messages."))
	}
	return lines(kit.T("Messages"), out)
}

// saveTranscripts asks for a file on this computer and writes transcripts to it in the import format.
func saveTranscripts(env *kit.Env, all []*sessionsv1.Transcript) {
	name := "icebath-sessions-" + time.Now().Format("2006-01-02-150405") + ".json"
	env.Prompt(kit.Prompt{
		Title: kit.T("Save the transcripts"), Label: kit.T("File on this computer"), Yes: kit.T("Save"),
		Hint:  kit.T("The file has the unchanged messages, including any keys and passwords in them."),
		Value: filepath.Join(env.Folder, name),
		Submit: func(_ context.Context, value string) error {
			content, err := protojson.MarshalOptions{Multiline: true, Indent: " "}.Marshal(&sessionsv1.ExportResponse{Transcripts: all})
			if err != nil {
				return err
			}
			path := env.ExpandPath(value)
			if err := writeNew(path, content); err != nil {
				return err
			}
			env.Notify(style.Success, kit.T("Saved"), path)
			return nil
		},
	})
}

// writeNew creates a file that only this account can read.
func writeNew(path string, content []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return errors.New(kit.T("There is already a file at %s. Choose another name.", path))
	}
	if err == nil {
		_, err = file.Write(content)
		err = errors.Join(err, file.Close())
	}
	if err != nil {
		return errors.New(kit.T("The file %s could not be written: %s.", path, reason(err)))
	}
	return nil
}

// reason returns the cause of a file error without the file's path.
func reason(err error) string {
	if failed, ok := errors.AsType[*fs.PathError](err); ok {
		return failed.Err.Error()
	}
	return err.Error()
}

// readTranscripts asks for a transcript file on this computer and shows its contents before the import.
func readTranscripts(env *kit.Env, profile string) {
	env.PickFile(kit.FilePick{Title: kit.T("File with transcripts"), Extensions: []string{".json"}, Pick: func(_ context.Context, path string) error {
		content, err := os.ReadFile(path)
		if err != nil {
			return errors.New(kit.T("The file %s could not be read: %s.", path, reason(err)))
		}
		answer := &sessionsv1.ExportResponse{}
		if err := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(content, answer); err != nil || len(answer.GetTranscripts()) == 0 {
			return errors.New(kit.T("This file does not have any transcripts. Choose a file saved from \"View full transcripts\". To restore a JSONL export, use \"Restore an export\"."))
		}
		arriving := newArriving(env, false)
		if profile != "" {
			arriving.profile.Set(profile)
		}
		env.Push(kit.T("Import transcripts"), incoming(incomingProps{all: answer.GetTranscripts(), at: arriving}))
		return nil
	}})
}

// arriving has the options for importing transcripts.
type arriving struct {
	profile  *state.Store[string] // Target profile. Empty means each session's own profile.
	fresh    *state.Store[bool]   // Creates new sessions instead of skipping existing sessions
	once     *state.Store[bool]   // Skips conversations already imported from other agents
	selected *state.Store[string]
}

func newArriving(env *kit.Env, fresh bool) *arriving {
	return &arriving{
		profile: state.NewStore(env.Profile()), fresh: state.NewStore(fresh), once: state.NewStore(true), selected: state.NewStore(""),
	}
}

// incomingProps are the props of incoming.
type incomingProps struct {
	all []*sessionsv1.Transcript
	at  *arriving
}

// incoming shows the transcripts to import and the import options.
var incoming = component.New(func(c *state.Ctx, props incomingProps) element.Node {
	env := kit.Use(c)
	profile, fresh, once := state.Use(c, props.at.profile), state.Use(c, props.at.fresh), state.Use(c, props.at.once)
	selected := rowsOf(c, props.at.selected, props.all, transcriptKey)
	n := len(props.all)
	return kit.Body(kit.BodyProps{
		About: kit.N(n, "%d session is ready to be imported.", "%d sessions are ready to be imported.", n),
		Actions: []kit.Action{{Label: kit.T("Import"), Key: "g", Primary: true, Run: func(ctx context.Context) error {
			return importAll(ctx, env, props.all, strings.TrimSpace(profile), fresh, once)
		}}},
	},
		component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Label: kit.T("Profile")}, Hint: kit.T("If you leave it empty, each session goes to its original profile."),
			Value: state.Bind(profile, props.at.profile.Set),
		}}}),
		component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Label: kit.T("Create new sessions")}, Hint: kit.T("Otherwise, sessions that already exist are skipped."),
			Value: state.Bind(fresh, props.at.fresh.Set),
		}}),
		component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{Label: kit.T("Skip conversations already imported from another agent")},
			Value: state.Bind(once, props.at.once.Set),
		}}),
		kit.Table(kit.TableProps[*sessionsv1.Transcript]{
			Label: kit.T("Transcripts"), Items: props.all, Key: transcriptKey, Selected: selected, Columns: transcriptColumns(),
			OnOpen: func(t *sessionsv1.Transcript) { openTranscript(env, t) },
		}),
	)
})

// importAll imports transcripts and shows the result.
func importAll(ctx context.Context, env *kit.Env, all []*sessionsv1.Transcript, profile string, fresh, once bool) error {
	request := &sessionsv1.ImportRequest{Once: once, RequestId: uuid.NewString()}
	for _, t := range all {
		t = proto.CloneOf(t)
		if t.Session == nil {
			t.Session = &sessionsv1.Session{}
		}
		if profile != "" {
			t.Session.Profile = profile
		}
		if fresh {
			t.Session.Id, t.Session.ParentId, t.Session.Relation = "", "", ""
		}
		request.Transcripts = append(request.Transcripts, t)
	}
	answer, err := stored(env).Import(ctx, request)
	if refusal, ok := icebath.RefusalOf(err); ok && len(refusal.Import.GetProblems()) > 0 {
		facts := make([]kit.Fact, 0, len(refusal.Import.GetProblems()))
		for _, p := range refusal.Import.GetProblems() {
			name := p.GetSessionId()
			if i := int(p.GetIndex()); name == "" && i < len(all) {
				name = titleOf(all[i].GetSession())
			}
			facts = append(facts, kit.Fact{Label: kit.Or(name, strconv.Itoa(int(p.GetIndex())+1)), Value: p.GetError(), Tone: style.Danger})
		}
		env.Show(kit.T("Nothing was imported"), component.Col(component.Props{Gap: 1}, component.Text(refusal.Message), kit.Facts(facts...)))
		return nil
	}
	if err != nil {
		return err
	}
	number := func(n int) string {
		if n == 0 {
			return ""
		}
		return kit.Number(n)
	}
	env.Back()
	env.Show(kit.T("Import"), component.Col(component.Props{Gap: 1},
		kit.Facts(
			kit.Fact{Label: kit.T("Imported"), Value: kit.Number(len(answer.GetIds())), Tone: style.Success},
			kit.Fact{Label: kit.T("Already there"), Value: number(len(answer.GetSkipped()))},
			kit.Fact{Label: kit.T("Already imported"), Value: number(len(answer.GetExisting()))},
			kit.Fact{Label: kit.T("Without their earlier session"), Value: number(int(answer.GetDetached())),
				Hint: kit.T("The session they continue is neither in the file nor on the server.")},
		),
		kit.Quiet(strings.Join(answer.GetIds(), "\n")),
	))
	return nil
}
