package views

import (
	"cmp"
	"context"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	skillsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// skillsWaitingTab lists the skill changes that wait for the user's approval, each with the change it makes, and approves, rejects
// and revises them.
var skillsWaitingTab = m.Component(func(c *m.Ctx, f skillsFrame) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	waiting := f.waiting.Value
	writes := waiting.GetWrites()
	reload := func() {
		f.waiting.Reload()
		f.listed.Reload()
	}
	answer := func(ctx context.Context, conn core.Conn, id string, approve bool) (string, error) {
		said, err := skillsv1connect.NewSkillsServiceClient(conn).Answer(ctx, &skillsv1.AnswerRequest{Scope: f.scope, Id: id, Approve: approve,
			RequestId: uuid.NewString()})
		return said.GetMessage(), err
	}
	every := func(approve bool) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			var said []string
			for _, write := range writes {
				text, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) {
					return answer(ctx, conn, write.GetId(), approve)
				})
				switch {
				case core.Code(err) == connect.CodeNotFound:
				case err != nil:
					reload()
					return err
				default:
					said = append(said, text)
				}
			}
			reload()
			skillsTell(app, core.ToneGood, strings.Join(said, " "))
			return nil
		}
	}
	approval := func() { nav.Setting("skills.write_approval") }

	page := f.page
	page.Busy = run.Busy || f.waiting.Loading && f.waiting.Ready
	if f.waiting.Ready {
		page.Note = w.T("Skill changes apply without asking")
		if waiting.GetApproval() {
			page.Note = w.T("Skill changes wait for your approval")
		}
	}
	page.Actions = []kit.Action{
		{Key: "A", Title: w.T("approve all"), Off: off(len(writes) == 0, w.T("No change is waiting.")), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Approve every waiting change?"), Action: w.T("Approve all"), Close: close,
					About: w.N(len(writes), "The change is applied to its skill.", "The %d changes are applied to their skills, oldest first.", len(writes)),
					Run:   every(true)})
			})
		}},
		{Key: "D", Title: w.T("reject all"), Off: off(len(writes) == 0, w.T("No change is waiting.")), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Reject every waiting change?"), Danger: true, Action: w.T("Reject all"), Close: close,
					About: w.T("The changes are dropped, and no skill file is written."), Run: every(false)})
			})
		}},
		{Key: "a", Title: w.T("approval setting"), Run: approval},
		{Key: "R", Title: w.T("refresh"), Run: reload},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("skills") }},
	}
	empty := kit.EmptyProps{Loading: !f.waiting.Ready && f.waiting.Problem == "", Problem: f.waiting.Problem, Title: w.T("No skill change is waiting"),
		About: w.T("When the agent changes a skill where nobody can approve the change at once, such as in a scheduled job, the change waits here for you.")}
	if f.waiting.Ready && !waiting.GetApproval() {
		empty.About = w.T("The agent changes skills without asking right now. Turn approval on to review each change before it is written.")
		empty.Action = &kit.Action{Title: w.T("Ask before skill changes"), Run: approval}
	}
	return kit.Browse(kit.BrowseProps[*skillsv1.Waiting]{
		Page: page, ID: "skills-waiting", Items: writes, Choose: f.choose, Empty: empty,
		Row: func(write *skillsv1.Waiting) kit.Row {
			return kit.Row{Key: write.GetId(), Title: kit.OneLine(cmp.Or(write.GetSummary(), write.GetAction())), Note: w.List(write.GetSkills()...),
				Badge: kit.Since(w, skillsAt(write.GetCreated())), Tone: core.ToneWarn,
				Find: strings.Join([]string{write.GetId(), write.GetAction(), write.GetSource(), write.GetReason()}, " ")}
		},
		Detail: func(write *skillsv1.Waiting) m.Node {
			var change m.Node
			if strings.TrimSpace(write.GetDiff()) != "" {
				change = m.DiffView(m.DiffViewProps{Unified: write.GetDiff(), WordDiff: true, Style: m.NewStyle().WPct(100)})
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(write.GetSummary(), write.GetAction())), write.GetReason()),
				kit.Facts([]kit.Fact{
					{Name: w.As("noun", "Change"), Value: write.GetId(), Code: true},
					{Name: w.T("Kind"), Value: write.GetAction()},
					{Name: w.T("Skills"), Value: w.List(write.GetSkills()...)},
					{Name: w.As("sender", "From"), Value: skillsOrigin(w, write.GetOrigin())},
					{Name: w.T("Where"), Value: write.GetSource()},
					{Name: w.T("Session"), Value: write.GetSession(), Code: true},
					{Name: w.T("Waiting since"), Value: skillsWhen(w, write.GetCreated())},
					{Name: w.T("Edited by you"), Value: skillsYes(w, write.GetRevised()), Tone: core.ToneWarn},
				}),
				kit.Part(th, w.T("The change"), change),
			)
		},
		Actions: func(write *skillsv1.Waiting) []kit.Action {
			id := write.GetId()
			acts := []kit.Action{
				{Key: "enter", Title: w.T("approve"), Main: true, Run: func() {
					run.Do(w.T("Skills"), func(ctx context.Context, conn core.Conn) error {
						said, err := answer(ctx, conn, id, true)
						if err == nil {
							skillsTell(app, core.ToneGood, said)
						}
						return err
					}, reload)
				}},
				{Key: "d", Title: w.T("reject"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Reject this change?"), Detail: kit.OneLine(write.GetSummary()), Danger: true,
							Action: w.T("Reject"), Close: close, About: w.T("The change is dropped, and no skill file is written."),
							Run: func(ctx context.Context) error {
								said, err := core.Call(app, func(_ context.Context, conn core.Conn) (string, error) { return answer(ctx, conn, id, false) })
								if err == nil {
									skillsTell(app, core.ToneGood, said)
									reload()
								}
								return err
							}})
					})
				}},
				{Key: "e", Title: w.T("revise"), Run: func() { skillsRevise(app, nav, w, f, write, reload) }},
			}
			if session := write.GetSession(); session != "" {
				acts = append(acts, kit.Action{Key: "o", Title: w.T("open session"), Run: func() { nav.Session(session) }})
			}
			return append(acts, kit.Action{Key: "c", Title: w.T("copy ID"), Run: func() {
				clip.Copy(id)
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Skills"), Text: w.T("Copied %s.", id), Key: "skills-copy"})
			}})
		},
	})
})

