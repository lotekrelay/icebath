package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	backupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	profilev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// backupView shows the signed archives of the settings folder, which /backup owns.
func backupView() View {
	return View{
		Target: "backup", Also: []string{"backups"}, Title: "Backups",
		About: "Signed archives of every profile: make, verify, restore, download and upload them", Group: GroupSystem,
		Words: "archive restore export import signed zip schedule databases repair",
		Render: func(open Open) m.Node {
			return backupPage(backupOpen{open: open, tab: backupTabArchives, command: "backup"})
		},
	}
}

// snapshotView shows the quick snapshots of the settings folder, which /snapshot owns.
func snapshotView() View {
	return View{
		Target: "snapshot", Also: []string{"snap", "snapshots"}, Title: "Snapshots",
		About: "Quick snapshots of settings, sessions and keys to go back to", Group: GroupSystem,
		Words: "undo rollback restore point quick backup",
		Render: func(open Open) m.Node {
			return backupPage(backupOpen{open: open, tab: backupTabSnapshots, command: "snapshot"})
		},
	}
}

// The backups view's tabs.
const (
	// backupTabArchives lists the archives and the uploads
	backupTabArchives = "archives"
	// backupTabSnapshots lists the snapshots
	backupTabSnapshots = "snapshots"
	// backupTabOverview shows the schedule, a backup's contents and the databases
	backupTabOverview = "overview"
)

// backupOpen describes how the backups view opens.
type backupOpen struct {
	// open is how the window opened the view
	open Open
	// tab is the tab the view starts on, and command the slash command the argument belongs to
	tab, command string
}

// backupUpload is an archive the user sent from this computer, which the server keeps for a verify or a restore.
type backupUpload struct {
	// id is the upload's ID in later calls, and file is the name of the file the user sent
	id, file string
	// archive is the server's description of the uploaded archive
	archive *backupv1.Archive
	// expires is when the server drops the upload if no restore used it
	expires time.Time
}

// backupItem is one row in the archives tab: an archive in the archive folder, or an upload.
type backupItem struct {
	// archive is the server's description of the archive, from Archives or from the upload
	archive *backupv1.Archive
	// upload is set for an archive the user sent from this computer
	upload *backupUpload
}

// backupSource is what a verify or a restore reads: an archive path, a snapshot or an upload, and its contents.
type backupSource struct {
	// path, snapshot and upload identify it, and exactly one of them is set
	path, snapshot, upload string
	// title is its name for the user
	title string
	// profiles are the profiles in it, and shared says it includes the state every profile shares
	profiles []string
	shared   bool
}

// backupScope is everything the backups view's tabs need to draw and act, gathered by the view for one draw.
type backupScope struct {
	// app, w, th, nav and run are the window, its words, its theme, the way around it and the way to act on the server
	app *core.App
	w   *lang.Language
	th  m.Theme
	nav kit.Nav
	run kit.Run
	// archives, snapshots, contents and profiles are what the server lists
	archives  kit.Load[*backupv1.ArchivesResponse]
	snapshots kit.Load[*backupv1.SnapshotsResponse]
	contents  kit.Load[*backupv1.ContentsResponse]
	profiles  kit.Load[*profilev1.ListResponse]
	// previewed are the backup choices for the contents preview, nil when the backup covers everything, and setPreviewed changes them
	previewed    *backupv1.ContentsRequest
	setPreviewed func(*backupv1.ContentsRequest)
	// uploads are the archives sent from this computer, and setUploads changes them
	uploads    []backupUpload
	setUploads func(func([]backupUpload) []backupUpload)
	// checked is how the last database check ended, nil before the first, and setChecked keeps another
	checked    *backupv1.Done
	setChecked func(*backupv1.Done)
	// frame returns the view's frame for the tab that shows, with the tab's actions before the actions common to every tab
	frame func(actions ...kit.Action) kit.PageProps
	// chosen is the archive or the snapshot to choose when a tab opens
	chosen string
	// toTab shows another tab
	toTab func(id string)
}

