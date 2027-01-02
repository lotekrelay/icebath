package views

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	designv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/design/v1"
	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	petv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/pet/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type capData struct {
	Rev                uint64
	Loaded             bool
	Skills             *skillsv1.ListResponse
	SkillsErr          string
	SkillWrites        *skillsv1.WaitingResponse
	SkillChecks        map[string]string
	Curator            *curatorv1.StateResponse
	CuratorErr         string
	CuratorBusy        bool
	CuratorLive        string
	CuratorLines       []*curatorv1.Line
	CuratorLastPreview bool
	Design             *designv1.StatusResponse
	DesignErr          string
	Memory             *memoryv1.StateResponse
	MemoryErr          string
	Hooks              *hooksv1.ListResponse
	Extensions         []*extensionsv1.Extension
	SafeMode           bool
	Widgets            []*extensionsv1.Widget
	WidgetEnabled      map[string]bool
	WidgetHasToggle    map[string]bool
	Pets               *petv1.ListResponse
	PetsErr            string
	ExtDialog          extDialog
	ExtUpdating        bool
	ExtUpdates         *extensionsv1.UpdateAllResponse // answer of the last Update all, shown until closed
	ExtUpdatesPreview  bool
}

type capConfirmAction struct {
	ID      string
	Title   string
	Message string
	Label   string
	Tone    style.Tone
	Run     func()
}

// CapabilitiesViewProps configures Skills, Memory, Extensions, Hooks, Skill curator & Design system.
type CapabilitiesViewProps struct {
	Runtime      *rt.Runtime
	Viewport     style.Size
	InitialSec   string
	Argument     string
	Target       string
	NavSeq       uint64
	RefreshRev   int
	Embedded     bool
	OnNavigate   func(nav.Route)
	OnSignIn     func(engines.SignInRequest)
	OnOpenWidget func(w *extensionsv1.Widget, arg string)
	OnNotice     func(string)
}

