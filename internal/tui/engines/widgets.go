package engines

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	icebath "github.com/lotekrelay/icebath-server/v2"
	protocolv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/protocol/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type widgetState struct {
	Rev          uint64
	View         *protocolv1.WidgetView
	Err          string
	NeedsSetting bool
	SettingKey   string
}

// WidgetDialogProps opens any extension widget on-demand via Client.OpenWidget (OPEN_WIDGET / Extensions view).
// Widgets NEVER occupy top-level chrome or first-class buttons.
type WidgetDialogProps struct {
	Runtime    *rt.Runtime
	Widget     *extensionsv1.Widget
	Argument   string
	OnNavigate func(nav.Route)
	OnClose    func()
}

// WidgetDialog renders an active extension widget stream with async open, live resize, auto-close on Done,
// and full keyboard forwarding via WidgetRun.Press inside the unified Elevation-1 ModalDialog.
var WidgetDialog = component.New(func(c *state.Ctx, p WidgetDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	storeRef := state.UseRef(c, state.NewStore(widgetState{}))
	runMuRef := state.UseRef(c, &sync.Mutex{})
	runRef := state.UseRef[*icebath.WidgetRun](c, nil)
	snap := state.Use(c, storeRef.Current)
	reopenSeq, setReopenSeq := state.UseState(c, 0)
	enabling, setEnabling := state.UseState(c, false)

	cols := vp.W - 12
	if cols < 30 {
		cols = 30
	}
	if cols > 72 {
		cols = 72
	}
	rows := vp.H - 10
	if rows < 8 {
		rows = 8
	}
	if rows > 22 {
		rows = 22
	}

	widgetKey := ""
	if p.Widget != nil {
		widgetKey = p.Widget.GetExtension() + "/" + p.Widget.GetKey() + ":" + p.Argument
	}

	state.UseEffect(c, func() state.Cleanup {
		if p.Widget == nil {
			storeRef.Current.Set(widgetState{})
			return nil
		}
		cli := p.Runtime.Client()
		if cli == nil {
			storeRef.Current.Set(widgetState{Rev: 1, Err: "Disconnected from server"})
			return nil
		}

		storeRef.Current.Set(widgetState{})
		openCtx, cancel := context.WithCancel(p.Runtime.Ctx())
		var mu sync.Mutex
		var rev uint64
		initCols, initRows := cols, rows
		widget := p.Widget
		arg := p.Argument

		go func() {
			run, err := cli.OpenWidget(openCtx, widget, icebath.WidgetOptions{
				Argument: arg,
				Cols:     initCols,
				Rows:     initRows,
				Viewed: func(v *protocolv1.WidgetView) {
					if openCtx.Err() != nil {
						return
					}
					mu.Lock()
					rev++
					r := rev
					mu.Unlock()
					storeRef.Current.Set(widgetState{Rev: r, View: v})
				},
				Failed: func(err error) {
					if openCtx.Err() != nil {
						return
					}
					mu.Lock()
					rev++
					r := rev
					mu.Unlock()
					msg, needsSet, setKey := parseWidgetError(rt.DescribeError(err).Message, widget.GetKey())
					storeRef.Current.Set(widgetState{Rev: r, Err: msg, NeedsSetting: needsSet, SettingKey: setKey})
				},
			})
			if err != nil {
				if openCtx.Err() != nil {
					return
				}
				msg, needsSet, setKey := parseWidgetError(rt.DescribeError(err).Message, widget.GetKey())
				storeRef.Current.Set(widgetState{Rev: 1, Err: msg, NeedsSetting: needsSet, SettingKey: setKey})
				return
			}
			if openCtx.Err() != nil {
				run.Close()
				return
			}
			runMuRef.Current.Lock()
			runRef.Current = run
			runMuRef.Current.Unlock()

			// Watch WidgetService.Watch per widgets.proto so unloading the extension or changing mode closes the dialog.
			watchCtx, cancelWatch := context.WithCancel(openCtx)
			defer cancelWatch()
			go func() {
				_ = cli.FollowWidgets(watchCtx, icebath.ListFollow{}, func(list []*extensionsv1.Widget) {
					if watchCtx.Err() != nil {
						return
					}
					if !run.Listed(list) {
						run.Close()
					}
				})
			}()

			<-run.Done()
			runMuRef.Current.Lock()
			if runRef.Current == run {
				runRef.Current = nil
			}
			runMuRef.Current.Unlock()
			if openCtx.Err() != nil {
				return
			}
			if endErr := run.Err(); endErr != nil {
				mu.Lock()
				rev++
				r := rev
				mu.Unlock()
				msg, needsSet, setKey := parseWidgetError(rt.DescribeError(endErr).Message, widget.GetKey())
				storeRef.Current.Set(widgetState{Rev: r, Err: msg, NeedsSetting: needsSet, SettingKey: setKey})
				return
			}
			if p.OnClose != nil {
				p.OnClose()
			}
		}()

		return func() {
			cancel()
			runMuRef.Current.Lock()
			curRun := runRef.Current
			runRef.Current = nil
			runMuRef.Current.Unlock()
			if curRun != nil {
				curRun.Close()
			}
		}
	}, state.On(widgetKey, reopenSeq))

	state.UseEffect(c, func() state.Cleanup {
		runMuRef.Current.Lock()
		curRun := runRef.Current
		runMuRef.Current.Unlock()
		if curRun != nil {
			_ = curRun.Resize(cols, rows)
		}
		return nil
	}, state.On(cols, rows))

	if p.Widget == nil {
		return nil
	}

	title := widgetDisplayTitle(p.Widget)
	subtitle := strings.TrimSpace(p.Widget.GetExtension())
	if strings.EqualFold(subtitle, "icebath") {
		subtitle = ""
	}

	errMsg := snap.Err
	needsSetting := snap.NeedsSetting
	settingKey := snap.SettingKey
	if errMsg == "" && snap.View != nil {
		if viewErr := widgetViewErrorText(snap.View); viewErr != "" {
			errMsg, needsSetting, settingKey = parseWidgetError(viewErr, p.Widget.GetKey())
		}
	}

	var body element.Node
	actions := []element.Node{kit.SecondaryBtn("widget-close", "Close", style.ToneAuto, p.OnClose)}
	if errMsg != "" {
		if needsSetting {
			body = kit.TintPanel(t, style.Warning, 2, 0,
				component.Text(errMsg, style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			)
			targetSec := "widgets"
			targetKey := settingKey
			if targetKey == "" {
				targetSec = "extensions"
				targetKey = "extensions"
			}
			if p.OnNavigate != nil {
				actions = append(actions, kit.SecondaryBtn("widget-open-settings", "Open in Settings", style.ToneAuto, func() {
					if p.OnClose != nil {
						p.OnClose()
					}
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: targetSec, Target: targetKey})
				}))
			}
			if strings.HasSuffix(settingKey, ".enabled") {
				enLbl := "Enable"
				if enabling {
					enLbl = "Enabling..."
				}
				keyToEnable := settingKey
				actions = append(actions, kit.PrimaryBtn("widget-enable-now", enLbl, style.Primary, func() {
					cli := p.Runtime.Client()
					if cli == nil || enabling {
						return
					}
					setEnabling(true)
					go func() {
						defer setEnabling(false)
						_, err := cli.SaveSettings(p.Runtime.Ctx(), icebath.SettingsSave{
							Values:    []icebath.SettingValue{{Key: keyToEnable, Value: true}},
							Consented: true,
						})
						if err != nil {
							storeRef.Current.Set(widgetState{Rev: snap.Rev + 1, Err: rt.DescribeError(err).Message})
							return
						}
						setReopenSeq(reopenSeq + 1)
					}()
				}))
			}
		} else {
			body = kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			)
		}
	} else if snap.View == nil {
		body = kit.LoadingRow(t, "Opening widget...")
	} else {
		var lines []element.Node
		for _, wl := range snap.View.GetLines() {
			var spans []text.Span
			for _, sp := range wl.GetSpans() {
				ink := widgetRoleInk(t, sp.GetRole())
				if sp.GetBold() {
					ink.Attrs |= style.Bold
				}
				if sp.GetItalic() {
					ink.Attrs |= style.Italic
				}
				if sp.GetUnderline() {
					ink.Underline = style.UnderlineSingle
				}
				spans = append(spans, text.Span{Text: sp.GetText(), Ink: ink})
			}
			if len(spans) == 0 && len(wl.GetPicture()) > 0 {
				spans = append(spans, text.Span{
					Text: fmt.Sprintf("[image · %s · %s]", wl.GetPictureMime(), kit.FormatBytes(int64(len(wl.GetPicture())))),
					Ink:  style.Ink{FG: t.FGSecondary},
				})
			}
			wrapMode := style.WrapNone
			if len(snap.View.GetLines()) <= 2 {
				wrapMode = style.WrapWord
			}
			lines = append(lines, component.RichText(component.Props{Width: style.Full, TextWrap: wrapMode}, spans...))
		}
		body = component.Col(component.Props{Width: style.Full, Gap: 0}, lines...)
	}

	canvas := component.Box(component.Props{
		ID:        "widget-canvas",
		Width:     style.Full,
		Focusable: true,
		AutoFocus: true,
		OnKeyDown: func(ke *event.KeyEvent) {
			if ke == nil {
				return
			}
			if ke.Key == event.KeyEscape {
				ke.PreventDefault()
				ke.StopPropagation()
				if p.OnClose != nil {
					p.OnClose()
				}
				return
			}
			runMuRef.Current.Lock()
			curRun := runRef.Current
			runMuRef.Current.Unlock()
			if curRun == nil {
				return
			}
			key := mapWidgetKey(ke)
			if key == nil {
				return
			}
			ke.PreventDefault()
			ke.StopPropagation()
			_ = curRun.Press(key)
		},
	}, body)

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "widget-dialog",
		Title:    title,
		Subtitle: subtitle,
		MinWidth: 44,
		MaxWidth: 84,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, canvas)
})

