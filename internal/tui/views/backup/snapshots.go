package backup

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// snapshotStart is the snapshot view's parsed argument.
type snapshotStart struct {
	ref   string   // The snapshot to show, by number or ID
	verb  string   // Action to run on it right away: "verify" or "restore"
	back  bringing // Initial values for a restore
	take  bool     // Opens the prompt for a new snapshot
	label string   // Initial label for a new snapshot
}

// parseSnapshot parses the view's argument, which is the text after /snapshot.
func parseSnapshot(arg string) snapshotStart {
	line := readLine(arg, "alone", "common", "trust")
	if len(line.words) == 0 {
		return snapshotStart{}
	}
	rest := strings.Join(line.words[1:], " ")
	switch verb := strings.ToLower(line.words[0]); verb {
	case "list", "ls", "prune":
		return snapshotStart{}
	case "create", "take", "new":
		return snapshotStart{take: true, label: rest}
	case "restore", "verify":
		return snapshotStart{ref: rest, verb: verb, back: bringingOf(line)}
	case "remove", "rm", "delete":
		return snapshotStart{ref: rest}
	}
	return snapshotStart{ref: line.words[0]}
}

// snapshots is the snapshot view. It shows the list, or a single snapshot's page if the argument selects a snapshot.
var snapshots = component.New(func(c *state.Ctx, props viewProps) element.Node {
	env := kit.Use(c)
	start := state.UseMemo(c, func() snapshotStart { return parseSnapshot(props.arg) }, state.OnMount)
	ref, setRef := state.UseState(c, start.ref)
	listed := steady(c, kit.UseQuery(c, func(ctx context.Context) (*backupv1.SnapshotsResponse, error) {
		return service(env).Snapshots(ctx, &backupv1.SnapshotsRequest{})
	}, props.kept.useChanges(c)))
	once(c, func() {
		if start.take {
			takeSnapshot(env, props.kept, start.label)
		}
	})

	home := func() { setRef("") }
	if ref != "" {
		return kit.Load(listed, func(r *backupv1.SnapshotsResponse) element.Node {
			back := kit.Action{Label: kit.T("All snapshots"), Key: "b", Do: home}
			s := findSnapshot(r.GetSnapshots(), ref)
			if s == nil {
				return kit.Empty(kit.T("There is no snapshot \"%s\".", ref), back)
			}
			return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{back}},
				snapshotPage(snapshotProps{kept: props.kept, snapshot: s, verb: start.verb, back: start.back, leave: home}))
		})
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("A snapshot is a quick copy of every profile's settings, sessions and keys. It is kept on the server. The server also takes a snapshot before every restore and every import."),
		Actions: []kit.Action{
			{Label: kit.T("Take a snapshot"), Key: "a", Primary: true, Do: func() { takeSnapshot(env, props.kept, "") }},
			{Label: kit.T("Remove old snapshots"), Key: "p", Tone: style.Danger, Do: func() { pruneSnapshots(env, props.kept, listed.Value.GetKept()) }},
			{Label: kit.T("Settings"), Key: "i", Do: func() { env.Open(kit.SettingsView, "backup") }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		},
	}, kit.Load(listed, func(r *backupv1.SnapshotsResponse) element.Node {
		return snapshotsTable(env, props.kept, r.GetSnapshots())
	}))
})

// findSnapshot looks up a snapshot by its number in the list or its ID. It returns nil if there is no match.
func findSnapshot(all []*backupv1.Snapshot, ref string) *backupv1.Snapshot {
	for _, s := range all {
		if s.GetId() == ref {
			return s
		}
	}
	if n, err := strconv.Atoi(ref); err == nil && n > 0 && n <= len(all) {
		return all[n-1]
	}
	return nil
}

// snapshotName returns a snapshot's display name.
func snapshotName(s *backupv1.Snapshot) string {
	return kit.Or(s.GetLabel(), s.GetId())
}

