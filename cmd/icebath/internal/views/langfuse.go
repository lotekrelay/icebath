package views

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	langfusev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/langfuse/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/langfuse/v1/langfusev1connect"
	statusv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// langfuseView shows how the profile exports its session traces to a Langfuse project.
func langfuseView() View {
	return View{
		Target: "langfuse", Title: "Langfuse", About: "Export this profile's session traces to a Langfuse project", Group: GroupSystem,
		Words:  "traces tracing observability export telemetry spans",
		Render: func(open Open) m.Node { return langfusePage(open) },
	}
}

// langfuseTest is how the last test trace went.
type langfuseTest struct {
	// ok says Langfuse accepted it, and said is the server's sentence about it
	ok   bool
	said string
	// milliseconds is how long the test took
	milliseconds int64
}

// langfusePage draws where the profile's traces go, what they carry and how their delivery goes, and turns the export on and off, sends
// a test trace and sends what waits at once.
var langfusePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	status, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*langfusev1.StatusResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowLangfuse(ctx, &langfusev1.ProfileRequest{}, each, icebath.FollowOptions{}).Stop
	})
	tested, setTested := m.UseState(c, (*langfuseTest)(nil))
	standing := status.GetStanding()

	toggle := func() {
		on := !standing.GetEnabled()
		question, action := w.T("Turn trace export off?"), w.T("Turn off")
		about := w.T("Traces of this profile's sessions stop going to Langfuse.")
		if on {
			question, action = w.T("Turn trace export on?"), w.T("Turn on")
			about = cmp.Or(standing.GetLeaves(), w.T("Every answered turn in this profile is sent to the Langfuse project."))
		}
		// The server's question is a full sentence that says what changes, so it reads under the short question the dialog's title asks,
		// instead of the view's own words.
		if standing.GetConfirm() != "" {
			about = ""
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: question, Detail: standing.GetConfirm(), About: about, Action: action, Close: close,
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*langfusev1.ChangeResponse, error) {
						return langfusev1connect.NewLangfuseServiceClient(conn).Switch(ctx, &langfusev1.SwitchRequest{On: on})
					})
					if err != nil {
						return err
					}
					if said := answer.GetMessage(); said != "" {
						app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Langfuse"), Text: said, Key: "langfuse"})
					}
					return nil
				}})
		})
	}
	test := func() {
		run.Do(w.T("Langfuse"), func(ctx context.Context, conn core.Conn) error {
			answer, err := langfusev1connect.NewLangfuseServiceClient(conn).Test(ctx, &langfusev1.TestRequest{RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			setTested(&langfuseTest{ok: answer.GetOk(), said: answer.GetMessage(), milliseconds: answer.GetMilliseconds()})
			tone := core.ToneGood
			if !answer.GetOk() {
				tone = core.ToneError
			}
			app.Notify(core.Note{Tone: tone, Title: w.T("Langfuse"), Text: answer.GetMessage(), Key: "langfuse-test"})
			return nil
		})
	}
	flush := func() {
		run.Do(w.T("Langfuse"), func(ctx context.Context, conn core.Conn) error {
			answer, err := langfusev1connect.NewLangfuseServiceClient(conn).Flush(ctx, &langfusev1.ProfileRequest{})
			if err != nil {
				return err
			}
			if said := answer.GetMessage(); said != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Langfuse"), Text: said, Key: "langfuse-flush"})
			}
			return nil
		})
	}

	acted := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !ready {
			return nil
		}
		acted.Current = true
		_, words := programsWords(open.Argument)
		if len(words) == 0 {
			return nil
		}
		switch strings.ToLower(words[0]) {
		case "on":
			if !standing.GetEnabled() {
				toggle()
			}
		case "off":
			if standing.GetEnabled() {
				toggle()
			}
		case "test":
			test()
		case "flush", "send":
			flush()
		}
		return nil
	}, ready)

	switchTitle := w.T("turn on")
	if standing.GetEnabled() {
		switchTitle = w.T("turn off")
	}
	waiting := standing.GetWaiting() + standing.GetRetrying()
	actions := []kit.Action{
		{Key: "space", Title: switchTitle, Main: true, Run: toggle},
		{Key: "t", Title: w.T("send a test trace"), Run: test},
		{Key: "f", Title: w.T("send now"), Off: off(waiting == 0, w.T("Nothing waits to be sent.")), Run: flush},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("langfuse") }},
	}
	page := kit.PageProps{Title: w.T("Langfuse"), Note: kit.OneLine(standing.GetHeadline()), Close: open.Close, Actions: actions, Busy: run.Busy}
	if !ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
	}
	return kit.Page(page, kit.Scroll("langfuse", langfuseParts(w, th, standing, tested, actions)...))
})

// langfuseMark returns the tone for drawing a status mark.
func langfuseMark(mark statusv1.Mark) core.Tone {
	switch mark {
	case statusv1.Mark_MARK_GOOD:
		return core.ToneGood
	case statusv1.Mark_MARK_WARN:
		return core.ToneWarn
	case statusv1.Mark_MARK_BAD:
		return core.ToneError
	}
	return core.ToneInfo
}

