package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	backupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// backupStream is the event stream that one BackupService task sends.
type backupStream interface {
	// Receive returns the next event, and io.EOF once the stream ended
	Receive() (*backupv1.Event, error)
	// Close ends the stream
	Close() error
}

// backupOpening opens one task's stream.
type backupOpening func(ctx context.Context, service backupv1connect.BackupServiceClient) (backupStream, error)

// backupFollow follows one BackupService task to its end: it tells each line and the count of the files the task settled, and returns
// how the task ended.
func backupFollow(ctx context.Context, conn core.Conn, w *lang.Language, open backupOpening, told programsTold) (*backupv1.Done, error) {
	stream, err := open(ctx, backupv1connect.NewBackupServiceClient(conn))
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	for {
		event, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return nil, errors.New(w.T("The task ended before it said how it went."))
		}
		if err != nil {
			return nil, err
		}
		switch event.GetKind().(type) {
		case *backupv1.Event_Line:
			told.Line(event.GetLine(), programsPlain)
		case *backupv1.Event_Progress:
			progress := event.GetProgress()
			share := -1.0
			if progress.GetTotal() > 0 {
				share = float64(progress.GetDone()) / float64(progress.GetTotal())
			}
			told.Progress(w.T("%s of %s files", w.Number(progress.GetDone()), w.Number(progress.GetTotal())), share)
		case *backupv1.Event_Done:
			told.Progress("", -1)
			return event.GetDone(), nil
		}
	}
}

// task opens the dialog that runs one task on the server, and reads the lists again once it ended.
func (s backupScope) task(title string, run func(ctx context.Context, conn core.Conn, told programsTold) (string, error)) {
	s.nav.Ask(func(close func()) m.Node {
		return programsTask(programsTaskProps{Title: title, Run: run, Ended: s.reread, Close: close})
	})
}

// backupSignerInk returns the ink for telling a signature status.
func backupSignerInk(signer string) programsInk {
	switch backupSignerTone(signer) {
	case core.ToneGood:
		return programsGood
	case core.ToneWarn:
		return programsWarn
	case core.ToneError:
		return programsBad
	}
	return programsPlain
}

// createForm asks which profiles the archive to make holds and what it leaves out, starting from prefill, and makes it.
func (s backupScope) createForm(prefill *backupv1.CreateRequest) {
	w := s.w
	profiles := s.profiles.Value.GetProfiles()
	var fields []kit.Field
	if len(profiles) > 1 {
		for _, profile := range profiles {
			value := "true"
			if len(prefill.GetProfiles()) > 0 && !slices.Contains(prefill.GetProfiles(), profile.GetName()) {
				value = "false"
			}
			fields = append(fields, kit.Field{Key: "profile:" + profile.GetName(), Label: w.T("Back up the profile %s", profile.GetName()),
				Kind: kit.FieldToggle, Value: value})
		}
	}
	fields = append(fields,
		kit.Field{Key: "alone", Label: w.T("Leave out what every profile shares"), Kind: kit.FieldToggle, Value: strconv.FormatBool(prefill.GetAlone())},
		kit.Field{Key: "bare", Label: w.T("Leave out keys and passwords"), Kind: kit.FieldToggle, Value: strconv.FormatBool(prefill.GetBare()),
			Help: w.T("An archive without them is safer to hand on, and restoring it brings back no sign-ins.")},
		kit.Field{Key: "output", Label: w.T("Save on the host at"), Value: prefill.GetOutput(),
			Hint: kit.Tilde(s.archives.Value.GetFolder()), Help: w.T("A file or a folder. Leave it blank for the archive folder.")},
	)
	about := w.T("Makes a signed archive of every profile's settings, sessions and keys.")
	if len(profiles) > 1 {
		about = w.T("Makes a signed archive of the profiles you choose, with their settings, sessions and keys.")
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Back up now"), Action: w.T("Back up"), Close: close, Fields: fields, About: about,
			Submit: func(_ context.Context, values map[string]string) error {
				var chosen []string
				for _, profile := range profiles {
					if values["profile:"+profile.GetName()] == "true" {
						chosen = append(chosen, profile.GetName())
					}
				}
				if len(profiles) > 1 && len(chosen) == 0 {
					return errors.New(w.T("Choose at least one profile to back up."))
				}
				if len(chosen) == len(profiles) {
					chosen = nil
				}
				s.create(&backupv1.CreateRequest{Profiles: chosen, Alone: values["alone"] == "true", Bare: values["bare"] == "true",
					Output: strings.TrimSpace(values["output"])})
				return nil
			}})
	})
}

