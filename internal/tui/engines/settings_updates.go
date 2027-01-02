package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	connect "connectrpc.com/connect/v2"
	icebath "github.com/lotekrelay/icebath-server/v2"
	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type updatesData struct {
	Rev         uint64
	Loaded      bool
	Err         string
	Status      *updatev1.StatusResponse
	Fleet       *updatev1.FleetResponse
	History     []*updatev1.Receipt
	Channels    *updatev1.ChannelsResponse
	Checking    bool
	Busy        string
	Progress    string
	Plan        *updatev1.PlanResponse
	PlanInstall bool
	Question    string
	Receipt     *updatev1.Receipt
	Waiting     bool
	WaitsFor    string
	Said        []string
	SaidErr     bool
}

// updateChoice is the set of options picked for one update.
type updateChoice struct {
	Channel      string
	Branch       string
	Backup       string
	NoRestart    bool
	SwitchBranch bool
	KeepStash    bool
	Force        bool
}

func setUpdateChoiceProto(ch updateChoice, yes bool) *updatev1.Options {
	return &updatev1.Options{
		Channel:      strings.TrimSpace(ch.Channel),
		Branch:       strings.TrimSpace(ch.Branch),
		Backup:       ch.Backup,
		NoRestart:    ch.NoRestart,
		SwitchBranch: ch.SwitchBranch,
		KeepStash:    ch.KeepStash,
		Force:        ch.Force,
		Yes:          yes,
	}
}

// UpdatesPanelProps configures the server update panel.
type UpdatesPanelProps struct {
	Runtime  *rt.Runtime
	Offer    *updatev1.Offer
	Compact  bool
	OnNotice func(string)
}

