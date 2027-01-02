package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const cronRunsPage = 50

func cronJobTitle(job *cronv1.Job) string {
	if job.GetTitle() != "" {
		return job.GetTitle()
	}
	if job.GetName() != "" {
		return job.GetName()
	}
	return job.GetId()
}

func autoIncidentKindLabel(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "rate_limit":
		return "Rate limit"
	case "timeout":
		return "Timeout"
	case "auth":
		return "Authentication error"
	case "delivery":
		return "Delivery error"
	case "config":
		return "Configuration error"
	case "script":
		return "Script error"
	case "agent":
		return "Agent error"
	case "undelivered":
		return "Undelivered"
	case "unknown", "":
		return "Unknown error"
	default:
		lbl := strings.ReplaceAll(strings.TrimSpace(kind), "_", " ")
		if lbl == "" {
			return "Unknown error"
		}
		return strings.ToUpper(lbl[:1]) + lbl[1:]
	}
}

func autoCronSaveNotice(action string, resp *cronv1.SaveResponse, fallback string) string {
	lbl := cronJobTitle(resp.GetJob())
	if lbl == "" {
		lbl = fallback
	}
	msg := strings.TrimSpace(action + " " + lbl)
	if len(resp.GetNotices()) > 0 {
		msg = strings.Join(append([]string{msg}, resp.GetNotices()...), ". ")
	}
	return msg
}

type cronPreviewProps struct {
	Runtime  *rt.Runtime
	Schedule string
	Timezone string
	Job      string
}

// cronPreview shows how the server reads a schedule as it is typed.
var cronPreview = component.New(func(c *state.Ctx, p cronPreviewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sched := state.UseDebounce(c, strings.TrimSpace(p.Schedule), 250*time.Millisecond)
	tz := state.UseDebounce(c, strings.TrimSpace(p.Timezone), 250*time.Millisecond)
	result, setResult := state.UseState[*cronv1.PreviewResponse](c, nil)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if sched == "" || svcs == nil || svcs.Cron == nil {
			setResult(nil)
			return nil
		}
		cronSvc := svcs.Cron
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
		go func() {
			defer cancel()
			resp, err := cronSvc.Preview(bg, &cronv1.PreviewRequest{
				Schedule: sched,
				Timezone: tz,
				Job:      p.Job,
			})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				resp = &cronv1.PreviewResponse{Problem: rt.DescribeError(err).Message}
			}
			setResult(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, sched, tz, p.Job))

	if result == nil {
		return nil
	}
	if result.GetProblem() != "" {
		return component.Text(result.GetProblem(), style.Style{FG: t.Danger, Padding: style.Edges{Bottom: 1}, TextWrap: style.WrapWord})
	}
	lines := []string{result.GetMeaning()}
	var next []string
	for _, at := range result.GetNext() {
		if len(next) < 3 {
			next = append(next, autoTime(at))
		}
	}
	if len(next) > 0 {
		lines = append(lines, "Next: "+strings.Join(next, ", "))
	}
	if result.GetNote() != "" {
		lines = append(lines, result.GetNote())
	}
	return component.Text(strings.Join(lines, "\n"), style.Style{FG: t.FGSecondary, Padding: style.Edges{Bottom: 1}, TextWrap: style.WrapWord})
})

type cronStatusCardProps struct {
	Runtime *rt.Runtime
	Live    *cronv1.ListResponse
}

// cronStatusCard shows the scheduler's health from CronService.Status.
var cronStatusCard = component.New(func(c *state.Ctx, p cronStatusCardProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	status, setStatus := state.UseState[*cronv1.StatusResponse](c, nil)
	loadErr, setLoadErr := state.UseState(c, "")
	rev, bumpRev := state.UseReducer(c, func(n, _ int) int { return n + 1 }, 0)
	state.UseInterval(c, 30*time.Second, func() { bumpRev(0) })

	state.UseEffect(c, func() state.Cleanup {
		setStatus(nil)
		setLoadErr("")
		return nil
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Cron == nil {
			return nil
		}
		cronSvc := svcs.Cron
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
		go func() {
			defer cancel()
			resp, err := cronSvc.Status(bg, &cronv1.StatusRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
				return
			}
			setLoadErr("")
			setStatus(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Live, rev))

	if loadErr != "" {
		return kit.GroupCard(t, "", "", nil, kit.DotListRow(t, t.Danger, "Scheduler", "", loadErr))
	}
	if status == nil {
		return nil
	}
	dot := t.Success
	if !status.GetServed() || (status.GetStore() != nil && !status.GetStore().GetWritable()) {
		dot = t.Danger
	} else if status.GetOverdue() > 0 || status.GetSchedulerProblem() != "" || status.GetTicker().GetError() != "" {
		dot = t.Warning
	}
	running := ""
	if status.GetRunning() > 0 {
		running = fmt.Sprintf("%d running", status.GetRunning())
	}
	overdue := ""
	if status.GetOverdue() > 0 {
		overdue = fmt.Sprintf("%d overdue", status.GetOverdue())
	}
	lines := status.GetLines()
	if dot == t.Success && len(lines) > 1 {
		lines = lines[:1]
	}
	return kit.GroupCard(t, "", "", nil, kit.DotListRow(t, dot, "Scheduler",
		autoMeta(status.GetScheduler(), fmt.Sprintf("%d active", status.GetActive()), running, overdue),
		strings.Join(lines, "\n")))
})

type cronInboxPanelProps struct {
	Runtime       *rt.Runtime
	Live          *cronv1.ListResponse
	Compact       bool
	Inline        bool
	OnOpenRun     func(autoRunRef)
	OnOpenSession func(string)
	OnOpenJob     func(string)
	OnUnread      func(int32)
	OnNotice      func(string)
}

// cronInboxPanel lists the job results filed into the profile inbox.
var cronInboxPanel = component.New(func(c *state.Ctx, p cronInboxPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	loaded, setLoaded := state.UseState(c, false)
	inbox, setInbox := state.UseState[*cronv1.InboxResponse](c, nil)
	loadErr, setLoadErr := state.UseState(c, "")
	filter, setFilter := state.UseState(c, "all")
	markingAll, setMarkingAll := state.UseState(c, false)
	rev, bumpRev := state.UseReducer(c, func(n, _ int) int { return n + 1 }, 0)
	state.UseInterval(c, 30*time.Second, func() { bumpRev(0) })

	state.UseEffect(c, func() state.Cleanup {
		setLoaded(false)
		setInbox(nil)
		setLoadErr("")
		return nil
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Cron == nil {
			setLoaded(true)
			return nil
		}
		cronSvc := svcs.Cron
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := cronSvc.Inbox(bg, &cronv1.InboxRequest{Limit: 100})
			if bg.Err() == context.Canceled {
				return
			}
			setLoaded(true)
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
				return
			}
			setLoadErr("")
			setInbox(resp)
			if p.OnUnread != nil {
				p.OnUnread(resp.GetUnread())
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Live, rev))

	svcs := p.Runtime.Services()
	mark := func(session string, read bool) {
		if svcs == nil || svcs.Cron == nil || session == "" {
			return
		}
		cronSvc := svcs.Cron
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			if _, err := cronSvc.MarkInbox(bg, &cronv1.MarkInboxRequest{Session: session, Read: read}); err != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			}
			bumpRev(0)
		}()
	}
	markAllRead := func() {
		if markingAll || svcs == nil || svcs.Cron == nil {
			return
		}
		var sessions []string
		for _, it := range inbox.GetItems() {
			if it.GetUnread() && it.GetSession() != "" {
				sessions = append(sessions, it.GetSession())
			}
		}
		if len(sessions) == 0 {
			return
		}
		cronSvc := svcs.Cron
		setMarkingAll(true)
		go func() {
			defer setMarkingAll(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			var mu sync.Mutex
			var wg sync.WaitGroup
			sem := make(chan struct{}, 6)
			var firstErr error
			marked := 0
			for _, sid := range sessions {
				id := sid
				wg.Add(1)
				go func() {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					if _, err := cronSvc.MarkInbox(bg, &cronv1.MarkInboxRequest{Session: id, Read: true}); err != nil {
						mu.Lock()
						if firstErr == nil {
							firstErr = err
						}
						mu.Unlock()
					} else {
						mu.Lock()
						marked++
						mu.Unlock()
					}
				}()
			}
			wg.Wait()
			if firstErr != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(firstErr).Message)
			} else if p.OnNotice != nil && marked > 0 {
				p.OnNotice("Marked " + kit.Plural(marked, "item", "items") + " read")
			}
			bumpRev(0)
		}()
	}

	var headActs []element.Node
	if inbox.GetUnread() > 0 && svcs != nil && svcs.Cron != nil {
		lbl := "Mark all read"
		if markingAll {
			lbl = "Marking..."
		}
		headActs = append(headActs, kit.SecondaryBtn("inbox-mark-all", lbl, style.ToneAuto, markAllRead))
	}
	if !p.Inline {
		headActs = append(headActs, kit.SecondaryBtn("inbox-refresh", "Refresh", style.ToneAuto, func() { bumpRev(0) }))
	}

	filterBar := kit.SegmentedBar("inbox-filter", []kit.SegmentOption{
		{Label: "All", Value: "all"},
		{Label: "Unread", Value: "unread"},
	}, filter, setFilter)

	var header element.Node
	var rows []element.Node
	if p.Compact {
		header = component.Row(component.Props{
			Width:          style.Full,
			JustifyContent: style.SpaceBetween,
			AlignItems:     style.Center,
			FlexWrap:       style.On,
			Gap:            1,
			FlexShrink:     style.Off,
		}, filterBar, component.Row(component.Props{Gap: 1, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, headActs...))
	} else {
		header = kit.SectionHead(t, "Inbox", fmt.Sprintf("%d unread", inbox.GetUnread()), headActs...)
		rows = append(rows, filterBar)
	}
	if loadErr != "" {
		rows = append(rows, autoErrorPanel(t, loadErr))
	}
	var visible []*cronv1.InboxItem
	for _, item := range inbox.GetItems() {
		if filter == "unread" && !item.GetUnread() {
			continue
		}
		visible = append(visible, item)
	}
	if !loaded {
		rows = append(rows, kit.LoadingRow(t, "Loading inbox..."))
	} else if len(visible) == 0 {
		if filter == "unread" {
			rows = append(rows, kit.EmptyState(t, "No unread items", "All inbox results have been read.", nil))
		} else {
			rows = append(rows, kit.EmptyState(t, "Inbox is empty", "Results of cron jobs that deliver to inbox appear here.", nil))
		}
	} else {
		var cardRows []element.Node
		for _, item := range visible {
			it := item
			dot := t.FGDisabled
			readLbl, st := "Mark unread", "read"
			if it.GetUnread() {
				dot, readLbl, st = t.Primary, "Mark read", "unread"
			}
			if it.GetFailure() {
				dot = t.Danger
				st = "failed"
			} else if it.GetRunning() {
				st = "running"
			}
			var menuOpts []kit.SplitOption
			if svcs != nil && svcs.Cron != nil {
				menuOpts = append(menuOpts, kit.SplitOption{
					ID:    "inbox-mark-" + it.GetSession(),
					Label: readLbl,
					Run:   func() { mark(it.GetSession(), it.GetUnread()) },
				})
			}
			if it.GetJob() != "" && p.OnOpenJob != nil {
				jobID := it.GetJob()
				menuOpts = append(menuOpts, kit.SplitOption{
					ID:    "inbox-job-" + it.GetSession(),
					Label: "View job",
					Run:   func() { p.OnOpenJob(jobID) },
				})
			}
			var right []element.Node
			if p.OnOpenSession != nil {
				openChat := func() {
					if it.GetUnread() {
						mark(it.GetSession(), true)
					}
					p.OnOpenSession(it.GetSession())
				}
				if len(menuOpts) > 0 {
					right = append(right, kit.SplitButton(kit.SplitButtonProps{
						ID:        "inbox-open-" + it.GetSession(),
						Label:     "Open chat",
						Primary:   true,
						Tone:      style.Primary,
						OnDefault: openChat,
						Options:   menuOpts,
					}))
				} else {
					right = append(right, kit.PrimaryBtn("inbox-open-"+it.GetSession(), "Open chat", style.Primary, openChat))
				}
			} else if len(menuOpts) > 0 {
				first := menuOpts[0]
				right = append(right, kit.SplitButton(kit.SplitButtonProps{
					ID:        first.ID,
					Label:     first.Label,
					OnDefault: first.Run,
					Options:   menuOpts[1:],
				}))
			}
			right = append(right, kit.SecondaryBtn("inbox-run-"+it.GetSession(), "Details", style.ToneAuto, func() {
				p.OnOpenRun(autoRunRef{Session: it.GetSession(), Title: it.GetJobName()})
			}))
			cardRows = append(cardRows, kit.DotListRow(t, dot, it.GetJobName(), autoMeta(st, autoTime(it.GetDelivered())), it.GetPreview(), right...))
		}
		if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
			rows = append(rows, card)
		}
	}
	if p.Inline {
		if !loaded && loadErr == "" {
			return nil
		}
		if len(inbox.GetItems()) == 0 && loadErr == "" {
			return nil
		}
		if len(visible) == 0 {
			rows = nil
			if loadErr != "" {
				rows = append(rows, autoErrorPanel(t, loadErr))
			}
			rows = append(rows, component.Text("No unread inbox items.", style.Style{FG: t.FGSecondary}))
		}
		var cardRight element.Node
		if len(headActs) > 0 {
			cardRight = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, append([]element.Node{filterBar}, headActs...)...)
		} else {
			cardRight = filterBar
		}
		return kit.GroupCard(t, "Inbox", fmt.Sprintf("%d unread", inbox.GetUnread()), cardRight, rows...)
	}
	return autoPinnedSection(header, kit.KeyedScrollBody("auto-body-inbox", false, rows...))
})

type cronTemplateDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnNotice func(string)
}

// cronTemplateDialog lists job blueprints and creates a cron job from the one picked.
var cronTemplateDialog = component.New(func(c *state.Ctx, p cronTemplateDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	list, setList := state.UseState[*cronv1.BlueprintsResponse](c, nil)
	picked, setPicked := state.UseState[*cronv1.Blueprint](c, nil)
	values, setValues := state.UseState(c, map[string]string{})
	name, setName := state.UseState(c, "")
	deliver, setDeliver := state.UseState(c, "")
	formErr, setFormErr := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	reqIDRef := state.UseRef(c, rand.Text())
	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Cron == nil {
			setList(&cronv1.BlueprintsResponse{})
			return nil
		}
		cronSvc := svcs.Cron
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
		go func() {
			defer cancel()
			resp, err := cronSvc.Blueprints(bg, &cronv1.BlueprintsRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setFormErr(rt.DescribeError(err).Message)
				resp = &cronv1.BlueprintsResponse{}
			}
			setList(resp)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime))

	if picked == nil {
		var body []element.Node
		if formErr != "" {
			body = append(body, autoErrorPanel(t, formErr))
		} else if list == nil {
			body = append(body, kit.LoadingRow(t, "Loading templates..."))
		} else if len(list.GetBlueprints()) == 0 {
			body = append(body, kit.EmptyState(t, "No templates", "", nil))
		} else {
			var rows []element.Node
			for _, item := range list.GetBlueprints() {
				b := item
				skillsMeta := ""
				if len(b.GetSkills()) > 0 {
					skillsMeta = "skills: " + strings.Join(b.GetSkills(), ", ")
				}
				rows = append(rows, kit.ListRow(t, b.GetTitle(), autoMeta(b.GetCategoryTitle(), b.GetPlugin(), skillsMeta), b.GetDescription(),
					kit.SecondaryBtn("cron-tpl-"+b.GetKey(), "Use", style.Primary, func() {
						defaults := map[string]string{}
						for _, slot := range b.GetSlots() {
							defaults[slot.GetName()] = slot.GetDefault()
						}
						reqIDRef.Current = rand.Text()
						setValues(defaults)
						setName("")
						setDeliver(b.GetDeliver())
						setFormErr("")
						setPicked(b)
					})))
			}
			body = append(body, autoDialogRows(t, rows...))
		}
		return kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "cron-tpl-modal",
			Title:    "Templates",
			Subtitle: "Create a cron job from a template",
			MaxWidth: 76,
			OnClose:  p.OnClose,
			Actions: []element.Node{
				kit.SecondaryBtn("cron-tpl-close", "Close", style.ToneAuto, p.OnClose),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
	}

	submit := func() {
		if busy {
			return
		}
		if svcs == nil || svcs.Cron == nil {
			setFormErr("Cron service is unavailable.")
			return
		}
		cronSvc := svcs.Cron
		reqID := reqIDRef.Current
		setBusy(true)
		setFormErr("")
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := cronSvc.Fill(bg, &cronv1.FillRequest{
				Key:       picked.GetKey(),
				Values:    values,
				Deliver:   strings.TrimSpace(deliver),
				Name:      strings.TrimSpace(name),
				RequestId: reqID,
			})
			if err != nil {
				setFormErr(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				p.OnNotice(autoCronSaveNotice("Saved cron job", resp, picked.GetTitle()))
			}
			p.OnClose()
		}()
	}
	var fields []element.Node
	if formErr != "" {
		fields = append(fields, autoErrorPanel(t, formErr))
	}
	if len(picked.GetSkills()) > 0 {
		fields = append(fields,
			component.Text("Skills: "+strings.Join(picked.GetSkills(), ", "), style.Style{FG: t.FGSecondary}),
			kit.Hairline(t, 1),
		)
	}
	for _, item := range picked.GetSlots() {
		slot := item
		set := func(v string) {
			next := maps.Clone(values)
			next[slot.GetName()] = v
			setValues(next)
		}
		label := slot.GetLabel()
		if slot.GetOptional() {
			label += " (optional)"
		}
		field := []element.Node{component.Text(label, style.Style{FG: t.FGSecondary})}
		id := "cron-tpl-slot-" + slot.GetName()
		if slot.GetStrict() && len(slot.GetOptions()) > 0 {
			var opts []component.Choice[string]
			if slot.GetOptional() && !slices.Contains(slot.GetOptions(), "") {
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: "None"}, Value: ""})
			}
			for _, o := range slot.GetOptions() {
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: o}, Value: o})
			}
			field = append(field, component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: id, Width: style.Full},
					Value: state.Bind(values[slot.GetName()], set),
				},
				Choices: component.Choices[string]{Options: opts},
			}))
		} else {
			field = append(field, component.Input(component.InputProps{
				Suggestions: slot.GetOptions(),
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Width: style.Full, Elevation: style.Flat},
						Value: state.Bind(values[slot.GetName()], set),
					},
					Placeholder: slot.GetDefault(),
				},
			}))
			if len(slot.GetOptions()) > 0 {
				var chips []kit.SegmentOption
				for i, o := range slot.GetOptions() {
					if o == "" {
						continue
					}
					chips = append(chips, kit.SegmentOption{
						ID:    fmt.Sprintf("cron-tpl-opt-%s-%d", slot.GetName(), i),
						Label: o,
						Value: o,
					})
				}
				if len(chips) > 0 {
					field = append(field, kit.SegmentedBar("cron-tpl-opt-"+slot.GetName(), chips, values[slot.GetName()], set))
				}
			}
		}
		if slot.GetHelp() != "" {
			field = append(field, component.Text(slot.GetHelp(), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}))
		}
		fields = append(fields, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, field...))
	}
	fields = append(fields,
		autoField(t, "Send output to (optional)",
			autoGrowInput("cron-tpl-deliver", deliver, setDeliver, "Leave blank for inbox, or enter notice, room, or file:~/digest.md", false, nil),
			component.Text("Where each run's result goes: inbox, notice, room, or file:~/path.md", style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
			deliverCheck(deliverCheckProps{Runtime: p.Runtime, Addresses: deliver}),
		),
		autoField(t, "Name (optional)",
			autoInput("cron-tpl-name", name, setName, picked.GetTitle(), false, submit),
		),
	)
	submitLbl := "Save cron job"
	if busy {
		submitLbl = "Saving..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "cron-tpl-form",
		Title:    picked.GetTitle(),
		Subtitle: picked.GetDescription(),
		MaxWidth: 64,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("cron-tpl-back", "Back", style.ToneAuto, func() {
				setFormErr("")
				setPicked(nil)
			}),
			kit.PrimaryBtn("cron-tpl-submit", submitLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, fields...))
})

