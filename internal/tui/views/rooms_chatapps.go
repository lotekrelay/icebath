package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// chatAppDialog names the open Chat apps dialog ("setup", "chats", "move", "install", or "blocked") and its app.
type chatAppDialog struct {
	Kind string
	App  string
}

func findChatAppSetup(setup *setupv1.ChatAppsResponse, name string) *setupv1.ChatApp {
	for _, a := range setup.GetApps() {
		if a.GetName() == name {
			return a
		}
	}
	return nil
}

// chatAppMenu renders the setup, chats, move session and pause actions that apply to an app as one button.
func chatAppMenu(p RoomsViewProps, a *gatewayv1.App, setup *setupv1.ChatApp, open func(chatAppDialog), copyWebhook func(string)) element.Node {
	svcs := p.Runtime.Services()
	if svcs == nil || svcs.Gateway == nil {
		return nil
	}
	name := a.GetName()
	pause := func(paused bool) {
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Gateway.Pause(bg, &gatewayv1.PauseRequest{App: name, Paused: paused, RequestId: rand.Text()})
			if p.OnNotice == nil {
				return
			}
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			} else if resp.GetMessage() != "" {
				p.OnNotice(resp.GetMessage())
			}
		}()
	}

	var opts []kit.SplitOption
	switch {
	case a.GetPaused():
		opts = append(opts, kit.SplitOption{ID: "gw-resume-" + name, Label: "Resume retries", Run: func() { pause(false) }})
	case a.GetState() == gatewayv1.State_STATE_FAILED:
		opts = append(opts, kit.SplitOption{ID: "gw-pause-" + name, Label: "Pause retries", Run: func() { pause(true) }})
	}
	if a.GetState() == gatewayv1.State_STATE_CONNECTED {
		opts = append(opts, kit.SplitOption{ID: "gw-chats-" + name, Label: "Chats", Run: func() { open(chatAppDialog{Kind: "chats", App: name}) }})
	}
	if a.GetState() == gatewayv1.State_STATE_CONNECTED || a.GetState() == gatewayv1.State_STATE_ELSEWHERE {
		opts = append(opts, kit.SplitOption{ID: "gw-move-" + name, Label: "Move session here", Run: func() { open(chatAppDialog{Kind: "move", App: name}) }})
	}
	if setup.GetMaterial() || setup.GetMissing() != "" {
		opts = append(opts, kit.SplitOption{ID: "gw-setup-" + name, Label: "Set up", Run: func() { open(chatAppDialog{Kind: "setup", App: name}) }})
	}
	if wh := strings.TrimSpace(a.GetWebhook()); wh != "" && copyWebhook != nil {
		opts = append(opts, kit.SplitOption{ID: "gw-webhook-" + name, Label: "Copy webhook URL", Run: func() { copyWebhook(wh) }})
	}
	switch len(opts) {
	case 0:
		return nil
	case 1:
		return kit.SecondaryBtn(opts[0].ID, opts[0].Label, style.ToneAuto, opts[0].Run)
	}
	return kit.SplitButton(kit.SplitButtonProps{ID: opts[0].ID, Label: opts[0].Label, OnDefault: opts[0].Run, Options: opts[1:]})
}

// renderChatAppNotices lists the setup problems the server reports for the profile's chat apps.
func renderChatAppNotices(t style.Theme, setup *setupv1.ChatAppsResponse) element.Node {
	var rows []element.Node
	for _, n := range setup.GetNotices() {
		rows = append(rows, kit.StatusRow(t.Warning, t.FGSecondary, n))
	}
	if card := kit.GroupCard(t, "Needs attention", "", nil, rows...); card != nil {
		return card
	}
	return nil
}

