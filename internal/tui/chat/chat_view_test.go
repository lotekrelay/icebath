package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestChatHelpers(t *testing.T) {
	// UTF-8 safe truncation never splits multi-byte runes.
	s := "héllo 世界🚀🎉 testing"
	got := truncateRunes(s, 8, "…")
	if !utf8.ValidString(got) {
		t.Fatalf("truncateRunes produced invalid UTF-8: %q", got)
	}
	if len([]rune(got)) != 9 { // 8 runes + "…"
		t.Fatalf("truncateRunes rune length = %d, want 9 (%q)", len([]rune(got)), got)
	}

	// Snake-case tool name humanization.
	if got := humanizeToolName("edit_file"); got != "Edit file" {
		t.Fatalf("humanizeToolName(edit_file) = %q", got)
	}
	if got := humanizeToolName("mcp_github_list_prs"); got != "Mcp github list prs" {
		t.Fatalf("humanizeToolName = %q", got)
	}

	// Held queue reason strips leading "because " and capitalizes.
	if got := cleanHeldReason("because waiting for approval"); got != "Waiting for approval" {
		t.Fatalf("cleanHeldReason = %q", got)
	}
	if got := cleanHeldReason("  "); got != "" {
		t.Fatalf("cleanHeldReason blank = %q", got)
	}
}

func TestChatWorkbenchZeroRemountOnToggleAndResize(t *testing.T) {
	openStore := state.NewStore(false)
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		t := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		open := state.Use(c, openStore)
		draft, setDraft := state.UseState(c, "")
		return View(t, vp, ViewProps{
			Shell:        rt.ShellSnapshot{Connected: true, Profile: "default", PrimaryModel: "gpt-5"},
			Session:      rt.SessionSnapshot{Mine: true},
			SessionsOpen: open,
			Composer:     state.Bind(draft, setDraft),
			OnToggleSess: func() { openStore.Set(!openStore.Get()) },
		})
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 130, H: 36}, Theme: theme.Dark},
	})
	h.Advance(80 * time.Millisecond)

	h.Click(h.Get(utility.Query{ID: "chat-composer"}))
	h.Type("draft stays alive")
	h.Advance(40 * time.Millisecond)

	// Toggle sidebar open/closed and cross 104-col breakpoint.
	openStore.Set(true)
	h.Advance(80 * time.Millisecond)
	h.Resize(style.Size{W: 96, H: 30})
	h.Advance(80 * time.Millisecond)
	h.Resize(style.Size{W: 130, H: 36})
	h.Advance(80 * time.Millisecond)
	openStore.Set(false)
	h.Advance(80 * time.Millisecond)

	if len(h.Find(utility.Query{Text: "draft stays alive"})) == 0 {
		t.Fatal("draft was lost across sidebar toggle / resize")
	}
	h.Type("!")
	h.Advance(40 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "draft stays alive!"})) == 0 {
		t.Fatal("composer lost focus across sidebar toggle / resize")
	}
}

