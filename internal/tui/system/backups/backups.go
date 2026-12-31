// Package backups is the Backups page of System: the archives and the quick snapshots of this installation, the check of its databases,
// and the import from another agent program.
package backups

import (
	"cmp"
	"context"
	"crypto/rand"
	"path/filepath"
	"slices"
	"strings"
	"time"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// View draws the page.
func View(v shell.Visit) element.Node { return page(v) }

var page = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "archives")
	shell.UseVisit(c, v, func(v shell.Visit) {
		word, _, _ := strings.Cut(v.Argument, " ")
		switch {
		case settingsform.Asked(v):
			show(settingsform.ID)
		case v.Target == "migrate":
			show("import")
		case v.Target == "snapshot":
			show("snapshots")
		case word == "check" || word == "mend":
			show("databases")
		default:
			show("archives")
		}
	})
	return ui.Parts("Backups", state.Bind(at, show), ui.Part{ID: "archives", Label: "Archives", Content: archives()},
		ui.Part{ID: "snapshots", Label: "Snapshots", Content: snapshots()}, ui.Part{ID: "databases", Label: "Databases", Content: databases()},
		ui.Part{ID: "import", Label: "Import from another agent", Content: imports()},
		settingsform.Part("backups", v))
})

// reasons say in words why a backup was made. A word the server adds later shows as it is.
var reasons = map[string]string{"hand": "by hand", "snapshot": "by hand", "schedule": "on schedule", "update": "before an update", "restore": "before a restore"}

func why(reason string) string { return cmp.Or(reasons[reason], reason) }

// trust says how a signature counts in a list.
var trust = map[string]ui.State{"own": ui.Good, "trusted": ui.Good, "other": ui.Attention, "unsigned": ui.Attention, "forged": ui.Failed}

// standing is how a backup is in a list: a problem first, then whether it lacks something, then who vouches for it.
func standing(signer, problem string, failed int) (ui.State, string) {
	switch {
	case problem != "":
		return ui.Failed, "cannot be read"
	case signer == "forged":
		return ui.Failed, "changed after it was made"
	case failed > 0:
		return ui.Attention, "incomplete"
	case signer == "other":
		return ui.Attention, "from elsewhere"
	case signer == "unsigned":
		return ui.Attention, "not signed"
	}
	return trust[signer], "signed"
}

// wanted is a dialog the page has open, empty for none.
type wanted string

const (
	creating  wanted = "create"
	restoring wanted = "restore"
	keeping   wanted = "keep"
	saving    wanted = "save"
	bringing  wanted = "bring"
)

// choice is the backup a dialog is about.
type choice struct {
	source   archive.Source
	name     string
	size     int64
	profiles []string
	shared   bool
}

// restorer is a restore with what follows from it: the button that goes on after a stop, and what the last one reported.
type restorer struct {
	link.Doing[archive.Restoring, archive.State]
	run  func(archive.Restoring)
	last archive.Restoring
}

// useRestore is a hook for the restores of a part. done runs after one that wrote something.
func useRestore(c *state.Ctx, done func()) restorer {
	last, keep := state.UseState(c, archive.Restoring{})
	doing := archive.Restore(c, func(archive.Restoring, link.Outcome) { done() })
	return restorer{Doing: doing, last: last, run: func(r archive.Restoring) { keep(r); doing.Run(r) }}
}

// again is the command that goes on after a restore that stopped before it wrote anything.
func (r restorer) again(words *lang.Language) []ui.Command {
	if r.Pending() {
		return nil
	}
	next, label, ok := archive.Again(words, r.last, r.State().Done)
	if !ok {
		return nil
	}
	return []ui.Command{ui.Can(label, "t", func() { r.run(next) })}
}

// report is what an action has to say above the list of its part.
type report struct {
	began   time.Time
	pending bool
	body    element.Node
}

// told returns the report of an action that shows with body, and an empty one while the action has nothing to say.
func told[P, S any](d link.Doing[P, S], body ...element.Node) report {
	if !slices.ContainsFunc(body, func(n element.Node) bool { return n != nil }) {
		return report{}
	}
	return report{d.Began(), d.Pending(), component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, body...)}
}

// news shows what goes on and what ended last. An older outcome makes room for a newer one.
func news(all ...report) element.Node {
	slices.SortFunc(all, func(a, b report) int { return b.began.Compare(a.began) })
	var shown []element.Node
	for i, r := range all {
		if !r.began.IsZero() && (i == 0 || r.pending) {
			shown = append(shown, r.body)
		}
	}
	if len(shown) == 0 {
		return nil
	}
	return component.Col(component.Props{MaxHeight: style.Full / 2, FlexShrink: style.Off}, component.ScrollView(component.ScrollViewProps{Label: "What happened"},
		component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, shown...)))
}

