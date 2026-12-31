package link_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	doctorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1/doctorv1connect"
	pausev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/pause/v1/pausev1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1/serverv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1/statusv1connect"
	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1/webappv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui2/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

func window(t *testing.T, view func(...element.Node) *element.Element) *harness.Rig {
	return harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t",
		Pages: []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return view() }}}}}})
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// stops pauses the server, follows whether it is paused, and asks first.
var stops = component.View(func(c *state.Ctx) element.Node {
	paused := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*pausev1.GetResponse), opts icebath.FollowOptions) error {
		return w.FollowPause(ctx, nil, emit, opts).Wait()
	})
	pause := link.Do(c, link.Act[string]{Name: "Pause", Ask: func(string) *link.Question {
		return &link.Question{Title: "Pause everything?", Text: "Nothing runs until you resume.", Yes: "Pause", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, why string) (link.Outcome, error) {
		if !link.Consented(ctx) {
			return link.Outcome{}, errors.New("The person was not asked.")
		}
		done, err := pausev1connect.NewPauseServiceClient(conn).Pause(ctx, &pausev1.PauseRequest{Reason: why, Everything: true})
		return link.Did(done.GetSaid()), err
	}})
	fail := link.Do(c, link.Act[struct{}]{Name: "Fail", Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		_, err := sessionsv1connect.NewSessionServiceClient(conn).Get(ctx, &sessionsv1.GetRequest{Id: "no-such-session"})
		return link.Outcome{}, err
	}})
	first, second := ui.Do("Pause", "p", pause, "a test"), ui.Do("Fail", "f", fail, struct{}{})
	ui.UseCommands(c, first, second)
	return component.Col(component.Props{Gap: 1}, ui.Show(paused, func(got *pausev1.GetResponse) element.Node {
		if got.GetHolding() == nil {
			return component.Text("It runs")
		}
		return component.Text("It is paused for " + got.GetHolding().GetReason())
	}), ui.Buttons(false, first, second))
})

func TestActionAsksThenActsAndTheStreamTells(t *testing.T) {
	r := window(t, stops)
	pauses := pausev1connect.NewPauseServiceClient(r.Conn)
	held := func() bool {
		got, err := pauses.Get(background(t), &pausev1.GetRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return got.GetHolding() != nil
	}
	r.See("It runs")
	r.Keys("p")
	r.See("Nothing runs until you resume.")
	r.Shot("question-80")
	r.Keys("n")
	r.Gone("Nothing runs until")
	if held() {
		t.Fatal("The server paused although the person said no.")
	}
	r.Keys("p")
	r.See("Nothing runs until")
	r.Keys("y")
	r.See("It is paused for a test")
	if !held() {
		t.Fatal("The server is not paused.")
	}
	r.See("Paused") // The header.
}

func TestFailureStaysUntilItIsDismissed(t *testing.T) {
	r := window(t, stops)
	r.See("It runs")
	r.Keys("f")
	r.See("Fail failed")
	r.Shot("failure-80")
	r.Advance(5 * time.Minute)
	if !r.Shows("Fail failed") {
		t.Fatal("The failure went away by itself.")
	}
	r.Keys("alt+n")
	r.See("Notifications")
	r.Keys("esc")
}

// TestSwitchingSessionsNeverWaitsForAStream opens and leaves sessions as fast as it can while their streams tell news. A lock held while
// a follower stops would hang here.
func TestSwitchingSessionsNeverWaitsForAStream(t *testing.T) {
	var choose func(string)
	r := window(t, component.View(func(c *state.Ctx) element.Node {
		id, set := state.UseState(c, "")
		choose = set
		return ui.Show(link.Session(c, "", id), func(talk link.Talk) element.Node { return component.Text("Open: " + talk.Title()) })
	}))
	ctx := background(t)
	sessions := sessionsv1connect.NewSessionServiceClient(r.Conn)
	var ids []string
	for _, title := range []string{"First", "Second", "Third"} {
		made, err := sessions.Create(ctx, &sessionsv1.CreateRequest{Title: title, Directory: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, made.GetSession().GetId())
	}
	stop := make(chan struct{})
	var news sync.WaitGroup
	news.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				read, err := sessions.Resolve(ctx, &sessionsv1.ResolveRequest{Ref: ids[i%3]})
				if err == nil {
					_, _ = sessions.Mark(ctx, &sessionsv1.MarkRequest{Id: ids[i%3], Pinned: new(i%2 == 0), ExpectedRevision: &read.GetSession().RuntimeRevision, ExpectedGeneration: &read.GetSession().RuntimeGeneration})
				}
			}
		}
	})
	began := time.Now()
	for i := range 300 {
		r.Act(func() { choose(ids[i%3]) })
	}
	close(stop)
	news.Wait()
	r.Act(func() { choose(ids[0]) })
	r.See("Open: First")
	if took := time.Since(began); took > 30*time.Second {
		t.Fatalf("Switching took %s.", took)
	}
	viewers, err := serverv1connect.NewServerServiceClient(r.Conn).Viewers(ctx, &serverv1.ViewersRequest{SessionId: ids[0]})
	if err != nil {
		t.Fatal(err)
	}
	if len(viewers.GetViewers()) != 1 || viewers.GetViewers()[0].GetName() != "icebath" || viewers.GetViewers()[0].IdleSeconds == nil {
		t.Fatalf("The server should know that this window shows the session and when the person was last here: %v", viewers.GetViewers())
	}
}

