package tui

import (
	"context"
	"crypto/rand"
	"regexp"
	"strings"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// sessionDialog names the open session dialog. Session is nil for the ones not tied to a session.
type sessionDialog struct {
	Kind    string // rename, details, upload, create, import, archive
	Session *sessionsv1.Session
}

// sessionCommands returns the palette commands for sessions.
func sessionCommands(canCreate bool, open func(kind string), continueLast func()) []component.Command {
	return []component.Command{
		{
			Item: component.Item{ID: "sess-continue", Label: "Continue last session", Group: "Session"},
			Run:  continueLast,
		},
		{
			Item: component.Item{ID: "sess-create", Label: "New session in folder or worktree", Group: "Session", Disabled: !canCreate},
			Run:  func() { open("create") },
		},
		{
			Item: component.Item{ID: "sess-import", Label: "Import sessions", Group: "Session"},
			Run:  func() { open("import") },
		},
		{
			Item: component.Item{ID: "sess-archive", Label: "Archive old sessions", Group: "Session"},
			Run:  func() { open("archive") },
		},
	}
}

// continueSession opens the session last shown here, else the newest one of the working folder or the profile.
func continueSession(r *rt.Runtime, last string, onOpen func(id string), onNotice func(string)) {
	svcs := r.Services()
	if svcs == nil || svcs.Sessions == nil {
		return
	}
	go func() {
		bg, cancel := context.WithTimeout(r.Ctx(), 10*time.Second)
		defer cancel()
		resp, err := svcs.Sessions.Continue(bg, &sessionsv1.ContinueRequest{Folder: r.CWD(), Last: last})
		if err != nil {
			onNotice(rt.DescribeError(err).Message)
			return
		}
		if resp.GetSession() == nil {
			onNotice("No session to continue")
			return
		}
		onOpen(resp.GetSession().GetId())
	}()
}

// useSessionNotices polls SessionService.Notices on connect/profile switch and every 15s while connected
// so mid-session /confirm CODE notices surface before their confirmation window expires.
func useSessionNotices(c *state.Ctx, r *rt.Runtime, shell rt.ShellSnapshot, onNotice func(string)) {
	noticeFn := state.UseRef(c, onNotice)
	noticeFn.Current = onNotice

	fetch := func(ctx context.Context) {
		svcs := r.Services()
		if svcs == nil || svcs.Sessions == nil {
			return
		}
		bg, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		resp, err := svcs.Sessions.Notices(bg, &sessionsv1.NoticesRequest{RequestId: rand.Text()})
		if err != nil {
			return
		}
		for _, notice := range resp.GetNotices() {
			if fn := noticeFn.Current; fn != nil {
				fn(notice)
			}
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		if !shell.Connected {
			return nil
		}
		ctx, cancel := context.WithCancel(r.Ctx())
		go func() {
			fetch(ctx)
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					fetch(ctx)
				}
			}
		}()
		return cancel
	}, state.On(shell.Connected, shell.ServerAddress, shell.Profile))

	// Also refresh immediately when server change signals arrive.
	changeCount := uint64(0)
	for _, v := range shell.Changes {
		changeCount += v
	}
	state.UseEffect(c, func() state.Cleanup {
		if !shell.Connected || changeCount == 0 {
			return nil
		}
		go fetch(r.Ctx())
		return nil
	}, state.On(changeCount))
}

var (
	confirmCodeRe = regexp.MustCompile(`(?i)/confirm\s+([A-Za-z0-9_-]+)`)
	refuseCodeRe  = regexp.MustCompile(`(?i)/refuse\s+([A-Za-z0-9_-]+)`)
)

// parseConfirmNotice extracts clickable /confirm <CODE> and /refuse <CODE> commands from a server notice.
func parseConfirmNotice(text string) (confirmCmd, refuseCmd string) {
	if m := confirmCodeRe.FindStringSubmatch(text); len(m) == 2 {
		code := strings.TrimSpace(m[1])
		confirmCmd = "/confirm " + code
		refuseCmd = "/refuse " + code
	}
	if m := refuseCodeRe.FindStringSubmatch(text); len(m) == 2 {
		refuseCmd = "/refuse " + strings.TrimSpace(m[1])
	}
	return confirmCmd, refuseCmd
}

// renderSessionDialog renders the open session dialog.
func renderSessionDialog(r *rt.Runtime, d *sessionDialog, onClose func(), onOpen func(id string), onContinue func(id string), onNotice func(string)) element.Node {
	switch d.Kind {
	case "rename":
		return engines.SessionRenameDialog(engines.SessionRenameDialogProps{Runtime: r, Session: d.Session, OnClose: onClose, OnNotice: onNotice})
	case "details":
		return engines.SessionDetailsDialog(engines.SessionDetailsDialogProps{Runtime: r, Session: d.Session, OnClose: onClose, OnOpen: onOpen, OnContinue: onContinue})
	case "upload":
		return engines.SessionUploadDialog(engines.SessionUploadDialogProps{Runtime: r, Session: d.Session, OnClose: onClose})
	case "create":
		return engines.SessionCreateDialog(engines.SessionCreateDialogProps{Runtime: r, OnClose: onClose, OnOpen: onOpen})
	case "import":
		return engines.SessionImportDialog(engines.SessionImportDialogProps{Runtime: r, OnClose: onClose, OnOpen: onOpen, OnNotice: onNotice})
	case "archive":
		return engines.SessionArchiveDialog(engines.SessionArchiveDialogProps{Runtime: r, OnClose: onClose, OnNotice: onNotice})
	}
	return nil
}