// CapabilitiesView manages Skills, Memory, Extensions, Hooks, Skill curator, Design system, and on-demand Widgets.
// Companion pets & extension widgets live STRICTLY here on demand — NEVER in top-level chrome.
var CapabilitiesView = component.New(func(c *state.Ctx, p CapabilitiesViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(capData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	curatorCancelRef := state.UseRef[context.CancelFunc](c, nil)
	reloadGenRef := state.UseRef(c, &atomic.Uint64{})
	prevProfileRef := state.UseRef(c, shellSnap.Profile)
	data := state.Use(c, storeRef.Current)

	resolveSec := func(sec string) string {
		switch sec {
		case "curator", "design", "memory", "hooks", "extensions":
			return sec
		case "journey":
			return "memory"
		case "pets", "hatch":
			return "extensions"
		default:
			return "skills"
		}
	}
	initSec := resolveSec(p.InitialSec)
	initPetsTab := "installed"
	if p.InitialSec == "hatch" {
		initPetsTab = "hatch"
	}
	section, setSection := state.UseState(c, initSec)
	skillFilter, setSkillFilter := state.UseState(c, "")
	skillCategory, setSkillCategory := state.UseState(c, "")
	expandedMem, setExpandedMem := state.UseState(c, map[string]bool{})
	enablingWidget, setEnablingWidget := state.UseState(c, "")
	confirmDlg, setConfirmDlg := state.UseState[*capConfirmAction](c, nil)
	curTab, setCurTab := state.UseState(c, "runs")
	curManage, setCurManage := state.UseState(c, "")
	curCompare, setCurCompare := state.UseState[*curatorv1.Snapshot](c, nil)
	curChangesFor, setCurChangesFor := state.UseState(c, "")
	curReloadRev, setCurReloadRev := state.UseState[uint64](c, 0)
	memTab, setMemTab := state.UseState(c, func() string {
		if p.InitialSec == "journey" {
			return "journey"
		}
		return "stores"
	}())
	memDlg, setMemDlg := state.UseState[*memoryDialogState](c, nil)
	hookTab, setHookTab := state.UseState(c, "shell")
	hookDlg, setHookDlg := state.UseState[*hookDialogState](c, nil)
	skillTab, setSkillTab := state.UseState(c, "installed")
	skillDlg, setSkillDlg := state.UseState(c, skillDialog{})
	petsOpen, setPetsOpen := state.UseState(c, p.InitialSec == "pets" || p.InitialSec == "hatch")
	petsInitTab, setPetsInitTab := state.UseState(c, initPetsTab)
	petsInitPet, setPetsInitPet := state.UseState(c, func() string {
		if p.InitialSec == "pets" {
			return strings.TrimSpace(p.Argument)
		}
		return ""
	}())
	removeExt, setRemoveExt := state.UseState[*extensionsv1.Extension](c, nil)
	widgetArgTarget, setWidgetArgTarget := state.UseState[*extensionsv1.Widget](c, nil)
	designInstallOpen, setDesignInstallOpen := state.UseState(c, false)

	updateData := func(fn func(*capData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *capData) { d.Loaded = true })
			return
		}
		gen := reloadGenRef.Current.Add(1)
		cwd := p.Runtime.CWD()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var sk *skillsv1.ListResponse
			var skErr error
			var skWrites *skillsv1.WaitingResponse
			var cu *curatorv1.StateResponse
			var cuErr error
			var ds *designv1.StatusResponse
			var dsErr error
			var mem *memoryv1.StateResponse
			var memErr error
			var pets *petv1.ListResponse
			var petsErr error
			var cfgResp *configv1.ListResponse

			if svcs.Skills != nil {
				wg.Add(2)
				go func() {
					defer wg.Done()
					sk, skErr = svcs.Skills.List(bg, &skillsv1.ListRequest{Scope: &skillsv1.Scope{Directory: cwd}, Surface: icebath.KindTUI})
				}()
				go func() {
					defer wg.Done()
					skWrites, _ = svcs.Skills.Waiting(bg, &skillsv1.WaitingRequest{Scope: &skillsv1.Scope{Directory: cwd}})
				}()
			}
			if svcs.Curator != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					cu, cuErr = svcs.Curator.State(bg, &curatorv1.StateRequest{})
				}()
			}
			if svcs.Design != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ds, dsErr = svcs.Design.Status(bg, &designv1.StatusRequest{})
				}()
			}
			if svcs.Memory != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					mem, memErr = svcs.Memory.State(bg, &memoryv1.StateRequest{})
				}()
			}
			if svcs.Pet != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					pets, petsErr = svcs.Pet.List(bg, &petv1.ListRequest{})
				}()
			}
			if svcs.Config != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					cfgResp, _ = svcs.Config.List(bg, &configv1.ListRequest{})
				}()
			}
			wg.Wait()
			if reloadGenRef.Current.Load() != gen {
				return
			}
			wigEnabled := map[string]bool{}
			wigHasToggle := map[string]bool{}
			if cfgResp != nil {
				for _, st := range cfgResp.GetSettings() {
					k := st.GetKey()
					if strings.HasPrefix(k, "widgets.") && strings.HasSuffix(k, ".enabled") {
						name := strings.TrimSuffix(strings.TrimPrefix(k, "widgets."), ".enabled")
						if name != "" && !strings.Contains(name, ".") {
							wigHasToggle[name] = true
							raw := strings.ToLower(strings.TrimSpace(icebath.ValueText(st.GetValue())))
							wigEnabled[name] = raw == "true" || raw == "1" || raw == "yes"
						}
					}
				}
			}
			errMsg := func(err error) string {
				if err == nil {
					return ""
				}
				return rt.DescribeError(err).Message
			}
			updateData(func(d *capData) {
				d.Loaded = true
				d.Skills = sk
				d.SkillsErr = errMsg(skErr)
				d.SkillWrites = skWrites
				d.Curator = cu
				d.CuratorErr = errMsg(cuErr)
				d.Design = ds
				d.DesignErr = errMsg(dsErr)
				d.Memory = mem
				d.MemoryErr = errMsg(memErr)
				d.Pets = pets
				d.PetsErr = errMsg(petsErr)
				if cfgResp != nil {
					d.WidgetEnabled = wigEnabled
					d.WidgetHasToggle = wigHasToggle
				}
			})
		}()
	}

	// Live streams for Hooks, Extensions, and Widgets + cleanup of any active Curator run stream.
	state.UseEffect(c, func() state.Cleanup {
		if prevProfileRef.Current != shellSnap.Profile {
			prevProfileRef.Current = shellSnap.Profile
			reloadGenRef.Current.Add(1)
			updateData(func(d *capData) {
				rev := d.Rev
				*d = capData{Rev: rev}
			})
			setConfirmDlg(nil)
			setMemDlg(nil)
			setHookDlg(nil)
			setSkillDlg(skillDialog{})
			setPetsOpen(false)
			setCurManage("")
			setCurCompare(nil)
			setCurChangesFor("")
			setRemoveExt(nil)
			setWidgetArgTarget(nil)
			setDesignInstallOpen(false)
			setSkillFilter("")
			setSkillCategory("")
		}
		reload()
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		streamCtx, cancelStreams := context.WithCancel(p.Runtime.Ctx())
		hf := cli.FollowHooks(streamCtx, &hooksv1.ListRequest{}, func(resp *hooksv1.ListResponse) {
			updateData(func(d *capData) { d.Hooks = resp })
		}, icebath.FollowOptions{})
		go func() {
			_ = cli.FollowExtensions(streamCtx, icebath.ListFollow{}, func(resp *extensionsv1.ListResponse) {
				updateData(func(d *capData) {
					d.Extensions = append([]*extensionsv1.Extension(nil), resp.GetExtensions()...)
					d.SafeMode = resp.GetSafe()
				})
			})
		}()
		go func() {
			_ = cli.FollowWidgets(streamCtx, icebath.ListFollow{}, func(wigs []*extensionsv1.Widget) {
				updateData(func(d *capData) { d.Widgets = append([]*extensionsv1.Widget(nil), wigs...) })
			})
		}()
		return func() {
			cancelStreams()
			hf.Stop()
			if curCancel := curatorCancelRef.Current; curCancel != nil {
				curCancel()
				curatorCancelRef.Current = nil
			}
		}
	}, state.On(p.Runtime, shellSnap.Profile, p.RefreshRev))

	state.UseEffect(c, func() state.Cleanup {
		sec := resolveSec(p.InitialSec)
		setSection(sec)
		arg := strings.TrimSpace(p.Argument)
		switch p.InitialSec {
		case "journey":
			setMemTab("journey")
		case "memory":
			setMemTab("stores")
		case "pets":
			setPetsInitTab("installed")
			setPetsInitPet(arg)
			setPetsOpen(true)
		case "hatch":
			setPetsInitTab("hatch")
			setPetsInitPet("")
			setPetsOpen(true)
		}
		if arg != "" {
			switch sec {
			case "skills":
				lower := strings.ToLower(arg)
				switch {
				case strings.HasPrefix(lower, "install "):
					if id := strings.TrimSpace(arg[len("install "):]); id != "" {
						setSkillDlg(skillDialog{Kind: skillDialogInstall, Identifier: id})
					}
				case strings.HasPrefix(lower, "show "):
					if nm := strings.TrimSpace(arg[len("show "):]); nm != "" {
						setSkillDlg(skillDialog{Kind: skillDialogShow, Name: nm})
					}
				case lower == "hub" || lower == "bundles" || lower == "sources" || lower == "installed":
					setSkillTab(lower)
				default:
					setSkillDlg(skillDialog{Kind: skillDialogShow, Name: arg})
				}
			case "extensions":
				if p.InitialSec != "pets" && p.InitialSec != "hatch" {
					updateData(func(d *capData) { d.ExtDialog = extDialog{Kind: "details", Name: arg} })
				}
			case "hooks":
				lower := strings.ToLower(arg)
				if lower == "shell" || lower == "folders" || lower == "webhooks" {
					setHookTab(lower)
				}
			case "curator":
				lower := strings.ToLower(arg)
				if lower == "runs" || lower == "skills" || lower == "changes" || lower == "snapshots" {
					setCurTab(lower)
				}
			}
		}
		return nil
	}, state.On(p.InitialSec, p.Argument, p.Target, p.NavSeq))

	svcs := p.Runtime.Services()
	skillProps := skillsPanelProps{
		Runtime:   p.Runtime,
		List:      data.Skills,
		Writes:    data.SkillWrites.GetWrites(),
		Checks:    data.SkillChecks,
		OnChecks:  func(checks map[string]string) { updateData(func(d *capData) { d.SkillChecks = checks }) },
		OnOpen:    setSkillDlg,
		OnConfirm: setConfirmDlg,
		OnReload:  reload,
		OnNotice:  p.OnNotice,
	}

	openExt := func(kind, name string) {
		updateData(func(d *capData) { d.ExtDialog = extDialog{Kind: kind, Name: name} })
	}
	runExtUpdateAll := func(apply bool) {
		if svcs == nil || svcs.Extensions == nil || data.ExtUpdating {
			return
		}
		updateData(func(d *capData) { d.ExtUpdating = true })
		go func() {
			defer updateData(func(d *capData) { d.ExtUpdating = false })
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			resp, err := svcs.Extensions.UpdateAll(bg, &extensionsv1.UpdateAllRequest{Apply: apply})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if len(resp.GetOutcomes()) > 0 || len(resp.GetMovable()) > 0 || len(resp.GetSkipped()) > 0 || resp.GetError() != "" {
				updateData(func(d *capData) {
					d.ExtUpdates = resp
					d.ExtUpdatesPreview = !apply
				})
				return
			}
			if p.OnNotice != nil {
				p.OnNotice("All extensions are up to date")
			}
		}()
	}

	var rows []element.Node
	switch section {
	case "memory":
		var memHeadActs []element.Node
		hasAnyMemEntries := false
		if data.Memory != nil {
			for _, tg := range data.Memory.GetTargets() {
				if len(tg.GetEntries()) > 0 {
					hasAnyMemEntries = true
					break
				}
			}
		}
		if hasAnyMemEntries {
			memHeadActs = append(memHeadActs, kit.SecondaryBtn("mem-reset-all", "Reset all", style.Danger, func() {
				setMemDlg(&memoryDialogState{Kind: "reset", Target: "all", Title: "all notes"})
			}))
		}
		if p.OnNavigate != nil {
			memHeadActs = append(memHeadActs, kit.SecondaryBtn("mem-settings", "Settings", style.ToneAuto, func() {
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "memory", Target: "memory"})
			}))
		}
		memHeadActs = append(memHeadActs, kit.SecondaryBtn("mem-refresh", "Refresh", style.ToneAuto, reload))
		rows = append(rows, kit.SectionHead(t, "Memory", "Saved notes, learning journey, and pending updates", memHeadActs...))
		if data.MemoryErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.MemoryErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading memory stores..."))
		} else if data.Memory != nil {
			if !data.Memory.GetTool() {
				var memActs []element.Node
				if svcs != nil && svcs.Config != nil {
					memActs = append(memActs, kit.PrimaryBtn("mem-tool-enable", "Turn on", style.Primary, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							if _, err := svcs.Config.Set(bg, &configv1.SetRequest{
								Key:       "memory.memory_enabled",
								Value:     "true",
								Consented: true,
							}); err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							if p.OnNotice != nil {
								p.OnNotice("Enabled memory tool")
							}
							reload()
						}()
					}))
				}
				if p.OnNavigate != nil {
					memActs = append(memActs, kit.PlainBtn("mem-tool-cfg", "Settings", t.Primary, true, func() {
						p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "memory", Target: "memory"})
					}))
				}
				barChildren := append([]element.Node{
					component.Text("Memory tool is disabled for this profile. The agent cannot read or save notes.", style.Style{FG: t.Warning, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				}, memActs...)
				rows = append(rows, kit.TintBar(t, style.Warning, 2, barChildren...))
			}
			if data.Memory.GetApproval() {
				rows = append(rows, kit.TintBar(t, style.Primary, 2,
					component.Text("Memory write approval is on. Agent note updates wait below until approved.", style.Style{FG: t.FGHighlight, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				))
			}
			for _, st := range data.Memory.GetPending() {
				staged := st
				originMeta := staged.GetOrigin()
				if ago := curatorAgo(staged.GetCreated()); ago != "" {
					if originMeta != "" {
						originMeta += " · " + ago
					} else {
						originMeta = ago
					}
				}
				pendingNodes := []element.Node{
					kit.SectionHead(t, "Pending update · "+staged.GetTarget(), originMeta,
						kit.PrimaryBtn("mem-ok-"+staged.GetId(), "Approve", style.Primary, func() {
							if svcs == nil || svcs.Memory == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Memory.Approve(bg, &memoryv1.PendingRequest{Id: staged.GetId()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						}),
						kit.SecondaryBtn("mem-rej-"+staged.GetId(), "Reject", style.Danger, func() {
							if svcs == nil || svcs.Memory == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Memory.Reject(bg, &memoryv1.PendingRequest{Id: staged.GetId()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						}),
					),
				}
				for _, ch := range staged.GetChanges() {
					if before := strings.TrimSpace(ch.GetBefore()); before != "" {
						pendingNodes = append(pendingNodes, component.Text("- "+before, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
					}
					if after := strings.TrimSpace(ch.GetAfter()); after != "" {
						pendingNodes = append(pendingNodes, component.Text("+ "+after, style.Style{FG: t.Success, TextWrap: style.WrapWord}))
					}
				}
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 1, pendingNodes...))
			}

			rows = append(rows,
				kit.SegmentedBar("mem-tab", []kit.SegmentOption{
					{Label: "Stores", Value: "stores"},
					{Label: "Journey", Value: "journey"},
					{Label: "Services", Value: "services"},
				}, memTab, setMemTab),
				kit.Hairline(t, 0),
			)
			targets := data.Memory.GetTargets()
			switch memTab {
			case "journey":
				targets = nil
				rows = append(rows, memoryJourney(memoryJourneyProps{Runtime: p.Runtime, Memory: data.Memory, OnOpen: setMemDlg, OnNotice: p.OnNotice}))
			case "services":
				targets = nil
				rows = append(rows, renderMemoryServices(t, data.Memory, setMemDlg, func() { setSection("extensions") })...)
			}

			var targetRows []element.Node
			for _, tg := range targets {
				target := tg
				tname := target.GetName()
				entries := target.GetEntries()
				meta := fmt.Sprintf("%s · %s / %s", kit.Plural(len(entries), "entry", "entries"), kit.FormatBytes(target.GetUsed()), kit.FormatBytes(target.GetLimit()))
				if !target.GetEnabled() {
					meta = "turned off · " + meta
				}
				isOpen := expandedMem[tname]
				var right []element.Node
				if !target.GetEnabled() && p.OnNavigate != nil {
					right = append(right, kit.PlainBtn("mem-enable-"+tname, "Settings", t.Warning, true, func() {
						p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "memory", Target: "memory"})
					}))
				}
				if len(entries) > 0 {
					lbl := "Show entries"
					if isOpen {
						lbl = "Hide entries"
					}
					right = append(right, kit.PlainBtn("mem-exp-"+tname, lbl, t.Primary, false, func() {
						next := make(map[string]bool, len(expandedMem)+1)
						for k, v := range expandedMem {
							next[k] = v
						}
						next[tname] = !isOpen
						setExpandedMem(next)
					}))
				}
				right = append(right, kit.SecondaryBtn("mem-add-"+tname, "Add", style.ToneAuto, func() {
					setMemDlg(&memoryDialogState{Kind: "add", Target: tname, Title: target.GetTitle()})
				}))
				if len(entries) > 0 {
					right = append(right, kit.SecondaryBtn("mem-reset-"+tname, "Reset", style.Danger, func() {
						setMemDlg(&memoryDialogState{Kind: "reset", Target: tname, Title: target.GetTitle()})
					}))
				}
				tCol := []element.Node{kit.ListRow(t, target.GetTitle(), meta, target.GetAbout(), right...)}
				if isOpen && len(entries) > 0 {
					tCol = append(tCol, renderMemoryEntries(t, target, setMemDlg)...)
				}
				targetRows = append(targetRows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, tCol...))
			}
			if card := kit.GroupCard(t, "Memory stores", kit.Plural(len(targetRows), "store", "stores"), nil, targetRows...); card != nil {
				rows = append(rows, card)
			}
		} else if data.MemoryErr == "" {
			rows = append(rows, kit.EmptyState(t, "No memory stores loaded", "", nil))
		}

	case "hooks":
		var hks []*hooksv1.Hook
		if data.Hooks != nil {
			hks = data.Hooks.GetHooks()
		}
		pendingCount := 0
		if data.Hooks != nil {
			pendingCount = int(data.Hooks.GetPending())
		}
		var hookHeadActs []element.Node
		if pendingCount > 0 && hookTab != "webhooks" && svcs != nil && svcs.Hooks != nil {
			hookHeadActs = append(hookHeadActs, kit.PrimaryBtn("hooks-accept-all", fmt.Sprintf("Accept all (%d)", pendingCount), style.Primary, func() {
				setConfirmDlg(&capConfirmAction{
					ID:      "hooks-accept-all-confirm",
					Title:   fmt.Sprintf("Accept %s?", kit.Plural(pendingCount, "pending hook", "pending hooks")),
					Message: "Allows every pending shell hook and hook folder in this profile to run shell commands on agent lifecycle events.",
					Label:   "Accept all",
					Tone:    style.Primary,
					Run: func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							resp, err := svcs.Hooks.Accept(bg, &hooksv1.AcceptRequest{})
							if p.OnNotice == nil {
								return
							}
							if err != nil {
								p.OnNotice(rt.DescribeError(err).Message)
								return
							}
							msg := strings.TrimSpace(resp.GetSaid())
							if msg == "" {
								msg = "Accepted pending hooks"
							}
							if resp.GetUnsaved() {
								msg += " Approval is held in memory only until the server restarts."
							}
							p.OnNotice(msg)
						}()
					},
				})
			}))
		}
		if svcs != nil && svcs.Hooks != nil && data.Hooks != nil {
			if hookTab == "shell" && len(hks) > 0 {
				hookHeadActs = append(hookHeadActs, kit.SecondaryBtn("hooks-check", "Check", style.ToneAuto, func() {
					setHookDlg(&hookDialogState{Kind: "check"})
				}))
			}
			if hookTab == "shell" {
				if pendingCount > 0 {
					hookHeadActs = append(hookHeadActs, kit.SecondaryBtn("hooks-add", "Add hook", style.ToneAuto, func() {
						setHookDlg(&hookDialogState{Kind: "hook"})
					}))
				} else {
					hookHeadActs = append(hookHeadActs, kit.PrimaryBtn("hooks-add", "Add hook", style.Primary, func() {
						setHookDlg(&hookDialogState{Kind: "hook"})
					}))
				}
			} else if hookTab == "webhooks" {
				hookHeadActs = append(hookHeadActs, kit.PrimaryBtn("hooks-add-webhook", "Add webhook", style.Primary, func() {
					setHookDlg(&hookDialogState{Kind: "webhook"})
				}))
			}
		}
		if p.OnNavigate != nil {
			hookHeadActs = append(hookHeadActs, kit.SecondaryBtn("hooks-settings", "Settings", style.ToneAuto, func() {
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "hooks", Target: "hooks"})
			}))
		}
		hookMeta := kit.Plural(len(hks), "hook", "hooks")
		switch hookTab {
		case "folders":
			hookMeta = "Hooks loaded from HOOK.yaml folders"
		case "webhooks":
			hookMeta = "Agent events posted to a URL"
		}
		rows = append(rows,
			kit.SectionHead(t, "Hooks", hookMeta, hookHeadActs...),
			kit.SegmentedBar("hooks-tab", []kit.SegmentOption{
				{Label: "Shell hooks", Value: "shell"},
				{Label: "Folders", Value: "folders"},
				{Label: "Outbound webhooks", Value: "webhooks"},
			}, hookTab, setHookTab),
		)
		if data.Hooks != nil {
			if data.Hooks.GetAcceptAll() {
				rows = append(rows, kit.TintBar(t, style.Warning, 2,
					component.Text("Automatic hook approval is enabled. All shell hooks and hook folders run without asking.", style.Style{FG: t.Warning, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				))
			}
			if ignored := data.Hooks.GetIgnored(); len(ignored) > 0 {
				rows = append(rows, kit.TintBar(t, style.Warning, 2,
					component.Text("Ignored hook settings: "+strings.Join(ignored, ", "), style.Style{FG: t.Warning, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
				))
			}
		}
		if hookTab != "shell" {
			rows = append(rows, renderHooksPanel(t, hooksPanelProps{
				Runtime:    p.Runtime,
				Tab:        hookTab,
				Hooks:      data.Hooks,
				OnOpen:     setHookDlg,
				OnConfirm:  setConfirmDlg,
				OnNavigate: p.OnNavigate,
				OnNotice:   p.OnNotice,
			})...)
		} else if !data.Loaded && data.Hooks == nil {
			rows = append(rows, kit.LoadingRow(t, "Loading hooks..."))
		} else if len(hks) == 0 {
			rows = append(rows, kit.EmptyState(t, "No shell hooks configured", "Add a shell hook to run commands on agent lifecycle events.", nil))
		} else {
			var hookRows []element.Node
			for i, hk := range hks {
				h := hk
				changed := h.GetChanged() || h.GetApproval() == hooksv1.Approval_APPROVAL_CHANGED
				dot := t.Warning
				if !h.GetRunnable() || h.GetFailing() {
					dot = t.Danger
				} else if changed || h.GetUnfired() {
					dot = t.Warning
				} else if h.GetRuns() || h.GetAllowed() {
					dot = t.Success
				}
				evName, cmd := h.GetEvent(), h.GetCommand()
				evTitle := hookPointTitle(data.Hooks, evName)
				var right []element.Node
				if svcs != nil && svcs.Hooks != nil {
					if h.GetPending() || !h.GetAllowed() || changed {
						allowLbl := "Allow"
						if changed {
							allowLbl = "Re-allow"
						}
						right = append(right, kit.SecondaryBtn(fmt.Sprintf("hk-allow-%d", i), allowLbl, style.Primary, func() {
							setConfirmDlg(&capConfirmAction{
								ID:      fmt.Sprintf("hk-allow-confirm-%d", i),
								Title:   allowLbl + " shell hook on " + evTitle + "?",
								Message: "Command: " + cmd,
								Label:   allowLbl,
								Tone:    style.Primary,
								Run: func() {
									go func() {
										bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
										defer cancel()
										resp, err := svcs.Hooks.Allow(bg, &hooksv1.AllowRequest{Event: evName, Command: cmd})
										if p.OnNotice == nil {
											return
										}
										if err != nil {
											p.OnNotice(rt.DescribeError(err).Message)
											return
										}
										if msg := capHookChangeNotice(resp); msg != "" {
											p.OnNotice(msg)
										}
									}()
								},
							})
						}))
					}
					var moreOpts []kit.SplitOption
					moreOpts = append(moreOpts, kit.SplitOption{
						ID:    fmt.Sprintf("hk-test-%d", i),
						Label: "Test",
						Run:   func() { setHookDlg(&hookDialogState{Kind: "test", Hook: h}) },
					})
					if h.GetAllowed() {
						moreOpts = append(moreOpts, kit.SplitOption{
							ID:    fmt.Sprintf("hk-rev-%d", i),
							Label: "Revoke",
							Run: func() {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
									defer cancel()
									resp, err := svcs.Hooks.Revoke(bg, &hooksv1.RevokeRequest{Event: evName, Command: cmd})
									if p.OnNotice == nil {
										return
									}
									if err != nil {
										p.OnNotice(rt.DescribeError(err).Message)
										return
									}
									if msg := capHookChangeNotice(resp); msg != "" {
										p.OnNotice(msg)
									}
								}()
							},
						})
					}
					moreOpts = append(moreOpts, kit.SplitOption{
						ID:            fmt.Sprintf("hk-rm-%d", i),
						Label:         "Remove",
						DividerBefore: true,
						Danger:        true,
						Run: func() {
							setConfirmDlg(&capConfirmAction{
								ID:      fmt.Sprintf("hk-rm-confirm-%d", i),
								Title:   "Remove hook on " + evTitle + "?",
								Message: "Command: " + cmd,
								Label:   "Remove",
								Run: func() {
									go func() {
										bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
										defer cancel()
										resp, err := svcs.Hooks.Remove(bg, &hooksv1.RemoveRequest{Event: evName, Command: cmd})
										if p.OnNotice == nil {
											return
										}
										if err != nil {
											p.OnNotice(rt.DescribeError(err).Message)
											return
										}
										if msg := capHookChangeNotice(resp); msg != "" {
											p.OnNotice(msg)
										}
									}()
								},
							})
						},
					})
					right = append(right, kit.SplitButton(kit.SplitButtonProps{
						ID:        fmt.Sprintf("hk-edit-%d", i),
						Label:     "Edit",
						OnDefault: func() { setHookDlg(&hookDialogState{Kind: "hook", Hook: h}) },
						Options:   moreOpts,
					}))
				}
				var metaParts []string
				matcherMeta := h.GetMatcherWords()
				if matcherMeta == "" {
					matcherMeta = h.GetMatcher()
				}
				if matcherMeta != "" {
					metaParts = append(metaParts, matcherMeta)
				}
				if h.GetState() != "" && (changed || h.GetPending() || !h.GetAllowed()) {
					metaParts = append(metaParts, strings.ToLower(h.GetState()))
				}
				if h.GetTimeout() > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%ds timeout", h.GetTimeout()))
				}
				if h.GetFailClosed() {
					metaParts = append(metaParts, "blocks on failure")
				}
				var descParts []string
				if cmd != "" {
					descParts = append(descParts, cmd)
				}
				if changed {
					descParts = append(descParts, "Script changed after approval")
				}
				if h.GetUnrunnable() != "" {
					descParts = append(descParts, h.GetUnrunnable())
				}
				if h.GetUnfired() {
					descParts = append(descParts, "Event is not emitted by this runtime")
				}
				if last := h.GetLast(); last != nil && last.GetRuns() > 0 {
					lastStr := kit.Plural(int(last.GetRuns()), "run", "runs")
					if last.GetFailures() > 0 {
						lastStr += fmt.Sprintf(" (%d failed)", last.GetFailures())
					}
					if last.GetFailure() != "" && (h.GetFailing() || last.GetOutcome() != "ok") {
						lastStr += ": " + last.GetFailure()
					}
					descParts = append(descParts, lastStr)
				}
				hookRows = append(hookRows, kit.DotListRow(t, dot, evTitle, strings.Join(metaParts, " · "), strings.Join(descParts, " · "), right...))
			}
			if card := kit.GroupCard(t, "", "", nil, hookRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "extensions":
		wide := p.Viewport.W >= kit.WideFrom
		extHeadActs := renderExtensionActions(p, openExt, reload)
		if len(data.Extensions) > 0 && svcs != nil && svcs.Extensions != nil {
			upLbl := "Update all"
			if data.ExtUpdating {
				upLbl = "Updating..."
			}
			extHeadActs = append(extHeadActs, kit.SplitButton(kit.SplitButtonProps{
				ID:        "ext-update-all",
				Label:     upLbl,
				OnDefault: func() { runExtUpdateAll(true) },
				Options: []kit.SplitOption{
					{ID: "preview", Label: "Preview updates", Run: func() { runExtUpdateAll(false) }},
				},
			}))
		}
		if wide {
			if p.OnNavigate != nil {
				extHeadActs = append(extHeadActs, kit.SecondaryBtn("ext-settings", "Settings", style.ToneAuto, func() {
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "extensions", Target: "extensions"})
				}))
			}
			extHeadActs = append(extHeadActs, kit.SecondaryBtn("ext-refresh", "Refresh", style.ToneAuto, reload))
		}
		extMeta := ""
		if len(data.Extensions) > 0 {
			extMeta = fmt.Sprintf("%d installed", len(data.Extensions))
		}
		rows = append(rows, kit.SectionHead(t, "Extensions", extMeta, extHeadActs...))
		if data.SafeMode {
			rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text("Safe mode is active. Extensions are bypassed until the server is started normally.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading extensions and widgets..."))
		} else {
			if len(data.Extensions) == 0 {
				rows = append(rows, kit.GroupCard(t, "Installed extensions", "", nil,
					component.Text("No third-party extensions installed", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				))
			} else {
				wide := p.Viewport.W >= kit.WideFrom
				var extRows []element.Node
				for _, ex := range data.Extensions {
					ext := ex
					dot := t.FGSecondary
					if ext.GetProblem() != "" || ext.GetFailed() != "" {
						dot = t.Danger
					} else if ext.GetSeverity() == extensionsv1.Severity_SEVERITY_HEED {
						dot = t.Warning
					} else if ext.GetOn() {
						dot = t.Success
					}
					ename := ext.GetName()
					etitle := ext.GetTitle()
					if etitle == "" {
						etitle = ename
					}
					right := []element.Node{kit.SecondaryBtn("ext-open-"+ename, "Details", style.ToneAuto, func() { openExt("details", ename) })}
					if wide && ext.GetSettings() != "" && p.OnNavigate != nil {
						sec := ext.GetSettings()
						right = append(right, kit.SecondaryBtn("ext-set-"+ename, "Configure", style.ToneAuto, func() {
							p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: sec, Target: sec})
						}))
					}
					if svcs != nil && svcs.Extensions != nil {
						if wide {
							right = append(right, kit.SecondaryBtn("ext-rm-"+ename, "Remove", style.ToneAuto, func() {
								setRemoveExt(ext)
							}))
						}
						right = append(right,
							component.Switch(component.ToggleProps{
								Field: component.Field[bool]{
									Props: component.Props{ID: "ext-turn-" + ename, Tooltip: "Enable or disable " + etitle},
									Value: state.Bind(ext.GetOn(), func(on bool) {
										go func() {
											bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
											defer cancel()
											resp, err := svcs.Extensions.Turn(bg, &extensionsv1.TurnRequest{Name: ename, On: on})
											if p.OnNotice == nil {
												return
											}
											if err != nil {
												p.OnNotice(rt.DescribeError(err).Message)
												return
											}
											if failed := resp.GetActivation().GetFailed(); failed != "" {
												p.OnNotice(etitle + ": " + failed)
											}
										}()
									}),
								},
							}),
						)
					}
					desc := ext.GetDescription()
					switch {
					case ext.GetProblem() != "":
						desc = ext.GetProblem()
					case ext.GetFailed() != "":
						desc = ext.GetFailed()
					case len(ext.GetMissing()) > 0:
						desc = "Missing: " + strings.Join(ext.GetMissing(), ", ")
					}
					extRows = append(extRows, kit.DotListRow(t, dot, etitle, extStandingMeta(ext), desc, right...))
				}
				if card := kit.GroupCard(t, "Installed extensions", "", nil, extRows...); card != nil {
					rows = append(rows, card)
				}
			}

			if len(data.Widgets) > 0 {
				var wigRows []element.Node
				for _, wg := range data.Widgets {
					w := wg
					wKey := w.GetKey()
					wigID := wKey
					if w.GetExtension() != "" && w.GetExtension() != "icebath" {
						wigID = w.GetExtension() + "-" + wKey
					}
					title := wKey
					help := ""
					usage := ""
					if w.GetSpec() != nil {
						if w.GetSpec().GetId() != "" {
							title = w.GetSpec().GetId()
						}
						help = capCleanWidgetHelp(wKey, w.GetSpec().GetHelp())
						usage = strings.TrimSpace(w.GetSpec().GetUsage())
					}
					hasToggle := data.WidgetHasToggle[wKey]
					isEnabled := !hasToggle || data.WidgetEnabled[wKey]
					saveWidgetToggle := func(enable bool) {
						cli := p.Runtime.Client()
						if cli == nil || enablingWidget != "" {
							return
						}
						setEnablingWidget(wigID)
						go func() {
							defer setEnablingWidget("")
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							_, err := cli.SaveSettings(bg, icebath.SettingsSave{
								Values:    []icebath.SettingValue{{Key: "widgets." + wKey + ".enabled", Value: enable}},
								Consented: true,
							})
							if err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								return
							}
							updateData(func(d *capData) {
								if d.WidgetEnabled == nil {
									d.WidgetEnabled = map[string]bool{}
								}
								d.WidgetEnabled[wKey] = enable
							})
							if p.OnNotice != nil {
								if enable {
									p.OnNotice("Enabled " + title)
								} else {
									p.OnNotice("Disabled " + title)
								}
							}
							reload()
						}()
					}
					var right []element.Node
					if p.OnNavigate != nil && (w.GetExtension() == "" || w.GetExtension() == "icebath") {
						secKey := "widgets"
						if hasToggle {
							secKey = "widgets." + wKey
						}
						right = append(right, kit.SecondaryBtn("wig-cfg-"+wigID, "Settings", style.ToneAuto, func() {
							p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: secKey, Target: secKey})
						}))
					}
					if !isEnabled && p.Runtime.Client() != nil {
						btnLbl := "Enable"
						if enablingWidget == wigID {
							btnLbl = "Enabling..."
						}
						right = append(right, kit.SecondaryBtn("wig-enable-"+wigID, btnLbl, style.Primary, func() { saveWidgetToggle(true) }))
					} else {
						if hasToggle && p.Runtime.Client() != nil {
							disLbl := "Disable"
							if enablingWidget == wigID {
								disLbl = "Disabling..."
							}
							right = append(right, kit.SecondaryBtn("wig-disable-"+wigID, disLbl, style.ToneAuto, func() { saveWidgetToggle(false) }))
						}
						right = append(right, kit.SecondaryBtn("wig-open-"+wigID, "Open", style.Primary, func() {
							if usage != "" {
								setWidgetArgTarget(w)
								return
							}
							if p.OnOpenWidget != nil {
								p.OnOpenWidget(w, "")
							}
						}))
					}
					meta := ""
					if w.GetExtension() != "" && w.GetExtension() != "icebath" {
						meta = w.GetExtension()
					}
					wigRows = append(wigRows, kit.ListRow(t, title, meta, help, right...))
				}
				if card := kit.GroupCard(t, "Widgets", "", nil, wigRows...); card != nil {
					rows = append(rows, card)
				}
			}

			if data.PetsErr != "" {
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text(data.PetsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			}
			rows = append(rows, PetsPanel(PetsPanelProps{
				Runtime:    p.Runtime,
				Pets:       data.Pets,
				OnOpen:     func(tab string) { setPetsInitTab(tab); setPetsInitPet(""); setPetsOpen(true) },
				OnNavigate: p.OnNavigate,
				OnChanged:  reload,
				OnNotice:   p.OnNotice,
			}))
		}

	case "curator":
		startCurator := func(preview bool) {
			if svcs == nil || svcs.Curator == nil || data.CuratorBusy {
				return
			}
			if prev := curatorCancelRef.Current; prev != nil {
				prev()
			}
			runCtx, cancel := context.WithCancel(p.Runtime.Ctx())
			curatorCancelRef.Current = cancel
			label := "Running skill curator..."
			if preview {
				label = "Previewing curator changes..."
			}
			updateData(func(d *capData) {
				d.CuratorBusy = true
				d.CuratorLive = label
				d.CuratorLines = nil
				d.CuratorLastPreview = preview
			})
			go func() {
				defer func() {
					cancel()
					updateData(func(d *capData) { d.CuratorBusy = false })
				}()
				stream, err := svcs.Curator.Run(runCtx, &curatorv1.RunRequest{Preview: preview})
				if err != nil {
					if p.OnNotice != nil && runCtx.Err() == nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				defer stream.Close()
				var doneRun *curatorv1.Run
				for {
					ev, rerr := stream.Receive()
					if rerr != nil {
						if rerr != io.EOF && runCtx.Err() == nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(rerr).Message)
						}
						break
					}
					if ln := ev.GetLine(); ln != nil {
						line := ln
						updateData(func(d *capData) {
							d.CuratorLines = append(d.CuratorLines[:len(d.CuratorLines):len(d.CuratorLines)], line)
						})
					}
					if st := strings.TrimSpace(ev.GetStatus()); st != "" {
						updateData(func(d *capData) { d.CuratorLive = st })
					}
					if d := ev.GetDone(); d != nil {
						doneRun = d
					}
				}
				if p.OnNotice != nil {
					if doneRun != nil && doneRun.GetFailure() != "" {
						p.OnNotice(doneRun.GetFailure())
					} else if doneRun != nil && doneRun.GetSummary() != "" {
						p.OnNotice(doneRun.GetSummary())
					} else if preview {
						p.OnNotice("Curator preview finished")
					} else {
						p.OnNotice("Curator run finished")
					}
				}
				reload()
			}()
		}

		var curActs []element.Node
		if data.CuratorBusy || (data.Curator != nil && data.Curator.GetRunning()) {
			curActs = append(curActs, kit.SecondaryBtn("cur-stop", "Stop", style.Danger, func() {
				if curCancel := curatorCancelRef.Current; curCancel != nil {
					curCancel()
				}
				if svcs != nil && svcs.Curator != nil {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						_, _ = svcs.Curator.Stop(bg, &curatorv1.StopRequest{})
						reload()
					}()
				}
			}))
		} else {
			if data.Curator != nil && svcs != nil && svcs.Curator != nil {
				paused := data.Curator.GetPaused()
				pLbl := "Pause"
				if paused {
					pLbl = "Resume"
				}
				curActs = append(curActs, kit.SecondaryBtn("cur-pause", pLbl, style.ToneAuto, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
						defer cancel()
						if _, err := svcs.Curator.Pause(bg, &curatorv1.PauseRequest{Paused: !paused}); err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						reload()
					}()
				}))
			}
			curActs = append(curActs,
				kit.SecondaryBtn("cur-preview", "Preview", style.ToneAuto, func() { startCurator(true) }),
				kit.PrimaryBtn("cur-run", "Run now", style.Primary, func() { startCurator(false) }),
			)
		}
		rows = append(rows, kit.SectionHead(t, "Skill maintenance", "Automatically consolidate and refine skills", curActs...))
		if data.CuratorErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.CuratorErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if data.CuratorBusy {
			rows = append(rows, kit.LoadingRow(t, data.CuratorLive))
		}
		if len(data.CuratorLines) > 0 {
			outTitle := "Curator output"
			if data.CuratorLastPreview {
				outTitle = "Preview output"
			}
			var logNodes []element.Node
			for _, ln := range data.CuratorLines {
				fg := t.FG
				switch ln.GetTone() {
				case curatorv1.Tone_TONE_GOOD:
					fg = t.Success
				case curatorv1.Tone_TONE_WARN:
					fg = t.Warning
				case curatorv1.Tone_TONE_BAD:
					fg = t.Danger
				}
				if txt := strings.TrimRight(ln.GetText(), "\n"); txt != "" {
					logNodes = append(logNodes, component.Text(txt, style.Style{FG: fg, TextWrap: style.WrapWord}))
				}
			}
			var clearBtn element.Node
			if !data.CuratorBusy {
				clearBtn = kit.PlainBtn("cur-output-clear", "Clear", t.FGSecondary, true, func() {
					updateData(func(d *capData) { d.CuratorLines = nil })
				})
			}
			if len(logNodes) > 0 {
				rows = append(rows, kit.GroupCard(t, outTitle, kit.Plural(len(logNodes), "line", "lines"), clearBtn,
					component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, logNodes...),
				))
			}
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading curator state..."))
		} else if data.Curator == nil && data.CuratorErr == "" {
			rows = append(rows, kit.EmptyState(t, "Curator idle", "Run or preview the curator to analyze and consolidate local skills.", nil))
		} else if data.Curator != nil {
			cu := data.Curator
			stDot := t.Success
			schedTitle := "Automatic schedule"
			if cu.GetPaused() {
				stDot = t.Warning
				schedTitle = "Schedule paused"
			} else if !cu.GetEnabled() {
				stDot = t.FGDisabled
				schedTitle = "Manual runs only"
			}
			rows = append(rows, kit.SegmentedBar("cur-tab", []kit.SegmentOption{
				{Label: "Runs", Value: "runs"},
				{Label: "Skills", Value: "skills"},
				{Label: "Changes", Value: "changes"},
				{Label: "Snapshots", Value: "snapshots"},
			}, curTab, setCurTab))
			if curTab == "runs" {
				schedMeta := fmt.Sprintf("%s · %s", kit.Plural64(cu.GetRuns(), "run", "runs"), kit.Plural(len(cu.GetSkills()), "skill", "skills"))
				var schedDetails []string
				if last := curatorAgo(cu.GetLastRun()); last != "" {
					schedDetails = append(schedDetails, "Last run "+last)
				} else {
					schedDetails = append(schedDetails, "Last run: never")
				}
				if cu.GetEnabled() && !cu.GetPaused() && cu.GetNextRun() != nil && cu.GetNextRun().AsTime().Unix() > 0 {
					schedDetails = append(schedDetails, "Next run "+cu.GetNextRun().AsTime().Local().Format("Jan 2 15:04"))
				}
				if cu.GetConsolidate() {
					schedDetails = append(schedDetails, "Consolidation enabled")
				} else {
					schedDetails = append(schedDetails, "Consolidation disabled")
				}
				if cu.GetArchiveAfter() > 0 {
					schedDetails = append(schedDetails, "Archive after "+kit.Plural(int(cu.GetArchiveAfter()), "day", "days"))
				}
				if cu.GetArchiveTtl() > 0 {
					schedDetails = append(schedDetails, "Delete archived after "+kit.Plural(int(cu.GetArchiveTtl()), "day", "days"))
				}
				rows = append(rows, kit.GroupCard(t, "", "", nil,
					kit.DotListRow(t, stDot, schedTitle, schedMeta, strings.Join(schedDetails, " · ")),
				))
			} else {
				rows = append(rows, curatorPanel(curatorPanelProps{
					Runtime:      p.Runtime,
					Tab:          curTab,
					State:        cu,
					ChangesFor:   curChangesFor,
					ReloadRev:    curReloadRev,
					OnChangesFor: setCurChangesFor,
					OnTab:        setCurTab,
					OnManage:     setCurManage,
					OnCompare:    setCurCompare,
					OnConfirm:    setConfirmDlg,
					OnReload:     reload,
					OnNavigate:   p.OnNavigate,
					OnNotice:     p.OnNotice,
				}))
			}
			if curTab == "runs" && len(cu.GetHistory()) == 0 {
				rows = append(rows, kit.EmptyState(t, "No runs yet", "", nil))
			}
			if curTab == "runs" && len(cu.GetHistory()) > 0 {
				var histRows []element.Node
				for _, r := range cu.GetHistory() {
					run := r
					var rActs []element.Node
					if run.GetSnapshot() != "" && !run.GetUndone() && !run.GetPreview() && svcs != nil && svcs.Curator != nil {
						rid := run.GetId()
						rActs = append(rActs, kit.SecondaryBtn("cur-undo-"+rid, "Undo", style.Warning, func() {
							setConfirmDlg(&capConfirmAction{
								ID:      "cur-undo-confirm",
								Title:   "Undo curator run " + rid + "?",
								Message: "Restores all skill files modified by this curator run to their previous state.",
								Label:   "Undo run",
								Tone:    style.Danger,
								Run: func() {
									go func() {
										bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
										defer cancel()
										if _, err := svcs.Curator.Undo(bg, &curatorv1.UndoRequest{Id: rid}); err != nil {
											if p.OnNotice != nil {
												p.OnNotice(rt.DescribeError(err).Message)
											}
											return
										}
										if p.OnNotice != nil {
											p.OnNotice("Reverted curator run " + rid)
										}
										reload()
									}()
								},
							})
						}))
					}
					metaParts := []string{run.GetId()}
					if ago := curatorAgo(run.GetStarted()); ago != "" {
						metaParts = append(metaParts, ago)
					}
					if run.GetStarted() != nil && run.GetEnded() != nil && run.GetEnded().AsTime().After(run.GetStarted().AsTime()) {
						dur := run.GetEnded().AsTime().Sub(run.GetStarted().AsTime()).Round(time.Millisecond)
						if dur > 0 {
							metaParts = append(metaParts, kit.FormatDurationShort(dur))
						}
					}
					if run.GetPreview() {
						metaParts = append(metaParts, "preview")
					} else if run.GetUndone() {
						metaParts = append(metaParts, "undone")
					}
					summary := run.GetSummary()
					if run.GetFailure() != "" {
						summary = run.GetFailure()
					}
					var descParts []string
					if len(run.GetStale()) > 0 {
						descParts = append(descParts, "Stale: "+strings.Join(run.GetStale(), ", "))
					}
					if len(run.GetRevived()) > 0 {
						descParts = append(descParts, "Revived: "+strings.Join(run.GetRevived(), ", "))
					}
					if len(run.GetArchived()) > 0 {
						descParts = append(descParts, "Archived: "+strings.Join(run.GetArchived(), ", "))
					}
					if len(run.GetDeleted()) > 0 {
						descParts = append(descParts, "Deleted: "+strings.Join(run.GetDeleted(), ", "))
					}
					if len(run.GetMerges()) > 0 {
						var ms []string
						for _, m := range run.GetMerges() {
							ms = append(ms, m.GetFrom()+" → "+m.GetInto())
						}
						descParts = append(descParts, "Merged: "+strings.Join(ms, ", "))
					}
					if len(run.GetCreated()) > 0 {
						descParts = append(descParts, "Created: "+strings.Join(run.GetCreated(), ", "))
					}
					if len(run.GetChanged()) > 0 {
						descParts = append(descParts, "Changed: "+strings.Join(run.GetChanged(), ", "))
					}
					if words := strings.TrimSpace(run.GetWords()); words != "" {
						descParts = append(descParts, words)
					}
					histRows = append(histRows, kit.ListRow(t, summary, strings.Join(metaParts, " · "), strings.Join(descParts, " · "), rActs...))
				}
				if card := kit.GroupCard(t, "Recent runs", fmt.Sprintf("%d", len(histRows)), nil, histRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "design":
		var desHeadActs []element.Node
		if p.OnNavigate != nil {
			desHeadActs = append(desHeadActs, kit.SecondaryBtn("des-settings", "Settings", style.ToneAuto, func() {
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "skills.design", Target: "skills.design"})
			}))
		}
		desHeadActs = append(desHeadActs, kit.SecondaryBtn("des-refresh", "Refresh", style.ToneAuto, reload))
		rows = append(rows, kit.SectionHead(t, "Design system", "UI style linting and design token packs", desHeadActs...))
		if data.DesignErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.DesignErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading design system..."))
		} else if data.Design == nil && data.DesignErr == "" {
			rows = append(rows, kit.EmptyState(t, "Design system unavailable", "Design packs configure visual linting and style tokens.", nil))
		} else if data.Design != nil {
			ds := data.Design
			eng := ds.GetEngine()
			engDot := t.Warning
			engTitle := "Impeccable engine"
			engMeta := "not installed"
			engDesc := ""
			if eng.GetProgram() != "" {
				engDot = t.Success
				if eng.GetVersion() != "" {
					engTitle += " " + eng.GetVersion()
				}
				engMeta = capDesignEngineSource(eng.GetSource())
				engDesc = eng.GetProgram()
			} else if eng.GetError() != "" {
				engDot = t.Danger
				engDesc = eng.GetError()
			}
			var engDetails []element.Node
			for _, kv := range [][2]string{
				{"Pinned", eng.GetPinned()},
				{"Asset", eng.GetAsset()},
				{"Cache", eng.GetCache()},
				{"Skipped", strings.Join(eng.GetPassed(), "; ")},
			} {
				if strings.TrimSpace(kv[1]) != "" {
					engDetails = append(engDetails, extFact(t, kv[0], kv[1]))
				}
			}
			var engRight []element.Node
			if svcs != nil && svcs.Packages != nil {
				btnLbl, tone := "Install engine", style.Primary
				if eng.GetProgram() != "" {
					btnLbl, tone = "Reinstall engine", style.ToneAuto
				}
				engRight = append(engRight, kit.SecondaryBtn("des-install-engine", btnLbl, tone, func() {
					setDesignInstallOpen(true)
				}))
			}
			nodeDot := t.Warning
			nodeDesc := "Not found (required for Hallmark lint)"
			if ds.GetNode() != "" {
				nodeDot = t.Success
				nodeDesc = ds.GetNode()
			}
			engCardRows := []element.Node{
				kit.AlignedDotListRow(t, engDot, engTitle, engMeta, engDesc, engDetails, 0, engRight...),
				kit.DotListRow(t, nodeDot, "Node.js", "", nodeDesc),
			}
			rows = append(rows, kit.GroupCard(t, "Engine and runtime", "", nil, engCardRows...))

			checkDot, checkMeta, checkDesc := t.FGDisabled, "disabled", "Files are not checked automatically while the agent works."
			if ds.GetChecks() {
				checkDot, checkMeta, checkDesc = t.Success, "enabled", "Files are checked as the agent writes them and before finishing."
			}
			lintDot, lintMeta := t.FGDisabled, "disabled"
			lintDesc := "Enable Hallmark lint in Settings to check projects."
			if ds.GetLintEverywhere() {
				lintDot, lintMeta, lintDesc = t.Success, "every folder", "Hallmark lint runs in every folder."
			} else if len(ds.GetLintProjects()) > 0 {
				lintDot, lintMeta, lintDesc = t.Success, kit.Plural(len(ds.GetLintProjects()), "project", "projects"), strings.Join(ds.GetLintProjects(), ", ")
			}
			checkRows := []element.Node{
				kit.DotListRow(t, checkDot, "Impeccable checks", checkMeta, checkDesc),
				kit.DotListRow(t, lintDot, "Hallmark lint", lintMeta, lintDesc),
			}
			if ov := ds.GetOverrides(); len(ov) > 0 {
				checkRows = append(checkRows, kit.DotListRow(t, t.Warning, "Environment overrides", kit.Plural(len(ov), "variable", "variables"), strings.Join(ov, ", ")))
			}
			if len(ds.GetTallies()) == 0 {
				checkRows = append(checkRows, kit.ListRow(t, "Check tallies", "", "No checks have run since server startup."))
			} else {
				for _, tl := range ds.GetTallies() {
					tDot := t.Warning
					switch tl.GetOutcome() {
					case "clean":
						tDot = t.Success
					case "failed":
						tDot = t.Danger
					}
					said := tl.GetSaid()
					if said == "" {
						said = fmt.Sprintf("%s: %d %s", tl.GetCheck(), tl.GetCount(), tl.GetOutcome())
					}
					checkRows = append(checkRows, kit.DotListRow(t, tDot, said, tl.GetOutcome(), ""))
				}
			}
			rows = append(rows, kit.GroupCard(t, "Checks and overrides", "", nil, checkRows...))

			if len(ds.GetPacks()) == 0 {
				rows = append(rows, kit.EmptyState(t, "No design packs loaded", "Design packs configure visual linting and style tokens.", nil))
			} else {
				var packRows []element.Node
				for _, pk := range ds.GetPacks() {
					pack := pk
					title := pack.GetTitle()
					if title == "" {
						title = pack.GetName()
					}
					var metaParts []string
					if pack.GetVersion() != "" {
						metaParts = append(metaParts, pack.GetVersion())
					}
					if len(pack.GetSkills()) > 0 {
						metaParts = append(metaParts, kit.Plural(len(pack.GetSkills()), "skill", "skills"))
					}
					var right []element.Node
					if pack.GetSetting() != "" {
						setKey := pack.GetSetting()
						right = append(right, component.Switch(component.ToggleProps{
							Field: component.Field[bool]{
								Props: component.Props{ID: "des-pack-" + pack.GetName()},
								Value: state.Bind(pack.GetOn(), func(next bool) {
									cli := p.Runtime.Client()
									if cli == nil {
										return
									}
									go func() {
										bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
										defer cancel()
										if _, err := cli.SaveSettings(bg, icebath.SettingsSave{
											Values: []icebath.SettingValue{{Key: setKey, Value: next}},
										}); err != nil && p.OnNotice != nil {
											p.OnNotice(rt.DescribeError(err).Message)
										}
										reload()
									}()
								}),
							},
						}))
					}
					packDot := style.NoColor
					if pack.GetSetting() == "" {
						if pack.GetOn() {
							packDot = t.Success
						} else {
							packDot = t.FGDisabled
						}
					}
					var notes []element.Node
					if len(pack.GetSkills()) > 0 {
						var slashSkills []string
						for _, sk := range pack.GetSkills() {
							slashSkills = append(slashSkills, "/"+strings.TrimPrefix(sk, "/"))
						}
						notes = append(notes, component.Text("Skills: "+strings.Join(slashSkills, ", "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
					}
					var extra []string
					if pack.GetAuthor() != "" {
						extra = append(extra, "By "+pack.GetAuthor())
					}
					if pack.GetLicense() != "" {
						extra = append(extra, pack.GetLicense())
					}
					if pack.GetHomepage() != "" {
						extra = append(extra, pack.GetHomepage())
					}
					if len(extra) > 0 {
						notes = append(notes, component.Text(strings.Join(extra, " · "), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}))
					}
					packRows = append(packRows, kit.AlignedDotListRow(t, packDot, title, strings.Join(metaParts, " · "), pack.GetAbout(), notes, 0, right...))
				}
				if card := kit.GroupCard(t, "Packs", ds.GetFolder(), nil, packRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	default:
		var sks []*skillsv1.Skill
		if data.Skills != nil {
			sks = data.Skills.GetSkills()
		}
		var skillHeadActs []element.Node
		if len(sks) <= 8 && skillTab == "installed" {
			skillHeadActs = append(skillHeadActs, kit.SecondaryBtn("skills-refresh", "Refresh", style.ToneAuto, reload))
		}
		skillHeadActs = append(skillHeadActs, renderSkillsHeadActions(skillProps, skillTab)...)
		rows = append(rows, kit.SectionHead(t, "Skills", "", skillHeadActs...))
		rows = append(rows, kit.SegmentedBar("skills-tab", []kit.SegmentOption{
			{Label: "Installed", Value: "installed"},
			{Label: "Hub", Value: "hub"},
			{Label: "Bundles", Value: "bundles"},
			{Label: "Sources", Value: "sources"},
		}, skillTab, setSkillTab))
		if skillTab != "installed" {
			rows = append(rows, renderSkillsTab(skillProps, skillTab))
			break
		}
		if data.SkillsErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.SkillsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if data.Loaded {
			rows = append(rows, renderSkillNotices(t, skillProps)...)
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading installed skills..."))
		} else if len(sks) == 0 && data.SkillsErr == "" {
			rows = append(rows, kit.EmptyState(t, "No skills installed", "Skills teach the agent reusable domain workflows.", nil))
		} else if len(sks) > 0 {
			catChoices := []component.Choice[string]{{Item: component.Item{Label: "All categories"}, Value: ""}}
			var seenCats []string
			for _, cat := range data.Skills.GetCategories() {
				catKey := cat.GetName()
				if catKey == "" {
					catKey = "__other__"
				}
				if !slices.Contains(seenCats, catKey) {
					seenCats = append(seenCats, catKey)
					lbl := cat.GetTitle()
					if lbl == "" {
						lbl = "Other"
					}
					catChoices = append(catChoices, component.Choice[string]{Item: component.Item{Label: lbl}, Value: catKey})
				}
			}
			if len(seenCats) == 0 {
				for _, sk := range sks {
					if cName := sk.GetCategory(); cName != "" && !slices.Contains(seenCats, cName) {
						seenCats = append(seenCats, cName)
						lbl := sk.GetCategoryTitle()
						if lbl == "" {
							lbl = cName
						}
						catChoices = append(catChoices, component.Choice[string]{Item: component.Item{Label: lbl}, Value: cName})
					}
				}
			}
			q := strings.ToLower(strings.TrimSpace(skillFilter))
			var filteredSkills []*skillsv1.Skill
			var toggleableOn, toggleableOff []string
			for _, s := range sks {
				if skillCategory != "" {
					cKey := s.GetCategory()
					if cKey == "" {
						cKey = "__other__"
					}
					if cKey != skillCategory {
						continue
					}
				}
				if q != "" && !strings.Contains(strings.ToLower(s.GetName()+" "+s.GetCategory()+" "+s.GetCategoryTitle()+" "+s.GetSource()+" "+s.GetDescription()), q) {
					continue
				}
				filteredSkills = append(filteredSkills, s)
				if !s.GetEssential() {
					if s.GetEnabled() {
						toggleableOn = append(toggleableOn, s.GetName())
					} else {
						toggleableOff = append(toggleableOff, s.GetName())
					}
				}
			}
			bulkToggle := func(names []string, enable bool) {
				if svcs == nil || svcs.Skills == nil || len(names) == 0 {
					return
				}
				cwd := p.Runtime.CWD()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					resp, err := svcs.Skills.Toggle(bg, &skillsv1.ToggleRequest{
						Scope:   &skillsv1.Scope{Directory: cwd},
						Names:   names,
						Enabled: enable,
					})
					if p.OnNotice != nil {
						if err != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if resp.GetSaid() != "" {
							p.OnNotice(resp.GetSaid())
						}
					}
					reload()
				}()
			}
			if len(sks) > 8 || len(catChoices) > 2 {
				var filterRow []element.Node
				if len(sks) > 8 {
					filterRow = append(filterRow, component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "cap-skills-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
								Value: state.Bind(skillFilter, setSkillFilter),
							},
							Placeholder: fmt.Sprintf("Filter %s...", kit.Plural(len(sks), "skill", "skills")),
						},
						Prefix: "⌕ ",
					}))
				}
				if len(catChoices) > 2 {
					filterRow = append(filterRow, component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "cap-skills-category", Width: style.Cells(20), FlexShrink: style.Off},
							Value: state.Bind(skillCategory, setSkillCategory),
						},
						Choices: component.Choices[string]{Options: catChoices},
					}))
				}
				if len(sks) > 8 {
					filterRow = append(filterRow, kit.SecondaryBtn("skills-refresh", "Refresh", style.ToneAuto, reload))
				}
				rows = append(rows, component.Row(component.Props{
					Width:      style.Full,
					Gap:        1,
					AlignItems: style.Center,
					FlexShrink: style.Off,
				}, filterRow...))
			}
			if svcs != nil && svcs.Skills != nil && (len(toggleableOff) > 1 || len(toggleableOn) > 1) {
				var bulkBtns []element.Node
				if len(toggleableOff) > 0 {
					bulkBtns = append(bulkBtns, kit.PlainBtn("cap-skills-enable-all", fmt.Sprintf("Enable all (%d)", len(toggleableOff)), t.Primary, true, func() {
						bulkToggle(toggleableOff, true)
					}))
				}
				if len(toggleableOn) > 0 {
					bulkBtns = append(bulkBtns, kit.PlainBtn("cap-skills-disable-all", fmt.Sprintf("Disable all (%d)", len(toggleableOn)), t.FGSecondary, true, func() {
						bulkToggle(toggleableOn, false)
					}))
				}
				rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 2, JustifyContent: style.End, FlexShrink: style.Off}, bulkBtns...))
			}
			var skRows []element.Node
			for _, s := range filteredSkills {
				sk := s
				right := []element.Node{kit.PlainBtn("skill-show-"+sk.GetName(), "Details", t.FGSecondary, false, func() {
					setSkillDlg(skillDialog{Kind: skillDialogShow, Name: sk.GetName()})
				})}
				if sk.GetEssential() {
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "skill-toggle-" + sk.GetName(), Disabled: true, Tooltip: "Always enabled"},
							Value: state.Bind(true, nil),
						},
					}))
				} else if svcs != nil && svcs.Skills != nil {
					sname := sk.GetName()
					cwd := p.Runtime.CWD()
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "skill-toggle-" + sname},
							Value: state.Bind(sk.GetEnabled(), func(next bool) {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
									defer cancel()
									if _, err := svcs.Skills.Toggle(bg, &skillsv1.ToggleRequest{
										Scope:   &skillsv1.Scope{Directory: cwd},
										Names:   []string{sname},
										Enabled: next,
									}); err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									reload()
								}()
							}),
						},
					}))
				}
				skRows = append(skRows, kit.ListRow(t, sk.GetName(), skillRowMeta(sk, data.SkillChecks), sk.GetDescription(), right...))
			}
			if len(skRows) == 0 {
				rows = append(rows, kit.EmptyState(t, "No skills match the filter", "Clear the filter to see all installed skills.", nil))
			} else if card := kit.GroupCard(t, "", "", nil, skRows...); card != nil {
				rows = append(rows, card)
			}
		}
	}

	items := []kit.SegmentOption{
		{ID: "cap-skills", Label: "Skills", Value: "skills"},
		{ID: "cap-memory", Label: "Memory", Value: "memory"},
		{ID: "cap-extensions", Label: "Extensions", Value: "extensions"},
		{ID: "cap-hooks", Label: "Hooks", Value: "hooks"},
		{ID: "cap-curator", Label: "Skill maintenance", Value: "curator"},
		{ID: "cap-design", Label: "Design system", Value: "design"},
	}
	var wb element.Node
	if p.Embedded {
		wb = kit.KeyedScrollBody("cap-body-"+section, false, rows...)
	} else {
		wb = kit.SidebarWorkbench(t, "cap-split", p.Viewport, "Capabilities", items, section, setSection, nil, kit.KeyedScrollBody("cap-body-"+section, false, rows...))
	}

	// Root overlays (siblings of wb in fixed slots so resizing across 104 cols never remounts or cancels dialogs).
	skillOverlay := renderSkillDialog(skillProps, skillDlg)
	var memOverlay element.Node
	if memDlg != nil {
		memOverlay = memoryDialog(memoryDialogProps{
			Runtime:  p.Runtime,
			Dialog:   memDlg,
			OnReload: reload,
			OnClose:  func() { setMemDlg(nil) },
			OnNotice: p.OnNotice,
		})
	}
	var hookOverlay element.Node
	if hookDlg != nil {
		hookOverlay = renderHookDialog(hookDialogProps{
			Runtime:  p.Runtime,
			Dialog:   hookDlg,
			Hooks:    data.Hooks,
			OnClose:  func() { setHookDlg(nil) },
			OnNotice: p.OnNotice,
		})
	}
	var extUpdatesOverlay element.Node
	if ups := data.ExtUpdates; ups != nil {
		closeUpdates := func() { updateData(func(d *capData) { d.ExtUpdates = nil; d.ExtUpdatesPreview = false }) }
		titleOf := func(name string) string {
			for _, ext := range data.Extensions {
				if ext.GetName() == name && ext.GetTitle() != "" {
					return ext.GetTitle()
				}
			}
			return name
		}
		var results []element.Node
		if data.ExtUpdatesPreview {
			for _, mv := range ups.GetMovable() {
				desc := extCommit(mv.GetFrom()) + " → " + extCommit(mv.GetTo())
				results = append(results, kit.DotListRow(t, t.Primary, titleOf(mv.GetName()), mv.GetSource(), desc))
			}
		}
		for _, o := range ups.GetOutcomes() {
			out := o
			dot, meta, desc := t.FGSecondary, out.GetStatus(), out.GetDetail()
			var right []element.Node
			switch out.GetStatus() {
			case "updated":
				dot = t.Success
				if why := out.GetActivation().GetFailed(); why != "" {
					dot, meta, desc = t.Danger, "updated (failed to load)", why
				}
			case "current":
				meta = "up to date"
			case "review":
				dot, meta = t.Warning, "needs review"
				right = append(right, kit.SecondaryBtn("ext-updates-review-"+out.GetName(), "Review", style.Primary, func() {
					closeUpdates()
					openExt("update", out.GetName())
				}))
			case "failed":
				dot = t.Danger
			}
			results = append(results, kit.DotListRow(t, dot, titleOf(out.GetName()), meta, desc, right...))
		}
		for _, s := range ups.GetSkipped() {
			results = append(results, kit.DotListRow(t, t.Warning, titleOf(s.GetName()), "skipped", s.GetReason()))
		}
		sub := ""
		if n := ups.GetCurrent(); n > 0 {
			sub = fmt.Sprintf("%d already up to date", n)
		}
		dlgTitle := "Update results"
		var upActs []element.Node
		if data.ExtUpdatesPreview {
			dlgTitle = "Planned updates"
			if len(ups.GetMovable()) > 0 {
				upActs = append(upActs, kit.PrimaryBtn("ext-updates-apply", "Apply updates", style.Primary, func() {
					closeUpdates()
					runExtUpdateAll(true)
				}))
			}
			upActs = append(upActs, kit.SecondaryBtn("ext-updates-done", "Done", style.ToneAuto, closeUpdates))
		} else {
			upActs = append(upActs, kit.PrimaryBtn("ext-updates-done", "Done", style.Primary, closeUpdates))
		}
		extUpdatesOverlay = kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "ext-updates-dialog",
			Title:    dlgTitle,
			Subtitle: sub,
			MaxWidth: 72,
			OnClose:  closeUpdates,
			Actions:  upActs,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, append([]element.Node{extMessage(t, style.Danger, ups.GetError())}, results...)...))
	}
	extDialogOverlay := renderExtensionDialog(p, data, openExt, setRemoveExt)
	var extRemoveOverlay element.Node
	if removeExt != nil {
		extRemoveOverlay = capExtRemoveDialog(capExtRemoveProps{
			Runtime:  p.Runtime,
			Ext:      removeExt,
			OnClose:  func() { setRemoveExt(nil) },
			OnNotice: p.OnNotice,
		})
	}
	var widgetArgOverlay element.Node
	if widgetArgTarget != nil {
		widgetArgOverlay = capWidgetArgDialog(capWidgetArgProps{
			Widget:  widgetArgTarget,
			OnClose: func() { setWidgetArgTarget(nil) },
			OnOpen: func(w *extensionsv1.Widget, arg string) {
				setWidgetArgTarget(nil)
				if p.OnOpenWidget != nil {
					p.OnOpenWidget(w, arg)
				}
			},
		})
	}
	var petsOverlay element.Node
	if petsOpen {
		petsOverlay = petsDialog(petsDialogProps{
			Runtime:    p.Runtime,
			InitialTab: petsInitTab,
			InitialPet: petsInitPet,
			OnNavigate: p.OnNavigate,
			OnClose:    func() { setPetsOpen(false) },
			OnChanged:  reload,
			OnNotice:   p.OnNotice,
		})
	}
	var curManageOverlay element.Node
	if curManage != "" && data.Curator != nil {
		curManageOverlay = curatorManageDialog(curatorManageDialogProps{
			Runtime:   p.Runtime,
			SkillName: curManage,
			State:     data.Curator,
			OnChanges: func(name string) {
				setCurChangesFor(name)
				setCurTab("changes")
			},
			OnReload: func() {
				setCurReloadRev(curReloadRev + 1)
				reload()
			},
			OnClose:    func() { setCurManage("") },
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		})
	}
	var curDiffOverlay element.Node
	if curCompare != nil {
		curDiffOverlay = curatorDiffDialog(curatorDiffDialogProps{
			Runtime:   p.Runtime,
			Snapshot:  curCompare,
			OnConfirm: setConfirmDlg,
			OnReload: func() {
				setCurReloadRev(curReloadRev + 1)
				reload()
			},
			OnClose:  func() { setCurCompare(nil) },
			OnNotice: p.OnNotice,
		})
	}
	var designInstallOverlay element.Node
	if designInstallOpen {
		designInstallOverlay = capDesignEngineDialog(capDesignEngineDialogProps{
			Runtime:  p.Runtime,
			OnClose:  func() { setDesignInstallOpen(false) },
			OnDone:   reload,
			OnNotice: p.OnNotice,
		})
	}
	var confirmOverlay element.Node
	if confirmDlg != nil {
		cd := confirmDlg
		tone := cd.Tone
		if tone == 0 {
			tone = style.Danger
		}
		confirmOverlay = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           cd.ID,
			Title:        cd.Title,
			Message:      cd.Message,
			ConfirmLabel: cd.Label,
			CancelLabel:  "Cancel",
			ConfirmTone:  tone,
			OnCancel:     func() { setConfirmDlg(nil) },
			OnConfirm: func() {
				setConfirmDlg(nil)
				if cd.Run != nil {
					cd.Run()
				}
			},
		})
	}
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero},
		wb,
		skillOverlay,
		memOverlay,
		hookOverlay,
		extUpdatesOverlay,
		extDialogOverlay,
		extRemoveOverlay,
		widgetArgOverlay,
		petsOverlay,
		curManageOverlay,
		curDiffOverlay,
		designInstallOverlay,
		confirmOverlay,
	)
})

