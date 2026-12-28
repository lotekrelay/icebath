package references

import (
	"strings"
	"time"

	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Card shows a preview for a linked item: its kind, title, progress, people and labels, a short excerpt, and any other facts from
// its source.
func Card(p *referencesv1.PreviewResponse) element.Node {
	return card(p)
}

var card = component.New(func(c *state.Ctx, p *referencesv1.PreviewResponse) element.Node {
	theme := state.Use(c, app.Theme)
	quiet := style.Ink{FG: theme.FGSecondary}
	head := []text.Span{{Text: kit.Or(p.GetSourceTitle(), p.GetSource()), Ink: quiet}}
	if kind := kit.Or(p.GetKindTitle(), p.GetKind()); kind != "" {
		head = append(head, text.Span{Text: "  " + kind, Ink: quiet})
	}
	if name := p.GetName(); name != "" {
		head = append(head, text.Span{Text: "  " + name, Ink: style.Ink{FG: theme.Primary}})
	}
	var marks []element.Node
	if state := p.GetState(); state != "" {
		marks = append(marks, kit.Badge(state, stageTone(p.GetStage())))
	}
	if p.GetPrivate() {
		marks = append(marks, kit.Badge(kit.T("private"), style.Neutral))
	}
	if p.GetStale() {
		marks = append(marks, kit.Badge(kit.T("last known state"), style.Warning))
	}
	for _, label := range p.GetLabels() {
		marks = append(marks, kit.Badge(label.GetName(), style.Neutral))
	}
	var facts []kit.Fact
	if author := p.GetAuthor(); author != "" {
		facts = append(facts, kit.Fact{Label: kit.T("By"), Value: author})
	}
	if people := p.GetAssignees(); len(people) > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Assigned to"), Value: strings.Join(people, ", ")})
	}
	for _, fact := range p.GetFacts() {
		facts = append(facts, kit.Fact{Label: kit.Or(fact.GetTitle(), fact.GetName()), Value: fact.GetValue()})
	}
	if at, err := time.Parse(time.RFC3339, p.GetUpdatedAt()); err == nil {
		facts = append(facts, kit.Fact{Label: kit.T("Updated"), Value: kit.Ago(at)})
	}
	var excerpt element.Node
	if said := p.GetExcerpt(); said != "" {
		excerpt = component.Text(said, style.Style{Ink: quiet})
	}
	return component.Col(component.Props{},
		component.RichText(component.Props{TextWrap: style.WrapTruncate}, head...),
		component.Text(p.GetTitle(), style.Style{Ink: style.Ink{FG: theme.FGHighlight, Attrs: style.Bold}}),
		component.Row(component.Props{ColumnGap: 1, FlexWrap: style.On}, marks...),
		excerpt,
		kit.Facts(facts...),
	)
})

// stageTone returns the color for an item's stage.
func stageTone(stage referencesv1.Stage) style.Tone {
	switch stage {
	case referencesv1.Stage_STAGE_ACTIVE:
		return style.Primary
	case referencesv1.Stage_STAGE_DONE:
		return style.Success
	case referencesv1.Stage_STAGE_DROPPED:
		return style.Danger
	case referencesv1.Stage_STAGE_DRAFT, referencesv1.Stage_STAGE_WAITING:
		return style.Warning
	}
	return style.Neutral
}