// backupPage draws the settings folder's archives, snapshots and schedule, and creates, verifies, restores, downloads, uploads and
// deletes them.
var backupPage = m.Component(func(c *m.Ctx, p backupOpen) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	_, words := programsWords(p.open.Argument)
	verb, rest := "", []string(nil)
	if len(words) > 0 {
		verb, rest = strings.ToLower(words[0]), words[1:]
	}
	first := p.tab
	if p.command == "backup" && (verb == "contents" || verb == "check" || verb == "mend" || verb == "repair") {
		first = backupTabOverview
	}
	tab, setTab := m.UseState(c, first)
	uploads, setUploads := m.UseUpdater(c, []backupUpload(nil))
	checked, setChecked := m.UseState(c, (*backupv1.Done)(nil))
	archives := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*backupv1.ArchivesResponse, error) {
		return backupv1connect.NewBackupServiceClient(conn).Archives(ctx, &backupv1.ArchivesRequest{})
	}, nil)
	snapshots := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*backupv1.SnapshotsResponse, error) {
		return backupv1connect.NewBackupServiceClient(conn).Snapshots(ctx, &backupv1.SnapshotsRequest{})
	}, nil)
	previewed, setPreviewed := m.UseState(c, (*backupv1.ContentsRequest)(nil))
	wanted := tab == backupTabOverview
	contents := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*backupv1.ContentsResponse, error) {
		if !wanted {
			return nil, nil
		}
		return backupv1connect.NewBackupServiceClient(conn).Contents(ctx, &backupv1.ContentsRequest{Profiles: previewed.GetProfiles(),
			Alone: previewed.GetAlone(), Bare: previewed.GetBare()})
	}, nil, wanted, previewed)
	profiles := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*profilev1.ListResponse, error) {
		return profilev1connect.NewProfileServiceClient(conn).List(ctx, &profilev1.ListRequest{})
	}, nil)

	s := backupScope{app: app, w: w, th: th, nav: nav, run: run, archives: archives, snapshots: snapshots, contents: contents,
		profiles: profiles, previewed: previewed, setPreviewed: setPreviewed, uploads: uploads, setUploads: setUploads, checked: checked,
		setChecked: setChecked, toTab: setTab}
	plain, _ := backupFlags(rest, "profile", "as", "to")
	if len(plain) > 0 && !slices.Contains([]string{"create", "take", "new", "prune"}, verb) {
		s.chosen = s.find(p.command, plain[0])
	}
	tabs := []kit.Tab{
		{ID: backupTabArchives, Title: w.T("Archives"), Count: len(archives.Value.GetArchives()) + len(uploads)},
		{ID: backupTabSnapshots, Title: w.T("Snapshots"), Count: len(snapshots.Value.GetSnapshots())},
		{ID: backupTabOverview, Title: w.T("Schedule and health")},
	}
	title := w.T("Backups")
	if p.command == "snapshot" {
		title = w.T("Snapshots")
	}
	s.frame = func(actions ...kit.Action) kit.PageProps {
		common := []kit.Action{
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("backup") }},
			{Key: "R", Title: w.T("refresh"), Run: s.reread},
		}
		return kit.PageProps{Title: title, Tabs: tabs, Tab: tab, OnTab: setTab, Close: p.open.Close, Note: s.note(tab),
			Busy:    run.Busy || (archives.Loading && archives.Ready) || (snapshots.Loading && snapshots.Ready),
			Actions: append(actions, common...)}
	}

	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		read := func(ready bool, problem string) bool { return ready || problem != "" }
		if acted.Current || !read(archives.Ready, archives.Problem) || !read(snapshots.Ready, snapshots.Problem) ||
			!read(profiles.Ready, profiles.Problem) {
			return nil
		}
		acted.Current = true
		s.act(p.command, verb, rest)
		return nil
	}, archives.Ready, archives.Problem, snapshots.Ready, snapshots.Problem, profiles.Ready, profiles.Problem)

	switch tab {
	case backupTabSnapshots:
		return s.snapshotsTab()
	case backupTabOverview:
		return s.overviewTab()
	}
	return s.archivesTab()
})

