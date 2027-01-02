package engines

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	logsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/keys"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// ProfilesDialogProps configures the header @profile switcher modal.
type ProfilesDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnNotice func(string)
}

// ProfilesDialog opens directly over any workspace when clicking @default in the HeaderBar.
var ProfilesDialog = component.New(func(c *state.Ctx, p ProfilesDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	archiveAct, setArchiveAct := state.UseState(c, ArchiveAction(""))
	archiveTgt, setArchiveTgt := state.UseState(c, "")

	var body element.Node
	if p.Runtime.Services() == nil {
		body = kit.EmptyState(t, "Server not connected", "Start or connect to an Icebath server to manage profiles.", nil)
	} else {
		body = ProfilesPanel(ProfilesPanelProps{
			Runtime: p.Runtime,
			Compact: true,
			OnArchive: func(action ArchiveAction, target string) {
				setArchiveAct(action)
				setArchiveTgt(target)
			},
			OnNotice: p.OnNotice,
		})
	}

	var nodes []element.Node
	nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "profiles-dialog",
		Title:    "Profiles",
		Subtitle: "Active: @" + cmp.Or(shell.Profile, "default"),
		MaxWidth: 80,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.SecondaryBtn("profiles-dialog-done", "Close", style.ToneAuto, p.OnClose)},
	}, body))

	if archiveAct != "" {
		nodes = append(nodes, ArchiveDialog(ArchiveDialogProps{
			Runtime: p.Runtime,
			Action:  archiveAct,
			Target:  archiveTgt,
			OnClose: func() { setArchiveAct(""); setArchiveTgt("") },
			OnDone: func(msg string) {
				setArchiveAct("")
				setArchiveTgt("")
				if p.OnNotice != nil {
					p.OnNotice(msg)
				}
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, FlexShrink: style.Off}, nodes...)
})

// VoiceDialogProps configures the header Voice drawer modal.
type VoiceDialogProps struct {
	Runtime        *rt.Runtime
	InitialSection string
	NavSeq         uint64
	OnNavigate     func(nav.Route)
	OnClose        func()
	OnNotice       func(string)
}

type voiceDevicesSnap struct {
	Loaded bool
	Mics   int
	Spks   int
}

// VoiceDialog opens directly over any workspace from the HeaderBar microphone icon or /voice.
var VoiceDialog = component.New(func(c *state.Ctx, p VoiceDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)
	voiceSnap := state.Use(c, p.Runtime.Voice.Store)
	devStore := state.UseRef(c, state.NewStore(voiceDevicesSnap{}))
	devs := state.Use(c, devStore.Current)

	state.UseEffect(c, func() state.Cleanup {
		go func() {
			mics, _ := icebath.Microphones()
			spks, _ := icebath.Speakers()
			devStore.Current.Set(voiceDevicesSnap{Loaded: true, Mics: len(mics), Spks: len(spks)})
		}()
		return nil
	}, state.OnMount)

	var toggleAct element.Node
	if p.Runtime.Services() != nil {
		if voiceSnap.Active {
			toggleAct = kit.SecondaryBtn("voice-dlg-toggle", "Stop voice", style.Danger, func() {
				_ = p.Runtime.Voice.Toggle(p.Runtime.Ctx(), p.Runtime.Client(), shell.Profile, sess.SessionID)
			})
		} else {
			toggleAct = kit.PrimaryBtn("voice-dlg-toggle", "Start hands-free voice", style.Primary, func() {
				if err := p.Runtime.Voice.Toggle(p.Runtime.Ctx(), p.Runtime.Client(), shell.Profile, sess.SessionID); err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
			})
		}
	}

	var bodyNodes []element.Node
	if p.Runtime.Services() == nil {
		bodyNodes = append(bodyNodes, kit.EmptyState(t, "Server not connected", "Start or connect to an Icebath server to configure voice.", nil))
	} else {
		hwMeta := "Checking audio devices..."
		if devs.Loaded {
			hwMeta = kit.Plural(devs.Mics, "microphone", "microphones") + " · " + kit.Plural(devs.Spks, "speaker", "speakers")
		}
		voiceHint := cmp.Or(keys.Hint(c, keys.CmdVoice), "the voice command")
		hint := fmt.Sprintf("Use %s to toggle hands-free voice.", voiceHint)
		if voiceSnap.WakeArmed && voiceSnap.WakePhrase != "" {
			hint = fmt.Sprintf("Wake word armed for %q.", voiceSnap.WakePhrase)
		}
		bodyNodes = append(bodyNodes,
			kit.GroupCard(t, "Audio hardware", "", nil,
				kit.ListRow(t, "Local devices", hwMeta, hint, toggleAct),
			),
			VoicePanel(VoicePanelProps{
				Runtime:        p.Runtime,
				InitialSection: p.InitialSection,
				NavSeq:         p.NavSeq,
				OnNavigate: func(dest nav.Route) {
					if p.OnClose != nil {
						p.OnClose()
					}
					if p.OnNavigate != nil {
						p.OnNavigate(dest)
					}
				},
				OnNotice: p.OnNotice,
			}),
		)
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "voice-dialog",
		Title:    "Voice",
		Subtitle: "Hands-free speech, transcription, and wake word",
		MaxWidth: 82,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.SecondaryBtn("voice-dialog-done", "Close", style.ToneAuto, p.OnClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, bodyNodes...))
})

