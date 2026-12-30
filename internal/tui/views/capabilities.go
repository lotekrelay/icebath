package views

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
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

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type capData struct {
	Rev         uint64
	Loaded      bool
	Skills      *skillsv1.ListResponse
	Curator     *curatorv1.StateResponse
	CuratorBusy bool
	CuratorLive string
	Design      *designv1.StatusResponse
	Memory      *memoryv1.StateResponse
	Hooks       *hooksv1.ListResponse
	Extensions      []*extensionsv1.Extension
	Widgets         []*extensionsv1.Widget
	WidgetEnabled   map[string]bool
	WidgetHasToggle map[string]bool
	Pets            *petv1.ListResponse
}

type capConfirmAction struct {
	ID      string
	Title   string
	Message string
	Label   string
	Run     func()
}

// CapabilitiesViewProps configures Skills, Memory, Extensions, Hooks, Skill curator & Design system.
type CapabilitiesViewProps struct {
	Runtime      *rt.Runtime
	Viewport     style.Size
	InitialSec   string
	NavSeq       uint64
	OnNavigate   func(nav.Route)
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
	section, setSection := state.UseState(c, initSec)
	skillFilter, setSkillFilter := state.UseState(c, "")
	expandedMem, setExpandedMem := state.UseState(c, map[string]bool{})
	enablingWidget, setEnablingWidget := state.UseState(c, "")
	confirmDlg, setConfirmDlg := state.UseState[*capConfirmAction](c, nil)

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
		cwd := p.Runtime.CWD()
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var sk *skillsv1.ListResponse
			var cu *curatorv1.StateResponse
			var ds *designv1.StatusResponse
			var mem *memoryv1.StateResponse
			var pets *petv1.ListResponse
			var cfgResp *configv1.ListResponse

			if svcs.Skills != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					sk, _ = svcs.Skills.List(bg, &skillsv1.ListRequest{Scope: &skillsv1.Scope{Directory: cwd}})
				}()
			}
			if svcs.Curator != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					cu, _ = svcs.Curator.State(bg, &curatorv1.StateRequest{})
				}()
			}
			if svcs.Design != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ds, _ = svcs.Design.Status(bg, &designv1.StatusRequest{})
				}()
			}
			if svcs.Memory != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					mem, _ = svcs.Memory.State(bg, &memoryv1.StateRequest{})
				}()
			}
			if svcs.Pet != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					pets, _ = svcs.Pet.List(bg, &petv1.ListRequest{})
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
			updateData(func(d *capData) {
				d.Loaded = true
				d.Skills = sk
				d.Curator = cu
				d.Design = ds
				d.Memory = mem
				d.Pets = pets
				if cfgResp != nil {
					d.WidgetEnabled = wigEnabled
					d.WidgetHasToggle = wigHasToggle
				}
			})
		}()
	}

	// Live streams for Hooks, Extensions, and Widgets + cleanup of any active Curator run stream.
	state.UseEffect(c, func() state.Cleanup {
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
				updateData(func(d *capData) { d.Extensions = append([]*extensionsv1.Extension(nil), resp.GetExtensions()...) })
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
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		setSection(resolveSec(p.InitialSec))
		return nil
	}, state.On(p.InitialSec, p.NavSeq))

	svcs := p.Runtime.Services()

	var rows []element.Node
	switch section {
	case "memory":
		rows = append(rows, kit.SectionHead(t, "Memory", "Persistent knowledge stores and staged approvals",
			kit.SecondaryBtn("mem-refresh", "Refresh", style.ToneAuto, reload),
		))
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading memory stores..."))
		} else if data.Memory != nil {
			for _, st := range data.Memory.GetPending() {
				staged := st
				pendingNodes := []element.Node{
					kit.SectionHead(t, "Pending update · "+staged.GetTarget(), staged.GetOrigin(),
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

			var targetRows []element.Node
			for _, tg := range data.Memory.GetTargets() {
				target := tg
				tname := target.GetName()
				entries := target.GetEntries()
				meta := fmt.Sprintf("%d entries · %s / %s", len(entries), kit.FormatBytes(target.GetUsed()), kit.FormatBytes(target.GetLimit()))
				isOpen := expandedMem[tname]
				var right []element.Node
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
				tCol := []element.Node{kit.ListRow(t, target.GetTitle(), meta, target.GetAbout(), right...)}
				if isOpen && len(entries) > 0 {
					for _, ent := range entries {
						if trimmed := strings.TrimSpace(ent); trimmed != "" {
							tCol = append(tCol, component.Text("• "+trimmed, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
						}
					}
				}
				targetRows = append(targetRows, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, tCol...))
			}
			if card := kit.GroupCard(t, "Memory stores", fmt.Sprintf("%d stores", len(targetRows)), nil, targetRows...); card != nil {
				rows = append(rows, card)
			}
		} else {
			rows = append(rows, kit.EmptyState(t, "No memory stores loaded", "", nil))
		}

	case "hooks":
		var hks []*hooksv1.Hook
		if data.Hooks != nil {
			hks = data.Hooks.GetHooks()
		}
		pendingCount := 0
		for _, hk := range hks {
			if hk.GetPending() {
				pendingCount++
			}
		}
		var hookHeadActs []element.Node
		if pendingCount > 0 && svcs != nil && svcs.Hooks != nil {
			hookHeadActs = append(hookHeadActs, kit.PrimaryBtn("hooks-accept-all", fmt.Sprintf("Accept all (%d)", pendingCount), style.Primary, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.Hooks.Accept(bg, &hooksv1.AcceptRequest{}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Accepted pending hooks")
					}
				}()
			}))
		}
		rows = append(rows, kit.SectionHead(t, "Hooks", fmt.Sprintf("%d hooks", len(hks)), hookHeadActs...))
		if !data.Loaded && data.Hooks == nil {
			rows = append(rows, kit.LoadingRow(t, "Loading hooks..."))
		} else if len(hks) == 0 {
			rows = append(rows, kit.EmptyState(t, "No shell hooks configured", "Lifecycle shell hooks and folder hooks stream live here.", nil))
		} else {
			var hookRows []element.Node
			for i, hk := range hks {
				h := hk
				dot := t.Warning
				if !h.GetRunnable() || h.GetFailing() {
					dot = t.Danger
				} else if h.GetRuns() || h.GetAllowed() {
					dot = t.Success
				}
				var right []element.Node
				if svcs != nil && svcs.Hooks != nil {
					evName, cmd := h.GetEvent(), h.GetCommand()
					if h.GetPending() || !h.GetAllowed() {
						right = append(right, kit.SecondaryBtn(fmt.Sprintf("hk-allow-%d", i), "Allow", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Hooks.Allow(bg, &hooksv1.AllowRequest{Event: evName, Command: cmd}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					} else {
						right = append(right, kit.SecondaryBtn(fmt.Sprintf("hk-rev-%d", i), "Revoke", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Hooks.Revoke(bg, &hooksv1.RevokeRequest{Event: evName, Command: cmd}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					}
					right = append(right,
						kit.SecondaryBtn(fmt.Sprintf("hk-test-%d", i), "Test", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
								defer cancel()
								if _, err := svcs.Hooks.Test(bg, &hooksv1.TestRequest{Event: evName, Command: cmd}); err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									p.OnNotice("Tested hook on " + evName)
								}
							}()
						}),
						kit.SecondaryBtn(fmt.Sprintf("hk-rm-%d", i), "Remove", style.Danger, func() {
							setConfirmDlg(&capConfirmAction{
								ID:      fmt.Sprintf("hk-rm-confirm-%d", i),
								Title:   "Remove hook on " + evName + "?",
								Message: "Command: " + cmd,
								Label:   "Remove",
								Run: func() {
									go func() {
										bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
										defer cancel()
										if _, err := svcs.Hooks.Remove(bg, &hooksv1.RemoveRequest{Event: evName, Command: cmd}); err != nil && p.OnNotice != nil {
											p.OnNotice(rt.DescribeError(err).Message)
										}
									}()
								},
							})
						}),
					)
				}
				meta := h.GetMatcherWords()
				if meta == "" {
					meta = h.GetMatcher()
				}
				desc := h.GetCommand()
				if h.GetUnrunnable() != "" {
					desc += " · " + h.GetUnrunnable()
				}
				hookRows = append(hookRows, kit.DotListRow(t, dot, h.GetEvent(), meta, desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, hookRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "extensions":
		var extHeadActs []element.Node
		if len(data.Extensions) > 0 && svcs != nil && svcs.Extensions != nil {
			extHeadActs = append(extHeadActs, kit.SecondaryBtn("ext-update-all", "Update all", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
					defer cancel()
					if _, err := svcs.Extensions.UpdateAll(bg, &extensionsv1.UpdateAllRequest{Apply: true}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Checked and applied extension updates")
					}
				}()
			}))
		}
		extHeadActs = append(extHeadActs, kit.SecondaryBtn("ext-refresh", "Refresh", style.ToneAuto, reload))
		extMeta := ""
		if len(data.Extensions) > 0 {
			extMeta = fmt.Sprintf("%d installed", len(data.Extensions))
		}
		rows = append(rows, kit.SectionHead(t, "Extensions", extMeta, extHeadActs...))
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading extensions and widgets..."))
		} else {
			if len(data.Extensions) == 0 {
				rows = append(rows, kit.GroupCard(t, "Installed extensions", "", nil,
					component.Text("No third-party extensions installed", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				))
			} else {
				var extRows []element.Node
				for _, ex := range data.Extensions {
					ext := ex
					dot := t.FGSecondary
					if ext.GetProblem() != "" || ext.GetFailed() != "" {
						dot = t.Danger
					} else if ext.GetOn() {
						dot = t.Success
					}
					var right []element.Node
					if ext.GetSettings() != "" && p.OnNavigate != nil {
						sec := ext.GetSettings()
						right = append(right, kit.SecondaryBtn("ext-set-"+ext.GetName(), "Configure", style.ToneAuto, func() {
							p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: sec, Target: sec})
						}))
					}
					if svcs != nil && svcs.Extensions != nil {
						ename := ext.GetName()
						etitle := ext.GetTitle()
						if etitle == "" {
							etitle = ename
						}
						right = append(right,
							component.Switch(component.ToggleProps{
								Field: component.Field[bool]{
									Props: component.Props{ID: "ext-turn-" + ename},
									Value: state.Bind(ext.GetOn(), func(on bool) {
										go func() {
											bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
											defer cancel()
											if _, err := svcs.Extensions.Turn(bg, &extensionsv1.TurnRequest{Name: ename, On: on}); err != nil && p.OnNotice != nil {
												p.OnNotice(rt.DescribeError(err).Message)
											}
										}()
									}),
								},
							}),
							kit.SecondaryBtn("ext-rm-"+ename, "Remove", style.ToneAuto, func() {
								setConfirmDlg(&capConfirmAction{
									ID:      "ext-rm-confirm-" + ename,
									Title:   "Remove extension " + etitle + "?",
									Message: "Uninstalls " + etitle + " from this profile.",
									Label:   "Remove",
									Run: func() {
										go func() {
											bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
											defer cancel()
											if _, err := svcs.Extensions.Remove(bg, &extensionsv1.RemoveRequest{Name: ename}); err != nil {
												if p.OnNotice != nil {
													p.OnNotice(rt.DescribeError(err).Message)
												}
												return
											}
											if p.OnNotice != nil {
												p.OnNotice("Removed extension " + etitle)
											}
										}()
									},
								})
							}),
						)
					}
					desc := ext.GetDescription()
					if ext.GetProblem() != "" {
						desc = ext.GetProblem()
					}
					extRows = append(extRows, kit.DotListRow(t, dot, ext.GetTitle(), ext.GetVersion(), desc, right...))
				}
				if card := kit.GroupCard(t, "Installed extensions", fmt.Sprintf("%d installed", len(extRows)), nil, extRows...); card != nil {
					rows = append(rows, card)
				}
			}

			if len(data.Widgets) > 0 {
				var wigRows []element.Node
				for _, wg := range data.Widgets {
					w := wg
					wKey := w.GetKey()
					title := wKey
					help := ""
					if w.GetSpec() != nil {
						if w.GetSpec().GetId() != "" {
							title = w.GetSpec().GetId()
						}
						help = w.GetSpec().GetHelp()
					}
					hasToggle := data.WidgetHasToggle[wKey]
					isEnabled := !hasToggle || data.WidgetEnabled[wKey]
					var act element.Node
					if !isEnabled && p.Runtime.Client() != nil {
						btnLbl := "Enable"
						if enablingWidget == wKey {
							btnLbl = "Enabling..."
						}
						act = kit.SecondaryBtn("wig-enable-"+wKey, btnLbl, style.Primary, func() {
							cli := p.Runtime.Client()
							if cli == nil || enablingWidget != "" {
								return
							}
							setEnablingWidget(wKey)
							go func() {
								defer setEnablingWidget("")
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								_, err := cli.SaveSettings(bg, icebath.SettingsSave{
									Values:    []icebath.SettingValue{{Key: "widgets." + wKey + ".enabled", Value: true}},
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
									d.WidgetEnabled[wKey] = true
								})
								if p.OnNotice != nil {
									p.OnNotice("Enabled " + title)
								}
								reload()
							}()
						})
					} else {
						act = kit.SecondaryBtn("wig-open-"+wKey, "Open", style.Primary, func() {
							if p.OnOpenWidget != nil {
								p.OnOpenWidget(w, "")
							}
						})
					}
					wigRows = append(wigRows, kit.ListRow(t, title, "", help, act))
				}
				if card := kit.GroupCard(t, "Widgets", "", nil, wigRows...); card != nil {
					rows = append(rows, card)
				}
			}

			if data.Pets != nil && len(data.Pets.GetPets()) > 0 {
				var petRows []element.Node
				for _, pt := range data.Pets.GetPets() {
					title := pt.GetTitle()
					if title == "" {
						title = pt.GetName()
					}
					meta := pt.GetName()
					if pt.GetHatched() {
						meta += " · custom"
					}
					petRows = append(petRows, kit.ListRow(t, title, meta, pt.GetDescription()))
				}
				if card := kit.GroupCard(t, "Widget packs", fmt.Sprintf("%d installed", len(petRows)), nil, petRows...); card != nil {
					rows = append(rows, card)
				}
			}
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
					if st := strings.TrimSpace(ev.GetStatus()); st != "" {
						updateData(func(d *capData) { d.CuratorLive = st })
					}
					if d := ev.GetDone(); d != nil {
						doneRun = d
					}
				}
				if p.OnNotice != nil {
					if doneRun != nil && doneRun.GetSummary() != "" {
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
		rows = append(rows, kit.SectionHead(t, "Skill curator", "Autonomous skill consolidation and maintenance", curActs...))
		if data.CuratorBusy {
			rows = append(rows, kit.LoadingRow(t, data.CuratorLive))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading curator state..."))
		} else if data.Curator == nil {
			rows = append(rows, kit.EmptyState(t, "Curator idle", "Run or preview the curator to analyze and consolidate local skills.", nil))
		} else {
			cu := data.Curator
			stDot := t.Success
			if cu.GetPaused() {
				stDot = t.Warning
			} else if !cu.GetEnabled() {
				stDot = t.FGDisabled
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil,
				kit.DotListRow(t, stDot, "Curator schedule", fmt.Sprintf("%d runs · %d skills", cu.GetRuns(), len(cu.GetSkills())), ""),
			))
			if len(cu.GetHistory()) > 0 {
				var histRows []element.Node
				for _, r := range cu.GetHistory() {
					run := r
					var rActs []element.Node
					if run.GetSnapshot() != "" && !run.GetUndone() && !run.GetPreview() && svcs != nil && svcs.Curator != nil {
						rid := run.GetId()
						rActs = append(rActs, kit.SecondaryBtn("cur-undo-"+rid, "Undo", style.Warning, func() {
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
						}))
					}
					meta := run.GetId()
					if run.GetPreview() {
						meta += " · preview"
					} else if run.GetUndone() {
						meta += " · undone"
					}
					summary := run.GetSummary()
					if run.GetFailure() != "" {
						summary = run.GetFailure()
					}
					histRows = append(histRows, kit.ListRow(t, summary, meta, run.GetWords(), rActs...))
				}
				if card := kit.GroupCard(t, "Recent runs", fmt.Sprintf("%d", len(histRows)), nil, histRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "design":
		rows = append(rows, kit.SectionHead(t, "Design system", "Design tokens and lint packs",
			kit.SecondaryBtn("des-refresh", "Refresh", style.ToneAuto, reload),
		))
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading design packs..."))
		} else if data.Design == nil || len(data.Design.GetPacks()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No design packs loaded", "Design packs configure visual linting and style tokens.", nil))
		} else {
			var packRows []element.Node
			for _, pk := range data.Design.GetPacks() {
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
					metaParts = append(metaParts, fmt.Sprintf("%d skills", len(pack.GetSkills())))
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
				packRows = append(packRows, kit.DotListRow(t, packDot, title, strings.Join(metaParts, " · "), pack.GetAbout(), right...))
			}
			if card := kit.GroupCard(t, "Packs", data.Design.GetFolder(), nil, packRows...); card != nil {
				rows = append(rows, card)
			}
		}

	default:
		var sks []*skillsv1.Skill
		if data.Skills != nil {
			sks = data.Skills.GetSkills()
		}
		var skillHeadActs []element.Node
		if len(sks) <= 8 {
			skillHeadActs = append(skillHeadActs, kit.SecondaryBtn("skills-refresh", "Refresh", style.ToneAuto, reload))
		}
		rows = append(rows, kit.SectionHead(t, "Skills", "", skillHeadActs...))
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading installed skills..."))
		} else if len(sks) == 0 {
			rows = append(rows, kit.EmptyState(t, "No skills installed", "Skills teach the agent reusable domain workflows.", nil))
		} else {
			if len(sks) > 8 {
				rows = append(rows, component.Row(component.Props{
					Width:      style.Full,
					Gap:        1,
					AlignItems: style.Center,
					FlexShrink: style.Off,
				},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "cap-skills-filter", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
								Value: state.Bind(skillFilter, setSkillFilter),
							},
							Placeholder: fmt.Sprintf("Filter %d skills...", len(sks)),
						},
						Prefix: "⌕ ",
					}),
					kit.SecondaryBtn("skills-refresh", "Refresh", style.ToneAuto, reload),
				))
			}
			q := strings.ToLower(strings.TrimSpace(skillFilter))
			var skRows []element.Node
			for _, s := range sks {
				sk := s
				if q != "" && !strings.Contains(strings.ToLower(sk.GetName()+" "+sk.GetCategory()+" "+sk.GetSource()+" "+sk.GetDescription()), q) {
					continue
				}
				var right []element.Node
				if sk.GetEssential() {
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "skill-toggle-" + sk.GetName(), Disabled: true, Tooltip: "Always enabled"},
							Value: state.Bind(true, nil),
						},
					}))
				} else if svcs != nil && svcs.Skills != nil {
					sname := sk.GetName()
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "skill-toggle-" + sname},
							Value: state.Bind(sk.GetEnabled(), func(next bool) {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
									defer cancel()
									if _, err := svcs.Skills.Toggle(bg, &skillsv1.ToggleRequest{Names: []string{sname}, Enabled: next}); err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									reload()
								}()
							}),
						},
					}))
				}
				skRows = append(skRows, kit.ListRow(t, sk.GetName(), "", sk.GetDescription(), right...))
			}
			if len(skRows) == 0 {
				rows = append(rows, kit.EmptyState(t, "No skills match \""+skillFilter+"\"", "Clear the filter to see all installed skills.", nil))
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
		{ID: "cap-curator", Label: "Skill curator", Value: "curator"},
		{ID: "cap-design", Label: "Design system", Value: "design"},
	}
	wb := kit.SidebarWorkbench(t, "cap-split", p.Viewport, "Capabilities", items, section, setSection, nil, kit.ScrollBody(false, rows...))
	if confirmDlg == nil {
		return wb
	}
	cd := confirmDlg
	dlg := kit.ConfirmDialog(t, kit.ConfirmDialogProps{
		ID:           cd.ID,
		Title:        cd.Title,
		Message:      cd.Message,
		ConfirmLabel: cd.Label,
		CancelLabel:  "Cancel",
		ConfirmTone:  style.Danger,
		OnCancel:     func() { setConfirmDlg(nil) },
		OnConfirm: func() {
			setConfirmDlg(nil)
			if cd.Run != nil {
				cd.Run()
			}
		},
	})
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, wb, dlg)
})