// reread reads the archives, the snapshots and a backup's contents again.
func (s backupScope) reread() {
	s.archives.Reload()
	s.snapshots.Reload()
	s.contents.Reload()
}

// note returns the quiet line beside the view's title for tab: the schedule, or how many snapshots the settings keep.
func (s backupScope) note(tab string) string {
	w := s.w
	switch tab {
	case backupTabSnapshots:
		if kept := s.snapshots.Value.GetKept(); kept > 0 {
			return w.T("keeps the newest %d", kept)
		}
	case backupTabArchives:
		return backupSchedule(w, s.archives.Value)
	}
	return ""
}

// backupSchedule says in a few words what the schedule makes next and when.
func backupSchedule(w *lang.Language, listed *backupv1.ArchivesResponse) string {
	next := backupNext(w, programsAt(listed.GetNext()))
	switch listed.GetSchedule() {
	case "snapshot":
		if next != "" {
			return w.T("next snapshot %s", next)
		}
		return w.T("snapshots on schedule")
	case "full":
		if next != "" {
			return w.T("next full backup %s", next)
		}
		return w.T("full backups on schedule")
	case "off":
		return w.T("schedule off")
	}
	return ""
}

// backupNext says when the scheduled backup runs next: due now once that moment passed, and nothing when there is no moment.
func backupNext(w *lang.Language, at time.Time) string {
	switch {
	case at.IsZero():
		return ""
	case !at.After(time.Now()):
		return w.T("due now")
	}
	return programsWhen(w, at)
}

// find returns the row key for the archive or the snapshot that word names: its number in the list, its file name, its path or its
// ID. It returns word itself when nothing matches.
func (s backupScope) find(command, word string) string {
	if command == "snapshot" {
		listed := s.snapshots.Value.GetSnapshots()
		if n, err := strconv.Atoi(word); err == nil && n >= 1 && n <= len(listed) {
			return listed[n-1].GetId()
		}
		return word
	}
	listed := s.archives.Value.GetArchives()
	if n, err := strconv.Atoi(word); err == nil && n >= 1 && n <= len(listed) {
		return listed[n-1].GetPath()
	}
	for _, archive := range listed {
		if archive.GetName() == word || archive.GetPath() == word {
			return archive.GetPath()
		}
	}
	return word
}

// items returns the archives tab's rows: the uploads first, then the archives newest first.
func (s backupScope) items() []backupItem {
	items := make([]backupItem, 0, len(s.uploads)+len(s.archives.Value.GetArchives()))
	for n := range s.uploads {
		items = append(items, backupItem{archive: s.uploads[n].archive, upload: &s.uploads[n]})
	}
	for _, archive := range s.archives.Value.GetArchives() {
		items = append(items, backupItem{archive: archive})
	}
	return items
}

// backupItemKey tells one row in the archives tab from every other.
func backupItemKey(item backupItem) string {
	if item.upload != nil {
		return "upload:" + item.upload.id
	}
	return item.archive.GetPath()
}

// archivesTab lists the archives and the uploads, and shows each one's contents and who signed it.
func (s backupScope) archivesTab() m.Node {
	w, th := s.w, s.th
	archives := s.archives
	create := kit.Action{Key: "n", Title: w.T("back up now"), Main: true, Run: func() { s.createForm(nil) }}
	return kit.Browse(kit.BrowseProps[backupItem]{
		Page: s.frame(create,
			kit.Action{Key: "f", Title: w.T("upload a file"), Run: func() { s.uploadPrompt("") }},
			kit.Action{Key: "p", Title: w.T("prune"), Run: func() { s.prunePrompt(false, "") },
				Off: off(len(archives.Value.GetArchives()) == 0, w.T("There are no archives to prune."))},
		),
		ID:     "backup-archives",
		Items:  s.items(),
		Choose: s.chosen,
		Empty: kit.EmptyProps{Loading: !archives.Ready && archives.Problem == "", Problem: archives.Problem, Title: w.T("No archives yet"),
			About:  w.T("An archive is a signed copy of every profile's settings, sessions and keys, which a restore brings back on this or another computer."),
			Action: &create},
		Row: func(item backupItem) kit.Row {
			return backupArchiveRow(w, item)
		},
		Detail: func(item backupItem) m.Node {
			return backupArchiveDetail(w, th, item)
		},
		Actions: func(item backupItem) []kit.Action {
			return s.archiveActions(item)
		},
	})
}

