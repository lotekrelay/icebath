package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type autoHookSecretInfo struct {
	Name   string
	URL    string
	Secret string
	Sender []string
}

func autoHookCopy(hk *webhooksv1.Hook) *webhooksv1.Hook {
	if hk == nil {
		return &webhooksv1.Hook{}
	}
	scheme := hk.GetScheme()
	if hk.GetUnsigned() {
		scheme = ""
	}
	return &webhooksv1.Hook{
		Name:            hk.GetName(),
		Description:     hk.GetDescription(),
		Events:          slices.Clone(hk.GetEvents()),
		Prompt:          hk.GetPrompt(),
		Skills:          slices.Clone(hk.GetSkills()),
		Deliver:         hk.GetDeliver(),
		DeliverOnly:     hk.GetDeliverOnly(),
		CronJob:         hk.GetCronJob(),
		Script:          hk.GetScript(),
		Filters:         hk.GetFilters(),
		CoalesceKey:     hk.GetCoalesceKey(),
		CoalesceWindow:  hk.GetCoalesceWindow(),
		CoalesceMaxWait: hk.GetCoalesceMaxWait(),
		Toolsets:        slices.Clone(hk.GetToolsets()),
		Restricted:      hk.GetRestricted(),
		Disabled:        hk.GetDisabled(),
		Unsigned:        hk.GetUnsigned(),
		Kind:            hk.GetKind(),
		Resources:       slices.Clone(hk.GetResources()),
		Changes:         slices.Clone(hk.GetChanges()),
		ResourceData:    hk.GetResourceData(),
		Scheme:          scheme,
		Writable:        slices.Clone(hk.GetWritable()),
		Mirror:          hk.GetMirror(),
	}
}

func autoHookKindInfo(kindName string, listed *webhooksv1.ListResponse) *webhooksv1.Kind {
	if listed == nil {
		return nil
	}
	for _, k := range listed.GetKinds() {
		if k.GetName() == kindName {
			return k
		}
	}
	if kindName == "" && len(listed.GetKinds()) > 0 {
		return listed.GetKinds()[0]
	}
	return nil
}

func autoHookKindPosted(hk *webhooksv1.Hook, listed *webhooksv1.ListResponse) bool {
	if hk == nil || hk.GetUnsigned() {
		return false
	}
	if k := autoHookKindInfo(hk.GetKind(), listed); k != nil {
		return k.GetPosted()
	}
	return true
}

func autoCoalesceMeta(win, maxWait int32) string {
	winStr := "default"
	if win > 0 {
		winStr = fmt.Sprintf("%ds", win)
	}
	maxStr := "default"
	if maxWait > 0 {
		maxStr = fmt.Sprintf("%ds", maxWait)
	}
	return fmt.Sprintf("window %s · max %s", winStr, maxStr)
}

func autoWebhookDeliveryMeta(d *webhooksv1.Delivery) string {
	code := ""
	if c := d.GetCode(); c > 0 && (c < 200 || c >= 300) {
		code = fmt.Sprintf("HTTP %d", c)
	}
	secret := ""
	if d.GetPrevious() {
		secret = "previous secret"
	}
	return autoMeta(d.GetStatus(), autoTime(d.GetAt()), code, secret)
}

func autoHookSchemeInfo(schemeName string, listed *webhooksv1.ListResponse) *webhooksv1.Scheme {
	if listed == nil || schemeName == "" {
		return nil
	}
	for _, s := range listed.GetSchemes() {
		if s.GetName() == schemeName {
			return s
		}
	}
	return nil
}

type autoHookFormDialogProps struct {
	Runtime *rt.Runtime
	Hook    *webhooksv1.Hook // nil for create, non-nil for edit
	Listed  *webhooksv1.ListResponse
	OnSaved func(hook *webhooksv1.Hook, secret string)
	OnClose func()
}

type autoHookFormState struct {
	name            string
	description     string
	kind            string
	action          string // "agent", "pass", "schedule"
	cronJob         string
	events          string
	prompt          string
	deliver         string
	mirror          bool
	skills          string
	restricted      bool
	toolsets        string
	writable        string
	filters         string
	script          string
	coalesceKey     string
	coalesceWindow  string
	coalesceMaxWait string
	unsigned        bool
	scheme          string
	secret          string
	resources       string
	changes         []string
	resourceData    bool
	disabled        bool
}