// create makes an archive as request asks, and tells what went into it and what it could not archive.
func (s backupScope) create(request *backupv1.CreateRequest) {
	w := s.w
	s.task(w.T("Back up now"), func(ctx context.Context, conn core.Conn, told programsTold) (string, error) {
		done, err := backupFollow(ctx, conn, w, func(ctx context.Context, service backupv1connect.BackupServiceClient) (backupStream, error) {
			return service.Create(ctx, request)
		}, told)
		if err != nil {
			return "", err
		}
		archive := done.GetArchive()
		for _, failed := range archive.GetFailed() {
			told.Line(failed, programsBad)
		}
		if failed := len(archive.GetFailed()); failed > 0 {
			told.Line(w.N(failed, "%d file could not be archived, so the archive is incomplete.",
				"%d files could not be archived, so the archive is incomplete.", failed), programsWarn)
		}
		for _, problem := range done.GetProblems() {
			told.Line(problem, programsBad)
		}
		if !archive.GetSecrets() {
			told.Line(w.T("Keys and passwords are excluded."), programsQuiet)
		}
		if left := archive.GetLeft(); len(left) > 0 {
			told.Line(w.T("Excluded by settings: %s.", w.List(left...)), programsQuiet)
		}
		for _, path := range done.GetPruned() {
			told.Line(w.T("Deleted the older archive %s.", kit.Tilde(path)), programsQuiet)
		}
		told.Offer(kit.Action{Title: w.T("Download it"), Run: func() { s.downloadForm(archive) }})
		return w.T("Saved %s: %s from %s, %s.", cmp.Or(archive.GetName(), kit.Tilde(archive.GetPath())),
			w.N(archive.GetFiles(), "%d file", "%d files", archive.GetFiles()), w.List(archive.GetProfiles()...),
			programsSize(w, archive.GetSize())), nil
	})
}

// verify checks the signature, the file digests and the databases in the archive that source names.
func (s backupScope) verify(source backupSource) {
	w := s.w
	s.task(w.T("Verify %s", source.title), func(ctx context.Context, conn core.Conn, told programsTold) (string, error) {
		done, err := backupFollow(ctx, conn, w, func(ctx context.Context, service backupv1connect.BackupServiceClient) (backupStream, error) {
			return service.Verify(ctx, &backupv1.VerifyRequest{Path: source.path, Snapshot: source.snapshot, Upload: source.upload})
		}, told)
		if err != nil {
			return "", err
		}
		told.Line(backupSigner(w, done.GetSigner()), backupSignerInk(done.GetSigner()))
		problems := done.GetProblems()
		for _, problem := range problems {
			told.Line(problem, programsBad)
		}
		if len(problems) > 0 {
			return "", errors.New(w.N(len(problems), "Verification found %d problem.", "Verification found %d problems.", len(problems)))
		}
		return w.T("Every file is intact, and the databases check out."), nil
	})
}