type activityServicesSnap struct {
	Rev      uint64
	Loaded   bool
	Err      string
	Services []*runnerv1.Service
}

// ActivityServicesPanel streams background services live inside the header Activity modal.
var ActivityServicesPanel = component.New(func(c *state.Ctx, p ActivityPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(activityServicesSnap{}))
	data := state.Use(c, storeRef.Current)

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			storeRef.Current.Set(activityServicesSnap{Rev: 1, Loaded: true})
			return nil
		}
		sf := cli.FollowBackgroundServices(p.Runtime.Ctx(), &runnerv1.ServicesRequest{}, func(resp *runnerv1.ServicesResponse) {
			cur := storeRef.Current.Get()
			storeRef.Current.Set(activityServicesSnap{
				Rev:      cur.Rev + 1,
				Loaded:   true,
				Services: append([]*runnerv1.Service(nil), resp.GetServices()...),
			})
		}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
			if ev.Kind == icebath.FollowEnded && ev.Err != nil {
				cur := storeRef.Current.Get()
				if len(cur.Services) == 0 {
					storeRef.Current.Set(activityServicesSnap{Rev: cur.Rev + 1, Loaded: true, Err: rt.DescribeError(ev.Err).Message})
				}
			}
		}})
		return func() { sf.Stop() }
	}, state.On(p.Runtime, shell.Profile))

	if !data.Loaded {
		return kit.LoadingRow(t, "Loading background services...")
	}
	if data.Err != "" && len(data.Services) == 0 {
		return kit.TintPanel(t, style.Danger, 2, 0, component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
	}
	if len(data.Services) == 0 {
		return kit.EmptyState(t, "No background services", "Managed services like key-proxy and chat relays appear here.", nil)
	}

	svcs := p.Runtime.Services()
	var rows []element.Node
	for _, svcItem := range data.Services {
		svc := svcItem
		hl := strings.ToLower(strings.TrimSpace(svc.GetHealth()))
		dot := t.FGDisabled
		switch hl {
		case "well":
			if svc.GetUp() {
				dot = t.Success
			}
		case "unwell":
			dot = t.Warning
		case "failed":
			dot = t.Danger
		}
		var acts []element.Node
		if svcs != nil && svcs.Runner != nil {
			for _, verb := range svc.GetVerbs() {
				v := verb
				lbl := map[string]string{"up": "Start", "down": "Stop", "restart": "Restart", "once": "Run once"}[v]
				if lbl == "" {
					lbl = v
				}
				tone := style.ToneAuto
				if v == "down" {
					tone = style.Danger
				}
				acts = append(acts, kit.SecondaryBtn("act-svc-"+svc.GetName()+"-"+v, lbl, tone, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
						defer cancel()
						resp, err := svcs.Runner.Control(bg, &runnerv1.ControlRequest{Name: svc.GetName(), Verb: v, Profile: shell.Profile})
						if p.OnNotice == nil {
							return
						}
						if err != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if msg := cmp.Or(resp.GetRefusal(), resp.GetDone()); msg != "" {
							p.OnNotice(msg)
						}
					}()
				}))
			}
		}
		stateLbl := ""
		if !svc.GetUp() || hl != "well" {
			stateLbl = hl
		}
		rows = append(rows, kit.DotListRow(t, dot, cmp.Or(svc.GetTitle(), svc.GetName()), stateLbl, cmp.Or(svc.GetUnwell(), svc.GetSaid(), svc.GetAbout()), acts...))
	}
	return kit.GroupCard(t, "", "", nil, rows...)
})

// ActivityPanelProps configures live sub-panels inside the header Activity modal.
type ActivityPanelProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

type activityLogsSnap struct {
	Rev     uint64
	Loaded  bool
	Err     string
	Records []*logsv1.Record
}

