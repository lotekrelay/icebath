package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	webhooksv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/webhooks/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/webhooks/v1/webhooksv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// webhooksView lists the profile's webhooks, the addresses another service posts events to, with the events they received.
func webhooksView() View {
	return View{
		Target: "webhooks", Title: "Webhooks", About: "Addresses other services post events to, which run the agent, deliver a message or fire a job",
		Group: GroupAutomate, Words: "hook http event post incoming signing secret rotate listener",
		Render: func(open Open) m.Node { return webhooksPage(open) },
	}
}

// The tabs in the webhooks view.
const (
	webhooksTabHooks  = "hooks"
	webhooksTabEvents = "events"
)

// webhooksOpening is what a webhooks view is asked to show when it opens.
type webhooksOpening struct {
	// profile is the profile an "@profile" prefix asks about, blank for the window's profile
	profile string
	// tab is the tab to show, and ref is the webhook it is about
	tab, ref string
	// create opens the form for a new webhook with ref as its name
	create bool
}

// webhooksOpen reads a webhooks view's opening argument, which uses the /webhooks syntax: an optional "@profile", then a verb and the
// target webhook.
func webhooksOpen(argument string) webhooksOpening {
	rest := strings.TrimSpace(argument)
	opening := webhooksOpening{tab: webhooksTabHooks}
	if strings.HasPrefix(rest, "@") {
		opening.profile, rest, _ = strings.Cut(rest[1:], " ")
		rest = strings.TrimSpace(rest)
	}
	verb, tail, _ := strings.Cut(rest, " ")
	first, _, _ := strings.Cut(strings.TrimSpace(tail), " ")
	switch strings.ToLower(verb) {
	case "", "list":
	case "events":
		opening.tab, opening.ref = webhooksTabEvents, first
	case "add", "create":
		opening.ref, opening.create = first, true
	case "show", "edit", "enable", "disable", "test", "sign", "rotate", "renew", "remove", "rm", "delete":
		opening.ref = first
	default:
		opening.ref = verb
	}
	return opening
}

// webhooksDeliveryState says in a word or two what happened to an event, and the tone for its mark.
func webhooksDeliveryState(w *lang.Language, status string) (string, core.Tone) {
	switch status {
	case "received":
		return w.T("received"), core.ToneInfo
	case "accepted":
		return w.T("accepted"), core.ToneGood
	case "delivered":
		return w.T("delivered"), core.ToneGood
	case "coalesced":
		return w.T("grouped"), core.ToneInfo
	case "held":
		return w.T("held while paused"), core.ToneWarn
	case "ignored":
		return w.T("ignored"), core.ToneInfo
	case "duplicate":
		return w.T("duplicate"), core.ToneInfo
	case "refused":
		return w.T("refused"), core.ToneError
	case "failed":
		return w.T("failed"), core.ToneError
	}
	return status, core.ToneInfo
}

// webhooksListener says whether events reach the profile's webhooks: in a few words for the view's note, in a sentence for a webhook's
// detail, and the tone for both.
func webhooksListener(w *lang.Language, listener *webhooksv1.Listener) (string, string, core.Tone) {
	switch {
	case listener == nil:
		return "", "", core.ToneInfo
	case !listener.GetEnabled():
		return w.T("Listener off"), w.T("The listener is off, so no event arrives."), core.ToneError
	case !listener.GetListening():
		return w.T("Not listening"), cmp.Or(listener.GetProblem(), w.T("No icebath process listens for events yet.")), core.ToneError
	case !listener.GetServed():
		return w.T("Listening, not served"), w.T("Listening at %s, but no icebath process serves this profile's events.", listener.GetAddress()),
			core.ToneWarn
	}
	return w.T("Listening at %s", listener.GetAddress()), w.T("Listening at %s.", listener.GetAddress()), core.ToneGood
}

