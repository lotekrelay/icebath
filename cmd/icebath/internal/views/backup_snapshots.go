package views

import (
	"cmp"
	"context"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	backupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// snapshotsTab lists the quick snapshots newest first, each with its contents.
func (s backupScope) snapshotsTab() m.Node {
	w, th := s.w, s.th
	snapshots := s.snapshots
	take := kit.Action{Key: "n", Title: w.T("take a snapshot"), Main: true, Run: func() { s.snapshotPrompt("") }}
	prune := kit.Action{Key: "p", Title: w.T("prune"), Run: func() { s.prunePrompt(true, "") },
		Off: off(len(snapshots.Value.GetSnapshots()) == 0, w.T("There are no snapshots to prune."))}
	return kit.Browse(kit.BrowseProps[*backupv1.Snapshot]{
		Page:   s.frame(take, prune),
		ID:     "backup-snapshots",
		Items:  snapshots.Value.GetSnapshots(),
		Choose: s.chosen,
		Empty: kit.EmptyProps{Loading: !snapshots.Ready && snapshots.Problem == "", Problem: snapshots.Problem, Title: w.T("No snapshots yet"),
			About:  w.T("A snapshot is a quick copy of every profile's settings, sessions and keys, kept on the host to go back to after a change."),
			Action: &take},
		Row: func(snapshot *backupv1.Snapshot) kit.Row {
			return backupSnapshotRow(w, snapshot)
		},
		Detail: func(snapshot *backupv1.Snapshot) m.Node {
			return backupSnapshotDetail(w, th, snapshot)
		},
		Actions: func(snapshot *backupv1.Snapshot) []kit.Action {
			return s.snapshotActions(snapshot)
		},
	})
}

// backupSnapshotRow says how one snapshot reads in the list: its label, when it was taken and its size, and a badge for why.
func backupSnapshotRow(w *lang.Language, snapshot *backupv1.Snapshot) kit.Row {
	made := programsAt(snapshot.GetMade())
	row := kit.Row{Key: snapshot.GetId(), Title: cmp.Or(kit.OneLine(snapshot.GetLabel()), snapshot.GetId()),
		Note: strings.TrimSpace(kit.Since(w, made) + "  " + programsSize(w, snapshot.GetBytes())), Group: kit.Day(w, made),
		Tone: backupSignerTone(snapshot.GetSigner()), Find: snapshot.GetId() + " " + strings.Join(snapshot.GetProfiles(), " ")}
	switch {
	case snapshot.GetProblem() != "":
		row.Tone, row.Badge = core.ToneError, w.T("unreadable")
	case len(snapshot.GetFailed()) > 0:
		row.Tone, row.Badge = core.ToneWarn, w.T("incomplete")
	case snapshot.GetReason() == "schedule":
		row.Badge = w.T("scheduled")
	case snapshot.GetReason() == "update":
		row.Badge = w.T("before update")
	case snapshot.GetReason() == "restore":
		row.Badge = w.T("before restore")
	}
	// The badge is dropped when the label already says why the snapshot was taken.
	if strings.EqualFold(strings.TrimSpace(row.Title), strings.TrimSpace(row.Badge)) {
		row.Badge = ""
	}
	return row
}

// backupSnapshotDetail says what a snapshot contains and why it was taken.
func backupSnapshotDetail(w *lang.Language, th m.Theme, snapshot *backupv1.Snapshot) m.Node {
	made := programsAt(snapshot.GetMade())
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, cmp.Or(kit.OneLine(snapshot.GetLabel()), snapshot.GetId()), programsWhen(w, made)),
		kit.Facts([]kit.Fact{
			{Name: w.T("ID"), Value: snapshot.GetId(), Code: true},
			{Name: w.T("Why"), Value: backupReason(w, snapshot.GetReason())},
			{Name: w.T("Files"), Value: programsCount(w, int64(snapshot.GetFiles()))},
			{Name: w.T("Size"), Value: programsSize(w, snapshot.GetBytes())},
			{Name: w.T("Profiles"), Value: w.List(snapshot.GetProfiles()...)},
			{Name: w.T("Shared state"), Value: programsYes(w, snapshot.GetShared())},
			{Name: w.T("Signature"), Value: backupSigner(w, snapshot.GetSigner()), Tone: backupSignerTone(snapshot.GetSigner())},
			{Name: w.T("Problem"), Value: snapshot.GetProblem(), Tone: core.ToneError},
		}),
		kit.Part(th, w.T("Files that could not be copied"), kit.Items(th, core.ToneError, snapshot.GetFailed()...)),
		kit.Part(th, w.T("Skipped due to size"), kit.Items(th, core.ToneInfo, snapshot.GetSkipped()...)),
	)
}

