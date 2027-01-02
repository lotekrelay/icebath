package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	icebath "github.com/lotekrelay/icebath-server/v2"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// botPage is how many messages the bot dialog lists at first and adds with "Load older".
const botPage = 20

type botDialogData struct {
	Rev           uint64
	Loaded        bool
	Sending       bool
	OlderBusy     bool
	Err           string
	DeliveriesErr string
	Bot           *botsv1.BotResponse
	OlderMsgs     []*botsv1.Message
	OlderMore     bool
	Listed        []*botsv1.Message // Messages for the failed filter
	ListedFor     string
	ListedMore    bool
	Deliveries    []*botsv1.Delivery
}

// BotDialogProps configures the message dialog of one bot.
type BotDialogProps struct {
	Runtime    *rt.Runtime
	Handle     string
	OnClose    func()
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// BotDialog renders a bot's messages and unsettled deliveries with send, stop, resend, open chat and new session controls.
var BotDialog = component.New(func(c *state.Ctx, p BotDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(botDialogData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	msgText, setMsgText := state.UseState(c, "")
	filter, setFilter := state.UseState(c, "all")
	openMsg, setOpenMsg := state.UseState(c, "")
	confirmFresh, setConfirmFresh := state.UseState(c, false)

	updateData := func(fn func(*botDialogData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	svcs := p.Runtime.Services()
	bot := data.Bot.GetBot()
	local := bot != nil && bot.GetPeer() == "" && bot.GetLink() == ""

	state.UseEffect(c, func() state.Cleanup {
		updateData(func(d *botDialogData) {
			d.Loaded = false
			d.Err = ""
			d.DeliveriesErr = ""
			d.OlderMsgs = nil
			d.OlderMore = true
			d.Listed = nil
			d.ListedFor = ""
			d.ListedMore = false
			d.Deliveries = nil
		})
		cli := p.Runtime.Client()
		if cli == nil {
			updateData(func(d *botDialogData) {
				d.Loaded = true
				d.Err = "Disconnected from server"
			})
			return nil
		}
		bf := cli.FollowBots(p.Runtime.Ctx(), &botsv1.WatchRequest{Bot: p.Handle, Messages: botPage}, func(resp *botsv1.WatchResponse) {
			updateData(func(d *botDialogData) {
				d.Loaded = true
				d.Err = ""
				if resp.GetBot() != nil {
					d.Bot = resp.GetBot()
					if len(d.OlderMsgs) == 0 {
						d.OlderMore = len(resp.GetBot().GetMessages()) >= botPage
					}
				}
			})
		}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
			if ev.Kind == icebath.FollowEnded && ev.Err != nil {
				updateData(func(d *botDialogData) {
					d.Loaded = true
					d.Err = rt.DescribeError(ev.Err).Message
				})
			}
		}})
		return func() { bf.Stop() }
	}, state.On(p.Runtime, p.Handle, shellSnap.Profile))

	// The watch carries the newest messages. The failed filter is read via Messages, and older pages use Before cursor.
	state.UseEffect(c, func() state.Cleanup {
		if data.Bot == nil || svcs == nil || svcs.Bots == nil {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			if filter == "failed" {
				req := &botsv1.MessagesRequest{
					Bot:      p.Handle,
					Limit:    botPage,
					Statuses: []string{"failed", "refused", "cancelled", "ambiguous"},
				}
				resp, err := svcs.Bots.Messages(bg, req)
				if bg.Err() == nil {
					updateData(func(d *botDialogData) {
						d.ListedFor = "failed"
						d.Err = ""
						if err != nil {
							d.Err = rt.DescribeError(err).Message
						} else {
							d.Listed = resp.GetMessages()
							d.ListedMore = len(resp.GetMessages()) >= botPage
						}
					})
				}
			}
			if local {
				resp, err := svcs.Bots.Deliveries(bg, &botsv1.DeliveriesRequest{Bot: p.Handle})
				if bg.Err() == nil {
					updateData(func(d *botDialogData) {
						if err != nil {
							d.DeliveriesErr = rt.DescribeError(err).Message
						} else {
							d.DeliveriesErr = ""
							d.Deliveries = resp.GetDeliveries()
						}
					})
				}
			}
		}()
		return func() { cancel() }
	}, state.On(data.Bot, filter))

	loadOlder := func(msgs []*botsv1.Message) {
		if data.OlderBusy || svcs == nil || svcs.Bots == nil || len(msgs) == 0 {
			return
		}
		var oldest *timestamppb.Timestamp
		for _, m := range msgs {
			if cAt := m.GetCreated(); cAt != nil {
				if oldest == nil || cAt.AsTime().Before(oldest.AsTime()) {
					oldest = cAt
				}
			}
		}
		if oldest == nil {
			return
		}
		curFilter := filter
		updateData(func(d *botDialogData) { d.OlderBusy = true })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			req := &botsv1.MessagesRequest{Bot: p.Handle, Limit: botPage, Before: oldest}
			if curFilter == "failed" {
				req.Statuses = []string{"failed", "refused", "cancelled", "ambiguous"}
			}
			resp, err := svcs.Bots.Messages(bg, req)
			updateData(func(d *botDialogData) {
				d.OlderBusy = false
				if err != nil {
					d.Err = rt.DescribeError(err).Message
					return
				}
				d.Err = ""
				more := resp.GetMessages()
				if curFilter == "failed" {
					d.Listed = roomsMergeBotMessages(d.Listed, more)
					d.ListedMore = len(more) >= botPage
				} else {
					d.OlderMsgs = roomsMergeBotMessages(d.OlderMsgs, more)
					d.OlderMore = len(more) >= botPage
				}
			})
		}()
	}

	send := func() {
		body := strings.TrimSpace(msgText)
		if body == "" || data.Sending || svcs == nil || svcs.Bots == nil {
			return
		}
		updateData(func(d *botDialogData) { d.Sending = true })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			_, err := svcs.Bots.Send(bg, &botsv1.SendRequest{Bot: p.Handle, Text: body})
			updateData(func(d *botDialogData) {
				d.Sending = false
				d.Err = ""
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				}
			})
			if err == nil {
				setMsgText("")
			}
		}()
	}

	openChat := func() {
		if svcs == nil || svcs.Bots == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Bots.Chat(bg, &botsv1.ChatRequest{Bot: p.Handle})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			if prof := resp.GetProfile(); prof != "" && prof != shellSnap.Profile {
				if err := p.Runtime.SwitchProfile(bg, prof); err != nil {
					notice(rt.DescribeError(err).Message)
					return
				}
				notice("Switched to profile " + prof)
			}
			p.OnClose()
			if p.OnNavigate != nil {
				p.OnNavigate(nav.CanvasRoute(nav.ViewConversations, "chat", "", "", ""))
			}
			p.Runtime.OpenSession(resp.GetSession())
		}()
	}

	startFresh := func() {
		setConfirmFresh(false)
		if svcs == nil || svcs.Bots == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Bots.Fresh(bg, &botsv1.FreshRequest{Bot: p.Handle})
			switch {
			case err != nil:
				notice(rt.DescribeError(err).Message)
			case resp.GetExisted():
				notice("Archived session for @" + p.Handle)
			default:
				notice("@" + p.Handle + " has no session to archive")
			}
		}()
	}

	var body []element.Node
	var subHeader element.Node
	if data.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	if !data.Loaded {
		body = append(body, kit.LoadingRow(t, "Loading messages..."))
	} else if bot != nil {
		subHeader = kit.SegmentedBar("bot-dlg-filter", []kit.SegmentOption{
			{ID: "bot-dlg-all", Label: "All messages", Value: "all"},
			{ID: "bot-dlg-failed", Label: "Undelivered", Value: "failed"},
		}, filter, func(v string) {
			setFilter(v)
		})
		sendLabel := "Send"
		if data.Sending {
			sendLabel = "Sending..."
		}
		body = append(body, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:            "bot-dlg-input",
					Value:         state.Bind(msgText, setMsgText),
					Placeholder:   "Message @" + p.Handle + "...",
					MinRows:       1,
					MaxRows:       4,
					SubmitOnEnter: true,
					AutoFocus:     true,
					InModal:       true,
					OnSubmit:      func(string) { send() },
				}),
			),
			kit.PrimaryBtn("bot-dlg-send", sendLabel, style.Primary, send),
		))

		if data.DeliveriesErr != "" {
			body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text("Could not load teammate deliveries: "+data.DeliveriesErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if len(data.Deliveries) > 0 {
			body = append(body,
				kit.Hairline(t, 1),
				component.Text("Waiting on teammates", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			)
			for idx, d := range data.Deliveries {
				if idx > 0 {
					body = append(body, kit.Hairline(t, 1))
				}
				body = append(body, renderBotDelivery(t, d, func() { setOpenMsg(d.GetId()) }))
			}
		}

		msgs := roomsMergeBotMessages(data.Bot.GetMessages(), data.OlderMsgs)
		listed := true
		hasMore := data.OlderMore
		if filter == "failed" {
			listed = data.ListedFor == "failed"
			msgs = data.Listed
			hasMore = data.ListedMore
		}
		switch {
		case !listed:
			body = append(body, kit.LoadingRow(t, "Loading messages..."))
		case len(msgs) == 0 && filter == "failed":
			body = append(body, kit.EmptyState(t, "No undelivered messages", "Failed, refused, and canceled messages appear here.", nil))
		case len(msgs) == 0:
			body = append(body, kit.EmptyState(t, "No messages yet", "Messages to and from this bot appear here.", nil))
		default:
			body = append(body, kit.Hairline(t, 1))
			for idx, m := range msgs {
				if idx > 0 {
					body = append(body, kit.Hairline(t, 1))
				}
				body = append(body, renderBotMessage(t, m, p.Runtime, notice, func() { setOpenMsg(m.GetId()) }))
			}
			if hasMore && len(msgs) >= botPage {
				lbl := "Load older"
				if data.OlderBusy {
					lbl = "Loading..."
				}
				curMsgs := msgs
				body = append(body, kit.Hairline(t, 1), kit.SecondaryBtn("bot-dlg-older", lbl, style.ToneAuto, func() { loadOlder(curMsgs) }))
			}
		}
	}

	actions := []element.Node{kit.SecondaryBtn("bot-dlg-close", "Close", style.ToneAuto, p.OnClose)}
	if local {
		if bot.GetChat() != nil {
			actions = append(actions, kit.SecondaryBtn("bot-dlg-fresh", "New session", style.ToneAuto, func() { setConfirmFresh(true) }))
		}
		actions = append(actions, kit.SecondaryBtn("bot-dlg-chat", "Open chat", style.Primary, openChat))
	}

	subtitle := strings.TrimSpace(cmp.Or(bot.GetRole(), bot.GetName()))
	if work := strings.TrimSpace(bot.GetStanding().GetWorking()); work != "" {
		subtitle = "Running " + work
	}
	var nested element.Node
	switch {
	case openMsg != "":
		nested = botMessageDialog(botMessageDialogProps{
			Runtime: p.Runtime,
			ID:      openMsg,
			OnClose: func() { setOpenMsg("") },
			OnOpenChat: func(profile, session string) {
				setOpenMsg("")
				p.OnClose()
				if p.OnNavigate != nil {
					p.OnNavigate(nav.CanvasRoute(nav.ViewConversations, "chat", "", "", ""))
				}
				go func() {
					if profile != "" && profile != shellSnap.Profile {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						if err := p.Runtime.SwitchProfile(bg, profile); err != nil {
							notice(rt.DescribeError(err).Message)
							return
						}
						notice("Switched to profile " + profile)
					}
					p.Runtime.OpenSession(session)
				}()
			},
			OnNotice: notice,
		})
	case confirmFresh:
		nested = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "bot-fresh-confirm",
			Title:        "Start a new session for @" + p.Handle + "?",
			Message:      "This archives the bot's current session. Its next message starts a new one.",
			ConfirmLabel: "New session",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmFresh(false) },
			OnConfirm:    startFresh,
		})
	}
	return element.Fragment(
		kit.ModalDialog(t, kit.ModalDialogProps{
			ID:        "bot-dialog",
			Title:     "@" + p.Handle,
			Subtitle:  subtitle,
			SubHeader: subHeader,
			MaxWidth:  92,
			OnClose:   p.OnClose,
			Actions:   actions,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...)),
		nested,
	)
})

