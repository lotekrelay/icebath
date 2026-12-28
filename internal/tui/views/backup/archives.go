package backup

import (
	"context"
	"path/filepath"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// archivesProps are the props of archivesTab.
type archivesProps struct {
	kept     *shelf
	listed   kit.Query[*backupv1.ArchivesResponse]
	create   func() // Opens the new backup tab
	uploaded func() // Opens the uploads tab
}

// archivesTab lists the archives in the server's archive folder.
var archivesTab = component.New(func(c *state.Ctx, props archivesProps) element.Node {
	env := kit.Use(c)
	open := func(a *backupv1.Archive) {
		env.Push(a.GetName(), archivePage(archiveProps{kept: props.kept, at: source{path: a.GetPath()}, name: a.GetName(), archive: a,
			listed: true, leave: func() { env.Back() }}))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("New backup"), Key: "a", Primary: true, Do: props.create},
		{Label: kit.T("Open a file"), Key: "o", Do: func() { openFile(env, props.kept, props.uploaded) }},
		{Label: kit.T("Remove old archives"), Key: "p", Tone: style.Danger, Do: func() { prune(env, props.kept) }},
		{Label: kit.T("Setup"), Key: "i", Disabled: !props.listed.Loaded, Do: func() { showSetup(env, props.listed.Value) }},
		{Label: kit.T("Reload"), Key: "r", Do: props.listed.Reload},
	}},
		kit.Load(props.listed, func(r *backupv1.ArchivesResponse) element.Node {
			var failed element.Node
			if why := r.GetLast().GetFailure(); why != "" {
				failed = kit.Banner(style.Danger, kit.T("The last scheduled backup failed. %s", why))
			}
			return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
				failed,
				kit.Quiet(scheduleWords(r)),
				hold(archivesTable(env, props.kept, r.GetArchives(), open)),
			)
		}),
	)
})

// archivesTable shows archives and their actions.
func archivesTable(env *kit.Env, kept *shelf, all []*backupv1.Archive, open func(*backupv1.Archive)) element.Node {
	return component.Responsive(component.Props{Key: "archives", Style: kit.Fill}, func(size style.Size) element.Node {
		columns := []kit.Column[*backupv1.Archive]{
			{Title: kit.T("Archive"), Width: style.Fr(3), Text: (*backupv1.Archive).GetName},
			{Title: kit.T("Created"), Width: 15, Text: func(a *backupv1.Archive) string { return kit.Short(at(a.GetMade())) }},
			{Title: kit.T("Size"), Width: 9, Align: style.End, Text: func(a *backupv1.Archive) string { return kit.Size(float64(a.GetSize())) }},
			{Title: kit.T("Signed by"), Width: 12, Text: func(a *backupv1.Archive) string { return firstOf(archiveState(a)) },
				Tone: func(a *backupv1.Archive) style.Tone { return toneOf(archiveState(a)) }},
		}
		if size.W >= 90 {
			columns = append(columns,
				kit.Column[*backupv1.Archive]{Title: kit.T("Reason"), Width: 16, Quiet: true,
					Text: func(a *backupv1.Archive) string { return reasonWords(a.GetReason()) }},
				kit.Column[*backupv1.Archive]{Title: kit.T("Contents"), Width: style.Fr(2), Quiet: true,
					Text: func(a *backupv1.Archive) string { return holds(a.GetProfiles(), a.GetShared()) }})
		}
		return lead(kit.Table(kit.TableProps[*backupv1.Archive]{
			Label: kit.T("Archives"), Items: all, Key: (*backupv1.Archive).GetPath, Columns: columns, OnOpen: open, Filter: len(all) > 8,
			Selected: first(all, (*backupv1.Archive).GetPath),
			Empty:    kit.T("There are no archives. Use \"New backup\" to make an archive, or \"Open a file\" to open an archive from another folder."),
			Actions: func(a *backupv1.Archive) []kit.Action {
				return archiveActions(env, archiveProps{kept: kept, at: source{path: a.GetPath()}, name: a.GetName(), archive: a, listed: true})
			},
		}))
	})
}

