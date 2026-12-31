package automations

import (
	"cmp"
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"strings"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	loopsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/loops/v1/loopsv1connect"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1/webhooksv1connect"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// runs is the first page of Automations: what the agent did on its own, where the results went, and the record of it.
var runs = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "runs")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
		} else {
			show("runs")
		}
	})
	return ui.Parts("Runs", state.Bind(at, show),
		ui.Part{ID: "runs", Label: "Runs", Content: runList(v)},
		ui.Part{ID: "deliveries", Label: "Deliveries", Content: deliveries()},
		ui.Part{ID: "record", Label: "Record", Content: record()},
		settingsform.Part("runs", v))
})

// active reports whether a run in this state has not ended.
func active(state string) bool { return state == "waiting" || state == "running" || state == "left" }

// lost reports whether a result did not arrive and nothing tries again by itself.
func lost(s *runnerv1.Sending) bool {
	return !s.GetDelivered() && s.GetNext() == nil && (s.GetError() != "" || s.GetUnknown())
}

// standing says how a delivery is doing in a word.
func standing(s *runnerv1.Sending) string {
	switch {
	case s.GetDelivered():
		return "delivered"
	case s.GetUnknown():
		return "unknown"
	case s.GetHeld() != "":
		return "held"
	case s.GetNext() != nil:
		return "waiting"
	case s.GetError() != "":
		return "failed"
	}
	return "sending"
}

// troubled reports whether a run needs a look: it failed, or its result did not arrive.
func troubled(r *runnerv1.Run) bool {
	return r.GetState() == "failed" || r.GetState() == "interrupted" || slices.ContainsFunc(r.GetSent(), lost)
}

