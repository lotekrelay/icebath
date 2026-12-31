package automations

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1/webhooksv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// The settings of the listener that the page turns and leads to.
const (
	listenerOn      = "webhook_listener.enabled"
	listenerAddress = "webhook_listener.address"
)

// webhooks is the page of what other programs start with a call: each webhook with its address, what it starts and the calls it got.
var webhooks = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "webhooks")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
		} else {
			show("webhooks")
		}
	})
	return ui.Parts("Webhooks", state.Bind(at, show),
		ui.Part{ID: "webhooks", Label: "Webhooks", Content: hookList(v)},
		ui.Part{ID: "calls", Label: "Recent calls", Content: calls()},
		settingsform.Part("webhooks", v))
})

// hookState says how a webhook stands, given the listener that receives its calls.
func hookState(h *webhooksv1.Hook, l *webhooksv1.Listener) (ui.State, string) {
	switch {
	case h.GetProblem() != "":
		return ui.Failed, "does not work"
	case h.GetDisabled():
		return ui.Off, "off"
	case !l.GetEnabled():
		return ui.Attention, "listener is off"
	case !l.GetListening() || !l.GetServed():
		return ui.Attention, "nothing listens"
	}
	return ui.Good, "on"
}

// starts says what a call of a webhook starts.
func starts(h *webhooksv1.Hook) string {
	switch {
	case h.GetCronJob() != "":
		return "Runs the schedule " + first(cmp.Or(h.GetCronTitle(), h.GetCronJob()))
	case h.GetDeliverOnly():
		return "Passes a message on to " + reveal(h.GetDeliverShown())
	}
	return "Runs the agent"
}

// secret is what a webhook's calls are signed with. The server says it once, and it lives no longer than the dialog that shows it.
type secret struct {
	hook, text string
	fresh      bool // The webhook was just made, and opens once the dialog closes.
}

// openedHook is a dialog of the Webhooks page: what it does, and the webhook it is about.
type openedHook struct {
	what string
	hook *webhooksv1.Hook
}

// turned is a webhook to turn on or off: the version of it the person saw.
type turned struct {
	name, revision string
	hook           *webhooksv1.Hook
}

