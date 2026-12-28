package extensions

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/matrix/component"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type validateProps struct {
	desk
	path string // Extension folder or pack file to check right away. Optional.
}

// validatePage checks an extension folder or a pack file against the install rules, for extension and pack authors.
var validatePage = component.New(func(c *state.Ctx, props validateProps) element.Node {
	d := props.desk
	path, setPath := state.UseState(c, props.path)
	checked := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.ValidateResponse, error) {
		if path == "" {
			return nil, nil
		}
		return d.api().Validate(ctx, &extensionsv1.ValidateRequest{Profile: d.profile, Path: path})
	}, d.profile, path)
	here := icebath.SameComputer(d.env.Client.Reach().Server)
	pick := func(folder bool, title string) func() {
		return func() {
			p := kit.FilePick{Title: title, Folder: folder, Pick: func(_ context.Context,
				picked string) error {
				setPath(picked)
				return nil
			}}
			if !folder {
				p.Extensions = []string{".yaml", ".yml"}
			}
			d.env.PickFile(p)
		}
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Runs the install checks on an extension folder or a pack file without changing your profile."),
		Actions: []kit.Action{
			{Label: kit.T("Choose a path"), Key: "e", Primary: path == "", Do: func() {
				d.env.Prompt(kit.Prompt{
					Title: kit.T("Choose what to check"), Label: kit.T("Path"), Value: path, Yes: kit.T("Check"),
					Hint:   kit.T("The full path to an extension folder or a pack file on the server's computer."),
					Submit: func(_ context.Context, next string) error { setPath(strings.TrimSpace(next)); return nil },
				})
			}},
			{Label: kit.T("Pick a folder"), Key: "f", Hidden: !here, Do: pick(true, kit.T("Extension folder"))},
			{Label: kit.T("Pick a pack"), Key: "p", Hidden: !here, Do: pick(false, kit.T("Pack file"))},
			{Label: kit.T("Check again"), Key: "r", Hidden: path == "", Disabled: checked.Pending, Do: checked.Reload},
		},
	}, kit.Load(checked, func(r *extensionsv1.ValidateResponse) element.Node {
		if r == nil {
			return kit.Empty(kit.T("Nothing is checked yet. Choose what to check."))
		}
		return verdict(r)
	}))
})

// verdict shows whether an install would succeed, and lists the findings.
func verdict(r *extensionsv1.ValidateResponse) element.Node {
	said := kit.Banner(style.Success, kit.T("Ready to install. No problems were found."))
	switch r.GetVerdict() {
	case extensionsv1.Verdict_VERDICT_WARNED:
		said = kit.Banner(style.Warning, kit.T("Ready to install, with warnings to review."))
	case extensionsv1.Verdict_VERDICT_REFUSED:
		said = kit.Banner(style.Danger, kit.T("This cannot be installed until the problems are fixed."))
	}
	what := kit.T("Extension")
	if r.GetPack() {
		what = kit.T("Pack")
	}
	registered := make([]kit.Fact, len(r.GetRegistered()))
	for i, g := range r.GetRegistered() {
		registered[i] = kit.Fact{Label: kit.Humanize(g.GetNoun()), Value: list(g.GetNames())}
	}
	var findings element.Node
	if len(r.GetFindings()) > 0 {
		rows := make([]element.Node, len(r.GetFindings()))
		for i, f := range r.GetFindings() {
			rows[i] = finding(r, f)
		}
		findings = component.Col(component.Props{}, rows...)
	}
	return scroll(said,
		kit.Facts(
			kit.Fact{Label: what, Value: kit.Or(r.GetTitle(), r.GetName())},
			kit.Fact{Label: kit.T("Name"), Value: r.GetName()},
			kit.Fact{Label: kit.T("Path"), Value: r.GetPath()},
		),
		sectionOf(kit.T("Findings"), findings),
		sectionOf(kit.T("Requested permissions"), bullets(r.GetAllows())),
		sectionOf(kit.T("Registered in a trial run"), kit.Facts(registered...)))
}

// finding shows a single finding and its location.
func finding(r *extensionsv1.ValidateResponse, f *extensionsv1.Finding) element.Node {
	label, tone := kit.T("Note"), style.Neutral
	switch f.GetLevel() {
	case extensionsv1.FindingLevel_FINDING_LEVEL_WARNED:
		label, tone = kit.T("Warning"), style.Warning
	case extensionsv1.FindingLevel_FINDING_LEVEL_REFUSED:
		label, tone = kit.T("Refused"), style.Danger
	}
	at := f.GetFile()
	if short, err := filepath.Rel(r.GetPath(), at); err == nil && !strings.HasPrefix(short, "..") && short != "." {
		at = short
	}
	if f.GetLine() > 0 {
		at += ":" + strconv.Itoa(int(f.GetLine()))
	}
	return component.Row(component.Props{Gap: 1}, kit.Badge(label, tone),
		component.Col(component.Props{Style: style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}},
			component.Text(f.GetText()), kit.Quiet(at)))
}