// ActivityLogsPanel streams recent server logs live inside the header Activity modal.
var ActivityLogsPanel = component.New(func(c *state.Ctx, p ActivityPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(activityLogsSnap{}))
	data := state.Use(c, storeRef.Current)
	level, setLevel := state.UseState(c, "all")
	paused, setPaused := state.UseState(c, false)
	pausedRef := state.UseRef(c, false)
	pausedRef.Current = paused

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			storeRef.Current.Set(activityLogsSnap{Rev: 1, Loaded: true})
			return nil
		}
		var mu sync.Mutex
		var lf *icebath.LogFollower
		syncLogs := func() {
			if pausedRef.Current {
				return
			}
			mu.Lock()
			cur := lf
			mu.Unlock()
			if cur == nil {
				return
			}
			recs := append([]*logsv1.Record(nil), cur.Records()...)
			if len(recs) > 120 {
				recs = recs[len(recs)-120:]
			}
			prev := storeRef.Current.Get()
			storeRef.Current.Set(activityLogsSnap{Rev: prev.Rev + 1, Loaded: true, Records: recs})
		}
		srvLevel := ""
		if level != "all" {
			srvLevel = level
		}
		f := cli.FollowLog(p.Runtime.Ctx(), &logsv1.ReadRequest{
			Count:  120,
			Filter: &logsv1.Filter{Level: srvLevel},
		}, func(icebath.LogChange) { syncLogs() }, icebath.LogOptions{Keep: 200})
		mu.Lock()
		lf = f
		mu.Unlock()
		syncLogs()
		return func() { f.Stop() }
	}, state.On(p.Runtime, shell.Profile, level))

	pauseLbl := "Pause"
	if paused {
		pauseLbl = "Resume"
	}
	toolbar := component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 1, FlexShrink: style.Off},
		kit.SegmentedBar("act-log-lvl", []kit.SegmentOption{
			{Label: "All", Value: "all"},
			{Label: "Warn+", Value: "warn"},
			{Label: "Error", Value: "error"},
		}, level, setLevel),
		kit.SecondaryBtn("act-log-pause", pauseLbl, style.ToneAuto, func() { setPaused(!paused) }),
	)

	var lines []element.Node
	if data.Err != "" && len(data.Records) == 0 {
		lines = append(lines, kit.TintPanel(t, style.Danger, 2, 0, component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord})))
	} else if !data.Loaded {
		lines = append(lines, kit.LoadingRow(t, "Streaming live logs..."))
	} else if len(data.Records) == 0 {
		lines = append(lines, kit.EmptyState(t, "No matching log records", "Live server logs stream here automatically.", nil))
	} else {
		for _, rec := range data.Records {
			lvl := strings.ToUpper(strings.TrimSpace(rec.GetLevel()))
			if lvl == "" {
				lvl = "INFO"
			}
			lvlFG := t.Primary
			switch lvl {
			case "WARN", "WARNING":
				lvlFG = t.Warning
			case "ERROR", "FATAL", "PANIC":
				lvlFG = t.Danger
			case "DEBUG", "TRACE":
				lvlFG = t.FGSecondary
			}
			ts := ""
			if rec.GetTime() != nil {
				ts = rec.GetTime().AsTime().Local().Format("15:04:05")
			}
			msg := cmp.Or(rec.GetMessage(), rec.GetLine())
			comp := strings.TrimSpace(rec.GetComponent())
			if comp != "" && strings.HasPrefix(strings.ToLower(msg), strings.ToLower(comp)+": ") {
				msg = msg[len(comp)+2:]
			}
			spans := []text.Span{
				{Text: ts + " ", Ink: style.Ink{FG: t.FGSecondary}},
				{Text: fmt.Sprintf("%-5s ", lvl), Ink: style.Ink{FG: lvlFG, Attrs: style.Bold}},
			}
			if comp != "" {
				spans = append(spans, text.Span{Text: comp + " ", Ink: style.Ink{FG: t.FGSecondary}})
			}
			spans = append(spans, text.Span{Text: msg, Ink: style.Ink{FG: t.FG}})
			for _, fld := range rec.GetFields() {
				if fld.GetName() != "" && fld.GetValue() != "" {
					spans = append(spans, text.Span{
						Text: fmt.Sprintf(" %s=%s", fld.GetName(), fld.GetValue()),
						Ink:  style.Ink{FG: t.FGSecondary},
					})
				}
			}
			lines = append(lines, component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord}, spans...))
		}
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		toolbar,
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...),
	)
})
