package safety

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// approvals is the page of what the agent may do: what waits for a decision, who asks before a risky command, the rules that decide
// without asking, and what was decided.
var approvals = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "waiting")
	trying, try := state.UseState(c, trial{})
	shell.UseVisit(c, v, func(v shell.Visit) {
		word, rest, _ := strings.Cut(strings.TrimSpace(v.Argument), " ")
		switch {
		case asked(v):
			show(settings)
		case word == "test":
			show("rules")
			try(trial{open: true, command: rest})
		case slices.Contains([]string{"list", "kinds", "suggest", "allow", "remove", "allowlist"}, word):
			show("rules")
		case word == "mode" || v.Target == "yolo":
			show("modes")
		default:
			show("waiting")
		}
	})
	return frame(ui.Parts("Approvals", state.Bind(at, show),
		ui.Part{ID: "waiting", Label: "Waiting for you", Content: waiting(func() { show("modes") })},
		ui.Part{ID: "modes", Label: "Who asks", Content: modes()},
		ui.Part{ID: "rules", Label: "Rules", Content: rules(rulesProps{trying, try})},
		ui.Part{ID: "record", Label: "Record", Content: record()},
		settingsPart("approvals", v)))
})

// asks is one request with the conversation it comes from.
type asks struct {
	link.Request
	title string // What the conversation is called, empty while it is not known.
	other string // The profile it is in, when that is not the window's.
}

// titled returns what conversations are called that the server does not run for the window's profile, by their IDs. of names each as
// "profile/session", one per line. One that cannot be read keeps no name, and its request shows all the same.
func titled(c *state.Ctx, of string) map[string]string {
	named := link.Load(c, func(ctx context.Context, conn link.Conn) (map[string]string, error) {
		all := map[string]string{}
		for _, one := range strings.Fields(of) {
			profile, id, _ := strings.Cut(one, "/")
			got, err := sessionsv1connect.NewSessionServiceClient(conn).List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Profile: profile, Search: id, Limit: 1, IncludeChildren: true, IncludeEmpty: true}})
			if err == nil && len(got.GetSessions()) > 0 {
				all[id] = cmp.Or(got.GetSessions()[0].GetTitle(), got.GetSessions()[0].GetPreview())
			}
		}
		return all, nil
	}, of)
	all, _ := named.Value()
	return all
}

