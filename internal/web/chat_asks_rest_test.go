package web

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// asksStill is true once what stands in front took no answer for longer than its pause.
const asksStill = `performance.now() > (window.asksAt ??= performance.now()) + 750 && (delete window.asksAt, true)`

// asksFeed gives the page an event in the server's own form, as the stream of the conversation does. It is for what no scripted provider brings the
// server to send. Everything the page does about it goes to the real server.
func asksFeed(r *rig, session string, event *agentv1.WatchResponse) {
	r.t.Helper()
	data, err := protojson.Marshal(event)
	if err != nil {
		r.t.Fatal(err)
	}
	r.Eval(`Promise.all([import('/webapp/js/link/sessions.js'), import('/webapp/js/gen/plugins_agent.js'), import('/webapp/js/core/signal.js')]).then(([s, g, c]) => {
		c.root((end) => { const on = s.follow('', `+quoted(session)+`), e = g.WatchResponse.decode(`+string(data)+`); for (const l of [...on.listeners]) l.event(e); setTimeout(end, 0) })
	})`, nil)
}

// asksFailed feeds a failure with one remedy, in the words the server has for it (agent/failure/words.go), and waits until it can be pressed.
func asksFailed(r *rig, session string, remedy *agentv1.Remedy) {
	r.t.Helper()
	asksFeed(r, session, &agentv1.WatchResponse{Event: &agentv1.WatchResponse_Failure{Failure: &agentv1.Failure{Layer: "provider", Message: "The reply failed, and this helps: " + remedy.GetLabel() + ".", Remedies: []*agentv1.Remedy{remedy}}}})
	r.Until("the remedy "+remedy.GetLabel(), `document.querySelector('.trouble')?.innerText.includes(`+quoted("this helps: "+remedy.GetLabel())+`)`)
	r.Until("a settled remedy", asksStill)
}

// asksRan reports whether the server answered a command in the conversation, from the events it keeps: with its name, or with words that only it says.
func asksRan(r *rig, session, profile, command string) bool {
	for _, e := range ask(r, r.agent().Events, &agentv1.EventsRequest{SessionId: session, Profile: profile}).GetEvents() {
		if strings.HasPrefix(strings.TrimPrefix(e.GetNoted().GetCommand(), "/"), command) || strings.Contains(e.GetNoted().GetText()+e.GetNotice(), command) {
			return true
		}
	}
	return false
}

// asksLed reports whether the page of the providers shows, or where no place brings one, whether the server said it in the conversation.
func asksLed(r *rig, session string) func() bool {
	return func() bool {
		var there bool
		r.Eval(`!location.pathname.includes('/chat')`, &there)
		return there || asksRan(r, session, "", "providers")
	}
}

