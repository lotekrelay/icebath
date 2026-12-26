package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	updatev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/update/v1/updatev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// updateView shows the installation's updates: the version on offer and what an update changes, the update in progress, the channel,
// the history with its receipts, and the servers on an older build.
func updateView() View {
	return View{
		Target: "update", Title: "Updates",
		About: "Check for and install updates with live progress, pick the channel, read past updates, and restart servers on an older build",
		Group: GroupSystem, Words: "upgrade version release channel history receipt downgrade rollback restart fleet",
		Render: func(open Open) m.Node { return updatePage(open) },
	}
}

// The update view's tabs: the update itself, the past updates, the channels, and the installation's servers.
const (
	updateNow      = "update"
	updateHistory  = "history"
	updateChannels = "channels"
	updateServers  = "servers"
)

// updateArgs is what an argument to the update view asks for, with the same words as /update.
type updateArgs struct {
	// tab is the tab to open
	tab string
	// verb is the work to start: check, plan, settle, restart, channel, show or update
	verb string
	// name is the channel to switch to, or the update to show
	name string
	// opts are the options an update with flags takes
	opts *updatev1.Options
}

// updateAsked reads what an argument to the update view asks for: a verb that /update takes, an update ID, or update flags.
func updateAsked(argument string) updateArgs {
	asked := updateArgs{tab: updateNow}
	words := strings.Fields(argument)
	verb := ""
	if len(words) > 0 && !strings.HasPrefix(words[0], "-") {
		verb, words = strings.ToLower(words[0]), words[1:]
	}
	switch verb {
	case "":
	case "check", "plan", "settle", "id":
		asked.verb = verb
	case "channel":
		asked.tab = updateChannels
		if len(words) > 0 {
			asked.verb, asked.name = "channel", words[0]
		}
		return asked
	case "channels":
		asked.tab = updateChannels
		return asked
	case "history":
		asked.tab = updateHistory
		return asked
	case "show":
		asked.tab = updateHistory
		if len(words) > 0 {
			asked.verb, asked.name = "show", words[0]
		}
		return asked
	case "fleet":
		asked.tab = updateServers
		return asked
	case "restart":
		asked.tab, asked.verb = updateServers, "restart"
		return asked
	default:
		asked.tab, asked.verb, asked.name = updateHistory, "show", verb
		return asked
	}
	opts := &updatev1.Options{}
	given := false
	for n := 0; n < len(words); n++ {
		flag, value, valued := strings.Cut(strings.TrimLeft(words[n], "-"), "=")
		switch strings.ToLower(flag) {
		case "yes":
			opts.Yes = true
		case "force":
			opts.Force = true
		case "backup":
			opts.Backup = "full"
		case "no-backup":
			opts.Backup = "off"
		case "no-restart":
			opts.NoRestart = true
		case "switch-branch":
			opts.SwitchBranch = true
		case "keep-stash":
			opts.KeepStash = true
		case "channel", "branch":
			if !valued && n+1 < len(words) {
				n++
				value = words[n]
			}
			if strings.EqualFold(flag, "channel") {
				opts.Channel = value
			} else {
				opts.Branch = value
			}
		default:
			continue
		}
		given = true
	}
	if given && asked.verb == "" {
		asked.verb, asked.opts = "update", opts
	}
	return asked
}

// updateLive is what the update stream told about the update that runs on the server.
type updateLive struct {
	// lines are the update's steps and notices, oldest first, and status says what the update does at this moment
	lines  []string
	status string
	// running says an update runs, version is the version it installs, and id is the update
	running     bool
	version, id string
	// seq counts the notices, so the tabs read their data again after each one
	seq int
}

// updateLinesKept is how many lines of the update in progress the view keeps.
const updateLinesKept = 40

// updateHeard returns live after one more event from the update stream.
func updateHeard(live updateLive, notice icebath.UpdateNotice) updateLive {
	text := kit.OneLine(notice.Text)
	keep := func() {
		if text != "" {
			live.lines = append(slices.Clone(live.lines), text)
			if len(live.lines) > updateLinesKept {
				live.lines = live.lines[len(live.lines)-updateLinesKept:]
			}
		}
	}
	switch notice.Kind {
	case icebath.UpdateStatus:
		live.running, live.status = true, text
		return live
	case icebath.UpdateStep:
		live.running = true
		keep()
		return live
	case icebath.UpdateOffered:
		live.seq++
		return live
	case icebath.UpdateStarted:
		live.running, live.version, live.id, live.status, live.lines = true, notice.Version, notice.Update, "", nil
	case icebath.UpdateDone, icebath.UpdateFailed:
		live.running, live.status = false, ""
	}
	keep()
	live.seq++
	return live
}

// updateOutcome returns the words and the tone for how an update ended.
func updateOutcome(w *lang.Language, outcome string) (string, core.Tone) {
	switch outcome {
	case "running":
		return w.T("running"), core.ToneInfo
	case "success":
		return w.T("updated"), core.ToneGood
	case "partial":
		return w.T("partly done"), core.ToneWarn
	case "failed":
		return w.T("failed"), core.ToneError
	case "refused":
		return w.T("refused"), core.ToneWarn
	case "interrupted":
		return w.T("interrupted"), core.ToneWarn
	case "held":
		return w.T("held back"), core.ToneInfo
	case "current":
		return w.T("already current"), core.ToneInfo
	}
	return outcome, core.ToneInfo
}

// updateBy returns the words for what asked for an update.
func updateBy(w *lang.Language, by string) string {
	switch by {
	case "client":
		return w.T("An icebath client")
	case "slash":
		return w.T("A slash command")
	case "chat":
		return w.T("A chat app")
	case "service":
		return w.T("The automatic update")
	}
	return by
}

// updateRoute returns the words for how an installation updates.
func updateRoute(w *lang.Language, route string) string {
	switch route {
	case "release":
		return w.T("Published releases")
	case "checkout":
		return w.T("A source checkout")
	}
	return route
}

// updateMove returns the versions an update went between, or what it aimed at when it installed nothing.
func updateMove(w *lang.Language, receipt *updatev1.Receipt) string {
	from, to := receipt.GetFrom().GetShown(), receipt.GetTo().GetShown()
	switch {
	case from != "" && to != "" && from != to:
		return w.As("change", "%s to %s", from, to)
	case to != "":
		return to
	case receipt.GetTarget() != "":
		return w.As("change", "%s to %s", cmp.Or(from, w.T("this build")), receipt.GetTarget())
	}
	return cmp.Or(from, receipt.GetId())
}

