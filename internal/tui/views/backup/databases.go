package backup

import (
	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// databasesTab checks the server's databases for damage and repairs them from snapshots.
var databasesTab = component.New(func(c *state.Ctx, kept *shelf) element.Node {
	env := kit.Use(c)
	last := kept.useCheck(c)
	var standing, found element.Node
	switch {
	case last.at.IsZero():
		standing = kit.Quiet(kit.T("The databases have not been checked since this program started."))
	case len(last.damage) == 0:
		standing = kit.Banner(style.Success, kit.T("All databases passed the check at %s.", kit.When(last.at)))
	default:
		n := len(last.damage)
		standing = kit.Banner(style.Danger, kit.N(n, "%s database was damaged at %s.", "%s databases were damaged at %s.", kit.Number(n), kit.When(last.at)))
		found = lead(kit.Table(kit.TableProps[*backupv1.Damage]{
			Label: kit.T("Damaged databases"), Items: last.damage, Key: (*backupv1.Damage).GetPath,
			Selected: first(last.damage, (*backupv1.Damage).GetPath),
			Columns: []kit.Column[*backupv1.Damage]{
				{Title: kit.T("Database"), Width: style.Fr(1), Text: (*backupv1.Damage).GetTitle},
				{Title: kit.T("Profile"), Width: 14, Text: damagedProfile},
				{Title: kit.T("Problem"), Width: style.Fr(2), Text: (*backupv1.Damage).GetProblem},
				{Title: kit.T("Repair"), Width: style.Fr(2), Text: func(d *backupv1.Damage) string { return firstOf(damageWords(d)) },
					Tone: func(d *backupv1.Damage) style.Tone { return toneOf(damageWords(d)) }},
			},
			OnOpen: func(d *backupv1.Damage) {
				words, tone := damageWords(d)
				env.Show(d.GetTitle(), kit.Facts(
					kit.Fact{Label: kit.T("Profile"), Value: damagedProfile(d)},
					kit.Fact{Label: kit.T("File"), Value: plain(d.GetPath())},
					kit.Fact{Label: kit.T("Problem"), Value: d.GetProblem()},
					kit.Fact{Label: kit.T("Repair"), Value: words, Tone: tone},
				))
			},
		}))
	}
	return kit.Body(kit.BodyProps{
		Plain: true,
		About: kit.T("Every feature keeps its data in a database. A damaged database can be repaired from the newest snapshot with a sound copy."),
		Actions: []kit.Action{
			{Label: kit.T("Check databases"), Key: "k", Primary: true, Do: func() { check(env, kept, false) }},
			{Label: kit.T("Repair databases"), Key: "m", Tone: style.Danger, Do: func() { check(env, kept, true) },
				Confirm: kit.T("Repair every damaged database from the newest snapshot with a sound copy? Anything saved in a damaged database after that snapshot is lost. Sound databases do not change.")},
		},
	}, standing, found)
})

// damagedProfile returns the name of the damaged database's profile.
func damagedProfile(d *backupv1.Damage) string {
	return kit.Or(d.GetProfile(), kit.T("All profiles"))
}
