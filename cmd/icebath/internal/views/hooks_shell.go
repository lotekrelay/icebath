package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	hooksv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/hooks/v1/hooksv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// hooksShell draws the shell hooks tab: every shell hook by the event it runs on, with its approval and its last runs, and what a
// user does with each.
var hooksShell = m.Component(func(c *m.Ctx, p hooksTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	list := p.held.list
	// chose shows a hook the form just added or changed, by its key.
	chose := func(key string) { p.move(hooksTabShell, key) }
	add := func() { hooksHookForm(nav, w, app, p.profile, list, nil, "", chose) }
	return kit.Browse(kit.BrowseProps[*hooksv1.Hook]{
		Page:   hooksFrame(w, p, run.Busy, append([]kit.Action{{Key: "n", Title: w.T("add"), Run: add}}, hooksCommon(w, nav, app, p)...)),
		ID:     "hooks-shell",
		Items:  list.GetHooks(),
		Choose: p.item,
		Empty: kit.EmptyProps{Loading: !p.ready, Problem: off(list == nil, p.held.gone), Title: w.T("No shell hooks"),
			About:  w.T("A shell hook runs a command when the agent does something, such as before it calls a tool, and can stop it."),
			Action: &kit.Action{Title: w.T("Add a hook"), Run: add}},
		Row: func(hook *hooksv1.Hook) kit.Row {
			// The badge says the approval, so the note says which tools the hook runs for, or why it cannot run.
			note := ""
			if hook.GetTool() {
				note = hook.GetMatcherWords()
			}
			if !hook.GetRunnable() {
				note = kit.OneLine(hook.GetUnrunnable())
			}
			return kit.Row{Key: hook.GetEvent() + "\x00" + hook.GetCommand(), Title: kit.OneLine(hook.GetCommand()), Note: note,
				Badge: hooksApprovalBadge(w, hook.GetApproval()), Tone: hooksApprovalTone(hook.GetApproval(), hook.GetFailing() || !hook.GetRunnable()),
				Group: hooksEventTitle(list, hook.GetEvent()), Dim: !hook.GetRuns(), Find: hook.GetEvent() + " " + hook.GetMatcher()}
		},
		Detail: func(hook *hooksv1.Hook) m.Node { return hooksHookDetail(th, w, list, hook) },
		Actions: func(hook *hooksv1.Hook) []kit.Action {
			event, command := hook.GetEvent(), hook.GetCommand()
			waits := hook.GetPending() || hook.GetApproval() == hooksv1.Approval_APPROVAL_CHANGED
			allow := func() {
				hooksChange(run, app, w, func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.ChangeResponse, error) {
					return service.Allow(ctx, &hooksv1.AllowRequest{Profile: p.profile, Event: event, Command: command})
				})
			}
			revoke := func(every bool) {
				on := event
				if every {
					on = ""
				}
				hooksChange(run, app, w, func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.ChangeResponse, error) {
					return service.Revoke(ctx, &hooksv1.RevokeRequest{Profile: p.profile, Event: on, Command: command})
				})
			}
			test := func(tool, payload string) {
				hooksTest(nav, w, hooksTestProps{title: w.T("Testing a hook on %s", hooksEventTitle(list, event)),
					run: func(ctx context.Context, service hooksv1connect.HooksServiceClient) (*hooksv1.TestResponse, error) {
						return service.Test(ctx, &hooksv1.TestRequest{Profile: p.profile, Event: event, Command: command, Tool: tool, Payload: payload,
							RequestId: uuid.NewString()})
					}})
			}
			approval := kit.Action{Key: "a", Title: w.T("approve"), Run: allow}
			if hook.GetAllowed() && !waits {
				approval = kit.Action{Key: "a", Title: w.T("take back approval"), Run: func() { revoke(false) }}
			}
			// Enter runs the main action: approving a hook that waits, and testing it otherwise.
			approval.Main = waits
			return []kit.Action{
				approval,
				{Key: "t", Title: w.T("test"), Main: !waits, Run: func() { test("", "") }},
				{Title: w.T("test with a sample"), Quiet: true, Run: func() { hooksSample(nav, w, hook.GetTool(), test) }},
				{Key: "v", Title: w.T("check"), Quiet: true, Run: func() { hooksCheck(nav, w, list, p.profile, event, command) }},
				{Key: "e", Title: w.T("edit"), Run: func() { hooksHookForm(nav, w, app, p.profile, list, hook, "", chose) }},
				{Key: "f", Title: w.T("tools"), Quiet: !hook.GetTool(), Off: off(!hook.GetTool(), w.T("Its event does not fire for each tool call.")), Run: func() {
					nav.Ask(func(close func()) m.Node {
						return hooksMatcher(hooksMatcherProps{Profile: p.profile, Event: event, Matcher: hook.GetMatcher(), Close: close,
							Title: w.T("Tools for this hook"),
							Save: func(ctx context.Context, matcher string) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.ChangeResponse, error) {
									return hooksService(conn).Edit(ctx, &hooksv1.EditRequest{Profile: p.profile, Event: event, Command: command,
										Fields: []string{"matcher"}, Matcher: matcher, RequestId: uuid.NewString()})
								})
								if err == nil {
									hooksChanged(app, w, answer)
								}
								return err
							}})
					})
				}},
				{Key: "c", Title: w.T("copy"), Quiet: true, Run: func() { mcpCopy(app, clip, command, w.T("Copied hook command to clipboard.")) }},
				{Title: w.T("take back on every event"), Quiet: true, Off: off(!hook.GetAllowed(), w.T("It is not approved.")), Run: func() { revoke(true) }},
				{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the hook?"), Detail: kit.OneLine(command), Danger: true, Action: w.T("Remove"),
							About: w.T("The hook and its approval are removed. The script it runs stays where it is."), Close: close,
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.ChangeResponse, error) {
									return hooksService(conn).Remove(ctx, &hooksv1.RemoveRequest{Profile: p.profile, Event: event, Command: command,
										RequestId: uuid.NewString()})
								})
								if err == nil {
									hooksChanged(app, w, answer)
								}
								return err
							}})
					})
				}},
			}
		},
	})
})