// updateSaid says how an update ended, for the end of the dialog that applied it.
func updateSaid(w *lang.Language, receipt *updatev1.Receipt) string {
	word, _ := updateOutcome(w, receipt.GetOutcome())
	reason := kit.OneLine(receipt.GetReason())
	version := cmp.Or(receipt.GetTo().GetShown(), receipt.GetTarget())
	switch receipt.GetOutcome() {
	case "success":
		if version != "" {
			return w.T("icebath %s is installed.", version)
		}
		return w.T("icebath is installed.")
	case "partial":
		base := w.T("icebath is installed, with steps left to finish.")
		if version != "" {
			base = w.T("icebath %s is installed, with steps left to finish.", version)
		}
		return strings.TrimSpace(base + " " + reason)
	}
	return cmp.Or(reason, w.Capital(word)+".")
}

// updateBroken reports whether err broke the connection rather than ended the update: the server restarted, the client is still
// reconnecting, or the stream was cut.
func updateBroken(err error) bool {
	if errors.Is(err, core.ErrOffline) || errors.Is(err, icebath.ErrMoved) || errors.Is(err, icebath.ErrCut) {
		return true
	}
	switch core.Code(err) {
	case connect.CodeUnavailable, connect.CodeUnknown, connect.CodeCanceled, connect.CodeDeadlineExceeded, connect.CodeAborted:
		return true
	}
	return false
}

// updateReconnect is how long an update waits for its server to come back before it gives up.
const updateReconnect = 10 * time.Minute

// updateApply applies an update with opts and follows it to its end across the server's restart: when the stream breaks, it opens
// it again with the same request ID until the last event arrives, and tells each line once. It returns the receipt, or the question
// the update asks before it continues.
func updateApply(ctx context.Context, app *core.App, opts *updatev1.Options, tell, status func(string), away func()) (*updatev1.Receipt,
	string, error) {
	id := uuid.NewString()
	told := 0
	var broken time.Time
	for {
		conn, err := app.Conn()
		if err == nil {
			var stream updatev1connect.UpdateServiceApplyClientStream
			stream, err = updatev1connect.NewUpdateServiceClient(conn).Apply(ctx, &updatev1.ApplyRequest{Options: opts, RequestId: id})
			if err == nil {
				n := 0
				for {
					event, failed := stream.Receive()
					if failed != nil {
						err = failed
						break
					}
					broken = time.Time{}
					switch {
					case event.GetReceipt() != nil:
						stream.Close()
						return event.GetReceipt(), "", nil
					case event.GetQuestion() != "":
						stream.Close()
						return nil, event.GetQuestion(), nil
					}
					if n++; n <= told {
						continue
					}
					told = n
					if line := event.GetLine(); line != "" {
						tell(line)
					} else if now := event.GetStatus(); now != "" {
						status(now)
					}
				}
				stream.Close()
			}
		}
		switch {
		case errors.Is(err, io.EOF):
			return nil, "", nil
		case ctx.Err() != nil:
			return nil, "", ctx.Err()
		case !updateBroken(err):
			return nil, "", err
		case broken.IsZero():
			broken = time.Now()
			away()
		case time.Since(broken) > updateReconnect:
			return nil, "", err
		}
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// updateApplyProps give the update dialog its options and what it calls when it ends or closes.
type updateApplyProps struct {
	// opts are the update's options
	opts *updatev1.Options
	// done hears that the update ended, and close closes the dialog
	done  func()
	close func()
}

// The update dialog's states: the update runs, asks a question, ended, or failed.
const (
	updateRunning = iota
	updateAsking
	updateEnded
	updateFailed
)

// updateApplying applies an update and shows its progress live: each step, what the update does at this moment, a question it asks before
// it continues, and how it ended. The update keeps running on the server when the user closes the dialog.
var updateApplying = m.Component(func(c *m.Ctx, p updateApplyProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	lines, setLines := m.UseUpdater(c, []string(nil))
	status, setStatus := m.UseState(c, "")
	state, setState := m.UseState(c, updateRunning)
	said, setSaid := m.UseState(c, "")
	tone, setTone := m.UseState(c, core.ToneGood)
	yes, setYes := m.UseState(c, p.opts.GetYes())
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		opts, ok := proto.Clone(p.opts).(*updatev1.Options)
		if !ok || opts == nil {
			opts = &updatev1.Options{}
		}
		opts.Yes = yes
		const maxLines = 400
		tell := func(line string) {
			parts := strings.Split(strings.TrimRight(line, "\n"), "\n")
			setLines(func(held []string) []string {
				next := make([]string, len(held), len(held)+len(parts))
				copy(next, held)
				for _, part := range parts {
					next = append(next, kit.Clean(part))
				}
				if len(next) > maxLines {
					next = next[len(next)-maxLines:]
				}
				return next
			})
		}
		go func() {
			receipt, question, err := updateApply(ctx, app, opts, tell, func(now string) { setStatus(kit.OneLine(now)) }, func() {
				setStatus(w.T("The server is restarting. Your client will reconnect automatically and continue following the update."))
			})
			if ctx.Err() != nil {
				return
			}
			setStatus("")
			switch {
			case err != nil:
				setSaid(app.Say(err))
				setState(updateFailed)
			case question != "":
				setSaid(kit.OneLine(question))
				setState(updateAsking)
			case receipt == nil:
				setSaid(w.T("The update ended."))
				setTone(core.ToneInfo)
				setState(updateEnded)
			default:
				_, ended := updateOutcome(w, receipt.GetOutcome())
				if receipt.GetOutcome() == "current" || receipt.GetOutcome() == "success" {
					ended = core.ToneGood
				}
				setSaid(updateSaid(w, receipt))
				setTone(ended)
				setState(updateEnded)
			}
			if p.done != nil {
				p.done()
			}
		}()
		return cancel
	}, yes)

	var foot m.Node
	switch state {
	case updateRunning:
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}),
			m.Text(cmp.Or(status, w.T("Updating")), kit.Line().FGColor(th.FGSecondary).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "update-hide", Label: w.T("Close"), Variant: m.ButtonFlat, Compact: true, OnClick: p.close}))
	case updateAsking:
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Text(said, m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "update-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, AutoFocus: true, OnClick: p.close}),
			m.Button(m.ButtonProps{ID: "update-yes", Label: w.T("Go ahead"), Variant: m.ButtonSolid, Role: m.RoleDanger, Compact: true,
				OnClick: func() {
					setLines(func([]string) []string { return nil })
					setSaid("")
					setState(updateRunning)
					setYes(true)
				}}))
	default:
		ink := kit.Tone(th, tone)
		if state == updateFailed {
			ink = th.Error
		}
		foot = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Align(m.AlignCenter)},
			m.Text(said, m.NewStyle().FGColor(ink).WrapMode(m.WrapWord).Flex(1).MinW(0)),
			m.Button(m.ButtonProps{ID: "update-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true, OnClick: p.close}))
	}
	body := []m.Node{
		m.Stream(m.StreamProps{ID: "update-lines", Lines: lines, SoftWrap: true,
			Style: m.NewStyle().WPct(100).H(max(4, min(len(lines)+1, win.H-16)))}),
	}
	if state == updateRunning {
		body = append(body, kit.Quiet(th, w.T("Closing this leaves the update running on the server.")))
	}
	return m.Dialog(m.DialogProps{Open: true, Title: w.T("Updating icebath"), Width: kit.DialogWidth(win.W, 100), OnClose: p.close,
		HideClose: true, Footer: foot}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, body...))
})

