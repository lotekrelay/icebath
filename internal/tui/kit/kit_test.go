package kit_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func TestPluralAndFormatDurationShort(t *testing.T) {
	if got := kit.Plural(0, "item", "items"); got != "0 items" {
		t.Fatalf("Plural(0) = %q, want %q", got, "0 items")
	}
	if got := kit.Plural(1, "item", "items"); got != "1 item" {
		t.Fatalf("Plural(1) = %q, want %q", got, "1 item")
	}
	if got := kit.Plural(3, "item", "items"); got != "3 items" {
		t.Fatalf("Plural(3) = %q, want %q", got, "3 items")
	}
	if got := kit.Plural64(1, "job", "jobs"); got != "1 job" {
		t.Fatalf("Plural64(1) = %q, want %q", got, "1 job")
	}
	if got := kit.Plural64(42, "job", "jobs"); got != "42 jobs" {
		t.Fatalf("Plural64(42) = %q, want %q", got, "42 jobs")
	}

	cases := []struct {
		in   time.Duration
		want string
	}{
		{-time.Second, ""},
		{0, ""},
		{1 * time.Millisecond, "<1s"},
		{500 * time.Millisecond, "<1s"},
		{999 * time.Millisecond, "<1s"},
		{time.Second, "1s"},
		{45 * time.Second, "45s"},
		{3*time.Minute + 12*time.Second, "3m 12s"},
		{2 * time.Hour, "2h"},
		{1*time.Hour + 20*time.Minute, "1h 20m"},
	}
	for _, tc := range cases {
		if got := kit.FormatDurationShort(tc.in); got != tc.want {
			t.Fatalf("FormatDurationShort(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestResponsiveWorkbenchZeroRemountAcrossBreakpoint(t *testing.T) {
	mounts := 0
	statefulRight := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		count, setCount := state.UseState(c, 0)
		state.UseEffect(c, func() state.Cleanup {
			mounts++
			return nil
		}, state.OnMount)
		return kit.PrimaryBtn("inc-btn", fmt.Sprintf("Count %d", count), style.Primary, func() {
			setCount(count + 1)
		})
	})

	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		items := []kit.SegmentOption{
			{Value: "one", Label: "One"},
			{Value: "two", Label: "Two"},
		}
		return kit.SidebarWorkbench(th, "wb-test", vp, "Menu", items, "one", func(string) {}, nil, statefulRight(struct{}{}))
	})

	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 140, H: 36},
			Theme: theme.Dark,
		},
	})

	h.Click(h.Get(utility.Query{ID: "inc-btn"}))
	h.Advance(30 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Count 1"})) == 0 {
		t.Fatalf("expected Count 1 after click")
	}

	// Cross below WideFrom (104) and back above WideFrom.
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(30 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Count 1"})) == 0 {
		t.Fatalf("state lost when shrinking across WideFrom")
	}
	if len(h.Find(utility.Query{ID: "wb-test-compact-sec"})) == 0 {
		t.Fatalf("expected compact switcher below WideFrom")
	}

	h.Click(h.Get(utility.Query{ID: "inc-btn"}))
	h.Advance(30 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Count 2"})) == 0 {
		t.Fatalf("expected Count 2 after compact click")
	}

	h.Resize(style.Size{W: 140, H: 36})
	h.Advance(30 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "Count 2"})) == 0 {
		t.Fatalf("state lost when expanding across WideFrom")
	}
	if mounts != 1 {
		t.Fatalf("right child mounted %d times across resize, want 1 (zero remount)", mounts)
	}
}

