package hooks

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Modes for showing a page's item.
const (
	modeShow = ""     // The item itself
	modeEdit = "edit" // The item in its editor
	modeNew  = "new"  // An editor for a new item
)

// hookPageProps are the props for hookPage.
type hookPageProps struct {
	desk
	event   string // Hook's event, or a new hook's initial event
	command string // Hook's command, or a new hook's initial command
	mode    string
	leave   func() // Leaves the page
}

// hookPage is a shell hook's page. It follows the hook, updates when it changes and also shows its editor.
var hookPage = component.New(func(c *state.Ctx, props hookPageProps) element.Node {
	at, goTo := state.UseState(c, hookPlace{Event: props.event, Command: props.command, Mode: props.mode})
	listed := useHooks(c, props.desk)
	show := func(event, command string) { goTo(hookPlace{Event: event, Command: command}) }
	return kit.Load(listed, func(r *hooksv1.ListResponse) element.Node {
		if at.Mode == modeNew {
			return hookEditor(hookEditorProps{desk: props.desk, listed: r, event: at.Event, command: at.Command, done: show, cancel: props.leave})
		}
		i := slices.IndexFunc(r.GetHooks(), func(h *hooksv1.Hook) bool { return h.GetEvent() == at.Event && h.GetCommand() == at.Command })
		if i < 0 {
			return kit.Empty(kit.T("There is no such hook on this event."), kit.Action{Label: kit.T("Back"), Do: props.leave})
		}
		h := r.GetHooks()[i]
		if at.Mode == modeEdit {
			cancel := func() { show(at.Event, at.Command) }
			if props.mode == modeEdit {
				cancel = props.leave
			}
			return hookEditor(hookEditorProps{desk: props.desk, listed: r, hook: h, done: show, cancel: cancel})
		}
		edit := func() { goTo(hookPlace{Event: at.Event, Command: at.Command, Mode: modeEdit}) }
		return kit.Body(kit.BodyProps{Group: kit.T("This hook"), Actions: hookActions(props.desk, r, h, edit, props.leave)},
			scroll(
				component.Row(component.Props{Gap: 1},
					kit.Strong(pointOf(r, h.GetEvent()).GetTitle()), kit.Badge(h.GetState(), approvalTone(h.GetApproval()))),
				code("bash", h.GetCommand()),
				kit.Facts(hookFacts(r, h)...),
				eventView(pointOf(r, h.GetEvent())),
			))
	})
})

// hookFacts describes a shell hook's setup and status.
func hookFacts(r *hooksv1.ListResponse, h *hooksv1.Hook) []kit.Fact {
	runs, tone := kit.T("Yes"), style.Success
	switch {
	case h.GetPending():
		runs, tone = kit.T("No, it waits until you allow it."), style.Warning
	case h.GetChanged():
		runs, tone = kit.T("Yes, but its script has changed since you allowed it."), style.Warning
	case h.GetUnasked():
		runs, tone = kit.T("Yes, because automatic approval is on."), style.Warning
	}
	facts := []kit.Fact{
		{Label: kit.T("Runs"), Value: runs, Tone: tone},
		{Label: kit.T("Cannot start"), Value: h.GetUnrunnable(), Tone: style.Danger},
		{Label: kit.T("Allowed"), Value: when(h.GetApprovedAt())},
		{Label: kit.T("Allowed script's date"), Value: when(h.GetChangedWas())},
		{Label: kit.T("Current script's date"), Value: when(h.GetChangedNow())},
		{Label: kit.T("Tools"), Value: h.GetMatcherWords(), Hint: h.GetMatcher()},
		{Label: kit.T("Time limit"), Value: seconds(h.GetTimeout())},
	}
	if h.GetBlocking() {
		value := kit.T("The tool call continues.")
		if h.GetFailClosed() {
			value = kit.T("The tool call is blocked.")
		}
		facts = append(facts, kit.Fact{Label: kit.T("When it fails"), Value: value})
	}
	if h.GetUnfired() {
		facts = append(facts, kit.Fact{Label: kit.T("Event"), Tone: style.Warning,
			Value: kit.T("Nothing in this version of icebath causes this event, so the hook never runs. Move it to another event.")})
	}
	return append(facts, lastFacts(h.GetLast())...)
}

// hookDraft is the editor's draft for a shell hook.
type hookDraft struct {
	Event, Command, Matcher, Timeout string
	Block, Allow                     bool
}

// draftOfHook returns a draft with a hook's current values.
func draftOfHook(h *hooksv1.Hook) hookDraft {
	return hookDraft{Event: h.GetEvent(), Command: h.GetCommand(), Matcher: h.GetMatcher(), Timeout: numberText(h.GetTimeout()),
		Block: h.GetFailClosed()}
}

