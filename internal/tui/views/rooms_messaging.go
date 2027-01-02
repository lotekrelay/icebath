package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	connectorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/connector/v1"
	messagingv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/messaging/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const otherChat = "other"

// chatMessageButton opens a dialog that sends a message or reaction to a chat app target.
var chatMessageButton = component.New(func(c *state.Ctx, p RoomsViewProps) element.Node {
	t := state.Use(c, app.Theme)
	open, setOpen := state.UseState(c, false)
	mode, setMode := state.UseState(c, "message")
	loaded, setLoaded := state.UseState(c, false)
	targets, setTargets := state.UseState[*messagingv1.TargetsResponse](c, nil)
	target, setTarget := state.UseState(c, otherChat)
	typed, setTyped := state.UseState(c, "")
	message, setMessage := state.UseState(c, "")
	subject, setSubject := state.UseState(c, "")
	mentions, setMentions := state.UseState(c, "")
	emoji, setEmoji := state.UseState(c, "")
	messageID, setMessageID := state.UseState(c, "")
	remove, setRemove := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)

	svcs := p.Runtime.Services()
	if svcs == nil || svcs.Messaging == nil {
		return nil
	}

	notice := func(msg string) {
		if p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	openDialog := func() {
		setOpen(true)
		setLoaded(false)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.Messaging.Targets(bg, &messagingv1.TargetsRequest{})
			setLoaded(true)
			setTargets(resp)
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			pick := otherChat
			for _, tg := range resp.GetTargets() {
				if pick == otherChat || tg.GetHome() {
					pick = tg.GetTarget()
				}
				if tg.GetHome() {
					break
				}
			}
			setTarget(pick)
		}()
	}

	submit := func() {
		to := target
		if to == otherChat {
			to = strings.TrimSpace(typed)
		}
		if busy {
			return
		}
		switch {
		case to == "":
			notice("Enter a chat.")
			return
		case mode == "message" && strings.TrimSpace(message) == "":
			notice("Enter a message.")
			return
		case mode == "reaction" && strings.TrimSpace(emoji) == "":
			notice("Enter an emoji.")
			return
		}
		setBusy(true)
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
			defer cancel()
			if mode == "reaction" {
				resp, err := svcs.Messaging.React(bg, &messagingv1.ReactRequest{
					Target:    to,
					MessageId: strings.TrimSpace(messageID),
					Emoji:     strings.TrimSpace(emoji),
					Remove:    remove,
					RequestId: rand.Text(),
				})
				if err != nil {
					notice(rt.DescribeError(err).Message)
					return
				}
				verb := "Added reaction to "
				if remove {
					verb = "Removed reaction from "
				}
				notice(verb + "message " + resp.GetMessageId() + " in " + resp.GetTarget())
				return
			}
			req := &messagingv1.SendRequest{
				Target:    to,
				Message:   message,
				Subject:   strings.TrimSpace(subject),
				RequestId: rand.Text(),
			}
			for _, who := range strings.Split(mentions, ",") {
				if who = strings.TrimSpace(who); who != "" {
					req.Mentions = append(req.Mentions, who)
				}
			}
			resp, err := svcs.Messaging.Send(bg, req)
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			setMessage("")
			setMessageID(resp.GetMessageId())
			msg := "Sent to " + resp.GetTarget()
			if resp.GetHome() {
				msg += " (home chat)"
			}
			if resp.GetMirrored() {
				msg += " · mirrored to active sessions"
			}
			notice(strings.Join(append([]string{msg}, resp.GetDropped()...), "\n"))
		}()
	}

	btn := kit.SecondaryBtn("chatapps-message", "Send message", style.ToneAuto, openDialog)
	if !open {
		return btn
	}

	field := func(id, label, placeholder, value string, set func(string)) element.Node {
		return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Width: style.Full, Elevation: style.Flat},
						Value: state.Bind(value, set),
					},
					Placeholder: placeholder,
					OnSubmit:    func(string) { submit() },
				},
			}),
		)
	}

	var body []element.Node
	subHeader := kit.SegmentedBar("chat-msg-mode", []kit.SegmentOption{{Label: "Message", Value: "message"}, {Label: "Reaction", Value: "reaction"}}, mode, setMode)
	if !loaded {
		body = append(body, kit.LoadingRow(t, "Loading chats..."))
	} else {
		var opts []component.Choice[string]
		for _, tg := range targets.GetTargets() {
			parts := []string{cmp.Or(tg.GetPlatformTitle(), tg.GetPlatform()), cmp.Or(tg.GetName(), tg.GetTarget())}
			if tg.GetTopic() != "" {
				parts = append(parts, tg.GetTopic())
			}
			badge := tg.GetKind()
			if tg.GetHome() {
				badge = "home"
			}
			opts = append(opts, component.Choice[string]{
				Item:  component.Item{ID: tg.GetTarget(), Label: strings.Join(parts, " · "), Badge: badge},
				Value: tg.GetTarget(),
			})
		}
		if len(opts) > 0 {
			opts = append(opts, component.Choice[string]{Item: component.Item{ID: otherChat, Label: "Other chat..."}, Value: otherChat})
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Chat", style.Style{FG: t.FGSecondary}),
				component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "chat-msg-target", Width: style.Full},
						Value: state.Bind(target, setTarget),
					},
					Choices: component.Choices[string]{Options: opts, Filter: component.Filter{Show: len(opts) > 10}},
				}),
			))
		}
		if target == otherChat {
			lbl := "Chat address"
			if apps := targets.GetPlatforms(); len(apps) > 0 {
				lbl += " (" + strings.Join(apps, ", ") + ")"
			}
			body = append(body, field("chat-msg-typed", lbl, "telegram:123456 or slack:#general", typed, setTyped))
		}
	}
	if mode == "reaction" {
		body = append(body,
			field("chat-react-emoji", "Emoji", "👍 or thumbsup", emoji, setEmoji),
			field("chat-react-id", "Message ID (optional)", "Latest message in the chat", messageID, setMessageID),
			kit.SettingRow(t, "Remove reaction", "", "", component.Switch(component.ToggleProps{
				Field: component.Field[bool]{
					Props: component.Props{ID: "chat-react-remove"},
					Value: state.Bind(remove, setRemove),
				},
			}), false),
		)
	} else {
		body = append(body,
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Message", style.Style{FG: t.FGSecondary}),
				component.Text("Attach a file by adding a line with MEDIA: followed by its file path.", style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:          "chat-msg-text",
					Value:       state.Bind(message, setMessage),
					Placeholder: "Write a message (Markdown supported)...",
					MinRows:     2,
					MaxRows:     6,
					AutoFocus:   true,
					InModal:     true,
					OnSubmit:    func(string) { submit() },
				}),
			),
			field("chat-msg-subject", "Subject (optional)", "Shown above the message", subject, setSubject),
			field("chat-msg-mentions", "Mentions (optional)", "Usernames, comma-separated", mentions, setMentions),
		)
	}
	lbl := "Send"
	if mode == "reaction" {
		lbl = "React"
	}
	if busy {
		lbl = "Sending..."
	}
	return component.Box(component.Props{FlexShrink: style.Off},
		btn,
		kit.ModalDialog(t, kit.ModalDialogProps{
			ID:        "chat-msg-dialog",
			Title:     "Send to a chat app",
			SubHeader: subHeader,
			MaxWidth:  64,
			OnClose:   func() { setOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("chat-msg-close", "Close", style.ToneAuto, func() { setOpen(false) }),
				kit.PrimaryBtn("chat-msg-submit", lbl, style.Primary, submit),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...)),
	)
})