var runList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	words, nav, chat := link.Words(c), state.Use(c, shell.Current), useChat(c)
	useClock(c)
	only, setOnly := state.UseState(c, false)
	read, open := state.UseState[*runnerv1.Run](c, nil)
	ending, end := state.UseState[*runnerv1.Run](c, nil)
	now := follow(c)
	value, _ := now.Value()
	all := slices.Concat(value.GetLive(), value.GetRecent())
	slices.SortStableFunc(all, func(a, b *runnerv1.Run) int { return b.GetStarted().AsTime().Compare(a.GetStarted().AsTime()) })
	want := useAimed(c, v, value, func(wanted string) (string, string) {
		for _, r := range all {
			if r.GetId() == wanted || r.GetSession() == wanted {
				return r.GetId(), titleOf(r)
			}
		}
		return "", ""
	})
	// A page can be opened for a conversation, which goes by another ID once it was compacted.
	find := link.Do(c, link.Act[string]{Name: "Find the run", Call: func(ctx context.Context, conn link.Conn, session string) (link.Outcome, error) {
		got, err := runnerv1connect.NewRunnerServiceClient(conn).RunOf(ctx, &runnerv1.RunOfRequest{Session: session})
		if err != nil {
			return link.Outcome{}, err
		}
		if !got.GetFound() {
			return link.Outcome{Tone: link.Note, Said: "The server has no run named " + session + ", and no run made a conversation with that ID."}, nil
		}
		want(got.GetAttempt().GetRun())
		return link.Outcome{}, nil
	}})
	shell.UseVisit(c, v, func(v shell.Visit) {
		if id := named(v.Argument); id != "" && !settingsform.Asked(v) && !slices.ContainsFunc(all, func(r *runnerv1.Run) bool { return r.GetId() == id || r.GetSession() == id }) {
			find.Run(id)
		}
	})
	again, source := useAgain(c), useSource(c, nav)
	resend, drop := useResend(c), useDrop(c)

	items := all
	if only {
		items = slices.DeleteFunc(slices.Clone(all), func(r *runnerv1.Run) bool { return !troubled(r) })
	}
	filter := ui.Can("Only what went wrong", "f", func() { setOnly(!only) })
	if only {
		filter.Label = "Every run"
	}
	empty := ui.Empty("Nothing has run on its own yet", "A schedule, a loop, a webhook or a batch has the agent work without you. Each time one does, the run is here with what it said and where that went.",
		ui.Can("Schedule something", "n", func() { nav.Open("schedules", "") }))
	if len(all) > 0 {
		empty = ui.Empty("Nothing went wrong", "No run the server keeps failed, and every result arrived.", ui.Can("Every run", "", func() { setOnly(false) }))
	}
	var dialogs []element.Node
	if read != nil {
		r := newest(all, read)
		dialogs = append(dialogs, reading(titleOf(r), func() { open(nil) }, func() element.Node {
			return component.ScrollView(component.ScrollViewProps{Label: "What it said", AutoFocus: true, Style: ui.Fill}, said(spokenOf(r)))
		}))
	}
	if ending != nil {
		dialogs = append(dialogs, stopping(stoppingProps{run: ending, shut: func() { end(nil) }}))
	}
	return ui.Show(now, func(*runnerv1.ListResponse) element.Node {
		return ui.Page([]element.Node{ui.Quiet(tally(words, value)), ui.Buttons(false, filter)}, append([]element.Node{ui.Browse(ui.Browser[*runnerv1.Run]{
			Label: "Runs", Items: items, Key: (*runnerv1.Run).GetId, Page: []ui.Command{filter}, Empty: empty,
			Row: func(r *runnerv1.Run) ui.Row {
				row := ui.Row{State: marks[r.GetState()], Name: titleOf(r), About: r.GetSourceTitle() + ", " + away(words, r.GetStarted()), Status: word(r.GetState())}
				if slices.ContainsFunc(r.GetSent(), lost) {
					row.Status += ", not delivered"
					if row.State != ui.Failed {
						row.State = ui.Attention
					}
				}
				return row
			},
			Text: func(r *runnerv1.Run) string { return r.GetReply() + " " + r.GetFailure() + " " + r.GetSource() },
			Commands: func(r *runnerv1.Run) []ui.Command {
				commands := []ui.Command{ui.Can("Read it all", "v", func() { open(r) })}
				if r.GetSession() != "" {
					commands = append(commands, ui.Can("Open the conversation", "o", func() { chat(r.GetSession()) }))
				}
				if active(r.GetState()) {
					commands = append(commands, ui.Can("Stop", "x", func() { end(r) }))
				} else if label := againLabels[r.GetSource()]; label != "" {
					commands = append(commands, ui.Do(label, "r", again, ref{r.GetId(), r.GetSource()}))
				}
				if ids := sendings(r, (*runnerv1.Sending).GetResendable); ids != "" {
					commands = append(commands, ui.Do("Send the result again", "s", resend, ids))
				}
				if ids := sendings(r, (*runnerv1.Sending).GetDroppable); ids != "" {
					commands = append(commands, ui.Do("Do not send it", "d", drop, ids))
				}
				if sources[r.GetSource()] != "" {
					commands = append(commands, ui.Do("What started it", "g", source, ref{r.GetId(), r.GetSource()}))
				}
				return commands
			},
			Detail: func(r *runnerv1.Run) element.Node { return runDetail(runProps{words: words, run: r}) },
		})}, dialogs...)...)
	})
})

// newest returns the run as it stands now, or as it was when the list no longer has it.
func newest(all []*runnerv1.Run, r *runnerv1.Run) *runnerv1.Run {
	if i := slices.IndexFunc(all, func(o *runnerv1.Run) bool { return o.GetId() == r.GetId() }); i >= 0 {
		return all[i]
	}
	return r
}

// tally says in a line what goes on and what needs a look.
func tally(words *lang.Language, all *runnerv1.ListResponse) string {
	wrong := 0
	for _, r := range all.GetRecent() {
		if troubled(r) {
			wrong++
		}
	}
	parts := []string{words.N(len(all.GetLive()), "One run goes on", "%d runs go on", len(all.GetLive()))}
	if len(all.GetLive()) == 0 {
		parts[0] = "Nothing runs now"
	}
	if wrong > 0 {
		parts = append(parts, words.N(wrong, "one went wrong", "%d went wrong", wrong))
	}
	return strings.Join(parts, ", ")
}

