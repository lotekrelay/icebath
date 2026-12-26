package views

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	runnerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// runsView lists the unattended runs, such as scheduled jobs and webhooks, with their deliveries, the run
// ledger, the destinations deliveries skip, and the kinds of destination.
func runsView() View {
	return View{
		Target: "runs", Title: "Unattended runs", About: "Scheduled jobs, webhooks and other runs without a conversation, with their deliveries",
		Group: GroupAutomate, Words: "background deliveries resend drop ledger history attempts gone revive destinations",
		Render: func(open Open) m.Node { return runsPage(open) },
	}
}

// The tabs in the unattended runs view.
const (
	runsTabRuns         = "runs"
	runsTabDeliveries   = "deliveries"
	runsTabHistory      = "history"
	runsTabGone         = "gone"
	runsTabDestinations = "destinations"
)

// runsOpening is what an unattended runs view is asked to show when it opens.
type runsOpening struct {
	// profile is the profile an "@profile" prefix asks about, blank for the window's profile
	profile string
	// tab is the tab to show, and ref the item to choose there
	tab, ref string
	// run narrows the deliveries tab to one run, and session narrows the history to the runs behind one session
	run, session string
}

// runsOpen reads the argument that opens an unattended runs view, which follows the /runs syntax: an optional "@profile", then a verb
// and the run, delivery or destination it is about.
func runsOpen(argument string) runsOpening {
	rest := strings.TrimSpace(argument)
	opening := runsOpening{tab: runsTabRuns}
	if strings.HasPrefix(rest, "@") {
		opening.profile, rest, _ = strings.Cut(rest[1:], " ")
		rest = strings.TrimSpace(rest)
	}
	verb, tail, _ := strings.Cut(rest, " ")
	first, _, _ := strings.Cut(strings.TrimSpace(tail), " ")
	switch strings.ToLower(verb) {
	case "", "list":
	case "stop", "cancel":
		opening.ref = first
	case "deliveries":
		opening.tab, opening.run = runsTabDeliveries, first
	case "resend", "drop":
		opening.tab, opening.ref = runsTabDeliveries, first
	case "gone", "revive":
		opening.tab, opening.ref = runsTabGone, first
	case "history", "attempts", "ledger":
		opening.tab = runsTabHistory
	case "session":
		opening.tab, opening.session = runsTabHistory, first
	case "targets", "destinations":
		opening.tab = runsTabDestinations
	default:
		opening.ref = rest
	}
	return opening
}

// runsTabProps give every tab in the unattended runs view its data and its ways to act.
type runsTabProps struct {
	// Frame is the frame around the view, with its tabs
	Frame kit.PageProps
	// Profile is the profile the view is about, blank for the window's profile
	Profile string
	// Listed is the last answer the runs stream sent
	Listed *runnerv1.ListResponse
	// Deliveries are the deliveries that wait, failed or may not have arrived, and Gone the destinations deliveries skip
	Deliveries kit.Load[*runnerv1.DeliveriesResponse]
	Gone       kit.Load[*runnerv1.DeadTargetsResponse]
	// Choose is the item key to choose when the tab opens, and Chosen hears which item the user chose
	Choose string
	Chosen func(key string)
	// Seq changes each time the view chooses an item itself, which draws the list again with Choose chosen
	Seq int
	// Show switches to a tab and chooses the item key there
	Show func(tab, key string)
	// Run narrows the deliveries tab to one run, and SetRun changes it
	Run    string
	SetRun func(run string)
	// Session narrows the history to the runs behind one session, and SetSession changes it
	Session    string
	SetSession func(session string)
}