func widgetDisplayTitle(w *extensionsv1.Widget) string {
	raw := strings.TrimSpace(w.GetKey())
	if spec := w.GetSpec(); spec != nil && strings.TrimSpace(spec.GetId()) != "" {
		raw = strings.TrimSpace(spec.GetId())
	}
	if raw == "" {
		return "Widget"
	}
	clean := strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(raw))
	r, sz := utf8.DecodeRuneInString(clean)
	if r == utf8.RuneError && sz == 0 {
		return "Widget"
	}
	return string(unicode.ToUpper(r)) + clean[sz:]
}

// widgetViewErrorText extracts the text of a short (1-2 line) error-like WidgetView so widgets that report
// missing settings via WidgetView lines get native Settings controls instead of raw /settings CLI hints.
func widgetViewErrorText(v *protocolv1.WidgetView) string {
	lines := v.GetLines()
	if len(lines) == 0 || len(lines) > 2 {
		return ""
	}
	hasErrRole := false
	var parts []string
	for _, wl := range lines {
		if len(wl.GetPicture()) > 0 {
			return ""
		}
		var b strings.Builder
		for _, sp := range wl.GetSpans() {
			if role := sp.GetRole(); role == protocolv1.Role_ROLE_ERROR || role == protocolv1.Role_ROLE_WARN {
				hasErrRole = true
			}
			b.WriteString(sp.GetText())
		}
		if s := strings.TrimSpace(b.String()); s != "" {
			parts = append(parts, s)
		}
	}
	full := strings.TrimSpace(strings.Join(parts, " "))
	if full == "" {
		return ""
	}
	low := strings.ToLower(full)
	if hasErrRole || strings.Contains(low, "/settings ") || strings.HasPrefix(full, "▲") || strings.HasPrefix(full, "⚠") || strings.HasPrefix(low, "error:") {
		return full
	}
	return ""
}