// hooksHookDetail draws one shell hook in full: the event it runs on, the tools it runs for, its approval, its script and its last
// runs.
func hooksHookDetail(th m.Theme, w *lang.Language, list *hooksv1.ListResponse, hook *hooksv1.Hook) m.Node {
	point := hooksPoint(list, hook.GetEvent())
	changed := ""
	if hook.GetChanged() {
		changed = w.T("The script changed after it was approved, and it still runs. Review the change, then approve it again.")
		if was, now := mcpWhen(hook.GetChangedWas()), mcpWhen(hook.GetChangedNow()); !was.IsZero() && !now.IsZero() {
			changed = w.T("The script changed after it was approved. Its file time was %s then and is %s now. It still runs. Review the "+
				"change, then approve it again.", w.When(was), w.When(now))
		}
	}
	approved := ""
	if at := mcpWhen(hook.GetApprovedAt()); !at.IsZero() {
		approved = w.When(at)
	}
	state := hook.GetState()
	if hook.GetPending() {
		state = w.T("%s. It does not run until you approve it.", state)
	}
	facts := []kit.Fact{
		{Name: w.T("Event"), Value: hooksEventTitle(list, hook.GetEvent()) + "  " + hook.GetEvent()},
		{Name: w.T("Runs for"), Value: hook.GetMatcherWords()},
		{Name: w.T("Tool pattern"), Value: hook.GetMatcher(), Code: true},
		{Name: w.T("Times out after"), Value: kit.Took(time.Duration(hook.GetTimeout()) * time.Second)},
		{Name: w.T("When it fails"), Value: hooksFailWords(w, hook.GetFailClosed(), hook.GetBlocking())},
		{Name: w.T("Approval"), Value: state, Tone: hooksApprovalTone(hook.GetApproval(), false)},
		{Name: w.T("Approved"), Value: approved},
		{Name: w.T("Changed"), Value: changed, Tone: core.ToneWarn},
		{Name: w.T("Cannot run"), Value: hook.GetUnrunnable(), Tone: core.ToneError},
		{Name: w.T("Never runs"), Value: off(hook.GetUnfired(), w.T("Nothing in this build fires its event. Edit the hook to move it to another event.")),
			Tone: core.ToneWarn},
	}
	facts = append(facts, hooksLastFacts(w, hook.GetLast())...)
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.OneLine(hook.GetCommand()), point.GetAbout()),
		kit.Facts(facts),
		kit.Part(th, w.T("Command"), kit.Block(th, hook.GetCommand())),
	)
}

// hooksFailWords says what happens when a hook fails or runs out of time.
func hooksFailWords(w *lang.Language, failClosed, blocking bool) string {
	switch {
	case failClosed && blocking:
		return w.T("It blocks what it guards.")
	case blocking:
		return w.T("It does not block anything.")
	}
	return ""
}

