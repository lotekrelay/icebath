package safety

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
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

// pageful is how many conversations the list starts with, and how many more each step brings.
const pageful = 40

// profileLine is the key of the profile's own line. No session has it.
const profileLine = "profile"

// talk is a conversation with how its approvals stand, or the profile itself for one without a session.
type talk struct {
	session *sessionsv1.Session
	rules   *approvalsv1.ListResponse
	parent  *approvalsv1.ListResponse // How the approvals of the conversation that started a subagent stand.
}

// key names the line of a conversation.
func (t talk) key() string { return cmp.Or(t.session.GetId(), profileLine) }

// followModes follows the newest conversations with how the approvals of each stand. The record of a conversation can be behind what the
// server does, so the server is asked about each one, and again only for those it says changed.
func followModes(ctx context.Context, w *icebath.Client, emit func([]talk), opts icebath.FollowOptions, profile string, most int, subagents bool) error {
	sessions, gate := sessionsv1connect.NewSessionServiceClient(w.Conn()), approvalsv1connect.NewApprovalsServiceClient(w.Conn())
	known := map[string]*approvalsv1.ListResponse{}
	read := func() ([]talk, error) {
		listed, err := sessions.List(ctx, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Profile: profile, Limit: int32(most), IncludeChildren: subagents}})
		if err != nil {
			return nil, err
		}
		rules := func(id string) (*approvalsv1.ListResponse, error) {
			if known[id] == nil {
				now, err := gate.List(ctx, &approvalsv1.ListRequest{Profile: profile, Session: id})
				if err != nil {
					return nil, err
				}
				known[id] = now
			}
			return known[id], nil
		}
		all := make([]talk, 0, len(listed.GetSessions()))
		for _, session := range listed.GetSessions() {
			t := talk{session: session}
			if t.rules, err = rules(session.GetId()); err != nil {
				return nil, err
			}
			if session.GetRelation() == "subagent" && session.GetParentId() != "" {
				// The parent can be gone. Then nothing is said about where the mode comes from.
				t.parent, _ = rules(session.GetParentId())
			}
			all = append(all, t)
		}
		return all, nil
	}
	return w.FollowSessions(ctx, func(change *sessionsv1.WatchResponse) {
		if len(change.GetIds()) == 0 {
			clear(known)
		}
		for _, id := range change.GetIds() {
			delete(known, id)
		}
		// A subagent follows the mode of its parent, whose change names the parent alone.
		if subagents {
			clear(known)
		}
		all, err := read()
		if err == nil {
			emit(all)
		} else if ctx.Err() == nil && opts.Events != nil {
			clear(known)
			opts.Events(icebath.FollowEvent{Kind: icebath.FollowBroke, Err: err})
		}
	}, opts).Wait()
}

// changing is the choice of a mode for a conversation, or for the profile without a session.
type changing struct {
	talk talk
	now  standing
}

