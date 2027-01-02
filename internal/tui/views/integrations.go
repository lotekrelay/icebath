package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"path"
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

	BrowserLoaded    bool
	Browser          *browserv1.StatusResponse
	BrowserSvcs      *browserv1.ServicesResponse
	BrowserSvcsErr   string
	BrowserErr       string
	BrowserConnBusy  bool
	BrowserConnLines []string

	BrowserInstalled    *browserv1.InstalledResponse
	BrowserInstalledErr string

	ComputerLoaded bool
	Computer       *computerusev1.DriverStatus
	ComputerDoc    *computerusev1.DoctorResponse
	ComputerDocRun bool
	ComputerErr    string

	ComputerDrivers   *computerusev1.DriversResponse
	ComputerPerms     *computerusev1.DriverPermissions
	ComputerPermsBusy bool

	DesktopLoaded       bool
	DesktopStreamEvents int
	Desktop             *botdesktopv1.Screen
	DesktopErr          string
	DesktopBusy         string
	DesktopCmd          string
	DesktopLine         string
	DesktopLines        []string
	DesktopPassID       string

	WebLoaded bool
	Web       *webv1.ListResponse
	WebErr    string

	MediaLoaded       bool
	MediaImages       *generatev1.ListResponse
	MediaVideos       *generatev1.ListResponse
	MediaImgErr       string
	MediaVidErr       string
	MediaRecent       []recentImage
	MediaRecentVideos []recentImage
	MediaGen          *mediaGen

	MeetLoaded   bool
	Meet         *googlemeetv1.StatusResponse
	MeetCalls    []*googlemeetv1.Call
	MeetCallsErr string
	MeetErr      string

	SpotifyLoaded     bool
	Spotify           *spotifyv1.PlayerResponse
	SpotifyDevices    []*spotifyv1.Device
	SpotifyDevicesErr string
	SpotifyErr        string

	TeamsLoaded   bool
	TeamsStanding *teamspipelinev1.Standing
	TeamsJobs     []*teamspipelinev1.Job
	TeamsErr      string

	PeersLoaded bool
	Peers       *peersv1.ListResponse
	PeerChecks  map[string]*peersv1.CheckResponse
	PeersErr    string
	PeerRuns    []*peersv1.StartedRun

	RelayLoaded     bool
	Relay           *relayv1.StatusResponse
	RelayErr        string
	NemoLoaded      bool
	Nemo            *nemorelayv1.StatusResponse
	NemoErr         string
	NemoBusy        bool
	NemoSwitchLines []string
}