func titleOf(r *runnerv1.Run) string {
	return first(cmp.Or(r.GetTitle(), r.GetSourceTitle(), r.GetSource(), r.GetId()))
}

// sendings joins the IDs of the deliveries of a run that take an action.
func sendings(r *runnerv1.Run, takes func(*runnerv1.Sending) bool) string {
	var ids []string
	for _, s := range r.GetSent() {
		if takes(s) {
			ids = append(ids, s.GetId())
		}
	}
	return strings.Join(ids, " ")
}

// ref names a run and what kind of thing started it.
type ref struct{ run, source string }

// sources are the pages of what starts runs, by the source a run names.
var sources = map[string]string{"cron": "schedules", "loop": "loops", "heartbeat": "loops", "webhook": "webhooks", "batch": "batches"}

// againLabels say what running a run again means for each source. A run of any other source is started where it came from.
var againLabels = map[string]string{"cron": "Run it again", "loop": "Go on with the loop", "heartbeat": "Go on with the heartbeat", "webhook": "Send it a test event", "batch": "Go on with the batch"}

// useAgain is a hook that runs again what a run belongs to.
func useAgain(c *state.Ctx) link.Doing[ref, struct{}] {
	return link.Do(c, link.Act[ref]{Name: "Run it again", Call: func(ctx context.Context, conn link.Conn, r ref) (link.Outcome, error) {
		origin, err := originOf(ctx, conn, r.run)
		if err != nil || origin == "" {
			return missing(err)
		}
		switch r.source {
		case "cron":
			done, err := cronv1connect.NewCronServiceClient(conn).Run(ctx, &cronv1.RunRequest{Id: origin, RequestId: rand.Text()})
			return link.Judge(done.GetFailure() == "", cmp.Or(done.GetFailure(), done.GetMessage()), ""), err
		case "batch":
			batch, _, _ := strings.Cut(origin, "/")
			done, err := runnerv1connect.NewRunnerServiceClient(conn).ResumeJob(ctx, &runnerv1.ResumeJobRequest{Owner: "batches", Id: batch, RequestId: rand.Text()})
			return link.Did(done.GetDone()), err
		case "webhook":
			done, err := webhooksv1connect.NewWebhooksServiceClient(conn).Test(ctx, &webhooksv1.TestRequest{Name: origin, RequestId: rand.Text()})
			return tested(done), err
		}
		done, err := loopsv1connect.NewLoopsServiceClient(conn).Resume(ctx, &loopsv1.LoopRequest{Session: origin, Kind: r.source})
		return link.Did(done.GetMessage()), err
	}})
}

// missing is the outcome of looking for what a run belongs to when the record does not say.
func missing(err error) (link.Outcome, error) {
	return link.Outcome{Tone: link.Broke, Said: "The record of this run is gone, so the server cannot say what it belongs to.", Next: "Open the page of what started it."}, err
}

// useSource is a hook that goes to what started a run.
func useSource(c *state.Ctx, nav shell.Nav) link.Doing[ref, struct{}] {
	return link.Do(c, link.Act[ref]{Name: "Go to what started it", Call: func(ctx context.Context, conn link.Conn, r ref) (link.Outcome, error) {
		origin, err := originOf(ctx, conn, r.run)
		if err != nil || origin == "" {
			return missing(err)
		}
		if r.source == "batch" {
			origin, _, _ = strings.Cut(origin, "/")
		}
		nav.Open(sources[r.source], "show "+origin)
		return link.Outcome{}, nil
	}})
}

