package skills

import (
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// fate describes what is about to happen to a skill.
type fate struct {
	name string
	what string // Planned change
	why  string
	tone style.Tone
}

// fatesProps are the props of fatesPage.
type fatesProps struct {
	about  string
	fates  []fate
	action kit.Action // Makes the changes, and closes the page when it succeeds
}

// fatesPage shows the planned change for each skill before anything is done.
var fatesPage = component.New(func(c *state.Ctx, props fatesProps) element.Node {
	columns := []kit.Column[fate]{
		{Title: kit.T("Skill"), Width: style.Fr(1), Text: func(f fate) string { return f.name }},
		{Title: kit.T("Change"), Width: 14, Text: func(f fate) string { return f.what }, Tone: func(f fate) style.Tone { return f.tone }},
		{Title: kit.T("Why"), Width: style.Fr(1), Quiet: true, Text: func(f fate) string { return f.why }},
	}
	return kit.Body(kit.BodyProps{About: props.about, Actions: []kit.Action{props.action}}, kit.Table(kit.TableProps[fate]{
		Label: kit.T("Planned changes"), Items: props.fates, Key: func(f fate) string { return f.name }, Columns: columns,
		Empty: kit.T("No skills will change."), Filter: len(props.fates) > 12,
	}))
})