type autoCronFormDialogProps struct {
	Runtime  *rt.Runtime
	Edit     *cronv1.Job
	AllJobs  []*cronv1.Job
	OnClose  func()
	OnNotice func(string)
}

type autoCronFormState struct {
	name           string
	schedule       string
	prompt         string
	deliver        string
	failureDeliver string
	timezone       string
	model          string
	provider       string
	pinned         bool
	effort         string
	speed          string
	skills         string
	restricted     bool
	toolsets       string
	workdir        string
	writable       string
	continuity     bool
	contextFrom    string
	script         string
	interpreter    string
	noAgent        bool
	monitor        string
	triageCriteria string
	triageThresh   string
	triageFormat   string
	repeatTimes    string
	catchUp        string
	grace          string
	limit          string
	wrap           string
	mirror         string
	attach         bool
	paused         bool
	pausedReason   string
}

func autoCronFormInit(job *cronv1.Job) autoCronFormState {
	if job == nil {
		return autoCronFormState{schedule: "every 1h"}
	}
	repeatStr := ""
	if job.GetRepeatTimes() > 0 {
		repeatStr = strconv.Itoa(int(job.GetRepeatTimes()))
	}
	threshStr := ""
	if job.GetTriage().GetThreshold() > 0 {
		threshStr = strconv.Itoa(int(job.GetTriage().GetThreshold()))
	}
	var ctxJobs []string
	for _, id := range job.GetContextFrom() {
		if id != "self" {
			ctxJobs = append(ctxJobs, id)
		}
	}
	return autoCronFormState{
		name:           job.GetName(),
		schedule:       job.GetSchedule(),
		prompt:         job.GetPrompt(),
		deliver:        job.GetDeliver(),
		failureDeliver: job.GetFailureDeliver(),
		timezone:       job.GetTimezone(),
		model:          job.GetModel(),
		provider:       job.GetProvider(),
		pinned:         job.GetPinned(),
		effort:         job.GetEffort(),
		speed:          job.GetSpeed(),
		skills:         strings.Join(job.GetSkills(), ", "),
		restricted:     job.GetRestricted(),
		toolsets:       strings.Join(job.GetToolsets(), ", "),
		workdir:        job.GetWorkdir(),
		writable:       strings.Join(job.GetWritable(), "\n"),
		continuity:     job.GetContinuity(),
		contextFrom:    strings.Join(ctxJobs, ", "),
		script:         job.GetScript(),
		interpreter:    job.GetInterpreter(),
		noAgent:        job.GetNoAgent(),
		monitor:        job.GetMonitor(),
		triageCriteria: job.GetTriage().GetCriteria(),
		triageThresh:   threshStr,
		triageFormat:   job.GetTriage().GetFormat(),
		repeatTimes:    repeatStr,
		catchUp:        job.GetCatchUp(),
		grace:          autoFormatDurationSecs(job.GetGrace()),
		limit:          autoFormatDurationSecs(job.GetLimit()),
		wrap:           job.GetWrap(),
		mirror:         job.GetMirror(),
		attach:         job.GetAttach(),
	}
}

