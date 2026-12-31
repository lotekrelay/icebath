// Package updates is the Updates page of System: whether there is a newer icebath, what it changes and installing it, what past updates
// did, which servers still run an older build, and removing icebath from the server's computer.
package updates

import (
	"context"
	"crypto/rand"
	"slices"
	"strings"

	"connectrpc.com/connect/v2"
	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1/updatev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// View draws the page. The target "uninstall" opens its last tab, and an argument is read as /update reads its verbs.
func View(v shell.Visit) element.Node { return page(v) }

// Count is 1 on the page's row of the rail while the server offers a newer version.
func Count(c *state.Ctx) shell.Count {
	l := state.Use(c, link.Current)
	if state.Use(c, l.Update()).Version == "" {
		return shell.Count{}
	}
	return shell.Count{N: 1}
}

// options are how one update differs from the settings, as the flags of /update.
type options struct {
	channel, branch, backup          string
	still, now, switchBranch, stowed bool
}

func (o options) request(yes bool) *updatev1.Options {
	return &updatev1.Options{Channel: o.channel, Branch: strings.TrimSpace(o.branch), Backup: o.backup, Yes: yes, NoRestart: o.still, Force: o.now,
		SwitchBranch: o.switchBranch, KeepStash: o.stowed}
}

// order is one update to run. Sent again with the same ID, it does nothing twice and gets how the first one ended.
type order struct {
	options
	id  string
	yes bool // The person answered what the server asked.
}

// place is where an update runs. A request ID holds for one window in one profile of one installation, so sent anywhere else it would
// start another update there.
type place struct {
	profile, address string
	own              bool // The server of this computer's settings folder, whose address changes when it restarts.
}

func placeOf(s link.Server) place {
	p := place{profile: s.Profile, address: s.Reach.Server, own: !s.Remote()}
	if p.own {
		p.address = ""
	}
	return p
}

// severed is an update whose stream was cut before it said how it ended.
type severed struct {
	order
	at place
}

// progress is what an update said so far.
type progress struct {
	lines   []string
	status  string
	receipt *updatev1.Receipt
}

func (o order) open(ctx context.Context, conn link.Conn) (icebath.Stream[updatev1.ApplyResponse], error) {
	yes, id := o.yes || link.Consented(ctx), o.id
	if yes {
		id += "-yes" // The answer to the first request was the question.
	}
	return updatev1connect.NewUpdateServiceClient(conn).Apply(ctx, &updatev1.ApplyRequest{Options: o.request(yes), RequestId: id})
}

// follow adds an event of an update to its progress. The receipt ends it, and so does a question, which runs it again once answered.
func follow(_ order, p progress, event *updatev1.ApplyResponse) (progress, *link.Outcome) {
	switch kind := event.GetEvent().(type) {
	case *updatev1.ApplyResponse_Line:
		p.lines, p.status = append(slices.Clip(p.lines), strings.Split(safetext.CleanText(kind.Line), "\n")...), ""
	case *updatev1.ApplyResponse_Status:
		p.status = safetext.CleanText(kind.Status)
	case *updatev1.ApplyResponse_Question:
		return p, &link.Outcome{Tone: link.Note, Ask: &link.Question{Title: "Go on with the update?", Text: safetext.CleanText(kind.Question), Yes: "Go on", Danger: true}}
	case *updatev1.ApplyResponse_Receipt:
		p.receipt, p.status = kind.Receipt, ""
		out := ended(kind.Receipt)
		return p, &out
	}
	return p, nil
}

// gone reports whether an update's stream was cut rather than refused: the server went away in the middle, as it does when it restarts
// on the new version.
func gone(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	switch connect.CodeOf(err) {
	case connect.CodeUnavailable, connect.CodeUnknown, connect.CodeInternal, connect.CodeAborted:
		return true
	}
	return false
}

var run = link.Drain(func(ctx context.Context, conn link.Conn, o order) (icebath.Stream[updatev1.ApplyResponse], error) {
	return o.open(ctx, conn)
}, follow)

// shared is what the tabs have in common.
type shared struct {
	status  link.Data[*updatev1.StatusResponse]
	history link.Data[[]*updatev1.Receipt]
	apply   link.Doing[order, progress]
	look    link.Doing[struct{}, struct{}]
	settle  link.Doing[struct{}, struct{}]
	restart link.Doing[struct{}, struct{}]
	show    func(tab, item, name string)
}

var page = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	l, here := state.Use(c, link.Current), state.Use(c, ui.Here)
	server := state.Use(c, l.Server())
	at, turn := state.UseState(c, "update")
	wanted, want := state.UseState(c, "")
	cut, lose := state.UseState(c, severed{})
	shell.UseVisit(c, v, func(v shell.Visit) {
		verb, rest, _ := strings.Cut(strings.TrimSpace(v.Argument), " ")
		switch {
		case settingsform.Asked(v):
			turn(settingsform.ID)
		case v.Target == "uninstall":
			turn("uninstall")
		case verb == "show":
			turn("history")
			want(strings.TrimSpace(rest))
		case verb == "history":
			turn("history")
		case verb == "fleet", verb == "restart":
			turn("servers")
		default:
			turn("update")
		}
	})

	status := link.Load(c, func(ctx context.Context, conn link.Conn) (*updatev1.StatusResponse, error) {
		return updatev1connect.NewUpdateServiceClient(conn).Status(ctx, &updatev1.StatusRequest{})
	})
	history := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*updatev1.Receipt, error) {
		all, err := updatev1connect.NewUpdateServiceClient(conn).History(ctx, &updatev1.HistoryRequest{})
		return all.GetReceipts(), err
	})
	reload := func() {
		status.Reload()
		history.Reload()
	}
	apply := link.Task(c, link.Job[order, progress]{Name: "Update icebath", Inline: true,
		Run: func(ctx context.Context, w *icebath.Client, o order, tell func(progress)) (link.Outcome, error) {
			where := placeOf(l.At(ctx))
			out, err := run(ctx, w, o, tell)
			if !gone(ctx, err) {
				lose(severed{})
				return out, err
			}
			o.yes = o.yes || link.Consented(ctx)
			lose(severed{o, where})
			return link.Outcome{Tone: link.Warned, Said: "The server went away during the update, as it does when it restarts on the new version.",
				Detail: link.Sentence(err), Next: "This page asks how the update ended once the server answers."}, nil
		}})
	look := link.Do(c, link.Act[struct{}]{Name: "Look for a newer version", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		// The page shows what the check found, a failure included.
		_, err := updatev1connect.NewUpdateServiceClient(conn).Check(ctx, &updatev1.CheckRequest{})
		return link.Outcome{}, err
	}})
	settle := link.Do(c, link.Act[struct{}]{Name: "Finish the update", Inline: true, Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
		done, err := updatev1connect.NewUpdateServiceClient(conn).Settle(ctx, &updatev1.SettleRequest{RequestId: rand.Text()})
		return link.Outcome{Tone: link.Note, Said: safetext.CleanText(strings.Join(done.GetSaid(), "\n"))}, err
	}})
	restart := link.Do(c, link.Act[struct{}]{Name: "Restart the outdated servers", Inline: true,
		Ask: func(struct{}) *link.Question {
			return &link.Question{Title: "Restart the servers that run an older build?", Yes: "Restart them",
				Text: "Servers that a service manager runs restart on the installed version once their work in progress finishes. The answer names the ones to restart by hand."}
		},
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := updatev1connect.NewUpdateServiceClient(conn).Restart(ctx, &updatev1.RestartRequest{RequestId: rand.Text()})
			return link.Outcome{Tone: link.Note, Said: safetext.CleanText(strings.Join(done.GetSaid(), "\n"))}, err
		}})

	// Whatever a run changed shows once it is over, also when it failed, and also when it was over before the page drew it.
	busy := apply.Pending() || look.Pending() || settle.Pending() || restart.Pending()
	began := max(apply.Began().UnixNano(), look.Began().UnixNano(), settle.Began().UnixNano(), restart.Began().UnixNano())
	seen := state.UseRef(c, began)
	state.UseEffect(c, func() state.Cleanup {
		if !busy && seen.Current != began {
			seen.Current = began
			reload()
		}
		return nil
	}, state.On(busy, began))
	// An update the server's restart cut off is asked about again when that server answers, and on no other one.
	if cut.at != placeOf(server) || server.Reach.Fell != "" {
		cut = severed{}
	}
	state.UseEffect(c, func() state.Cleanup {
		if server.Connected && cut.id != "" {
			apply.Run(cut.order)
		}
		return nil
	}, state.On(server.Connected, server.Join))
	// What another window or a background check does arrives as events.
	events := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(icebath.UpdateNotice), opts icebath.FollowOptions) error {
		return w.FollowUpdates(ctx, &updatev1.WatchRequest{}, emit, emit, opts).Wait()
	})
	event, _ := events.Value()
	state.UseEffect(c, func() state.Cleanup {
		if event.Kind != "" && !event.Progress() {
			reload()
		}
		return nil
	}, state.On(event.Kind, event.Version, event.Update))

	// An update named by the start of its ID opens once the server found it.
	named := link.Load(c, func(ctx context.Context, conn link.Conn) (*updatev1.Receipt, error) {
		if wanted == "" {
			return nil, nil
		}
		found, err := updatev1connect.NewUpdateServiceClient(conn).Receipt(ctx, &updatev1.ReceiptRequest{Id: wanted})
		return found.GetReceipt(), err
	}, wanted)
	found, _ := named.Value()
	state.UseEffect(c, func() state.Cleanup {
		if found != nil {
			want("")
			here.Open(found.GetId(), entitled(found))
		}
		return nil
	}, state.On(found.GetId()))

	s := shared{status: status, history: history, apply: apply, look: look, settle: settle, restart: restart, show: func(tab, item, name string) {
		here.Come()
		if turn(tab); item != "" {
			here.Open(item, name)
		}
	}}
	var missing element.Node
	if named.Err() != nil {
		missing = ui.Status(ui.Failed, link.Sentence(named.Err()))
	}
	return ui.Parts("Updates", state.Bind(at, turn),
		ui.Part{ID: "update", Label: "Update", Content: offer(offerProps{shared: s, event: event, cut: cut.order})},
		ui.Part{ID: "history", Label: "History", Content: past(pastProps{shared: s, missing: missing})},
		ui.Part{ID: "servers", Label: "Servers", Content: fleet(s)},
		ui.Part{ID: "uninstall", Label: "Uninstall", Content: uninstall()},
		settingsform.Part("updates", v))
})

// checking is the setting that has the server look for updates by itself, which StatusResponse.looking reports.
const checking = "updates.check"

// turning is a hook for the switch of [checking].
func turning(c *state.Ctx, done func()) link.Doing[bool, struct{}] {
	return link.Do(c, link.Act[bool]{Name: "Look by itself", Done: func(bool, link.Outcome) { done() }, Call: func(ctx context.Context, conn link.Conn, on bool) (link.Outcome, error) {
		value := "false"
		if on {
			value = "true"
		}
		saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: checking, Value: value, Consented: link.Consented(ctx)})
		return link.Did(saved.GetNote()), err
	}})
}
