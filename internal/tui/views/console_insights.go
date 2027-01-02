package views

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	statusv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/status/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const (
	usageBarWidth       = 24
	usageBarWidthNarrow = 12
)

// renderUsageCards renders the daily and helper-task breakdown from SessionService.Analytics.
func renderUsageCards(t style.Theme, a *sessionsv1.AnalyticsResponse, narrow bool) []element.Node {
	barW := usageBarWidth
	if narrow {
		barW = usageBarWidthNarrow
	}
	var cards []element.Node
	var peak int64
	for _, d := range a.GetDaily() {
		peak = max(peak, d.GetInput()+d.GetOutput())
	}
	var days []element.Node
	for i := len(a.GetDaily()) - 1; i >= 0; i-- {
		d := a.GetDaily()[i]
		tokens := d.GetInput() + d.GetOutput()
		filled := 0
		if peak > 0 {
			filled = int(tokens * int64(barW) / peak)
			if filled == 0 && tokens > 0 {
				filled = 1
			}
		}
		label := d.GetDay()
		if day, err := time.Parse(time.DateOnly, label); err == nil {
			label = day.Format("Mon Jan 2")
		}
		days = append(days, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(11), TextWrap: style.WrapNone, FlexShrink: style.Off}),
			component.Text(strings.Repeat("█", filled), style.Style{FG: t.Primary, Width: style.Cells(barW), TextWrap: style.WrapNone, FlexShrink: style.Off}),
			component.Text(fmt.Sprintf("%s · %s", formatTokens(tokens), kit.Plural64(d.GetApiCalls(), "call", "calls")),
				style.Style{FG: t.FGSecondary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate}),
			component.Text(fmt.Sprintf("$%.2f", d.GetEstimatedCost()),
				style.Style{FG: t.FG, TextWrap: style.WrapNone, FlexShrink: style.Off}),
		))
	}
	if len(days) > 0 {
		cards = append(cards, kit.GroupCard(t, "By day", fmt.Sprintf("%s tokens", formatTokens(a.GetTotals().GetInput()+a.GetTotals().GetOutput())), nil,
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, days...),
		))
	}
	var tasks []element.Node
	for _, r := range a.GetTasks() {
		tasks = append(tasks, kit.ListRow(t, strings.ReplaceAll(r.GetTask(), "_", " "), r.GetModel(), "",
			component.Text(fmt.Sprintf("%s · %s tokens · $%.2f", kit.Plural64(r.GetApiCalls(), "call", "calls"), formatTokens(r.GetInput()+r.GetOutput()), r.GetEstimatedCost()),
				style.Style{FG: t.FGSecondary, FlexShrink: style.Off}),
		))
	}
	if card := kit.GroupCard(t, "Helper tasks", "", nil, tasks...); card != nil {
		cards = append(cards, card)
	}
	return cards
}

type sessionInfoData struct {
	Rev        uint64
	Loaded     bool
	Err        string
	PromptsErr string
	LostErr    string
	Inventory  *sessionsv1.InventoryResponse
	Prompts    []*sessionsv1.Prompt
	Lost       []*sessionsv1.Admission
}

type sessionInfoPanelProps struct {
	Runtime  *rt.Runtime
	Insights *sessionsv1.InsightsResponse // reloads the session when insights were refreshed
	OnNotice func(string)
}

