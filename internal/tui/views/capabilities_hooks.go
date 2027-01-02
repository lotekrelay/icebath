package views

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// hookDialogState names the open hooks dialog: "hook", "webhook", "test", "check", "test-folder" or "test-webhook".
type hookDialogState struct {
	Kind    string
	Hook    *hooksv1.Hook    // nil adds a hook
	Webhook *hooksv1.Webhook // nil adds a webhook
	Folder  *hooksv1.Folder
	Event   string
}

type hookDialogProps struct {
	Runtime  *rt.Runtime
	Dialog   *hookDialogState
	Hooks    *hooksv1.ListResponse
	OnClose  func()
	OnNotice func(string)
}

func hookFormInput(t style.Theme, id, label, placeholder, value string, set func(string), focus bool, mask rune, submit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0},
		component.Text(label, style.Style{FG: t.FGSecondary}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: focus},
					Value: state.Bind(value, set),
				},
				Placeholder: placeholder,
				OnSubmit:    func(string) { submit() },
			},
			Mask: mask,
		}),
	)
}

func capHookTextArea(t style.Theme, id, label, placeholder, value string, set func(string), focus bool, minRows, maxRows int, submitOnEnter bool, submit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary}),
		kit.AutoTextArea(kit.AutoTextAreaProps{
			ID:            id,
			Value:         state.Bind(value, set),
			Placeholder:   placeholder,
			MinRows:       minRows,
			MaxRows:       maxRows,
			SubmitOnEnter: submitOnEnter,
			AutoFocus:     focus,
			InModal:       true,
			OnSubmit:      func(string) { submit() },
		}),
	)
}

func hookFormSwitch(id string, on bool, set func(bool)) element.Node {
	return component.Switch(component.ToggleProps{
		Field: component.Field[bool]{Props: component.Props{ID: id}, Value: state.Bind(on, set)},
	})
}

func hookEventChoices(points []*hooksv1.Point) []component.Choice[string] {
	var out []component.Choice[string]
	for _, pt := range points {
		out = append(out, component.Choice[string]{
			Item:  component.Item{ID: pt.GetName(), Label: pt.GetTitle(), Group: pt.GetGroup(), Keywords: []string{pt.GetName()}},
			Value: pt.GetName(),
		})
	}
	return out
}

func hookPointTitle(hooks *hooksv1.ListResponse, event string) string {
	for _, pt := range hooks.GetDescribed() {
		if pt.GetName() == event && pt.GetTitle() != "" {
			return pt.GetTitle()
		}
	}
	return event
}

func renderHookDialog(p hookDialogProps) element.Node {
	switch p.Dialog.Kind {
	case "hook":
		return hookForm(p)
	case "webhook":
		return hookWebhookForm(p)
	}
	return hookResults(p)
}

func capHookChangeNotice(resp *hooksv1.ChangeResponse) string {
	if resp == nil {
		return ""
	}
	msg := strings.TrimSpace(resp.GetSaid())
	if resp.GetUnsaved() {
		note := "Approval is held in memory only until the server restarts."
		if msg != "" {
			msg += " " + note
		} else {
			msg = note
		}
	}
	if resp.GetRuns() {
		note := "Still runs because automatic approval is enabled."
		if msg != "" {
			msg += " " + note
		} else {
			msg = note
		}
	}
	return msg
}

// hookMatchNote checks a tool pattern with the server and shows which tools it covers.
var hookMatchNote = component.New(func(c *state.Ctx, p struct {
	Runtime *rt.Runtime
	Event   string
	Matcher string
}) element.Node {
	t := state.Use(c, app.Theme)
	resp, setResp := state.UseState[*hooksv1.MatchResponse](c, nil)
	debounced := state.UseDebounce(c, p.Matcher, 200*time.Millisecond)
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Hooks == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
		go func() {
			defer cancel()
			got, err := svcs.Hooks.Match(bg, &hooksv1.MatchRequest{Event: p.Event, Matcher: debounced})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				got = &hooksv1.MatchResponse{Problem: rt.DescribeError(err).Message}
			}
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Event, debounced))
	if resp == nil {
		return component.Text("Checking pattern...", style.Style{FG: t.FGSecondary})
	}
	if !resp.GetValid() {
		return kit.StatusRow(t.Danger, t.Danger, resp.GetProblem())
	}
	n := 0
	for _, tool := range resp.GetTools() {
		if tool.GetNamed() || tool.GetCovered() {
			n++
		}
	}
	dot := t.Success
	if n == 0 {
		dot = t.Warning
	}
	return kit.StatusRow(dot, t.FGSecondary, fmt.Sprintf("Matches %s (%d of %s)", resp.GetWords(), n, kit.Plural(len(resp.GetTools()), "tool", "tools")))
})

