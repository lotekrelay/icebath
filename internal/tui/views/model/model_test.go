package model

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

func TestAim(t *testing.T) {
	for arg, want := range map[string]aim{
		"":                                {tab: tabModels},
		"gpt 5 --provider openai --once":  {tab: tabModels, words: "gpt 5", provider: "openai"},
		"--account=work":                  {tab: tabAccount, start: "work"},
		"fast on --global":                {tab: tabReplies, start: "speed:fast"},
		"busy":                            {tab: tabReplies, start: "busy:"},
		"moa use council":                 {tab: tabMixtures, start: "council"},
		"fallbacks --live":                {tab: tabFallbacks, live: true},
		"--refresh":                       {tab: tabModels, fresh: true},
		"--reasoning high model-b --once": {tab: tabModels, words: "model-b"},
	} {
		if got := aimAt(arg); got != want {
			t.Errorf("aimAt(%q) = %+v, want %+v", arg, got, want)
		}
	}
}

func TestWithoutProvider(t *testing.T) {
	w := start(t, false, small)
	w.open("model", "")
	w.see("No model")
	w.see("No provider with models is connected")
	w.show("Models without a provider")
	w.open("reasoning", "")
	w.see("There is no model yet")
}

func TestModelOfNewSessions(t *testing.T) {
	w := start(t, true, wide)
	w.open("model", "")
	w.see("model-b")
	w.see("The chat has no session yet")
	w.show("Models without a session")
	w.h.Press("down")
	w.h.Press("enter")
	w.until("the other model for new sessions", func() bool { return w.chat("").GetModel() == "model-b" })
	w.see("● model-b")
}

func TestModelOfSession(t *testing.T) {
	w := start(t, true, wide)
	id := w.session()
	w.open("model", "")
	w.see("● model-a")
	w.show("Models")

	w.h.Press("down")
	w.h.Press("o")
	w.see("The next reply comes from")
	w.show("Model for one reply")
	w.h.Press("u")
	w.until("the other model in the session", func() bool { r := w.chat(id); return r.GetOwnModel() && r.GetModel() == "model-b" })
	w.see("chosen for this session")
	w.h.Press("i")
	w.see("Provider")
	w.h.Press("esc")
	w.h.Press("x")
	w.until("the default model in the session", func() bool { r := w.chat(id); return !r.GetOwnModel() && r.GetModel() == "model-a" })

	// The search narrows the table, and the form takes a model with an effort.
	w.h.Press("f")
	w.h.Type("model-b")
	w.gone("● model-a")
	w.h.Press("enter")
	w.h.Press("w")
	w.see("Use it for")
	w.show("Model with an effort")
	w.button("Use it")
	w.until("the form's model", func() bool { return w.chat(id).GetModel() == "model-b" })
	w.gone("Use it for")
	w.h.Press("f")
	w.h.Press("enter")

	w.h.Press("g")
	w.until("the model for new sessions too", func() bool { return w.chat("").GetModel() == "model-b" })
}

func TestReplies(t *testing.T) {
	w := start(t, true, wide)
	id := w.session()
	w.open("busy", "")
	w.see("Messages while busy")
	w.see("Ask before file edits")
	w.show("Replies")

	w.open("model", "busy queue")
	w.see("Queue your message")
	w.h.Press("u")
	w.until("queueing in the session", func() bool { r := w.chat(id); return r.GetOwnBusy() && r.GetBusy() == "queue" })
	w.see("Default while busy")
	w.h.Press("b")
	w.until("the default while busy", func() bool { return !w.chat(id).GetOwnBusy() })

	w.open("model", "busy steer")
	w.see("Steer")
	w.h.Press("g")
	w.until("steering for new sessions", func() bool { return w.chat("").GetBusy() == "steer" && w.chat(id).GetBusy() == "steer" })

	w.open("model", "fast on")
	w.see("Priority processing")
	w.h.Press("u")
	w.until("the fast speed", func() bool { return w.chat(id).GetSpeed() == "fast" })
	w.see("Default speed")
	w.h.Press("x")
	w.until("the default speed", func() bool { return !w.chat(id).GetOwnSpeed() })

	w.h.Press("end")
	w.h.Press("u")
	w.until("the session's own policy", func() bool { p := policies.Get()[id]; return p.GetOwn() && p.GetPolicy() == "session" })
	w.show("File edit policy")
	w.h.Press("f")
	w.until("the profile's policy", func() bool { return !policies.Get()[id].GetOwn() })
}

func TestMixtures(t *testing.T) {
	w := start(t, true, wide)
	id := w.session()
	if _, err := save(t.Context(), w.env, settingOf(keyMixtures, map[string]any{
		"council": map[string]any{"provider": "fake", "model": "model-a", "reference_models": []string{"fake:model-b"}},
	})); err != nil {
		t.Fatal(err)
	}
	w.open("moa", "")
	w.see("council")
	w.see("Advised by")
	w.show("Mixtures")
	w.h.Press("down")
	w.h.Press("enter")
	w.until("the mixture in the session", func() bool { return w.chat(id).GetMixture() == "council" })
	w.see("Reset to default")
	w.h.Press("x")
	w.until("no mixture", func() bool { return w.chat(id).GetMixture() == "" })
	w.h.Press("m")
	w.see("The mixture for single messages")
	w.h.Type("Which roses last?")
	w.button("Send")
	w.until("the message", func() bool { got := w.sent.Load(); return got != nil && *got == "/moa Which roses last?" })
}

