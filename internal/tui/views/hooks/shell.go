package hooks

import (
	"context"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the hooks view.
const (
	tabHooks   = "hooks"
	tabFolders = "folders"
	tabPosts   = "posts"
	tabEvents  = "events"
	tabTools   = "tools"
	tabCheck   = "check"
)

// Settings that can be opened from the hooks view.
const (
	settingAutomatic = "hooks.shell.auto_accept"
	settingFolders   = "hooks.shell.folders"
)

// hookPlace is a place in the hooks view that an argument opens.
type hookPlace struct {
	Tab     string // Tab to start on
	Name    string // Event, hook folder or webhook to select in the tab
	Event   string // Event for a hook to show instead of the tabs
	Command string // Command for that hook, or for the hook to check
	Mode    string // How to show that hook
}

// parseHooks reads the argument to /hooks: a verb and the words after it.
func parseHooks(arg string) hookPlace {
	words := wordsOf(arg)
	event, command := wordAt(words, 1), wordsFrom(words, 2)
	hook := func(mode string) hookPlace {
		if event == "" || command == "" && mode != modeNew {
			return hookPlace{Tab: tabHooks}
		}
		return hookPlace{Tab: tabHooks, Event: event, Command: command, Mode: mode}
	}
	switch strings.ToLower(wordAt(words, 0)) {
	case "events":
		return hookPlace{Tab: tabEvents}
	case "event":
		return hookPlace{Tab: tabEvents, Name: event}
	case "check":
		return hookPlace{Tab: tabCheck, Name: event, Command: command}
	case "folders":
		return hookPlace{Tab: tabFolders}
	case "folder":
		return hookPlace{Tab: tabFolders, Name: event}
	case "webhook", "webhooks", "add-webhook":
		return hookPlace{Tab: tabPosts, Name: wordAt(words, 2)}
	case "add":
		return hook(modeNew)
	case "edit":
		return hook(modeEdit)
	case "remove", "rm", "allow", "approve", "test":
		return hook(modeShow)
	}
	return hookPlace{Tab: tabHooks}
}

// useHooks follows a profile's hooks. The server sends the whole listing again whenever anything in it changes.
func useHooks(c *state.Ctx, d desk) kit.Query[*hooksv1.ListResponse] {
	return kit.UseFollow(c, func(ctx context.Context, each func(*hooksv1.ListResponse)) *icebath.Follower {
		return d.env.Client.FollowHooks(ctx, &hooksv1.ListRequest{Profile: d.profile}, each, icebath.FollowOptions{}).Follower
	}, d.profile)
}

// hooksView is the hooks view. It shows its tabs, or a single hook if the argument selects it.
var hooksView = component.New(func(c *state.Ctx, arg string) element.Node {
	profile, rest := profileOf(arg)
	d := desk{env: kit.Use(c), profile: profile}
	at, goTo := state.UseState(c, parseHooks(rest))
	listed := useHooks(c, d)
	if at.Event != "" {
		home := func() { goTo(hookPlace{Tab: tabHooks}) }
		return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{{Label: kit.T("All hooks"), Key: "b", Do: home}}},
			hookPage(hookPageProps{desk: d, event: at.Event, command: at.Command, mode: at.Mode, leave: home}))
	}
	about := kit.T("Commands and webhooks that react to what the agent does, such as before each tool call.")
	if profile != "" {
		about = kit.T("Hooks in the profile %s.", profile)
	}
	return kit.Body(kit.BodyProps{About: about}, kit.Load(listed, func(r *hooksv1.ListResponse) element.Node {
		props := listingProps{desk: d, listed: r, at: at, reload: listed.Reload}
		return kit.Tabs(at.Tab,
			kit.Tab{ID: tabHooks, Label: kit.T("Hooks"), Badge: count(len(r.GetHooks())), Content: hooksTab(props)},
			kit.Tab{ID: tabFolders, Label: kit.T("Folders"), Badge: count(len(r.GetFolders())), Content: foldersTab(props)},
			kit.Tab{ID: tabPosts, Label: kit.T("Webhooks"), Badge: count(len(r.GetWebhooks())), Content: postsTab(props)},
			kit.Tab{ID: tabEvents, Label: kit.T("Events"), Content: eventsTab(props)},
			kit.Tab{ID: tabTools, Label: kit.T("Tool patterns"), Content: patternTab(props)},
			kit.Tab{ID: tabCheck, Label: kit.T("Check"), Content: checkTab(props)},
		)
	}))
})