// backupArchiveRow says how one archive reads in the list: its name, when it was made and its size, and a badge for how it was made or
// signed.
func backupArchiveRow(w *lang.Language, item backupItem) kit.Row {
	archive := item.archive
	made := programsAt(archive.GetMade())
	row := kit.Row{Key: backupItemKey(item), Title: cmp.Or(archive.GetName(), kit.OneLine(archive.GetPath())),
		Note: strings.TrimSpace(kit.Since(w, made) + "  " + programsSize(w, archive.GetSize())), Group: kit.Day(w, made),
		Tone: backupSignerTone(archive.GetSigner()), Find: strings.Join(archive.GetProfiles(), " ")}
	if item.upload != nil {
		row.Title = cmp.Or(item.upload.file, row.Title)
		row.Group = w.T("Sent from this computer")
		row.Note = programsSize(w, archive.GetSize())
		row.Badge = w.As("noun", "upload")
	}
	switch {
	case archive.GetProblem() != "":
		row.Tone, row.Badge = core.ToneError, w.T("unreadable")
	case archive.GetSigner() == "forged":
		row.Badge = w.T("forged")
	case archive.GetSigner() == "unsigned":
		row.Badge = w.T("unsigned")
	case archive.GetSigner() == "other":
		row.Badge = w.T("other key")
	case len(archive.GetFailed()) > 0:
		row.Tone, row.Badge = core.ToneWarn, w.T("incomplete")
	case item.upload != nil:
	case archive.GetReason() == "schedule":
		row.Badge = w.T("scheduled")
	case archive.GetReason() == "update":
		row.Badge = w.T("before update")
	}
	return row
}

// backupSignerTone returns the tone for drawing a signature status.
func backupSignerTone(signer string) core.Tone {
	switch signer {
	case "own", "trusted":
		return core.ToneGood
	case "forged":
		return core.ToneError
	case "other", "unsigned":
		return core.ToneWarn
	}
	return core.ToneInfo
}

// backupSigner says a signature status in words.
func backupSigner(w *lang.Language, signer string) string {
	switch signer {
	case "own":
		return w.T("Signed by this installation")
	case "trusted":
		return w.T("Signed by an installation you trust")
	case "other":
		return w.T("Signed by another installation")
	case "unsigned":
		return w.T("Not signed")
	case "forged":
		return w.T("The signature does not match: it was changed after signing")
	}
	return kit.OneLine(signer)
}

// backupReason says why an archive or a snapshot was made.
func backupReason(w *lang.Language, reason string) string {
	switch reason {
	case "hand", "snapshot":
		return w.T("By hand")
	case "schedule":
		return w.T("On schedule")
	case "update":
		return w.T("Before an update")
	case "restore":
		return w.T("Before a restore")
	}
	return kit.OneLine(reason)
}