// webhooksPage draws the webhooks view: the webhooks and the listener that receives their events, or the events they received.
var webhooksPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	opening := m.UseMemo(c, func() webhooksOpening { return webhooksOpen(open.Argument) }, open.Argument)
	profile := opening.profile
	tab, setTab := m.UseState(c, opening.tab)
	chosen, setChosen := m.UseState(c, "")
	first := ""
	if opening.tab == webhooksTabEvents {
		first = opening.ref
	}
	filter, setFilter := m.UseState(c, first)
	seq, bump := m.UseUpdater(c, 0)
	ended, hear := cronEnded(c)
	eventsEnded, hearEvents := cronEnded(c)
	listed, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*webhooksv1.ListResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowWebhooks(ctx, &webhooksv1.ListRequest{Profile: profile}, each, icebath.FollowOptions{Events: hear}).Stop
	}, profile)
	events, eventsReady := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*webhooksv1.DeliveriesResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowWebhookDeliveries(ctx, &webhooksv1.DeliveriesRequest{Profile: profile}, each, icebath.FollowOptions{Events: hearEvents}).Stop
	}, profile)
	hooks := listed.GetHooks()
	deliveries := events.GetDeliveries()
	kinds := map[string]*webhooksv1.Kind{}
	for _, kind := range listed.GetKinds() {
		kinds[kind.GetName()] = kind
	}
	schemes := map[string]*webhooksv1.Scheme{}
	for _, scheme := range listed.GetSchemes() {
		schemes[scheme.GetName()] = scheme
	}

	saved := func(answer *webhooksv1.SaveResponse) {
		hook := answer.GetHook()
		setChosen(hook.GetName())
		setTab(webhooksTabHooks)
		bump(func(n int) int { return n + 1 })
		if answer.GetSecret() != "" {
			nav.Ask(func(close func()) m.Node {
				return webhooksSecret(webhooksSecretProps{Hook: hook, Secret: answer.GetSecret(), Close: close})
			})
		}
	}
	editor := func(hook *webhooksv1.Hook, name string) {
		nav.Ask(func(close func()) m.Node {
			return webhooksEditor(webhooksEditorProps{Hook: hook, Name: name, Listed: listed, Profile: profile, Saved: saved, Close: close})
		})
	}
	// toggle turns a webhook on or off and says which it did.
	toggle := func(hook *webhooksv1.Hook, off bool) {
		next := proto.CloneOf(hook)
		next.Disabled = off
		said := w.T("Turned %s on.", hook.GetName())
		if off {
			said = w.T("Turned %s off.", hook.GetName())
		}
		run.Do(w.T("Webhooks"), func(ctx context.Context, conn core.Conn) error {
			_, err := webhooksv1connect.NewWebhooksServiceClient(conn).Save(ctx, &webhooksv1.SaveRequest{Profile: profile, Original: hook.GetName(),
				Hook: next, Revision: hook.GetRevision(), RequestId: uuid.NewString()})
			if err == nil {
				cronSaid(app, w.T("Webhooks"), said)
			}
			return err
		})
	}
	started := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if started.Current || !ready || !opening.create {
			return nil
		}
		started.Current = true
		editor(nil, opening.ref)
		return nil
	}, ready)

	note, listening, heard := webhooksListener(w, listed.GetListener())
	frame := kit.PageProps{Title: w.T("Webhooks"), Close: open.Close, Busy: run.Busy, Tab: tab, OnTab: setTab, Note: cronJoin(runsProfileNote(w, profile), note),
		Tabs: []kit.Tab{
			{ID: webhooksTabHooks, Title: w.T("Webhooks"), Count: len(hooks)},
			{ID: webhooksTabEvents, Title: w.T("Events")},
		},
		Actions: []kit.Action{
			{Key: "n", Title: w.T("new webhook"), Run: func() { editor(nil, "") }},
			{Key: "l", Title: w.T("listener"), Run: func() { nav.Setting("webhook_listener") }},
			{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("webhooks") }},
		}}

	if tab == webhooksTabEvents {
		shown := deliveries
		if filter != "" {
			shown = nil
			for _, delivery := range deliveries {
				if delivery.GetHook() == filter {
					shown = append(shown, delivery)
				}
			}
		}
		page := frame
		page.Note = w.N(len(shown), "%d event", "%d events", len(shown))
		page.Actions = []kit.Action{{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("webhooks") }}}
		if filter != "" {
			page.Note = cronJoin(w.T("For %s", filter), page.Note)
			page.Actions = append(page.Actions, kit.Action{Key: "F", Title: w.T("every webhook"), Run: func() { setFilter("") }})
		}
		if !eventsReady {
			return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: eventsEnded == "", Problem: eventsEnded}))
		}
		return kit.Browse(kit.BrowseProps[*webhooksv1.Delivery]{
			Page: page, ID: "webhooks-events", Items: shown,
			Empty: kit.EmptyProps{Title: w.T("No events yet"),
				About: w.T("Each event a service posts to a webhook shows here, along with how icebath handled it.")},
			Row: func(delivery *webhooksv1.Delivery) kit.Row {
				state, tone := webhooksDeliveryState(w, delivery.GetStatus())
				return kit.Row{Key: delivery.GetId(), Title: cronJoin(delivery.GetHook(), cmp.Or(delivery.GetEvent(), w.T("event"))),
					Note: cronJoin(state, kit.OneLine(delivery.GetReason())), Badge: cronClock(w, delivery.GetAt()), Tone: tone,
					Dim: delivery.GetStatus() == "ignored" || delivery.GetStatus() == "duplicate", Group: kit.Day(w, kit.At(delivery.GetAt())),
					Find: delivery.GetRun() + " " + delivery.GetStatus()}
			},
			Detail: func(delivery *webhooksv1.Delivery) m.Node {
				state, tone := webhooksDeliveryState(w, delivery.GetStatus())
				code, scheme := "", delivery.GetScheme()
				if delivery.GetCode() > 0 {
					code = w.T("HTTP %d", delivery.GetCode())
				}
				if found := schemes[scheme]; found != nil {
					scheme = cmp.Or(found.GetTitle(), scheme)
				}
				if delivery.GetPrevious() {
					scheme = w.T("%s, with the previous secret", scheme)
				}
				if delivery.GetScheme() == "" {
					scheme = w.T("Not signed")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cronJoin(delivery.GetHook(), cmp.Or(delivery.GetEvent(), w.T("event"))), cronAt(w, delivery.GetAt())),
					kit.Facts([]kit.Fact{
						{Name: w.T("Outcome"), Value: w.Capital(state), Tone: tone},
						{Name: w.T("Why"), Value: delivery.GetReason()},
						{Name: w.T("Answered with"), Value: code},
						{Name: w.T("Signature"), Value: scheme},
						{Name: w.As("noun", "Run"), Value: delivery.GetRun(), Code: true},
						{Name: w.T("ID"), Value: delivery.GetId(), Code: true},
					}),
				)
			},
			Actions: func(delivery *webhooksv1.Delivery) []kit.Action {
				ran, hook := delivery.GetRun(), delivery.GetHook()
				return []kit.Action{
					{Key: "enter", Title: w.T("show the run"), Main: true, Off: off(ran == "", w.T("The event did not start a run.")),
						Run: func() { nav.Open("runs", ran) }},
					{Key: "o", Title: w.T("show the webhook"), Off: off(!slices.ContainsFunc(hooks, func(h *webhooksv1.Hook) bool { return h.GetName() == hook }),
						w.T("The webhook was removed.")), Run: func() {
						setChosen(hook)
						setTab(webhooksTabHooks)
					}},
				}
			},
		})
	}

	if !ready {
		return kit.Page(frame, kit.Empty(kit.EmptyProps{Loading: ended == "", Problem: ended}))
	}
	return m.Box(m.Props{Key: "webhooks-" + strconv.Itoa(seq), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*webhooksv1.Hook]{
		Page: frame, ID: "webhooks", Items: hooks, Choose: cmp.Or(chosen, opening.ref),
		Chosen: func(hook *webhooksv1.Hook) { setChosen(hook.GetName()) },
		Empty: kit.EmptyProps{Title: w.T("No webhooks"),
			About: w.T("A webhook is an address another service posts events to, such as a push or a payment. Each event runs the agent, " +
				"delivers a message, or fires a scheduled job."),
			Action: &kit.Action{Title: w.T("New webhook"), Run: func() { editor(nil, "") }}},
		Row: func(hook *webhooksv1.Hook) kit.Row {
			row := kit.Row{Key: hook.GetName(), Title: hook.GetName(), Note: cronJoin(kit.OneLine(hook.GetDescription()), hook.GetDeliverShown()),
				Tone: core.ToneGood, Find: strings.Join(hook.GetEvents(), " ") + " " + hook.GetKind()}
			switch {
			case hook.GetProblem() != "":
				row.Tone, row.Badge = core.ToneError, w.T("problem")
			case hook.GetDisabled():
				row.Tone, row.Dim, row.Badge = core.ToneInfo, true, w.T("off")
			case hook.GetDeclared():
				row.Badge = w.T("in settings")
			}
			return row
		},
		Detail: func(hook *webhooksv1.Hook) m.Node {
			var recent []string
			var tones []core.Tone
			for _, delivery := range deliveries {
				if delivery.GetHook() == hook.GetName() && len(recent) < 5 {
					state, tone := webhooksDeliveryState(w, delivery.GetStatus())
					recent = append(recent, cronJoin(cmp.Or(delivery.GetEvent(), w.T("event")), state, cronFrom(w, delivery.GetAt())))
					tones = append(tones, tone)
				}
			}
			lines := make([]m.Node, 0, len(recent))
			for n, line := range recent {
				lines = append(lines, m.Box(m.Props{Key: strconv.Itoa(n)}, kit.Items(th, tones[n], line)))
			}
			return webhooksDetail(webhooksDetailProps{Hook: hook, Kind: kinds[hook.GetKind()], Scheme: schemes[hook.GetScheme()], Recent: lines,
				Listener: listening, Heard: heard})
		},
		Actions: func(hook *webhooksv1.Hook) []kit.Action {
			name, managed := hook.GetName(), hook.GetManaged()
			if managed == "" && hook.GetDeclared() {
				managed = w.T("This webhook is declared in the settings at %s, so it changes there.", hook.GetSetting())
			}
			kind := kinds[hook.GetKind()]
			acts := []kit.Action{
				{Key: "enter", Title: w.T("events"), Main: true, Run: func() {
					setFilter(name)
					setTab(webhooksTabEvents)
				}},
				{Key: "e", Title: w.T("edit"), Off: managed, Run: func() { editor(hook, "") }},
			}
			if hook.GetDisabled() {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("turn on"), Off: managed, Run: func() {
					toggle(hook, false)
				}})
			} else {
				acts = append(acts, kit.Action{Key: "space", Title: w.T("turn off"), Off: managed, Run: func() {
					toggle(hook, true)
				}})
			}
			acts = append(acts,
				kit.Action{Key: "t", Title: w.T("test"), Run: func() {
					event := "test"
					if len(hook.GetEvents()) > 0 {
						event = hook.GetEvents()[0]
					}
					nav.Ask(func(close func()) m.Node {
						return kit.Form(kit.FormProps{Title: w.T("Test %s", name), Action: w.T("Send"), Close: close,
							About: w.T("icebath signs a test event like a sender does, posts it to the webhook, and the webhook handles it like any other event."),
							Fields: []kit.Field{
								{Key: "event", Label: w.T("Event type"), Hint: event},
								{Key: "payload", Label: w.T("Payload"), Kind: kit.FieldLong, Hint: `{"action": "opened"}`,
									Help: w.T("JSON. Leave it blank to send a small test payload.")},
							},
							Submit: func(ctx context.Context, values map[string]string) error {
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*webhooksv1.TestResponse, error) {
									return webhooksv1connect.NewWebhooksServiceClient(conn).Test(ctx, &webhooksv1.TestRequest{Profile: profile, Name: name,
										Event: strings.TrimSpace(values["event"]), Payload: strings.TrimSpace(values["payload"]), RequestId: uuid.NewString()})
								})
								if err != nil {
									return err
								}
								text := strings.TrimSpace(strings.Join([]string{w.T("The webhook answered with HTTP %d.", answer.GetStatus()), answer.GetAnswer(),
									answer.GetNote()}, "\n\n"))
								nav.Ask(func(done func()) m.Node {
									return kit.Show(kit.ShowProps{Title: w.T("Test result for %s", name), Text: text, Failed: answer.GetStatus() >= 400, Close: done})
								})
								return nil
							}})
					})
				}},
				kit.Action{Key: "r", Title: w.T("rename"), Off: managed, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", name), Value: name, Action: w.T("Rename"), Close: close,
							About: w.T("The webhook's address changes with its name, so every sender needs the new address."),
							Submit: func(ctx context.Context, to string) error {
								to = strings.TrimSpace(to)
								if to == "" {
									return errors.New(w.T("Give the webhook a name."))
								}
								next := proto.CloneOf(hook)
								next.Name = to
								answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*webhooksv1.SaveResponse, error) {
									return webhooksv1connect.NewWebhooksServiceClient(conn).Save(ctx, &webhooksv1.SaveRequest{Profile: profile, Original: name,
										Hook: next, Revision: hook.GetRevision(), RequestId: uuid.NewString()})
								})
								if err == nil {
									cronSaid(app, w.T("Webhooks"), w.T("Renamed %[1]s to %[2]s.", name, answer.GetHook().GetName()))
									saved(answer)
								}
								return err
							}})
					})
				}},
				kit.Action{Key: "K", Title: w.T("rotate the secret"), Off: off(hook.GetUnsigned(), w.T("The webhook takes unsigned events, so it has no secret.")),
					Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Rotate the secret for %s?", name), Action: w.T("Rotate"), Close: close,
								About: w.T("You get a new secret, shown once. The old one keeps working for a while, so you have time to give senders the new one."),
								Run: func(ctx context.Context) error {
									answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*webhooksv1.SaveResponse, error) {
										return webhooksv1connect.NewWebhooksServiceClient(conn).Rotate(ctx, &webhooksv1.NameRequest{Profile: profile, Name: name,
											RequestId: uuid.NewString()})
									})
									if err == nil {
										saved(answer)
									}
									return err
								}})
						})
					}},
			)
			if kind.GetRenews() {
				acts = append(acts, kit.Action{Key: "u", Title: w.T("renew"), Run: func() {
					run.Do(w.T("Webhooks"), func(ctx context.Context, conn core.Conn) error {
						answer, err := webhooksv1connect.NewWebhooksServiceClient(conn).Renew(ctx, &webhooksv1.NameRequest{Profile: profile, Name: name,
							RequestId: uuid.NewString()})
						if err == nil {
							cronSaid(app, w.T("Webhooks"), answer.GetSaid())
						}
						return err
					})
				}})
			}
			if job := hook.GetCronJob(); job != "" {
				acts = append(acts, kit.Action{Title: w.T("show the job"), Run: func() { nav.Open("cron", job) }})
			}
			url := hook.GetUrl()
			acts = append(acts,
				kit.Action{Key: "c", Title: w.T("copy the address"), Quiet: true, Off: off(url == "", w.T("The webhook has no address yet.")), Run: func() {
					clip.Copy(url)
					cronSaid(app, w.T("Copied"), w.T("Copied webhook address to clipboard."))
				}},
				kit.Action{Key: "d", Title: w.T("remove"), Danger: true, Off: managed, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", name), Danger: true, Action: w.T("Remove"), Close: close,
							About: w.T("Its address stops taking events, its grouped events that wait are dropped, its runs stop, and its event history is cleared."),
							Run: func(ctx context.Context) error {
								_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*webhooksv1.RemoveResponse, error) {
									return webhooksv1connect.NewWebhooksServiceClient(conn).Remove(ctx, &webhooksv1.NameRequest{Profile: profile, Name: name,
										RequestId: uuid.NewString()})
								})
								return err
							}})
					})
				}},
			)
			return acts
		},
	}))
})