// TestTalkNamesTheSessionARenewalStarted renews a followed session as the window that holds it and expects the window to learn the ID of the one that replaced it.
func TestTalkNamesTheSessionARenewalStarted(t *testing.T) {
	var choose func(string)
	r := window(t, component.View(func(c *state.Ctx) element.Node {
		id, set := state.UseState(c, "")
		choose = set
		return ui.Show(link.Session(c, "", id), func(talk link.Talk) element.Node { return component.Text("Follows: " + talk.Session) })
	}))
	ctx := background(t)
	made, err := sessionsv1connect.NewSessionServiceClient(r.Conn).Create(ctx, &sessionsv1.CreateRequest{Title: "First", Directory: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	r.Act(func() { choose(made.GetSession().GetId()) })
	r.See("Follows: " + made.GetSession().GetId())
	next, err := agentv1connect.NewAgentServiceClient(r.Link.Client().Conn()).Renew(ctx, &agentv1.RenewRequest{SessionId: made.GetSession().GetId()})
	if err != nil {
		t.Fatal(err)
	}
	r.See("Follows: " + next.GetSessionId())
}

// TestTalkPassesItsEventsOn starts a voice conversation whose events the caller takes too, and one whose caller takes none.
func TestTalkPassesItsEventsOn(t *testing.T) {
	r := window(t, component.View(func(c *state.Ctx) element.Node { return component.Text("Quiet") }))
	quiet := &harness.Silence{}
	stage := func() speechv1.VoiceStage { return r.Root().Read(r.Link.Voice()).Stage }
	type told struct {
		kind  string
		stage speechv1.VoiceStage // What Voice said when the caller was told.
	}
	got := make(chan told, 64)
	r.Link.Talk(link.PushToTalk, icebath.VoiceOptions{Source: quiet, Sink: quiet, Events: func(e *speechv1.DuplexEvent) {
		switch e.GetEvent().(type) {
		case *speechv1.DuplexEvent_Ready:
			got <- told{"ready", stage()}
		case *speechv1.DuplexEvent_State:
			got <- told{e.GetState().GetStage().String(), stage()}
		}
	}})
	idle, listening := speechv1.VoiceStage_VOICE_STAGE_IDLE, speechv1.VoiceStage_VOICE_STAGE_LISTENING
	next := func(want told) {
		t.Helper()
		select {
		case is := <-got:
			if is != want {
				t.Fatalf("The caller was told %v, not %v.", is, want)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("The caller was never told %v.", want)
		}
	}
	next(told{"ready", speechv1.VoiceStage_VOICE_STAGE_UNSPECIFIED})
	next(told{idle.String(), idle})
	r.Until("the conversation", func() bool { return r.Link.Conversation() != nil })
	if err := r.Link.Conversation().Press(); err != nil {
		t.Fatal(err)
	}
	next(told{listening.String(), listening})
	r.Link.Hush()

	r.Link.Talk(link.PushToTalk, icebath.VoiceOptions{Source: quiet, Sink: quiet})
	r.Until("a conversation nobody else hears", func() bool { return stage() == idle })
}

func TestOwnChecksAndSectionsAreInTheReports(t *testing.T) {
	r := window(t, stops)
	ctx := background(t)
	conn := r.Link.Client().Conn()
	plan, err := doctorv1connect.NewDoctorServiceClient(conn).Checks(ctx, &doctorv1.ChecksRequest{})
	if err != nil {
		t.Fatal(err)
	}
	own := 0
	for _, check := range plan.GetChecks() {
		if check.GetClient() {
			own++
		}
	}
	if own != 4 {
		t.Errorf("The doctor has %d checks of the client, not 4.", own)
	}
	report, err := statusv1connect.NewStatusServiceClient(conn).Report(ctx, &statusv1.ReportRequest{Section: "terminal"})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.GetSections()) != 1 || !report.GetSections()[0].GetClient() {
		t.Errorf("The status report lacks the client's section: %v", report)
	}
}

func TestSettingsFileIsKeptAndNeverWrittenOver(t *testing.T) {
	var turn func(string)
	view := component.View(func(c *state.Ctx) element.Node {
		kept := link.Keep(c, "test.word", "none")
		turn = kept.Set
		return component.Text("Kept " + kept.Get())
	})
	r := window(t, view)
	r.See("Kept none")
	r.Act(func() { turn("ice") })
	r.See("Kept ice")
	path, err := link.File()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]any
	if err := json.Unmarshal(data, &values); err != nil || values["test.word"] != "ice" {
		t.Fatalf("The file holds %s: %v", data, err)
	}
	if filepath.Dir(path) == r.Dir {
		t.Fatal("The client's file lies in the server's settings folder.")
	}
}

func TestLostServerIsSaidAndFoundAgain(t *testing.T) {
	r := harness.Start(t, harness.Options{Joins: true, Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t",
		Pages: []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return stops() }}}}}})
	r.See("It runs")
	address, end := harness.Ending(t)
	r.Save(address)
	r.See("127.0.0.1")
	r.See("It runs")
	end()
	r.See("Reconnecting")
	if r.Link.Here().Connected {
		t.Fatal("The link says it is connected to a server that is gone.")
	}
	r.See("This may be out of date.")
	r.Shot("lost-144")
}

