package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// importPage is the number of another agent's conversations listed at a time.
const importPage = 50

// previewPage is the number of messages shown at a time from such a conversation.
const previewPage = 40

// upload is an export that the server has received but not restored.
type upload struct {
	id, name string
	expires  time.Time
}

// coming is the import tab's state.
type coming struct {
	selected *state.Store[string]
	upload   *state.Store[upload] // Export that the server still keeps because its restore failed
}

func newComing() *coming {
	return &coming{selected: state.NewStore(""), upload: state.NewStore(upload{})}
}

// begin runs the action requested by the words after /storage import or /storage restore.
func (a *coming) begin(env *kit.Env, profile, verb, named string) {
	if named == "" {
		return
	}
	if verb == "restore" {
		restorePath(env, profile, named)
		return
	}
	env.Push(kit.Humanize(named), importable(importableProps{profile: profile, importer: named, at: newListing()}))
}

// importingProps are the props of importing.
type importingProps struct {
	profile string
	at      *coming
}

// importing offers every way to import sessions: from icebath exports and from other agents' conversations on the server's computer.
var importing = component.New(func(c *state.Ctx, props importingProps) element.Node {
	env := kit.Use(c)
	kept := state.Use(c, props.at.upload)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.ImportersResponse, error) {
		return stored(env).Importers(ctx, &sessionsv1.ImportersRequest{Profile: props.profile})
	})
	all := read.Value.GetImporters()
	selected := rowsOf(c, props.at.selected, all, (*sessionsv1.Importer).GetName)
	from := func(parts bool) func() {
		return func() {
			env.PickFile(kit.FilePick{Title: kit.T("JSONL export to restore"), Extensions: []string{".jsonl"},
				Pick: func(_ context.Context, path string) error {
					restoreFile(env, props.profile, path, parts, props.at.upload)
					return nil
				}})
		}
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Restore an export"), Key: "e", Primary: true, Do: from(false)},
		{Label: kit.T("Restore in parts"), Key: "u", Do: from(true)},
		{Label: kit.T("Restore from the server's computer"), Key: "s", Do: func() { restorePath(env, props.profile, "") }},
		{Label: kit.T("Import transcripts"), Key: "t", Do: func() { readTranscripts(env, props.profile) }},
		{Label: kit.T("Import another agent's file"), Key: "f", Do: func() { askForeign(env, props.profile) }},
		{Label: kit.T("Restore %s again", kept.name), Key: "a", Hidden: kept.id == "" || time.Now().After(kept.expires), Do: func() {
			restoreTask(env, props.profile, kept, props.at.upload)
		}},
	}},
		kit.Quiet(kit.T("\"Export\" creates the JSONL files to restore. \"Restore in parts\" sends a piece again if the connection breaks. "+
			"Sessions already in the profile are not changed.")),
		kit.Load(read, func(*sessionsv1.ImportersResponse) element.Node {
			return column(
				kit.Strong(kit.T("Other agents on the server's computer")),
				focused(kit.Table(kit.TableProps[*sessionsv1.Importer]{
					Label: kit.T("Other agents"), Items: all, Key: (*sessionsv1.Importer).GetName, Selected: selected,
					Empty: kit.T("No server extension can read other agents' conversations."),
					Columns: []kit.Column[*sessionsv1.Importer]{
						{Title: kit.T("Agent"), Width: style.Fr(1), Text: (*sessionsv1.Importer).GetTitle},
						{Title: kit.T("Folder"), Width: style.Fr(2), Quiet: true, Text: (*sessionsv1.Importer).GetFolder},
					},
					OnOpen: func(i *sessionsv1.Importer) {
						env.Push(i.GetTitle(), importable(importableProps{profile: props.profile, importer: i.GetName(), at: newListing()}))
					},
				})),
			)
		}),
	)
})