// waiting lists what waits for a decision, in every conversation. Nothing can be answered from the list itself: an answer is given in the
// window's own dialog, which shows all of what is allowed first.
var waiting = component.New(func(c *state.Ctx, modes func()) element.Node {
	l, nav, words := state.Use(c, link.Current), state.Use(c, shell.Current), link.Words(c)
	server, ongoing := state.Use(c, l.Server()), state.Use(c, l.Ongoing())
	waits := state.Use(c, l.Waiting())
	var items []asks
	var elsewhere []string
	for _, r := range waits {
		a := asks{Request: r}
		if r.Profile != "" && r.Profile != server.Profile {
			a.other = r.Profile
		}
		if at := slices.IndexFunc(ongoing, func(s *agentv1.LiveSession) bool { return s.GetSessionId() == r.Session }); at >= 0 {
			a.title = cmp.Or(ongoing[at].GetTitle(), ongoing[at].GetGoal(), ongoing[at].GetPreview())
		} else if one := cmp.Or(r.Profile, server.Profile) + "/" + r.Session; r.Session != "" && !slices.Contains(elsewhere, one) {
			elsewhere = append(elsewhere, one)
		}
		items = append(items, a)
	}
	slices.Sort(elsewhere)
	names := titled(c, strings.Join(elsewhere, "\n"))
	for i := range items {
		items[i].title = cmp.Or(items[i].title, names[items[i].Session])
	}
	// Those of other profiles stand under a heading that says whose they are, after the window's own.
	slices.SortStableFunc(items, func(a, b asks) int { return cmp.Compare(a.other, b.other) })
	var group func(asks) string
	if len(items) > 0 && items[len(items)-1].other != "" {
		group = func(a asks) string { return "In the profile " + cmp.Or(a.other, server.Profile) }
	}
	var old element.Node
	if !server.Connected {
		old = ui.Status(ui.Failed, joined("The server does not answer, so more can wait than shows here.", server.Trouble))
	}
	if old != nil && len(items) == 0 {
		return ui.Page(nil, ui.Status(ui.Failed, joined("The server does not answer, so it is not known what waits for you.", server.Trouble)))
	}
	return ui.Page(nil, old, ui.Browse(ui.Browser[asks]{
		Label: "Requests", Items: items, Group: group, Key: func(a asks) string { return a.Key },
		Row: func(a asks) ui.Row {
			return ui.Row{State: ui.Attention, Name: a.line(), About: a.from(), Status: a.left(words.Span)}
		},
		Commands: func(a asks) []ui.Command {
			all := []ui.Command{ui.Can("Answer", "a", func() { nav.Requests(a.Key) })}
			if a.Session != "" {
				all = append(all, ui.Can("Go to the conversation", "o", func() { nav.Chat(a.Profile, a.Session) }))
			}
			return all
		},
		Detail: func(a asks) element.Node {
			facts := []ui.Fact{{Label: "Comes from", Value: cmp.Or(a.from(), "Outside a conversation")}, {Label: "In the profile", Value: cmp.Or(a.Profile, server.Profile)}}
			if a.other != "" {
				facts[1].State, facts[1].Notes = ui.Attention, []string{"This window works in the profile " + server.Profile + "."}
			}
			if left := a.left(words.Span); left != "" {
				facts = append(facts, ui.Fact{Label: "Waits", Value: left})
			}
			if a.Approval.GetReason() != "" {
				facts = append(facts, ui.Fact{Label: "Asks because", Value: plain(a.Approval.GetReason())})
			}
			if n := len(a.Approval.GetEdits()); n > 0 {
				facts = append(facts, ui.Fact{Label: "Changes", Value: words.N(n, "%s file", "%s files", words.Number(n))})
			}
			var command element.Node
			if a.Approval.GetCommand() != "" {
				command = code(a.Approval.GetCommand())
			}
			return detail(ui.Sheet(facts...), command, ui.Quiet("Answer opens the request with everything it is about. It is answered there.", ui.Prose))
		},
		Empty: vacant("Nothing waits for you", "What the agent needs your word for shows here and in its conversation.", ui.Can("See who asks", "w", modes)),
	}))
})

// line is what a request asks, on one line.
func (a asks) line() string {
	text := ""
	switch {
	case a.Approval != nil:
		text = cmp.Or(a.Approval.GetTitle(), a.Approval.GetCommand(), a.Approval.GetReason())
	case a.Questions != nil:
		if all := a.Questions.GetQuestions(); len(all) > 0 {
			text = all[0].GetText()
		}
	case a.Account != nil:
		text = a.Account.GetWords()
	case a.Sudo != nil:
		text = "Password for sudo: " + a.Sudo.GetCommand()
	case a.Secret != nil:
		text = a.Secret.GetSkill() + " needs " + a.Secret.GetVariable()
	case a.Code != nil:
		text = "One-time code from " + a.Code.GetSite()
	case a.Connection != nil:
		text = "Connect for the agent"
	case a.Device != nil:
		text = "Use this computer: " + a.Device.Summary
	}
	return plain(strings.Join(strings.Fields(text), " "))
}

// from names the conversation a request comes from.
func (a asks) from() string {
	if a.Session == "" {
		return ""
	}
	return plain(cmp.Or(a.title, "A conversation without a title"))
}

// left says until when a request waits.
func (a asks) left(span func(time.Duration) string) string {
	if a.Deadline.IsZero() {
		return ""
	}
	return fmt.Sprintf("%s more", span(max(time.Until(a.Deadline), 0).Round(time.Second)))
}
