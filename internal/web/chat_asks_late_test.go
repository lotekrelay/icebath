package web

import (
	"strings"
	"testing"
	"time"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
)

// asksTwo starts two conversations in the browser and returns both. The second one shows.
func asksTwo(r *rig) (one, two string) {
	r.t.Helper()
	r.Say("hello one")
	one = r.Session()
	r.See("Understood.")
	r.Idle(one)
	r.Press("Alt+C")
	r.Until("a new conversation", `location.pathname === '/webapp/chat'`)
	asksFocused(r)
	r.Say("hello two")
	r.Until("another conversation", `/chat\/.+/.test(location.pathname) && !location.pathname.endsWith(`+quoted(one)+`)`)
	two = r.Session()
	r.Idle(two)
	return one, two
}

func asksShow(r *rig, session string) {
	r.t.Helper()
	r.Visit("chat/" + session)
	r.Until("the conversation", `location.pathname.endsWith(`+quoted(session)+`)`)
	asksFocused(r)
}

// TestChatAsksLateChanges holds back what the server answers between the calls of one change, and shows another conversation meanwhile. The rest of the
// change goes to the conversation it was made in, and the other one keeps what it had.
func TestChatAsksLateChanges(t *testing.T) {
	r := talk(t, newModel(t), options{})
	one, two := asksTwo(r)
	r.watchCalls()

	// The policy for edits is set after the revision was read.
	asksShow(r, one)
	r.Until("the model of it", `document.querySelector('.model-at')?.innerText.includes('model-a')`)
	knobsPalette(r, "Ask before edits")
	r.Until("the picker", `document.querySelectorAll('.pick').length > 1`)
	r.Eval(`window.hold = 'SessionService/Resolve'`, nil)
	knobsPicker(r, "always")
	r.Until("the revision on its way", `window.waits.length > 0`)
	asksShow2(r, two)
	r.Eval(`window.let()`, nil)
	asksDebug(r)
	r.Eventually("the policy in the first", func() bool { return strings.Contains(knobsKept(r, one), `"tools.edit_approval":"ask"`) })
	if strings.Contains(knobsKept(r, two), `"tools.edit_approval":"ask"`) {
		t.Fatal("The other conversation got the policy.")
	}
	r.Until("no picker", `!document.querySelector('.picker')`)

	// A model goes past the guards of the server first.
	asksShow(r, one)
	r.Press("Alt+M")
	r.See("model-b")
	r.Eval(`window.hold = 'ProviderService/Guard'`, nil)
	knobsPicker(r, "model-b")
	r.Until("the guard on its way", `window.waits.length > 0`)
	asksShow2(r, two)
	r.Eval(`window.let()`, nil)
	r.Eventually("the model in the first", func() bool { return knobsHold(r, one).GetModel() == "model-b" })
	if knobsHold(r, two).GetOwnModel() {
		t.Fatal("The other conversation got the model.")
	}
	r.Until("no picker", `!document.querySelector('.picker')`)

	// A step of the effort counts after a moment. Another conversation shows before it is over.
	asksShow(r, one)
	r.Until("the steps", `document.querySelector('.steps button')`)
	r.Press("Alt+N")
	r.Until("a step with the focus", `document.activeElement.closest('.steps')`)
	r.Press("End")
	r.Visit("chat/" + two)
	r.Eventually("the effort in the first", func() bool { return knobsHold(r, one).GetOwnEffort() })
	if knobsHold(r, two).GetOwnEffort() {
		t.Fatal("The other conversation got the effort.")
	}

	// Everything is taken back in the conversation that was asked about, though another one shows when the person says yes.
	r.Visit("chat/" + one + "?panel=settings")
	r.Until("the way back", `document.querySelector('.reset .btn')`)
	r.Until("it with the focus", `(() => { const b = document.querySelector('.reset .btn'); b.focus(); return document.activeElement === b })()`)
	r.Press("Enter")
	asksReady(r, "/defaults")
	r.Eval(`window.hold = 'AgentService/Confirm'`, nil)
	r.Press("Ctrl+Alt+1")
	r.Until("the word on its way", `!`+askCard)
	asksShow2(r, two)
	r.Eval(`window.let()`, nil)
	r.Eventually("everything back in the first", func() bool {
		k := knobsHold(r, one)
		return !k.GetOwnModel() && !k.GetOwnEffort() && !strings.Contains(knobsKept(r, one), `"tools.edit_approval":"ask"`)
	})
}

// asksShow2 shows a conversation while a picker or a panel may still be over it, so nothing is said about the focus.
func asksShow2(r *rig, session string) {
	r.t.Helper()
	r.Visit("chat/" + session)
	r.Until("the conversation", `location.pathname.endsWith(`+quoted(session)+`)`)
}

// TestChatAsksLateRemedy has the accounts rotate for good, which is one call before the message goes again. Another conversation shows in between.
func TestChatAsksLateRemedy(t *testing.T) {
	m := newModel(t)
	g := asksGated(t, m)
	r := talk(t, m, options{Prepare: func(r *rig) { asksSet("general.timezone", "Europe/Zurich")(r); asksTwoAccounts(r) }})
	one, two := asksTwo(r)
	provider := ask(r, r.providers().List, &providerv1.ListRequest{}).GetPrimaryProvider()
	for _, account := range []string{"api-key", "work"} {
		ask(r, r.providers().SetTurns, &providerv1.SetTurnsRequest{Provider: provider, Account: account, On: true})
	}
	asksShow(r, one)
	g.spend(r, "the one that ran out")
	r.watchCalls()
	r.Eval(`window.hold = 'ProviderService/SetOnExhausted'`, nil)
	was, before := len(r.Stored(two)), g.second.Load()
	asksRemedy(r, "Always rotate accounts")
	r.Until("the setting on its way", `window.waits.length > 0`)
	asksShow2(r, two)
	r.Eval(`window.let()`, nil)
	asksDebug(r)
	r.Eventually("the other account to answer", func() bool { return g.second.Load() > before })
	r.Idle(one)
	r.Idle(two)
	if now := len(r.Stored(two)); now != was {
		t.Fatalf("The other conversation has %d messages and had %d.", now, was)
	}
	r.Eventually("the answer in the first", func() bool {
		all := r.Stored(one)
		return len(all) > 0 && all[len(all)-1].GetText() == "Understood."
	})
}

// TestChatAsksLateAnswer moves the window to another profile while the fallback models of the first one are checked. The answer is not shown as that of the
// other profile.
func TestChatAsksLateAnswer(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{Prepare: func(r *rig) {
		asksCellar(r, m)
		asksSet("agent.fallback_providers", "['"+knobsHold(r, "").GetProvider()+":model-b']")(r)
	}})
	r.watchCalls()
	r.Visit("chat?panel=settings&about=checks")
	r.Reach("Check them")
	r.Eval(`window.hold = 'AgentService/CheckFallbacks'`, nil)
	r.Press("Enter")
	r.Until("the check on its way", `window.waits.length > 0`)
	r.moves("cellar")
	r.Eval(`window.let()`, nil)
	time.Sleep(500 * time.Millisecond)
	if r.Has(".verdicts li") {
		t.Fatal("The verdicts of the first profile show in the other one.")
	}
}

func asksDebug(r *rig) {
	time.Sleep(3 * time.Second)
	var out string
	r.Eval(`JSON.stringify([window.sent.slice(-25), [...document.querySelectorAll('.toast, [role=dialog], .outcome')].map(e => e.innerText)])`, &out)
	r.t.Log("DEBUG", out)
}