// hooksHookForm asks for a shell hook and adds it, or changes hook when hook is given and moves it to another event with its
// approval when the user picks another event. For a new hook, event is the event the form preselects. chose hears the added or
// changed hook by its key, so the list shows it, and may be nil.
func hooksHookForm(nav kit.Nav, w *lang.Language, app *core.App, profile string, list *hooksv1.ListResponse, hook *hooksv1.Hook, event string,
	chose func(key string)) {
	editing := hook != nil
	if editing {
		event = hook.GetEvent()
	}
	if event == "" && len(list.GetEvents()) > 0 {
		event = list.GetEvents()[0]
	}
	fields := []kit.Field{
		{Key: "event", Label: w.T("Event"), Kind: kit.FieldChoice, Value: event, Options: hooksEventOptions(w, list),
			Help: off(editing, w.T("A hook moved to another event keeps its approval."))},
		{Key: "command", Label: w.T("Command"), Hint: "~/hooks/check.sh", Value: hook.GetCommand(), Needed: true,
			Help: w.T("Runs on the host and reads the event as JSON on its input.")},
		{Key: "tools", Label: w.T("Tools it runs for"), Hint: "*", Value: hook.GetMatcher(),
			Help: w.T("For events that fire per tool call: tool names joined by |, or * for every tool.")},
		{Key: "timeout", Label: w.T("Seconds it may take"), Hint: "60", Value: hooksSeconds(hook.GetTimeout())},
		{Key: "block", Label: w.T("Block what it guards when it fails or runs out of time"), Kind: kit.FieldToggle,
			Value: mcpBool(hook.GetFailClosed())},
	}
	if !editing {
		fields = append(fields, kit.Field{Key: "allow", Label: w.T("Approve it to run now"), Kind: kit.FieldToggle, Value: "false"})
	}
	title, action := w.T("Add a shell hook"), w.T("Add")
	if editing {
		title, action = w.T("Change the hook"), w.T("Save")
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, Action: action, Close: close, Fields: fields,
			About: w.T("A hook runs a command when the agent does something. Before it first runs, it waits for your approval."),
			Submit: func(ctx context.Context, values map[string]string) error {
				on := values["event"]
				timeout, err := hooksParseSeconds(w, values["timeout"])
				if err != nil {
					return err
				}
				matcher := strings.TrimSpace(values["tools"])
				if matcher != "" {
					matched, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.MatchResponse, error) {
						return hooksService(conn).Match(ctx, &hooksv1.MatchRequest{Profile: profile, Event: on, Matcher: matcher})
					})
					if err != nil {
						return err
					}
					if !matched.GetValid() {
						return errors.New(matched.GetProblem())
					}
				}
				command := strings.TrimSpace(values["command"])
				block := values["block"] == "true"
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.ChangeResponse, error) {
					service := hooksService(conn)
					if !editing {
						return service.Add(ctx, &hooksv1.AddRequest{Profile: profile, Event: on, Command: command, Matcher: matcher, Timeout: timeout,
							FailClosed: block, Allow: values["allow"] == "true", RequestId: uuid.NewString()})
					}
					req := &hooksv1.EditRequest{Profile: profile, Event: hook.GetEvent(), Command: hook.GetCommand(), RequestId: uuid.NewString()}
					if command != hook.GetCommand() {
						req.Fields, req.To = append(req.Fields, "command"), command
					}
					if matcher != hook.GetMatcher() {
						req.Fields, req.Matcher = append(req.Fields, "matcher"), matcher
					}
					if timeout != hook.GetTimeout() {
						req.Fields, req.Timeout = append(req.Fields, "timeout"), timeout
					}
					if block != hook.GetFailClosed() {
						req.Fields, req.FailClosed = append(req.Fields, "fail_closed"), block
					}
					if on != hook.GetEvent() {
						req.EventTo = on
					}
					if len(req.Fields) == 0 && req.EventTo == "" {
						return nil, nil
					}
					return service.Edit(ctx, req)
				})
				if err == nil && answer != nil {
					hooksChanged(app, w, answer)
					if chose != nil {
						chose(on + "\x00" + command)
					}
				}
				return err
			}})
	})
}

// hooksSample asks for a test's sample: the tool for a sample call when the event fires for each tool call, and fields that replace
// the matching fields in the sample payload. Then it runs the test.
func hooksSample(nav kit.Nav, w *lang.Language, tool bool, run func(tool, payload string)) {
	fields := []kit.Field{{Key: "payload", Label: w.T("Sample fields"), Kind: kit.FieldLong, Hint: "{}",
		Help: w.T("A JSON object. Its fields replace the matching fields in the sample event. Leave it blank to send the sample unchanged.")}}
	if tool {
		fields = append([]kit.Field{{Key: "tool", Label: w.T("Sample tool"), Hint: w.T("A tool the pattern covers"),
			Help: w.T("Leave it blank for a tool the hook's pattern covers.")}}, fields...)
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Test with a sample"), Action: w.As("verb", "Run"), Close: close, Fields: fields,
			Submit: func(_ context.Context, values map[string]string) error {
				run(strings.TrimSpace(values["tool"]), strings.TrimSpace(values["payload"]))
				return nil
			}})
	})
}