// connectorPanel renders the relay connector link, its shared bots, and account linking.
var connectorPanel = component.New(func(c *state.Ctx, p RoomsViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	status, setStatus := state.UseState[*connectorv1.StatusResponse](c, nil)
	loadErr, setLoadErr := state.UseState(c, "")
	detail, setDetail := state.UseState[*connectorv1.App](c, nil)
	link, setLink := state.UseState[*connectorv1.RequestLinkResponse](c, nil)
	linkState, setLinkState := state.UseState[*connectorv1.LinkStateResponse](c, nil)
	linkBusy, setLinkBusy := state.UseState(c, "")
	confirmLinkApp, setConfirmLinkApp := state.UseState[*connectorv1.App](c, nil)
	type unlinkTarget struct {
		Platform string
		UserID   string
		Name     string
	}
	confirmUnlink, setConfirmUnlink := state.UseState[*unlinkTarget](c, nil)
	curApp := state.Use(c, app.Current)

	svcs := p.Runtime.Services()
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	load := func() {
		if svcs == nil || svcs.Connector == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.Connector.Status(bg, &connectorv1.StatusRequest{})
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
				return
			}
			setLoadErr("")
			setStatus(resp)
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		setLoadErr("")
		setDetail(nil)
		setLink(nil)
		setLinkState(nil)
		setConfirmLinkApp(nil)
		setConfirmUnlink(nil)
		load()
		return nil
	}, state.On(p.Runtime, shellSnap.Profile, p.NavSeq))

	poll := time.Duration(0)
	if link != nil && (linkState == nil || linkState.GetState() == "pending") {
		poll = 3 * time.Second
	}
	state.UseInterval(c, poll, func() {
		if svcs == nil || svcs.Connector == nil || link == nil {
			return
		}
		code := link.GetCode()
		if code == "" {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Connector.LinkState(bg, &connectorv1.LinkStateRequest{Code: code})
			if err != nil {
				resp = &connectorv1.LinkStateResponse{State: "refused", Reason: rt.DescribeError(err).Message}
			}
			setLinkState(resp)
			if resp.GetState() == "inactive" {
				load()
			}
		}()
	})

	if status == nil {
		if loadErr == "" {
			return nil
		}
		return kit.TintPanel(t, style.Danger, 2, 1,
			component.Row(component.Props{Width: style.Full, AlignItems: style.Center, Gap: 1},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0},
					component.Text("Relay connector unavailable", style.Style{FG: t.Danger, Attrs: style.Bold}),
					component.Text(loadErr, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				),
				kit.SecondaryBtn("connector-retry", "Retry", style.ToneAuto, load),
			),
		)
	}

	var right []element.Node
	if p.OnNavigate != nil {
		right = append(right, kit.SecondaryBtn("connector-cfg", "Configure", style.ToneAuto, func() {
			p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "gateway.connector", Target: "gateway.connector"})
		}))
	}
	dot, meta, desc := t.FGDisabled, "not configured", "Share one bot between several agents."
	if status.GetConfigured() {
		right = append([]element.Node{kit.SecondaryBtn("connector-refresh", "Refresh", style.ToneAuto, load)}, right...)
		meta, desc = "disconnected", ""
		switch {
		case status.GetRevoked():
			dot, meta = t.Danger, "access revoked"
		case status.GetConnected():
			dot, meta = t.Success, "connected"
		case status.GetPending():
			dot, meta = t.Warning, "waiting for credentials"
		}
		if by := status.GetManagedBy(); by != "" && by != "connector" && by != "unknown" {
			meta += " · accounts managed by " + by
		}
		if status.GetExclusive() {
			desc = "Routes all chats through the gateway; direct chat apps remain disabled."
		}
	}
	if status.GetProblem() != "" {
		desc = status.GetProblem()
	}
	canLink := status.GetConnected() && !status.GetRevoked() && (status.GetManagedBy() == "" || status.GetManagedBy() == "connector")
	rows := []element.Node{kit.DotListRow(t, dot, "Shared bot gateway", meta, desc, right...)}
	for _, entry := range status.GetApps() {
		a := entry
		name := cmp.Or(a.GetLabel(), a.GetPlatform())
		appDot := t.FGDisabled
		var linked []string
		for _, acc := range a.GetAccounts() {
			appDot = t.Success
			linked = append(linked, cmp.Or(acc.GetName(), acc.GetUserId()))
		}
		appRight := []element.Node{
			kit.SecondaryBtn("connector-info-"+a.GetPlatform(), "Details", style.ToneAuto, func() { setDetail(a) }),
		}
		if canLink {
			lbl := "Link account"
			if linkBusy == a.GetPlatform() {
				lbl = "Linking..."
			}
			appRight = append(appRight, kit.PrimaryBtn("connector-link-"+a.GetPlatform(), lbl, style.Primary, func() {
				if linkBusy != "" {
					return
				}
				setConfirmLinkApp(a)
			}))
		}
		rows = append(rows, kit.DotListRow(t, appDot, name, fmt.Sprintf("%d linked", len(linked)), strings.Join(linked, ", "), appRight...))
	}
	var layers []element.Node
	if loadErr != "" {
		layers = append(layers, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(loadErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	layers = append(layers, kit.GroupCard(t, "", "", nil, rows...))

	if detail != nil {
		// Refresh detail view from latest status snapshot so unlinking updates immediately.
		a := detail
		for _, latest := range status.GetApps() {
			if latest.GetPlatform() == detail.GetPlatform() {
				a = latest
				break
			}
		}
		var info []element.Node
		row := func(label, value string) {
			if value != "" {
				info = append(info, kit.ListRow(t, label, value, ""))
			}
		}
		for i, accItem := range a.GetAccounts() {
			acc := accItem
			if i > 0 {
				info = append(info, kit.Hairline(t, 1))
			}
			when := acc.GetUserId()
			if acc.GetLinkedAt() != nil {
				when += " · linked " + roomTime(acc.GetLinkedAt())
			}
			var accActs []element.Node
			if svcs != nil && svcs.Access != nil {
				accActs = append(accActs, kit.SecondaryBtn(fmt.Sprintf("connector-unlink-%s-%d", a.GetPlatform(), i), "Unlink", style.Danger, func() {
					setConfirmUnlink(&unlinkTarget{
						Platform: a.GetPlatform(),
						UserID:   acc.GetUserId(),
						Name:     cmp.Or(acc.GetName(), acc.GetUserId()),
					})
				}))
			}
			info = append(info, kit.ListRow(t, cmp.Or(acc.GetName(), "Account"), when, "", accActs...))
		}
		var specStart = len(info)
		row("Bot", a.GetBotUrl())
		if a.GetLimit() > 0 {
			row("Message limit", roomsFormatLimit(a.GetLimit(), a.GetUnit()))
		}
		row("Formatting", roomsFormatDialect(a.GetDialect()))
		var feats []string
		for _, f := range []struct {
			on   bool
			name string
		}{
			{a.GetDrafts(), "draft streaming"},
			{a.GetEdits(), "edit streaming"},
			{a.GetThreads(), "threads"},
			{a.GetContext(), "channel context"},
			{a.GetInChannel(), "in-channel jobs"},
			{a.GetBlocks(), "block formatting"},
			{a.GetPiiSafe(), "PII redaction"},
		} {
			if f.on {
				feats = append(feats, f.name)
			}
		}
		row("Features", strings.Join(feats, ", "))
		row("Operations", strings.Join(a.GetOps(), ", "))
		row("Prompt hint", a.GetHint())
		if specStart > 0 && len(info) > specStart {
			withHair := make([]element.Node, 0, len(info)+1)
			withHair = append(withHair, info[:specStart]...)
			withHair = append(withHair, kit.Hairline(t, 1))
			withHair = append(withHair, info[specStart:]...)
			info = withHair
		}
		if len(info) == 0 {
			info = append(info, component.Text("No details reported", style.Style{FG: t.FGSecondary}))
		}
		layers = append(layers, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "connector-info-dialog",
			Title:    cmp.Or(a.GetLabel(), a.GetPlatform()),
			MaxWidth: 64,
			OnClose:  func() { setDetail(nil) },
			Actions:  []element.Node{kit.SecondaryBtn("connector-info-close-btn", "Close", style.ToneAuto, func() { setDetail(nil) })},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, info...)))
	}

	if confirmLinkApp != nil {
		a := confirmLinkApp
		appLabel := cmp.Or(a.GetLabel(), a.GetPlatform())
		layers = append(layers, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "connector-link-confirm",
			Title:        "Create link code for " + appLabel + "?",
			Message:      "Anyone who sends the generated code to the shared bot will link their " + appLabel + " account to this profile.",
			ConfirmLabel: "Create code",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setConfirmLinkApp(nil) },
			OnConfirm: func() {
				setConfirmLinkApp(nil)
				if svcs == nil || svcs.Connector == nil || linkBusy != "" {
					return
				}
				setLinkBusy(a.GetPlatform())
				go func() {
					defer setLinkBusy("")
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Connector.RequestLink(bg, &connectorv1.RequestLinkRequest{
						Platform:  a.GetPlatform(),
						RequestId: rand.Text(),
					})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					setLinkState(nil)
					setLink(resp)
				}()
			},
		}))
	}

	if confirmUnlink != nil {
		u := confirmUnlink
		layers = append(layers, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "connector-unlink-confirm",
			Title:        "Unlink " + u.Name + "?",
			Message:      "Removes this linked account from the relay connector and revokes its access on " + u.Platform + ".",
			ConfirmLabel: "Unlink",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmUnlink(nil) },
			OnConfirm: func() {
				setConfirmUnlink(nil)
				if svcs == nil || svcs.Access == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					resp, err := svcs.Access.Revoke(bg, &accessv1.PersonRequest{
						Platform:  u.Platform,
						User:      u.UserID,
						RequestId: rand.Text(),
					})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					notice(roomsFormatRevokeNotice(u.Name, resp))
					load()
				}()
			},
		}))
	}

	if link != nil {
		line := cmp.Or(link.GetCommand(), link.GetCode())
		var body []element.Node
		body = append(body, component.Text(line, style.Style{FG: t.FG, Attrs: style.Bold, TextWrap: style.WrapWord}))
		if link.GetBotUrl() != "" {
			body = append(body, component.Text("Bot: "+link.GetBotUrl(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if link.GetExpiresAt() != nil {
			body = append(body, component.Text("Expires "+roomTime(link.GetExpiresAt()), style.Style{FG: t.FGSecondary}))
		}
		switch linkState.GetState() {
		case "", "pending":
			body = append(body, kit.LoadingRow(t, "Waiting for the message..."))
		case "inactive":
			body = append(body, kit.StatusRow(t.Success, t.FG, "Code used or expired"))
		default:
			body = append(body, kit.StatusRow(t.Danger, t.Danger, cmp.Or(linkState.GetReason(), "Code refused")))
		}
		closeLink := func() {
			setLink(nil)
			load()
		}
		layers = append(layers, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "connector-link-dialog",
			Title:    "Link account",
			Subtitle: "Send this code to the bot from the account you want to link",
			MaxWidth: 60,
			OnClose:  closeLink,
			Actions: []element.Node{
				kit.SecondaryBtn("connector-link-copy", "Copy", style.ToneAuto, func() {
					if curApp == nil {
						notice("Clipboard unavailable")
					} else if err := curApp.Clipboard().Write(line); err != nil {
						notice("Copied in-app (terminal has no clipboard access)")
					} else {
						notice("Copied link code")
					}
				}),
				kit.PrimaryBtn("connector-link-done", "Done", style.Primary, closeLink),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...)))
	}
	return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, layers...)
})