// IntegrationsViewProps configures Browser, Web search, Virtual desktop, Computer use,
// Media generation, Model relay, Peer agents, Google Meet, Spotify, and Teams pipeline.
type IntegrationsViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	Argument   string
	Target     string
	NavSeq     uint64
	RefreshRev int
	Embedded   bool
	InlineFlow bool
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
	case "computer", "desktop", "web", "media", "meet", "spotify", "teams", "peers", "relay", "meetings_peers":
		initSec = p.InitialSec
	default:
		if p.Target == "nemorelay" {
			initSec = "relay"
		}
	}
	initMediaTab := "images"
	if p.Target == "videos" {
		initMediaTab = "videos"
	}
	section, setSection := state.UseState(c, initSec)
	mediaTab, setMediaTab := state.UseState(c, initMediaTab)

	// Browser connect modal
	brConnOpen, setBrConnOpen := state.UseState(c, false)
	brConnURL, setBrConnURL := state.UseState(c, "")
	confirmCloseBrowser, setConfirmCloseBrowser := state.UseState[*browserv1.Program](c, nil)

	// Desktop and media dialogs
	deskShotOpen, setDeskShotOpen := state.UseState(c, false)
	confirmDeskStop, setConfirmDeskStop := state.UseState(c, false)
	confirmDeskStopForce, setConfirmDeskStopForce := state.UseState(c, false)
	confirmDeskInstall, setConfirmDeskInstall := state.UseState(c, false)
	genOpen, setGenOpen := state.UseState(c, false)
	genModelsFor, setGenModelsFor := state.UseState[*generatev1.Service](c, nil)
	genPreview, setGenPreview := state.UseState[*recentImage](c, nil)

	// Relay modals
	relayAddOpen, setRelayAddOpen := state.UseState(c, false)
	relayAddName, setRelayAddName := state.UseState(c, "")
	relayAddLimit, setRelayAddLimit := state.UseState(c, "")
	relayAddErr, setRelayAddErr := state.UseState(c, "")
	relayAddAllProvs, setRelayAddAllProvs := state.UseState(c, true)
	relayAddProvs, setRelayAddProvs := state.UseState[map[string]bool](c, nil)
	relayKeyShown, setRelayKeyShown := state.UseState(c, "")
	confirmRemoveClient, setConfirmRemoveClient := state.UseState(c, "")
	confirmNemoSwitch, setConfirmNemoSwitch := state.UseState[*nemorelayv1.Standing](c, nil)
	confirmRelayNotice, setConfirmRelayNotice := state.UseState(c, "")
	nemoOffConsent, setNemoOffConsent := state.UseState[*intgNemoOffConsent](c, nil)
	relayModelsOpen, setRelayModelsOpen := state.UseState(c, false)
	relayEdit, setRelayEdit := state.UseState[*relayv1.Client](c, nil)
	confirmRenewClient, setConfirmRenewClient := state.UseState(c, "")
	nemoPluginsOpen, setNemoPluginsOpen := state.UseState(c, false)

	// Peers modals
	peerAddOpen, setPeerAddOpen := state.UseState(c, false)
	peerAddEdit, setPeerAddEdit := state.UseState(c, false)
	peerAddName, setPeerAddName := state.UseState(c, "")
	peerAddURL, setPeerAddURL := state.UseState(c, "")
	peerAddProfile, setPeerAddProfile := state.UseState(c, "")
	peerAddNote, setPeerAddNote := state.UseState(c, "")
	peerAddKey, setPeerAddKey := state.UseState(c, "")
	peerAddCode, setPeerAddCode := state.UseState(c, "")
	peerAddCodeErr, setPeerAddCodeErr := state.UseState(c, "")
	peerInviteOpen, setPeerInviteOpen := state.UseState(c, false)
	confirmRemovePeer, setConfirmRemovePeer := state.UseState[*peersv1.Peer](c, nil)
	peerRunTarget, setPeerRunTarget := state.UseState(c, "")
	peerRunSession, setPeerRunSession := state.UseState(c, "")
	peerRunOpen, setPeerRunOpen := state.UseState[*peersv1.StartedRun](c, nil)
	confirmForgetRun, setConfirmForgetRun := state.UseState[*peersv1.StartedRun](c, nil)

	// Meet state & join modal
	meetNode, setMeetNode := state.UseState(c, "")
	meetShowAll, setMeetShowAll := state.UseState(c, false)
	meetJoinOpen, setMeetJoinOpen := state.UseState(c, false)
	meetJoinURL, setMeetJoinURL := state.UseState(c, "")
	meetJoinMode, setMeetJoinMode := state.UseState(c, "transcribe")
	meetJoinName, setMeetJoinName := state.UseState(c, "")
	meetJoinDur, setMeetJoinDur := state.UseState(c, "")
	meetJoinHeaded, setMeetJoinHeaded := state.UseState(c, "default")
	meetJoinSummary, setMeetJoinSummary := state.UseState(c, "default")
	meetJoinDeliver, setMeetJoinDeliver := state.UseState(c, "")
	meetSay, setMeetSay := state.UseState(c, "")
	meetTranscript, setMeetTranscript := state.UseState(c, "")

	// Spotify & Teams extra state
	spotPlayQuery, setSpotPlayQuery := state.UseState(c, "")
	teamsJobOpen, setTeamsJobOpen := state.UseState(c, "")
	teamsToggleConsent, setTeamsToggleConsent := state.UseState(c, "")

	updateData := func(fn func(*intData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reloadStreams := func() {
		svcs := p.Runtime.Services()
		if svcs == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			if svcs.Desktop != nil {
				scr, err := svcs.Desktop.Status(bg, &botdesktopv1.StatusRequest{})
				updateData(func(d *intData) {
					d.DesktopLoaded = true
					if err != nil {
						d.DesktopErr = rt.DescribeError(err).Message
					} else {
						d.Desktop = scr
						d.DesktopErr = ""
					}
				})
			}
			if svcs.Relay != nil {
				rs, err := svcs.Relay.Status(bg, &relayv1.StatusRequest{})
				updateData(func(d *intData) {
					d.RelayLoaded = true
					if err != nil {
						d.RelayErr = rt.DescribeError(err).Message
					} else {
						d.Relay = rs
						d.RelayErr = ""
					}
				})
			}
			if svcs.NemoRelay != nil {
				ns, err := svcs.NemoRelay.Status(bg, &nemorelayv1.ProfileRequest{})
				updateData(func(d *intData) {
					d.NemoLoaded = true
					if err != nil {
						d.NemoErr = rt.DescribeError(err).Message
					} else {
						d.Nemo = ns
						d.NemoErr = ""
					}
				})
			}
			if svcs.TeamsPipeline != nil {
				st, err := svcs.TeamsPipeline.Status(bg, &teamspipelinev1.ProfileRequest{})
				jb, jerr := svcs.TeamsPipeline.Jobs(bg, &teamspipelinev1.JobsRequest{Limit: 12})
				updateData(func(d *intData) {
					d.TeamsLoaded = true
					if err != nil {
						d.TeamsErr = rt.DescribeError(err).Message
					} else if st != nil {
						d.TeamsStanding = st.GetStanding()
						d.TeamsErr = ""
					}
					if jerr == nil && jb != nil {
						d.TeamsJobs = append([]*teamspipelinev1.Job(nil), jb.GetJobs()...)
					}
				})
			}
		}()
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
		targetNode := meetNode
		sec := section
		needAll := !p.Embedded
		needBrowser := needAll || sec == "browser"
		needComputer := needAll || sec == "computer"
		needWeb := needAll || sec == "web"
		needMedia := needAll || sec == "media"
		needMeet := needAll || sec == "meet" || sec == "meetings_peers"
		needSpotify := needAll || sec == "spotify"
		needPeers := needAll || sec == "peers" || sec == "meetings_peers"
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			var wg sync.WaitGroup

			if needBrowser {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if svcs.Browser == nil {
						updateData(func(d *intData) { d.BrowserLoaded = true })
						return
					}
					st, err := svcs.Browser.Status(bg, &browserv1.StatusRequest{})
					bs, berr := svcs.Browser.Services(bg, &browserv1.ServicesRequest{})
					updateData(func(d *intData) {
						d.BrowserLoaded = true
						d.Browser = st
						d.BrowserSvcs = bs
						if err != nil {
							d.BrowserErr = rt.DescribeError(err).Message
						} else {
							d.BrowserErr = ""
						}
						if berr != nil {
							d.BrowserSvcsErr = rt.DescribeError(berr).Message
						} else {
							d.BrowserSvcsErr = ""
						}
					})
				}()

				if svcs.Browser != nil {
					wg.Add(1)
					go func() {
						defer wg.Done()
						inst, err := svcs.Browser.Installed(bg, &browserv1.InstalledRequest{})
						updateData(func(d *intData) {
							d.BrowserInstalled = inst
							if err != nil {
								d.BrowserInstalledErr = rt.DescribeError(err).Message
							} else {
								d.BrowserInstalledErr = ""
							}
						})
					}()
				}
			}

			if needComputer {
				if svcs.ComputerUse != nil {
					wg.Add(1)
					go func() {
						defer wg.Done()
						if drv, err := svcs.ComputerUse.Drivers(bg, &computerusev1.DriversRequest{}); err == nil {
							updateData(func(d *intData) { d.ComputerDrivers = drv })
						}
					}()
				}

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
			}

			if needWeb {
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
			}

			if needMedia {
				if svcs.Generate != nil {
					wg.Add(1)
					go func() {
						defer wg.Done()
						recent := loadRecentImages(bg, svcs, 6)
						recentVids := intgLoadRecentVideos(bg, svcs, 6)
						updateData(func(d *intData) {
							d.MediaRecent = recent
							d.MediaRecentVideos = recentVids
						})
					}()
				}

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
						if errImg != nil {
							d.MediaImgErr = rt.DescribeError(errImg).Message
						} else {
							d.MediaImgErr = ""
						}
						if errVid != nil {
							d.MediaVidErr = rt.DescribeError(errVid).Message
						} else {
							d.MediaVidErr = ""
						}
					})
				}()
			}

			if needMeet {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if svcs.Meet == nil {
						updateData(func(d *intData) { d.MeetLoaded = true })
						return
					}
					mt, err := svcs.Meet.Status(bg, &googlemeetv1.NodeRequest{Node: targetNode})
					callsResp, cerr := svcs.Meet.Calls(bg, &googlemeetv1.NodeRequest{Node: targetNode})
					updateData(func(d *intData) {
						d.MeetLoaded = true
						d.Meet = mt
						if callsResp != nil {
							d.MeetCalls = callsResp.GetCalls()
						} else {
							d.MeetCalls = nil
						}
						if cerr != nil {
							d.MeetCallsErr = rt.DescribeError(cerr).Message
						} else {
							d.MeetCallsErr = ""
						}
						if err != nil {
							d.MeetErr = rt.DescribeError(err).Message
						} else {
							d.MeetErr = ""
						}
					})
				}()
			}

			if needSpotify {
				wg.Add(1)
				go func() {
					defer wg.Done()
					if svcs.Spotify == nil {
						updateData(func(d *intData) { d.SpotifyLoaded = true })
						return
					}
					sp, err := svcs.Spotify.Player(bg, &spotifyv1.PlayerRequest{})
					var devs []*spotifyv1.Device
					var devErr string
					if err == nil {
						if dr, derr := svcs.Spotify.Devices(bg, &spotifyv1.DevicesRequest{}); derr != nil {
							devErr = rt.DescribeError(derr).Message
						} else if dr != nil {
							devs = dr.GetDevices()
						}
					}
					updateData(func(d *intData) {
						d.SpotifyLoaded = true
						d.Spotify = sp
						d.SpotifyDevices = devs
						d.SpotifyDevicesErr = devErr
						if err != nil {
							d.SpotifyErr = rt.DescribeError(err).Message
						} else {
							d.SpotifyErr = ""
						}
					})
				}()
			}

			if needPeers {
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
			}

			wg.Wait()
		}()
	}

	// Reset profile-scoped state only when switching runtime/profile (never when changing sections).
	state.UseEffect(c, func() state.Cleanup {
		updateData(func(d *intData) {
			d.BrowserConnBusy = false
			d.BrowserConnLines = nil
			d.BrowserSvcsErr = ""
			d.ComputerDoc = nil
			d.ComputerPerms = nil
			d.Desktop = nil
			d.DesktopStreamEvents = 0
			d.DesktopErr = ""
			d.DesktopCmd = ""
			d.DesktopLine = ""
			d.DesktopLines = nil
			d.DesktopPassID = ""
			d.MediaGen = nil
			d.MediaRecent = nil
			d.MediaRecentVideos = nil
			d.MeetCalls = nil
			d.MeetCallsErr = ""
			d.SpotifyDevices = nil
			d.SpotifyDevicesErr = ""
			d.TeamsStanding = nil
			d.TeamsJobs = nil
			d.TeamsErr = ""
			d.PeerChecks = nil
			d.PeerRuns = nil
			d.Relay = nil
			d.RelayErr = ""
			d.Nemo = nil
			d.NemoErr = ""
			d.NemoSwitchLines = nil
		})
		setMeetNode("")
		setMeetShowAll(false)
		setMeetTranscript("")
		setPeerRunOpen(nil)
		setTeamsJobOpen("")
		return nil
	}, state.On(p.Runtime, shellSnap.Profile))

	// Gate live SDK followers strictly on the active section to avoid 5 concurrent streams on unrelated tabs.
	state.UseEffect(c, func() state.Cleanup {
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
		var stops []func()
		if section == "desktop" {
			df := cli.FollowBotDesktop(p.Runtime.Ctx(), &botdesktopv1.WatchRequest{}, func(scr *botdesktopv1.Screen) {
				updateData(func(d *intData) {
					d.DesktopLoaded = true
					d.DesktopStreamEvents++
					d.Desktop = scr
					d.DesktopErr = ""
				})
			}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
				if ev.Kind == icebath.FollowEnded && ev.Err != nil {
					updateData(func(d *intData) {
						d.DesktopLoaded = true
						if d.Desktop == nil {
							d.DesktopErr = rt.DescribeError(ev.Err).Message
						}
					})
				}
			}})
			stops = append(stops, df.Stop)
		}
		if section == "relay" {
			rf := cli.FollowRelay(p.Runtime.Ctx(), &relayv1.StatusRequest{}, func(resp *relayv1.StatusResponse) {
				updateData(func(d *intData) {
					d.RelayLoaded = true
					d.Relay = resp
					d.RelayErr = ""
				})
			}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
				if ev.Kind == icebath.FollowEnded && ev.Err != nil {
					updateData(func(d *intData) {
						d.RelayLoaded = true
						if d.Relay == nil {
							d.RelayErr = rt.DescribeError(ev.Err).Message
						}
					})
				}
			}})
			nf := cli.FollowNemoRelay(p.Runtime.Ctx(), &nemorelayv1.ProfileRequest{}, func(resp *nemorelayv1.StatusResponse) {
				updateData(func(d *intData) {
					d.NemoLoaded = true
					d.Nemo = resp
					d.NemoErr = ""
				})
			}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
				if ev.Kind == icebath.FollowEnded && ev.Err != nil {
					updateData(func(d *intData) {
						d.NemoLoaded = true
						if d.Nemo == nil {
							d.NemoErr = rt.DescribeError(ev.Err).Message
						}
					})
				}
			}})
			stops = append(stops, rf.Stop, nf.Stop)
		}
		if section == "teams" || section == "meetings_peers" {
			tf := cli.FollowTeamsPipeline(p.Runtime.Ctx(), &teamspipelinev1.JobsRequest{Limit: 12}, func(resp *teamspipelinev1.WatchResponse) {
				updateData(func(d *intData) {
					d.TeamsLoaded = true
					d.TeamsStanding = resp.GetStanding()
					d.TeamsJobs = append([]*teamspipelinev1.Job(nil), resp.GetJobs()...)
					d.TeamsErr = ""
				})
			}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
				if ev.Kind == icebath.FollowEnded && ev.Err != nil {
					updateData(func(d *intData) {
						d.TeamsLoaded = true
						if d.TeamsStanding == nil {
							d.TeamsErr = rt.DescribeError(ev.Err).Message
						}
					})
				}
			}})
			stops = append(stops, tf.Stop)
		}
		if section == "peers" || section == "meetings_peers" {
			pf := cli.FollowPeerRuns(p.Runtime.Ctx(), &peersv1.WatchRunsRequest{}, func(ch icebath.ListChange[peersv1.StartedRun]) {
				updateData(func(d *intData) { d.PeerRuns = applyPeerRun(d.PeerRuns, ch) })
			}, icebath.FollowOptions{})
			stops = append(stops, pf.Stop)
		}

		// Initial unary fallback only fills fields for the active section.
		svcs := p.Runtime.Services()
		if svcs != nil {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
				defer cancel()
				if section == "desktop" && svcs.Desktop != nil {
					if scr, err := svcs.Desktop.Status(bg, &botdesktopv1.StatusRequest{}); err == nil && scr != nil {
						updateData(func(d *intData) {
							d.DesktopLoaded = true
							if d.DesktopStreamEvents < 2 {
								d.Desktop = scr
							}
						})
					} else {
						updateData(func(d *intData) { d.DesktopLoaded = true })
					}
				}
				if section == "relay" && svcs.Relay != nil {
					if rs, err := svcs.Relay.Status(bg, &relayv1.StatusRequest{}); err == nil && rs != nil {
						updateData(func(d *intData) {
							d.RelayLoaded = true
							if d.Relay == nil {
								d.Relay = rs
							}
						})
					} else {
						updateData(func(d *intData) { d.RelayLoaded = true })
					}
				}
				if section == "relay" && svcs.NemoRelay != nil {
					if ns, err := svcs.NemoRelay.Status(bg, &nemorelayv1.ProfileRequest{}); err == nil && ns != nil {
						updateData(func(d *intData) {
							d.NemoLoaded = true
							if d.Nemo == nil {
								d.Nemo = ns
							}
						})
					} else {
						updateData(func(d *intData) { d.NemoLoaded = true })
					}
				}
				if (section == "teams" || section == "meetings_peers") && svcs.TeamsPipeline != nil {
					st, err := svcs.TeamsPipeline.Status(bg, &teamspipelinev1.ProfileRequest{})
					updateData(func(d *intData) {
						d.TeamsLoaded = true
						if d.TeamsStanding != nil {
							return
						}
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
			for _, stop := range stops {
				stop()
			}
		}
	}, state.On(p.Runtime, shellSnap.Profile, section))

	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, shellSnap.Profile, p.RefreshRev, meetNode, section))

	state.UseEffect(c, func() state.Cleanup {
		setSection(initSec)
		if p.Target == "videos" {
			setMediaTab("videos")
		} else if p.Target == "images" {
			setMediaTab("images")
		}
		return nil
	}, state.On(initSec, initMediaTab, p.NavSeq))

	// Poll Spotify playback while active on the Spotify tab.
	spotTick := time.Duration(0)
	if section == "spotify" && data.Spotify != nil && data.Spotify.GetActive() {
		spotTick = 5 * time.Second
	}
	state.UseInterval(c, spotTick, func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Spotify == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			sp, err := svcs.Spotify.Player(bg, &spotifyv1.PlayerRequest{})
			if err != nil {
				return
			}
			var devs []*spotifyv1.Device
			var devErr string
			if dr, derr := svcs.Spotify.Devices(bg, &spotifyv1.DevicesRequest{}); derr != nil {
				devErr = rt.DescribeError(derr).Message
			} else if dr != nil {
				devs = dr.GetDevices()
			}
			updateData(func(d *intData) {
				d.Spotify = sp
				d.SpotifyDevices = devs
				d.SpotifyDevicesErr = devErr
				d.SpotifyErr = ""
			})
		}()
	})

	// Poll Google Meet while viewing the Meet tab and in a call.
	meetInCall := data.Meet != nil && data.Meet.GetCall() != nil && data.Meet.GetCall().GetState() != "" && data.Meet.GetCall().GetState() != "left"
	meetTick := time.Duration(0)
	if (section == "meet" || section == "meetings_peers") && meetInCall {
		meetTick = 4 * time.Second
	}
	state.UseInterval(c, meetTick, func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Meet == nil {
			return
		}
		node := meetNode
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			mt, err := svcs.Meet.Status(bg, &googlemeetv1.NodeRequest{Node: node})
			if err != nil {
				return
			}
			callsResp, cerr := svcs.Meet.Calls(bg, &googlemeetv1.NodeRequest{Node: node})
			updateData(func(d *intData) {
				d.Meet = mt
				if callsResp != nil {
					d.MeetCalls = callsResp.GetCalls()
				}
				if cerr != nil {
					d.MeetCallsErr = rt.DescribeError(cerr).Message
				} else {
					d.MeetCallsErr = ""
				}
			})
		}()
	})

	svcs := p.Runtime.Services()
	openSettingsBtn := func(id, label, area string) element.Node {
		if p.OnNavigate == nil {
			return nil
		}
		if label == "" {
			label = "Settings"
		}
		return kit.SecondaryBtn(id, label, style.ToneAuto, func() {
			p.OnNavigate(nav.ResolveConfigRoute(area, area))
		})
	}

	var rows []element.Node
	renderSection := func(sec string) {
		switch sec {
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
		if svcs != nil && svcs.ComputerUse != nil && data.Computer != nil {
			lbl := "Permissions"
			if data.ComputerPermsBusy {
				lbl = "Checking..."
			}
			acts = append(acts, kit.SecondaryBtn("cu-perms", lbl, style.ToneAuto, func() {
				if data.ComputerPermsBusy {
					return
				}
				updateData(func(d *intData) { d.ComputerPermsBusy = true })
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					res, err := svcs.ComputerUse.Permissions(bg, &computerusev1.PermissionsRequest{})
					updateData(func(d *intData) {
						d.ComputerPermsBusy = false
						if err == nil {
							d.ComputerPerms = res
						}
					})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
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
			perms := data.ComputerPerms
			if perms == nil {
				perms = cu.GetPermissions()
			}
			if len(perms.GetPermissions()) > 0 || data.ComputerPerms != nil {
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
								res, err := svcs.ComputerUse.Grant(bg, &computerusev1.GrantRequest{
									Permission: pm.GetName(),
									RequestId:  rand.Text(),
								})
								if err != nil {
									if p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
									return
								}
								if res != nil {
									updateData(func(d *intData) { d.ComputerPerms = res })
									if res.GetProblem() != "" && p.OnNotice != nil {
										p.OnNotice(res.GetProblem())
									}
								}
								reload()
							}()
						}))
					}
					permRows = append(permRows, kit.DotListRow(t, pDot, pm.GetTitle(), "", desc, right...))
				}
				if perms.GetProblem() != "" {
					permRows = append(permRows, component.Col(component.Props{Width: style.Full, Gap: 0},
						component.Text(perms.GetProblem(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
						kit.TextOrNil(strings.Join(perms.GetFixes(), " "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
					))
				} else if len(permRows) == 0 {
					permRows = append(permRows, component.Text("No permissions required", style.Style{FG: t.FGSecondary}))
				}
				if card := kit.GroupCard(t, "System permissions", "", nil, permRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if drv := data.ComputerDrivers; drv != nil && len(drv.GetDrivers()) > 0 {
				var drvRows []element.Node
				for _, drItem := range drv.GetDrivers() {
					dr := drItem
					dDot := t.FGDisabled
					meta := "built-in"
					if !dr.GetBuiltin() {
						meta = dr.GetExtension()
					}
					if !dr.GetAvailable() {
						meta += " · unavailable"
					}
					var right []element.Node
					if dr.GetName() == drv.GetSelected() {
						dDot = t.Success
						if !dr.GetAvailable() {
							dDot = t.Warning
						}
					} else {
						right = append(right, kit.SecondaryBtn("cu-driver-"+dr.GetName(), "Use", style.ToneAuto, func() {
							cli := p.Runtime.Client()
							if cli == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								res, err := cli.SaveSettings(bg, icebath.SettingsSave{
									Values: []icebath.SettingValue{{Key: "tools.computer_use.backend", Value: dr.GetName()}},
								})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if p.OnNotice != nil && res != nil && res.Note != "" {
									p.OnNotice(res.Note)
								}
								reload()
							}()
						}))
					}
					drvRows = append(drvRows, kit.DotListRow(t, dDot, dr.GetTitle(), meta, dr.GetAbout(), right...))
				}
				if card := kit.GroupCard(t, "Drivers", "", nil, drvRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if doc := data.ComputerDoc; doc != nil {
				var chkRows []element.Node
				vDot := t.FGSecondary
				vLbl := doc.GetReported()
				switch doc.GetVerdict() {
				case computerusev1.Verdict_VERDICT_OK:
					vDot = t.Success
					vLbl = cmp.Or(vLbl, "OK")
				case computerusev1.Verdict_VERDICT_DEGRADED:
					vDot = t.Warning
					vLbl = cmp.Or(vLbl, "Degraded")
				case computerusev1.Verdict_VERDICT_FAILED:
					vDot = t.Danger
					vLbl = cmp.Or(vLbl, "Failed")
				case computerusev1.Verdict_VERDICT_UNAVAILABLE:
					vDot = t.Danger
					vLbl = cmp.Or(vLbl, "Unavailable")
				}
				var vMeta []string
				if v := doc.GetProgramVersion(); v != "" {
					vMeta = append(vMeta, v)
				}
				if doc.GetVersionMismatch() && doc.GetReportVersion() != "" {
					vMeta = append(vMeta, "report "+doc.GetReportVersion()+" (version mismatch)")
				}
				if env := doc.GetEnvironment(); env != nil {
					var eBits []string
					if env.GetWaylandDisplay() != "" {
						mode := "Wayland " + env.GetWaylandDisplay()
						if env.GetNativeWayland() {
							mode += " (native)"
						}
						eBits = append(eBits, mode)
					}
					if env.GetX11Display() != "" {
						eBits = append(eBits, "X11 "+env.GetX11Display())
					}
					if len(eBits) > 0 {
						vMeta = append(vMeta, strings.Join(eBits, ", "))
					}
				}
				if vLbl != "" || doc.GetProblem() != "" || len(vMeta) > 0 {
					vDesc := doc.GetProblem()
					if len(doc.GetFixes()) > 0 {
						if vDesc != "" {
							vDesc += " — " + strings.Join(doc.GetFixes(), " ")
						} else {
							vDesc = strings.Join(doc.GetFixes(), " ")
						}
					}
					chkRows = append(chkRows, kit.DotListRow(t, vDot, "Verdict: "+cmp.Or(vLbl, "unknown"), strings.Join(vMeta, " · "), vDesc))
				}
				if doc.GetSynthesized() && doc.GetSynthesizedReason() != "" {
					chkRows = append(chkRows, component.Text(doc.GetSynthesizedReason(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				for _, ch := range doc.GetChecks() {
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
		acts := []element.Node{kit.SecondaryBtn("desk-refresh", "Refresh", style.ToneAuto, reloadStreams)}
		humanLease := dk != nil && dk.GetRunning() && dk.GetLease() != nil && dk.GetLease().GetHolder() != "" && dk.GetLease().GetHolder() != "agent"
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
					setConfirmDeskStopForce(humanLease)
					setConfirmDeskStop(true)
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
					setConfirmDeskInstall(true)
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
			} else if humanLease {
				acts = append(acts, kit.SecondaryBtn("desk-release-force", "Force return", style.Warning, func() {
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
						defer cancel()
						if _, err := svcs.Desktop.Release(bg, &botdesktopv1.ReleaseRequest{Force: true}); err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
					}()
				}))
			}
		}
		if svcs != nil && svcs.Desktop != nil && slices.Contains(dk.GetActions(), "shot") {
			acts = append(acts, kit.SecondaryBtn("desk-shot", "Screenshot", style.ToneAuto, func() { setDeskShotOpen(true) }))
		}
		if btn := openSettingsBtn("desk-settings", "Settings", "bot_desktop"); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Virtual desktop", "Isolated display for agent GUI work", acts...))
		if !data.DesktopLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking virtual desktop status..."))
		} else if data.DesktopErr != "" && dk == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(data.DesktopErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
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
			if data.DesktopBusy == "install" || data.DesktopLine != "" || len(data.DesktopLines) > 0 {
				logText := data.DesktopLine
				if len(data.DesktopLines) > 0 {
					tail := data.DesktopLines
					if len(tail) > 8 {
						tail = tail[len(tail)-8:]
					}
					logText = strings.Join(tail, "\n")
					if data.DesktopLine != "" && (len(tail) == 0 || tail[len(tail)-1] != data.DesktopLine) {
						logText += "\n" + data.DesktopLine
					}
				}
				cardRows = append(cardRows, kit.ListRow(t, "Package install", data.DesktopCmd, logText))
			}
			if sw := dk.GetImageSwitch(); sw != nil && svcs != nil && svcs.Desktop != nil {
				cardRows = append(cardRows, kit.ListRow(t, "Sandbox image switch", fmt.Sprintf("%s → %s", sw.GetCurrentImage(), sw.GetTargetImage()),
					"Approve switching the sandbox image to include a desktop.",
					kit.PrimaryBtn("desk-sw-ok", "Switch image", style.Primary, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
							defer cancel()
							if _, err := svcs.Desktop.Switch(bg, &botdesktopv1.SwitchRequest{Approve: true, RequestId: rand.Text()}); err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
						}()
					}),
					kit.SecondaryBtn("desk-sw-keep", "Keep current", style.ToneAuto, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
							defer cancel()
							if _, err := svcs.Desktop.Switch(bg, &botdesktopv1.SwitchRequest{Approve: false, RequestId: rand.Text()}); err != nil && p.OnNotice != nil {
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
		chooseWeb := func(backend string, use webv1.Use, plan string) {
			if svcs == nil || svcs.Web == nil {
				return
			}
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				resp, err := svcs.Web.Choose(bg, &webv1.ChooseRequest{Backend: backend, Use: use, Plan: plan})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil && resp.GetNote() != "" {
					p.OnNotice(resp.GetNote())
				}
				reload()
			}()
		}
		isExplicit := false
		if data.Web != nil {
			for _, v := range []string{data.Web.GetBackend(), data.Web.GetSearchBackend(), data.Web.GetExtractBackend()} {
				lv := strings.ToLower(strings.TrimSpace(v))
				if lv != "" && lv != "auto" && lv != "automatic" && lv != "rotate" {
					isExplicit = true
					break
				}
			}
		}
		acts := []element.Node{kit.SecondaryBtn("web-refresh", "Refresh", style.ToneAuto, reload)}
		if svcs != nil && svcs.Web != nil && data.Web != nil {
			if data.Web.GetFree() && !strings.EqualFold(data.Web.GetBackend(), "free") {
				acts = append(acts, kit.SecondaryBtn("web-use-free", "Free only", style.ToneAuto, func() {
					chooseWeb("free", webv1.Use_USE_BOTH, "")
				}))
			}
			if isExplicit {
				acts = append(acts, kit.SecondaryBtn("web-reset-auto", "Reset to auto", style.ToneAuto, func() {
					chooseWeb("", webv1.Use_USE_BOTH, "")
				}))
			}
		}
		if btn := openSettingsBtn("web-settings", "Settings", "web"); btn != nil {
			acts = append(acts, btn)
		}
		sub := "Search and page extraction"
		if data.Web != nil && strings.TrimSpace(data.Web.GetServing()) != "" {
			sub = strings.TrimSpace(data.Web.GetServing())
		}
		rows = append(rows, kit.SectionHead(t, "Web search", sub, acts...))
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
				title := cmp.Or(b.GetTitle(), b.GetName())
				dot := t.FGDisabled
				if b.GetSearching() || b.GetReading() {
					dot = t.Success
				} else if b.GetUsable() {
					dot = t.Primary
				}
				stateLbl := b.GetState()
				var metaBits []string
				if stateLbl != "" {
					metaBits = append(metaBits, stateLbl)
				}
				if b.GetSearching() && b.GetReading() {
					metaBits = append(metaBits, "search + pages")
				} else if b.GetSearching() {
					metaBits = append(metaBits, "search")
				} else if b.GetReading() {
					metaBits = append(metaBits, "pages")
				}
				if tier := b.GetTier(); tier != "" && tier != "auto" {
					metaBits = append(metaBits, tier+" plan")
				}
				var right []element.Node
				if svcs != nil && svcs.Web != nil && b.GetUsable() {
					needsUse := (b.GetSearch() && !b.GetSearching()) || (b.GetExtract() && !b.GetReading())
					if needsUse {
						useScope := webv1.Use_USE_BOTH
						if b.GetSearch() && !b.GetExtract() {
							useScope = webv1.Use_USE_SEARCH
						} else if !b.GetSearch() && b.GetExtract() {
							useScope = webv1.Use_USE_PAGES
						}
						if b.GetSearch() && b.GetExtract() {
							var splitOpts []kit.SplitOption
							if !b.GetSearching() {
								splitOpts = append(splitOpts, kit.SplitOption{
									ID:    "search",
									Label: "Search only",
									Run:   func() { chooseWeb(b.GetName(), webv1.Use_USE_SEARCH, "") },
								})
							}
							if !b.GetReading() {
								splitOpts = append(splitOpts, kit.SplitOption{
									ID:    "pages",
									Label: "Pages only",
									Run:   func() { chooseWeb(b.GetName(), webv1.Use_USE_PAGES, "") },
								})
							}
							for _, plItem := range b.GetPlans() {
								pl := plItem
								if pl.GetTier() != "" && pl.GetTier() != b.GetTier() {
									splitOpts = append(splitOpts, kit.SplitOption{
										ID:    "plan-" + pl.GetTier(),
										Label: "Plan: " + cmp.Or(pl.GetTitle(), pl.GetTier()),
										Run:   func() { chooseWeb(b.GetName(), webv1.Use_USE_UNSPECIFIED, pl.GetTier()) },
									})
								}
							}
							if len(splitOpts) > 0 {
								right = append(right, kit.SplitButton(kit.SplitButtonProps{
									ID:        "web-use-" + b.GetName(),
									Label:     "Use",
									Tone:      style.ToneAuto,
									OnDefault: func() { chooseWeb(b.GetName(), useScope, "") },
									Options:   splitOpts,
								}))
							} else {
								right = append(right, kit.SecondaryBtn("web-use-"+b.GetName(), "Use", style.ToneAuto, func() {
									chooseWeb(b.GetName(), useScope, "")
								}))
							}
						} else {
							right = append(right, kit.SecondaryBtn("web-use-"+b.GetName(), "Use", style.ToneAuto, func() {
								chooseWeb(b.GetName(), useScope, "")
							}))
						}
					} else if len(b.GetPlans()) > 1 {
						var planOpts []kit.SplitOption
						for _, plItem := range b.GetPlans() {
							pl := plItem
							if pl.GetTier() != "" && pl.GetTier() != b.GetTier() {
								planOpts = append(planOpts, kit.SplitOption{
									ID:    "plan-" + pl.GetTier(),
									Label: cmp.Or(pl.GetTitle(), pl.GetTier()),
									Run:   func() { chooseWeb(b.GetName(), webv1.Use_USE_UNSPECIFIED, pl.GetTier()) },
								})
							}
						}
						if b.GetTier() != "" && b.GetTier() != "auto" {
							planOpts = append(planOpts, kit.SplitOption{
								ID:    "plan-auto",
								Label: "Auto plan",
								Run:   func() { chooseWeb(b.GetName(), webv1.Use_USE_UNSPECIFIED, "auto") },
							})
						}
						if len(planOpts) > 0 {
							right = append(right, kit.SplitButton(kit.SplitButtonProps{
								ID:        "web-plan-" + b.GetName(),
								Label:     "Plan",
								Tone:      style.ToneAuto,
								OnDefault: nil,
								Options:   planOpts,
							}))
						}
					}
				}
				if b.GetSection() != "" && p.OnNavigate != nil {
					secKey := b.GetSection()
					cfgLbl := "Configure"
					if strings.Contains(strings.ToLower(stateLbl), "key") {
						cfgLbl = "Add key"
					}
					right = append(right, kit.SecondaryBtn("web-cfg-"+b.GetName(), cfgLbl, style.ToneAuto, func() {
						p.OnNavigate(nav.ResolveConfigRoute(secKey, secKey))
					}))
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, title, strings.Join(metaBits, " · "), b.GetDescription(), right...))
			}
			if card := kit.GroupCard(t, "Backends", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}

	case "media":
		mediaSetSec := "image_gen"
		kind := generatev1.Kind_KIND_IMAGE
		resp := data.MediaImages
		kindErr := data.MediaImgErr
		isVideo := false
		if mediaTab == "videos" {
			mediaSetSec = "video_gen"
			kind = generatev1.Kind_KIND_VIDEO
			resp = data.MediaVideos
			kindErr = data.MediaVidErr
			isVideo = true
		}
		acts := []element.Node{kit.SecondaryBtn("media-refresh", "Refresh", style.ToneAuto, reload)}
		if !isVideo && svcs != nil && svcs.Generate != nil && data.MediaImages.GetServing() != "" {
			lbl := "Generate image"
			if data.MediaGen != nil && data.MediaGen.Busy {
				lbl = "Generating..."
			}
			acts = append([]element.Node{kit.PrimaryBtn("gen-img-open", lbl, style.Primary, func() { setGenOpen(true) })}, acts...)
		}
		if svcs != nil && svcs.Generate != nil && resp != nil && strings.TrimSpace(resp.GetChosen()) != "" {
			acts = append(acts, kit.SecondaryBtn("media-reset-auto", "Reset to auto", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					res, err := svcs.Generate.Choose(bg, &generatev1.ChooseRequest{Kind: kind, Service: ""})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil && res.GetNote() != "" {
						p.OnNotice(res.GetNote())
					}
					reload()
				}()
			}))
		}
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
		} else if kindErr != "" && resp == nil {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(kindErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		} else {
			if resp != nil && strings.TrimSpace(resp.GetHindrance()) != "" {
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0,
					component.Text(resp.GetHindrance(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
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
					title := cmp.Or(s.GetTitle(), s.GetName())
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
						isProvConnect := s.GetState() == generatev1.State_STATE_NOT_CONNECTED && (strings.TrimSpace(s.GetProviderKind()) != "" || strings.TrimSpace(s.GetProviderTitle()) != "")
						provTarget := cmp.Or(strings.TrimSpace(s.GetProviderKind()), "providers")
						right = append(right, kit.SecondaryBtn(fmt.Sprintf("gen-cfg-%d-%s", kind, s.GetName()), cfgLbl, style.ToneAuto, func() {
							if isProvConnect {
								p.OnNavigate(nav.SettingsRoute(nav.SettingsIntegrations, "providers", provTarget, ""))
								return
							}
							p.OnNavigate(nav.ResolveConfigRoute(secKey, secKey))
						}))
					}
					if svcs != nil && svcs.Generate != nil && s.GetModelSetting() != "" && dot != t.FGDisabled {
						right = append([]element.Node{kit.SecondaryBtn(fmt.Sprintf("gen-models-%d-%s", kind, s.GetName()), "Models", style.ToneAuto, func() {
							setGenModelsFor(s)
						})}, right...)
					}
					desc := cleanProviderDesc(s.GetDescription())
					if len(s.GetNotes()) > 0 {
						noteStr := strings.Join(s.GetNotes(), " ")
						if desc != "" {
							desc += " · " + noteStr
						} else {
							desc = noteStr
						}
					}
					cardRows = append(cardRows, kit.DotListRow(t, dot, title, s.GetWords(), desc, right...))
				}
			}
			if len(cardRows) == 0 {
				cardRows = append(cardRows, component.Text("No services available", style.Style{FG: t.FGSecondary}))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
			if !isVideo && len(data.MediaRecent) > 0 {
				var recRows []element.Node
				for i, riItem := range data.MediaRecent {
					ri := riItem
					title := firstLine(ri.Prompt, 60)
					if title == "" {
						title = path.Base(ri.Path)
					}
					recRows = append(recRows, kit.ListRow(t, title, ri.Time.Local().Format("Jan 2 15:04"), ri.Title,
						kit.SecondaryBtn(fmt.Sprintf("gen-recent-%d", i), "View", style.ToneAuto, func() { setGenPreview(&ri) }),
					))
				}
				if card := kit.GroupCard(t, "Recent images", "", nil, recRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if isVideo && len(data.MediaRecentVideos) > 0 {
				var recRows []element.Node
				for i, rvItem := range data.MediaRecentVideos {
					rv := rvItem
					title := firstLine(rv.Prompt, 60)
					if title == "" {
						title = path.Base(rv.Path)
					}
					recRows = append(recRows, kit.ListRow(t, title, rv.Time.Local().Format("Jan 2 15:04"), rv.Path,
						kit.SecondaryBtn(fmt.Sprintf("gen-vid-copy-%d", i), "Copy path", style.ToneAuto, func() {
							intgCopyNotice(curApp, rv.Path, "Video path copied", p.OnNotice)
						}),
					))
				}
				if card := kit.GroupCard(t, "Recent videos", "", nil, recRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "meet":
		inCall := meetInCall
		acts := []element.Node{kit.SecondaryBtn("meet-refresh", "Refresh", style.ToneAuto, reload)}
		if svcs != nil && svcs.Meet != nil {
			if inCall {
				acts = append(acts, kit.SecondaryBtn("meet-leave", "Leave call", style.Danger, func() {
					node := meetNode
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
						defer cancel()
						resp, err := svcs.Meet.Leave(bg, &googlemeetv1.LeaveRequest{Node: node, RequestId: rand.Text()})
						if err != nil && p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if p.OnNotice != nil && resp.GetSaid() != "" {
							p.OnNotice(resp.GetSaid())
						}
						reload()
					}()
				}))
			} else {
				openJoin := func() {
					setMeetJoinURL("")
					setMeetJoinMode("transcribe")
					setMeetJoinName("")
					setMeetJoinDur("")
					setMeetJoinHeaded("default")
					setMeetJoinSummary("default")
					setMeetJoinDeliver("")
					setMeetJoinOpen(true)
				}
				if section == "meetings_peers" {
					acts = append(acts, kit.SecondaryBtn("meet-join-open", "Join call", style.ToneAuto, openJoin))
				} else {
					acts = append(acts, kit.PrimaryBtn("meet-join-open", "Join call", style.Primary, openJoin))
				}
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
		if st := data.Meet.GetStanding(); st != nil && len(st.GetPeers()) > 0 {
			nodeOpts := []component.Choice[string]{
				{Item: component.Item{Label: "This computer"}, Value: ""},
				{Item: component.Item{Label: "Auto (active peer)"}, Value: "auto"},
			}
			for _, peerName := range st.GetPeers() {
				nodeOpts = append(nodeOpts, component.Choice[string]{Item: component.Item{Label: "Peer: " + peerName}, Value: peerName})
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil,
				kit.ListRow(t, "Target node", "", "Choose where the Meet bot runs",
					component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "meet-node-select", Width: style.Cells(26), Elevation: -1},
							Value: state.Bind(meetNode, setMeetNode),
						},
						Choices: component.Choices[string]{Options: nodeOpts},
					}),
				),
			))
		}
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
			callMeta := ""
			if data.Meet.GetNode() != "" {
				callMeta = "on " + data.Meet.GetNode()
			}
			var callRight []element.Node
			if call := data.Meet.GetCall(); call.GetId() != "" && svcs != nil && svcs.Meet != nil {
				callRight = append(callRight, kit.SecondaryBtn("meet-transcript", "Transcript", style.ToneAuto, func() { setMeetTranscript(call.GetId()) }))
			}
			cardRows = append(cardRows, kit.DotListRow(t, dot, "Call status", callMeta, said, callRight...))
			if data.Meet.GetCall() != nil && data.Meet.GetCall().GetState() == "in_call" && data.Meet.GetCall().GetMode() == "speak" && svcs != nil && svcs.Meet != nil {
				submitSay := func() {
					text := strings.TrimSpace(meetSay)
					if text == "" {
						return
					}
					node := meetNode
					go func() {
						bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
						defer cancel()
						resp, err := svcs.Meet.Say(bg, &googlemeetv1.SayRequest{Node: node, Text: text, RequestId: rand.Text()})
						if err != nil {
							if p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
							return
						}
						setMeetSay("")
						if p.OnNotice != nil && resp.GetSaid() != "" {
							p.OnNotice(resp.GetSaid())
						}
					}()
				}
				cardRows = append(cardRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						kit.AutoTextArea(kit.AutoTextAreaProps{
							ID:            "meet-say-text",
							Value:         state.Bind(meetSay, setMeetSay),
							Placeholder:   "Text to speak in the call",
							MinRows:       1,
							MaxRows:       4,
							SubmitOnEnter: true,
							InModal:       false,
							OnSubmit:      func(string) { submitSay() },
						}),
					),
					kit.SecondaryBtn("meet-say", "Speak", style.Primary, submitSay),
				))
			}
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
			if st := data.Meet.GetStanding(); st != nil && len(st.GetFollowed()) > 0 {
				var folRows []element.Node
				for _, fl := range st.GetFollowed() {
					fDot := t.Primary
					if fl.GetProblem() != "" {
						fDot = t.Warning
					}
					folRows = append(folRows, kit.DotListRow(t, fDot, cmp.Or(fl.GetUrl(), fl.GetId()), "peer "+fl.GetPeer(), fl.GetProblem()))
				}
				if card := kit.GroupCard(t, "Tracked peer calls", kit.Plural(len(folRows), "call", "calls"), nil, folRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if data.MeetCallsErr != "" {
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text("Could not load recorded calls: "+data.MeetCallsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			} else if len(data.MeetCalls) > 0 {
				var callRows []element.Node
				maxCalls := len(data.MeetCalls)
				if !meetShowAll && maxCalls > 6 {
					maxCalls = 6
				}
				for _, clItem := range data.MeetCalls[:maxCalls] {
					cl := clItem
					meta := kit.Plural(int(cl.GetLines()), "line", "lines")
					if cl.GetJoined() != nil {
						meta += " · " + cl.GetJoined().AsTime().Local().Format("Jan 2 15:04")
					}
					var trRight []element.Node
					if svcs != nil && svcs.Meet != nil {
						trRight = append(trRight, kit.SecondaryBtn("meet-transcript-"+cl.GetId(), "Transcript", style.ToneAuto, func() { setMeetTranscript(cl.GetId()) }))
					}
					callRows = append(callRows, kit.DotListRow(t, t.FGDisabled, cl.GetUrl(), meta, cl.GetSummarySaid(), trRight...))
				}
				var callHeadAct element.Node
				if len(data.MeetCalls) > 6 {
					lbl := fmt.Sprintf("Show all (%d)", len(data.MeetCalls))
					if meetShowAll {
						lbl = "Show fewer"
					}
					callHeadAct = kit.PlainBtn("meet-calls-toggle", lbl, t.Primary, false, func() { setMeetShowAll(!meetShowAll) })
				}
				if card := kit.GroupCard(t, "Recent calls", fmt.Sprintf("%d recorded", len(data.MeetCalls)), callHeadAct, callRows...); card != nil {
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
		if btn := openSettingsBtn("spot-settings", "Settings", "spotify"); btn != nil {
			acts = append(acts, btn)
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
				var descParts []string
				if it.GetDurationMs() > 0 {
					descParts = append(descParts, fmt.Sprintf("%s / %s", intgFormatMillis(data.Spotify.GetProgressMs()), intgFormatMillis(it.GetDurationMs())))
				}
				if dev := data.Spotify.GetDevice(); dev != nil && dev.GetName() != "" {
					devStr := "On " + dev.GetName()
					if dev.GetVolume() >= 0 {
						devStr += fmt.Sprintf(" · Volume %d%%", dev.GetVolume())
					}
					descParts = append(descParts, devStr)
				}
				if ctxName := strings.TrimSpace(data.Spotify.GetContext()); ctxName != "" {
					descParts = append(descParts, ctxName)
				}
				desc = strings.Join(descParts, " · ")
			}
			sendSpot := func(verb, value, device string) {
				if svcs == nil || svcs.Spotify == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.Spotify.Control(bg, &spotifyv1.ControlRequest{
						Verb:      verb,
						Value:     value,
						Device:    device,
						RequestId: rand.Text(),
					})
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
					kit.SecondaryBtn("spot-prev", "Prev", style.ToneAuto, func() { sendSpot("previous", "", "") }),
					kit.PrimaryBtn("spot-toggle", toggleLbl, style.Primary, func() { sendSpot("toggle", "", "") }),
					kit.SecondaryBtn("spot-next", "Next", style.ToneAuto, func() { sendSpot("next", "", "") }),
				)
			}
			playCardRows := []element.Node{
				kit.DotListRow(t, dot, title, meta, desc, right...),
			}
			if svcs != nil && svcs.Spotify != nil {
				if data.Spotify != nil && data.Spotify.GetActive() {
					shufLbl := "Shuffle: Off"
					if data.Spotify.GetShuffle() {
						shufLbl = "Shuffle: On"
					}
					repLbl := "Repeat: " + intgTitleWord(cmp.Or(data.Spotify.GetRepeat(), "off"))
					ctrlRow := []element.Node{
						kit.SecondaryBtn("spot-seek-back", "-15s", style.ToneAuto, func() { sendSpot("seek", "-15", "") }),
						kit.SecondaryBtn("spot-seek-fwd", "+15s", style.ToneAuto, func() { sendSpot("seek", "+15", "") }),
						kit.SecondaryBtn("spot-vol-down", "Vol -10", style.ToneAuto, func() { sendSpot("volume", "-10", "") }),
						kit.SecondaryBtn("spot-vol-up", "Vol +10", style.ToneAuto, func() { sendSpot("volume", "+10", "") }),
						kit.SecondaryBtn("spot-shuffle", shufLbl, style.ToneAuto, func() {
							next := "on"
							if data.Spotify.GetShuffle() {
								next = "off"
							}
							sendSpot("shuffle", next, "")
						}),
						kit.SecondaryBtn("spot-repeat", repLbl, style.ToneAuto, func() { sendSpot("repeat", "", "") }),
					}
					playCardRows = append(playCardRows, component.Row(component.Props{
						Width:      style.Full,
						Gap:        1,
						FlexWrap:   style.On,
						FlexShrink: style.Off,
					}, ctrlRow...))
				}
				submitPlay := func() {
					q := strings.TrimSpace(spotPlayQuery)
					if q == "" {
						return
					}
					setSpotPlayQuery("")
					sendSpot("play", q, "")
				}
				playCardRows = append(playCardRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						component.Input(component.InputProps{
							TextField: component.TextField{
								Field: component.Field[string]{
									Props: component.Props{ID: "spot-play-query", Width: style.Full, Elevation: -1},
									Value: state.Bind(spotPlayQuery, setSpotPlayQuery),
								},
								Placeholder: "Search song, artist, album, or Spotify URI to play",
								OnSubmit:    func(string) { submitPlay() },
							},
						}),
					),
					kit.SecondaryBtn("spot-play-submit", "Play", style.Primary, submitPlay),
				))
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil, playCardRows...))
			if data.SpotifyDevicesErr != "" {
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text("Could not load Spotify devices: "+data.SpotifyDevicesErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			} else if len(data.SpotifyDevices) > 0 {
				var devRows []element.Node
				for _, dvItem := range data.SpotifyDevices {
					dv := dvItem
					dDot := t.FGDisabled
					var metaBits []string
					if dv.GetType() != "" {
						metaBits = append(metaBits, dv.GetType())
					}
					if dv.GetVolume() >= 0 {
						metaBits = append(metaBits, fmt.Sprintf("%d%%", dv.GetVolume()))
					}
					if dv.GetRestricted() {
						metaBits = append(metaBits, "restricted")
					}
					if dv.GetPrivate() {
						metaBits = append(metaBits, "private session")
					}
					if dv.GetActive() {
						dDot = t.Success
					}
					var dRight []element.Node
					if !dv.GetActive() && !dv.GetRestricted() && svcs != nil && svcs.Spotify != nil {
						dRight = append(dRight, kit.SecondaryBtn("spot-xfer-"+dv.GetId(), "Transfer", style.ToneAuto, func() {
							sendSpot("transfer", "", cmp.Or(dv.GetId(), dv.GetName()))
						}))
					}
					devRows = append(devRows, kit.DotListRow(t, dDot, dv.GetName(), strings.Join(metaBits, " · "), "", dRight...))
				}
				if card := kit.GroupCard(t, "Devices", kit.Plural(len(devRows), "device", "devices"), nil, devRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "teams":
		acts := []element.Node{}
		if section != "meetings_peers" {
			acts = append(acts, kit.SecondaryBtn("teams-refresh", "Refresh", style.ToneAuto, reloadStreams))
		}
		if svcs != nil && svcs.Webhooks != nil && data.TeamsStanding != nil && data.TeamsStanding.GetEnabled() {
			acts = append(acts, kit.SecondaryBtn("teams-renew", "Renew subscriptions", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Webhooks.Renew(bg, &webhooksv1.RenewRequest{
						Owner:     "teams_pipeline",
						RequestId: rand.Text(),
					})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if p.OnNotice != nil {
						var msgParts []string
						if s := strings.TrimSpace(resp.GetSaid()); s != "" {
							msgParts = append(msgParts, s)
						}
						if len(resp.GetLost()) > 0 {
							msgParts = append(msgParts, fmt.Sprintf("%s missing at Graph", kit.Plural(len(resp.GetLost()), "subscription", "subscriptions")))
						}
						if len(resp.GetProblems()) > 0 {
							msgParts = append(msgParts, strings.Join(resp.GetProblems(), " "))
						}
						if len(msgParts) > 0 {
							p.OnNotice(strings.Join(msgParts, " — "))
						}
					}
					reloadStreams()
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
				metaParts = append(metaParts, kit.Plural(len(st.GetSubscriptions()), "subscription", "subscriptions"))
			}
			desc := ""
			if len(st.GetProblems()) > 0 {
				desc = strings.Join(st.GetProblems(), " ")
			} else if st.GetMissing() != "" {
				desc = "Missing: " + st.GetMissing()
			} else if st.GetDeliver() != "" {
				desc = "Delivers to " + st.GetDeliver()
			}
			var stRight []element.Node
			if cli := p.Runtime.Client(); cli != nil {
				stRight = append(stRight, component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "teams-enabled-toggle", Tooltip: "Enable or disable the Teams meeting pipeline"},
						Value: state.Bind(st.GetEnabled(), func(nextOn bool) {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								_, err := cli.SaveSettings(bg, icebath.SettingsSave{
									Values: []icebath.SettingValue{{Key: "teams_pipeline.enabled", Value: nextOn}},
								})
								if err != nil {
									desc := rt.DescribeError(err)
									if desc.NeedsConsent && nextOn {
										setTeamsToggleConsent(desc.Message)
										return
									}
									if p.OnNotice != nil {
										p.OnNotice(desc.Message)
									}
									return
								}
								reloadStreams()
							}()
						}),
					},
				}))
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil,
				kit.DotListRow(t, dot, "Pipeline status", strings.Join(metaParts, " · "), desc, stRight...),
			))
			if len(st.GetWarnings()) > 0 {
				var warnNodes []element.Node
				for _, w := range st.GetWarnings() {
					warnNodes = append(warnNodes, component.Text(w, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
				}
				rows = append(rows, kit.TintPanel(t, style.Warning, 2, 0, warnNodes...))
			}
			if subs := st.GetSubscriptions(); len(subs) > 0 {
				var subRows []element.Node
				for _, sub := range subs {
					sDot := t.FGDisabled
					switch sub.GetStatus() {
					case "active":
						sDot = t.Success
					case "expired", "missing", "removed":
						sDot = t.Danger
					}
					var sMeta []string
					if sub.GetStatus() != "" {
						sMeta = append(sMeta, sub.GetStatus())
					}
					if sub.GetChange() != "" {
						sMeta = append(sMeta, sub.GetChange())
					}
					var sDesc []string
					if sub.GetExpires() != nil {
						sDesc = append(sDesc, "Expires "+sub.GetExpires().AsTime().Local().Format("Jan 2, 15:04"))
					}
					if sub.GetRenewed() != nil {
						sDesc = append(sDesc, "Renewed "+sub.GetRenewed().AsTime().Local().Format("Jan 2, 15:04"))
					}
					if sub.GetLastNotice() != nil {
						sDesc = append(sDesc, "Last notice "+sub.GetLastNotice().AsTime().Local().Format("Jan 2, 15:04"))
					}
					subRows = append(subRows, kit.DotListRow(t, sDot, cmp.Or(sub.GetResource(), sub.GetId()), strings.Join(sMeta, " · "), strings.Join(sDesc, " · ")))
				}
				if card := kit.GroupCard(t, "Graph subscriptions", kit.Plural(len(subRows), "subscription", "subscriptions"), nil, subRows...); card != nil {
					rows = append(rows, card)
				}
			}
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
					title := cmp.Or(jb.GetTitle(), jb.GetId())
					var jMeta []string
					if stTxt := strings.ReplaceAll(jb.GetStatus(), "_", " "); stTxt != "" {
						jMeta = append(jMeta, stTxt)
					}
					if strat := strings.ReplaceAll(jb.GetStrategy(), "_", " "); strat != "" {
						jMeta = append(jMeta, strat)
					}
					if jb.GetTries() > 0 {
						jMeta = append(jMeta, kit.Plural(int(jb.GetTries()), "attempt", "attempts"))
					}
					var jRight []element.Node
					if svcs != nil && svcs.TeamsPipeline != nil {
						jRight = append(jRight, kit.SecondaryBtn("teams-job-view-"+jb.GetId(), "Details", style.ToneAuto, func() {
							setTeamsJobOpen(jb.GetId())
						}))
						if jb.GetStatus() == "failed" || jb.GetStatus() == "retry_scheduled" {
							jRight = append(jRight, kit.SecondaryBtn("teams-retry-"+jb.GetId(), "Retry", style.ToneAuto, func() {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
									defer cancel()
									resp, err := svcs.TeamsPipeline.Run(bg, &teamspipelinev1.RunRequest{Id: jb.GetId(), RequestId: rand.Text()})
									if err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									} else if p.OnNotice != nil && resp.GetSaid() != "" {
										p.OnNotice(resp.GetSaid())
									}
								}()
							}))
						}
					}
					jobRows = append(jobRows, kit.DotListRow(t, jDot, title, strings.Join(jMeta, " · "), jb.GetError(), jRight...))
				}
				if card := kit.GroupCard(t, "Meeting jobs", kit.Plural(len(jobRows), "job", "jobs"), nil, jobRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	case "peers":
		count := 0
		if data.Peers != nil {
			count = len(data.Peers.GetPeers())
		}
		meta := kit.Plural(count, "peer", "peers")
		if data.Peers != nil && data.Peers.GetReachedAt() != "" {
			meta += " · Reachable at " + data.Peers.GetReachedAt()
		}
		acts := []element.Node{}
		if svcs != nil && svcs.Peers != nil {
			acts = append(acts, kit.PrimaryBtn("peers-add-open", "+ Add peer", style.Primary, func() {
				setPeerAddEdit(false)
				setPeerAddName("")
				setPeerAddURL("")
				setPeerAddProfile("")
				setPeerAddNote("")
				setPeerAddKey("")
				setPeerAddCode("")
				setPeerAddCodeErr("")
				setPeerAddOpen(true)
			}))
		}
		if svcs != nil && svcs.MCP != nil {
			acts = append(acts, kit.SecondaryBtn("peers-invite-open", "Invite", style.ToneAuto, func() { setPeerInviteOpen(true) }))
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
				var stateBits []string
				var descBits []string
				if pr.GetNote() != "" {
					descBits = append(descBits, pr.GetNote())
				}
				if chk := data.PeerChecks[pr.GetName()]; chk != nil {
					if chk.GetReached() {
						pDot = t.Success
						if !chk.GetKeyed() {
							pDot = t.Warning
							stateBits = append(stateBits, "unauthenticated")
						}
						if chk.GetVersion() != "" {
							stateBits = append(stateBits, chk.GetVersion())
						}
						if chk.GetProfile() != "" {
							stateBits = append(stateBits, "profile "+chk.GetProfile())
						}
						stateBits = append(stateBits, fmt.Sprintf("%dms", chk.GetTook()))
						if len(chk.GetServes()) > 0 {
							descBits = append(descBits, "Serves: "+strings.Join(chk.GetServes(), ", "))
						}
						if len(chk.GetLacks()) > 0 {
							descBits = append(descBits, "Missing: "+strings.Join(chk.GetLacks(), ", "))
						}
					} else {
						pDot = t.Danger
						if chk.GetProblem() != "" {
							descBits = append(descBits, chk.GetProblem())
						}
					}
				} else if pr.GetKeyed() {
					pDot = t.Primary
				} else {
					pDot = t.Warning
				}
				var right []element.Node
				if svcs != nil && svcs.Peers != nil {
					if pr.GetKeyed() {
						right = append(right, kit.SecondaryBtn("peer-run-"+pr.GetName(), "Run", style.Primary, func() {
							setPeerRunSession("")
							setPeerRunTarget(pr.GetName())
						}))
					}
					right = append(right,
						kit.SecondaryBtn("peer-edit-"+pr.GetName(), "Edit", style.ToneAuto, func() {
							setPeerAddEdit(true)
							setPeerAddName(pr.GetName())
							setPeerAddURL(pr.GetUrl())
							setPeerAddProfile(pr.GetProfile())
							setPeerAddNote(pr.GetNote())
							setPeerAddKey("")
							setPeerAddCode("")
							setPeerAddCodeErr("")
							setPeerAddOpen(true)
						}),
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
							setConfirmRemovePeer(pr)
						}),
					)
				}
				var pMetaBits []string
				if pr.GetUrl() != "" {
					pMetaBits = append(pMetaBits, pr.GetUrl())
				}
				if pr.GetProfile() != "" {
					pMetaBits = append(pMetaBits, "profile "+pr.GetProfile())
				}
				pMetaBits = append(pMetaBits, stateBits...)
				cardRows = append(cardRows, kit.DotListRow(t, pDot, pr.GetName(), strings.Join(pMetaBits, " · "), strings.Join(descBits, " · "), right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		if len(data.PeerRuns) > 0 {
			var runRows []element.Node
			for _, rnItem := range data.PeerRuns {
				rn := rnItem
				rDot, rMeta := peerRunMeta(t, rn)
				desc := rn.GetStanding().GetError()
				if desc == "" {
					desc = rn.GetProblem()
				}
				if desc == "" {
					desc = rn.GetStanding().GetOutput()
				}
				runRows = append(runRows, kit.DotListRow(t, rDot, firstLine(rn.GetText(), 48), rMeta, firstLine(desc, 120),
					kit.SecondaryBtn("peer-run-view-"+rn.GetRun(), "View", style.ToneAuto, func() { setPeerRunOpen(rn) }),
				))
			}
			if card := kit.GroupCard(t, "Runs", kit.Plural(len(runRows), "run", "runs"), nil, runRows...); card != nil {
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
		acts := []element.Node{kit.SecondaryBtn("relay-refresh", "Refresh", style.ToneAuto, reloadStreams)}
		if svcs != nil && svcs.Relay != nil {
			acts = append([]element.Node{
				kit.PrimaryBtn("relay-add-client", "+ Add client", style.Primary, func() {
					setRelayAddName("")
					setRelayAddLimit("")
					setRelayAddErr("")
					setRelayAddAllProvs(true)
					setRelayAddProvs(map[string]bool{})
					setRelayAddOpen(true)
				}),
				kit.SecondaryBtn("relay-models", "Models", style.ToneAuto, func() { setRelayModelsOpen(true) }),
			}, acts...)
		}
		if btn := openSettingsBtn("relay-settings", "Settings", "relay"); btn != nil {
			acts = append(acts, btn)
		}
		rows = append(rows, kit.SectionHead(t, "Model relay", "OpenAI and Anthropic compatible provider relay", acts...))
		if !data.RelayLoaded && !data.NemoLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking relay status..."))
		} else {
			if data.RelayErr != "" && data.Relay == nil {
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text("Local relay error: "+data.RelayErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			}
			if data.NemoErr != "" && data.Nemo == nil {
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text("NeMo Relay error: "+data.NemoErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			}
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
					reloadStreams()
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
			cardRows := []element.Node{
				kit.DotListRow(t, dot, "Local relay", "", relayDesc, relayRight...),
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
					nRight = append(nRight, kit.SecondaryBtn("nemo-plugins", "Plugins", style.ToneAuto, func() { setNemoPluginsOpen(true) }))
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
				cardRows = append(cardRows, kit.DotListRow(t, intgNemoMarkDot(t, st), "NeMo relay", st.GetHeadline(), desc, nRight...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
			if data.Nemo != nil && data.Nemo.GetStanding() != nil {
				rows = append(rows, intgNemoDetailCards(t, p, data.Nemo.GetStanding(), data.NemoSwitchLines, func(req *intgNemoOffConsent) {
					setNemoOffConsent(req)
				})...)
			}
			if data.Relay != nil && len(data.Relay.GetClients()) > 0 {
				var cliRows []element.Node
				for _, clItem := range data.Relay.GetClients() {
					cl := clItem
					var mParts []string
					mParts = append(mParts, kit.Plural64(cl.GetRequests(), "request", "requests"))
					if cl.GetLimit() > 0 {
						mParts = append(mParts, fmt.Sprintf("%d rpm limit", cl.GetLimit()))
					}
					if cl.GetCost() > 0 {
						mParts = append(mParts, fmt.Sprintf("$%.2f", cl.GetCost()))
					}
					var cRight []element.Node
					if svcs != nil && svcs.Relay != nil {
						cRight = append(cRight,
							kit.SecondaryBtn("relay-edit-"+cl.GetName(), "Edit", style.ToneAuto, func() { setRelayEdit(cl) }),
							kit.SecondaryBtn("relay-renew-"+cl.GetName(), "Renew key", style.ToneAuto, func() {
								setConfirmRenewClient(cl.GetName())
							}),
						)
						cRight = append(cRight, kit.SecondaryBtn("relay-rm-"+cl.GetName(), "Remove", style.Danger, func() {
							setConfirmRemoveClient(cl.GetName())
						}))
					}
					provDesc := ""
					if len(cl.GetProviders()) > 0 {
						provDesc = "Providers: " + strings.Join(cl.GetProviders(), ", ")
					}
					cliRows = append(cliRows, kit.ListRow(t, cl.GetName(), strings.Join(mParts, " · "), provDesc, cRight...))
				}
				if card := kit.GroupCard(t, "Relay clients", kit.Plural(len(cliRows), "client", "clients"), nil, cliRows...); card != nil {
					rows = append(rows, card)
				}
			}
		}

	default:
		dot := t.FGDisabled
		epDesc := "Attach to a running Chromium DevTools URL"
		epMeta := ""
		if data.Browser != nil && data.Browser.GetConnected() {
			dot = t.Success
			if u := strings.TrimSpace(data.Browser.GetUrl()); u != "" {
				epDesc = "Attached to " + u
			} else {
				epDesc = "Attached to Chromium DevTools endpoint"
			}
		}
		if data.Browser != nil && strings.TrimSpace(data.Browser.GetVariable()) != "" {
			epMeta = "set by $" + strings.TrimSpace(data.Browser.GetVariable())
		}
		headActs := []element.Node{
			kit.SecondaryBtn("br-refresh", "Refresh", style.ToneAuto, reload),
		}
		if data.BrowserSvcs != nil && strings.TrimSpace(data.BrowserSvcs.GetChosen()) != "" && p.Runtime.Client() != nil {
			headActs = append(headActs, kit.SecondaryBtn("br-reset-auto", "Reset to auto", style.ToneAuto, func() {
				cli := p.Runtime.Client()
				if cli == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					res, err := cli.SaveSettings(bg, icebath.SettingsSave{
						Values: []icebath.SettingValue{{Key: "browser.cloud_provider", Value: ""}},
					})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice(cmp.Or(res.Note, "Browser provider reset to auto"))
					}
					reload()
				}()
			}))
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
							resp, err := svcs.Browser.Disconnect(bg, &browserv1.DisconnectRequest{})
							if err != nil {
								if p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							} else if p.OnNotice != nil {
								msg := strings.TrimSpace(resp.GetNote())
								if resp.GetHeld() {
									if msg == "" {
										msg = "Still attached because an environment variable overrides this setting."
									}
								} else if msg == "" {
									msg = "Disconnected from browser"
								}
								p.OnNotice(msg)
							}
							reload()
						}()
					}))
				} else {
					lbl := "Connect"
					if data.BrowserConnBusy {
						lbl = "Connecting..."
					}
					connActs = append(connActs, kit.SecondaryBtn("br-conn-open", lbl, style.Primary, func() {
						if data.BrowserConnBusy {
							return
						}
						setBrConnURL("")
						setBrConnOpen(true)
					}))
				}
			}
			rows = append(rows, kit.GroupCard(t, "", "", nil,
				kit.DotListRow(t, dot, "DevTools endpoint", epMeta, epDesc, connActs...),
			))
			if data.BrowserConnBusy || len(data.BrowserConnLines) > 0 {
				var cLines []element.Node
				if data.BrowserConnBusy {
					cLines = append(cLines, kit.LoadingRow(t, "Connecting browser..."))
				}
				for _, ln := range data.BrowserConnLines {
					cLines = append(cLines, component.Text(ln, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
				}
				rows = append(rows, kit.TintPanel(t, style.Primary, 2, 0, cLines...))
			}
			if data.BrowserSvcsErr != "" {
				rows = append(rows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text("Could not load browser providers: "+data.BrowserSvcsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			} else if data.BrowserSvcs != nil && len(data.BrowserSvcs.GetServices()) > 0 {
				var svcRows []element.Node
				for _, bsItem := range data.BrowserSvcs.GetServices() {
					bs := bsItem
					bDot := t.FGDisabled
					if bs.GetChosen() || bs.GetReady() {
						bDot = t.Success
					}
					var bRight []element.Node
					if bs.GetReady() && !bs.GetChosen() && bs.GetName() != "" && p.Runtime.Client() != nil {
						bRight = append(bRight, kit.SecondaryBtn("br-svc-use-"+bs.GetName(), "Use", style.ToneAuto, func() {
							cli := p.Runtime.Client()
							if cli == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								res, err := cli.SaveSettings(bg, icebath.SettingsSave{
									Values: []icebath.SettingValue{{Key: "browser.cloud_provider", Value: bs.GetName()}},
								})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if p.OnNotice != nil {
									p.OnNotice(cmp.Or(res.Note, "Using "+cmp.Or(bs.GetTitle(), bs.GetName())))
								}
								reload()
							}()
						}))
					}
					if bs.GetSection() != "" && p.OnNavigate != nil {
						secKey := bs.GetSection()
						cfgLbl := "Configure"
						if strings.Contains(strings.ToLower(bs.GetState()), "key") {
							cfgLbl = "Add key"
						}
						bRight = append(bRight, kit.SecondaryBtn("br-svc-cfg-"+bs.GetName(), cfgLbl, style.ToneAuto, func() {
							p.OnNavigate(nav.ResolveConfigRoute(secKey, secKey))
						}))
					}
					var bMeta []string
					if bs.GetState() != "" {
						bMeta = append(bMeta, bs.GetState())
					}
					desc := cleanProviderDesc(bs.GetAbout())
					if strings.EqualFold(bs.GetName(), "local") || strings.EqualFold(bs.GetTitle(), "local") {
						desc = "Local web browser on this device"
					}
					var extra []string
					if desc != "" {
						extra = append(extra, desc)
					}
					if bs.GetIdentity() != "" {
						extra = append(extra, bs.GetIdentity())
					}
					if bs.GetCost() != "" {
						extra = append(extra, bs.GetCost())
					}
					if addr := strings.TrimSpace(bs.GetAddress()); addr != "" {
						extra = append(extra, addr)
					}
					svcRows = append(svcRows, kit.DotListRow(t, bDot, bs.GetTitle(), strings.Join(bMeta, " · "), strings.Join(extra, " · "), bRight...))
				}
				if card := kit.GroupCard(t, "Browser providers", "", nil, svcRows...); card != nil {
					rows = append(rows, card)
				}
			}
			var instRows []element.Node
			if data.BrowserInstalledErr != "" {
				instRows = append(instRows, component.Text(data.BrowserInstalledErr, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			} else if inst := data.BrowserInstalled; inst != nil {
				var profs []string
				for _, pf := range inst.GetProfiles() {
					profs = append(profs, pf.GetName())
				}
				for _, pgItem := range inst.GetPrograms() {
					pg := pgItem
					meta, desc := "", pg.GetPath()
					if pg.GetTitle() == inst.GetBrowser() {
						meta = "default"
						if len(profs) > 0 {
							desc += " · Profiles: " + strings.Join(profs, ", ")
						}
					}
					var right []element.Node
					// CloseProfile treats an empty key as the default browser.
					if pg.GetKey() != "" && svcs != nil && svcs.Browser != nil {
						right = append(right, kit.SecondaryBtn("br-close-"+pg.GetKey(), "Close", style.Danger, func() {
							setConfirmCloseBrowser(pg)
						}))
					}
					instRows = append(instRows, kit.ListRow(t, pg.GetTitle(), meta, desc, right...))
				}
				if len(instRows) == 0 {
					instRows = append(instRows, component.Text("No Chromium browsers installed", style.Style{FG: t.FGSecondary}))
				}
			}
			if card := kit.GroupCard(t, "Installed browsers", "", nil, instRows...); card != nil {
				rows = append(rows, card)
			}
		}
	}
	}
	if section == "meetings_peers" {
		renderSection("peers")
		renderSection("meet")
		renderSection("teams")
	} else {
		renderSection(section)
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
			updateData(func(d *intData) {
				d.BrowserConnBusy = true
				d.BrowserConnLines = nil
			})
			go func() {
				defer updateData(func(d *intData) { d.BrowserConnBusy = false })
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
					if pr := ev.GetProgress(); pr != nil && strings.TrimSpace(pr.GetMessage()) != "" {
						msg := strings.TrimSpace(pr.GetMessage())
						updateData(func(d *intData) {
							d.BrowserConnLines = append(d.BrowserConnLines, msg)
							if len(d.BrowserConnLines) > 12 {
								d.BrowserConnLines = d.BrowserConnLines[len(d.BrowserConnLines)-12:]
							}
						})
					}
					if conn := ev.GetConnected(); conn != nil {
						if conn.GetNote() != "" {
							note = conn.GetNote()
						}
						if conn.GetConnected() {
							updateData(func(d *intData) { d.BrowserConnLines = nil })
						}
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
			MaxWidth: 62,
			OnClose:  func() { setBrConnOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("br-conn-cancel", "Cancel", style.ToneAuto, func() { setBrConnOpen(false) }),
				kit.PrimaryBtn("br-conn-submit", "Connect", style.Primary, submitBrConn),
			},
		},
			kit.TintPanel(t, style.Warning, 2, 0,
				component.Text("Attaching shares your open browser tabs and signed-in sessions with the agent.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
			),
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

	if confirmDeskStop {
		forceStop := confirmDeskStopForce
		msg := "Stops the virtual desktop and closes any applications running inside it."
		btnLbl := "Stop"
		if forceStop {
			msg = "A human viewer currently holds the desktop lease. Stopping will force-release control and close all running applications."
			btnLbl = "Force stop"
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "desk-stop-confirm",
			Title:        "Stop virtual desktop?",
			Message:      msg,
			ConfirmLabel: btnLbl,
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmDeskStop(false) },
			OnConfirm: func() {
				setConfirmDeskStop(false)
				if svcs == nil || svcs.Desktop == nil || data.DesktopBusy != "" {
					return
				}
				updateData(func(d *intData) { d.DesktopBusy = "stop" })
				go func() {
					defer updateData(func(d *intData) { d.DesktopBusy = "" })
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					if _, err := svcs.Desktop.Stop(bg, &botdesktopv1.StopRequest{Force: forceStop, RequestId: rand.Text()}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
				}()
			},
		}))
	}

	if confirmDeskInstall {
		pkgMsg := "Installs the required virtual desktop packages on the server host using the system package manager."
		if data.Desktop != nil && len(data.Desktop.GetMissing()) > 0 {
			pkgMsg = "Installs missing packages on the server host: " + strings.Join(data.Desktop.GetMissing(), ", ") + "."
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "desk-install-confirm",
			Title:        "Install virtual desktop packages?",
			Message:      pkgMsg,
			ConfirmLabel: "Install",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setConfirmDeskInstall(false) },
			OnConfirm: func() {
				setConfirmDeskInstall(false)
				if svcs == nil || svcs.Desktop == nil || data.DesktopBusy != "" {
					return
				}
				updateData(func(d *intData) {
					d.DesktopBusy = "install"
					d.DesktopCmd = ""
					d.DesktopLine = ""
					d.DesktopLines = nil
				})
				go func() {
					defer updateData(func(d *intData) { d.DesktopBusy = ""; d.DesktopPassID = "" })
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
					defer cancel()
					stream, err := svcs.Desktop.Install(bg, &botdesktopv1.InstallRequest{RequestId: rand.Text()})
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
						updateData(func(d *intData) {
							switch {
							case ev.GetCommand() != "":
								d.DesktopCmd = ev.GetCommand()
							case ev.GetPassword() != "":
								d.DesktopPassID = ev.GetPassword()
							case strings.TrimSpace(ev.GetLine()) != "":
								ln := strings.TrimSpace(ev.GetLine())
								d.DesktopLine = ln
								d.DesktopLines = append(d.DesktopLines, ln)
								if len(d.DesktopLines) > 20 {
									d.DesktopLines = d.DesktopLines[len(d.DesktopLines)-20:]
								}
							case ev.GetDone() != nil:
								if ev.GetDone().GetLog() != "" {
									d.DesktopLine = "Install failed. Log: " + ev.GetDone().GetLog()
								}
							}
						})
						if done := ev.GetDone(); done != nil {
							if done.GetReason() != "" && p.OnNotice != nil {
								p.OnNotice(done.GetReason())
							} else if done.GetCode() == 0 && p.OnNotice != nil {
								p.OnNotice("Installed virtual desktop packages")
							}
						}
					}
				}()
			},
		}))
	}

	if teamsToggleConsent != "" {
		msg := teamsToggleConsent
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "teams-enable-confirm",
			Title:        "Enable Teams pipeline?",
			Message:      msg,
			ConfirmLabel: "Enable",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setTeamsToggleConsent("") },
			OnConfirm: func() {
				setTeamsToggleConsent("")
				cli := p.Runtime.Client()
				if cli == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := cli.SaveSettings(bg, icebath.SettingsSave{
						Values:    []icebath.SettingValue{{Key: "teams_pipeline.enabled", Value: true}},
						Consented: true,
					}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					reloadStreams()
				}()
			},
		}))
	}

	if teamsJobOpen != "" {
		overlays = append(overlays, intgTeamsJobDialog(intgTeamsJobProps{
			Runtime:  p.Runtime,
			JobID:    teamsJobOpen,
			OnNotice: p.OnNotice,
			OnClose:  func() { setTeamsJobOpen("") },
		}))
	}

	if relayAddOpen {
		submitClient := func() {
			name := strings.TrimSpace(relayAddName)
			if name == "" {
				setRelayAddErr("Enter a client name.")
				return
			}
			lim := 0
			if raw := strings.TrimSpace(relayAddLimit); raw != "" {
				v, err := strconv.Atoi(raw)
				if err != nil || v < 0 {
					setRelayAddErr("Enter a whole number for the rate limit, or 0 for unlimited.")
					return
				}
				lim = v
			}
			var allowed []string
			if !relayAddAllProvs {
				for _, pr := range data.Relay.GetProviders() {
					if relayAddProvs[pr.GetName()] {
						allowed = append(allowed, pr.GetName())
					}
				}
				if len(allowed) == 0 {
					setRelayAddErr("Select at least one provider.")
					return
				}
			}
			if svcs == nil || svcs.Relay == nil {
				return
			}
			setRelayAddErr("")
			setRelayAddOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				resp, err := svcs.Relay.AddClient(bg, &relayv1.AddClientRequest{
					Name:      name,
					Limit:     int32(lim),
					Providers: allowed,
					RequestId: rand.Text(),
				})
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
		var addBody []element.Node
		if relayAddErr != "" {
			addBody = append(addBody, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(relayAddErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		addBody = append(addBody,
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
		)
		if provs := data.Relay.GetProviders(); len(provs) > 0 {
			scopeVal := "selected"
			if relayAddAllProvs {
				scopeVal = "all"
			}
			addBody = append(addBody, component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Allowed providers", style.Style{FG: t.FGSecondary}),
				kit.SegmentedBar("relay-add-scope", []kit.SegmentOption{
					{ID: "relay-add-all", Label: "All", Value: "all"},
					{ID: "relay-add-selected", Label: "Selected", Value: "selected"},
				}, scopeVal, func(v string) {
					setRelayAddAllProvs(v == "all")
					setRelayAddErr("")
				}),
			))
			if !relayAddAllProvs {
				var checks []element.Node
				for _, prItem := range provs {
					pr := prItem
					lbl := cmp.Or(pr.GetTitle(), pr.GetName())
					checks = append(checks, component.Checkbox(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "relay-add-prov-" + pr.GetName(), Label: lbl},
							Value: state.Bind(relayAddProvs[pr.GetName()], func(on bool) {
								next := map[string]bool{}
								for k, v := range relayAddProvs {
									next[k] = v
								}
								next[pr.GetName()] = on
								setRelayAddProvs(next)
								setRelayAddErr("")
							}),
						},
					}))
				}
				addBody = append(addBody, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, checks...))
			}
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "relay-add-modal",
			Title:    "Add relay client",
			Subtitle: "Generate an API key for an external app to call icebath's providers",
			MaxWidth: 62,
			OnClose:  func() { setRelayAddOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("relay-add-cancel", "Cancel", style.ToneAuto, func() { setRelayAddOpen(false) }),
				kit.PrimaryBtn("relay-add-submit", "Create key", style.Primary, submitClient),
			},
		}, addBody...))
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
					intgCopyNotice(curApp, key, "Relay API key copied", p.OnNotice)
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
					if _, err := svcs.Relay.RemoveClient(bg, &relayv1.ClientRequest{Name: clName, RequestId: rand.Text()}); err != nil && p.OnNotice != nil {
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
					reloadStreams()
				}()
			},
		}))
	}

	if nemoOffConsent != nil {
		req := nemoOffConsent
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "nemo-plugin-consent",
			Title:        "Enable plugin " + req.Plugin + "?",
			Message:      cmp.Or(req.Message, "Enabling this NeMo Relay plugin lets third-party code inspect and modify requests."),
			ConfirmLabel: "Enable",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setNemoOffConsent(nil) },
			OnConfirm: func() {
				setNemoOffConsent(nil)
				cli := p.Runtime.Client()
				if cli == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := cli.SaveSettings(bg, icebath.SettingsSave{
						Values:    []icebath.SettingValue{{Key: "nemo_relay.off", Value: req.NextOff}},
						Consented: true,
					}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					reloadStreams()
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
		var msgBits []string
		if cTxt := strings.TrimSpace(st.GetConfirm()); cTxt != "" {
			msgBits = append(msgBits, cTxt)
		}
		if wTxt := strings.TrimSpace(st.GetWarning()); wTxt != "" && !strings.Contains(strings.Join(msgBits, " "), wTxt) {
			msgBits = append(msgBits, wTxt)
		}
		msg := strings.Join(msgBits, "\n\n")
		if msg == "" {
			msg = "Enable or disable NeMo Relay for this profile."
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
				updateData(func(d *intData) {
					d.NemoBusy = true
					d.NemoSwitchLines = nil
				})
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
					var doneOK bool
					var sawDone bool
					for {
						ev, rerr := stream.Receive()
						if rerr != nil {
							if !errors.Is(rerr, io.EOF) && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(rerr).Message)
							}
							break
						}
						if ln := strings.TrimSpace(ev.GetLine()); ln != "" {
							lastLine = ln
							updateData(func(d *intData) {
								d.NemoSwitchLines = append(d.NemoSwitchLines, ln)
								if len(d.NemoSwitchLines) > 12 {
									d.NemoSwitchLines = d.NemoSwitchLines[len(d.NemoSwitchLines)-12:]
								}
							})
						}
						if ev.GetDone() {
							sawDone = true
							doneOK = ev.GetOk()
							if stResp := ev.GetStanding(); stResp != nil {
								updateData(func(d *intData) {
									d.Nemo = &nemorelayv1.StatusResponse{Standing: stResp}
									if doneOK {
										d.NemoSwitchLines = nil
									}
								})
							}
						}
					}
					if p.OnNotice != nil {
						if sawDone && !doneOK {
							p.OnNotice(cmp.Or(lastLine, "Failed to update NeMo Relay."))
						} else if lastLine != "" {
							p.OnNotice(lastLine)
						}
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
			prof := strings.TrimSpace(peerAddProfile)
			note := strings.TrimSpace(peerAddNote)
			setPeerAddOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
				defer cancel()
				_, err := svcs.Peers.Save(bg, &peersv1.SaveRequest{
					Peer: &peersv1.Peer{
						Name:    name,
						Url:     urlStr,
						Profile: prof,
						Note:    note,
					},
					Key:       key,
					RequestId: rand.Text(),
				})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					p.OnNotice("Saved peer " + name)
				}
				reload()
			}()
		}
		modalTitle := "Add peer agent"
		if peerAddEdit {
			modalTitle = "Edit peer " + peerAddName
		}
		var peerFields []element.Node
		if !peerAddEdit {
			peerFields = append(peerFields, component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Pairing code (optional — fills URL, profile, and API key)", style.Style{FG: t.FGSecondary}),
				component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						component.Input(component.InputProps{
							TextField: component.TextField{
								Field: component.Field[string]{
									Props: component.Props{ID: "peer-add-code", Width: style.Full, Elevation: style.Flat},
									Value: state.Bind(peerAddCode, setPeerAddCode),
								},
								Placeholder: "icebath-pair:...",
							},
						}),
					),
					kit.SecondaryBtn("peer-add-code-apply", "Apply", style.ToneAuto, func() {
						inv, ok := intgDecodePairCode(peerAddCode)
						if !ok {
							setPeerAddCodeErr("Invalid pairing code. Expected an icebath-pair:... code.")
							return
						}
						setPeerAddCodeErr("")
						setPeerAddURL(inv.Address)
						if inv.Profile != "" {
							setPeerAddProfile(inv.Profile)
						}
						if inv.Key != "" {
							setPeerAddKey(inv.Key)
						}
					}),
				),
				kit.TextOrNil(peerAddCodeErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		peerFields = append(peerFields,
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Peer name", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "peer-add-name", Width: style.Full, Elevation: style.Flat, AutoFocus: !peerAddEdit, Disabled: peerAddEdit},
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
							Props: component.Props{ID: "peer-add-url", Width: style.Full, Elevation: style.Flat, AutoFocus: peerAddEdit},
							Value: state.Bind(peerAddURL, setPeerAddURL),
						},
						Placeholder: "https://peer.internal:8443",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Remote profile (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "peer-add-profile", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(peerAddProfile, setPeerAddProfile),
						},
						Placeholder: "Uses remote server default when blank",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Note (optional)", style.Style{FG: t.FGSecondary}),
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:          "peer-add-note",
					Value:       state.Bind(peerAddNote, setPeerAddNote),
					Placeholder: "Short description of this peer",
					MinRows:     1,
					MaxRows:     4,
					InModal:     true,
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text(func() string {
					if peerAddEdit {
						return "API key (leave blank to keep existing key)"
					}
					return "API key (optional)"
				}(), style.Style{FG: t.FGSecondary}),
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
		)
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "peer-add-modal",
			Title:    modalTitle,
			Subtitle: "Connect another icebath server for delegation and shared rooms",
			MaxWidth: 66,
			OnClose:  func() { setPeerAddOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("peer-add-cancel", "Cancel", style.ToneAuto, func() { setPeerAddOpen(false) }),
				kit.PrimaryBtn("peer-add-submit", "Save peer", style.Primary, submitPeer),
			},
		}, peerFields...))
	}

	if peerInviteOpen {
		reachedAt := ""
		if data.Peers != nil {
			reachedAt = data.Peers.GetReachedAt()
		}
		overlays = append(overlays, intgPeerInviteDialog(intgPeerInviteProps{
			Runtime:    p.Runtime,
			ReachedAt:  reachedAt,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
			OnClose:    func() { setPeerInviteOpen(false) },
		}))
	}

	if confirmRemovePeer != nil {
		pr := confirmRemovePeer
		prName := pr.GetName()
		rmMsg := "Removes this peer and its stored API key from the profile."
		if len(pr.GetNeeds()) > 0 {
			rmMsg += "\n\nUsed by: " + strings.Join(pr.GetNeeds(), ", ") + "."
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "peer-rm-confirm",
			Title:        "Remove peer " + prName + "?",
			Message:      rmMsg,
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemovePeer(nil) },
			OnConfirm: func() {
				setConfirmRemovePeer(nil)
				if svcs == nil || svcs.Peers == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Peers.Remove(bg, &peersv1.RemoveRequest{Name: prName, RequestId: rand.Text()}); err != nil && p.OnNotice != nil {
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
			req := &googlemeetv1.JoinRequest{
				Node:      meetNode,
				Url:       urlStr,
				Mode:      meetJoinMode,
				Name:      strings.TrimSpace(meetJoinName),
				Duration:  strings.TrimSpace(meetJoinDur),
				Deliver:   strings.TrimSpace(meetJoinDeliver),
				RequestId: rand.Text(),
			}
			if meetJoinHeaded == "yes" {
				v := true
				req.Headed = &v
			} else if meetJoinHeaded == "no" {
				v := false
				req.Headed = &v
			}
			if meetJoinSummary == "yes" {
				v := true
				req.Summary = &v
			} else if meetJoinSummary == "no" {
				v := false
				req.Summary = &v
			}
			setMeetJoinOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
				defer cancel()
				resp, err := svcs.Meet.Join(bg, req)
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
			MaxWidth: 66,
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
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Bot display name (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "meet-join-name", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(meetJoinName, setMeetJoinName),
						},
						Placeholder: "Defaults to profile setting",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Max duration (optional, e.g. 30m or none)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "meet-join-duration", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(meetJoinDur, setMeetJoinDur),
						},
						Placeholder: "Defaults to profile setting",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Show browser window", style.Style{FG: t.FGSecondary}),
				kit.SegmentedBar("meet-headed", []kit.SegmentOption{
					{ID: "meet-headed-default", Label: "Default", Value: "default"},
					{ID: "meet-headed-yes", Label: "Visible", Value: "yes"},
					{ID: "meet-headed-no", Label: "Headless", Value: "no"},
				}, meetJoinHeaded, setMeetJoinHeaded),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Post-call summary", style.Style{FG: t.FGSecondary}),
				kit.SegmentedBar("meet-summary", []kit.SegmentOption{
					{ID: "meet-summary-default", Label: "Default", Value: "default"},
					{ID: "meet-summary-yes", Label: "On", Value: "yes"},
					{ID: "meet-summary-no", Label: "Off", Value: "no"},
				}, meetJoinSummary, setMeetJoinSummary),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Summary delivery target (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "meet-join-deliver", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(meetJoinDeliver, setMeetJoinDeliver),
						},
						Placeholder: "e.g. notice, telegram:12345",
						OnSubmit:    func(string) { submitJoin() },
					},
				}),
			),
		))
	}

	if confirmCloseBrowser != nil {
		pg := confirmCloseBrowser
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "br-close-confirm",
			Title:        "Close " + pg.GetTitle() + "?",
			Message:      "Closes all browser windows using your profile on the server host. Unsaved work in open tabs will be lost.",
			ConfirmLabel: "Close browser",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmCloseBrowser(nil) },
			OnConfirm: func() {
				setConfirmCloseBrowser(nil)
				if svcs == nil || svcs.Browser == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
					defer cancel()
					resp, err := svcs.Browser.CloseProfile(bg, &browserv1.CloseProfileRequest{Browser: pg.GetKey(), RequestId: rand.Text()})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil && resp.GetMessage() != "" {
						p.OnNotice(resp.GetMessage())
					}
					reload()
				}()
			},
		}))
	}

	if deskShotOpen {
		overlays = append(overlays, desktopShotDialog(desktopShotProps{
			Runtime:  p.Runtime,
			Viewport: p.Viewport,
			OnClose:  func() { setDeskShotOpen(false) },
		}))
	}

	if askID := data.DesktopPassID; askID != "" {
		overlays = append(overlays, desktopPasswordDialog(desktopPasswordProps{
			Runtime: p.Runtime,
			AskID:   askID,
			Command: data.DesktopCmd,
			OnDone: func() {
				updateData(func(d *intData) {
					if d.DesktopPassID == askID {
						d.DesktopPassID = ""
					}
				})
			},
		}))
	}

	if genOpen {
		overlays = append(overlays, imageGenerateDialog(imageGenerateProps{
			Runtime:  p.Runtime,
			Viewport: p.Viewport,
			Gen:      data.MediaGen,
			OnNotice: p.OnNotice,
			OnReset:  func() { updateData(func(d *intData) { d.MediaGen = nil }) },
			OnClose:  func() { setGenOpen(false) },
			OnGenerate: func(prompt, aspect, model string) {
				if svcs == nil || svcs.Generate == nil {
					return
				}
				updateData(func(d *intData) { d.MediaGen = &mediaGen{Busy: true, Started: time.Now()} })
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Minute)
					defer cancel()
					res := &mediaGen{}
					resp, err := svcs.Generate.Generate(bg, &generatev1.GenerateRequest{
						Prompt:    prompt,
						Aspect:    aspect,
						Model:     model,
						RequestId: rand.Text(),
					})
					notice := "Image generated"
					switch {
					case err != nil:
						res.Err = rt.DescribeError(err).Message
						notice = res.Err
					case !resp.GetSuccess():
						res.Err = cmp.Or(strings.TrimSpace(resp.GetError()), "Generation failed.")
						notice = res.Err
					default:
						res.Resp = resp
						if resp.GetImageData() != "" {
							res.Image, err = decodeDataURL(resp.GetImageData())
						} else if sess := p.Runtime.SessionStore.Get().SessionID; sess != "" && path.IsAbs(resp.GetImage()) {
							res.Image, _, err = loadImagePreview(bg, svcs, sess, resp.GetImage())
						}
						if err != nil {
							res.Err = rt.DescribeError(err).Message
						}
					}
					updateData(func(d *intData) { d.MediaGen = res })
					if p.OnNotice != nil {
						p.OnNotice(notice)
					}
				}()
			},
		}))
	}

	if genModelsFor != nil {
		mKind := generatev1.Kind_KIND_IMAGE
		if mediaTab == "videos" {
			mKind = generatev1.Kind_KIND_VIDEO
		}
		overlays = append(overlays, mediaModelsDialog(mediaModelsProps{
			Runtime:  p.Runtime,
			Kind:     mKind,
			Service:  genModelsFor,
			OnNotice: p.OnNotice,
			OnSaved:  reload,
			OnClose:  func() { setGenModelsFor(nil) },
		}))
	}

	if genPreview != nil {
		overlays = append(overlays, imagePreviewDialog(imagePreviewProps{
			Runtime:  p.Runtime,
			Viewport: p.Viewport,
			Item:     *genPreview,
			OnNotice: p.OnNotice,
			OnClose:  func() { setGenPreview(nil) },
		}))
	}

	if meetTranscript != "" {
		overlays = append(overlays, meetTranscriptDialog(meetTranscriptProps{
			Runtime:  p.Runtime,
			CallID:   meetTranscript,
			Node:     meetNode,
			OnNotice: p.OnNotice,
			OnClose:  func() { setMeetTranscript("") },
		}))
	}

	if peerRunTarget != "" {
		overlays = append(overlays, peerRunForm(peerRunFormProps{
			Runtime:  p.Runtime,
			Target:   peerRunTarget,
			Session:  peerRunSession,
			OnNotice: p.OnNotice,
			OnClose:  func() { setPeerRunTarget("") },
		}))
	}

	if peerRunOpen != nil {
		run := peerRunOpen
		for _, r := range data.PeerRuns {
			if samePeerRun(r, run) {
				run = r
			}
		}
		overlays = append(overlays, peerRunDetail(peerRunDetailProps{
			Runtime: p.Runtime,
			Run:     run,
			OnContinue: func() {
				setPeerRunOpen(nil)
				setPeerRunSession(run.GetSession())
				setPeerRunTarget(run.GetTarget())
			},
			OnForget: func() {
				setPeerRunOpen(nil)
				setConfirmForgetRun(run)
			},
			OnNotice: p.OnNotice,
			OnClose:  func() { setPeerRunOpen(nil) },
		}))
	}

	if confirmForgetRun != nil {
		run := confirmForgetRun
		msg := "Removes this run and its output from the profile."
		if !run.GetFinished() {
			msg = "The run continues on " + run.GetTarget() + ", but its output will no longer be saved here."
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "peer-forget-confirm",
			Title:        "Remove this run?",
			Message:      msg,
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmForgetRun(nil) },
			OnConfirm: func() {
				setConfirmForgetRun(nil)
				if svcs == nil || svcs.Peers == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := svcs.Peers.Forget(bg, &peersv1.ForgetRequest{Target: run.GetTarget(), Run: run.GetRun(), RequestId: rand.Text()})
					if p.OnNotice == nil {
						return
					}
					if err != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if resp.GetForgot() {
						p.OnNotice("Removed run " + run.GetRun())
					} else {
						p.OnNotice("Run " + run.GetRun() + " was already removed")
					}
				}()
			},
		}))
	}

	if relayModelsOpen {
		overlays = append(overlays, relayModelsDialog(relayModelsProps{
			Runtime:  p.Runtime,
			OnNotice: p.OnNotice,
			OnClose:  func() { setRelayModelsOpen(false) },
		}))
	}

	if relayEdit != nil {
		overlays = append(overlays, relayClientEditDialog(relayClientEditProps{
			Runtime:   p.Runtime,
			Client:    relayEdit,
			Providers: data.Relay.GetProviders(),
			OnNotice:  p.OnNotice,
			OnClose:   func() { setRelayEdit(nil) },
		}))
	}

	if confirmRenewClient != "" {
		clName := confirmRenewClient
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "relay-renew-confirm",
			Title:        "Renew key for " + clName + "?",
			Message:      "The current API key stops working immediately.",
			ConfirmLabel: "Renew key",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRenewClient("") },
			OnConfirm: func() {
				setConfirmRenewClient("")
				if svcs == nil || svcs.Relay == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.Relay.RenewClient(bg, &relayv1.ClientRequest{Name: clName, RequestId: rand.Text()})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					setRelayKeyShown(strings.TrimSpace(resp.GetKey()))
				}()
			},
		}))
	}

	if nemoPluginsOpen {
		overlays = append(overlays, nemoPluginsDialog(nemoPluginsProps{
			Runtime: p.Runtime,
			OnClose: func() { setNemoPluginsOpen(false) },
		}))
	}

	var wb element.Node
	if p.InlineFlow {
		wb = kit.InlineBody("int-inline-"+section, rows...)
	} else if p.Embedded {
		wb = kit.KeyedScrollBody("int-sec-"+section, false, rows...)
	} else {
		wb = kit.SidebarWorkbench(t, "int-split", p.Viewport, "Integrations", items, section, setSection, nil, kit.KeyedScrollBody("int-sec-"+section, false, rows...))
	}
	children := append([]element.Node{wb}, overlays...)
	if p.InlineFlow {
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, children...)
	}
	return component.Col(component.Props{
		Width:     style.Full,
		Height:    style.Full,
		FlexGrow:  1,
		FlexBasis: style.Zero,
		MinWidth:  style.Zero,
		MinHeight: style.Zero,
	}, children...)
})

func intgFormatMillis(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	secs := ms / 1000
	mins := secs / 60
	rem := secs % 60
	return fmt.Sprintf("%d:%02d", mins, rem)
}

func intgTitleWord(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:])
}

// cleanProviderDesc trims redundant trailing credential clauses when an adjacent action button already states them.
func cleanProviderDesc(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	for _, pat := range []string{", requires an api key", " requires an api key", ", requires a ", " requires a "} {
		if idx := strings.Index(low, pat); idx > 0 {
			tail := low[idx:]
			if strings.Contains(tail, "api key") || strings.Contains(tail, "sign-in") {
				s = strings.TrimSpace(s[:idx])
				low = strings.ToLower(s)
			}
		}
	}
	return strings.TrimRight(s, " ,;")
}