func capCleanWidgetHelp(key, help string) string {
	switch strings.TrimSpace(help) {
	case "Current weather for a place, from Open-Meteo":
		return "Current weather (Open-Meteo)"
	case "Symbol prices over the day, from the chosen ticker sources":
		return "Intraday stock prices"
	}
	return help
}

func capDesignEngineSource(src string) string {
	switch src {
	case "named":
		return "engine setting"
	case "home":
		return "Impeccable installer"
	case "cached":
		return "Impeccable launcher"
	case "managed":
		return "managed by icebath"
	case "path":
		return "system PATH"
	default:
		return src
	}
}

type capExtRemoveProps struct {
	Runtime  *rt.Runtime
	Ext      *extensionsv1.Extension
	OnClose  func()
	OnNotice func(string)
}

// capExtRemoveDialog removes an installed extension with an optional Purge switch and pack warning.
var capExtRemoveDialog = component.New(func(c *state.Ctx, p capExtRemoveProps) element.Node {
	t := state.Use(c, app.Theme)
	purge, setPurge := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	ext := p.Ext
	ename := ext.GetName()
	etitle := ext.GetTitle()
	if etitle == "" {
		etitle = ename
	}
	remove := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Extensions == nil || busy {
			return
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			if _, err := svcs.Extensions.Remove(bg, &extensionsv1.RemoveRequest{Name: ename, Purge: purge}); err != nil {
				setBusy(false)
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				p.OnNotice("Removed extension " + etitle)
			}
			p.OnClose()
		}()
	}

	body := []element.Node{
		component.Text("Uninstalls "+etitle+" and removes its tools, commands, and hooks from this profile.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
	}
	if packs := ext.GetPacks(); len(packs) > 0 {
		body = append(body, extMessage(t, style.Warning, "Belongs to "+kit.Plural(len(packs), "pack", "packs")+": "+strings.Join(packs, ", ")+"."))
	}
	body = append(body, kit.SettingRow(t, "Also delete saved data and settings", "", "Otherwise saved data and settings remain if reinstalled later",
		component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "ext-rm-purge", Disabled: busy},
				Value: state.Bind(purge, setPurge),
			},
		}), false))
	if errMsg != "" {
		body = append(body, extMessage(t, style.Danger, errMsg))
	}
	rmLbl := "Remove"
	if busy {
		rmLbl = "Removing..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "ext-rm-confirm-" + ename,
		Title:    "Remove extension " + etitle + "?",
		MaxWidth: 68,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("ext-rm-confirm-"+ename+"-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("ext-rm-confirm-"+ename+"-confirm", rmLbl, style.Danger, remove),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type capWidgetArgProps struct {
	Widget  *extensionsv1.Widget
	OnOpen  func(*extensionsv1.Widget, string)
	OnClose func()
}

// capWidgetArgDialog asks for an optional slash-command argument before opening a widget that declares Usage.
var capWidgetArgDialog = component.New(func(c *state.Ctx, p capWidgetArgProps) element.Node {
	t := state.Use(c, app.Theme)
	arg, setArg := state.UseState(c, "")
	w := p.Widget
	title := w.GetKey()
	usage := ""
	help := ""
	if sp := w.GetSpec(); sp != nil {
		if sp.GetId() != "" {
			title = sp.GetId()
		}
		usage = sp.GetUsage()
		help = sp.GetHelp()
	}
	submit := func() {
		p.OnOpen(w, strings.TrimSpace(arg))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "wig-arg-dialog",
		Title:    "Open " + title,
		Subtitle: help,
		MaxWidth: 64,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("wig-arg-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("wig-arg-open", "Open", style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1},
		extInput(t, "wig-arg-input", "Argument (optional)", usage, arg, setArg, true, false, submit),
	))
})

type capDesignEngineState struct {
	Rev      uint64
	Busy     bool
	Done     bool
	OK       bool
	Progress string
	Lines    []string
	Warnings []string
	Err      string
}

type capDesignEngineDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnDone   func()
	OnNotice func(string)
}