// restorePath asks for a file on the server's computer and restores its sessions.
func restorePath(env *kit.Env, profile, path string) {
	hint := kit.T("The path to a JSONL export. It must be in the profile's exports folder because the server runs on another computer.")
	if here(env) {
		hint = kit.T("The path to a JSONL export. A path that starts with ~ is in your home folder.")
	}
	env.Prompt(kit.Prompt{
		Title: kit.T("Restore from the server's computer"), Label: kit.T("File on the server's computer"), Hint: hint, Value: path, Yes: kit.T("Restore"),
		Submit: func(_ context.Context, value string) error {
			value = serverPath(env, value)
			env.Task(kit.Task{Title: kit.T("Restore %s", filepath.Base(value)), Run: func(ctx context.Context, log *kit.Log) error {
				return restore(ctx, env, &sessionsv1.RestoreRequest{Path: value, Profile: profile}, log)
			}})
			return nil
		},
	})
}

// restore asks the server to restore an export and logs the progress.
func restore(ctx context.Context, env *kit.Env, request *sessionsv1.RestoreRequest, log *kit.Log) error {
	last, err := env.Client.RestoreSessions(ctx, request, func(r *sessionsv1.RestoreResponse) {
		if r.GetStatus() != "" {
			log.Progress(r.GetStatus(), 0, 0)
		}
		if r.GetLine() != "" && !r.GetFailed() {
			log.Say(toneOf(r.GetTone()), strings.TrimSpace(r.GetLine()))
		}
	})
	if err != nil {
		return err
	}
	if last.GetFailed() {
		return errors.New(kit.Or(last.GetLine(), kit.T("The restore failed.")))
	}
	return nil
}

// restoreFile sends an export from this computer to the server, whole or in parts, and restores its sessions.
func restoreFile(env *kit.Env, profile, path string, parts bool, kept *state.Store[upload]) {
	name := filepath.Base(path)
	env.Task(kit.Task{Title: kit.T("Restore %s", name), Run: func(ctx context.Context, log *kit.Log) error {
		file, err := os.Open(path)
		if err != nil {
			return errors.New(kit.T("The file %s could not be read: %s.", path, reason(err)))
		}
		defer file.Close()
		size := float64(0)
		if info, err := file.Stat(); err == nil {
			size = float64(info.Size())
		}
		told := func(sent int64) { log.Progress(kit.T("Sending %s", name), float64(sent), size) }
		var sent upload
		if parts {
			sent, err = sendParts(ctx, env, file, told, log)
		} else {
			var stored icebath.UploadedArchive
			stored, err = env.Client.UploadSessions(ctx, file, func(t icebath.Transfer) { told(t.Bytes) })
			sent = upload{id: stored.ID, expires: stored.Expires}
		}
		if err != nil {
			return err
		}
		log.Line(kit.T("Sent %s to the server.", kit.Size(size)))
		sent.name = name
		return restoreUpload(ctx, env, profile, sent, kept, log)
	}})
}

// restoreTask restores an export that the server still keeps.
func restoreTask(env *kit.Env, profile string, sent upload, kept *state.Store[upload]) {
	env.Task(kit.Task{Title: kit.T("Restore %s", sent.name), Run: func(ctx context.Context, log *kit.Log) error {
		return restoreUpload(ctx, env, profile, sent, kept, log)
	}})
}

// restoreUpload restores an export that the server has received. If the restore fails, the server keeps the export for another try.
func restoreUpload(ctx context.Context, env *kit.Env, profile string, sent upload, kept *state.Store[upload], log *kit.Log) error {
	err := restore(ctx, env, &sessionsv1.RestoreRequest{Upload: sent.id, Profile: profile}, log)
	if err == nil {
		kept.Set(upload{})
		return nil
	}
	kept.Set(sent)
	log.Quiet(kit.T("The server keeps the file until %s, so you can restore it again without sending it.", kit.Short(sent.expires)))
	return err
}

// partTries is the number of times an export part is sent before the upload fails.
const partTries = 5