func TestChatComposerBusyTransitionHistoryAndContextClick(t *testing.T) {
	busyStore := state.NewStore(false)
	contextOpened := false
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		t := state.Use(c, app.Theme)
		busy := state.Use(c, busyStore)
		draft, setDraft := state.UseState(c, "")
		return component.Box(component.Props{Width: style.Full, Height: style.Full},
			Composer(t, ComposerProps{
				Value: state.Bind(draft, setDraft),
				Shell: rt.ShellSnapshot{Connected: true, PrimaryModel: "gpt-5"},
				Session: rt.SessionSnapshot{
					SessionID:  "s1",
					Mine:       true,
					Busy:       busy,
					ContextUse: 4200,
					ContextMax: 128000,
				},
				OnOpenContext: func() { contextOpened = true },
				Compose:       ComposeProps{History: []string{"first sent", "second sent"}},
			}),
		)
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 120, H: 20}, Theme: theme.Dark},
	})
	h.Advance(80 * time.Millisecond)

	// Up arrow recalls sent prompt history.
	h.Click(h.Get(utility.Query{ID: "chat-composer"}))
	h.Press("up")
	h.Advance(40 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "second sent"})) == 0 {
		t.Fatal("Up arrow did not recall most recent sent prompt")
	}
	h.Press("up")
	h.Advance(40 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "first sent"})) == 0 {
		t.Fatal("second Up arrow did not recall older sent prompt")
	}
	h.Press("down")
	h.Press("down")
	h.Advance(40 * time.Millisecond)

	// Typing across Busy false -> true -> false must not drop focus or text.
	h.Type("keep typing")
	busyStore.Set(true)
	h.Advance(60 * time.Millisecond)
	h.Type(" while busy")
	busyStore.Set(false)
	h.Advance(60 * time.Millisecond)
	h.Type(" done")
	h.Advance(40 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "keep typing while busy done"})) == 0 {
		t.Fatal("composer lost focus or text during Busy transitions")
	}

	// Clicking token meter invokes OnOpenContext.
	h.Click(h.Get(utility.Query{ID: "composer-context"}))
	h.Advance(40 * time.Millisecond)
	if !contextOpened {
		t.Fatal("clicking composer-context did not trigger OnOpenContext")
	}
}

func TestChatBannersArchivedSidebarAndStreamSuppression(t *testing.T) {
	tr := &icebath.Transcript{}
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_State{State: &agentv1.State{Model: "gpt-5"}},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_SignIn{SignIn: &agentv1.SignIn{
			Provider:      "openai",
			ProviderTitle: "OpenAI",
			Words:         "OpenAI needs a fresh sign-in",
			Remedies:      []*agentv1.Remedy{{Kind: agentv1.RemedyKind_REMEDY_KIND_SIGN_IN, Label: "Sign in"}},
		}},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Failure{Failure: &agentv1.Failure{Message: "duplicate failure error"}},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Progress{Progress: &agentv1.Progress{ToolCallId: "tc-1", Name: "run_tests", Message: "Running step 2 of 3"}},
	})

	var gotRoute nav.Route
	continued, discarded, cloned, dismissed := false, false, false, false
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		t := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		draft, setDraft := state.UseState(c, "")
		return View(t, vp, ViewProps{
			Shell: rt.ShellSnapshot{
				Connected:    true,
				Profile:      "default",
				SetupDue:     true,
				SessionsMore: true,
				Sessions: []*sessionsv1.Session{
					{Id: "s1", Title: "Active chat", Updated: timestamppb.Now()},
					{Id: "s-arch", Title: "Old archived chat", Archived: true, Updated: timestamppb.Now()},
				},
			},
			Session: rt.SessionSnapshot{
				SessionID:  "s1",
				Mine:       false,
				WriteBar:   sessionsv1.WriteBar_WRITE_BAR_HELD,
				Holder:     "another window",
				Transcript: tr,
				Lost: &sessionsv1.LostResponse{
					SessionId:  "s1",
					Admissions: []*sessionsv1.Admission{{Id: "a1", Text: "Resume deploy"}},
				},
			},
			SessionsOpen:   true,
			Composer:       state.Bind(draft, setDraft),
			OnRoute:        func(r nav.Route) { gotRoute = r },
			OnDismissSetup: func() { dismissed = true },
			OnContinueLost: func() { continued = true },
			OnDiscardLost:  func() { discarded = true },
			OnCloneSession: func() { cloned = true },
			OnLoadMoreSess: func() {},
			OnSearchSessions: func(context.Context, string) ([]SessionSearchHit, error) {
				return nil, errors.New("search backend down")
			},
		})
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 140, H: 44}, Theme: theme.Dark},
	})
	h.Advance(100 * time.Millisecond)

	// Duplicate Failure suppressed while SignIn card is active.
	if len(h.Find(utility.Query{Text: "OpenAI needs a fresh sign-in"})) == 0 {
		t.Fatal("missing SignIn card")
	}
	if len(h.Find(utility.Query{Text: "duplicate failure error"})) > 0 {
		t.Fatal("duplicate tr.Failure() was not suppressed when SignIn card is active")
	}
	if len(h.Find(utility.Query{Text: "Running step 2 of 3"})) == 0 {
		t.Fatal("missing Progress banner")
	}

	// SetupDue, Lost-turn, Read-only banners & actions.
	h.Click(h.Get(utility.Query{ID: "chat-setup-start"}))
	if gotRoute.View != nav.ViewSettings || gotRoute.Category != nav.SettingsGeneral || gotRoute.Leaf != "setup" {
		t.Fatalf("Start setup routed to %+v, want Settings General/setup", gotRoute)
	}
	h.Click(h.Get(utility.Query{ID: "chat-setup-dismiss"}))
	h.Click(h.Get(utility.Query{ID: "chat-lost-continue"}))
	h.Click(h.Get(utility.Query{ID: "chat-lost-discard"}))
	h.Click(h.Get(utility.Query{ID: "chat-held-clone"}))
	if !dismissed || !continued || !discarded || !cloned {
		t.Fatalf("banner callbacks: dismissed=%v continued=%v discarded=%v cloned=%v", dismissed, continued, discarded, cloned)
	}

	// Sidebar Load more button & Archived rows render below toggle.
	if len(h.Find(utility.Query{ID: "side-load-more"})) == 0 {
		t.Fatal("missing side-load-more button when SessionsMore=true")
	}
	toggle := h.Get(utility.Query{ID: "side-toggle-archived"})
	h.Click(toggle)
	h.Advance(60 * time.Millisecond)
	archRow := h.Get(utility.Query{ID: "side-sess-s-arch"})
	if archRow.Layout().Bounds.Y <= toggle.Layout().Bounds.Y {
		t.Fatalf("archived row Y=%d should be below toggle Y=%d", archRow.Layout().Bounds.Y, toggle.Layout().Bounds.Y)
	}

	// OnSearchSessions error surfaces in sidebar.
	h.Click(h.Get(utility.Query{ID: "side-sess-filter"}))
	h.Type("deploy")
	h.WaitFor(func() bool { return len(h.Find(utility.Query{Text: "search backend down"})) > 0 }, 3*time.Second)
	if len(h.Find(utility.Query{Text: "search backend down"})) == 0 {
		t.Fatal("OnSearchSessions error was not surfaced")
	}
}