// runsPage draws the unattended runs view: the runs from the runs stream, and the deliveries, the ledger and the
// destinations around them.
var runsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	w := kit.UseWords(c)
	opening := m.UseMemo(c, func() runsOpening { return runsOpen(open.Argument) }, open.Argument)
	tab, setTab := m.UseState(c, opening.tab)
	picked, setPicked := m.UseUpdater(c, map[string]string{opening.tab: opening.ref})
	seq, bump := m.UseUpdater(c, 0)
	run, setRun := m.UseState(c, opening.run)
	session, setSession := m.UseState(c, opening.session)
	profile := opening.profile
	ended, hear := cronEnded(c)
	listed, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*runnerv1.ListResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowUnattendedRuns(ctx, &runnerv1.ListRequest{Profile: profile}, each, icebath.FollowOptions{Events: hear}).Stop
	}, profile)
	// The deliveries tab lists what needs the user: a delivery that waits, is being sent, failed or may not have arrived. A tab narrowed to
	// one run lists all its deliveries, including those that went out.
	deliveries := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*runnerv1.DeliveriesResponse, error) {
		request := &runnerv1.DeliveriesRequest{Profile: profile, Run: run, Limit: 500}
		if run == "" {
			request.States = []string{"waiting", "sending", "failed", "unknown"}
		}
		return runnerv1connect.NewRunnerServiceClient(conn).Deliveries(ctx, request)
	}, nil, run, profile)
	gone := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*runnerv1.DeadTargetsResponse, error) {
		return runnerv1connect.NewRunnerServiceClient(conn).DeadTargets(ctx, &runnerv1.DeadTargetsRequest{Profile: profile})
	}, nil, profile)
	seenListed := m.UseRef(c, (*runnerv1.ListResponse)(nil))
	m.UseEffect(c, func() m.Cleanup {
		prev := seenListed.Current
		seenListed.Current = listed
		if prev != nil && listed != nil && prev != listed {
			deliveries.Reload()
			gone.Reload()
		}
		return nil
	}, listed)

	pickIn := func(in, key string) {
		setPicked(func(old map[string]string) map[string]string {
			next := make(map[string]string, len(old)+1)
			maps.Copy(next, old)
			next[in] = key
			return next
		})
	}
	show := func(to, key string) {
		if key != "" {
			pickIn(to, key)
		}
		setTab(to)
		bump(func(n int) int { return n + 1 })
	}
	// When the argument gives a session, the session is traced once to the run behind it, through compressions, and that run's records
	// are shown.
	act := kit.UseRun(c)
	traced := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if traced.Current || opening.session == "" {
			return nil
		}
		traced.Current = true
		asked := opening.session
		act.Do(w.T("Unattended runs"), func(ctx context.Context, conn core.Conn) error {
			answer, err := runnerv1connect.NewRunnerServiceClient(conn).RunOf(ctx, &runnerv1.RunOfRequest{Profile: profile, Session: asked})
			if err != nil {
				return err
			}
			if !answer.GetFound() {
				return errors.New(w.T("No unattended run made the session %s.", asked))
			}
			setSession(cmp.Or(answer.GetAttempt().GetSession(), asked))
			show(runsTabHistory, answer.GetAttempt().GetId())
			return nil
		})
		return nil
	}, m.OnMount)
	frame := kit.PageProps{
		Title: w.T("Unattended runs"), Tab: tab, OnTab: setTab, Close: open.Close, Note: runsProfileNote(w, profile),
		Tabs: []kit.Tab{
			{ID: runsTabRuns, Title: w.As("noun", "Runs"), Count: len(listed.GetLive())},
			{ID: runsTabDeliveries, Title: w.T("Deliveries"), Count: len(deliveries.Value.GetDeliveries())},
			{ID: runsTabHistory, Title: w.T("History")},
			{ID: runsTabGone, Title: w.T("Gone"), Count: len(gone.Value.GetTargets())},
			{ID: runsTabDestinations, Title: w.T("Destinations")},
		},
	}
	props := runsTabProps{Frame: frame, Profile: profile, Listed: listed, Deliveries: deliveries, Gone: gone, Choose: picked[tab],
		Chosen: func(key string) { pickIn(tab, key) }, Seq: seq, Show: show, Run: run, SetRun: setRun, Session: session, SetSession: setSession}
	switch tab {
	case runsTabDeliveries:
		return runsDeliveries(props)
	case runsTabHistory:
		return runsHistory(props)
	case runsTabGone:
		return runsGone(props)
	case runsTabDestinations:
		return runsDestinations(props)
	}
	if !ready {
		return kit.Page(frame, kit.Empty(kit.EmptyProps{Loading: ended == "", Problem: ended}))
	}
	return runsRuns(props)
})

// runsProfileNote says which profile the view shows, when an "@profile" asked for one.
func runsProfileNote(w *lang.Language, profile string) string {
	if profile == "" {
		return ""
	}
	return w.T("Profile %s", profile)
}

// runsLive reports whether a run is still active, so it can be stopped.
func runsLive(run *runnerv1.Run) bool {
	switch run.GetState() {
	case "waiting", "running", "left":
		return true
	}
	return false
}

// runsState says in a word or two how a run is doing, and the tone for its mark.
func runsState(w *lang.Language, state string) (string, core.Tone) {
	switch state {
	case "waiting":
		return w.T("waiting"), core.ToneInfo
	case "running":
		return w.T("running"), core.ToneGood
	case "left":
		return w.T("left behind"), core.ToneWarn
	case "done":
		return w.T("done"), core.ToneGood
	case "failed":
		return w.T("failed"), core.ToneError
	case "stopped":
		return w.T("stopped"), core.ToneWarn
	case "interrupted":
		return w.T("interrupted"), core.ToneWarn
	}
	return state, core.ToneInfo
}

// runsAttemptState says in a word how a ledger attempt went, and the tone for its mark.
func runsAttemptState(w *lang.Language, status string) (string, core.Tone) {
	switch status {
	case "claimed":
		return w.T("claimed"), core.ToneInfo
	case "running":
		return w.T("running"), core.ToneGood
	case "completed":
		return w.T("completed"), core.ToneGood
	case "failed":
		return w.T("failed"), core.ToneError
	case "cancelled":
		return w.T("cancelled"), core.ToneWarn
	case "interrupted":
		return w.T("interrupted"), core.ToneWarn
	case "unknown":
		return w.T("unknown"), core.ToneWarn
	case "missed":
		return w.T("missed"), core.ToneWarn
	}
	return status, core.ToneInfo
}