// signs is an action that works once the person signed in to another profile. The refusal is an outcome, or the error of the call.
var signs = component.New(func(c *state.Ctx, fails bool) element.Node {
	tries := state.UseRef(c, 0)
	act := link.Do(c, link.Act[struct{}]{Name: "Ask the model", Call: func(context.Context, link.Conn, struct{}) (link.Outcome, error) {
		if tries.Current++; tries.Current == 1 && fails {
			return link.Outcome{Of: "other"}, connect.NewError(connect.CodeUnauthenticated, "Sign in to Acme again.")
		} else if tries.Current == 1 {
			return link.Outcome{Tone: link.Broke, Said: "Sign in to Acme again.", Need: link.NeedSignIn, Of: "other"}, nil
		}
		return link.Did("The model answered."), nil
	}})
	k := ui.Do("Ask", "a", act, struct{}{})
	ui.UseCommands(c, k)
	return ui.Buttons(false, k)
})

func TestNeedOpensItsSheetAndTriesAgain(t *testing.T) {
	place := shell.Place{ID: "test", Title: "Test", Letter: "t", Pages: []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return signs(false) }}}}
	t.Run("without a sheet", func(t *testing.T) {
		r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{place}})
		r.Keys("a")
		r.See("Sign-in needed")
	})
	place.Sheets = map[link.Need]shell.Sheet{link.NeedSignIn: func(wanted link.Wanted, done func(bool)) element.Node {
		return component.Col(component.Props{Gap: 1}, component.Text("Sheet for "+wanted.Profile+": "+wanted.Text), ui.Button(ui.Can("I signed in", "", func() { done(true) }), true))
	}}
	for name, fails := range map[string]bool{"with a sheet": false, "with a sheet after an error": true} {
		t.Run(name, func(t *testing.T) {
			place.Pages = []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return signs(fails) }}}
			r := harness.Start(t, harness.Options{Size: harness.Small, Places: []shell.Place{place}})
			r.Keys("a")
			r.See("Sheet for other: Sign in to Acme again.")
			r.TabTo("button", "I signed in")
			r.Keys("enter")
			r.See("The model answered.")
		})
	}
}

// switches is what a page needs to keep the web client: its state, the switch, and signing browsers out.
var switches = component.View(func(c *state.Ctx) element.Node {
	turn, out := link.Do(c, link.WebappTurn()), link.Do(c, link.WebappSignOut())
	on, off, all := ui.Do("Turn on", "o", turn, true), ui.Do("Turn off", "x", turn, false), ui.Do("Sign all out", "a", out, "")
	ui.UseCommands(c, on, off, all)
	return component.Col(component.Props{Gap: 1}, ui.Show(link.Webapp(c), func(web *webappv1.GetResponse) element.Node {
		return component.Text(fmt.Sprintf("%s with %d signed in", web.GetState(), len(web.GetBrowsers())))
	}), ui.Buttons(false, on, off, all))
})