// restoreForm asks which profiles a restore of source brings back, under which name, and whether the restore includes what every
// profile shares, starting from prefill, then asks before it restores.
func (s backupScope) restoreForm(source backupSource, prefill *backupv1.RestoreRequest) {
	w := s.w
	var fields []kit.Field
	if len(source.profiles) > 1 {
		for _, profile := range source.profiles {
			value := "true"
			if len(prefill.GetProfiles()) > 0 && !slices.Contains(prefill.GetProfiles(), profile) {
				value = "false"
			}
			fields = append(fields, kit.Field{Key: "profile:" + profile, Label: w.T("Restore the profile %s", profile), Kind: kit.FieldToggle,
				Value: value})
		}
	}
	switch {
	case len(source.profiles) == 1:
		fields = append(fields, kit.Field{Key: "as", Label: w.T("Restore %s as", source.profiles[0]), Value: prefill.GetAs(),
			Hint: source.profiles[0], Help: w.T("A new profile name. Leave it blank to restore the profile under its own name.")})
	case len(source.profiles) > 1:
		fields = append(fields, kit.Field{Key: "as", Label: w.T("Restore as"), Value: prefill.GetAs(),
			Help: w.T("A new profile name, when you restore one profile. Leave it blank to keep each profile's name.")})
	}
	if source.shared {
		scope := "both"
		switch {
		case prefill.GetAlone():
			scope = "alone"
		case prefill.GetCommon():
			scope = "common"
		}
		fields = append(fields, kit.Field{Key: "scope", Label: w.T("What to restore"), Kind: kit.FieldChoice, Value: scope, Options: []kit.Option{
			{Value: "both", Title: w.T("The profiles and what every profile shares")},
			{Value: "alone", Title: w.T("Only the profiles")},
			{Value: "common", Title: w.T("Only what every profile shares")},
		}})
	}
	request := func(values map[string]string) (*backupv1.RestoreRequest, error) {
		request := &backupv1.RestoreRequest{Path: source.path, Snapshot: source.snapshot, Upload: source.upload,
			As: strings.TrimSpace(values["as"]), Trust: prefill.GetTrust(), Others: prefill.GetOthers()}
		switch values["scope"] {
		case "alone":
			request.Alone = true
		case "common":
			request.Common = true
		}
		chosen := source.profiles
		if len(source.profiles) > 1 {
			chosen = nil
			for _, profile := range source.profiles {
				if values["profile:"+profile] == "true" {
					chosen = append(chosen, profile)
				}
			}
			if len(chosen) == 0 && !request.GetCommon() {
				return nil, errors.New(w.T("Choose at least one profile, or restore only what every profile shares."))
			}
			if len(chosen) < len(source.profiles) {
				request.Profiles = chosen
			}
		}
		if request.GetAs() != "" && len(chosen) != 1 {
			return nil, errors.New(w.T("A new name works for one profile at a time. Choose the one profile to restore under it."))
		}
		return request, nil
	}
	if len(fields) == 0 {
		asked, _ := request(map[string]string{})
		s.restoreConfirm(source, asked)
		return
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Restore %s", source.title), Action: w.T("Next"), Close: close, Fields: fields,
			About: w.T("Choose what the restore brings back. The next step asks before anything is written."),
			Submit: func(_ context.Context, values map[string]string) error {
				asked, err := request(values)
				if err != nil {
					return err
				}
				s.restoreConfirm(source, asked)
				return nil
			}})
	})
}

// restoreConfirm asks before a restore writes over this installation's files, and restores.
func (s backupScope) restoreConfirm(source backupSource, request *backupv1.RestoreRequest) {
	w := s.w
	profiles := request.GetProfiles()
	if len(profiles) == 0 {
		profiles = source.profiles
	}
	var what []string
	switch {
	case request.GetCommon():
	case request.GetAs() != "" && len(profiles) == 1:
		what = append(what, w.T("the profile %s as %s", profiles[0], request.GetAs()))
	case len(profiles) > 0:
		what = append(what, w.N(len(profiles), "the profile %s", "the profiles %s", w.List(profiles...)))
	}
	if source.shared && !request.GetAlone() {
		what = append(what, w.T("what every profile shares"))
	}
	detail := w.T("Brings back everything in it.")
	if len(what) > 0 {
		detail = w.T("Brings back %s.", w.List(what...))
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Restore %s?", source.title), Detail: detail, Danger: true, Action: w.T("Restore"),
			About: w.T("The settings, sessions and keys it brings back replace the ones here. The files it writes over are saved to a snapshot first, so you can undo the restore."),
			Close: close,
			Run: func(context.Context) error {
				s.restore(source, request)
				return nil
			}})
	})
}