// runsOutcome says in words how a run's deliveries went, from the outcome the ledger records.
func runsOutcome(w *lang.Language, outcome string) string {
	switch outcome {
	case "delivered":
		return w.T("delivered")
	case "partly delivered":
		return w.T("partly delivered")
	case "waiting":
		return w.T("delivery waits")
	case "given up":
		return w.T("delivery given up")
	case "unknown":
		return w.T("delivery unknown")
	case "silent":
		return w.T("nothing to send")
	case "withheld":
		return w.T("notice held back")
	case "local":
		return w.T("kept in its outputs")
	}
	return outcome
}

// runsTook returns how long something took from start to end, or how long it runs so far without an end, and nothing without a start.
func runsTook(start, end *timestamppb.Timestamp) string {
	if start == nil {
		return ""
	}
	if end == nil {
		return kit.Took(time.Since(kit.At(start)))
	}
	return kit.Took(kit.At(end).Sub(kit.At(start)))
}

// runsAttemptFacts are what a ledger record says about one run attempt or delivery try.
func runsAttemptFacts(w *lang.Language, attempt *runnerv1.Attempt) []kit.Fact {
	state, tone := runsAttemptState(w, attempt.GetStatus())
	kind := w.As("noun", "Run")
	if attempt.GetKind() == "delivery" {
		kind = w.T("Delivery")
	}
	number := ""
	if n := attempt.GetNumber(); n > 1 {
		number = w.T("Try %d", n)
	}
	exit := ""
	if attempt.GetExited() {
		exit = strconv.Itoa(int(attempt.GetExit()))
	}
	tokens := ""
	if attempt.GetInputTokens() > 0 || attempt.GetOutputTokens() > 0 {
		tokens = w.T("%[1]s in, %[2]s out", kit.Short(attempt.GetInputTokens()), kit.Short(attempt.GetOutputTokens()))
	}
	process := ""
	if attempt.GetPid() > 0 {
		process = strconv.Itoa(int(attempt.GetPid()))
	}
	return []kit.Fact{
		{Name: w.T("Kind"), Value: kind},
		{Name: w.T("State"), Value: w.Capital(state), Tone: tone},
		{Name: w.T("Delivery"), Value: w.Capital(runsOutcome(w, attempt.GetOutcome()))},
		{Name: w.T("Error"), Value: attempt.GetError(), Tone: core.ToneError},
		{Name: w.T("Stopped because"), Value: attempt.GetHalt(), Tone: core.ToneWarn},
		{Name: w.T("Provider failure"), Value: attempt.GetCause()},
		{Name: w.T("Reason"), Value: attempt.GetReason()},
		{Name: w.T("Attempt"), Value: number},
		{Name: w.T("Due"), Value: cronAt(w, attempt.GetScheduled())},
		{Name: w.T("Claimed"), Value: cronAt(w, attempt.GetClaimed())},
		{Name: w.T("Started"), Value: cronAt(w, attempt.GetStarted())},
		{Name: w.T("Finished"), Value: cronAt(w, attempt.GetFinished())},
		{Name: w.T("Took"), Value: runsTook(attempt.GetStarted(), attempt.GetFinished())},
		{Name: w.T("Last progress"), Value: cronFrom(w, attempt.GetProgress())},
		{Name: w.T("Exit code"), Value: exit},
		{Name: w.T("Tokens"), Value: tokens},
		{Name: w.T("Cost"), Value: kit.Cost(attempt.GetCost())},
		{Name: w.T("Destination"), Value: attempt.GetAddress(), Code: true},
		{Name: w.T("Source"), Value: cronJoin(attempt.GetSource(), attempt.GetOrigin()), Code: true},
		{Name: w.T("Process"), Value: process},
		{Name: w.T("Session"), Value: attempt.GetSession(), Code: true},
		{Name: w.As("noun", "Run"), Value: attempt.GetRun(), Code: true},
		{Name: w.T("Delivery ID"), Value: attempt.GetDelivery(), Code: true},
		{Name: w.T("ID"), Value: attempt.GetId(), Code: true},
	}
}

// runsSending says how a run's delivery to one destination went, and the tone for its mark.
func runsSending(w *lang.Language, sent *runnerv1.Sending) (string, core.Tone) {
	to := cmp.Or(sent.GetShown(), sent.GetAddress())
	if sent.GetFailure() {
		to = w.T("%s, failure notice", to)
	}
	switch {
	case sent.GetDelivered() && sent.GetError() != "":
		return w.T("%[1]s: delivered, %[2]s", to, sent.GetError()), core.ToneWarn
	case sent.GetDelivered():
		return w.T("%s: delivered", to), core.ToneGood
	case sent.GetUnknown():
		return w.T("%s: may not have arrived", to), core.ToneWarn
	case sent.GetHeld() != "":
		return w.T("%[1]s: held, %[2]s", to, sent.GetHeld()), core.ToneWarn
	case sent.GetNext() != nil:
		return w.T("%[1]s: %[2]s, next try %[3]s", to, cmp.Or(sent.GetError(), w.T("waiting")), cronFrom(w, sent.GetNext())), core.ToneWarn
	case sent.GetError() != "":
		return w.T("%[1]s: failed, %[2]s", to, sent.GetError()), core.ToneError
	}
	return w.T("%s: waiting", to), core.ToneInfo
}