// listingProps are the props for the tabs in the hooks view.
type listingProps struct {
	desk
	listed *hooksv1.ListResponse
	at     hookPlace // Place from the view's argument
	reload func()
}

// again returns the action that reloads the hooks. If the server cannot list them, the action shows the error, while the followed
// listing would only wait.
func (p listingProps) again() kit.Action {
	return kit.Action{Label: kit.T("Reload"), Key: "r", Run: func(ctx context.Context) error {
		if _, err := p.hooks().List(ctx, &hooksv1.ListRequest{Profile: p.profile}); err != nil {
			return err
		}
		p.reload()
		return nil
	}}
}

// hookKey identifies a shell hook by its event and command.
func hookKey(h *hooksv1.Hook) string {
	return h.GetEvent() + "\x00" + h.GetCommand()
}

// pointOf returns an event's details. If the server does not list the event, only its name is set.
func pointOf(r *hooksv1.ListResponse, name string) *hooksv1.Point {
	for _, p := range r.GetDescribed() {
		if p.GetName() == name {
			return p
		}
	}
	return &hooksv1.Point{Name: name, Title: name}
}

// titles returns the event titles as one text.
func titles(r *hooksv1.ListResponse, events []string) string {
	all := make([]string, len(events))
	for i, e := range events {
		all[i] = pointOf(r, e).GetTitle()
	}
	return strings.Join(all, ", ")
}

// approvalTone returns the tone for an approval.
func approvalTone(a hooksv1.Approval) style.Tone {
	switch a {
	case hooksv1.Approval_APPROVAL_ALLOWED:
		return style.Success
	case hooksv1.Approval_APPROVAL_NOT_ALLOWED, hooksv1.Approval_APPROVAL_CHANGED, hooksv1.Approval_APPROVAL_AUTOMATIC:
		return style.Warning
	case hooksv1.Approval_APPROVAL_UNREADABLE:
		return style.Danger
	}
	return style.Neutral
}

// lastRun returns how a hook's last run went and the tone for it.
func lastRun(l *hooksv1.LastRun) (string, style.Tone) {
	switch {
	case l.GetAt() == nil:
		return kit.T("Never"), style.Neutral
	case l.GetOutcome() == "ok":
		return kit.T("Succeeded"), style.Success
	case l.GetOutcome() == "timed_out":
		return kit.T("Took too long"), style.Danger
	case l.GetOutcome() == "failed":
		return kit.T("Failed"), style.Danger
	}
	return kit.Humanize(l.GetOutcome()), style.Neutral
}

// lastFacts describes a hook's runs so far.
func lastFacts(l *hooksv1.LastRun) []kit.Fact {
	words, tone := lastRun(l)
	if l.GetAt() == nil {
		return []kit.Fact{{Label: kit.T("Last run"), Value: kit.T("It has not run yet.")}}
	}
	words += ", " + ago(l.GetAt())
	if l.GetTook() != nil {
		words += ", " + kit.T("in %s", kit.Span(l.GetTook().AsDuration()))
	}
	facts := []kit.Fact{
		{Label: kit.T("Last run"), Value: words, Tone: tone, Hint: when(l.GetAt())},
		{Label: kit.T("Runs so far"), Value: kit.Number(l.GetRuns())},
	}
	if l.GetFailures() > 0 {
		facts = append(facts, kit.Fact{Label: kit.T("Failures"), Tone: style.Danger,
			Value: kit.N(l.GetFailures(), "The last run failed.", "The last %d runs failed.", l.GetFailures())})
	}
	if l.GetFailure() != "" {
		facts = append(facts, kit.Fact{Label: kit.T("Last failure"), Value: l.GetFailure(), Hint: when(l.GetFailedAt())})
	}
	return facts
}