// autoCronFormDialog creates or edits a cron job across all 31 Changes fields with tabbed sections.
var autoCronFormDialog = component.New(func(c *state.Ctx, p autoCronFormDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	initVals := autoCronFormInit(p.Edit)
	baseRef := state.UseRef(c, initVals)
	f, setF := state.UseState(c, initVals)
	tab, setTab := state.UseState(c, "basics")
	formErr, setFormErr := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	reqIDRef := state.UseRef(c, rand.Text())
	svcs := p.Runtime.Services()

	upd := func(fn func(*autoCronFormState)) {
		next := f
		fn(&next)
		reqIDRef.Current = rand.Text()
		setF(next)
		if formErr != "" {
			setFormErr("")
		}
	}

	submit := func() {
		if busy {
			return
		}
		if svcs == nil || svcs.Cron == nil {
			setFormErr("Cron service is unavailable.")
			return
		}
		sched := strings.TrimSpace(f.schedule)
		if sched == "" {
			setFormErr("Schedule is required.")
			setTab("basics")
			return
		}
		prompt := strings.TrimSpace(f.prompt)
		skills := autoParseCSV(f.skills)
		script := strings.TrimSpace(f.script)
		monitor := strings.TrimSpace(f.monitor)
		if p.Edit == nil && prompt == "" && len(skills) == 0 && !(f.noAgent && script != "") && monitor == "" {
			setFormErr("Enter a prompt, choose skills, configure a script without agent, or set a monitor.")
			setTab("basics")
			return
		}
		if f.noAgent && script == "" {
			setFormErr("Set a script path before enabling script-only delivery.")
			setTab("script")
			return
		}
		var repeatTimes int32
		if s := strings.TrimSpace(f.repeatTimes); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				setFormErr("Max runs must be a whole number (0 for unlimited).")
				setTab("limits")
				return
			}
			repeatTimes = int32(n)
		}
		graceSecs, ok := autoParseDurationSecs(f.grace)
		if !ok {
			setFormErr("Grace window must be a duration such as 10m or 600s.")
			setTab("limits")
			return
		}
		limitSecs, ok := autoParseDurationSecs(f.limit)
		if !ok {
			setFormErr("Time limit must be a duration such as 5m or 300s.")
			setTab("limits")
			return
		}
		var triageThresh int32
		if s := strings.TrimSpace(f.triageThresh); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 || n > 10 {
				setFormErr("Triage threshold must be a whole number from 0 to 10.")
				setTab("script")
				return
			}
			triageThresh = int32(n)
		}

		base := baseRef.Current
		editing := p.Edit != nil
		changes := &cronv1.Changes{}

		setStr := func(dst **string, cur, orig string) {
			cur, orig = strings.TrimSpace(cur), strings.TrimSpace(orig)
			if editing {
				if cur != orig {
					v := cur
					*dst = &v
				}
			} else if cur != "" {
				v := cur
				*dst = &v
			}
		}
		setBool := func(dst **bool, cur, orig bool) {
			if editing {
				if cur != orig {
					v := cur
					*dst = &v
				}
			} else if cur {
				v := cur
				*dst = &v
			}
		}

		if !editing || sched != strings.TrimSpace(base.schedule) {
			v := sched
			changes.Schedule = &v
		}
		if !editing || f.prompt != base.prompt {
			v := f.prompt
			changes.Prompt = &v
		}
		setStr(&changes.Name, f.name, base.name)
		setStr(&changes.Deliver, f.deliver, base.deliver)
		setStr(&changes.FailureDeliver, f.failureDeliver, base.failureDeliver)
		setStr(&changes.Timezone, f.timezone, base.timezone)
		setStr(&changes.Model, f.model, base.model)
		setStr(&changes.Provider, f.provider, base.provider)
		modelCleared := editing && strings.TrimSpace(base.model) != "" && strings.TrimSpace(f.model) == ""
		if strings.TrimSpace(f.model) == "" && (f.pinned != base.pinned || modelCleared || (!editing && f.pinned)) {
			v := f.pinned
			changes.Pinned = &v
		}
		setStr(&changes.Effort, f.effort, base.effort)
		setStr(&changes.Speed, f.speed, base.speed)
		setStr(&changes.Workdir, f.workdir, base.workdir)
		setStr(&changes.Script, f.script, base.script)
		setStr(&changes.Interpreter, f.interpreter, base.interpreter)
		setBool(&changes.NoAgent, f.noAgent, base.noAgent)
		setStr(&changes.Monitor, f.monitor, base.monitor)
		setBool(&changes.Continuity, f.continuity, base.continuity)
		setStr(&changes.CatchUp, f.catchUp, base.catchUp)
		setStr(&changes.Wrap, f.wrap, base.wrap)
		setStr(&changes.Mirror, f.mirror, base.mirror)
		setBool(&changes.Attach, f.attach, base.attach)

		origSkills := autoParseCSV(base.skills)
		if (!editing && len(skills) > 0) || (editing && !slices.Equal(skills, origSkills)) {
			changes.Skills = &cronv1.Names{Names: skills}
		}
		ctxJobs := autoParseCSV(f.contextFrom)
		origCtxJobs := autoParseCSV(base.contextFrom)
		if (!editing && len(ctxJobs) > 0) || (editing && !slices.Equal(ctxJobs, origCtxJobs)) {
			changes.ContextFrom = &cronv1.Names{Names: ctxJobs}
		}
		writable := autoParseLines(f.writable)
		origWritable := autoParseLines(base.writable)
		if (!editing && len(writable) > 0) || (editing && !slices.Equal(writable, origWritable)) {
			changes.Writable = &cronv1.Names{Names: writable}
		}
		toolsets := autoParseCSV(f.toolsets)
		origToolsets := autoParseCSV(base.toolsets)
		if (!editing && f.restricted) || (editing && (f.restricted != base.restricted || !slices.Equal(toolsets, origToolsets))) {
			ts := &cronv1.Toolsets{Restricted: f.restricted}
			if f.restricted {
				ts.Names = toolsets
			}
			changes.Toolsets = ts
		}
		triageChanged := strings.TrimSpace(f.triageCriteria) != strings.TrimSpace(base.triageCriteria) ||
			strings.TrimSpace(f.triageThresh) != strings.TrimSpace(base.triageThresh) ||
			f.triageFormat != base.triageFormat
		if (!editing && strings.TrimSpace(f.triageCriteria) != "") || (editing && triageChanged) {
			changes.Triage = &cronv1.Triage{
				Criteria:  strings.TrimSpace(f.triageCriteria),
				Threshold: triageThresh,
				Format:    f.triageFormat,
			}
		}
		if (!editing && repeatTimes > 0) || (editing && strings.TrimSpace(f.repeatTimes) != strings.TrimSpace(base.repeatTimes)) {
			v := repeatTimes
			changes.RepeatTimes = &v
		}
		if (!editing && graceSecs > 0) || (editing && strings.TrimSpace(f.grace) != strings.TrimSpace(base.grace)) {
			v := graceSecs
			changes.Grace = &v
		}
		if (!editing && limitSecs > 0) || (editing && strings.TrimSpace(f.limit) != strings.TrimSpace(base.limit)) {
			v := limitSecs
			changes.Limit = &v
		}
		if !editing && f.paused {
			v := true
			changes.Paused = &v
			if reason := strings.TrimSpace(f.pausedReason); reason != "" {
				changes.PausedReason = &reason
			}
		}

		cronSvc := svcs.Cron
		jobID := p.Edit.GetId()
		reqID := reqIDRef.Current
		fallbackName := strings.TrimSpace(f.name)
		setBusy(true)
		setFormErr("")
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := cronSvc.Save(bg, &cronv1.SaveRequest{
				Id:        jobID,
				Changes:   changes,
				RequestId: reqID,
			})
			if err != nil {
				setFormErr(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				p.OnNotice(autoCronSaveNotice("Saved cron job", resp, fallbackName))
			}
			p.OnClose()
		}()
	}

	formTabs := kit.SegmentedBar("cron-form-tab", []kit.SegmentOption{
		{Label: "Basics", Value: "basics"},
		{Label: "Model", Value: "model"},
		{Label: "Script", Value: "script"},
		{Label: "Limits", Value: "limits"},
		{Label: "Delivery", Value: "delivery"},
	}, tab, setTab)

	var body []element.Node
	if formErr != "" {
		body = append(body, autoErrorPanel(t, formErr))
	}

	threeWayOpts := []kit.SegmentOption{
		{Label: "Default", Value: ""},
		{Label: "On", Value: "on"},
		{Label: "Off", Value: "off"},
	}

	switch tab {
	case "model":
		body = append(body,
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Model (optional)", autoInput("cron-f-model", f.model, func(v string) { upd(func(s *autoCronFormState) { s.model = v }) }, "Default jobs model", false, nil)),
				),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Provider (optional)", autoInput("cron-f-provider", f.provider, func(v string) { upd(func(s *autoCronFormState) { s.provider = v }) }, "Default provider", false, nil)),
				),
			),
		)
		if strings.TrimSpace(f.model) == "" {
			body = append(body, autoSwitchRow(t, "cron-f-pinned", "Pin current main model", "Keep using today's main model even if the profile default changes.", f.pinned, func(v bool) { upd(func(s *autoCronFormState) { s.pinned = v }) }))
		}
		body = append(body,
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Reasoning effort", component.Input(component.InputProps{
						Suggestions: []string{"low", "medium", "high", "max"},
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "cron-f-effort", Width: style.Full, Elevation: style.Flat},
								Value: state.Bind(f.effort, func(v string) { upd(func(s *autoCronFormState) { s.effort = v }) }),
							},
							Placeholder: "Default",
						},
					})),
				),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Speed tier", component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "cron-f-speed", Width: style.Full},
							Value: state.Bind(f.speed, func(v string) { upd(func(s *autoCronFormState) { s.speed = v }) }),
						},
						Choices: component.Choices[string]{Options: []component.Choice[string]{
							{Item: component.Item{Label: "Default"}, Value: ""},
							{Item: component.Item{Label: "Normal"}, Value: "normal"},
							{Item: component.Item{Label: "Slow"}, Value: "slow"},
							{Item: component.Item{Label: "Fast"}, Value: "fast"},
							{Item: component.Item{Label: "Ultrafast"}, Value: "ultrafast"},
						}},
					})),
				),
			),
			autoField(t, "Skills (comma-separated)", autoGrowInput("cron-f-skills", f.skills, func(v string) { upd(func(s *autoCronFormState) { s.skills = v }) }, "e.g. git, summarize", false, nil)),
			autoSwitchRow(t, "cron-f-restricted", "Restrict toolsets", "Allow only the toolsets listed below (empty disables all tools).", f.restricted, func(v bool) { upd(func(s *autoCronFormState) { s.restricted = v }) }),
		)
		if f.restricted {
			body = append(body, autoField(t, "Allowed toolsets (comma-separated)", autoGrowInput("cron-f-toolsets", f.toolsets, func(v string) { upd(func(s *autoCronFormState) { s.toolsets = v }) }, "e.g. web, files", false, nil)))
		}
		var otherJobs []*cronv1.Job
		knownIDs := map[string]bool{}
		for _, jb := range p.AllJobs {
			if jb.GetId() != p.Edit.GetId() {
				otherJobs = append(otherJobs, jb)
				knownIDs[jb.GetId()] = true
			}
		}
		selectedCtx := autoParseCSV(f.contextFrom)
		hasUnknownCtx := false
		for _, id := range selectedCtx {
			if !knownIDs[id] {
				hasUnknownCtx = true
				break
			}
		}
		var ctxCtrl element.Node
		var ctxExtra []element.Node
		if len(otherJobs) > 0 {
			var boxes []element.Node
			for _, jbItem := range otherJobs {
				jb := jbItem
				jid := jb.GetId()
				boxes = append(boxes, component.Checkbox(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "cron-f-ctx-" + jid, Label: cronJobTitle(jb)},
						Value: state.Bind(slices.Contains(selectedCtx, jid), func(on bool) {
							upd(func(s *autoCronFormState) {
								cur := autoParseCSV(s.contextFrom)
								cur = slices.DeleteFunc(cur, func(x string) bool { return x == jid })
								if on {
									cur = append(cur, jid)
								}
								s.contextFrom = strings.Join(cur, ", ")
							})
						}),
					},
				}))
			}
			ctxCtrl = component.Row(component.Props{Width: style.Full, Gap: 2, FlexWrap: style.On, AlignItems: style.Center, FlexShrink: style.Off}, boxes...)
			if hasUnknownCtx {
				ctxExtra = append(ctxExtra, autoGrowInput("cron-f-ctx", f.contextFrom, func(v string) { upd(func(s *autoCronFormState) { s.contextFrom = v }) }, "Job IDs", false, nil))
			}
		} else {
			ctxCtrl = autoGrowInput("cron-f-ctx", f.contextFrom, func(v string) { upd(func(s *autoCronFormState) { s.contextFrom = v }) }, "Job IDs (comma-separated)", false, nil)
		}
		body = append(body,
			autoSwitchRow(t, "cron-f-continuity", "Include previous output", "Pass this job's last output into each run.", f.continuity, func(v bool) { upd(func(s *autoCronFormState) { s.continuity = v }) }),
			autoField(t, "Context from other jobs", ctxCtrl, ctxExtra...),
			autoField(t, "Working directory (optional)", autoGrowInput("cron-f-workdir", f.workdir, func(v string) { upd(func(s *autoCronFormState) { s.workdir = v }) }, "Profile default directory", false, nil)),
			autoField(t, "Writable folders (one per line)", autoTextArea("cron-f-writable", f.writable, func(v string) { upd(func(s *autoCronFormState) { s.writable = v }) }, "/path/to/writable/dir", 2, false)),
		)

	case "script":
		body = append(body,
			autoField(t, "Script (in profile scripts folder)", autoGrowInput("cron-f-script", f.script, func(v string) { upd(func(s *autoCronFormState) { s.script = v }) }, "e.g. check.py", false, nil)),
			autoField(t, "Interpreter (optional)", autoInput("cron-f-interp", f.interpreter, func(v string) { upd(func(s *autoCronFormState) { s.interpreter = v }) }, "Inferred from file extension", false, nil)),
			autoSwitchRow(t, "cron-f-noagent", "Deliver script output without agent", "Send the script's stdout directly without invoking a model.", f.noAgent, func(v bool) { upd(func(s *autoCronFormState) { s.noAgent = v }) }),
			autoField(t, "Monitor URL or script (optional)", autoGrowInput("cron-f-monitor", f.monitor, func(v string) { upd(func(s *autoCronFormState) { s.monitor = v }) }, "https://example.com/status", false, nil)),
			autoField(t, "Triage criteria (optional)", autoTextArea("cron-f-triage", f.triageCriteria, func(v string) { upd(func(s *autoCronFormState) { s.triageCriteria = v }) }, "Score JSON items from the script and keep only matching entries...", 2, false)),
		)
		if strings.TrimSpace(f.triageCriteria) != "" {
			body = append(body,
				component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
					component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
						autoField(t, "Threshold (0-10)", autoInput("cron-f-thresh", f.triageThresh, func(v string) { upd(func(s *autoCronFormState) { s.triageThresh = v }) }, "7", false, nil)),
					),
					component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
						autoField(t, "Output format", kit.SegmentedBar("cron-f-tformat", []kit.SegmentOption{
							{Label: "Text", Value: ""},
							{Label: "JSON", Value: "json"},
						}, f.triageFormat, func(v string) { upd(func(s *autoCronFormState) { s.triageFormat = v }) })),
					),
				),
			)
		}

	case "limits":
		body = append(body,
			autoField(t, "Time zone (IANA, optional)",
				autoInput("cron-f-tz", f.timezone, func(v string) { upd(func(s *autoCronFormState) { s.timezone = v }) }, "e.g. America/New_York", false, nil),
				cronPreview(cronPreviewProps{Runtime: p.Runtime, Schedule: f.schedule, Timezone: f.timezone, Job: p.Edit.GetId()}),
			),
			autoField(t, "Max runs (0 for unlimited)", autoInput("cron-f-repeat", f.repeatTimes, func(v string) { upd(func(s *autoCronFormState) { s.repeatTimes = v }) }, "Unlimited", false, nil)),
			autoField(t, "Missed runs while offline", kit.SegmentedBar("cron-f-catchup", []kit.SegmentOption{
				{Label: "Default", Value: ""},
				{Label: "Run", Value: "run"},
				{Label: "Skip", Value: "skip"},
			}, f.catchUp, func(v string) { upd(func(s *autoCronFormState) { s.catchUp = v }) })),
			component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Grace window (optional)", autoInput("cron-f-grace", f.grace, func(v string) { upd(func(s *autoCronFormState) { s.grace = v }) }, "e.g. 10m or 600s", false, nil)),
				),
				component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, Gap: 0},
					autoField(t, "Time limit (optional)", autoInput("cron-f-limit", f.limit, func(v string) { upd(func(s *autoCronFormState) { s.limit = v }) }, "e.g. 5m or 300s", false, nil)),
				),
			),
		)

	case "delivery":
		body = append(body,
			autoField(t, "Send errors to (optional)",
				autoGrowInput("cron-f-faildel", f.failureDeliver, func(v string) { upd(func(s *autoCronFormState) { s.failureDeliver = v }) }, "Leave blank to use the main output target", false, nil),
				component.Text("Where run errors go: inbox, notice, room, or file:~/path.md", style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
				deliverCheck(deliverCheckProps{Runtime: p.Runtime, Addresses: f.failureDeliver}),
			),
			autoField(t, "Include job title header", kit.SegmentedBar("cron-f-wrap", threeWayOpts, f.wrap, func(v string) { upd(func(s *autoCronFormState) { s.wrap = v }) })),
			autoField(t, "Mirror into receiving chat", kit.SegmentedBar("cron-f-mirror", threeWayOpts, f.mirror, func(v string) { upd(func(s *autoCronFormState) { s.mirror = v }) })),
			autoSwitchRow(t, "cron-f-attach", "Share one persistent session", "Reuse the same session across runs instead of starting a new one each time.", f.attach, func(v bool) { upd(func(s *autoCronFormState) { s.attach = v }) }),
		)

	default:
		body = append(body,
			autoField(t, "Name (optional)", autoInput("cron-new-name", f.name, func(v string) { upd(func(s *autoCronFormState) { s.name = v }) }, "e.g. Morning briefing", true, nil)),
			autoField(t, "Schedule",
				autoInput("cron-new-sched", f.schedule, func(v string) { upd(func(s *autoCronFormState) { s.schedule = v }) }, "every 2h or 0 9 * * 1-5", false, nil),
				cronPreview(cronPreviewProps{Runtime: p.Runtime, Schedule: f.schedule, Timezone: f.timezone, Job: p.Edit.GetId()}),
			),
			autoField(t, "Prompt", autoTextArea("cron-new-prompt", f.prompt, func(v string) { upd(func(s *autoCronFormState) { s.prompt = v }) }, "What should the agent do on each run?", 4, false)),
			autoField(t, "Send output to (optional)",
				autoGrowInput("cron-new-deliver", f.deliver, func(v string) { upd(func(s *autoCronFormState) { s.deliver = v }) }, "Leave blank for inbox, or enter notice, room, or file:~/digest.md", false, submit),
				component.Text("Where each run's result goes: inbox, notice, room, or file:~/path.md", style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
				deliverCheck(deliverCheckProps{Runtime: p.Runtime, Addresses: f.deliver}),
			),
		)
		if p.Edit == nil {
			body = append(body, autoSwitchRow(t, "cron-f-paused", "Start paused", "Create the job paused until you resume it.", f.paused, func(v bool) { upd(func(s *autoCronFormState) { s.paused = v }) }))
			if f.paused {
				body = append(body, autoField(t, "Pause reason (optional)", autoGrowInput("cron-f-preason", f.pausedReason, func(v string) { upd(func(s *autoCronFormState) { s.pausedReason = v }) }, "Waiting for review", false, submit)))
			}
		}
	}

	title := "New cron job"
	subtitle := "Configure a scheduled prompt or script"
	if p.Edit != nil {
		title = "Edit cron job"
		subtitle = "Update schedule, prompt, or delivery settings"
	}
	submitLbl := "Save cron job"
	if busy {
		submitLbl = "Saving..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "cron-new-modal",
		Title:     title,
		Subtitle:  subtitle,
		SubHeader: formTabs,
		MaxWidth:  78,
		OnClose:   p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("cron-new-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("cron-new-submit", submitLbl, style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type autoCronActionReq struct {
	Job  *cronv1.Job
	Kind string // "run_note", "pause_until", "resume_at", "rearm", "cancel"
}

type autoCronActionDialogProps struct {
	Runtime  *rt.Runtime
	Action   autoCronActionReq
	OnClose  func()
	OnNotice func(string)
}

// autoCronActionDialog collects optional context, time, or reason for cron job actions.
var autoCronActionDialog = component.New(func(c *state.Ctx, p autoCronActionDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	val1, setVal1 := state.UseState(c, "")
	val2, setVal2 := state.UseState(c, "")
	formErr, setFormErr := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	reqIDRef := state.UseRef(c, rand.Text())
	svcs := p.Runtime.Services()
	job := p.Action.Job
	title := cronJobTitle(job)

	submit := func() {
		if busy {
			return
		}
		if svcs == nil || svcs.Cron == nil {
			setFormErr("Cron service is unavailable.")
			return
		}
		cronSvc := svcs.Cron
		reqID := reqIDRef.Current
		v1 := strings.TrimSpace(val1)
		v2 := strings.TrimSpace(val2)
		if (p.Action.Kind == "pause_until" || p.Action.Kind == "resume_at") && v1 == "" {
			setFormErr("Enter a time or duration (for example, 3h, 9am, or 2026-12-02T09:00).")
			return
		}
		setBusy(true)
		setFormErr("")
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			var resp *cronv1.JobResponse
			var err error
			var fallback string
			switch p.Action.Kind {
			case "run_note":
				resp, err = cronSvc.Run(bg, &cronv1.RunRequest{Id: job.GetId(), Context: v1, RequestId: reqID})
				fallback = "Started " + title
			case "pause_until":
				resp, err = cronSvc.Pause(bg, &cronv1.JobRequest{Id: job.GetId(), Until: v1, Reason: v2})
				fallback = "Paused " + title
			case "resume_at":
				resp, err = cronSvc.Resume(bg, &cronv1.ResumeRequest{Id: job.GetId(), Until: v1, RequestId: reqID})
				fallback = "Scheduled resume for " + title
			case "rearm":
				resp, err = cronSvc.Resume(bg, &cronv1.ResumeRequest{Id: job.GetId(), Until: v1, RequestId: reqID})
				fallback = "Scheduled " + title + " again"
			case "cancel":
				resp, err = cronSvc.Cancel(bg, &cronv1.JobRequest{Id: job.GetId(), Reason: v1})
				fallback = "Canceled " + title
			}
			if err != nil {
				setFormErr(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				msg := strings.TrimSpace(resp.GetMessage())
				if msg == "" {
					msg = fallback
				}
				if resp.GetFailure() != "" {
					msg = autoMeta(msg, resp.GetFailure())
				}
				p.OnNotice(msg)
			}
			p.OnClose()
		}()
	}

	var modalTitle, modalSub, submitLbl string
	submitTone := style.Primary
	var body []element.Node
	if formErr != "" {
		body = append(body, autoErrorPanel(t, formErr))
	}
	switch p.Action.Kind {
	case "run_note":
		modalTitle, modalSub, submitLbl = "Run "+title, "Send a one-time note for this run only", "Run now"
		body = append(body, autoField(t, "One-time context (optional)", autoTextArea("cron-act-v1", val1, setVal1, "Extra instructions for this run...", 3, true)))
	case "pause_until":
		modalTitle, modalSub, submitLbl = "Pause "+title, "Automatically resume at a later time", "Pause"
		body = append(body,
			autoField(t, "Resume at", autoInput("cron-act-v1", val1, setVal1, "e.g. 3h, 9am, or 2026-12-02T09:00", true, nil)),
			autoField(t, "Reason (optional)", autoGrowInput("cron-act-v2", val2, setVal2, "Why this job is paused", false, submit)),
		)
	case "resume_at":
		modalTitle, modalSub, submitLbl = "Schedule resume for "+title, "Resume this paused job at a specific time", "Schedule resume"
		body = append(body, autoField(t, "Resume at", autoInput("cron-act-v1", val1, setVal1, "e.g. 3h, 9am, or 2026-12-02T09:00", true, submit)))
	case "rearm":
		modalTitle, modalSub, submitLbl = "Schedule "+title+" again", "Leave time empty to run immediately", "Schedule again"
		body = append(body, autoField(t, "Run at (optional)", autoInput("cron-act-v1", val1, setVal1, "Empty for now, or 3h / 9am / timestamp", true, submit)))
	case "cancel":
		modalTitle, modalSub, submitLbl, submitTone = "Cancel "+title+"?", "Stop the currently running execution", "Cancel run", style.Danger
		body = append(body, autoField(t, "Reason (optional)", autoGrowInput("cron-act-v1", val1, setVal1, "Recorded in run history", true, submit)))
	}
	if busy {
		submitLbl = "Working..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "cron-action-modal",
		Title:    modalTitle,
		Subtitle: modalSub,
		MaxWidth: 60,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("cron-act-cancel", "Close", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("cron-act-submit", submitLbl, submitTone, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type cronJobDialogProps struct {
	Runtime       *rt.Runtime
	Job           *cronv1.Job
	OnOpenRun     func(autoRunRef)
	OnOpenSession func(string)
	OnEdit        func(*cronv1.Job)
	OnClose       func()
	OnNotice      func(string)
}

// cronNoteEdit is the note being added, or changed when From is set.
type cronNoteEdit struct {
	From  string
	Key   string
	Value string
}

// cronJobDialog shows the overview, runs, outputs, notes, and incidents of one cron job.
var cronJobDialog = component.New(func(c *state.Ctx, p cronJobDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	jobID := p.Job.GetId()
	tab, setTab := state.UseState(c, "runs")
	runsStatus, setRunsStatus := state.UseState(c, "")
	rev, bumpRev := state.UseReducer(c, func(n, _ int) int { return n + 1 }, 0)
	loadErr, setLoadErr := state.UseState(c, "")
	noteErr, setNoteErr := state.UseState(c, "")
	limit, setLimit := state.UseState(c, cronRunsPage)
	attempts, setAttempts := state.UseState[*runnerv1.AttemptsResponse](c, nil)
	runs, setRuns := state.UseState[*runnerv1.RunsResponse](c, nil)
	outputs, setOutputs := state.UseState[*cronv1.OutputsResponse](c, nil)
	outputText, setOutputText := state.UseState[*cronv1.OutputResponse](c, nil)
	notes, setNotes := state.UseState[*cronv1.NotesResponse](c, nil)
	noteEdit, setNoteEdit := state.UseState[*cronNoteEdit](c, nil)
	noteRemove, setNoteRemove := state.UseState(c, "")
	incidents, setIncidents := state.UseState[*cronv1.IncidentsResponse](c, nil)
	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		setLoadErr("")
		setNoteErr("")
		setOutputText(nil)
		setNoteEdit(nil)
		setNoteRemove("")
		setAttempts(nil)
		setRuns(nil)
		setOutputs(nil)
		setNotes(nil)
		setIncidents(nil)
		return nil
	}, state.On(jobID))

	// Key data refreshes on stable job-activity primitives rather than pointer identity so ticks
	// on other jobs never cancel in-flight RPCs or clear note-editor errors.
	var lastRunSec int64
	if p.Job.GetLastRun() != nil {
		lastRunSec = p.Job.GetLastRun().GetSeconds()
	}
	jobRunning := p.Job.GetRunning()
	jobStreak := p.Job.GetFailureStreak()
	jobState := p.Job.GetState()

	state.UseEffect(c, func() state.Cleanup {
		if tab == "overview" {
			return nil
		}
		if svcs == nil || svcs.Cron == nil || svcs.Runner == nil {
			return nil
		}
		cronSvc := svcs.Cron
		runnerSvc := svcs.Runner
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		go func() {
			defer cancel()
			var err error
			switch tab {
			case "outputs":
				var resp *cronv1.OutputsResponse
				if resp, err = cronSvc.Outputs(bg, &cronv1.JobRequest{Id: jobID}); err == nil {
					setOutputs(resp)
				}
			case "notes":
				var resp *cronv1.NotesResponse
				if resp, err = cronSvc.Notes(bg, &cronv1.JobRequest{Id: jobID}); err == nil {
					setNotes(resp)
				}
			case "incidents":
				var resp *cronv1.IncidentsResponse
				if resp, err = cronSvc.Incidents(bg, &cronv1.IncidentsRequest{Job: jobID}); err == nil {
					setIncidents(resp)
				}
			default:
				// Runs lists only runs with a session, so script runs come from the attempts.
				var att *runnerv1.AttemptsResponse
				if att, err = runnerSvc.Attempts(bg, &runnerv1.AttemptsRequest{
					Source: "cron",
					Origin: jobID,
					Kind:   "run",
					Status: runsStatus,
					Limit:  int32(limit),
				}); err != nil {
					break
				}
				var resp *runnerv1.RunsResponse
				if resp, err = runnerSvc.Runs(bg, &runnerv1.RunsRequest{Source: "cron", Origin: jobID, Limit: int32(limit)}); err == nil {
					setRuns(resp)
					setAttempts(att)
				}
			}
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
			} else {
				setLoadErr("")
			}
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, jobID, tab, runsStatus, limit, rev, lastRunSec, jobRunning, jobStreak, jobState))

	openOutput := func(path string) {
		if svcs == nil || svcs.Cron == nil {
			return
		}
		cronSvc := svcs.Cron
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := cronSvc.Output(bg, &cronv1.OutputRequest{Id: jobID, Path: path})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			setOutputText(resp)
		}()
	}
	saveNote := func(req *cronv1.NoteRequest) {
		if svcs == nil || svcs.Cron == nil {
			setNoteErr("Cron service is unavailable.")
			return
		}
		cronSvc := svcs.Cron
		req.RequestId = rand.Text()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := cronSvc.Note(bg, req)
			if err != nil {
				setNoteErr(rt.DescribeError(err).Message)
				return
			}
			setNoteErr("")
			setNotes(resp)
			setNoteEdit(nil)
		}()
	}

	var subHeader element.Node
	if noteEdit == nil {
		subHeader = kit.SegmentedBar("cron-tab", []kit.SegmentOption{
			{Label: "Overview", Value: "overview"},
			{Label: "Runs", Value: "runs"},
			{Label: "Outputs", Value: "outputs"},
			{Label: "Notes", Value: "notes"},
			{Label: "Incidents", Value: "incidents"},
		}, tab, func(v string) {
			setTab(v)
			setLoadErr("")
			setNoteErr("")
			setOutputText(nil)
			setNoteEdit(nil)
		})
	}

	var body []element.Node
	if loadErr != "" && noteEdit == nil {
		body = append(body, autoErrorPanel(t, loadErr))
	}

	var footerLeft element.Node
	if svcs != nil && svcs.Cron != nil && noteEdit == nil && outputText == nil {
		cronSvc := svcs.Cron
		jb := p.Job
		jbTitle := cronJobTitle(jb)
		acts := jb.GetActions()
		canAct := func(name string) bool {
			if len(acts) == 0 {
				switch name {
				case "run":
					return !jb.GetRunning()
				case "pause":
					return !strings.EqualFold(jb.GetState(), "paused") && !strings.EqualFold(jb.GetState(), "completed")
				case "resume":
					return strings.EqualFold(jb.GetState(), "paused")
				}
				return false
			}
			return slices.Contains(acts, name)
		}
		var quickBtns []element.Node
		if !jb.GetRunning() && canAct("run") {
			quickBtns = append(quickBtns, kit.SecondaryBtn("cron-job-run", "Run now", style.ToneAuto, func() {
				reqID := rand.Text()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := cronSvc.Run(bg, &cronv1.RunRequest{Id: jobID, RequestId: reqID})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						msg := strings.TrimSpace(resp.GetMessage())
						if msg == "" {
							msg = "Started " + jbTitle
						}
						if resp.GetFailure() != "" {
							msg = autoMeta(msg, resp.GetFailure())
						}
						p.OnNotice(msg)
					}
					bumpRev(0)
				}()
			}))
		}
		if canAct("resume") {
			quickBtns = append(quickBtns, kit.SecondaryBtn("cron-job-resume", "Resume", style.ToneAuto, func() {
				reqID := rand.Text()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := cronSvc.Resume(bg, &cronv1.ResumeRequest{Id: jobID, RequestId: reqID})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						msg := strings.TrimSpace(resp.GetMessage())
						if msg == "" {
							msg = "Resumed " + jbTitle
						}
						p.OnNotice(msg)
					}
				}()
			}))
		} else if canAct("pause") {
			quickBtns = append(quickBtns, kit.SecondaryBtn("cron-job-pause", "Pause", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := cronSvc.Pause(bg, &cronv1.JobRequest{Id: jobID})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						msg := strings.TrimSpace(resp.GetMessage())
						if msg == "" {
							msg = "Paused " + jbTitle
						}
						p.OnNotice(msg)
					}
				}()
			}))
		}
		if len(quickBtns) > 0 {
			footerLeft = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, quickBtns...)
		}
	}

	var actions []element.Node
	if p.Job.GetSession() != "" && p.OnOpenSession != nil {
		actions = append(actions, kit.SecondaryBtn("cron-job-chat", "Open chat", style.ToneAuto, func() {
			p.OnClose()
			p.OnOpenSession(p.Job.GetSession())
		}))
	}
	if p.OnEdit != nil {
		actions = append(actions, kit.SecondaryBtn("cron-job-edit", "Edit job", style.ToneAuto, func() { p.OnEdit(p.Job) }))
	}
	actions = append(actions, kit.PrimaryBtn("cron-job-done", "Done", style.Primary, p.OnClose))

	switch {
	case tab == "overview":
		jb := p.Job
		if errTxt := strings.TrimSpace(jb.GetLastError()); errTxt != "" {
			body = append(body, autoErrorPanel(t, "Last run error: "+errTxt))
		}
		if delErr := strings.TrimSpace(jb.GetLastDeliveryError()); delErr != "" {
			body = append(body, autoWarnPanel(t, "Delivery error: "+delErr))
		}
		if fireErr := strings.TrimSpace(jb.GetLastFireError()); fireErr != "" {
			when := ""
			if jb.GetLastFireErrorAt() != nil {
				when = " (" + autoTime(jb.GetLastFireErrorAt()) + ")"
			}
			body = append(body, autoWarnPanel(t, "Last due run held"+when+": "+fireErr))
		}
		if jb.GetHeldUntil() != nil {
			body = append(body, autoWarnPanel(t, fmt.Sprintf("Held by provider %s until %s.", jb.GetHeldBy(), autoTime(jb.GetHeldUntil()))))
		}
		if jb.GetRetryAt() != nil {
			cause := strings.ReplaceAll(jb.GetRetryCause(), "_", " ")
			body = append(body, autoWarnPanel(t, autoMeta(
				fmt.Sprintf("Retry %d/%d scheduled for %s", jb.GetRetryAttempt(), jb.GetRetries(), autoTime(jb.GetRetryAt())),
				cause,
			)))
		}
		if jb.GetPausedReason() != "" || jb.GetResumeAt() != nil {
			msg := autoMeta("Paused", jb.GetPausedReason())
			if jb.GetResumeAt() != nil {
				msg = autoMeta(msg, "resumes "+autoTime(jb.GetResumeAt()))
			}
			body = append(body, autoWarnPanel(t, msg))
		}
		if jb.GetQueued() != nil {
			body = append(body, autoWarnPanel(t, "Another run is queued (requested "+autoTime(jb.GetQueued())+")."))
		}
		if prompt := strings.TrimSpace(jb.GetPrompt()); prompt != "" {
			body = append(body,
				component.Text("Prompt", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
				component.Box(component.Props{Width: style.Full, Elevation: style.Flat, Padding: style.Edges{Top: 1, Bottom: 1, Left: 2, Right: 2}, FlexShrink: style.Off},
					component.Text(prompt, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
				),
				kit.Hairline(t, 1),
			)
		}
		var nextList []string
		for _, ts := range jb.GetNextRuns() {
			nextList = append(nextList, autoTime(ts))
		}
		if len(nextList) == 0 && jb.GetNextRun() != nil {
			nextList = append(nextList, autoTime(jb.GetNextRun()))
		}
		var infoRows []element.Node
		infoRows = append(infoRows, kit.ListRow(t, "Schedule", autoMeta(jb.GetState(), jb.GetTimezone()), cmp.Or(jb.GetSchedule(), jb.GetMeaning())))
		if len(nextList) > 0 {
			infoRows = append(infoRows, kit.ListRow(t, "Upcoming runs", "", strings.Join(nextList, " · ")))
		}
		if jb.GetLastRun() != nil || jb.GetLastStatus() != "" || jb.GetLastSaid() != "" {
			streak := ""
			if jb.GetFailureStreak() > 0 {
				streak = kit.Plural(int(jb.GetFailureStreak()), "consecutive failure", "consecutive failures")
			}
			infoRows = append(infoRows, kit.ListRow(t, "Last run", autoMeta(autoTime(jb.GetLastRun()), jb.GetLastStatus(), streak), jb.GetLastSaid()))
		}
		delMeta := cmp.Or(jb.GetDeliverShown(), jb.GetDeliver())
		if jb.GetFailureDeliverShown() != "" && jb.GetFailureDeliverShown() != jb.GetDeliverShown() {
			delMeta = autoMeta(delMeta, "failures → "+jb.GetFailureDeliverShown())
		}
		var delFlags []string
		if jb.GetWrap() != "" {
			delFlags = append(delFlags, "header "+jb.GetWrap())
		}
		if jb.GetMirror() != "" {
			delFlags = append(delFlags, "mirror "+jb.GetMirror())
		}
		if jb.GetAttach() {
			delFlags = append(delFlags, "shared session")
		}
		infoRows = append(infoRows, kit.ListRow(t, "Delivery", strings.Join(delFlags, " · "), delMeta))

		modelLine := autoMeta(jb.GetProvider(), jb.GetModel())
		if modelLine == "" && jb.GetPinned() {
			modelLine = "Pinned to main model"
		}
		if modelLine != "" || jb.GetEffort() != "" || jb.GetSpeed() != "" {
			infoRows = append(infoRows, kit.ListRow(t, "Model", autoMeta(jb.GetEffort(), jb.GetSpeed()), modelLine))
		}
		if jb.GetScript() != "" || jb.GetMonitor() != "" {
			var sParts []string
			if jb.GetScript() != "" {
				sParts = append(sParts, "script: "+jb.GetScript())
			}
			if jb.GetInterpreter() != "" {
				sParts = append(sParts, "interpreter: "+jb.GetInterpreter())
			}
			if jb.GetNoAgent() {
				sParts = append(sParts, "no agent")
			}
			if jb.GetMonitor() != "" {
				sParts = append(sParts, "monitor: "+jb.GetMonitor())
			}
			if jb.GetTriage().GetCriteria() != "" {
				thresh := jb.GetTriage().GetThreshold()
				if thresh <= 0 {
					thresh = 7
				}
				format := strings.TrimSpace(jb.GetTriage().GetFormat())
				if format == "" {
					format = "text"
				}
				sParts = append(sParts, fmt.Sprintf("triage >= %d (%s)", thresh, format))
			}
			infoRows = append(infoRows, kit.ListRow(t, "Monitor", "", strings.Join(sParts, " · ")))
		}
		var toolParts []string
		if len(jb.GetSkills()) > 0 {
			toolParts = append(toolParts, "skills: "+strings.Join(jb.GetSkills(), ", "))
		}
		if jb.GetRestricted() {
			if len(jb.GetToolsets()) == 0 {
				toolParts = append(toolParts, "toolsets: none")
			} else {
				toolParts = append(toolParts, "toolsets: "+strings.Join(jb.GetToolsets(), ", "))
			}
		}
		if jb.GetContinuity() {
			toolParts = append(toolParts, "includes previous output")
		}
		if len(jb.GetContextFrom()) > 0 {
			toolParts = append(toolParts, "context from: "+strings.Join(jb.GetContextFrom(), ", "))
		}
		if jb.GetWorkdir() != "" {
			toolParts = append(toolParts, "dir: "+jb.GetWorkdir())
		}
		if len(jb.GetWritable()) > 0 {
			toolParts = append(toolParts, "writable: "+strings.Join(jb.GetWritable(), ", "))
		}
		if len(toolParts) > 0 {
			infoRows = append(infoRows, kit.ListRow(t, "Workspace", "", strings.Join(toolParts, "\n")))
		}
		var limParts []string
		if jb.GetRepeatTimes() > 0 {
			limParts = append(limParts, fmt.Sprintf("max %s", kit.Plural(int(jb.GetRepeatTimes()), "run", "runs")))
		}
		if jb.GetCatchUp() != "" {
			limParts = append(limParts, "missed runs: "+jb.GetCatchUp())
		}
		if jb.GetGrace() > 0 {
			limParts = append(limParts, "grace: "+autoFormatDurationSecs(jb.GetGrace()))
		}
		if jb.GetLimit() > 0 {
			limParts = append(limParts, "limit: "+autoFormatDurationSecs(jb.GetLimit()))
		}
		if jb.GetCreated() != nil {
			limParts = append(limParts, "created "+autoTime(jb.GetCreated()))
		}
		if len(limParts) > 0 {
			infoRows = append(infoRows, kit.ListRow(t, "Limits", "", strings.Join(limParts, " · ")))
		}
		if rowsNode := autoDialogRows(t, infoRows...); rowsNode != nil {
			body = append(body, rowsNode)
		}

	case tab == "runs":
		body = append(body,
			kit.SegmentedBar("cron-runs-filter", []kit.SegmentOption{
				{Label: "All", Value: ""},
				{Label: "Completed", Value: "completed"},
				{Label: "Failed", Value: "failed"},
				{Label: "Missed", Value: "missed"},
			}, runsStatus, func(v string) {
				setRunsStatus(v)
				setLimit(cronRunsPage)
			}),
			kit.Hairline(t, 1),
		)
		if attempts == nil {
			if loadErr == "" {
				body = append(body, kit.LoadingRow(t, "Loading runs..."))
			}
			break
		}
		runSessions := map[string]string{}
		for _, item := range runs.GetRuns() {
			if sid := item.GetSession().GetId(); sid != "" {
				runSessions[item.GetAttempt().GetRun()] = sid
			}
		}
		var rows []element.Node
		for _, item := range attempts.GetAttempts() {
			a := item
			when := a.GetStarted()
			if when == nil {
				when = a.GetClaimed()
			}
			sess := cmp.Or(a.GetSession(), runSessions[a.GetRun()])
			rows = append(rows, kit.DotListRow(t, autoStateDot(t, a.GetStatus()), autoTime(when),
				autoMeta(a.GetStatus(), autoDuration(a.GetStarted(), a.GetFinished())), a.GetError(),
				kit.SecondaryBtn("cron-hist-"+a.GetId(), "Details", style.ToneAuto, func() {
					p.OnOpenRun(autoRunRef{Run: a.GetRun(), Session: sess, Title: cronJobTitle(p.Job)})
				})))
		}
		if len(rows) == 0 {
			if runsStatus != "" {
				body = append(body, kit.EmptyState(t, "No "+runsStatus+" runs", "", nil))
			} else {
				body = append(body, kit.EmptyState(t, "No runs yet", "", nil))
			}
		} else {
			body = append(body, autoDialogRows(t, rows...))
			if int(attempts.GetTotal()) > limit && limit < 500 {
				body = append(body, component.Row(component.Props{}, kit.SecondaryBtn("cron-runs-more", "Load more", style.ToneAuto, func() { setLimit(min(limit*2, 500)) })))
			}
		}

	case tab == "outputs" && outputText != nil:
		txt := outputText.GetText()
		footerLeft = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			kit.SecondaryBtn("cron-out-back", "Back", style.ToneAuto, func() { setOutputText(nil) }),
			kit.SecondaryBtn("cron-out-copy", "Copy", style.ToneAuto, func() {
				if curApp != nil {
					_ = curApp.Clipboard().Write(txt)
				}
				if p.OnNotice != nil {
					p.OnNotice("Output copied")
				}
			}),
		)
		body = append(body, component.Markdown(component.MarkdownProps{
			Props:    component.Props{ID: "cron-out-text", Width: style.Full},
			Content:  txt,
			WrapCode: true,
		}))
	case tab == "outputs" && outputs != nil:
		var rows []element.Node
		for i, item := range outputs.GetOutputs() {
			out := item
			rows = append(rows, kit.ListRow(t, autoTime(out.GetAt()), kit.FormatBytes(out.GetSize()), "",
				kit.SecondaryBtn(fmt.Sprintf("cron-out-%d", i), "View", style.ToneAuto, func() { openOutput(out.GetPath()) })))
		}
		if len(rows) == 0 {
			body = append(body, kit.EmptyState(t, "No saved outputs", "", nil))
		} else {
			body = append(body, autoDialogRows(t, rows...))
		}

	case tab == "notes" && noteEdit != nil:
		edit := *noteEdit
		if noteErr != "" {
			body = append(body, autoErrorPanel(t, noteErr))
		}
		submit := func() {
			key, value := strings.TrimSpace(edit.Key), strings.TrimSpace(edit.Value)
			if key == "" || value == "" {
				setNoteErr("Key and value are required.")
				return
			}
			req := &cronv1.NoteRequest{Id: jobID, Key: key, Value: value}
			if edit.From != "" && edit.From != key {
				req.From = edit.From
			}
			saveNote(req)
		}
		actions = []element.Node{
			kit.SecondaryBtn("cron-note-cancel", "Cancel", style.ToneAuto, func() {
				setNoteErr("")
				setNoteEdit(nil)
			}),
			kit.PrimaryBtn("cron-note-save", "Save note", style.Primary, submit),
		}
		body = append(body,
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Key", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "cron-note-key", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(edit.Key, func(v string) { setNoteEdit(&cronNoteEdit{From: edit.From, Key: v, Value: edit.Value}) }),
						},
						Placeholder: "e.g. last_seen",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Value", style.Style{FG: t.FGSecondary}),
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:      "cron-note-value",
					Value:   state.Bind(edit.Value, func(v string) { setNoteEdit(&cronNoteEdit{From: edit.From, Key: edit.Key, Value: v}) }),
					MinRows: 4,
					MaxRows: 10,
					InModal: true,
				}),
			),
		)
	case tab == "notes" && notes != nil:
		if noteErr != "" {
			body = append(body, autoErrorPanel(t, noteErr))
		}
		actions = append([]element.Node{kit.SecondaryBtn("cron-note-new", "+ New note", style.ToneAuto, func() {
			setNoteErr("")
			setNoteEdit(&cronNoteEdit{})
		})}, actions...)
		var rows []element.Node
		for _, k := range slices.Sorted(maps.Keys(notes.GetNotes())) {
			key, value := k, notes.GetNotes()[k]
			rows = append(rows, kit.ListRow(t, key, autoTime(notes.GetUpdated()[key]), value,
				kit.SecondaryBtn("cron-note-edit-"+key, "Edit", style.ToneAuto, func() {
					setNoteErr("")
					setNoteEdit(&cronNoteEdit{From: key, Key: key, Value: value})
				}),
				kit.SecondaryBtn("cron-note-rm-"+key, "Remove", style.Danger, func() { setNoteRemove(key) }),
			))
		}
		if len(rows) == 0 {
			body = append(body, kit.EmptyState(t, "No notes", "Runs of this job can read and write these notes.", nil))
		} else {
			body = append(body, autoDialogRows(t, rows...))
		}

	case tab == "incidents" && incidents != nil:
		var incFailTotal int32
		for _, item := range incidents.GetIncidents() {
			incFailTotal += item.GetFailures()
		}
		if n := incidents.GetFailedRuns(); n > 0 && (len(incidents.GetIncidents()) == 0 || n != incFailTotal) {
			line := autoCount(int64(n), "failed run")
			if incidents.GetLastFailedRun() != nil {
				line += ", last " + autoTime(incidents.GetLastFailedRun())
			}
			body = append(body, component.Text(line, style.Style{FG: t.FGSecondary}))
			if len(incidents.GetIncidents()) > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
		}
		var rows []element.Node
		for _, item := range incidents.GetIncidents() {
			inc := item
			open := inc.GetAcked() == nil && inc.GetClosed() == nil
			dot, st := t.FGSecondary, inc.GetState()
			if open {
				dot = t.Danger
			} else if inc.GetAcked() != nil {
				st = "acknowledged"
			}
			var right []element.Node
			if open && svcs != nil && svcs.Cron != nil {
				cronSvc := svcs.Cron
				incID := inc.GetId()
				right = append(right, kit.SecondaryBtn("cron-inc-ack-"+incID, "Acknowledge", style.ToneAuto, func() {
					reqID := rand.Text()
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
						defer cancel()
						resp, err := cronSvc.Ack(bg, &cronv1.AckRequest{Id: incID, RequestId: reqID})
						if err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if p.OnNotice != nil && resp.GetSaid() != "" {
							p.OnNotice(resp.GetSaid())
						}
						bumpRev(0)
					}()
				}))
			}
			rows = append(rows, kit.DotListRow(t, dot, autoIncidentKindLabel(inc.GetKind()),
				autoMeta(st, autoCount(int64(inc.GetFailures()), "failure"), "last "+autoTime(inc.GetLast())), inc.GetError(), right...))
		}
		if len(rows) == 0 {
			body = append(body, kit.EmptyState(t, "No incidents", "", nil))
		} else {
			body = append(body, autoDialogRows(t, rows...))
		}

	case loadErr == "":
		body = append(body, kit.LoadingRow(t, "Loading..."))
	}

	onModalClose := func() {
		if outputText != nil {
			setOutputText(nil)
			return
		}
		if noteEdit != nil {
			setNoteErr("")
			setNoteEdit(nil)
			return
		}
		p.OnClose()
	}

	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "cron-job-modal",
		Title:      cronJobTitle(p.Job),
		Subtitle:   p.Job.GetMeaning(),
		SubHeader:  subHeader,
		MaxWidth:   84,
		OnClose:    onModalClose,
		FooterLeft: footerLeft,
		Actions:    actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))}
	if noteRemove != "" {
		rmKey := noteRemove
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "cron-note-rm-confirm",
			Title:        "Remove note " + rmKey + "?",
			Message:      "Future runs of this job will no longer see it.",
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setNoteRemove("") },
			OnConfirm: func() {
				setNoteRemove("")
				saveNote(&cronv1.NoteRequest{Id: jobID, Key: rmKey})
			},
		}))
	}
	return element.Fragment(nodes...)
})
