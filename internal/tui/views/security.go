package views

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	egressv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/egress/v1"
	securityguidancev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	securityv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/security/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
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

const (
	secEgressService = "key-proxy"
	secEgressUnit    = "proxy"
	secDeniedKey     = "approvals.deny"
	secRulesOffKey   = "security_guidance.rules_off"
)

type secData struct {
	Rev           uint64
	Loaded        bool
	AuditBusy     bool
	Approvals     *approvalsv1.ListResponse
	ApprovalsErr  string
	Session       *approvalsv1.ListResponse
	Denied        []string
	DeniedErr     string
	Suggest       *approvalsv1.SuggestResponse
	TestResult    *approvalsv1.TestResponse
	Audit         *securityv1.Report
	AuditErr      string
	Guidance      *securityguidancev1.StatusResponse
	Egress        *egressv1.StatusResponse
	EgressErr     string
	EgressUnit    *runnerv1.Unit
	EgressBusy    bool
	EgressLines   []*egressv1.TurnLine
	EgressTurnErr string
	EgressTurnOk  string
	Vault         *vaultv1.ListResponse
	VaultErr      string
	Secrets       *secretsv1.SourcesResponse
	SecretsErr    string
	Backends      []*terminalv1.Backend
}

// SecurityViewProps configures Approvals, Security Audit, Vault, Secret Sources & Key Isolation.
type SecurityViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	Argument   string
	Target     string
	NavSeq     uint64
	Embedded   bool
	InlineFlow bool
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

func secErrBanner(t style.Theme, id, msg string, onRetry func()) element.Node {
	if msg == "" {
		return nil
	}
	return kit.TintPanel(t, style.Danger, 2, 0,
		component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, JustifyContent: style.SpaceBetween},
			component.Text(msg, style.Style{FG: t.Danger, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.SecondaryBtn(id, "Retry", style.ToneAuto, onRetry),
		),
	)
}

