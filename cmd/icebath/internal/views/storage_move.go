package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	profilev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// storageSent is how many bytes of an upload go by between the lines that say how far it came.
const storageSent = 4 << 20

// storageTransfer is one way the export and restore tab moves sessions.
type storageTransfer struct {
	// key tells it from the others, title is its name and about says what it does
	key, title, about string
	// run starts it
	run func()
}

// storageFormats are the formats a session export writes, each with the server's name for it and a short description.
func storageFormats(w *lang.Language, upload bool) []kit.Option {
	if upload {
		return []kit.Option{
			{Value: "trace", Title: w.T("A trace"), About: w.T("Every step in the session, for a trace viewer")},
			{Value: "trajectory", Title: w.T("A trajectory"), About: w.T("The session as training data")},
		}
	}
	return []kit.Option{
		{Value: "md", Title: w.T("Markdown"), About: w.T("The conversation to read")},
		{Value: "jsonl", Title: w.T("JSON lines"), About: w.T("Every message and setting, which a restore reads back")},
		{Value: "html", Title: "HTML", About: w.T("The session to read in a browser")},
		{Value: "qmd", Title: w.T("Quarto"), About: w.T("Markdown for a Quarto document")},
		{Value: "trace", Title: w.T("A trace"), About: w.T("Every step in the session, for a trace viewer")},
		{Value: "trajectory", Title: w.T("A trajectory"), About: w.T("The session as training data")},
	}
}

// storageHome returns a path the user typed on this computer as an absolute path, with "~" read as the home folder.
func storageHome(path string) (string, error) {
	path = strings.TrimSpace(path)
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || strings.HasPrefix(rest, string(filepath.Separator)) || strings.HasPrefix(rest, "/")) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, rest)
	}
	return filepath.Abs(filepath.Clean(path))
}

// storageSave follows a session export that the server writes on its own computer or uploads. It passes tell each line and, on a dry
// run, each session it would save, then returns what the export said at its end.
func storageSave(ctx context.Context, conn core.Conn, w *lang.Language, request *sessionsv1.SaveRequest, tell func(string)) (string, error) {
	stream, err := sessionsv1connect.NewSessionServiceClient(conn).Save(ctx, request)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	for {
		answer, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return "", icebath.ErrCut
		}
		if err != nil {
			return "", err
		}
		for _, session := range answer.GetMatches() {
			tell(w.T("%s, %s", kit.OneLine(cmp.Or(session.GetTitle(), session.GetPreview(), session.GetId())), kit.Since(w, storageAt(session.GetUpdated()))))
		}
		if answer.GetDone() {
			if answer.GetFailed() {
				return "", errors.New(cmp.Or(answer.GetLine(), w.T("The export failed.")))
			}
			return answer.GetLine(), nil
		}
		if line := answer.GetLine(); line != "" {
			tell(line)
		}
	}
}