// sessionInfoPanel shows the open session's model, tools, prompts, and interrupted turns.
var sessionInfoPanel = component.New(func(c *state.Ctx, p sessionInfoPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sessSnap := state.Use(c, p.Runtime.SessionStore)
	storeRef := state.UseRef(c, state.NewStore(sessionInfoData{}))
	data := state.Use(c, storeRef.Current)
	reloads, setReloads := state.UseState(c, 0)
	dialog, setDialog := state.UseState(c, "")
	discardOne, setDiscardOne := state.UseState[*sessionsv1.Admission](c, nil)
	invTab, setInvTab := state.UseState(c, "overview")
	sid := sessSnap.SessionID

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Sessions == nil {
			storeRef.Current.Set(sessionInfoData{Rev: 1, Loaded: true, Err: "Disconnected from server"})
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			var wg sync.WaitGroup
			next := sessionInfoData{Loaded: true}
			var invErr, promptsErr, lostErr error
			wg.Add(1)
			go func() {
				defer wg.Done()
				req := &sessionsv1.InventoryRequest{Id: sid}
				if sid == "" {
					req.Directory = p.Runtime.CWD()
				}
				next.Inventory, invErr = svcs.Sessions.Inventory(bg, req)
			}()
			if sid != "" {
				wg.Add(2)
				go func() {
					defer wg.Done()
					resp, err := svcs.Sessions.Prompts(bg, &sessionsv1.PromptsRequest{Id: sid})
					if err != nil {
						promptsErr = err
					} else {
						next.Prompts = resp.GetPrompts()
					}
				}()
				go func() {
					defer wg.Done()
					resp, err := svcs.Sessions.Lost(bg, &sessionsv1.LostRequest{Session: sid})
					if err != nil {
						lostErr = err
					} else {
						next.Lost = resp.GetAdmissions()
					}
				}()
			}
			wg.Wait()
			if bg.Err() == context.Canceled {
				return
			}
			if invErr != nil {
				next.Err = rt.DescribeError(invErr).Message
			}
			if promptsErr != nil {
				next.PromptsErr = rt.DescribeError(promptsErr).Message
			}
			if lostErr != nil {
				next.LostErr = rt.DescribeError(lostErr).Message
			}
			next.Rev = storeRef.Current.Get().Rev + 1
			storeRef.Current.Set(next)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, sid, p.Insights, reloads))

	if !data.Loaded {
		return kit.LoadingRow(t, "Loading session details...")
	}
	copyText := func(text, notice string) {
		conCopyNotice(curApp, text, notice, p.OnNotice)
	}

	inv := data.Inventory
	var rows []element.Node
	if inv == nil {
		rows = append(rows, kit.StatusRow(t.Danger, t.FG, data.Err))
	} else {
		model := inv.GetModel()
		if model == "" {
			model = "No model selected"
		}
		skills := 0
		for _, g := range inv.GetSkills() {
			skills += len(g.GetItems())
		}
		desc := fmt.Sprintf("%s · %s · %s",
			kit.Plural(int(inv.GetToolCount()), "tool", "tools"),
			kit.Plural(skills, "skill", "skills"),
			kit.Plural(len(inv.GetMcpServers()), "MCP server", "MCP servers"))
		if n := len(inv.GetWarnings()); n > 0 {
			desc += " · " + kit.Plural(n, "warning", "warnings")
		}
		rows = append(rows, kit.ListRow(t, model, inv.GetProvider(), desc,
			kit.SecondaryBtn("ins-sess-details", "Details", style.ToneAuto, func() {
				setInvTab("overview")
				setDialog("details")
			}),
		))
	}
	if sid != "" {
		if data.PromptsErr != "" {
			rows = append(rows, kit.DotListRow(t, t.Danger, "Prompts", "", data.PromptsErr))
		} else {
			last := "No prompts sent yet"
			var acts []element.Node
			if len(data.Prompts) > 0 {
				last = "Last: " + data.Prompts[0].GetPreview()
				acts = append(acts, kit.SecondaryBtn("ins-sess-prompts", "View", style.ToneAuto, func() { setDialog("prompts") }))
			}
			rows = append(rows, kit.ListRow(t, "Prompts", fmt.Sprintf("%d", len(data.Prompts)), last, acts...))
		}
	}
	if data.LostErr != "" {
		rows = append(rows, kit.DotListRow(t, t.Danger, "Interrupted turns", "", data.LostErr))
	} else if n := len(data.Lost); n > 0 {
		rows = append(rows, kit.DotListRow(t, t.Warning, "Interrupted turns", fmt.Sprintf("%d", n), data.Lost[0].GetText(),
			kit.SecondaryBtn("ins-sess-lost", "View", style.ToneAuto, func() { setDialog("lost") }),
		))
	}
	subtitle := "New session"
	if sid != "" {
		subtitle = sessSnap.Title
	}
	nodes := []element.Node{kit.GroupCard(t, "Current session", subtitle, nil, rows...)}

	switch dialog {
	case "details":
		if inv != nil {
			nodes = append(nodes, renderInventoryDialog(t, inv, sid, shellSnap.Profile, invTab, setInvTab, func() { setDialog("") }, copyText))
		}
	case "prompts":
		var pRows []element.Node
		for idx, pr := range data.Prompts {
			prompt := pr
			when := ""
			if prompt.GetTime() != nil {
				when = prompt.GetTime().AsTime().Local().Format("Jan 2 15:04")
			}
			if prompt.GetMedia() {
				when += " · attachment"
			}
			if idx > 0 {
				pRows = append(pRows, kit.Hairline(t, 1))
			}
			pRows = append(pRows, kit.ListRow(t, prompt.GetPreview(), when, "",
				kit.SecondaryBtn(fmt.Sprintf("ins-prompt-copy-%d", prompt.GetId()), "Copy", style.ToneAuto, func() {
					copyText(prompt.GetText(), "Copied prompt")
				}),
			))
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "ins-prompts-dialog",
			Title:    "Prompts",
			Subtitle: "Newest first",
			MaxWidth: 88,
			OnClose:  func() { setDialog("") },
			Actions: []element.Node{
				kit.PrimaryBtn("ins-prompts-close", "Close", style.Primary, func() { setDialog("") }),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, pRows...)))
	case "lost":
		var lRows []element.Node
		for idx, adItem := range data.Lost {
			ad := adItem
			var metaBits []string
			if st := strings.TrimSpace(ad.GetStatus()); st != "" {
				metaBits = append(metaBits, st)
			}
			if out := strings.TrimSpace(ad.GetOutcome()); out != "" {
				metaBits = append(metaBits, out)
			}
			if intent := strings.TrimSpace(ad.GetIntent()); intent != "" {
				metaBits = append(metaBits, intent)
			}
			if ad.GetAttempts() > 0 {
				metaBits = append(metaBits, kit.Plural(int(ad.GetAttempts()), "attempt", "attempts"))
			}
			if ad.GetStarted() != nil {
				metaBits = append(metaBits, "started "+ad.GetStarted().AsTime().Local().Format("Jan 2 15:04"))
			} else if ad.GetCreated() != nil {
				metaBits = append(metaBits, "queued "+ad.GetCreated().AsTime().Local().Format("Jan 2 15:04"))
			}
			if pr := strings.TrimSpace(ad.GetPrincipalId()); pr != "" {
				metaBits = append(metaBits, pr)
			}
			if idx > 0 {
				lRows = append(lRows, kit.Hairline(t, 1))
			}
			lRows = append(lRows, kit.DotListRow(t, t.Warning, "Turn "+ad.GetId(), strings.Join(metaBits, " · "), ad.GetText(),
				kit.SecondaryBtn("ins-lost-discard-one-"+ad.GetId(), "Discard", style.Danger, func() {
					setDiscardOne(ad)
					setDialog("discard-one")
				}),
			))
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "ins-lost-dialog",
			Title:    "Interrupted turns",
			Subtitle: "The server stopped before these turns finished",
			MaxWidth: 82,
			OnClose:  func() { setDialog("") },
			Actions: []element.Node{
				kit.SecondaryBtn("ins-lost-discard", "Discard all", style.Danger, func() { setDialog("discard") }),
				kit.PrimaryBtn("ins-lost-close", "Close", style.Primary, func() { setDialog("") }),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, lRows...)))
	case "discard-one":
		if ad := discardOne; ad != nil {
			nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
				ID:           "ins-lost-one-confirm",
				Title:        "Discard turn " + ad.GetId() + "?",
				Message:      "Removes this interrupted turn so it will not block new messages.",
				ConfirmLabel: "Discard",
				ConfirmTone:  style.Danger,
				OnCancel:     func() { setDiscardOne(nil); setDialog("lost") },
				OnConfirm: func() {
					adID := ad.GetId()
					setDiscardOne(nil)
					setDialog("")
					svcs := p.Runtime.Services()
					if svcs == nil || svcs.Sessions == nil {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
						defer cancel()
						_, err := svcs.Sessions.Discard(bg, &sessionsv1.DiscardRequest{
							Session:    sid,
							Admissions: []string{adID},
							RequestId:  rand.Text(),
						})
						if p.OnNotice != nil {
							if err != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else {
								p.OnNotice("Discarded turn " + adID)
							}
						}
						setReloads(reloads + 1)
					}()
				},
			}))
		}
	case "discard":
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "ins-lost-confirm",
			Title:        "Discard interrupted turns?",
			Message:      fmt.Sprintf("This discards %s so the session accepts new messages.", kit.Plural(len(data.Lost), "interrupted turn", "interrupted turns")),
			ConfirmLabel: "Discard",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setDialog("") },
			OnConfirm: func() {
				setDialog("")
				svcs := p.Runtime.Services()
				if svcs == nil || svcs.Sessions == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					_, err := svcs.Sessions.Discard(bg, &sessionsv1.DiscardRequest{Session: sid, RequestId: rand.Text()})
					if p.OnNotice != nil {
						if err != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else {
							p.OnNotice("Discarded interrupted turns")
						}
					}
					setReloads(reloads + 1)
				}()
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

