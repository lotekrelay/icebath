package hooks

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"

	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

func TestWebhook(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "webhooks", "", wide)
	w.see("There are no incoming webhooks")
	w.see("The listener is turned off")
	w.print()

	// A new webhook shows its secret once.
	w.Press("a")
	w.see("Part of its address")
	w.print()
	w.write("Name", "issues")
	w.write("Event types", "opened")
	w.tab("Action")
	w.see("Each event")
	w.write("Prompt", "Look at {issue.title}.")
	w.press("Choose")
	w.see("Every home chat")
	w.Press("tab")
	w.Type("nowhere")
	w.gone("Every home chat")
	w.Press("down")
	w.Press("enter")
	w.Press("enter")
	w.see("▎ local")
	w.print()
	w.tab("Filter")
	w.write("Group by", "issue.number")
	w.see("Quiet time")
	w.write("Quiet time", "soon")
	w.Press("ctrl+s")
	w.see("must be a whole number")
	w.print()
	for range len("soon") {
		w.Press("backspace")
	}
	w.Type("20")
	w.tab("Access")
	w.see("Limit the tools")
	w.print()
	w.Press("ctrl+s")
	w.see("It is not shown again")
	w.print()
	w.Press("esc")
	w.see("Events with the same issue.number")
	w.print()

	// The signing tab, and a new secret.
	w.tab("Signing")
	w.see("Sender setup")
	w.print()
	w.press("New secret")
	w.see("The sender has to use it")
	w.Press("y")
	w.see("It is not shown again")
	w.Press("esc")
	w.see("It still works until")

	// A webhook that is turned off refuses a test.
	w.press("Turn off")
	w.see("Turn on")
	w.press("Test")
	w.see("The event's type")
	w.press("Send")
	w.see("HTTP status")
	w.print()
	w.Press("esc")
	w.gone("HTTP status")
	w.tab("Deliveries")
	w.see("Refused")
	w.print()

	w.press("Edit")
	w.see("Part of its address")
	w.write("Name", "-new")
	w.Press("ctrl+s")
	w.see("issues-new")
	w.see("Overview")
	w.press("Remove")
	w.see("Its address stops working")
	w.Press("y")
	w.see("There are no incoming webhooks")
}

func TestWebhookTabs(t *testing.T) {
	env := kittest.Start(t, Views()...)
	if _, err := (desk{env: env}).webhooks().Save(context.Background(), &webhooksv1.SaveRequest{Hook: &webhooksv1.Hook{
		Name: "deploys", Description: "Announces each deploy", Deliver: "notice", DeliverOnly: true, Prompt: "Deployed {version}.",
	}}); err != nil {
		t.Fatal(err)
	}
	for _, size := range []style.Size{wide, {W: 80, H: 24}} {
		w := open(t, env, "webhooks", "", size)
		w.see("deploys")
		w.print()
		w.tab("Deliveries")
		w.see("No event has arrived yet")
		w.tab("Subscriptions")
		w.see("There are no subscriptions in this profile")
		w.print()
		w.tab("Listener")
		w.see("Local address")
		w.print()
		w.Unmount()
	}
	for arg, want := range map[string]string{
		"show deploys":  "Deployed {version}.",
		"sign deploys":  "Sender setup",
		"events":        "No event has arrived yet",
		"edit deploys":  "Part of its address",
		"show nonsense": "There is no webhook with the name nonsense",
		"renew":         "Renew all",
		"add fresh":     "Part of its address",
	} {
		w := open(t, env, "webhooks", arg, wide)
		w.see(want)
		w.Unmount()
	}

	// Testing a webhook that only sends a message really sends the message and shows the delivery.
	w := open(t, env, "webhooks", "test deploys", wide)
	w.see("Deployed")
	w.press("Test")
	w.write("Content", `{"version": "7"}`)
	w.press("Send")
	w.see("Resulting delivery")
	w.see("Delivered")
	w.print()
}

func TestSubscriptions(t *testing.T) {
	env := kittest.Start(t, Views()...)
	if _, err := (desk{env: env}).webhooks().Save(context.Background(), &webhooksv1.SaveRequest{Hook: &webhooksv1.Hook{
		Name: "mail", Kind: "graph", Resources: []string{"users/1/messages"}, Changes: []string{"created"},
	}}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "webhooks", "edit mail", wide)
	w.see("Resources")
	w.last("switch", "Include the content")
	w.print()
	w.Unmount()

	// Nothing can be renewed without the sign-in to Microsoft Graph, and the server says what is missing.
	for _, label := range []string{"Renew", "Renew all"} {
		w = open(t, env, "webhooks", "renew", wide)
		w.see("mail")
		w.press(label)
		w.see("missing app ID")
		w.print()
		w.Unmount()
	}
}

func TestRun(t *testing.T) {
	env := kittest.Start(t, Views()...)
	kittest.Model(t, env, nil)
	var opened atomic.Value
	env.Bind(kit.Hooks{OpenSession: func(id, _ string) { opened.Store(id) }})
	client := (desk{env: env}).webhooks()
	if _, err := client.Save(context.Background(), &webhooksv1.SaveRequest{Hook: &webhooksv1.Hook{
		Name: "issues", Prompt: "Look at {title}.", Deliver: "local",
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Test(context.Background(), &webhooksv1.TestRequest{Name: "issues", Payload: `{"title": "a leak"}`}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "webhooks", "events issues", wide)
	w.see("Accepted")
	w.print()
	for range 100 {
		w.press("Open the chat")
		time.Sleep(100 * time.Millisecond)
		if opened.Load() != nil {
			return
		}
	}
	t.Fatalf("the run's chat did not open\n%s", w.Screen().String())
}

// TestRouteDraft checks that a webhook is saved without the settings that do not apply to its action.
func TestRouteDraft(t *testing.T) {
	kind := &webhooksv1.Kind{Name: signedKind, Posted: true}
	was := &webhooksv1.Hook{Name: "a", Kind: signedKind, Scheme: "generic", Prompt: "p", Deliver: "local", Skills: []string{"s"},
		CoalesceKey: "k", CoalesceWindow: 30, Restricted: true, Writable: []string{"/w"}, Mirror: true}
	d := draftOfRoute(was)
	d.Does = doJob
	if _, err := d.hook(was, kind); err == nil {
		t.Fatal("a webhook was saved without the job that it runs")
	}
	d.Job, d.Unsigned = "j", true
	got, err := d.hook(was, kind)
	if err != nil {
		t.Fatal(err)
	}
	if got.GetCronJob() != "j" || got.GetDeliver() != "" || got.GetScheme() != "" || got.GetCoalesceKey() != "" || got.GetRestricted() ||
		len(got.GetWritable()) != 0 || len(got.GetSkills()) != 0 || got.GetPrompt() != "p" {
		t.Fatalf("the webhook for a job is %v", got)
	}
	if was.GetDeliver() != "local" {
		t.Fatal("the original webhook has changed")
	}
}

func TestParseWebhooks(t *testing.T) {
	for arg, want := range map[string]routePlace{
		"":              {Tab: tabRoutes},
		"show":          {Tab: tabRoutes},
		"sign Issues":   {Tab: tabSigning, Name: "issues"},
		"events issues": {Tab: tabDeliveries, Name: "issues"},
		"add":           {Tab: tabOverview, Mode: modeNew},
	} {
		if got := parseWebhooks(arg); got != want {
			t.Errorf("parseWebhooks(%q) = %+v, want %+v", arg, got, want)
		}
	}
}