// modes lists the profile and its conversations with who asks before a risky command in each, and where that comes from.
var modes = component.View(func(c *state.Ctx) element.Node {
	nav, words := state.Use(c, shell.Current), link.Words(c)
	l := state.Use(c, link.Current)
	here, ongoing := state.Use(c, l.Server()), state.Use(c, l.Ongoing())
	most, setMost := state.UseState(c, pageful)
	subagents, setSubagents := state.UseState(c, false)
	choosing, choose := state.UseState[*changing](c, nil)
	profile := useStanding(c)
	now, known := profile.Value()
	talks := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func([]talk), opts icebath.FollowOptions) error {
		return followModes(ctx, w, emit, opts, here.Profile, most, subagents)
	}, here.Profile, most, subagents, now.GetEffectiveMode(), now.GetPinnedMode(), now.GetWinning(), known)

	more := ui.Can("Show older conversations", "g", func() { setMost(most + pageful) })
	kids := ui.Can("Show subagents too", "b", func() { setSubagents(!subagents) })
	if subagents {
		kids.Label = "Leave out subagents"
	}
	list := ui.Show(profile, func(now standing) element.Node {
		return ui.Show(talks, func(all []talk) element.Node {
			items := append([]talk{{rules: now.ListResponse}}, all...)
			free := 0
			for _, t := range all {
				if t.rules.GetEffectiveMode() == off {
					free++
				}
			}
			page := []ui.Command{kids}
			if len(all) >= most {
				page = append(page, more)
			}
			var summary element.Node
			if free > 0 {
				summary = ui.Status(ui.Attention, words.N(free, "The agent acts without asking you in %s conversation.", "The agent acts without asking you in %s conversations.", words.Number(free)))
			}
			return ui.Page([]element.Node{summary, ui.Buttons(false, page...)}, ui.Browse(ui.Browser[talk]{
				Label: "Conversations", Items: items, Page: page, Key: talk.key,
				Text: func(t talk) string { return t.session.GetId() + " " + t.session.GetDirectory() },
				Row: func(t talk) ui.Row {
					about := "What the others follow"
					switch {
					case t.session != nil && t.rules.GetSessionMode() != "":
						about = "Its own mode"
					case t.session != nil:
						about = "As the profile"
					}
					s, word := asksWord(t.rules, now)
					return ui.Row{State: s, Name: t.name(here.Profile), About: about, Status: word}
				},
				Commands: func(t talk) []ui.Command {
					change := ui.Can("Choose who asks", "m", func() { choose(&changing{t, now}) })
					if t.session == nil {
						return []ui.Command{change}
					}
					return []ui.Command{change, ui.Can("Go to the conversation", "o", func() { nav.Chat("", t.session.GetId()) })}
				},
				Detail: func(t talk) element.Node {
					parts := []element.Node{}
					if t.rules.GetEffectiveMode() == off {
						where := "in this conversation"
						if t.session == nil {
							where = "in this profile"
						}
						parts = append(parts, ui.Status(ui.Attention, "The agent acts without asking you "+where+"."))
					}
					if t.unsaved() {
						parts = append(parts, ui.Status(ui.Failed, fmt.Sprintf("icebath has not saved this choice. Its record of the conversation says %q, which counts again once icebath stopped. Choose it again to save it.",
							cmp.Or(now.title(t.session.GetApprovalMode()), "as the profile"))))
					}
					mode := t.rules.GetEffectiveMode()
					facts := []ui.Fact{{Label: "Who asks", Value: now.title(mode), Notes: []string{now.about(mode)}}, {Label: "Where that comes from", Value: t.source(now)}}
					if t.session != nil {
						facts = append(facts, t.facts(ongoing, words.Ago(time.Since(t.session.GetUpdated().AsTime())))...)
					}
					return detail(append(parts, ui.Sheet(facts...))...)
				},
			}))
		})
	})
	var dialog element.Node
	if choosing != nil {
		dialog = chooseMode(chooseProps{*choosing, func() { choose(nil) }, func() { profile.Reload(); talks.Reload() }})
	}
	return element.Fragment(list, dialog)
})

// asksWord says in a word whether the agent asks.
func asksWord(rules *approvalsv1.ListResponse, now standing) (ui.State, string) {
	if rules.GetEffectiveMode() == off {
		return ui.Attention, "acts unasked"
	}
	return ui.Good, "asks: " + now.title(rules.GetEffectiveMode())
}

func (t talk) name(profile string) string {
	if t.session == nil {
		return "Profile " + profile
	}
	return plain(cmp.Or(t.session.GetTitle(), t.session.GetPreview(), "A conversation without a title"))
}

// source says where the mode of a line comes from: the server's own words wherever it gives them.
func (t talk) source(now standing) string {
	own, pin := t.rules.GetSessionMode(), t.rules.GetPinnedMode()
	switch {
	case t.rules.GetLaunched():
		return t.rules.GetWinning()
	case pin != "" && t.rules.GetEffectiveMode() == pin && own != pin:
		return cmp.Or(t.rules.GetWinning(), "The administrator set it.")
	case t.session == nil:
		word := "The default."
		if now.mode.GetChanged() {
			word = "Chosen for this profile."
		}
		return cmp.Or(t.rules.GetWinning(), word)
	case own == "":
		return joined("It follows the profile.", now.GetWinning())
	case t.parent.GetEffectiveMode() == own:
		return "The same as the conversation that started it."
	}
	return "Chosen for this conversation."
}

// unsaved reports whether the record of a conversation says something else than the server does, so the mode would be lost as icebath stops.
// A subagent follows its parent, which its record does not say.
func (t talk) unsaved() bool {
	return t.session != nil && !t.rules.GetLaunched() && t.rules.GetPinnedMode() == "" && t.session.GetRelation() != "subagent" && t.session.GetApprovalMode() != t.rules.GetSessionMode()
}

func (t talk) facts(ongoing []*agentv1.LiveSession, ago string) []ui.Fact {
	facts := []ui.Fact{{Label: "Changed", Value: ago}}
	if t.session.GetDirectory() != "" {
		facts = append(facts, ui.Fact{Label: "Folder", Value: plain(t.session.GetDirectory())})
	}
	at := slices.IndexFunc(ongoing, func(s *agentv1.LiveSession) bool { return s.GetSessionId() == t.session.GetId() })
	switch {
	case at < 0:
	case ongoing[at].GetWaiting():
		facts = append(facts, ui.Fact{Label: "Now", Value: "Waits for you", State: ui.Attention})
	case ongoing[at].GetBusy():
		facts = append(facts, ui.Fact{Label: "Now", Value: plain(cmp.Or(ongoing[at].GetActivity(), "Works")), State: ui.Working})
	}
	return facts
}