func autoHookFormInit(hk *webhooksv1.Hook, listed *webhooksv1.ListResponse) autoHookFormState {
	defaultKind := ""
	if listed != nil && len(listed.GetKinds()) > 0 {
		defaultKind = listed.GetKinds()[0].GetName()
	}
	if hk == nil {
		return autoHookFormState{
			kind:   defaultKind,
			action: "agent",
		}
	}
	action := "agent"
	if hk.GetCronJob() != "" {
		action = "schedule"
	} else if hk.GetDeliverOnly() {
		action = "pass"
	}
	winStr := ""
	if hk.GetCoalesceWindow() > 0 {
		winStr = strconv.Itoa(int(hk.GetCoalesceWindow()))
	}
	maxStr := ""
	if hk.GetCoalesceMaxWait() > 0 {
		maxStr = strconv.Itoa(int(hk.GetCoalesceMaxWait()))
	}
	k := hk.GetKind()
	if k == "" {
		k = defaultKind
	}
	return autoHookFormState{
		name:            hk.GetName(),
		description:     hk.GetDescription(),
		kind:            k,
		action:          action,
		cronJob:         hk.GetCronJob(),
		events:          strings.Join(hk.GetEvents(), ", "),
		prompt:          hk.GetPrompt(),
		deliver:         hk.GetDeliver(),
		mirror:          hk.GetMirror(),
		skills:          strings.Join(hk.GetSkills(), ", "),
		restricted:      hk.GetRestricted(),
		toolsets:        strings.Join(hk.GetToolsets(), ", "),
		writable:        strings.Join(hk.GetWritable(), "\n"),
		filters:         hk.GetFilters(),
		script:          hk.GetScript(),
		coalesceKey:     hk.GetCoalesceKey(),
		coalesceWindow:  winStr,
		coalesceMaxWait: maxStr,
		unsigned:        hk.GetUnsigned(),
		scheme:          hk.GetScheme(),
		resources:       strings.Join(hk.GetResources(), "\n"),
		changes:         slices.Clone(hk.GetChanges()),
		resourceData:    hk.GetResourceData(),
		disabled:        hk.GetDisabled(),
	}
}