// UpdatesPanel shows the update offer, release channel, running servers and update history.
var UpdatesPanel = component.New(func(c *state.Ctx, p UpdatesPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(updatesData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	confirm, setConfirm := state.UseState(c, "")
	pendingChannel, setPendingChannel := state.UseState(c, "")
	choice, setChoice := state.UseState(c, updateChoice{})
	showAll, setShowAll := state.UseState(c, false)

	updateData := func(fn func(*updatesData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	claimBusy := func(label string, fn func(*updatesData)) bool {
		ok := false
		updateData(func(d *updatesData) {
			if d.Busy == "" {
				ok = true
				d.Busy = label
				if fn != nil {
					fn(d)
				}
			}
		})
		return ok
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	svcs := p.Runtime.Services()

	reload := func() {
		if svcs == nil || svcs.Update == nil {
			updateData(func(d *updatesData) { d.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var status *updatev1.StatusResponse
			var statusErr error
			var fleet *updatev1.FleetResponse
			var history *updatev1.HistoryResponse
			wg.Go(func() { status, statusErr = svcs.Update.Status(bg, &updatev1.StatusRequest{}) })
			wg.Go(func() { fleet, _ = svcs.Update.Fleet(bg, &updatev1.FleetRequest{}) })
			wg.Go(func() { history, _ = svcs.Update.History(bg, &updatev1.HistoryRequest{}) })
			wg.Wait()
			updateData(func(d *updatesData) {
				d.Loaded = true
				d.Err = ""
				if statusErr != nil {
					d.Err = rt.DescribeError(statusErr).Message
				}
				d.Status = status
				d.Fleet = fleet
				d.History = history.GetReceipts()
			})
		}()
	}
	loadChannels := func() {
		if svcs == nil || svcs.Update == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			if resp, err := svcs.Update.Channels(bg, &updatev1.ChannelsRequest{}); err == nil {
				updateData(func(d *updatesData) { d.Channels = resp })
			}
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload()
		loadChannels()
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		// Updates started elsewhere arrive as events, so their progress and result show here too.
		uf := cli.FollowUpdates(p.Runtime.Ctx(), &updatev1.WatchRequest{}, func(icebath.UpdateNotice) {
			reload()
		}, func(n icebath.UpdateNotice) {
			updateData(func(d *updatesData) { d.Progress = n.Text })
		}, icebath.FollowOptions{})
		return func() { uf.Stop() }
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress, shell.Connected))

	state.UseEffect(c, func() state.Cleanup {
		if p.Offer != nil {
			reload()
		}
		return nil
	}, state.On(p.Offer))

	check := func() {
		if svcs == nil || svcs.Update == nil {
			return
		}
		claimed := false
		updateData(func(d *updatesData) {
			if !d.Checking {
				claimed = true
				d.Checking = true
			}
		})
		if !claimed {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
			defer cancel()
			_, err := svcs.Update.Check(bg, &updatev1.CheckRequest{})
			updateData(func(d *updatesData) { d.Checking = false })
			if err != nil {
				notice(rt.DescribeError(err).Message)
			}
			reload()
		}()
	}

	// call runs one unary update action and shows the lines the server answered with.
	call := func(label string, fn func(context.Context) ([]string, error)) {
		if svcs == nil || svcs.Update == nil || !claimBusy(label, func(d *updatesData) { d.Progress, d.Said = "", nil }) {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 3*time.Minute)
			defer cancel()
			said, err := fn(bg)
			if err != nil {
				said = []string{rt.DescribeError(err).Message}
			}
			updateData(func(d *updatesData) {
				d.Busy = ""
				d.Said = said
				d.SaidErr = err != nil
			})
			reload()
		}()
	}

	openPlan := func(install bool, ch updateChoice, resetChoice bool) {
		if svcs == nil || svcs.Update == nil || !claimBusy("Planning update...", nil) {
			return
		}
		if resetChoice {
			ch = updateChoice{}
			setChoice(ch)
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
			defer cancel()
			resp, err := svcs.Update.Plan(bg, &updatev1.PlanRequest{Options: setUpdateChoiceProto(ch, false)})
			updateData(func(d *updatesData) {
				d.Busy = ""
				d.Plan = resp
				d.PlanInstall = install
			})
			if err != nil {
				notice(rt.DescribeError(err).Message)
			}
		}()
	}

	apply := func(yes bool) {
		if svcs == nil || svcs.Update == nil || !claimBusy("Installing update...", func(d *updatesData) { d.Progress = "" }) {
			return
		}
		reqID := rand.Text()
		reqOpts := setUpdateChoiceProto(choice, yes)
		go func() {
			var question string
			var receipt *updatev1.Receipt
			var err error
			waits := []time.Duration{time.Second, 2 * time.Second, 2 * time.Second, 3 * time.Second, 3 * time.Second, 4 * time.Second}
			for attempt := 0; ; attempt++ {
				curSvcs := p.Runtime.Services()
				if curSvcs == nil || curSvcs.Update == nil {
					err = errors.New("Disconnected from server")
				} else {
					var stream icebath.Stream[updatev1.ApplyResponse]
					stream, err = curSvcs.Update.Apply(p.Runtime.Ctx(), &updatev1.ApplyRequest{
						Options:   reqOpts,
						RequestId: reqID,
					})
					if err == nil {
						for {
							ev, rerr := stream.Receive()
							if rerr != nil {
								if !errors.Is(rerr, io.EOF) {
									err = rerr
								}
								break
							}
							if line := cmp.Or(ev.GetLine(), ev.GetStatus()); line != "" {
								updateData(func(d *updatesData) { d.Progress = line })
							}
							if ev.GetQuestion() != "" {
								question = ev.GetQuestion()
							}
							if ev.GetReceipt() != nil {
								receipt = ev.GetReceipt()
							}
						}
						_ = stream.Close()
					}
				}
				if err == nil || receipt != nil || question != "" || p.Runtime.Ctx().Err() != nil {
					break
				}
				code := connect.CodeOf(err)
				retryable := code == connect.CodeUnavailable || code == connect.CodeUnknown || code == connect.CodeInternal || code == connect.CodeCanceled || code == connect.CodeDeadlineExceeded
				if !retryable || attempt >= len(waits) {
					break
				}
				updateData(func(d *updatesData) { d.Progress = "Server restarting — waiting for update result..." })
				timer := time.NewTimer(waits[attempt])
				select {
				case <-p.Runtime.Ctx().Done():
					timer.Stop()
				case <-timer.C:
				}
			}
			if receipt != nil || question != "" {
				err = nil
			}
			updateData(func(d *updatesData) {
				d.Busy, d.Progress = "", ""
				d.Question = question
				d.Receipt = receipt
			})
			if err != nil {
				notice(rt.DescribeError(err).Message)
			}
			if receipt != nil {
				if curSvcs := p.Runtime.Services(); curSvcs != nil && curSvcs.Update != nil {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
					_, _ = curSvcs.Update.Check(bg, &updatev1.CheckRequest{})
					cancel()
				}
			}
			reload()
		}()
	}

	restartServer := func(how updatev1.ServerRestart) {
		call("Requesting restart...", func(bg context.Context) ([]string, error) {
			resp, err := svcs.Update.RestartServer(bg, &updatev1.RestartServerRequest{How: how, RequestId: rand.Text()})
			if err != nil {
				return nil, err
			}
			updateData(func(d *updatesData) { d.Waiting, d.WaitsFor = resp.GetWaiting(), resp.GetWaitsFor() })
			return []string{resp.GetSaid()}, nil
		})
	}

	setChannel := func(name string) {
		call("Changing channel...", func(bg context.Context) ([]string, error) {
			resp, err := svcs.Update.Channel(bg, &updatev1.ChannelRequest{Name: name})
			if err != nil {
				return nil, err
			}
			loadChannels()
			_, _ = svcs.Update.Check(bg, &updatev1.CheckRequest{})
			return []string{resp.GetSaid()}, nil
		})
	}

	openReceipt := func(id string) {
		if svcs == nil || svcs.Update == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Update.Receipt(bg, &updatev1.ReceiptRequest{Id: id})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			updateData(func(d *updatesData) { d.Receipt = resp.GetReceipt() })
		}()
	}

	// Every block keeps its slot, nil when hidden, so focus and scroll stay put as blocks come and go.
	var head element.Node
	if !p.Compact {
		head = kit.SectionHead(t, "Updates", "Server releases and binary upgrades",
			kit.SecondaryBtn("upd-check", "Check now", style.ToneAuto, check),
		)
	}
	var errRow, busyRow, saidBar, unfinishedBar, serverCard, historyCard, historyMore, dialog element.Node
	if data.Err != "" {
		errRow = kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		)
	}
	st := data.Status
	if data.Busy != "" {
		busyRow = kit.LoadingRow(t, cmp.Or(data.Progress, data.Busy))
	} else if data.Checking {
		busyRow = kit.LoadingRow(t, "Checking for updates...")
	} else if st.GetGoing() != "" {
		busyRow = kit.LoadingRow(t, cmp.Or(data.Progress, st.GetGoing()))
	}
	if len(data.Said) > 0 {
		tone, fg := style.Primary, t.FG
		if data.SaidErr {
			tone, fg = style.Danger, t.Danger
		}
		saidBar = kit.TintBar(t, tone, 2,
			component.Text(strings.Join(data.Said, "\n"), style.Style{FG: fg, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.SecondaryBtn("upd-said-dismiss", "Dismiss", style.ToneAuto, func() {
				updateData(func(d *updatesData) { d.Said = nil })
			}),
		)
	}

	unfinished := updateUnfinished(st)
	if len(unfinished) > 0 {
		unfinishedBar = kit.TintBar(t, style.Warning, 2,
			component.Text(strings.Join(unfinished, "\n"), style.Style{FG: t.Warning, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.PrimaryBtn("upd-settle", "Finish update", style.Warning, func() { setConfirm("settle") }),
		)
	}

	// Offer, current build and channel
	off := st.GetOffer()
	if off == nil {
		off = p.Offer
	}
	var offerRow element.Node
	switch {
	case off.GetFailure() != "":
		offerRow = kit.StatusRow(t.Warning, t.FG, "Update check failed: "+off.GetFailure())
	case off.GetNewer() || off.GetMoves():
		title := "Update available"
		if off.GetBack() {
			title = "Downgrade available"
		}
		var metaParts []string
		ver := strings.TrimSpace(off.GetVersion())
		if ver != "" {
			metaParts = append(metaParts, ver)
		}
		tag := strings.TrimSpace(off.GetTag())
		if tag != "" && !strings.EqualFold(strings.TrimPrefix(tag, "v"), strings.TrimPrefix(ver, "v")) {
			metaParts = append(metaParts, tag)
		}
		if off.GetBack() {
			metaParts = append(metaParts, "Downgrade")
		}
		if off.GetChecked() != nil {
			metaParts = append(metaParts, "Checked "+off.GetChecked().AsTime().Local().Format("Jan 2 15:04"))
		}
		meta := strings.Join(metaParts, " · ")
		var descParts []string
		if said := strings.TrimSpace(off.GetSaid()); said != "" && !setUpdateRedundantSaid(said, ver) {
			descParts = append(descParts, said)
		}
		if off.GetWaits() != "" {
			descParts = append(descParts, "Waiting: "+off.GetWaits())
		}
		if off.GetUpdating() != "" {
			descParts = append(descParts, off.GetUpdating())
		}
		if off.GetPage() != "" {
			descParts = append(descParts, off.GetPage())
		}
		offerRow = kit.ListRow(t, title, meta, strings.Join(descParts, " · "),
			kit.PrimaryBtn("upd-apply", "Install update", style.Primary, func() { openPlan(true, updateChoice{}, true) }),
		)
	case off != nil:
		msg := "icebath-server is up to date."
		if off.GetChecked() != nil {
			msg += " Last checked " + off.GetChecked().AsTime().Local().Format("Jan 2 15:04") + "."
		}
		offerRow = kit.StatusRow(t.Success, t.FG, msg)
	case data.Loaded:
		offerRow = kit.StatusRow(t.FGDisabled, t.FG, "No update check yet")
	default:
		offerRow = kit.LoadingRow(t, "Checking for updates...")
	}
	cardRows := []element.Node{offerRow}
	if off != nil && !off.GetNewer() && !off.GetMoves() {
		if off.GetWaits() != "" {
			cardRows = append(cardRows, kit.StatusRow(t.Warning, t.FG, "Waiting: "+off.GetWaits()))
		}
		if off.GetUpdating() != "" {
			cardRows = append(cardRows, kit.StatusRow(t.FGSecondary, t.FG, off.GetUpdating()))
		}
	}
	if st != nil {
		in := st.GetInstall()
		buildMeta := st.GetBuild().GetShown()
		if by := cmp.Or(in.GetSteward(), in.GetMethod()); by != "" {
			buildMeta += " · " + by
		}
		if st.GetLooking() {
			buildMeta += " · Auto-check on"
		}
		var buildDescParts []string
		if primary := cmp.Or(st.GetRefusal(), st.GetBuild().GetLine()); primary != "" {
			buildDescParts = append(buildDescParts, primary)
		}
		if st.GetChecked() != "" {
			buildDescParts = append(buildDescParts, st.GetChecked())
		}
		cardRows = append(cardRows, kit.ListRow(t, "Current build", buildMeta, strings.Join(buildDescParts, "\n"),
			kit.SecondaryBtn("upd-plan", "Preview update", style.ToneAuto, func() { openPlan(false, updateChoice{}, true) }),
		))
		if !st.GetKeyed() {
			cardRows = append(cardRows, kit.StatusRow(t.Warning, t.FG, "This build has no embedded release signing key."))
		}
	}
	if chs := data.Channels.GetChannels(); len(chs) > 0 {
		current, about := st.GetChannel(), ""
		opts := make([]component.Choice[string], 0, len(chs))
		for _, ch := range chs {
			label := cmp.Or(ch.GetTitle(), ch.GetName())
			if ch.GetCurrent() {
				current, about = ch.GetName(), ch.GetAbout()
				if ch.GetInto() != "" {
					label += " (deprecated → " + ch.GetInto() + ")"
					dep := "This channel is deprecated; switch to " + ch.GetInto() + "."
					about = strings.TrimSpace(dep + " " + about)
				}
			} else if ch.GetInto() != "" {
				continue
			}
			opts = append(opts, component.Choice[string]{
				Item:  component.Item{Label: label, Description: ch.GetAbout()},
				Value: ch.GetName(),
			})
		}
		cardRows = append(cardRows, kit.SettingRow(t, "Release channel", "", about, kit.MarkTall(component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "upd-channel", Width: style.Cells(26), Disabled: data.Busy != ""},
				Value: state.Bind(current, func(next string) {
					if next != "" && next != current {
						setPendingChannel(next)
					}
				}),
			},
			Choices: component.Choices[string]{Options: opts},
		})), false))
		if prob := strings.TrimSpace(data.Channels.GetProblem()); prob != "" {
			cardRows = append(cardRows, kit.StatusRow(t.Warning, t.Warning, prob))
		}
	}
	offerTitle := ""
	var offerAct element.Node
	if p.Compact {
		offerTitle = "Updates"
		offerAct = kit.SecondaryBtn("upd-check", "Check now", style.ToneAuto, check)
	}
	offerCard := kit.GroupCard(t, offerTitle, "", offerAct, cardRows...)

	// Running servers
	stale := st.GetStale()
	var srvRows []element.Node
	for _, m := range data.Fleet.GetMembers() {
		dot, stateTxt := t.Success, "current build"
		switch m.GetState() {
		case "stale":
			dot, stateTxt = t.Warning, "older build"
		case "external":
			dot, stateTxt = t.FGDisabled, "other installation"
		}
		title := "Server"
		if m.GetPurpose() == "embedded" {
			title = "Embedded server"
		}
		meta := []string{fmt.Sprintf("pid %d", m.GetPid())}
		if m.GetProfile() != "" {
			meta = append(meta, "@"+m.GetProfile())
		}
		meta = append(meta, stateTxt)
		if m.GetSupervisor() != "" {
			meta = append(meta, m.GetSupervisor())
		}
		desc := m.GetBuild().GetShown()
		if m.GetSince() != nil {
			desc += " · since " + m.GetSince().AsTime().Local().Format("Jan 2 15:04")
		}
		var acts []element.Node
		if m.GetSelf() {
			title += " (connected)"
			restartOpts := []kit.SplitOption{
				{ID: "idle", Label: "Restart when idle", Run: func() { setConfirm("restart") }},
				{ID: "now", Label: "Restart now", Run: func() { setConfirm("restart-now") }},
			}
			if data.Waiting {
				restartOpts = append(restartOpts, kit.SplitOption{
					ID:    "cancel",
					Label: "Cancel restart",
					Run:   func() { restartServer(updatev1.ServerRestart_SERVER_RESTART_CANCEL) },
				})
			}
			acts = append(acts, kit.SplitButton(kit.SplitButtonProps{
				ID:        "upd-restart",
				Label:     "Restart",
				OnDefault: func() { setConfirm("restart") },
				Options:   restartOpts,
			}))
		}
		srvRows = append(srvRows, kit.DotListRow(t, dot, title, strings.Join(meta, " · "), desc, acts...))
	}
	if data.Waiting {
		waitFor := ""
		if data.WaitsFor != "" {
			waitFor = "waiting for " + data.WaitsFor
		}
		srvRows = append(srvRows, kit.DotListRow(t, t.Warning, "Restart pending", waitFor, "",
			kit.SecondaryBtn("upd-restart-cancel", "Cancel restart", style.ToneAuto, func() {
				restartServer(updatev1.ServerRestart_SERVER_RESTART_CANCEL)
			}),
		))
	}
	if len(srvRows) > 0 {
		srvSub := ""
		if inst := data.Fleet.GetInstalled(); inst != nil {
			srvSub = "Installed: " + inst.GetShown()
		}
		if len(stale) > 0 {
			formatted := make([]string, 0, len(stale))
			for _, line := range stale {
				formatted = append(formatted, setFormatStaleServerLine(line))
			}
			srvRows = append(srvRows, kit.ListRow(t, "Outdated servers", kit.Plural(len(stale), "server", "servers"), strings.Join(formatted, "\n"),
				kit.SecondaryBtn("upd-restart-stale", "Restart outdated", style.Warning, func() { setConfirm("restart-stale") }),
			))
		}
		serverCard = kit.GroupCard(t, "Running servers", srvSub, nil, srvRows...)
	}

	// History
	if data.Loaded {
		var histRows []element.Node
		shown := data.History
		if !showAll && len(shown) > 6 {
			shown = shown[:6]
		}
		for _, r := range shown {
			dot := updateOutcomeDot(t, r.GetOutcome())
			histRows = append(histRows, kit.DotListRow(t, dot, updateReceiptTitle(r), updateReceiptMeta(r), r.GetReason(),
				kit.SecondaryBtn("upd-receipt-"+r.GetId(), "Details", style.ToneAuto, func() { openReceipt(r.GetId()) }),
			))
		}
		if len(histRows) == 0 {
			histRows = append(histRows, component.Text("No updates installed yet", style.Style{FG: t.FGSecondary}))
		}
		historyCard = kit.GroupCard(t, "History", "", nil, histRows...)
		if len(shown) < len(data.History) {
			historyMore = kit.SecondaryBtn("upd-history-all", fmt.Sprintf("Show all %s", kit.Plural(len(data.History), "update", "updates")), style.ToneAuto, func() { setShowAll(true) })
		}
	}

	// Dialogs
	closePlan := func() { updateData(func(d *updatesData) { d.Plan = nil }) }
	closeConfirm := func() { setConfirm("") }
	isCheckout := st.GetInstall().GetCheckout() != "" || st.GetRoute() == "checkout"
	if plan := data.Plan; plan != nil && confirm == "" && pendingChannel == "" {
		installable := plan.GetRefusal() == "" && plan.GetMoves()
		if installable && data.PlanInstall {
			dialog = updateApplyConfirm(t, plan, choice, closePlan, func() {
				closePlan()
				apply(false)
			})
		} else {
			dialog = updatePlanDialog(t, plan, installable, isCheckout, data.Channels.GetChannels(), choice, setChoice,
				func() { openPlan(false, choice, false) },
				closePlan,
				func() { updateData(func(d *updatesData) { d.PlanInstall = true }) },
			)
		}
	}
	if pendingChannel != "" {
		nextCh := pendingChannel
		dialog = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "upd-channel-confirm",
			Title:        "Change release channel?",
			Message:      fmt.Sprintf("Switch update channel to %s and check for updates?", nextCh),
			ConfirmLabel: "Switch channel",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setPendingChannel("") },
			OnConfirm: func() {
				setPendingChannel("")
				setChannel(nextCh)
			},
		})
	}
	if data.Question != "" {
		closeQuestion := func() { updateData(func(d *updatesData) { d.Question = "" }) }
		dialog = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "upd-question",
			Title:        "Continue update?",
			Message:      data.Question,
			ConfirmLabel: "Continue",
			ConfirmTone:  style.Warning,
			OnCancel:     closeQuestion,
			OnConfirm: func() {
				closeQuestion()
				apply(true)
			},
		})
	}
	if data.Receipt != nil {
		dialog = updateReceiptDialog(t, data.Receipt, func() {
			updateData(func(d *updatesData) { d.Receipt = nil })
		})
	}
	switch confirm {
	case "settle":
		dialog = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "upd-settle-confirm",
			Title:        "Finish update?",
			Message:      strings.Join(unfinished, "\n"),
			Detail:       "This may restart servers.",
			ConfirmLabel: "Finish update",
			ConfirmTone:  style.Warning,
			OnCancel:     closeConfirm,
			OnConfirm: func() {
				closeConfirm()
				call("Finishing update...", func(bg context.Context) ([]string, error) {
					resp, err := svcs.Update.Settle(bg, &updatev1.SettleRequest{RequestId: rand.Text()})
					return resp.GetSaid(), err
				})
			},
		})
	case "restart", "restart-now":
		how, msg := updatev1.ServerRestart_SERVER_RESTART_WHEN_IDLE, "The server restarts after running replies and background work finish."
		if confirm == "restart-now" {
			how, msg = updatev1.ServerRestart_SERVER_RESTART_NOW, "The server restarts now. Running replies and background work are stopped."
		}
		dialog = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "upd-restart-confirm",
			Title:        "Restart server?",
			Message:      msg,
			ConfirmLabel: "Restart",
			OnCancel:     closeConfirm,
			OnConfirm: func() {
				closeConfirm()
				restartServer(how)
			},
		})
	case "restart-stale":
		dialog = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "upd-stale-confirm",
			Title:        "Restart outdated servers?",
			Message:      strings.Join(stale, "\n"),
			Detail:       "Servers without a service manager must be restarted manually.",
			ConfirmLabel: "Restart",
			OnCancel:     closeConfirm,
			OnConfirm: func() {
				closeConfirm()
				call("Restarting servers...", func(bg context.Context) ([]string, error) {
					resp, err := svcs.Update.Restart(bg, &updatev1.RestartRequest{RequestId: rand.Text()})
					return resp.GetSaid(), err
				})
			},
		})
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		head, errRow, busyRow, saidBar, unfinishedBar, offerCard, serverCard, historyCard, historyMore, dialog,
	)
})