// updateFlows are the ways the update view changes the installation, shared by its tabs.
type updateFlows struct {
	// update plans an update with opts, asks the user, and applies it
	update func(opts *updatev1.Options)
	// settle finishes the steps the last update left, and restartOld restarts the servers on an older build
	settle     func(owed []string)
	restartOld func(stale []string)
	// busy says a plan is still being read
	busy bool
}

// updateUse returns the update view's flows. Each tells the user before the server restarts, and done hears that one changed the
// installation.
func updateUse(c *m.Ctx, done func()) updateFlows {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	apply := func(opts *updatev1.Options) {
		nav.Ask(func(close func()) m.Node {
			return updateApplying(updateApplyProps{opts: opts, done: done, close: close})
		})
	}
	update := func(opts *updatev1.Options) {
		run.Do(w.T("Updates"), func(ctx context.Context, conn core.Conn) error {
			plan, err := updatev1connect.NewUpdateServiceClient(conn).Plan(ctx, &updatev1.PlanRequest{Options: opts})
			if err != nil {
				return err
			}
			said := strings.Join(plan.GetSaid(), "\n")
			if page := plan.GetPage(); page != "" {
				said = strings.TrimSpace(said + "\n" + w.T("Release notes: %s", page))
			}
			switch {
			case plan.GetRefusal() != "":
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("icebath cannot update itself here"), Failed: true, Close: close,
						Text: strings.TrimSpace(plan.GetRefusal() + "\n\n" + said)})
				})
			case !plan.GetMoves():
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Nothing to install"), Close: close, Text: strings.TrimSpace(plan.GetWaits() + "\n\n" + said)})
				})
			default:
				title, action := w.T("Update icebath to %s?", plan.GetVersion()), w.T("Update")
				if plan.GetBack() {
					title, action = w.T("Downgrade to icebath %s?", plan.GetVersion()), w.As("version", "Downgrade")
				}
				about := w.T("The server restarts once the new version is installed, and your client will reconnect automatically. Replies and runs in progress finish first unless the update stops them immediately.")
				if opts.GetNoRestart() {
					about = w.T("The new version is installed, and the servers keep running the old build until they restart.")
				}
				if plan.GetBack() {
					about += " " + w.T("Downgrading installs an older build than the one running, and data written by a newer build may not be compatible.")
				}
				if waits := plan.GetWaits(); waits != "" {
					about += " " + kit.OneLine(waits)
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: title, Detail: kit.Clean(said), About: about, Action: action, Danger: plan.GetBack(),
						Close: close, Run: func(context.Context) error {
							apply(opts)
							return nil
						}})
				})
			}
			return nil
		})
	}
	settle := func(owed []string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Finish the update?"), Detail: kit.Clean(strings.Join(owed, "\n")), Action: w.T("Finish"),
				About: w.T("icebath runs the steps the last update left unfinished, and recovers an update that was cut off."), Close: close,
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*updatev1.SettleResponse, error) {
						return updatev1connect.NewUpdateServiceClient(conn).Settle(ctx, &updatev1.SettleRequest{RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Updates"), Key: "update-settle",
						Text: kit.Clean(cmp.Or(strings.Join(answer.GetSaid(), "\n"), w.T("No step was left to finish.")))})
					done()
					return nil
				}})
		})
	}
	restartOld := func(stale []string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Restart the servers on an older build?"), Detail: kit.Clean(strings.Join(stale, "\n")),
				Action: w.T("Restart"), Close: close,
				About: w.T("Each server under a service manager restarts on the installed build once work in progress finishes. The response lists any servers to restart manually. Your client will reconnect automatically when its server restarts."),
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*updatev1.RestartResponse, error) {
						return updatev1connect.NewUpdateServiceClient(conn).Restart(ctx, &updatev1.RestartRequest{RequestId: uuid.NewString()})
					})
					if err != nil {
						return err
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Updates"), Key: "update-restart",
						Text: kit.Clean(cmp.Or(strings.Join(answer.GetSaid(), "\n"), w.T("No server needed a restart.")))})
					done()
					return nil
				}})
		})
	}
	return updateFlows{update: update, settle: settle, restartOld: restartOld, busy: run.Busy}
}

// updatePage draws the update view's tabs, follows the server's update events for all of them, and acts on its argument once.
var updatePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	link := kit.UseLink(c)
	asked := m.UseMemo(c, func() updateArgs { return updateAsked(open.Argument) }, m.OnMount)
	tab, setTab := m.UseState(c, asked.tab)
	pending, setPending := m.UseState(c, asked)
	live, setLive := m.UseUpdater(c, updateLive{})
	restart, setRestart := m.UseState(c, (*updatev1.RestartServerResponse)(nil))
	m.UseEffect(c, func() m.Cleanup {
		client := app.Client()
		if link.Phase != core.Connected || client == nil {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		hear := func(notice icebath.UpdateNotice) {
			if ctx.Err() == nil {
				setLive(func(held updateLive) updateLive { return updateHeard(held, notice) })
			}
		}
		follower := client.FollowUpdates(ctx, &updatev1.WatchRequest{}, hear, hear, icebath.FollowOptions{})
		return func() {
			cancel()
			go follower.Stop()
		}
	}, link.Epoch, link.Phase)

	props := updateTabProps{
		page: kit.PageProps{Title: w.T("Updates"), Close: open.Close, Tab: tab, OnTab: setTab,
			Tabs: []kit.Tab{{ID: updateNow, Title: w.As("noun", "Update")}, {ID: updateHistory, Title: w.T("History")},
				{ID: updateChannels, Title: w.T("Channels")}, {ID: updateServers, Title: w.T("Servers")}}},
		live: live, asked: pending, consume: func() { setPending(updateArgs{tab: tab}) }, setTab: setTab, restart: restart,
		setRestart: setRestart,
	}
	switch tab {
	case updateHistory:
		return updateHistoryTab(props)
	case updateChannels:
		return updateChannelsTab(props)
	case updateServers:
		return updateServersTab(props)
	}
	return updateMain(props)
})

// updateTabProps give each tab in the update view its frame and the state the tabs share.
type updateTabProps struct {
	// page is the frame the tab draws itself in
	page kit.PageProps
	// live is what the update stream told
	live updateLive
	// asked is the part of the argument still to act on, and consume says a tab acted on it
	asked   updateArgs
	consume func()
	// setTab switches the tab
	setTab func(string)
	// restart is the last answer to restarting this server, and setRestart keeps a new one
	restart    *updatev1.RestartServerResponse
	setRestart func(*updatev1.RestartServerResponse)
}