// webhooksDetailProps give the detail pane for one webhook its data.
type webhooksDetailProps struct {
	// Hook is the webhook, Kind its kind and Scheme its signature scheme, nil when the server has no such kind or scheme
	Hook   *webhooksv1.Hook
	Kind   *webhooksv1.Kind
	Scheme *webhooksv1.Scheme
	// Recent are the newest events it received, drawn already
	Recent []m.Node
	// Listener says in a sentence whether events reach the profile's webhooks, and Heard is the tone for it
	Listener string
	Heard    core.Tone
}

// webhooksDetail draws what a webhook is and how it is doing: its address, what it accepts, what it does with an event, how a sender
// signs its events, and the newest events it received.
var webhooksDetail = m.Component(func(c *m.Ctx, p webhooksDetailProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	hook := p.Hook
	state, tone := w.T("On"), core.ToneGood
	if hook.GetDisabled() {
		state, tone = w.T("Off, so it refuses events"), core.ToneWarn
	}
	yes := func(on bool, text string) string {
		if on {
			return text
		}
		return ""
	}
	signature := cmp.Or(p.Scheme.GetTitle(), hook.GetScheme())
	if hook.GetUnsigned() {
		signature = w.T("None, so it takes events from this computer only")
	}
	grouping := ""
	if key := hook.GetCoalesceKey(); key != "" {
		grouping = w.T("%[1]s, after %[2]d quiet seconds and at most %[3]d seconds", key, hook.GetCoalesceWindow(), hook.GetCoalesceMaxWait())
	}
	toolsets := ""
	if hook.GetRestricted() {
		toolsets = cmp.Or(strings.Join(hook.GetToolsets(), ", "), w.T("None"))
	}
	declared := ""
	if hook.GetDeclared() {
		declared = w.T("In the settings at %s", hook.GetSetting())
	}
	previous := ""
	if hook.GetPreviousUntil() != nil {
		previous = w.T("Accepted until %s", cronAt(w, hook.GetPreviousUntil()))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, hook.GetName(), hook.GetDescription()),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: state, Tone: tone},
			{Name: w.T("Problem"), Value: hook.GetProblem(), Tone: core.ToneError},
			{Name: w.T("Listener"), Value: p.Listener, Tone: p.Heard},
			{Name: w.T("Address"), Value: hook.GetUrl(), Code: true},
			{Name: w.T("Kind"), Value: cmp.Or(p.Kind.GetTitle(), hook.GetKind())},
			{Name: w.T("Events"), Value: cmp.Or(strings.Join(hook.GetEvents(), ", "), w.T("Every event type"))},
			{Name: w.T("Delivers to"), Value: hook.GetDeliverShown()},
			{Name: w.T("Without the agent"), Value: yes(hook.GetDeliverOnly(), w.T("Delivers the filled prompt unchanged"))},
			{Name: w.T("Chat history"), Value: yes(hook.GetMirror(), w.T("Each message is added to the receiving chat"))},
			{Name: w.T("Scheduled job"), Value: cmp.Or(hook.GetCronTitle(), hook.GetCronJob())},
			{Name: w.T("Script"), Value: hook.GetScript(), Code: true},
			{Name: w.T("Grouped by"), Value: grouping},
			{Name: w.T("Skills"), Value: strings.Join(hook.GetSkills(), ", ")},
			{Name: w.T("Toolsets"), Value: toolsets},
			{Name: w.T("Writable"), Value: strings.Join(hook.GetWritable(), ", "), Code: true},
			{Name: w.T("Signature"), Value: signature},
			{Name: w.T("Previous secret"), Value: previous, Tone: core.ToneWarn},
			{Name: w.T("Resources"), Value: strings.Join(hook.GetResources(), ", "), Code: true},
			{Name: w.T("Changes"), Value: strings.Join(hook.GetChanges(), ", ")},
			{Name: w.T("Resource data"), Value: yes(hook.GetResourceData(), w.T("Included in each notification"))},
			{Name: w.T("Made by"), Value: yes(hook.GetAgent() != "", w.T("The agent, for its own session"))},
			{Name: w.T("Declared"), Value: declared},
			{Name: w.T("Managed"), Value: hook.GetManaged(), Tone: core.ToneWarn},
			{Name: w.T("Created"), Value: cronAt(w, hook.GetCreated())},
		}),
		kit.Part(th, w.T("Prompt"), kit.Quiet(th, hook.GetPrompt())),
		kit.Part(th, w.T("Filters"), kit.Block(th, hook.GetFilters())),
		kit.Part(th, w.T("Subscriptions"), kit.Items(th, core.ToneInfo, hook.GetDetails()...)),
		kit.Part(th, w.T("Newest events"), p.Recent...),
		kit.Part(th, w.T("How a sender signs its events"), webhooksSigning(th, hook.GetSender())...),
	)
})