var hookList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words, nav, copying := link.Words(c), state.Use(c, shell.Current), useCopy(c)
	dialogs, open := state.UseState(c, openedHook{})
	shut := func() { open(openedHook{}) }
	shown, reveals := state.UseState(c, secret{})
	data := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*webhooksv1.ListResponse), opts icebath.FollowOptions) error {
		return w.FollowWebhooks(ctx, nil, emit, opts).Wait()
	})
	value, _ := data.Value()
	want := useAimed(c, v, value, func(wanted string) (string, string) {
		for _, h := range value.GetHooks() {
			if strings.EqualFold(h.GetName(), wanted) {
				return h.GetName(), h.GetName()
			}
		}
		return "", ""
	})
	listen := link.Do(c, link.Act[bool]{Name: "Turn the listener on or off", Call: func(ctx context.Context, conn link.Conn, on bool) (link.Outcome, error) {
		saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: listenerOn, Value: strconv.FormatBool(on), Consented: link.Consented(ctx)})
		return link.Did(saved.GetNote()), err
	}})
	turn := link.Do(c, link.Act[turned]{Name: "Turn the webhook on or off", Call: func(ctx context.Context, conn link.Conn, t turned) (link.Outcome, error) {
		next := proto.CloneOf(t.hook)
		next.Disabled = !next.Disabled
		_, err := webhooksv1connect.NewWebhooksServiceClient(conn).Save(ctx, &webhooksv1.SaveRequest{Original: t.name, Revision: t.revision, Hook: next, RequestId: rand.Text()})
		return link.Outcome{}, err
	}})
	rotate := link.Do(c, link.Act[string]{Name: "Rotate the secret",
		Ask: func(name string) *link.Question {
			return &link.Question{Title: "Give " + name + " a new secret?", Text: "Whatever calls it needs the new secret. The old one works for the time the settings give (Secret overlap), and then no longer. The new one is shown once.", Yes: "Rotate it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			made, err := webhooksv1connect.NewWebhooksServiceClient(conn).Rotate(ctx, &webhooksv1.NameRequest{Name: name, RequestId: rand.Text()})
			if err == nil {
				reveals(secret{hook: name, text: made.GetSecret()})
			}
			return link.Outcome{}, err
		}})
	remove := link.Do(c, link.Act[string]{Name: "Remove the webhook",
		Ask: func(name string) *link.Question {
			return &link.Question{Title: "Remove " + name + "?", Text: "Calls to its address are refused from then on. Its runs are stopped, calls that wait are dropped, and the record of its calls is cleared.", Yes: "Remove", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
			_, err := webhooksv1connect.NewWebhooksServiceClient(conn).Remove(ctx, &webhooksv1.NameRequest{Name: name, RequestId: rand.Text()})
			return link.Outcome{}, err
		}})
	renew := useRenew(c)

	add := ui.Can("New webhook", "n", func() { open(openedHook{what: "edit"}) })
	l := value.GetListener()
	receive := ui.Do("Turn the listener on", "l", listen, true)
	if l.GetEnabled() {
		receive = ui.Do("Turn the listener off", "l", listen, false)
	}
	page := []ui.Command{add, receive, ui.UseInBrowser(c, "Every option", "w", "webhooks", "")}
	if len(value.GetOwners()) > 0 {
		page = append(page, ui.Do("Renew every subscription", "shift+n", renew, ""))
	}
	var dialog element.Node
	switch {
	case shown.text != "":
		dialog = secretDialog(secretProps{secret: shown, shut: func() {
			reveals(secret{})
			if shown.fresh {
				want(shown.hook)
			}
		}})
	case dialogs.what == "edit":
		dialog = hookForm(hookFormProps{hook: dialogs.hook, known: value, shut: shut, made: func(name, text string) {
			shut()
			if text != "" {
				reveals(secret{name, text, true})
			} else {
				want(name)
			}
		}})
	case dialogs.what == "test":
		dialog = testDialog(testProps{hook: dialogs.hook, shut: shut})
	case dialogs.what == "history":
		dialog = history(historyProps{title: dialogs.hook.GetName(), origin: origin{source: "webhook", id: dialogs.hook.GetName()}, shut: shut})
	}
	return ui.Show(data, func(r *webhooksv1.ListResponse) element.Node {
		return ui.Page([]element.Node{listenerLine(r.GetListener(), len(r.GetHooks()) > 0), ui.Buttons(false, page...)}, ui.Browse(ui.Browser[*webhooksv1.Hook]{Label: "Webhooks", Items: r.GetHooks(), Key: (*webhooksv1.Hook).GetName, Page: page,
			Row: func(h *webhooksv1.Hook) ui.Row {
				mark, status := hookState(h, r.GetListener())
				return ui.Row{State: mark, Name: h.GetName(), About: starts(h), Status: status}
			},
			Text: func(h *webhooksv1.Hook) string {
				return h.GetDescription() + " " + h.GetPrompt() + " " + strings.Join(h.GetEvents(), " ")
			},
			Commands: func(h *webhooksv1.Hook) []ui.Command {
				do := func(label, key, what string) ui.Command {
					return ui.Can(label, key, func() { open(openedHook{what, h}) })
				}
				commands := []ui.Command{do("Test it", "t", "test"), do("Its runs", "v", "history"), ui.Can("Copy the address", "y", func() { copying("address of the webhook", h.GetUrl()) })}
				if h.GetCronJob() != "" {
					commands = append(commands, ui.Can("Its schedule", "g", func() { nav.Open("schedules", "show "+h.GetCronJob()) }))
				}
				if h.GetRenewalOwner() != "" {
					commands = append(commands, ui.Do("Renew its subscriptions", "s", renew, h.GetRenewalOwner()))
				}
				switch {
				case h.GetDeclared() && h.GetManaged() == "":
					return append(commands, ui.Can("Change it in the settings", "e", func() { nav.Setting(h.GetSetting()) }))
				case h.GetManaged() != "":
					return commands
				}
				label := "Turn off"
				if h.GetDisabled() {
					label = "Turn on"
				}
				commands = append(commands, do("Edit", "e", "edit"), ui.Do(label, "p", turn, turned{h.GetName(), h.GetRevision(), h}))
				if !h.GetUnsigned() && slices.ContainsFunc(r.GetKinds(), func(k *webhooksv1.Kind) bool { return k.GetName() == h.GetKind() && k.GetPosted() }) {
					commands = append(commands, ui.Do("Rotate the secret", "k", rotate, h.GetName()))
				}
				return append(commands, ui.Do("Remove", "d", remove, h.GetName()))
			},
			Detail: func(h *webhooksv1.Hook) element.Node { return hookDetail(hookProps{words, h, r}) },
			Empty:  ui.Empty("No webhook yet", "A webhook is an address another program calls, such as a code host when an issue is opened. Each call has the agent work, or passes a message on.", add),
		}), dialog)
	})
})