// each runs a call for every ID in ids, which spaces part, and joins what the server said.
func each(ids string, call func(id string) (string, error)) (link.Outcome, error) {
	var lines []string
	for _, id := range strings.Fields(ids) {
		line, err := call(id)
		if err != nil {
			return link.Outcome{Tone: link.Broke, Said: link.Sentence(err), Detail: strings.Join(lines, "\n"), Err: err}, nil
		}
		if !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	return link.Did(strings.Join(lines, "\n")), nil
}

// useResend is a hook that sends deliveries again.
func useResend(c *state.Ctx) link.Doing[string, struct{}] {
	return link.Do(c, link.Act[string]{Name: "Send it again",
		Ask: func(string) *link.Question {
			return &link.Question{Title: "Send it again?", Text: "The place it goes to may have it already, and then gets it twice.", Yes: "Send again"}
		},
		Call: func(ctx context.Context, conn link.Conn, ids string) (link.Outcome, error) {
			return each(ids, func(id string) (string, error) {
				done, err := runnerv1connect.NewRunnerServiceClient(conn).Resend(ctx, &runnerv1.ResendRequest{Id: id, RequestId: rand.Text()})
				return done.GetDone(), err
			})
		}})
}

// useDrop is a hook that discards deliveries that wait.
func useDrop(c *state.Ctx) link.Doing[string, struct{}] {
	return link.Do(c, link.Act[string]{Name: "Do not send it",
		Ask: func(string) *link.Question {
			return &link.Question{Title: "Do not send it?", Text: "The delivery is discarded. The run and what it said stay.", Yes: "Discard it", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, ids string) (link.Outcome, error) {
			return each(ids, func(id string) (string, error) {
				done, err := runnerv1connect.NewRunnerServiceClient(conn).Drop(ctx, &runnerv1.DropRequest{Id: id, RequestId: rand.Text()})
				return done.GetDone(), err
			})
		}})
}

type stoppingProps struct {
	run  *runnerv1.Run
	shut func()
}

// stopping asks why a run is stopped, which its history and its notice then say.
var stopping = component.New(func(c *state.Ctx, p stoppingProps) element.Node {
	l := state.Use(c, link.Current)
	stop := link.Do(c, link.Act[string]{Name: "Stop the run", Call: func(ctx context.Context, conn link.Conn, why string) (link.Outcome, error) {
		done, err := runnerv1connect.NewRunnerServiceClient(conn).Cancel(ctx, &runnerv1.CancelRequest{Id: p.run.GetId(), Reason: why, RequestId: rand.Text()})
		return link.Did(done.GetMessage()), err
	}, Done: func(_ string, out link.Outcome) {
		l.Tell(link.Notice{Tone: out.Tone, Title: "Stop the run", Body: out.Text()})
		p.shut()
	}})
	about := ""
	if p.run.GetElsewhere() {
		about = "Another icebath runs it, so stopping it takes a few seconds."
	}
	return asks(askProps{title: "Stop " + titleOf(p.run) + "?", about: about, label: "Why", hint: "Its history and the notice about it say so. You can leave it empty.", yes: "Stop the run",
		danger: true, blank: true, send: stop.Submit, shut: p.shut})
})

type runProps struct {
	words *lang.Language
	run   *runnerv1.Run
}

// runDetail shows how a run went, where its result went, what it said and what it used.
var runDetail = component.New(func(c *state.Ctx, p runProps) element.Node {
	words, r := p.words, p.run
	id, ended := r.GetId(), r.GetEnded().AsTime().UnixMilli()
	tries := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*runnerv1.Attempt, error) {
		all, err := runnerv1connect.NewRunnerServiceClient(conn).Attempts(ctx, &runnerv1.AttemptsRequest{Run: id, Kind: "run", Limit: 50})
		return all.GetAttempts(), err
	}, id, r.GetState(), ended)
	var parts []element.Node
	if r.GetFailure() != "" {
		state := ui.Failed
		if r.GetState() == "stopped" {
			state = ui.Attention
		}
		parts = append(parts, component.Col(component.Props{}, ui.Status(state, reveal(r.GetFailure())), ui.Quiet(nextStep(r), ui.Prose)))
	}
	for _, s := range r.GetSent() {
		if lost(s) {
			step := "Mend the place"
			if s.GetResendable() {
				step += ", then send the result again (s)."
			} else {
				step += ". The next result goes there again."
			}
			parts = append(parts, component.Col(component.Props{}, ui.Status(ui.Failed, "The result did not arrive. "+reveal(cmp.Or(s.GetError(), "icebath stopped while it was sent, so it may be there."))), ui.Quiet(step, ui.Prose)))
		}
	}
	var facts sheet
	facts.add("Started by", r.GetSourceTitle())
	facts.add("Started", at(words, r.GetStarted()))
	if active(r.GetState()) {
		facts.add("Took", "Still going on")
	} else {
		facts.add("Took", took(words, r.GetStarted(), r.GetEnded()))
	}
	if len(r.GetSent()) == 0 {
		facts.add("Result goes to", reveal(r.GetDeliverShown()))
	}
	for _, s := range r.GetSent() {
		sent(words, &facts, s)
	}
	if r.GetElsewhere() {
		facts.add("Runs in", "Another icebath on the server's computer")
	}
	parts = append(parts, ui.Sheet(facts...), part("What it said", said(spokenOf(r))))
	parts = append(parts, ui.Show(tries, func(all []*runnerv1.Attempt) element.Node {
		var used sheet
		for _, a := range all {
			label := "Used"
			if len(all) > 1 {
				label = "Try " + strconv.Itoa(int(a.GetNumber()))
				used.mark(marks[a.GetStatus()], label, word(a.GetStatus()), at(words, started(a)), reveal(a.GetError()), spent(words, a.GetInputTokens(), a.GetOutputTokens(), a.GetCost()))
				continue
			}
			used.add(label, spent(words, a.GetInputTokens(), a.GetOutputTokens(), a.GetCost()))
		}
		if len(used) == 0 {
			return nil
		}
		return ui.Sheet(used...)
	}))
	return stack(parts...)
})