// backupAgain returns a copy of a restore request, which a restore sent again changes.
func backupAgain(request *backupv1.RestoreRequest) *backupv1.RestoreRequest {
	return &backupv1.RestoreRequest{Path: request.GetPath(), Snapshot: request.GetSnapshot(), Profiles: request.GetProfiles(),
		Alone: request.GetAlone(), As: request.GetAs(), Trust: request.GetTrust(), Others: request.GetOthers(), Common: request.GetCommon(),
		Upload: request.GetUpload()}
}

// restore runs a restore and tells what it wrote, what it kept and what it staged. A restore that stops to ask for trust in the
// archive's key, or because other clients' windows have the profiles open, offers to send it again with the user's consent.
func (s backupScope) restore(source backupSource, request *backupv1.RestoreRequest) {
	w, setUploads := s.w, s.setUploads
	s.task(w.T("Restore %s", source.title), func(ctx context.Context, conn core.Conn, told programsTold) (string, error) {
		done, err := backupFollow(ctx, conn, w, func(ctx context.Context, service backupv1connect.BackupServiceClient) (backupStream, error) {
			return service.Restore(ctx, request)
		}, told)
		if err != nil {
			return "", err
		}
		switch {
		case done.GetUntrusted():
			for _, problem := range done.GetProblems() {
				told.Line(problem, programsWarn)
			}
			if key := done.GetKey(); key != "" {
				told.Line(w.T("Signing key %s", key), programsQuiet)
			}
			told.Offer(kit.Action{Title: w.T("Trust and restore"), Danger: true, Run: func() { s.trust(source, request, done) }})
			return "", errors.New(w.T("Nothing was restored, because no key this installation trusts signed the archive."))
		case done.GetWindows() > 0:
			told.Line(w.N(done.GetWindows(), "%d window in another client has these profiles open.",
				"%d windows in other clients have these profiles open.", done.GetWindows()), programsWarn)
			told.Offer(kit.Action{Title: w.T("Restore anyway"), Danger: true, Run: func() { s.others(source, request) }})
			return "", errors.New(w.T("Nothing was restored while other windows have these profiles open. Close them, or restore anyway."))
		}
		if upload := request.GetUpload(); upload != "" {
			setUploads(func(held []backupUpload) []backupUpload {
				return slices.DeleteFunc(slices.Clone(held), func(one backupUpload) bool { return one.id == upload })
			})
		}
		for _, fewer := range done.GetFewer() {
			told.Line(fewer, programsWarn)
		}
		for _, problem := range done.GetProblems() {
			told.Line(problem, programsBad)
		}
		if failed := len(done.GetProblems()); failed > 0 {
			told.Line(w.N(failed, "%d file could not be written.", "%d files could not be written.", failed), programsBad)
		}
		local := 0
		for _, kept := range done.GetKept() {
			if kept.GetHow() == "local" {
				local++
			}
		}
		if local > 0 {
			told.Line(w.N(local, "Kept this installation's version of %d file.", "Kept this installation's version of %d files.", local), programsQuiet)
		}
		if relinked := done.GetRelinked(); relinked != "" {
			told.Line(relinked, programsWarn)
		}
		if staging := done.GetStaging(); staging != "" {
			told.Line(staging, programsWarn)
		}
		for _, parked := range done.GetParked() {
			told.Line(parked.GetSaid(), programsQuiet)
		}
		if undo := done.GetUndo(); undo != "" {
			told.Line(w.T("The files it wrote over are in the snapshot %s. Restoring that snapshot undoes this restore.", undo), programsQuiet)
			told.Offer(kit.Action{Title: w.T("Undo the restore"), Danger: true, Run: func() {
				s.restoreConfirm(backupSource{snapshot: undo, title: undo}, &backupv1.RestoreRequest{Snapshot: undo})
			}})
		}
		return w.N(done.GetWritten(), "Restored %d file.", "Restored %d files.", done.GetWritten()), nil
	})
}

