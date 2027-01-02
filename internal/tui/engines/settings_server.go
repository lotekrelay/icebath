package engines

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	remotev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1"
	serverv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/server/v1"
	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type serverSnapshot struct {
	Rev       uint64
	Busy      *serverv1.BusyResponse
	BusyErr   string
	Saved     *remotev1.GetResponse
	ShellPath *shellpathv1.ReportResponse
	PathErr   string
}

// ServerPanelProps configures the live server cards shown under Settings -> Server.
type ServerPanelProps struct {
	Runtime       *rt.Runtime
	HideWebClient bool
	OnNotice      func(string)
}

// ServerPanel renders running work, open clients, the background service, the web client, and host maintenance.
var ServerPanel = component.New(func(c *state.Ctx, p ServerPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(serverSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	dialog, setDialog := state.UseState(c, "")

	update := func(fn func(*serverSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	loadBusy := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Server == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Server.Busy(bg, &serverv1.BusyRequest{})
			update(func(s *serverSnapshot) {
				if err != nil {
					s.BusyErr = rt.DescribeError(err).Message
					return
				}
				s.Busy, s.BusyErr = resp, ""
			})
		}()
	}

	loadPath := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.ShellPath == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.ShellPath.Report(bg, &shellpathv1.ReportRequest{})
			update(func(s *serverSnapshot) {
				if err != nil {
					s.PathErr = rt.DescribeError(err).Message
					return
				}
				s.ShellPath, s.PathErr = resp, ""
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		update(func(s *serverSnapshot) { *s = serverSnapshot{Rev: s.Rev} })
		loadBusy()
		loadPath()
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		f := cli.FollowSavedServer(p.Runtime.Ctx(), &remotev1.GetRequest{}, func(resp *remotev1.GetResponse) {
			update(func(s *serverSnapshot) { s.Saved = resp })
		}, icebath.FollowOptions{})
		return func() { f.Stop() }
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress))
	state.UseInterval(c, 5*time.Second, loadBusy)

	workDot, workMeta, workDesc := t.FGDisabled, "", ""
	if b := snap.Busy; b != nil {
		var parts []string
		if n := b.GetWorkingSessions(); n > 0 {
			parts = append(parts, fmt.Sprintf("%d working", n))
		}
		if n := b.GetWaitingSessions(); n > 0 {
			parts = append(parts, fmt.Sprintf("%d waiting", n))
		}
		if n := b.GetRunningSubagents(); n > 0 {
			parts = append(parts, kit.Plural(int(n), "subagent", "subagents"))
		}
		workDot, workMeta, workDesc = t.Success, "Idle", "No sessions or subagents running."
		if len(parts) > 0 || b.GetProfileBusy() != "" {
			workDot, workMeta = t.Warning, strings.Join(parts, " · ")
			workDesc = b.GetSummary()
			if workDesc == "" {
				workDesc = b.GetProfileBusy()
			}
		}
	}
	if snap.BusyErr != "" {
		workDot, workMeta, workDesc = t.Danger, "", snap.BusyErr
	}

	savedMeta := "None"
	savedDesc := "Default server address for clients on the server host."
	if snap.Saved != nil {
		if s := snap.Saved.GetShown(); s != "" {
			savedMeta = s
		}
		if snap.Saved.GetProblem() != "" {
			savedDesc = snap.Saved.GetProblem()
		}
	}

	pathMeta, pathDesc := "", "How shells find the icebath program."
	pathDot := t.FGDisabled
	if snap.PathErr != "" {
		pathDot, pathDesc = t.Danger, snap.PathErr
	} else if snap.ShellPath != nil {
		issues := 0
		pathDot = t.Success
		for _, it := range snap.ShellPath.GetItems() {
			switch it.GetState() {
			case "bad":
				issues++
				pathDot = t.Danger
			case "warn":
				issues++
				if pathDot != t.Danger {
					pathDot = t.Warning
				}
			}
		}
		if issues == 0 {
			pathMeta = "OK"
		} else {
			pathMeta = kit.Plural(issues, "issue", "issues")
		}
	}

	nodes := []element.Node{
		kit.GroupCard(t, "Status", "", nil,
			kit.DotListRow(t, workDot, "Running work", workMeta, workDesc),
			kit.ListRow(t, "Open clients", "", "Clients that have a session open.",
				kit.SecondaryBtn("server-clients-btn", "View", style.ToneAuto, func() { setDialog("clients") }),
			),
		),
		ServicePanel(ServicePanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}),
	}
	if !p.HideWebClient {
		nodes = append(nodes, WebClientPanel(WebClientPanelProps{Runtime: p.Runtime, OnNotice: p.OnNotice}))
	}
	nodes = append(nodes,
		kit.GroupCard(t, "Installation", "", nil,
			kit.ListRow(t, "Saved server", savedMeta, savedDesc,
				kit.SecondaryBtn("server-saved-btn", "Edit", style.ToneAuto, func() { setDialog("saved") }),
			),
			kit.DotListRow(t, pathDot, "Shell PATH", pathMeta, pathDesc,
				kit.SecondaryBtn("server-path-btn", "View", style.ToneAuto, func() { setDialog("path") }),
			),
			kit.ListRow(t, "Uninstall", "", "Remove icebath, profile data, or both.",
				kit.SecondaryBtn("server-uninstall-btn", "Uninstall", style.Danger, func() { setDialog("uninstall") }),
			),
		),
	)

	closeDialog := func() { setDialog("") }
	switch dialog {
	case "clients":
		nodes = append(nodes, ClientsDialog(ClientsDialogProps{Runtime: p.Runtime, OnClose: closeDialog}))
	case "saved":
		nodes = append(nodes, SavedServerDialog(SavedServerDialogProps{Runtime: p.Runtime, OnClose: closeDialog, OnNotice: p.OnNotice}))
	case "path":
		nodes = append(nodes, ShellPathDialog(ShellPathDialogProps{
			Runtime: p.Runtime,
			Report:  snap.ShellPath,
			Err:     snap.PathErr,
			OnClose: closeDialog,
			Reload:  loadPath,
		}))
	case "uninstall":
		nodes = append(nodes, UninstallDialog(UninstallDialogProps{Runtime: p.Runtime, OnClose: closeDialog}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

// testServer checks that a server answers and accepts the password, without saving it.
func testServer(r *rt.Runtime, notice func(string), addr, pass string) {
	svcs := r.Services()
	if svcs == nil || svcs.Remote == nil || notice == nil {
		return
	}
	notice("Testing connection...")
	go func() {
		bg, cancel := context.WithTimeout(r.Ctx(), 20*time.Second)
		defer cancel()
		resp, err := svcs.Remote.Check(bg, &remotev1.CheckRequest{Address: strings.TrimSpace(addr), Password: pass})
		if err != nil {
			notice(rt.DescribeError(err).Message)
			return
		}
		notice(describeServerCheck(resp))
	}()
}

func describeServerCheck(resp *remotev1.CheckResponse) string {
	switch {
	case resp.GetAnswers():
		return "Connected to " + resp.GetAddress()
	case resp.GetProblem() != "":
		return resp.GetProblem()
	case resp.GetRejected():
		return "Password rejected by " + resp.GetAddress()
	}
	return "No response from " + resp.GetAddress()
}

type clientsSnapshot struct {
	Rev      uint64
	Loaded   bool
	Err      string
	Sessions []sessionClients
}

type sessionClients struct {
	ID      string
	Title   string
	Clients []*serverv1.Viewer
}

// ClientsDialogProps configures the open clients dialog.
type ClientsDialogProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// ClientsDialog lists the clients that have each recent session open.
var ClientsDialog = component.New(func(c *state.Ctx, p ClientsDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(clientsSnapshot{}))
	snap := state.Use(c, storeRef.Current)

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Server == nil {
			storeRef.Current.Set(clientsSnapshot{Rev: storeRef.Current.Get().Rev + 1, Loaded: true})
			return
		}
		sessions := shell.Sessions
		if len(sessions) > 50 {
			sessions = sessions[:50]
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			results := make([]*sessionClients, len(sessions))
			var errMu sync.Mutex
			firstErr := ""
			sem := make(chan struct{}, 8)
			var wg sync.WaitGroup
			for i, sess := range sessions {
				idx, s := i, sess
				wg.Go(func() {
					select {
					case sem <- struct{}{}:
						defer func() { <-sem }()
					case <-bg.Done():
						return
					}
					resp, err := svcs.Server.Viewers(bg, &serverv1.ViewersRequest{Profile: s.GetProfile(), SessionId: s.GetId()})
					if err != nil {
						errMu.Lock()
						if firstErr == "" {
							firstErr = rt.DescribeError(err).Message
						}
						errMu.Unlock()
						return
					}
					if len(resp.GetViewers()) == 0 {
						return
					}
					title := s.GetTitle()
					if title == "" {
						title = "Untitled session"
					}
					results[idx] = &sessionClients{ID: s.GetId(), Title: title, Clients: resp.GetViewers()}
				})
			}
			wg.Wait()
			next := clientsSnapshot{Loaded: true, Err: firstErr}
			for _, r := range results {
				if r != nil {
					next.Sessions = append(next.Sessions, *r)
				}
			}
			next.Rev = storeRef.Current.Get().Rev + 1
			storeRef.Current.Set(next)
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, len(shell.Sessions)))

	var body []element.Node
	if snap.Err != "" {
		body = append(body, kit.StatusRow(t.Danger, t.Danger, snap.Err))
	}
	switch {
	case !snap.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading clients..."))
	case len(snap.Sessions) == 0 && snap.Err == "":
		body = append(body, component.Text("No recent session is open in a client.", style.Style{FG: t.FGSecondary}))
	}
	for i, s := range snap.Sessions {
		if i > 0 {
			body = append(body, kit.Hairline(t, 1))
		}
		rows := []element.Node{component.Text(s.Title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapTruncate})}
		for _, v := range s.Clients {
			rows = append(rows, kit.StatusRow(t.Success, t.FG, describeViewer(v)))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, rows...))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "server-clients-dialog",
		Title:    "Open clients",
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("server-clients-refresh", "Refresh", style.ToneAuto, reload),
			kit.SecondaryBtn("server-clients-close", "Close", style.ToneAuto, p.OnClose),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

func describeViewer(v *serverv1.Viewer) string {
	kind := v.GetKind()
	switch kind {
	case icebath.KindTUI:
		kind = "terminal"
	case icebath.KindWebapp:
		kind = "browser"
	case icebath.KindCLI:
		kind = "command line"
	}
	name := v.GetName()
	if name == "" {
		name = "Unnamed client"
	}
	parts := []string{name}
	if kind != "" {
		parts = append(parts, kind)
	}
	if v.IdleSeconds != nil {
		idle := kit.FormatDurationShort(time.Duration(v.GetIdleSeconds() * float64(time.Second)).Round(time.Second))
		if idle == "" || idle == "0s" {
			parts = append(parts, "active now")
		} else {
			parts = append(parts, "active "+idle+" ago")
		}
	}
	if v.CanAlert != nil && !v.GetCanAlert() {
		parts = append(parts, "no notifications")
	}
	return strings.Join(parts, " · ")
}
