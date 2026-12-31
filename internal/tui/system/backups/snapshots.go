package backups

import (
	"cmp"
	"context"
	"crypto/rand"
	"strings"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// snapshots lists the quick snapshots, which every restore and import makes before it writes.
var snapshots = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	open, show := state.UseState(c, wanted(""))
	at, choose := state.UseState(c, choice{})
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*backupv1.SnapshotsResponse, error) {
		return backupv1connect.NewBackupServiceClient(conn).Snapshots(ctx, &backupv1.SnapshotsRequest{})
	})
	take := link.Do(c, link.Act[string]{Name: "Take a snapshot", Inline: true, Done: func(string, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, label string) (link.Outcome, error) {
			made, err := backupv1connect.NewBackupServiceClient(conn).Snapshot(ctx, &backupv1.SnapshotRequest{Label: label, RequestId: rand.Text()})
			switch s := made.GetSnapshot(); {
			case err != nil:
				return link.Outcome{}, err
			case s == nil:
				return link.Outcome{Tone: link.Note, Said: "There was nothing to put into a snapshot."}, nil
			case len(s.GetFailed()) > 0:
				return link.Outcome{Tone: link.Warned, Said: "The snapshot was taken without these files.", Detail: strings.Join(s.GetFailed(), "\n")}, nil
			default:
				return link.Did("The snapshot holds " + words.N(int(s.GetFiles()), "one file", "%d files", int(s.GetFiles())) + ", " + words.Size(float64(s.GetBytes())) + "."), nil
			}
		}})
	verify := archive.Verify(c, nil)
	restore := useRestore(c, listed.Reload)
	remove := link.Do(c, link.Act[named]{Name: "Delete the snapshot", Done: func(named, link.Outcome) { listed.Reload() },
		Ask: func(p named) *link.Question {
			return &link.Question{Title: "Delete the snapshot " + p.name + "?", Text: "It can no longer undo the change it was taken before.", Yes: "Delete", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, p named) (link.Outcome, error) {
			_, err := backupv1connect.NewBackupServiceClient(conn).RemoveSnapshot(ctx, &backupv1.RemoveSnapshotRequest{Id: p.path, RequestId: rand.Text()})
			return link.Did("The snapshot is deleted."), err
		}})
	keep := link.Do(c, link.Act[int]{Name: "Delete old snapshots", Done: func(int, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, n int) (link.Outcome, error) {
			gone, err := backupv1connect.NewBackupServiceClient(conn).PruneSnapshots(ctx, &backupv1.PruneSnapshotsRequest{Keep: int32(n), RequestId: rand.Text()})
			return link.Did(words.N(int(gone.GetRemoved()), "One old snapshot is deleted.", "%d old snapshots are deleted.", int(gone.GetRemoved()))), err
		}})

	all, _ := listed.Value()
	commands := []ui.Command{ui.Can("Take a snapshot", "n", func() { show(creating) })}
	if len(all.GetSnapshots()) > 1 {
		commands = append(commands, ui.Can("Delete old ones", "p", func() { show(keeping) }))
	}
	after := restore.again(words)
	ui.UseCommands(c, after...)
	name := func(s *backupv1.Snapshot) string {
		return cmp.Or(s.GetLabel(), words.When(s.GetMade().AsTime().Local()))
	}
	return ui.Page([]element.Node{ui.Buttons(false, commands...), ui.Quiet(words.N(int(all.GetKept()), "The newest one is kept.", "The newest %d are kept.", int(all.GetKept())))},
		news(told(take, taking(take), ui.Outcome(take)), told(restore.Doing, archive.Show(words, restore.Doing), ui.Buttons(true, after...)), told(verify, archive.Show(words, verify))),
		ui.Show(listed, func(r *backupv1.SnapshotsResponse) element.Node {
			return ui.Browse(ui.Browser[*backupv1.Snapshot]{Label: "Snapshots", Items: r.GetSnapshots(), Key: (*backupv1.Snapshot).GetId, Page: commands,
				Row: func(s *backupv1.Snapshot) ui.Row {
					mark, word := standing(s.GetSigner(), s.GetProblem(), len(s.GetFailed()))
					about := words.Size(float64(s.GetBytes())) + ", taken " + why(s.GetReason())
					if s.GetLabel() != "" {
						about = words.When(s.GetMade().AsTime().Local()) + ", taken " + why(s.GetReason())
					}
					return ui.Row{State: mark, Name: name(s), About: about, Status: word}
				},
				Text:   func(s *backupv1.Snapshot) string { return s.GetId() + " " + strings.Join(s.GetProfiles(), " ") },
				Detail: func(s *backupv1.Snapshot) element.Node { return snapshotDetail(words, s) },
				Commands: func(s *backupv1.Snapshot) []ui.Command {
					this := choice{source: archive.Source{Snapshot: s.GetId()}, name: "the snapshot " + name(s), profiles: s.GetProfiles(), shared: s.GetShared()}
					var some []ui.Command
					if s.GetProblem() == "" {
						some = append(some, ui.Do("Verify", "v", verify, this.source), ui.Can("Restore", "r", func() { choose(this); show(restoring) }))
					}
					return append(some, ui.Do("Delete", "d", remove, named{s.GetId(), name(s)}))
				},
				Empty: ui.Empty("No snapshots", "A snapshot is a quick copy of the settings, sessions and keys on this computer. Each restore takes one first, so it can be undone.", commands[0])})
		}),
		labelDialog(labelProps{open: open == creating, close: func() { show("") }, take: take}),
		restoreDialog(restoreProps{open: open == restoring, about: at, close: func() { show("") }, run: restore.run}),
		keepDialog(keepProps{open: open == keeping, one: "snapshot", many: "snapshots", close: func() { show("") }, keep: keep, names: func(n int) []string {
			var gone []string
			for i, s := range all.GetSnapshots() {
				if i >= n {
					gone = append(gone, name(s)+", taken "+why(s.GetReason()))
				}
			}
			return gone
		}}))
})

