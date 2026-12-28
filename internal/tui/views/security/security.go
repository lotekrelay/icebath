// Package security has the views for keeping the agent and the server safe: the security audit, the warnings about dangerous code, the
// telemetry exports, the approval rules, the choice of where commands run, and the proxy that hides keys from sandboxes.
package security

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Views returns the package's views.
func Views() []kit.View {
	group := kit.T("Safety")
	return []kit.View{
		{
			ID: "security", Title: kit.T("Security audit"), Group: group,
			About:    kit.T("Security risks in this profile and on this server, and how to fix them"),
			Keywords: []string{"audit", "finding", "vulnerability", "repair", "risk"},
			Render:   func(arg string) element.Node { return auditView(arg) },
		},
		{
			ID: "security-guidance", Title: kit.T("Security guidance"), Group: group,
			About:    kit.T("Warnings for the agent when it writes dangerous code"),
			Keywords: []string{"dangerous", "code", "pattern", "rule", "scan"},
			Render:   func(arg string) element.Node { return guidanceView(arg) },
		},
		{
			ID: "monitoring", Title: kit.T("Monitoring"), Group: group,
			About:    kit.T("Telemetry exports from this server and their delivery status"),
			Keywords: []string{"telemetry", "metrics", "prometheus", "opentelemetry", "collector", "events", "export"},
			Render:   func(arg string) element.Node { return monitoringView(arg) },
		},
		{
			ID: "langfuse", Title: kit.T("Langfuse"), Group: group,
			About:    kit.T("The export of session traces to a Langfuse project"),
			Keywords: []string{"traces", "telemetry", "export"},
			Render:   func(string) element.Node { return langfuseView() },
		},
		{
			ID: "approvals", Title: kit.T("Approvals"), Group: group,
			About:    kit.T("When the agent asks before a risky command, and what runs without asking"),
			Keywords: []string{"allowlist", "permission", "risky", "command", "ask", "yolo"},
			Render:   func(arg string) element.Node { return approvalsView(arg) },
		},
		{
			ID: "sandbox", Title: kit.T("Where commands run"), Group: group,
			About:    kit.T("The computer or sandbox where the agent's commands run"),
			Keywords: []string{"backend", "docker", "container", "terminal", "environment", "ssh"},
			Render:   func(arg string) element.Node { return sandboxView(arg) },
		},
		{
			ID: "egress", Title: kit.T("Key proxy"), Group: group,
			About:    kit.T("The proxy that keeps your API keys out of Docker sandboxes"),
			Keywords: []string{"proxy", "keys", "tokens", "iron-proxy", "docker"},
			Render:   func(arg string) element.Node { return egressView(arg) },
		},
	}
}

// splitProfile splits a view's argument into the profile from a leading @name and the rest. The server's slash commands accept a profile
// the same way.
func splitProfile(arg string) (profile, rest string) {
	arg = strings.TrimSpace(arg)
	if !strings.HasPrefix(arg, "@") {
		return "", arg
	}
	profile, rest, _ = strings.Cut(arg[1:], " ")
	return profile, strings.TrimSpace(rest)
}

// splitVerb returns an argument's first word in lower case, and the rest of the argument.
func splitVerb(arg string) (verb, rest string) {
	verb, rest, _ = strings.Cut(strings.TrimSpace(arg), " ")
	return strings.ToLower(verb), strings.TrimSpace(rest)
}

// aboutProfile shows a banner with the view's profile. It returns nil when profile is empty, which means the window's profile.
func aboutProfile(profile string) element.Node {
	if profile == "" {
		return nil
	}
	return kit.Banner(style.Primary, kit.T("You are viewing the profile %s.", profile))
}

// column stacks nodes in a column that fills the remaining room.
func column(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// scroll stacks nodes in a scrolling column that fills the remaining room.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill, Focusable: true}},
		component.Col(component.Props{Gap: 1}, children...))
}

// banners stacks a banner for each non-empty text, without blank lines between them.
func banners(tone style.Tone, said ...string) element.Node {
	var all []element.Node
	for _, s := range said {
		if s != "" {
			all = append(all, kit.Banner(tone, s))
		}
	}
	if len(all) == 0 {
		return nil
	}
	return component.Col(component.Props{FlexShrink: style.Off}, all...)
}

// lead focuses content, a table or a list, when it first appears, so that its keys work right away. If a tab has the focus, it stays
// there, so the user can keep moving through the tabs with the keyboard.
func lead(content element.Node) element.Node {
	return leading(content)
}