type chooseProps struct {
	changing
	close func()
	done  func()
}

// byDefault takes the profile back to the default mode, as the approvals service names it.
const byDefault = "default"

// chooseMode offers the modes with what the server says each does. A mode that asks less than the one now is confirmed with those words.
var chooseMode = component.New(func(c *state.Ctx, p chooseProps) element.Node {
	l := state.Use(c, link.Current)
	id := p.talk.session.GetId()
	name, title := "this profile", "Who asks in this profile"
	follow := "Every conversation that has no mode of its own follows it."
	if id != "" {
		name, title, follow = "this conversation", "Who asks in this conversation", "Its subagents run under the same mode."
	}
	options := p.options()
	change := link.Do(c, link.Act[string]{Name: "Change who asks", Inline: true,
		Ask: func(mode string) *link.Question {
			next := p.becomes(mode)
			if p.now.lax(next) <= p.now.lax(p.talk.rules.GetEffectiveMode()) {
				return nil
			}
			q := link.Question{Title: "Let the agent ask you less in " + name + "?", Text: lined(p.now.title(next)+": "+p.now.about(next), follow), Yes: "Ask less", Danger: true}
			if id == "" && p.now.mode.GetConsent() != "" {
				q.Text = lined(q.Text, p.now.mode.GetConsent())
			}
			if next == off {
				q.Title, q.Yes = "Let the agent act without asking you in "+name+"?", "Turn approvals off"
			}
			return &q
		},
		Call: func(ctx context.Context, conn link.Conn, mode string) (link.Outcome, error) {
			gate := approvalsv1connect.NewApprovalsServiceClient(conn)
			if id == "" {
				done, err := gate.Mode(ctx, &approvalsv1.ModeRequest{Mode: mode})
				return link.Did(done.GetNote()), err
			}
			done, err := gate.Skip(ctx, &approvalsv1.SkipRequest{Session: id, Mode: mode})
			return link.Did(done.GetNote()), err
		},
		Done: func(_ string, out link.Outcome) {
			l.Tell(link.Notice{ID: "approval-mode", Tone: out.Tone, Title: "Who asks", Body: out.Text()})
			p.done()
			p.close()
		}})
	if len(options) == 0 {
		return window(title, 72, p.close, ui.Status(ui.Attention, p.talk.rules.GetWinning()))
	}
	start := p.talk.rules.GetSessionMode()
	if id == "" {
		start = p.talk.rules.GetEffectiveMode()
	}
	return sheet(title, "Use this", false, start, change.Submit, p.close, func(mode state.Binding[string]) []element.Node {
		return []element.Node{ui.Quiet(joined(follow, p.talk.rules.GetWinning()), ui.Prose),
			component.RadioGroup(component.RadioGroupProps[string]{Field: component.Field[string]{Label: "Before a risky command", AutoFocus: true, Value: mode}, Choices: component.Choices[string]{Options: options}})}
	})
})

// options are the modes that can be chosen. One the server leaves out asks less than the administrator allows: it is listed as that, and
// the server says no to it.
func (p changing) options() []component.Choice[string] {
	var all []component.Choice[string]
	if p.talk.session == nil {
		for _, o := range p.now.mode.GetOptions() {
			all = append(all, option(o.GetValue(), o.GetTitle(), sentence(o.GetDescription()), o.GetValue()))
		}
		if p.now.mode.GetChanged() {
			all = append(all, option(byDefault, "The default", "Now "+p.now.mode.GetDefaultShown()+".", byDefault))
		}
		return all
	}
	if p.talk.rules.GetLaunched() {
		return nil
	}
	offered := map[string]bool{}
	for _, o := range p.talk.rules.GetSessionChoices() {
		offered[o.GetValue()] = true
		all = append(all, option("mode-"+o.GetValue(), o.GetTitle(), sentence(o.GetAbout()), o.GetValue()))
	}
	for _, o := range p.now.mode.GetOptions() {
		if !offered[o.GetValue()] {
			all = append(all, option("mode-"+o.GetValue(), o.GetTitle(), "Asks less than the administrator allows. "+sentence(o.GetDescription()), o.GetValue()))
		}
	}
	return all
}

// becomes returns the mode in force once mode is chosen.
func (p changing) becomes(mode string) string {
	switch mode {
	case "":
		return p.now.GetEffectiveMode()
	case byDefault:
		value, _ := icebath.DecodeValue(p.now.mode.GetDefaultValue())
		return fmt.Sprint(value)
	}
	return mode
}