// storageMove lists the ways to export sessions, restore them from an export and copy them to another profile, and runs the transfer
// the user picks.
var storageMove = m.Component(func(c *m.Ctx, p storageProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	link := kit.UseLink(c)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	title := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string {
		if s.T == nil {
			return ""
		}
		return s.T.Title()
	})
	profiles := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*profilev1.ListResponse, error) {
		return profilev1connect.NewProfileServiceClient(conn).List(ctx, &profilev1.ListRequest{})
	}, nil)
	acted := m.UseRef(c, false)
	folder := m.UseMemo(c, func() string {
		if folders, err := icebath.Folders(icebath.DownloadSessions, app.Home); err == nil && len(folders) > 0 {
			return folders[0]
		}
		return ""
	}, app.Home)
	profile := p.profile

	which := func(start string) []kit.Field {
		options := make([]kit.Option, 0, 4)
		if shown != "" {
			options = append(options, kit.Option{Value: "this", Title: w.T("This session"), About: kit.OneLine(title)})
		}
		options = append(options,
			kit.Option{Value: "named", Title: w.T("A session by its ID or title")},
			kit.Option{Value: "match", Title: w.T("Sessions that match conditions"), About: w.T("You pick the conditions next")},
			kit.Option{Value: "all", Title: w.T("Every session in the profile")},
		)
		value := "all"
		switch {
		case start != "":
			value = "named"
		case shown != "":
			value = "this"
		}
		return []kit.Field{
			{Key: "which", Label: w.T("Sessions"), Kind: kit.FieldChoice, Value: value, Options: options},
			{Key: "ref", Label: w.T("Session ID or title"), Value: start, Help: w.T("Read when you pick a session by its ID or title.")},
		}
	}
	// pick calls then with the sessions the form's values name: a session reference, or a filter the user builds next from conditions.
	pick := func(ctx context.Context, values map[string]string, then func(ctx context.Context, session string, filter *sessionsv1.Filter) error) error {
		switch values["which"] {
		case "this":
			return then(ctx, shown, nil)
		case "named":
			ref := strings.TrimSpace(values["ref"])
			if ref == "" {
				return errors.New(w.T("Type the ID or the title of the session."))
			}
			return then(ctx, ref, nil)
		case "match":
			nav.Ask(func(close func()) m.Node {
				return storageConditions(storageConditionsProps{profile: profile, use: sessionsv1.FilterUse_FILTER_USE_EXPORT,
					title: w.T("Which sessions"), action: w.T("Next"), close: close,
					about: w.T("Pick what the sessions have in common. Pinned and archived sessions count too once you pick a condition."),
					submit: func(ctx context.Context, parsed *sessionsv1.ParseFilterResponse, _ map[string]string) error {
						return then(ctx, "", parsed.GetFilter())
					}})
			})
			return nil
		}
		return then(ctx, "", nil)
	}
	options := func(values map[string]string, request *sessionsv1.SaveRequest) {
		request.Profile = profile
		request.Format = values["format"]
		request.Prompts = values["prompts"] == "true"
		request.Lineage = values["lineage"] == "true"
		request.Redact = values["redact"] == "true"
		request.Raw = values["redact"] == "false"
	}
	common := func(upload bool, format string) []kit.Field {
		return []kit.Field{
			{Key: "format", Label: w.T("Format"), Kind: kit.FieldChoice, Value: cmp.Or(format, storageFormats(w, upload)[0].Value),
				Options: storageFormats(w, upload)},
			{Key: "prompts", Label: w.T("Only your messages"), Kind: kit.FieldToggle, Value: "false",
				Help: w.T("Markdown and JSON lines only.")},
			{Key: "lineage", Label: w.T("Include the parts continued after compression"), Kind: kit.FieldToggle, Value: "true",
				Help: w.T("Markdown, Quarto and trajectories only.")},
			{Key: "redact", Label: w.T("Take out keys, tokens and passwords"), Kind: kit.FieldToggle, Value: "true"},
		}
	}
	download := func(start, format string) {
		nav.Ask(func(close func()) m.Node {
			fields := append(which(start), common(false, format)...)
			fields = append(fields,
				kit.Field{Key: "folder", Label: w.T("Folder on this computer"), Hint: kit.Tilde(folder),
					Help: w.T("Leave it blank to save in the folder shown.")},
				kit.Field{Key: "overwrite", Label: w.T("Replace files that are already there"), Kind: kit.FieldToggle, Value: "false"})
			return kit.Form(kit.FormProps{
				Title: w.T("Export to this computer"), Action: w.As("verb", "Export"), Close: close, Fields: fields,
				About: w.T("The server writes the files and sends them here, where each is checked before it is kept."),
				Submit: func(ctx context.Context, values map[string]string) error {
					path := ""
					if typed := strings.TrimSpace(values["folder"]); typed != "" {
						var err error
						if path, err = storageHome(typed); err != nil {
							return err
						}
					}
					overwrite := values["overwrite"] == "true"
					return pick(ctx, values, func(_ context.Context, session string, filter *sessionsv1.Filter) error {
						request := &sessionsv1.SaveRequest{Session: session, Filter: filter}
						options(values, request)
						nav.Ask(func(close func()) m.Node {
							return kit.Task(kit.TaskProps{Title: w.T("Export to this computer"), Close: close,
								Run: func(ctx context.Context, _ core.Conn, tell func(string)) (string, error) {
									client := app.Client()
									if client == nil {
										return "", core.ErrOffline
									}
									files, err := client.SaveSessions(ctx, request, icebath.SaveOptions{Path: path, Overwrite: overwrite,
										Said: func(line string, _ sessionsv1.Tone) { tell(line) },
										Progress: func(moved icebath.Transfer) {
											// The last line gives the folder, so each line gives only its file.
											if moved.Done {
												tell(w.T("Saved %s, %s", workspaceBase(moved.Path), w.Size(float64(moved.Bytes))))
											}
										}})
									if err != nil {
										return "", err
									}
									if len(files) == 0 {
										return w.T("No session matched, so no file was made."), nil
									}
									return w.N(len(files), "Saved %d file in %s.", "Saved %d files in %s.", len(files),
										kit.Tilde(filepath.Dir(files[0].Path))), nil
								}})
						})
						return nil
					})
				},
			})
		})
	}
	server := func(start, format string) {
		nav.Ask(func(close func()) m.Node {
			fields := append(which(start), common(false, format)...)
			fields = append(fields,
				kit.Field{Key: "output", Label: w.T("Folder or file on the server's computer"), Hint: kit.Tilde(p.stats.Value.GetExports()),
					Help: w.T("Leave it blank to write to the profile's exports folder.")},
				kit.Field{Key: "base", Label: w.T("Folder for a relative path"),
					Help: w.T("Read for a relative path when a session has no working folder.")},
				kit.Field{Key: "force", Label: w.T("Replace files that are already there"), Kind: kit.FieldToggle, Value: "false",
					Help: w.T("Markdown and Quarto only.")},
				kit.Field{Key: "delete", Label: w.T("Delete the session once its file is checked"), Kind: kit.FieldToggle, Value: "false",
					Help: w.T("One session to Markdown or Quarto only.")},
				kit.Field{Key: "dry", Label: w.T("Only list the sessions it would export"), Kind: kit.FieldToggle, Value: "false"})
			return kit.Form(kit.FormProps{
				Title: w.T("Export on the server's computer"), Action: w.As("verb", "Export"), Close: close, Fields: fields,
				About: w.T("The server writes the files into a folder on its own computer."),
				Submit: func(ctx context.Context, values map[string]string) error {
					return pick(ctx, values, func(_ context.Context, session string, filter *sessionsv1.Filter) error {
						request := &sessionsv1.SaveRequest{Session: session, Filter: filter, Output: strings.TrimSpace(values["output"]),
							Base: strings.TrimSpace(values["base"]), Force: values["force"] == "true", DeleteAfter: values["delete"] == "true",
							DryRun: values["dry"] == "true"}
						options(values, request)
						begin := func() {
							nav.Ask(func(close func()) m.Node {
								return kit.Task(kit.TaskProps{Title: w.T("Export on the server's computer"), Close: close, Done: p.stats.Reload,
									Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
										return storageSave(ctx, conn, w, request, tell)
									}})
							})
						}
						if !request.GetDeleteAfter() || request.GetDryRun() {
							begin()
							return nil
						}
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete the session once it is exported?"), Danger: true,
								Detail: cmp.Or(session, w.T("The session the conditions match")), Action: w.T("Export and delete"), Close: close,
								About: w.T("The session is deleted from the store once its file is written and checked. Only the file keeps it."),
								Run: func(context.Context) error {
									begin()
									return nil
								}})
						})
						return nil
					})
				},
			})
		})
	}
	hub := func(start, format string) {
		nav.Ask(func(close func()) m.Node {
			fields := append(which(start),
				kit.Field{Key: "format", Label: w.T("Format"), Kind: kit.FieldChoice, Value: cmp.Or(format, "trajectory"), Options: storageFormats(w, true)},
				kit.Field{Key: "lineage", Label: w.T("Include the parts continued after compression"), Kind: kit.FieldToggle, Value: "true"},
				kit.Field{Key: "redact", Label: w.T("Take out keys, tokens and passwords"), Kind: kit.FieldToggle, Value: "true",
					Help: w.T("Leave it on for a dataset other people can read.")},
				kit.Field{Key: "public", Label: w.T("Make the dataset public"), Kind: kit.FieldToggle, Value: "false",
					Help: w.T("A new dataset is private unless you make it public.")},
				kit.Field{Key: "token", Label: w.T("Hugging Face token"), Kind: kit.FieldSecret,
					Help: w.T("Leave it blank to use the token the profile keeps.")},
				kit.Field{Key: "keep", Label: w.T("Keep the token for later uploads"), Kind: kit.FieldToggle, Value: "false"})
			return kit.Form(kit.FormProps{
				Title: w.T("Upload to Hugging Face"), Action: w.T("Upload"), Close: close, Fields: fields,
				About: w.T("Sends the newest matching session to your Hugging Face dataset as a trace or a trajectory."),
				Submit: func(ctx context.Context, values map[string]string) error {
					return pick(ctx, values, func(_ context.Context, session string, filter *sessionsv1.Filter) error {
						request := &sessionsv1.SaveRequest{Session: session, Filter: filter, Upload: true, Public: values["public"] == "true",
							Token: strings.TrimSpace(values["token"]), KeepToken: values["keep"] == "true"}
						options(values, request)
						nav.Ask(func(close func()) m.Node {
							return kit.Task(kit.TaskProps{Title: w.T("Upload to Hugging Face"), Close: close,
								Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
									return storageSave(ctx, conn, w, request, tell)
								}})
						})
						return nil
					})
				},
			})
		})
	}
	restored := func(final *sessionsv1.RestoreResponse) (string, error) {
		if final.GetFailed() {
			return "", errors.New(cmp.Or(final.GetLine(), final.GetStatus(), w.T("The restore failed.")))
		}
		p.stats.Reload()
		return cmp.Or(final.GetLine(), final.GetStatus()), nil
	}
	upload := func(start string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Restore from this computer"), Action: w.T("Restore"), Close: close,
				About: w.T("Sends a JSON lines export from this computer to the server, which adds the sessions the profile does not have yet."),
				Fields: []kit.Field{{Key: "file", Label: w.T("Export file on this computer"), Value: start, Needed: true,
					Hint: kit.Tilde(filepath.Join(folder, "sessions.jsonl"))}},
				Submit: func(_ context.Context, values map[string]string) error {
					path, err := storageHome(values["file"])
					if err != nil {
						return err
					}
					if info, err := os.Stat(path); err != nil || info.IsDir() {
						return errors.New(w.T("No file is at %s.", kit.Tilde(path)))
					}
					nav.Ask(func(close func()) m.Node {
						return kit.Task(kit.TaskProps{Title: w.T("Restore from this computer"), Close: close,
							Run: func(ctx context.Context, _ core.Conn, tell func(string)) (string, error) {
								client := app.Client()
								if client == nil {
									return "", core.ErrOffline
								}
								file, err := os.Open(path)
								if err != nil {
									return "", err
								}
								defer file.Close()
								told := int64(0)
								sent, err := client.UploadSessions(ctx, file, func(moved icebath.Transfer) {
									if moved.Done || moved.Bytes-told >= storageSent {
										told = moved.Bytes
										tell(w.T("Sent %s", w.Size(float64(moved.Bytes))))
									}
								})
								if err != nil {
									return "", err
								}
								final, err := client.RestoreSessions(ctx, &sessionsv1.RestoreRequest{Upload: sent.ID, Profile: profile},
									func(said *sessionsv1.RestoreResponse) {
										if line := cmp.Or(said.GetLine(), said.GetStatus()); line != "" && !said.GetDone() {
											tell(line)
										}
									})
								if err != nil {
									return "", err
								}
								return restored(final)
							}})
					})
					return nil
				},
			})
		})
	}
	restore := func(start string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Restore from the server's computer"), Action: w.T("Restore"), Close: close,
				About: w.T("Reads a JSON lines export on the server's computer and adds the sessions the profile does not have yet."),
				Fields: []kit.Field{{Key: "path", Label: w.T("Export file on the server's computer"), Value: start, Needed: true,
					Hint: kit.Tilde(filepath.Join(p.stats.Value.GetExports(), "sessions.jsonl"))}},
				Submit: func(_ context.Context, values map[string]string) error {
					path := strings.TrimSpace(values["path"])
					nav.Ask(func(close func()) m.Node {
						return kit.Task(kit.TaskProps{Title: w.T("Restore from the server's computer"), Close: close,
							Run: func(ctx context.Context, _ core.Conn, tell func(string)) (string, error) {
								client := app.Client()
								if client == nil {
									return "", core.ErrOffline
								}
								final, err := client.RestoreSessions(ctx, &sessionsv1.RestoreRequest{Path: path, Profile: profile},
									func(said *sessionsv1.RestoreResponse) {
										if line := cmp.Or(said.GetLine(), said.GetStatus()); line != "" && !said.GetDone() {
											tell(line)
										}
									})
								if err != nil {
									return "", err
								}
								return restored(final)
							}})
					})
					return nil
				},
			})
		})
	}
	copyTo := func() {
		here := cmp.Or(profile, link.Reach.Profile)
		targets := make([]kit.Option, 0, len(profiles.Value.GetProfiles()))
		for _, each := range profiles.Value.GetProfiles() {
			if each.GetName() != here {
				targets = append(targets, kit.Option{Value: each.GetName(), Title: cmp.Or(each.GetDisplayName(), each.GetName()),
					About: kit.OneLine(each.GetDescription()), Off: each.GetUnusable() != ""})
			}
		}
		if len(targets) == 0 {
			app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Session storage"), Key: "storage",
				Text: cmp.Or(profiles.Problem, w.T("There is no other profile to copy sessions to. Make one under Profiles."))})
			return
		}
		nav.Ask(func(close func()) m.Node {
			fields := append([]kit.Field{{Key: "to", Label: w.T("Copy to the profile"), Kind: kit.FieldChoice, Value: targets[0].Value,
				Options: targets, Needed: true}}, which("")...)
			return kit.Form(kit.FormProps{
				Title: w.T("Copy sessions to another profile"), Action: w.T("Copy"), Close: close, Fields: fields,
				About: w.T("Copies each session whole and joins its continued parts into one session. The sessions here do not change."),
				Submit: func(ctx context.Context, values map[string]string) error {
					to := values["to"]
					return pick(ctx, values, func(ctx context.Context, session string, filter *sessionsv1.Filter) error {
						copied, err := core.Call(app, func(_ context.Context, conn core.Conn) (*sessionsv1.ImportResponse, error) {
							service := sessionsv1connect.NewSessionServiceClient(conn)
							if filter == nil {
								filter = &sessionsv1.Filter{}
							}
							if session != "" {
								resolved, err := service.Resolve(ctx, &sessionsv1.ResolveRequest{Ref: session, Profile: profile})
								if err != nil {
									return nil, err
								}
								filter = &sessionsv1.Filter{Ids: []string{resolved.GetSession().GetId()}}
							}
							filter = proto.CloneOf(filter)
							filter.Profile = profile
							exported, err := service.Export(ctx, &sessionsv1.ExportRequest{Filter: filter, Lineage: true, Merged: true, Capped: true})
							if err != nil {
								return nil, err
							}
							transcripts := make([]*sessionsv1.Transcript, 0, len(exported.GetTranscripts()))
							for _, transcript := range exported.GetTranscripts() {
								moved := proto.CloneOf(transcript.GetSession())
								moved.Id, moved.ParentId, moved.Relation, moved.ConversationId, moved.Profile = "", "", "", "", to
								transcripts = append(transcripts, &sessionsv1.Transcript{Session: moved, Messages: transcript.GetMessages(),
									SystemPrompt: transcript.GetSystemPrompt(), Tools: transcript.GetTools()})
							}
							if len(transcripts) == 0 {
								return nil, errors.New(w.T("No session matched, so nothing was copied."))
							}
							return service.Import(ctx, &sessionsv1.ImportRequest{Transcripts: transcripts, RequestId: uuid.NewString()})
						})
						if err != nil {
							return err
						}
						said := []string{w.N(len(copied.GetIds()), "Copied %d session to %s.", "Copied %d sessions to %s.", len(copied.GetIds()), to)}
						if n := len(copied.GetSkipped()); n > 0 {
							said = append(said, w.N(n, "%d was there already.", "%d were there already.", n))
						}
						if n := copied.GetDetached(); n > 0 {
							said = append(said, w.N(n, "%d lost the link to the session it came from.", "%d lost the link to the sessions they came from.", n))
						}
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Session storage"), Text: strings.Join(said, " "), Key: "storage"})
						return nil
					})
				},
			})
		})
	}
	ways := []storageTransfer{
		{key: "download", title: w.T("Export to this computer"), run: func() { download("", "") },
			about: w.T("Saves sessions as files in a folder on this computer: to read, to keep, or to restore later as JSON lines.")},
		{key: "server", title: w.T("Export on the server's computer"), run: func() { server("", "") },
			about: w.T("Writes sessions as files into a folder on the server's computer, and can delete a session once it is saved.")},
		{key: "hub", title: w.T("Upload to Hugging Face"), run: func() { hub("", "") },
			about: w.T("Sends a session to your Hugging Face dataset as a trace or a trajectory.")},
		{key: "upload", title: w.T("Restore from this computer"), run: func() { upload("") },
			about: w.T("Adds the sessions in a JSON lines export on this computer that the profile does not have yet.")},
		{key: "restore", title: w.T("Restore from the server's computer"), run: func() { restore("") },
			about: w.T("Adds the sessions in a JSON lines export on the server's computer that the profile does not have yet.")},
		{key: "copy", title: w.T("Copy to another profile"), run: copyTo,
			about: w.T("Copies conversations into another profile on this server, each as one session.")},
	}
	choose := ""
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current {
			return nil
		}
		acted.Current = true
		words := p.asked.words
		switch p.asked.verb {
		case "export":
			format, ref, output, upload := "", "", "", false
			for n := 0; n < len(words); n++ {
				switch strings.TrimPrefix(words[n], "--") {
				case "format":
					if n+1 < len(words) {
						format, n = words[n+1], n+1
					}
				case "output":
					if n+1 < len(words) {
						output, n = words[n+1], n+1
					}
				case "upload":
					upload = true
				default:
					if !strings.HasPrefix(words[n], "--") && ref == "" {
						ref = words[n]
					}
				}
			}
			switch {
			case upload:
				hub(ref, format)
			case output != "":
				server(ref, format)
			default:
				download(ref, format)
			}
		case "restore":
			restore(strings.Join(words, " "))
		}
		return nil
	}, m.OnMount)
	switch p.asked.verb {
	case "export":
		choose = "download"
	case "restore":
		choose = "restore"
	}
	return kit.Browse(kit.BrowseProps[storageTransfer]{
		Page: p.page, ID: "storage-move", Items: ways, Choose: choose,
		Row: func(way storageTransfer) kit.Row {
			return kit.Row{Key: way.key, Title: way.title, Plain: true}
		},
		Detail: func(way storageTransfer) m.Node {
			facts := []kit.Fact{}
			switch way.key {
			case "download", "upload":
				facts = append(facts, kit.Fact{Name: w.T("Folder here"), Value: kit.Tilde(folder), Code: true})
			case "server", "restore":
				facts = append(facts, kit.Fact{Name: w.T("Exports folder"), Value: kit.Tilde(p.stats.Value.GetExports()), Code: true})
			case "copy":
				facts = append(facts, kit.Fact{Name: w.T("Profiles"), Value: w.Number(len(profiles.Value.GetProfiles()))})
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, kit.Heading(th, way.title, way.about), kit.Facts(facts))
		},
		Actions: func(way storageTransfer) []kit.Action {
			return []kit.Action{{Key: "enter", Title: w.T("start"), Main: true, Run: way.run}}
		},
	})
})