// runsResend asks first and then sends a failed or unconfirmed delivery again.
func runsResend(app *core.App, w *lang.Language, nav kit.Nav, profile, id string, unsure bool, then func()) {
	about := w.T("The delivery goes out again now.")
	if unsure {
		about = w.T("It may have arrived already, so the destination may get it twice.")
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Send the delivery again?"), About: about, Action: w.T("Send again"), Close: close,
			Run: func(context.Context) error {
				answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*runnerv1.ResendResponse, error) {
					return runnerv1connect.NewRunnerServiceClient(conn).Resend(ctx, &runnerv1.ResendRequest{Profile: profile, Id: id, RequestId: uuid.NewString()})
				})
				if err == nil {
					cronSaid(app, w.T("Unattended runs"), answer.GetDone())
					then()
				}
				return err
			}})
	})
}

// runsDrop asks first and then discards a delivery that waits for a try.
func runsDrop(app *core.App, w *lang.Language, nav kit.Nav, profile, id string, then func()) {
	nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Discard the delivery?"), Danger: true, Action: w.T("Discard"), Close: close,
			About: w.T("It is never sent, and the destination does not get the result."),
			Run: func(context.Context) error {
				answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*runnerv1.DropResponse, error) {
					return runnerv1connect.NewRunnerServiceClient(conn).Drop(ctx, &runnerv1.DropRequest{Profile: profile, Id: id, RequestId: uuid.NewString()})
				})
				if err == nil {
					cronSaid(app, w.T("Unattended runs"), answer.GetDone())
					then()
				}
				return err
			}})
	})
}

// runsRuns draws the runs tab: the runs that are active in every icebath process, then the runs that ended lately, each with its
// result's destination.
var runsRuns = m.Component(func(c *m.Ctx, p runsTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	live, recent := p.Listed.GetLive(), p.Listed.GetRecent()
	runs := append(slices.Clone(live), recent...)
	page := p.Frame
	page.Actions = []kit.Action{{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("runner") }}}
	return m.Box(m.Props{Key: "runs-runs-" + strconv.Itoa(p.Seq), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*runnerv1.Run]{
		Page: page, ID: "runs-runs", Items: runs, Choose: p.Choose,
		Chosen: func(run *runnerv1.Run) { p.Chosen(run.GetId()) },
		Empty: kit.EmptyProps{Title: w.T("Nothing runs unattended"),
			About: w.T("Scheduled jobs, webhooks, loops and batches run here without a conversation waiting, and deliver their results.")},
		Row: func(run *runnerv1.Run) kit.Row {
			state, tone := runsState(w, run.GetState())
			group := w.T("Ended")
			if runsLive(run) {
				group = w.T("Active")
			}
			return kit.Row{Key: run.GetId(), Title: kit.OneLine(cmp.Or(run.GetTitle(), run.GetSourceTitle(), run.GetId())),
				Note: cronJoin(run.GetSourceTitle(), cronFrom(w, run.GetStarted())), Badge: state, Tone: tone, Busy: run.GetState() == "running",
				Group: group, Find: run.GetId() + " " + run.GetSource() + " " + run.GetDeliverShown()}
		},
		Detail: func(run *runnerv1.Run) m.Node {
			state, tone := runsState(w, run.GetState())
			attempt := ""
			if run.GetAttempt() > 1 {
				attempt = w.T("Try %d, after icebath restarted", run.GetAttempt())
			}
			elsewhere := ""
			if run.GetElsewhere() {
				elsewhere = w.T("In another icebath process")
			}
			sends := make([]m.Node, 0, len(run.GetSent()))
			for n, sent := range run.GetSent() {
				line, tone := runsSending(w, sent)
				id, unsure := sent.GetId(), sent.GetUnknown()
				var buttons []kit.Action
				if sent.GetResendable() {
					buttons = append(buttons, kit.Action{Title: w.T("send again"), Run: func() { runsResend(app, w, nav, p.Profile, id, unsure, p.Deliveries.Reload) }})
				}
				if sent.GetDroppable() {
					buttons = append(buttons, kit.Action{Title: w.T("discard"), Danger: true, Run: func() { runsDrop(app, w, nav, p.Profile, id, p.Deliveries.Reload) }})
				}
				row := []m.Node{kit.Items(th, tone, line)}
				if sent.GetTries() > 1 {
					row = append(row, kit.Quiet(th, w.N(sent.GetTries(), "%d try", "%d tries", sent.GetTries())))
				}
				if len(buttons) > 0 {
					row = append(row, kit.Buttons("runs-sent-"+strconv.Itoa(n), buttons...))
				}
				sends = append(sends, m.Col(m.Props{Key: cmp.Or(id, strconv.Itoa(n)), Style: m.NewStyle().WPct(100)}, row...))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(run.GetTitle(), run.GetSourceTitle(), run.GetId())), run.GetSourceTitle()),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: w.Capital(state), Tone: tone},
					{Name: w.T("Why"), Value: run.GetFailure(), Tone: core.ToneError},
					{Name: w.T("Started"), Value: cronAt(w, run.GetStarted())},
					{Name: w.T("Ended"), Value: cronAt(w, run.GetEnded())},
					{Name: w.T("Took"), Value: runsTook(run.GetStarted(), run.GetEnded())},
					{Name: w.T("Attempt"), Value: attempt},
					{Name: w.T("Where"), Value: elsewhere},
					{Name: w.T("Delivers to"), Value: run.GetDeliverShown()},
					{Name: w.T("Session"), Value: run.GetSession(), Code: true},
					{Name: w.T("ID"), Value: run.GetId(), Code: true},
				}),
				kit.Part(th, w.T("Reply"), kit.Quiet(th, run.GetReply())),
				kit.Part(th, w.T("Deliveries"), sends...),
			)
		},
		Actions: func(run *runnerv1.Run) []kit.Action {
			id, session, title := run.GetId(), run.GetSession(), kit.OneLine(cmp.Or(run.GetTitle(), run.GetSourceTitle(), run.GetId()))
			acts := []kit.Action{{Key: "enter", Title: w.T("open its session"), Main: true, Off: off(session == "", w.T("The run has no session yet.")),
				Run: func() { nav.Session(session) }}}
			if runsLive(run) {
				acts = append(acts, kit.Action{Key: "x", Title: w.T("stop"), Danger: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Prompt(kit.PromptProps{Title: w.T("Stop %s?", title), Action: w.T("Stop"), Close: close, Hint: w.T("Not needed today"),
							About: w.T("The run stops in whichever icebath process runs it. Say why, if you like, for its history and its failure notice."),
							Submit: func(_ context.Context, reason string) error {
								answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*runnerv1.CancelResponse, error) {
									return runnerv1connect.NewRunnerServiceClient(conn).Cancel(ctx, &runnerv1.CancelRequest{Profile: p.Profile, Id: id,
										Reason: strings.TrimSpace(reason), RequestId: uuid.NewString()})
								})
								if err == nil {
									cronSaid(app, w.T("Unattended runs"), answer.GetMessage())
								}
								return err
							}})
					})
				}})
			}
			acts = append(acts,
				kit.Action{Key: "o", Title: w.T("deliveries"), Off: off(len(run.GetSent()) == 0, w.T("The run delivers nothing yet.")), Run: func() {
					p.SetRun(id)
					p.Show(runsTabDeliveries, "")
				}},
				kit.Action{Key: "c", Title: w.T("copy the ID"), Quiet: true, Run: func() {
					clip.Copy(id)
					cronSaid(app, w.T("Copied"), w.T("Copied run ID %s.", id))
				}})
			return acts
		},
	}))
})