var leading = component.New(func(c *state.Ctx, content element.Node) element.Node {
	program := state.Use(c, app.Current)
	inside := state.UseRef(c, element.FragmentHandle{})
	state.UseEffect(c, func() state.Cleanup {
		if program == nil {
			return nil
		}
		if on := program.Read(app.ActiveElement); on == nil || on.Role() != "tab" {
			inside.Current.Focus()
		}
		return nil
	}, state.OnMount)
	return element.FragmentWithRef(inside, content)
})

// startRow returns a table's initial selection: the row with the wanted key, or the first row.
func startRow[R any](rows []R, key func(R) string, wanted string) state.Prop[string] {
	for _, r := range rows {
		if wanted != "" && strings.EqualFold(key(r), wanted) {
			return state.Default(key(r))
		}
	}
	if len(rows) == 0 {
		return state.Default("")
	}
	return state.Default(key(rows[0]))
}

// usePulse returns a counter that signals changes to all parts of a view, including its pages.
func usePulse(c *state.Ctx) *state.Store[int] {
	return state.UseMemo(c, func() *state.Store[int] { return state.NewStore(0) }, state.OnMount)
}

// beat signals a change.
func beat(pulse *state.Store[int]) {
	pulse.Update(func(n int) int { return n + 1 })
}

// useAgain calls reload whenever one of values changes after the component mounts. Do not pass such values to the query as dependencies:
// the query would then drop its answer on every change, and the view would lose the user's selected tab and row.
func useAgain(c *state.Ctx, reload func(), values ...any) {
	last := state.UseRef(c, values)
	state.UseEffect(c, func() state.Cleanup {
		if !slices.Equal(last.Current, values) {
			last.Current = values
			reload()
		}
		return nil
	}, state.On(values...))
}

// logWidth is the width of a task log line in a small window, in cells.
const logWidth = 58

// lines wraps a text to fit a task log.
func lines(said string) string {
	return strings.Join(text.Wrap(said, logWidth, style.WrapWord), "\n")
}

// failed returns a failed task's error with the server's message. If the message is long, the log gets the full text and the error only
// has the first sentence.
func failed(log *kit.Log, said string) error {
	if text.Width(said) <= logWidth {
		return errors.New(said)
	}
	log.Say(style.Danger, lines(said))
	if first, _, more := strings.Cut(said, ". "); more {
		said = first + "."
	}
	return errors.New(said)
}

// count returns the text for a tab's badge. It is empty when n is zero.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// onOff returns "On" or "Off" in the window's language.
func onOff(on bool) string {
	if on {
		return kit.T("On")
	}
	return kit.T("Off")
}

// yesNo returns "Yes" or "No" in the window's language.
func yesNo(yes bool) string {
	if yes {
		return kit.T("Yes")
	}
	return kit.T("No")
}

// serverFolder returns the base folder on the server's computer for the user's relative paths. It is the chat session's folder, or this
// program's folder if the server runs on the same computer. Otherwise it is empty.
func serverFolder(env *kit.Env, session kit.Session) string {
	if session.Folder != "" {
		return session.Folder
	}
	if icebath.SameComputer(env.Client.Reach().Server) {
		return env.Folder
	}
	return ""
}

// saveSetting writes a setting and shows the server's note in a toast. If the server requires the user's consent for the new value,
// saveSetting asks for it and writes the setting again. It calls done once the setting is saved.
func saveSetting(ctx context.Context, env *kit.Env, profile, title, key string, value any, done func()) error {
	encoded, err := icebath.EncodeValue(value)
	if err != nil {
		return err
	}
	save := func(ctx context.Context, consented bool) error {
		answer, err := configv1connect.NewConfigServiceClient(env.Conn()).Set(ctx, &configv1.SetRequest{
			Profile: profile, Key: key, Value: encoded, Consented: consented,
		})
		if err != nil {
			return err
		}
		env.Notify(style.Success, title, kit.Or(answer.GetNote(), kit.T("Saved.")))
		if done != nil {
			done()
		}
		return nil
	}
	err = save(ctx, false)
	if refusal, ok := icebath.RefusalOf(err); ok && refusal.Marked(icebath.DetailConfigConsent) {
		env.Confirm(kit.Confirmation{
			Title: title, Body: refusal.Message, Tone: style.Warning, Yes: kit.T("Turn it on"), No: kit.T("Leave it off"),
			Run: func(ctx context.Context) error { return save(ctx, true) },
		})
		return nil
	}
	return err
}