func TestHeaderBarInteractiveCallbacksAndZeroPUA(t *testing.T) {
	var serverClicks, profileClicks, pausedClicks, updateClicks, brandClicks, contextClicks int

	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		return kit.HeaderBar(th, vp, kit.HeaderProps{
			ContextLabel:  "Work / Boards",
			ServerName:    "local",
			ProfileName:   "work",
			Paused:        true,
			UpdateVersion: "v3.2.1",
			HasUnread:     true,
			OnBrand:       func() { brandClicks++ },
			OnContext:     func() { contextClicks++ },
			OnServer:      func() { serverClicks++ },
			OnProfile:     func() { profileClicks++ },
			OnPaused:      func() { pausedClicks++ },
			OnUpdate:      func() { updateClicks++ },
		})
	})

	km := keys.DefaultMap().With(component.KeyMap{keys.CmdPalette: {"ctrl+p"}})
	h := utility.Render(t, element.Provide(component.KeyBindings, km, root(struct{}{})), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 144, H: 40},
			Theme: theme.Dark,
		},
	})

	// Palette trigger dynamically reflects rebound KeyBindings ("Ctrl+P", never hardcoded "Ctrl+K").
	scrWide := h.Screen().String()
	if !strings.Contains(scrWide, "Ctrl+P") {
		t.Fatalf("expected wide header palette trigger to display rebound Ctrl+P:\n%s", scrWide)
	}
	// Zero Nerd Font PUA glyphs anywhere in HeaderBar.
	for _, r := range scrWide {
		if r >= 0xE000 && r <= 0xF8FF {
			t.Fatalf("HeaderBar rendered Nerd Font PUA glyph U+%04X:\n%s", r, scrWide)
		}
	}
	// Voice indicator MUST be 0 cells when idle.
	if len(h.Find(utility.Query{ID: "hdr-voice"})) > 0 {
		t.Fatalf("idle header must not render hdr-voice")
	}

	for _, id := range []string{"hdr-brand", "hdr-context", "hdr-server", "hdr-profile", "hdr-paused", "hdr-update"} {
		h.Click(h.Get(utility.Query{ID: id}))
		h.Advance(16 * time.Millisecond)
	}
	if brandClicks != 1 || contextClicks != 1 || serverClicks != 1 || profileClicks != 1 || pausedClicks != 1 || updateClicks != 1 {
		t.Fatalf("header clicks = (brand:%d ctx:%d server:%d profile:%d paused:%d update:%d), want all 1",
			brandClicks, contextClicks, serverClicks, profileClicks, pausedClicks, updateClicks)
	}

	// Compact header (80x24): Palette trigger remains legible ("Jump · ^P", never collapses to bare icon) and zero PUA.
	h.Resize(style.Size{W: 80, H: 24})
	h.Advance(30 * time.Millisecond)
	scrCompact := h.Screen().String()
	if !strings.Contains(scrCompact, "Jump · ^P") {
		t.Fatalf("compact header must show legible 'Jump · ^P' trigger:\n%s", scrCompact)
	}
	for _, r := range scrCompact {
		if r >= 0xE000 && r <= 0xF8FF {
			t.Fatalf("compact HeaderBar rendered Nerd Font PUA glyph U+%04X:\n%s", r, scrCompact)
		}
	}
}

func TestModalDialogClearsActiveToastsKeepsHistory(t *testing.T) {
	var histLen int
	var activeCount int

	inner := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		toasts := state.Use(c, component.Toasts)
		hist := state.Use(c, toasts.History())
		histLen = len(hist)
		activeCount = 0
		for _, item := range hist {
			if item.Active {
				activeCount++
			}
		}
		open, setOpen := state.UseState(c, false)
		var dlg element.Node
		if open {
			dlg = kit.ModalDialog(th, kit.ModalDialogProps{
				ID:      "test-modal",
				Title:   "Confirm",
				OnClose: func() { setOpen(false) },
			}, component.Text("Dialog body", style.Style{FG: th.FG}))
		}
		return component.Col(component.Props{Width: style.Full, Height: style.Full, Gap: 1},
			kit.PrimaryBtn("push-toast", "Push toast", style.Primary, func() {
				toasts.Push(component.Toast{
					Notification: app.Notification{Title: "Saved changes"},
					Duration:     10 * time.Second,
				})
			}),
			kit.PrimaryBtn("open-modal", "Open modal", style.Primary, func() {
				setOpen(true)
			}),
			dlg,
		)
	})

	h := utility.Render(t, component.ToastProvider(component.ToastProviderProps{}, inner(struct{}{})), &utility.Options{
		Options: app.Options{
			Size:  style.Size{W: 120, H: 36},
			Theme: theme.Dark,
		},
	})

	h.Click(h.Get(utility.Query{ID: "push-toast"}))
	h.Advance(30 * time.Millisecond)
	if histLen != 1 || activeCount != 1 {
		t.Fatalf("after push: hist=%d active=%d, want 1/1", histLen, activeCount)
	}

	h.Click(h.Get(utility.Query{ID: "open-modal"}))
	h.Advance(30 * time.Millisecond)
	if len(h.Find(utility.Query{ID: "test-modal"})) == 0 {
		t.Fatalf("expected modal to open")
	}
	if activeCount != 0 {
		t.Fatalf("opening ModalDialog left %d active floating toasts, want 0", activeCount)
	}
	if histLen != 1 {
		t.Fatalf("opening ModalDialog dropped toast history (len=%d), want 1", histLen)
	}
}

