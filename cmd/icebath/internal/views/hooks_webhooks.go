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
	hooksv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// hooksWebhooks draws the webhooks tab: every address that gets the agent's events, each with its events, tools and signing, and
// adds, changes, tests and removes them.
var hooksWebhooks = m.Component(func(c *m.Ctx, p hooksTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	list := p.held.list
	// chose shows a webhook the form just added or changed, by its key.
	chose := func(key string) { p.move(hooksTabWebhooks, key) }
	add := func() { hooksWebhookSteps(nav, w, app, p.profile, list, nil, nil, chose) }
	edit := func(ctx context.Context, key string, fields []string, req *hooksv1.EditWebhookRequest) error {
		req.Profile, req.Key, req.Fields, req.RequestId = p.profile, key, fields, uuid.NewString()
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.ChangeResponse, error) {
			return hooksService(conn).EditWebhook(ctx, req)
		})
		if err == nil {
			hooksChanged(app, w, answer)
		}
		return err
	}
	return kit.Browse(kit.BrowseProps[*hooksv1.Webhook]{
		Page:   hooksFrame(w, p, run.Busy, append([]kit.Action{{Key: "n", Title: w.T("add"), Run: add}}, hooksCommon(w, nav, app, p)...)),
		ID:     "hooks-webhooks",
		Items:  list.GetWebhooks(),
		Choose: p.item,
		Empty: kit.EmptyProps{Loading: !p.ready, Problem: off(list == nil, p.held.gone), Title: w.T("No webhooks"),
			About:  w.T("A webhook sends the agent's events as JSON to an address you choose, for example each tool call to a service that records them."),
			Action: &kit.Action{Title: w.T("Add a webhook"), Run: add}},
		Row: func(hook *hooksv1.Webhook) kit.Row {
			tone := core.ToneGood
			switch {
			case hook.GetPaused():
				tone = core.ToneWarn
			case len(hook.GetUnfired()) > 0:
				tone = core.ToneInfo
			}
			return kit.Row{Key: hook.GetKey(), Title: hook.GetLabel(), Note: strings.Join(hooksEventTitles(list, hook.GetEvents()), ", "),
				Badge: hook.GetState(), Tone: tone, Dim: hook.GetPaused(),
				Find: strings.Join(append([]string{hook.GetUrl(), hook.GetName(), hook.GetMatcher()}, hook.GetEvents()...), " ")}
		},
		Detail: func(hook *hooksv1.Webhook) m.Node { return hooksWebhookDetail(th, w, list, hook) },
		Actions: func(hook *hooksv1.Webhook) []kit.Action {
			key := hook.GetKey()
			test := func() {
				start := func(event string) {
					run.Do(w.T("Webhooks"), func(ctx context.Context, conn core.Conn) error {
						answer, err := hooksService(conn).TestWebhook(ctx, &hooksv1.TestWebhookRequest{Profile: p.profile, Key: key, Event: event,
							RequestId: uuid.NewString()})
						if err != nil {
							return err
						}
						tone := core.ToneGood
						if !answer.GetOk() {
							tone = core.ToneError
						}
						if answer.GetPaused() {
							tone = core.ToneWarn
						}
						app.Notify(core.Note{Tone: tone, Title: w.T("Webhooks"), Text: answer.GetSaid(), Key: "webhook-test"})
						return nil
					})
				}
				events := hook.GetEvents()
				if len(events) < 2 {
					start("")
					return
				}
				options := make([]kit.Option, 0, len(events))
				for _, event := range events {
					options = append(options, kit.Option{Value: event, Title: hooksEventTitle(list, event), About: event})
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Pick(kit.PickProps{Title: w.T("Send a sample of which event?"), Options: options, Close: close,
						Submit: func(_ context.Context, event string) error {
							start(event)
							return nil
						}})
				})
			}
			return []kit.Action{
				{Key: "t", Title: w.T("test"), Main: true, Run: test},
				{Key: "e", Title: w.T("edit"), Run: func() { hooksWebhookSteps(nav, w, app, p.profile, list, hook, hook.GetEvents(), chose) }},
				{Key: "f", Title: w.T("tools"), Quiet: !hook.GetTool(), Off: off(!hook.GetTool(), w.T("None of its events fires for each tool call.")), Run: func() {
					nav.Ask(func(close func()) m.Node {
						return hooksMatcher(hooksMatcherProps{Profile: p.profile, Matcher: hook.GetMatcher(), Title: w.T("Tools for this webhook"),
							Close: close, Save: func(ctx context.Context, matcher string) error {
								return edit(ctx, key, []string{"matcher"}, &hooksv1.EditWebhookRequest{Matcher: matcher})
							}})
					})
				}},
				{Key: "c", Title: w.T("copy the address"), Run: func() {
					mcpCopy(app, clip, hook.GetUrl(), w.T("Copied webhook address to clipboard."))
				}},
				{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove the webhook %s?", hook.GetLabel()), Danger: true, Action: w.T("Remove"),
							About: w.T("The agent's events are no longer posted to %s.", hook.GetUrl()), Close: close,
							Run: func(ctx context.Context) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.ChangeResponse, error) {
									return hooksService(conn).RemoveWebhook(ctx, &hooksv1.RemoveWebhookRequest{Profile: p.profile, Key: key,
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

// hooksWebhookDetail draws one webhook in full: where it posts, the events and the tools it posts for, how it signs, and why it
// is paused.
func hooksWebhookDetail(th m.Theme, w *lang.Language, list *hooksv1.ListResponse, hook *hooksv1.Webhook) m.Node {
	var events []string
	for _, event := range hook.GetEvents() {
		events = append(events, hooksEventTitle(list, event)+"  "+event)
	}
	// The state says whether the webhook signs, except while it is paused.
	signed := ""
	switch {
	case hook.GetPaused() && hook.GetSigned():
		signed = w.T("Signed with a secret")
	case hook.GetPaused():
		signed = w.T("Not signed")
	}
	paused := ""
	if hook.GetPaused() {
		paused = w.T("Nothing is posted, as %s. Set it in the profile's .env file.", hook.GetPausedBy())
	}
	address := hook.GetUrl()
	if address == hook.GetLabel() {
		address = ""
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, hook.GetLabel(), address),
		kit.Facts([]kit.Fact{
			{Name: w.T("Paused"), Value: paused, Tone: core.ToneWarn},
			{Name: w.T("State"), Value: hook.GetState()},
			{Name: w.T("Address"), Value: hook.GetUrl(), Code: true},
			{Name: w.T("Name"), Value: hook.GetName()},
			{Name: w.T("Posts for"), Value: hook.GetMatcherWords()},
			{Name: w.T("Tool pattern"), Value: hook.GetMatcher(), Code: true},
			{Name: w.T("Times out after"), Value: off(hook.GetTimeout() > 0, kit.Took(time.Duration(hook.GetTimeout())*time.Second))},
			{Name: w.T("Signing"), Value: signed},
			{Name: w.T("Secret kept in"), Value: hook.GetSecretEnv(), Code: true},
			{Name: w.T("Never posts"), Value: w.List(hook.GetUnfired()...), Tone: core.ToneWarn},
		}),
		kit.Part(th, w.T("Events it posts"), kit.Items(th, core.ToneInfo, events...)),
	)
}

// hooksWebhookSteps adds a webhook, or changes hook when it is given, in two steps: the events it posts, marked from chosen at first,
// and then its address and the rest. Back on the second step shows the first again with the events marked there. chose hears the
// added or changed webhook by its key.
func hooksWebhookSteps(nav kit.Nav, w *lang.Language, app *core.App, profile string, list *hooksv1.ListResponse, hook *hooksv1.Webhook,
	chosen []string, chose func(key string)) {
	hooksWebhookEvents(nav, w, list, chosen, func(_ context.Context, events []string) error {
		hooksWebhookForm(nav, w, app, profile, list, hook, events, chose,
			func() { hooksWebhookSteps(nav, w, app, profile, list, hook, events, chose) })
		return nil
	})
}

// hooksWebhookEvents asks for the events a webhook posts, out of every event the profile has, with chosen marked at first, and passes
// the marked events to then.
func hooksWebhookEvents(nav kit.Nav, w *lang.Language, list *hooksv1.ListResponse, chosen []string,
	then func(ctx context.Context, events []string) error) {
	options := make([]kit.Option, 0, len(list.GetDescribed()))
	for _, point := range list.GetDescribed() {
		badge := ""
		if len(point.GetSites()) == 0 {
			badge = w.T("never fires")
		}
		options = append(options, kit.Option{Value: point.GetName(), Title: cmp.Or(point.GetTitle(), point.GetName()),
			About: kit.OneLine(point.GetAbout()), Group: cmp.Or(point.GetGroup(), w.T("Other events")), Badge: badge})
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Many(kit.ManyProps{Title: w.T("Events to post"), Options: options, Chosen: chosen, Action: w.T("Next"),
			About: w.T("Select the events to post."), Close: close,
			Submit: func(ctx context.Context, events []string) error {
				if len(events) == 0 {
					return errors.New(w.T("Mark at least one event."))
				}
				return then(ctx, events)
			}})
	})
}

// hooksWebhookForm asks for a webhook's address, name, tools, timeout and signing. It adds a webhook that posts events, or it changes
// hook when it is given, which then posts events. chose hears the added or changed webhook by its key, and back shows the step before
// it.
func hooksWebhookForm(nav kit.Nav, w *lang.Language, app *core.App, profile string, list *hooksv1.ListResponse, hook *hooksv1.Webhook,
	events []string, chose func(key string), back func()) {
	editing := hook != nil
	tool := slices.ContainsFunc(events, func(event string) bool { return hooksPoint(list, event).GetTool() })
	fields := []kit.Field{
		{Key: "url", Label: w.T("Address"), Hint: "https://", Value: hook.GetUrl(), Needed: true,
			Help: w.T("It may reference a saved value as ${NAME}.")},
		{Key: "name", Label: w.T("Name"), Value: hook.GetName(), Help: w.T("Leave it blank to label it with its address.")},
		{Key: "timeout", Label: w.T("Seconds it may take"), Hint: "10", Value: hooksSeconds(hook.GetTimeout())},
		{Key: "secret", Label: w.T("Signing secret"), Kind: kit.FieldSecret,
			Help: cmp.Or(off(editing && hook.GetSigned(), w.T("Leave it blank to keep the secret it has.")),
				w.T("With a secret, icebath signs each post, so the receiver can tell it came from icebath. Leave it blank to post unsigned."))},
		{Key: "secret_env", Label: w.T("Or the variable with the secret"), Value: hook.GetSecretEnv(), Hint: "HOOK_SECRET",
			Help: w.T("A variable in the profile's .env file. It wins over the secret above.")},
	}
	if tool {
		fields = slices.Insert(fields, 2, kit.Field{Key: "tools", Label: w.T("Tools it posts for"), Hint: "*", Value: hook.GetMatcher(),
			Help: w.T("Tool names joined by |, or * for every tool.")})
	}
	if editing && hook.GetSigned() {
		fields = append(fields, kit.Field{Key: "unsigned", Label: w.T("Stop signing it"), Kind: kit.FieldToggle, Value: "false"})
	}
	title, action := w.T("Add a webhook"), w.T("Add")
	if editing {
		title, action = w.T("Change the webhook %s", hook.GetLabel()), w.T("Save")
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: title, Action: action, Close: close, Fields: fields,
			Back: func() {
				close()
				back()
			},
			About: w.T("The webhook posts %s as JSON to the address.", w.List(hooksEventTitles(list, events)...)),
			Submit: func(ctx context.Context, values map[string]string) error {
				timeout, err := hooksParseSeconds(w, values["timeout"])
				if err != nil {
					return err
				}
				address, name := strings.TrimSpace(values["url"]), strings.TrimSpace(values["name"])
				matcher, secret, secretEnv := strings.TrimSpace(values["tools"]), values["secret"], strings.TrimSpace(values["secret_env"])
				if tool && matcher != "" {
					matched, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.MatchResponse, error) {
						return hooksService(conn).Match(ctx, &hooksv1.MatchRequest{Profile: profile, Matcher: matcher})
					})
					if err != nil {
						return err
					}
					if !matched.GetValid() {
						return errors.New(matched.GetProblem())
					}
				}
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*hooksv1.ChangeResponse, error) {
					service := hooksService(conn)
					if !editing {
						return service.AddWebhook(ctx, &hooksv1.AddWebhookRequest{Profile: profile, Url: address, Events: events, Name: name,
							Matcher: matcher, Timeout: timeout, Secret: secret, SecretEnv: secretEnv, RequestId: uuid.NewString()})
					}
					req := &hooksv1.EditWebhookRequest{Profile: profile, Key: hook.GetKey(), RequestId: uuid.NewString()}
					if !slices.Equal(events, hook.GetEvents()) {
						req.Fields, req.Events = append(req.Fields, "events"), events
					}
					if address != hook.GetUrl() {
						req.Fields, req.Url = append(req.Fields, "url"), address
					}
					if name != hook.GetName() {
						req.Fields, req.Name = append(req.Fields, "name"), name
					}
					if tool && matcher != hook.GetMatcher() {
						req.Fields, req.Matcher = append(req.Fields, "matcher"), matcher
					}
					if timeout != hook.GetTimeout() {
						req.Fields, req.Timeout = append(req.Fields, "timeout"), timeout
					}
					switch {
					case values["unsigned"] == "true":
						req.Fields = append(req.Fields, "secret")
					case secret != "":
						req.Fields, req.Secret = append(req.Fields, "secret"), secret
					}
					if secretEnv != hook.GetSecretEnv() {
						req.Fields, req.SecretEnv = append(req.Fields, "secret_env"), secretEnv
					}
					if len(req.Fields) == 0 {
						return nil, nil
					}
					return service.EditWebhook(ctx, req)
				})
				if err == nil && answer != nil {
					hooksChanged(app, w, answer)
					if key := answer.GetKey(); key != "" && chose != nil {
						chose(key)
					}
				}
				return err
			}})
	})
}