func parseWidgetError(raw, widgetKey string) (msg string, needsSetting bool, settingKey string) {
	msg = strings.TrimSpace(raw)
	msg = strings.TrimSpace(strings.TrimLeft(msg, "▲⚠ "))
	low := strings.ToLower(msg)
	needsSetting = strings.Contains(low, "disabled") || strings.Contains(low, "extension") || strings.Contains(low, "/settings ")
	if idx := strings.Index(low, "/settings "); idx >= 0 {
		rest := strings.TrimSpace(msg[idx+len("/settings "):])
		if fields := strings.Fields(rest); len(fields) > 0 {
			settingKey = strings.TrimRight(fields[0], ".,;:")
		}
		// Strip the CLI slash-command instruction so the TUI presents native Open in Settings / Enable controls.
		prefix := strings.TrimSpace(msg[:idx])
		if cut := strings.LastIndex(prefix, "."); cut >= 0 {
			msg = strings.TrimSpace(prefix[:cut+1])
		} else {
			lowPre := strings.ToLower(prefix)
			switch {
			case strings.HasSuffix(lowPre, "or set a default with"):
				msg = strings.TrimSpace(prefix[:len(prefix)-len("with")]) + " in Settings."
			case strings.HasSuffix(lowPre, "turn it on with"):
				msg = strings.TrimSpace(prefix[:len(prefix)-len("turn it on with")])
			case strings.HasSuffix(lowPre, "with"):
				msg = strings.TrimSpace(prefix[:len(prefix)-len("with")]) + " in Settings."
			default:
				msg = prefix
			}
		}
	}
	if settingKey == "" && needsSetting && widgetKey != "" {
		settingKey = "widgets." + widgetKey + ".enabled"
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		if settingKey != "" && !strings.HasSuffix(settingKey, ".enabled") {
			msg = "Configure this widget in Settings."
		} else {
			msg = "This widget is currently disabled."
		}
	}
	return msg, needsSetting, settingKey
}

