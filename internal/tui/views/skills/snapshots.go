package skills

import (
	"context"

	"github.com/google/uuid"

	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// snapshotsTab lists the skill snapshots. The snapshot with the ID in ref is selected first.
var snapshotsTab = component.New(func(c *state.Ctx, ref string) element.Node {
	env := kit.Use(c)
	listed := useAsk(c, func(ctx context.Context) (*curatorv1.SnapshotsResponse, error) {
		return curating(env).Snapshots(ctx, &curatorv1.SnapshotsRequest{})
	})
	all := listed.Value.GetSnapshots()
	selected, _ := useRow(c, all, (*curatorv1.Snapshot).GetId, ref)
	open := func(s *curatorv1.Snapshot) { env.Push(kit.T("Snapshot %s", s.GetId()), comparePage(s.GetId())) }
	about := kit.T("Automatic snapshots are turned off in the settings.")
	if listed.Value.GetEnabled() {
		about = kit.N(listed.Value.GetKeep(), "The curator takes a snapshot of all skills before it changes any, and keeps only the latest snapshot.",
			"The curator takes a snapshot of all skills before it changes any, and keeps the latest %d snapshots.", listed.Value.GetKeep())
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		{Label: kit.T("Take a snapshot"), Key: "t", Primary: true, Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Take a snapshot"), Label: kit.T("Reason"), Optional: true, Yes: kit.T("Take snapshot"),
				Hint: kit.T("Shown in the list. Optional."),
				Submit: func(ctx context.Context, why string) error {
					return done(env, kit.T("Take a snapshot"))(curating(env).TakeSnapshot(ctx, &curatorv1.TakeSnapshotRequest{
						Reason: why, RequestId: uuid.NewString(),
					}))
				},
			})
		}},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}}, kit.Load(listed, func(*curatorv1.SnapshotsResponse) element.Node {
		return kit.Table(kit.TableProps[*curatorv1.Snapshot]{
			Label: kit.T("Snapshots"), Items: all, Key: (*curatorv1.Snapshot).GetId, Selected: selected, OnOpen: open,
			Empty: kit.T("There are no snapshots."),
			Columns: []kit.Column[*curatorv1.Snapshot]{
				{Title: kit.T("Taken"), Width: 14, Text: func(s *curatorv1.Snapshot) string { return kit.Short(local(s.GetCreated())) }},
				{Title: kit.T("Reason"), Width: style.Fr(1), Text: (*curatorv1.Snapshot).GetReason},
				{Title: kit.T("Skills"), Width: 9, Align: style.End, Text: func(s *curatorv1.Snapshot) string { return kit.Number(s.GetSkillFiles()) }},
				{Title: kit.T("Size"), Width: 10, Align: style.End, Text: func(s *curatorv1.Snapshot) string { return kit.Size(float64(s.GetBytes())) }},
				{Title: kit.T("ID"), Width: 22, Quiet: true, Text: (*curatorv1.Snapshot).GetId},
			},
			Actions: func(s *curatorv1.Snapshot) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Show changes"), Key: "c", Do: func() { open(s) }},
					{Label: kit.T("Restore all"), Key: "u", Tone: style.Danger, Confirm: restoreQuestion(),
						Run: func(ctx context.Context) error { return restore(ctx, env, s.GetId(), "") }},
					{Label: kit.T("Delete"), Key: "d", Tone: style.Danger, Confirm: kit.T("Delete the snapshot %s? Your skills do not change.", s.GetId()),
						Run: func(ctx context.Context) error {
							return done(env, kit.T("Snapshots"))(curating(env).RemoveSnapshot(ctx, &curatorv1.RemoveSnapshotRequest{
								Id: s.GetId(), RequestId: uuid.NewString(),
							}))
						}},
				}
			},
		})
	}))
})

// restoreQuestion returns the confirmation question for restoring every skill to a snapshot.
func restoreQuestion() string {
	return kit.T("Restore every skill to this snapshot? Later changes are lost, and skills created later are removed.")
}

// restore restores every skill to a snapshot, or only the skills in the given folder.
func restore(ctx context.Context, env *kit.Env, id, folder string) error {
	return done(env, kit.T("Snapshot restored"))(curating(env).RestoreSnapshot(ctx, &curatorv1.RestoreSnapshotRequest{
		Id: id, Folder: folder, RequestId: uuid.NewString(),
	}))
}

// comparePage shows the changes since a snapshot, with actions to restore it.
var comparePage = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	differs := useAsk(c, func(ctx context.Context) (*curatorv1.SnapshotDiffResponse, error) {
		return curating(env).SnapshotDiff(ctx, &curatorv1.SnapshotRequest{Id: id})
	}, id)
	r := differs.Value
	about := ""
	if r != nil {
		about = kit.T("Changes between the snapshot %s and the current skills.", id)
		if r.GetAgainst() != "" {
			about = kit.T("Changes between the snapshot %s and the next snapshot, %s.", id, r.GetAgainst())
		}
	}
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{
		{Label: kit.T("Restore one skill"), Key: "o", Disabled: len(r.GetSkills()) == 0, Do: func() {
			options := make([]kit.Choice, len(r.GetSkills()))
			for i, folder := range r.GetSkills() {
				options[i] = kit.Choice{Value: folder}
			}
			env.Choose(kit.Choosing{Title: kit.T("Restore one skill"), Options: options, Pick: func(_ context.Context, folder string) error {
				env.Confirm(kit.Confirmation{
					Title: kit.T("Restore one skill"), Tone: style.Danger,
					Body: kit.T("Restore %s to this snapshot? Later changes to it are lost.", folder),
					Run:  func(ctx context.Context) error { return restore(ctx, env, id, folder) },
				})
				return nil
			}})
		}},
		{Label: kit.T("Restore all"), Key: "u", Tone: style.Danger, Disabled: r == nil, Confirm: restoreQuestion(),
			Run: func(ctx context.Context) error { return restore(ctx, env, id, "") }},
	}}, kit.Load(differs, func(r *curatorv1.SnapshotDiffResponse) element.Node {
		files := make([]file, len(r.GetChanges()))
		for i, k := range r.GetChanges() {
			files[i] = file{path: k.GetPath(), kind: k.GetKind(), diff: k.GetDiff()}
		}
		return component.Col(component.Props{Style: kit.Fill}, filesView(files))
	}))
})
