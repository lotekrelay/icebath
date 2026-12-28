package backup

import (
	"context"
	"strings"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// newProps are the props of newBackup.
type newProps struct {
	kept  *shelf
	start making
}

// newBackup is the form for a new backup, next to a preview of its contents.
var newBackup = component.New(func(c *state.Ctx, props newProps) element.Node {
	env := kit.Use(c)
	m := state.UseBinding(c, state.Default(props.start))
	names := useProfiles(c)
	now := m.Get()
	// The output path does not affect the contents.
	wanted := now
	wanted.output = ""
	held := steady(c, kit.UseQuery(c, func(ctx context.Context) (*backupv1.ContentsResponse, error) {
		return service(env).Contents(ctx, &backupv1.ContentsRequest{Profiles: wanted.names(), Alone: wanted.alone, Bare: wanted.bare})
	}, wanted))

	var which element.Node
	if len(names) > 1 {
		which = profilePicks(kit.T("Profiles"), kit.T("Leave this empty to include all profiles."), names,
			m.Field(func(m *making) *string { return &m.profiles }).Map(strings.Fields, func(all []string) string { return strings.Join(all, "\n") }))
	}
	controls := scroll(
		which,
		toggle(kit.T("Leave out the shared state"), kit.T("The shared state is everything the profiles have in common, such as the server's settings."),
			m.Field(func(m *making) *bool { return &m.alone })),
		toggle(kit.T("Leave out keys and passwords"), kit.T("This makes the archive safer to share, but you have to enter the keys again after a restore."),
			m.Field(func(m *making) *bool { return &m.bare })),
		input(kit.T("File or folder on the server"), kit.T("Leave this empty to use the archive folder."), "",
			m.Field(func(m *making) *string { return &m.output })),
	)
	preview := kit.Load(held, func(r *backupv1.ContentsResponse) element.Node {
		var left element.Node
		if len(r.GetLeft()) > 0 {
			left = kit.Quiet(kit.T("The settings exclude: %s.", strings.Join(r.GetLeft(), ", ")))
		}
		return column(
			kit.Strong(kit.T("%s, %s before compression", files(r.GetFiles()), kit.Size(float64(r.GetBytes())))),
			left,
			kit.Table(kit.TableProps[*backupv1.Part]{
				Label: kit.T("Contents"), Items: r.GetParts(), Empty: kit.T("This backup would be empty."),
				Key: func(p *backupv1.Part) string { return p.GetTitle() + "/" + p.GetKind() },
				Columns: []kit.Column[*backupv1.Part]{
					{Title: kit.T("Part"), Width: style.Fr(1), Text: (*backupv1.Part).GetTitle},
					{Title: kit.T("Kind"), Width: 8, Quiet: true, Text: func(p *backupv1.Part) string { return partKind(p.GetKind()) }},
					{Title: kit.T("Files"), Width: 8, Align: style.End, Text: func(p *backupv1.Part) string { return kit.Number(p.GetFiles()) }},
					{Title: kit.T("Size"), Width: 9, Align: style.End, Text: func(p *backupv1.Part) string { return kit.Size(float64(p.GetBytes())) }},
				},
			}),
		)
	})
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Make the backup"), Key: "ctrl+s", Global: true, Primary: true, Do: func() { create(env, props.kept, now) }},
		{Label: kit.T("Count again"), Key: "r", Do: held.Reload},
	}},
		component.Col(component.Props{Key: "parts", Style: kit.Fill}, kit.Split("new-backup", 0.45, controls, preview)),
	)
})