// runsQueuedState says in a word how a queued delivery is doing, and the tone for its mark.
func runsQueuedState(w *lang.Language, state string) (string, core.Tone) {
	switch state {
	case "waiting":
		return w.T("waiting"), core.ToneInfo
	case "sending":
		return w.T("sending"), core.ToneGood
	case "delivered":
		return w.T("delivered"), core.ToneGood
	case "failed":
		return w.T("failed"), core.ToneError
	case "unknown":
		return w.T("unknown"), core.ToneWarn
	}
	return state, core.ToneInfo
}

// runsDeliveries draws the deliveries tab: the deliveries that wait for a try, gave up, or may not have arrived, newest first, to
// send again or discard.
var runsDeliveries = m.Component(func(c *m.Ctx, p runsTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	listed := p.Deliveries
	items := listed.Value.GetDeliveries()
	known := map[string]bool{}
	for _, run := range append(slices.Clone(p.Listed.GetLive()), p.Listed.GetRecent()...) {
		known[run.GetId()] = true
	}
	page := p.Frame
	page.Busy = listed.Loading && listed.Ready
	page.Actions = []kit.Action{{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("runner") }}}
	empty := kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("Every delivery went out"),
		About: w.T("A delivery that waits for another try, gave up, or may not have arrived shows here, to send again or discard.")}
	if p.Run != "" {
		// While the tab shows one run, it lists all its deliveries, so the note says which run and counts them.
		title := p.Run
		for _, each := range append(slices.Clone(p.Listed.GetLive()), p.Listed.GetRecent()...) {
			if each.GetId() == p.Run {
				title = kit.OneLine(cmp.Or(each.GetTitle(), each.GetSourceTitle(), p.Run))
			}
		}
		page.Note = cronJoin(page.Note, w.T("For %s", title), w.N(len(items), "%d delivery", "%d deliveries", len(items)))
		page.Actions = append(page.Actions, kit.Action{Key: "F", Title: w.T("every run"), Run: func() { p.SetRun("") }})
		empty.Title, empty.About = w.T("The run delivers nothing"), w.T("Its result goes nowhere, so it has no delivery.")
	}
	return kit.Browse(kit.BrowseProps[*runnerv1.Queued]{
		Page: page, ID: "runs-deliveries", Items: items, Choose: p.Choose,
		Chosen: func(queued *runnerv1.Queued) { p.Chosen(queued.GetId()) },
		Empty:  empty,
		Row: func(queued *runnerv1.Queued) kit.Row {
			state, tone := runsQueuedState(w, queued.GetState())
			return kit.Row{Key: queued.GetId(), Title: kit.OneLine(cmp.Or(queued.GetTitle(), queued.GetRun(), queued.GetId())),
				Note: cronJoin(cmp.Or(queued.GetShown(), queued.GetAddress()), kit.OneLine(queued.GetError())), Badge: state, Tone: tone,
				Busy: queued.GetState() == "sending", Find: queued.GetAddress() + " " + queued.GetRun()}
		},
		Detail: func(queued *runnerv1.Queued) m.Node {
			state, tone := runsQueuedState(w, queued.GetState())
			notice, keyed := "", ""
			if queued.GetFailure() {
				notice = w.T("A failure notice")
			}
			if queued.GetKeyed() {
				keyed = w.T("The destination drops repeats, so sending again is safe")
			}
			tries := ""
			if queued.GetTries() > 0 {
				tries = w.Number(queued.GetTries())
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(queued.GetTitle(), queued.GetRun(), queued.GetId())), cmp.Or(queued.GetShown(), queued.GetAddress())),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: w.Capital(state), Tone: tone},
					{Name: w.T("Error"), Value: queued.GetError(), Tone: core.ToneError},
					{Name: w.T("Held"), Value: queued.GetHeld(), Tone: core.ToneWarn},
					{Name: w.T("Tries"), Value: tries},
					{Name: w.T("Next try"), Value: cronAt(w, queued.GetNext())},
					{Name: w.T("Payload"), Value: notice},
					{Name: w.As("noun", "Repeats"), Value: keyed},
					{Name: w.T("Address"), Value: queued.GetAddress(), Code: true},
					{Name: w.T("Queued"), Value: cronAt(w, queued.GetCreated())},
					{Name: w.T("Changed"), Value: cronAt(w, queued.GetUpdated())},
					{Name: w.T("Source"), Value: cronJoin(queued.GetSource(), queued.GetOrigin()), Code: true},
					{Name: w.As("noun", "Run"), Value: queued.GetRun(), Code: true},
					{Name: w.T("ID"), Value: queued.GetId(), Code: true},
				}),
			)
		},
		Actions: func(queued *runnerv1.Queued) []kit.Action {
			id, run, unsure := queued.GetId(), queued.GetRun(), queued.GetState() == "unknown" && !queued.GetKeyed()
			return []kit.Action{
				{Key: "enter", Title: w.T("show the run"), Main: true, Off: off(!known[run], w.T("The run is no longer listed.")),
					Run: func() { p.Show(runsTabRuns, run) }},
				{Key: "t", Title: w.T("send again"), Off: off(!queued.GetResendable(), w.T("Only a failed delivery, or one that may not have arrived, can be sent again.")),
					Run: func() { runsResend(app, w, nav, p.Profile, id, unsure, listed.Reload) }},
				{Key: "d", Title: w.T("discard"), Danger: true, Off: off(!queued.GetDroppable(), w.T("Only a delivery that waits for a try can be discarded.")),
					Run: func() { runsDrop(app, w, nav, p.Profile, id, listed.Reload) }},
			}
		},
	})
})