func renderInventoryDialog(t style.Theme, inv *sessionsv1.InventoryResponse, sessionID, profile, tab string, setTab func(string), onClose func(), copyText func(text, notice string)) element.Node {
	subHeader := kit.SegmentedBar("ins-inv", []kit.SegmentOption{
		{Label: "Overview", Value: "overview"},
		{Label: "Tools", Value: "tools"},
		{Label: "Skills", Value: "skills"},
		{Label: "System prompt", Value: "prompt"},
		{Label: "Warnings", Value: "warnings"},
	}, tab, setTab)
	var body []element.Node
	groups := func(list []*sessionsv1.InventoryGroup, empty string) {
		if len(list) == 0 {
			body = append(body, component.Text(empty, style.Style{FG: t.FGSecondary}))
		}
		for _, g := range list {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text(fmt.Sprintf("%s (%d)", g.GetName(), len(g.GetItems())), style.Style{FG: t.FG, Attrs: style.Bold}),
				component.Text(strings.Join(g.GetItems(), ", "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			))
		}
	}
	var acts []element.Node
	switch tab {
	case "warnings":
		for _, w := range inv.GetWarnings() {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, w))
		}
		if len(inv.GetWarnings()) == 0 {
			body = append(body, component.Text("No warnings", style.Style{FG: t.FGSecondary}))
		}
	case "tools":
		groups(inv.GetTools(), "No tools enabled")
		if len(inv.GetUnknownToolsets()) > 0 {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, "Unknown toolsets: "+strings.Join(inv.GetUnknownToolsets(), ", ")))
		}
	case "skills":
		groups(inv.GetSkills(), "No skills installed")
	case "prompt":
		if inv.GetSystemPrompt() == "" {
			body = append(body, component.Text("No system prompt built yet", style.Style{FG: t.FGSecondary}))
		} else {
			body = append(body, component.Text(inv.GetSystemPrompt(), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
			acts = append(acts, kit.PrimaryBtn("ins-inv-copy", "Copy", style.Primary, func() {
				copyText(inv.GetSystemPrompt(), "Copied system prompt")
			}))
		}
	default:
		var kv []element.Node
		add := func(label, value string) {
			if value != "" {
				kv = append(kv, renderStatusKVRow(t, &statusv1.Row{Label: label, Value: value}, 0))
			}
		}
		add("Session ID", sessionID)
		add("Profile", profile)
		add("Model", inv.GetModel())
		add("Provider", inv.GetProvider())
		if inv.GetContextLength() > 0 {
			add("Context window", formatTokens(inv.GetContextLength())+" tokens")
		}
		if n := len(inv.GetSystemPrompt()); n > 0 {
			add("System prompt", kit.Plural(n, "character", "characters"))
		}
		add("Directory", inv.GetDirectory())
		add("Branch", inv.GetBranch())
		if pr := inv.GetProject(); pr != nil {
			projVal := pr.GetName()
			if pr.GetPath() != "" {
				if projVal != "" {
					projVal += " (" + pr.GetPath() + ")"
				} else {
					projVal = pr.GetPath()
				}
			}
			add("Project", projVal)
		}
		add("Surface", inv.GetPlatform())
		add("Toolsets", strings.Join(inv.GetEnabledToolsets(), ", "))
		add("Version", strings.TrimSpace(inv.GetVersion()+" "+inv.GetReleaseDate()))
		if inv.GetUpdateBehind() > 0 {
			add("Update", fmt.Sprintf("%s behind · %s", kit.Plural(int(inv.GetUpdateBehind()), "release", "releases"), inv.GetUpdateCommand()))
		}
		if inv.GetCached() {
			add("Inventory cache", "Cached (branch and project up to date)")
		}
		for _, s := range inv.GetMcpServers() {
			row := &statusv1.Row{Label: s.GetName(), Value: fmt.Sprintf("%s · %s", s.GetStatus(), kit.Plural(int(s.GetTools()), "tool", "tools")), Mark: statusv1.Mark_MARK_OFF}
			switch s.GetStatus() {
			case "connected":
				row.Mark = statusv1.Mark_MARK_GOOD
			case "connecting":
				row.Mark = statusv1.Mark_MARK_WARN
			case "failed":
				row.Mark = statusv1.Mark_MARK_BAD
			}
			if s.GetError() != "" {
				row.Notes = []string{s.GetError()}
			}
			kv = append(kv, renderStatusKVRow(t, row, 0))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, kv...))
	}
	if len(acts) > 0 {
		acts = append([]element.Node{kit.SecondaryBtn("ins-inv-close", "Close", style.ToneAuto, onClose)}, acts...)
	} else {
		acts = []element.Node{kit.PrimaryBtn("ins-inv-close", "Close", style.Primary, onClose)}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "ins-inv-dialog",
		Title:     "Session details",
		SubHeader: subHeader,
		MaxWidth:  88,
		OnClose:   onClose,
		Actions:   acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
}