// snapshotState describes who signed a snapshot, or reports that it is unreadable or incomplete.
func snapshotState(s *backupv1.Snapshot) (string, style.Tone) {
	switch {
	case s.GetProblem() != "":
		return kit.T("Unreadable"), style.Danger
	case len(s.GetFailed()) > 0:
		return kit.T("Incomplete"), style.Warning
	}
	return signerWords(s.GetSigner())
}

// snapshotsTable shows snapshots and their actions.
func snapshotsTable(env *kit.Env, kept *shelf, all []*backupv1.Snapshot) element.Node {
	return component.Responsive(component.Props{Key: "snapshots", Style: kit.Fill}, func(size style.Size) element.Node {
		columns := []kit.Column[*backupv1.Snapshot]{
			{Title: kit.T("Taken"), Width: 15, Text: func(s *backupv1.Snapshot) string { return kit.Short(at(s.GetMade())) }},
			{Title: kit.T("Label"), Width: style.Fr(2), Text: func(s *backupv1.Snapshot) string { return kit.Or(s.GetLabel(), "-") }},
			{Title: kit.T("Reason"), Width: 16, Text: func(s *backupv1.Snapshot) string { return reasonWords(s.GetReason()) }},
			{Title: kit.T("Size"), Width: 9, Align: style.End, Text: func(s *backupv1.Snapshot) string { return kit.Size(float64(s.GetBytes())) }},
			{Title: kit.T("Signed by"), Width: 12, Text: func(s *backupv1.Snapshot) string { return firstOf(snapshotState(s)) },
				Tone: func(s *backupv1.Snapshot) style.Tone { return toneOf(snapshotState(s)) }},
		}
		if size.W >= 90 {
			columns = append(columns, kit.Column[*backupv1.Snapshot]{Title: kit.T("Contents"), Width: style.Fr(2), Quiet: true,
				Text: func(s *backupv1.Snapshot) string { return holds(s.GetProfiles(), s.GetShared()) }})
		}
		return lead(kit.Table(kit.TableProps[*backupv1.Snapshot]{
			Label: kit.T("Snapshots"), Items: all, Key: (*backupv1.Snapshot).GetId, Columns: columns, Filter: len(all) > 8,
			Selected: first(all, (*backupv1.Snapshot).GetId),
			Empty:    kit.T("There are no snapshots. Use \"Take a snapshot\" to begin."),
			OnOpen: func(s *backupv1.Snapshot) {
				env.Push(snapshotName(s), snapshotPage(snapshotProps{kept: kept, snapshot: s, leave: func() { env.Back() }}))
			},
			Actions: func(s *backupv1.Snapshot) []kit.Action {
				return snapshotActions(env, snapshotProps{kept: kept, snapshot: s})
			},
		}))
	})
}

// snapshotProps are the props of snapshotPage.
type snapshotProps struct {
	kept     *shelf
	snapshot *backupv1.Snapshot
	verb     string   // Action to run right away: "verify" or "restore"
	back     bringing // Initial values for a restore
	leave    func()   // Returns to the list after the snapshot is removed
}

// snapshotActions returns a snapshot's actions.
func snapshotActions(env *kit.Env, props snapshotProps) []kit.Action {
	s := props.snapshot
	name, from := snapshotName(s), source{snapshot: s.GetId()}
	return []kit.Action{
		{Label: kit.T("Verify"), Key: "v", Do: func() { verify(env, props.kept, name, from, nil) }},
		{Label: kit.T("Restore"), Key: "s", Tone: style.Danger, Disabled: s.GetProblem() != "", Do: func() {
			askRestore(env, props.kept, restoring{at: from, name: name, profiles: s.GetProfiles(), shared: s.GetShared(), signer: s.GetSigner(), start: props.back})
		}},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove the snapshot %s? It is deleted for good, and you cannot restore it afterwards.", name),
			Run: func(ctx context.Context) error {
				_, err := service(env).RemoveSnapshot(ctx, &backupv1.RemoveSnapshotRequest{Id: s.GetId(), RequestId: uuid.NewString()})
				if err != nil {
					return err
				}
				env.Done(kit.T("Snapshot removed"))
				props.kept.changed()
				if props.leave != nil {
					props.leave()
				}
				return nil
			}},
	}
}

