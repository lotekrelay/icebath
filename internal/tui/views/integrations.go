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
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	computerusev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/computeruse/v1"
	generatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/generate/v1"
	googlemeetv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1"
	nemorelayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/nemorelay/v1"
	relayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/relay/v1"
	spotifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/spotify/v1"
	teamspipelinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1"
	webv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/web/v1"
	webhooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/webhooks/v1"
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

type intData struct {
	Rev uint64

	BrowserLoaded bool
	Browser       *browserv1.StatusResponse
	BrowserSvcs   *browserv1.ServicesResponse
	BrowserErr    string

	ComputerLoaded bool
	Computer       *computerusev1.DriverStatus
	ComputerDoc    *computerusev1.DoctorResponse
	ComputerDocRun bool
	ComputerErr    string

	DesktopLoaded bool
	Desktop       *botdesktopv1.Screen
	DesktopBusy   string

	WebLoaded bool
	Web       *webv1.ListResponse
	WebErr    string

	MediaLoaded bool
	MediaImages *generatev1.ListResponse
	MediaVideos *generatev1.ListResponse
	MediaErr    string

	MeetLoaded bool
	Meet       *googlemeetv1.StatusResponse
	MeetCalls  []*googlemeetv1.Call
	MeetErr    string

	SpotifyLoaded  bool
	Spotify        *spotifyv1.PlayerResponse
	SpotifyDevices []*spotifyv1.Device
	SpotifyErr     string

	TeamsLoaded   bool
	TeamsStanding *teamspipelinev1.Standing
	TeamsJobs     []*teamspipelinev1.Job
	TeamsErr      string

	PeersLoaded bool
	Peers       *peersv1.ListResponse
	PeerChecks  map[string]*peersv1.CheckResponse
	PeersErr    string

	RelayLoaded bool
	Relay       *relayv1.StatusResponse
	NemoLoaded  bool
	Nemo        *nemorelayv1.StatusResponse
	NemoBusy    bool
}

// IntegrationsViewProps configures Browser, Web search, Virtual desktop, Computer use,
// Media generation, Model relay, Peer agents, Google Meet, Spotify, and Teams pipeline.
type IntegrationsViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	NavSeq     uint64
	OnNavigate func(nav.Route)
	OnSignIn   func(engines.SignInRequest)
	OnNotice   func(string)
}