// SecurityView renders approvals + allowlist/tester, security audit + guidance, vault, secret sources, and egress proxy.
var SecurityView = component.New(func(c *state.Ctx, p SecurityViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sessSnap := state.Use(c, p.Runtime.SessionStore)
	storeRef := state.UseRef(c, state.NewStore(secData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	seqRef := state.UseRef(c, &atomic.Uint64{})
	reloadCancelRef := state.UseRef(c, context.CancelFunc(nil))
	egressSeqRef := state.UseRef(c, &atomic.Uint64{})
	egressCancelRef := state.UseRef(c, context.CancelFunc(nil))
	prevProfileRef := state.UseRef(c, shellSnap.Profile)
	data := state.Use(c, storeRef.Current)

	resolveSec := func(sec string) string {
		switch sec {
		case "safety", "all_secrets", "egress", "vault", "secrets":
			return sec
		case "security", "audit", "guidance":
			return "security"
		default:
			return "approvals"
		}
	}
	initSec := resolveSec(p.InitialSec)
	section, setSection := state.UseState(c, initSec)

	// Approvals inputs & dialogs
	allowInput, setAllowInput := state.UseState(c, "")
	denyInput, setDenyInput := state.UseState(c, "")
	testCmdInput, setTestCmdInput := state.UseState(c, "")
	testBackendInput, setTestBackendInput := state.UseState(c, "")
	sugDaysInput, setSugDaysInput := state.UseState(c, "")
	sugMinInput, setSugMinInput := state.UseState(c, "")
	editPattern, setEditPattern := state.UseState(c, "")
	editDenyPattern, setEditDenyPattern := state.UseState(c, "")
	showKinds, setShowKinds := state.UseState(c, false)

	// Audit options & visibility
	auditOffline, setAuditOffline := state.UseState(c, false)
	auditFailOn, setAuditFailOn := state.UseState(c, "critical")
	auditSkip, setAuditSkip := state.UseState(c, "")
	showAuditChecks, setShowAuditChecks := state.UseState(c, false)
	showGuidanceRules, setShowGuidanceRules := state.UseState(c, p.InitialSec == "guidance" || p.Target == "guidance")

	// Vault state & dialogs
	vaultFilter, setVaultFilter := state.UseState(c, "")
	unlockOpen, setUnlockOpen := state.UseState(c, false)
	unlockTarget, setUnlockTarget := state.UseState(c, "")
	unlockTitle, setUnlockTitle := state.UseState(c, "")
	unlockPass, setUnlockPass := state.UseState(c, "")
	unlockBusy, setUnlockBusy := state.UseState(c, false)
	unlockErr, setUnlockErr := state.UseState(c, "")
	removeVaultItem, setRemoveVaultItem := state.UseState[*vaultv1.Item](c, nil)
	addVaultOpen, setAddVaultOpen := state.UseState(c, false)
	openVaultItem, setOpenVaultItem := state.UseState(c, "")
	moveVaultKey, setMoveVaultKey := state.UseState(c, "")

	// Secrets dialog
	secretAct, setSecretAct := state.UseState[*secretAction](c, nil)

	// Egress setup dialog
	egressSetupOpen, setEgressSetupOpen := state.UseState(c, false)
	egressSetupAgain, setEgressSetupAgain := state.UseState(c, false)
	egressSetupSrc, setEgressSetupSrc := state.UseState(c, "")
	egressSetupPort, setEgressSetupPort := state.UseState(c, "")
	egressSetupStopped, setEgressSetupStopped := state.UseState(c, false)
	egressSetupErr, setEgressSetupErr := state.UseState(c, "")

	// Shared confirmation modal
	confirmAct, setConfirmAct := state.UseState[*secConfirmAction](c, nil)

	updateData := func(fn func(*secData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	notice := func(msg string) {
		if msg = strings.TrimSpace(msg); msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	reload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *secData) { d.Loaded = true })
			return
		}
		seq := seqRef.Current.Add(1)
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		muRef.Current.Lock()
		prev := reloadCancelRef.Current
		reloadCancelRef.Current = cancel
		muRef.Current.Unlock()
		if prev != nil {
			prev()
		}
		sid := p.Runtime.ActiveSessionID()
		prof := shellSnap.Profile

		go func() {
			defer cancel()
			var wg sync.WaitGroup
			var ap, sess *approvalsv1.ListResponse
			var apErr string
			var denied []string
			var deniedErr string
			var deniedOK bool
			var audit *securityv1.Report
			var auditErr string
			var auditOK bool
			var egress *egressv1.StatusResponse
			var egressErr string
			var egressUnit *runnerv1.Unit
			var vault *vaultv1.ListResponse
			var vaultErr string
			var secrets *secretsv1.SourcesResponse
			var secretsErr string
			var backends []*terminalv1.Backend

			if svcs.Approvals != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, err := svcs.Approvals.List(bg, &approvalsv1.ListRequest{})
					if err != nil {
						apErr = rt.DescribeError(err).Message
						return
					}
					ap = resp
				}()
				if sid != "" {
					wg.Add(1)
					go func() {
						defer wg.Done()
						if resp, err := svcs.Approvals.List(bg, &approvalsv1.ListRequest{Session: sid}); err == nil {
							sess = resp
						}
					}()
				}
			}
			if svcs.Config != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: secDeniedKey})
					if err != nil {
						deniedErr = rt.DescribeError(err).Message
						return
					}
					deniedOK = true
					denied = icebath.ValueList(resp.GetSetting().GetValue())
				}()
			}
			if svcs.Security != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					rep, err := svcs.Security.Report(bg, &securityv1.ReportRequest{FailOn: auditFailOn})
					if err != nil {
						auditErr = rt.DescribeError(err).Message
						return
					}
					auditOK = true
					audit = rep.GetReport()
				}()
			}
			if svcs.Egress != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, err := svcs.Egress.Status(bg, &egressv1.StatusRequest{})
					if err != nil {
						egressErr = rt.DescribeError(err).Message
						return
					}
					egress = resp
				}()
			}
			if svcs.Runner != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, err := svcs.Runner.Services(bg, &runnerv1.ServicesRequest{})
					if err != nil || resp == nil {
						return
					}
					for _, svc := range resp.GetServices() {
						if svc.GetName() != secEgressService {
							continue
						}
						for _, u := range svc.GetUnits() {
							if u.GetName() == secEgressUnit && (u.GetProfile() == "" || u.GetProfile() == prof) {
								egressUnit = u
								break
							}
						}
					}
				}()
			}
			if svcs.Vault != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, err := svcs.Vault.List(bg, &vaultv1.ListRequest{})
					if err != nil {
						vaultErr = rt.DescribeError(err).Message
						return
					}
					vault = resp
				}()
			}
			if svcs.Secrets != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, err := svcs.Secrets.Sources(bg, &secretsv1.SourcesRequest{})
					if err != nil {
						secretsErr = rt.DescribeError(err).Message
						return
					}
					secrets = resp
				}()
			}
			if svcs.Backend != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if resp, err := svcs.Backend.Backends(bg, &terminalv1.BackendsRequest{Folder: p.Runtime.CWD()}); err == nil {
						backends = resp.GetBackends()
					}
				}()
			}
			wg.Wait()
			if seqRef.Current.Load() != seq || bg.Err() != nil {
				return
			}
			updateData(func(d *secData) {
				d.Loaded = true
				if apErr != "" {
					d.ApprovalsErr = apErr
				} else {
					d.ApprovalsErr = ""
					d.Approvals = ap
				}
				if sid == "" {
					d.Session = nil
				} else if sess != nil {
					d.Session = sess
				}
				if deniedErr != "" {
					d.DeniedErr = deniedErr
				} else if deniedOK {
					d.DeniedErr = ""
					d.Denied = denied
				}
				if auditErr != "" {
					d.AuditErr = auditErr
				} else if auditOK {
					d.AuditErr = ""
					d.Audit = audit
				}
				if egressErr != "" {
					d.EgressErr = egressErr
				} else {
					d.EgressErr = ""
					d.Egress = egress
				}
				d.EgressUnit = egressUnit
				if vaultErr != "" {
					d.VaultErr = vaultErr
				} else {
					d.VaultErr = ""
					d.Vault = vault
				}
				if secretsErr != "" {
					d.SecretsErr = secretsErr
				} else {
					d.SecretsErr = ""
					d.Secrets = secrets
				}
				if len(backends) > 0 {
					d.Backends = backends
				}
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		if prevProfileRef.Current != shellSnap.Profile {
			prevProfileRef.Current = shellSnap.Profile
			updateData(func(d *secData) {
				*d = secData{Rev: d.Rev}
			})
			setUnlockOpen(false)
			setUnlockPass("")
			setUnlockErr("")
			setUnlockBusy(false)
			setRemoveVaultItem(nil)
			setAddVaultOpen(false)
			setOpenVaultItem("")
			setMoveVaultKey("")
			setSecretAct(nil)
			setEgressSetupOpen(false)
			setEgressSetupErr("")
			setConfirmAct(nil)
			setEditPattern("")
			setEditDenyPattern("")
		}
		reload()
		return func() {
			seqRef.Current.Add(1)
			muRef.Current.Lock()
			cancel := reloadCancelRef.Current
			reloadCancelRef.Current = nil
			muRef.Current.Unlock()
			if cancel != nil {
				cancel()
			}
		}
	}, state.On(p.Runtime, shellSnap.Profile, sessSnap.SessionID))

	wantGuidance := section == "security" || section == "safety"
	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		var stopGuidance func()
		if cli != nil && wantGuidance {
			gf := cli.FollowSecurityGuidance(p.Runtime.Ctx(), &securityguidancev1.StatusRequest{}, func(resp *securityguidancev1.StatusResponse) {
				updateData(func(d *secData) { d.Guidance = resp })
			}, icebath.FollowOptions{})
			stopGuidance = gf.Stop
		}
		return func() {
			if stopGuidance != nil {
				stopGuidance()
			}
			egressSeqRef.Current.Add(1)
			muRef.Current.Lock()
			cancel := egressCancelRef.Current
			egressCancelRef.Current = nil
			muRef.Current.Unlock()
			if cancel != nil {
				cancel()
			}
		}
	}, state.On(p.Runtime, shellSnap.Profile, wantGuidance))

	state.UseEffect(c, func() state.Cleanup {
		setSection(resolveSec(p.InitialSec))
		if p.InitialSec == "guidance" || p.Target == "guidance" {
			setShowGuidanceRules(true)
		}
		return nil
	}, state.On(p.InitialSec, p.Target, p.NavSeq))

	svcs := p.Runtime.Services()

	// Shared list-setting updater (reads fresh value before writing so concurrent edits are preserved).
	updateConfigListThen := func(key string, consented bool, edit func([]string) []string, okFallback string, after func()) {
		cli := p.Runtime.Client()
		if svcs == nil || svcs.Config == nil || cli == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			curResp, err := svcs.Config.Get(bg, &configv1.GetRequest{Key: key})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			cur := icebath.ValueList(curResp.GetSetting().GetValue())
			next := edit(slices.Clone(cur))
			saved, err := cli.SaveSettings(bg, icebath.SettingsSave{
				Values:    []icebath.SettingValue{{Key: key, Value: next}},
				Consented: consented,
			})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			if saved != nil && strings.TrimSpace(saved.Note) != "" {
				notice(saved.Note)
			} else if okFallback != "" {
				notice(okFallback)
			}
			reload()
			if after != nil {
				after()
			}
		}()
	}
	updateConfigList := func(key string, consented bool, edit func([]string) []string, okFallback string) {
		updateConfigListThen(key, consented, edit, okFallback, nil)
	}

	// EgressService.Turn stream runner (P0-1: consumes full TurnEvent stream with live step updates).
	runEgressTurn := func(req *egressv1.TurnRequest) {
		if svcs == nil || svcs.Egress == nil {
			return
		}
		seq := egressSeqRef.Current.Add(1)
		timeout := 30 * time.Second
		if req.GetOn() {
			timeout = 5 * time.Minute
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), timeout)
		muRef.Current.Lock()
		prev := egressCancelRef.Current
		egressCancelRef.Current = cancel
		muRef.Current.Unlock()
		if prev != nil {
			prev()
		}
		updateData(func(d *secData) {
			d.EgressBusy = true
			d.EgressLines = nil
			d.EgressTurnErr = ""
			d.EgressTurnOk = ""
		})
		go func() {
			defer cancel()
			stream, err := svcs.Egress.Turn(bg, req)
			if err != nil {
				if egressSeqRef.Current.Load() != seq {
					return
				}
				msg := rt.DescribeError(err).Message
				updateData(func(d *secData) {
					d.EgressBusy = false
					d.EgressTurnErr = msg
				})
				notice(msg)
				return
			}
			defer stream.Close()
			var doneEv *egressv1.TurnDone
			var streamErr error
			for {
				ev, rerr := stream.Receive()
				if rerr != nil {
					if !errors.Is(rerr, io.EOF) {
						streamErr = rerr
					}
					break
				}
				if egressSeqRef.Current.Load() != seq {
					return
				}
				if line := ev.GetLine(); line != nil {
					updateData(func(d *secData) {
						d.EgressLines = append(slices.Clone(d.EgressLines), line)
					})
				}
				if dEv := ev.GetDone(); dEv != nil {
					doneEv = dEv
				}
			}
			if egressSeqRef.Current.Load() != seq {
				return
			}
			if bg.Err() == context.Canceled {
				updateData(func(d *secData) {
					d.EgressBusy = false
					d.EgressTurnErr = "Canceled."
				})
				return
			}
			if streamErr != nil {
				msg := rt.DescribeError(streamErr).Message
				updateData(func(d *secData) {
					d.EgressBusy = false
					d.EgressTurnErr = msg
				})
				notice(msg)
				reload()
				return
			}
			if doneEv != nil && !doneEv.GetOk() {
				msg := strings.TrimSpace(doneEv.GetNote())
				if msg == "" {
					msg = "Egress proxy update failed."
				}
				updateData(func(d *secData) {
					d.EgressBusy = false
					d.EgressTurnErr = msg
				})
				notice(msg)
				reload()
				return
			}
			okMsg := ""
			if doneEv != nil {
				okMsg = strings.TrimSpace(doneEv.GetNote())
			}
			if okMsg == "" {
				if req.GetOn() {
					okMsg = "Egress key proxy enabled."
				} else {
					okMsg = "Egress key proxy disabled."
				}
			}
			updateData(func(d *secData) {
				d.EgressBusy = false
				d.EgressTurnOk = okMsg
			})
			notice(okMsg)
			reload()
		}()
	}

	openUnlock := func(canonicalName, displayTitle string) {
		setUnlockTarget(canonicalName)
		if displayTitle == "" {
			displayTitle = canonicalName
		}
		setUnlockTitle(displayTitle)
		setUnlockPass("")
		setUnlockErr("")
		setUnlockBusy(false)
		setUnlockOpen(true)
	}

	closeUnlock := func() {
		if unlockBusy {
			return
		}
		setUnlockPass("")
		setUnlockErr("")
		setUnlockOpen(false)
	}

	lockVault := func(canonicalName string) {
		if svcs == nil || svcs.Vault == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Vault.Lock(bg, &vaultv1.LockRequest{Name: canonicalName})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			msg := strings.TrimSpace(resp.GetNote())
			if msg == "" {
				msg = "Vault locked."
			}
			notice(msg)
			reload()
		}()
	}

	var rows []element.Node

	appendAudit := func(compact bool) []element.Node {
		runAudit := func() {
			if svcs == nil || svcs.Security == nil || data.AuditBusy {
				return
			}
			var skips []string
			for _, part := range strings.Split(auditSkip, ",") {
				if s := strings.TrimSpace(part); s != "" {
					skips = append(skips, s)
				}
			}
			updateData(func(d *secData) {
				d.AuditBusy = true
				d.AuditErr = ""
			})
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
				defer cancel()
				resp, err := svcs.Security.Audit(bg, &securityv1.AuditRequest{
					Offline: auditOffline,
					FailOn:  auditFailOn,
					Skip:    skips,
				})
				updateData(func(d *secData) {
					d.AuditBusy = false
					if err != nil {
						d.AuditErr = rt.DescribeError(err).Message
					} else if resp != nil {
						d.Audit = resp.GetReport()
					}
				})
				if err != nil {
					notice(rt.DescribeError(err).Message)
				}
			}()
		}

		applyRepair := func(ids []string) {
			if svcs == nil || svcs.Security == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 25*time.Second)
				defer cancel()
				resp, err := svcs.Security.Repair(bg, &securityv1.RepairRequest{Ids: ids, FailOn: auditFailOn})
				if err != nil {
					notice(rt.DescribeError(err).Message)
					return
				}
				if rep := resp.GetReport(); rep != nil {
					updateData(func(d *secData) { d.Audit = rep; d.AuditErr = "" })
				} else {
					reload()
				}
				var okCount int
				var failed []string
				var lastSaid string
				for _, r := range resp.GetRepaired() {
					if f := strings.TrimSpace(r.GetFailure()); f != "" {
						failed = append(failed, r.GetTitle()+": "+f)
					} else {
						okCount++
						lastSaid = strings.TrimSpace(r.GetSaid())
					}
				}
				switch {
				case len(failed) > 0 && okCount > 0:
					notice(fmt.Sprintf("Repaired %s; %s failed: %s", kit.Plural(okCount, "finding", "findings"), kit.Plural(len(failed), "repair", "repairs"), strings.Join(failed, "; ")))
				case len(failed) > 0:
					notice("Repair failed: " + strings.Join(failed, "; "))
				case okCount == 1 && lastSaid != "":
					notice(lastSaid)
				case okCount > 0:
					notice("Repaired " + kit.Plural(okCount, "finding", "findings") + ".")
				default:
					notice("No repairs applied.")
				}
			}()
		}

		applyDismiss := func(fid string, restore bool) {
			if svcs == nil || svcs.Security == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				resp, err := svcs.Security.Dismiss(bg, &securityv1.DismissRequest{Ids: []string{fid}, Restore: restore, FailOn: auditFailOn})
				if err != nil {
					notice(rt.DescribeError(err).Message)
					return
				}
				if rep := resp.GetReport(); rep != nil {
					updateData(func(d *secData) { d.Audit = rep; d.AuditErr = "" })
				} else {
					reload()
				}
				if restore {
					notice("Finding restored.")
				} else {
					notice("Finding dismissed.")
				}
			}()
		}

		var repairableFindings []*securityv1.Finding
		if data.Audit != nil {
			for _, f := range data.Audit.GetFindings() {
				if f.GetRepairs() != "" && !f.GetDismissed() {
					repairableFindings = append(repairableFindings, f)
				}
			}
		}

		var headActs []element.Node
		if data.AuditBusy {
			headActs = append(headActs, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
		}
		if len(repairableFindings) > 0 && svcs != nil && svcs.Security != nil && !data.AuditBusy {
			nRep := len(repairableFindings)
			var summaries []string
			for _, rf := range repairableFindings {
				summaries = append(summaries, rf.GetTitle()+": "+rf.GetRepairs())
			}
			headActs = append(headActs, kit.SecondaryBtn("sec-repair-all", fmt.Sprintf("Repair all (%d)", nRep), style.Warning, func() {
				setConfirmAct(&secConfirmAction{
					ID:      "sec-repair-all-confirm",
					Title:   fmt.Sprintf("Repair %s?", kit.Plural(nRep, "finding", "findings")),
					Message: "Runs automatic repairs on every open repairable finding and re-runs the audit.",
					Detail:  strings.Join(summaries, "\n"),
					Label:   "Repair all",
					Tone:    style.Primary,
					Run:     func() { applyRepair(nil) },
				})
			}))
		}
		headActs = append(headActs, kit.PrimaryBtn("sec-run-audit", "Run audit", style.Primary, runAudit))
		if !compact {
			rows = append(rows, kit.SectionHead(t, "Security audit", "Check permissions, exposed secrets, and profile security", headActs...))
		}

		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading security report..."))
		} else {
			if errBanner := secErrBanner(t, "sec-audit-retry", data.AuditErr, reload); errBanner != nil {
				rows = append(rows, errBanner)
			}

			// Security guidance summary + overrides + rules table
			if data.Guidance != nil {
				gDot := t.FGDisabled
				gMeta := "Off"
				gDesc := ""
				if data.Guidance.GetEnabled() {
					gDot = t.Success
					modeLbl := "Warn"
					gDesc = "Warns before risky file writes"
					switch strings.ToLower(strings.TrimSpace(data.Guidance.GetMode())) {
					case "block", "enforce":
						modeLbl = "Block"
						gDesc = "Blocks risky file writes"
					}
					gMeta = modeLbl
					if n := data.Guidance.GetActive(); n > 0 {
						gMeta += " · " + kit.Plural(int(n), "rule", "rules")
					}
					if data.Guidance.GetRepeat() {
						gMeta += " · repeat warnings"
					}
				}
				var gRight []element.Node
				rules := data.Guidance.GetRules()
				if len(rules) > 0 {
					toggleLbl := "Rules"
					if showGuidanceRules {
						toggleLbl = "Hide rules"
					}
					gRight = append(gRight, kit.SecondaryBtn("sec-guidance-rules", toggleLbl, style.ToneAuto, func() {
						setShowGuidanceRules(!showGuidanceRules)
					}))
				}
				if p.OnNavigate != nil {
					gRight = append(gRight, kit.SecondaryBtn("sec-guidance-cfg", "Configure", style.ToneAuto, func() {
						p.OnNavigate(nav.SettingsRoute(nav.SettingsSecurity, "audit", "security_guidance", ""))
					}))
				}
				gCardRows := []element.Node{
					kit.DotListRow(t, gDot, "Security guidance", gMeta, gDesc, gRight...),
				}
				for _, ov := range data.Guidance.GetOverrides() {
					if strings.TrimSpace(ov) != "" {
						gCardRows = append(gCardRows, kit.StatusRow(t.Warning, t.FGSecondary, ov))
					}
				}
				if showGuidanceRules {
					for _, r := range rules {
						rule := r
						rName := rule.GetName()
						rDot := t.FGDisabled
						if rule.GetBroken() != "" || rule.GetRefused() > 0 {
							rDot = t.Danger
						} else if rule.GetWarned() > 0 {
							rDot = t.Warning
						} else if rule.GetActive() {
							rDot = t.Success
						}
						rMeta := strings.TrimSpace(rule.GetState())
						if !rule.GetOn() {
							rMeta = "off"
						}
						rDesc := strings.TrimSpace(rule.GetAbout())
						if tally := strings.TrimSpace(rule.GetTally()); tally != "" {
							rDesc = strings.TrimSpace(rDesc + " · " + tally)
						}
						if broken := strings.TrimSpace(rule.GetBroken()); broken != "" {
							rDesc = strings.TrimSpace(rDesc + " · " + broken)
						}
						var rRight []element.Node
						if svcs != nil && svcs.Config != nil {
							rRight = append(rRight, component.Switch(component.ToggleProps{
								Field: component.Field[bool]{
									Props: component.Props{ID: "sec-rule-" + rName},
									Value: state.Bind(rule.GetOn(), func(turnOn bool) {
										applyRule := func(consented bool) {
											updateConfigList(secRulesOffKey, consented, func(cur []string) []string {
												cur = slices.DeleteFunc(cur, func(x string) bool { return x == rName })
												if !turnOn {
													cur = append(cur, rName)
												}
												return cur
											}, "")
										}
										if !turnOn {
											setConfirmAct(&secConfirmAction{
												ID:      "sec-rule-off-" + rName,
												Title:   "Disable \"" + rule.GetTitle() + "\"?",
												Message: "Security guidance will stop checking for this pattern in this profile.",
												Detail:  rule.GetAbout(),
												Label:   "Disable rule",
												Tone:    style.Danger,
												Run:     func() { applyRule(true) },
											})
											return
										}
										applyRule(false)
									}),
								},
							}))
						}
						gCardRows = append(gCardRows, kit.DotListRow(t, rDot, rule.GetTitle(), rMeta, rDesc, rRight...))
					}
				}
				rows = append(rows, kit.GroupCard(t, "", "", nil, gCardRows...))
			}

			if svcs != nil && svcs.SecurityGuidance != nil {
				rows = append(rows, guidanceScanCard(guidanceScanProps{Runtime: p.Runtime, OnNotice: p.OnNotice}))
			}

			// Audit options bar (Offline, Fail on, Skip)
			if svcs != nil && svcs.Security != nil {
				failOpts := []component.Choice[string]{
					{Item: component.Item{Label: "Critical"}, Value: "critical"},
					{Item: component.Item{Label: "High"}, Value: "high"},
					{Item: component.Item{Label: "Medium"}, Value: "medium"},
					{Item: component.Item{Label: "Low"}, Value: "low"},
				}
				rows = append(rows, kit.GroupCard(t, "Audit options", "", nil,
					kit.SettingRow(t, "Offline audit", "", "Skip checks that make network requests.",
						component.Switch(component.ToggleProps{Field: component.Field[bool]{
							Props: component.Props{ID: "sec-audit-offline"},
							Value: state.Bind(auditOffline, setAuditOffline),
						}}), false),
					kit.SettingRow(t, "Fail threshold", "", "Lowest severity that marks the audit as failed.",
						kit.MarkTall(component.Select(component.SelectProps[string]{
							Field:   component.Field[string]{Props: component.Props{ID: "sec-audit-failon", Width: style.Cells(18)}, Value: state.Bind(auditFailOn, setAuditFailOn)},
							Choices: component.Choices[string]{Options: failOpts},
						})), false),
					kit.SettingRow(t, "Skip checks", "", "Comma-separated check names to skip on the next audit.",
						kit.MarkTall(kit.AutoTextArea(kit.AutoTextAreaProps{
							ID:          "sec-audit-skip",
							Value:       state.Bind(auditSkip, setAuditSkip),
							Placeholder: "e.g. packages.updates",
							MinRows:     1,
							MaxRows:     3,
							Width:       style.Cells(32),
						})), false),
				))
			}

			if data.Audit == nil {
				if data.AuditErr == "" {
					rows = append(rows, kit.GroupCard(t, "Audit findings", "", nil,
						component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
							component.Text("No audit run yet", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
							component.Text("Checks permissions, exposed secrets, and profile security.", style.Style{FG: t.FGSecondary, MaxWidth: style.Cells(64), TextWrap: style.WrapWord}),
						),
					))
				}
			} else {
				var reportMeta []string
				if data.Audit.GetAt() != nil {
					reportMeta = append(reportMeta, "Ran "+data.Audit.GetAt().AsTime().Local().Format("Jan 2 15:04"))
				}
				if data.Audit.GetFailed() {
					reportMeta = append(reportMeta, "failed")
				} else {
					reportMeta = append(reportMeta, "passed")
				}
				checks := data.Audit.GetChecks()
				var checksAct element.Node
				if len(checks) > 0 {
					cLbl := fmt.Sprintf("Checks (%d)", len(checks))
					if showAuditChecks {
						cLbl = "Hide checks"
					}
					checksAct = kit.SecondaryBtn("sec-audit-checks-toggle", cLbl, style.ToneAuto, func() {
						setShowAuditChecks(!showAuditChecks)
					})
				}

				if len(data.Audit.GetFindings()) == 0 {
					statusDot := t.Success
					statusTxt := "No security findings."
					if data.Audit.GetFailed() {
						statusDot = t.Danger
						statusTxt = "Audit failed."
					}
					rows = append(rows, kit.GroupCard(t, "Findings", strings.Join(reportMeta, " · "), checksAct,
						kit.StatusRow(statusDot, statusDot, statusTxt),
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
						var metaParts []string
						if finding.GetCheckTitle() != "" {
							metaParts = append(metaParts, finding.GetCheckTitle())
						}
						if sev := strings.ToLower(strings.TrimSpace(finding.GetSeverity())); sev != "" {
							metaParts = append(metaParts, sev)
						}
						if finding.GetGlobal() {
							metaParts = append(metaParts, "all profiles")
						}
						if finding.GetDismissed() {
							metaParts = append(metaParts, "dismissed")
						}
						var right []element.Node
						if finding.GetSetting() != "" && p.OnNavigate != nil {
							setKey := finding.GetSetting()
							right = append(right, kit.SecondaryBtn("sec-set-"+finding.GetId(), "Setting", style.ToneAuto, func() {
								p.OnNavigate(nav.ResolveConfigRoute(setKey, ""))
							}))
						}
						if finding.GetRepairs() != "" && !finding.GetDismissed() && svcs != nil && svcs.Security != nil {
							fid := finding.GetId()
							ftitle := finding.GetTitle()
							frep := finding.GetRepairs()
							right = append(right, kit.SecondaryBtn("sec-fix-"+fid, "Repair", style.Primary, func() {
								setConfirmAct(&secConfirmAction{
									ID:      "sec-fix-confirm-" + fid,
									Title:   "Repair \"" + ftitle + "\"?",
									Message: frep,
									Label:   "Repair",
									Tone:    style.Primary,
									Run:     func() { applyRepair([]string{fid}) },
								})
							}))
						}
						if svcs != nil && svcs.Security != nil {
							fid := finding.GetId()
							ftitle := finding.GetTitle()
							isDis := finding.GetDismissed()
							isGlobal := finding.GetGlobal()
							lbl := "Dismiss"
							if isDis {
								lbl = "Restore"
							}
							right = append(right, kit.PlainBtn("sec-dis-"+fid, lbl, t.FGSecondary, false, func() {
								if isDis {
									applyDismiss(fid, true)
									return
								}
								msg := "Dismissed findings stop counting against the security audit."
								if isGlobal {
									msg = "This finding applies to all profiles. Dismissing it hides it across every profile."
								}
								setConfirmAct(&secConfirmAction{
									ID:      "sec-dis-confirm-" + fid,
									Title:   "Dismiss \"" + ftitle + "\"?",
									Message: msg,
									Label:   "Dismiss",
									Tone:    style.Danger,
									Run:     func() { applyDismiss(fid, false) },
								})
							}))
						}
						var descParts []string
						if ab := strings.TrimSpace(finding.GetAbout()); ab != "" {
							descParts = append(descParts, ab)
						}
						if fx := strings.TrimSpace(finding.GetFix()); fx != "" {
							descParts = append(descParts, "Fix: "+fx)
						}
						if rep := strings.TrimSpace(finding.GetRepairs()); rep != "" {
							descParts = append(descParts, "Auto-repair: "+rep)
						}
						if sl := strings.TrimSpace(finding.GetSlash()); sl != "" {
							descParts = append(descParts, "Command: "+sl)
						}
						findingRows = append(findingRows, kit.DotListRow(t, dot, finding.GetTitle(), strings.Join(metaParts, " · "), strings.Join(descParts, " "), right...))
					}
					sub := kit.Plural(len(findingRows), "finding", "findings")
					if len(reportMeta) > 0 {
						sub += " · " + strings.Join(reportMeta, " · ")
					}
					if card := kit.GroupCard(t, "Findings", sub, checksAct, findingRows...); card != nil {
						rows = append(rows, card)
					}
				}

				if showAuditChecks && len(checks) > 0 {
					var chkRows []element.Node
					for _, ch := range checks {
						cDot := t.Success
						var cMeta []string
						cDesc := strings.TrimSpace(ch.GetLooked())
						switch {
						case ch.GetFailure() != "":
							cDot = t.Danger
							cMeta = append(cMeta, "failed")
							cDesc = ch.GetFailure()
						case ch.GetSkipped() != "":
							cDot = t.FGDisabled
							cMeta = append(cMeta, "skipped")
							cDesc = ch.GetSkipped()
						case ch.GetFindings() > 0:
							cDot = t.Warning
							cMeta = append(cMeta, kit.Plural(int(ch.GetFindings()), "finding", "findings"))
						default:
							cMeta = append(cMeta, "ok")
						}
						if ch.GetGlobal() {
							cMeta = append(cMeta, "global")
						}
						if ch.GetOnline() {
							cMeta = append(cMeta, "online")
						}
						chkTitle := ch.GetTitle()
						if chkTitle == "" {
							chkTitle = ch.GetName()
						}
						chkRows = append(chkRows, kit.DotListRow(t, cDot, chkTitle, strings.Join(cMeta, " · "), cDesc))
					}
					if card := kit.GroupCard(t, "Audit checks", kit.Plural(len(chkRows), "check", "checks"), nil, chkRows...); card != nil {
						rows = append(rows, card)
					}
				}
			}
		}
		return headActs
	}

	appendVault := func(compact bool) []element.Node {
		count := 0
		var locked []string
		var sources []*vaultv1.Source
		if data.Vault != nil {
			count = len(data.Vault.GetItems())
			locked = data.Vault.GetLocked()
			sources = data.Vault.GetSources()
		}
		var lockedSources []*vaultv1.Source
		unlockedExternal := 0
		for _, src := range sources {
			if src.GetState() == "on" {
				if src.GetLocked() {
					lockedSources = append(lockedSources, src)
				} else if !src.GetReady() {
					unlockedExternal++
				}
			}
		}
		var vaultActs []element.Node
		if unlockedExternal > 0 && svcs != nil && svcs.Vault != nil {
			vaultActs = append(vaultActs, kit.SecondaryBtn("vault-lock", "Lock", style.ToneAuto, func() {
				lockVault("")
			}))
		}
		if data.Vault != nil && len(data.Vault.GetKinds()) > 0 && svcs != nil && svcs.Vault != nil {
			vaultActs = append(vaultActs, kit.SecondaryBtn("vault-add", "+ Add", style.Primary, func() { setAddVaultOpen(true) }))
		}
		if !compact {
			rows = append(rows, kit.SectionHead(t, "Vault", kit.Plural(count, "item", "items"), vaultActs...))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading vault items..."))
		} else {
			if errBanner := secErrBanner(t, "sec-vault-retry", data.VaultErr, reload); errBanner != nil {
				rows = append(rows, errBanner)
			}
			if len(locked) > 0 {
				var unlockBtn element.Node
				if len(lockedSources) == 1 && svcs != nil && svcs.Vault != nil {
					ls := lockedSources[0]
					unlockBtn = kit.PrimaryBtn("vault-unlock", "Unlock "+ls.GetDisplayName(), style.Primary, func() {
						openUnlock(ls.GetName(), ls.GetDisplayName())
					})
				}
				rows = append(rows, kit.TintBar(t, style.Warning, 2,
					component.Text("Locked password managers: "+strings.Join(locked, ", "), style.Style{FG: t.Warning}),
					unlockBtn,
				))
			}
			if data.Vault != nil && len(data.Vault.GetItems()) > 0 {
				rows = append(rows, component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "vault-search", Width: style.Full},
							Value: state.Bind(vaultFilter, setVaultFilter),
						},
						Placeholder: "Filter vault items...",
					},
					Prefix: "⌕ ",
				}))
				q := strings.ToLower(strings.TrimSpace(vaultFilter))
				var itemRows []element.Node
				for _, it := range data.Vault.GetItems() {
					item := it
					if q != "" && !strings.Contains(strings.ToLower(item.GetLabel()+" "+item.GetHandle()+" "+item.GetKind()+" "+item.GetSource()+" "+item.GetOrigin()+" "+item.GetIdentifier()), q) {
						continue
					}
					meta := secVaultItemMeta(item)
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
				if len(itemRows) == 0 {
					rows = append(rows, kit.EmptyState(t, "No vault items match \""+vaultFilter+"\"", "Clear the filter to see all saved items.", nil))
				} else {
					var vRight element.Node
					if compact && len(vaultActs) > 0 {
						vRight = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, vaultActs...)
					}
					if card := kit.GroupCard(t, "Vault", kit.Plural(len(itemRows), "item", "items"), vRight, itemRows...); card != nil {
						rows = append(rows, card)
					}
				}
			} else if data.VaultErr == "" {
				if compact {
					var vRight element.Node
					if len(vaultActs) > 0 {
						vRight = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, vaultActs...)
					}
					rows = append(rows, kit.GroupCard(t, "Vault", "Empty", vRight,
						component.Text("Saved logins, cards, and addresses appear here.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
					))
				} else {
					rows = append(rows, kit.EmptyState(t, "Vault is empty", "Saved logins, cards, and addresses appear here.", nil))
				}
			}
			if data.Vault != nil {
				if card := renderVaultSources(t, p, sources, openUnlock, lockVault, reload); card != nil {
					rows = append(rows, card)
				}
				if card := renderVaultKey(t, data.Vault.GetKey(), setMoveVaultKey); card != nil {
					rows = append(rows, card)
				}
			}
		}
		return vaultActs
	}

	appendSecrets := func(compact bool) {
		reloadBtn := kit.SecondaryBtn("secsrc-reload", "Reload", style.ToneAuto, func() {
			if svcs == nil || svcs.Secrets == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				resp, err := svcs.Secrets.Reload(bg, &secretsv1.ReloadRequest{})
				if err != nil {
					notice(rt.DescribeError(err).Message)
					return
				}
				updateData(func(d *secData) {
					d.Secrets = resp
					d.SecretsErr = ""
				})
				notice("Reloaded secret sources.")
			}()
		})
		if !compact {
			rows = append(rows, kit.SectionHead(t, "Secret sources", "External secret managers loaded into profile environment variables", reloadBtn))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Loading secret sources..."))
		} else {
			if errBanner := secErrBanner(t, "sec-secrets-retry", data.SecretsErr, reload); errBanner != nil {
				rows = append(rows, errBanner)
			}
			if data.Secrets != nil && len(data.Secrets.GetConflicts()) > 0 {
				var confNodes []element.Node
				confNodes = append(confNodes, component.Text("Variable conflicts", style.Style{FG: t.Warning, Attrs: style.Bold}))
				for _, cLine := range data.Secrets.GetConflicts() {
					confNodes = append(confNodes, component.Text(cLine, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
					component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, confNodes...),
				))
			}
			if data.Secrets == nil || len(data.Secrets.GetSources()) == 0 {
				if data.SecretsErr == "" {
					if compact {
						rows = append(rows, kit.GroupCard(t, "Secret sources", "None detected", reloadBtn,
							component.Text("1Password, Bitwarden, and other installed secret managers appear here.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
						))
					} else {
						rows = append(rows, kit.EmptyState(t, "No external secret sources", "1Password, Bitwarden, and other installed sources appear here.", nil))
					}
				}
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
						right = append(right, kit.SecondaryBtn("secsrc-chk-"+sname, "Test", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
								defer cancel()
								resp, err := svcs.Secrets.Check(bg, &secretsv1.CheckRequest{Name: sname})
								if err != nil {
									notice(rt.DescribeError(err).Message)
									return
								}
								switch {
								case resp.GetPassed():
									parts := []string{slabel + " connected"}
									if resp.GetIdentity() != "" {
										parts[0] += " as " + resp.GetIdentity()
									}
									if resp.GetNote() != "" {
										parts = append(parts, resp.GetNote())
									}
									parts = append(parts, resp.GetWarnings()...)
									if resp.GetRemedy() != "" {
										parts = append(parts, resp.GetRemedy())
									}
									notice(strings.Join(parts, ". "))
								case resp.GetSkipped() != "":
									msg := resp.GetSkipped()
									if resp.GetRemedy() != "" {
										msg += " " + resp.GetRemedy()
									}
									notice(msg)
								case resp.GetRefusal() != nil:
									notice(secretRefusal(resp.GetRefusal(), resp.GetRemedy()))
								case resp.GetRemedy() != "":
									notice(resp.GetRemedy())
								default:
									notice(slabel + " check failed.")
								}
							}()
						}))
						right = append(right, secretSourceMenu(p, src, data.Secrets.GetSources(), setSecretAct, reload))
						right = append(right, component.Switch(component.ToggleProps{
							Field: component.Field[bool]{
								Props: component.Props{ID: "secsrc-sw-" + sname, Tooltip: "Enable or disable " + slabel},
								Value: state.Bind(src.GetEnabled(), func(on bool) {
									go func() {
										bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
										defer cancel()
										resp, err := svcs.Secrets.Switch(bg, &secretsv1.SwitchRequest{Name: sname, On: on})
										if err != nil {
											notice(rt.DescribeError(err).Message)
										} else if note := strings.TrimSpace(resp.GetNote()); note != "" {
											notice(note)
										}
										reload()
									}()
								}),
							},
						}))
					}
					var metaParts []string
					switch {
					case src.GetError() != "":
						metaParts = append(metaParts, "Error")
					case src.GetLacks() != "":
						metaParts = append(metaParts, "Needs setup")
					case src.GetTokenEnv() != "" && !src.GetTokenSet() && !src.GetEnabled():
						metaParts = append(metaParts, "Needs setup")
					case src.GetEnabled():
						metaParts = append(metaParts, "Ready")
					default:
						metaParts = append(metaParts, "Off")
					}
					if n := len(src.GetApplied()); n > 0 {
						metaParts = append(metaParts, fmt.Sprintf("%d applied", n))
					} else if n := len(src.GetBindings()); n > 0 {
						metaParts = append(metaParts, kit.Plural(n, "variable", "variables"))
					}
					if n := len(src.GetInvalid()); n > 0 {
						metaParts = append(metaParts, fmt.Sprintf("%d invalid", n))
					}
					desc := secSecretSourceDesc(src)
					srcRows = append(srcRows, kit.DotListRow(t, dot, src.GetLabel(), strings.Join(metaParts, " · "), desc, right...))
					for _, w := range src.GetWarnings() {
						if strings.TrimSpace(w) != "" {
							srcRows = append(srcRows, kit.StatusRow(t.Warning, t.FGSecondary, w))
						}
					}
				}
				cardTitle := ""
				var cardRight element.Node
				if compact {
					cardTitle = "Secret sources"
					cardRight = reloadBtn
				}
				if card := kit.GroupCard(t, cardTitle, "", cardRight, srcRows...); card != nil {
					rows = append(rows, card)
				}
				if svcs != nil && svcs.Secrets != nil {
					rows = append(rows, renderSecretBindings(t, data.Secrets.GetSources(), setSecretAct)...)
				}
			}
		}
	}

	appendEgress := func(compact bool) {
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
		openEgressSetup := func(again bool) {
			setEgressSetupAgain(again)
			setEgressSetupSrc("")
			setEgressSetupPort("")
			setEgressSetupStopped(false)
			setEgressSetupErr("")
			setEgressSetupOpen(true)
		}
		controlEgress := func(verb string) {
			if svcs == nil || svcs.Runner == nil {
				return
			}
			runCtrl := func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
					defer cancel()
					resp, err := svcs.Runner.Control(bg, &runnerv1.ControlRequest{
						Name:    secEgressService,
						Unit:    secEgressUnit,
						Verb:    verb,
						Profile: shellSnap.Profile,
					})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					if ref := strings.TrimSpace(resp.GetRefusal()); ref != "" {
						msg := ref
						if hint := strings.TrimSpace(resp.GetHint()); hint != "" {
							msg += " " + hint
						}
						notice(msg)
					} else if done := strings.TrimSpace(resp.GetDone()); done != "" {
						notice(done)
					}
					reload()
				}()
			}
			if verb == "up" {
				runCtrl()
				return
			}
			title := "Restart the egress proxy?"
			btn := "Restart"
			msg := "Docker sandboxes cannot reach providers while the proxy restarts."
			if verb == "down" {
				title = "Stop the egress proxy?"
				btn = "Stop"
				msg = "Docker sandboxes cannot reach providers until the proxy starts again."
				if data.Egress != nil && data.Egress.GetEnforce() {
					msg += " New sandboxes will refuse to start while it is stopped."
				}
			}
			setConfirmAct(&secConfirmAction{
				ID:      "egress-ctrl-" + verb + "-confirm",
				Title:   title,
				Message: msg,
				Label:   btn,
				Tone:    style.Danger,
				Run:     runCtrl,
			})
		}

		var egHeadActs []element.Node
		if data.EgressBusy {
			egHeadActs = append(egHeadActs, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
		}
		egHeadActs = append(egHeadActs, kit.SecondaryBtn("egress-reload", "Reload rules", style.ToneAuto, func() {
			if svcs == nil || svcs.Egress == nil || data.EgressBusy {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				if _, err := svcs.Egress.Reload(bg, &egressv1.ReloadRequest{}); err != nil {
					notice(rt.DescribeError(err).Message)
					return
				}
				notice("Reloaded proxy rules. Restart the proxy to pick up changed API keys.")
				reload()
			}()
		}))
		if !compact {
			rows = append(rows, kit.SectionHead(t, "Sandbox key isolation", "Hides real API keys from sandboxed code", egHeadActs...))
		}
		if !data.Loaded {
			rows = append(rows, kit.LoadingRow(t, "Checking key isolation..."))
		} else {
			if errBanner := secErrBanner(t, "sec-egress-retry", data.EgressErr, reload); errBanner != nil {
				rows = append(rows, errBanner)
			}
			if data.EgressTurnErr != "" {
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text(data.EgressTurnErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			} else if data.EgressTurnOk != "" {
				rows = append(rows, kit.TintPanel(t, style.Success, 2, 0,
					component.Text(data.EgressTurnOk, style.Style{FG: t.Success, TextWrap: style.WrapWord}),
				))
			}

			var egRight []element.Node
			if svcs != nil && svcs.Egress != nil {
				egRight = append(egRight, component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "egress-toggle", Disabled: data.EgressBusy},
						Value: state.Bind(enabled, func(on bool) {
							if on {
								openEgressSetup(false)
								return
							}
							setConfirmAct(&secConfirmAction{
								ID:      "egress-off-confirm",
								Title:   "Turn sandbox key isolation off?",
								Message: "Docker sandboxes started afterward will receive your real API keys directly.",
								Label:   "Turn off",
								Tone:    style.Danger,
								Run:     func() { runEgressTurn(&egressv1.TurnRequest{On: false}) },
							})
						}),
					},
				}))
			}
			var cardRows []element.Node
			egMeta := "off"
			egDesc := "Keeps real API keys out of Docker sandboxes."
			if data.Egress != nil {
				switch {
				case data.Egress.GetListening():
					egMeta = fmt.Sprintf("listening on :%d", data.Egress.GetPort())
					if data.Egress.GetPid() > 0 {
						egMeta += fmt.Sprintf(" · PID %d", data.Egress.GetPid())
					}
					egDesc = "Swaps stand-in tokens for real API keys at the network boundary."
				case enabled:
					egMeta = "enabled · not listening"
				}
			}
			if data.EgressUnit != nil && strings.TrimSpace(data.EgressUnit.GetSaid()) != "" {
				egMeta = data.EgressUnit.GetSaid()
			}
			cardRows = append(cardRows, kit.DotListRow(t, dot, "Boundary proxy", egMeta, egDesc, egRight...))

			// Proxy lifecycle & setup actions
			var actionBtns []element.Node
			if svcs != nil && svcs.Runner != nil && data.Egress != nil && !data.EgressBusy {
				var verbs []string
				if data.EgressUnit != nil && len(data.EgressUnit.GetVerbs()) > 0 {
					verbs = data.EgressUnit.GetVerbs()
				} else if data.Egress.GetEnabled() {
					if data.Egress.GetListening() || data.Egress.GetPid() > 0 {
						verbs = []string{"restart", "down"}
					} else {
						verbs = []string{"up"}
					}
				}
				for _, v := range verbs {
					verb := v
					switch verb {
					case "up":
						actionBtns = append(actionBtns, kit.SecondaryBtn("egress-ctrl-up", "Start", style.Primary, func() { controlEgress("up") }))
					case "restart":
						actionBtns = append(actionBtns, kit.SecondaryBtn("egress-ctrl-restart", "Restart", style.ToneAuto, func() { controlEgress("restart") }))
					case "down":
						actionBtns = append(actionBtns, kit.SecondaryBtn("egress-ctrl-down", "Stop", style.Danger, func() { controlEgress("down") }))
					}
				}
			}
			if svcs != nil && svcs.Egress != nil && !data.EgressBusy {
				if data.Egress != nil && data.Egress.GetConfig() != "" {
					actionBtns = append(actionBtns, kit.SecondaryBtn("egress-setup-again", "Re-run setup", style.ToneAuto, func() { openEgressSetup(true) }))
				} else if !enabled {
					if compact {
						actionBtns = append(actionBtns, kit.SecondaryBtn("egress-setup-on", "Enable", style.Primary, func() { openEgressSetup(false) }))
					} else {
						actionBtns = append(actionBtns, kit.PrimaryBtn("egress-setup-on", "Enable", style.Primary, func() { openEgressSetup(false) }))
					}
				}
				if data.Egress != nil && strings.TrimSpace(data.Egress.GetRotateWarning()) != "" {
					warn := data.Egress.GetRotateWarning()
					actionBtns = append(actionBtns, kit.SecondaryBtn("egress-rotate", "Rotate tokens", style.Danger, func() {
						setConfirmAct(&secConfirmAction{
							ID:      "egress-rotate-confirm",
							Title:   "Rotate stand-in tokens?",
							Message: warn,
							Label:   "Rotate tokens",
							Tone:    style.Danger,
							Run:     func() { runEgressTurn(&egressv1.TurnRequest{On: true, Again: true, Rotate: true}) },
						})
					}))
				}
			}
			if data.EgressBusy {
				actionBtns = append(actionBtns, kit.SecondaryBtn("egress-turn-cancel", "Cancel", style.Danger, func() {
					muRef.Current.Lock()
					cancel := egressCancelRef.Current
					muRef.Current.Unlock()
					if cancel != nil {
						cancel()
					}
				}))
			}
			if len(actionBtns) > 0 {
				cardRows = append(cardRows, component.Row(component.Props{Width: style.Full, Gap: 1, FlexWrap: style.On, FlexShrink: style.Off}, actionBtns...))
			}

			if data.EgressUnit != nil && strings.TrimSpace(data.EgressUnit.GetUnwell()) != "" {
				cardRows = append(cardRows, kit.StatusRow(t.Warning, t.FGSecondary, data.EgressUnit.GetUnwell()))
			}
			if data.Egress != nil && data.Egress.GetUncoveredNote() != "" {
				unc := data.Egress.GetUncoveredNote()
				if len(data.Egress.GetUncovered()) > 0 {
					unc += " (" + strings.Join(data.Egress.GetUncovered(), ", ") + ")"
				}
				cardRows = append(cardRows, kit.StatusRow(t.Warning, t.FGSecondary, unc))
			}
			egTitle := ""
			var egCardRight element.Node
			if compact {
				egTitle = "Sandbox key isolation"
				if len(egHeadActs) > 0 {
					egCardRight = component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, egHeadActs...)
				}
			}
			rows = append(rows, kit.GroupCard(t, egTitle, "", egCardRight, cardRows...))

			// Live Turn stream output
			if len(data.EgressLines) > 0 || data.EgressBusy {
				var lineRows []element.Node
				for _, l := range data.EgressLines {
					lDot := t.FGSecondary
					lFg := t.FG
					switch l.GetTone() {
					case egressv1.Tone_TONE_STEP:
						lDot = t.Primary
					case egressv1.Tone_TONE_GOOD:
						lDot = t.Success
					case egressv1.Tone_TONE_WARN:
						lDot = t.Warning
					case egressv1.Tone_TONE_BAD:
						lDot, lFg = t.Danger, t.Danger
					case egressv1.Tone_TONE_DETAIL:
						lDot, lFg = t.FGDisabled, t.FGSecondary
					}
					lineRows = append(lineRows, kit.StatusRow(lDot, lFg, l.GetText()))
				}
				if data.EgressBusy {
					lineRows = append(lineRows, kit.LoadingRow(t, "Updating egress proxy..."))
				}
				rows = append(rows, kit.GroupCard(t, "Progress", "", nil, lineRows...))
			}

			// Egress diagnostics & configuration details
			if eg := data.Egress; eg != nil {
				var kvRows []element.Node
				kv := func(label, val string) {
					if strings.TrimSpace(val) == "" {
						return
					}
					kvRows = append(kvRows, component.Row(component.Props{Width: style.Full, Gap: 2, FlexShrink: style.Off},
						component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(20), TextWrap: style.WrapNone, FlexShrink: style.Off}),
						component.Text(val, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
					))
				}
				bin := strings.TrimSpace(eg.GetBinary())
				if bin == "" {
					bin = "Not installed (installed automatically when enabled)"
				}
				kv("Program", bin)
				kv("Version", eg.GetVersion())
				if eg.GetPort() > 0 {
					kv("Tunnel port", strconv.Itoa(int(eg.GetPort())))
				}
				if eg.GetPid() > 0 {
					kv("Process ID", strconv.Itoa(int(eg.GetPid())))
				}
				kv("Credential source", eg.GetCredentialSource())
				enforceVal := "Allow sandboxes without proxy"
				if eg.GetEnforce() {
					enforceVal = "Block sandboxes until proxy is ready"
				}
				kv("Sandbox enforcement", enforceVal)
				kv("Config file", eg.GetConfig())
				kv("CA certificate", eg.GetAuthority())
				if len(kvRows) > 0 {
					rows = append(rows, kit.GroupCard(t, "Configuration", "", nil,
						component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, kvRows...),
					))
				}

				if mappings := eg.GetMappings(); len(mappings) > 0 {
					var mapRows []element.Node
					for _, m := range mappings {
						title := m.GetEnv()
						if len(m.GetAliases()) > 0 {
							title += " (aliases: " + strings.Join(m.GetAliases(), ", ") + ")"
						}
						meta := strings.Join(m.GetHosts(), ", ")
						desc := ""
						if len(m.GetHeaders()) > 0 {
							desc = "Headers: " + strings.Join(m.GetHeaders(), ", ")
						}
						mapRows = append(mapRows, kit.DotListRow(t, t.Success, title, meta, desc))
					}
					rows = append(rows, kit.GroupCard(t, "Covered API keys", kit.Plural(len(mapRows), "key", "keys"), nil, mapRows...))
				}
			}
		}
	}

	appendApprovals := func(compact bool) {
		if !data.Loaded && data.Approvals == nil {
			if !compact {
				rows = append(rows, kit.SectionHead(t, "Approvals", "Controls when commands require approval"))
			}
			rows = append(rows, kit.LoadingRow(t, "Loading approval policy..."))
		} else {
			launched := data.Approvals.GetLaunched()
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
			if len(modeOpts) == 0 && !launched {
				modeOpts = []kit.SegmentOption{
					{Label: "Always ask", Value: "manual"},
					{Label: "Smart", Value: "smart"},
					{Label: "Never", Value: "off"},
				}
			}

			applyMode := func(val string) {
				if svcs == nil || svcs.Approvals == nil {
					return
				}
				modeLbl := secApprovalModeLabel(val, data.Approvals)
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					_, err := svcs.Approvals.Mode(bg, &approvalsv1.ModeRequest{Mode: val})
					if err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice("Approval mode: " + modeLbl)
					}
					reload()
				}()
			}

			if !compact {
				rows = append(rows, kit.SectionHead(t, "Approvals", "Controls when commands require approval", kit.SecondaryBtn("appr-refresh", "Refresh", style.ToneAuto, reload)))
			}
			if errBanner := secErrBanner(t, "sec-appr-retry", data.ApprovalsErr, reload); errBanner != nil {
				rows = append(rows, errBanner)
			}
			if launched {
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text("ICEBATH_YOLO_MODE is active. All command approval prompts are bypassed while the server runs with this variable.", style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			} else if winning := strings.TrimSpace(data.Approvals.GetWinning()); winning != "" {
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
					component.Text("Override active: "+winning, style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
			}
			if pin := strings.TrimSpace(data.Approvals.GetPinnedMode()); pin != "" {
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
					component.Text("Managed policy pins approval mode to "+pin+".", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
			}

			var modeControl element.Node
			if launched {
				modeControl = kit.StatusDot(t.Danger, t.Danger, "Bypassed (YOLO mode)")
			} else {
				modeControl = kit.SegmentedBar("appr-mode", modeOpts, effMode, func(val string) {
					if val == effMode {
						return
					}
					if val == "off" {
						setConfirmAct(&secConfirmAction{
							ID:      "appr-mode-off-confirm",
							Title:   "Disable command approvals?",
							Message: "The agent will run shell commands in this profile without asking for confirmation.",
							Label:   "Disable approvals",
							Tone:    style.Danger,
							Run:     func() { applyMode(val) },
						})
						return
					}
					applyMode(val)
				})
			}
			apprTitle := ""
			if compact {
				apprTitle = "Command approvals"
			}
			rows = append(rows, kit.GroupCard(t, apprTitle, "", nil,
				kit.SettingRow(t, "Approval mode", "", "Default policy for shell commands", modeControl, false),
				renderSessionApproval(t, p, data.Session, launched, setConfirmAct, reload),
			))

			// Allowlist mutation helper (checks AllowResponse.Added and confirms widening)
			runAllow := func(pat string, onDone func()) {
				if svcs == nil || svcs.Approvals == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := svcs.Approvals.Allow(bg, &approvalsv1.AllowRequest{Patterns: []string{pat}})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					if len(resp.GetAdded()) == 0 {
						notice("Already allowlisted: " + pat)
					} else {
						notice("Allowlisted " + strings.Join(resp.GetAdded(), ", "))
					}
					if onDone != nil {
						onDone()
					}
					reload()
				}()
			}

			confirmAllow := func(pat, titleOverride string, onDone func()) {
				pat = strings.TrimSpace(pat)
				if pat == "" || svcs == nil || svcs.Approvals == nil {
					return
				}
				label := pat
				if titleOverride != "" {
					label = titleOverride
				}
				setConfirmAct(&secConfirmAction{
					ID:      "appr-allow-confirm",
					Title:   "Allow without asking?",
					Message: fmt.Sprintf("%q will run without confirmation across every session in this profile.", label),
					Label:   "Allow",
					Tone:    style.Danger,
					Run:     func() { runAllow(pat, onDone) },
				})
			}

			addPattern := func() {
				pat := strings.TrimSpace(allowInput)
				if pat == "" {
					return
				}
				confirmAllow(pat, "", func() { setAllowInput("") })
			}

			suggest := func() {
				if svcs == nil || svcs.Approvals == nil {
					return
				}
				req := &approvalsv1.SuggestRequest{}
				if raw := strings.TrimSpace(sugDaysInput); raw != "" {
					if d, err := strconv.Atoi(raw); err == nil && d >= 0 {
						d32 := int32(d)
						req.Days = &d32
					}
				}
				if raw := strings.TrimSpace(sugMinInput); raw != "" {
					if m, err := strconv.Atoi(raw); err == nil && m > 0 {
						req.MinCount = int32(m)
					}
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Approvals.Suggest(bg, req)
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					updateData(func(d *secData) { d.Suggest = resp })
				}()
			}

			var allowCardRows []element.Node
			if svcs != nil && svcs.Approvals != nil {
					allowBtn := kit.PrimaryBtn("appr-add-btn", "+ Allow", style.Primary, addPattern)
					if compact {
						allowBtn = kit.SecondaryBtn("appr-add-btn", "+ Allow", style.Primary, addPattern)
					}
					allowCardRows = append(allowCardRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
						component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
							kit.AutoTextArea(kit.AutoTextAreaProps{
								ID:            "appr-add-input",
								Value:         state.Bind(allowInput, setAllowInput),
								Placeholder:   "Allow command or pattern (e.g. git status, npm test)...",
								MinRows:       1,
								MaxRows:       4,
								SubmitOnEnter: true,
								OnSubmit:      func(string) { addPattern() },
							}),
						),
						allowBtn,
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
					var metaParts []string
					if k := strings.TrimSpace(e.GetKind()); k != "" {
						metaParts = append(metaParts, k)
					}
					if e.GetReferencing() {
						metaParts = append(metaParts, "env ref")
					}
					var descParts []string
					if th := strings.TrimSpace(e.GetThrough()); th != "" {
						descParts = append(descParts, th)
					}
					if ab := strings.TrimSpace(e.GetAbout()); ab != "" && ab != e.GetThrough() {
						descParts = append(descParts, ab)
					}
					if un := strings.TrimSpace(e.GetUnset()); un != "" {
						descParts = append(descParts, "Warning: "+un)
					}
					var editBtn, rmBtn element.Node
					if svcs != nil && svcs.Approvals != nil {
						editBtn = kit.SecondaryBtn(fmt.Sprintf("appr-edit-%d", i), "Edit", style.ToneAuto, func() { setEditPattern(val) })
						rmBtn = kit.SecondaryBtn(fmt.Sprintf("appr-rm-%d", i), "Remove", style.Danger, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Approvals.Disallow(bg, &approvalsv1.DisallowRequest{Patterns: []string{val}}); err != nil {
									notice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						})
					}
					allowCardRows = append(allowCardRows, kit.ListRow(t, title, strings.Join(metaParts, " · "), strings.Join(descParts, " · "), editBtn, rmBtn))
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
								if _, err := svcs.Approvals.Disallow(bg, &approvalsv1.DisallowRequest{Patterns: []string{pattern}}); err != nil {
									notice(rt.DescribeError(err).Message)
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
				allowSub = kit.Plural(countPat, "pattern", "patterns")
			}
			rows = append(rows, kit.GroupCard(t, "Allowlist", allowSub, nil, allowCardRows...))

			// Suggestions card
			if data.Suggest != nil {
				rows = append(rows, renderApprovalSuggestions(t, data.Suggest, data.Approvals.GetKinds(),
					sugDaysInput, sugMinInput, setSugDaysInput, setSugMinInput, suggest,
					func(pat string) {
						confirmAllow(pat, "", suggest)
					},
					func() { updateData(func(d *secData) { d.Suggest = nil }) },
				))
			}

			// Blocked / Denied rules card (approvals.deny)
			if svcs != nil && svcs.Config != nil {
				addDenied := func(pat string) {
					pat = strings.TrimSpace(pat)
					if pat == "" {
						return
					}
					updateConfigList(secDeniedKey, false, func(cur []string) []string {
						if slices.Contains(cur, pat) {
							return cur
						}
						return append(cur, pat)
					}, "Blocked "+pat)
					setDenyInput("")
				}
				var denyRows []element.Node
				if data.DeniedErr != "" {
					denyRows = append(denyRows, kit.StatusRow(t.Warning, t.Danger, data.DeniedErr))
				}
				denyRows = append(denyRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						kit.AutoTextArea(kit.AutoTextAreaProps{
							ID:            "appr-deny-input",
							Value:         state.Bind(denyInput, setDenyInput),
							Placeholder:   "Block command or pattern (never runs in any mode)...",
							MinRows:       1,
							MaxRows:       4,
							SubmitOnEnter: true,
							OnSubmit:      func(string) { addDenied(denyInput) },
						}),
					),
					kit.SecondaryBtn("appr-deny-btn", "+ Block", style.Danger, func() { addDenied(denyInput) }),
				))
				if len(data.Denied) == 0 {
					denyRows = append(denyRows, component.Text("No blocked command patterns", style.Style{FG: t.FGSecondary}))
				} else {
					for i, pat := range data.Denied {
						pattern := pat
						idx := i
						var btns []element.Node
						btns = append(btns, kit.SecondaryBtn(fmt.Sprintf("appr-deny-edit-%d", idx), "Edit", style.ToneAuto, func() {
							setEditDenyPattern(pattern)
						}))
						btns = append(btns, kit.SecondaryBtn(fmt.Sprintf("appr-deny-rm-%d", idx), "Remove", style.Danger, func() {
							setConfirmAct(&secConfirmAction{
								ID:      fmt.Sprintf("appr-deny-rm-confirm-%d", idx),
								Title:   "Remove blocked command?",
								Message: fmt.Sprintf("Commands matching %q will no longer be unconditionally blocked.", pattern),
								Label:   "Remove block",
								Tone:    style.Danger,
								Run: func() {
									updateConfigList(secDeniedKey, true, func(cur []string) []string {
										return slices.DeleteFunc(cur, func(x string) bool { return x == pattern })
									}, "Removed block for "+pattern)
								},
							})
						}))
						denyRows = append(denyRows, kit.DotListRow(t, t.Danger, pattern, "blocked", "", btns...))
					}
				}
				denySub := ""
				if len(data.Denied) > 0 {
					denySub = kit.Plural(len(data.Denied), "pattern", "patterns")
				}
				rows = append(rows, kit.GroupCard(t, "Blocked commands", denySub, nil, denyRows...))
			}

			// Risky action kinds browser (ListResponse.Kinds)
			if kinds := data.Approvals.GetKinds(); len(kinds) > 0 && svcs != nil && svcs.Approvals != nil {
				allowedKinds := 0
				for _, k := range kinds {
					if k.GetAllowed() {
						allowedKinds++
					}
				}
				kSub := fmt.Sprintf("%d of %d allowed", allowedKinds, len(kinds))
				kLbl := "Browse"
				if showKinds {
					kLbl = "Hide"
				}
				kToggle := kit.SecondaryBtn("appr-kinds-toggle", kLbl, style.ToneAuto, func() { setShowKinds(!showKinds) })
				var kindRows []element.Node
				if !showKinds {
					kindRows = append(kindRows, component.Text("Allow or require approval for whole categories of risky commands.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				} else {
					for _, k := range kinds {
						kind := k
						kval := kind.GetValue()
						ktitle := kind.GetTitle()
						if ktitle == "" {
							ktitle = kval
						}
						kDot := t.Warning
						kMeta := "asks approval"
						var kAct element.Node
						if kind.GetAllowed() {
							kDot = t.Success
							kMeta = "allowed"
							kAct = kit.SecondaryBtn("appr-kind-dis-"+kval, "Require approval", style.ToneAuto, func() {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
									defer cancel()
									if _, err := svcs.Approvals.Disallow(bg, &approvalsv1.DisallowRequest{Patterns: []string{kval}}); err != nil {
										notice(rt.DescribeError(err).Message)
									} else {
										notice("Approval required for " + ktitle)
									}
									reload()
								}()
							})
						} else {
							kAct = kit.SecondaryBtn("appr-kind-allow-"+kval, "Allow", style.Primary, func() {
								confirmAllow(kval, ktitle+" (all commands of this kind)", nil)
							})
						}
						kindRows = append(kindRows, kit.DotListRow(t, kDot, ktitle, kMeta, kind.GetAbout(), kAct))
					}
				}
				rows = append(rows, kit.GroupCard(t, "Command categories", kSub, kToggle, kindRows...))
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
						resp, err := svcs.Approvals.Test(bg, &approvalsv1.TestRequest{
							Command: cmd,
							Backend: strings.TrimSpace(testBackendInput),
							Session: p.Runtime.ActiveSessionID(),
						})
						if err != nil {
							notice(rt.DescribeError(err).Message)
							return
						}
						updateData(func(d *secData) { d.TestResult = resp })
					}()
				}
				backendChoices := []component.Choice[string]{
					{Item: component.Item{Label: "Auto"}, Value: ""},
				}
				if len(data.Backends) > 0 {
					for _, bk := range data.Backends {
						lbl := strings.TrimSpace(bk.GetTitle())
						if lbl == "" {
							lbl = bk.GetName()
						}
						backendChoices = append(backendChoices, component.Choice[string]{
							Item:  component.Item{Label: lbl},
							Value: bk.GetName(),
						})
					}
				} else {
					backendChoices = append(backendChoices,
						component.Choice[string]{Item: component.Item{Label: "Local"}, Value: "local"},
						component.Choice[string]{Item: component.Item{Label: "Docker"}, Value: "docker"},
					)
				}
				testRows := []element.Node{
					component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
						component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
							kit.AutoTextArea(kit.AutoTextAreaProps{
								ID:            "appr-test-input",
								Value:         state.Bind(testCmdInput, setTestCmdInput),
								Placeholder:   "Test how a shell command is evaluated...",
								MinRows:       1,
								MaxRows:       4,
								SubmitOnEnter: true,
								OnSubmit:      func(string) { runTest() },
							}),
						),
						kit.MarkTall(component.Select(component.SelectProps[string]{
							Field: component.Field[string]{
								Props: component.Props{ID: "appr-test-backend", Width: style.Cells(16)},
								Value: state.Bind(testBackendInput, setTestBackendInput),
							},
							Choices: component.Choices[string]{Options: backendChoices},
						})),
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
					var tMetaParts []string
					if r := strings.TrimSpace(tr.GetRule()); r != "" {
						tMetaParts = append(tMetaParts, r)
					}
					tMetaParts = append(tMetaParts, strings.ToLower(tr.GetVerdict()))
					if bt := strings.TrimSpace(tr.GetBackendTitle()); bt != "" {
						tMetaParts = append(tMetaParts, bt)
					} else if b := strings.TrimSpace(tr.GetBackend()); b != "" {
						tMetaParts = append(tMetaParts, b)
					}
					if tr.GetIsolated() {
						tMetaParts = append(tMetaParts, "sandbox")
					}
					tDesc := strings.TrimSpace(tr.GetDetail())
					if vars := tr.GetVariants(); len(vars) > 1 {
						tDesc = strings.TrimSpace(tDesc + " · Variants: " + strings.Join(vars, ", "))
					}
					var tActs []element.Node
					tCmd := tr.GetCommand()
					if tr.GetVerdict() == "ask-approval" && tCmd != "" {
						tActs = append(tActs, kit.SecondaryBtn("appr-test-allow", "Allow", style.Primary, func() {
							confirmAllow(tCmd, "", runTest)
						}))
					}
					if tr.GetVerdict() != "hardline-deny" && tr.GetVerdict() != "user-deny" && tCmd != "" && svcs.Config != nil {
						tActs = append(tActs, kit.SecondaryBtn("appr-test-deny", "Block", style.Danger, func() {
							updateConfigListThen(secDeniedKey, false, func(cur []string) []string {
								if slices.Contains(cur, tCmd) {
									return cur
								}
								return append(cur, tCmd)
							}, "Blocked "+tCmd, runTest)
						}))
					}
					testRows = append(testRows, kit.DotListRow(t, vDot, tCmd, strings.Join(tMetaParts, " · "), tDesc, tActs...))
				}
				rows = append(rows, kit.GroupCard(t, "Policy check", "", nil, testRows...))
			}
		}
	}

	switch section {
	case "safety":
		if svcs == nil {
			rows = append(rows,
				kit.SectionHead(t, "Safety", "Command approvals, sandbox isolation, and security audit"),
				kit.EmptyState(t, "Server not connected", "Start or connect to an Icebath server to manage approvals, sandboxes, and audits.", nil),
			)
		} else {
			headIdx := len(rows)
			rows = append(rows, nil) // slot for Safety SectionHead once audit head actions are assembled
			appendApprovals(true)
			rows = append(rows, SandboxPanel(SandboxPanelProps{Runtime: p.Runtime, OnNavigate: p.OnNavigate, OnNotice: p.OnNotice}))
			appendEgress(true)
			auditActs := appendAudit(true)
			rows[headIdx] = kit.SectionHead(t, "Safety", "Command approvals, sandbox isolation, and security audit", auditActs...)
		}
	case "all_secrets":
		if svcs == nil {
			rows = append(rows,
				kit.SectionHead(t, "Secrets", "External secret managers, vault items, and profile environment"),
				kit.EmptyState(t, "Server not connected", "Start or connect to an Icebath server to manage secrets, vault items, and environment variables.", nil),
			)
		} else {
			rows = append(rows, kit.SectionHead(t, "Secrets", "External secret managers, vault items, and profile environment"))
			appendSecrets(true)
			_ = appendVault(true)
			rows = append(rows, engines.EnvironmentPanel(engines.EnvironmentPanelProps{
				Runtime:  p.Runtime,
				Compact:  true,
				OnNotice: p.OnNotice,
			}))
		}
	case "security":
		_ = appendAudit(false)
	case "vault":
		_ = appendVault(false)
	case "secrets":
		appendSecrets(false)
	case "egress":
		appendEgress(false)
	default:
		appendApprovals(false)
	}

	items := []kit.SegmentOption{
		{ID: "sec-approvals", Label: "Approvals", Value: "approvals"},
		{ID: "sec-audit", Label: "Security audit", Value: "security"},
		{ID: "sec-vault", Label: "Vault", Value: "vault"},
		{ID: "sec-secrets", Label: "Secret sources", Value: "secrets"},
		{ID: "sec-egress", Label: "Key isolation", Value: "egress"},
	}
	var wb element.Node
	if p.InlineFlow {
		wb = kit.InlineBody("sec-inline-"+section, rows...)
	} else {
		scrollPane := kit.KeyedScrollBody("sec-scroll-"+section, false, rows...)
		if p.Embedded {
			wb = scrollPane
		} else {
			wb = kit.SidebarWorkbench(t, "sec-split", p.Viewport, "Security", items, section, setSection, nil, scrollPane)
		}
	}

	var overlays []element.Node

	if unlockOpen {
		submitUnlock := func() {
			if unlockBusy || svcs == nil || svcs.Vault == nil {
				return
			}
			pw := unlockPass
			if pw == "" {
				setUnlockErr("Master password is required.")
				return
			}
			setUnlockErr("")
			setUnlockBusy(true)
			target := unlockTarget
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				resp, err := svcs.Vault.Unlock(bg, &vaultv1.UnlockRequest{
					Name:           target,
					MasterPassword: pw,
				})
				setUnlockPass("")
				setUnlockBusy(false)
				if err != nil {
					setUnlockErr(rt.DescribeError(err).Message)
					return
				}
				setUnlockOpen(false)
				msg := strings.TrimSpace(resp.GetNote())
				if msg == "" {
					msg = "Vault unlocked."
				}
				notice(msg)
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
								Disabled:  unlockBusy,
							},
							Value: state.Bind(unlockPass, func(v string) {
								setUnlockErr("")
								setUnlockPass(v)
							}),
						},
						Placeholder: "Enter vault password...",
						OnSubmit:    func(string) { submitUnlock() },
					},
					Mask: '•',
				}),
			),
		}
		if unlockBusy {
			dlgBody = append(dlgBody, kit.LoadingRow(t, "Unlocking..."))
		}
		if unlockErr != "" {
			dlgBody = append(dlgBody, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(unlockErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		dlgTitle := "Unlock vault"
		if unlockTitle != "" {
			dlgTitle += " · " + unlockTitle
		}
		submitLbl := "Unlock"
		if unlockBusy {
			submitLbl = "Unlocking..."
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "vault-unlock-dialog",
			Title:    dlgTitle,
			MaxWidth: 56,
			Open: state.Bind(unlockOpen, func(open bool) {
				if !open {
					closeUnlock()
				}
			}),
			OnClose: closeUnlock,
			Actions: []element.Node{
				kit.SecondaryBtn("vault-unlock-cancel", "Cancel", style.ToneAuto, closeUnlock),
				kit.PrimaryBtn("vault-unlock-submit", submitLbl, style.Primary, submitUnlock),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, dlgBody...)))
	}

	if egressSetupOpen {
		curSrc := "env"
		curPort := ""
		if data.Egress != nil {
			if cs := strings.TrimSpace(data.Egress.GetCredentialSource()); cs != "" {
				curSrc = cs
			}
			if data.Egress.GetPort() > 0 {
				curPort = strconv.Itoa(int(data.Egress.GetPort()))
			}
		}
		srcOpts := []component.Choice[string]{
			{Item: component.Item{Label: "Keep current (" + curSrc + ")"}, Value: ""},
			{Item: component.Item{Label: "Environment variables (env)"}, Value: "env"},
		}
		if data.Secrets != nil {
			for _, s := range data.Secrets.GetSources() {
				srcOpts = append(srcOpts, component.Choice[string]{
					Item:  component.Item{Label: s.GetLabel()},
					Value: s.GetName(),
				})
			}
		}
		submitSetup := func() {
			var portNum int32
			if raw := strings.TrimSpace(egressSetupPort); raw != "" {
				n, err := strconv.Atoi(raw)
				if err != nil || n < 1 || n > 65535 {
					setEgressSetupErr("Tunnel port must be a number between 1 and 65535.")
					return
				}
				portNum = int32(n)
			}
			setEgressSetupErr("")
			setEgressSetupOpen(false)
			runEgressTurn(&egressv1.TurnRequest{
				On:               true,
				Again:            egressSetupAgain,
				TunnelPort:       portNum,
				CredentialSource: egressSetupSrc,
				Stopped:          egressSetupStopped,
			})
		}
		dlgTitle := "Enable sandbox key isolation"
		submitLbl := "Enable"
		if egressSetupAgain {
			dlgTitle = "Re-run key isolation setup"
			submitLbl = "Run setup"
		}
		afterVal := "start"
		if egressSetupStopped {
			afterVal = "stopped"
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "egress-setup-dialog",
			Title:    dlgTitle,
			MaxWidth: 64,
			OnClose:  func() { setEgressSetupOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("egress-setup-cancel", "Cancel", style.ToneAuto, func() { setEgressSetupOpen(false) }),
				kit.PrimaryBtn("egress-setup-submit", submitLbl, style.Primary, submitSetup),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1},
			component.Text("Hides real API keys from sandboxed code using local stand-in tokens.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			secSelect(t, "egress-setup-src", "Credential source", "Where the proxy reads real API keys.", egressSetupSrc, srcOpts, setEgressSetupSrc),
			secInput(t, secInputProps{
				ID: "egress-setup-port", Label: "Tunnel port (optional)", Hint: "Also reserves the next two ports for HTTP and management.",
				Placeholder: curPort, Value: egressSetupPort, Set: func(v string) {
					setEgressSetupErr("")
					setEgressSetupPort(v)
				}, Submit: submitSetup,
			}),
			kit.SettingRow(t, "After setup", "", "", kit.SegmentedBar("egress-setup-after", []kit.SegmentOption{
				{Label: "Start proxy", Value: "start"},
				{Label: "Leave stopped", Value: "stopped"},
			}, afterVal, func(v string) { setEgressSetupStopped(v == "stopped") }), false),
			secErrorPanel(t, egressSetupErr),
		)))
	}

	if removeVaultItem != nil {
		it := removeVaultItem
		itLabel := strings.TrimSpace(it.GetLabel())
		if itLabel == "" {
			itLabel = "this vault item"
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "vault-rm-confirm",
			Title:        "Remove " + itLabel + "?",
			Message:      "This permanently removes \"" + itLabel + "\" from this profile's vault.",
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
					resp, err := svcs.Vault.Remove(bg, &vaultv1.RemoveRequest{Handle: handle})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					msg := strings.TrimSpace(resp.GetNote())
					if msg == "" {
						if resp.GetRemoved() {
							msg = "Removed \"" + itLabel + "\" from vault."
						} else {
							msg = "\"" + itLabel + "\" was already removed."
						}
					}
					notice(msg)
					reload()
				}()
			},
		}))
	}

	if editPattern != "" {
		overlays = append(overlays, approvalEditDialog(approvalEditProps{
			Runtime: p.Runtime, Pattern: editPattern, OnConfirm: setConfirmAct, OnClose: func() { setEditPattern("") }, OnSaved: reload, OnNotice: p.OnNotice,
		}))
	}
	if editDenyPattern != "" {
		overlays = append(overlays, approvalDenyEditDialog(approvalDenyEditProps{
			Pattern: editDenyPattern,
			OnClose: func() { setEditDenyPattern("") },
			OnSave: func(oldPat, newPat string) {
				setConfirmAct(&secConfirmAction{
					ID:      "appr-deny-edit-confirm",
					Title:   "Update blocked command?",
					Message: fmt.Sprintf("Replaces blocked rule %q with %q.", oldPat, newPat),
					Label:   "Update",
					Tone:    style.Danger,
					Run: func() {
						setEditDenyPattern("")
						updateConfigList(secDeniedKey, true, func(cur []string) []string {
							for i, v := range cur {
								if v == oldPat {
									cur[i] = newPat
								}
							}
							return cur
						}, "Updated blocked rule to "+newPat)
					},
				})
			},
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
	if confirmAct != nil {
		ca := confirmAct
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           ca.ID,
			Title:        ca.Title,
			Message:      ca.Message,
			Detail:       ca.Detail,
			ConfirmLabel: ca.Label,
			CancelLabel:  "Cancel",
			ConfirmTone:  ca.Tone,
			OnCancel:     func() { setConfirmAct(nil) },
			OnConfirm: func() {
				setConfirmAct(nil)
				if ca.Run != nil {
					ca.Run()
				}
			},
		}))
	}

	// Keep a consistent root Col wrapper whether overlays are open or closed so wb never remounts.
	if p.InlineFlow {
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, append([]element.Node{wb}, overlays...)...)
	}
	return component.Col(component.Props{Width: style.Full, FlexGrow: 1, FlexBasis: style.Zero, MinHeight: style.Zero}, append([]element.Node{wb}, overlays...)...)
})

