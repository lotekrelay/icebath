package automations_test

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1/webhooksv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/hooksig"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

func hooksOf(t *testing.T, conn link.Conn) *webhooksv1.ListResponse {
	t.Helper()
	all, err := webhooksv1connect.NewWebhooksServiceClient(conn).List(background(t), &webhooksv1.ListRequest{})
	return must(t, all, err)
}

func callsOf(t *testing.T, conn link.Conn) []*webhooksv1.Delivery {
	t.Helper()
	all, err := webhooksv1connect.NewWebhooksServiceClient(conn).Deliveries(background(t), &webhooksv1.DeliveriesRequest{})
	return must(t, all, err).GetDeliveries()
}

// call sends a webhook an event the way another program does, signed with secret, and returns the status it was answered with.
func call(t *testing.T, h *webhooksv1.Hook, secret, body string) int {
	t.Helper()
	post, err := http.NewRequestWithContext(background(t), http.MethodPost, h.GetUrl(), strings.NewReader(body))
	must(t, post, err)
	post.Header.Set("Content-Type", "application/json")
	if !hooksig.Sign(h.GetScheme(), post.Header, []byte(body), secret, time.Now()) {
		t.Fatal("The test cannot sign as ", h.GetScheme())
	}
	client := http.Client{Transport: &http.Transport{Proxy: nil}}
	answer, err := client.Do(post)
	must(t, answer, err)
	defer answer.Body.Close()
	return answer.StatusCode
}

// secrets are what the server makes: long runs of letters and digits.
var secrets = regexp.MustCompile(`[A-Za-z0-9_-]{30,}`)

// shownSecret reads the secret off the screen, which can break it over two lines.
func shownSecret(r *harness.Rig) string {
	r.T.Helper()
	r.See("only time it shows")
	_, below, _ := strings.Cut(r.Text(), "if it is lost.")
	found := secrets.FindString(below)
	if found == "" {
		r.T.Fatalf("The screen shows no secret:\n%s", r.Text())
	}
	return found
}

// TestWebhookRunsAndRotates makes a webhook, turns the listener on, calls its address on loopback, and rotates its secret.
func TestWebhookRunsAndRotates(t *testing.T) {
	for name, o := range looks {
		t.Run(name, func(t *testing.T) {
			model, address := harness.NewModel(t), freeAddress(t)
			model.On("Greet", harness.Say{Text: "Hello from the hook."})
			o.Prepare = func(_ string, conn link.Conn) {
				model.Connect(t, conn)
				set(t, conn, "webhook_listener.address", address)
			}
			r := start(t, o)
			r.Go("Webhooks")
			r.See("No webhook yet")
			r.See("The listener is off")
			r.Shot("webhooks-empty-" + name)
			r.Keys("n")
			r.See("What a call does")
			r.Until("the field", func() bool { return r.Focus() == "textbox Name" })
			r.Type("greeter")
			fill(r, "What the agent should do", "Greet {who}")
			r.Shot("webhook-form-" + name)
			press(r, "Save")
			first := shownSecret(r)
			r.Shot("webhook-secret-" + name)
			press(r, "Close")
			r.Gone(first)
			opened(r, name, "Webhooks", "Test it")
			r.See("listener is off")
			r.Shot("webhook-off-" + name)
			r.Keys("l")
			r.Until("the question or the listener", func() bool {
				if r.Shows("Cancel") {
					r.Keys("y")
				}
				return hooksOf(t, r.Conn).GetListener().GetListening()
			})
			r.See("Listening at " + address)

			hook := hooksOf(t, r.Conn).GetHooks()[0]
			if code := call(t, hook, first, `{"who": "Ada"}`); code != http.StatusAccepted {
				t.Fatalf("The call was answered with %d.", code)
			}
			r.Until("the run", func() bool { return len(runsOf(t, r.Conn).GetRecent()) == 1 })
			if asked := strings.Join(model.Asked(), "\n"); !strings.Contains(asked, "Greet Ada") {
				t.Errorf("The agent was asked %q.", asked)
			}
			if code := call(t, hook, "not the secret, which is long enough", `{}`); code != http.StatusNotFound {
				t.Errorf("A call with a wrong secret was answered with %d.", code)
			}
			r.Until("both calls", func() bool { return len(callsOf(t, r.Conn)) == 2 })
			r.Until("the calls", func() bool { return r.Shows("answered 404") && (name == "small" || r.Shows("answered 202")) })
			r.Shot("webhook-" + name)

			r.Keys("k")
			r.See("Give greeter a new secret?")
			r.Keys("y")
			second := shownSecret(r)
			if second == first {
				t.Fatal("The secret did not change.")
			}
			press(r, "Close")
			r.Gone(second)
			if code := call(t, hook, second, `{"who": "Bea"}`); code != http.StatusAccepted {
				t.Errorf("A call with the new secret was answered with %d.", code)
			}
			for _, key := range []string{"e", "t", "v"} { // Nothing on the page has it any more.
				r.Keys(key)
				r.Advance(500 * time.Millisecond)
				if r.Shows(second) || r.Shows(first) {
					t.Errorf("A secret shows again after %s:\n%s", key, r.Text())
				}
				r.Keys("esc")
			}
			if name == "small" {
				r.Keys("esc")
				on(r, "Webhooks")
			}
			r.Keys("t")
			r.See("The server signs the event")
			press(r, "Send")
			r.See("Answered 202")
			r.Shot("webhook-test-" + name)
			r.Keys("esc")
			r.Gone("The server signs the event")
			r.Keys("2")
			on(r, "Calls")
			r.See("refused")
			r.Shot("calls-" + name)
			r.Keys("1")
			on(r, "Webhooks")
			r.Keys("p")
			r.Until("it to be off", func() bool { return hooksOf(t, r.Conn).GetHooks()[0].GetDisabled() })
			r.See("off")
			r.Shot("webhook-turned-off-" + name)
			r.Keys("d")
			r.See("Remove greeter?")
			r.Keys("y")
			r.Until("it to go", func() bool { return len(hooksOf(t, r.Conn).GetHooks()) == 0 })
			r.See("No webhook yet")
		})
	}
}

// TestWebhookIsRefusedAndKept gives a webhook a name the server refuses. Its reason shows, and what was typed stays.
func TestWebhookIsRefusedAndKept(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.Go("Webhooks")
	r.See("No webhook yet")
	r.Keys("n")
	r.Until("the field", func() bool { return r.Focus() == "textbox Name" })
	r.Type("new/issue")
	press(r, "Save")
	r.See("Invalid webhook name")
	r.See("new/issue")
	if len(hooksOf(t, r.Conn).GetHooks()) != 0 {
		t.Fatal("The server took the name.")
	}
	r.Shot("webhook-refused-small")
}