func TestChatComposerAutoGrowAndNoVoiceStatus(t *testing.T) {
	runCase := func(name string, compact bool, wantMaxGrow int) {
		t.Helper()
		draftStore := state.NewStore("")
		root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
			th := state.Use(c, app.Theme)
			draft := state.Use(c, draftStore)
			return component.Box(component.Props{Width: style.Full, Height: style.Full},
				Composer(th, ComposerProps{
					Value:   state.Bind(draft, draftStore.Set),
					Shell:   rt.ShellSnapshot{Connected: true, PrimaryModel: "gpt-5"},
					Session: rt.SessionSnapshot{SessionID: "s1", Mine: true},
					Voice:   rt.VoiceSnapshot{Active: true, Stage: "HEARING", Transcript: "verify voice strip removed"},
					Compact: compact,
				}),
			)
		})
		size := style.Size{W: 120, H: 30}
		if compact {
			size = style.Size{W: 80, H: 20}
		}
		h := utility.Render(t, root(struct{}{}), &utility.Options{
			Options: app.Options{Size: size, Theme: theme.Dark},
		})
		h.Advance(60 * time.Millisecond)

		// Voice status pill must never appear inside the bottom composer.
		if len(h.Find(utility.Query{ID: "composer-voice-status"})) > 0 || len(h.Find(utility.Query{Text: "Hearing:"})) > 0 {
			t.Fatalf("%s: composer-voice-status should be removed from bottom composer", name)
		}

		h1 := h.Get(utility.Query{ID: "chat-composer"}).Layout().Bounds.H
		draftStore.Set("line 1\nline 2\nline 3")
		h.Advance(60 * time.Millisecond)
		h3 := h.Get(utility.Query{ID: "chat-composer"}).Layout().Bounds.H
		if h3 <= h1 {
			t.Fatalf("%s: expected 3-line composer height (%d) > 1-line height (%d)", name, h3, h1)
		}

		lines := make([]string, 12)
		for i := range lines {
			lines[i] = "row"
		}
		draftStore.Set(strings.Join(lines, "\n"))
		h.Advance(60 * time.Millisecond)
		hMax := h.Get(utility.Query{ID: "chat-composer"}).Layout().Bounds.H
		if hMax < h3 {
			t.Fatalf("%s: expected capped height (%d) >= 3-line height (%d)", name, hMax, h3)
		}
		wantCap := h1 + (wantMaxGrow - 1)
		if hMax != wantCap {
			t.Fatalf("%s: 12-line height = %d, want capped %d (base 1-line=%d, MaxRows=%d)", name, hMax, wantCap, h1, wantMaxGrow)
		}
	}

	runCase("wide", false, 8)
	runCase("compact", true, 4)
}

