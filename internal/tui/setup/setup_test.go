package setup_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// talk stands in for the conversation, wired the way the package comment says.
var talk = component.New(func(c *state.Ctx, _ shell.Visit) element.Node {
	session, open := state.UseState(c, "")
	draft, set := state.UseState(c, "")
	send := link.Do(c, link.Act[string]{Name: "Send", Inline: true, Call: func(ctx context.Context, conn link.Conn, text string) (link.Outcome, error) {
		sent, err := agentv1connect.NewAgentServiceClient(conn).Send(ctx, &agentv1.SendRequest{SessionId: session, Text: text})
		if err == nil {
			open(sent.GetSessionId())
		}
		return link.Outcome{}, err
	}})
	field := state.UseRef(c, component.TextHandle{})
	first := setup.Use(c, setup.Chat{Send: send.Run, Field: func() ui.Target { return field.Current }})
	chat := link.Session(c, "", session)
	var body element.Node = component.Text("Say something")
	if first.Due {
		body = first.Steps()
	} else if session != "" {
		body = ui.Show(chat, func(t link.Talk) element.Node {
			var all []element.Node
			for _, e := range t.Entries() {
				if m := e.Message; m.GetRole() == sessionsv1.Role_ROLE_USER || m.GetRole() == sessionsv1.Role_ROLE_ASSISTANT {
					all = append(all, component.Text(strings.TrimPrefix(m.GetRole().String(), "ROLE_")+": "+m.GetText()))
				}
			}
			return component.Col(component.Props{}, all...)
		})
	}
	var back element.Node
	if first.Held != "" {
		back = ui.Buttons(false, ui.Can("Take the message back", "", func() { set(first.Give()) }))
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}), component.Col(ui.Filling(component.Props{}), body), ui.Outcome(send), back,
		component.Input(component.InputProps{TextField: component.TextField{Ref: field,
			Field: component.Field[string]{Props: component.Props{Label: "Message", Style: style.Style{FlexShrink: style.Off}}, Value: state.Bind(draft, set)},
			OnSubmit: func(text string) {
				if set(""); !first.Take(text) {
					send.Run(text)
				}
			}}}))
})

// asks has an action that fails for want of a model, with the outcome link gives such a refusal.
var asks = component.New(func(c *state.Ctx, _ shell.Visit) element.Node {
	ask := link.Do(c, link.Act[struct{}]{Name: "Ask", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		all, err := providerv1connect.NewProviderServiceClient(conn).List(ctx, &providerv1.ListRequest{})
		if err == nil && all.GetPrimaryModel() == "" {
			return link.Outcome{Tone: link.Broke, Said: "No model is chosen.", Need: link.NeedModel}, nil
		}
		return link.Did("Asked " + all.GetPrimaryModel()), err
	}})
	command := ui.Do("Ask", "a", ask, struct{}{})
	ui.UseCommands(c, command)
	return component.Col(component.Props{Gap: 1}, ui.Buttons(false, command), ui.Outcome(ask))
})

// again runs setup on a page outside the conversation, the way the package comment says.
var again = component.New(func(c *state.Ctx, _ shell.Visit) element.Node {
	on, run := state.UseState(c, false)
	first := setup.Use(c, setup.Chat{Ended: func() { run(false) }})
	command := ui.Can("Run setup again", "g", func() { run(true) })
	command.Disabled = on
	ui.UseCommands(c, command)
	if on {
		return first.Again()
	}
	return ui.Buttons(false, command)
})

func start(t *testing.T, o harness.Options) *harness.Rig {
	chat := shell.Page{ID: "chat", Title: "Chat", Wide: true, View: func(v shell.Visit) element.Node { return talk(v) }}
	o.Places = []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{chat, {ID: "asks", Title: "Asks", View: func(v shell.Visit) element.Node { return asks(v) }}}, Sheets: map[link.Need]shell.Sheet{link.NeedModel: setup.Needed}}}
	return harness.Start(t, o)
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// guarded serves a model that takes one key.
func guarded(t *testing.T, m *harness.Model, key string) string {
	at, err := url.Parse(m.URL)
	if err != nil {
		t.Fatal(err)
	}
	pass := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: at.Scheme, Host: at.Host})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":{"message":"That key is not known here.","type":"invalid_request_error","code":"invalid_api_key"}}`))
			return
		}
		pass.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server.URL + "/v1"
}