// TestChatAsksFedRemedies presses the remedies no scripted provider brings the server to offer. The failure is fed to the page in the server's form and
// words, and what each remedy does is read back from the real server.
func TestChatAsksFedRemedies(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{})
	r.Say("hello")
	id := r.Session()
	r.See("Understood.")
	r.Idle(id)

	asksFailed(r, id, &agentv1.Remedy{Kind: agentv1.RemedyKind_REMEDY_KIND_COMPRESS, Label: "Summarize the session", About: "Summarize older messages to make room in the session.", Line: "/compress"})
	asksRemedy(r, "Summarize the session")
	r.Eventually("the command /compress", func() bool { return asksRan(r, id, "", "Too few messages to summarize yet") })
	r.Idle(id)

	asksFailed(r, id, &agentv1.Remedy{Kind: agentv1.RemedyKind_REMEDY_KIND_RUN_DOCTOR, Label: "Check icebath", About: "Check storage and the server.", Line: "/doctor"})
	asksRemedy(r, "Check icebath")
	r.Eventually("the page of the check, or its command", func() bool {
		var there bool
		r.Eval(`!location.pathname.includes('/chat')`, &there)
		return there || asksRan(r, id, "", "doctor")
	})
	r.Visit("chat/" + id)
	asksFocused(r)
	r.Idle(id)

	// The server gives an address where nothing answers many minutes before it says so, so this failure is fed too.
	provider := knobsHold(r, id).GetProvider()
	asksFailed(r, id, &agentv1.Remedy{Kind: agentv1.RemedyKind_REMEDY_KIND_CHECK_ENDPOINT, Label: "Check Local", About: "Check the server address set for Local.", Line: "/providers " + provider, Provider: provider})
	asksRemedy(r, "Check Local")
	r.Eventually("the providers", asksLed(r, id))
	r.Visit("chat/" + id)
	asksFocused(r)
	r.Idle(id)

	asksFailed(r, id, &agentv1.Remedy{Kind: agentv1.RemedyKind_REMEDY_KIND_CHOOSE_EFFORT, Label: "Choose the reasoning effort", About: "Pick an effort the provider offers for this model.", Line: "/reasoning"})
	asksRemedy(r, "Choose the reasoning effort")
	knobsPicker(r, "high")
	r.Eventually("the effort", func() bool { return knobsHold(r, id).GetEffort() == "high" })
	r.Until("no picker", `!document.querySelector('.picker')`)

	// A time to come counts down. The server waits for nothing here, since the account is at no limit, so the message goes again at once.
	for _, at := range []time.Duration{time.Hour, -time.Minute} {
		before := len(m.Asked())
		asksFailed(r, id, &agentv1.Remedy{Kind: agentv1.RemedyKind_REMEDY_KIND_RETRY_AT, Label: fmt.Sprint("Send it again ", at), About: "Send your last message again then.", At: timestamppb.New(time.Now().Add(at)), Provider: provider})
		if at > 0 {
			r.Until("the time that is left", `/In (59m|1h)/.test(document.querySelector('.trouble').innerText)`)
			asksShots(r, "remedy-time")
		}
		asksRemedy(r, "Send it again")
		r.Eventually("the message to go again", func() bool { return len(m.Asked()) > before })
		r.Until("no trouble", `!document.querySelector('.trouble')`)
		r.Idle(id)
	}

	// The sign-in itself belongs to the sheet of the Models place. The test answers for it, and the message goes again.
	before := len(m.Asked())
	asksFeed(r, id, &agentv1.WatchResponse{Event: &agentv1.WatchResponse_SignIn{SignIn: &agentv1.SignIn{SessionId: id, Provider: provider, Words: "The sign-in ran out.",
		Remedies: []*agentv1.Remedy{{Kind: agentv1.RemedyKind_REMEDY_KIND_SIGN_IN, Label: "Sign in again", About: "Sign in again, so the message can be answered.", Provider: provider}}}}})
	r.Until("the failed sign-in", `document.querySelector('.trouble')?.innerText.includes('The sign-in ran out.')`)
	r.Until("a settled remedy", asksStill)
	asksRemedy(r, "Sign in again")
	r.Until("the sheet, for this provider and profile", `(async () => { const { wanted } = await import('/webapp/js/link/desk.js'); const w = wanted.peek(); return w?.need === 'signin' && w.subject.provider === `+quoted(provider)+` && w.subject.profile === 'default' })()`)
	r.Eval(`import('/webapp/js/link/desk.js').then(({ wanted }) => { wanted.peek().done(true) })`, nil)
	r.Eventually("the message to go again", func() bool { return len(m.Asked()) > before })
	r.Idle(id)

	asksFailed(r, id, &agentv1.Remedy{Kind: agentv1.RemedyKind_REMEDY_KIND_NEW_SESSION, Label: "Start a new session", About: "End this session and start a new one in its place.", Line: "/new"})
	asksRemedy(r, "Start a new session")
	// The server asks before it ends a conversation that has something to lose, and does it at once otherwise.
	r.Until("another conversation, or the question", `!location.pathname.endsWith(`+quoted(id)+`) || `+askCard)
	if r.Has(".asks > .ask") {
		asksReady(r, "/new")
		r.Press("Ctrl+Alt+1")
	}
	r.Until("another conversation", `!location.pathname.endsWith(`+quoted(id)+`)`)
	if next := r.Session(); next == id {
		t.Fatal("The conversation is the same one.")
	}
}