func TestChatFloatingSessionsToggleAndActiveAutomationsRoute(t *testing.T) {
	tr := &icebath.Transcript{}
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Control{Control: &agentv1.SessionControl{
			Automations: []*agentv1.Automation{{Kind: "loop", Status: "active"}, {Kind: "heartbeat", Status: "active"}},
		}},
	})
	tr.Apply(&agentv1.WatchResponse{
		Event: &agentv1.WatchResponse_Queue{Queue: &agentv1.Queue{
			Messages: []*agentv1.Pending{{Id: "q1", Text: "follow up task", State: agentv1.PendingState_PENDING_STATE_QUEUED}},
		}},
	})
	openStore := state.NewStore(false)
	modelsOpenStore := state.NewStore(false)
	var gotRoute nav.Route
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		open := state.Use(c, openStore)
		modelsOpen := state.Use(c, modelsOpenStore)
		draft, setDraft := state.UseState(c, "hello")
		toggleSess := func() { openStore.Set(!openStore.Get()) }
		toggleModels := func() { modelsOpenStore.Set(!modelsOpenStore.Get()) }
		return component.Col(component.Props{Width: style.Full, Height: style.Full, Gap: 0},
			kit.HeaderBar(th, vp, kit.HeaderProps{}),
			View(th, vp, ViewProps{
				Shell: rt.ShellSnapshot{Connected: true, Profile: "default", PrimaryModel: "gpt-5"},
				Session: rt.SessionSnapshot{
					SessionID:  "s1",
					Mine:       true,
					Transcript: tr,
				},
				SessionsOpen:   open,
				ModelsOpen:     modelsOpen,
				Composer:       state.Bind(draft, setDraft),
				OnToggleSess:   toggleSess,
				OnToggleModels: toggleModels,
				OnRoute:        func(r nav.Route) { gotRoute = r },
			}),
		)
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 130, H: 36}, Theme: theme.Dark},
	})
	h.Advance(80 * time.Millisecond)

	checkComposerToggleAndDock := func(stateLabel string) {
		t.Helper()
		toggle := h.Get(utility.Query{ID: "chat-sessions-toggle"}).Layout().Bounds
		mdlToggle := h.Get(utility.Query{ID: "chat-models-toggle"}).Layout().Bounds
		dock := h.Get(utility.Query{ID: "chat-composer-dock"}).Layout().Bounds
		composer := h.Get(utility.Query{ID: "chat-composer"}).Layout().Bounds
		queued := h.Get(utility.Query{Text: "Queued"}).Layout().Bounds
		if toggle.Y >= composer.Y || mdlToggle.Y != toggle.Y {
			t.Fatalf("%s: toggles (%+v, %+v) must sit on the rail above composer %+v\n%s", stateLabel, toggle, mdlToggle, composer, h.Screen().String())
		}
		if toggle.X < dock.X || mdlToggle.X <= toggle.X {
			t.Fatalf("%s: chat-sessions-toggle X=%d must sit left of chat-models-toggle X=%d (dock X=%d)\n%s", stateLabel, toggle.X, mdlToggle.X, dock.X, h.Screen().String())
		}
		if composer.W < dock.W-6 {
			t.Fatalf("%s: chat-composer W=%d should span nearly full dock W=%d with no inline icon eating width\n%s", stateLabel, composer.W, dock.W, h.Screen().String())
		}
		if queued.Y >= toggle.Y {
			t.Fatalf("%s: Queued strip Y=%d must sit above toggle rail Y=%d", stateLabel, queued.Y, toggle.Y)
		}
	}

	// Closed state: both toggles sit directly above the full-width composer bar.
	checkComposerToggleAndDock("closed")
	if len(h.Find(utility.Query{Text: "☰"})) > 0 {
		t.Fatal("legacy hamburger glyph ☰ must not appear anywhere in Chat")
	}

	// Clicking toggle opens the sessions sidebar; toggles stay above composer and Sessions header has no ☰.
	h.Click(h.Get(utility.Query{ID: "chat-sessions-toggle"}))
	h.Advance(80 * time.Millisecond)
	if !openStore.Get() {
		t.Fatal("clicking chat-sessions-toggle did not open sessions sidebar")
	}
	checkComposerToggleAndDock("sessions-open")
	if len(h.Find(utility.Query{Text: "☰"})) > 0 {
		t.Fatal("Sessions header must not contain ☰")
	}

	// Opening the right-side Models panel simultaneously keeps both dividers and composer draft intact.
	h.Click(h.Get(utility.Query{ID: "chat-models-toggle"}))
	h.Advance(80 * time.Millisecond)
	if !modelsOpenStore.Get() {
		t.Fatal("clicking chat-models-toggle did not open models sidebar")
	}
	checkComposerToggleAndDock("both-open")

	// Dragging the right split divider shut snaps the models sidebar closed.
	mdiv := h.Get(utility.Query{ID: "chat-models-split"}).Layout().Bounds
	h.Drag(style.Point{X: mdiv.X, Y: mdiv.Y + 4}, style.Point{X: 127, Y: mdiv.Y + 4})
	h.Advance(80 * time.Millisecond)
	if modelsOpenStore.Get() {
		t.Fatalf("dragging right split divider did not collapse models sidebar:\n%s", h.Screen().String())
	}

	// Dragging the left split divider closed snaps the sessions sidebar shut identically to pressing the toggle.
	div := h.Get(utility.Query{ID: "chat-sessions-split"}).Layout().Bounds
	h.Drag(style.Point{X: div.X, Y: div.Y + 4}, style.Point{X: 3, Y: div.Y + 4})
	h.Advance(80 * time.Millisecond)
	if openStore.Get() {
		t.Fatalf("dragging split divider left did not collapse sessions sidebar:\n%s", h.Screen().String())
	}
	if len(h.Find(utility.Query{Text: "hello"})) == 0 {
		t.Fatal("composer draft lost after dragging sidebars shut")
	}

	// Reopen via toggle, then close again via toggle while preserving composer draft.
	h.Click(h.Get(utility.Query{ID: "chat-sessions-toggle"}))
	h.Advance(80 * time.Millisecond)
	if !openStore.Get() {
		t.Fatal("clicking chat-sessions-toggle after drag-collapse did not reopen sidebar")
	}

	// Clicking the exact same toggle again closes the sidebar while preserving composer draft.
	h.Click(h.Get(utility.Query{ID: "chat-sessions-toggle"}))
	h.Advance(80 * time.Millisecond)
	if openStore.Get() {
		t.Fatal("clicking chat-sessions-toggle while open did not close sessions sidebar")
	}
	if len(h.Find(utility.Query{Text: "hello"})) == 0 {
		t.Fatal("composer draft lost after toggling chat-sessions-toggle")
	}

	// Narrow viewport drawers expose explicit × close buttons on both left (Sessions) and right (Models).
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(80 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "chat-sessions-toggle"}))
	h.Advance(80 * time.Millisecond)
	if !openStore.Get() {
		t.Fatal("clicking chat-sessions-toggle on narrow viewport did not open sessions drawer")
	}
	h.Click(h.Get(utility.Query{ID: "chat-sessions-drawer-close"}))
	h.Advance(80 * time.Millisecond)
	if openStore.Get() {
		t.Fatal("clicking chat-sessions-drawer-close did not close sessions drawer")
	}
	h.Click(h.Get(utility.Query{ID: "chat-models-toggle"}))
	h.Advance(80 * time.Millisecond)
	if !modelsOpenStore.Get() {
		t.Fatal("clicking chat-models-toggle on narrow viewport did not open models drawer")
	}
	h.Click(h.Get(utility.Query{ID: "chat-models-drawer-close"}))
	h.Advance(80 * time.Millisecond)
	if modelsOpenStore.Get() {
		t.Fatal("clicking chat-models-drawer-close did not close models drawer")
	}

	// Restore wide viewport and verify active-automations banner navigates to Schedules.
	h.Resize(style.Size{W: 130, H: 36})
	h.Advance(80 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "chat-active-automations"}))
	h.Advance(40 * time.Millisecond)
	if gotRoute.View != nav.ViewAutomations {
		t.Fatalf("active automations click routed to %+v, want ViewAutomations", gotRoute)
	}
}

