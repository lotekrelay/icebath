package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const intgPairPrefix = "icebath-pair:"

type intgPairInvite struct {
	Address string
	Profile string
	Key     string
}

func intgEncodePairCode(inv intgPairInvite) string {
	raw, err := json.Marshal([]string{inv.Address, inv.Profile, inv.Key})
	if err != nil {
		return ""
	}
	return intgPairPrefix + base64.RawURLEncoding.EncodeToString(raw)
}

func intgDecodePairCode(raw string) (intgPairInvite, bool) {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, intgPairPrefix) {
		return intgPairInvite{}, false
	}
	payload := strings.TrimSpace(strings.TrimPrefix(s, intgPairPrefix))
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		b, err = base64.URLEncoding.DecodeString(payload)
		if err != nil {
			return intgPairInvite{}, false
		}
	}
	var fields []string
	if err := json.Unmarshal(b, &fields); err != nil || len(fields) != 3 {
		return intgPairInvite{}, false
	}
	if strings.TrimSpace(fields[0]) == "" {
		return intgPairInvite{}, false
	}
	return intgPairInvite{Address: fields[0], Profile: fields[1], Key: fields[2]}, true
}

func samePeerRun(a, b *peersv1.StartedRun) bool {
	return a.GetTarget() == b.GetTarget() && a.GetRun() == b.GetRun()
}

// applyPeerRun merges one FollowPeerRuns change into runs, newest first.
func applyPeerRun(runs []*peersv1.StartedRun, ch icebath.ListChange[peersv1.StartedRun]) []*peersv1.StartedRun {
	if ch.Kind == icebath.ListReplaced {
		return slices.Clone(ch.Items)
	}
	i := slices.IndexFunc(runs, func(r *peersv1.StartedRun) bool { return samePeerRun(r, ch.Item) })
	out := slices.Clone(runs)
	switch {
	case ch.Kind == icebath.ListRemoved && i >= 0:
		return slices.Delete(out, i, i+1)
	case ch.Kind == icebath.ListRemoved:
		return out
	case i >= 0:
		out[i] = ch.Item
		return out
	}
	return slices.Insert(out, 0, ch.Item)
}

// peerRunStatus returns the dot color and label for a peer run.
func peerRunStatus(t style.Theme, run *peersv1.StartedRun) (style.Color, string) {
	st := run.GetStanding()
	label := strings.ReplaceAll(st.GetStatus(), "_", " ")
	switch st.GetStatus() {
	case "completed":
		return t.Success, label
	case "failed":
		return t.Danger, label
	case "cancelled":
		return t.FGDisabled, "canceled"
	case "waiting_for_approval":
		if st.GetWaiting() > 1 {
			label = fmt.Sprintf("%s (%d)", label, st.GetWaiting())
		}
		return t.Warning, label
	}
	return t.Primary, label
}

func peerRunMeta(t style.Theme, run *peersv1.StartedRun) (style.Color, string) {
	dot, label := peerRunStatus(t, run)
	parts := []string{run.GetTarget()}
	if label != "" {
		parts = append(parts, label)
	}
	if run.GetStarted() != nil {
		parts = append(parts, run.GetStarted().AsTime().Local().Format("Jan 2 15:04"))
	}
	return dot, strings.Join(parts, " · ")
}

// firstLine returns the first non-empty line of s cut to limit runes.
func firstLine(s string, limit int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	r := []rune(strings.TrimSpace(line))
	if len(r) > limit {
		return strings.TrimSpace(string(r[:limit])) + "..."
	}
	return string(r)
}

type peerRunFormProps struct {
	Runtime  *rt.Runtime
	Target   string
	Session  string
	OnNotice func(string)
	OnClose  func()
}

// peerRunForm starts a background run on a peer, or continues one of its sessions.
var peerRunForm = component.New(func(c *state.Ctx, p peerRunFormProps) element.Node {
	t := state.Use(c, app.Theme)
	prompt, setPrompt := state.UseState(c, "")
	profile, setProfile := state.UseState(c, "")
	errText, setErrText := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)

	submit := func() {
		svcs := p.Runtime.Services()
		text := strings.TrimSpace(prompt)
		if busy || text == "" || svcs == nil || svcs.Peers == nil {
			return
		}
		target := p.Target
		if prof := strings.TrimSpace(profile); prof != "" {
			target += "/" + prof
		}
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.Peers.Run(bg, &peersv1.RunRequest{Target: target, Text: text, Session: p.Session, RequestId: rand.Text()})
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			p.OnClose()
			if p.OnNotice != nil {
				p.OnNotice("Started run " + resp.GetRun() + " on " + target)
			}
		}()
	}

	var body []element.Node
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
		component.Text("Prompt", style.Style{FG: t.FGSecondary}),
		component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "peer-run-prompt", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
					Value: state.Bind(prompt, setPrompt),
				},
				Placeholder: "Task for the remote agent",
				OnSubmit:    func(string) { submit() },
			},
			Rows:    4,
			MaxRows: 8,
		}),
	))
	sub := "Start a new session on this peer"
	if p.Session != "" {
		sub = "Continue session " + p.Session
	} else {
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text("Remote profile (optional)", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "peer-run-profile", Width: style.Full, Elevation: style.Flat},
						Value: state.Bind(profile, setProfile),
					},
					Placeholder: "Peer's default profile",
					OnSubmit:    func(string) { submit() },
				},
			}),
		))
	}
	lbl := "Run"
	if busy {
		lbl = "Starting..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "peer-run-modal",
		Title:    "Run on " + p.Target,
		Subtitle: sub,
		MaxWidth: 70,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("peer-run-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("peer-run-submit", lbl, style.Primary, submit),
		},
	}, body...)
})