// asksRouted stands in front of a model and answers for it by the model a request names: with a status, or as the model behind it does.
func asksRouted(t *testing.T, m *model, fails map[string]int) {
	at, err := url.Parse(strings.TrimSuffix(m.URL, "/v1"))
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(at)
	proxy.FlushInterval = -1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var asked struct{ Model string }
		_ = json.Unmarshal(body, &asked)
		if status := fails[asked.Model]; status != 0 && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			if status == http.StatusNotFound {
				fmt.Fprint(w, `{"error":{"message":"The model does not exist.","type":"invalid_request_error","code":"model_not_found"}}`)
			} else {
				fmt.Fprint(w, `{"error":{"message":"You have no credit left.","type":"insufficient_quota","code":"insufficient_quota"}}`)
			}
			return
		}
		r.Body, r.ContentLength = io.NopCloser(strings.NewReader(string(body))), int64(len(body))
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(server.CloseClientConnections)
	t.Cleanup(server.Close)
	m.URL = server.URL + "/v1"
}

// TestChatAsksNoCredit has the provider answer that no credit is left. The failure and its remedy are the server's own.
func TestChatAsksNoCredit(t *testing.T) {
	m := newModel(t)
	fails := map[string]int{"model-a": http.StatusPaymentRequired}
	asksRouted(t, m, fails)
	r := talk(t, m, options{})
	r.Say("spend")
	id := r.Session()
	r.Within(time.Minute, "the failure", `document.querySelector('.trouble')`)
	r.Idle(id)
	r.Until("a settled remedy", asksStill)
	asksShots(r, "no-credit")
	asksRemedy(r, "Add credit")
	r.Eventually("the providers", asksLed(r, id))
}

// asksCellar gives the server a second profile named cellar with the same model, and returns the name of its provider.
func asksCellar(r *rig, m *model) string {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Join(r.Dir, "profiles", "cellar"), 0o700); err != nil {
		r.t.Fatal(err)
	}
	spec := ""
	for _, p := range ask(r, r.providers().List, &providerv1.ListRequest{}).GetProviders() {
		if p.GetReady() {
			spec = p.GetSpec()
		}
	}
	name := ask(r, r.providers().Connect, &providerv1.ConnectRequest{Profile: "cellar", Spec: spec, BaseUrl: m.URL, Fields: map[string]string{"api_key": asksFirstKey}}).GetProvider().GetName()
	ask(r, r.providers().SetPrimary, &providerv1.SetPrimaryRequest{Profile: "cellar", Provider: name, Model: "model-a"})
	return name
}

// TestChatAsksRemedyOfAnotherProfile has a conversation of a second profile fail while the window is in the first. The remedy is a command of that
// conversation, and nothing of it reaches the window's profile. The panel then says whose shortcuts there are, and goes to that profile.
func TestChatAsksRemedyOfAnotherProfile(t *testing.T) {
	m := newModel(t)
	g := asksGated(t, m)
	r := talk(t, m, options{Prepare: func(r *rig) { asksCellar(r, m) }})
	r.Visit("chat?profile=cellar")
	r.Until("a new conversation of the profile", `location.search.includes('cellar') && document.querySelector('.model-at')?.innerText.includes('model-a')`)
	asksFocused(r)
	g.refused.Store(asksFirstKey)
	r.Say("hello there")
	id := r.Session()
	r.Within(time.Minute, "the failure", `document.querySelector('.trouble')`)
	r.Idle(id)
	r.Until("a settled remedy", asksStill)
	asksRemedy(r, "Change the key")
	r.Eventually("the command in the other profile", func() bool { return asksRan(r, id, "cellar", "providers") })
	r.Until("the conversation still on screen", `location.pathname.endsWith(`+quoted(id)+`)`)

	r.Visit("chat/" + id + "?profile=cellar&panel=settings&about=shortcuts")
	r.See("belong to the profile cellar, and this window shows default.")
	asksShots(r, "knobs-whose")
	r.Until("the way there", `(() => { const b = [...document.querySelectorAll('.holds button')].find(b => b.innerText === 'Go to cellar'); b?.focus(); return b && document.activeElement === b })()`)
	r.Press("Enter")
	r.Until("the profile of the window", `import('/webapp/js/link/here.js').then(({ here }) => here.profile.peek() === 'cellar')`)
}