var archives = component.View(func(c *state.Ctx) element.Node {
	words, here := link.Words(c), state.Use(c, state.Use(c, link.Current).Server())
	open, show := state.UseState(c, wanted(""))
	at, choose := state.UseState(c, choice{})
	file, sends := state.UseState(c, "")
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*backupv1.ArchivesResponse, error) {
		return backupv1connect.NewBackupServiceClient(conn).Archives(ctx, &backupv1.ArchivesRequest{})
	})
	create := archive.CreateBackup(c, func(archive.Backup, link.Outcome) { listed.Reload() })
	verify := archive.Verify(c, nil)
	restore := useRestore(c, listed.Reload)
	save := archive.SaveBackup(c, nil)
	bring := archive.UploadBackup(c, nil)
	remove := link.Do(c, link.Act[named]{Name: "Delete the backup", Done: func(named, link.Outcome) { listed.Reload() },
		Ask: func(p named) *link.Question {
			return &link.Question{Title: "Delete " + p.name + "?", Text: "The archive is removed from the server's computer and cannot be brought back from there.", Yes: "Delete", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, p named) (link.Outcome, error) {
			_, err := backupv1connect.NewBackupServiceClient(conn).Remove(ctx, &backupv1.RemoveRequest{Path: p.path, RequestId: rand.Text()})
			return link.Did(p.name + " is deleted."), err
		}})
	keep := link.Do(c, link.Act[int]{Name: "Delete old archives", Done: func(int, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, n int) (link.Outcome, error) {
			gone, err := backupv1connect.NewBackupServiceClient(conn).Prune(ctx, &backupv1.PruneRequest{Keep: int32(n), RequestId: rand.Text()})
			names := make([]string, len(gone.GetRemoved()))
			for i, path := range gone.GetRemoved() {
				names[i] = archive.Clean(path)
			}
			return link.Outcome{Said: words.N(len(names), "One old archive is deleted.", "%d old archives are deleted.", len(names)), Detail: strings.Join(names, "\n")}, err
		}})

	all, _ := listed.Value()
	sent := bring.State()
	commands := []ui.Command{ui.Can("Create a backup", "n", func() { show(creating) }), ui.Can("Restore from a file here", "o", func() { show(bringing) })}
	if len(all.GetArchives()) > 1 {
		commands = append(commands, ui.Can("Delete old ones", "p", func() { show(keeping) }))
	}
	if sent.Upload != "" && !bring.Pending() {
		uploaded := choice{source: archive.Source{Upload: sent.Upload}, name: file, profiles: sent.Archive.GetProfiles(), shared: sent.Archive.GetShared()}
		commands = append(commands, ui.Can("Restore what was sent", "e", func() { choose(uploaded); show(restoring) }),
			ui.Do("Verify what was sent", "y", verify, uploaded.source))
	}
	after := restore.again(words)
	ui.UseCommands(c, after...)
	// A backup that just failed its verification says so in the list, whatever its signature says.
	verified, checked := verify.Outcome()
	damaged := func(a *backupv1.Archive) bool {
		return checked && !verify.Pending() && verified.Tone == link.Broke && verify.State().Done != nil && verify.State().Archive.GetPath() == a.GetPath()
	}
	body := ui.Show(listed, func(r *backupv1.ArchivesResponse) element.Node {
		return ui.Browse(ui.Browser[*backupv1.Archive]{Label: "Archives", Items: r.GetArchives(), Key: (*backupv1.Archive).GetPath, Page: commands,
			Row: func(a *backupv1.Archive) ui.Row {
				mark, word := standing(a.GetSigner(), a.GetProblem(), len(a.GetFailed()))
				if damaged(a) {
					mark, word = ui.Failed, "damaged"
				}
				return ui.Row{State: mark, Name: words.When(a.GetMade().AsTime().Local()), About: words.Size(float64(a.GetSize())) + ", made " + why(a.GetReason()), Status: word}
			},
			Text:   func(a *backupv1.Archive) string { return a.GetName() + " " + strings.Join(a.GetProfiles(), " ") },
			Detail: func(a *backupv1.Archive) element.Node { return archiveDetail(words, a) },
			Commands: func(a *backupv1.Archive) []ui.Command {
				this := choice{source: archive.Source{Path: a.GetPath()}, name: a.GetName(), size: a.GetSize(), profiles: a.GetProfiles(), shared: a.GetShared()}
				var some []ui.Command
				if a.GetProblem() == "" {
					some = append(some, ui.Do("Verify", "v", verify, this.source), ui.Can("Restore", "r", func() { choose(this); show(restoring) }))
				}
				return append(some, ui.Can("Save on this computer", "s", func() { choose(this); show(saving) }),
					ui.Do("Delete", "d", remove, named{a.GetPath(), a.GetName()}))
			},
			Empty: ui.Empty("No backups", "A backup holds every profile and what they share, signed, in one file. It is kept in "+archive.Clean(r.GetFolder())+".", commands[0])})
	})
	bar := []element.Node{ui.Buttons(false, commands...)}
	if all != nil {
		bar = append(bar, schedule(words, all))
	}
	return ui.Page(bar,
		news(told(create, archive.Show(words, create)), told(restore.Doing, archive.Show(words, restore.Doing), ui.Buttons(true, after...)), told(verify, archive.Show(words, verify)),
			told(save, archive.Show(words, save)), told(bring, archive.Show(words, bring))),
		body,
		createDialog(createProps{open: open == creating, close: func() { show("") }, run: create.Run}),
		restoreDialog(restoreProps{open: open == restoring, about: at, close: func() { show("") }, run: restore.run}),
		saveDialog(saveProps{open: open == saving, about: at, server: here.Name(), close: func() { show("") }, run: save.Run}),
		bringDialog(bringProps{open: open == bringing, close: func() { show("") }, run: func(path string) { sends(filepath.Base(strings.TrimSpace(path))); bring.Run(path) }}),
		keepDialog(keepProps{open: open == keeping, one: "archive", many: "archives", names: func(n int) []string { return beyond(words, all.GetArchives(), n) },
			note: "Archives made by hand, on schedule and before updates are counted apart.", close: func() { show("") }, keep: keep}))
})

