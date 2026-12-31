package asks

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"path"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// scopes are what the choices of an approval grant.
var scopes = map[string]agentv1.ApprovalScope{
	"once": agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE, "session": agentv1.ApprovalScope_APPROVAL_SCOPE_SESSION, "always": agentv1.ApprovalScope_APPROVAL_SCOPE_ALWAYS,
}

// approval shows an action with everything it does, and what each answer grants.
var approval = component.New(func(c *state.Ctx, a asking) element.Node {
	why, explain := state.UseState(c, "")
	p := a.Approval
	deny := func(reason string) {
		a.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			done, err := agentv1connect.NewAgentServiceClient(conn).Deny(ctx, &agentv1.DenyRequest{SessionId: a.Session, Profile: a.Profile, Id: p.GetId(),
				Reason: strings.TrimSpace(reason), RequestId: rand.Text()})
			return settled(done.GetCount() == 0), err
		})
	}
	f := face{asking: a, mark: ui.Attention, title: cmp.Or(reveal(p.GetTitle()), "Allow this?"), named: p.GetTitle() != "", into: "Say why not", unread: "See all of it",
		no: &choice{label: "Deny", run: func() { deny("") }}}
	lasting := false
	for _, k := range p.GetChoices() {
		if k.GetValue() == "deny" {
			f.no.label = k.GetLabel()
			continue
		}
		scope, known := scopes[k.GetValue()]
		if !known {
			continue
		}
		lasting = lasting || k.GetValue() != "once"
		f.choices = append(f.choices, choice{label: k.GetLabel(), grants: true, run: func() {
			a.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
				done, err := agentv1connect.NewAgentServiceClient(conn).Approve(ctx, &agentv1.ApproveRequest{SessionId: a.Session, Profile: a.Profile, Id: p.GetId(),
					Scope: scope, RequestId: rand.Text()})
				return settled(done.GetCount() == 0), err
			})
		}})
	}

	if p.GetSmartDenied() {
		f.mark = ui.Failed
		f.body = append(f.body, ui.Status(ui.Failed, "The reviewer flagged this as dangerous."))
	}
	hidden := slices.ContainsFunc(append([]string{p.GetCommand(), p.GetReason(), p.GetTitle()}, texts(p.GetEdits())...), func(s string) bool { return reveal(s) != s })
	if hidden {
		f.body = append(f.body, ui.Status(ui.Failed, "It holds hidden characters, which show here as escapes such as \\u202e."))
	}
	var reason []element.Node
	if p.GetReason() != "" {
		reason = append(reason, ui.Quiet(reveal(p.GetReason()), ui.Prose))
	}
	f.whole = append(slices.Clone(f.body), reason...)
	if edits := p.GetEdits(); len(edits) > 0 {
		if p.GetTitle() == "" {
			f.title = "Allow this change?"
			if len(edits) > 1 {
				f.title = fmt.Sprintf("Allow these changes to %d files?", len(edits))
			}
		}
		f.into, f.unread, f.read = "See the changes", "", true
		if len(edits) > 1 { // What happens to which file comes before how, since the first lines are what fits.
			for _, e := range edits {
				f.body = append(f.body, file(e))
			}
		}
		for _, e := range edits {
			f.body = append(f.body, file(e), changes(e))
			f.whole = append(f.whole, component.Col(component.Props{Padding: style.Edges{Top: 1}, FlexShrink: style.Off}, file(e), changes(e)))
		}
		f.body = append(f.body, reason...) // It names the files once more.
	} else if f.body = append(f.body, reason...); p.GetCommand() != "" {
		f.body, f.whole = append(f.body, code(p.GetCommand())), append(f.whole, code(p.GetCommand()))
	}
	if keys := p.GetKeys(); lasting && len(keys) > 0 {
		covers := ui.Quiet("A lasting answer covers: "+reveal(strings.Join(keys, ", ")), ui.Prose)
		f.body, f.whole = append(f.body, covers), append(f.whole, covers)
	}
	if a.held {
		f.into = "See it in full"
	}
	f.extra = func(first bool) element.Node {
		if a.held {
			return nil
		}
		return component.Input(component.InputProps{AutoFocus: first, Placeholder: "Enter denies it with this reason", OnSubmit: func(reason string) {
			if a.still && !a.held && strings.TrimSpace(reason) != "" {
				deny(reason)
			}
		}, Label: "Tell the agent why not", Value: state.Bind(why, explain)})
	}
	return frame(f)
})