type peerRunDetailProps struct {
	Runtime    *rt.Runtime
	Run        *peersv1.StartedRun
	OnContinue func()
	OnForget   func()
	OnNotice   func(string)
	OnClose    func()
}

// peerRunDetail shows the prompt, status, and output of one peer run.
var peerRunDetail = component.New(func(c *state.Ctx, p peerRunDetailProps) element.Node {
	t := state.Use(c, app.Theme)
	busy, setBusy := state.UseState(c, false)
	run := p.Run
	svcs := p.Runtime.Services()

	call := func(fn func(context.Context) (*peersv1.Standing, error)) {
		if busy || svcs == nil || svcs.Peers == nil {
			return
		}
		setBusy(true)
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			st, err := fn(bg)
			if p.OnNotice == nil {
				return
			}
			if err != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			} else if st.GetStatus() != "" {
				lbl := strings.ReplaceAll(st.GetStatus(), "_", " ")
				if lbl == "cancelled" {
					lbl = "canceled"
				}
				p.OnNotice("Run status: " + lbl)
			}
		}()
	}

	dot, meta := peerRunMeta(t, run)
	body := []element.Node{
		kit.StatusRow(dot, t.FGSecondary, meta),
		component.Text(run.GetText(), style.Style{FG: t.FG, Attrs: style.Bold, TextWrap: style.WrapWord}),
	}
	if out := strings.TrimSpace(run.GetStanding().GetOutput()); out != "" {
		body = append(body, component.Text(out, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
	}
	if msg := strings.TrimSpace(run.GetStanding().GetError()); msg != "" {
		body = append(body, component.Text(msg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}))
	}
	if msg := strings.TrimSpace(run.GetProblem()); msg != "" {
		body = append(body, component.Text(msg, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
	}

	var acts []element.Node
	if !run.GetFinished() {
		acts = append(acts,
			kit.SecondaryBtn("peer-run-refresh", "Refresh", style.ToneAuto, func() {
				call(func(bg context.Context) (*peersv1.Standing, error) {
					resp, err := svcs.Peers.Status(bg, &peersv1.StatusRequest{Target: run.GetTarget(), Run: run.GetRun()})
					return resp.GetStanding(), err
				})
			}),
			kit.SecondaryBtn("peer-run-stop", "Stop", style.Danger, func() {
				call(func(bg context.Context) (*peersv1.Standing, error) {
					resp, err := svcs.Peers.Stop(bg, &peersv1.StopRequest{Target: run.GetTarget(), Run: run.GetRun(), RequestId: rand.Text()})
					return resp.GetStanding(), err
				})
			}),
		)
	} else if run.GetSession() != "" {
		acts = append(acts, kit.SecondaryBtn("peer-run-continue", "Continue", style.ToneAuto, p.OnContinue))
	}
	acts = append(acts,
		kit.SecondaryBtn("peer-run-forget", "Remove", style.Danger, p.OnForget),
		kit.PrimaryBtn("peer-run-done", "Done", style.Primary, p.OnClose),
	)
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "peer-run-detail",
		Title:    "Peer run",
		Subtitle: run.GetRun(),
		MaxWidth: 78,
		OnClose:  p.OnClose,
		Actions:  acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type intgPeerInviteProps struct {
	Runtime    *rt.Runtime
	ReachedAt  string
	OnNavigate func(nav.Route)
	OnNotice   func(string)
	OnClose    func()
}

// intgPeerInviteDialog creates a pairing code (icebath-pair:...) and shows RoomsService.Capabilities().Link status.
var intgPeerInviteDialog = component.New(func(c *state.Ctx, p intgPeerInviteProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	endpoint, setEndpoint := state.UseState[*mcpv1.EndpointResponse](c, nil)
	caps, setCaps := state.UseState[*roomsv1.CapabilitiesResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	loaded, setLoaded := state.UseState(c, false)
	shown, setShown := state.UseState(c, false)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil {
			setLoaded(true)
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			ep, err := svcs.MCP.Endpoint(bg, &mcpv1.EndpointRequest{})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setLoaded(true)
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setEndpoint(ep)
			if svcs.Rooms != nil {
				if rc, rerr := svcs.Rooms.Capabilities(bg, &roomsv1.CapabilitiesRequest{}); rerr == nil {
					setCaps(rc)
				}
			}
			setErrText("")
			setLoaded(true)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile))

	var body []element.Node
	var acts []element.Node

	if !loaded {
		body = append(body, kit.LoadingRow(t, "Loading pairing details..."))
	} else if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	} else if endpoint != nil {
		rawURL := cmp.Or(endpoint.GetUrl(), endpoint.GetLocalUrl())
		addr := strings.TrimSpace(p.ReachedAt)
		prof := shellSnap.Profile
		if parsed, perr := url.Parse(rawURL); perr == nil {
			if addr == "" && parsed.Scheme != "" && parsed.Host != "" {
				addr = parsed.Scheme + "://" + parsed.Host
			}
			if idx := strings.Index(parsed.Path, "/p/"); idx >= 0 {
				rest := parsed.Path[idx+3:]
				if slash := strings.IndexByte(rest, '/'); slash > 0 {
					if dec, derr := url.PathUnescape(rest[:slash]); derr == nil && dec != "" {
						prof = dec
					}
				}
			}
		}
		if prof == "" {
			prof = "default"
		}
		if why := strings.TrimSpace(endpoint.GetWithheld()); why != "" {
			body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
				component.Text(why, style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			))
		} else {
			code := intgEncodePairCode(intgPairInvite{Address: addr, Profile: prof, Key: endpoint.GetKey()})
			shownCode := intgPairPrefix + strings.Repeat("•", 24)
			toggleLbl := "Show code"
			if shown {
				shownCode = code
				toggleLbl = "Hide code"
			}
			body = append(body,
				component.Text("Paste this pairing code in Add peer on another icebath instance.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				component.Box(component.Props{Width: style.Full, Elevation: style.Flat, Padding: style.XY(2, 1)},
					component.Text(shownCode, style.Style{FG: t.FG, Attrs: style.Bold, TextWrap: style.WrapChar}),
				),
				kit.TintPanel(t, style.Warning, 2, 0,
					component.Text("Anyone with this code can access this profile until you rotate its API key.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				),
			)
			acts = append(acts,
				kit.SecondaryBtn("peer-invite-toggle", toggleLbl, style.ToneAuto, func() { setShown(!shown) }),
				kit.SecondaryBtn("peer-invite-copy", "Copy code", style.ToneAuto, func() {
					intgCopyNotice(curApp, code, "Pairing code copied", p.OnNotice)
				}),
			)
		}
		body = append(body,
			kit.Hairline(t, 1),
			kit.ListRow(t, "Address", addr, ""),
			kit.ListRow(t, "Profile", prof, ""),
		)
		if keyVar := strings.TrimSpace(endpoint.GetKeyVariable()); keyVar != "" {
			body = append(body, kit.ListRow(t, "Key variable", keyVar, ""))
		}
		if p.ReachedAt == "" {
			var setURLBtn element.Node
			if p.OnNavigate != nil {
				setURLBtn = kit.SecondaryBtn("peer-invite-puburl", "Set public URL", style.ToneAuto, func() {
					p.OnClose()
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "server", Target: "server.public_url"})
				})
			}
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, "Public URL", "Not set", "Set server.public_url so remote peers can reach this host.", setURLBtn))
		}
		if lnk := caps.GetLink(); lnk != nil {
			body = append(body, kit.Hairline(t, 1))
			if lnk.GetEnabled() {
				body = append(body, kit.StatusRow(t.Success, t.FGSecondary, "Remote rooms can add this profile as a member ("+lnk.GetUrl()+")."))
			} else {
				why := strings.TrimSpace(strings.Join([]string{lnk.GetReasonWords(), lnk.GetAdvice()}, " "))
				body = append(body, kit.StatusRow(t.FGDisabled, t.FGSecondary, cmp.Or(why, "Remote rooms cannot add this profile yet.")))
			}
		}
	}

	acts = append(acts, kit.PrimaryBtn("peer-invite-done", "Done", style.Primary, p.OnClose))
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "peer-invite-modal",
		Title:    "Invite a peer",
		Subtitle: "Let another icebath server connect to this profile",
		MaxWidth: 74,
		OnClose:  p.OnClose,
		Actions:  acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})