// updateUnfinished lists what an earlier update left to do.
func updateUnfinished(st *updatev1.StatusResponse) []string {
	var out []string
	if st.GetInterrupted() != "" {
		out = append(out, st.GetInterrupted())
	}
	for _, step := range st.GetOwed() {
		line := "Pending: " + step
		if why := st.GetFailures()[step]; why != "" {
			line += " (" + why + ")"
		}
		out = append(out, line)
	}
	return out
}

func updateOutcomeDot(t style.Theme, outcome string) style.Color {
	switch outcome {
	case "success", "current":
		return t.Success
	case "failed":
		return t.Danger
	case "running":
		return t.Primary
	}
	return t.Warning
}

func updateReceiptTitle(r *updatev1.Receipt) string {
	from, to := r.GetFrom().GetShown(), cmp.Or(r.GetTo().GetShown(), strings.TrimPrefix(r.GetTarget(), "v"))
	if to == "" || to == from {
		return cmp.Or(from, r.GetId())
	}
	return from + " → " + to
}

func updateReceiptMeta(r *updatev1.Receipt) string {
	parts := []string{r.GetOutcome()}
	if r.GetStarted() != nil {
		parts = append(parts, r.GetStarted().AsTime().Local().Format("Jan 2 15:04"))
	}
	if r.GetChannel() != "" {
		parts = append(parts, r.GetChannel())
	}
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

func updateApplyConfirm(t style.Theme, plan *updatev1.PlanResponse, choice updateChoice, onCancel, onConfirm func()) element.Node {
	detail := "Servers restart after running work finishes."
	switch {
	case choice.NoRestart:
		detail = "Servers keep the old build until they restart."
	case choice.Force:
		detail = "Servers restart now. Running replies and background work are stopped."
	}
	title := "Install " + cmp.Or(plan.GetVersion(), "update") + "?"
	tone := style.Primary
	if plan.GetBack() {
		title = "Downgrade to " + cmp.Or(plan.GetVersion(), "older build") + "?"
		detail = "Warning: this downgrades to an older build. " + detail
		tone = style.Warning
	}
	return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
		ID:           "upd-apply-confirm",
		Title:        title,
		Message:      strings.Join(plan.GetSaid(), "\n"),
		Detail:       detail,
		ConfirmLabel: "Install update",
		ConfirmTone:  tone,
		OnCancel:     onCancel,
		OnConfirm:    onConfirm,
	})
}