// TestChatAsksClosedQuestion answers a question that takes its choices alone. The server asks one only for a command sent from a chat app, so the question
// of the agent is fed to the page once more as a closed one. The answer goes to the real question.
func TestChatAsksClosedQuestion(t *testing.T) {
	m := newModel(t)
	m.On("ASK", say{Tool: "clarify", Args: map[string]any{"questions": []any{map[string]any{"question": "Which editor?", "choices": []any{"Vim", "Emacs"}}}}}, say{Text: "Noted."})
	r := talk(t, m, options{})
	r.Say("ASK")
	id := r.Session()
	asksReady(r, "Which editor?")
	r.Until("a field for other words", `document.querySelector('.asks .ask input')`)
	asked := ask(r, r.agent().Events, &agentv1.EventsRequest{SessionId: id}).GetQuestions()
	if len(asked.GetQuestions()) != 1 {
		t.Fatal("The server asks ", asked)
	}
	asked.Questions[0].Closed = true
	data, err := protojson.Marshal(&agentv1.WatchResponse{Event: &agentv1.WatchResponse_Questions{Questions: asked}})
	if err != nil {
		t.Fatal(err)
	}
	r.Eval(`Promise.all([import('/webapp/js/link/sessions.js'), import('/webapp/js/gen/plugins_agent.js'), import('/webapp/js/core/signal.js')]).then(([s, g, c]) => {
		c.root((end) => { s.follow('', `+quoted(id)+`).prompts(g.WatchResponse.decode(`+string(data)+`), false); setTimeout(end, 0) })
	})`, nil)
	r.Until("no field for other words", `document.querySelector('.asks .ask .opts') && !document.querySelector('.asks .ask input')`)
	r.Until("a settled request", asksStill)
	asksShots(r, "question-closed")
	r.Press("Alt+G")
	r.Until("a choice with the focus", `document.activeElement.closest('.opts')`)
	r.Press("ArrowDown", "Space")
	r.Reach("Answer")
	r.Press("Enter")
	r.See("Noted.")
	asksTold(r, m, "Emacs")
	asksFocused(r)
}

// TestChatAsksKnobsRoute has the main model fail and a fallback answer, whose provider says that another model did. Both show in the block of the model.
func TestChatAsksKnobsRoute(t *testing.T) {
	m := newModel(t)
	asksRouted(t, m, map[string]int{"model-a": http.StatusNotFound})
	r := talk(t, m, options{Prepare: func(r *rig) {
		asksSet("agent.fallback_providers", "['"+knobsHold(r, "").GetProvider()+":model-b']")(r)
	}})
	r.Say("hello")
	id := r.Session()
	r.See("Understood.")
	r.Idle(id)
	r.Until("the fallback in the block", `/model-b answers now.*brought it in/.test(document.querySelector('.model').innerText.replace(/\s+/g, ' '))`)
	r.Until("the model that answered", `document.querySelector('.model').innerText.includes('The provider says model-a answered.')`)
	asksShots(r, "knobs-route")
}

// TestChatAsksKnobsAdvisers has a mixture ask its adviser, and holds the reply back while the page says how many advisers answered.
func TestChatAsksKnobsAdvisers(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	m.On("with advice", say{Text: "Well advised.", Until: hold})
	r := talk(t, m, options{Prepare: func(r *rig) {
		using := knobsHold(r, "").GetProvider()
		asksSet("agent.moa.presets", "{council: {provider: "+using+", model: model-a, reference_models: ['"+using+":model-b'], enabled: true}}", "agent.moa.active_preset", "council")(r)
	}})
	r.Say("with advice")
	r.Until("the advisers in the block", `/council, \d of 1 advisers answered/.test(document.querySelector('.model').innerText.replace(/\s+/g, ' '))`)
	r.Shot("knobs-advisers")
	close(hold)
	r.Idle(r.Session())
	r.Until("the end of it", `!/advisers answered/.test(document.querySelector('.model').innerText)`)
}