// skillsOrigin words which part of icebath asked for a skill change.
func skillsOrigin(w *lang.Language, origin string) string {
	switch origin {
	case "foreground":
		return w.T("The agent")
	case "background_review":
		return w.T("A review in the background")
	case "curator":
		return w.T("The curator")
	}
	return origin
}

// skillsRevise lets the user edit the skill operations a waiting change makes, before it is approved.
func skillsRevise(app *core.App, nav kit.Nav, w *lang.Language, f skillsFrame, write *skillsv1.Waiting, done func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Revise the change"), Action: w.T("Save"), Close: close,
			About:  w.T("The change is this list of skill operations, written in JSON. Edit it here, then approve the change."),
			Fields: []kit.Field{{Key: "operations", Label: w.T("Operations"), Kind: kit.FieldLong, Value: write.GetOperations(), Needed: true}},
			Submit: func(ctx context.Context, values map[string]string) error {
				_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*skillsv1.ReviseResponse, error) {
					return skillsv1connect.NewSkillsServiceClient(conn).Revise(ctx, &skillsv1.ReviseRequest{Scope: f.scope, Id: write.GetId(),
						Operations: values["operations"]})
				})
				if err == nil {
					skillsTell(app, core.ToneGood, w.T("Saved your revision. The change shows it now."))
					done()
				}
				return err
			}})
	})
}