// edits returns the calls that change the hook was into the hook d, in order. The result is empty when nothing is different. A hook
// can have tools and block only on some events. The first call changes the settings that the old event allows and then moves the hook
// to its new event. A second call changes the settings that only the new event allows.
func (d hookDraft) edits(was hookDraft, before, after *hooksv1.Point) ([]*hooksv1.EditRequest, error) {
	timeout, err := whole(kit.T("Time limit"), d.Timeout)
	if err != nil {
		return nil, err
	}
	d.Command = strings.TrimSpace(d.Command)
	if !after.GetTool() {
		d.Matcher = ""
	}
	if !after.GetBlocking() {
		d.Block = false
	}
	one := &hooksv1.EditRequest{Event: was.Event, Command: was.Command, To: d.Command, Matcher: d.Matcher, Timeout: timeout, FailClosed: d.Block}
	two := &hooksv1.EditRequest{Event: d.Event, Command: d.Command, Matcher: d.Matcher, FailClosed: d.Block}
	if d.Event != was.Event {
		one.EventTo = d.Event
	}
	if d.Command != strings.TrimSpace(was.Command) {
		one.Fields = append(one.Fields, "command")
	}
	if strings.TrimSpace(d.Timeout) != was.Timeout {
		one.Fields = append(one.Fields, "timeout")
	}
	put := func(field string, allowed bool) {
		if allowed {
			one.Fields = append(one.Fields, field)
		} else {
			two.Fields = append(two.Fields, field)
		}
	}
	if d.Matcher != was.Matcher {
		put("matcher", before.GetTool())
	}
	if d.Block != was.Block {
		put("fail_closed", before.GetBlocking())
	}
	var out []*hooksv1.EditRequest
	if len(one.Fields) > 0 || one.EventTo != "" {
		out = append(out, one)
	}
	if len(two.Fields) > 0 {
		out = append(out, two)
	}
	return out, nil
}

// hookEditorProps are the props for hookEditor.
type hookEditorProps struct {
	desk
	listed         *hooksv1.ListResponse
	hook           *hooksv1.Hook               // Hook to change. Nil creates a new hook.
	event, command string                      // Initial values for a new hook
	done           func(event, command string) // Called with the hook's event and command after a save
	cancel         func()                      // Called to leave without saving
}

// hookEditor creates or changes a shell hook. It sends only the changed fields.
var hookEditor = component.New(func(c *state.Ctx, props hookEditorProps) element.Node {
	creating := props.hook == nil
	// The hook can change on the server while the editor is open, so the user's changes are compared with the hook that was opened. If a
	// save needs two calls and only the first call succeeds, the next save continues from that point.
	was, setWas := state.UseStateFunc(c, func() hookDraft {
		if creating {
			return hookDraft{Event: props.event, Command: props.command}
		}
		return draftOfHook(props.hook)
	})
	draft := state.UseBinding(c, state.Default(was))
	saves := useSaving(c)
	r, d := props.listed, draft.Get()
	point := pointOf(r, d.Event)

	save := func() {
		saves.run(func(ctx context.Context) error {
			if creating {
				timeout, err := whole(kit.T("Time limit"), d.Timeout)
				if err != nil {
					return err
				}
				request := &hooksv1.AddRequest{Profile: props.profile, Event: d.Event, Command: d.Command, Timeout: timeout, Allow: d.Allow,
					RequestId: uuid.NewString()}
				if point.GetTool() {
					request.Matcher = d.Matcher
				}
				request.FailClosed = d.Block && point.GetBlocking()
				answer, err := props.hooks().Add(ctx, request)
				return props.changed(kit.T("Hook added"), answer, err)
			}
			edits, err := d.edits(was, pointOf(r, was.Event), point)
			if err != nil {
				return err
			}
			for i, edit := range edits {
				edit.Profile, edit.RequestId = props.profile, uuid.NewString()
				answer, err := props.hooks().Edit(ctx, edit)
				if err := props.changed(kit.T("Hook changed"), answer, err); err != nil {
					return err
				}
				if i == 0 && len(edits) > 1 {
					moved := was
					moved.Event, moved.Command, moved.Timeout = d.Event, strings.TrimSpace(d.Command), strings.TrimSpace(d.Timeout)
					setWas(moved)
				}
			}
			return nil
		}, func() { props.done(d.Event, strings.TrimSpace(d.Command)) })
	}
	f := form[hookDraft]{desk: props.desk, draft: draft}
	events := make([]kit.Choice, 0, len(r.GetDescribed()))
	for _, p := range r.GetDescribed() {
		if p.GetShell() {
			events = append(events, kit.Choice{Value: p.GetName(), Label: p.GetTitle(), Group: p.GetGroup()})
		}
	}
	var tools, matched, block, allow element.Node
	if point.GetTool() {
		tools = matcherField(f, func(d *hookDraft) *string { return &d.Matcher })
		matched = matchNote(matchProps{desk: props.desk, event: d.Event, pattern: d.Matcher})
	}
	if point.GetBlocking() {
		block = f.toggle(kit.T("Block when it fails"), kit.T("Block the tool call when the command fails or runs out of time."),
			func(d *hookDraft) *bool { return &d.Block })
	}
	if creating {
		allow = f.toggle(kit.T("Allow it"), kit.T("The command can run right away. Otherwise it waits until you allow it."),
			func(d *hookDraft) *bool { return &d.Allow })
	}
	var event element.Node
	if d.Event != "" {
		event = eventView(point)
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Hook editor"), Actions: saves.actions(kit.T("Save"), d != was, save, props.cancel)},
		saves.status(),
		scroll(
			f.choose(kit.T("Event"), kit.T("The command runs when this event happens."), func(d *hookDraft) *string { return &d.Event }, events...),
			f.text(kit.T("Command"), kit.T("A program on the server's computer, with its arguments. It receives the event as JSON on standard input."),
				"~/hooks/check.sh", func(d *hookDraft) *string { return &d.Command }),
			tools, matched,
			f.text(kit.T("Time limit"), kit.T("The number of seconds before the command is stopped. Leave it empty for the default."), "60",
				func(d *hookDraft) *string { return &d.Timeout }),
			block, allow, event,
		),
	)
})