// hooksMatcherProps are the parts of the tool picker for a hook or a webhook.
type hooksMatcherProps struct {
	// Profile is the profile the hook belongs to, the window's profile when blank
	Profile string
	// Event is the pattern's event, blank to check it for any event that fires per tool call, and Matcher is the pattern
	Event, Matcher string
	// Title says what is picked
	Title string
	// Save takes the pattern picked. On failure the picker stays open and shows the problem
	Save func(ctx context.Context, matcher string) error
	// Close closes the picker
	Close func()
}

// hooksMatcher lists every tool a hook can pick, marks the tools the pattern picks, badges the tools it covers without picking them,
// and saves the marked tools as the pattern. Pattern alternatives that match none of the listed tools stay in it.
var hooksMatcher = m.Component(func(c *m.Ctx, p hooksMatcherProps) m.Node {
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	options := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Profile: p.Profile, Picks: "tool-pattern"})
	}, nil, p.Profile)
	matched := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*hooksv1.MatchResponse, error) {
		return hooksService(conn).Match(ctx, &hooksv1.MatchRequest{Profile: p.Profile, Event: p.Event, Matcher: p.Matcher})
	}, nil, p.Profile, p.Event, p.Matcher)
	if !options.Ready || !matched.Ready {
		return kit.Pick(kit.PickProps{Title: p.Title, Loading: options.Problem == "" && matched.Problem == "",
			Problem: cmp.Or(options.Problem, matched.Problem), Close: p.Close, Submit: func(context.Context, string) error { return nil }})
	}
	// A pattern for every tool covers each of them, which the mark on the choice for every tool says once for all.
	pattern := strings.TrimSpace(p.Matcher)
	every := pattern == "" || pattern == "*"
	covered := map[string]bool{}
	for _, tool := range matched.Value.GetTools() {
		if tool.GetCovered() && !tool.GetNamed() && !every {
			covered[tool.GetName()] = true
		}
	}
	listed := map[string]bool{}
	choices := make([]kit.Option, 0, len(options.Value.GetOptions()))
	for _, option := range options.Value.GetOptions() {
		listed[option.GetValue()] = true
		badge := option.GetBadge()
		if covered[option.GetValue()] {
			badge = w.T("covered")
		}
		choices = append(choices, kit.Option{Value: option.GetValue(), Title: cmp.Or(option.GetTitle(), option.GetValue()),
			About: kit.OneLine(option.GetDescription()), Group: option.GetGroup(), Badge: badge, Off: option.GetUnavailable()})
	}
	var chosen, kept []string
	for _, named := range matched.Value.GetNamed() {
		if listed[named] {
			chosen = append(chosen, named)
		} else if strings.TrimSpace(named) != "" {
			kept = append(kept, named)
		}
	}
	// A blank pattern runs for every tool, so the choice for every tool shows marked.
	if every && listed["*"] && !slices.Contains(chosen, "*") {
		chosen = append(chosen, "*")
	}
	about := w.T("Select the tools this hook runs for.")
	if words := matched.Value.GetWords(); words != "" {
		about = w.T("It runs for %s now.", words) + " " + about
	}
	if len(kept) > 0 {
		about += " " + w.T("The pattern keeps %s as well.", w.List(kept...))
	}
	if note := options.Value.GetNote(); note != "" {
		about += " " + note
	}
	return kit.Many(kit.ManyProps{Title: p.Title, About: about, Options: choices, Chosen: chosen, Action: w.T("Save"), Close: p.Close,
		Submit: func(ctx context.Context, values []string) error {
			if len(values) == 0 && len(kept) == 0 {
				return errors.New(w.T("Mark at least one tool."))
			}
			parts := append(slices.Clone(kept), values...)
			matcher := strings.Join(parts, "|")
			if slices.Contains(values, "*") {
				matcher = "*"
			}
			check, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.MatchResponse, error) {
				return hooksService(conn).Match(ctx, &hooksv1.MatchRequest{Profile: p.Profile, Event: p.Event, Matcher: matcher})
			})
			if err != nil {
				return err
			}
			if !check.GetValid() {
				return errors.New(check.GetProblem())
			}
			return p.Save(ctx, matcher)
		}})
})