// webhooksSigning draws how a sender signs its events: each line the server wrote as words that wrap, and its example command as a block
// to copy.
func webhooksSigning(th m.Theme, lines []string) []m.Node {
	nodes := make([]m.Node, 0, len(lines))
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "Example:") {
			nodes = append(nodes, kit.Block(th, line))
			continue
		}
		nodes = append(nodes, kit.Quiet(th, line))
	}
	return nodes
}

// webhooksSecretProps give the dialog that shows a new secret once its webhook and its secret.
type webhooksSecretProps struct {
	// Hook is the webhook, and Secret the secret the server gave it, which it never shows again
	Hook   *webhooksv1.Hook
	Secret string
	// Close closes the dialog
	Close func()
}

// webhooksSecret shows a webhook's new secret once, with a button that copies it and how a sender signs its events with it.
var webhooksSecret = m.Component(func(c *m.Ctx, p webhooksSecretProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	clip := m.UseClipboard(c)
	copied, setCopied := m.UseState(c, false)
	rows := []m.Node{
		m.Text(w.T("This is the only time icebath shows the secret. Copy it now and give it to the sender."),
			m.NewStyle().FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
		kit.Block(th, p.Secret),
	}
	if lines := p.Hook.GetSender(); len(lines) > 0 {
		rows = append(rows, kit.Part(th, w.T("How a sender signs its events"), webhooksSigning(th, lines)...))
	}
	if url := p.Hook.GetUrl(); url != "" {
		rows = append(rows, kit.Facts([]kit.Fact{{Name: w.T("Address"), Value: url, Code: true}}))
	}
	label := w.T("Copy the secret")
	if copied {
		label = w.T("Copied")
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: w.T("Secret for %s", p.Hook.GetName()), Width: kit.DialogWidth(win.W, 84), OnClose: p.Close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "webhooks-secret-copy", Label: label, Variant: m.ButtonFlat, Compact: true, AutoFocus: true, OnClick: func() {
				clip.Copy(p.Secret)
				setCopied(true)
				cronSaid(app, w.T("Copied"), w.T("Copied secret to clipboard."))
			}}),
			m.Button(m.ButtonProps{ID: "webhooks-secret-done", Label: w.As("button", "Done"), Variant: m.ButtonSolid, Compact: true, OnClick: p.Close}),
		),
	}, m.ScrollView(m.ScrollViewProps{Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-12))},
		m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...)))
})