// listenerLine says whether calls arrive at all, and where.
func listenerLine(l *webhooksv1.Listener, any bool) element.Node {
	switch {
	case l.GetProblem() != "":
		return ui.Status(ui.Failed, "The listener does not work: "+l.GetProblem())
	case l.GetEnabled() && l.GetListening() && !l.GetServed():
		return ui.Status(ui.Attention, "The listener is on, and no icebath takes the calls of this profile.")
	case l.GetEnabled() && l.GetListening():
		return ui.Status(ui.Good, "Listening at "+l.GetAddress())
	case l.GetEnabled():
		return ui.Status(ui.Working, "The listener starts")
	case any:
		return ui.Status(ui.Attention, "The listener is off, so no call arrives")
	}
	return ui.Status(ui.Off, "The listener is off")
}

// useRenew is a hook that renews what icebath subscribed to at other services, for one owner or for every one.
func useRenew(c *state.Ctx) link.Doing[string, struct{}] {
	return link.Do(c, link.Act[string]{Name: "Renew the subscriptions", Call: func(ctx context.Context, conn link.Conn, owner string) (link.Outcome, error) {
		done, err := webhooksv1connect.NewWebhooksServiceClient(conn).Renew(ctx, &webhooksv1.RenewRequest{Owner: owner, RequestId: rand.Text()})
		out := link.Outcome{Said: done.GetSaid(), Detail: strings.Join(done.GetProblems(), "\n")}
		if len(done.GetProblems()) > 0 {
			out.Tone = link.Broke
			if len(done.GetRenewed())+len(done.GetCreated()) > 0 {
				out.Tone = link.Warned
			}
		}
		return out, err
	}})
}

type secretProps struct {
	secret
	shut func()
}

// secretDialog shows a secret the only time there is.
var secretDialog = component.New(func(c *state.Ctx, p secretProps) element.Node {
	copying := useCopy(c)
	return dialog("The secret of "+p.hook, p.shut, func() element.Node {
		return stack(component.Text("Give it to whatever calls the webhook, which signs its calls with it. This is the only time it shows. Rotate it for a new one if it is lost.", ui.Prose),
			component.Text(p.text, style.Style{TextWrap: style.WrapChar}),
			actions(ui.Can("Copy the secret", "", func() { copying("secret", p.text) }), ui.Can("Close", "", p.shut)))
	})
})

type hookProps struct {
	words *lang.Language
	hook  *webhooksv1.Hook
	known *webhooksv1.ListResponse
}

// followCalls is a hook that follows the calls a webhook got lately, or those of every webhook when name is empty.
func followCalls(c *state.Ctx, name string) link.Data[[]*webhooksv1.Delivery] {
	return link.Live(c, func(ctx context.Context, w *icebath.Client, emit func([]*webhooksv1.Delivery), opts icebath.FollowOptions) error {
		return w.FollowWebhookDeliveries(ctx, &webhooksv1.DeliveriesRequest{Name: name}, func(all *webhooksv1.DeliveriesResponse) { emit(all.GetDeliveries()) }, opts).Wait()
	}, name)
}