// runsHistoryPage is how many ledger records one read asks for.
const runsHistoryPage = 100

// runsHistory draws the history tab: the run ledger with every run attempt and delivery try, newest first, page by page.
var runsHistory = m.Component(func(c *m.Ctx, p runsTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	run := kit.UseRun(c)
	shown := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return s.ID })
	pages, setPages := m.UseState(c, 1)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*runnerv1.AttemptsResponse, error) {
		service := runnerv1connect.NewRunnerServiceClient(conn)
		all := &runnerv1.AttemptsResponse{}
		for page := range pages {
			answer, err := service.Attempts(ctx, &runnerv1.AttemptsRequest{Profile: p.Profile, Session: p.Session, Limit: runsHistoryPage,
				Offset: int32(page * runsHistoryPage)})
			if err != nil {
				return nil, err
			}
			all.Attempts, all.Total = append(all.Attempts, answer.GetAttempts()...), answer.GetTotal()
			if len(answer.GetAttempts()) < runsHistoryPage {
				break
			}
		}
		return all, nil
	}, nil, p.Profile, p.Session, pages)
	seenListed := m.UseRef(c, (*runnerv1.ListResponse)(nil))
	m.UseEffect(c, func() m.Cleanup {
		prev := seenListed.Current
		seenListed.Current = p.Listed
		if prev != nil && p.Listed != nil && prev != p.Listed {
			listed.Reload()
		}
		return nil
	}, p.Listed)
	attempts := listed.Value.GetAttempts()
	total := int(listed.Value.GetTotal())
	known := map[string]bool{}
	for _, each := range append(slices.Clone(p.Listed.GetLive()), p.Listed.GetRecent()...) {
		known[each.GetId()] = true
	}
	lookup := func(session string) {
		run.Do(w.T("Unattended runs"), func(ctx context.Context, conn core.Conn) error {
			answer, err := runnerv1connect.NewRunnerServiceClient(conn).RunOf(ctx, &runnerv1.RunOfRequest{Profile: p.Profile, Session: session})
			if err != nil {
				return err
			}
			if !answer.GetFound() {
				return errors.New(w.T("No unattended run made this session."))
			}
			p.SetSession(cmp.Or(answer.GetAttempt().GetSession(), session))
			p.Show(runsTabHistory, answer.GetAttempt().GetId())
			return nil
		})
	}

	page := p.Frame
	page.Busy = run.Busy || (listed.Loading && listed.Ready)
	// The note counts the records, and how many are listed while older records remain unloaded.
	switch {
	case len(attempts) < total:
		page.Note = cronJoin(page.Note, w.T("%[1]s of %[2]s records", w.Number(len(attempts)), w.Number(total)))
	case total > 0:
		page.Note = cronJoin(page.Note, w.N(total, "%d record", "%d records", total))
	}
	page.Actions = []kit.Action{
		{Key: "m", Title: w.T("older"), Off: off(len(attempts) >= total, w.T("Every record is listed.")), Run: func() { setPages(pages + 1) }},
		{Key: "v", Title: w.T("this session's run"), Off: off(shown == "", w.T("The window has no session open.")), Run: func() { lookup(shown) }},
	}
	if p.Session != "" {
		page.Note = cronJoin(page.Note, w.T("for session %s", p.Session))
		page.Actions = append(page.Actions, kit.Action{Key: "F", Title: w.T("every session"), Run: func() { p.SetSession("") }})
	}
	return m.Box(m.Props{Key: "runs-history-" + strconv.Itoa(p.Seq), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*runnerv1.Attempt]{
		Page: page, ID: "runs-history", Items: attempts, Choose: p.Choose,
		Chosen: func(attempt *runnerv1.Attempt) { p.Chosen(attempt.GetId()) },
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No history yet"),
			About: w.T("Every run attempt and every delivery try is kept here, with how it went.")},
		Row: func(attempt *runnerv1.Attempt) kit.Row {
			state, tone := runsAttemptState(w, attempt.GetStatus())
			kind := w.As("noun", "run")
			if attempt.GetKind() == "delivery" {
				kind = w.T("delivery")
			}
			at := attempt.GetClaimed()
			if at == nil {
				at = attempt.GetStarted()
			}
			// A record that completed says how its delivery went, and any other says its state, so the note stays short.
			if attempt.GetStatus() == "completed" && attempt.GetOutcome() != "" {
				state = ""
			}
			return kit.Row{Key: attempt.GetId(), Title: kit.OneLine(cmp.Or(attempt.GetTitle(), attempt.GetAddress(), attempt.GetRun(), attempt.GetId())),
				Note: cronJoin(kind, state, runsOutcome(w, attempt.GetOutcome()), kit.OneLine(attempt.GetError())), Badge: cronClock(w, at), Tone: tone,
				Busy: attempt.GetStatus() == "running", Group: kit.Day(w, kit.At(at)),
				Find: attempt.GetSource() + " " + attempt.GetOrigin() + " " + attempt.GetRun() + " " + attempt.GetSession()}
		},
		Detail: func(attempt *runnerv1.Attempt) m.Node {
			at := attempt.GetStarted()
			if at == nil {
				at = attempt.GetClaimed()
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(attempt.GetTitle(), attempt.GetAddress(), attempt.GetRun(), attempt.GetId())), cronAt(w, at)),
				kit.Facts(runsAttemptFacts(w, attempt)),
			)
		},
		Actions: func(attempt *runnerv1.Attempt) []kit.Action {
			id, session, owner := attempt.GetId(), attempt.GetSession(), attempt.GetRun()
			return []kit.Action{
				{Key: "enter", Title: w.T("open its session"), Main: true, Off: off(session == "", w.T("This record has no session.")),
					Run: func() { nav.Session(session) }},
				{Key: "o", Title: w.T("show the run"), Off: off(!known[owner], w.T("The run is no longer listed.")), Run: func() { p.Show(runsTabRuns, owner) }},
				{Key: "c", Title: w.T("copy the ID"), Quiet: true, Run: func() {
					clip.Copy(id)
					cronSaid(app, w.T("Copied"), w.T("Copied record ID %s.", id))
				}},
			}
		},
	}))
})