func secSecretSourceDesc(src *secretsv1.Source) string {
	if e := strings.TrimSpace(src.GetError()); e != "" {
		if rem := strings.TrimSpace(src.GetRemedy()); rem != "" {
			return e + " — " + rem
		}
		return e
	}
	if l := strings.TrimSpace(src.GetLacks()); l != "" {
		if rem := strings.TrimSpace(src.GetRemedy()); rem != "" {
			return l + " — " + rem
		}
		return l
	}
	var parts []string
	for _, f := range src.GetFacts() {
		lbl := strings.TrimSpace(f.GetLabel())
		val := strings.TrimSpace(f.GetValue())
		val = strings.TrimSuffix(val, ", []")
		val = strings.TrimSpace(val)
		if lbl == "" || val == "" || val == "[]" || val == "{}" || strings.EqualFold(val, "none") {
			continue
		}
		switch strings.ToLower(lbl) {
		case "override existing", "cache", "offline copy", "autoinstall", "timeout", "program", "region", "docs":
			continue
		}
		if strings.EqualFold(val, "The account op uses by default") {
			val = "Default op account"
		}
		parts = append(parts, lbl+": "+val)
		if len(parts) >= 2 {
			break
		}
	}
	if len(parts) == 0 {
		if ep := strings.TrimSpace(src.GetEnvPath()); ep != "" && src.GetTokenSet() {
			return "Keys file: " + ep
		}
	}
	return strings.Join(parts, " · ")
}