func TestAccount(t *testing.T) {
	w := start(t, true, wide)
	w.session()
	w.open("model", "account")
	w.see("When the account runs out")
	w.show("Accounts")
	w.h.Press("end")
	w.h.Press("u")
	w.see("● Switch accounts")
	w.h.Press("home")
	w.h.Press("u")
	w.see("● Stop")
	w.h.Advance(20 * time.Second)
	w.h.Press("x")
	w.see("nothing to wait")
}

func TestFallbacks(t *testing.T) {
	w := start(t, true, wide)
	w.open("fallbacks", "")
	w.see("There are no fallback models")
	w.h.Press("a")
	w.see("model-b")
	w.h.Type("model-b")
	w.h.Advance(time.Second)
	w.show("Choices for a fallback model")
	w.pick()
	w.see("Every fallback model is set up")
	w.show("Fallback model")
	if got := w.chain(); len(got) != 1 || got[0] != "fake:model-b" {
		t.Fatalf("The fallback models are %q.", got)
	}
	w.h.Press("a")
	w.see("Add a fallback model")
	w.see("model-a")
	w.h.Type("model-a")
	w.pick()
	w.until("two models", func() bool { return len(w.chain()) == 2 })
	w.see("fake:model-a")
	w.h.Press("j")
	w.until("the other order", func() bool { return w.chain()[0] == "fake:model-a" })
	w.see("1  fake:model-a")
	w.h.Press("l")
	w.see("Send one short request")
	w.h.Press("y")
	w.see("Answered in")
	w.show("Fallback model answers")
	w.h.Press("d")
	w.see("from the fallback models?")
	w.h.Press("y")
	w.until("one model", func() bool { return len(w.chain()) == 1 })
}

func TestShortcuts(t *testing.T) {
	w := start(t, true, wide)
	id := w.session()
	w.open("model", "shortcuts")
	w.see("There are no shortcuts")
	w.h.Press("a")
	w.see("Lowercase letters")
	w.show("Shortcut form")
	w.h.Press("esc")
	w.gone("Lowercase letters")

	w.tab("Models")
	w.see("model-b")
	w.h.Press("f")
	w.h.Type("model-b")
	w.h.Press("enter")
	w.h.Press("s")
	w.see("Lowercase letters")
	w.write("Shortcut", "quick")
	w.button("Save")
	w.gone("Lowercase letters")
	w.tab("Shortcuts")
	w.see("quick")
	w.show("Shortcuts list")
	w.h.Press("u")
	w.until("the shortcut's model", func() bool { return w.chat(id).GetModel() == "model-b" })
	w.h.Press("d")
	w.see("Remove the shortcut quick?")
	w.h.Press("y")
	w.see("There are no shortcuts")
}

var tall = style.Size{W: 100, H: 40}

// retiring adds a provider with a model that is about to be retired, which makes the server warn about it.
func (w *window) retiring() {
	w.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/models") {
			http.NotFound(out, r)
			return
		}
		out.Header().Set("Content-Type", "application/json")
		_, _ = out.Write([]byte(`{"object":"list","data":[{"id":"gold","object":"model","context_length":200000,"status":"deprecated",` +
			`"pricing":{"prompt":"500","completion":"1000"}}]}`))
	}))
	w.Cleanup(ts.Close)
	if _, err := providers(w.env).Add(w.Context(), &providerv1.AddRequest{Spec: "custom", Name: "vault", BaseUrl: ts.URL + "/v1"}); err != nil {
		w.Fatal(err)
	}
	if _, err := providers(w.env).SetPrimary(w.Context(), &providerv1.SetPrimaryRequest{Provider: "fake", Model: "model-a"}); err != nil {
		w.Fatal(err)
	}
}

func TestWarning(t *testing.T) {
	w := start(t, true, wide)
	w.retiring()
	id := w.session()
	w.open("model", "gold")
	w.see("200k")
	w.see("about to be")
	w.show("Model with a warning")
	w.h.Press("u")
	w.see("Choose another model")
	w.show("Warning")
	w.button("Choose another model")
	w.gone("Choose another model")
	if r := w.chat(id); r.GetModel() != "model-a" {
		t.Fatalf("The model is %s.", r.GetModel())
	}
	w.h.Press("u")
	w.see("Choose another model")
	w.button("Use it")
	w.until("the session's model", func() bool { return w.chat(id).GetModel() == "gold" })

	// New sessions can start unattended, so the only way to agree is to stop the warning for good.
	w.h.Act(func() { w.env.SetSession(kit.Session{}) })
	w.see("The chat has no session yet")
	w.h.Press("u")
	w.see("Use it and stop asking")
	w.button("Use it and stop asking")
	w.until("the model for new sessions", func() bool { return w.chat("").GetModel() == "gold" })
}

// TestSmall shows every view in a terminal with 80 columns and 24 rows, and checks that its buttons still fit.
func TestSmall(t *testing.T) {
	w := start(t, true, small)
	w.session()
	for _, v := range []struct{ target, arg, want, button string }{
		{"model", "", "model-b", "Details"},
		{"fast", "", "Protected files", "Use here"},
		{"moa", "", "No mixture", "Use here"},
		{"model", "account", "Take turns", "Use here"},
		{"fallbacks", "", "There are no fallback models", "Add a model"},
		{"model", "shortcuts", "There are no shortcuts", "New shortcut"},
		{"reasoning", "", "Maximum", "Use for this model"},
		{"personality", "", "pirate", "Details"},
		{"quick-commands", "", "There are no quick commands", "New quick command"},
		{"size", "", "Execution guidance", "Measure again"},
	} {
		w.open(v.target, v.arg)
		w.see(v.want)
		w.gone("Loading")
		w.see(v.button)
		w.show(v.target + " " + v.arg)
	}
}