// langfuseParts draws the profile's trace export: its state, where traces go and what they carry, how delivery goes, what needs fixing,
// and the last test.
func langfuseParts(w *lang.Language, th m.Theme, standing *langfusev1.Standing, tested *langfuseTest, actions []kit.Action) []m.Node {
	address := standing.GetAddress()
	if standing.GetCloud() {
		address = w.T("%s, Langfuse Cloud", address)
	}
	secret, secretTone := w.As("state", "Set"), core.ToneInfo
	if !standing.GetSecretKeySet() {
		secret, secretTone = w.T("Not set"), core.ToneWarn
	}
	service := w.T("Stopped")
	if standing.GetRunning() {
		service = w.T("Running")
	}
	sampled := ""
	if rate := standing.GetSampleRate(); rate > 0 {
		sampled = w.T("%s%% of the answered messages", w.Number(rate*100))
	}
	delivery := []kit.Fact{
		{Name: w.T("Accepted"), Value: programsCount(w, standing.GetSent())},
		{Name: w.T("Refused"), Value: programsCount(w, standing.GetRefused()), Tone: core.ToneWarn},
		{Name: w.T("Dropped"), Value: programsCount(w, standing.GetDropped()), Tone: core.ToneWarn},
		{Name: w.T("Failed requests"), Value: programsCount(w, standing.GetFailures()), Tone: core.ToneWarn},
		{Name: w.T("Media uploads"), Value: programsCount(w, standing.GetUploads())},
		{Name: w.T("Failed uploads"), Value: programsCount(w, standing.GetUploadFailures()), Tone: core.ToneWarn},
		{Name: w.T("Last accepted"), Value: kit.Since(w, programsAt(standing.GetLast()))},
		{Name: w.T("Last try"), Value: kit.Since(w, programsAt(standing.GetTried()))},
		{Name: w.T("Last failure"), Value: standing.GetFailure(), Tone: core.ToneError},
		{Name: w.As("credential", "Keys"), Value: off(standing.GetKeysRefused(), w.T("Langfuse refused the project keys on the last delivery")), Tone: core.ToneError},
		{Name: w.T("Waiting"), Value: programsCount(w, int64(standing.GetWaiting()))},
		{Name: w.T("Sent again soon"), Value: programsCount(w, int64(standing.GetRetrying()))},
		{Name: w.T("Kept on disk"), Value: programsCount(w, int64(standing.GetSpooled()))},
		{Name: w.T("Open traces"), Value: programsCount(w, int64(standing.GetOpen()))},
	}
	var delivered m.Node = kit.Quiet(th, w.T("Nothing was sent since icebath started."))
	if slices.ContainsFunc(delivery, func(fact kit.Fact) bool { return fact.Value != "" }) {
		delivered = kit.Facts(delivery)
	}
	// The heading says what the view shows and why traces are not exported when they are not, and the colored state follows.
	parts := []m.Node{
		kit.Heading(th, w.T("Trace export"), standing.GetOff()),
		kit.Items(th, core.ToneError, standing.GetProblems()...),
		kit.Items(th, core.ToneWarn, standing.GetWarnings()...),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: standing.GetHeadline(), Tone: langfuseMark(standing.GetMark())},
			{Name: w.T("Address"), Value: address, Code: !standing.GetCloud()},
			{Name: w.T("Public key"), Value: standing.GetPublicKey(), Code: true},
			{Name: w.T("Secret key"), Value: secret, Tone: secretTone},
			{Name: w.T("Capture mode"), Value: standing.GetCapture()},
			{Name: w.T("Traces include"), Value: standing.GetCarried()},
			{Name: w.T("Sampled"), Value: sampled},
			{Name: w.T("User IDs"), Value: off(standing.GetEndUser(), w.T("Chat traces include the sender's user ID"))},
			{Name: w.T("Media"), Value: off(standing.GetMedia(), w.T("Images and videos go to Langfuse media storage"))},
			{Name: w.T("Environment"), Value: standing.GetEnvironment()},
			{Name: w.T("Release"), Value: standing.GetRelease()},
			{Name: w.T("Export service"), Value: service},
		}),
		kit.Buttons("langfuse-act", actions[:3]...),
		kit.Part(th, w.T("Sent to Langfuse"), kit.Quiet(th, standing.GetLeaves())),
		kit.Part(th, w.T("Delivery since icebath started"), delivered),
	}
	if tested != nil {
		tone := core.ToneGood
		if !tested.ok {
			tone = core.ToneError
		}
		took := ""
		if tested.milliseconds > 0 {
			took = w.T("It took %s ms.", w.Number(tested.milliseconds))
		}
		parts = append(parts, kit.Part(th, w.T("Last test"), kit.Items(th, tone, tested.said), kit.Quiet(th, took)))
	}
	return parts
}