// archiveState describes who signed an archive, or reports that it is unreadable or incomplete.
func archiveState(a *backupv1.Archive) (string, style.Tone) {
	switch {
	case a.GetProblem() != "":
		return kit.T("Unreadable"), style.Danger
	case len(a.GetFailed()) > 0:
		return kit.T("Incomplete"), style.Warning
	}
	return signerWords(a.GetSigner())
}

// archiveProps are the props of archivePage.
type archiveProps struct {
	kept    *shelf
	at      source
	name    string // Display name
	archive *backupv1.Archive
	listed  bool     // The archive is in the archive folder and can be removed
	expires string   // When the server deletes an upload
	verb    string   // Action to run right away: "verify" or "restore"
	back    bringing // Initial values for a restore
	leave   func()   // Returns to the list after the archive is removed
}

// archiveActions returns an archive's actions.
func archiveActions(env *kit.Env, props archiveProps) []kit.Action {
	a := props.archive
	return []kit.Action{
		{Label: kit.T("Verify"), Key: "v", Do: func() { verify(env, props.kept, props.name, props.at, nil) }},
		{Label: kit.T("Restore"), Key: "s", Tone: style.Danger, Disabled: a.GetProblem() != "", Do: func() {
			askRestore(env, props.kept, restoring{at: props.at, name: props.name, profiles: a.GetProfiles(), shared: a.GetShared(),
				signer: a.GetSigner(), start: props.back})
		}},
		{Label: kit.T("Download"), Key: "g", Hidden: props.at.path == "", Do: func() { askDownload(env, props.name, props.at.path) }},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger, Hidden: !props.listed,
			Confirm: kit.T("Remove the archive %s? The file is deleted from the server. Anything that exists only in this archive is lost.", props.name),
			Run: func(ctx context.Context) error {
				_, err := service(env).Remove(ctx, &backupv1.RemoveRequest{Path: props.at.path, RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				env.Done(kit.T("Removed %s", props.name))
				props.kept.changed()
				if props.leave != nil {
					props.leave()
				}
				return nil
			}},
	}
}

// archivePage shows everything about an archive.
var archivePage = component.New(func(c *state.Ctx, props archiveProps) element.Node {
	env := kit.Use(c)
	a := props.archive
	actions := archiveActions(env, props)
	once(c, func() {
		for i, verb := range []string{"verify", "restore"} {
			if props.verb == verb {
				env.Run(actions[i])
			}
		}
	})
	actions = append(actions, kit.Action{Label: kit.T("Copy the path"), Key: "c", Hidden: props.at.path == "",
		Do: func() { env.Copy(props.at.path) }})
	var problem, notice element.Node
	if a.GetProblem() != "" {
		problem = kit.Banner(style.Danger, a.GetProblem())
	} else if said, tone := signerNotice(a.GetSigner()); said != "" {
		notice = kit.Banner(tone, said)
	}
	signer, tone := signerWords(a.GetSigner())
	return kit.Body(kit.BodyProps{Group: kit.T("Archive"), Actions: actions}, problem, notice, scroll(
		kit.Facts(
			kit.Fact{Label: kit.T("Archive"), Value: props.name},
			kit.Fact{Label: kit.T("Path on the server"), Value: plain(props.at.path)},
			kit.Fact{Label: kit.T("Kept on the server until"), Value: props.expires},
			kit.Fact{Label: kit.T("Created"), Value: moment(a.GetMade())},
			kit.Fact{Label: kit.T("Reason"), Value: reasonWords(a.GetReason())},
			kit.Fact{Label: kit.T("Signed by"), Value: signer, Tone: tone},
			kit.Fact{Label: kit.T("Key"), Value: a.GetKey()},
			kit.Fact{Label: kit.T("Profiles"), Value: holds(a.GetProfiles(), false)},
			kit.Fact{Label: kit.T("Shared state"), Value: yesNo(a.GetShared())},
			kit.Fact{Label: kit.T("Keys and passwords"), Value: yesNo(a.GetSecrets())},
			kit.Fact{Label: kit.T("Size"), Value: kit.T("%s, %s unpacked in %s", kit.Size(float64(a.GetSize())),
				kit.Size(float64(a.GetBytes())), files(a.GetFiles()))},
			kit.Fact{Label: kit.T("Computer"), Value: a.GetHost()},
			kit.Fact{Label: kit.T("icebath version"), Value: a.GetVersion()},
		),
		lines(kit.T("Files that could not be read during the backup"), a.GetFailed()),
		lines(kit.T("Excluded by the settings"), a.GetLeft()),
	))
})

// openFile asks for an archive outside the archive folder. It can be a file on this computer, which is uploaded, or a file on the
// server's computer.
func openFile(env *kit.Env, kept *shelf, uploaded func()) {
	const here, there = "here", "there"
	env.Choose(kit.Choosing{Title: kit.T("Open a file"), Options: []kit.Choice{
		{Value: there, Label: kit.T("On the server's computer"), About: kit.T("Verifies the file in place")},
		{Value: here, Label: kit.T("On this computer"), About: kit.T("Uploads the file to the server first")},
	}, Pick: func(_ context.Context, picked string) error {
		if picked == here {
			askUpload(env, kept, uploaded)
			return nil
		}
		read := func(_ context.Context, path string) error {
			name := plain(filepath.Base(path))
			verify(env, kept, name, source{path: path}, func(a *backupv1.Archive) {
				env.Push(name, archivePage(archiveProps{kept: kept, at: source{path: a.GetPath()}, name: name, archive: a}))
			})
			return nil
		}
		if icebath.SameComputer(env.Client.Reach().Server) {
			env.PickFile(kit.FilePick{Title: kit.T("Archive"), Extensions: []string{".zip"}, Pick: read})
			return nil
		}
		env.Prompt(kit.Prompt{Title: kit.T("Open a file"), Label: kit.T("Path on the server's computer"), Placeholder: "/path/to/backup.zip",
			Yes: kit.T("Open"), Submit: read})
		return nil
	}})
}

// prune asks how many archives to keep and removes the others.
func prune(env *kit.Env, kept *shelf) {
	env.Ask(kit.T("Remove old archives"), kit.FormProps{
		Message: &backupv1.PruneRequest{}, Yes: kit.T("Remove them"), Tone: style.Danger,
		Labels: map[string]string{"keep": kit.T("How many to keep")},
		Hints: map[string]string{"keep": kit.T("The newest archives of each kind are kept: made by hand, on the schedule and before an update. " +
			"All older archives are deleted for good. Enter 0 to use the number from the settings.")},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := service(env).Prune(ctx, m.(*backupv1.PruneRequest))
			if err != nil {
				return err
			}
			kept.changed()
			told := kit.T("There was nothing to remove")
			if n := len(answer.GetRemoved()); n > 0 {
				told = kit.N(n, "Removed %s archive", "Removed %s archives", kit.Number(n))
			}
			env.Done(told)
			return nil
		},
	})
}