// notices shows what keeps a profile's hooks from running properly, and what lets them run without approval.
func notices(r *hooksv1.ListResponse) element.Node {
	var all []element.Node
	add := func(tone style.Tone, said string) { all = append(all, kit.Banner(tone, said)) }
	if n := r.GetPending(); n > 0 {
		add(style.Warning, kit.N(n, "One hook or hook folder waits until you allow it.", "%d hooks and hook folders wait until you allow them.", n))
	}
	if r.GetAcceptAll() {
		add(style.Warning, kit.T("Automatic approval is on, so every hook runs without asking you first."))
	}
	if keys := r.GetIgnored(); len(keys) > 0 {
		add(style.Danger, kit.T("The hooks in these settings never run, because hooks cannot run on their events: %s.", strings.Join(keys, ", ")))
	}
	if len(all) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// hooksTab is the shell hook table.
var hooksTab = component.New(func(c *state.Ctx, props listingProps) element.Node {
	r := props.listed
	selected, _ := useRow(c, "", r.GetHooks(), hookKey)
	page := func(title string, p hookPageProps) {
		p.desk, p.leave = props.desk, func() { props.env.Back() }
		props.env.Push(title, hookPage(p))
	}
	open := func(h *hooksv1.Hook, mode string) {
		page(pointOf(r, h.GetEvent()).GetTitle(), hookPageProps{event: h.GetEvent(), command: h.GetCommand(), mode: mode})
	}
	nothing := r.GetPending() == 0
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("New hook"), Key: "a", Primary: true, Do: func() { page(kit.T("New hook"), hookPageProps{mode: modeNew}) }},
		{Label: kit.T("Allow all"), Key: "p", Disabled: nothing && !r.GetAcceptAll(), Confirm: kit.T(
			"Allow every hook and hook folder that is waiting? Their commands will run on the server's computer whenever their events happen."),
			Run: func(ctx context.Context) error {
				answer, err := props.hooks().Accept(ctx, &hooksv1.AcceptRequest{Profile: props.profile})
				if err == nil {
					props.env.Notify(style.Success, kit.T("Hooks allowed"), answer.GetSaid())
				}
				return err
			}},
		{Label: kit.T("Automatic approval"), Key: "s", Do: func() { props.settings(settingAutomatic) }},
		props.again(),
	}},
		notices(r),
		component.Responsive(component.Props{Key: "hooks", Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*hooksv1.Hook]{
				{Title: kit.T("Approval"), Width: 16, Text: (*hooksv1.Hook).GetState,
					Tone: func(h *hooksv1.Hook) style.Tone { return approvalTone(h.GetApproval()) }},
				{Title: kit.T("Event"), Width: style.Fr(2), Text: func(h *hooksv1.Hook) string { return pointOf(r, h.GetEvent()).GetTitle() }},
				{Title: kit.T("Command"), Width: style.Fr(3), Text: (*hooksv1.Hook).GetCommand},
				{Title: kit.T("Last run"), Width: 14, Text: func(h *hooksv1.Hook) string { return first(hookHealth(h)) },
					Tone: func(h *hooksv1.Hook) style.Tone { return second(hookHealth(h)) }},
			}
			if size.W >= 90 {
				columns = append(columns, kit.Column[*hooksv1.Hook]{Title: kit.T("Tools"), Width: style.Fr(2), Quiet: true,
					Text: (*hooksv1.Hook).GetMatcherWords})
			}
			return kit.Table(kit.TableProps[*hooksv1.Hook]{
				Label: kit.T("Shell hooks"), Items: r.GetHooks(), Key: hookKey, Selected: selected, Filter: len(r.GetHooks()) > 8,
				Empty:   kit.T("There are no shell hooks. Choose \"New hook\" to add a hook. The \"Events\" tab shows what a hook can react to."),
				Columns: columns, OnOpen: func(h *hooksv1.Hook) { open(h, modeShow) },
				Actions: func(h *hooksv1.Hook) []kit.Action {
					return hookActions(props.desk, r, h, func() { open(h, modeEdit) }, nil)
				},
			})
		}),
	)
})