func updatePlanDialog(
	t style.Theme,
	plan *updatev1.PlanResponse,
	installable bool,
	isCheckout bool,
	channels []*updatev1.Channel,
	choice updateChoice,
	setChoice func(updateChoice),
	onReplan func(),
	onClose func(),
	onInstall func(),
) element.Node {
	body := []element.Node{
		component.Text(cmp.Or(strings.Join(plan.GetSaid(), "\n"), plan.GetRefusal()), style.Style{FG: t.FG, TextWrap: style.WrapWord}),
	}
	if plan.GetBack() {
		body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
			component.Text("Warning: applying this plan downgrades to an older build.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
		))
	}
	if plan.GetWaits() != "" {
		body = append(body, kit.StatusRow(t.Warning, t.FG, "Waiting: "+plan.GetWaits()))
	}
	if plan.GetChecked() != "" {
		body = append(body, kit.StatusRow(t.FGSecondary, t.FGSecondary, "Verification: "+plan.GetChecked()))
	}
	if plan.GetPage() != "" {
		body = append(body, component.Text(plan.GetPage(), style.Style{FG: t.Primary, TextWrap: style.WrapWord}))
	}
	body = append(body, kit.Hairline(t, 1))
	optAdded := false
	addOpt := func(n element.Node) {
		if optAdded {
			body = append(body, kit.Hairline(t, 1))
		}
		optAdded = true
		body = append(body, n)
	}
	if len(channels) > 0 {
		chOpts := []component.Choice[string]{{Item: component.Item{Label: "Current channel"}, Value: ""}}
		for _, ch := range channels {
			if ch.GetInto() != "" && !ch.GetCurrent() {
				continue
			}
			chOpts = append(chOpts, component.Choice[string]{
				Item:  component.Item{Label: cmp.Or(ch.GetTitle(), ch.GetName())},
				Value: ch.GetName(),
			})
		}
		addOpt(kit.SettingRow(t, "Channel override", "", "Preview or install from a different channel once",
			kit.MarkTall(component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "upd-plan-channel", Width: style.Cells(24), Elevation: style.Flat},
					Value: state.Bind(choice.Channel, func(v string) {
						choice.Channel = v
						setChoice(choice)
					}),
				},
				Choices: component.Choices[string]{Options: chOpts},
			})), false))
	}
	if isCheckout {
		addOpt(kit.SettingRow(t, "Branch", "", "Git branch override for source checkout",
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "upd-plan-branch", Width: style.Cells(30), Elevation: style.Flat},
						Value: state.Bind(choice.Branch, func(v string) {
							choice.Branch = v
							setChoice(choice)
						}),
					},
					Placeholder: "Current branch",
				},
			}), false))
		addOpt(kit.SettingRow(t, "Switch branch", "", "Switch checkout to the channel's branch",
			component.Switch(component.ToggleProps{Field: component.Field[bool]{
				Props: component.Props{ID: "upd-plan-switch-branch"},
				Value: state.Bind(choice.SwitchBranch, func(on bool) {
					choice.SwitchBranch = on
					setChoice(choice)
				}),
			}}), false))
		addOpt(kit.SettingRow(t, "Keep git stash", "", "Preserve stash entries created during checkout update",
			component.Switch(component.ToggleProps{Field: component.Field[bool]{
				Props: component.Props{ID: "upd-plan-keep-stash"},
				Value: state.Bind(choice.KeepStash, func(on bool) {
					choice.KeepStash = on
					setChoice(choice)
				}),
			}}), false))
	}
	actions := []element.Node{
		kit.SecondaryBtn("upd-plan-cancel", "Close", style.ToneAuto, onClose),
		kit.SecondaryBtn("upd-plan-refresh", "Re-plan", style.ToneAuto, onReplan),
	}
	if installable {
		addOpt(kit.SettingRow(t, "Backup", "", "", kit.SegmentedBar("upd-backup", []kit.SegmentOption{
			{Label: "Default", Value: ""},
			{Label: "Off", Value: "off"},
			{Label: "Snapshot", Value: "snapshot"},
			{Label: "Full", Value: "full"},
		}, choice.Backup, func(v string) {
			choice.Backup = v
			setChoice(choice)
		}), false))
		addOpt(kit.SettingRow(t, "Restart servers", "", "", component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{ID: "upd-plan-restart"},
			Value: state.Bind(!choice.NoRestart, func(on bool) {
				choice.NoRestart = !on
				setChoice(choice)
			}),
		}}), false))
		addOpt(kit.SettingRow(t, "Stop running work", "", "", component.Switch(component.ToggleProps{Field: component.Field[bool]{
			Props: component.Props{ID: "upd-plan-force"},
			Value: state.Bind(choice.Force, func(on bool) {
				choice.Force = on
				setChoice(choice)
			}),
		}}), false))
		actions = append(actions, kit.PrimaryBtn("upd-plan-install", "Install update", style.Primary, onInstall))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "upd-plan-dialog",
		Title:    "Update preview",
		MaxWidth: 74,
		OnClose:  onClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
}