// sent adds how the delivery of a result to one place went.
func sent(words *lang.Language, facts *sheet, s *runnerv1.Sending) {
	state := standing(s)
	label := "Sent to"
	if s.GetFailure() {
		label = "Failure notice to"
	}
	place := cmp.Or(s.GetShown(), s.GetAddress())
	notes := []string{spelled(s.GetShown(), s.GetAddress()), s.GetHeld()}
	if !lost(s) { // What is lost says why at the top.
		notes = append(notes, reveal(s.GetError()))
	}
	if s.GetUnknown() {
		notes = append(notes, "icebath stopped while it was sent, so it may have arrived.")
	}
	if n := int(s.GetTries()); n > 1 || n == 1 && !s.GetDelivered() {
		notes = append(notes, words.N(n, "One try so far", "%d tries so far", n))
	}
	if s.GetNext() != nil {
		notes = append(notes, "Tries again "+away(words, s.GetNext()))
	}
	facts.mark(marks[state], label, reveal(place)+", "+state, notes...)
}

// started is when an attempt began, or when it was to begin.
func started(a *runnerv1.Attempt) *timestamppb.Timestamp {
	return cmp.Or(a.GetStarted(), a.GetScheduled(), a.GetClaimed())
}

// nextStep says what the person does about a run that did not end well. The server's sentence stands above it.
func nextStep(r *runnerv1.Run) string {
	far := "It ended before a conversation began."
	if r.GetSession() != "" {
		far = "The conversation shows how far it came (o)."
	}
	switch r.GetSource() {
	case "cron":
		return far + " Run it again (r), or change the schedule first (g)."
	case "batch":
		return far + " Go on with the batch to run its failed rows again (r)."
	case "webhook":
		return far + " Send the webhook a test event once it is fixed (r)."
	case "loop", "heartbeat":
		return far + " Look at what repeats it (g)."
	}
	return far
}