var hookDetail = component.New(func(c *state.Ctx, p hookProps) element.Node {
	words, h := p.words, p.hook
	got := followCalls(c, h.GetName())
	var parts []element.Node
	if h.GetProblem() != "" {
		parts = append(parts, ui.Status(ui.Failed, h.GetProblem()))
	}
	if h.GetManaged() != "" {
		parts = append(parts, ui.Status(ui.Attention, h.GetManaged()))
	}
	if h.GetDescription() != "" {
		parts = append(parts, prose(h.GetDescription()))
	}
	title := func(name string) string {
		for _, k := range p.known.GetKinds() {
			if k.GetName() == name {
				return k.GetTitle()
			}
		}
		return name
	}
	var facts sheet
	mark, status := hookState(h, p.known.GetListener())
	facts.mark(mark, "State", status)
	facts.add("Address", h.GetUrl())
	facts.add("Kind", title(h.GetKind()))
	facts.add("A call", starts(h))
	if h.GetCronJob() == "" {
		facts.add("Result goes to", reveal(h.GetDeliverShown()))
	}
	facts.add("Events", cmp.Or(reveal(strings.Join(h.GetEvents(), ", ")), "Every kind"))
	signs := "None. It takes unsigned calls from the server's computer alone."
	if !h.GetUnsigned() {
		signs = h.GetScheme()
		for _, s := range p.known.GetSchemes() {
			if s.GetName() == h.GetScheme() {
				signs = s.GetTitle()
			}
		}
	}
	facts.add("Signature", signs, labelled("The secret before this one works until ", at(words, h.GetPreviousUntil())))
	facts.add("Skills", strings.Join(h.GetSkills(), ", "))
	facts.add("Script", h.GetScript())
	facts.add("Filters", reveal(h.GetFilters()))
	if h.GetCoalesceKey() != "" {
		facts.add("Groups calls by", reveal(h.GetCoalesceKey()), fmt.Sprintf("Waits %d seconds after the last one, and %d at most.", h.GetCoalesceWindow(), h.GetCoalesceMaxWait()))
	}
	if h.GetRestricted() {
		facts.add("Toolsets", cmp.Or(strings.Join(h.GetToolsets(), ", "), "None"))
	}
	facts.add("May write to", strings.Join(h.GetWritable(), ", "))
	facts.add("Resources", strings.Join(h.GetResources(), ", "), strings.Join(h.GetChanges(), ", "))
	facts.add("Subscriptions", strings.Join(h.GetDetails(), "\n"))
	if h.GetAgent() != "" {
		facts.add("Made by", "The agent, in the conversation "+h.GetAgent())
	}
	facts.add("Made", at(words, h.GetCreated()))
	parts = append(parts, ui.Sheet(facts...))
	parts = append(parts, part("Recent calls", ui.Show(got, func(all []*webhooksv1.Delivery) element.Node {
		if len(all) == 0 {
			return ui.Quiet("Nothing has called it yet.")
		}
		var facts sheet
		for _, d := range all[:min(len(all), 8)] {
			facts.mark(marks[d.GetStatus()], away(words, d.GetAt()), answered(d), reveal(d.GetReason()))
		}
		return ui.Sheet(facts...)
	})))
	if h.GetPrompt() != "" {
		parts = append(parts, part("What it asks for", prose(h.GetPrompt())))
	}
	if len(h.GetSender()) > 0 {
		parts = append(parts, part("How to call it", prose(strings.Join(h.GetSender(), "\n"))))
	}
	return stack(parts...)
})

// answered says what the server answered to a call, and what it was about.
func answered(d *webhooksv1.Delivery) string {
	said := d.GetStatus()
	if d.GetCode() > 0 {
		said += ", answered " + strconv.Itoa(int(d.GetCode()))
	}
	return said + labelled(", ", reveal(d.GetEvent()))
}