// updateMain draws the update itself: this installation and its build, the version the last check found, the update in progress,
// what the last update left to finish, and the servers on an older build.
var updateMain = m.Component(func(c *m.Ctx, p updateTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clipboard := m.UseClipboard(c)
	offered := m.UseStore(c, app.Offer)
	status := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*updatev1.StatusResponse, error) {
		return updatev1connect.NewUpdateServiceClient(conn).Status(ctx, &updatev1.StatusRequest{})
	}, nil, p.live.seq)
	flows := updateUse(c, status.Reload)
	st := status.Value
	offer := st.GetOffer()

	check := func() {
		run.Do(w.T("Updates"), func(ctx context.Context, conn core.Conn) error {
			answer, err := updatev1connect.NewUpdateServiceClient(conn).Check(ctx, &updatev1.CheckRequest{})
			if err == nil {
				tone := core.ToneInfo
				switch {
				case answer.GetOffer().GetFailure() != "":
					tone = core.ToneError
				case answer.GetOffer().GetNewer():
					tone = core.ToneGood
				}
				app.Notify(core.Note{Tone: tone, Title: w.T("Updates"), Key: "update-check",
					Text: kit.OneLine(cmp.Or(answer.GetOffer().GetFailure(), answer.GetOffer().GetSaid(), w.T("The check found nothing new.")))})
			}
			return err
		}, status.Reload)
	}
	withOptions := func(given *updatev1.Options) {
		run.Do(w.T("Updates"), func(ctx context.Context, conn core.Conn) error {
			listed, err := updatev1connect.NewUpdateServiceClient(conn).Channels(ctx, &updatev1.ChannelsRequest{})
			if err != nil {
				return err
			}
			channels := []kit.Option{{Value: "", Title: w.T("The channel in use, %s", st.GetChannel())}}
			for _, channel := range listed.GetChannels() {
				channels = append(channels, kit.Option{Value: channel.GetName(), Title: kit.OneLine(cmp.Or(channel.GetTitle(), channel.GetName())),
					About: kit.OneLine(channel.GetAbout())})
			}
			checkout := st.GetRoute() == "checkout" || st.GetInstall().GetCheckout() != ""
			fields := []kit.Field{
				{Key: "channel", Label: w.T("Channel for this update"), Kind: kit.FieldChoice, Options: channels, Value: given.GetChannel()},
				{Key: "backup", Label: w.T("Backup first"), Kind: kit.FieldChoice, Value: given.GetBackup(), Options: []kit.Option{
					{Value: "", Title: w.T("As the backup settings say")}, {Value: "off", Title: w.T("No backup")},
					{Value: "snapshot", Title: w.T("A quick snapshot")}, {Value: "full", Title: w.T("A full backup")}}},
				{Key: "force", Label: w.T("Stop work in progress immediately"), Kind: kit.FieldToggle, Value: strconv.FormatBool(given.GetForce()),
					Help: w.T("Affected processes stop immediately instead of waiting for replies and runs to finish.")},
				{Key: "keep", Label: w.T("Leave the servers running on the old build"), Kind: kit.FieldToggle,
					Value: strconv.FormatBool(given.GetNoRestart())},
			}
			if checkout {
				fields = append(fields,
					kit.Field{Key: "branch", Label: w.T("Branch for this update"), Hint: "main", Value: given.GetBranch(),
						Help: w.T("The source checkout builds this branch instead of the channel's branch.")},
					kit.Field{Key: "switch", Label: w.T("Switch the checkout to the channel's branch"), Kind: kit.FieldToggle,
						Value: strconv.FormatBool(given.GetSwitchBranch())},
					kit.Field{Key: "stash", Label: w.T("Keep the stash entries the update makes"), Kind: kit.FieldToggle,
						Value: strconv.FormatBool(given.GetKeepStash())})
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Form(kit.FormProps{Title: w.T("Update with options"), Action: w.T("Plan the update"), Fields: fields, Close: close,
					About: w.T("These options apply to this update only. The next step shows what the update does before anything changes."),
					Submit: func(_ context.Context, values map[string]string) error {
						flows.update(&updatev1.Options{Channel: values["channel"], Branch: strings.TrimSpace(values["branch"]), Backup: values["backup"],
							Force: values["force"] == "true", NoRestart: values["keep"] == "true", SwitchBranch: values["switch"] == "true",
							KeepStash: values["stash"] == "true", Yes: given.GetYes()})
						return nil
					}})
			})
			return nil
		})
	}
	var owed []string
	owed = append(owed, st.GetOwed()...)
	for step, reason := range st.GetFailures() {
		owed = append(owed, w.T("%s: %s", step, reason))
	}
	slices.Sort(owed[len(st.GetOwed()):])
	if interrupted := st.GetInterrupted(); interrupted != "" {
		owed = append(owed, interrupted)
	}
	m.UseEffect(c, func() m.Cleanup {
		switch p.asked.verb {
		case "check":
			p.consume()
			check()
		case "plan":
			p.consume()
			flows.update(&updatev1.Options{})
		case "update":
			if !status.Ready {
				return nil
			}
			given := p.asked.opts
			p.consume()
			withOptions(given)
		case "settle":
			if !status.Ready {
				return nil
			}
			p.consume()
			flows.settle(owed)
		case "id":
			if !status.Ready {
				return nil
			}
			p.consume()
			if id := st.GetInstall().GetId(); id != "" {
				clipboard.Copy(id)
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Installation ID"), Text: w.T("Copied %s.", id), Key: "update-id"})
			} else {
				app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Installation ID"), Text: w.T("No installation ID is set."), Key: "update-id"})
			}
		}
		return nil
	}, p.asked.verb, status.Ready)

	installID := st.GetInstall().GetId()
	refused := off(st.GetRefusal() != "", kit.OneLine(st.GetRefusal()))
	actions := []kit.Action{
		// Where updates are off, the page shows the part that says why, and no main button with its reason.
		{Key: "u", Title: w.T("update"), Main: refused == "", Off: refused, Run: func() { flows.update(&updatev1.Options{}) }},
		{Key: "U", Title: w.T("update with options"), Off: refused, Run: func() { withOptions(&updatev1.Options{}) }},
		{Key: "t", Title: w.T("check"), Run: check},
		{Key: "o", Title: w.T("release notes"), Off: off(offer.GetPage() == "", w.T("The last check has no release notes.")),
			Run: func() { nav.Link(offer.GetPage()) }},
		{Key: "f", Title: w.T("finish"), Off: off(len(owed) == 0, w.T("The last update left nothing to finish.")), Run: func() { flows.settle(owed) }},
		{Key: "x", Title: w.T("restart old servers"), Off: off(len(st.GetStale()) == 0, w.T("Every server runs the installed build.")),
			Run: func() { flows.restartOld(st.GetStale()) }},
		{Key: "c", Title: w.T("copy install ID"), Quiet: true, Off: off(installID == "", w.T("No installation ID is set.")), Run: func() {
			clipboard.Copy(installID)
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Installation ID"), Text: w.T("Copied %s.", installID), Key: "update-id"})
		}},
		{Key: "R", Title: w.T("refresh"), Run: status.Reload},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("updates") }},
	}
	page := p.page
	page.Actions = actions
	page.Busy = run.Busy || flows.busy || p.live.running || status.Loading && status.Ready
	switch {
	case p.live.running:
		page.Note = w.T("updating to %s", cmp.Or(p.live.version, w.T("a new version")))
	case offer.GetNewer() || offered != "":
		page.Note = w.T("%s is available", cmp.Or(offer.GetVersion(), offered))
	case st.GetRefusal() != "":
		page.Note = w.T("updates are off here")
	case offer.GetFailure() != "":
		page.Note = w.T("the last check failed")
	case offer != nil:
		page.Note = w.T("up to date")
	case status.Ready:
		page.Note = w.T("not checked yet")
	}
	if !status.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: status.Problem == "", Problem: status.Problem}))
	}

	build := st.GetBuild()
	commit := build.GetCommit()
	if build.GetModified() && commit != "" {
		commit = w.T("%s, with changes not committed", commit)
	}
	osArch := strings.Trim(build.GetOs()+"/"+build.GetArch(), "/")
	epoch := ""
	if build.GetEpoch() > 0 {
		epoch = w.Number(build.GetEpoch())
	}
	channel := st.GetChannel()
	if channel != "" {
		switch st.GetFrom() {
		case "record":
			channel = w.T("%s, chosen", channel)
		case "stamp":
			channel = w.T("%s, from the installer", channel)
		case "default":
			channel = w.T("%s, the default", channel)
		}
	}
	keyed := ""
	if st.GetChecked() != "" {
		keyed = w.T("Not in this build")
		if st.GetKeyed() {
			keyed = w.T("In this build")
		}
	}
	built := ""
	if at := kit.At(build.GetTime()); !at.IsZero() {
		built = w.When(at)
	}
	install := st.GetInstall()
	nodes := []m.Node{kit.Heading(th, w.T("icebath %s", cmp.Or(build.GetShown(), build.GetVersion())), "")}

	if p.live.running || len(p.live.lines) > 0 || st.GetGoing() != "" {
		title := w.T("Recent update events")
		var now m.Node
		if p.live.running || st.GetGoing() != "" {
			title = w.T("Update in progress")
			now = m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}),
				m.Text(kit.OneLine(cmp.Or(p.live.status, st.GetGoing(), w.T("Updating"))), m.NewStyle().Flex(1).MinW(0).FGColor(th.FG).WrapMode(m.WrapWord)))
		}
		nodes = append(nodes, kit.Part(th, title, now, kit.Items(th, core.ToneInfo, p.live.lines...)))
	}
	if refusal := st.GetRefusal(); refusal != "" {
		nodes = append(nodes, kit.Part(th, w.T("Why updates are off"), kit.Items(th, core.ToneWarn, refusal)))
	}
	// The page's sheets share one name column, so their values start in one place.
	var checkFacts, lastFacts []kit.Fact
	checkTitle := w.T("Latest check")
	var said, back m.Node
	switch {
	case offer != nil:
		if offer.GetNewer() {
			checkTitle = w.T("A newer version is available")
		}
		ahead := ""
		if offer.GetAhead() > 0 {
			ahead = w.Number(offer.GetAhead())
		}
		version := offer.GetVersion()
		if tag := offer.GetTag(); tag != "" && tag != version {
			version = strings.TrimSpace(version + " " + tag)
		}
		if offer.GetBack() {
			back = kit.Items(th, core.ToneWarn, w.T("This version is older than the one running, so updating to it will downgrade icebath."))
		}
		said = kit.Quiet(th, offer.GetSaid())
		checkFacts = []kit.Fact{
			{Name: w.T("Version"), Value: version},
			{Name: w.T("Channel"), Value: offer.GetChannel()},
			{Name: w.T("Published"), Value: kit.Since(w, kit.At(offer.GetPublished()))},
			{Name: w.T("Commits ahead"), Value: ahead},
			{Name: w.T("Commit"), Value: offer.GetCommit(), Code: true},
			{Name: w.T("Checked"), Value: kit.Since(w, kit.At(offer.GetChecked()))},
			{Name: w.T("Release notes"), Value: offer.GetPage(), Code: true},
			{Name: w.T("Waits for"), Value: offer.GetWaits(), Tone: core.ToneWarn},
			{Name: w.T("Update with"), Value: offer.GetUpdating(), Code: true},
			{Name: w.T("Check failed"), Value: offer.GetFailure(), Tone: core.ToneError},
		}
	case offered != "":
		checkTitle = w.T("A newer version is available")
		checkFacts = []kit.Fact{{Name: w.T("Version"), Value: offered}}
	default:
		said = kit.Quiet(th, w.T("icebath has not checked for updates yet."))
	}
	last := st.GetLast()
	if last != nil {
		word, tone := updateOutcome(w, last.GetOutcome())
		lastFacts = []kit.Fact{
			{Name: w.T("Outcome"), Value: w.Capital(word), Tone: tone},
			{Name: w.T("Versions"), Value: updateMove(w, last)},
			{Name: w.T("Started"), Value: kit.Since(w, kit.At(last.GetStarted()))},
			{Name: w.T("Why"), Value: last.GetReason()},
		}
	}
	installFacts := []kit.Fact{
		{Name: w.T("Commit"), Value: commit, Code: true},
		{Name: w.T("Built"), Value: built},
		{Name: w.T("OS / arch"), Value: osArch},
		{Name: w.As("programming language", "Go"), Value: build.GetGo()},
		{Name: w.T("Data format"), Value: epoch},
		{Name: w.T("Channel"), Value: channel},
		{Name: w.T("Updates from"), Value: updateRoute(w, st.GetRoute())},
		{Name: w.T("Installed with"), Value: cmp.Or(install.GetSteward(), install.GetMethod())},
		{Name: w.T("Program"), Value: kit.Tilde(install.GetProgram()), Code: true},
		{Name: w.T("Source checkout"), Value: kit.Tilde(install.GetCheckout()), Code: true},
		{Name: w.T("Installer folder"), Value: kit.Tilde(install.GetTree()), Code: true},
		{Name: w.T("Installation ID"), Value: install.GetId(), Code: true},
		{Name: w.T("Verification"), Value: st.GetChecked()},
		{Name: w.T("Signing key"), Value: keyed},
		{Name: w.T("Looks for updates"), Value: w.OnOff(st.GetLooking())},
	}
	wide := kit.FactsWidth(checkFacts, lastFacts, installFacts)
	var checkSheet m.Node
	if len(checkFacts) > 0 {
		checkSheet = kit.FactsWide(checkFacts, wide)
	}
	nodes = append(nodes, kit.Part(th, checkTitle, said, back, checkSheet), kit.Buttons("update-main", actions[:3]...))
	// A part's buttons are the page's own actions, with the keys the footer shows.
	if len(owed) > 0 {
		finish := actions[4]
		finish.Main = true
		nodes = append(nodes, kit.Part(th, w.T("Left to finish"), kit.Items(th, core.ToneWarn, owed...), kit.Buttons("update-owed", finish)))
	}
	if stale := st.GetStale(); len(stale) > 0 {
		restart := actions[5]
		restart.Main = true
		nodes = append(nodes, kit.Part(th, w.T("Servers on an older build"), kit.Items(th, core.ToneWarn, stale...), kit.Buttons("update-stale", restart)))
	}
	if last != nil {
		nodes = append(nodes, kit.Part(th, w.T("Last update"), kit.FactsWide(lastFacts, wide),
			kit.Buttons("update-last", kit.Action{Title: w.T("show in history"), Run: func() { p.setTab(updateHistory) }})))
	}
	nodes = append(nodes, kit.Part(th, w.T("This installation"), kit.FactsWide(installFacts, wide)))
	return kit.Page(page, kit.Scroll("update-main", nodes...))
})