// trust asks whether the user trusts the key, or the missing signature, of an archive a restore stopped for, and restores it again
// trusting it.
func (s backupScope) trust(source backupSource, request *backupv1.RestoreRequest, done *backupv1.Done) {
	w := s.w
	about := w.T("A restore writes back settings, allowlists and keys that can turn on what was turned off. Restore it only if you made it or trust who did.")
	if problems := done.GetProblems(); len(problems) > 0 {
		about = problems[0]
	}
	detail := w.T("The archive is not signed.")
	if key := done.GetKey(); key != "" {
		detail = w.T("Signing key %s", key)
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Trust %s?", source.title), Detail: detail, About: about, Danger: true,
			Action: w.T("Trust and restore"), Close: close,
			Run: func(context.Context) error {
				next := backupAgain(request)
				next.Trust = true
				s.restore(source, next)
				return nil
			}})
	})
}

// others asks whether to restore while other clients' windows have the profiles open, and restores again when the user agrees.
func (s backupScope) others(source backupSource, request *backupv1.RestoreRequest) {
	w := s.w
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Restore while other windows are open?"), Danger: true, Action: w.T("Restore anyway"),
			About: w.T("Those windows keep their own copy of the profiles, and may write over what the restore brings back. Close them first when you can."),
			Close: close,
			Run: func(context.Context) error {
				next := backupAgain(request)
				next.Others = true
				s.restore(source, next)
				return nil
			}})
	})
}

// downloadForm asks where on this computer an archive goes, and downloads it.
func (s backupScope) downloadForm(archive *backupv1.Archive) {
	w := s.w
	name := cmp.Or(archive.GetName(), kit.Tilde(archive.GetPath()))
	// A blank path saves to the first folder the client keeps downloaded backups in, which the field shows.
	hint := w.T("The backups folder on this computer")
	help := w.T("A folder, or a file name that ends in .zip. Leave it blank for the backups folder on this computer.")
	if folders, err := icebath.Folders(icebath.DownloadBackup, ""); err == nil && len(folders) > 0 {
		hint = kit.Tilde(folders[0])
		help = w.T("A folder, or a file name that ends in .zip. Leave it blank for %s, which a download passes over when it lies in a git checkout.",
			kit.Tilde(folders[0]))
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Download %s", name), Action: w.As("verb", "Download"), Close: close,
			About: w.T("Saves the archive on this computer, readable only by your account, since it has every profile's settings and, unless it was made without them, their keys."),
			Fields: []kit.Field{
				{Key: "path", Label: w.T("Save to"), Hint: hint, Help: help},
				{Key: "overwrite", Label: w.T("Replace a file that is there already"), Kind: kit.FieldToggle, Value: "false"},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				s.download(archive, strings.TrimSpace(values["path"]), values["overwrite"] == "true")
				return nil
			}})
	})
}

// download saves an archive from the host onto this machine at path, with the bytes that came as its progress.
func (s backupScope) download(archive *backupv1.Archive, path string, overwrite bool) {
	w, app := s.w, s.app
	name := cmp.Or(archive.GetName(), kit.Tilde(archive.GetPath()))
	size := archive.GetSize()
	s.task(w.T("Download %s", name), func(ctx context.Context, _ core.Conn, told programsTold) (string, error) {
		client := app.Client()
		if client == nil {
			return "", core.ErrOffline
		}
		saved, _, err := client.SaveBackup(ctx, archive.GetPath(), icebath.SaveOptions{Path: path, Overwrite: overwrite,
			Progress: func(moved icebath.Transfer) {
				share := -1.0
				if size > 0 {
					share = float64(moved.Bytes) / float64(size)
				}
				told.Progress(w.T("%s of %s", w.Size(float64(moved.Bytes)), cmp.Or(programsSize(w, size), w.T("unknown"))), share)
			}})
		if err != nil {
			return "", err
		}
		told.Line(w.T("SHA-256 %s", saved.SHA256), programsQuiet)
		return w.T("Saved to %s.", kit.Tilde(saved.Path)), nil
	})
}