// named names an archive for a deletion.
type named struct{ path, name string }

// schedule says in a line when the next backup comes and how the last one went.
func schedule(words *lang.Language, r *backupv1.ArchivesResponse) element.Node {
	if last := r.GetLast(); last.GetFailure() != "" {
		return ui.Status(ui.Failed, "The last scheduled backup failed "+words.When(last.GetAt().AsTime().Local())+": "+last.GetFailure())
	}
	what := map[string]string{"off": "No backups on schedule", "snapshot": "Snapshots on schedule", "full": "Full backups on schedule"}
	said := cmp.Or(what[r.GetSchedule()], r.GetSchedule())
	if r.GetNext() != nil {
		said += ", next " + words.When(r.GetNext().AsTime().Local())
	}
	if r.GetSchedule() == "off" {
		return ui.Status(ui.Off, said)
	}
	return ui.Quiet(said)
}

// beyond names the archives a deletion would take when n of each reason stay. The list is newest first, as the server deletes.
func beyond(words *lang.Language, all []*backupv1.Archive, n int) []string {
	kept, gone := map[string]int{}, []string(nil)
	for _, a := range all {
		if kept[a.GetReason()]++; kept[a.GetReason()] > n {
			gone = append(gone, words.When(a.GetMade().AsTime().Local())+", "+words.Size(float64(a.GetSize()))+", made "+why(a.GetReason()))
		}
	}
	return gone
}

func archiveDetail(words *lang.Language, a *backupv1.Archive) element.Node {
	facts := []ui.Fact{{Label: "Signature", Value: archive.Signer(a.GetSigner()), State: trust[a.GetSigner()]}}
	if a.GetProblem() != "" {
		facts = append(facts, ui.Fact{Label: "Problem", Value: a.GetProblem(), State: ui.Failed})
	}
	facts = append(facts, ui.Fact{Label: "Size", Value: words.Size(float64(a.GetSize())), Notes: []string{words.N(int(a.GetFiles()), "One file", "%d files", int(a.GetFiles())) + ", " + words.Size(float64(a.GetBytes())) + " unpacked"}},
		holds(a.GetProfiles(), a.GetShared()))
	keys := ui.Fact{Label: "Keys and passwords", Value: "Left out"}
	if a.GetSecrets() {
		keys = ui.Fact{Label: "Keys and passwords", Value: "Included", State: ui.Attention, Notes: []string{"Whoever has the file can read them."}}
	}
	facts = append(facts, keys, ui.Fact{Label: "Made by", Value: strings.TrimSpace("icebath "+a.GetVersion()) + " on " + cmp.Or(a.GetHost(), "a computer it does not name")})
	facts = append(facts, lacking(a.GetFailed(), a.GetLeft())...)
	return ui.Sheet(append(facts, ui.Fact{Label: "File", Value: archive.Clean(a.GetPath())})...)
}

func holds(profiles []string, shared bool) ui.Fact {
	f := ui.Fact{Label: "Profiles", Value: cmp.Or(strings.Join(profiles, ", "), "None")}
	if shared {
		f.Notes = []string{"With what they share."}
	} else {
		f.Notes = []string{"Without what they share."}
	}
	return f
}

// lacking lists what a backup does not hold: the files that failed, and what was left out on purpose.
func lacking(failed, left []string) []ui.Fact {
	var facts []ui.Fact
	if len(failed) > 0 {
		facts = append(facts, ui.Fact{Label: "Not in it", Value: "These files could not be read", State: ui.Attention, Notes: failed})
	}
	if len(left) > 0 {
		facts = append(facts, ui.Fact{Label: "Left out", Value: strings.Join(left, ", ")})
	}
	return facts
}