// backupSnapshotSource returns what a verify or a restore of snapshot reads.
func backupSnapshotSource(snapshot *backupv1.Snapshot) backupSource {
	return backupSource{snapshot: snapshot.GetId(), title: cmp.Or(kit.OneLine(snapshot.GetLabel()), snapshot.GetId()),
		profiles: snapshot.GetProfiles(), shared: snapshot.GetShared()}
}

// snapshotActions returns what the user can do with a snapshot.
func (s backupScope) snapshotActions(snapshot *backupv1.Snapshot) []kit.Action {
	w := s.w
	source := backupSnapshotSource(snapshot)
	return []kit.Action{
		{Key: "enter", Title: w.T("restore"), Main: true, Danger: true, Off: off(snapshot.GetProblem() != "", w.T("The snapshot cannot be read.")),
			Run: func() { s.restoreForm(source, nil) }},
		{Key: "t", Title: w.T("verify"), Run: func() { s.verify(source) }},
		{Key: "d", Title: w.T("delete"), Danger: true, Run: func() { s.removeSnapshot(snapshot) }},
	}
}

// snapshotPrompt asks for the new snapshot's label, starting from label, and takes the snapshot.
func (s backupScope) snapshotPrompt(label string) {
	w, app := s.w, s.app
	reload := s.snapshots.Reload
	s.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Take a snapshot"), Hint: w.T("Before trying a new setting"), Value: label,
			About:  w.T("Copies every profile's settings, sessions and keys now, and keeps the copy on the host. A label helps you find it later."),
			Action: w.T("Take"), Close: close,
			Submit: func(ctx context.Context, value string) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*backupv1.SnapshotResponse, error) {
					return backupv1connect.NewBackupServiceClient(conn).Snapshot(ctx, &backupv1.SnapshotRequest{Label: strings.TrimSpace(value),
						RequestId: uuid.NewString()})
				})
				if err != nil {
					return err
				}
				if taken := answer.GetSnapshot(); taken != nil {
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Snapshots"), Key: "snapshot",
						Text: w.T("Took the snapshot %s.", cmp.Or(kit.OneLine(taken.GetLabel()), taken.GetId()))})
				} else {
					app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Snapshots"), Text: w.T("There was nothing to snapshot."), Key: "snapshot"})
				}
				reload()
				return nil
			}})
	})
}

// removeSnapshot asks before it deletes a snapshot, and deletes it.
func (s backupScope) removeSnapshot(snapshot *backupv1.Snapshot) {
	w, app := s.w, s.app
	reload := s.snapshots.Reload
	name := cmp.Or(kit.OneLine(snapshot.GetLabel()), snapshot.GetId())
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Delete the snapshot %s?", name), Detail: snapshot.GetId(), Danger: true,
			About:  w.T("Its copies of the settings, sessions and keys are deleted, and nothing can be restored from it afterwards."),
			Action: w.T("Delete"), Close: close,
			Run: func(ctx context.Context) error {
				_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*backupv1.RemoveSnapshotResponse, error) {
					return backupv1connect.NewBackupServiceClient(conn).RemoveSnapshot(ctx, &backupv1.RemoveSnapshotRequest{Id: snapshot.GetId(),
						RequestId: uuid.NewString()})
				})
				if err == nil {
					reload()
				}
				return err
			}})
	})
}