// uploadPrompt asks for the archive on this computer to send to the server, starting from path, and sends it.
func (s backupScope) uploadPrompt(path string) {
	w := s.w
	s.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Upload an archive"), Hint: "~/icebath-backups/backup.zip", Value: path,
			About:  w.T("Sends a backup archive from this computer to the server, which keeps it for an hour so you can verify or restore it."),
			Action: w.T("Upload"), Close: close,
			Submit: func(_ context.Context, value string) error {
				local, err := backupLocal(w, value)
				if err != nil {
					return err
				}
				s.upload(local)
				return nil
			}})
	})
}

// backupLocal returns the absolute path to the file on this computer that the user typed, with ~ for their home folder, and says why
// it cannot be sent when that path is not a file.
func backupLocal(w *lang.Language, typed string) (string, error) {
	path := strings.TrimSpace(typed)
	if path == "" {
		return "", errors.New(w.T("Give the path to the archive on this computer."))
	}
	if rest, ok := strings.CutPrefix(path, "~"); ok && (rest == "" || strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, string(filepath.Separator))) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New(w.T("Your home folder cannot be found, so give the full path."))
		}
		path = filepath.Join(home, rest)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", errors.New(w.T("%s is not a path on this computer.", typed))
	}
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return "", errors.New(w.T("There is no file at %s on this computer.", kit.Tilde(path)))
	case info.IsDir():
		return "", errors.New(w.T("%s is a folder. Give the archive file in it.", kit.Tilde(path)))
	}
	return path, nil
}

// upload sends the archive at path on this computer to the server, keeps the upload in the archives tab, and offers to restore it.
func (s backupScope) upload(path string) {
	w, app, setUploads, toTab := s.w, s.app, s.setUploads, s.toTab
	file := filepath.Base(path)
	s.task(w.T("Upload %s", file), func(ctx context.Context, _ core.Conn, told programsTold) (string, error) {
		client := app.Client()
		if client == nil {
			return "", core.ErrOffline
		}
		opened, err := os.Open(path)
		if err != nil {
			return "", errors.New(w.T("This computer cannot read %s.", kit.Tilde(path)))
		}
		defer opened.Close()
		size := int64(0)
		if info, err := opened.Stat(); err == nil {
			size = info.Size()
		}
		uploaded, archive, err := client.UploadBackup(ctx, opened, func(moved icebath.Transfer) {
			share := -1.0
			if size > 0 {
				share = float64(moved.Bytes) / float64(size)
			}
			told.Progress(w.T("%s of %s sent", w.Size(float64(moved.Bytes)), cmp.Or(programsSize(w, size), w.T("unknown"))), share)
		})
		if err != nil {
			return "", err
		}
		held := backupUpload{id: uploaded.ID, file: file, archive: archive, expires: uploaded.Expires}
		setUploads(func(list []backupUpload) []backupUpload {
			kept := slices.DeleteFunc(slices.Clone(list), func(one backupUpload) bool { return one.id == held.id })
			return append([]backupUpload{held}, kept...)
		})
		toTab(backupTabArchives)
		if profiles := archive.GetProfiles(); len(profiles) > 0 {
			told.Line(w.N(len(profiles), "It has the profile %s.", "It has the profiles %s.", w.List(profiles...)), programsPlain)
		}
		told.Line(backupSigner(w, archive.GetSigner()), backupSignerInk(archive.GetSigner()))
		if problem := archive.GetProblem(); problem != "" {
			told.Line(problem, programsBad)
			return "", errors.New(w.T("The server cannot read the archive."))
		}
		source := backupSource{upload: held.id, title: file, profiles: archive.GetProfiles(), shared: archive.GetShared()}
		told.Offer(kit.Action{Title: w.T("Restore it"), Danger: true, Run: func() { s.restoreForm(source, nil) }})
		return w.T("Sent. The server keeps it until %s, or until a restore uses it.", programsWhen(w, uploaded.Expires)), nil
	})
}