func TestChatNoModelInlayAndSessionGating(t *testing.T) {
	modelStore := state.NewStore("")
	modelsOpenStore := state.NewStore(false)
	var gotRoute nav.Route
	newClicks, folderClicks := 0, 0

	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		primary := state.Use(c, modelStore)
		modelsOpen := state.Use(c, modelsOpenStore)
		draft, setDraft := state.UseState(c, "")
		return View(th, vp, ViewProps{
			Shell:            rt.ShellSnapshot{Connected: true, Profile: "default", PrimaryModel: primary},
			Session:          rt.SessionSnapshot{Mine: true},
			SessionsOpen:     true,
			ModelsOpen:       modelsOpen,
			Composer:         state.Bind(draft, setDraft),
			OnToggleSess:     func() {},
			OnToggleModels:   func() { modelsOpenStore.Set(!modelsOpenStore.Get()) },
			OnNewSession:     func() { newClicks++ },
			OnNewInFolder:    func() { folderClicks++ },
			OnImportSessions: func() {},
			OnArchiveOld:     func() {},
			OnRoute:          func(r nav.Route) { gotRoute = r },
		})
	})

	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 130, H: 36}, Theme: theme.Dark},
	})
	h.Advance(80 * time.Millisecond)

	// No redundant brown no-model banner above composer and no inline Open Models → clutter inside composer.
	if len(h.Find(utility.Query{Text: "No model configured for this profile."})) > 0 {
		t.Fatalf("redundant no-model banner must be removed:\n%s", h.Screen().String())
	}
	if len(h.Find(utility.Query{ID: "chat-configure-models"})) > 0 {
		t.Fatalf("Open Models link must no longer sit inline inside composer bar:\n%s", h.Screen().String())
	}

	// Right-side Models toggle sits above the right corner of composer and opens the Models sidebar.
	comp := h.Get(utility.Query{ID: "chat-composer"}).Layout().Bounds
	mt := h.Get(utility.Query{ID: "chat-models-toggle"}).Layout().Bounds
	if mt.Y >= comp.Y {
		t.Fatalf("chat-models-toggle %+v must sit above chat-composer %+v", mt, comp)
	}
	h.Click(h.Get(utility.Query{ID: "chat-models-toggle"}))
	h.Advance(80 * time.Millisecond)
	openBtn := h.Get(utility.Query{ID: "side-models-open-settings"})
	h.Click(openBtn)
	h.Advance(40 * time.Millisecond)
	if gotRoute.View != nav.ViewSettings || gotRoute.Category != nav.SettingsIntegrations || gotRoute.Leaf != "providers" {
		t.Fatalf("Configure click routed to %+v, want Settings Integrations/providers", gotRoute)
	}

	// + New and New in folder / worktree are disabled when no model is configured.
	newBtn := h.Get(utility.Query{ID: "side-new"})
	if !newBtn.State().Has(style.Disabled) {
		t.Fatal("side-new must be disabled when no model is configured")
	}
	h.Click(newBtn)
	h.Advance(40 * time.Millisecond)
	if newClicks != 0 {
		t.Fatalf("disabled side-new fired OnNewSession (%d times)", newClicks)
	}

	h.Click(h.Get(utility.Query{ID: "side-tools-btn"}))
	h.Advance(40 * time.Millisecond)
	newFolder := h.Get(utility.Query{ID: "side-tools-list-item-new-folder"})
	if !newFolder.State().Has(style.Disabled) {
		t.Fatal("new-folder option must be disabled when no model is configured")
	}
	archOld := h.Get(utility.Query{ID: "side-tools-list-item-archive-old"})
	if !archOld.State().Has(style.Disabled) {
		t.Fatal("archive-old option must be disabled when there are no sessions")
	}
	h.Click(newFolder)
	h.Advance(40 * time.Millisecond)
	if folderClicks != 0 {
		t.Fatalf("disabled new-folder fired OnNewInFolder (%d times)", folderClicks)
	}
	h.Press("esc")
	h.Advance(40 * time.Millisecond)

	// Once a primary model is configured, + New / New in folder become enabled.
	modelStore.Set("gpt-5")
	h.Advance(80 * time.Millisecond)
	newBtn = h.Get(utility.Query{ID: "side-new"})
	if newBtn.State().Has(style.Disabled) {
		t.Fatal("side-new should be enabled once a model is configured")
	}
	h.Click(newBtn)
	h.Advance(40 * time.Millisecond)
	if newClicks != 1 {
		t.Fatalf("enabled side-new clicks = %d, want 1", newClicks)
	}
	h.Click(h.Get(utility.Query{ID: "side-tools-btn"}))
	h.Advance(40 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "side-tools-list-item-new-folder"}))
	h.Advance(40 * time.Millisecond)
	if folderClicks != 1 {
		t.Fatalf("enabled new-folder clicks = %d, want 1", folderClicks)
	}
}