func taking(take link.Doing[string, struct{}]) element.Node {
	if !take.Pending() {
		return nil
	}
	return ui.Status(ui.Working, "Taking a snapshot")
}

func snapshotDetail(words *lang.Language, s *backupv1.Snapshot) element.Node {
	facts := []ui.Fact{{Label: "Taken", Value: words.When(s.GetMade().AsTime().Local()), Notes: []string{"Taken " + why(s.GetReason()) + "."}}, {Label: "ID", Value: s.GetId()},
		{Label: "Signature", Value: archive.Signer(s.GetSigner()), State: trust[s.GetSigner()]}}
	if s.GetProblem() != "" {
		facts = append(facts, ui.Fact{Label: "Problem", Value: s.GetProblem(), State: ui.Failed})
	}
	facts = append(facts, ui.Fact{Label: "Size", Value: words.Size(float64(s.GetBytes())), Notes: []string{words.N(int(s.GetFiles()), "One file", "%d files", int(s.GetFiles()))}}, holds(s.GetProfiles(), s.GetShared()))
	facts = append(facts, lacking(s.GetFailed(), nil)...)
	if len(s.GetSkipped()) > 0 {
		facts = append(facts, ui.Fact{Label: "Too large for it", Value: words.N(len(s.GetSkipped()), "One file", "%d files", len(s.GetSkipped())), State: ui.Attention, Notes: s.GetSkipped()})
	}
	return ui.Sheet(facts...)
}

// databases checks the databases of the installation and repairs damaged ones.
var databases = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	check := archive.CheckDatabases(c, nil)
	button := state.UseRef(c, element.FragmentHandle{})
	ui.UseArrival(c, func() ui.Target { return button.Current })
	commands := []ui.Command{ui.Do("Check the databases", "c", check, false)}
	damage := check.State().Done.GetDamage()
	for _, d := range damage {
		if d.GetRestored() == "" && d.GetCopy() != "" && !check.Pending() {
			commands = append(commands, ui.Do("Repair from the newest snapshot", "m", check, true))
			break
		}
	}
	ui.UseCommands(c, commands...)
	return component.ScrollView(component.ScrollViewProps{Label: "Databases", Style: ui.Fill}, component.Col(component.Props{Gap: 1, FlexShrink: style.Off},
		ui.Quiet("Reads every database of every profile and says which are damaged. A damaged one can be put back from the newest snapshot that holds a good copy.", ui.Prose),
		element.FragmentWithRef(button, ui.Buttons(false, commands...)), archive.Show(words, check)))
})
