package programs

import (
	"context"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// updatesProps are the props of updatesTab.
type updatesProps struct {
	desk
	programs []*packagesv1.Program
	names    []string // Programs to check. Empty means all programs.
	now      bool     // Starts the check right away
}

// updatesTab checks which programs have newer versions, and updates them.
var updatesTab = component.New(func(c *state.Ctx, props updatesProps) element.Node {
	d := props.desk
	names, setNames := state.UseState(c, props.names)
	asked := useAsk[packagesv1.UpdatesResponse](c)
	look := func(names []string) {
		setNames(names)
		asked.put(func(ctx context.Context) (*packagesv1.UpdatesResponse, error) {
			return d.client().Updates(ctx, &packagesv1.UpdatesRequest{Profile: d.profile, Names: names})
		})
	}
	state.UseEffect(c, func() state.Cleanup {
		if props.now {
			look(names)
		}
		return nil
	}, state.OnMount)

	everything := kit.Action{
		Label: kit.T("Update everything"), Key: "a",
		Confirm: kit.T("Update everything that has a newer version, for every profile on this computer? Programs that are not installed " +
			"are pinned to the new version."),
		Do: func() { d.update(kit.T("Update everything"), nil) },
	}
	if len(names) > 0 {
		everything.Label = kit.T("Update these")
		everything.Confirm = kit.T("Update %s for every profile on this computer?", list(names))
		everything.Do = func() { d.update(kit.T("Update %s", list(names)), names) }
	}
	var about element.Node
	if len(names) > 0 {
		about = kit.Quiet(kit.T("Showing only %s.", list(names)))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Check for newer versions"), Key: "w", Primary: true, Disabled: asked.now.busy, Do: func() { look(nil) }},
		{Label: kit.T("Check specific programs"), Key: "n", Disabled: asked.now.busy, Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Check for newer versions"), Label: kit.T("Programs"), Value: list(names), Yes: kit.T("Check"),
				Hint: kit.T("Names of programs or Python sets, separated by spaces or commas."),
				Submit: func(_ context.Context, typed string) error {
					look(namesIn(typed))
					return nil
				},
			})
		}},
		everything,
	}},
		about,
		asked.show(kit.T("icebath checks each program's source for a newer version. This does not change anything."),
			kit.T("Checking for newer versions"),
			func(r *packagesv1.UpdatesResponse) element.Node { return newerList(d, props.programs, r) }),
	)
})

// newerList shows the available newer versions.
func newerList(d desk, programs []*packagesv1.Program, r *packagesv1.UpdatesResponse) element.Node {
	known := make(map[string]*packagesv1.Program, len(programs))
	for _, p := range programs {
		known[p.GetName()] = p
	}
	title := func(n *packagesv1.Newer) string { return kit.Or(known[n.GetName()].GetTitle(), n.GetName()) }
	return fill(
		kit.Table(kit.TableProps[*packagesv1.Newer]{
			Label: kit.T("Newer versions"), Items: r.GetPrograms(), Key: (*packagesv1.Newer).GetName,
			Empty: kit.T("Every program is up to date."),
			Columns: []kit.Column[*packagesv1.Newer]{
				{Title: kit.T("Program"), Width: style.Fr(2), Text: title},
				{Title: kit.T("Pinned"), Width: 16, Text: func(n *packagesv1.Newer) string { return kit.Or(n.GetPinned(), "-") }},
				{Title: kit.T("Newest"), Width: style.Fr(3), Text: func(n *packagesv1.Newer) string { return first(newerWords(n)) },
					Tone: func(n *packagesv1.Newer) style.Tone { return second(newerWords(n)) }},
			},
			OnOpen: func(n *packagesv1.Newer) {
				if known[n.GetName()] != nil {
					d.open(n.GetName(), title(n))
				}
			},
			Actions: func(n *packagesv1.Newer) []kit.Action {
				question := kit.T("Update %s for every profile on this computer?", title(n))
				for _, a := range known[n.GetName()].GetActions() {
					if a.GetVerb() == "update" && a.GetConfirm() != "" {
						question = a.GetConfirm()
					}
				}
				return []kit.Action{{Label: kit.T("Update %s", title(n)), Key: "u", Disabled: n.GetFailure() != "", Confirm: question,
					Do: func() { d.update(kit.T("Update %s", title(n)), []string{n.GetName()}) }}}
			},
		}),
		kit.Facts(extraFacts(r)...),
	)
}

// newerWords returns the newer version, or the reason why the check failed.
func newerWords(n *packagesv1.Newer) (string, style.Tone) {
	switch {
	case n.GetFailure() != "":
		return clean(n.GetFailure()), style.Danger
	case n.GetRebuilt():
		return kit.T("%s, published again", n.GetNewest()), style.Success
	}
	return n.GetNewest(), style.Success
}

// extraFacts lists the other changes that an update would make, and the versions it would hold back.
func extraFacts(r *packagesv1.UpdatesResponse) []kit.Fact {
	return []kit.Fact{
		{Label: kit.T("Python sets"), Value: list(r.GetSets()), Hint: kit.T("An update installs these again.")},
		{Label: kit.T("Python packages"), Value: list(r.GetEnvironments()), Hint: kit.T("An update upgrades these in your own environments.")},
		{Label: kit.T("Held back"), Value: list(r.GetHeld()), Tone: style.Warning,
			Hint: kit.T("These versions are too new for the minimum release age in the settings.")},
	}
}