// hookHealth says whether a hook can run and how its last run went.
func hookHealth(h *hooksv1.Hook) (string, style.Tone) {
	switch {
	case !h.GetRunnable():
		return kit.T("Cannot start"), style.Danger
	case h.GetUnfired():
		return kit.T("Never happens"), style.Warning
	}
	return lastRun(h.GetLast())
}

// changed shows the server's message about a change to the hooks.
func (d desk) changed(title string, r *hooksv1.ChangeResponse, err error) error {
	if err != nil {
		return err
	}
	tone := style.Success
	if r.GetUnsaved() || r.GetRuns() {
		tone = style.Warning
	}
	d.env.Notify(tone, title, r.GetSaid())
	return nil
}

// hookActions returns the actions for a shell hook. The function edit opens its editor, and leave is called after the hook is removed.
func hookActions(d desk, r *hooksv1.ListResponse, h *hooksv1.Hook, edit, leave func()) []kit.Action {
	event, command := h.GetEvent(), h.GetCommand()
	point := pointOf(r, event)
	approved := h.GetAllowed()
	allow := kit.T("Allow")
	if approved {
		allow = kit.T("Allow the change")
	}
	return []kit.Action{
		{Label: allow, Key: "w", Hidden: approved && !h.GetChanged(), Primary: h.GetPending(), Confirm: kit.T(
			"Allow this command to run on the server's computer whenever the event \"%s\" happens? %s", point.GetTitle(), command),
			Run: func(ctx context.Context) error {
				answer, err := d.hooks().Allow(ctx, &hooksv1.AllowRequest{Profile: d.profile, Event: event, Command: command})
				return d.changed(kit.T("Hook allowed"), answer, err)
			}},
		{Label: kit.T("Revoke"), Key: "v", Hidden: !approved, Do: func() { revoke(d, h, point) }},
		{Label: kit.T("Test"), Key: "t", Run: func(ctx context.Context) error { return askTest(ctx, d, point, command, h.GetMatcher()) }},
		{Label: kit.T("Check"), Key: "c", Run: func(ctx context.Context) error {
			answer, err := d.hooks().Check(ctx, &hooksv1.CheckRequest{Profile: d.profile, Event: event, Command: command, RequestId: uuid.NewString()})
			if err == nil {
				d.env.Show(kit.T("Hook check"), checksView(r, answer.GetChecks()))
			}
			return err
		}},
		{Label: kit.T("Edit"), Key: "e", Do: edit},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove this hook from \"%s\"? Its approval is removed too. The files that it runs are kept. %s", point.GetTitle(), command),
			Run: func(ctx context.Context) error {
				answer, err := d.hooks().Remove(ctx, &hooksv1.RemoveRequest{
					Profile: d.profile, Event: event, Command: command, RequestId: uuid.NewString(),
				})
				if err == nil && leave != nil {
					leave()
				}
				return d.changed(kit.T("Hook removed"), answer, err)
			}},
	}
}

// revoke revokes a hook's approval, on its event or on every event with the same command.
func revoke(d desk, h *hooksv1.Hook, point *hooksv1.Point) {
	d.env.Choose(kit.Choosing{Title: kit.T("Revoke the approval"), Options: []kit.Choice{
		{Value: h.GetEvent(), Label: kit.T("On this event"), About: point.GetTitle()},
		{Value: "every", Label: kit.T("On every event"), About: kit.T("Everywhere this command is used as a hook")},
	}, Pick: func(ctx context.Context, event string) error {
		if event == "every" {
			event = ""
		}
		answer, err := d.hooks().Revoke(ctx, &hooksv1.RevokeRequest{Profile: d.profile, Event: event, Command: h.GetCommand()})
		return d.changed(kit.T("Approval revoked"), answer, err)
	}})
}