// sendParts sends an export to the server piece by piece. If an answer is lost, it sends the piece again, and the server recognizes the
// repeated piece.
func sendParts(ctx context.Context, env *kit.Env, from io.Reader, told func(int64), log *kit.Log) (upload, error) {
	var id string
	var offset int64
	buffer := make([]byte, icebath.UploadChunk)
	for {
		n, err := io.ReadFull(from, buffer)
		last := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !last {
			return upload{}, errors.New(kit.T("The file could not be read: %s.", reason(err)))
		}
		part := &sessionsv1.UploadPartRequest{Upload: id, Offset: offset, Chunk: buffer[:n], Last: last}
		answer, err := stored(env).UploadPart(ctx, part)
		for try := 1; err != nil && try < partTries && broken(err); try++ {
			log.Say(style.Warning, kit.T("The connection broke. Sending the part again."))
			select {
			case <-ctx.Done():
				return upload{}, ctx.Err()
			case <-time.After(time.Duration(try) * time.Second):
			}
			answer, err = stored(env).UploadPart(ctx, part)
		}
		if err != nil {
			return upload{}, err
		}
		id = answer.GetUpload()
		offset += int64(n)
		told(offset)
		if last {
			if answer.GetSize() != offset {
				return upload{}, errors.New(kit.T("The server received only %s out of %s. Send the file again.",
					kit.Size(float64(answer.GetSize())), kit.Size(float64(offset))))
			}
			return upload{id: id, expires: time.Unix(answer.GetExpires(), 0)}, nil
		}
	}
}

// broken reports whether a call failed because of the connection and not because the server rejected it.
func broken(err error) bool {
	_, refused := icebath.RefusalOf(err)
	return !refused
}

// listing is the user's position in another agent's conversations.
type listing struct {
	offsets  *state.Store[[]int32] // Page offsets up to and including the current page
	selected *state.Store[string]
}

func newListing() *listing {
	return &listing{offsets: state.NewStore([]int32{0}), selected: state.NewStore("")}
}

// importableProps are the props of importable.
type importableProps struct {
	profile, importer string
	at                *listing
}

// importable lists another agent's conversations, newest first.
var importable = component.New(func(c *state.Ctx, props importableProps) element.Node {
	env := kit.Use(c)
	offsets := state.Use(c, props.at.offsets)
	offset := offsets[len(offsets)-1]
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.ImportableResponse, error) {
		return stored(env).Importable(ctx, &sessionsv1.ImportableRequest{
			Importer: props.importer, Profile: props.profile, Limit: importPage, Offset: offset,
		})
	}, offset)
	r := read.Value
	selected := rowsOf(c, props.at.selected, r.GetSessions(), (*sessionsv1.Importable).GetHandle)
	open := func(i *sessionsv1.Importable) {
		env.Push(kit.Or(line(i.GetTitle()), kit.T("Conversation")), foreign(foreignProps{
			profile: props.profile, file: foreignFile{handle: i.GetHandle(), importer: props.importer}, offset: state.NewStore(int32(0)),
		}))
	}
	note := ""
	if n := r.GetUnreadable(); n > 0 {
		note = kit.N(n, "%d file on this page does not have any messages or cannot be read.", "%d files on this page do not have any messages or cannot be read.", n)
	}
	where := ""
	if read.Loaded {
		where = kit.T("In %s on %s. The files are only read, never changed.", r.GetFolder(), kit.Or(r.GetHost(), kit.T("the server's computer")))
	}
	return kit.Body(kit.BodyProps{About: where, Actions: []kit.Action{
		{Label: kit.T("Older"), Key: "n", Hidden: r.GetNextOffset() == 0, Do: func() {
			props.at.offsets.Set(append(slices.Clone(offsets), r.GetNextOffset()))
		}},
		{Label: kit.T("Newer"), Key: "p", Hidden: len(offsets) < 2, Do: func() { props.at.offsets.Set(offsets[:len(offsets)-1]) }},
		{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
	}},
		kit.Load(read, func(r *sessionsv1.ImportableResponse) element.Node {
			return column(
				said(style.Warning, note),
				focused(kit.Table(kit.TableProps[*sessionsv1.Importable]{
					Label: kit.T("Conversations"), Items: r.GetSessions(), Key: (*sessionsv1.Importable).GetHandle, Selected: selected, Filter: true,
					Empty: kit.T("There are no conversations in %s.", r.GetFolder()),
					Columns: []kit.Column[*sessionsv1.Importable]{
						{Title: kit.T("Conversation"), Width: style.Fr(3), Text: func(i *sessionsv1.Importable) string {
							return kit.Or(line(i.GetTitle()), line(i.GetExcerpt()), kit.T("Untitled"))
						}},
						{Title: kit.T("Messages"), Width: 11, Align: style.End, Text: func(i *sessionsv1.Importable) string { return count(int64(i.GetMessages())) }},
						{Title: kit.T("Changed"), Width: 18, Text: func(i *sessionsv1.Importable) string { return kit.Short(at(i.GetModified())) }},
						{Title: kit.T("Folder"), Width: style.Fr(2), Quiet: true, Text: (*sessionsv1.Importable).GetDirectory},
					},
					OnOpen: open,
					Actions: func(i *sessionsv1.Importable) []kit.Action {
						return []kit.Action{
							{Label: kit.T("Import"), Key: "i", Primary: true, Run: func(ctx context.Context) error {
								return adopt(ctx, env, props.profile, foreignFile{handle: i.GetHandle(), importer: props.importer}, nil)
							}},
							{Label: kit.T("Preview"), Key: "v", Do: func() { open(i) }},
						}
					},
				})),
			)
		}),
	)
})