func TestChatModelsSidebarGroupedAndFilterable(t *testing.T) {
	var pickedProv, pickedModel string
	var gotRoute nav.Route
	refreshed := 0

	groups := []ProviderGroup{
		{
			Name:        "anthropic",
			DisplayName: "Anthropic",
			Ready:       true,
			Models: []ModelOption{
				{ID: "claude-sonnet-4-5", Title: "Claude Sonnet 4.5", Context: 200000, Abilities: "reasoning, tools, vision"},
				{ID: "claude-opus-4-5", Title: "Claude Opus 4.5", Context: 200000},
			},
		},
		{
			Name:        "openai",
			DisplayName: "OpenAI",
			Ready:       true,
			Models: []ModelOption{
				{ID: "gpt-5", Title: "GPT-5"},
				{ID: "gpt-5-mini", Title: "GPT-5 Mini"},
			},
		},
		{
			Name:        "deepseek",
			DisplayName: "DeepSeek",
			Ready:       false,
		},
	}

	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		draft, setDraft := state.UseState(c, "")
		return View(th, vp, ViewProps{
			Shell: rt.ShellSnapshot{
				Connected:       true,
				Profile:         "default",
				PrimaryProvider: "anthropic",
				PrimaryModel:    "claude-sonnet-4-5",
			},
			Session:         rt.SessionSnapshot{Mine: true},
			ModelsOpen:      true,
			ModelGroups:     groups,
			Composer:        state.Bind(draft, setDraft),
			OnToggleSess:    func() {},
			OnToggleModels:  func() {},
			OnSelectModel:   func(p, m string) { pickedProv, pickedModel = p, m },
			OnRefreshModels: func() { refreshed++ },
			OnRoute:         func(r nav.Route) { gotRoute = r },
		})
	})

	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 144, H: 40}, Theme: theme.Dark},
	})
	h.Advance(80 * time.Millisecond)

	// All provider headers and ready models are visible grouped by provider.
	for _, id := range []string{
		"side-models-group-anthropic",
		"side-model-anthropic-claude-sonnet-4-5",
		"side-models-group-openai",
		"side-model-openai-gpt-5",
		"side-models-setup-deepseek",
	} {
		if len(h.Find(utility.Query{ID: id})) == 0 {
			t.Fatalf("expected %s in Models sidebar:\n%s", id, h.Screen().String())
		}
	}

	// Collapsing Anthropic hides its models until expanded again.
	h.Click(h.Get(utility.Query{ID: "side-models-group-anthropic"}))
	h.Advance(40 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "side-model-anthropic-claude-sonnet-4-5"})) > 0 {
		t.Fatal("collapsing Anthropic group should hide its models")
	}
	h.Click(h.Get(utility.Query{ID: "side-models-group-anthropic"}))
	h.Advance(40 * time.Millisecond)

	// Filtering narrows to matching models across providers and Enter picks the first match.
	h.Click(h.Get(utility.Query{ID: "side-models-filter"}))
	h.Type("gpt5mini")
	h.Advance(60 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "side-model-openai-gpt-5-mini"})) == 0 {
		t.Fatalf("compact filter 'gpt5mini' did not match gpt-5-mini:\n%s", h.Screen().String())
	}
	if len(h.Find(utility.Query{ID: "side-model-anthropic-claude-opus-4-5"})) > 0 {
		t.Fatal("non-matching model should be filtered out")
	}
	h.Press("enter")
	h.Advance(40 * time.Millisecond)
	if pickedProv != "openai" || pickedModel != "gpt-5-mini" {
		t.Fatalf("Enter in filter picked (%q, %q), want (openai, gpt-5-mini)", pickedProv, pickedModel)
	}

	// Escape clears the filter without closing the panel.
	h.Press("esc")
	h.Advance(60 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "side-model-anthropic-claude-opus-4-5"})) == 0 {
		t.Fatal("Esc in filter should restore all provider models")
	}

	// Clicking a model directly invokes OnSelectModel, and refresh/setup work cleanly.
	h.Click(h.Get(utility.Query{ID: "side-model-anthropic-claude-opus-4-5"}))
	h.Advance(40 * time.Millisecond)
	if pickedProv != "anthropic" || pickedModel != "claude-opus-4-5" {
		t.Fatalf("click picked (%q, %q), want (anthropic, claude-opus-4-5)", pickedProv, pickedModel)
	}
	h.Click(h.Get(utility.Query{ID: "side-models-refresh"}))
	h.Advance(40 * time.Millisecond)
	if refreshed != 1 {
		t.Fatalf("refresh clicks = %d, want 1", refreshed)
	}
	h.Click(h.Get(utility.Query{ID: "side-models-setup-deepseek"}))
	h.Advance(40 * time.Millisecond)
	if gotRoute.View != nav.ViewSettings || gotRoute.Category != nav.SettingsIntegrations || gotRoute.Leaf != "providers" || gotRoute.Target != "prov:deepseek" {
		t.Fatalf("setup click routed to %+v, want Settings Integrations/providers prov:deepseek", gotRoute)
	}
}
