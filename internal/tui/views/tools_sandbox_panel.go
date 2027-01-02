package views

import (
	"context"
	"strings"
	"sync"
	"time"

	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type sandboxPanelData struct {
	Rev      uint64
	Loaded   bool
	Err      string
	Backends *terminalv1.BackendsResponse
}

// SandboxPanelProps configures the inline execution sandbox card (used inside System -> Safety).
type SandboxPanelProps struct {
	Runtime    *rt.Runtime
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// SandboxPanel probes available execution sandboxes and lets the user switch or prepare one inline.
var SandboxPanel = component.New(func(c *state.Ctx, p SandboxPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(sandboxPanelData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	prepTarget, setPrepTarget := state.UseState[*backendPrepareTarget](c, nil)

	update := func(fn func(*sandboxPanelData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Backend == nil {
			update(func(d *sandboxPanelData) { d.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Backend.Backends(bg, &terminalv1.BackendsRequest{Folder: p.Runtime.CWD()})
			update(func(d *sandboxPanelData) {
				d.Loaded = true
				if err != nil {
					d.Err = rt.DescribeError(err).Message
				} else {
					d.Err = ""
					d.Backends = resp
				}
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress, shell.Connected))

	svcs := p.Runtime.Services()
	var rows []element.Node
	if data.Err != "" {
		rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if v := strings.TrimSpace(data.Backends.GetVariable()); v != "" {
		rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
			component.Text("Active sandbox backend is overridden by environment variable "+v+".", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
		))
	}

	bks := data.Backends.GetBackends()
	var cardRows []element.Node
	if !data.Loaded && data.Backends == nil {
		cardRows = append(cardRows, kit.LoadingRow(t, "Probing execution backends..."))
	} else if len(bks) == 0 && data.Err == "" {
		cardRows = append(cardRows, component.Text("No execution backends reported.", style.Style{FG: t.FGSecondary}))
	} else {
		for _, b := range bks {
			bk := b
			bname := bk.GetName()
			btitle := bk.GetTitle()
			dot := style.NoColor
			switch {
			case bk.GetMissing():
				if bk.GetSelected() {
					dot = t.Danger
				} else {
					dot = t.FGDisabled
				}
			case !bk.GetReady():
				if bk.GetSelected() {
					dot = t.Danger
				} else {
					dot = t.Warning
				}
			default:
				dot = t.Success
			}

			var right []element.Node
			cfgSetting := ""
			for _, chk := range bk.GetChecks() {
				if chk != nil && !chk.GetOk() && chk.GetSetting() != "" {
					cfgSetting = chk.GetSetting()
					break
				}
			}
			if p.OnNavigate != nil && (cfgSetting != "" || bk.GetSection() != "") {
				sec, key := bk.GetSection(), cfgSetting
				right = append(right, kit.SecondaryBtn("sb-cfg-"+bname, "Configure", style.ToneAuto, func() {
					if key != "" {
						p.OnNavigate(nav.ResolveConfigRoute(key, ""))
					} else {
						p.OnNavigate(nav.ResolveConfigRoute(sec, sec))
					}
				}))
			}
			if !bk.GetSelected() && !bk.GetMissing() && svcs != nil && svcs.Backend != nil {
				useTone := style.ToneAuto
				if bk.GetReady() {
					useTone = style.Primary
				}
				right = append(right, kit.SecondaryBtn("sb-use-"+bname, "Use", useTone, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						resp, err := svcs.Backend.Use(bg, &terminalv1.UseRequest{Backend: bname, Folder: p.Runtime.CWD()})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						if p.OnNotice != nil {
							note := strings.TrimSpace(resp.GetNote())
							switch {
							case resp.GetHeld():
								if note == "" {
									note = "Saved " + btitle + ", but an environment variable overrides the active backend."
								}
								p.OnNotice(note)
							case note != "":
								p.OnNotice(note)
							default:
								p.OnNotice("Sandbox switched to " + btitle)
							}
						}
						reload()
					}()
				}))
			}
			showPrepare := bk.GetPrepares() && !bk.GetMissing() && svcs != nil && svcs.Backend != nil
			if showPrepare {
				right = append(right, kit.SecondaryBtn("sb-prep-"+bname, "Prepare", style.ToneAuto, func() {
					setPrepTarget(&backendPrepareTarget{Name: bname, Title: btitle})
				}))
			}

			var metaParts []string
			if bk.GetSelected() {
				metaParts = append(metaParts, "Active")
			}
			if bk.GetState() != "" && (!bk.GetSelected() || !bk.GetReady()) {
				metaParts = append(metaParts, bk.GetState())
			}
			desc := toolsCleanSandboxAbout(bk.GetAbout())
			var leftNotes []element.Node
			if !bk.GetReady() {
				if note := conciseBackendHint(bk); note != "" {
					noteColor := t.FGDisabled
					if bk.GetSelected() {
						noteColor = t.Danger
					}
					leftNotes = append(leftNotes, component.Text(note, style.Style{FG: noteColor, TextWrap: style.WrapWord}))
				}
			}
			if showPrepare && bk.GetReadies() != "" {
				leftNotes = append(leftNotes, component.Text(bk.GetReadies(), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}))
			}
			cardRows = append(cardRows, kit.AlignedDotListRow(t, dot, btitle, strings.Join(metaParts, " · "), desc, leftNotes, 0, right...))
		}
	}

	var headRight element.Node
	if p.OnNavigate != nil {
		headRight = kit.SecondaryBtn("sb-settings", "Settings", style.ToneAuto, func() {
			p.OnNavigate(nav.SettingsRoute(nav.SettingsSecurity, "sandbox", "terminal", ""))
		})
	}
	if card := kit.GroupCard(t, "Execution sandbox", "Where shell commands run", headRight, cardRows...); card != nil {
		rows = append(rows, card)
	}
	if prepTarget != nil {
		tgt := *prepTarget
		rows = append(rows, backendPrepareDialog(backendPrepareDialogProps{
			Runtime:  p.Runtime,
			Target:   tgt,
			OnClose:  func() { setPrepTarget(nil) },
			OnNotice: p.OnNotice,
			OnDone:   reload,
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
})