func planned(t *testing.T, conn link.Conn) *setupv1.PlanResponse {
	t.Helper()
	plan, err := setupv1connect.NewSetupServiceClient(conn).Plan(background(t), &setupv1.PlanRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func listed(t *testing.T, conn link.Conn) *providerv1.ListResponse {
	t.Helper()
	all, err := providerv1connect.NewProviderServiceClient(conn).List(background(t), &providerv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestFirstReply(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			m := harness.NewModel(t)
			m.On("glacier", harness.Say{Text: "About as thick as a hill is tall."})
			r := start(t, o)
			strokes, typed := 0, 0
			press := func(keys ...string) { r.Keys(keys...); strokes += len(keys) }
			write := func(text string) { r.Type(text); typed += len(text) }

			r.See("Set up icebath")
			r.See("English")
			r.Shot("setup-1-language-" + name)
			press("enter")
			r.See("Runs on the icebath")
			if !r.Shows("✓ Language") {
				t.Fatalf("The language is chosen and not marked:\n%s", r.Text())
			}
			r.Shot("setup-2-connect-" + name)
			press("/")
			write("custom")
			press("enter", "enter")
			r.See("Server address")
			write(m.URL)
			r.Shot("setup-3-address-" + name)
			press("enter")
			r.See("Connect without a key")
			r.Shot("setup-4-ways-" + name)
			press("enter")
			r.See("model-b")
			r.See("✓ Language")
			r.Shot("setup-5-models-" + name)
			press("enter")
			r.See("Say something")
			if at := r.Focus(); at != "textbox Message" {
				t.Fatalf("The composer should have the keyboard once setup is over, not %s.", at)
			}
			write("How thick is a glacier?")
			press("enter")
			r.See("About as thick as a hill is tall.")
			t.Logf("%s: %d keys, and %d characters typed", name, strokes, typed)
			if plan := planned(t, r.Conn); plan.GetDue() || !plan.GetReady() {
				t.Fatalf("Setup should be over on the server: %v", plan)
			}
		})
	}
}

// connect takes the steps up to the list of models, with the model at address.
func connect(r *harness.Rig, address string) {
	r.See("English")
	r.Keys("enter")
	r.See("Runs on the icebath")
	r.Keys("/")
	r.Type("custom")
	r.Keys("enter", "enter")
	r.See("Server address")
	r.Type(address)
	r.Keys("enter")
	r.See("Connect without a key")
}

func TestAMessageTypedEarlyIsKeptAndSent(t *testing.T) {
	m := harness.NewModel(t)
	m.On("glacier", harness.Say{Text: "About as thick as a hill is tall."})
	r := start(t, harness.Options{Size: harness.Small})
	r.See("English")
	r.TabTo("textbox", "Message")
	r.Type("How thick is a glacier?")
	r.Keys("enter")
	r.See("Your message is kept")
	if at := r.Focus(); at != "textbox Message" {
		t.Fatalf("Keeping a message moved the keyboard to %s.", at)
	}
	r.Shot("setup-kept-small")
	r.TabTo("listbox", "Language")
	connect(r, m.URL)
	r.Keys("enter")
	r.See("model-b")
	r.See("Your message is kept")
	r.Keys("down", "enter")
	r.See("USER: How thick is a glacier?")
	r.See("About as thick as a hill is tall.")
	if all := listed(t, r.Conn); all.GetPrimaryModel() != "model-b" {
		t.Fatalf("New chats should start on the model the person chose, not on %s.", all.GetPrimaryModel())
	}
}

func TestAKeptMessageWaitsThroughASkip(t *testing.T) {
	m := harness.NewModel(t)
	m.On("glacier", harness.Say{Text: "About as thick as a hill is tall."})
	r := start(t, harness.Options{Size: harness.Small})
	r.See("English")
	r.TabTo("textbox", "Message")
	r.Type("How thick is a glacier?")
	r.Keys("enter")
	r.See("Your message is kept")
	r.TabTo("button", "Skip setup")
	r.Keys("enter")
	r.See("Say something")
	r.See("Take the message back")
	m.Connect(t, r.Conn) // A model comes from somewhere else, such as another window.
	r.See("USER: How thick is a glacier?")
	r.See("About as thick as a hill is tall.")
	r.Gone("Take the message back")
}

func TestAMessageTakenBackIsNotSent(t *testing.T) {
	m := harness.NewModel(t)
	r := start(t, harness.Options{})
	r.See("English")
	r.TabTo("textbox", "Message")
	r.Type("How thick is")
	r.Keys("enter")
	r.See("Your message is kept")
	r.Type("a glacier?")
	r.Keys("enter")
	r.TabTo("button", "Take the message back")
	r.Keys("enter")
	r.Gone("Your message is kept")
	r.Gone("Take the message back")
	r.See("How thick is") // The field holds it again.
	r.TabTo("listbox", "Language")
	connect(r, m.URL)
	r.Keys("enter")
	r.See("model-b")
	r.Keys("enter")
	r.See("Say something")
	r.Advance(2 * time.Second)
	time.Sleep(500 * time.Millisecond)
	for _, asked := range m.Asked() {
		if strings.Contains(asked, "glacier") || strings.Contains(asked, "How thick") {
			t.Fatalf("The message went out although the person took it back: %s", asked)
		}
	}
	r.TabTo("textbox", "Message")
	if text := r.Focused().Text(); !strings.Contains(text, "How thick is") {
		t.Fatalf("The field holds %q.", text)
	}
}

func TestAModelThatDoesNotAnswer(t *testing.T) {
	m := harness.NewModel(t)
	m.On("word ok", harness.Say{Fail: http.StatusBadRequest})
	r := start(t, harness.Options{Size: harness.Small})
	connect(r, m.URL)
	r.Keys("enter")
	r.See("model-b")
	r.Keys("enter")
	r.See("Try again")
	r.Shot("setup-no-answer-small")
	if at := r.Focus(); at != "button Try again" {
		t.Fatalf("Trying again should have the keyboard, not %s.", at)
	}
	r.Keys("enter")
	r.See("Try again")
	m.On("word ok", harness.Say{Text: "ok"})
	r.Until("the way out of setup", func() bool {
		if r.Shows("Try again") && r.Focus() == "button Try again" {
			r.Keys("enter")
		}
		return r.Shows("Say something")
	})
}

func TestSetupIsSkippedAndAskedForAgain(t *testing.T) {
	m := harness.NewModel(t)
	r := start(t, harness.Options{Size: harness.Small})
	r.See("English")
	r.TabTo("button", "Skip setup")
	r.Keys("enter")
	r.See("Say something")
	if plan := planned(t, r.Conn); plan.GetDue() {
		t.Fatalf("Setup is still due on the server: %v", plan)
	}
	// A message is no longer kept. It is sent, and what the server says about it is the conversation's to show.
	r.Until("the composer to have the keyboard", func() bool { return r.Focus() == "textbox Message" })
	r.Type("Anyone there?")
	r.Keys("enter")
	r.See("USER: Anyone there?")
	if r.Shows("Your message is kept") {
		t.Fatalf("The message is kept although setup was skipped:\n%s", r.Text())
	}
	// An action that needs a model opens the same choice in a dialog, and runs again once a model answers.
	r.Go("Asks")
	r.Keys("a")
	r.See("Runs on the icebath")
	r.Shot("setup-needed-small")
	r.Keys("/")
	r.Type("custom")
	r.Keys("enter", "enter")
	r.See("Server address")
	r.Type(m.URL)
	r.Keys("enter")
	r.See("Connect without a key")
	r.Keys("enter")
	r.See("model-b")
	r.Keys("enter")
	r.See("Asked model-a")
}

func TestOtherWaysToSetUp(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.See("English")
	r.TabTo("button", "Other ways to set up")
	r.Keys("enter")
	r.See("turn off optional features")
	r.Shot("setup-ways-small")
}

func TestSetupRunsOnAPageOfItsOwn(t *testing.T) {
	m := harness.NewModel(t)
	r := harness.Start(t, harness.Options{Size: harness.Small, Prepare: func(_ string, conn link.Conn) { m.Connect(t, conn) },
		Places: []shell.Place{{ID: "again", Title: "Again", Letter: "a", Pages: []shell.Page{{ID: "again", Title: "Again", View: func(v shell.Visit) element.Node { return again(v) }}}}}})
	stands := func() *setupv1.StateResponse {
		got, err := setupv1connect.NewSetupServiceClient(r.Conn).State(background(t), &setupv1.StateRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	r.See("Run setup again")
	r.Advance(time.Second)
	if stands().GetStarted() != nil {
		t.Fatal("A run started before the person asked for one.")
	}
	r.Keys("g")
	r.See("English")
	r.Until("the languages to have the keyboard", func() bool { return r.Focus() == "listbox Language" })
	if stands().GetStarted() == nil {
		t.Fatal("The server has no run although the steps show.")
	}
	r.Keys("enter")
	r.See("model-b")
	r.See("✓ Language")
	r.Shot("setup-again-small")
	r.Until("the models to have the keyboard", func() bool { return r.Focus() == "listbox Models" })
	r.Keys("down", "enter")
	r.See("Run setup again")
	r.Until("the run to finish", func() bool { return stands().GetFinished() != nil })
	if now, all := stands(), listed(t, r.Conn); now.GetDue() || now.GetFinished() == nil || all.GetPrimaryModel() != "model-b" {
		t.Fatalf("The run should be finished with the new model, not %s: %v", all.GetPrimaryModel(), now)
	}
	if len(m.Asked()) == 0 {
		t.Fatal("The server never asked the model for the reply that proves it.")
	}

	// Another run is skipped. Every step is configured, so it is never due.
	r.Keys("g")
	r.See("Skip setup")
	r.Until("the new run", func() bool { return stands().GetFinished() == nil })
	r.TabTo("button", "Skip setup")
	r.Keys("enter")
	r.See("Run setup again")
	if now := stands(); now.GetDue() {
		t.Fatalf("The skipped run is still open: %v", now)
	}
	r.TabTo("button", "Run setup again") // Without a composer the keyboard stays with the page.
}

// searches proves that / reaches the search of a list from a button beside it and from nowhere, and that a name typed right after it goes into
// the search and does nothing else. still names what shows only while nothing was chosen.
func searches(r *harness.Rig, list, button, name, still string) {
	r.T.Helper()
	r.Until("the list "+list, func() bool { return r.Focus() == "listbox "+list })
	for _, from := range []string{button, ""} {
		r.TabTo("button", button)
		if from == "" {
			r.Act(func() { r.Focused().Blur() })
			if at := r.Focus(); at != "nothing" {
				r.T.Fatalf("The keyboard should be nowhere, not on the %s.", at)
			}
		}
		r.Press("/")
		r.Type(name)
		r.Advance(100 * time.Millisecond)
		if at := r.Focused(); at == nil || at.Role() == "button" || at.Role() == "listbox" || !r.Shows(name) || !r.Shows(still) {
			r.T.Fatalf("From %q, / and %q should be in the search of %s. The keyboard is on %s:\n%s", from, name, list, r.Focus(), r.Text())
		}
		for range len(name) {
			r.Keys("backspace")
		}
	}
}

// many serves a model provider with enough models for a search.
func many(t *testing.T) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var all []string
		for i := range 12 {
			all = append(all, fmt.Sprintf(`{"id":"kestrel-%d","object":"model"}`, i))
		}
		fmt.Fprintf(w, `{"object":"list","data":[%s]}`, strings.Join(all, ","))
	}))
	t.Cleanup(server.Close)
	return server.URL + "/v1"
}