// code shows a command in full, wrapped at any character so nothing of it is cut. Several lines are numbered, which tells a line that
// wraps from the next one.
func code(text string) element.Node {
	return component.CodeBlock(component.CodeBlockProps{Code: reveal(text), LineNumbers: strings.Contains(strings.TrimSpace(text), "\n"), Header: element.Fragment(),
		TextWrap: style.WrapChar, FlexShrink: style.Off})
}

// texts returns every text of the edits that could hide something.
func texts(edits []*agentv1.Edit) []string {
	var all []string
	for _, e := range edits {
		all = append(all, e.GetPath(), e.GetBefore(), e.GetAfter())
	}
	return all
}

// file says what happens to a file: its path in full, and how many lines it gains and loses.
var file = component.New(func(c *state.Ctx, e *agentv1.Edit) element.Node {
	t := state.Use(c, app.Theme)
	verb := "Changes"
	switch {
	case e.Before == nil:
		verb = "Creates"
	case e.After == nil:
		verb = "Deletes"
	}
	name := reveal(e.GetPath())
	if plain := path.Clean(e.GetPath()); plain != e.GetPath() {
		name += " (that is " + reveal(plain) + ")"
	}
	n := state.UseMemo(c, func() [2]int { added, gone := counts(e); return [2]int{added, gone} }, state.On(e.GetBefore(), e.GetAfter()))
	look := style.Style{FlexShrink: style.Off}
	count := func(text string, n int, ink style.Color) element.Node {
		return component.Text(fmt.Sprintf("%s%d", text, n), look, style.Style{FG: ink})
	}
	verbs := style.Style{Width: 7, FlexShrink: style.Off}
	if e.After == nil {
		verbs.FG = t.Danger
	}
	return component.Row(component.Props{Gap: 2, FlexShrink: style.Off}, component.Text(verb, verbs),
		component.Text(name, style.Style{TextWrap: style.WrapChar, MinWidth: style.Zero, FlexShrink: style.On}), count("+", n[0], t.Success), count("-", n[1], t.Danger))
})

// changes shows what an edit does to its file, with every line whole.
func changes(e *agentv1.Edit) element.Node {
	if e.GetBefore() == e.GetAfter() {
		return ui.Quiet("The file is empty.")
	}
	return component.DiffView(component.DiffViewProps{Old: reveal(e.GetBefore()), New: reveal(e.GetAfter()), TextWrap: style.WrapChar, FlexShrink: style.Off, WordDiff: true, ContextLines: 3})
}

// device asks before a server on another computer acts on this one.
var device = component.New(func(c *state.Ctx, a asking) element.Node {
	d := a.Device
	answer := func(with icebath.DeviceDecision) func() { return func() { d.Answer(with) } }
	f := face{asking: a, mark: ui.Attention, title: "Allow this on your computer?", into: "See it in full",
		choices: []choice{{label: "Allow once", grants: true, run: answer(icebath.DeviceAllowOnce)},
			{label: "Allow for this conversation", grants: true, run: answer(icebath.DeviceAllowSession)}},
		no: &choice{label: "Do not allow", run: answer(icebath.DeviceDeny)}}
	if d.Hidden || reveal(d.Detail) != d.Detail || reveal(d.Summary) != d.Summary {
		f.mark = ui.Failed
		f.body = append(f.body, ui.Status(ui.Failed, "It holds hidden characters, which show here as escapes such as \\u202e."))
	}
	what := d.Tool + ": " + d.Summary
	if short := strings.TrimSpace(strings.TrimSuffix(what, d.Detail)); d.Detail != "" { // The detail follows in full.
		what = short
	}
	if from := "from the profile " + reveal(d.Profile); len(from) <= 40 {
		f.quiet = from
	} else {
		f.body = append(f.body, ui.Quiet("It comes "+from+".", ui.Prose))
	}
	f.body = append(f.body, component.Text(reveal(what), ui.Prose))
	if d.Detail != "" {
		f.body = append(f.body, code(d.Detail))
	}
	return frame(f)
})