// showSetup shows the archive folder, the schedule and the signing key, with a button that opens the settings.
func showSetup(env *kit.Env, r *backupv1.ArchivesResponse) {
	env.Dialog(kit.Dialog{Title: kit.T("Backup setup"), Width: 84, Body: func(shut func()) element.Node {
		last := r.GetLast()
		result, tone := "", style.Neutral
		if last != nil {
			result, tone = kit.T("Succeeded"), style.Success
			if last.GetFailure() != "" {
				result, tone = last.GetFailure(), style.Danger
			}
		}
		return component.Col(component.Props{Gap: 1},
			kit.Facts(
				kit.Fact{Label: kit.T("Archive folder"), Value: plain(r.GetFolder())},
				kit.Fact{Label: kit.T("Schedule"), Value: scheduleWords(r)},
				kit.Fact{Label: kit.T("Last scheduled backup"), Value: moment(last.GetAt())},
				kit.Fact{Label: kit.T("Result"), Value: result, Tone: tone},
				kit.Fact{Label: kit.T("Created"), Value: plain(last.GetTaken())},
				kit.Fact{Label: kit.T("Signing key"), Value: kit.Or(r.GetKey(), kit.T("Created with the first backup"))},
			),
			kit.Quiet(kit.T("Once another server trusts this key, it restores this server's archives without asking.")),
			kit.Buttons(
				kit.Action{Label: kit.T("Copy the key"), Hidden: r.GetKey() == "", Do: func() { env.Copy(r.GetKey()) }},
				kit.Action{Label: kit.T("Change the settings"), Primary: true, Do: func() {
					shut()
					env.Open(kit.SettingsView, "backup")
				}},
			),
		)
	}})
}