// foreignFile identifies another agent's conversation file by its handle from the list or by its path on the server's computer.
type foreignFile struct {
	handle, path, importer string
}

// askForeign asks for the path to such a file and shows its conversation.
func askForeign(env *kit.Env, profile string) {
	hint := kit.T("The file must be in one of the agents' folders because the server runs on another computer.")
	if here(env) {
		hint = kit.T("A path that starts with ~ is in your home folder.")
	}
	env.Prompt(kit.Prompt{
		Title: kit.T("Import another agent's file"), Label: kit.T("File on the server's computer"), Hint: hint, Yes: kit.T("Open"),
		Submit: func(_ context.Context, value string) error {
			env.Push(filepath.Base(value), foreign(foreignProps{
				profile: profile, file: foreignFile{path: serverPath(env, value)}, offset: state.NewStore(int32(0)),
			}))
			return nil
		},
	})
}

// foreignProps are the props of foreign.
type foreignProps struct {
	profile string
	file    foreignFile
	offset  *state.Store[int32]
}

// foreign shows another agent's conversation page by page before the import.
var foreign = component.New(func(c *state.Ctx, props foreignProps) element.Node {
	env := kit.Use(c)
	offset := state.Use(c, props.offset)
	file, setFile := state.UseState(c, props.file)
	read := kit.UseQuery(c, func(ctx context.Context) (*sessionsv1.PreviewResponse, error) {
		return stored(env).Preview(ctx, &sessionsv1.PreviewRequest{
			Path: file.path, Handle: file.handle, Importer: file.importer, Profile: props.profile, Offset: offset, Limit: previewPage,
		})
	}, offset, file)
	r := read.Value
	first, shown, total := r.GetOffset(), int32(len(r.GetMessages())), r.GetTotal()
	unsure := len(r.GetChoices()) > 0
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Import"), Key: "i", Primary: true, Hidden: r.GetImported() != "", Disabled: !read.Loaded || unsure, Run: func(ctx context.Context) error {
			return adopt(ctx, env, props.profile, file, read.Reload)
		}},
		{Label: kit.T("Open the imported session"), Key: "o", Primary: true, Hidden: r.GetImported() == "", Do: func() {
			env.OpenSession(r.GetImported(), props.profile)
		}},
		{Label: kit.T("Earlier messages"), Key: "p", Hidden: first == 0, Do: func() { props.offset.Set(max(0, first-previewPage)) }},
		{Label: kit.T("Later messages"), Key: "n", Hidden: first+shown >= total, Do: func() { props.offset.Set(first + shown) }},
		{Label: kit.T("Last messages"), Key: "e", Hidden: first+shown >= total, Do: func() { props.offset.Set(-previewPage) }},
	}},
		kit.Load(read, func(r *sessionsv1.PreviewResponse) element.Node {
			if unsure {
				return whichAgent(r.GetChoices(), func(name string) {
					next := file
					next.importer = name
					setFile(next)
				})
			}
			part := kit.T("Messages %d to %d of %d", first+1, first+shown, total)
			if total == 0 {
				part = ""
			}
			return column(
				kit.Facts(
					kit.Fact{Label: kit.T("Agent"), Value: r.GetImporter().GetTitle()},
					kit.Fact{Label: kit.T("Title"), Value: line(r.GetTitle())},
					kit.Fact{Label: kit.T("Folder"), Value: r.GetDirectory()},
					kit.Fact{Label: kit.T("Changed"), Value: moment(r.GetModified())},
					kit.Fact{Label: kit.T("Imported as"), Value: r.GetImported(), Tone: style.Success},
					kit.Fact{Label: kit.T("Shown"), Value: part},
				),
				component.Col(component.Props{Key: strconv.Itoa(int(first)), Style: kit.Fill}, focused(messages(r.GetMessages()))),
			)
		}),
	)
})