// capDesignEngineDialog streams PackageService.Install for the "impeccable" design engine.
var capDesignEngineDialog = component.New(func(c *state.Ctx, p capDesignEngineDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(capDesignEngineState{Busy: true}))
	muRef := state.UseRef(c, &sync.Mutex{})
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)

	update := func(fn func(*capDesignEngineState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Packages == nil {
			update(func(s *capDesignEngineState) {
				s.Busy, s.Done, s.Err = false, true, "Disconnected from server"
			})
			return nil
		}
		ctx, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			stream, err := svcs.Packages.Install(ctx, &packagesv1.InstallRequest{Names: []string{"impeccable"}})
			if err != nil {
				if ctx.Err() == context.Canceled {
					return
				}
				update(func(s *capDesignEngineState) {
					s.Busy, s.Done, s.Err = false, true, rt.DescribeError(err).Message
				})
				return
			}
			defer stream.Close()
			var doneEv *packagesv1.Done
			var refusal string
			for {
				ev, rerr := stream.Receive()
				if rerr == io.EOF {
					break
				}
				if rerr != nil {
					if ctx.Err() == context.Canceled {
						return
					}
					update(func(s *capDesignEngineState) {
						s.Busy, s.Done, s.Err = false, true, rt.DescribeError(rerr).Message
					})
					return
				}
				switch k := ev.GetKind().(type) {
				case *packagesv1.Event_Line:
					if txt := strings.TrimRight(k.Line.GetText(), "\n"); txt != "" {
						update(func(s *capDesignEngineState) { s.Lines = append(s.Lines[:len(s.Lines):len(s.Lines)], txt) })
					}
				case *packagesv1.Event_Progress:
					update(func(s *capDesignEngineState) { s.Progress = k.Progress.GetText() })
				case *packagesv1.Event_Warning:
					if w := strings.TrimSpace(k.Warning); w != "" {
						update(func(s *capDesignEngineState) { s.Warnings = append(s.Warnings[:len(s.Warnings):len(s.Warnings)], w) })
					}
				case *packagesv1.Event_Refusal:
					refusal = k.Refusal
				case *packagesv1.Event_Done:
					doneEv = k.Done
				}
			}
			if ctx.Err() == context.Canceled {
				return
			}
			if refusal != "" {
				update(func(s *capDesignEngineState) { s.Busy, s.Done, s.Err = false, true, refusal })
				return
			}
			if doneEv == nil || !doneEv.GetOk() {
				errText := "Installation failed."
				if doneEv != nil {
					if doneEv.GetError() != "" {
						errText = doneEv.GetError()
					} else if len(doneEv.GetFailed()) > 0 {
						var parts []string
						for _, f := range doneEv.GetFailed() {
							parts = append(parts, strings.TrimSpace(f.GetName()+": "+f.GetDetail()))
						}
						errText = strings.Join(parts, "; ")
					}
				}
				update(func(s *capDesignEngineState) { s.Busy, s.Done, s.Err = false, true, errText })
				return
			}
			update(func(s *capDesignEngineState) { s.Busy, s.Done, s.OK = false, true, true })
			if p.OnNotice != nil {
				p.OnNotice("Installed Impeccable engine")
			}
			if p.OnDone != nil {
				p.OnDone()
			}
		}()
		return func() {
			if cfn := cancelRef.Current; cfn != nil {
				cfn()
				cancelRef.Current = nil
			}
		}
	}, state.OnMount)

	var body []element.Node
	if snap.Busy {
		prog := snap.Progress
		if prog == "" {
			prog = "Installing Impeccable engine..."
		}
		body = append(body, kit.LoadingRow(t, prog))
	}
	if len(snap.Lines) > 0 {
		var lines []element.Node
		for _, ln := range snap.Lines {
			lines = append(lines, component.Text(ln, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...))
	}
	for _, w := range snap.Warnings {
		body = append(body, kit.StatusRow(t.Warning, t.FG, w))
	}
	if snap.Err != "" {
		body = append(body, extMessage(t, style.Danger, snap.Err))
	} else if snap.Done && snap.OK {
		body = append(body, extMessage(t, style.Success, "Impeccable engine installed."))
	}
	var actions []element.Node
	if snap.Busy {
		actions = append(actions, kit.SecondaryBtn("des-install-cancel", "Cancel", style.Danger, func() {
			if cfn := cancelRef.Current; cfn != nil {
				cfn()
			}
			p.OnClose()
		}))
	} else {
		actions = append(actions, kit.PrimaryBtn("des-install-done", "Done", style.Primary, p.OnClose))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "des-install-dialog",
		Title:    "Install Impeccable engine",
		MaxWidth: 76,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