// runsGone draws the gone tab: the destinations proven gone for good, such as a deleted chat, which deliveries skip until they reach
// one again or the user revives it.
var runsGone = m.Component(func(c *m.Ctx, p runsTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	run := kit.UseRun(c)
	listed := p.Gone
	targets := listed.Value.GetTargets()
	page := p.Frame
	page.Busy = run.Busy || (listed.Loading && listed.Ready)
	page.Actions = []kit.Action{{Key: "R", Title: w.T("refresh"), Run: listed.Reload}}
	choose := p.Choose
	for _, target := range targets {
		if choose != "" && target.GetAddress() == choose {
			choose = target.GetKey()
		}
	}
	return kit.Browse(kit.BrowseProps[*runnerv1.DeadTarget]{
		Page: page, ID: "runs-gone", Items: targets, Choose: choose,
		Chosen: func(target *runnerv1.DeadTarget) { p.Chosen(target.GetKey()) },
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No destination is gone"),
			About: w.T("When a chat is deleted, or a bot is removed or blocked there, deliveries skip it and it shows here until you revive it.")},
		Row: func(target *runnerv1.DeadTarget) kit.Row {
			return kit.Row{Key: target.GetKey(), Title: kit.OneLine(cmp.Or(target.GetAddress(), target.GetKey())), Note: kit.OneLine(target.GetReason()),
				Badge: cronFrom(w, target.GetMarked()), Tone: core.ToneError, Find: target.GetKind() + " " + target.GetChat()}
		},
		Detail: func(target *runnerv1.DeadTarget) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(target.GetAddress(), target.GetKey())), target.GetReason()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Marked gone"), Value: cronAt(w, target.GetMarked())},
					{Name: w.T("Tried again"), Value: cronAt(w, target.GetExpires())},
					{Name: w.T("Kind"), Value: target.GetKind(), Code: true},
					{Name: w.T("Chat"), Value: target.GetChat(), Code: true},
					{Name: w.As("identifier", "Key"), Value: target.GetKey(), Code: true},
				}),
			)
		},
		Actions: func(target *runnerv1.DeadTarget) []kit.Action {
			key := target.GetKey()
			revive := func() {
				run.Do(w.T("Unattended runs"), func(ctx context.Context, conn core.Conn) error {
					answer, err := runnerv1connect.NewRunnerServiceClient(conn).Revive(ctx, &runnerv1.ReviveRequest{Profile: p.Profile, Target: key,
						RequestId: uuid.NewString()})
					if err == nil {
						cronSaid(app, w.T("Unattended runs"), answer.GetDone())
					}
					return err
				}, listed.Reload)
			}
			return []kit.Action{{Key: "enter", Also: []string{"t"}, Title: w.T("try again"), Main: true, Run: revive}}
		},
	})
})

