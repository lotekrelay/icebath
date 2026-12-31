package views

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	egressv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/egress/v1"
	securityguidancev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	securityv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1"
	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type secData struct {
	Rev        uint64
	Loaded     bool
	AuditBusy  bool
	Approvals  *approvalsv1.ListResponse
	Session    *approvalsv1.ListResponse
	Suggest    *approvalsv1.SuggestResponse
	TestResult *approvalsv1.TestResponse
	Audit      *securityv1.Report
	Guidance   *securityguidancev1.StatusResponse
	Egress     *egressv1.StatusResponse
	Vault      *vaultv1.ListResponse
	Secrets    *secretsv1.SourcesResponse
}

// SecurityViewProps configures Approvals, Security Audit, Vault, Secret Sources & Egress Proxy.
type SecurityViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	NavSeq     uint64
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// SecurityView renders approvals + allowlist/tester, security audit + guidance, vault, secret sources, and egress proxy.
var SecurityView = component.New(func(c *state.Ctx, p SecurityViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(secData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	resolveSec := func(sec string) string {
		switch sec {
		case "security", "guidance":
			return "security"
		case "egress", "vault", "secrets":
			return sec
		default:
			return "approvals"
		}
	}
	initSec := resolveSec(p.InitialSec)
	section, setSection := state.UseState(c, initSec)
	allowInput, setAllowInput := state.UseState(c, "")
	testCmdInput, setTestCmdInput := state.UseState(c, "")
	unlockOpen, setUnlockOpen := state.UseState(c, false)
	unlockTarget, setUnlockTarget := state.UseState(c, "")
	unlockPass, setUnlockPass := state.UseState(c, "")
	unlockErr, setUnlockErr := state.UseState(c, "")
	removeVaultItem, setRemoveVaultItem := state.UseState[*vaultv1.Item](c, nil)
	editPattern, setEditPattern := state.UseState(c, "")
	addVaultOpen, setAddVaultOpen := state.UseState(c, false)
	openVaultItem, setOpenVaultItem := state.UseState(c, "")
	moveVaultKey, setMoveVaultKey := state.UseState(c, "")
	secretAct, setSecretAct := state.UseState[*secretAction](c, nil)

	updateData := func(fn func(*secData)) {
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
			updateData(func(d *secData) { d.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			var ap, sess *approvalsv1.ListResponse
			var audit *securityv1.Report
			var egress *egressv1.StatusResponse
			var vault *vaultv1.ListResponse
			var secrets *secretsv1.SourcesResponse

			if svcs.Approvals != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ap, _ = svcs.Approvals.List(bg, &approvalsv1.ListRequest{})
				}()
				if sid := p.Runtime.ActiveSessionID(); sid != "" {
					wg.Add(1)
					go func() {
						defer wg.Done()
						sess, _ = svcs.Approvals.List(bg, &approvalsv1.ListRequest{Session: sid})
					}()
				}
			}
			if svcs.Security != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if rep, err := svcs.Security.Report(bg, &securityv1.ReportRequest{}); err == nil && rep != nil {
						audit = rep.GetReport()
					}
				}()
			}
			if svcs.Egress != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					egress, _ = svcs.Egress.Status(bg, &egressv1.StatusRequest{})
				}()
			}
			if svcs.Vault != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					vault, _ = svcs.Vault.List(bg, &vaultv1.ListRequest{})
				}()
			}
			if svcs.Secrets != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					secrets, _ = svcs.Secrets.Sources(bg, &secretsv1.SourcesRequest{})
				}()
			}
			wg.Wait()
			updateData(func(d *secData) {
				d.Loaded = true
				d.Approvals = ap
				d.Session = sess
				d.Audit = audit
				d.Egress = egress
				d.Vault = vault
				d.Secrets = secrets
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload()
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		gf := cli.FollowSecurityGuidance(p.Runtime.Ctx(), &securityguidancev1.StatusRequest{}, func(resp *securityguidancev1.StatusResponse) {
			updateData(func(d *secData) { d.Guidance = resp })
		}, icebath.FollowOptions{})
		return func() { gf.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		setSection(resolveSec(p.InitialSec))
		return nil
	}, state.On(p.InitialSec, p.NavSeq))

	svcs := p.Runtime.Services()

	var rows []element.Node
	switch section {
	case "security":
		runAudit := func() {
			if svcs == nil || svcs.Security == nil || data.AuditBusy {
				return
			}
			updateData(func(d *secData) { d.AuditBusy = true })
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 25*time.Second)
				defer cancel()
				resp, err := svcs.Security.Audit(bg, &securityv1.AuditRequest{})
				updateData(func(d *secData) {
					d.AuditBusy = false
					if err == nil && resp != nil {
						d.Audit = resp.GetReport()
					}
				})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
			}()
		}

		repairableCount := 0
		if data.Audit != nil {
			for _, f := range data.Audit.GetFindings() {
				if f.GetRepairs() != "" && !f.GetDismissed() {
					repairableCount++
				}
			}
		}

		var headActs []element.Node
		if data.AuditBusy {
			headActs = append(headActs, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
		}
		if repairableCount > 0 && svcs != nil && svcs.Security != nil && !data.AuditBusy {
			headActs = append(headActs, kit.SecondaryBtn("sec-repair-all", fmt.Sprintf("Repair all (%d)", repairableCount), style.Warning, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					if _, err := svcs.Security.Repair(bg, &securityv1.RepairRequest{}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Applied security repairs")
					}
					reload()
				}()
			}))
		}
		headActs = append(headActs, kit.PrimaryBtn("sec-run-audit", "Run audit", style.Primary, runAudit))
		rows = append(rows, kit.SectionHead(t, "Security audit", "Profile hardening and policy scan", headActs...))

		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading security report..."))
		} else {
			if data.Guidance != nil {
				gDot := t.FGDisabled
				gMeta := "off"
				gDesc := "File write checks disabled."
				if data.Guidance.GetEnabled() {
					gDot = t.Success
					mode := strings.ToLower(strings.TrimSpace(data.Guidance.GetMode()))
					switch mode {
					case "block", "enforce":
						gDesc = "Blocks risky file writes."
					default:
						gDesc = "Warns before risky file writes."
					}
					if n := data.Guidance.GetActive(); n > 0 {
						gMeta = fmt.Sprintf("%d rules", n)
					}
				}
				var gRight []element.Node
				if p.OnNavigate != nil {
					gRight = append(gRight, kit.SecondaryBtn("sec-guidance-cfg", "Configure", style.ToneAuto, func() {
						p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "security_guidance", Target: "security_guidance"})
					}))
				}
				rows = append(rows, kit.GroupCard(t, "", "", nil,
					kit.DotListRow(t, gDot, "Write protection", gMeta, gDesc, gRight...),
				))
			}

			if svcs != nil && svcs.SecurityGuidance != nil {
				rows = append(rows, guidanceScanCard(guidanceScanProps{Runtime: p.Runtime, OnNotice: p.OnNotice}))
			}

			if data.Audit == nil {
				rows = append(rows, kit.GroupCard(t, "Audit findings", "", nil,
					component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
						component.Text("No audit run yet", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
						component.Text("Checks permissions, exposed secrets, and hardening", style.Style{FG: t.FGSecondary, MaxWidth: style.Cells(64), TextWrap: style.WrapWord}),
					),
				))
			} else if len(data.Audit.GetFindings()) == 0 {
				rows = append(rows, kit.GroupCard(t, "Findings", "", nil,
					kit.StatusRow(t.Success, t.Success, "No security findings"),
				))
			} else {
				var findingRows []element.Node
				for _, f := range data.Audit.GetFindings() {
					finding := f
					dot := t.Warning
					if finding.GetDismissed() {
						dot = t.FGDisabled
					} else if strings.EqualFold(finding.GetSeverity(), "high") || strings.EqualFold(finding.GetSeverity(), "critical") {
						dot = t.Danger
					}
					meta := strings.ToLower(strings.TrimSpace(finding.GetSeverity()))
					if finding.GetCheckTitle() != "" {
						meta = finding.GetCheckTitle() + " · " + meta
					}
					if finding.GetDismissed() {
						meta += " · dismissed"
					}
					var right []element.Node
					if finding.GetSetting() != "" && p.OnNavigate != nil {
						setKey := finding.GetSetting()
						right = append(right, kit.SecondaryBtn("sec-set-"+finding.GetId(), "Setting", style.ToneAuto, func() {
							p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: setKey})
						}))
					}
					if finding.GetRepairs() != "" && !finding.GetDismissed() && svcs != nil && svcs.Security != nil {
						fid := finding.GetId()
						right = append(right, kit.SecondaryBtn("sec-fix-"+fid, "Repair", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
								defer cancel()
								if _, err := svcs.Security.Repair(bg, &securityv1.RepairRequest{Ids: []string{fid}}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						}))
					}
					if svcs != nil && svcs.Security != nil {
						fid := finding.GetId()
						isDis := finding.GetDismissed()
						lbl := "Dismiss"
						if isDis {
							lbl = "Restore"
						}
						right = append(right, kit.PlainBtn("sec-dis-"+fid, lbl, t.FGSecondary, false, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Security.Dismiss(bg, &securityv1.DismissRequest{Ids: []string{fid}, Restore: isDis}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						}))
					}
					desc := strings.TrimSpace(finding.GetAbout())
					if fx := strings.TrimSpace(finding.GetFix()); fx != "" {
						desc += " Fix: " + fx
					}
					findingRows = append(findingRows, kit.DotListRow(t, dot, finding.GetTitle(), meta, desc, right...))
				}
				if card := kit.GroupCard(t, "Findings", fmt.Sprintf("%d findings", len(findingRows)), nil, findingRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "vault":
		count := 0
		var locked []string
		var sources []*vaultv1.Source
		if data.Vault != nil {
			count = len(data.Vault.GetItems())
			locked = data.Vault.GetLocked()
			sources = data.Vault.GetSources()
		}
		var vaultActs []element.Node
		if len(locked) > 0 {
			vaultActs = append(vaultActs, kit.PrimaryBtn("vault-unlock", "Unlock", style.Primary, func() {
				setUnlockTarget(locked[0])
				setUnlockPass("")
				setUnlockErr("")
				setUnlockOpen(true)
			}))
		}
		if (count > 0 || len(sources) > len(locked)) && svcs != nil && svcs.Vault != nil {
			vaultActs = append(vaultActs, kit.SecondaryBtn("vault-lock", "Lock", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Vault.Lock(bg, &vaultv1.LockRequest{}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Vault locked")
					}
					reload()
				}()
			}))
		}
		if data.Vault != nil && len(data.Vault.GetKinds()) > 0 && svcs != nil && svcs.Vault != nil {
			vaultActs = append(vaultActs, kit.SecondaryBtn("vault-add", "+ Add", style.Primary, func() { setAddVaultOpen(true) }))
		}
		rows = append(rows, kit.SectionHead(t, "Vault", fmt.Sprintf("%d items", count), vaultActs...))
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading vault items..."))
		} else {
			if len(locked) > 0 {
				rows = append(rows, kit.TintBar(t, style.Warning, 2,
					component.Text("Locked vaults: "+strings.Join(locked, ", "), style.Style{FG: t.Warning}),
				))
			}
			if data.Vault == nil || len(data.Vault.GetItems()) == 0 {
				rows = append(rows, kit.EmptyState(t, "Vault is empty", "Stored credentials and passkeys accessible via handle appear here.", nil))
			} else {
				var itemRows []element.Node
				for _, it := range data.Vault.GetItems() {
					item := it
					meta := fmt.Sprintf("%s · %s · %s", item.GetHandle(), item.GetKind(), item.GetSource())
					var acts []element.Node
					openLbl := "Details"
					if item.GetLocal() {
						openLbl = "Edit"
					}
					acts = append(acts, kit.SecondaryBtn("vault-open-"+item.GetHandle(), openLbl, style.ToneAuto, func() {
						setOpenVaultItem(item.GetHandle())
					}))
					if item.GetLocal() && svcs != nil && svcs.Vault != nil {
						acts = append(acts, kit.SecondaryBtn("vault-rm-"+item.GetHandle(), "Remove", style.Danger, func() {
							setRemoveVaultItem(item)
						}))
					}
					itemRows = append(itemRows, kit.ListRow(t, item.GetLabel(), meta, item.GetOrigin(), acts...))
				}
				if card := kit.GroupCard(t, "Stored items", fmt.Sprintf("%d", len(itemRows)), nil, itemRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if data.Vault != nil {
				if card := renderVaultSources(t, p, sources, reload); card != nil {
					rows = append(rows, card)
				}
				if card := renderVaultKey(t, data.Vault.GetKey(), setMoveVaultKey); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "secrets":
		rows = append(rows, kit.SectionHead(t, "Secret sources", "External secret managers bound to profile keys",
			kit.SecondaryBtn("secsrc-reload", "Reload", style.ToneAuto, func() {
				if svcs == nil || svcs.Secrets == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.Secrets.Reload(bg, &secretsv1.ReloadRequest{}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					reload()
				}()
			}),
		))
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading secret sources..."))
		} else if data.Secrets == nil || len(data.Secrets.GetSources()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No external secret sources", "1Password, Bitwarden, and other installed sources appear here.", nil))
		} else {
			var srcRows []element.Node
			for _, s := range data.Secrets.GetSources() {
				src := s
				dot := t.FGSecondary
				if src.GetError() != "" {
					dot = t.Danger
				} else if src.GetEnabled() && src.GetLacks() != "" {
					dot = t.Warning
				} else if src.GetEnabled() {
					dot = t.Success
				}
				var right []element.Node
				if svcs != nil && svcs.Secrets != nil {
					sname := src.GetName()
					slabel := src.GetLabel()
					if src.GetEnabled() {
						right = append(right, kit.SecondaryBtn("secsrc-chk-"+sname, "Test", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
								defer cancel()
								resp, err := svcs.Secrets.Check(bg, &secretsv1.CheckRequest{Name: sname})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if p.OnNotice != nil {
									switch {
									case resp.GetPassed():
										msg := slabel + " connected"
										if resp.GetIdentity() != "" {
											msg += " as " + resp.GetIdentity()
										}
										p.OnNotice(msg)
									case resp.GetSkipped() != "":
										p.OnNotice(resp.GetSkipped())
									case resp.GetRemedy() != "":
										p.OnNotice(resp.GetRemedy())
									default:
										p.OnNotice(slabel + " check failed")
									}
								}
							}()
						}))
					}
					right = append(right, secretSourceMenu(p, src, data.Secrets.GetSources(), setSecretAct, reload))
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "secsrc-sw-" + sname},
							Value: state.Bind(src.GetEnabled(), func(on bool) {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
									defer cancel()
									if _, err := svcs.Secrets.Switch(bg, &secretsv1.SwitchRequest{Name: sname, On: on}); err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									reload()
								}()
							}),
						},
					}))
				}
				srcMeta := src.GetShape()
				if n := len(src.GetApplied()); n > 0 {
					if srcMeta != "" {
						srcMeta += " · "
					}
					srcMeta += fmt.Sprintf("%d applied", n)
				}
				desc := strings.TrimSpace(src.GetError())
				if desc == "" {
					desc = strings.TrimSpace(src.GetLacks())
				}
				if rem := strings.TrimSpace(src.GetRemedy()); rem != "" && desc != "" {
					desc += " — " + rem
				}
				srcRows = append(srcRows, kit.DotListRow(t, dot, src.GetLabel(), srcMeta, desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, srcRows...); card != nil {
				rows = append(rows, card)
			}
			if svcs != nil && svcs.Secrets != nil {
				rows = append(rows, renderSecretBindings(t, data.Secrets.GetSources(), setSecretAct)...)
			}
		}

	case "egress":
		dot := t.FGDisabled
		enabled := false
		if data.Egress != nil {
			enabled = data.Egress.GetEnabled()
			if data.Egress.GetListening() {
				dot = t.Success
			} else if enabled {
				dot = t.Warning
			}
		}
		rows = append(rows, kit.SectionHead(t, "Egress key proxy", "Network-boundary API credential injection",
			kit.SecondaryBtn("egress-reload", "Reload", style.ToneAuto, func() {
				if svcs == nil || svcs.Egress == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.Egress.Reload(bg, &egressv1.ReloadRequest{}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					reload()
				}()
			}),
		))
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Checking egress proxy..."))
		} else {
			var egRight []element.Node
			if svcs != nil && svcs.Egress != nil {
				egRight = append(egRight, component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "egress-toggle"},
						Value: state.Bind(enabled, func(on bool) {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
								defer cancel()
								if _, err := svcs.Egress.Turn(bg, &egressv1.TurnRequest{On: on}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						}),
					},
				}))
			}
			var cardRows []element.Node
			egDesc := "Injects API keys at the network boundary."
			if data.Egress != nil && data.Egress.GetListening() && data.Egress.GetPort() > 0 {
				egDesc = fmt.Sprintf("Listening on :%d — injects API keys at the network boundary.", data.Egress.GetPort())
			}
			cardRows = append(cardRows, kit.DotListRow(t, dot, "Boundary proxy", "", egDesc, egRight...))
			if data.Egress != nil && data.Egress.GetUncoveredNote() != "" {
				cardRows = append(cardRows, kit.StatusRow(t.Warning, t.FGSecondary, data.Egress.GetUncoveredNote()))
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil, cardRows...))
		}

	default:
		if !data.Loaded && data.Approvals == nil {
			rows = append(rows,
				kit.SectionHead(t, "Approvals", "Command execution trust policy"),
				kit.LoadingRow(t, "Loading approval policy..."),
			)
		} else {
			effMode := "smart"
			var entries []*approvalsv1.Entry
			var allowed []string
			var modeOpts []kit.SegmentOption
			if data.Approvals != nil {
				if data.Approvals.GetEffectiveMode() != "" {
					effMode = strings.ToLower(data.Approvals.GetEffectiveMode())
				}
				entries = data.Approvals.GetEntries()
				allowed = data.Approvals.GetAllowed()
				for _, ch := range data.Approvals.GetSessionChoices() {
					if ch.GetValue() == "" {
						continue
					}
					lbl := ch.GetTitle()
					if lbl == "" {
						lbl = ch.GetValue()
					}
					modeOpts = append(modeOpts, kit.SegmentOption{Label: lbl, Value: ch.GetValue()})
				}
			}
			if len(modeOpts) == 0 {
				modeOpts = []kit.SegmentOption{
					{Label: "Always ask", Value: "manual"},
					{Label: "Smart", Value: "smart"},
					{Label: "Never", Value: "off"},
				}
			}
			modeBar := kit.SegmentedBar("appr-mode", modeOpts, effMode, func(val string) {
				if svcs == nil || svcs.Approvals == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Approvals.Mode(bg, &approvalsv1.ModeRequest{Mode: val}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					reload()
				}()
			})
			rows = append(rows,
				kit.SectionHead(t, "Approvals", "Command execution trust policy", kit.SecondaryBtn("appr-refresh", "Refresh", style.ToneAuto, reload)),
				kit.GroupCard(t, "", "", nil,
					// Clean SettingRow without redundant activeTitle echo beside the highlighted SegmentedBar!
					kit.SettingRow(t, "Approval mode", "", "Controls when shell commands require explicit confirmation.", modeBar, false),
					renderSessionApproval(t, p, data.Session, reload),
				),
			)

			// Add pattern + Test command controls
			addPattern := func() {
				pat := strings.TrimSpace(allowInput)
				if pat == "" || svcs == nil || svcs.Approvals == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Approvals.Allow(bg, &approvalsv1.AllowRequest{Patterns: []string{pat}}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					setAllowInput("")
					if p.OnNotice != nil {
						p.OnNotice("Allowlisted " + pat)
					}
					reload()
				}()
			}

			suggest := func() {
				if svcs == nil || svcs.Approvals == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Approvals.Suggest(bg, &approvalsv1.SuggestRequest{})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					updateData(func(d *secData) { d.Suggest = resp })
				}()
			}

			var allowCardRows []element.Node
			if svcs != nil && svcs.Approvals != nil {
				allowCardRows = append(allowCardRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "appr-add-input", FlexGrow: 1, FlexBasis: style.Zero},
								Value: state.Bind(allowInput, setAllowInput),
							},
							Placeholder: "Allow command or pattern (e.g. git status, npm test)...",
							OnSubmit:    func(string) { addPattern() },
						},
					}),
					kit.PrimaryBtn("appr-add-btn", "+ Allow", style.Primary, addPattern),
					kit.SecondaryBtn("appr-suggest", "Suggest", style.ToneAuto, suggest),
				))
			}

			countPat := len(entries)
			if countPat == 0 {
				countPat = len(allowed)
			}
			if len(entries) > 0 {
				for i, ent := range entries {
					e := ent
					val := e.GetValue()
					title := e.GetTitle()
					if title == "" {
						title = val
					}
					desc := e.GetThrough()
					if e.GetUnset() != "" {
						desc = e.GetUnset()
					}
					var editBtn, rmBtn element.Node
					if svcs != nil && svcs.Approvals != nil {
						editBtn = kit.SecondaryBtn(fmt.Sprintf("appr-edit-%d", i), "Edit", style.ToneAuto, func() { setEditPattern(val) })
						rmBtn = kit.SecondaryBtn(fmt.Sprintf("appr-rm-%d", i), "Remove", style.Danger, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Approvals.Disallow(bg, &approvalsv1.DisallowRequest{Patterns: []string{val}}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						})
					}
					allowCardRows = append(allowCardRows, kit.ListRow(t, title, e.GetKind(), desc, editBtn, rmBtn))
				}
			} else if len(allowed) > 0 {
				for i, pat := range allowed {
					pattern := pat
					var rmBtn element.Node
					if svcs != nil && svcs.Approvals != nil {
						rmBtn = kit.SecondaryBtn(fmt.Sprintf("appr-rm-%d", i), "Remove", style.Danger, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Approvals.Disallow(bg, &approvalsv1.DisallowRequest{Patterns: []string{pattern}}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						})
					}
					allowCardRows = append(allowCardRows, kit.ListRow(t, pattern, "", "", rmBtn))
				}
			} else {
				allowCardRows = append(allowCardRows, component.Text("No permanently allowlisted command patterns", style.Style{FG: t.FGSecondary}))
			}
			allowSub := ""
			if countPat > 0 {
				allowSub = fmt.Sprintf("%d patterns", countPat)
			}
			rows = append(rows, kit.GroupCard(t, "Allowlist", allowSub, nil, allowCardRows...))
			if data.Suggest != nil {
				rows = append(rows, renderApprovalSuggestions(t, data.Suggest, data.Approvals.GetKinds(), func(pat string) {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
						defer cancel()
						if _, err := svcs.Approvals.Allow(bg, &approvalsv1.AllowRequest{Patterns: []string{pat}}); err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						if p.OnNotice != nil {
							p.OnNotice("Allowlisted " + pat)
						}
						suggest()
						reload()
					}()
				}, func() { updateData(func(d *secData) { d.Suggest = nil }) }))
			}

			// Command policy tester (ApprovalsService.Test)
			if svcs != nil && svcs.Approvals != nil {
				runTest := func() {
					cmd := strings.TrimSpace(testCmdInput)
					if cmd == "" {
						return
					}
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
						defer cancel()
						resp, err := svcs.Approvals.Test(bg, &approvalsv1.TestRequest{Command: cmd})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						updateData(func(d *secData) { d.TestResult = resp })
					}()
				}
				testRows := []element.Node{
					component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
						component.Input(component.InputProps{
							TextField: component.TextField{
								Field: component.Field[string]{
									Props: component.Props{ID: "appr-test-input", FlexGrow: 1, FlexBasis: style.Zero},
									Value: state.Bind(testCmdInput, setTestCmdInput),
								},
								Placeholder: "Test how a shell command is evaluated...",
								OnSubmit:    func(string) { runTest() },
							},
						}),
						kit.SecondaryBtn("appr-test-btn", "Test", style.ToneAuto, runTest),
					),
				}
				if tr := data.TestResult; tr != nil {
					vDot := t.Warning
					switch tr.GetVerdict() {
					case "allow":
						vDot = t.Success
					case "hardline-deny", "user-deny":
						vDot = t.Danger
					}
					tMeta := strings.ToLower(tr.GetVerdict())
					if r := strings.TrimSpace(tr.GetRule()); r != "" {
						tMeta = r + " · " + tMeta
					}
					testRows = append(testRows, kit.DotListRow(t, vDot, tr.GetCommand(), tMeta, tr.GetDetail()))
				}
				rows = append(rows, kit.GroupCard(t, "Policy check", "", nil, testRows...))
			}
		}
	}

	items := []kit.SegmentOption{
		{ID: "sec-approvals", Label: "Approvals", Value: "approvals"},
		{ID: "sec-audit", Label: "Security audit", Value: "security"},
		{ID: "sec-vault", Label: "Vault", Value: "vault"},
		{ID: "sec-secrets", Label: "Secret sources", Value: "secrets"},
		{ID: "sec-egress", Label: "Egress key proxy", Value: "egress"},
	}
	wb := kit.SidebarWorkbench(t, "sec-split", p.Viewport, "Security", items, section, setSection, nil, kit.ScrollBody(false, rows...))

	var overlays []element.Node

	if unlockOpen {
		submitUnlock := func() {
			if svcs == nil || svcs.Vault == nil {
				return
			}
			pw := unlockPass
			if pw == "" {
				setUnlockErr("Master password is required.")
				return
			}
			setUnlockErr("")
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Vault.Unlock(bg, &vaultv1.UnlockRequest{
					Name:           unlockTarget,
					MasterPassword: pw,
				})
				if err != nil {
					setUnlockErr(rt.DescribeError(err).Message)
					return
				}
				setUnlockPass("")
				setUnlockOpen(false)
				if p.OnNotice != nil {
					p.OnNotice("Vault unlocked")
				}
				reload()
			}()
		}

		dlgBody := []element.Node{
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Master password", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{
								ID:        "vault-unlock-pass",
								Width:     style.Full,
								Material:  style.Panel,
								Elevation: style.Flat,
								AutoFocus: true,
							},
							Value: state.Bind(unlockPass, setUnlockPass),
						},
						Placeholder: "Enter vault password...",
						OnSubmit:    func(string) { submitUnlock() },
					},
					Mask: '•',
				}),
			),
		}
		if unlockErr != "" {
			dlgBody = append(dlgBody, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(unlockErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		dlgTitle := "Unlock vault"
		if unlockTarget != "" {
			dlgTitle += " · " + unlockTarget
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "vault-unlock-dialog",
			Title:    dlgTitle,
			MaxWidth: 56,
			Open:     state.Bind(unlockOpen, setUnlockOpen),
			OnClose:  func() { setUnlockOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("vault-unlock-cancel", "Cancel", style.ToneAuto, func() { setUnlockOpen(false) }),
				kit.PrimaryBtn("vault-unlock-submit", "Unlock", style.Primary, submitUnlock),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, dlgBody...)))
	}

	if removeVaultItem != nil {
		it := removeVaultItem
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "vault-rm-confirm",
			Title:        "Remove " + it.GetLabel() + "?",
			Message:      "This permanently removes " + it.GetHandle() + " from this profile's vault.",
			ConfirmLabel: "Remove",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setRemoveVaultItem(nil) },
			OnConfirm: func() {
				setRemoveVaultItem(nil)
				if svcs == nil || svcs.Vault == nil {
					return
				}
				handle := it.GetHandle()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.Vault.Remove(bg, &vaultv1.RemoveRequest{Handle: handle}); err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Removed vault item " + handle)
					}
					reload()
				}()
			},
		}))
	}

	if editPattern != "" {
		overlays = append(overlays, approvalEditDialog(approvalEditProps{
			Runtime: p.Runtime, Pattern: editPattern, OnClose: func() { setEditPattern("") }, OnSaved: reload, OnNotice: p.OnNotice,
		}))
	}
	if addVaultOpen {
		overlays = append(overlays, vaultAddDialog(vaultAddProps{
			Runtime: p.Runtime, Kinds: data.Vault.GetKinds(), Common: data.Vault.GetItemFields(),
			OnClose: func() { setAddVaultOpen(false) }, OnSaved: reload, OnNotice: p.OnNotice,
		}))
	}
	if openVaultItem != "" {
		overlays = append(overlays, vaultItemDialog(vaultItemProps{
			Runtime: p.Runtime, Handle: openVaultItem, Common: data.Vault.GetItemFields(), OnClose: func() { setOpenVaultItem("") }, OnSaved: reload, OnNotice: p.OnNotice,
		}))
	}
	if moveVaultKey != "" {
		overlays = append(overlays, renderVaultKeyConfirm(t, p, data.Vault.GetKey(), moveVaultKey, func() { setMoveVaultKey("") }, reload))
	}
	if secretAct != nil {
		overlays = append(overlays, renderSecretDialog(t, p, secretAct, func() { setSecretAct(nil) }, reload))
	}

	if len(overlays) == 0 {
		return wb
	}
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, append([]element.Node{wb}, overlays...)...)
})
