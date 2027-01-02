package tui_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestQAPhase2ChatAndActivity(t *testing.T) {
	qaDir := os.Getenv("ICEBATH_QA_DIR")
	if qaDir == "" {
		qaDir = filepath.Join(t.TempDir(), "qa")
	}

	wsTabs := make([]kit.WorkspaceTab, 0, len(nav.Workspaces))
	for _, ws := range nav.Workspaces {
		wsTabs = append(wsTabs, kit.WorkspaceTab{
			ID:          string(ws.ID),
			Label:       ws.Label,
			Description: ws.Description,
			Shortcut:    ws.Shortcut,
		})
	}

	now := timestamppb.Now()
	shell := rt.ShellSnapshot{
		Connected:       true,
		Version:         "v3.2.0",
		ServerName:      "local",
		Profile:         "default",
		PrimaryProvider: "anthropic",
		PrimaryModel:    "claude-sonnet-4.6",
		Sessions: []*sessionsv1.Session{
			{Id: "s1", Title: "Refactor auth middleware", GitBranch: "feat/auth", Messages: 14, Updated: now},
			{Id: "s2", Title: "Fix command palette sizing", GitBranch: "main", Messages: 6, Updated: now},
		},
		Live: []*agentv1.LiveSession{
			{SessionId: "s1", Title: "Refactor auth middleware", Busy: true, Activity: "Running go test"},
		},
		Roster: []*agentv1.RosterSession{
			{SessionId: "s1", Title: "Refactor auth middleware", Subagents: 2, Background: 1},
		},
	}

	r := rt.NewOffline()
	r.ShellStore.Set(shell)

	mode := state.NewStore("welcome") // "welcome", "active", "activity"

	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		m := state.Use(c, mode)
		draft, setDraft := state.UseState(c, "")

		sess := rt.SessionSnapshot{
			Provider: "anthropic",
			Model:    "claude-sonnet-4.6",
			Effort:   "high",
		}
		var backRoute *nav.Route
		if m == "active" {
			sess.SessionID = "s1"
			sess.Title = "Refactor auth middleware"
			sess.ContextUse = 42000
			sess.ContextMax = 200000
			br := nav.Route{View: nav.ViewTasks, Section: "kanban"}
			backRoute = &br
		}

		var overlay element.Node
		if m == "activity" {
			overlay = engines.ActivityDialog(engines.ActivityDialogProps{
				Runtime:       r,
				InitialTab:    "running",
				OnClose:       func() { mode.Set("welcome") },
				OnOpenSession: func(string) {},
				OnOpenShell:   func() {},
				OnOpenTrees:   func() {},
				OnOpenAgents:  func() {},
			})
		}

		return component.Col(component.Props{
			Width:  style.Full,
			Height: style.Full,
			BG:     th.BG,
		},
			component.Box(component.Props{Width: style.Full, Padding: style.Edges{Left: 2, Right: 2}, FlexShrink: style.Off},
				kit.HeaderBar(th, vp, kit.HeaderProps{
					Workspaces:        wsTabs,
					ActiveWorkspace:   "chat",
					OnSelectWorkspace: func(string) {},
					ActiveTasks:       2,
					OnActivity:        func() { mode.Set("activity") },
					ServerName:        "local",
					ProfileName:       "default",
					VoiceEnabled:      true,
					OnSearch:          func() {},
					OnToggleVoice:     func() {},
					OnNotifications:   func() {},
					OnShortcuts:       func() {},
				}),
			),
			chat.View(th, vp, chat.ViewProps{
				Shell:          shell,
				Session:        sess,
				Composer:       state.Bind(draft, setDraft),
				WorkspaceDir:   "/home/nick/code/icebath",
				BackRoute:      backRoute,
				OnToggleSess:   func() {},
				OnToggleModels: func() {},
				OnOpenFiles:    func() {},
				OnOpenContext:  func() {},
				OnOpenSessCfg:  func() {},
				OnOpenDetails:  func() {},
				OnRoute:        func(nav.Route) {},
				OnSubmit:       func(string) {},
			}),
			overlay,
		)
	})

	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 40},
			Theme: theme.Dark,
		},
	})
	h.Advance(80 * time.Millisecond)

	// Verify always-visible model chip & + Files button on idle empty composer!
	if len(h.Find(utility.Query{ID: "composer-model-chip"})) == 0 {
		t.Fatalf("expected composer-model-chip to be visible on idle empty composer")
	}
	if len(h.Find(utility.Query{ID: "chat-files-btn"})) == 0 {
		t.Fatalf("expected + Files button in composer rail")
	}
	if len(h.Find(utility.Query{ID: "welcome-boards-link"})) == 0 {
		t.Fatalf("expected Boards bridge link on Welcome")
	}
	savePNG(t, h, qaDir, "phase2_01_chat_welcome_bridge.png")

	// Switch to active session view (with Chat <-> Work context bar + ← Kanban return link + smooth Loading row)
	mode.Set("active")
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "chat-back-work"})) == 0 || len(h.Find(utility.Query{ID: "chat-work-boards"})) == 0 {
		t.Fatalf("expected Chat <-> Work context strip in active session")
	}
	savePNG(t, h, qaDir, "phase2_02_chat_active_context_bar.png")

	// Open unified Activity dialog
	mode.Set("activity")
	h.Advance(80 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "activity-dialog"})) == 0 {
		t.Fatalf("expected unified Activity dialog")
	}
	savePNG(t, h, qaDir, "phase2_03_activity_dialog.png")
}