// calls lists what called the webhooks of the profile lately, with what each was answered and the run it started.
var calls = component.View(func(c *state.Ctx) element.Node {
	words, nav := link.Words(c), state.Use(c, shell.Current)
	useClock(c)
	return ui.Show(followCalls(c, ""), func(all []*webhooksv1.Delivery) element.Node {
		return ui.Browse(ui.Browser[*webhooksv1.Delivery]{Label: "Calls", Items: all, Key: func(d *webhooksv1.Delivery) string { return d.GetId() + d.GetAt().AsTime().String() },
			Row: func(d *webhooksv1.Delivery) ui.Row {
				return ui.Row{State: marks[d.GetStatus()], Name: d.GetHook(), About: first(d.GetEvent()) + ", " + away(words, d.GetAt()), Status: d.GetStatus()}
			},
			Text: func(d *webhooksv1.Delivery) string { return d.GetReason() },
			Commands: func(d *webhooksv1.Delivery) []ui.Command {
				var commands []ui.Command
				if d.GetRun() != "" {
					commands = append(commands, ui.Can("Show the run", "v", func() { nav.Open("runs", "show "+d.GetRun()) }))
				}
				return append(commands, ui.Can("Its webhook", "g", func() { nav.Open("webhooks", "show "+d.GetHook()) }))
			},
			Detail: func(d *webhooksv1.Delivery) element.Node {
				var why element.Node
				if d.GetReason() != "" {
					why = ui.Status(marks[d.GetStatus()], reveal(d.GetReason()))
				}
				var facts sheet
				facts.add("Answered", answered(d))
				facts.add("Came", at(words, d.GetAt()))
				facts.add("Signature", cmp.Or(d.GetScheme(), "None"))
				if d.GetPrevious() {
					facts.mark(ui.Attention, "Secret", "The one before the last rotation", "Give the caller the new one before the old one stops working.")
				}
				facts.add("ID", reveal(d.GetId()))
				return stack(why, ui.Sheet(facts...))
			},
			Empty: ui.Empty("Nothing has called yet", "Each call to a webhook is here with what the server answered.", ui.Can("See the webhooks", "", func() { nav.Open("webhooks", "") }))})
	})
})

type testProps struct {
	hook *webhooksv1.Hook
	shut func()
}

// trial is a test event while the person writes it.
type trial struct{ event, payload string }

// tested is how a webhook answered a test event.
func tested(done *webhooksv1.TestResponse) link.Outcome {
	out := link.Outcome{Said: fmt.Sprintf("Answered %d: %s", done.GetStatus(), done.GetAnswer()), Detail: done.GetNote()}
	if done.GetStatus() >= 300 {
		out.Tone = link.Broke
	}
	return out
}

// testDialog sends a webhook an event of the person's own and shows what it answered.
var testDialog = component.New(func(c *state.Ctx, p testProps) element.Node {
	name := p.hook.GetName()
	send := link.Do(c, link.Act[trial]{Name: "Send a test event", Inline: true, Call: func(ctx context.Context, conn link.Conn, t trial) (link.Outcome, error) {
		done, err := webhooksv1connect.NewWebhooksServiceClient(conn).Test(ctx, &webhooksv1.TestRequest{Name: name, Event: strings.TrimSpace(t.event), Payload: strings.TrimSpace(t.payload), RequestId: rand.Text()})
		return tested(done), err
	}})
	holder := "test"
	if len(p.hook.GetEvents()) > 0 {
		holder = p.hook.GetEvents()[0]
	}
	text := state.UseBinding(c, state.Default(trial{}))
	return dialog("Test "+name, p.shut, func() element.Node {
		// What was typed stays for the next test, so the form keeps its value outside itself.
		return component.Form(component.FormProps[trial]{Field: component.Field[trial]{Value: text}, Action: send.Submit, Render: func(t state.Binding[trial]) element.Node {
			var answer element.Node
			if out, over := send.Outcome(); over && out.OK() {
				answer = ui.Outcome(send)
			}
			return component.Col(component.Props{Gap: 1}, ui.Quiet("The server signs the event and sends it as a caller would. What the webhook starts really runs.", ui.Prose),
				component.Input(component.InputProps{TextField: component.TextField{Placeholder: holder, Field: component.Field[string]{Props: component.Props{Label: "Event"}, Value: t.Field(func(t *trial) *string { return &t.event })}}}),
				component.TextArea(component.TextAreaProps{TextField: component.TextField{Placeholder: `{"action": "opened"}`, Field: component.Field[string]{Props: component.Props{Label: "Payload", AutoFocus: true}, Hint: "JSON. Leave it empty for a small one of icebath's own. Ctrl+Enter sends it.",
					Value: t.Field(func(t *trial) *string { return &t.payload })}}, Rows: 4, MaxRows: 10, ExternalEditor: true}), submit("Send"), answer)
		}})
	})
})
