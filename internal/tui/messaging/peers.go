package messaging

import (
	"cmp"
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// peers is the page of the other icebaths this profile is paired with.
var peers = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "paired")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
		} else {
			show("paired")
		}
	})
	return ui.Parts("Other icebaths", state.Bind(at, show), ui.Part{ID: "paired", Label: "Paired", Content: peerList(v)}, settingsform.Part("peers", v))
})

// checked is how the last checks of the peers went, by name. A peer that could not be asked is in failed.
type checked struct {
	answers map[string]*peersv1.CheckResponse
	failed  map[string]string
}

func (a checked) standing(p *peersv1.Peer, known bool) (ui.State, string) {
	is := a.answers[p.GetName()]
	switch {
	case !p.GetKeyed():
		return ui.Attention, "needs a key"
	case a.failed[p.GetName()] != "":
		return ui.Failed, "was not checked"
	case is == nil && !known:
		return ui.Working, "asking it"
	case is == nil:
		return ui.Plain, "not checked"
	case is.GetProblem() != "" && is.GetReached():
		return ui.Failed, "refuses this key"
	case is.GetProblem() != "":
		return ui.Failed, "does not answer"
	}
	return ui.Good, "answers"
}

var peerList = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	here, words := state.Use(c, ui.Here), link.Words(c)
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (*peersv1.ListResponse, error) {
		return peersv1connect.NewPeersServiceClient(conn).List(ctx, &peersv1.ListRequest{})
	})
	state.UseInterval(c, 4*often, list.Reload)
	now, has := list.Value()
	var keyed []string
	for _, p := range now.GetPeers() {
		if p.GetKeyed() {
			keyed = append(keyed, p.GetName())
		}
	}
	checks := link.Load(c, func(ctx context.Context, conn link.Conn) (checked, error) {
		all := checked{map[string]*peersv1.CheckResponse{}, map[string]string{}}
		for _, name := range keyed {
			is, err := peersv1connect.NewPeersServiceClient(conn).Check(ctx, &peersv1.CheckRequest{Target: name})
			if ctx.Err() != nil {
				return all, ctx.Err()
			}
			if err != nil {
				all.failed[name] = link.Sentence(err)
				continue
			}
			all.answers[name] = is
		}
		return all, nil
	}, strings.Join(keyed, " "))
	known, answered := checks.Value()
	pairing, open := state.UseState(c, false)
	inviting, let := state.UseState(c, false)
	editing, edit := state.UseState[*peersv1.Peer](c, nil)
	useWanted(c, wanted{v, has, func(argument string) {
		if !settingsform.Asked(v) {
			here.Open(argument, argument)
		}
	}})
	remove := link.Do(c, link.Act[string]{Name: "Unpair", Done: func(string, link.Outcome) { list.Reload() }, Ask: func(name string) *link.Question {
		return &link.Question{Title: "Unpair " + name + "?", Text: "This profile forgets the address and the key of " + name + ". " + name + " keeps the key it has of this profile until you replace that key, under Let another one in.", Yes: "Unpair", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, name string) (link.Outcome, error) {
		_, err := peersv1connect.NewPeersServiceClient(conn).Remove(ctx, &peersv1.RemoveRequest{Name: name})
		return link.Did(name + " is unpaired here, and its key is gone."), err
	}})
	page := []ui.Command{ui.Can("Pair with one", "n", func() { open(true) }), ui.Can("Let another one in", "i", func() { let(true) })}
	body := component.Col(ui.Filling(component.Props{Gap: 1}), ui.Buttons(false, page...), ui.Show(list, func(now *peersv1.ListResponse) element.Node {
		return ui.Browse(ui.Browser[*peersv1.Peer]{Label: "Other icebaths", Items: now.GetPeers(), Key: (*peersv1.Peer).GetName, Page: page,
			Row: func(p *peersv1.Peer) ui.Row {
				mark, word := known.standing(p, answered)
				return ui.Row{State: mark, Name: p.GetName(), About: cmp.Or(flat(p.GetNote()), p.GetUrl()), Status: word}
			},
			Commands: func(p *peersv1.Peer) []ui.Command {
				again := ui.Can("Check again", "c", checks.Reload)
				again.Busy = checks.Refreshing()
				return []ui.Command{ui.Can("Work there", "w", func() { enter(here, "work", p.GetName(), "Work on "+p.GetName()) }), again, ui.Can("Edit", "e", func() { edit(p) }), ui.Do("Unpair", "x", remove, p.GetName())}
			},
			Detail: func(p *peersv1.Peer) element.Node {
				is := known.answers[p.GetName()]
				var trouble, may, lacks, uses element.Node
				if why := cmp.Or(is.GetProblem(), known.failed[p.GetName()]); why != "" {
					trouble = ui.Status(ui.Failed, clean(why))
				} else if !p.GetKeyed() {
					trouble = ui.Status(ui.Attention, "It has no key yet, so nothing can be sent to it. Edit it and paste the line it makes.")
				}
				if len(is.GetServes()) > 0 {
					may = section("What it does for this one", bullets(is.GetServes()))
				}
				if len(is.GetLacks()) > 0 {
					lacks = section("What it lacks", bullets(is.GetLacks()))
				}
				if len(p.GetNeeds()) > 0 {
					uses = section("What uses it here", bullets(p.GetNeeds()))
				}
				took := ""
				if is.GetReached() {
					took = words.Number(int(is.GetTook())) + " ms"
				}
				return column(trouble, facts(ui.Fact{Label: "Address", Value: p.GetUrl()}, ui.Fact{Label: "Profile there", Value: clean(cmp.Or(is.GetProfile(), p.GetProfile(), "The one it starts with"))}, ui.Fact{Label: "Version", Value: clean(is.GetVersion())},
					ui.Fact{Label: "Answers in", Value: took}, ui.Fact{Label: "Note", Value: clean(p.GetNote())}), may, lacks, uses,
					section("What it may do here", component.Text("An icebath that has the key of this profile can use its agent as you do. \"Let another one in\" shows that key and replaces it.", ui.Prose)))
			},
			Empty: nothing("No other icebath yet", "Pair with one to seat its agent in your rooms, message its bots and send it work.", page[0])})
	}))
	var deep, dialog element.Node
	if verb, name := entered(here); verb == "work" {
		deep = work(name)
	}
	switch {
	case pairing:
		dialog = box("Pair with another icebath", func() { open(false) }, pair(pairProps{shut: func() { open(false) }, done: func(string) { open(false); list.Reload() }}))
	case editing != nil:
		dialog = box("Edit "+editing.GetName(), func() { edit(nil) }, pair(pairProps{of: editing, shut: func() { edit(nil) }, done: func(string) { edit(nil); list.Reload(); checks.Reload() }}))
	case inviting:
		dialog = box("Let another icebath in", func() { let(false) }, invite(inviteProps{func() { let(false) }}))
	}
	return element.Fragment(layers(body, deep), dialog)
})