func TestSlashSearchesFromAnywhereInSetup(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	untouched := func() {
		t.Helper()
		if all := listed(t, r.Conn); len(all.GetProviders()) != 0 {
			t.Fatalf("Searching connected a provider: %v", all)
		}
	}
	r.See("English")
	searches(r, "Language", "Skip setup", "deutsch", "Other ways to set up")
	if plan := planned(t, r.Conn); plan.GetSteps()[0].GetState() == setupv1.StepState_STEP_STATE_DONE {
		t.Fatal("Searching chose a language.")
	}
	r.TabTo("listbox", "Language")
	r.Keys("home", "enter")
	r.See("Local model")
	searches(r, "What to connect", "Skip setup", "custom", "Skip this step")
	untouched()
	r.TabTo("listbox", "What to connect")
	r.Keys("/")
	r.Type("custom")
	r.Keys("enter", "enter")
	r.See("Server address")
	r.Type(many(t))
	r.Keys("enter")
	r.See("Connect without a key")
	r.Keys("enter")
	r.See("kestrel-1")
	searches(r, "Models", "Connect something else", "kestrel-11", "Choose the model new chats start on")
	if all := listed(t, r.Conn); all.GetPrimaryModel() != "" {
		t.Fatalf("Searching chose the model %s.", all.GetPrimaryModel())
	}
}