// TestWebappIsTurnedAndSignedOut turns the web client on, signs browsers out and turns it off. It asks before each change that lowers a
// protection or signs somebody out, and not before one that does neither.
func TestWebappIsTurnedAndSignedOut(t *testing.T) {
	r := harness.Start(t, harness.Options{Webapp: true, Places: []shell.Place{{ID: "test", Title: "Test", Letter: "t",
		Pages: []shell.Page{{ID: "test-page", Title: "Page", View: func(shell.Visit) element.Node { return switches() }}}}}})
	web := webappv1connect.NewWebappServiceClient(r.Conn)
	arrive := func() {
		made, err := web.Launch(background(t), &webappv1.LaunchRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if came := harness.Arrive(t, made.GetUrl()); came.Browser == "" {
			t.Fatalf("The browser was not signed in: %+v", came)
		}
	}
	is := func(state webappv1.State, browsers int) {
		t.Helper()
		r.See(fmt.Sprintf("%s with %d signed in", state, browsers))
		got, err := web.Get(background(t), &webappv1.GetRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if got.GetState() != state || len(got.GetBrowsers()) != browsers {
			t.Fatalf("The server is at %s with %d browsers.", got.GetState(), len(got.GetBrowsers()))
		}
	}
	// The stream can tell the change before the action that made it is over, and the switch does nothing until then.
	free := func(button string) {
		t.Helper()
		r.Until("the end of "+button, func() bool { return r.Get(utility.Query{Role: "button", Label: button}).State()&style.Busy == 0 })
	}
	is(webappv1.State_STATE_OFF, 0)
	r.Keys("o")
	r.See("Keep the web client on while the server runs.")
	is(webappv1.State_STATE_OFF, 0)
	r.Keys("y")
	is(webappv1.State_STATE_ON, 0)
	arrive()
	arrive()
	is(webappv1.State_STATE_ON, 2)
	r.Keys("a")
	r.See("Sign every browser out?")
	r.Keys("y")
	is(webappv1.State_STATE_ON, 0)
	r.See("2 browsers are signed out.")
	arrive()
	is(webappv1.State_STATE_ON, 1)
	free("Turn on")
	r.Keys("x")
	r.See("Turning it off signs every browser out at once. 1 browser is")
	if r.Shows("Keep the web client on") {
		t.Fatal("The question about turning it off tells what turning it on does:\n", r.Text())
	}
	is(webappv1.State_STATE_ON, 1)
	r.Keys("y")
	is(webappv1.State_STATE_OFF, 0)
	free("Turn off")
	r.Keys("o")
	r.See("Keep the web client on while the server runs.")
	r.Keys("y")
	is(webappv1.State_STATE_ON, 0)
	free("Turn on")
	r.Keys("x")
	is(webappv1.State_STATE_OFF, 0)
	if r.Shows("Turn the web client off?") {
		t.Fatal("It asked although nobody is signed in.")
	}
}

// TestBrowserNames reads the names of browsers that name each other, and of one nobody knows.
func TestBrowserNames(t *testing.T) {
	for agent, want := range map[string]string{
		"Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0":                                                        "Firefox on Linux",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36 Edg/140.0.0.0": "Edge on Windows",
		"Mozilla/5.0 (Linux; Android 16) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Mobile Safari/537.36":                  "Chrome on Android",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15":         "Safari on macOS",
		"Firefox/140.0": "Firefox", "curl/8.0 (Linux)": "Browser", "": "Browser",
	} {
		if got := link.BrowserName(agent); got != want {
			t.Errorf("%q is called %q, not %q.", agent, got, want)
		}
	}
}

// relayed is a page that saves a switch through an action of its own, which the server wants consent for.
var relayed = component.View(func(c *state.Ctx) element.Node {
	save := link.Do(c, link.Act[string]{Name: "Save", Call: func(ctx context.Context, conn link.Conn, value string) (link.Outcome, error) {
		_, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: "relay.enabled", Value: value, Consented: link.Consented(ctx)})
		return link.Did("Saved."), err
	}})
	on := ui.Do("Relay on", "o", save, "true")
	ui.UseCommands(c, on)
	return ui.Buttons(false, on)
})

// TestAnActionAsksInTheServersWords turns on a switch that needs consent from a page's own action. The question names the setting, no
// leaves the server as it was, and yes makes the change.
func TestAnActionAsksInTheServersWords(t *testing.T) {
	r := window(t, relayed)
	settings := configv1connect.NewConfigServiceClient(r.Conn)
	held := func() *configv1.Setting {
		got, err := settings.Get(t.Context(), &configv1.GetRequest{Key: "relay.enabled"})
		if err != nil {
			t.Fatal(err)
		}
		return got.GetSetting()
	}
	asks := func() {
		t.Helper()
		r.Keys("o")
		r.See("Turn on: ")
		if !r.Shows(held().GetTitle()+"?") || !r.Shows(held().GetConsent()[:24]) {
			t.Fatalf("The question should name the setting and say what the server says:\n%s", r.Text())
		}
	}
	r.See("Relay on")
	asks()
	r.Keys("esc")
	r.Gone("Turn on: ")
	if held().GetValue() != "false" {
		t.Fatal("The server turned it on although the person said no.")
	}
	asks()
	r.Keys("y")
	r.Until("the server to turn it on", func() bool { return held().GetValue() == "true" })
}