// whichAgent asks which agent wrote a file when the server cannot tell.
func whichAgent(choices []*sessionsv1.Importer, pick func(name string)) element.Node {
	return column(
		kit.Banner(style.Warning, kit.T("The server cannot tell which agent wrote this file. Choose the agent.")),
		focused(kit.Table(kit.TableProps[*sessionsv1.Importer]{
			Label: kit.T("Agents"), Items: choices, Key: (*sessionsv1.Importer).GetName,
			Columns: []kit.Column[*sessionsv1.Importer]{
				{Title: kit.T("Agent"), Width: style.Fr(1), Text: (*sessionsv1.Importer).GetTitle},
				{Title: kit.T("Folder"), Width: style.Fr(2), Quiet: true, Text: (*sessionsv1.Importer).GetFolder},
			},
			OnOpen: func(i *sessionsv1.Importer) { pick(i.GetName()) },
		})),
	)
}

// adopt imports another agent's conversation and offers to open it in the chat. It calls done after the import.
func adopt(ctx context.Context, env *kit.Env, profile string, file foreignFile, done func()) error {
	answer, err := stored(env).Adopt(ctx, &sessionsv1.AdoptRequest{
		Path: file.path, Handle: file.handle, Importer: file.importer, Profile: profile,
	})
	if err != nil {
		return err
	}
	if len(answer.GetChoices()) > 0 {
		options := make([]kit.Choice, len(answer.GetChoices()))
		for i, o := range answer.GetChoices() {
			options[i] = kit.Choice{Value: o.GetName(), Label: o.GetTitle(), About: o.GetFolder()}
		}
		env.Choose(kit.Choosing{Title: kit.T("Which agent wrote this file?"), Options: options, Pick: func(ctx context.Context, name string) error {
			file.importer = name
			return adopt(ctx, env, profile, file, done)
		}})
		return nil
	}
	if done != nil {
		done()
	}
	title := kit.T("The %s conversation was imported", answer.GetTitle())
	if answer.GetBefore() {
		title = kit.T("The %s conversation was already imported", answer.GetTitle())
	}
	env.Confirm(kit.Confirmation{
		Title: title, Body: kit.T("Its session ID is %s. Open it in the chat?", answer.GetSessionId()), Yes: kit.T("Open"), No: kit.T("Stay here"),
		Run: func(context.Context) error {
			env.OpenSession(answer.GetSessionId(), kit.Or(answer.GetProfile(), profile))
			return nil
		},
	})
	return nil
}