// backupArchiveDetail says what is in an archive, who signed it and where it is.
func backupArchiveDetail(w *lang.Language, th m.Theme, item backupItem) m.Node {
	archive := item.archive
	made := programsAt(archive.GetMade())
	keys := w.T("Excluded")
	if archive.GetSecrets() {
		keys = w.T("Included")
	}
	facts := []kit.Fact{
		{Name: w.T("Why"), Value: off(item.upload == nil, backupReason(w, archive.GetReason()))},
		{Name: w.T("Size"), Value: programsSize(w, archive.GetSize())},
		{Name: w.T("Files"), Value: programsCount(w, int64(archive.GetFiles()))},
		{Name: w.T("Unpacked"), Value: programsSize(w, archive.GetBytes())},
		{Name: w.T("Profiles"), Value: w.List(archive.GetProfiles()...)},
		{Name: w.T("Shared state"), Value: programsYes(w, archive.GetShared())},
		{Name: w.T("Keys and passwords"), Value: keys},
		{Name: w.T("Signature"), Value: backupSigner(w, archive.GetSigner()), Tone: backupSignerTone(archive.GetSigner())},
		{Name: w.T("Signing key"), Value: archive.GetKey(), Code: true},
		{Name: w.T("Made with"), Value: off(archive.GetVersion() != "", w.T("icebath %s", archive.GetVersion()))},
		{Name: w.T("Made on"), Value: archive.GetHost()},
		{Name: w.T("Path"), Value: off(item.upload == nil, kit.Tilde(archive.GetPath())), Code: true},
		{Name: w.T("Problem"), Value: archive.GetProblem(), Tone: core.ToneError},
	}
	if item.upload != nil {
		// An upload's heading says where it came from, so its facts say when it was made.
		facts = append([]kit.Fact{{Name: w.T("Made"), Value: programsWhen(w, made)}}, facts...)
		facts = append(facts, kit.Fact{Name: w.T("Kept until"), Value: programsWhen(w, item.upload.expires)})
	}
	title := cmp.Or(archive.GetName(), kit.OneLine(archive.GetPath()))
	about := programsWhen(w, made)
	if item.upload != nil {
		title = cmp.Or(item.upload.file, title)
		about = w.T("Sent from this computer. A restore that uses it, or an hour without use, removes it from the server.")
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, title, about),
		kit.Facts(facts),
		kit.Part(th, w.T("Excluded by settings"), kit.Items(th, core.ToneInfo, archive.GetLeft()...)),
		kit.Part(th, w.T("Files that could not be archived"), kit.Items(th, core.ToneError, archive.GetFailed()...)),
	)
}

// archiveActions returns what the user can do with an archive or an upload.
func (s backupScope) archiveActions(item backupItem) []kit.Action {
	w := s.w
	archive := item.archive
	source := backupSource{path: archive.GetPath(), title: cmp.Or(archive.GetName(), kit.OneLine(archive.GetPath())),
		profiles: archive.GetProfiles(), shared: archive.GetShared()}
	if item.upload != nil {
		source.path, source.upload, source.title = "", item.upload.id, cmp.Or(item.upload.file, source.title)
	}
	unreadable := off(archive.GetProblem() != "", w.T("The archive cannot be read."))
	acts := []kit.Action{
		{Key: "enter", Title: w.T("restore"), Main: true, Danger: true, Off: unreadable, Run: func() { s.restoreForm(source, nil) }},
		{Key: "t", Title: w.T("verify"), Run: func() { s.verify(source) }},
	}
	if item.upload != nil {
		return acts
	}
	acts = append(acts,
		kit.Action{Key: "w", Title: w.T("download"), Off: unreadable, Run: func() { s.downloadForm(archive) }},
		kit.Action{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { s.removeArchive(archive) }},
		kit.Action{Key: "c", Title: w.T("copy path"), Run: func() { s.copy(archive.GetPath()) }},
	)
	return acts
}

// copy puts an archive's path on the clipboard, and shows it.
func (s backupScope) copy(text string) {
	w := s.w
	s.nav.Ask(func(close func()) m.Node {
		return backupCopied(backupCopiedProps{title: w.T("Copied"), about: w.T("Copied host path to clipboard."),
			text: text, close: close})
	})
}

// backupCopiedProps are the inputs for drawing the dialog that copies a text. Its texts are in the window's language already.
type backupCopiedProps struct {
	// title is the dialog's title, and about says what was copied and why
	title, about string
	// text is what is copied
	text string
	// close closes the dialog
	close func()
}

// backupCopied copies a text to the clipboard as it opens, and shows what it copied in case the user's terminal does not pass text to
// the clipboard.
var backupCopied = m.Component(func(c *m.Ctx, p backupCopiedProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	clip := m.UseClipboard(c)
	m.UseEffect(c, func() m.Cleanup {
		clip.Copy(p.text)
		return nil
	}, m.OnMount)
	return m.Dialog(m.DialogProps{Open: true, Title: p.title, Width: kit.DialogWidth(win.W, 72), OnClose: p.close,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "copied-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true, OnClick: p.close})),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Quiet(th, p.about),
		kit.Block(th, p.text)))
})