// webhooksEditorProps give the webhook form what it makes or changes.
type webhooksEditorProps struct {
	// Hook is the webhook to change, or nil when the form makes a new webhook, and Name is the new webhook's starting name
	Hook *webhooksv1.Hook
	Name string
	// Listed is the last answer the webhooks stream sent, with the kinds, schemes and scheduled jobs a webhook can use
	Listed *webhooksv1.ListResponse
	// Profile is the profile the view is about, blank for the window's profile
	Profile string
	// Saved hears the answer once the webhook is saved
	Saved func(answer *webhooksv1.SaveResponse)
	// Close closes the form
	Close func()
}

// webhooksEditor draws the form that makes a webhook or changes one: what it accepts, what it does with each event, and how it checks
// who sent it, with the rarer settings folded under more options.
var webhooksEditor = m.Component(func(c *m.Ctx, p webhooksEditorProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	deliver := cronDeliverOptions(c)
	skills := cronSkillOptions(c)
	toolsets := cronToolsetOptions(c)
	hook := p.Hook
	creating := hook == nil
	kinds := make([]kit.Option, 0, len(p.Listed.GetKinds()))
	renews, changes := map[string]bool{}, map[string][]string{}
	for _, kind := range p.Listed.GetKinds() {
		kinds = append(kinds, kit.Option{Value: kind.GetName(), Title: cmp.Or(kind.GetTitle(), kind.GetName()), About: kit.OneLine(kind.GetAbout())})
		renews[kind.GetName()], changes[kind.GetName()] = kind.GetRenews(), kind.GetChanges()
	}
	schemes := make([]kit.Option, 0, len(p.Listed.GetSchemes()))
	for _, scheme := range p.Listed.GetSchemes() {
		badge := ""
		if scheme.GetReplayable() {
			badge = w.T("no replay guard")
		}
		schemes = append(schemes, kit.Option{Value: scheme.GetName(), Title: cmp.Or(scheme.GetTitle(), scheme.GetName()), About: kit.OneLine(scheme.GetAbout()),
			Badge: badge})
	}
	jobs := []kit.Option{{Value: "", Title: w.T("Run the agent"), About: w.T("Each event starts its own run")}}
	for _, job := range p.Listed.GetJobs() {
		jobs = append(jobs, kit.Option{Value: job.GetId(), Title: kit.OneLine(cmp.Or(job.GetName(), job.GetId())), About: kit.OneLine(job.GetSchedule()),
			Group: w.T("Fire a scheduled job")})
	}
	kind := hook.GetKind()
	if kind == "" && len(kinds) > 0 {
		kind = kinds[0].Value
	}
	if hook.GetCronJob() != "" && !slices.ContainsFunc(jobs, func(option kit.Option) bool { return option.Value == hook.GetCronJob() }) {
		jobs = append(jobs, kit.Option{Value: hook.GetCronJob(), Title: cmp.Or(hook.GetCronTitle(), hook.GetCronJob()), Group: w.T("Fire a scheduled job")})
	}
	window, wait := "", ""
	if hook.GetCoalesceWindow() > 0 {
		window = strconv.Itoa(int(hook.GetCoalesceWindow()))
	}
	if hook.GetCoalesceMaxWait() > 0 {
		wait = strconv.Itoa(int(hook.GetCoalesceMaxWait()))
	}
	agent := func(values map[string]string) bool { return values["job"] == "" }
	thinking := func(values map[string]string) bool { return values["job"] == "" && values["only"] != "true" }
	signed := func(values map[string]string) bool { return values["unsigned"] != "true" }
	fields := []cronField{
		{Field: kit.Field{Key: "name", Label: w.T("Name"), Value: cmp.Or(hook.GetName(), p.Name), Hint: w.T("deploys"), Needed: true,
			Help: w.T("Lowercase letters, digits, hyphens and underscores. The name is part of the webhook's address.")}},
		{Field: kit.Field{Key: "description", Label: w.T("Description"), Value: hook.GetDescription(), Hint: w.T("Pushes to the main repository")}},
		{Field: kit.Field{Key: "kind", Label: w.T("Kind"), Kind: kit.FieldChoice, Options: kinds, Value: kind}},
		{Field: kit.Field{Key: "events", Label: w.T("Events"), Value: strings.Join(hook.GetEvents(), ", "), Hint: w.T("push, release"),
			Help: w.T("Event types it accepts, separated by commas. Blank accepts every type.")}},
		{Field: kit.Field{Key: "job", Label: w.T("Each event"), Kind: kit.FieldChoice, Options: jobs, Value: hook.GetCronJob()}},
		{Field: kit.Field{Key: "prompt", Label: w.T("Prompt"), Kind: kit.FieldLong, Value: hook.GetPrompt(),
			Hint: w.T("Review the pull request {pull_request.html_url}"),
			Help: w.T("Event fields go in braces. Blank sends the whole event.")}, When: agent},
		{Field: kit.Field{Key: "deliver", Label: w.T("Deliver to"), Kind: kit.FieldChoice, Options: deliver, Value: hook.GetDeliver(), Hint: w.T("icebath notices"),
			Help: w.T("Pick a place, or type addresses separated by commas. Event fields may go in braces too.")}, Custom: true, When: agent,
			Below: func(values map[string]string) m.Node {
				return cronCheck(cronCheckProps{Addresses: values["deliver"], Nothing: w.T("Answers go to icebath notices.")})
			}},
		{Field: kit.Field{Key: "only", Label: w.T("Deliver the filled prompt without running the agent"), Kind: kit.FieldToggle,
			Value: cronBool(hook.GetDeliverOnly())}, When: agent},
		{Field: kit.Field{Key: "mirror", Label: w.T("Add each message to the receiving chat"), Kind: kit.FieldToggle,
			Value: cronBool(hook.GetMirror())}, When: agent, More: true},
		{Field: kit.Field{Key: "skills", Label: w.T("Skills"), Options: skills, Value: strings.Join(hook.GetSkills(), ", ")}, Many: true, More: true,
			When: thinking},
		{Field: kit.Field{Key: "restricted", Label: w.T("Limit the toolsets runs may use"), Kind: kit.FieldToggle, Value: cronBool(hook.GetRestricted())},
			More: true, When: thinking},
		{Field: kit.Field{Key: "toolsets", Label: w.T("Toolsets"), Options: toolsets, Value: strings.Join(hook.GetToolsets(), ", "),
			Help: w.T("If you pick nothing, runs have no tools.")}, Many: true, More: true,
			When: func(values map[string]string) bool { return thinking(values) && values["restricted"] == "true" }},
		{Field: kit.Field{Key: "writable", Label: w.T("Writable folders"), Value: strings.Join(hook.GetWritable(), ", "), Hint: "~/notes, ~/drafts",
			Help: w.T("Folders runs may change without asking, separated by commas.")}, More: true, When: thinking},
		{Field: kit.Field{Key: "script", Label: w.T("Script"), Value: hook.GetScript(), Hint: "triage.py",
			Help: w.T("A script in the profile's scripts folder that filters or changes each event.")}, More: true},
		{Field: kit.Field{Key: "filters", Label: w.T("Filters"), Kind: kit.FieldLong, Value: hook.GetFilters(), Hint: `{"ref": "refs/heads/main"}`,
			Help: w.T("Rules in JSON that an event must match.")}, More: true},
		{Field: kit.Field{Key: "group", Label: w.T("Group events by"), Value: hook.GetCoalesceKey(), Hint: "pull_request.number",
			Help: w.T("Events with the same value are grouped into one run. Blank runs each event on its own.")}, More: true},
		{Field: kit.Field{Key: "window", Label: w.T("Quiet seconds before a group runs"), Value: window, Hint: "30"}, More: true,
			When: func(values map[string]string) bool { return strings.TrimSpace(values["group"]) != "" }},
		{Field: kit.Field{Key: "wait", Label: w.T("Maximum seconds a group waits"), Value: wait, Hint: "300"}, More: true,
			When: func(values map[string]string) bool { return strings.TrimSpace(values["group"]) != "" }},
		{Field: kit.Field{Key: "unsigned", Label: w.T("Take unsigned events, from this computer only"), Kind: kit.FieldToggle,
			Value: cronBool(hook.GetUnsigned())}, More: true},
		{Field: kit.Field{Key: "scheme", Label: w.T("Signature scheme"), Kind: kit.FieldChoice, Options: schemes, Value: hook.GetScheme(),
			Hint: w.T("The scheme it has, or generic for a new webhook")}, More: true, When: signed},
		{Field: kit.Field{Key: "resources", Label: w.T("Resources"), Value: strings.Join(hook.GetResources(), ", "), Hint: "me/mailFolders('Inbox')/messages",
			Help: w.T("Resources the subscriptions watch, separated by commas.")}, More: true,
			When: func(values map[string]string) bool { return renews[values["kind"]] }},
		{Field: kit.Field{Key: "changes", Label: w.T("Change types"), Value: strings.Join(hook.GetChanges(), ", "), Help: w.T("None picked takes every type.")},
			Many: true, More: true,
			Choices: func(values map[string]string) []kit.Option {
				options := make([]kit.Option, 0, len(changes[values["kind"]]))
				for _, change := range changes[values["kind"]] {
					options = append(options, kit.Option{Value: change, Title: change})
				}
				return options
			},
			When: func(values map[string]string) bool { return len(changes[values["kind"]]) > 0 }},
		{Field: kit.Field{Key: "data", Label: w.T("Include the resource in each notification"), Kind: kit.FieldToggle, Value: cronBool(hook.GetResourceData())},
			More: true, When: func(values map[string]string) bool { return renews[values["kind"]] }},
		{Field: kit.Field{Key: "disabled", Label: w.T("Off, so it refuses events"), Kind: kit.FieldToggle, Value: cronBool(hook.GetDisabled())}, More: true},
	}
	if creating {
		fields = append(fields, cronField{Field: kit.Field{Key: "secret", Label: w.T("Secret"), Kind: kit.FieldSecret, Hint: w.T("Made for you when blank"),
			Help: w.T("The shared secret senders sign events with.")}, More: true, When: signed})
	}
	title, action := w.T("New webhook"), w.T("Create")
	if !creating {
		title, action = w.T("Edit %s", hook.GetName()), w.T("Save")
	}
	return cronForm(cronFormProps{
		Title: title, Action: action, Fields: fields, Close: p.Close,
		About: w.T("A service posts events to the webhook's address, and each event runs the agent, delivers a message or fires a scheduled job."),
		Submit: func(ctx context.Context, values map[string]string) error {
			seconds := func(key, label string) (int32, error) {
				given := strings.TrimSpace(values[key])
				if given == "" {
					return 0, nil
				}
				n, err := strconv.Atoi(given)
				if err != nil || n < 0 {
					return 0, errors.New(w.T("%s takes a whole number of seconds, such as 30.", label))
				}
				return int32(n), nil
			}
			window, err := seconds("window", w.T("Quiet seconds before a group runs"))
			if err != nil {
				return err
			}
			wait, err := seconds("wait", w.T("Maximum seconds a group waits"))
			if err != nil {
				return err
			}
			next := &webhooksv1.Hook{}
			if !creating {
				next = proto.CloneOf(hook)
			}
			next.Name, next.Description, next.Kind = strings.TrimSpace(values["name"]), strings.TrimSpace(values["description"]), values["kind"]
			next.Events, next.CronJob = cronSplit(values["events"]), values["job"]
			next.Prompt, next.Deliver, next.DeliverOnly, next.Mirror = "", "", false, false
			next.Skills, next.Toolsets, next.Restricted, next.Writable = nil, nil, false, nil
			if next.CronJob == "" {
				next.Prompt, next.Deliver = strings.TrimSpace(values["prompt"]), strings.TrimSpace(values["deliver"])
				next.DeliverOnly, next.Mirror = values["only"] == "true", values["mirror"] == "true"
				if !next.DeliverOnly {
					next.Skills, next.Restricted, next.Writable = cronSplit(values["skills"]), values["restricted"] == "true", cronSplit(values["writable"])
					if next.Restricted {
						next.Toolsets = cronSplit(values["toolsets"])
					}
				}
			}
			next.Script, next.Filters, next.CoalesceKey = strings.TrimSpace(values["script"]), strings.TrimSpace(values["filters"]), strings.TrimSpace(values["group"])
			next.CoalesceWindow, next.CoalesceMaxWait = window, wait
			next.Unsigned, next.Disabled = values["unsigned"] == "true", values["disabled"] == "true"
			next.Scheme = ""
			if !next.Unsigned {
				next.Scheme = values["scheme"]
			}
			next.Resources, next.Changes, next.ResourceData = nil, nil, false
			if renews[next.Kind] {
				next.Resources, next.ResourceData = cronSplit(values["resources"]), values["data"] == "true"
			}
			if len(changes[next.Kind]) > 0 {
				next.Changes = cronSplit(values["changes"])
			}
			request := &webhooksv1.SaveRequest{Profile: p.Profile, Hook: next, RequestId: uuid.NewString()}
			if creating {
				request.Secret = strings.TrimSpace(values["secret"])
			} else {
				request.Original, request.Revision = hook.GetName(), hook.GetRevision()
			}
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*webhooksv1.SaveResponse, error) {
				return webhooksv1connect.NewWebhooksServiceClient(conn).Save(ctx, request)
			})
			if err != nil {
				return err
			}
			cronSaid(app, w.T("Webhooks"), w.T("Saved %s.", answer.GetHook().GetName()))
			if p.Saved != nil {
				p.Saved(answer)
			}
			return nil
		},
	})
})
