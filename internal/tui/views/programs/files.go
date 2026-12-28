package programs

import (
	"context"
	"slices"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// filesProps are the props of filesTab.
type filesProps struct {
	desk
	now bool // Starts the check right away
}

// filesTab compares the installed programs' files with the records made when they were installed.
var filesTab = component.New(func(c *state.Ctx, props filesProps) element.Node {
	d := props.desk
	asked := useAsk[packagesv1.VerifyResponse](c)
	check := func(repair bool) {
		asked.put(func(ctx context.Context) (*packagesv1.VerifyResponse, error) {
			return d.client().Verify(ctx, &packagesv1.VerifyRequest{Profile: d.profile, Repair: repair})
		})
	}
	state.UseEffect(c, func() state.Cleanup {
		if props.now {
			check(false)
		}
		return nil
	}, state.OnMount)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Verify the files"), Key: "v", Primary: true, Disabled: asked.now.busy, Do: func() { check(false) }},
		{Label: kit.T("Verify and repair the cache"), Key: "x", Disabled: asked.now.busy, Do: func() { check(true) },
			Confirm: kit.T("Verify the files and delete damaged entries from the Python download cache, which all profiles share? They are " +
				"downloaded again when something needs them.")},
	}},
		asked.show(kit.T("This reads every installed program's files and compares them with the records from its installation. "+
			"It does not change any programs."), kit.T("Reading the files"),
			func(r *packagesv1.VerifyResponse) element.Node { return verified(d, r) }),
	)
})

// verified shows the results of the file check.
func verified(d desk, r *packagesv1.VerifyResponse) element.Node {
	said := kit.Banner(style.Success, kit.T("The installed programs and the download cache are intact."))
	if !r.GetOk() {
		said = kit.Banner(style.Danger, kit.T("Something is damaged or missing. The affected programs are listed first. \"Check\" repairs "+
			"a program, and \"Install missing programs\" installs what icebath needs."))
	}
	// Problems come first.
	rows := slices.Clone(r.GetPrograms())
	slices.SortStableFunc(rows, func(a, b *packagesv1.Verified) int { return rank(a) - rank(b) })
	return fill(said,
		kit.Facts(
			kit.Fact{Label: kit.T("Python cache"), Value: clean(r.GetCache())},
			kit.Fact{Label: kit.T("Damaged entries"), Value: list(r.GetCorrupt()), Tone: style.Danger},
			kit.Fact{Label: kit.T("Deleted entries"), Value: list(r.GetRepaired()), Tone: style.Success},
			kit.Fact{Label: kit.T("Cache problem"), Value: clean(r.GetCacheError()), Tone: style.Danger},
		),
		kit.Table(kit.TableProps[*packagesv1.Verified]{
			Label: kit.T("Verified programs"), Items: rows, Key: (*packagesv1.Verified).GetName, Filter: true,
			OnOpen: func(v *packagesv1.Verified) {
				d.env.Show(v.GetName(), component.Text(kit.Or(clean(v.GetDetail()), first(verdict(v)))))
			},
			Columns: []kit.Column[*packagesv1.Verified]{
				{Title: kit.T("Result"), Width: 15, Text: func(v *packagesv1.Verified) string { return first(verdict(v)) },
					Tone: func(v *packagesv1.Verified) style.Tone { return second(verdict(v)) }},
				{Title: kit.T("Program"), Width: style.Fr(2), Text: (*packagesv1.Verified).GetName},
				{Title: kit.T("Version"), Width: 14, Text: func(v *packagesv1.Verified) string { return kit.Or(v.GetVersion(), "-") }},
				{Title: kit.T("Details"), Width: style.Fr(3), Quiet: true, Text: func(v *packagesv1.Verified) string { return clean(v.GetDetail()) }},
			},
		}),
	)
}

// rank returns a result's sort position: problems first, then good results, then results that do not matter.
func rank(v *packagesv1.Verified) int {
	switch second(verdict(v)) {
	case style.Danger:
		return 0
	case style.Warning:
		return 1
	case style.Success:
		return 2
	}
	return 3
}

// verdict describes the check's result for a program.
func verdict(v *packagesv1.Verified) (string, style.Tone) {
	// An optional program may be absent or have another version.
	lacking := style.Danger
	if v.GetOptional() {
		lacking = style.Neutral
	}
	switch v.GetVerdict() {
	case packagesv1.Verdict_VERDICT_OK:
		return kit.T("Intact"), style.Success
	case packagesv1.Verdict_VERDICT_ABSENT:
		return kit.T("Not installed"), lacking
	case packagesv1.Verdict_VERDICT_OUTDATED:
		return kit.T("Other version"), lacking
	case packagesv1.Verdict_VERDICT_BROKEN:
		return kit.T("Broken"), style.Danger
	case packagesv1.Verdict_VERDICT_TAMPERED:
		return kit.T("Changed"), style.Danger
	case packagesv1.Verdict_VERDICT_UNREADABLE:
		return kit.T("Unreadable"), style.Danger
	case packagesv1.Verdict_VERDICT_UNSUPPORTED:
		return kit.T("Unsupported"), style.Neutral
	case packagesv1.Verdict_VERDICT_PROVIDED:
		return kit.T("With icebath"), style.Success
	case packagesv1.Verdict_VERDICT_STAGED:
		return kit.T("Cannot run here"), style.Warning
	case packagesv1.Verdict_VERDICT_SYSTEM:
		return kit.T("On this system"), style.Success
	}
	return kit.T("Unknown"), style.Neutral
}