func TestModalFooterDividerAndAutoTextAreaAndHeaderNoHamburger(t *testing.T) {
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		vp := state.Use(c, app.Viewport)
		txt, setTxt := state.UseState(c, "Line 1")
		return component.Col(component.Props{Width: style.Full, Height: style.Full},
			kit.HeaderBar(th, vp, kit.HeaderProps{ServerName: "local", ProfileName: "default"}),
			kit.ModalDialog(th, kit.ModalDialogProps{
				ID:         "m-foot-test",
				Title:      "Test dialog",
				SubHeader:  kit.SegmentedBar("m-tab", []kit.SegmentOption{{Value: "a", Label: "One"}, {Value: "b", Label: "Two"}}, "a", func(string) {}),
				FooterLeft: component.Text("Very long footer status line that should never crush the Close button on the right side", style.Style{FG: th.FGSecondary, TextWrap: style.WrapTruncate}),
				Actions: []element.Node{
					kit.PrimaryBtn("m-close-btn", "Close", style.Primary, func() {}),
				},
			},
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:          "m-area",
					Value:       state.Bind(txt, setTxt),
					Placeholder: "Explain why...",
					MinRows:     1,
					MaxRows:     5,
					InModal:     true,
				}),
			),
		)
	})

	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 100, H: 30}, Theme: theme.Dark},
	})
	h.Advance(30 * time.Millisecond)

	if len(h.Find(utility.Query{ID: "hdr-sessions"})) > 0 {
		t.Fatalf("HeaderBar must not render hdr-sessions hamburger; it belongs floating in Chat")
	}
	btn := h.Get(utility.Query{ID: "m-close-btn"})
	if btn.Layout().Bounds.W < 7 || btn.Layout().Truncated {
		t.Fatalf("Close button crushed/truncated: bounds=%+v truncated=%v", btn.Layout().Bounds, btn.Layout().Truncated)
	}
	area1 := h.Get(utility.Query{ID: "m-area"}).Layout().Bounds.H
	h.Click(h.Get(utility.Query{ID: "m-area"}))
	h.Press("end")
	h.Press("enter")
	h.Type("Line 2")
	h.Press("enter")
	h.Type("Line 3")
	h.Advance(30 * time.Millisecond)
	area2 := h.Get(utility.Query{ID: "m-area"}).Layout().Bounds.H
	if area2 <= area1 {
		t.Fatalf("AutoTextArea did not auto-grow on newlines: before=%d after=%d", area1, area2)
	}
	t.Log("\n" + h.Screen().String())
}

func TestModalFooterRightAlignedWhenFooterLeftNil(t *testing.T) {
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		return kit.ModalDialog(th, kit.ModalDialogProps{
			ID:       "m-no-left",
			Title:    "Right aligned footer",
			MaxWidth: 64,
			Actions: []element.Node{
				kit.SecondaryBtn("m-cancel", "Cancel", style.ToneAuto, func() {}),
				kit.PrimaryBtn("m-save", "Save", style.Primary, func() {}),
			},
		}, component.Text("Body content", style.Style{FG: th.FG}))
	})

	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 100, H: 24}, Theme: theme.Dark},
	})
	h.Advance(30 * time.Millisecond)

	closeBtn := h.Get(utility.Query{ID: "m-no-left-close"}).Layout().Bounds
	saveBtn := h.Get(utility.Query{ID: "m-save"}).Layout().Bounds
	closeRight := closeBtn.X + closeBtn.W
	saveRight := saveBtn.X + saveBtn.W
	if saveRight < closeRight-1 || saveRight > closeRight+1 {
		t.Fatalf("Save button not right-aligned with modal header ×: saveRight=%d closeRight=%d\n%s", saveRight, closeRight, h.Screen().String())
	}
	t.Log("\n" + h.Screen().String())
}