// runsDestinations draws the destinations tab: the kinds of place a result can be delivered to, with how to write an address for
// each, and a check for addresses the user types.
var runsDestinations = m.Component(func(c *m.Ctx, p runsTabProps) m.Node {
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	app := kit.UseApp(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*runnerv1.TargetsResponse, error) {
		return runnerv1connect.NewRunnerServiceClient(conn).Targets(ctx, &runnerv1.TargetsRequest{Profile: p.Profile})
	}, []string{"platforms"}, p.Profile)
	targets := listed.Value.GetTargets()
	check := func(first string) {
		nav.Ask(func(close func()) m.Node { return runsChecker(runsCheckerProps{First: first, Close: close}) })
	}
	page := p.Frame
	page.Busy = listed.Loading && listed.Ready
	page.Actions = []kit.Action{{Key: "t", Title: w.T("check addresses"), Run: func() { check("") }}}
	return kit.Browse(kit.BrowseProps[*runnerv1.Target]{
		Page: page, ID: "runs-destinations", Items: targets, Choose: p.Choose,
		Chosen: func(target *runnerv1.Target) { p.Chosen(target.GetKind()) },
		Empty:  kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: listed.Problem, Title: w.T("No destinations")},
		Row: func(target *runnerv1.Target) kit.Row {
			return kit.Row{Key: target.GetKind(), Title: kit.OneLine(cmp.Or(target.GetTitle(), target.GetKind())), Note: kit.OneLine(target.GetAbout()),
				Badge: target.GetKind(), Plain: true}
		},
		Detail: func(target *runnerv1.Target) m.Node {
			address := target.GetKind()
			if target.GetRest() != "" {
				address = w.T("%[1]s:%[2]s", target.GetKind(), target.GetRest())
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, cmp.Or(target.GetTitle(), target.GetKind()), target.GetAbout()),
				kit.Part(th, w.T("Address"), kit.Block(th, address)),
			)
		},
		Actions: func(target *runnerv1.Target) []kit.Action {
			kind, rest := target.GetKind(), target.GetRest()
			first := kind
			if rest != "" {
				first = kind + ":"
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("check an address"), Main: true, Run: func() { check(first) }},
				{Key: "c", Title: w.T("copy"), Quiet: true, Run: func() {
					clip.Copy(first)
					cronSaid(app, w.T("Copied"), w.T("Copied %s.", first))
				}},
			}
		},
	})
})

// runsCheckerProps give the address checker the address to start from.
type runsCheckerProps struct {
	// First is the address in the field when the checker opens
	First string
	// Close closes the checker
	Close func()
}

// runsChecker draws a field for delivery addresses, and what the server says about each address while the user types them.
var runsChecker = m.Component(func(c *m.Ctx, p runsCheckerProps) m.Node {
	w := kit.UseWords(c)
	deliver := cronDeliverOptions(c)
	return cronForm(cronFormProps{
		Title: w.T("Check delivery addresses"), Action: w.As("button", "Done"), Close: p.Close,
		About: w.T("Type addresses separated by commas, or pick a place, to see where results would go."),
		Fields: []cronField{{Field: kit.Field{Key: "addresses", Label: w.T("Addresses"), Kind: kit.FieldChoice, Options: deliver, Value: p.First,
			Hint: w.T("origin")}, Custom: true,
			Below: func(values map[string]string) m.Node {
				return cronCheck(cronCheckProps{Addresses: values["addresses"], Nothing: w.T("Type an address to check it.")})
			}}},
		Submit: func(context.Context, map[string]string) error { return nil },
	})
})