// updateEntry is one line in a receipt part, with the tone for its mark.
type updateEntry struct {
	// tone colors the mark, and text is the line
	tone core.Tone
	text string
}

// updateEntries draws receipt lines under each other, each with its own mark.
func updateEntries(th m.Theme, key string, entries []updateEntry) m.Node {
	if len(entries) == 0 {
		return nil
	}
	rows := make([]m.Node, 0, len(entries))
	for n, entry := range entries {
		rows = append(rows, m.Row(m.Props{Key: key + strconv.Itoa(n), Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Dot(th, entry.tone), m.Text(kit.Clean(entry.text), m.NewStyle().Flex(1).MinW(0).FGColor(th.FG).WrapMode(m.WrapWord))))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// updateHistoryTab draws the past updates, newest first, each with its receipt: its steps, what it left to finish, the other processes
// it touched, and the backup it took, which the backup view restores.
var updateHistoryTab = m.Component(func(c *m.Ctx, p updateTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clipboard := m.UseClipboard(c)
	history := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*updatev1.HistoryResponse, error) {
		return updatev1connect.NewUpdateServiceClient(conn).History(ctx, &updatev1.HistoryRequest{})
	}, nil, p.live.seq)
	wanted := ""
	if p.asked.verb == "show" {
		wanted = p.asked.name
	}
	found := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*updatev1.Receipt, error) {
		if wanted == "" {
			return nil, nil
		}
		answer, err := updatev1connect.NewUpdateServiceClient(conn).Receipt(ctx, &updatev1.ReceiptRequest{Id: wanted})
		return answer.GetReceipt(), err
	}, nil, wanted)
	flows := updateUse(c, history.Reload)
	receipts := history.Value.GetReceipts()
	if receipt := found.Value; receipt != nil && !slices.ContainsFunc(receipts, func(known *updatev1.Receipt) bool { return known.GetId() == receipt.GetId() }) {
		receipts = append([]*updatev1.Receipt{receipt}, receipts...)
	}
	page := p.page
	page.Busy = flows.busy || history.Loading && history.Ready || found.Loading && wanted != ""
	page.Note = cmp.Or(found.Problem, w.N(len(receipts), "%d update", "%d updates", len(receipts)))
	page.Actions = []kit.Action{{Key: "R", Title: w.T("refresh"), Run: history.Reload}}
	return m.Box(m.Props{Key: found.Value.GetId(), Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*updatev1.Receipt]{
		Page: page, ID: "update-history", Items: receipts, Choose: found.Value.GetId(), Wide: true,
		Empty: kit.EmptyProps{Loading: !history.Ready && history.Problem == "", Problem: history.Problem, Title: w.T("No updates yet"),
			About: w.T("Each update leaves a receipt here: its steps, the backup it took, and what it left to finish.")},
		Row: func(receipt *updatev1.Receipt) kit.Row {
			word, tone := updateOutcome(w, receipt.GetOutcome())
			started := kit.At(receipt.GetStarted())
			return kit.Row{Key: receipt.GetId(), Title: updateMove(w, receipt), Note: kit.Since(w, started), Badge: word, Tone: tone,
				Busy: receipt.GetOutcome() == "running", Group: kit.Day(w, started), Find: receipt.GetId() + " " + receipt.GetReason()}
		},
		Detail: func(receipt *updatev1.Receipt) m.Node {
			word, tone := updateOutcome(w, receipt.GetOutcome())
			when := func(at time.Time) string {
				if at.IsZero() {
					return ""
				}
				return w.When(at)
			}
			var steps, left, needs, processes []updateEntry
			for _, step := range receipt.GetSteps() {
				tone := core.ToneGood
				if !step.GetOk() {
					tone = core.ToneError
				}
				steps = append(steps, updateEntry{tone: tone, text: strings.TrimSpace(step.GetName() + ": " + step.GetDetail())})
			}
			for _, followup := range receipt.GetFollowups() {
				text := strings.TrimSpace(followup.GetStep() + ": " + followup.GetReason())
				if retry := followup.GetRetry(); retry != "" {
					text += " " + w.T("Retry with %s.", retry)
				}
				left = append(left, updateEntry{tone: core.ToneWarn, text: text})
			}
			for _, action := range receipt.GetActions() {
				text := strings.TrimSpace(action.GetStep() + ": " + action.GetReason())
				if retry := action.GetRetry(); retry != "" {
					text += " " + w.T("Then run %s.", retry)
				}
				needs = append(needs, updateEntry{tone: core.ToneWarn, text: text})
			}
			for _, process := range receipt.GetProcesses() {
				text := w.T("%s %d", process.GetPurpose(), process.GetPid())
				if profile := process.GetProfile(); profile != "" {
					text += " (" + profile + ")"
				}
				var said []string
				for _, part := range []string{process.GetWant(), process.GetAnswer(), process.GetOutcome()} {
					if part != "" {
						said = append(said, part)
					}
				}
				if len(said) > 0 {
					text += ": " + strings.Join(said, ", ")
				}
				if supervisor := process.GetSupervisor(); supervisor != "" {
					text += ", " + w.T("under %s", supervisor)
				}
				processes = append(processes, updateEntry{tone: core.ToneInfo, text: text})
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, updateMove(w, receipt), receipt.GetReason()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Outcome"), Value: w.Capital(word), Tone: tone},
					{Name: w.As("noun", "Update"), Value: receipt.GetId(), Code: true},
					{Name: w.T("Started"), Value: when(kit.At(receipt.GetStarted()))},
					{Name: w.T("Finished"), Value: when(kit.At(receipt.GetFinished()))},
					{Name: w.T("New version first ran"), Value: when(kit.At(receipt.GetCompleted()))},
					{Name: w.T("Asked by"), Value: updateBy(w, receipt.GetBy())},
					{Name: w.T("Profile"), Value: receipt.GetProfile()},
					{Name: w.T("Channel"), Value: receipt.GetChannel()},
					{Name: w.T("Updates from"), Value: updateRoute(w, receipt.GetRoute())},
					{Name: w.T("Target"), Value: receipt.GetTarget(), Code: true},
					{Name: w.T("Verification"), Value: receipt.GetChecked()},
					{Name: w.T("Snapshot before"), Value: receipt.GetBackupSnapshot(), Code: true},
					{Name: w.T("Backup before"), Value: kit.Tilde(receipt.GetBackupArchive()), Code: true},
				}),
				kit.Part(th, w.T("Backup problems"), kit.Items(th, core.ToneWarn, receipt.GetBackupProblems()...)),
				kit.Part(th, w.T("Steps"), updateEntries(th, "step", steps)),
				kit.Part(th, w.T("Left to finish"), updateEntries(th, "left", left)),
				kit.Part(th, w.T("Needs attention"), updateEntries(th, "needs", needs)),
				kit.Part(th, w.T("Other processes"), updateEntries(th, "process", processes)),
			)
		},
		Actions: func(receipt *updatev1.Receipt) []kit.Action {
			id, snapshot, archive := receipt.GetId(), receipt.GetBackupSnapshot(), receipt.GetBackupArchive()
			var left []string
			for _, followup := range receipt.GetFollowups() {
				left = append(left, strings.TrimSpace(followup.GetStep()+": "+followup.GetReason()))
			}
			return []kit.Action{
				{Key: "o", Title: w.T("restore backup"), Off: off(snapshot == "" && archive == "", w.T("This update has no backup.")), Run: func() {
					if snapshot != "" {
						nav.Open("snapshot", snapshot)
						return
					}
					nav.Open("backup", archive)
				}},
				{Key: "f", Title: w.T("finish"), Off: off(len(left) == 0 || !kit.At(receipt.GetCompleted()).IsZero(),
					w.T("This update left nothing to finish.")), Run: func() { flows.settle(left) }},
				{Key: "c", Title: w.T("copy ID"), Run: func() {
					clipboard.Copy(id)
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Updates"), Text: w.T("Copied update ID to clipboard."), Key: "update-copy"})
				}},
			}
		},
	}))
})