// TestEachStepIsMarkedAsTheNextOneOpens reads the mark of a step in the moment the step after it shows, without waiting.
func TestEachStepIsMarkedAsTheNextOneOpens(t *testing.T) {
	m := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		// The way of setup that has steps after the model.
		if _, err := setupv1connect.NewSetupServiceClient(conn).Start(background(t), &setupv1.StartRequest{Way: "full"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.See("○ Language")
	r.Until("the languages to have the keyboard", func() bool { return r.Focus() == "listbox Language" })
	r.Keys("enter")
	r.Until("the step for the model", func() bool { return r.Shows("Local model") })
	if !r.Shows("✓ Language") || !r.Shows("○ Model") {
		t.Fatalf("The language should be marked as the model's step opens, and nothing else:\n%s", r.Text())
	}
	r.Shot("setup-marked-wide")
	r.Keys("/")
	r.Type("custom")
	r.Keys("enter", "enter")
	r.See("Server address")
	r.Type(m.URL)
	r.Keys("enter")
	r.See("Connect without a key")
	r.Keys("enter")
	r.See("model-b")
	r.Until("the models to have the keyboard", func() bool { return r.Focus() == "listbox Models" })
	r.Keys("enter")
	r.Until("the step after the model", func() bool { return r.Shows("Keep it and go on") })
	if !r.Shows("✓ Language") || !r.Shows("✓ Model") {
		t.Fatalf("The model should be marked as the step after it opens:\n%s", r.Text())
	}
	r.Shot("setup-full-wide")
}

// TestAnOldAnswerDoesNotEmptyAMark keeps the server looking at the steps while the language is saved, so an answer to the page can be from a
// look that began before. The mark is there as the next step opens and stays.
func TestAnOldAnswerDoesNotEmptyAMark(t *testing.T) {
	for i := range 6 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			r := start(t, harness.Options{Size: harness.Small})
			r.See("English")
			r.Until("the languages to have the keyboard", func() bool { return r.Focus() == "listbox Language" })
			// The looks are the window's own, since the server shares one look among the questions of callers it sees alike.
			ctx, stop := context.WithCancel(background(t))
			var looks sync.WaitGroup
			looks.Go(func() {
				for ctx.Err() == nil {
					_, _ = setupv1connect.NewSetupServiceClient(r.Link.Client().Conn()).Plan(ctx, &setupv1.PlanRequest{})
				}
			})
			defer looks.Wait()
			defer stop()
			r.Keys("enter")
			r.Until("the step for the model", func() bool { return r.Shows("Local model") })
			for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				if !r.Shows("✓ Language") {
					t.Fatalf("The language is chosen and its mark is empty:\n%s", r.Text())
				}
				r.Advance(20 * time.Millisecond)
			}
		})
	}
}