// removeArchive asks before it deletes an archive, and deletes it.
func (s backupScope) removeArchive(archive *backupv1.Archive) {
	w, app := s.w, s.app
	reload := s.archives.Reload
	name := cmp.Or(archive.GetName(), kit.OneLine(archive.GetPath()))
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete the archive %s?", name), Detail: kit.Tilde(archive.GetPath()), Danger: true,
			About:  w.T("The archive file is deleted from the host, and nothing can be restored from it afterwards."),
			Action: w.T("Delete"), Close: close,
			Run: func(ctx context.Context) error {
				_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*backupv1.RemoveResponse, error) {
					return backupv1connect.NewBackupServiceClient(conn).Remove(ctx, &backupv1.RemoveRequest{Path: archive.GetPath(),
						RequestId: uuid.NewString()})
				})
				if err == nil {
					reload()
				}
				return err
			}})
	})
}

// prunePrompt asks how many archives or snapshots to keep, starting from keep, then asks before it deletes the older ones.
func (s backupScope) prunePrompt(snapshots bool, keep string) {
	w := s.w
	title, about := w.T("Prune the archives"), w.T("Keeps the newest archives of each kind, made by hand, on schedule and before updates. Leave it blank for the counts the settings keep.")
	hint := w.T("The settings' count")
	if snapshots {
		title, about = w.T("Prune the snapshots"), w.T("Keeps the newest snapshots. Leave it blank for the count the settings keep.")
		if kept := s.snapshots.Value.GetKept(); kept > 0 {
			hint = w.T("%d, the settings' count", kept)
		}
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: title, About: about, Hint: hint, Value: keep, Action: w.T("Next"),
			Close: close,
			Submit: func(_ context.Context, value string) error {
				count := 0
				if value = strings.TrimSpace(value); value != "" {
					n, err := strconv.Atoi(value)
					if err != nil || n < 1 {
						return errors.New(w.T("Give a number of at least 1, or leave the field blank."))
					}
					count = n
				}
				s.prune(snapshots, count)
				return nil
			}})
	})
}

// prune asks before it deletes the archives or the snapshots beyond keep, the settings' count when zero, and deletes them.
func (s backupScope) prune(snapshots bool, keep int) {
	w, app := s.w, s.app
	reread := s.reread
	question := w.T("Delete the older archives?")
	about := w.T("Deletes the older archives of each kind beyond the count the settings keep.")
	if keep > 0 {
		about = w.T("Deletes all archives beyond the newest %d of each kind.", keep)
	}
	if snapshots {
		question, about = w.T("Delete the older snapshots?"), w.T("Deletes the older snapshots beyond the count the settings keep.")
		if keep > 0 {
			about = w.T("Deletes all snapshots beyond the newest %d.", keep)
		}
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: question, About: about, Danger: true, Action: w.T("Delete"), Close: close,
			Run: func(ctx context.Context) error {
				service := func(conn core.Conn) backupv1connect.BackupServiceClient {
					return backupv1connect.NewBackupServiceClient(conn)
				}
				said := ""
				if snapshots {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*backupv1.PruneSnapshotsResponse, error) {
						return service(conn).PruneSnapshots(ctx, &backupv1.PruneSnapshotsRequest{Keep: int32(keep), RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					said = w.N(answer.GetRemoved(), "Deleted %d snapshot.", "Deleted %d snapshots.", answer.GetRemoved())
				} else {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*backupv1.PruneResponse, error) {
						return service(conn).Prune(ctx, &backupv1.PruneRequest{Keep: int32(keep), RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					said = w.N(len(answer.GetRemoved()), "Deleted %d archive.", "Deleted %d archives.", len(answer.GetRemoved()))
				}
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Backups"), Text: said, Key: "backup-prune"})
				reread()
				return nil
			}})
	})
}