// runStates are the states of work on a peer the server documents.
var runStates = map[string]struct {
	mark ui.State
	word string
}{
	"queued": {ui.Plain, "waits its turn there"}, "running": {ui.Working, "runs there"}, "waiting_for_approval": {ui.Attention, "waits for an approval there"}, "stopping": {ui.Working, "stops"},
	"completed": {ui.Good, "done"}, "failed": {ui.Failed, "failed"}, "cancelled": {ui.Off, "stopped"},
}

// ran is a run on a peer. finished says whether forgetting it leaves something behind.
type ran struct {
	target, run string
	finished    bool
}

// work shows what was sent to another icebath to do with what came of it, and sends more.
var work = component.New(func(c *state.Ctx, peer string) element.Node {
	l, words := state.Use(c, link.Current), link.Words(c)
	runs := link.LiveOf(c, func(ctx context.Context, w *icebath.Client, changed func(), opts icebath.FollowOptions) *icebath.Listing[peersv1.StartedRun] {
		return w.FollowPeerRuns(ctx, &peersv1.WatchRunsRequest{Target: peer}, func(icebath.ListChange[peersv1.StartedRun]) { changed() }, opts)
	}, (*icebath.Listing[peersv1.StartedRun]).Items, peer)
	at, choose := state.UseState(c, "")
	there, setThere := state.UseState(c, "") // The profile the work goes to, empty for the one it is paired with.
	along, goOn := state.UseState(c, false)  // The next message goes on in the session of the chosen run.
	outcome := func(s *peersv1.Standing) link.Outcome {
		is, known := runStates[s.GetStatus()]
		if !known {
			is.word = s.GetStatus()
		}
		return link.Outcome{Tone: link.Note, Said: "It " + map[bool]string{true: "is ", false: ""}[is.word == "done" || is.word == "stopped"] + is.word + "."}
	}
	stop := link.Do(c, link.Act[ran]{Name: "Stop the work", Call: func(ctx context.Context, conn link.Conn, r ran) (link.Outcome, error) {
		done, err := peersv1connect.NewPeersServiceClient(conn).Stop(ctx, &peersv1.StopRequest{Target: r.target, Run: r.run})
		return outcome(done.GetStanding()), err
	}})
	read := link.Do(c, link.Act[ran]{Name: "Ask how it stands", Call: func(ctx context.Context, conn link.Conn, r ran) (link.Outcome, error) {
		done, err := peersv1connect.NewPeersServiceClient(conn).Status(ctx, &peersv1.StatusRequest{Target: r.target, Run: r.run})
		return outcome(done.GetStanding()), err
	}})
	forget := link.Do(c, link.Act[ran]{Name: "Forget the work", Ask: func(r ran) *link.Question {
		if r.finished {
			return nil
		}
		return &link.Question{Title: "Forget it while it runs?", Text: "It goes on there. This icebath stops following it, and its answer does not come here.", Yes: "Forget it", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, r ran) (link.Outcome, error) {
		_, err := peersv1connect.NewPeersServiceClient(conn).Forget(ctx, &peersv1.ForgetRequest{Target: r.target, Run: r.run})
		return link.Outcome{}, err
	}})
	all, _ := runs.Value()
	key := func(r *peersv1.StartedRun) string { return r.GetTarget() + "/" + r.GetRun() }
	var chosen *peersv1.StartedRun
	for _, r := range all {
		if key(r) == at || chosen == nil {
			chosen = r
		}
	}
	start := link.Do(c, link.Act[*peersv1.RunRequest]{Name: "Send the work", Inline: true, Done: func(*peersv1.RunRequest, link.Outcome) { choose(""); goOn(false) }, Call: func(ctx context.Context, conn link.Conn, r *peersv1.RunRequest) (link.Outcome, error) {
		_, err := peersv1connect.NewPeersServiceClient(conn).Run(ctx, r)
		return link.Outcome{}, err
	}})
	var commands []ui.Command
	if chosen != nil {
		is := ran{chosen.GetTarget(), chosen.GetRun(), chosen.GetFinished()}
		if !chosen.GetFinished() {
			commands = append(commands, ui.Do("Stop it", "s", stop, is), ui.Do("Ask how it stands", "a", read, is))
		}
		if chosen.GetSession() != "" {
			label := "Go on from it"
			if along {
				label = "Begin anew"
			}
			commands = append(commands, ui.Can(label, "g", func() { goOn(!along) }))
		}
		commands = append(commands, ui.Do("Forget it", "x", forget, is))
	}
	ui.UseCommands(c, commands...)
	return ui.Show(runs, func(all []*peersv1.StartedRun) element.Node {
		var list element.Node = ui.Quiet("Nothing was sent to " + peer + " yet.")
		if len(all) > 0 {
			list = component.List(component.ListProps[*peersv1.StartedRun]{Label: "Work on " + peer, Items: all, ItemKey: key, ItemText: (*peersv1.StartedRun).GetText, Style: ui.Fill, Selected: state.Bind(key(chosen), choose),
				RowHeight: func(r *peersv1.StartedRun, width int) int {
					return 3 + (len(r.GetText())+len(r.GetStanding().GetOutput()))/max(width, 1)
				},
				Render: func(e component.Entry[*peersv1.StartedRun]) element.Node {
					r := e.Item
					is, known := runStates[r.GetStanding().GetStatus()]
					if !known {
						is.word = cmp.Or(clean(r.GetStanding().GetStatus()), "sent")
					}
					var out element.Node
					if r.GetStanding().GetOutput() != "" {
						out = prose(l, r.GetStanding().GetOutput())
					}
					var why element.Node
					if text := cmp.Or(r.GetStanding().GetError(), r.GetProblem()); text != "" {
						why = ui.Status(ui.Failed, clean(text))
					}
					where := ""
					if r.GetTarget() != peer {
						where = r.GetTarget()
					}
					return component.Col(component.Props{FlexGrow: 1, MinWidth: style.Zero, Padding: style.Edges{Bottom: 1}}, component.Row(component.Props{Gap: 2, MinWidth: style.Zero}, ui.Status(is.mark, is.word), ui.Quiet(strings.Join(some(ago(words, r.GetStarted()), where), ", "), ui.Line)),
						ui.Title(clean(r.GetText()), ui.Prose), out, why)
				}})
		}
		var on element.Node
		if along && chosen != nil {
			on = ui.Status(ui.Plain, "It goes on from: "+flat(chosen.GetText()))
		}
		profile := field("Profile there", "", state.Bind(there, setThere))
		profile.Label, profile.Placeholder, profile.Width = "", "Profile there, if not the usual one", 40
		profile.Tooltip = "Profile there"
		return component.Col(ui.Filling(component.Props{Gap: 1}), ui.Buttons(false, commands...), component.Col(component.Props{Style: ui.Fill}, list), on,
			writing(writingProps{label: "What " + peer + " should do", send: func(ctx context.Context, text string) error {
				request := &peersv1.RunRequest{Target: peer, Text: text}
				if name := strings.TrimSpace(there); name != "" {
					request.Target += "/" + name
				}
				if along && chosen != nil {
					request.Target, request.Session = chosen.GetTarget(), chosen.GetSession()
				}
				return start.Submit(ctx, request)
			}}), component.Input(profile))
	})
})