// TestAStepThatWaitsAfterAllIsNotMarked takes the language away again right after the page saved it. The page follows the server.
func TestAStepThatWaitsAfterAllIsNotMarked(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.See("English")
	r.Until("the languages to have the keyboard", func() bool { return r.Focus() == "listbox Language" })
	config := configv1connect.NewConfigServiceClient(r.Conn)
	r.Press("enter")
	r.Until("the language on the server", func() bool {
		got, err := config.Get(background(t), &configv1.GetRequest{Key: "language.use"})
		return err == nil && strings.Contains(got.GetSetting().GetValue(), "en")
	})
	if _, err := config.Set(background(t), &configv1.SetRequest{Key: "language.use", Value: `""`}); err != nil {
		t.Fatal(err)
	}
	r.Until("the language to wait again on the server", func() bool {
		return planned(t, r.Conn).GetSteps()[0].GetState() == setupv1.StepState_STEP_STATE_DUE
	})
	r.Until("the step for the model", func() bool { return r.Shows("Local model") })
	r.Until("the mark to follow the server", func() bool { return r.Shows("○ Language") })
}

// anew is the conversation with a key that starts a new one, which draws everything about it from nothing.
var anew = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	n, next := state.UseState(c, 0)
	ui.UseCommands(c, ui.Can("New chat", "f6", func() { next(n + 1) }))
	return component.Col(ui.Filling(component.Props{}), component.Text("Chat "+fmt.Sprint(n)), talk(v).Key(fmt.Sprint(n)))
})