// updateChannelsTab draws the release channels, switches the channel icebath updates from, and installs once from another channel.
var updateChannelsTab = m.Component(func(c *m.Ctx, p updateTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	channels := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*updatev1.ChannelsResponse, error) {
		return updatev1connect.NewUpdateServiceClient(conn).Channels(ctx, &updatev1.ChannelsRequest{})
	}, nil)
	flows := updateUse(c, channels.Reload)
	switchTo := func(name string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Update from the %s channel?", name), Action: w.T("Switch"), Close: close,
				About: w.T("icebath installs what this channel offers, starting with its next update. A channel with an older build asks before downgrading."),
				Run: func(ctx context.Context) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*updatev1.ChannelResponse, error) {
						return updatev1connect.NewUpdateServiceClient(conn).Channel(ctx, &updatev1.ChannelRequest{Name: name})
					})
					if err != nil {
						return err
					}
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Updates"), Key: "update-channel",
						Text: kit.OneLine(cmp.Or(answer.GetSaid(), w.T("icebath updates from the %s channel.", name)))})
					channels.Reload()
					return nil
				}})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if p.asked.verb == "channel" && p.asked.name != "" {
			name := p.asked.name
			p.consume()
			switchTo(name)
		}
		return nil
	}, m.OnMount)
	listed := channels.Value.GetChannels()
	current := ""
	for _, channel := range listed {
		if channel.GetCurrent() {
			current = channel.GetName()
		}
	}
	page := p.page
	page.Busy = flows.busy || channels.Loading && channels.Ready
	page.Note = cmp.Or(kit.OneLine(channels.Value.GetProblem()), current)
	page.Actions = []kit.Action{{Key: "R", Title: w.T("refresh"), Run: channels.Reload}}
	choose := current
	if p.asked.verb == "channel" {
		choose = p.asked.name
	}
	return kit.Browse(kit.BrowseProps[*updatev1.Channel]{
		Page: page, ID: "update-channels", Items: listed, Choose: choose,
		Empty: kit.EmptyProps{Loading: !channels.Ready && channels.Problem == "", Problem: cmp.Or(channels.Problem, channels.Value.GetProblem()),
			Title: w.T("No channels"), About: w.T("The server has no release channels.")},
		Row: func(channel *updatev1.Channel) kit.Row {
			row := kit.Row{Key: channel.GetName(), Title: kit.OneLine(cmp.Or(channel.GetTitle(), channel.GetName())),
				Note: kit.OneLine(channel.GetAbout()), Find: channel.GetName(), Plain: !channel.GetCurrent()}
			switch {
			case channel.GetCurrent():
				row.Badge, row.Tone = w.T("in use"), core.ToneGood
			case channel.GetInto() != "":
				row.Badge, row.Dim = w.T("retired"), true
			}
			return row
		},
		Detail: func(channel *updatev1.Channel) m.Node {
			into := ""
			if channel.GetInto() != "" {
				into = w.T("This channel is retired. Updates from it come from %s.", channel.GetInto())
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(channel.GetTitle(), channel.GetName())), channel.GetAbout()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Channel"), Value: channel.GetName(), Code: true},
					{Name: w.T("Moves to"), Value: channel.GetInto(), Code: true},
				}),
				kit.Quiet(th, into),
			)
		},
		Actions: func(channel *updatev1.Channel) []kit.Action {
			name := channel.GetName()
			return []kit.Action{
				{Key: "enter", Title: w.T("switch"), Main: true, Off: off(channel.GetCurrent(), w.T("icebath already updates from this channel.")),
					Run: func() { switchTo(name) }},
				{Key: "u", Title: w.T("update from it"), Run: func() { flows.update(&updatev1.Options{Channel: name}) }},
			}
		},
	})
})