// renderChatAppCatalog lists the catalog chat apps that are not installed or are turned off.
func renderChatAppCatalog(t style.Theme, setup *setupv1.ChatAppsResponse, busy string, open func(chatAppDialog)) element.Node {
	var rows []element.Node
	for _, entry := range setup.GetCatalog() {
		cat := entry
		desc := cat.GetSummary()
		var right []element.Node
		if why := strings.TrimSpace(cat.GetBlocked()); why != "" {
			desc = why
			if cat.GetInstall() != "" || cat.GetDocs() != "" || len(cat.GetNeeds()) > 0 || cat.GetDisclosure() != "" {
				right = append(right, kit.SecondaryBtn("gw-blocked-"+cat.GetName(), "Details", style.ToneAuto, func() {
					open(chatAppDialog{Kind: "blocked", App: cat.GetName()})
				}))
			}
		} else {
			lbl := "Install"
			if cat.GetInstalled() {
				lbl = "Turn on"
			}
			if busy == cat.GetName() {
				lbl = "Installing..."
			}
			right = append(right, kit.SecondaryBtn("gw-install-"+cat.GetName(), lbl, style.Primary, func() {
				if busy == "" {
					open(chatAppDialog{Kind: "install", App: cat.GetName()})
				}
			}))
		}
		rows = append(rows, kit.ListRow(t, cat.GetTitle(), cat.GetBadge(), desc, right...))
	}
	if card := kit.GroupCard(t, "Available to install", "", nil, rows...); card != nil {
		return card
	}
	return nil
}