type botMessageDialogProps struct {
	Runtime    *rt.Runtime
	ID         string
	OnClose    func()
	OnOpenChat func(profile, session string)
	OnNotice   func(string)
}

type botMessageData struct {
	Message *botsv1.Message
	Err     string
}

// botMessageDialog renders one message in full and waits for its reply while it is unsettled.
var botMessageDialog = component.New(func(c *state.Ctx, p botMessageDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	data, setData := state.UseState(c, botMessageData{})

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Bots == nil {
			setData(botMessageData{Err: "Disconnected from server"})
			return nil
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		go func() {
			var wait int32
			for {
				resp, err := svcs.Bots.Message(ctx, &botsv1.MessageRequest{Id: p.ID, Wait: wait})
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					setData(botMessageData{Err: rt.DescribeError(err).Message})
					return
				}
				setData(botMessageData{Message: resp.GetMessage()})
				if botMessageEnded(resp.GetMessage()) {
					return
				}
				wait = 20
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.ID))

	m := data.Message
	var body []element.Node
	if data.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	} else if m == nil {
		body = append(body, kit.LoadingRow(t, "Loading message..."))
	}
	title := "Message"
	var actions []element.Node
	var footerLeft element.Node
	if m != nil {
		title = botMessageRoute(m)
		block := func(label, txt string, fg style.Color) element.Node {
			if strings.TrimSpace(txt) == "" {
				return nil
			}
			return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text(label, style.Style{FG: t.FGSecondary}),
				component.Text(strings.TrimSpace(txt), style.Style{FG: fg, TextWrap: style.WrapWord}),
			)
		}
		dot, label := botMessageStatus(t, m)
		facts := []string{label}
		if at := m.GetCreated(); at != nil {
			facts = append(facts, "sent "+at.AsTime().Local().Format("Jan 2 15:04"))
		}
		if m.GetStarted() != nil && m.GetEnded() != nil {
			if took := m.GetEnded().AsTime().Sub(m.GetStarted().AsTime()); took >= time.Second {
				facts = append(facts, "took "+kit.FormatDurationShort(took))
			}
		}
		if n := m.GetTries(); n > 1 {
			facts = append(facts, kit.Plural(int(n), "attempt", "attempts"))
		}
		if cat := strings.TrimSpace(m.GetCategory()); cat != "" && cat != "message" {
			facts = append(facts, cat)
		}
		if until := m.GetUntil(); until != nil {
			facts = append(facts, "expires "+roomTime(until))
		}
		body = append(body, kit.StatusRow(dot, t.FGSecondary, strings.Join(facts, " · ")))
		var metaBits []string
		if via := strings.TrimSpace(m.GetVia()); via != "" {
			metaBits = append(metaBits, "via "+via)
		}
		if lnk := strings.TrimSpace(m.GetLink()); lnk != "" {
			metaBits = append(metaBits, "link "+lnk)
		}
		if fan := strings.TrimSpace(m.GetFan()); fan != "" {
			metaBits = append(metaBits, "group "+fan)
		}
		if len(metaBits) > 0 {
			body = append(body, component.Text(strings.Join(metaBits, " · "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		var detailBlocks []element.Node
		if n := block("Message", m.GetText(), t.FG); n != nil {
			detailBlocks = append(detailBlocks, n)
		}
		if n := block("Reply", m.GetReply(), t.FG); n != nil {
			detailBlocks = append(detailBlocks, n)
		}
		if n := block("Reason", cmp.Or(m.GetReasonWords(), m.GetStop()), t.Warning); n != nil {
			detailBlocks = append(detailBlocks, n)
		}
		if n := block("Error", m.GetError(), t.Danger); n != nil && m.GetError() != m.GetReasonWords() {
			detailBlocks = append(detailBlocks, n)
		}
		for _, blk := range detailBlocks {
			body = append(body, kit.Hairline(t, 1), blk)
		}
		if id := strings.TrimSpace(m.GetId()); id != "" {
			shortID := id
			idTip := ""
			if len(shortID) > 12 {
				shortID = shortID[:12] + "…"
				idTip = id
			}
			footerLeft = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Box(component.Props{Tooltip: idTip, FlexShrink: style.Off},
					component.Text("ID "+shortID, style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone}),
				),
				kit.PlainBtn("bot-message-copy-id", "Copy ID", t.FGSecondary, true, func() {
					conCopyNotice(curApp, id, "Copied message ID", p.OnNotice)
				}),
			)
		}
		if sess := strings.TrimSpace(m.GetSession()); sess != "" && p.OnOpenChat != nil {
			prof := strings.TrimSpace(m.GetTarget())
			actions = append(actions, kit.SecondaryBtn("bot-message-open-chat", "Open conversation", style.Primary, func() {
				p.OnOpenChat(prof, sess)
			}))
		}
		if btn := botMessageAction(m, p.Runtime, p.OnNotice, p.OnClose); btn != nil {
			actions = append(actions, btn)
		}
	}
	actions = append([]element.Node{kit.SecondaryBtn("bot-message-done", "Close", style.ToneAuto, p.OnClose)}, actions...)
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "bot-message-dialog",
		Title:      title,
		MaxWidth:   76,
		OnClose:    p.OnClose,
		FooterLeft: footerLeft,
		Actions:    actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

func renderBotMessage(t style.Theme, m *botsv1.Message, r *rt.Runtime, notice func(string), onOpen func()) element.Node {
	dot, label := botMessageStatus(t, m)
	meta := label
	if when := botTimeLabel(m.GetCreated()); when != "" {
		meta += " · " + when
	}
	desc := botPreview(m.GetText())
	if reply := botPreview(m.GetReply()); reply != "" {
		desc += "\n↳ " + reply
	} else if why := botPreview(cmp.Or(m.GetError(), m.GetReasonWords())); why != "" {
		desc += "\n" + why
	}
	var right []element.Node
	if btn := botMessageAction(m, r, notice, nil); btn != nil {
		right = append(right, btn)
	}
	right = append(right, kit.SecondaryBtn("bot-view-"+m.GetId(), "View", style.ToneAuto, onOpen))
	return kit.DotListRow(t, dot, botMessageRoute(m), meta, desc, right...)
}

func renderBotDelivery(t style.Theme, d *botsv1.Delivery, onOpen func()) element.Node {
	dot, label := t.FGSecondary, d.GetState()
	switch d.GetState() {
	case "claimed":
		label = "received"
	case "working":
		dot = t.Primary
	case "waiting_on_you":
		dot, label = t.Warning, "needs your answer"
		if d.GetWaitingOn() == "approval" {
			label = "needs your approval"
		}
	case "failed":
		dot = t.Danger
	}
	if when := botTimeLabel(d.GetSince()); when != "" {
		label += " · " + when
	}
	desc := botPreview(d.GetPreview())
	if why := botPreview(cmp.Or(d.GetError(), d.GetReasonWords())); why != "" {
		desc += "\n" + why
	}
	return kit.DotListRow(t, dot, "@"+cmp.Or(d.GetTargetHandle(), d.GetTarget()), label, desc,
		kit.SecondaryBtn("bot-delivery-"+d.GetId(), "View", style.ToneAuto, onOpen))
}

// roomsBotCanResend reports whether a settled bot message is safe to resend.
// Messages with ambiguous status or unknown_outcome must never be resent.
func roomsBotCanResend(m *botsv1.Message) bool {
	if m == nil || !botMessageEnded(m) {
		return false
	}
	st := m.GetStatus()
	if st != "failed" && st != "refused" && st != "cancelled" {
		return false
	}
	if m.GetReason() == "unknown_outcome" || m.GetFromKind() == "peer" ||
		m.GetCategory() == "answer" || m.GetCategory() == "note" {
		return false
	}
	return true
}

// botMessageAction returns Stop for an unsettled message, Resend for an undelivered one, or nil.
func botMessageAction(m *botsv1.Message, r *rt.Runtime, notice func(string), onSent func()) element.Node {
	if r == nil {
		return nil
	}
	svcs := r.Services()
	if svcs == nil || svcs.Bots == nil {
		return nil
	}
	id := m.GetId()
	run := func(call func(context.Context) error, done string) {
		go func() {
			bg, cancel := context.WithTimeout(r.Ctx(), 15*time.Second)
			defer cancel()
			if err := call(bg); err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			notice(done)
			if onSent != nil {
				onSent()
			}
		}()
	}
	if !botMessageEnded(m) {
		return kit.SecondaryBtn("bot-stop-"+id, "Stop", style.Danger, func() {
			run(func(ctx context.Context) error {
				_, err := svcs.Bots.Stop(ctx, &botsv1.StopRequest{Id: id, RequestId: rand.Text()})
				return err
			}, "Canceled message to @"+m.GetTo())
		})
	}
	if !roomsBotCanResend(m) {
		return nil
	}
	return kit.SecondaryBtn("bot-resend-"+id, "Resend", style.Primary, func() {
		run(func(ctx context.Context) error {
			_, err := svcs.Bots.Resend(ctx, &botsv1.ResendRequest{Id: id, RequestId: rand.Text()})
			return err
		}, "Resent message to @"+m.GetTo())
	})
}

func botMessageEnded(m *botsv1.Message) bool {
	return m.GetStatus() != "queued" && m.GetStatus() != "running"
}

func botMessageRoute(m *botsv1.Message) string {
	from := m.GetFrom()
	switch m.GetFromKind() {
	case "bot", "peer":
		from = "@" + from
	case "person":
		if !strings.Contains(from, "/") {
			from = "You"
		}
	}
	return from + " → @" + m.GetTo()
}

func botMessageStatus(t style.Theme, m *botsv1.Message) (style.Color, string) {
	switch m.GetStatus() {
	case "queued":
		return t.FGSecondary, "queued"
	case "running":
		switch m.GetState() {
		case "waiting_approval":
			return t.Warning, "needs approval"
		case "waiting_clarify":
			return t.Warning, "needs an answer"
		case "paused":
			return t.Warning, "paused"
		}
		return t.Primary, "running"
	case "settled":
		if m.GetSilent() {
			return t.FGSecondary, "no reply"
		}
		return t.Success, "answered"
	case "cancelled":
		return t.FGSecondary, "canceled"
	case "ambiguous":
		return t.Warning, "unknown outcome"
	}
	return t.Danger, m.GetStatus()
}

// botPreview shortens a message to one line for a list row.
func botPreview(s string) string {
	runes := []rune(strings.Join(strings.Fields(s), " "))
	if len(runes) > 110 {
		return string(runes[:109]) + "…"
	}
	return string(runes)
}

func roomsMergeBotMessages(base, extra []*botsv1.Message) []*botsv1.Message {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]bool, len(base)+len(extra))
	out := make([]*botsv1.Message, 0, len(base)+len(extra))
	for _, m := range base {
		if id := m.GetId(); id != "" {
			seen[id] = true
		}
		out = append(out, m)
	}
	for _, m := range extra {
		if id := m.GetId(); id != "" && seen[id] {
			continue
		}
		if id := m.GetId(); id != "" {
			seen[id] = true
		}
		out = append(out, m)
	}
	return out
}

func botTimeLabel(at *timestamppb.Timestamp) string {
	if at == nil {
		return ""
	}
	since := time.Since(at.AsTime())
	switch {
	case since < time.Minute:
		return "just now"
	case since < 24*time.Hour:
		return kit.FormatDurationShort(since.Truncate(time.Minute)) + " ago"
	}
	return at.AsTime().Local().Format("Jan 2 15:04")
}