func updateReceiptDialog(t style.Theme, r *updatev1.Receipt, onClose func()) element.Node {
	facts := []element.Node{
		settingsFactRow(t, "Outcome", r.GetOutcome()),
		settingsFactRow(t, "From", r.GetFrom().GetShown()),
		settingsFactRow(t, "To", cmp.Or(r.GetTo().GetShown(), r.GetTarget())),
		settingsFactRow(t, "Channel", r.GetChannel()),
		settingsFactRow(t, "Started by", r.GetBy()),
		settingsFactRow(t, "Verified", r.GetChecked()),
		settingsFactRow(t, "Backup", cmp.Or(r.GetBackupArchive(), r.GetBackupSnapshot())),
	}
	if r.GetStarted() != nil && r.GetFinished() != nil {
		facts = append(facts, settingsFactRow(t, "Duration", kit.FormatDurationShort(r.GetFinished().AsTime().Sub(r.GetStarted().AsTime()))))
	}
	body := []element.Node{component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, facts...)}
	if r.GetReason() != "" {
		body = append(body, kit.Hairline(t, 1), component.Text(r.GetReason(), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
	}
	group := func(title string, rows []element.Node) {
		if len(rows) == 0 {
			return
		}
		head := component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold})
		body = append(body, kit.Hairline(t, 1), component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, append([]element.Node{head}, rows...)...))
	}
	var steps, todo, procs []element.Node
	for _, s := range r.GetSteps() {
		dot, line := t.Success, s.GetName()
		if !s.GetOk() {
			dot = t.Danger
		}
		if s.GetDetail() != "" {
			line += ": " + s.GetDetail()
		}
		steps = append(steps, kit.StatusRow(dot, t.FG, line))
	}
	for _, f := range slices.Concat(r.GetActions(), r.GetFollowups()) {
		line := strings.TrimSpace(f.GetStep() + ": " + f.GetReason())
		if f.GetRetry() != "" {
			line += " " + f.GetRetry()
		}
		todo = append(todo, kit.StatusRow(t.Warning, t.FG, line))
	}
	for _, prob := range r.GetBackupProblems() {
		todo = append(todo, kit.StatusRow(t.Warning, t.FG, "backup: "+prob))
	}
	for _, pr := range r.GetProcesses() {
		parts := []string{fmt.Sprintf("pid %d", pr.GetPid()), pr.GetPurpose(), pr.GetSupervisor(), cmp.Or(pr.GetOutcome(), pr.GetAnswer())}
		procs = append(procs, kit.StatusRow(t.FGSecondary, t.FG, strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")))
	}
	group("Steps", steps)
	group("Follow-ups", todo)
	group("Processes", procs)
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "upd-receipt-dialog",
		Title:    "Update " + r.GetId(),
		MaxWidth: 76,
		OnClose:  onClose,
		Actions:  []element.Node{kit.SecondaryBtn("upd-receipt-done", "Close", style.ToneAuto, onClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
}

// setUpdateRedundantSaid reports whether an update offer's summary line merely repeats "<app> <ver> is available".
func setUpdateRedundantSaid(said, version string) bool {
	low := strings.ToLower(strings.Trim(strings.TrimSpace(said), "."))
	if low == "" {
		return true
	}
	ver := strings.ToLower(strings.TrimSpace(version))
	if ver != "" && strings.Contains(low, ver) && strings.HasSuffix(low, "is available") {
		return true
	}
	return false
}

// setFormatStaleServerLine formats raw lowercase server lines (e.g. "server 4242 of profile work runs v2.2.0 instead of v2.3.0") cleanly.
func setFormatStaleServerLine(line string) string {
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}
	fields := strings.Fields(line)
	if len(fields) >= 7 && strings.EqualFold(fields[0], "server") && fields[2] == "of" && fields[3] == "profile" && fields[5] == "runs" {
		pid := fields[1]
		prof := fields[4]
		rest := strings.Join(fields[6:], " ")
		return fmt.Sprintf("PID %s (@%s) — running %s", pid, prof, rest)
	}
	return strings.ToUpper(line[:1]) + line[1:]
}