// snapshotPage shows everything about a snapshot.
var snapshotPage = component.New(func(c *state.Ctx, props snapshotProps) element.Node {
	env := kit.Use(c)
	s := props.snapshot
	actions := snapshotActions(env, props)
	once(c, func() {
		for i, verb := range []string{"verify", "restore"} {
			if props.verb == verb {
				env.Run(actions[i])
			}
		}
	})
	actions = append(actions, kit.Action{Label: kit.T("Copy the ID"), Key: "c", Do: func() { env.Copy(s.GetId()) }})
	var problem, notice element.Node
	if s.GetProblem() != "" {
		problem = kit.Banner(style.Danger, s.GetProblem())
	} else if said, tone := signerNotice(s.GetSigner()); said != "" {
		notice = kit.Banner(tone, said)
	}
	signer, tone := signerWords(s.GetSigner())
	return kit.Body(kit.BodyProps{Group: kit.T("Snapshot"), Actions: actions}, problem, notice, scroll(
		kit.Facts(
			kit.Fact{Label: kit.T("Label"), Value: s.GetLabel()},
			kit.Fact{Label: "ID", Value: s.GetId()},
			kit.Fact{Label: kit.T("Taken"), Value: moment(s.GetMade())},
			kit.Fact{Label: kit.T("Reason"), Value: reasonWords(s.GetReason())},
			kit.Fact{Label: kit.T("Signed by"), Value: signer, Tone: tone},
			kit.Fact{Label: kit.T("Profiles"), Value: holds(s.GetProfiles(), false)},
			kit.Fact{Label: kit.T("Shared state"), Value: yesNo(s.GetShared())},
			kit.Fact{Label: kit.T("Size"), Value: kit.T("%s in %s", kit.Size(float64(s.GetBytes())), files(s.GetFiles()))},
		),
		lines(kit.T("Files that could not be read during the snapshot"), s.GetFailed()),
		lines(kit.T("Files that are too large for a snapshot"), s.GetSkipped()),
	))
})

// takeSnapshot asks for a label and takes a snapshot.
func takeSnapshot(env *kit.Env, kept *shelf, label string) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Take a snapshot"), Label: kit.T("Label"), Value: label, Optional: true, Yes: kit.T("Take snapshot"),
		Hint: kit.T("A short description, such as \"before the big cleanup\". You can leave it empty."),
		Submit: func(ctx context.Context, label string) error {
			answer, err := service(env).Snapshot(ctx, &backupv1.SnapshotRequest{Label: label, RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			kept.changed()
			s := answer.GetSnapshot()
			if s == nil {
				env.Notify(style.Warning, kit.T("No snapshot was taken"), kit.T("There is nothing to save yet."))
				return nil
			}
			env.Notify(style.Success, kit.T("Snapshot taken"), kit.T("%s in %s", kit.Size(float64(s.GetBytes())), files(s.GetFiles())))
			return nil
		},
	})
}

// pruneSnapshots asks how many snapshots to keep and removes the others.
func pruneSnapshots(env *kit.Env, kept *shelf, usual int32) {
	env.Ask(kit.T("Remove old snapshots"), kit.FormProps{
		Message: &backupv1.PruneSnapshotsRequest{}, Yes: kit.T("Remove them"), Tone: style.Danger,
		Labels: map[string]string{"keep": kit.T("How many to keep")},
		Hints: map[string]string{"keep": kit.T("The newest snapshots are kept, and all older snapshots are deleted for good. Enter 0 to use the number from the settings, which is %s.",
			kit.Number(usual))},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			answer, err := service(env).PruneSnapshots(ctx, m.(*backupv1.PruneSnapshotsRequest))
			if err != nil {
				return err
			}
			kept.changed()
			told := kit.T("There was nothing to remove")
			if n := answer.GetRemoved(); n > 0 {
				told = kit.N(n, "Removed %s snapshot", "Removed %s snapshots", kit.Number(n))
			}
			env.Done(told)
			return nil
		},
	})
}