// IntegrationsView renders all external service integrations with live SDK followers, parallel RPC loading,
// truthful error/loading states, and direct action controls.
var IntegrationsView = component.New(func(c *state.Ctx, p IntegrationsViewProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(intData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	initSec := "browser"
	switch p.InitialSec {
	case "computer", "desktop", "web", "media", "meet", "spotify", "teams", "peers", "relay":
		initSec = p.InitialSec
	}
	section, setSection := state.UseState(c, initSec)
	mediaTab, setMediaTab := state.UseState(c, "images")

	// Browser connect modal
	brConnOpen, setBrConnOpen := state.UseState(c, false)
	brConnURL, setBrConnURL := state.UseState(c, "")

	// Relay modals
	relayAddOpen, setRelayAddOpen := state.UseState(c, false)
	relayAddName, setRelayAddName := state.UseState(c, "")
	relayAddLimit, setRelayAddLimit := state.UseState(c, "")
	relayKeyShown, setRelayKeyShown := state.UseState(c, "")
	confirmRemoveClient, setConfirmRemoveClient := state.UseState(c, "")
	confirmNemoSwitch, setConfirmNemoSwitch := state.UseState[*nemorelayv1.Standing](c, nil)
	confirmRelayNotice, setConfirmRelayNotice := state.UseState(c, "")

	// Peers modals
	peerAddOpen, setPeerAddOpen := state.UseState(c, false)
	peerAddName, setPeerAddName := state.UseState(c, "")
	peerAddURL, setPeerAddURL := state.UseState(c, "")
	peerAddKey, setPeerAddKey := state.UseState(c, "")
	confirmRemovePeer, setConfirmRemovePeer := state.UseState(c, "")

	// Meet join modal
	meetJoinOpen, setMeetJoinOpen := state.UseState(c, false)
	meetJoinURL, setMeetJoinURL := state.UseState(c, "")
	meetJoinMode, setMeetJoinMode := state.UseState(c, "transcribe")

	updateData := func(fn func(*intData)) {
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
			updateData(func(d *intData) {
				d.BrowserLoaded = true
				d.ComputerLoaded = true
				d.DesktopLoaded = true
				d.WebLoaded = true
				d.MediaLoaded = true
				d.MeetLoaded = true
				d.SpotifyLoaded = true
				d.TeamsLoaded = true
				d.PeersLoaded = true
				d.RelayLoaded = true
				d.NemoLoaded = true
			})
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			var wg sync.WaitGroup

			wg.Add(1)
			go func() {
				defer wg.Done()
				if svcs.Browser == nil {
					updateData(func(d *intData) { d.BrowserLoaded = true })
					return
				}
				st, err := svcs.Browser.Status(bg, &browserv1.StatusRequest{})
				bs, _ := svcs.Browser.Services(bg, &browserv1.ServicesRequest{})
				updateData(func(d *intData) {
					d.BrowserLoaded = true
					d.Browser = st
					d.BrowserSvcs = bs
					if err != nil {
						d.BrowserErr = rt.DescribeError(err).Message
					} else {
						d.BrowserErr = ""
					}
				})
			}()

			wg.Add(1)
			go func() {
				defer wg.Done()
				if svcs.ComputerUse == nil {
					updateData(func(d *intData) { d.ComputerLoaded = true })
					return
				}
				cu, err := svcs.ComputerUse.Status(bg, &computerusev1.StatusRequest{})
				updateData(func(d *intData) {
					d.ComputerLoaded = true
					d.Computer = cu
					if err != nil {
						d.ComputerErr = rt.DescribeError(err).Message
					} else {
						d.ComputerErr = ""
					}
				})
			}()

			wg.Add(1)
			go func() {
				defer wg.Done()
				if svcs.Web == nil {
					updateData(func(d *intData) { d.WebLoaded = true })
					return
				}
				wb, err := svcs.Web.List(bg, &webv1.ListRequest{})
				updateData(func(d *intData) {
					d.WebLoaded = true
					d.Web = wb
					if err != nil {
						d.WebErr = rt.DescribeError(err).Message
					} else {
						d.WebErr = ""
					}
				})
			}()

			wg.Add(1)
			go func() {
				defer wg.Done()
				if svcs.Generate == nil {
					updateData(func(d *intData) { d.MediaLoaded = true })
					return
				}
				imgs, errImg := svcs.Generate.List(bg, &generatev1.ListRequest{Kind: generatev1.Kind_KIND_IMAGE})
				vids, errVid := svcs.Generate.List(bg, &generatev1.ListRequest{Kind: generatev1.Kind_KIND_VIDEO})
				updateData(func(d *intData) {
					d.MediaLoaded = true
					d.MediaImages = imgs
					d.MediaVideos = vids
					if errImg != nil && errVid != nil {
						d.MediaErr = rt.DescribeError(errImg).Message
					} else {
						d.MediaErr = ""
					}
				})
			}()

			wg.Add(1)
			go func() {
				defer wg.Done()
				if svcs.Meet == nil {
					updateData(func(d *intData) { d.MeetLoaded = true })
					return
				}
				mt, err := svcs.Meet.Status(bg, &googlemeetv1.NodeRequest{})
				callsResp, _ := svcs.Meet.Calls(bg, &googlemeetv1.NodeRequest{})
				updateData(func(d *intData) {
					d.MeetLoaded = true
					d.Meet = mt
					if callsResp != nil {
						d.MeetCalls = callsResp.GetCalls()
					}
					if err != nil {
						d.MeetErr = rt.DescribeError(err).Message
					} else {
						d.MeetErr = ""
					}
				})
			}()

			wg.Add(1)
			go func() {
				defer wg.Done()
				if svcs.Spotify == nil {
					updateData(func(d *intData) { d.SpotifyLoaded = true })
					return
				}
				sp, err := svcs.Spotify.Player(bg, &spotifyv1.PlayerRequest{})
				var devs []*spotifyv1.Device
				if err == nil {
					if dr, derr := svcs.Spotify.Devices(bg, &spotifyv1.DevicesRequest{}); derr == nil && dr != nil {
						devs = dr.GetDevices()
					}
				}
				updateData(func(d *intData) {
					d.SpotifyLoaded = true
					d.Spotify = sp
					d.SpotifyDevices = devs
					if err != nil {
						d.SpotifyErr = rt.DescribeError(err).Message
					} else {
						d.SpotifyErr = ""
					}
				})
			}()

			wg.Add(1)
			go func() {
				defer wg.Done()
				if svcs.Peers == nil {
					updateData(func(d *intData) { d.PeersLoaded = true })
					return
				}
				pr, err := svcs.Peers.List(bg, &peersv1.ListRequest{})
				updateData(func(d *intData) {
					d.PeersLoaded = true
					d.Peers = pr
					if err != nil {
						d.PeersErr = rt.DescribeError(err).Message
					} else {
						d.PeersErr = ""
					}
				})
			}()

			wg.Wait()
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reload()
		cli := p.Runtime.Client()
		if cli == nil {
			updateData(func(d *intData) {
				d.DesktopLoaded = true
				d.RelayLoaded = true
				d.NemoLoaded = true
				d.TeamsLoaded = true
			})
			return nil
		}
		df := cli.FollowBotDesktop(p.Runtime.Ctx(), &botdesktopv1.WatchRequest{}, func(scr *botdesktopv1.Screen) {
			updateData(func(d *intData) {
				d.DesktopLoaded = true
				d.Desktop = scr
			})
		}, icebath.FollowOptions{})
		rf := cli.FollowRelay(p.Runtime.Ctx(), &relayv1.StatusRequest{}, func(resp *relayv1.StatusResponse) {
			updateData(func(d *intData) {
				d.RelayLoaded = true
				d.Relay = resp
			})
		}, icebath.FollowOptions{})
		nf := cli.FollowNemoRelay(p.Runtime.Ctx(), &nemorelayv1.ProfileRequest{}, func(resp *nemorelayv1.StatusResponse) {
			updateData(func(d *intData) {
				d.NemoLoaded = true
				d.Nemo = resp
			})
		}, icebath.FollowOptions{})
		tf := cli.FollowTeamsPipeline(p.Runtime.Ctx(), &teamspipelinev1.JobsRequest{Limit: 12}, func(resp *teamspipelinev1.WatchResponse) {
			updateData(func(d *intData) {
				d.TeamsLoaded = true
				d.TeamsStanding = resp.GetStanding()
				d.TeamsJobs = append([]*teamspipelinev1.Job(nil), resp.GetJobs()...)
				d.TeamsErr = ""
			})
		}, icebath.FollowOptions{})

		// Also kick initial unary fallback in case a plugin service is disabled and its watch stream closes.
		svcs := p.Runtime.Services()
		if svcs != nil {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
				defer cancel()
				if svcs.Desktop != nil {
					if scr, err := svcs.Desktop.Status(bg, &botdesktopv1.StatusRequest{}); err == nil && scr != nil {
						updateData(func(d *intData) { d.DesktopLoaded = true; d.Desktop = scr })
					} else {
						updateData(func(d *intData) { d.DesktopLoaded = true })
					}
				}
				if svcs.Relay != nil {
					if rs, err := svcs.Relay.Status(bg, &relayv1.StatusRequest{}); err == nil && rs != nil {
						updateData(func(d *intData) { d.RelayLoaded = true; d.Relay = rs })
					} else {
						updateData(func(d *intData) { d.RelayLoaded = true })
					}
				}
				if svcs.NemoRelay != nil {
					if ns, err := svcs.NemoRelay.Status(bg, &nemorelayv1.ProfileRequest{}); err == nil && ns != nil {
						updateData(func(d *intData) { d.NemoLoaded = true; d.Nemo = ns })
					} else {
						updateData(func(d *intData) { d.NemoLoaded = true })
					}
				}
				if svcs.TeamsPipeline != nil {
					st, err := svcs.TeamsPipeline.Status(bg, &teamspipelinev1.ProfileRequest{})
					updateData(func(d *intData) {
						d.TeamsLoaded = true
						if err != nil {
							d.TeamsErr = rt.DescribeError(err).Message
						} else if st != nil {
							d.TeamsStanding = st.GetStanding()
						}
					})
				}
			}()
		}

		return func() {
			df.Stop()
			rf.Stop()
			nf.Stop()
			tf.Stop()
		}
	}, state.On(p.Runtime, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		setSection(initSec)
		return nil
	}, state.On(initSec, p.NavSeq))

	svcs := p.Runtime.Services()
	openSettingsBtn := func(id, label, area string) element.Node {
		if p.OnNavigate == nil {
			return nil
		}
		if label == "" {
			label = "Settings"
		}
		return kit.SecondaryBtn(id, label, style.ToneAuto, func() {
			p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: area, Target: area})
		})
	}

	var rows []element.Node
	switch section {
	case "computer":
		acts := []element.Node{kit.SecondaryBtn("cu-refresh", "Refresh", style.ToneAuto, reload)}
		if data.Computer != nil && data.Computer.GetDoctor() && svcs != nil && svcs.ComputerUse != nil {
			lbl := "Health check"
			if data.ComputerDocRun {
				lbl = "Checking..."
			}
			acts = append(acts, kit.SecondaryBtn("cu-doctor", lbl, style.ToneAuto, func() {
				if data.ComputerDocRun {
					return
				}
				updateData(func(d *intData) { d.ComputerDocRun = true })
				go func() {
					defer updateData(func(d *intData) { d.ComputerDocRun = false })
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					rep, err := svcs.ComputerUse.Doctor(bg, &computerusev1.DoctorRequest{})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
						return
					}
					updateData(func(d *intData) { d.ComputerDoc = rep })
				}()
			}))
		}
		if btn := openSettingsBtn("cu-settings", "Settings", "tools.computer_use"); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Computer use", "Local screen and input automation", acts...))
		if !data.ComputerLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking computer use driver..."))
		} else if data.ComputerErr != "" && data.Computer == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.ComputerErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if data.Computer == nil {
			rows = append(rows, kit.EmptyState(t, "Computer use unavailable", "No active screen or input automation driver reported.", nil))
		} else {
			cu := data.Computer
			driverName := cu.GetTitle()
			if driverName == "" {
				driverName = cu.GetName()
			}
			if driverName == "" {
				driverName = "System driver"
			}
			dot := t.Warning
			if cu.GetReady() {
				dot = t.Success
			} else if cu.GetProblem() != "" {
				dot = t.Danger
			}
			var metaParts []string
			if cu.GetPlatform() != "" {
				metaParts = append(metaParts, cu.GetPlatform())
			}
			if cu.GetVersion() != "" {
				metaParts = append(metaParts, cu.GetVersion())
			}
			if cu.GetSandboxed() {
				metaParts = append(metaParts, "sandboxed")
			}
			cardRows := []element.Node{
				kit.DotListRow(t, dot, driverName, strings.Join(metaParts, " · "), cu.GetProblem()),
			}
			if cu.GetProgram() != "" {
				binDot := t.FGDisabled
				if cu.GetInstalled() {
					binDot = t.Success
				}
				cardRows = append(cardRows, kit.DotListRow(t, binDot, "Backend binary", "", cu.GetProgram()))
			}
			for _, f := range cu.GetFacts() {
				fDot := t.FGDisabled
				switch f.GetState() {
				case computerusev1.FactState_FACT_STATE_GOOD:
					fDot = t.Success
				case computerusev1.FactState_FACT_STATE_BAD:
					fDot = t.Danger
				case computerusev1.FactState_FACT_STATE_UNKNOWN:
					fDot = t.Warning
				}
				cardRows = append(cardRows, kit.DotListRow(t, fDot, f.GetTitle(), f.GetValue(), f.GetFix()))
			}
			if card := kit.GroupCard(t, "Driver status", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
			if perms := cu.GetPermissions(); perms != nil && len(perms.GetPermissions()) > 0 {
				var permRows []element.Node
				for _, pmItem := range perms.GetPermissions() {
					pm := pmItem
					pDot := t.FGDisabled
					switch pm.GetState() {
					case computerusev1.PermissionState_PERMISSION_STATE_GRANTED:
						pDot = t.Success
					case computerusev1.PermissionState_PERMISSION_STATE_DENIED:
						pDot = t.Danger
					}
					desc := pm.GetAbout()
					if pm.GetHow() != "" && pm.GetState() != computerusev1.PermissionState_PERMISSION_STATE_GRANTED {
						desc = pm.GetHow()
					}
					var right []element.Node
					if pm.GetGrantable() && pm.GetState() != computerusev1.PermissionState_PERMISSION_STATE_GRANTED && svcs != nil && svcs.ComputerUse != nil {
						right = append(right, kit.PrimaryBtn("cu-grant-"+pm.GetName(), "Grant", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
								defer cancel()
								if _, err := svcs.ComputerUse.Grant(bg, &computerusev1.GrantRequest{Permission: pm.GetName()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						}))
					}
					permRows = append(permRows, kit.DotListRow(t, pDot, pm.GetTitle(), "", desc, right...))
				}
				if card := kit.GroupCard(t, "System permissions", "", nil, permRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if data.ComputerDoc != nil && len(data.ComputerDoc.GetChecks()) > 0 {
				var chkRows []element.Node
				for _, ch := range data.ComputerDoc.GetChecks() {
					cDot := t.FGSecondary
					switch ch.GetStatus() {
					case computerusev1.CheckStatus_CHECK_STATUS_PASS:
						cDot = t.Success
					case computerusev1.CheckStatus_CHECK_STATUS_WARN:
						cDot = t.Warning
					case computerusev1.CheckStatus_CHECK_STATUS_FAIL:
						cDot = t.Danger
					case computerusev1.CheckStatus_CHECK_STATUS_SKIP:
						cDot = t.FGSecondary
					}
					desc := ch.GetDetail()
					if ch.GetFix() != "" {
						if desc != "" {
							desc += " — " + ch.GetFix()
						} else {
							desc = ch.GetFix()
						}
					}
					chkRows = append(chkRows, kit.DotListRow(t, cDot, ch.GetName(), "", desc))
				}
				if card := kit.GroupCard(t, "Health checks", "", nil, chkRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "desktop":
		dk := data.Desktop
		var acts []element.Node
		if svcs != nil && svcs.Desktop != nil && dk != nil {
			verbs := dk.GetActions()
			hasVerb := func(v string) bool { return slices.Contains(verbs, v) }
			if hasVerb("start") || (!dk.GetRunning() && len(verbs) == 0 && dk.GetInstalled()) {
				lbl := "Start"
				if data.DesktopBusy == "start" {
					lbl = "Starting..."
				}
				acts = append(acts, kit.PrimaryBtn("desk-start", lbl, style.Primary, func() {
					if data.DesktopBusy != "" {
						return
					}
					updateData(func(d *intData) { d.DesktopBusy = "start" })
					go func() {
						defer updateData(func(d *intData) { d.DesktopBusy = "" })
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
						defer cancel()
						if _, err := svcs.Desktop.Start(bg, &botdesktopv1.StartRequest{}); err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
					}()
				}))
			}
			if hasVerb("stop") || (dk.GetRunning() && len(verbs) == 0) {
				lbl := "Stop"
				if data.DesktopBusy == "stop" {
					lbl = "Stopping..."
				}
				acts = append(acts, kit.SecondaryBtn("desk-stop", lbl, style.Danger, func() {
					if data.DesktopBusy != "" {
						return
					}
					updateData(func(d *intData) { d.DesktopBusy = "stop" })
					go func() {
						defer updateData(func(d *intData) { d.DesktopBusy = "" })
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
						defer cancel()
						if _, err := svcs.Desktop.Stop(bg, &botdesktopv1.StopRequest{}); err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
					}()
				}))
			}
			if hasVerb("install") {
				lbl := "Install packages"
				if data.DesktopBusy == "install" {
					lbl = "Installing..."
				}
				acts = append(acts, kit.PrimaryBtn("desk-install", lbl, style.Primary, func() {
					if data.DesktopBusy != "" {
						return
					}
					updateData(func(d *intData) { d.DesktopBusy = "install" })
					go func() {
						defer updateData(func(d *intData) { d.DesktopBusy = "" })
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
						defer cancel()
						stream, err := svcs.Desktop.Install(bg, &botdesktopv1.InstallRequest{})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						defer stream.Close()
						for {
							ev, rerr := stream.Receive()
							if rerr != nil {
								if !errors.Is(rerr, io.EOF) && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(rerr).Message)
								}
								break
							}
							if done := ev.GetDone(); done != nil {
								if done.GetReason() != "" && p.OnNotice != nil {
									p.OnNotice(done.GetReason())
								} else if done.GetCode() == 0 && p.OnNotice != nil {
									p.OnNotice("Installed virtual desktop packages")
								}
							}
						}
					}()
				}))
			}
			if hasVerb("take") {
				acts = append(acts, kit.SecondaryBtn("desk-take", "Take control", style.ToneAuto, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
						defer cancel()
						if _, err := svcs.Desktop.Take(bg, &botdesktopv1.TakeRequest{}); err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
					}()
				}))
			}
			if hasVerb("release") {
				acts = append(acts, kit.SecondaryBtn("desk-release", "Return to agent", style.ToneAuto, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
						defer cancel()
						if _, err := svcs.Desktop.Release(bg, &botdesktopv1.ReleaseRequest{}); err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
					}()
				}))
			}
		}
		if btn := openSettingsBtn("desk-settings", "Settings", "bot_desktop"); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Virtual desktop", "Isolated display for agent GUI work", acts...))
		if !data.DesktopLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking virtual desktop status..."))
		} else if dk == nil {
			rows = append(rows, kit.EmptyState(t, "Virtual desktop unavailable", "Start the virtual desktop when Linux Xvfb or a desktop sandbox is available.", nil))
		} else {
			dot := t.FGSecondary
			if dk.GetRunning() {
				dot = t.Success
			} else if dk.GetBlocker() != "" {
				dot = t.Warning
			}
			var metaParts []string
			if dk.GetRunning() && dk.GetPid() > 0 {
				metaParts = append(metaParts, fmt.Sprintf("pid %d", dk.GetPid()))
			}
			if dk.GetDisplay() != "" {
				metaParts = append(metaParts, "display "+dk.GetDisplay())
			}
			if dk.GetGeometry() != "" {
				metaParts = append(metaParts, dk.GetGeometry())
			}
			desc := dk.GetBlocker()
			if desc == "" {
				desc = dk.GetState()
			}
			cardRows := []element.Node{
				kit.DotListRow(t, dot, "Desktop runtime", strings.Join(metaParts, " · "), desc),
			}
			if dk.GetLease() != nil && dk.GetRunning() {
				holder := dk.GetLease().GetHolder()
				if holder == "" {
					holder = "agent"
				}
				cardRows = append(cardRows, kit.ListRow(t, "Control lease", holder, dk.GetLease().GetReason()))
			}
			if dk.GetSandbox() != "" || dk.GetBrowser() != "" {
				cardRows = append(cardRows, kit.ListRow(t, "Environment", dk.GetSandbox(), dk.GetBrowser()))
			}
			if len(dk.GetMissing()) > 0 {
				cardRows = append(cardRows, kit.ListRow(t, "Missing packages", "", strings.Join(dk.GetMissing(), ", ")))
			}
			if sw := dk.GetImageSwitch(); sw != nil && svcs != nil && svcs.Desktop != nil {
				cardRows = append(cardRows, kit.ListRow(t, "Sandbox image switch", fmt.Sprintf("%s → %s", sw.GetCurrentImage(), sw.GetTargetImage()),
					"Approve switching the sandbox image to include a desktop.",
					kit.PrimaryBtn("desk-sw-ok", "Switch image", style.Primary, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
							defer cancel()
							if _, err := svcs.Desktop.Switch(bg, &botdesktopv1.SwitchRequest{Approve: true}); err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
						}()
					}),
					kit.SecondaryBtn("desk-sw-keep", "Keep current", style.ToneAuto, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							if _, err := svcs.Desktop.Switch(bg, &botdesktopv1.SwitchRequest{Approve: false}); err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
						}()
					}),
				))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "web":
		isExplicit := false
		if data.Web != nil {
			for _, v := range []string{data.Web.GetBackend(), data.Web.GetSearchBackend(), data.Web.GetExtractBackend()} {
				lv := strings.ToLower(strings.TrimSpace(v))
				if lv != "" && lv != "auto" && lv != "automatic" && lv != "free" && lv != "rotate" {
					isExplicit = true
					break
				}
			}
		}
		acts := []element.Node{kit.SecondaryBtn("web-refresh", "Refresh", style.ToneAuto, reload)}
		if isExplicit && svcs != nil && svcs.Web != nil {
			acts = append(acts, kit.SecondaryBtn("web-reset-auto", "Reset to auto", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.Web.Choose(bg, &webv1.ChooseRequest{Backend: "", Use: webv1.Use_USE_BOTH})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil && resp.GetNote() != "" {
						p.OnNotice(resp.GetNote())
					}
					reload()
				}()
			}))
		}
		if btn := openSettingsBtn("web-settings", "Settings", "web"); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Web search", "Search and page extraction", acts...))
		if !data.WebLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading search backends..."))
		} else if data.WebErr != "" && data.Web == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.WebErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if data.Web == nil || len(data.Web.GetBackends()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No search backends configured", "Free fallback backends rotate automatically", nil))
		} else {
			var cardRows []element.Node
			for _, bItem := range data.Web.GetBackends() {
				b := bItem
				title := b.GetTitle()
				if title == "" {
					title = b.GetName()
				}
				dot := t.FGDisabled
				if b.GetSearching() || b.GetReading() {
					dot = t.Success
				} else if b.GetUsable() {
					dot = t.Primary
				}
				stateLbl := b.GetState()
				var right []element.Node
				if svcs != nil && svcs.Web != nil && b.GetUsable() && !(b.GetSearching() && b.GetReading()) {
					useScope := webv1.Use_USE_BOTH
					if b.GetSearch() && !b.GetExtract() {
						useScope = webv1.Use_USE_SEARCH
					} else if !b.GetSearch() && b.GetExtract() {
						useScope = webv1.Use_USE_PAGES
					}
					right = append(right, kit.SecondaryBtn("web-use-"+b.GetName(), "Use", style.ToneAuto, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							resp, err := svcs.Web.Choose(bg, &webv1.ChooseRequest{Backend: b.GetName(), Use: useScope})
							if err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							} else if p.OnNotice != nil && resp.GetNote() != "" {
								p.OnNotice(resp.GetNote())
							}
							reload()
						}()
					}))
				}
				if b.GetSection() != "" && p.OnNavigate != nil {
					secKey := b.GetSection()
					cfgLbl := "Configure"
					if strings.Contains(strings.ToLower(stateLbl), "key") {
						cfgLbl = "Add key"
					}
					right = append(right, kit.SecondaryBtn("web-cfg-"+b.GetName(), cfgLbl, style.ToneAuto, func() {
						p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: secKey, Target: secKey})
					}))
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, title, "", b.GetDescription(), right...))
			}
			if card := kit.GroupCard(t, "Backends", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "media":
		mediaSetSec := "image_gen"
		if mediaTab == "videos" {
			mediaSetSec = "video_gen"
		}
		acts := []element.Node{kit.SecondaryBtn("media-refresh", "Refresh", style.ToneAuto, reload)}
		if btn := openSettingsBtn("media-settings", "Settings", mediaSetSec); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Media generation", "Image and video generation providers", acts...))
		rows = append(rows, kit.SegmentedBar("media-tab", []kit.SegmentOption{
			{ID: "media-tab-images", Label: "Images", Value: "images"},
			{ID: "media-tab-videos", Label: "Videos", Value: "videos"},
		}, mediaTab, setMediaTab))
		if !data.MediaLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading media generators..."))
		} else if data.MediaErr != "" && data.MediaImages == nil && data.MediaVideos == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.MediaErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else {
			kind := generatev1.Kind_KIND_IMAGE
			resp := data.MediaImages
			isVideo := false
			if mediaTab == "videos" {
				kind = generatev1.Kind_KIND_VIDEO
				resp = data.MediaVideos
				isVideo = true
			}
			var cardRows []element.Node
			if isVideo && resp != nil && svcs != nil && svcs.Generate != nil {
				cardRows = append(cardRows, kit.ListRow(t, "Video generation", "", "Enable AI video generation",
					component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "media-vid-toggle", Tooltip: "Enable or disable video generation"},
							Value: state.Bind(resp.GetOn(), func(nextOn bool) {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
									defer cancel()
									res, err := svcs.Generate.Videos(bg, &generatev1.VideosRequest{On: nextOn})
									if err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									} else if p.OnNotice != nil && res.GetNote() != "" {
										p.OnNotice(res.GetNote())
									}
									reload()
								}()
							}),
						},
					}),
				))
			}
			if resp != nil {
				for _, svcItem := range resp.GetServices() {
					s := svcItem
					dot := t.FGDisabled
					switch s.GetState() {
					case generatev1.State_STATE_IN_USE:
						dot = t.Success
					case generatev1.State_STATE_READY, generatev1.State_STATE_FREE:
						dot = t.Primary
					}
					title := s.GetTitle()
					if title == "" {
						title = s.GetName()
					}
					var right []element.Node
					if svcs != nil && svcs.Generate != nil && (s.GetState() == generatev1.State_STATE_READY || s.GetState() == generatev1.State_STATE_FREE) {
						right = append(right, kit.SecondaryBtn(fmt.Sprintf("gen-use-%d-%s", kind, s.GetName()), "Use", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								res, err := svcs.Generate.Choose(bg, &generatev1.ChooseRequest{Kind: kind, Service: s.GetName()})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if p.OnNotice != nil && res.GetNote() != "" {
									p.OnNotice(res.GetNote())
								}
								reload()
							}()
						}))
					} else if p.OnNavigate != nil && (s.GetState() == generatev1.State_STATE_NEEDS_KEY || s.GetState() == generatev1.State_STATE_NOT_CONNECTED || s.GetState() == generatev1.State_STATE_NEEDS_SETUP) {
						secKey := strings.TrimSpace(s.GetSection())
						if secKey == "" {
							secKey = mediaSetSec
						}
						cfgLbl := "Configure"
						switch s.GetState() {
						case generatev1.State_STATE_NEEDS_KEY:
							cfgLbl = "Add key"
						case generatev1.State_STATE_NOT_CONNECTED:
							cfgLbl = "Connect"
						}
						isProvConnect := s.GetState() == generatev1.State_STATE_NOT_CONNECTED && strings.TrimSpace(s.GetProviderTitle()) != ""
						right = append(right, kit.SecondaryBtn(fmt.Sprintf("gen-cfg-%d-%s", kind, s.GetName()), cfgLbl, style.ToneAuto, func() {
							if isProvConnect {
								p.OnNavigate(nav.Route{View: nav.ViewModels, Section: "specs", Target: "specs"})
								return
							}
							p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: secKey, Target: secKey})
						}))
					}
					cardRows = append(cardRows, kit.DotListRow(t, dot, title, "", cleanProviderDesc(s.GetDescription()), right...))
				}
			}
			if len(cardRows) == 0 {
				cardRows = append(cardRows, component.Text("No services available", style.Style{FG: t.FGSecondary}))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "meet":
		inCall := data.Meet != nil && data.Meet.GetCall() != nil && data.Meet.GetCall().GetState() != "" && data.Meet.GetCall().GetState() != "left"
		acts := []element.Node{kit.SecondaryBtn("meet-refresh", "Refresh", style.ToneAuto, reload)}
		if svcs != nil && svcs.Meet != nil {
			if inCall {
				acts = append(acts, kit.SecondaryBtn("meet-leave", "Leave call", style.Danger, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
						defer cancel()
						resp, err := svcs.Meet.Leave(bg, &googlemeetv1.LeaveRequest{})
						if err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if p.OnNotice != nil && resp.GetSaid() != "" {
							p.OnNotice(resp.GetSaid())
						}
						reload()
					}()
				}))
			} else {
				acts = append(acts, kit.PrimaryBtn("meet-join-open", "Join call", style.Primary, func() {
					setMeetJoinURL("")
					setMeetJoinMode("transcribe")
					setMeetJoinOpen(true)
				}))
			}
		}
		if p.OnSignIn != nil {
			signLbl := "Sign in"
			if data.Meet != nil && data.Meet.GetStanding() != nil && data.Meet.GetStanding().GetSignedIn() {
				signLbl = "Re-sign in"
			}
			acts = append(acts, kit.SecondaryBtn("meet-signin", signLbl, style.ToneAuto, func() {
				p.OnSignIn(engines.SignInRequest{Kind: "tool", Name: "google_meet", Title: "Google Meet"})
			}))
		}
		if btn := openSettingsBtn("meet-settings", "Settings", "meet"); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Google Meet", "Join, transcribe, or participate in Google Meet calls", acts...))
		if !data.MeetLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking Google Meet status..."))
		} else if data.MeetErr != "" && data.Meet == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.MeetErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if data.Meet == nil {
			rows = append(rows, kit.EmptyState(t, "Google Meet unavailable", "Enable Google Meet in Settings or sign in with a Google account.", nil))
		} else {
			var cardRows []element.Node
			dot := t.FGSecondary
			if inCall {
				dot = t.Success
			}
			said := strings.TrimSpace(data.Meet.GetSaid())
			if said == "" {
				said = "Not currently in a call."
			}
			cardRows = append(cardRows, kit.DotListRow(t, dot, "Call status", "", said))
			if st := data.Meet.GetStanding(); st != nil {
				accDot := t.FGDisabled
				if st.GetSignedIn() {
					accDot = t.Success
				}
				desc := st.GetUnserved()
				if desc == "" {
					desc = st.GetDeviceMissing()
				}
				cardRows = append(cardRows, kit.DotListRow(t, accDot, "Bot identity", strings.TrimSpace(st.GetIdentity()), desc))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
			if len(data.MeetCalls) > 0 {
				var callRows []element.Node
				maxCalls := len(data.MeetCalls)
				if maxCalls > 6 {
					maxCalls = 6
				}
				for _, cl := range data.MeetCalls[:maxCalls] {
					meta := fmt.Sprintf("%d lines", cl.GetLines())
					if cl.GetJoined() != nil {
						meta += " · " + cl.GetJoined().AsTime().Local().Format("Jan 2 15:04")
					}
					callRows = append(callRows, kit.DotListRow(t, t.FGDisabled, cl.GetUrl(), meta, cl.GetSummarySaid()))
				}
				if card := kit.GroupCard(t, "Recent calls", fmt.Sprintf("%d recorded", len(data.MeetCalls)), nil, callRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "spotify":
		acts := []element.Node{kit.SecondaryBtn("spot-refresh", "Refresh", style.ToneAuto, reload)}
		if p.OnSignIn != nil {
			acts = append(acts, kit.SecondaryBtn("spot-signin", "Sign in", style.ToneAuto, func() {
				p.OnSignIn(engines.SignInRequest{Kind: "tool", Name: "spotify", Title: "Spotify"})
			}))
		}
		rows = append(rows, kit.SectionHead(t, "Spotify", "Playback control and Connect devices", acts...))
		if !data.SpotifyLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking Spotify playback..."))
		} else if data.SpotifyErr != "" && data.Spotify == nil {
			var emptyAct element.Node
			if p.OnSignIn != nil {
				emptyAct = kit.PrimaryBtn("spot-err-signin", "Sign in to Spotify", style.Primary, func() {
					p.OnSignIn(engines.SignInRequest{Kind: "tool", Name: "spotify", Title: "Spotify"})
				})
			}
			rows = append(rows, kit.EmptyState(t, "Spotify not connected", data.SpotifyErr, emptyAct))
		} else {
			dot := t.FGSecondary
			if data.Spotify != nil && data.Spotify.GetActive() {
				dot = t.Warning
				if data.Spotify.GetPlaying() {
					dot = t.Success
				}
			}
			title := "Playback"
			meta := ""
			desc := "No active Spotify playback session."
			if data.Spotify != nil && data.Spotify.GetItem() != nil {
				it := data.Spotify.GetItem()
				if it.GetName() != "" {
					title = it.GetName()
				}
				meta = it.GetBy()
				if it.GetAlbum() != "" {
					if meta != "" {
						meta += " · " + it.GetAlbum()
					} else {
						meta = it.GetAlbum()
					}
				}
				desc = ""
				if dev := data.Spotify.GetDevice(); dev != nil && dev.GetName() != "" {
					desc = "On " + dev.GetName()
					if dev.GetVolume() >= 0 {
						desc += fmt.Sprintf(" · Volume %d%%", dev.GetVolume())
					}
				}
			}
			sendSpot := func(verb string) {
				if svcs == nil || svcs.Spotify == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.Spotify.Control(bg, &spotifyv1.ControlRequest{Verb: verb})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil && resp.GetSaid() != "" {
						p.OnNotice(resp.GetSaid())
					}
					reload()
				}()
			}
			var right []element.Node
			if svcs != nil && svcs.Spotify != nil && data.Spotify != nil && data.Spotify.GetActive() {
				toggleLbl := "Play"
				if data.Spotify.GetPlaying() {
					toggleLbl = "Pause"
				}
				right = append(right,
					kit.SecondaryBtn("spot-prev", "Prev", style.ToneAuto, func() { sendSpot("previous") }),
					kit.PrimaryBtn("spot-toggle", toggleLbl, style.Primary, func() { sendSpot("toggle") }),
					kit.SecondaryBtn("spot-next", "Next", style.ToneAuto, func() { sendSpot("next") }),
				)
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil,
				kit.DotListRow(t, dot, title, meta, desc, right...),
			))
			if len(data.SpotifyDevices) > 0 {
				var devRows []element.Node
				for _, dvItem := range data.SpotifyDevices {
					dv := dvItem
					dDot := t.FGDisabled
					devMeta := dv.GetType()
					if dv.GetVolume() >= 0 {
						devMeta = fmt.Sprintf("%s · %d%%", dv.GetType(), dv.GetVolume())
					}
					if dv.GetActive() {
						dDot = t.Success
					}
					var dRight []element.Node
					if !dv.GetActive() && svcs != nil && svcs.Spotify != nil {
						dRight = append(dRight, kit.SecondaryBtn("spot-xfer-"+dv.GetId(), "Transfer", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								if _, err := svcs.Spotify.Control(bg, &spotifyv1.ControlRequest{Verb: "transfer", Device: dv.GetName()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reload()
							}()
						}))
					}
					devRows = append(devRows, kit.DotListRow(t, dDot, dv.GetName(), devMeta, "", dRight...))
				}
				if card := kit.GroupCard(t, "Devices", fmt.Sprintf("%d devices", len(devRows)), nil, devRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "teams":
		acts := []element.Node{kit.SecondaryBtn("teams-refresh", "Refresh", style.ToneAuto, reload)}
		if svcs != nil && svcs.Webhooks != nil && data.TeamsStanding != nil && data.TeamsStanding.GetEnabled() {
			acts = append(acts, kit.SecondaryBtn("teams-renew", "Renew subscriptions", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Webhooks.Renew(bg, &webhooksv1.RenewRequest{Owner: "teams_pipeline"})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil && resp.GetSaid() != "" {
						p.OnNotice(resp.GetSaid())
					}
				}()
			}))
		}
		if btn := openSettingsBtn("teams-settings", "Settings", "teams_pipeline"); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Teams pipeline", "Microsoft Teams meeting transcription and summary pipeline", acts...))
		if !data.TeamsLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading Teams pipeline status..."))
		} else if data.TeamsErr != "" && data.TeamsStanding == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.TeamsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if data.TeamsStanding == nil {
			rows = append(rows, kit.EmptyState(t, "Teams pipeline not configured", "Configure Microsoft Graph credentials and enable the Teams pipeline in Settings.", openSettingsBtn("teams-empty-cfg", "Open settings", "teams_pipeline")))
		} else {
			st := data.TeamsStanding
			dot := t.FGSecondary
			if st.GetRunning() {
				dot = t.Success
			} else if len(st.GetProblems()) > 0 {
				dot = t.Danger
			} else if st.GetEnabled() {
				dot = t.Warning
			}
			var metaParts []string
			if st.GetTenant() != "" {
				metaParts = append(metaParts, "tenant "+st.GetTenant())
			}
			if len(st.GetSubscriptions()) > 0 {
				metaParts = append(metaParts, fmt.Sprintf("%d subscriptions", len(st.GetSubscriptions())))
			}
			desc := ""
			if len(st.GetProblems()) > 0 {
				desc = strings.Join(st.GetProblems(), " ")
			} else if st.GetMissing() != "" {
				desc = "Missing: " + st.GetMissing()
			} else if st.GetDeliver() != "" {
				desc = "Delivers to " + st.GetDeliver()
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil,
				kit.DotListRow(t, dot, "Pipeline status", strings.Join(metaParts, " · "), desc),
			))
			if len(data.TeamsJobs) > 0 {
				var jobRows []element.Node
				for _, jbItem := range data.TeamsJobs {
					jb := jbItem
					jDot := t.FGDisabled
					switch jb.GetStatus() {
					case "completed":
						jDot = t.Success
					case "failed":
						jDot = t.Danger
					case "retry_scheduled":
						jDot = t.Warning
					default:
						jDot = t.Primary
					}
					title := jb.GetTitle()
					if title == "" {
						title = jb.GetId()
					}
					var jRight []element.Node
					if svcs != nil && svcs.TeamsPipeline != nil && (jb.GetStatus() == "failed" || jb.GetStatus() == "retry_scheduled") {
						jRight = append(jRight, kit.SecondaryBtn("teams-retry-"+jb.GetId(), "Retry", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
								defer cancel()
								resp, err := svcs.TeamsPipeline.Run(bg, &teamspipelinev1.RunRequest{Id: jb.GetId()})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if p.OnNotice != nil && resp.GetSaid() != "" {
									p.OnNotice(resp.GetSaid())
								}
							}()
						}))
					}
					jobRows = append(jobRows, kit.DotListRow(t, jDot, title, jb.GetStrategy(), jb.GetError(), jRight...))
				}
				if card := kit.GroupCard(t, "Meeting jobs", fmt.Sprintf("%d jobs", len(jobRows)), nil, jobRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "peers":
		count := 0
		if data.Peers != nil {
			count = len(data.Peers.GetPeers())
		}
		meta := fmt.Sprintf("%d peers", count)
		if data.Peers != nil && data.Peers.GetReachedAt() != "" {
			meta += " · Reachable at " + data.Peers.GetReachedAt()
		}
		acts := []element.Node{}
		if svcs != nil && svcs.Peers != nil {
			acts = append(acts, kit.PrimaryBtn("peers-add-open", "+ Add peer", style.Primary, func() {
				setPeerAddName("")
				setPeerAddURL("")
				setPeerAddKey("")
				setPeerAddOpen(true)
			}))
		}
		acts = append(acts, kit.SecondaryBtn("peers-refresh", "Refresh", style.ToneAuto, reload))
		if btn := openSettingsBtn("peers-settings", "Settings", "peers"); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Peer agents", meta, acts...))
		if !data.PeersLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading peer agents..."))
		} else if data.PeersErr != "" && data.Peers == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.PeersErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else if data.Peers == nil || len(data.Peers.GetPeers()) == 0 {
			rows = append(rows, kit.EmptyState(t, "No peer agents connected", "Add remote icebath instances for cross-host delegation and shared rooms.", nil))
		} else {
			var cardRows []element.Node
			for _, prItem := range data.Peers.GetPeers() {
				pr := prItem
				pDot := t.FGDisabled
				pState := ""
				desc := pr.GetNote()
				if chk := data.PeerChecks[pr.GetName()]; chk != nil {
					if chk.GetReached() {
						pDot = t.Success
						pState = fmt.Sprintf("%dms", chk.GetTook())
						if chk.GetVersion() != "" {
							pState = fmt.Sprintf("%s · %dms", chk.GetVersion(), chk.GetTook())
						}
					} else {
						pDot = t.Danger
						if chk.GetProblem() != "" {
							desc = chk.GetProblem()
						}
					}
				} else if pr.GetKeyed() {
					pDot = t.Primary
				} else {
					pDot = t.Warning
				}
				var right []element.Node
				if svcs != nil && svcs.Peers != nil {
					right = append(right,
						kit.SecondaryBtn("peer-chk-"+pr.GetName(), "Check", style.ToneAuto, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								res, err := svcs.Peers.Check(bg, &peersv1.CheckRequest{Target: pr.GetName()})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								updateData(func(d *intData) {
									if d.PeerChecks == nil {
										d.PeerChecks = map[string]*peersv1.CheckResponse{}
									}
									d.PeerChecks[pr.GetName()] = res
								})
							}()
						}),
						kit.SecondaryBtn("peer-rm-"+pr.GetName(), "Remove", style.Danger, func() {
							setConfirmRemovePeer(pr.GetName())
						}),
					)
				}
				pMeta := pr.GetUrl()
				if pState != "" {
					if pMeta != "" {
						pMeta += " · " + pState
					} else {
						pMeta = pState
					}
				}
				cardRows = append(cardRows, kit.DotListRow(t, pDot, pr.GetName(), pMeta, desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "relay":
		dot := t.FGDisabled
		relayOn := false
		listenURL := ""
		if data.Relay != nil {
			relayOn = data.Relay.GetEnabled()
			if data.Relay.GetListening() {
				dot = t.Success
				listenURL = data.Relay.GetBaseUrl()
				if listenURL == "" {
					listenURL = data.Relay.GetAddress()
				}
			} else if data.Relay.GetProblem() != "" {
				dot = t.Danger
			} else if data.Relay.GetStarting() || relayOn {
				dot = t.Warning
			}
		}
		acts := []element.Node{}
		if svcs != nil && svcs.Relay != nil {
			acts = append(acts, kit.PrimaryBtn("relay-add-client", "+ Add client", style.Primary, func() {
				setRelayAddName("")
				setRelayAddLimit("")
				setRelayAddOpen(true)
			}))
		}
		if btn := openSettingsBtn("relay-settings", "Settings", "relay"); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Model relay", "OpenAI and Anthropic compatible provider relay", acts...))
		if !data.RelayLoaded && !data.NemoLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking relay status..."))
		} else {
			relayDesc := "OpenAI-compatible local relay with per-app keys"
			if data.Relay != nil && data.Relay.GetProblem() != "" {
				relayDesc = data.Relay.GetProblem()
			} else if listenURL != "" {
				relayDesc = "Listening at " + listenURL
			}
			saveLocalRelay := func(on, consented bool) {
				cli := p.Runtime.Client()
				if cli == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					_, err := cli.SaveSettings(bg, icebath.SettingsSave{
						Values:    []icebath.SettingValue{{Key: "relay.enabled", Value: on}},
						Consented: consented,
					})
					if err != nil {
						desc := rt.DescribeError(err)
						if desc.NeedsConsent && on {
							notice := ""
							if data.Relay != nil {
								notice = strings.TrimSpace(data.Relay.GetNotice())
							}
							if notice == "" {
								notice = desc.Message
							}
							setConfirmRelayNotice(notice)
							return
						}
						if p.OnNotice != nil {
							p.OnNotice(desc.Message)
						}
						return
					}
					reload()
				}()
			}
			var relayRight []element.Node
			if p.Runtime.Client() != nil {
				relayRight = append(relayRight, component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "relay-local-toggle", Tooltip: "Enable or disable local relay"},
						Value: state.Bind(relayOn, func(next bool) {
							if next && data.Relay != nil && strings.TrimSpace(data.Relay.GetNotice()) != "" {
								setConfirmRelayNotice(strings.TrimSpace(data.Relay.GetNotice()))
								return
							}
							saveLocalRelay(next, false)
						}),
					},
				}))
			}
			_ = dot
			cardRows := []element.Node{
				kit.ListRow(t, "Local relay", "", relayDesc, relayRight...),
			}
			if data.Nemo != nil && data.Nemo.GetStanding() != nil {
				st := data.Nemo.GetStanding()
				desc := st.GetWhy()
				if desc == "" {
					desc = st.GetUnsupported()
				}
				if desc == "" {
					desc = st.GetPluginsSaid()
				}
				if !st.GetOn() && strings.Contains(strings.ToLower(desc), "is off") {
					desc = "No plugins active for this profile"
				}
				var nRight []element.Node
				if svcs != nil && svcs.NemoRelay != nil && st.GetUnsupported() == "" {
					stCopy := st
					nRight = append(nRight, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{
								ID:       "nemo-switch",
								Tooltip:  "Enable or disable NeMo relay",
								Disabled: data.NemoBusy,
							},
							Value: state.Bind(st.GetOn(), func(bool) {
								if data.NemoBusy {
									return
								}
								setConfirmNemoSwitch(stCopy)
							}),
						},
					}))
				}
				cardRows = append(cardRows, kit.ListRow(t, "NeMo relay", "", desc, nRight...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
			if data.Relay != nil && len(data.Relay.GetClients()) > 0 {
				var cliRows []element.Node
				for _, clItem := range data.Relay.GetClients() {
					cl := clItem
					var mParts []string
					mParts = append(mParts, fmt.Sprintf("%d requests", cl.GetRequests()))
					if cl.GetLimit() > 0 {
						mParts = append(mParts, fmt.Sprintf("%d rpm limit", cl.GetLimit()))
					}
					if cl.GetCost() > 0 {
						mParts = append(mParts, fmt.Sprintf("$%.2f", cl.GetCost()))
					}
					var cRight []element.Node
					if svcs != nil && svcs.Relay != nil {
						cRight = append(cRight, kit.SecondaryBtn("relay-rm-"+cl.GetName(), "Remove", style.Danger, func() {
							setConfirmRemoveClient(cl.GetName())
						}))
					}
					cliRows = append(cliRows, kit.ListRow(t, cl.GetName(), strings.Join(mParts, " · "), "", cRight...))
				}
				if card := kit.GroupCard(t, "Relay clients", fmt.Sprintf("%d clients", len(cliRows)), nil, cliRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	default:
		dot := t.FGDisabled
		epDesc := "Attach to a running Chromium DevTools URL"
		if data.Browser != nil && data.Browser.GetConnected() {
			dot = t.Success
			if u := strings.TrimSpace(data.Browser.GetUrl()); u != "" {
				epDesc = "Attached to " + u
			} else {
				epDesc = "Attached to Chromium DevTools endpoint"
			}
		}
		headActs := []element.Node{
			kit.SecondaryBtn("br-refresh", "Refresh", style.ToneAuto, reload),
		}
		if btn := openSettingsBtn("br-settings", "Settings", "browser"); btn != nil {
			headActs = append(headActs, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Browser", "Local and cloud browsers", headActs...))
		if !data.BrowserLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking browser connection..."))
		} else if data.BrowserErr != "" && data.Browser == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.BrowserErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else {
			var connActs []element.Node
			if svcs != nil && svcs.Browser != nil {
				if data.Browser != nil && data.Browser.GetConnected() {
					connActs = append(connActs, kit.SecondaryBtn("br-disc", "Disconnect", style.Danger, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							if _, err := svcs.Browser.Disconnect(bg, &browserv1.DisconnectRequest{}); err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							reload()
						}()
					}))
				} else {
					connActs = append(connActs, kit.SecondaryBtn("br-conn-open", "Connect", style.Primary, func() {
						setBrConnURL("")
						setBrConnOpen(true)
					}))
				}
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil,
				kit.DotListRow(t, dot, "DevTools endpoint", "", epDesc, connActs...),
			))
			if data.BrowserSvcs != nil && len(data.BrowserSvcs.GetServices()) > 0 {
				var svcRows []element.Node
				for _, bsItem := range data.BrowserSvcs.GetServices() {
					bs := bsItem
					bDot := t.FGDisabled
					if bs.GetChosen() || bs.GetReady() {
						bDot = t.Success
					}
					var bRight []element.Node
					if bs.GetSection() != "" && p.OnNavigate != nil {
						secKey := bs.GetSection()
						cfgLbl := "Configure"
						if strings.Contains(strings.ToLower(bs.GetState()), "key") {
							cfgLbl = "Add key"
						}
						bRight = append(bRight, kit.SecondaryBtn("br-svc-cfg-"+bs.GetName(), cfgLbl, style.ToneAuto, func() {
							p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: secKey, Target: secKey})
						}))
					}
					desc := cleanProviderDesc(bs.GetAbout())
					if strings.EqualFold(bs.GetName(), "local") || strings.EqualFold(bs.GetTitle(), "local") {
						desc = "A local internet browser on this device"
					}
					svcRows = append(svcRows, kit.DotListRow(t, bDot, bs.GetTitle(), "", desc, bRight...))
				}
				if card := kit.GroupCard(t, "Browser providers", "", nil, svcRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}
	}

	items := []kit.SegmentOption{
		{ID: "int-browser", Label: "Browser", Value: "browser"},
		{ID: "int-web", Label: "Web search", Value: "web"},
		{ID: "int-desktop", Label: "Virtual desktop", Value: "desktop"},
		{ID: "int-computer", Label: "Computer use", Value: "computer"},
		{ID: "int-media", Label: "Media generation", Value: "media"},
		{ID: "int-relay", Label: "Model relay", Value: "relay"},
		{ID: "int-peers", Label: "Peer agents", Value: "peers"},
		{ID: "int-meet", Label: "Google Meet", Value: "meet"},
		{ID: "int-spotify", Label: "Spotify", Value: "spotify"},
		{ID: "int-teams", Label: "Teams pipeline", Value: "teams"},
	}

	var overlays []element.Node
	if brConnOpen {
		submitBrConn := func() {
			if svcs == nil || svcs.Browser == nil {
				return
			}
			urlStr := strings.TrimSpace(brConnURL)
			setBrConnOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
				defer cancel()
				stream, err := svcs.Browser.Connect(bg, &browserv1.ConnectRequest{Url: urlStr})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				defer stream.Close()
				var note string
				for {
					ev, rerr := stream.Receive()
					if rerr != nil {
						if !errors.Is(rerr, io.EOF) && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(rerr).Message)
						}
						break
					}
					if conn := ev.GetConnected(); conn != nil && conn.GetNote() != "" {
						note = conn.GetNote()
					}
				}
				if note != "" && p.OnNotice != nil {
					p.OnNotice(note)
				}
				reload()
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "br-conn-modal",
			Title:    "Connect browser",
			Subtitle: "Leave blank to attach to the default local debugging port",
			MaxWidth: 60,
			OnClose:  func() { setBrConnOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("br-conn-cancel", "Cancel", style.ToneAuto, func() { setBrConnOpen(false) }),
				kit.PrimaryBtn("br-conn-submit", "Connect", style.Primary, submitBrConn),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("CDP endpoint URL (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "br-conn-url", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(brConnURL, setBrConnURL),
						},
						Placeholder: "http://127.0.0.1:9222",
						OnSubmit:    func(string) { submitBrConn() },
					},
				}),
			),
		))
	}

	if relayAddOpen {
		submitClient := func() {
			name := strings.TrimSpace(relayAddName)
			if name == "" || svcs == nil || svcs.Relay == nil {
				return
			}
			lim, _ := strconv.Atoi(strings.TrimSpace(relayAddLimit))
			setRelayAddOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				resp, err := svcs.Relay.AddClient(bg, &relayv1.AddClientRequest{Name: name, Limit: int32(lim)})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				if key := strings.TrimSpace(resp.GetKey()); key != "" {
					setRelayKeyShown(key)
				}
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "relay-add-modal",
			Title:    "Add relay client",
			Subtitle: "Generate an API key for an external app to call icebath's providers",
			MaxWidth: 60,
			OnClose:  func() { setRelayAddOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("relay-add-cancel", "Cancel", style.ToneAuto, func() { setRelayAddOpen(false) }),
				kit.PrimaryBtn("relay-add-submit", "Create key", style.Primary, submitClient),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Client name", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "relay-add-name", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(relayAddName, setRelayAddName),
						},
						Placeholder: "e.g. cursor, zed, local-script",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Requests per minute limit (optional, 0 = unlimited)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "relay-add-limit", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(relayAddLimit, setRelayAddLimit),
						},
						Placeholder: "0",
						OnSubmit:    func(string) { submitClient() },
					},
				}),
			),
		))
	}

	if relayKeyShown != "" {
		key := relayKeyShown
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "relay-key-modal",
			Title:    "Relay API key",
			Subtitle: "Shown once — copy this key into your client application now",
			MaxWidth: 64,
			OnClose:  func() { setRelayKeyShown("") },
			Actions: []element.Node{
				kit.SecondaryBtn("relay-key-copy", "Copy key", style.ToneAuto, func() {
					if curApp != nil {
						_ = curApp.Clipboard().Write(key)
					}
					if p.OnNotice != nil {
						p.OnNotice("Relay API key copied")
					}
				}),
				kit.PrimaryBtn("relay-key-done", "Done", style.Primary, func() { setRelayKeyShown("") }),
			},
		},
			component.Box(component.Props{Width: style.Full, Elevation: style.Flat, Padding: style.Edges{Top: 1, Bottom: 1, Left: 2, Right: 2}},
				component.Text(key, style.Style{FG: t.FG, Attrs: style.Bold, TextWrap: style.WrapWord}),
			),
		))
	}

	if confirmRemoveClient != "" {
		clName := confirmRemoveClient
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "relay-rm-confirm",
			Title:        "Remove relay client " + clName + "?",
			Message:      "Invalidates this client's API key immediately.",
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemoveClient("") },
			OnConfirm: func() {
				setConfirmRemoveClient("")
				if svcs == nil || svcs.Relay == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Relay.RemoveClient(bg, &relayv1.ClientRequest{Name: clName}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Removed relay client " + clName)
					}
				}()
			},
		}))
	}

	if confirmRelayNotice != "" {
		noticeTxt := confirmRelayNotice
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "relay-enable-confirm",
			Title:        "Enable local relay?",
			Message:      noticeTxt,
			ConfirmLabel: "Enable",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setConfirmRelayNotice("") },
			OnConfirm: func() {
				setConfirmRelayNotice("")
				cli := p.Runtime.Client()
				if cli == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := cli.SaveSettings(bg, icebath.SettingsSave{
						Values:    []icebath.SettingValue{{Key: "relay.enabled", Value: true}},
						Consented: true,
					}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					reload()
				}()
			},
		}))
	}

	if confirmNemoSwitch != nil {
		st := confirmNemoSwitch
		nextOn := !st.GetOn()
		title := "Enable NeMo relay?"
		btnLbl := "Enable"
		if !nextOn {
			title = "Disable NeMo relay?"
			btnLbl = "Disable"
		}
		msg := st.GetConfirm()
		if msg == "" {
			msg = st.GetWarning()
		}
		if msg == "" {
			msg = "Switch NeMo Relay plugin runtime state for this profile."
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "nemo-switch-confirm",
			Title:        title,
			Message:      msg,
			ConfirmLabel: btnLbl,
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setConfirmNemoSwitch(nil) },
			OnConfirm: func() {
				setConfirmNemoSwitch(nil)
				if svcs == nil || svcs.NemoRelay == nil {
					return
				}
				updateData(func(d *intData) { d.NemoBusy = true })
				go func() {
					defer updateData(func(d *intData) { d.NemoBusy = false })
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 3*time.Minute)
					defer cancel()
					stream, err := svcs.NemoRelay.Switch(bg, &nemorelayv1.SwitchRequest{On: nextOn})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					defer stream.Close()
					var lastLine string
					for {
						ev, rerr := stream.Receive()
						if rerr != nil {
							if !errors.Is(rerr, io.EOF) && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(rerr).Message)
							}
							break
						}
						if ev.GetLine() != "" {
							lastLine = ev.GetLine()
						}
					}
					if lastLine != "" && p.OnNotice != nil {
						p.OnNotice(lastLine)
					}
				}()
			},
		}))
	}

	if peerAddOpen {
		submitPeer := func() {
			name := strings.TrimSpace(peerAddName)
			urlStr := strings.TrimSpace(peerAddURL)
			if name == "" || urlStr == "" || svcs == nil || svcs.Peers == nil {
				return
			}
			key := strings.TrimSpace(peerAddKey)
			setPeerAddOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
				defer cancel()
				_, err := svcs.Peers.Save(bg, &peersv1.SaveRequest{
					Peer: &peersv1.Peer{Name: name, Url: urlStr},
					Key:  key,
				})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					p.OnNotice("Saved peer " + name)
				}
				reload()
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "peer-add-modal",
			Title:    "Add peer agent",
			Subtitle: "Connect another icebath server for delegation and shared rooms",
			MaxWidth: 62,
			OnClose:  func() { setPeerAddOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("peer-add-cancel", "Cancel", style.ToneAuto, func() { setPeerAddOpen(false) }),
				kit.PrimaryBtn("peer-add-submit", "Save peer", style.Primary, submitPeer),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Peer name", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "peer-add-name", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(peerAddName, setPeerAddName),
						},
						Placeholder: "e.g. build-box",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Server URL", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "peer-add-url", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(peerAddURL, setPeerAddURL),
						},
						Placeholder: "https://peer.internal:8443",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("API key (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "peer-add-key", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(peerAddKey, setPeerAddKey),
						},
						Placeholder: "Remote profile API key",
						OnSubmit:    func(string) { submitPeer() },
					},
					Mask: '•',
				}),
			),
		))
	}

	if confirmRemovePeer != "" {
		prName := confirmRemovePeer
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "peer-rm-confirm",
			Title:        "Remove peer " + prName + "?",
			Message:      "Removes this peer and its stored API key from the profile.",
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemovePeer("") },
			OnConfirm: func() {
				setConfirmRemovePeer("")
				if svcs == nil || svcs.Peers == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Peers.Remove(bg, &peersv1.RemoveRequest{Name: prName}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Removed peer " + prName)
					}
					reload()
				}()
			},
		}))
	}

	if meetJoinOpen {
		submitJoin := func() {
			urlStr := strings.TrimSpace(meetJoinURL)
			if urlStr == "" || svcs == nil || svcs.Meet == nil {
				return
			}
			mode := meetJoinMode
			setMeetJoinOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
				defer cancel()
				resp, err := svcs.Meet.Join(bg, &googlemeetv1.JoinRequest{Url: urlStr, Mode: mode})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil && resp.GetSaid() != "" {
					p.OnNotice(resp.GetSaid())
				}
				reload()
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "meet-join-modal",
			Title:    "Join Google Meet call",
			Subtitle: "Send the bot to join and transcribe or speak in a call",
			MaxWidth: 62,
			OnClose:  func() { setMeetJoinOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("meet-join-cancel", "Cancel", style.ToneAuto, func() { setMeetJoinOpen(false) }),
				kit.PrimaryBtn("meet-join-submit", "Join call", style.Primary, submitJoin),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Meeting URL", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "meet-join-url", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(meetJoinURL, setMeetJoinURL),
						},
						Placeholder: "https://meet.google.com/abc-defg-hij",
						OnSubmit:    func(string) { submitJoin() },
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Participation mode", style.Style{FG: t.FGSecondary}),
				kit.SegmentedBar("meet-mode", []kit.SegmentOption{
					{ID: "meet-mode-transcribe", Label: "Transcribe", Value: "transcribe"},
					{ID: "meet-mode-speak", Label: "Speak", Value: "speak"},
				}, meetJoinMode, setMeetJoinMode),
			),
		))
	}

	wb := kit.SidebarWorkbench(t, "int-split", p.Viewport, "Integrations", items, section, setSection, nil, kit.ScrollBody(false, rows...))
	if len(overlays) == 0 {
		return wb
	}
	children := append([]element.Node{wb}, overlays...)
	return component.Box(component.Props{Width: style.Full, Height: style.Full}, children...)
})

// cleanProviderDesc removes redundant "requires an API key" / "using an ... API key" clauses
// that repeat the adjacent Add key / Connect button.
func cleanProviderDesc(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if idx := strings.Index(low, " that use your "); idx > 0 && strings.Contains(low[idx:], "api key") {
		rest := strings.TrimSpace(s[idx+len(" that use your "):])
		if kIdx := strings.Index(strings.ToLower(rest), " api key"); kIdx > 0 {
			prov := strings.TrimSpace(rest[:kIdx])
			if prov != "" {
				s = strings.TrimSpace(s[:idx]) + " powered by " + prov
				low = strings.ToLower(s)
			}
		}
	}
	for _, pat := range []string{", requires ", " requires ", " using an ", " using a ", " using your "} {
		if idx := strings.Index(low, pat); idx > 0 {
			tail := low[idx:]
			if strings.Contains(tail, "api key") || strings.Contains(tail, "key") || strings.Contains(tail, "sign-in") || strings.Contains(tail, "token") {
				s = strings.TrimSpace(s[:idx])
				low = strings.ToLower(s)
			}
		}
	}
	return strings.TrimRight(s, " ,;.")
}