// TestASkipElsewhereEndsTheStepsHere has another client skip setup while the steps show, right after a change that has the page read them
// again. The page leaves the steps and stays out of them, in a new conversation too.
func TestASkipElsewhereEndsTheStepsHere(t *testing.T) {
	pages := []shell.Place{{ID: "chat", Title: "Chat", Letter: "c", Pages: []shell.Page{{ID: "chat", Title: "Chat", Wide: true, View: func(v shell.Visit) element.Node { return anew(v) }}}}}
	check := func(t *testing.T, r *harness.Rig) {
		service := setupv1connect.NewSetupServiceClient(r.Conn)
		stands := func() *setupv1.StateResponse {
			got, err := service.State(background(t), &setupv1.StateRequest{})
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		r.See("English")
		if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(background(t), &configv1.SetRequest{Key: "language.use", Value: `"de"`}); err != nil {
			t.Fatal(err)
		}
		if _, err := service.Skip(background(t), &setupv1.SkipRequest{}); err != nil {
			t.Fatal(err)
		}
		r.See("Say something")
		for n := range 3 {
			for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
				r.Advance(20 * time.Millisecond)
				if r.Shows("Set up icebath") || !r.Shows("Say something") {
					t.Fatalf("Setup came back in chat %d: %v\n%s", n, stands(), r.Text())
				}
			}
			r.Keys("f6")
			r.See("Chat " + fmt.Sprint(n+1))
			r.See("Say something")
		}
		if now := stands(); now.GetFinished() == nil || now.GetDue() {
			t.Fatalf("The server has a run again after the skip: %v", now)
		}
	}
	for i := range 3 {
		t.Run(fmt.Sprintf("here %d", i), func(t *testing.T) { check(t, harness.Start(t, harness.Options{Size: harness.Small, Places: pages})) })
	}
	t.Run("on another server", func(t *testing.T) {
		r := harness.Start(t, harness.Options{Size: harness.Small, Places: pages, Joins: true})
		r.See("English")
		r.Move(harness.Other(t))
		check(t, r)
	})
}

// TestWordsTypedBeforeTheServerAnswersStay types in the first moment of a window, before it knows whether setup is due.
func TestWordsTypedBeforeTheServerAnswersStay(t *testing.T) {
	early := false
	for i := 0; i < 6 && !early; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			r := start(t, harness.Options{Size: harness.Small})
			if early = !r.Shows("Set up icebath"); !early {
				return // The server was faster than the test. Another window may get there first.
			}
			if at := r.Focus(); at != "textbox Message" {
				t.Fatalf("The composer should have the keyboard from the first moment, not %s.", at)
			}
			r.Type("How thick is")
			r.See("English")
			r.Advance(300 * time.Millisecond)
			r.Type(" a glacier?")
			if at := r.Focused(); r.Focus() != "textbox Message" || !strings.Contains(at.Text(), "How thick is a glacier?") {
				t.Fatalf("The words went astray. The keyboard is on %s:\n%s", r.Focus(), r.Text())
			}
		})
	}
	if !early {
		t.Fatal("The server answered before the test could type in six windows, so this test proves nothing.")
	}
}