func widgetRoleInk(t style.Theme, role protocolv1.Role) style.Ink {
	switch role {
	case protocolv1.Role_ROLE_PRIMARY, protocolv1.Role_ROLE_ACCENT:
		return style.Ink{FG: t.Primary}
	case protocolv1.Role_ROLE_MUTED, protocolv1.Role_ROLE_LABEL:
		return style.Ink{FG: t.FGSecondary}
	case protocolv1.Role_ROLE_OK:
		return style.Ink{FG: t.Success}
	case protocolv1.Role_ROLE_WARN:
		return style.Ink{FG: t.Warning}
	case protocolv1.Role_ROLE_ERROR:
		return style.Ink{FG: t.Danger}
	default:
		return style.Ink{FG: t.FG}
	}
}

func mapWidgetKey(ke *event.KeyEvent) *protocolv1.Key {
	if ke == nil {
		return nil
	}
	ctrl := ke.Mod&event.ModCtrl != 0
	alt := ke.Mod&event.ModAlt != 0
	shift := ke.Mod&event.ModShift != 0
	name := ""

	switch ke.Key {
	case event.KeyEnter:
		name = icebath.KeyEnter
	case event.KeyBackspace:
		name = icebath.KeyBackspace
	case event.KeyTab:
		name = icebath.KeyTab
	case event.KeyBackTab:
		name = icebath.KeyTab
		shift = true
	case event.KeyDelete:
		name = icebath.KeyDelete
	case event.KeyInsert:
		name = icebath.KeyInsert
	case event.KeyUp:
		name = icebath.KeyUp
	case event.KeyDown:
		name = icebath.KeyDown
	case event.KeyLeft:
		name = icebath.KeyLeft
	case event.KeyRight:
		name = icebath.KeyRight
	case event.KeyHome:
		name = icebath.KeyHome
	case event.KeyEnd:
		name = icebath.KeyEnd
	case event.KeyPageUp:
		name = icebath.KeyPageUp
	case event.KeyPageDown:
		name = icebath.KeyPageDown
	case event.KeySpace:
		name = icebath.KeySpace
	case event.KeyRune:
		if ke.Rune != 0 {
			name = strings.ToLower(string(ke.Rune))
		}
	default:
		if ke.Key >= event.KeyF1 && ke.Key <= event.KeyF24 {
			name = icebath.FunctionKey(int(ke.Key-event.KeyF1) + 1)
		}
	}

	txt := ke.Text
	if txt == "" && ke.Key == event.KeyRune && ke.Rune != 0 && !ctrl && !alt {
		txt = string(ke.Rune)
	}
	if name == "" && txt == "" {
		return nil
	}
	return &protocolv1.Key{
		Text:  txt,
		Name:  name,
		Ctrl:  ctrl,
		Alt:   alt,
		Shift: shift,
	}
}