// autoHookFormDialog creates or edits a webhook with full field coverage, validation, and optimistic-concurrency revision.
var autoHookFormDialog = component.New(func(c *state.Ctx, p autoHookFormDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	editing := p.Hook != nil
	f, setF := state.UseState(c, autoHookFormInit(p.Hook, p.Listed))
	tab, setTab := state.UseState(c, "core")
	formErr, setFormErr := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	reqIDRef := state.UseRef(c, rand.Text())
	svcs := p.Runtime.Services()

	upd := func(fn func(*autoHookFormState)) {
		next := f
		fn(&next)
		reqIDRef.Current = rand.Text()
		setF(next)
		if formErr != "" {
			setFormErr("")
		}
	}

	kindInfo := autoHookKindInfo(f.kind, p.Listed)
	isPosted := kindInfo == nil || kindInfo.GetPosted()

	submit := func() {
		if busy {
			return
		}
		if svcs == nil || svcs.Webhooks == nil {
			setFormErr("Webhooks service is unavailable.")
			return
		}
		name := strings.TrimSpace(f.name)
		if name == "" {
			setFormErr("Webhook name is required.")
			setTab("core")
			return
		}
		if f.action == "schedule" && strings.TrimSpace(f.cronJob) == "" {
			setFormErr("Select a cron job to trigger.")
			setTab("core")
			return
		}
		filters := strings.TrimSpace(f.filters)
		if filters != "" && !json.Valid([]byte(filters)) {
			setFormErr("Filter rules must be valid JSON.")
			setTab("filters")
			return
		}
		var coalWin, coalMax int32
		if s := strings.TrimSpace(f.coalesceWindow); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				setFormErr("Coalesce window must be a whole number of seconds.")
				setTab("filters")
				return
			}
			coalWin = int32(n)
		}
		if s := strings.TrimSpace(f.coalesceMaxWait); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				setFormErr("Coalesce max wait must be a whole number of seconds.")
				setTab("filters")
				return
			}
			coalMax = int32(n)
		}

		isAgent := f.action == "agent"
		isSchedule := f.action == "schedule"
		hook := &webhooksv1.Hook{
			Name:         name,
			Description:  strings.TrimSpace(f.description),
			Kind:         f.kind,
			Events:       autoParseCSV(f.events),
			DeliverOnly:  f.action == "pass",
			Script:       strings.TrimSpace(f.script),
			Filters:      filters,
			Unsigned:     f.unsigned,
			Resources:    autoParseLines(f.resources),
			Changes:      slices.Clone(f.changes),
			ResourceData: f.resourceData,
			Disabled:     f.disabled,
		}
		if isSchedule {
			hook.CronJob = f.cronJob
		} else {
			hook.Prompt = f.prompt
			hook.Deliver = strings.TrimSpace(f.deliver)
			hook.Mirror = f.mirror
		}
		if isAgent {
			hook.Skills = autoParseCSV(f.skills)
			hook.Restricted = f.restricted
			if f.restricted {
				hook.Toolsets = autoParseCSV(f.toolsets)
			}
			hook.Writable = autoParseLines(f.writable)
			hook.CoalesceKey = strings.TrimSpace(f.coalesceKey)
			hook.CoalesceWindow = coalWin
			hook.CoalesceMaxWait = coalMax
		}
		if !f.unsigned && isPosted {
			hook.Scheme = f.scheme
		}

		req := &webhooksv1.SaveRequest{
			Hook:      hook,
			RequestId: reqIDRef.Current,
		}
		if editing {
			req.Original = p.Hook.GetName()
			req.Revision = p.Hook.GetRevision()
		} else {
			req.Secret = strings.TrimSpace(f.secret)
		}

		hookSvc := svcs.Webhooks
		setBusy(true)
		setFormErr("")
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := hookSvc.Save(bg, req)
			if err != nil {
				setFormErr(rt.DescribeError(err).Message)
				return
			}
			p.OnClose()
			if p.OnSaved != nil {
				p.OnSaved(resp.GetHook(), resp.GetSecret())
			}
		}()
	}

	formTabs := kit.SegmentedBar("hook-form-tab", []kit.SegmentOption{
		{Label: "Core", Value: "core"},
		{Label: "Delivery & Agent", Value: "agent"},
		{Label: "Filters", Value: "filters"},
		{Label: "Auth & Subscriptions", Value: "auth"},
	}, tab, setTab)

	var body []element.Node
	if formErr != "" {
		body = append(body, autoErrorPanel(t, formErr))
	}

	switch tab {
	case "agent":
		if f.action != "schedule" {
			body = append(body, autoSwitchRow(t, "hook-f-mirror", "Mirror into receiving chat", "Add delivered messages to the chat so follow-up replies have context.", f.mirror, func(v bool) { upd(func(s *autoHookFormState) { s.mirror = v }) }))
		}
		if f.action == "agent" {
			body = append(body,
				autoField(t, "Skills (comma-separated)", autoGrowInput("hook-f-skills", f.skills, func(v string) { upd(func(s *autoHookFormState) { s.skills = v }) }, "e.g. github, triage", false, nil)),
				autoSwitchRow(t, "hook-f-restricted", "Restrict toolsets", "Allow only the toolsets listed below (empty disables all tools).", f.restricted, func(v bool) { upd(func(s *autoHookFormState) { s.restricted = v }) }),
			)
			if f.restricted {
				body = append(body, autoField(t, "Allowed toolsets (comma-separated)", autoGrowInput("hook-f-toolsets", f.toolsets, func(v string) { upd(func(s *autoHookFormState) { s.toolsets = v }) }, "e.g. web, files", false, nil)))
			}
			body = append(body, autoField(t, "Writable folders (one per line)", autoTextArea("hook-f-writable", f.writable, func(v string) { upd(func(s *autoHookFormState) { s.writable = v }) }, "/path/to/writable/dir", 2, false)))
		} else if f.action == "schedule" {
			body = append(body, component.Text("Agent skills, toolsets, and delivery settings come from the triggered cron job.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}

	case "filters":
		body = append(body,
			autoField(t, "Filter rules (JSON, optional)",
				autoTextArea("hook-f-filters", f.filters, func(v string) { upd(func(s *autoHookFormState) { s.filters = v }) }, `{"field": "action", "equals": "opened"}`, 3, false),
			),
			autoField(t, "Script (in profile scripts folder, optional)",
				autoGrowInput("hook-f-script", f.script, func(v string) { upd(func(s *autoHookFormState) { s.script = v }) }, "e.g. filter.py", false, nil),
			),
		)
		if f.action == "agent" {
			body = append(body,
				autoField(t, "Coalesce key (optional)",
					autoInput("hook-f-coalkey", f.coalesceKey, func(v string) { upd(func(s *autoHookFormState) { s.coalesceKey = v }) }, "e.g. pull_request.number", false, nil),
				),
				component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
					component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
						autoField(t, "Quiet window (seconds)", autoInput("hook-f-coalwin", f.coalesceWindow, func(v string) { upd(func(s *autoHookFormState) { s.coalesceWindow = v }) }, "Default", false, nil)),
					),
					component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
						autoField(t, "Max wait (seconds)", autoInput("hook-f-coalmax", f.coalesceMaxWait, func(v string) { upd(func(s *autoHookFormState) { s.coalesceMaxWait = v }) }, "Default", false, nil)),
					),
				),
			)
		}

	case "auth":
		if isPosted {
			body = append(body, autoSwitchRow(t, "hook-f-unsigned", "Accept unsigned localhost events", "Skip signature checks for requests from this machine only.", f.unsigned, func(v bool) { upd(func(s *autoHookFormState) { s.unsigned = v }) }))
			if !f.unsigned {
				var schemeChoices []component.Choice[string]
				if !editing || f.scheme == "" {
					lbl := "Default (generic)"
					if editing {
						lbl = "Keep current default"
					}
					schemeChoices = append(schemeChoices, component.Choice[string]{Item: component.Item{Label: lbl}, Value: ""})
				}
				for _, sc := range p.Listed.GetSchemes() {
					lbl := sc.GetTitle()
					if lbl == "" {
						lbl = sc.GetName()
					}
					schemeChoices = append(schemeChoices, component.Choice[string]{Item: component.Item{Label: lbl}, Value: sc.GetName()})
				}
				var schemeHint element.Node
				if sc := autoHookSchemeInfo(f.scheme, p.Listed); sc != nil {
					hint := sc.GetAbout()
					if sc.GetReplayable() {
						hint = autoMeta(hint, "Warning: this scheme does not include a timestamp to prevent replays.")
					}
					schemeHint = kit.TextOrNil(hint, style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord})
				}
				if len(schemeChoices) > 0 {
					body = append(body, autoField(t, "Signature scheme", component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "hook-f-scheme", Width: style.Full},
							Value: state.Bind(f.scheme, func(v string) { upd(func(s *autoHookFormState) { s.scheme = v }) }),
						},
						Choices:     component.Choices[string]{Options: schemeChoices},
						Placeholder: "Default",
					}), schemeHint))
				}
				if !editing {
					body = append(body, autoField(t, "Custom secret (optional)", component.Input(component.InputProps{
						Mask: '•',
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "hook-f-secret", Width: style.Full, Elevation: style.Flat},
								Value: state.Bind(f.secret, func(v string) { upd(func(s *autoHookFormState) { s.secret = v }) }),
							},
							Placeholder: "Leave empty to auto-generate one",
						},
					})))
				}
			}
		}
		if (kindInfo != nil && (len(kindInfo.GetChanges()) > 0 || !kindInfo.GetPosted())) || len(p.Hook.GetResources()) > 0 {
			body = append(body, autoField(t, "Subscription resources (one per line)",
				autoTextArea("hook-f-resources", f.resources, func(v string) { upd(func(s *autoHookFormState) { s.resources = v }) }, "e.g. me/messages", 2, false),
			))
			if kindInfo != nil && len(kindInfo.GetChanges()) > 0 {
				var boxes []element.Node
				for _, chItem := range kindInfo.GetChanges() {
					ch := chItem
					if ch == "" {
						continue
					}
					lbl := strings.ToUpper(ch[:1]) + ch[1:]
					boxes = append(boxes, component.Checkbox(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "hook-f-chg-" + ch, Label: lbl},
							Value: state.Bind(slices.Contains(f.changes, ch), func(on bool) {
								upd(func(s *autoHookFormState) {
									next := slices.DeleteFunc(slices.Clone(s.changes), func(x string) bool { return x == ch })
									if on {
										next = append(next, ch)
									}
									s.changes = next
								})
							}),
						},
					}))
				}
				body = append(body, autoField(t, "Change types", component.Row(component.Props{Gap: 2, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, boxes...)))
			}
			body = append(body, autoSwitchRow(t, "hook-f-resdata", "Include resource payload", "Include resource data in incoming notifications.", f.resourceData, func(v bool) { upd(func(s *autoHookFormState) { s.resourceData = v }) }))
		}

	default:
		body = append(body,
			autoField(t, "Name (lowercase letters, digits, hyphens, underscores)",
				autoInput("hook-new-name", f.name, func(v string) { upd(func(s *autoHookFormState) { s.name = v }) }, "e.g. github-ci", true, nil),
			),
			autoField(t, "Description (optional)",
				autoGrowInput("hook-f-desc", f.description, func(v string) { upd(func(s *autoHookFormState) { s.description = v }) }, "What this webhook handles", false, nil),
			),
		)
		if len(p.Listed.GetKinds()) > 1 {
			var kOpts []component.Choice[string]
			for _, k := range p.Listed.GetKinds() {
				lbl := k.GetTitle()
				if lbl == "" {
					lbl = k.GetName()
				}
				kOpts = append(kOpts, component.Choice[string]{Item: component.Item{Label: lbl}, Value: k.GetName()})
			}
			var kHint element.Node
			if kindInfo != nil && kindInfo.GetAbout() != "" {
				kHint = component.Text(kindInfo.GetAbout(), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord})
			}
			body = append(body, autoField(t, "Kind", component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "hook-f-kind", Width: style.Full},
					Value: state.Bind(f.kind, func(v string) { upd(func(s *autoHookFormState) { s.kind = v }) }),
				},
				Choices: component.Choices[string]{Options: kOpts},
			}), kHint))
		}
		actOpts := []kit.SegmentOption{
			{Label: "Run agent", Value: "agent"},
			{Label: "Deliver message", Value: "pass"},
		}
		if len(p.Listed.GetJobs()) > 0 || f.action == "schedule" {
			actOpts = append(actOpts, kit.SegmentOption{Label: "Run cron job", Value: "schedule"})
		}
		body = append(body, autoField(t, "Action", kit.SegmentedBar("hook-f-action", actOpts, f.action, func(v string) { upd(func(s *autoHookFormState) { s.action = v }) })))

		if f.action == "schedule" {
			var jOpts []component.Choice[string]
			hasSelected := false
			for _, j := range p.Listed.GetJobs() {
				if j.GetId() == f.cronJob {
					hasSelected = true
				}
				jOpts = append(jOpts, component.Choice[string]{
					Item:  component.Item{Label: autoMeta(j.GetName(), j.GetSchedule())},
					Value: j.GetId(),
				})
			}
			if f.cronJob != "" && !hasSelected {
				missingLbl := cmp.Or(p.Hook.GetCronTitle(), f.cronJob) + " (deleted)"
				jOpts = append([]component.Choice[string]{
					{Item: component.Item{Label: missingLbl}, Value: f.cronJob},
				}, jOpts...)
			}
			body = append(body, autoField(t, "Cron job", component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "hook-f-cron", Width: style.Full},
					Value: state.Bind(f.cronJob, func(v string) { upd(func(s *autoHookFormState) { s.cronJob = v }) }),
				},
				Choices:     component.Choices[string]{Options: jOpts},
				Placeholder: "Choose a cron job",
			})))
		} else {
			prLbl := "Prompt template (optional)"
			if f.action == "pass" {
				prLbl = "Message template (optional)"
			}
			body = append(body,
				autoField(t, prLbl, autoTextArea("hook-new-prompt", f.prompt, func(v string) { upd(func(s *autoHookFormState) { s.prompt = v }) }, "Summarize incoming event... Use {field.name} placeholders.", 3, false)),
				autoField(t, "Send output to (optional)",
					autoGrowInput("hook-f-deliver", f.deliver, func(v string) { upd(func(s *autoHookFormState) { s.deliver = v }) }, "Leave blank for notice, or enter room or file:~/events.md", false, nil),
					component.Text("Where responses go: defaults to notice; supports {field} templates.", style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
					deliverCheck(deliverCheckProps{Runtime: p.Runtime, Addresses: f.deliver}),
				),
			)
		}
		body = append(body,
			autoField(t, "Events (optional, comma-separated)",
				autoGrowInput("hook-new-events", f.events, func(v string) { upd(func(s *autoHookFormState) { s.events = v }) }, "push, pull_request (empty accepts all)", false, submit),
			),
			autoSwitchRow(t, "hook-f-enabled", "Enabled", "Disabled webhooks reject incoming events without deleting the route.", !f.disabled, func(v bool) { upd(func(s *autoHookFormState) { s.disabled = !v }) }),
		)
	}

	title, subtitle, submitLbl := "New webhook", "Create an inbound HTTP webhook route", "Create webhook"
	if editing {
		title = "Edit webhook " + p.Hook.GetName()
		subtitle = "Update webhook settings without losing its secret or history"
		submitLbl = "Save webhook"
	}
	if busy {
		submitLbl = "Saving..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "hook-new-modal",
		Title:     title,
		Subtitle:  subtitle,
		SubHeader: formTabs,
		MaxWidth:  76,
		OnClose:   p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("hook-new-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("hook-new-submit", submitLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type autoHookTestDialogProps struct {
	Runtime  *rt.Runtime
	Hook     *webhooksv1.Hook
	OnClose  func()
	OnNotice func(string)
}

// autoHookTestDialog sends a synthetic signed test event with custom event type and JSON payload.
var autoHookTestDialog = component.New(func(c *state.Ctx, p autoHookTestDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	initEv := ""
	if len(p.Hook.GetEvents()) > 0 {
		initEv = p.Hook.GetEvents()[0]
	}
	ev, setEv := state.UseState(c, initEv)
	payload, setPayload := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	formErr, setFormErr := state.UseState(c, "")
	result, setResult := state.UseState[*webhooksv1.TestResponse](c, nil)
	svcs := p.Runtime.Services()

	submit := func() {
		if busy {
			return
		}
		if svcs == nil || svcs.Webhooks == nil {
			setFormErr("Webhooks service is unavailable.")
			return
		}
		bodyStr := strings.TrimSpace(payload)
		if bodyStr != "" && !json.Valid([]byte(bodyStr)) {
			setFormErr("Payload must be valid JSON.")
			return
		}
		hookSvc := svcs.Webhooks
		reqID := rand.Text()
		setBusy(true)
		setFormErr("")
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := hookSvc.Test(bg, &webhooksv1.TestRequest{
				Name:      p.Hook.GetName(),
				Event:     strings.TrimSpace(ev),
				Payload:   bodyStr,
				RequestId: reqID,
			})
			if err != nil {
				setFormErr(rt.DescribeError(err).Message)
				return
			}
			setResult(resp)
			if p.OnNotice != nil {
				note := strings.TrimSpace(resp.GetNote())
				if note == "" {
					note = fmt.Sprintf("HTTP %d", resp.GetStatus())
				}
				p.OnNotice(fmt.Sprintf("%s test: %s", p.Hook.GetName(), note))
			}
		}()
	}

	var body []element.Node
	if formErr != "" {
		body = append(body, autoErrorPanel(t, formErr))
	}
	if len(p.Hook.GetEvents()) > 0 {
		var opts []component.Choice[string]
		for _, e := range p.Hook.GetEvents() {
			opts = append(opts, component.Choice[string]{Item: component.Item{Label: e}, Value: e})
		}
		body = append(body, autoField(t, "Event", component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "hook-test-event", Width: style.Full},
				Value: state.Bind(ev, setEv),
			},
			Choices: component.Choices[string]{Options: opts},
		})))
	} else {
		body = append(body, autoField(t, "Event (optional)", autoInput("hook-test-event", ev, setEv, "test", true, nil)))
	}
	body = append(body, autoField(t, "JSON payload (optional)", autoTextArea("hook-test-payload", payload, setPayload, `{"action": "opened"}`, 4, false)))

	if result != nil {
		tone := style.Success
		fg := t.Success
		if result.GetStatus() < 200 || result.GetStatus() >= 300 {
			tone = style.Danger
			fg = t.Danger
		}
		var resNodes []element.Node
		resNodes = append(resNodes, component.Text(autoMeta(fmt.Sprintf("HTTP %d", result.GetStatus()), result.GetNote()), style.Style{FG: fg, Attrs: style.Bold, TextWrap: style.WrapWord}))
		if ans := strings.TrimSpace(result.GetAnswer()); ans != "" {
			resNodes = append(resNodes, component.Text(ans, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		}
		body = append(body, kit.Hairline(t, 1), kit.TintPanel(t, tone, 2, 1, resNodes...))
	}

	submitLbl := "Send test"
	if busy {
		submitLbl = "Sending..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "hook-test-modal",
		Title:    "Test webhook " + p.Hook.GetName(),
		Subtitle: "Send a signed synthetic test event to this route",
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("hook-test-close", "Close", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("hook-test-submit", submitLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type autoHookCallsPanelProps struct {
	Runtime   *rt.Runtime
	OnOpenRun func(autoRunRef)
}

// autoHookCallsPanel streams webhook deliveries across all webhooks in the active profile.
var autoHookCallsPanel = component.New(func(c *state.Ctx, p autoHookCallsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	resp, setResp := state.UseState[*webhooksv1.DeliveriesResponse](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		setResp(nil)
		cli := p.Runtime.Client()
		if cli == nil {
			setResp(&webhooksv1.DeliveriesResponse{})
			return nil
		}
		df := cli.FollowWebhookDeliveries(p.Runtime.Ctx(), &webhooksv1.DeliveriesRequest{Name: ""}, setResp, icebath.FollowOptions{})
		return func() { df.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile))

	if resp == nil {
		return kit.LoadingRow(t, "Loading webhook calls...")
	}
	if len(resp.GetDeliveries()) == 0 {
		return kit.EmptyState(t, "No webhook calls yet", "Incoming calls across all webhooks appear here.", nil)
	}
	var rows []element.Node
	for _, item := range resp.GetDeliveries() {
		d := item
		dot := autoStateDot(t, d.GetStatus())
		if d.GetStatus() == "accepted" || d.GetStatus() == "received" {
			dot = t.Success
		}
		title := autoMeta(d.GetHook(), d.GetEvent())
		if title == "" {
			title = "Event"
		}
		var right []element.Node
		if d.GetRun() != "" && p.OnOpenRun != nil {
			right = append(right, kit.SecondaryBtn("hook-all-run-"+d.GetId(), "Run details", style.ToneAuto, func() {
				p.OnOpenRun(autoRunRef{Run: d.GetRun(), Title: d.GetHook()})
			}))
		}
		rows = append(rows, kit.DotListRow(t, dot, title, autoWebhookDeliveryMeta(d), d.GetReason(), right...))
	}
	return kit.GroupCard(t, "Recent webhook calls", kit.Plural(len(rows), "call", "calls"), nil, rows...)
})

type hookDetailDialogProps struct {
	Runtime          *rt.Runtime
	Hook             *webhooksv1.Hook
	Listed           *webhooksv1.ListResponse
	OnEdit           func()
	OnToggleDisabled func()
	OnRenew          func()
	OnRotate         func()
	OnOpenRun        func(autoRunRef)
	OnOpenSetting    func(string)
	OnOpenJob        func(string)
	OnClose          func()
	OnNotice         func(string)
}

// hookDetailDialog shows deliveries, signing setup, and full configuration of one webhook.
var hookDetailDialog = component.New(func(c *state.Ctx, p hookDetailDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	hk := p.Hook
	name := hk.GetName()
	tab, setTab := state.UseState(c, "deliveries")
	resp, setResp := state.UseState[*webhooksv1.DeliveriesResponse](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		setResp(nil)
		cli := p.Runtime.Client()
		if cli == nil {
			setResp(&webhooksv1.DeliveriesResponse{})
			return nil
		}
		df := cli.FollowWebhookDeliveries(p.Runtime.Ctx(), &webhooksv1.DeliveriesRequest{Name: name}, setResp, icebath.FollowOptions{})
		return func() { df.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile, name))

	var body []element.Node
	if hk.GetProblem() != "" {
		body = append(body, autoErrorPanel(t, hk.GetProblem()))
	}
	if hk.GetDeclared() || hk.GetManaged() != "" {
		msg := hk.GetManaged()
		if msg == "" {
			msg = "Declared in settings and cannot be edited here."
		}
		var setBtn element.Node
		if hk.GetSetting() != "" && p.OnOpenSetting != nil {
			setKey := hk.GetSetting()
			setBtn = kit.SecondaryBtn("hook-open-setting", "Open setting", style.ToneAuto, func() {
				p.OnClose()
				p.OnOpenSetting(setKey)
			})
		}
		body = append(body, autoWarnPanel(t, msg, setBtn))
	}
	if url := strings.TrimSpace(hk.GetUrl()); url != "" {
		body = append(body,
			kit.ListRow(t, "Endpoint URL", "", url,
				kit.SecondaryBtn("hook-copy-url", "Copy URL", style.ToneAuto, func() {
					if curApp != nil {
						_ = curApp.Clipboard().Write(url)
					}
					if p.OnNotice != nil {
						p.OnNotice("Webhook URL copied")
					}
				}),
			),
			kit.Hairline(t, 1),
		)
	}

	detailTabs := kit.SegmentedBar("hook-detail-tab", []kit.SegmentOption{
		{Label: "Deliveries", Value: "deliveries"},
		{Label: "Setup", Value: "setup"},
		{Label: "Config", Value: "config"},
	}, tab, setTab)

	switch tab {
	case "setup":
		var setupSections []element.Node
		if hk.GetPreviousUntil() != nil {
			setupSections = append(setupSections, autoWarnPanel(t, "Previous secret remains valid until "+autoTime(hk.GetPreviousUntil())+"."))
		}
		if len(hk.GetSender()) > 0 {
			var lines []string
			for i, step := range hk.GetSender() {
				lines = append(lines, fmt.Sprintf("%d. %s", i+1, step))
			}
			setupSections = append(setupSections, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				component.Text("Signing instructions", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
				component.Text(strings.Join(lines, "\n"), style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			))
		} else if hk.GetUnsigned() {
			setupSections = append(setupSections, component.Text("No signature required. Accepts events from localhost only.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		} else {
			setupSections = append(setupSections, component.Text("Managed automatically with the external service.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if sc := autoHookSchemeInfo(hk.GetScheme(), p.Listed); sc != nil {
			var sRows []element.Node
			sRows = append(sRows, kit.ListRow(t, "Signature scheme", sc.GetName(), autoMeta(sc.GetTitle(), sc.GetAbout())))
			if sc.GetReplayable() {
				sRows = append(sRows, kit.ListRow(t, "Replay protection", "None", "This signature scheme signs the body without a timestamp."))
			}
			setupSections = append(setupSections, autoDialogRows(t, sRows...))
		} else if hk.GetScheme() != "" {
			setupSections = append(setupSections, kit.ListRow(t, "Signature scheme", "", hk.GetScheme()))
		}
		if len(hk.GetDetails()) > 0 {
			setupSections = append(setupSections, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
				component.Text("Subscription status", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
				component.Text(strings.Join(hk.GetDetails(), "\n"), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			))
		}
		if node := autoDialogRows(t, setupSections...); node != nil {
			body = append(body, node)
		}

	case "config":
		var cfgRows []element.Node
		if hk.GetDescription() != "" {
			cfgRows = append(cfgRows, kit.ListRow(t, "Description", "", hk.GetDescription()))
		}
		actVal := "Run agent"
		var actBtn []element.Node
		if hk.GetCronJob() != "" {
			actVal = "Trigger cron job: " + autoMeta(hk.GetCronTitle(), hk.GetCronJob())
			if p.OnOpenJob != nil {
				jid := hk.GetCronJob()
				actBtn = append(actBtn, kit.SecondaryBtn("hook-open-job", "View job", style.ToneAuto, func() {
					p.OnClose()
					p.OnOpenJob(jid)
				}))
			}
		} else if hk.GetDeliverOnly() {
			actVal = "Deliver message directly (no agent)"
		}
		cfgRows = append(cfgRows, kit.ListRow(t, "Action", hk.GetKind(), actVal, actBtn...))
		evStr := "All events"
		if len(hk.GetEvents()) > 0 {
			evStr = strings.Join(hk.GetEvents(), ", ")
		}
		cfgRows = append(cfgRows, kit.ListRow(t, "Events", "", evStr))
		if hk.GetDeliverShown() != "" || hk.GetDeliver() != "" {
			cfgRows = append(cfgRows, kit.ListRow(t, "Delivery", func() string {
				if hk.GetMirror() {
					return "mirror on"
				}
				return ""
			}(), cmp.Or(hk.GetDeliverShown(), hk.GetDeliver())))
		}
		if pr := strings.TrimSpace(hk.GetPrompt()); pr != "" {
			cfgRows = append(cfgRows, kit.ListRow(t, "Prompt template", "", pr))
		}
		if hk.GetFilters() != "" {
			cfgRows = append(cfgRows, kit.ListRow(t, "Filters", "", hk.GetFilters()))
		}
		if hk.GetScript() != "" {
			cfgRows = append(cfgRows, kit.ListRow(t, "Script", "", hk.GetScript()))
		}
		if hk.GetCoalesceKey() != "" {
			cfgRows = append(cfgRows, kit.ListRow(t, "Coalescing", autoCoalesceMeta(hk.GetCoalesceWindow(), hk.GetCoalesceMaxWait()), "key: "+hk.GetCoalesceKey()))
		}
		var agentParts []string
		if len(hk.GetSkills()) > 0 {
			agentParts = append(agentParts, "skills: "+strings.Join(hk.GetSkills(), ", "))
		}
		if hk.GetRestricted() {
			if len(hk.GetToolsets()) == 0 {
				agentParts = append(agentParts, "toolsets: none")
			} else {
				agentParts = append(agentParts, "toolsets: "+strings.Join(hk.GetToolsets(), ", "))
			}
		}
		if len(hk.GetWritable()) > 0 {
			agentParts = append(agentParts, "writable: "+strings.Join(hk.GetWritable(), ", "))
		}
		if len(agentParts) > 0 {
			cfgRows = append(cfgRows, kit.ListRow(t, "Agent access", "", strings.Join(agentParts, "\n")))
		}
		if len(hk.GetResources()) > 0 || len(hk.GetChanges()) > 0 {
			subDesc := autoMeta(strings.Join(hk.GetResources(), ", "), strings.Join(hk.GetChanges(), ", "))
			if hk.GetResourceData() {
				subDesc = autoMeta(subDesc, "includes payload")
			}
			cfgRows = append(cfgRows, kit.ListRow(t, "Subscriptions", "", subDesc))
		}
		var metaParts []string
		if hk.GetCreated() != nil {
			metaParts = append(metaParts, "created "+autoTime(hk.GetCreated()))
		}
		if hk.GetAgent() != "" {
			metaParts = append(metaParts, "created by session "+hk.GetAgent())
		}
		if len(metaParts) > 0 {
			cfgRows = append(cfgRows, kit.ListRow(t, "Metadata", "", strings.Join(metaParts, " · ")))
		}
		body = append(body, autoDialogRows(t, cfgRows...))

	default:
		if resp == nil {
			body = append(body, kit.LoadingRow(t, "Loading deliveries..."))
		} else if len(resp.GetDeliveries()) == 0 {
			body = append(body, kit.EmptyState(t, "No events received", "Events sent to this webhook appear here.", nil))
		} else {
			var rows []element.Node
			for _, item := range resp.GetDeliveries() {
				d := item
				dot := autoStateDot(t, d.GetStatus())
				if d.GetStatus() == "accepted" || d.GetStatus() == "received" {
					dot = t.Success
				}
				title := d.GetEvent()
				if title == "" {
					title = "Event"
				}
				var right []element.Node
				if d.GetRun() != "" {
					right = append(right, kit.SecondaryBtn("hook-run-"+d.GetId(), "Run details", style.ToneAuto, func() {
						p.OnOpenRun(autoRunRef{Run: d.GetRun(), Title: name})
					}))
				}
				rows = append(rows, kit.DotListRow(t, dot, title, autoWebhookDeliveryMeta(d), d.GetReason(), right...))
			}
			body = append(body, autoDialogRows(t, rows...))
		}
	}

	listener := p.Listed.GetListener()
	hears := listener != nil && listener.GetListening() && listener.GetServed()
	statusLbl := "Not reachable"
	if hk.GetProblem() != "" {
		statusLbl = "Error"
	} else if hk.GetDisabled() {
		statusLbl = "Disabled"
	} else if hears {
		statusLbl = "Listening"
	}
	actionLbl := "Run agent"
	if hk.GetCronJob() != "" {
		actionLbl = "Run cron job"
	} else if hk.GetDeliverOnly() {
		actionLbl = "Deliver message"
	}
	subtitle := autoMeta(statusLbl, actionLbl)
	if hk.GetPreviousUntil() != nil {
		subtitle = "Previous secret accepted until " + autoTime(hk.GetPreviousUntil())
	} else if hk.GetDescription() != "" {
		subtitle = autoMeta(statusLbl, hk.GetDescription())
	}
	var actions []element.Node
	if p.OnEdit != nil {
		actions = append(actions, kit.SecondaryBtn("hook-detail-edit", "Edit", style.ToneAuto, p.OnEdit))
	}
	if p.OnToggleDisabled != nil {
		lbl := "Disable"
		if hk.GetDisabled() {
			lbl = "Enable"
		}
		actions = append(actions, kit.SecondaryBtn("hook-detail-toggle", lbl, style.ToneAuto, p.OnToggleDisabled))
	}
	if p.OnRenew != nil {
		actions = append(actions, kit.SecondaryBtn("hook-detail-renew", "Renew", style.ToneAuto, p.OnRenew))
	}
	if p.OnRotate != nil {
		actions = append(actions, kit.SecondaryBtn("hook-rotate", "Rotate secret", style.ToneAuto, p.OnRotate))
	}
	actions = append(actions, kit.PrimaryBtn("hook-detail-done", "Done", style.Primary, p.OnClose))
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "hook-detail-modal",
		Title:     name,
		Subtitle:  subtitle,
		SubHeader: detailTabs,
		MaxWidth:  80,
		OnClose:   p.OnClose,
		Actions:   actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})
