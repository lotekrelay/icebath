package backup

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// askDownload asks where to save an archive on this computer and downloads it.
func askDownload(env *kit.Env, name, path string) {
	env.Dialog(kit.Dialog{Title: kit.T("Download %s", name), Width: 84, Body: func(shut func()) element.Node {
		return downloadForm(downloadProps{name: name, path: path, shut: shut})
	}})
}

type downloadProps struct {
	name string
	path string // The archive's path on the server's computer
	shut func()
}

// downloadForm is the content of askDownload's dialog.
var downloadForm = component.New(func(c *state.Ctx, props downloadProps) element.Node {
	env := kit.Use(c)
	to := state.UseBinding(c, state.Default(""))
	replace := state.UseBinding(c, state.Default(false))
	usual := ""
	if folders, err := icebath.Folders(icebath.DownloadBackup, ""); err == nil && len(folders) > 0 {
		usual = folders[0]
	}
	send := func() {
		opts := icebath.SaveOptions{Overwrite: replace.Get()}
		if typed := strings.TrimSpace(to.Get()); typed != "" {
			opts.Path = env.ExpandPath(typed)
		}
		props.shut()
		download(env, props.name, props.path, opts)
	}
	return dialog(footer(kit.T("Download"), style.Primary, false, props.shut, send),
		component.Text(kit.T("The archive contains its profiles' settings, and their keys unless it was made without keys. Only your account can read the file.")),
		withButton(input(kit.T("File or folder on this computer"), kit.T("Leave this empty to use the default folder, which is usually %s.", usual), usual, to),
			kit.T("Choose"), kit.T("Choose a folder"), func() {
				env.PickFile(kit.FilePick{Title: kit.T("Folder"), Folder: true, Pick: func(_ context.Context, path string) error {
					to.Set(path)
					return nil
				}})
			}),
		toggle(kit.T("Replace the file if it already exists"), "", replace),
	)
})

// download saves an archive from the server on this computer.
func download(env *kit.Env, name, path string, opts icebath.SaveOptions) {
	env.Task(kit.Task{Title: kit.T("Download %s", name), Run: func(ctx context.Context, log *kit.Log) error {
		opts.Progress = func(t icebath.Transfer) {
			log.Progress(kit.T("%s received", kit.Size(float64(t.Bytes))), 0, 0)
		}
		saved, _, err := env.Client.SaveBackup(ctx, path, opts)
		if err != nil {
			return err
		}
		say(log, style.Success, kit.T("Saved the archive, %s.", kit.Size(float64(saved.Size))))
		say(log, style.ToneAuto, saved.Path)
		say(log, style.Neutral, "SHA-256 "+saved.SHA256)
		return nil
	}})
}

// askUpload asks for an archive on this computer and uploads it to the server. After a successful upload it calls then, which can be nil.
func askUpload(env *kit.Env, kept *shelf, then func()) {
	env.PickFile(kit.FilePick{Title: kit.T("Archive on this computer"), Extensions: []string{".zip"},
		Pick: func(_ context.Context, path string) error {
			env.Task(kit.Task{Title: kit.T("Upload %s", filepath.Base(path)), Run: func(ctx context.Context, log *kit.Log) error {
				err := send(ctx, env, kept, path, log)
				if err == nil && then != nil {
					then()
				}
				return err
			}})
			return nil
		}})
}

// send uploads an archive to the server and records its upload ID.
func send(ctx context.Context, env *kit.Env, kept *shelf, path string, log *kit.Log) error {
	file, err := os.Open(path)
	if err != nil {
		if failed, ok := errors.AsType[*fs.PathError](err); ok {
			err = failed.Err
		}
		return errors.New(kit.T("The file %s could not be read: %s.", path, err.Error()))
	}
	defer file.Close()
	size := 0.0
	if about, err := file.Stat(); err == nil {
		size = float64(about.Size())
	}
	server := env.Client.Reach().Server
	sent, archive, err := env.Client.UploadBackup(ctx, file, func(t icebath.Transfer) {
		log.Progress(kit.T("%s of %s sent", kit.Size(float64(t.Bytes)), kit.Size(size)), float64(t.Bytes), size)
	})
	if err != nil {
		return err
	}
	kept.add(upload{server: server, id: sent.ID, name: filepath.Base(path), expires: sent.Expires, archive: archive})
	say(log, style.Success, kit.T("The server has the archive and keeps it until %s. You can verify or restore it on the \"Uploads\" tab.", kit.When(sent.Expires)))
	words, tone := signerWords(archive.GetSigner())
	say(log, tone, kit.T("Signed by: %s", words))
	if archive.GetProblem() != "" {
		say(log, style.Danger, archive.GetProblem())
	}
	return nil
}

// uploadsProps are the props of uploadsTab.
type uploadsProps struct {
	kept    *shelf
	uploads []upload
}

// uploadsTab lists the archives that were uploaded from this computer and not restored yet.
var uploadsTab = component.New(func(c *state.Ctx, props uploadsProps) element.Node {
	env := kit.Use(c)
	about := func(u upload) archiveProps {
		return archiveProps{kept: props.kept, at: source{upload: u.id}, name: u.name, archive: u.archive, expires: kit.When(u.expires)}
	}
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("Upload an archive from this computer to verify or restore it. The server keeps it for an hour, or until it is restored."),
		Actions: []kit.Action{{Label: kit.T("Upload an archive"), Key: "a", Primary: true,
			Do: func() { askUpload(env, props.kept, nil) }}},
	}, lead(kit.Table(kit.TableProps[upload]{
		Label: kit.T("Uploads"), Items: props.uploads, Key: func(u upload) string { return u.id },
		Selected: first(props.uploads, func(u upload) string { return u.id }),
		Empty:    kit.T("There are no uploaded archives on the server."),
		Columns: []kit.Column[upload]{
			{Title: kit.T("File"), Width: style.Fr(3), Text: func(u upload) string { return u.name }},
			{Title: kit.T("Contents"), Width: style.Fr(2), Text: func(u upload) string { return holds(u.archive.GetProfiles(), u.archive.GetShared()) }},
			{Title: kit.T("Size"), Width: 9, Align: style.End, Text: func(u upload) string { return kit.Size(float64(u.archive.GetSize())) }},
			{Title: kit.T("Signed by"), Width: 12, Text: func(u upload) string { return firstOf(archiveState(u.archive)) },
				Tone: func(u upload) style.Tone { return toneOf(archiveState(u.archive)) }},
			{Title: kit.T("Kept until"), Width: 15, Quiet: true, Text: func(u upload) string { return kit.Short(u.expires) }},
		},
		OnOpen:  func(u upload) { env.Push(u.name, archivePage(about(u))) },
		Actions: func(u upload) []kit.Action { return archiveActions(env, about(u)) },
	})))
})
