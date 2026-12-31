package safety

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The words of the notes the approval gate writes into the result of a command. The transcript is where the server keeps what was decided.
const (
	noteAllowed = `"required approval"`
	noteRefused = `"has NOT consented"`
)

// recent is how many decisions the record starts with, and how many more each step brings. around is how far before a result the message
// is looked for that asked for it, since one message can ask for several at once.
const (
	recent = 25
	around = 40
)

// decision is an answer to a request, as the transcript of its conversation holds it.
type decision struct {
	allowed bool
	hit     *sessionsv1.Hit
	asked   string // The command, or the arguments of a tool that runs none.
	note    string // What the server wrote about it.
}

type decisions struct {
	all  []decision
	more bool // There are older ones.
}

// readDecisions finds the newest decisions in the conversations of the profile, with what each was about.
func readDecisions(ctx context.Context, conn link.Conn, most int) (decisions, error) {
	sessions := sessionsv1connect.NewSessionServiceClient(conn)
	var found decisions
	for _, kind := range []struct {
		words   string
		allowed bool
	}{{noteAllowed, true}, {noteRefused, false}} {
		hits, err := sessions.Search(ctx, &sessionsv1.SearchRequest{Query: kind.words, Roles: []string{"tool"}, Sort: "newest", Limit: int32(most)})
		if err != nil {
			return decisions{}, err
		}
		found.more = found.more || len(hits.GetHits()) >= most
		for _, hit := range hits.GetHits() {
			found.all = append(found.all, decision{allowed: kind.allowed, hit: hit})
		}
	}
	slices.SortStableFunc(found.all, func(a, b decision) int { return b.hit.GetTime().AsTime().Compare(a.hit.GetTime().AsTime()) })
	found.all = found.all[:min(len(found.all), most)]
	for i := range found.all {
		d := &found.all[i]
		// What was asked for stands in the message before its result.
		page, err := sessions.Page(ctx, &sessionsv1.PageRequest{Id: d.hit.GetSessionId(), View: "all", After: max(0, d.hit.GetId()-around), Limit: new(int32(around))})
		if err != nil {
			return decisions{}, err
		}
		d.fill(page.GetMessages())
	}
	return found, nil
}

// fill takes what was asked for and what the server noted from the messages around a decision.
func (d *decision) fill(messages []*sessionsv1.Message) {
	d.note = strings.NewReplacer(">>>", "", "<<<", "").Replace(d.hit.GetSnippet())
	at := slices.IndexFunc(messages, func(m *sessionsv1.Message) bool { return m.GetId() == d.hit.GetId() })
	if at < 0 {
		return
	}
	result := messages[at]
	var wrote struct{ Approval, Error string }
	if json.Unmarshal([]byte(result.GetText()), &wrote) == nil {
		d.note = cmp.Or(wrote.Approval, wrote.Error, d.note)
	}
	for _, message := range messages {
		for _, call := range message.GetToolCalls() {
			if call.GetId() == result.GetToolCallId() || call.GetUid() != "" && call.GetUid() == result.GetToolCallUid() {
				d.asked = cmp.Or(call.GetShown(), call.GetArguments())
				var run struct{ Command string }
				if json.Unmarshal([]byte(d.asked), &run) == nil {
					d.asked = cmp.Or(run.Command, d.asked)
				}
			}
		}
	}
}

// record lists what was decided about risky commands, the newest first.
var record = component.View(func(c *state.Ctx) element.Node {
	nav, words := state.Use(c, shell.Current), link.Words(c)
	most, setMost := state.UseState(c, recent)
	decided := link.Load(c, func(ctx context.Context, conn link.Conn) (decisions, error) { return readDecisions(ctx, conn, most) }, most).On(c, link.TopicSessions)
	return ui.Show(decided, func(found decisions) element.Node {
		var page []ui.Command
		if found.more {
			page = append(page, ui.Can("Show older decisions", "g", func() { setMost(most + recent) }))
		}
		return ui.Page(bar(page...), ui.Browse(ui.Browser[decision]{
			Label: "Decisions", Items: found.all, Page: page, Key: func(d decision) string { return d.hit.GetSessionId() + "/" + words.Number(d.hit.GetId()) },
			Text: func(d decision) string { return d.note + " " + d.hit.GetTitle() },
			Row: func(d decision) ui.Row {
				row := ui.Row{State: ui.Good, Name: line(cmp.Or(d.asked, d.hit.GetToolTitle(), d.hit.GetToolName())), About: "Allowed", Status: words.Ago(time.Since(d.hit.GetTime().AsTime()))}
				if !d.allowed {
					row.State, row.About = ui.Failed, "Refused"
				}
				return row
			},
			Commands: func(d decision) []ui.Command {
				return []ui.Command{ui.Can("Go to the conversation", "o", func() { nav.Chat("", d.hit.GetSessionId()) })}
			},
			Detail: func(d decision) element.Node {
				verdict := ui.Status(ui.Good, "Allowed")
				if !d.allowed {
					verdict = ui.Status(ui.Failed, "Refused")
				}
				var what element.Node
				if d.asked != "" {
					what = code(d.asked)
				}
				return detail(verdict, what, component.Text(plain(d.note), ui.Prose), ui.Sheet(
					ui.Fact{Label: "When", Value: words.When(d.hit.GetTime().AsTime().Local())}, ui.Fact{Label: "Tool", Value: cmp.Or(d.hit.GetToolTitle(), d.hit.GetToolName())},
					ui.Fact{Label: "Conversation", Value: plain(cmp.Or(d.hit.GetTitle(), "A conversation without a title"))}))
			},
			Empty: vacant("Nothing was decided yet", "Once the agent asked for your word, what was answered is listed here.", ui.Can("Read it again", "r", decided.Reload)),
		}))
	})
})

// line writes text of the agent on one line.
func line(text string) string { return plain(strings.Join(strings.Fields(text), " ")) }