// updateServersTab draws every live icebath process and the build it runs, restarts the ones on an older build, and restarts this
// server or calls its waiting restart off.
var updateServersTab = m.Component(func(c *m.Ctx, p updateTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clipboard := m.UseClipboard(c)
	mountCtx := viewMountContext(c)
	fleet := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*updatev1.FleetResponse, error) {
		return updatev1connect.NewUpdateServiceClient(conn).Fleet(ctx, &updatev1.FleetRequest{})
	}, nil, p.live.seq)
	flows := updateUse(c, fleet.Reload)
	members := fleet.Value.GetMembers()
	var stale []string
	for _, member := range members {
		if member.GetState() == "stale" {
			stale = append(stale, w.T("%s %d runs %s", member.GetPurpose(), member.GetPid(), member.GetBuild().GetShown()))
		}
	}
	restart := func(how updatev1.ServerRestart) {
		send := func(ctx context.Context) error {
			conn, err := app.Conn()
			if err != nil {
				return err
			}
			answer, err := updatev1connect.NewUpdateServiceClient(conn).RestartServer(ctx, &updatev1.RestartServerRequest{How: how,
				RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			p.setRestart(answer)
			text := kit.OneLine(answer.GetSaid())
			if waits := answer.GetWaitsFor(); answer.GetWaiting() && waits != "" {
				text = strings.TrimSpace(text + " " + w.T("It waits for %s.", kit.OneLine(waits)))
			}
			app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Updates"), Key: "update-restart", Text: text})
			return nil
		}
		if how != updatev1.ServerRestart_SERVER_RESTART_NOW {
			ctx := mountCtx()
			go func() {
				if err := send(ctx); err != nil && ctx.Err() == nil {
					app.Fail(w.T("Updates"), err)
				}
			}()
			return
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Restart this server now?"), Danger: true, Action: w.T("Restart now"), Close: close,
				About: w.T("Replies, runs, and background work in progress stop. Your client will reconnect automatically once the server is back."),
				Run:   send})
		})
	}
	pickRestart := func() {
		waiting := p.restart.GetWaiting()
		options := []kit.Option{
			{Value: "idle", Title: w.T("When the work in progress is done"),
				About: w.T("The server serves as usual until its replies, runs and background work finish.")},
			{Value: "now", Title: w.T("Now, and stop the work in progress")},
			{Value: "cancel", Title: w.T("Cancel the waiting restart"), Off: !waiting},
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Restart this server"), Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					switch value {
					case "now":
						restart(updatev1.ServerRestart_SERVER_RESTART_NOW)
					case "cancel":
						restart(updatev1.ServerRestart_SERVER_RESTART_CANCEL)
					default:
						restart(updatev1.ServerRestart_SERVER_RESTART_WHEN_IDLE)
					}
					return nil
				}})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if p.asked.verb != "restart" || !fleet.Ready {
			return nil
		}
		p.consume()
		flows.restartOld(stale)
		return nil
	}, p.asked.verb, fleet.Ready)

	page := p.page
	page.Busy = flows.busy || fleet.Loading && fleet.Ready
	if installed := fleet.Value.GetInstalled().GetShown(); installed != "" {
		page.Note = w.T("installed %s", installed)
	}
	if p.restart.GetWaiting() {
		page.Note = strings.TrimSpace(page.Note + "  " + w.T("waiting to restart"))
	}
	page.Actions = []kit.Action{{Key: "R", Title: w.T("refresh"), Run: fleet.Reload}}
	state := func(member *updatev1.Member) (string, core.Tone) {
		switch member.GetState() {
		case "current":
			return w.T("current"), core.ToneGood
		case "stale":
			return w.T("older build"), core.ToneWarn
		case "external":
			return w.T("another installation"), core.ToneInfo
		}
		return member.GetState(), core.ToneInfo
	}
	title := func(member *updatev1.Member) string {
		switch member.GetPurpose() {
		case "server":
			return w.T("Server %d", member.GetPid())
		case "embedded":
			return w.T("Embedded server %d", member.GetPid())
		}
		return strings.TrimSpace(member.GetPurpose() + " " + strconv.Itoa(int(member.GetPid())))
	}
	return kit.Browse(kit.BrowseProps[*updatev1.Member]{
		Page: page, ID: "update-servers", Items: members,
		Empty: kit.EmptyProps{Loading: !fleet.Ready && fleet.Problem == "", Problem: fleet.Problem, Title: w.T("No servers"),
			About: w.T("No live icebath process is registered on this computer.")},
		Row: func(member *updatev1.Member) kit.Row {
			word, tone := state(member)
			badge := word
			if member.GetSelf() {
				badge = w.T("this one")
			}
			return kit.Row{Key: strconv.Itoa(int(member.GetPid())), Title: title(member), Tone: tone, Badge: badge,
				Note: strings.TrimSpace(member.GetProfile() + "  " + member.GetBuild().GetShown())}
		},
		Detail: func(member *updatev1.Member) m.Node {
			word, tone := state(member)
			since := ""
			if at := kit.At(member.GetSince()); !at.IsZero() {
				since = w.T("%s, %s", w.When(at), kit.Since(w, at))
			}
			var waiting m.Node
			if member.GetSelf() && p.restart.GetWaiting() {
				waiting = kit.Items(th, core.ToneWarn, strings.TrimSpace(w.T("Waiting to restart.")+" "+kit.OneLine(p.restart.GetWaitsFor())))
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, title(member), kit.Tilde(member.GetProgram())),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: w.Capital(word), Tone: tone},
					{Name: w.T("Profile"), Value: member.GetProfile()},
					{Name: w.As("version", "Build"), Value: member.GetBuild().GetShown()},
					{Name: w.T("Commit"), Value: member.GetBuild().GetCommit(), Code: true},
					{Name: w.T("Running since"), Value: since},
					{Name: w.T("Service manager"), Value: member.GetSupervisor()},
					{Name: w.T("Program"), Value: kit.Tilde(member.GetProgram()), Code: true},
				}),
				waiting,
			)
		},
		Actions: func(member *updatev1.Member) []kit.Action {
			program := member.GetProgram()
			// Every server offers to restart the servers on an older build, and one on an older build does it with enter as well.
			old := kit.Action{Key: "x", Title: w.T("restart old servers"), Off: off(len(stale) == 0, w.T("Every server runs the installed build.")),
				Run: func() { flows.restartOld(stale) }}
			var acts []kit.Action
			switch {
			case member.GetSelf():
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("restart"), Main: true, Run: pickRestart}, old)
			case member.GetState() == "stale":
				old.Key, old.Also, old.Main = "enter", []string{"x"}, true
				acts = append(acts, old)
			default:
				acts = append(acts, old)
			}
			return append(acts, kit.Action{Key: "c", Title: w.T("copy path"), Off: off(program == "", w.T("The program path is not known.")), Run: func() {
				clipboard.Copy(program)
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Updates"), Text: w.T("Copied program path to clipboard."), Key: "update-copy"})
			}})
		},
	})
})
