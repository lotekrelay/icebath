// Package backup has the views that protect the server's data and bring data into it: signed profile archives, quick snapshots, and
// imports from other agent apps.
package backup

import (
	"context"
	"strconv"
	"strings"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns this package's views.
func Views() []kit.View {
	kept := newShelf()
	return []kit.View{{
		ID: "backup", Title: kit.T("Backups"), Group: kit.T("System"),
		About:    kit.T("Make, verify, restore, download and upload signed profile archives"),
		Keywords: []string{"archive", "restore", "download", "upload", "database", "corruption", "repair"},
		Render:   func(arg string) element.Node { return backups(viewProps{arg: arg, kept: kept}) },
	}, {
		ID: "snapshot", Title: kit.T("Snapshots"), Group: kit.T("System"),
		About:    kit.T("Take and restore quick copies of your settings, sessions and keys"),
		Keywords: []string{"undo", "restore", "backup"},
		Render:   func(arg string) element.Node { return snapshots(viewProps{arg: arg, kept: kept}) },
	}, {
		ID: "migrate", Title: kit.T("Imports from other apps"), Group: kit.T("System"),
		About:    kit.T("Import settings, memory, skills and keys from another agent app"),
		Keywords: []string{"import", "claude code", "codex", "cursor", "openclaw", "grok bot", "move"},
		Render:   func(arg string) element.Node { return migrations(viewProps{arg: arg, kept: kept}) },
	}}
}

// viewProps are the props that every view in this package takes.
type viewProps struct {
	arg  string // The view's argument
	kept *shelf
}

// Tab IDs in the backup view.
const (
	tabArchives  = "archives"
	tabNew       = "new"
	tabUploads   = "uploads"
	tabDatabases = "databases"
)

// backupStart is the backup view's parsed argument.
type backupStart struct {
	tab  string   // Tab to open first
	ref  string   // The archive to show, by number, name or path
	verb string   // Action to run on it right away: "verify" or "restore"
	make making   // Initial values for a new backup
	back bringing // Initial values for a restore
}

// parseBackup parses the view's argument, which is the text after /backup.
func parseBackup(arg string) backupStart {
	line := readLine(arg, "alone", "common", "bare", "trust")
	start := backupStart{tab: tabArchives, make: making{
		profiles: strings.Join(line.all("profile"), "\n"), alone: line.has("alone"), bare: line.has("bare"), output: line.value("to"),
	}, back: bringingOf(line)}
	if len(line.words) == 0 {
		return start
	}
	verb, rest := strings.ToLower(line.words[0]), strings.Join(line.words[1:], " ")
	switch verb {
	case "list", "ls", "prune":
	case "create", "take", "new", "contents":
		start.tab = tabNew
	case "check", "mend", "repair":
		start.tab = tabDatabases
	case "upload", "uploads":
		start.tab = tabUploads
	case "verify", "check-archive":
		start.ref, start.verb = rest, "verify"
	case "restore", "import":
		start.ref, start.verb = rest, "restore"
	case "remove", "rm", "delete":
		start.ref = rest
	default:
		start.ref = strings.Join(line.words, " ")
	}
	return start
}

// service returns a client for the server's backup service.
func service(env *kit.Env) backupv1connect.BackupServiceClient {
	return backupv1connect.NewBackupServiceClient(env.Conn())
}

// backups is the backup view. It shows its tabs, or a single archive's page if the argument selects an archive.
var backups = component.New(func(c *state.Ctx, props viewProps) element.Node {
	env := kit.Use(c)
	start := state.UseMemo(c, func() backupStart { return parseBackup(props.arg) }, state.OnMount)
	ref, setRef := state.UseState(c, start.ref)
	tab, setTab := state.UseState(c, start.tab)
	uploads := props.kept.useUploads(c)
	listed := steady(c, kit.UseQuery(c, func(ctx context.Context) (*backupv1.ArchivesResponse, error) {
		return service(env).Archives(ctx, &backupv1.ArchivesRequest{})
	}, props.kept.useChanges(c)))

	home := func() { setRef("") }
	if ref != "" {
		return kit.Load(listed, func(r *backupv1.ArchivesResponse) element.Node {
			back := kit.Action{Label: kit.T("All archives"), Key: "b", Do: home}
			a := findArchive(r.GetArchives(), ref)
			if a == nil {
				return kit.Empty(kit.T("There is no archive \"%s\" in the archive folder. To open a file from another folder, use \"Open a file\" in the archive list.", ref), back)
			}
			return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{back}},
				archivePage(archiveProps{kept: props.kept, at: source{path: a.GetPath()}, name: a.GetName(), archive: a, listed: true,
					verb: start.verb, back: start.back, leave: home}))
		})
	}
	return kit.Body(kit.BodyProps{}, tabs(state.Bind(tab, setTab),
		kit.Tab{ID: tabArchives, Label: kit.T("Archives"), Badge: count(len(listed.Value.GetArchives())),
			Content: archivesTab(archivesProps{kept: props.kept, listed: listed, create: func() { setTab(tabNew) },
				uploaded: func() { setTab(tabUploads) }})},
		kit.Tab{ID: tabNew, Label: kit.T("New backup"), Content: newBackup(newProps{kept: props.kept, start: start.make})},
		kit.Tab{ID: tabUploads, Label: kit.T("Uploads"), Badge: count(len(uploads)),
			Content: uploadsTab(uploadsProps{kept: props.kept, uploads: uploads})},
		kit.Tab{ID: tabDatabases, Label: kit.T("Databases"), Content: databasesTab(props.kept)},
	))
})

// findArchive looks up an archive by its number in the list, its file name or its path. It returns nil if there is no match.
func findArchive(all []*backupv1.Archive, ref string) *backupv1.Archive {
	if n, err := strconv.Atoi(ref); err == nil {
		if n < 1 || n > len(all) {
			return nil
		}
		return all[n-1]
	}
	for _, a := range all {
		if a.GetPath() == ref || strings.TrimSuffix(a.GetName(), ".zip") == strings.TrimSuffix(ref, ".zip") {
			return a
		}
	}
	return nil
}