func TestActionMenuSymmetricDividersAndKeyboardNav(t *testing.T) {
	var picked []string
	var closed int
	items := []kit.ActionMenuItem{
		{ID: "pin", Label: "Pin", Run: func() { picked = append(picked, "pin") }},
		{ID: "rename", Label: "Rename", Run: func() { picked = append(picked, "rename") }},
		{ID: "clone", Label: "Clone session", DividerBefore: true, Run: func() { picked = append(picked, "clone") }},
		{ID: "copy", Label: "Copy transcript", Run: func() { picked = append(picked, "copy") }},
		{ID: "delete", Label: "Delete", DividerBefore: true, Danger: true, Run: func() { picked = append(picked, "delete") }},
	}

	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		return component.Box(component.Props{
			Width:   style.Cells(26),
			Padding: style.All(0),
		}, kit.ActionMenu(kit.ActionMenuProps{
			ID:      "test-menu",
			Label:   "Session actions",
			Items:   items,
			OnClose: func() { closed++ },
		}))
	})

	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 60, H: 24}, Theme: theme.Dark},
	})
	h.Advance(40 * time.Millisecond)

	menu := h.Get(utility.Query{ID: "test-menu"}).Layout().Bounds
	pin := h.Get(utility.Query{ID: "test-menu-item-pin"}).Layout().Bounds
	rename := h.Get(utility.Query{ID: "test-menu-item-rename"}).Layout().Bounds
	clone := h.Get(utility.Query{ID: "test-menu-item-clone"}).Layout().Bounds
	copyItem := h.Get(utility.Query{ID: "test-menu-item-copy"}).Layout().Bounds
	del := h.Get(utility.Query{ID: "test-menu-item-delete"}).Layout().Bounds

	seps := h.Find(utility.Query{Role: "separator"})
	if len(seps) != 2 {
		t.Fatalf("expected 2 standalone menu separators, got %d\n%s", len(seps), h.Screen().String())
	}

	div1 := seps[0].Layout().Bounds
	div2 := seps[1].Layout().Bounds
	checkSymmetric := func(name string, prev, div, next style.Rect) {
		t.Helper()
		gapAbove := div.Y - (prev.Y + prev.H)
		gapBelow := next.Y - (div.Y + div.H)
		if gapAbove != 1 || gapBelow != 1 {
			t.Fatalf("%s spacing asymmetric: above=%d below=%d (prev=%+v div=%+v next=%+v)\n%s",
				name, gapAbove, gapBelow, prev, div, next, h.Screen().String())
		}
	}
	checkSymmetric("divider 1", rename, div1, clone)
	checkSymmetric("divider 2", copyItem, div2, del)

	topPad := pin.Y - menu.Y
	botPad := (menu.Y + menu.H) - (del.Y + del.H)
	if topPad != 1 || botPad != 1 {
		t.Fatalf("menu vertical padding asymmetric: top=%d bottom=%d (menu=%+v pin=%+v del=%+v)",
			topPad, botPad, menu, pin, del)
	}

	// Keyboard Down crosses dividers smoothly without getting stuck on separators.
	h.Press("down") // pin (index 0)
	h.Press("down") // rename (index 1)
	h.Press("down") // clone (index 2, crosses divider 1)
	h.Press("enter")
	h.Advance(30 * time.Millisecond)

	h.Press("end") // delete (index 4, crosses divider 2)
	h.Press("space")
	h.Advance(30 * time.Millisecond)

	h.Press("home") // pin
	h.Press("down") // rename
	h.Press("up")   // pin
	h.Press("enter")
	h.Advance(30 * time.Millisecond)

	want := []string{"clone", "delete", "pin"}
	if len(picked) != len(want) || picked[0] != want[0] || picked[1] != want[1] || picked[2] != want[2] {
		t.Fatalf("keyboard activation order = %v, want %v", picked, want)
	}
	if closed != 3 {
		t.Fatalf("OnClose called %d times, want 3", closed)
	}
}

