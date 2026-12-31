package skills

import (
	"cmp"
	"context"
	"slices"
	"strings"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// makers say who wrote a change, by the server's word for it.
var makers = map[string]string{"foreground": "The agent, in a conversation", "background_review": "The agent, in a review after a conversation", "curator": "Upkeep"}

func writeFacts(words *lang.Language, w *skillsv1.Waiting) element.Node {
	var facts kit.Facts
	facts.Add("What", w.GetSummary())
	facts.Add("Written by", cmp.Or(makers[w.GetOrigin()], w.GetOrigin()))
	facts.Add("Why it waits", w.GetReason())
	facts.Add("Came through", w.GetSource())
	facts.Add("Since", kit.At(words, w.GetCreated()))
	if w.GetRevised() {
		facts.Mark(ui.Attention, "Changed since", "You edited it before approving it.")
	}
	return ui.Sheet(facts...)
}

var writeDetail = component.New(func(c *state.Ctx, w *skillsv1.Waiting) element.Node {
	return kit.Stack(append([]element.Node{writeFacts(link.Words(c), w)}, patches(w.GetDiff())...)...)
})

// before returns the changes an approval of the one at a place takes along: every earlier one to a skill it changes.
func before(writes []*skillsv1.Waiting, at int) []*skillsv1.Waiting {
	var along []*skillsv1.Waiting
	for _, w := range writes[:at] {
		if slices.ContainsFunc(w.GetSkills(), func(name string) bool { return slices.Contains(writes[at].GetSkills(), name) }) {
			along = append(along, w)
		}
	}
	return along
}

// decision is the answer to a change that waits.
type decision struct {
	id      string
	approve bool
}

// writeDialog shows a change whole, with every earlier one an approval applies too, and takes the answer. It goes on to the next change
// once this one is settled.
var writeDialog = component.New(func(c *state.Ctx, p dialogProps) element.Node {
	words := link.Words(c)
	tell := kit.UseTell(c)
	answer := link.Do(c, link.Act[decision]{Name: "Answer a skill change", Inline: true,
		Done: func(_ decision, out link.Outcome) { p.again(); p.shut(); tell("Skill change", out) },
		Call: func(ctx context.Context, conn link.Conn, d decision) (link.Outcome, error) {
			done, err := skillsv1connect.NewSkillsServiceClient(conn).Answer(ctx, &skillsv1.AnswerRequest{Scope: p.scope(), Id: d.id, Approve: d.approve})
			out := link.Did(kit.Plain(done.GetMessage()))
			if d.approve && strings.Contains(out.Said, "could not be applied") { // The answer has no field for it: the change was dropped.
				out.Tone = link.Warned
			}
			return out, err
		}})
	at := slices.IndexFunc(p.writes, func(w *skillsv1.Waiting) bool { return w.GetId() == p.open.name })
	if at < 0 {
		return kit.Reading("Skill change", p.shut, answered(p.shut))
	}
	w := p.writes[at]
	var body []element.Node
	about := []string{w.String()}
	if along := before(p.writes, at); len(along) > 0 {
		body = append(body, ui.Status(ui.Attention, words.N(len(along), "Approving this also applies %s earlier change to the same skill, which stands first.", "Approving this also applies %s earlier changes to the same skill, which stand first.", words.Number(len(along)))))
		for _, w := range along {
			about = append(about, w.String())
			body = append(body, kit.Section("Earlier: "+kit.Plain(w.GetSummary()), patches(w.GetDiff())...))
		}
	}
	body = append(append(body, writeFacts(words, w)), patches(w.GetDiff())...)
	// The keyboard is on the whole of it, so Enter answers nothing.
	return kit.Reading(cmp.Or(strings.Join(w.GetSkills(), ", "), "Skill change"), p.shut, component.Col(component.Props{Gap: 1, MinHeight: style.Zero, Role: "group", Label: "The change", Focusable: true, AutoFocus: true, TabIndex: -1}, shell.Judge(shell.Judged{About: strings.Join(about, "\x00"), Body: body, Grants: map[string]bool{"y": true},
		Commands: []ui.Command{ui.Do("Approve", "y", answer, decision{w.GetId(), true}), ui.Do("Reject", "n", answer, decision{w.GetId(), false}),
			ui.UseInBrowser(c, "Edit it first", "e", "skills", w.GetId())}}), ui.Outcome(answer)))
})

// answered stands in the dialog of a change that no longer waits.
var answered = component.New(func(c *state.Ctx, shut func()) element.Node {
	end := ui.Can("Close", "x", shut)
	ui.UseCommands(c, end)
	return component.Col(component.Props{Gap: 1}, ui.Status(ui.Plain, "This change no longer waits. It was answered or it ran out."), ui.Buttons(true, end))
})