// hookForm adds or edits a shell hook.
var hookForm = component.New(func(c *state.Ctx, p hookDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	old := p.Dialog.Hook
	oldTimeout := ""
	if old.GetTimeout() > 0 {
		oldTimeout = strconv.Itoa(int(old.GetTimeout()))
	}
	var points []*hooksv1.Point
	for _, pt := range p.Hooks.GetDescribed() {
		if pt.GetShell() {
			points = append(points, pt)
		}
	}
	firstEvent := old.GetEvent()
	if firstEvent == "" && len(points) > 0 {
		firstEvent = points[0].GetName()
	}
	event, setEvent := state.UseState(c, firstEvent)
	command, setCommand := state.UseState(c, old.GetCommand())
	matcher, setMatcher := state.UseState(c, old.GetMatcher())
	timeout, setTimeout := state.UseState(c, oldTimeout)
	failClosed, setFailClosed := state.UseState(c, old.GetFailClosed())
	allow, setAllow := state.UseState(c, false)
	showPointInfo, setShowPointInfo := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	var point *hooksv1.Point
	for _, pt := range points {
		if pt.GetName() == event {
			point = pt
		}
	}
	svcs := p.Runtime.Services()
	save := func() {
		if svcs == nil || svcs.Hooks == nil || busy {
			return
		}
		cmd := strings.TrimSpace(command)
		if cmd == "" {
			setErrMsg("Enter a command.")
			return
		}
		secs, ok := hookSeconds(timeout)
		if !ok {
			setErrMsg("Timeout must be a number of seconds.")
			return
		}
		pattern, closed := strings.TrimSpace(matcher), failClosed
		if !point.GetTool() {
			pattern = ""
		}
		if !point.GetBlocking() {
			closed = false
		}
		var fields []string
		eventTo := ""
		if old != nil {
			if cmd != old.GetCommand() {
				fields = append(fields, "command")
			}
			if pattern != old.GetMatcher() {
				fields = append(fields, "matcher")
			}
			if secs != old.GetTimeout() {
				fields = append(fields, "timeout")
			}
			if closed != old.GetFailClosed() {
				fields = append(fields, "fail_closed")
			}
			if event != old.GetEvent() {
				eventTo = event
			}
			if len(fields) == 0 && eventTo == "" {
				p.OnClose()
				return
			}
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			var resp *hooksv1.ChangeResponse
			var err error
			if old == nil {
				resp, err = svcs.Hooks.Add(bg, &hooksv1.AddRequest{Event: event, Command: cmd, Matcher: pattern, Timeout: secs, FailClosed: closed, Allow: allow})
			} else {
				resp, err = svcs.Hooks.Edit(bg, &hooksv1.EditRequest{
					Event: old.GetEvent(), Command: old.GetCommand(), Fields: fields,
					To: cmd, Matcher: pattern, Timeout: secs, FailClosed: closed, EventTo: eventTo,
				})
			}
			if err != nil {
				setBusy(false)
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				p.OnNotice(capHookChangeNotice(resp))
			}
			p.OnClose()
		}()
	}

	var eventMeta []element.Node
	if point != nil {
		if point.GetAbout() != "" {
			eventMeta = append(eventMeta, component.Text(point.GetAbout(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		hasDetails := point.GetExample() != "" || len(point.GetAnswers()) > 0 || len(point.GetSites()) > 0
		if hasDetails {
			lbl := "Show event payload & responses"
			if showPointInfo {
				lbl = "Hide event details"
			}
			eventMeta = append(eventMeta, component.Row(component.Props{FlexShrink: style.Off},
				kit.PlainBtn("hook-form-point-info", lbl, t.Primary, true, func() { setShowPointInfo(!showPointInfo) }),
			))
			if showPointInfo {
				var infoLines []element.Node
				if len(point.GetSites()) > 0 {
					var sites []string
					for _, s := range point.GetSites() {
						parts := []string{}
						if s.GetBy() != "" {
							parts = append(parts, s.GetBy())
						}
						if s.GetWhen() != "" {
							parts = append(parts, s.GetWhen())
						}
						if len(parts) > 0 {
							sites = append(sites, strings.Join(parts, ": "))
						}
					}
					if len(sites) > 0 {
						infoLines = append(infoLines, component.Text("Fires: "+strings.Join(sites, "; "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
					}
				}
				if point.GetExample() != "" {
					infoLines = append(infoLines, component.Text("Example payload: "+point.GetExample(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				if len(point.GetAnswers()) > 0 {
					infoLines = append(infoLines, component.Text("Responses: "+strings.Join(point.GetAnswers(), " | "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				if len(infoLines) > 0 {
					eventMeta = append(eventMeta, kit.TintPanel(t, style.Primary, 2, 0,
						component.Col(component.Props{Width: style.Full, Gap: 0}, infoLines...),
					))
				}
			}
		}
	}
	setEventClear := func(v string) {
		setErrMsg("")
		setEvent(v)
	}
	setCommandClear := func(v string) {
		setErrMsg("")
		setCommand(v)
	}
	setMatcherClear := func(v string) {
		setErrMsg("")
		setMatcher(v)
	}
	setTimeoutClear := func(v string) {
		setErrMsg("")
		setTimeout(v)
	}
	eventCol := []element.Node{
		component.Text("Event", style.Style{FG: t.FGSecondary}),
		component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "hook-form-event", Width: style.Full, Material: style.Panel, Elevation: style.Flat},
				Value: state.Bind(event, setEventClear),
			},
			Choices: component.Choices[string]{
				Options: hookEventChoices(points),
				Filter:  component.Filter{Show: true, Placeholder: "Search events..."},
			},
		}),
	}
	eventCol = append(eventCol, eventMeta...)
	body := []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 0}, eventCol...),
		capHookTextArea(t, "hook-form-command", "Command", "e.g. ~/hooks/check.sh", command, setCommandClear, true, 1, 4, true, save),
	}
	if point.GetTool() {
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
			capHookTextArea(t, "hook-form-matcher", "Tool pattern", "Every tool", matcher, setMatcherClear, false, 1, 3, true, save),
			hookMatchNote(struct {
				Runtime *rt.Runtime
				Event   string
				Matcher string
			}{p.Runtime, event, strings.TrimSpace(matcher)}),
		))
	}
	body = append(body, hookFormInput(t, "hook-form-timeout", "Timeout in seconds", "Default", timeout, setTimeoutClear, false, 0, save))
	if point.GetBlocking() || old == nil {
		body = append(body, kit.Hairline(t, 1))
	}
	if point.GetBlocking() {
		body = append(body, kit.SettingRow(t, "Block on failure", "", "Blocks the call when the command fails or times out", hookFormSwitch("hook-form-block", failClosed, setFailClosed), false))
	}
	if old == nil {
		body = append(body, kit.SettingRow(t, "Allow now", "", "Hooks require approval before running", hookFormSwitch("hook-form-allow", allow, setAllow), false))
	}
	title := "Add hook"
	if old != nil {
		title = "Edit hook"
	}
	return hookFormDialog(t, "hook-form", title, "", busy, errMsg, p.OnClose, save, body)
})

// hookWebhookForm adds or edits an outbound webhook.
var hookWebhookForm = component.New(func(c *state.Ctx, p hookDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	old := p.Dialog.Webhook
	oldTimeout := ""
	if old.GetTimeout() > 0 {
		oldTimeout = strconv.Itoa(int(old.GetTimeout()))
	}
	url, setURL := state.UseState(c, old.GetUrl())
	name, setName := state.UseState(c, old.GetName())
	events, setEvents := state.UseState(c, old.GetEvents())
	matcher, setMatcher := state.UseState(c, old.GetMatcher())
	timeout, setTimeout := state.UseState(c, oldTimeout)
	secret, setSecret := state.UseState(c, "")
	clearSecret, setClearSecret := state.UseState(c, false)
	secretEnv, setSecretEnv := state.UseState(c, old.GetSecretEnv())
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	hasTool := false
	for _, pt := range p.Hooks.GetDescribed() {
		if pt.GetTool() && slices.Contains(events, pt.GetName()) {
			hasTool = true
		}
	}
	svcs := p.Runtime.Services()
	save := func() {
		if svcs == nil || svcs.Hooks == nil || busy {
			return
		}
		addr, label, pattern, env := strings.TrimSpace(url), strings.TrimSpace(name), strings.TrimSpace(matcher), strings.TrimSpace(secretEnv)
		if addr == "" {
			setErrMsg("Enter a URL.")
			return
		}
		if len(events) == 0 {
			setErrMsg("Select at least one event.")
			return
		}
		secs, ok := hookSeconds(timeout)
		if !ok {
			setErrMsg("Timeout must be a number of seconds.")
			return
		}
		if !hasTool {
			pattern = ""
		}
		var fields []string
		if old != nil {
			if addr != old.GetUrl() {
				fields = append(fields, "url")
			}
			if !slices.Equal(events, old.GetEvents()) {
				fields = append(fields, "events")
			}
			if label != old.GetName() {
				fields = append(fields, "name")
			}
			if pattern != old.GetMatcher() {
				fields = append(fields, "matcher")
			}
			if secs != old.GetTimeout() {
				fields = append(fields, "timeout")
			}
			if secret != "" || clearSecret {
				fields = append(fields, "secret")
			}
			if env != old.GetSecretEnv() {
				fields = append(fields, "secret_env")
			}
			if len(fields) == 0 {
				p.OnClose()
				return
			}
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			var resp *hooksv1.ChangeResponse
			var err error
			if old == nil {
				resp, err = svcs.Hooks.AddWebhook(bg, &hooksv1.AddWebhookRequest{
					Url: addr, Events: events, Name: label, Matcher: pattern, Timeout: secs, Secret: secret, SecretEnv: env,
				})
			} else {
				resp, err = svcs.Hooks.EditWebhook(bg, &hooksv1.EditWebhookRequest{
					Key: old.GetKey(), Fields: fields,
					Url: addr, Events: events, Name: label, Matcher: pattern, Timeout: secs, Secret: secret, SecretEnv: env,
				})
			}
			if err != nil {
				setBusy(false)
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				p.OnNotice(capHookChangeNotice(resp))
			}
			p.OnClose()
		}()
	}

	secretHint := "Optional"
	if old.GetSigned() && old.GetSecretEnv() == "" {
		secretHint = "Saved. Enter a new secret to replace it."
	}
	setURLClear := func(v string) {
		setErrMsg("")
		setURL(v)
	}
	setNameClear := func(v string) {
		setErrMsg("")
		setName(v)
	}
	setEventsClear := func(v []string) {
		setErrMsg("")
		setEvents(v)
	}
	setMatcherClear := func(v string) {
		setErrMsg("")
		setMatcher(v)
	}
	setSecretClear := func(v string) {
		setErrMsg("")
		setSecret(v)
	}
	setSecretEnvClear := func(v string) {
		setErrMsg("")
		setSecretEnv(v)
	}
	setTimeoutClear := func(v string) {
		setErrMsg("")
		setTimeout(v)
	}
	eventsH := capWebhookEventsHeight(vp.H)
	body := []element.Node{
		hookFormInput(t, "webhook-form-url", "URL", "https://", url, setURLClear, true, 0, save),
		hookFormInput(t, "webhook-form-name", "Name", "Optional", name, setNameClear, false, 0, save),
		component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text("Events", style.Style{FG: t.FGSecondary}),
			component.MultiSelect(component.MultiSelectProps[string]{
				Field: component.Field[[]string]{
					Props: component.Props{ID: "webhook-form-events", Width: style.Full, Height: style.Cells(eventsH), Material: style.Panel, Elevation: style.Flat},
					Value: state.Bind(events, setEventsClear),
				},
				Choices: component.Choices[string]{
					Options: hookEventChoices(p.Hooks.GetDescribed()),
					Filter:  component.Filter{Show: true, Placeholder: "Search events..."},
				},
			}),
		),
	}
	if hasTool {
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
			capHookTextArea(t, "webhook-form-matcher", "Tool pattern", "Every tool", matcher, setMatcherClear, false, 1, 3, true, save),
			hookMatchNote(struct {
				Runtime *rt.Runtime
				Event   string
				Matcher string
			}{p.Runtime, "", strings.TrimSpace(matcher)}),
		))
	}
	body = append(body,
		hookFormInput(t, "webhook-form-secret", "Signing secret", secretHint, secret, setSecretClear, false, '•', save),
		hookFormInput(t, "webhook-form-env", "Signing secret variable", "Optional, e.g. HOOK_SECRET", secretEnv, setSecretEnvClear, false, 0, save),
	)
	if old.GetSigned() && old.GetSecretEnv() == "" {
		body = append(body, kit.SettingRow(t, "Remove saved secret", "", "Requests are sent unsigned", hookFormSwitch("webhook-form-clear", clearSecret, setClearSecret), false))
	}
	body = append(body, hookFormInput(t, "webhook-form-timeout", "Timeout in seconds", "Default", timeout, setTimeoutClear, false, 0, save))
	title := "Add webhook"
	if old != nil {
		title = "Edit webhook"
	}
	return hookFormDialog(t, "webhook-form", title, "Posts agent events to a URL", busy, errMsg, p.OnClose, save, body)
})

func capWebhookEventsHeight(vpH int) int {
	if vpH <= 0 {
		return 6
	}
	return min(6, max(4, vpH/7))
}

func hookFormDialog(t style.Theme, id, title, subtitle string, busy bool, errMsg string, onClose, save func(), body []element.Node) element.Node {
	label := "Save"
	if busy {
		label = "Saving..."
	}
	if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       id + "-dialog",
		Title:    title,
		Subtitle: subtitle,
		MaxWidth: 72,
		OnClose:  onClose,
		Actions: []element.Node{
			kit.SecondaryBtn(id+"-cancel", "Cancel", style.ToneAuto, onClose),
			kit.PrimaryBtn(id+"-save", label, style.Primary, save),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
}

// hookSeconds parses a timeout; empty means the server default.
func hookSeconds(s string) (int32, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(s, 10, 32)
	return int32(n), err == nil && n > 0
}

type hookResultData struct {
	Test    *hooksv1.TestResponse
	Check   *hooksv1.CheckResponse
	Webhook *hooksv1.TestWebhookResponse
	Err     string
}

// hookResults runs a hook test or check and shows what came back.
var hookResults = component.New(func(c *state.Ctx, p hookDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	res, setRes := state.UseState[*hookResultData](c, nil)
	sampleTool, setSampleTool := state.UseState(c, "")
	samplePayload, setSamplePayload := state.UseState(c, "")
	runRev, setRunRev := state.UseState(c, 0)
	dlg := p.Dialog

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Hooks == nil {
			return nil
		}
		setRes(nil)
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		go func() {
			defer cancel()
			got := &hookResultData{}
			var err error
			switch dlg.Kind {
			case "check":
				got.Check, err = svcs.Hooks.Check(bg, &hooksv1.CheckRequest{})
			case "test-folder":
				got.Test, err = svcs.Hooks.TestFolder(bg, &hooksv1.TestFolderRequest{Name: dlg.Folder.GetName(), Event: dlg.Event})
			case "test-webhook":
				got.Webhook, err = svcs.Hooks.TestWebhook(bg, &hooksv1.TestWebhookRequest{Key: dlg.Webhook.GetKey(), Event: dlg.Event})
			default:
				got.Test, err = svcs.Hooks.Test(bg, &hooksv1.TestRequest{
					Event:   dlg.Hook.GetEvent(),
					Command: dlg.Hook.GetCommand(),
					Tool:    strings.TrimSpace(sampleTool),
					Payload: strings.TrimSpace(samplePayload),
				})
			}
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				got.Err = rt.DescribeError(err).Message
			}
			setRes(got)
		}()
		return func() { cancel() }
	}, state.On(dlg, runRev))

	title, sub, busy := "Test hook", hookPointTitle(p.Hooks, dlg.Hook.GetEvent()), "Running hook..."
	switch dlg.Kind {
	case "check":
		title, sub, busy = "Check hooks", "Allowed hooks run once with a sample event", "Checking hooks..."
	case "test-folder":
		title, sub = "Test "+dlg.Folder.GetTitle(), hookPointTitle(p.Hooks, dlg.Event)
	case "test-webhook":
		title, sub, busy = "Test "+dlg.Webhook.GetLabel(), hookPointTitle(p.Hooks, dlg.Event), "Sending sample event..."
	}

	var body []element.Node
	rerun := func() { setRunRev(runRev + 1) }
	if dlg.Kind == "test" && dlg.Hook != nil {
		if dlg.Hook.GetTool() {
			body = append(body, hookFormInput(t, "hook-test-tool", "Sample tool (optional)", "Default matching tool", sampleTool, setSampleTool, false, 0, rerun))
		}
		body = append(body, capHookTextArea(t, "hook-test-payload", "Custom JSON payload (optional)", `e.g. {"tool_name":"terminal"}`, samplePayload, setSamplePayload, false, 2, 6, false, rerun))
	}
	switch {
	case res == nil:
		body = append(body, kit.LoadingRow(t, busy))
	case res.Err != "":
		body = append(body, kit.StatusRow(t.Danger, t.FG, res.Err))
	case res.Webhook != nil:
		dot := t.Danger
		if res.Webhook.GetOk() {
			dot = t.Success
		} else if res.Webhook.GetPaused() {
			dot = t.Warning
		}
		body = append(body, kit.StatusRow(dot, t.FG, res.Webhook.GetSaid()))
	case res.Check != nil:
		checks := res.Check.GetChecks()
		if len(checks) == 0 {
			body = append(body, component.Text("No hooks to check.", style.Style{FG: t.FGSecondary}))
		}
		for i, ch := range checks {
			if i > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			dot, meta := t.Success, "no problems"
			if n := int(ch.GetProblems()); n > 0 {
				dot, meta = t.Danger, kit.Plural(n, "problem", "problems")
			}
			lines := []element.Node{kit.DotListRow(t, dot, ch.GetCommand(), meta, hookPointTitle(p.Hooks, ch.GetEvent()))}
			if ch.GetUnrunnable() != "" {
				lines = append(lines, hookResultText(t, ch.GetUnrunnable(), t.Danger))
			}
			if !ch.GetAllowed() {
				lines = append(lines, hookResultText(t, "Not allowed yet, so it was not run", t.Warning))
			}
			if ch.GetChanged() {
				lines = append(lines, hookResultText(t, "The script changed after it was approved", t.Warning))
			}
			if ch.GetOutput() == "invalid" {
				lines = append(lines, hookResultText(t, "The output is not valid JSON", t.Warning))
			}
			if ch.GetRun() != nil {
				lines = append(lines, renderHookRun(t, ch.GetRun())...)
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...))
		}
	default:
		runs := res.Test.GetRuns()
		if len(runs) == 0 {
			body = append(body, component.Text("No hooks ran.", style.Style{FG: t.FGSecondary}))
		}
		for i, ran := range runs {
			if i > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			lines := []element.Node{kit.ListRow(t, ran.GetCommand(), ran.GetTool(), "")}
			if ran.GetSkipped() != "" {
				lines = append(lines, hookResultText(t, ran.GetSkipped(), t.Warning))
			}
			if ran.GetRun() != nil {
				lines = append(lines, renderHookRun(t, ran.GetRun())...)
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...))
		}
	}
	var actions []element.Node
	if dlg.Kind == "test" {
		actions = append(actions, kit.SecondaryBtn("hook-test-run", "Run again", style.ToneAuto, rerun))
	}
	actions = append(actions, kit.PrimaryBtn("hook-result-done", "Done", style.Primary, p.OnClose))
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "hook-result-dialog",
		Title:    title,
		Subtitle: sub,
		MaxWidth: 80,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

func hookResultText(t style.Theme, s string, fg style.Color) element.Node {
	return component.Text(s, style.Style{FG: fg, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord})
}

// renderHookRun shows the exit status and output of one hook run.
func renderHookRun(t style.Theme, run *hooksv1.Run) []element.Node {
	status, fg := "Did not exit normally", t.Danger
	switch {
	case run.GetError() != "":
		status = run.GetError()
	case run.GetTimedOut():
		status = "Timed out"
	case run.GetExited():
		status = fmt.Sprintf("Exit code %d", run.GetExitCode())
		if run.GetExitCode() == 0 {
			fg = t.Success
		}
	}
	if took := run.GetTook().AsDuration().Round(time.Millisecond); took > 0 {
		status += " · " + took.String()
	}
	out := []element.Node{hookResultText(t, status, fg)}
	for _, part := range []struct{ label, text string }{
		{"Response", run.GetDirective()},
		{"Output", run.GetStdout()},
		{"Errors", run.GetStderr()},
	} {
		s := strings.TrimSpace(part.text)
		if s == "" || (part.label == "Output" && run.GetDirective() != "") {
			continue
		}
		if r := []rune(s); len(r) > 2000 {
			s = string(r[:2000]) + "..."
		}
		out = append(out, hookResultText(t, part.label+": "+s, t.FGSecondary))
	}
	return out
}

type hooksPanelProps struct {
	Runtime    *rt.Runtime
	Tab        string // "folders" or "webhooks"
	Hooks      *hooksv1.ListResponse
	OnOpen     func(*hookDialogState)
	OnConfirm  func(*capConfirmAction)
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// renderHooksPanel renders the hook folders and webhooks tabs.
func renderHooksPanel(t style.Theme, p hooksPanelProps) []element.Node {
	svcs := p.Runtime.Services()
	if svcs == nil || svcs.Hooks == nil {
		return nil
	}
	if p.Hooks == nil {
		return []element.Node{kit.LoadingRow(t, "Loading hooks...")}
	}
	call := func(fn func(context.Context) (*hooksv1.ChangeResponse, error)) {
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := fn(bg)
			if p.OnNotice == nil {
				return
			}
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
				return
			}
			p.OnNotice(capHookChangeNotice(resp))
		}()
	}
	// testBtn offers one sample event per subscribed event.
	testBtn := func(id string, events []string, run func(event string)) element.Node {
		if len(events) < 2 {
			return kit.SecondaryBtn(id, "Test", style.ToneAuto, func() { run(strings.Join(events, "")) })
		}
		var opts []kit.SplitOption
		for _, ev := range events {
			event := ev
			opts = append(opts, kit.SplitOption{ID: event, Label: hookPointTitle(p.Hooks, event), Run: func() { run(event) }})
		}
		return kit.SplitButton(kit.SplitButtonProps{ID: id, Label: "Test", OnDefault: func() { run(events[0]) }, Options: opts})
	}
	eventTitles := func(events []string) string {
		var out []string
		for _, ev := range events {
			out = append(out, hookPointTitle(p.Hooks, ev))
		}
		return strings.Join(out, ", ")
	}

	var out []element.Node
	if p.Tab == "webhooks" {
		var rows []element.Node
		for i, w := range p.Hooks.GetWebhooks() {
			hook := w
			dot := t.Success
			var descParts []string
			if evs := eventTitles(hook.GetEvents()); evs != "" {
				descParts = append(descParts, evs)
			}
			if hook.GetMatcherWords() != "" {
				descParts = append(descParts, hook.GetMatcherWords())
			}
			if hook.GetUrl() != "" && hook.GetUrl() != hook.GetLabel() {
				descParts = append(descParts, hook.GetUrl())
			}
			if hook.GetPaused() {
				dot = t.Warning
				if hook.GetPausedBy() != "" {
					descParts = append(descParts, "Paused: "+hook.GetPausedBy())
				}
			}
			if unfired := hook.GetUnfired(); len(unfired) > 0 {
				if dot == t.Success {
					dot = t.Warning
				}
				descParts = append(descParts, "Unfired events: "+eventTitles(unfired))
			}
			rows = append(rows, kit.DotListRow(t, dot, hook.GetLabel(), strings.ToLower(hook.GetState()), strings.Join(descParts, " · "),
				testBtn(fmt.Sprintf("wh-test-%d", i), hook.GetEvents(), func(event string) {
					p.OnOpen(&hookDialogState{Kind: "test-webhook", Webhook: hook, Event: event})
				}),
				kit.SecondaryBtn(fmt.Sprintf("wh-edit-%d", i), "Edit", style.ToneAuto, func() {
					p.OnOpen(&hookDialogState{Kind: "webhook", Webhook: hook})
				}),
				kit.SecondaryBtn(fmt.Sprintf("wh-rm-%d", i), "Remove", style.Danger, func() {
					p.OnConfirm(&capConfirmAction{
						ID:      "wh-rm-confirm",
						Title:   "Remove webhook " + hook.GetLabel() + "?",
						Message: "Events are no longer posted to " + hook.GetUrl() + ".",
						Label:   "Remove",
						Run: func() {
							call(func(ctx context.Context) (*hooksv1.ChangeResponse, error) {
								return svcs.Hooks.RemoveWebhook(ctx, &hooksv1.RemoveWebhookRequest{Key: hook.GetKey()})
							})
						},
					})
				}),
			))
		}
		if card := kit.GroupCard(t, "", "", nil, rows...); card != nil {
			return append(out, card)
		}
		return append(out, kit.EmptyState(t, "No webhooks", "Add a webhook to post agent events to a URL.", nil))
	}

	if !p.Hooks.GetFoldersOn() {
		out = append(out, kit.TintBar(t, style.Warning, 2,
			component.Text("Hook folders are turned off", style.Style{FG: t.Warning}),
			kit.PlainBtn("hf-configure", "Configure", t.Primary, true, func() {
				if p.OnNavigate != nil {
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: "hooks.shell.folders"})
				}
			}),
		))
	}
	var rows []element.Node
	for i, f := range p.Hooks.GetFolders() {
		folder := f
		name := folder.GetName()
		dot := t.Warning
		if folder.GetProblem() != "" || folder.GetFailing() {
			dot = t.Danger
		} else if folder.GetOff() {
			dot = t.FGDisabled
		} else if folder.GetChanged() || folder.GetApproval() == hooksv1.Approval_APPROVAL_CHANGED {
			dot = t.Warning
		} else if folder.GetRuns() {
			dot = t.Success
		}
		var descParts []string
		if folder.GetProblem() != "" {
			descParts = append(descParts, folder.GetProblem())
		} else if folder.GetFailing() && folder.GetLast().GetFailure() != "" {
			descParts = append(descParts, folder.GetLast().GetFailure())
		} else if folder.GetDescription() != "" {
			descParts = append(descParts, folder.GetDescription())
		} else if evs := eventTitles(folder.GetEvents()); evs != "" {
			descParts = append(descParts, evs)
		}
		if folder.GetCommand() != "" {
			descParts = append(descParts, "Command: "+folder.GetCommand())
		}
		if folder.GetPath() != "" {
			descParts = append(descParts, folder.GetPath())
		}
		if len(folder.GetNotes()) > 0 {
			descParts = append(descParts, strings.Join(folder.GetNotes(), "; "))
		}
		if len(folder.GetUnfired()) > 0 {
			descParts = append(descParts, "Unfired events: "+eventTitles(folder.GetUnfired()))
		}
		if last := folder.GetLast(); last != nil && last.GetRuns() > 0 {
			lastSummary := kit.Plural(int(last.GetRuns()), "run", "runs")
			if last.GetFailures() > 0 {
				lastSummary += fmt.Sprintf(" (%d failed)", last.GetFailures())
			}
			descParts = append(descParts, lastSummary)
		}
		var right []element.Node
		if folder.GetProblem() == "" {
			changed := folder.GetChanged() || folder.GetApproval() == hooksv1.Approval_APPROVAL_CHANGED
			allowBtn := func(btnLabel string) element.Node {
				return kit.SecondaryBtn(fmt.Sprintf("hf-allow-%d", i), btnLabel, style.Primary, func() {
					var details []string
					if folder.GetCommand() != "" {
						details = append(details, "Command: "+folder.GetCommand())
					}
					if folder.GetPath() != "" {
						details = append(details, "Folder: "+folder.GetPath())
					}
					if evs := eventTitles(folder.GetEvents()); evs != "" {
						details = append(details, "Events: "+evs)
					}
					msg := "Allows this hook folder to execute shell commands when its events fire."
					if len(details) > 0 {
						msg = strings.Join(details, "\n")
					}
					p.OnConfirm(&capConfirmAction{
						ID:      "hf-allow-confirm",
						Title:   btnLabel + " hook folder " + folder.GetTitle() + "?",
						Message: msg,
						Label:   btnLabel,
						Tone:    style.Primary,
						Run: func() {
							call(func(ctx context.Context) (*hooksv1.ChangeResponse, error) {
								return svcs.Hooks.AllowFolder(ctx, &hooksv1.FolderRequest{Name: name})
							})
						},
					})
				})
			}
			if !folder.GetAllowed() || changed {
				lbl := "Allow"
				if changed {
					lbl = "Re-allow"
				}
				right = append(right, allowBtn(lbl))
			}
			if folder.GetAllowed() {
				right = append(right, kit.SecondaryBtn(fmt.Sprintf("hf-rev-%d", i), "Revoke", style.ToneAuto, func() {
					call(func(ctx context.Context) (*hooksv1.ChangeResponse, error) {
						return svcs.Hooks.RevokeFolder(ctx, &hooksv1.FolderRequest{Name: name})
					})
				}))
			}
			right = append(right, testBtn(fmt.Sprintf("hf-test-%d", i), folder.GetEvents(), func(event string) {
				p.OnOpen(&hookDialogState{Kind: "test-folder", Folder: folder, Event: event})
			}))
		}
		right = append(right, hookFormSwitch(fmt.Sprintf("hf-on-%d", i), !folder.GetOff(), func(on bool) {
			call(func(ctx context.Context) (*hooksv1.ChangeResponse, error) {
				return svcs.Hooks.SwitchFolder(ctx, &hooksv1.SwitchFolderRequest{Name: name, On: on})
			})
		}))
		var metaParts []string
		if st := strings.ToLower(strings.TrimSpace(folder.GetState())); st != "" {
			metaParts = append(metaParts, st)
		}
		if from := strings.TrimSpace(folder.GetFrom()); from != "" {
			metaParts = append(metaParts, from)
		}
		rows = append(rows, kit.DotListRow(t, dot, folder.GetTitle(), strings.Join(metaParts, " · "), strings.Join(descParts, " · "), right...))
	}
	if card := kit.GroupCard(t, "", "", nil, rows...); card != nil {
		return append(out, card)
	}
	hint := ""
	if roots := p.Hooks.GetRoots(); len(roots) > 0 {
		hint = "Add a folder with a HOOK.yaml file to " + roots[0] + "."
	}
	return append(out, kit.EmptyState(t, "No hook folders", hint, nil))
}