func TestSplitButtonPopoverIsBorderless(t *testing.T) {
	chosen := ""
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		return component.Box(component.Props{Width: style.Full, Height: style.Full, Padding: style.All(2)},
			kit.SplitButton(kit.SplitButtonProps{
				ID:      "sb-test",
				Label:   "Sign in",
				Primary: true,
				Options: []kit.SplitOption{
					{ID: "sub", Label: "Subscription", Run: func() { chosen = "sub" }},
					{ID: "key", Label: "Add API key", DividerBefore: true, Run: func() { chosen = "key" }},
				},
			}),
		)
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 60, H: 20}, Theme: theme.Dark},
	})
	h.Advance(40 * time.Millisecond)

	h.Click(h.Get(utility.Query{ID: "sb-test-more"}))
	h.Advance(40 * time.Millisecond)

	pop := h.Get(utility.Query{ID: "sb-test-popover"})
	scr := h.Screen()
	b := pop.Layout().Bounds
	for y := b.Y; y < b.Y+b.H; y++ {
		for x := b.X; x < b.X+b.W; x++ {
			if y == b.Y || y == b.Y+b.H-1 || x == b.X || x == b.X+b.W-1 {
				g := scr.At(style.Point{X: x, Y: y}).Text
				switch g {
				case "╭", "╮", "╰", "╯", "│", "┌", "┐", "└", "┘":
					t.Fatalf("SplitButton popover rendered outer border glyph %q at (%d,%d)\n%s", g, x, y, scr.String())
				}
			}
		}
	}

	h.Press("down")
	h.Press("enter")
	h.Advance(40 * time.Millisecond)
	if chosen != "key" {
		t.Fatalf("SplitButton keyboard select = %q, want %q", chosen, "key")
	}
}

func TestActionMenuSkipsDisabledItems(t *testing.T) {
	var picked []string
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		return component.Box(component.Props{Width: style.Cells(30), Height: style.Cells(12)},
			kit.ActionMenu(kit.ActionMenuProps{
				ID:    "dis-menu",
				Label: "Disabled menu",
				Items: []kit.ActionMenuItem{
					{ID: "first", Label: "Disabled first", Disabled: true, Run: func() { picked = append(picked, "first") }},
					{ID: "second", Label: "Enabled second", Run: func() { picked = append(picked, "second") }},
					{ID: "third", Label: "Disabled third", Disabled: true, Run: func() { picked = append(picked, "third") }},
				},
			}),
		)
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 40, H: 14}, Theme: theme.Dark},
	})
	h.Advance(30 * time.Millisecond)

	h.Click(h.Get(utility.Query{ID: "dis-menu-item-first"}))
	h.Advance(20 * time.Millisecond)
	if len(picked) != 0 {
		t.Fatalf("clicking disabled item fired Run: %v", picked)
	}

	h.Press("down")
	h.Press("enter")
	h.Advance(20 * time.Millisecond)
	if len(picked) != 1 || picked[0] != "second" {
		t.Fatalf("keyboard nav did not skip disabled items: got %v, want [second]", picked)
	}
}

func TestSegmentedBarClickInModal(t *testing.T) {
	var cur string
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		th := state.Use(c, app.Theme)
		choice, setChoice := state.UseState(c, "")
		cur = choice
		return kit.ModalDialog(th, kit.ModalDialogProps{
			ID:       "seg-modal",
			Title:    "Worktree",
			MaxWidth: 76,
			OnClose:  func() {},
		}, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, JustifyContent: style.SpaceBetween, FlexWrap: style.On, FlexShrink: style.Off},
			kit.SegmentedBar("wt-choice", []kit.SegmentOption{
				{ID: "wt-choice-auto", Label: "Auto", Value: ""},
				{Label: "Keep", Value: "keep"},
				{Label: "Archive", Value: "archive"},
				{Label: "Discard", Value: "discard"},
			}, choice, setChoice),
			kit.SecondaryBtn("wt-settle", "Apply", style.Primary, func() {}),
		))
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: style.Size{W: 144, H: 44}, Theme: theme.Dark},
	})
	h.Advance(30 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "wt-choice-archive"}))
	h.Advance(30 * time.Millisecond)
	if cur != "archive" {
		t.Fatalf("clicking wt-choice-archive selected %q, want archive", cur)
	}
}