func roomsFormatRevokeNotice(who string, resp *accessv1.RevokeResponse) string {
	var parts []string
	parts = append(parts, "Revoked "+who)
	if sets := resp.GetSettings(); len(sets) > 0 {
		parts = append(parts, "removed from "+strings.Join(sets, ", "))
	}
	if links := resp.GetLinks(); len(links) > 0 {
		parts = append(parts, "unlinked from "+strings.Join(links, ", "))
	}
	if still := strings.TrimSpace(resp.GetStill()); still != "" {
		parts = append(parts, still)
	}
	if probs := resp.GetProblems(); len(probs) > 0 {
		parts = append(parts, "warnings: "+strings.Join(probs, "; "))
	}
	return strings.Join(parts, " · ")
}

func roomsFormatIntCommas(n int32) string {
	s := fmt.Sprintf("%d", n)
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if len(s) <= 3 {
		if neg {
			return "-" + s
		}
		return s
	}
	var out strings.Builder
	if neg {
		out.WriteByte('-')
	}
	rem := len(s) % 3
	if rem > 0 {
		out.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteString(s[i : i+3])
	}
	return out.String()
}

func roomsFormatLimit(limit int32, unit string) string {
	num := roomsFormatIntCommas(limit)
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "utf16", "utf-16":
		return num + " characters (UTF-16)"
	case "utf8", "utf-8", "bytes":
		return num + " bytes"
	case "runes", "chars", "characters", "":
		return num + " characters"
	default:
		return num + " " + unit
	}
}

func roomsFormatDialect(d string) string {
	switch strings.ToLower(strings.TrimSpace(d)) {
	case "":
		return ""
	case "markdown_v2":
		return "Markdown v2"
	case "markdown":
		return "Markdown"
	case "mrkdwn":
		return "Slack Markdown"
	case "html":
		return "HTML"
	case "plain", "text":
		return "Plain text"
	default:
		return conHumanizeKey(d)
	}
}