// renderChatAppDialog renders the open Chat apps dialog, or nil when none is open.
func renderChatAppDialog(t style.Theme, curApp *app.App, p RoomsViewProps, open chatAppDialog, data roomsData, updateData func(func(*roomsData)), onClose func()) element.Node {
	setup := findChatAppSetup(data.Setup, open.App)
	title := cmp.Or(setup.GetTitle(), open.App)
	switch open.Kind {
	case "setup":
		if setup == nil {
			return nil
		}
		return chatAppSetupDialog(chatAppSetupProps{Runtime: p.Runtime, App: setup, OnClose: onClose, OnNotice: p.OnNotice})
	case "chats":
		return chatAppChatsDialog(chatAppDialogProps{Runtime: p.Runtime, App: open.App, Title: title, OnClose: onClose, OnNotice: p.OnNotice})
	case "move":
		return chatAppMoveDialog(chatAppDialogProps{Runtime: p.Runtime, App: open.App, Title: title, Home: setup.GetHome(), OnClose: onClose, OnNotice: p.OnNotice})
	case "blocked":
		var entry *setupv1.CatalogApp
		for _, e := range data.Setup.GetCatalog() {
			if e.GetName() == open.App {
				entry = e
			}
		}
		if entry == nil {
			return nil
		}
		var body []element.Node
		if why := strings.TrimSpace(entry.GetBlocked()); why != "" {
			body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text(why, style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			))
		}
		if sum := strings.TrimSpace(entry.GetSummary()); sum != "" {
			body = append(body, component.Text(sum, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		}
		if disc := strings.TrimSpace(entry.GetDisclosure()); disc != "" {
			body = append(body, component.Text(disc, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if needs := entry.GetNeeds(); len(needs) > 0 {
			body = append(body, kit.ListRow(t, "Required credentials", strings.Join(needs, ", "), ""))
		}
		if cmd := strings.TrimSpace(entry.GetInstall()); cmd != "" {
			body = append(body, kit.ListRow(t, "Manual install command", cmd, ""))
		}
		if docs := strings.TrimSpace(entry.GetDocs()); docs != "" {
			body = append(body, kit.ListRow(t, "Documentation", docs, ""))
		}
		actions := []element.Node{kit.SecondaryBtn("gw-blocked-close", "Close", style.ToneAuto, onClose)}
		if cmd := strings.TrimSpace(entry.GetInstall()); cmd != "" {
			actions = append([]element.Node{kit.SecondaryBtn("gw-blocked-copy", "Copy command", style.ToneAuto, func() {
				if p.OnNotice == nil {
					return
				}
				if curApp == nil {
					p.OnNotice("Clipboard unavailable")
				} else if err := curApp.Clipboard().Write(cmd); err != nil {
					p.OnNotice("Copied in-app (terminal has no clipboard access)")
				} else {
					p.OnNotice("Copied " + cmd)
				}
			})}, actions...)
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "gw-blocked-dialog",
			Title:    entry.GetTitle(),
			Subtitle: entry.GetBadge(),
			MaxWidth: 68,
			OnClose:  onClose,
			Actions:  actions,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	case "install":
		var entry *setupv1.CatalogApp
		for _, e := range data.Setup.GetCatalog() {
			if e.GetName() == open.App {
				entry = e
			}
		}
		if entry == nil {
			return nil
		}
		lbl := "Install"
		if entry.GetInstalled() {
			lbl = "Turn on"
		}
		detail := strings.TrimSpace(entry.GetDisclosure())
		if needs := entry.GetNeeds(); len(needs) > 0 {
			detail = strings.TrimSpace(detail + "\n\nCredentials: " + strings.Join(needs, ", "))
		}
		if docs := entry.GetDocs(); docs != "" {
			detail = strings.TrimSpace(detail + "\n\nDocs: " + docs)
		}
		return kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "gw-install-confirm",
			Title:        lbl + " " + entry.GetTitle() + "?",
			Message:      entry.GetSummary(),
			Detail:       detail,
			ConfirmLabel: lbl,
			ConfirmTone:  style.Primary,
			OnCancel:     onClose,
			OnConfirm: func() {
				onClose()
				installChatApp(p, entry.GetName(), updateData)
			},
		})
	}
	return nil
}

func installChatApp(p RoomsViewProps, name string, updateData func(func(*roomsData))) {
	svcs := p.Runtime.Services()
	if svcs == nil || svcs.ChatApps == nil {
		return
	}
	updateData(func(d *roomsData) { d.InstallBusy = name })
	go func() {
		defer updateData(func(d *roomsData) { d.InstallBusy = "" })
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		defer cancel()
		resp, err := svcs.ChatApps.Install(bg, &setupv1.InstallAppRequest{Name: name, RequestId: rand.Text()})
		if p.OnNotice == nil {
			return
		}
		if err != nil {
			p.OnNotice(rt.DescribeError(err).Message)
			return
		}
		p.OnNotice(strings.Join(append([]string{resp.GetSaid()}, resp.GetWarnings()...), " "))
	}()
}

type chatAppDialogProps struct {
	Runtime  *rt.Runtime
	App      string
	Title    string
	Home     string
	OnClose  func()
	OnNotice func(string)
}

type chatAppChats struct {
	Loaded bool
	Err    string
	Chats  []*gatewayv1.Chat
}

// chatAppChatsDialog lists the known chats of an app with mute controls.
var chatAppChatsDialog = component.New(func(c *state.Ctx, p chatAppDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	data, setData := state.UseState(c, chatAppChats{})
	rev, setRev := state.UseState(c, 0)
	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Gateway == nil {
			setData(chatAppChats{Loaded: true, Err: "Disconnected from server"})
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Gateway.Chats(bg, &gatewayv1.ChatsRequest{App: p.App})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setData(chatAppChats{Loaded: true, Err: rt.DescribeError(err).Message})
				return
			}
			setData(chatAppChats{Loaded: true, Chats: resp.GetChats()})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.App, rev))

	mute := func(chat *gatewayv1.Chat, off bool, length time.Duration) {
		if svcs == nil || svcs.Gateway == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Gateway.Mute(bg, &gatewayv1.MuteRequest{App: p.App, Chat: chat.GetAddress(), Off: off, Duration: durationpb.New(length)})
			if p.OnNotice != nil {
				if err != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if resp.GetMessage() != "" {
					p.OnNotice(resp.GetMessage())
				}
			}
			setRev(rev + 1)
		}()
	}

	var body []element.Node
	if data.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	switch {
	case !data.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading chats..."))
	case len(data.Chats) == 0 && data.Err == "":
		body = append(body, kit.EmptyState(t, "No chats yet", "Chats appear here after someone messages the bot.", nil))
	default:
		for i, entry := range data.Chats {
			chat := entry
			if i > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			title := cmp.Or(chat.GetTitle(), chat.GetAddress())
			var meta []string
			switch chat.GetKind() {
			case "dm":
				meta = append(meta, "direct message")
			case "":
			default:
				meta = append(meta, chat.GetKind())
			}
			if chat.GetHome() {
				meta = append(meta, "home chat")
			}
			desc := ""
			if title != chat.GetAddress() {
				desc = chat.GetAddress()
			}
			dot := t.Success
			var right element.Node
			if chat.GetMuted() {
				dot = t.FGDisabled
				label := "muted"
				if until := chat.GetMutedUntil(); until != nil {
					label = "muted until " + until.AsTime().Local().Format("Jan 2 15:04")
				}
				meta = append(meta, label)
				right = kit.SecondaryBtn(fmt.Sprintf("gw-chat-unmute-%d", i), "Unmute", style.ToneAuto, func() { mute(chat, true, 0) })
			} else {
				id := fmt.Sprintf("gw-chat-mute-%d", i)
				right = kit.SplitButton(kit.SplitButtonProps{
					ID:        id,
					Label:     "Mute",
					OnDefault: func() { mute(chat, false, 0) },
					Options: []kit.SplitOption{
						{ID: id + "-1h", Label: "For 1 hour", Run: func() { mute(chat, false, time.Hour) }},
						{ID: id + "-1d", Label: "For 1 day", Run: func() { mute(chat, false, 24*time.Hour) }},
						{ID: id + "-1w", Label: "For 1 week", Run: func() { mute(chat, false, 7*24*time.Hour) }},
					},
				})
			}
			body = append(body, kit.DotListRow(t, dot, title, strings.Join(meta, " · "), desc, right))
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "gw-chats-dialog",
		Title:    p.Title + " chats",
		Subtitle: "Muted chats get no replies. Slash commands still run.",
		MaxWidth: 76,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("gw-chats-refresh", "Refresh", style.ToneAuto, func() { setRev(rev + 1) }),
			kit.SecondaryBtn("gw-chats-done", "Close", style.ToneAuto, p.OnClose),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type chatAppMove struct {
	Rev      uint64
	Loaded   bool
	Busy     bool
	Err      string
	PollErr  string
	Said     string
	Home     string
	Queued   bool
	Sessions []*sessionsv1.Session
}

// chatAppMoveDialog moves a session to an app's home chat and follows the handoff.
var chatAppMoveDialog = component.New(func(c *state.Ctx, p chatAppDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(chatAppMove{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	picked, setPicked := state.UseState(c, p.Runtime.ActiveSessionID())
	moving, setMoving := state.UseState(c, "") // Session whose handoff was started here
	handoff, setHandoff := state.UseState[*gatewayv1.HandoffStateResponse](c, nil)
	svcs := p.Runtime.Services()

	updateMove := func(fn func(*chatAppMove)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Sessions == nil {
			updateMove(func(d *chatAppMove) {
				d.Loaded = true
				d.Err = "Disconnected from server"
			})
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.Sessions.List(bg, &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Picker: true, Limit: 60}})
			if bg.Err() == context.Canceled {
				return
			}
			updateMove(func(d *chatAppMove) {
				d.Loaded = true
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				} else {
					d.Sessions = resp.GetSessions()
				}
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.App))

	session := ""
	for _, s := range data.Sessions {
		if s.GetId() == picked {
			session = picked
		}
	}
	if session == "" && len(data.Sessions) > 0 {
		session = data.Sessions[0].GetId()
	}

	// The handoff has no stream, so its state is polled while the dialog is open.
	state.UseEffect(c, func() state.Cleanup {
		setHandoff(nil)
		updateMove(func(d *chatAppMove) { d.PollErr = "" })
		if session == "" || svcs == nil || svcs.Gateway == nil {
			return nil
		}
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		go func() {
			for {
				resp, err := svcs.Gateway.HandoffState(ctx, &gatewayv1.HandoffStateRequest{Session: session})
				if ctx.Err() != nil {
					return
				}
				if err != nil {
					updateMove(func(d *chatAppMove) { d.PollErr = rt.DescribeError(err).Message })
				} else {
					updateMove(func(d *chatAppMove) { d.PollErr = "" })
					setHandoff(resp)
					if st := resp.GetState(); st != gatewayv1.HandoffStatus_HANDOFF_STATUS_PENDING && st != gatewayv1.HandoffStatus_HANDOFF_STATUS_RUNNING {
						return
					}
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, session, moving, data.Said))

	status := handoff.GetState()
	pending := status == gatewayv1.HandoffStatus_HANDOFF_STATUS_PENDING
	running := status == gatewayv1.HandoffStatus_HANDOFF_STATUS_RUNNING

	move := func() {
		if session == "" || data.Busy || pending || running || svcs == nil || svcs.Gateway == nil {
			return
		}
		updateMove(func(d *chatAppMove) {
			d.Busy = true
			d.Err = ""
			d.Said = ""
			d.Home = ""
			d.Queued = false
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.Gateway.Handoff(bg, &gatewayv1.HandoffRequest{Session: session, App: p.App, RequestId: rand.Text()})
			if err != nil {
				updateMove(func(d *chatAppMove) {
					d.Busy = false
					d.Err = rt.DescribeError(err).Message
				})
				return
			}
			setMoving(session)
			updateMove(func(d *chatAppMove) {
				d.Busy = false
				d.Said = resp.GetMessage()
				d.Home = resp.GetHome()
				d.Queued = resp.GetQueued()
			})
		}()
	}
	cancelMove := func() {
		if svcs == nil || svcs.Gateway == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Gateway.HandoffFail(bg, &gatewayv1.HandoffFailRequest{Session: session, Error: "Canceled"})
			if p.OnNotice == nil {
				return
			}
			switch {
			case err != nil:
				p.OnNotice(rt.DescribeError(err).Message)
			case resp.GetFailed():
				p.OnNotice("Move canceled")
			default:
				p.OnNotice(p.Title + " already took the session")
			}
		}()
	}

	var body []element.Node
	switch {
	case !data.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading sessions..."))
	case len(data.Sessions) == 0 && data.Err == "":
		body = append(body, kit.EmptyState(t, "No sessions yet", "Start a chat first, then move it here.", nil))
	case len(data.Sessions) > 0:
		opts := make([]component.Choice[string], 0, len(data.Sessions))
		for _, s := range data.Sessions {
			opts = append(opts, component.Choice[string]{
				Item:  component.Item{ID: s.GetId(), Label: cmp.Or(botPreview(s.GetTitle()), botPreview(s.GetPreview()), s.GetId()), Description: botTimeLabel(s.GetUpdated())},
				Value: s.GetId(),
			})
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text("Session", style.Style{FG: t.FGSecondary}),
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "gw-move-session", Width: style.Full, Elevation: style.Flat, Disabled: data.Busy || pending || running},
					Value: state.Bind(session, setPicked),
				},
				Choices: component.Choices[string]{Options: opts, Filter: component.Filter{Show: len(opts) > 8, Placeholder: "Search..."}},
			}),
		))
	}
	homeChat := cmp.Or(data.Home, p.Home)
	if homeChat != "" {
		body = append(body, component.Text("Home chat: "+homeChat, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	} else {
		body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, "No home chat set. Send /sethome in a "+p.Title+" chat first."))
	}
	switch {
	case pending:
		target := p.Title
		if handoff.GetApp() != p.App {
			target = handoff.GetApp()
		}
		msg := "Waiting for " + target + "..."
		if data.Queued && data.Home != "" {
			msg = "Queued for " + target + " (" + data.Home + ")..."
		}
		body = append(body, kit.LoadingRow(t, msg))
	case running:
		body = append(body, kit.LoadingRow(t, "Moving session..."))
	case moving == session && moving != "" && status == gatewayv1.HandoffStatus_HANDOFF_STATUS_COMPLETED:
		msg := "Session moved to " + p.Title
		if data.Home != "" {
			msg += " (" + data.Home + ")"
		}
		body = append(body, kit.StatusRow(t.Success, t.FG, msg))
	case moving == session && moving != "" && status == gatewayv1.HandoffStatus_HANDOFF_STATUS_FAILED:
		body = append(body, kit.StatusRow(t.Danger, t.FG, cmp.Or(handoff.GetError(), "The move failed.")))
	}
	if data.Said != "" && moving == session && (pending || running) {
		body = append(body, component.Text(data.Said, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	if errText := cmp.Or(data.Err, data.PollErr); errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}

	actions := []element.Node{kit.SecondaryBtn("gw-move-close", "Close", style.ToneAuto, p.OnClose)}
	if pending {
		actions = append(actions, kit.SecondaryBtn("gw-move-cancel", "Cancel move", style.Danger, cancelMove))
	} else if session != "" && !running {
		lbl := "Move"
		if data.Busy {
			lbl = "Moving..."
		}
		actions = append(actions, kit.PrimaryBtn("gw-move-submit", lbl, style.Primary, move))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "gw-move-dialog",
		Title:    "Move session to " + p.Title,
		Subtitle: "Continues the session in the app's home chat",
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
