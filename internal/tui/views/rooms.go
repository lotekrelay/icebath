package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type roomsData struct {
	Rev              uint64
	RoomsLoaded      bool
	RoomLoaded       bool
	ChatAppsLoaded   bool
	AccessLoaded     bool
	BotsLoaded       bool
	Rooms            []*roomsv1.Room
	RoomCaps         *roomsv1.CapabilitiesResponse
	CapsErr          string
	RoomState        *roomsv1.StateResponse
	RoomErr          string
	RoomGone         bool
	RoomGoneWords    string
	Events           []*roomsv1.Event
	Uploads          []*roomsv1.Upload
	EarlierBusy      bool
	TimelineFileBusy string
	RoomPeers        []*roomsv1.Peer
	Gateway          *gatewayv1.ListResponse
	GatewayErr       string
	Access           *accessv1.ListResponse
	AccessErr        string
	Bots             []*botsv1.Bot
	BotOthers        []string
	BotUnreached     []*botsv1.Unreached
	FixBusy          string
	FixProgress      []string
	Setup            *setupv1.ChatAppsResponse
	InstallBusy      string
}

// roomLogPage is how many log events a room loads at a time.
const roomLogPage = 100

// RoomsViewProps configures the Rooms, Chat apps, Access control, and Bots workbench.
type RoomsViewProps struct {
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

// RoomsView renders Rooms (live stream, create, approvals, controls), live Gateway Chat apps,
// Pairing access control, and Bots roster.
var RoomsView = component.New(func(c *state.Ctx, p RoomsViewProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(roomsData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	initSec := "rooms"
	switch p.InitialSec {
	case "chatapps", "pairing", "bots", "chatapps_all":
		initSec = p.InitialSec
	}
	section, setSection := state.UseState(c, initSec)
	activeRoom, setActiveRoom := state.UseState(c, "")
	msgText, setMsgText := state.UseState(c, "")
	msgThread, setMsgThread := state.UseState(c, "")
	msgSender, setMsgSender := state.UseState(c, "")
	sendOptsOpen, setSendOptsOpen := state.UseState(c, false)
	sending, setSending := state.UseState(c, false)

	// Room modals
	createOpen, setCreateOpen := state.UseState(c, false)
	createName, setCreateName := state.UseState(c, "")
	createMembers, setCreateMembers := state.UseState(c, "")
	createSelected, setCreateSelected := state.UseState[[]string](c, nil)
	createPeers, setCreatePeers := state.UseState[[]string](c, nil)
	createBusy, setCreateBusy := state.UseState(c, false)
	manageRoom, setManageRoom := state.UseState(c, "")
	attachRoom, setAttachRoom := state.UseState(c, "")
	followRef := state.UseRef(c, &atomic.Pointer[icebath.RoomFollower]{})
	showDisbanded, setShowDisbanded := state.UseState(c, false)
	confirmDisband, setConfirmDisband := state.UseState[*roomsv1.Room](c, nil)

	// Chat apps fix consent modal
	confirmFixApp, setConfirmFixApp := state.UseState[*gatewayv1.App](c, nil)
	chatAppOpen, setChatAppOpen := state.UseState(c, chatAppDialog{})

	// Pairing modals & confirmations
	pairCodeOpen, setPairCodeOpen := state.UseState(c, false)
	pairCodeVal, setPairCodeVal := state.UseState(c, "")
	pairAddOpen, setPairAddOpen := state.UseState(c, false)
	pairAddPlat, setPairAddPlat := state.UseState(c, "")
	pairAddUser, setPairAddUser := state.UseState(c, "")
	pairAddName, setPairAddName := state.UseState(c, "")
	pairBlockOpen, setPairBlockOpen := state.UseState(c, false)
	pairBlockPlat, setPairBlockPlat := state.UseState(c, "")
	pairBlockUser, setPairBlockUser := state.UseState(c, "")
	pairBlockName, setPairBlockName := state.UseState(c, "")
	pairSearch, setPairSearch := state.UseState(c, "")
	confirmPairApprove, setConfirmPairApprove := state.UseState[*accessv1.Pairing](c, nil)
	confirmPairDeny, setConfirmPairDeny := state.UseState[*accessv1.Pairing](c, nil)
	confirmPairBlockPending, setConfirmPairBlockPending := state.UseState[*accessv1.Pairing](c, nil)
	confirmPairRevoke, setConfirmPairRevoke := state.UseState[*accessv1.Person](c, nil)
	confirmPairBlockPerson, setConfirmPairBlockPerson := state.UseState[*accessv1.Person](c, nil)
	confirmPairClearPlat, setConfirmPairClearPlat := state.UseState[*string](c, nil)

	// Bots modals
	botAddOpen, setBotAddOpen := state.UseState(c, false)
	botAddProfile, setBotAddProfile := state.UseState(c, "")
	botAddTitle, setBotAddTitle := state.UseState(c, "")
	botEditTarget, setBotEditTarget := state.UseState[*botsv1.Bot](c, nil)
	botEditTitle, setBotEditTitle := state.UseState(c, "")
	botMsgTarget, setBotMsgTarget := state.UseState[*botsv1.Bot](c, nil)
	botMsgText, setBotMsgText := state.UseState(c, "")
	confirmRemoveBot, setConfirmRemoveBot := state.UseState[*botsv1.Bot](c, nil)
	botOpen, setBotOpen := state.UseState(c, "")
	pairingSecRef := state.UseRef[*element.Host](c, nil)
	botsSecRef := state.UseRef[*element.Host](c, nil)
	scrolledNavRef := state.UseRef(c, ^uint64(0))

	updateData := func(fn func(*roomsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	reloadMeta := func() {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *roomsData) {
				d.AccessLoaded = true
				d.ChatAppsLoaded = true
				d.AccessErr = "Disconnected from server"
				d.GatewayErr = "Disconnected from server"
			})
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			var wg sync.WaitGroup
			if svcs.Access != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					acc, err := svcs.Access.List(bg, &accessv1.ListRequest{})
					updateData(func(d *roomsData) {
						d.AccessLoaded = true
						if err != nil {
							d.AccessErr = rt.DescribeError(err).Message
						} else {
							d.AccessErr = ""
							d.Access = acc
						}
					})
				}()
			} else {
				updateData(func(d *roomsData) { d.AccessLoaded = true })
			}
			if svcs.Rooms != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					caps, err := svcs.Rooms.Capabilities(bg, &roomsv1.CapabilitiesRequest{})
					updateData(func(d *roomsData) {
						if err != nil {
							d.CapsErr = rt.DescribeError(err).Message
						} else {
							d.CapsErr = ""
							d.RoomCaps = caps
						}
					})
				}()
			}
			if svcs.Gateway != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					gw, err := svcs.Gateway.List(bg, &gatewayv1.ListRequest{})
					updateData(func(d *roomsData) {
						d.ChatAppsLoaded = true
						if err != nil {
							d.GatewayErr = rt.DescribeError(err).Message
						} else if gw != nil {
							d.GatewayErr = ""
							d.Gateway = gw
						}
					})
				}()
			}
			wg.Wait()
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		reloadMeta()
		cli := p.Runtime.Client()
		if cli == nil {
			updateData(func(d *roomsData) {
				d.RoomsLoaded = true
				d.BotsLoaded = true
				d.ChatAppsLoaded = true
			})
			return nil
		}
		var rfPtr atomic.Pointer[icebath.RoomsFollower]
		rf := cli.FollowRooms(p.Runtime.Ctx(), &roomsv1.WatchRequest{Disbanded: true}, func(*roomsv1.WatchResponse) {
			if f := rfPtr.Load(); f != nil {
				rms := append([]*roomsv1.Room(nil), f.Rooms()...)
				updateData(func(d *roomsData) {
					d.RoomsLoaded = true
					d.Rooms = rms
				})
			}
		}, icebath.FollowOptions{})
		rfPtr.Store(rf)

		var bfPtr atomic.Pointer[icebath.BotsFollower]
		bf := cli.FollowBots(p.Runtime.Ctx(), &botsv1.WatchRequest{}, func(*botsv1.WatchResponse) {
			if f := bfPtr.Load(); f != nil {
				var bts []*botsv1.Bot
				var others []string
				var unreached []*botsv1.Unreached
				if r := f.Roster(); r != nil {
					bts = append([]*botsv1.Bot(nil), r.GetBots()...)
					others = append([]string(nil), r.GetOthers()...)
					unreached = append([]*botsv1.Unreached(nil), r.GetUnreached()...)
				}
				updateData(func(d *roomsData) {
					d.BotsLoaded = true
					d.Bots = bts
					d.BotOthers = others
					d.BotUnreached = unreached
				})
			}
		}, icebath.FollowOptions{})
		bfPtr.Store(bf)

		gf := cli.FollowChatAppConnections(p.Runtime.Ctx(), &gatewayv1.ListRequest{}, func(resp *gatewayv1.ListResponse) {
			updateData(func(d *roomsData) {
				d.ChatAppsLoaded = true
				d.GatewayErr = ""
				d.Gateway = resp
			})
		}, icebath.FollowOptions{})

		sf := cli.FollowChatApps(p.Runtime.Ctx(), &setupv1.ChatAppsRequest{}, func(resp *setupv1.ChatAppsResponse) {
			updateData(func(d *roomsData) { d.Setup = resp })
		}, icebath.FollowOptions{})

		return func() {
			rf.Stop()
			bf.Stop()
			gf.Stop()
			sf.Stop()
		}
	}, state.On(p.Runtime, shellSnap.Profile))

	// Disbanded rooms stay out of the list until the user shows them.
	var rooms []*roomsv1.Room
	for _, rm := range data.Rooms {
		if showDisbanded || rm.GetDisbanded() == nil {
			rooms = append(rooms, rm)
		}
	}
	var disbandedBtn element.Node
	if slices.ContainsFunc(data.Rooms, func(rm *roomsv1.Room) bool { return rm.GetDisbanded() != nil }) {
		lbl := "Show disbanded"
		if showDisbanded {
			lbl = "Hide disbanded"
		}
		disbandedBtn = kit.SecondaryBtn("rooms-disbanded", lbl, style.ToneAuto, func() { setShowDisbanded(!showDisbanded) })
	}
	data.Rooms = rooms

	var currentRoom *roomsv1.Room
	roomID := activeRoom
	for _, rm := range data.Rooms {
		if rm.GetId() == roomID {
			currentRoom = rm
			break
		}
	}
	if currentRoom == nil && len(data.Rooms) > 0 {
		currentRoom = data.Rooms[0]
		roomID = currentRoom.GetId()
	}

	state.UseEffect(c, func() state.Cleanup {
		updateData(func(d *roomsData) {
			d.Events = nil
			d.RoomState = nil
			d.RoomErr = ""
			d.RoomGone = false
			d.RoomGoneWords = ""
			d.Uploads = nil
			d.EarlierBusy = false
			d.RoomLoaded = roomID == ""
		})
		cli := p.Runtime.Client()
		if cli == nil || roomID == "" {
			return nil
		}
		var fPtr atomic.Pointer[icebath.RoomFollower]
		f := cli.FollowRoom(p.Runtime.Ctx(), &roomsv1.FollowRequest{Room: roomID, Tail: roomLogPage, Disbanded: true}, func(icebath.RoomChange) {
			if curF := fPtr.Load(); curF != nil {
				evs := append([]*roomsv1.Event(nil), curF.Events()...)
				st := curF.State()
				ups := curF.Uploads().GetUploads()
				gone, goneWords := curF.Gone()
				updateData(func(d *roomsData) {
					d.RoomLoaded = true
					d.RoomErr = ""
					d.Events = evs
					d.RoomState = st
					d.Uploads = ups
					d.RoomGone = gone
					d.RoomGoneWords = goneWords
				})
			}
		}, icebath.FollowOptions{Events: func(ev icebath.FollowEvent) {
			if ev.Kind == icebath.FollowEnded && ev.Err != nil {
				updateData(func(d *roomsData) {
					d.RoomLoaded = true
					d.RoomErr = rt.DescribeError(ev.Err).Message
				})
			}
		}})
		fPtr.Store(f)
		followRef.Current.Store(f)
		return func() { f.Stop() }
	}, state.On(p.Runtime, roomID, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		setSection(initSec)
		return nil
	}, state.On(initSec, p.NavSeq))

	svcs := p.Runtime.Services()
	openNewRoom := func() {
		setCreateName("")
		var sel []string
		defaultMems := shellSnap.Profile
		if data.RoomCaps != nil && len(data.RoomCaps.GetProfiles()) > 0 {
			profs := data.RoomCaps.GetProfiles()
			maxShow := min(len(profs), 2)
			sel = append(sel, profs[:maxShow]...)
			defaultMems = strings.Join(sel, ", ")
		} else if shellSnap.Profile != "" {
			sel = []string{shellSnap.Profile}
		}
		setCreateSelected(sel)
		setCreateMembers(defaultMems)
		setCreatePeers(nil)
		setCreateOpen(true)
	}
	// Peers load while the dialog is open, also when it was opened before the room settings arrived.
	state.UseEffect(c, func() state.Cleanup {
		if !createOpen || !data.RoomCaps.GetPeers() || svcs == nil || svcs.Rooms == nil {
			return nil
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Rooms.Peers(bg, &roomsv1.PeersRequest{})
			if err != nil {
				return
			}
			var keyed []*roomsv1.Peer
			for _, peer := range resp.GetPeers() {
				if peer.GetKeyed() {
					keyed = append(keyed, peer)
				}
			}
			updateData(func(d *roomsData) { d.RoomPeers = keyed })
		}()
		return nil
	}, state.On(createOpen, data.RoomCaps.GetPeers()))

	loadEarlier := func() {
		f := followRef.Current.Load()
		if f == nil || data.EarlierBusy {
			return
		}
		updateData(func(d *roomsData) { d.EarlierBusy = true })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			_, err := f.Earlier(bg, roomLogPage)
			if err != nil && p.OnNotice != nil {
				p.OnNotice(rt.DescribeError(err).Message)
			}
			if followRef.Current.Load() != f {
				return
			}
			evs := append([]*roomsv1.Event(nil), f.Events()...)
			updateData(func(d *roomsData) {
				d.EarlierBusy = false
				d.Events = evs
			})
		}()
	}

	runGatewayFix := func(a *gatewayv1.App, consented bool) {
		if svcs == nil || svcs.Gateway == nil || a == nil {
			return
		}
		updateData(func(d *roomsData) {
			d.FixBusy = a.GetName()
			d.FixProgress = nil
		})
		go func() {
			defer updateData(func(d *roomsData) {
				d.FixBusy = ""
				d.FixProgress = nil
			})
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			stream, err := svcs.Gateway.Fix(bg, &gatewayv1.FixRequest{App: a.GetName(), Consented: consented})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			defer stream.Close()
			var said string
			for {
				msg, rerr := stream.Receive()
				if rerr != nil {
					if !errors.Is(rerr, io.EOF) {
						notice(rt.DescribeError(rerr).Message)
					}
					break
				}
				if prog := strings.TrimSpace(msg.GetProgress()); prog != "" {
					updateData(func(d *roomsData) {
						lines := append(slices.Clone(d.FixProgress), prog)
						if len(lines) > 8 {
							lines = lines[len(lines)-8:]
						}
						d.FixProgress = lines
					})
				}
				if s := strings.TrimSpace(msg.GetSaid()); s != "" {
					said = s
				}
			}
			if said != "" {
				notice(said)
			}
		}()
	}

	var extraLeft []element.Node
	if section == "rooms" && len(data.Rooms) > 0 && p.Viewport.W >= kit.WideFrom {
		extraLeft = append(extraLeft, kit.Hairline(t, 0))
		for i, rm := range data.Rooms {
			r := rm
			if r.GetDisbanded() != nil && (i == 0 || data.Rooms[i-1].GetDisbanded() == nil) {
				extraLeft = append(extraLeft, component.Text("Disbanded", style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2, Top: 1}, FlexShrink: style.Off}))
			}
			lbl := r.GetName()
			if lbl == "" {
				lbl = r.GetId()
			}
			extraLeft = append(extraLeft, kit.NavItem(t, "room-pick-"+r.GetId(), lbl, r.GetId() == roomID, func() {
				setActiveRoom(r.GetId())
			}))
		}
	}

	var rightPane element.Node
	var mergedRows []element.Node
	renderScrollSec := func(sec string) {
		switch sec {
		case "chatapps":
		meta := ""
		if data.Gateway != nil && (data.Gateway.GetConnected() > 0 || data.Gateway.GetEnabled() > 0) {
			meta = fmt.Sprintf("%d connected · %d enabled", data.Gateway.GetConnected(), data.Gateway.GetEnabled())
		}
		headActs := []element.Node{
			kit.SecondaryBtn("chatapps-refresh", "Refresh", style.ToneAuto, reloadMeta),
		}
		headActs = append(headActs, chatMessageButton(p))
		rows := []element.Node{
			kit.SectionHead(t, "Chat apps", meta, headActs...),
			renderChatAppNotices(t, data.Setup),
		}
		if data.GatewayErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 1,
				component.Row(component.Props{Width: style.Full, AlignItems: style.Center, Gap: 1},
					component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0},
						component.Text("Could not load chat apps", style.Style{FG: t.Danger, Attrs: style.Bold}),
						component.Text(data.GatewayErr, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
					),
					kit.SecondaryBtn("chatapps-retry", "Retry", style.ToneAuto, reloadMeta),
				),
			))
		}
		if data.FixBusy != "" && len(data.FixProgress) > 0 {
			var progNodes []element.Node
			progNodes = append(progNodes, kit.LoadingRow(t, "Fixing "+data.FixBusy+"..."))
			for _, line := range data.FixProgress {
				progNodes = append(progNodes, component.Text(line, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			rows = append(rows, kit.TintPanel(t, style.Primary, 2, 1, progNodes...))
		}
		if !data.ChatAppsLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading chat apps..."))
		} else if data.Gateway == nil || len(data.Gateway.GetApps()) == 0 {
			if data.GatewayErr == "" {
				var emptyAct element.Node
				if p.OnNavigate != nil {
					emptyAct = kit.PrimaryBtn("chatapps-empty-cfg", "Open settings", style.Primary, func() {
						p.OnNavigate(nav.SettingsRoute(nav.SettingsIntegrations, "channels", "gateway", ""))
					})
				}
				rows = append(rows, kit.EmptyState(t, "No chat apps configured", "Connect Telegram, Slack, Discord, or Matrix from Settings", emptyAct))
			}
		} else {
			var cardRows []element.Node
			for _, appEntry := range data.Gateway.GetApps() {
				a := appEntry
				dot := style.NoColor
				switch a.GetState() {
				case gatewayv1.State_STATE_CONNECTED:
					dot = t.Success
				case gatewayv1.State_STATE_FAILED:
					dot = t.Danger
				case gatewayv1.State_STATE_CONNECTING, gatewayv1.State_STATE_INCOMPLETE:
					dot = t.Warning
				default:
					if a.GetWaits() {
						dot = t.Warning
					}
				}
				var metaParts []string
				if standing := strings.TrimSpace(a.GetStanding()); standing != "" {
					metaParts = append(metaParts, standing)
				}
				if acc := strings.TrimSpace(a.GetAccount()); acc != "" {
					metaParts = append(metaParts, acc)
				}
				if a.GetPaused() {
					metaParts = append(metaParts, "retries paused")
				} else if a.GetState() == gatewayv1.State_STATE_FAILED {
					if a.GetAttempts() > 0 {
						metaParts = append(metaParts, kit.Plural(int(a.GetAttempts()), "attempt", "attempts"))
					}
					if nxt := a.GetNext(); nxt != nil {
						metaParts = append(metaParts, "next retry "+roomTime(nxt))
					}
				}
				if a.GetAttention() {
					metaParts = append(metaParts, "needs attention")
				}
				if a.GetFailing() != nil && a.GetState() == gatewayv1.State_STATE_FAILED {
					metaParts = append(metaParts, "failing since "+roomTime(a.GetFailing()))
				} else if a.GetSince() != nil && a.GetState() == gatewayv1.State_STATE_CONNECTED {
					metaParts = append(metaParts, "since "+roomTime(a.GetSince()))
				}
				if needs := strings.TrimSpace(a.GetNeeds()); needs != "" {
					metaParts = append(metaParts, "needs "+needs)
				}
				if rem := strings.TrimSpace(a.GetRemedy().GetState()); rem != "" && !strings.EqualFold(rem, a.GetStanding()) {
					metaParts = append(metaParts, rem)
				}
				var descParts []string
				if prob := strings.TrimSpace(a.GetProblem()); prob != "" {
					descParts = append(descParts, prob)
				}
				if note := strings.TrimSpace(a.GetNote()); note != "" {
					descParts = append(descParts, note)
				}
				if wh := strings.TrimSpace(a.GetWebhook()); wh != "" {
					descParts = append(descParts, "Webhook: "+wh)
				}
				if len(descParts) == 0 {
					if about := strings.TrimSpace(a.GetAbout()); about != "" {
						descParts = append(descParts, about)
					}
				}
				desc := strings.Join(descParts, "\n")
				var right []element.Node
				canTurnOn := false
				canTurnOff := false
				if svcs != nil && svcs.Gateway != nil {
					for _, act := range a.GetActions() {
						switch act {
						case gatewayv1.AppAction_APP_ACTION_FIX:
							lbl := "Fix"
							if data.FixBusy == a.GetName() {
								lbl = "Fixing..."
							}
							right = append(right, kit.PrimaryBtn("gw-fix-"+a.GetName(), lbl, style.Primary, func() {
								if data.FixBusy != "" {
									return
								}
								if strings.TrimSpace(a.GetFixAsk()) != "" {
									setConfirmFixApp(a)
									return
								}
								runGatewayFix(a, false)
							}))
						case gatewayv1.AppAction_APP_ACTION_RECONNECT:
							right = append(right, kit.SecondaryBtn("gw-reconn-"+a.GetName(), "Reconnect", style.ToneAuto, func() {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
									defer cancel()
									if _, err := svcs.Gateway.Reconnect(bg, &gatewayv1.ReconnectRequest{App: a.GetName(), RequestId: rand.Text()}); err != nil {
										notice(rt.DescribeError(err).Message)
									} else {
										notice("Reconnecting " + a.GetTitle())
									}
								}()
							}))
						case gatewayv1.AppAction_APP_ACTION_TURN_ON:
							canTurnOn = true
						case gatewayv1.AppAction_APP_ACTION_TURN_OFF:
							canTurnOff = true
						}
					}
				}
				copyWH := func(wh string) {
					if curApp == nil {
						notice("Clipboard unavailable")
					} else if err := curApp.Clipboard().Write(wh); err != nil {
						notice("Copied in-app (terminal has no clipboard access)")
					} else {
						notice("Copied webhook URL")
					}
				}
				if menu := chatAppMenu(p, a, findChatAppSetup(data.Setup, a.GetName()), setChatAppOpen, copyWH); menu != nil {
					right = append(right, menu)
				}
				if secKey := a.GetSection(); secKey != "" && p.OnNavigate != nil {
					right = append(right, kit.SecondaryBtn("gw-cfg-"+a.GetName(), "Configure", style.ToneAuto, func() {
						p.OnNavigate(nav.ResolveConfigRoute(secKey, secKey))
					}))
				}
				if svcs != nil && svcs.Gateway != nil && (canTurnOn || canTurnOff) {
					isOn := canTurnOff && !canTurnOn
					appName := a.GetName()
					right = append(right, component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "gw-toggle-" + appName, Tooltip: "Enable or disable " + a.GetTitle()},
							Value: state.Bind(isOn, func(next bool) {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
									defer cancel()
									if _, err := svcs.Gateway.Turn(bg, &gatewayv1.TurnRequest{App: appName, On: next}); err != nil {
										notice(rt.DescribeError(err).Message)
									}
								}()
							}),
						},
					}))
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, a.GetTitle(), strings.Join(metaParts, " · "), desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rows = append(rows, connectorPanel(p))
		rows = append(rows, renderChatAppCatalog(t, data.Setup, data.InstallBusy, setChatAppOpen))
		mergedRows = append(mergedRows, rows...)

	case "pairing":
		var pending []*accessv1.Pairing
		var approved, blocked []*accessv1.Person
		var accessApps []*accessv1.App
		var accessProblems []string
		if data.Access != nil {
			pending = data.Access.GetPending()
			approved = data.Access.GetApproved()
			blocked = data.Access.GetBlocked()
			accessApps = data.Access.GetApps()
			accessProblems = data.Access.GetProblems()
		}
		defaultPlat := ""
		if len(accessApps) > 0 {
			defaultPlat = accessApps[0].GetName()
		}
		approveCodeBtn := kit.PrimaryBtn("pair-by-code", "Approve code", style.Primary, func() {
			setPairCodeVal("")
			setPairCodeOpen(true)
		})
		if section == "chatapps_all" {
			approveCodeBtn = kit.SecondaryBtn("pair-by-code", "Approve code", style.ToneAuto, func() {
				setPairCodeVal("")
				setPairCodeOpen(true)
			})
		}
		headActs := []element.Node{
			approveCodeBtn,
			kit.SecondaryBtn("pair-add-user", "+ Add user", style.ToneAuto, func() {
				setPairAddPlat(defaultPlat)
				setPairAddUser("")
				setPairAddName("")
				setPairAddOpen(true)
			}),
			kit.SecondaryBtn("pair-block-open", "Block user", style.ToneAuto, func() {
				setPairBlockPlat(defaultPlat)
				setPairBlockUser("")
				setPairBlockName("")
				setPairBlockOpen(true)
			}),
		}
		if len(pending) > 0 && svcs != nil && svcs.Access != nil {
			headActs = append(headActs, kit.SecondaryBtn("pair-clear-all", "Clear pending", style.Danger, func() {
				all := ""
				setConfirmPairClearPlat(&all)
			}))
		}
		if p.OnNavigate != nil {
			headActs = append(headActs, kit.SecondaryBtn("pair-settings", "Access settings", style.ToneAuto, func() {
				p.OnNavigate(nav.ResolveConfigRoute("gateway.access", "gateway"))
			}))
		}
		headActs = append(headActs, kit.SecondaryBtn("pair-refresh", "Refresh", style.ToneAuto, reloadMeta))
		pairSub := "Approve or manage direct-message access across chat apps"
		if life := data.Access.GetLifetime(); life > 0 {
			pairSub += " · codes expire after " + kit.FormatDurationShort(time.Duration(life)*time.Second)
		}
		rows := []element.Node{
			component.Box(component.Props{Width: style.Full, Ref: pairingSecRef},
				kit.SectionHead(t, "Access control", pairSub, headActs...),
			),
		}
		if data.AccessErr != "" {
			rows = append(rows, kit.TintPanel(t, style.Danger, 2, 1,
				component.Row(component.Props{Width: style.Full, AlignItems: style.Center, Gap: 1},
					component.Col(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Gap: 0},
						component.Text("Could not load access lists", style.Style{FG: t.Danger, Attrs: style.Bold}),
						component.Text(data.AccessErr, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
					),
					kit.SecondaryBtn("pair-retry", "Retry", style.ToneAuto, reloadMeta),
				),
			))
		}
		if len(accessProblems) > 0 {
			var probNodes []element.Node
			for _, prob := range accessProblems {
				probNodes = append(probNodes, kit.StatusRow(t.Warning, t.FGSecondary, prob))
			}
			rows = append(rows, kit.TintPanel(t, style.Warning, 2, 1, probNodes...))
		}
		if !data.AccessLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking access lists..."))
		} else {
			if len(accessApps) > 0 {
				var appRows []element.Node
				for _, a := range accessApps {
					dot := t.FGDisabled
					st := "off"
					if a.GetOn() {
						dot = t.Success
						st = "active"
					}
					appRows = append(appRows, kit.DotListRow(t, dot, cmp.Or(a.GetTitle(), a.GetName()), st, a.GetSummary()))
				}
				if card := kit.GroupCard(t, "Platform access policies", "", nil, appRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if len(pending) == 0 && len(approved) == 0 && len(blocked) == 0 {
				if data.AccessErr == "" {
					rows = append(rows, kit.EmptyState(t, "No pairing requests", "Incoming DM verification requests and approved senders appear here.", nil))
				}
			} else {
				if len(pending) > 0 {
					var cardRows []element.Node
					var pendingPlats []string
					seenPlat := map[string]bool{}
					for _, pr := range pending {
						pair := pr
						if pl := pair.GetPlatform(); pl != "" && !seenPlat[pl] {
							seenPlat[pl] = true
							pendingPlats = append(pendingPlats, pl)
						}
						who := cmp.Or(pair.GetName(), pair.GetUser())
						metaBits := []string{pair.GetPlatform(), pair.GetUser()}
						if len(pair.GetAliases()) > 0 {
							metaBits = append(metaBits, "aka "+strings.Join(pair.GetAliases(), ", "))
						}
						if asked := pair.GetAsked(); asked != nil {
							metaBits = append(metaBits, "asked "+roomTime(asked))
						}
						if exp := pair.GetExpires(); exp != nil {
							metaBits = append(metaBits, "expires "+roomTime(exp))
						}
						cardRows = append(cardRows, kit.ListRow(t, who, strings.Join(metaBits, " · "), pair.GetGrants(),
							kit.PrimaryBtn("pair-ok-"+pair.GetId(), "Approve", style.Primary, func() {
								setConfirmPairApprove(pair)
							}),
							kit.SecondaryBtn("pair-deny-"+pair.GetId(), "Deny", style.ToneAuto, func() {
								setConfirmPairDeny(pair)
							}),
							kit.SecondaryBtn("pair-blk-"+pair.GetId(), "Block", style.Danger, func() {
								setConfirmPairBlockPending(pair)
							}),
						))
					}
					var hdrRight element.Node
					if len(pendingPlats) > 1 && svcs != nil && svcs.Access != nil {
						var clrOpts []kit.SplitOption
						for _, pl := range pendingPlats {
							plat := pl
							clrOpts = append(clrOpts, kit.SplitOption{
								ID:     "pair-clear-" + plat,
								Label:  "Clear " + plat,
								Danger: true,
								Run: func() {
									v := plat
									setConfirmPairClearPlat(&v)
								},
							})
						}
						hdrRight = kit.SplitButton(kit.SplitButtonProps{
							ID:        "pair-clear-plat",
							Label:     "Clear by platform",
							OnDefault: nil,
							Options:   clrOpts,
						})
					}
					if card := kit.GroupCard(t, "Pending requests", fmt.Sprintf("%d waiting", len(cardRows)), hdrRight, cardRows...); card != nil {
						rows = append(rows, card)
					}
				}
				if len(approved) > 0 {
					var searchNode element.Node
					if len(approved) > 3 {
						searchNode = component.Input(component.InputProps{
							TextField: component.TextField{
								Field: component.Field[string]{
									Props: component.Props{ID: "pair-approved-search", Width: style.Cells(28), Elevation: -1},
									Value: state.Bind(pairSearch, setPairSearch),
								},
								Placeholder: "Filter approved...",
							},
							Prefix: "⌕ ",
						})
					}
					q := strings.ToLower(strings.TrimSpace(pairSearch))
					var cardRows []element.Node
					for i, ap := range approved {
						person := ap
						if q != "" {
							hay := strings.ToLower(strings.Join(append([]string{
								person.GetName(), person.GetUser(), person.GetPlatform(), person.GetThrough(), accessOriginLabel(person.GetOrigin()),
							}, person.GetAliases()...), " "))
							if !strings.Contains(hay, q) {
								continue
							}
						}
						who := cmp.Or(person.GetName(), person.GetUser())
						plat := person.GetPlatform()
						isShared := person.GetOrigin() == accessv1.Origin_ORIGIN_SHARED || plat == ""
						if plat == "" {
							plat = "shared"
						}
						metaBits := []string{plat, person.GetUser()}
						if orig := accessOriginLabel(person.GetOrigin()); orig != "" {
							metaBits = append(metaBits, orig)
						}
						if through := strings.TrimSpace(person.GetThrough()); through != "" {
							metaBits = append(metaBits, "via "+through)
						}
						if at := person.GetAt(); at != nil {
							metaBits = append(metaBits, roomTime(at))
						}
						desc := ""
						if len(person.GetAliases()) > 0 {
							desc = "Aliases: " + strings.Join(person.GetAliases(), ", ")
						}
						idSuffix := fmt.Sprintf("%d-%s", i, person.GetUser())
						rowActs := []element.Node{
							kit.SecondaryBtn("pair-rev-"+idSuffix, "Revoke", style.ToneAuto, func() {
								setConfirmPairRevoke(person)
							}),
						}
						if !isShared {
							rowActs = append(rowActs, kit.SecondaryBtn("pair-pblk-"+idSuffix, "Block", style.Danger, func() {
								setConfirmPairBlockPerson(person)
							}))
						}
						cardRows = append(cardRows, kit.ListRow(t, who, strings.Join(metaBits, " · "), desc, rowActs...))
					}
					if len(cardRows) == 0 && q != "" {
						cardRows = append(cardRows, kit.EmptyState(t, "No matching approved senders", "Try a different filter.", nil))
					}
					if card := kit.GroupCard(t, "Approved senders", fmt.Sprintf("%d approved", len(approved)), searchNode, cardRows...); card != nil {
						rows = append(rows, card)
					}
				}
				if len(blocked) > 0 {
					var cardRows []element.Node
					for i, bp := range blocked {
						person := bp
						who := cmp.Or(person.GetName(), person.GetUser())
						metaBits := []string{person.GetPlatform(), person.GetUser()}
						if at := person.GetAt(); at != nil {
							metaBits = append(metaBits, "blocked "+roomTime(at))
						}
						desc := ""
						if len(person.GetAliases()) > 0 {
							desc = "Aliases: " + strings.Join(person.GetAliases(), ", ")
						}
						idSuffix := fmt.Sprintf("%d-%s", i, person.GetUser())
						cardRows = append(cardRows, kit.ListRow(t, who, strings.Join(metaBits, " · "), desc,
							kit.SecondaryBtn("pair-unblk-"+idSuffix, "Unblock", style.ToneAuto, func() {
								if svcs == nil || svcs.Access == nil {
									return
								}
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
									defer cancel()
									if _, err := svcs.Access.Unblock(bg, &accessv1.PersonRequest{Platform: person.GetPlatform(), User: person.GetUser(), RequestId: rand.Text()}); err != nil {
										notice(rt.DescribeError(err).Message)
									} else {
										notice("Unblocked " + who)
									}
									reloadMeta()
								}()
							}),
						))
					}
					if card := kit.GroupCard(t, "Blocked senders", fmt.Sprintf("%d blocked", len(cardRows)), nil, cardRows...); card != nil {
						rows = append(rows, card)
					}
				}
			}
		}
		mergedRows = append(mergedRows, rows...)

	case "bots":
		meta := ""
		if len(data.Bots) > 0 {
			meta = fmt.Sprintf("%d registered", len(data.Bots))
		}
		var headActs []element.Node
		if svcs != nil && svcs.Bots != nil {
			openBotAdd := func() {
				defProf := ""
				if len(data.BotOthers) > 0 {
					defProf = data.BotOthers[0]
				}
				setBotAddProfile(defProf)
				setBotAddTitle("")
				setBotAddOpen(true)
			}
			if section == "chatapps_all" {
				headActs = append(headActs, kit.SecondaryBtn("bot-add-open", "+ Register bot", style.ToneAuto, openBotAdd))
			} else {
				headActs = append(headActs, kit.PrimaryBtn("bot-add-open", "+ Register bot", style.Primary, openBotAdd))
			}
		}
		if p.OnNavigate != nil {
			headActs = append(headActs, kit.SecondaryBtn("bot-profiles-link", "Profiles", style.ToneAuto, func() {
				p.OnNavigate(nav.SettingsRoute(nav.SettingsSecurity, "profiles", "profiles", ""))
			}))
		}
		rows := []element.Node{
			component.Box(component.Props{Width: style.Full, Ref: botsSecRef},
				kit.SectionHead(t, "Bots", meta, headActs...),
			),
		}
		if len(data.BotUnreached) > 0 {
			var unRows []element.Node
			for _, u := range data.BotUnreached {
				unRows = append(unRows, kit.DotListRow(t, t.Warning, u.GetPeer(), "unreachable", u.GetWhy()))
			}
			if card := kit.GroupCard(t, "Unreachable peers", kit.Plural(len(unRows), "peer", "peers"), nil, unRows...); card != nil {
				rows = append(rows, card)
			}
		}
		if !data.BotsLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading bot roster..."))
		} else if len(data.Bots) == 0 {
			var emptyAct element.Node
			if p.OnNavigate != nil {
				emptyAct = kit.SecondaryBtn("bot-empty-profiles", "Open profiles", style.ToneAuto, func() {
					p.OnNavigate(nav.SettingsRoute(nav.SettingsSecurity, "profiles", "profiles", ""))
				})
			}
			rows = append(rows, kit.EmptyState(t, "No bots registered", "Profiles and teammates appear here when added to the bot roster.", emptyAct))
		} else {
			var cardRows []element.Node
			for _, botEntry := range data.Bots {
				b := botEntry
				dot := t.FGSecondary
				st := b.GetStanding()
				chatSt := b.GetChat()
				isPaused := st != nil && st.GetPaused() != nil
				if isPaused {
					dot = t.Warning
				} else if (st != nil && st.GetRunning() > 0) || (chatSt != nil && chatSt.GetBusy()) {
					dot = t.Primary
				} else if b.Online != nil {
					if b.GetOnline() {
						dot = t.Success
					} else {
						dot = t.FGSecondary
					}
				} else if b.GetProfile() != "" {
					dot = t.Success
				} else if b.GetPeer() != "" || b.GetLink() != "" {
					dot = t.Primary
				}
				desc := strings.TrimSpace(b.GetRole())
				if desc == "" {
					desc = strings.TrimSpace(b.GetDescription())
				}
				if work := strings.TrimSpace(st.GetWorking()); work != "" {
					if desc != "" {
						desc = "Running " + work + " · " + desc
					} else {
						desc = "Running " + work
					}
				}
				metaBits := []string{"@" + b.GetHandle()}
				if b.GetSelf() {
					metaBits = append(metaBits, "this profile")
				}
				if b.GetTeammate() {
					metaBits = append(metaBits, "teammate")
				}
				if b.GetPeer() != "" {
					metaBits = append(metaBits, b.GetPeer())
				} else if b.GetLinkLabel() != "" {
					metaBits = append(metaBits, b.GetLinkLabel())
				}
				if cs := strings.TrimSpace(chatSt.GetState()); cs != "" && cs != "idle" {
					metaBits = append(metaBits, roomsBotChatStateLabel(cs))
				}
				if st != nil {
					if st.GetRunning() > 0 {
						metaBits = append(metaBits, fmt.Sprintf("%d running", st.GetRunning()))
					}
					if st.GetQueued() > 0 {
						metaBits = append(metaBits, fmt.Sprintf("%d queued", st.GetQueued()))
					}
					if st.GetPaused() != nil {
						metaBits = append(metaBits, "paused until "+roomTime(st.GetPaused()))
					}
				}
				var right []element.Node
				if svcs != nil && svcs.Bots != nil {
					if isPaused {
						right = append(right, kit.PrimaryBtn("bot-unpause-"+b.GetHandle(), "Unpause", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Bots.Unpause(bg, &botsv1.UnpauseRequest{Bot: b.GetHandle()}); err != nil {
									notice(rt.DescribeError(err).Message)
								}
							}()
						}))
					}
					right = append(right, kit.SecondaryBtn("bot-open-"+b.GetHandle(), "Messages", style.ToneAuto, func() {
						setBotOpen(b.GetHandle())
					}))
					var extraOpts []kit.SplitOption
					if b.GetProfile() != "" {
						extraOpts = append(extraOpts, kit.SplitOption{
							ID:    "bot-edit-" + b.GetHandle(),
							Label: "Edit title",
							Run: func() {
								setBotEditTarget(b)
								setBotEditTitle(b.GetTitle())
							},
						})
					}
					if b.GetProfile() != "" && !b.GetSelf() {
						extraOpts = append(extraOpts, kit.SplitOption{
							ID:            "bot-rm-" + b.GetHandle(),
							Label:         "Remove",
							DividerBefore: len(extraOpts) > 0,
							Danger:        true,
							Run: func() {
								setConfirmRemoveBot(b)
							},
						})
					}
					openSend := func() {
						setBotMsgTarget(b)
						setBotMsgText("")
					}
					if len(extraOpts) > 0 {
						right = append(right, kit.SplitButton(kit.SplitButtonProps{
							ID:        "bot-msg-" + b.GetHandle(),
							Label:     "Send",
							OnDefault: openSend,
							Options:   extraOpts,
						}))
					} else {
						right = append(right, kit.SecondaryBtn("bot-msg-"+b.GetHandle(), "Send", style.ToneAuto, openSend))
					}
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, b.GetName(), strings.Join(metaBits, " · "), desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		mergedRows = append(mergedRows, rows...)
		}
	}

	wrapRoomBody := func(key string, children ...element.Node) element.Node {
		if p.InlineFlow {
			return kit.InlineBody(key, children...)
		}
		return kit.KeyedScrollBody(key, false, children...)
	}
	switch section {
	case "chatapps_all":
		renderScrollSec("chatapps")
		renderScrollSec("pairing")
		renderScrollSec("bots")
		rightPane = wrapRoomBody("rooms-sec-chatapps-all", mergedRows...)
	case "chatapps", "pairing", "bots":
		renderScrollSec(section)
		rightPane = wrapRoomBody("rooms-sec-"+section, mergedRows...)
	default:
		if !data.RoomsLoaded {
			var loadRows []element.Node
			loadRows = append(loadRows, kit.SectionHead(t, "Rooms", "Multi-agent and team channels",
				kit.PrimaryBtn("room-new-loading", "+ New room", style.Primary, openNewRoom),
			))
			if data.CapsErr != "" {
				loadRows = append(loadRows, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text("Could not load room capabilities: "+data.CapsErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			}
			loadRows = append(loadRows, kit.LoadingRow(t, "Loading rooms..."))
			rightPane = kit.KeyedScrollBody("rooms-sec-loading", false, loadRows...)
		} else if roomID == "" {
			headActs := []element.Node{kit.PrimaryBtn("room-new-head", "+ New room", style.Primary, openNewRoom)}
			if disbandedBtn != nil {
				headActs = append([]element.Node{disbandedBtn}, headActs...)
			}
			var emptyRows []element.Node
			emptyRows = append(emptyRows, kit.SectionHead(t, "Rooms", "Multi-agent and team channels", headActs...))
			if data.CapsErr != "" {
				emptyRows = append(emptyRows, kit.TintPanel(t, style.Danger, 2, 1,
					component.Row(component.Props{Width: style.Full, AlignItems: style.Center, Gap: 1},
						component.Text("Could not load room capabilities: "+data.CapsErr, style.Style{FG: t.Danger, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
						kit.SecondaryBtn("rooms-caps-retry", "Retry", style.ToneAuto, reloadMeta),
					),
				))
			}
			emptyRows = append(emptyRows, kit.EmptyState(t, "No rooms yet", "Create a room to collaborate with multiple profiles or peer agents.", nil))
			rightPane = kit.KeyedScrollBody("rooms-sec-empty", false, emptyRows...)
		} else {
			roomName := roomID
			var metaParts []string
			activeRoomObj := currentRoom
			if data.RoomState != nil && data.RoomState.GetRoom() != nil {
				activeRoomObj = data.RoomState.GetRoom()
			}
			memberByID := map[string]*roomsv1.Member{}
			if activeRoomObj != nil {
				for _, m := range activeRoomObj.GetMembers() {
					memberByID[m.GetId()] = m
				}
				if activeRoomObj.GetName() != "" {
					roomName = activeRoomObj.GetName()
				}
				if n := len(activeRoomObj.GetMembers()); n > 0 {
					metaParts = append(metaParts, kit.Plural(n, "member", "members"))
				}
				if activeRoomObj.GetReplica() && activeRoomObj.GetHome() != "" {
					metaParts = append(metaParts, "synced from "+activeRoomObj.GetHome())
				}
				if at := activeRoomObj.GetDisbanded(); at != nil {
					metaParts = append(metaParts, "disbanded "+at.AsTime().Local().Format("Jan 2, 15:04"))
				}
			}
			disbanded := activeRoomObj.GetDisbanded() != nil

			resolveMemberName := func(id string) string {
				if m, ok := memberByID[id]; ok {
					return cmp.Or(m.GetName(), "@"+m.GetHandle(), id)
				}
				return id
			}
			resolveMemberHandle := func(id string) string {
				if m, ok := memberByID[id]; ok && m.GetHandle() != "" {
					return "@" + m.GetHandle()
				}
				return resolveMemberName(id)
			}

			var roomActs []element.Node
			if !p.Embedded && disbandedBtn != nil && p.Viewport.W >= kit.WideFrom {
				roomActs = append(roomActs, disbandedBtn)
			}
			roomActs = append(roomActs, kit.SecondaryBtn("room-new-btn", "+ New room", style.ToneAuto, openNewRoom))
			if svcs != nil && svcs.Rooms != nil && activeRoomObj != nil {
				if !disbanded {
					st := activeRoomObj.GetStatus()
					if st != nil && st.GetWorking() {
						roomActs = append(roomActs, kit.SecondaryBtn("room-stop-btn", "Stop", style.Danger, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Rooms.Stop(bg, &roomsv1.StopRequest{Room: roomID}); err != nil {
									notice(rt.DescribeError(err).Message)
								}
							}()
						}))
					}
					if st != nil && st.GetPause() != nil && st.GetPause().GetPaused() {
						pause := st.GetPause()
						discID := pause.GetDiscussion()
						grants, most := pause.GetGrants(), pause.GetMost()
						atCap := most > 0 && grants >= most
						if !atCap {
							contLbl := "Continue"
							if most > 0 {
								contLbl = fmt.Sprintf("Continue (%d/%d)", grants+1, most)
							}
							roomActs = append(roomActs, kit.PrimaryBtn("room-cont-btn", contLbl, style.Primary, func() {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
									defer cancel()
									resp, err := svcs.Rooms.Continue(bg, &roomsv1.ContinueRequest{Room: roomID, Discussion: discID, RequestId: rand.Text()})
									if err != nil {
										notice(rt.DescribeError(err).Message)
									} else if activeRoomObj.GetReplica() && resp.GetEvent().GetSeq() == 0 {
										notice("Queued for " + cmp.Or(activeRoomObj.GetHome(), "the host"))
									}
								}()
							}))
						}
					}
				}
				roomActs = append(roomActs, kit.SecondaryBtn("room-manage-btn", "Manage", style.ToneAuto, func() { setManageRoom(roomID) }))
				if !disbanded {
					rmCopy := activeRoomObj
					roomActs = append(roomActs, kit.SecondaryBtn("room-disband-btn", "Disband", style.Danger, func() {
						setConfirmDisband(rmCopy)
					}))
				}
			}

			var bodyChildren []element.Node
			bodyChildren = append(bodyChildren, kit.SectionHead(t, roomName, strings.Join(metaParts, " · "), roomActs...))

			// Compact / embedded room selector when left rail doesn't host room items
			if (p.Embedded || p.Viewport.W < kit.WideFrom) && (len(data.Rooms) > 0 || disbandedBtn != nil) {
				var opts []component.Choice[string]
				for _, rm := range data.Rooms {
					lbl := rm.GetName()
					if lbl == "" {
						lbl = rm.GetId()
					}
					if rm.GetDisbanded() != nil {
						lbl += " (disbanded)"
					}
					opts = append(opts, component.Choice[string]{
						Item:  component.Item{Label: lbl},
						Value: rm.GetId(),
					})
				}
				bodyChildren = append(bodyChildren, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
					component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "room-compact-picker", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
							Value: state.Bind(roomID, setActiveRoom),
						},
						Choices: component.Choices[string]{Options: opts},
					}),
					disbandedBtn,
				))
			}

			// Member presence & @handle strip
			if activeRoomObj != nil && len(activeRoomObj.GetMembers()) > 0 {
				taskByMember := map[string]*roomsv1.Task{}
				for _, tk := range activeRoomObj.GetStatus().GetTasks() {
					if _, exists := taskByMember[tk.GetMember()]; !exists || tk.GetStatus() == "running" {
						taskByMember[tk.GetMember()] = tk
					}
				}
				var presenceSpans []text.Span
				for mi, m := range activeRoomObj.GetMembers() {
					if mi > 0 {
						presenceSpans = append(presenceSpans, text.Span{Text: "  ", Ink: style.Ink{FG: t.FGSecondary}})
					}
					dotColor := t.Success
					suffix := ""
					if tk := taskByMember[m.GetId()]; tk != nil {
						switch tk.GetStatus() {
						case "running":
							dotColor = t.Primary
							if tool := strings.TrimSpace(tk.GetTool()); tool != "" {
								suffix = " (" + tool + ")"
							} else {
								suffix = " (replying)"
							}
						case "queued":
							dotColor = t.Warning
							suffix = " (queued)"
						case "stopping":
							dotColor = t.Warning
							suffix = " (stopping)"
						}
					}
					switch m.GetLink() {
					case "unavailable":
						dotColor = t.Danger
						suffix = " (offline)"
					case "reauthorize":
						dotColor = t.Warning
						suffix = " (reauthorize)"
					}
					if disbanded {
						dotColor = t.FGDisabled
					}
					presenceSpans = append(presenceSpans,
						text.Span{Text: "● ", Ink: style.Ink{FG: dotColor}},
						text.Span{Text: "@" + m.GetHandle(), Ink: style.Ink{FG: t.FG}},
					)
					if suffix != "" {
						presenceSpans = append(presenceSpans, text.Span{Text: suffix, Ink: style.Ink{FG: t.FGSecondary}})
					}
				}
				bodyChildren = append(bodyChildren, component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapWord, FlexShrink: style.Off}, presenceSpans...))
			}

			if data.RoomGone {
				bodyChildren = append(bodyChildren, kit.TintPanel(t, style.Warning, 2, 0,
					component.Text(cmp.Or(data.RoomGoneWords, "This room is no longer available here."), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
				))
			}
			if data.RoomErr != "" {
				bodyChildren = append(bodyChildren, kit.TintPanel(t, style.Danger, 2, 0,
					component.Text(data.RoomErr, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
				))
			}
			if activeRoomObj != nil && !disbanded {
				st := activeRoomObj.GetStatus()
				if st != nil && st.GetError() != "" && len(st.GetPending()) == 0 {
					bodyChildren = append(bodyChildren, kit.TintPanel(t, style.Warning, 2, 0,
						component.Text(st.GetError(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
					))
				}
				if pause := st.GetPause(); pause != nil && pause.GetPaused() && pause.GetMost() > 0 && pause.GetGrants() >= pause.GetMost() {
					bodyChildren = append(bodyChildren, kit.StatusRow(t.Warning, t.FGSecondary, fmt.Sprintf("Discussion reached its continuation limit (%d/%d). Send a new message to resume.", pause.GetGrants(), pause.GetMost())))
				}
			}

			downloadTimelineFile := func(f *roomsv1.File) {
				cli := p.Runtime.Client()
				if cli == nil || f == nil || data.TimelineFileBusy != "" {
					return
				}
				homeDir, _ := os.UserHomeDir()
				updateData(func(d *roomsData) { d.TimelineFileBusy = f.GetId() })
				go func() {
					defer updateData(func(d *roomsData) { d.TimelineFileBusy = "" })
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
					defer cancel()
					savedPath, err := cli.SaveRoomFile(bg, "", roomID, f.GetId(), homeDir)
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					notice("Saved " + savedPath)
				}()
			}

			var timeline []element.Node
			if !data.RoomLoaded {
				timeline = append(timeline, kit.LoadingRow(t, "Loading room timeline..."))
			} else if len(data.Events) == 0 {
				timeline = append(timeline, kit.EmptyState(t, "No messages yet", "Send a message below to start the room conversation.", nil))
			} else {
				if data.Events[0].GetSeq() > 1 {
					lbl := "Load earlier"
					if data.EarlierBusy {
						lbl = "Loading..."
					}
					timeline = append(timeline, component.Row(component.Props{Width: style.Full, FlexShrink: style.Off}, kit.SecondaryBtn("room-earlier", lbl, style.ToneAuto, loadEarlier)))
				}
				shownEvents := 0
				for _, ev := range data.Events {
					txt, isSystem, evFiles, evTo := roomsFormatEvent(ev)
					if txt == "" && len(evFiles) == 0 {
						continue
					}
					if shownEvents > 0 {
						timeline = append(timeline, kit.Hairline(t, 0))
					}
					shownEvents++
					who := roomsResolveActor(ev.GetActor(), memberByID, isSystem)
					ts := ""
					if ev.GetAt() != nil {
						ts = ev.GetAt().AsTime().Local().Format("15:04")
					}
					whoColor := t.Primary
					bodyColor := t.FG
					if isSystem {
						whoColor = t.FGSecondary
						bodyColor = t.FGSecondary
					}
					hdrSpans := []text.Span{{Text: who, Ink: style.Ink{FG: whoColor, Attrs: style.Bold}}}
					if len(evTo) > 0 {
						var toHandles []string
						for _, recID := range evTo {
							toHandles = append(toHandles, resolveMemberHandle(recID))
						}
						hdrSpans = append(hdrSpans, text.Span{Text: " → " + strings.Join(toHandles, ", "), Ink: style.Ink{FG: t.FGSecondary}})
					}
					if ts != "" {
						hdrSpans = append(hdrSpans, text.Span{Text: "  " + ts, Ink: style.Ink{FG: t.FGSecondary}})
					}
					evNodes := []element.Node{
						component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapNone}, hdrSpans...),
					}
					if txt != "" {
						evNodes = append(evNodes, component.Text(txt, style.Style{FG: bodyColor, TextWrap: style.WrapWord}))
					}
					for fi, fileItem := range evFiles {
						f := fileItem
						btnLbl := fmt.Sprintf("Download %s (%s)", f.GetName(), kit.FormatBytes(f.GetSize()))
						if data.TimelineFileBusy == f.GetId() {
							btnLbl = "Downloading " + f.GetName() + "..."
						}
						evNodes = append(evNodes, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
							kit.PlainBtn(fmt.Sprintf("room-ev-file-%d-%d", ev.GetSeq(), fi), btnLbl, t.Primary, true, func() {
								downloadTimelineFile(f)
							}),
						))
					}
					timeline = append(timeline, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, evNodes...))
				}
			}
			bodyChildren = append(bodyChildren, kit.KeyedScrollBody("room-log-"+roomID, true, timeline...))

			// Inline room approval cards when a member reply is waiting for approval (or answered)
			if activeRoomObj != nil && !disbanded && activeRoomObj.GetStatus() != nil && len(activeRoomObj.GetStatus().GetApprovals()) > 0 && svcs != nil && svcs.Rooms != nil {
				for _, apItem := range activeRoomObj.GetStatus().GetApprovals() {
					ap := apItem
					whoAsking := resolveMemberHandle(ap.GetMember())
					title := cmp.Or(ap.GetTitle(), "Approval required")
					if whoAsking != "" {
						title = whoAsking + " · " + title
					}
					if chosen := strings.TrimSpace(ap.GetChoice()); chosen != "" {
						chosenLabel := chosen
						for _, off := range ap.GetOffered() {
							if off.GetValue() == chosen && off.GetLabel() != "" {
								chosenLabel = off.GetLabel()
								break
							}
						}
						bodyChildren = append(bodyChildren, kit.TintPanel(t, style.Primary, 2, 0,
							component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold, TextWrap: style.WrapWord}),
							kit.StatusRow(t.Primary, t.FGSecondary, "Answered: "+chosenLabel+" — waiting for member to continue."),
						))
						continue
					}
					type offeredOpt struct {
						Value string
						Label string
						About string
					}
					var opts []offeredOpt
					for _, off := range ap.GetOffered() {
						opts = append(opts, offeredOpt{
							Value: off.GetValue(),
							Label: cmp.Or(off.GetLabel(), off.GetValue()),
							About: off.GetAbout(),
						})
					}
					if len(opts) == 0 {
						for _, ch := range ap.GetChoices() {
							opts = append(opts, offeredOpt{Value: ch, Label: ch})
						}
					}
					var choiceBtns []element.Node
					for ci, optItem := range opts {
						opt := optItem
						btnID := fmt.Sprintf("room-ap-%s-%d", ap.GetRequest(), ci)
						sendApprove := func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								_, err := svcs.Rooms.Approve(bg, &roomsv1.ApproveRequest{
									Room:       roomID,
									Member:     ap.GetMember(),
									Task:       ap.GetTask(),
									Generation: ap.GetGeneration(),
									Request:    ap.GetRequest(),
									Choice:     opt.Value,
									RequestId:  rand.Text(),
								})
								if err != nil {
									notice(rt.DescribeError(err).Message)
								}
							}()
						}
						var btn *element.Element
						if ci == 0 {
							btn = kit.PrimaryBtn(btnID, opt.Label, style.Primary, sendApprove)
						} else {
							tone := style.ToneAuto
							low := strings.ToLower(opt.Value + " " + opt.Label)
							if strings.Contains(low, "deny") || strings.Contains(low, "reject") {
								tone = style.Danger
							}
							btn = kit.SecondaryBtn(btnID, opt.Label, tone, sendApprove)
						}
						choiceBtns = append(choiceBtns, btn)
					}
					var apNodes []element.Node
					apNodes = append(apNodes, component.Text(title, style.Style{FG: t.Warning, Attrs: style.Bold, TextWrap: style.WrapWord}))
					if dl := ap.GetDeadline(); dl != nil {
						apNodes = append(apNodes, component.Text("Expires "+roomTime(dl), style.Style{FG: t.FGSecondary}))
					}
					if ap.GetCommand() != "" {
						apNodes = append(apNodes, component.Text(ap.GetCommand(), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
					}
					if ap.GetReason() != "" {
						apNodes = append(apNodes, component.Text(ap.GetReason(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
					}
					for _, opt := range opts {
						if opt.About != "" {
							apNodes = append(apNodes, component.Text(opt.Label+": "+opt.About, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
						}
					}
					if len(choiceBtns) > 0 {
						apNodes = append(apNodes, component.Row(component.Props{Gap: 1, FlexWrap: style.On}, choiceBtns...))
					}
					bodyChildren = append(bodyChildren, kit.TintPanel(t, style.Warning, 2, 1, apNodes...))
				}
			}

			if activeRoomObj != nil && !disbanded && len(activeRoomObj.GetStatus().GetPending()) > 0 {
				bodyChildren = append(bodyChildren, roomPendingPanel(roomPendingProps{Runtime: p.Runtime, Room: activeRoomObj, OnNotice: p.OnNotice}))
			}
			if ups := renderRoomUploads(t, p, roomID, data.Uploads); ups != nil && !disbanded {
				bodyChildren = append(bodyChildren, ups)
			}

			sendMsg := func() {
				if sending {
					return
				}
				body := strings.TrimSpace(msgText)
				var files []*roomsv1.File
				for _, up := range data.Uploads {
					files = append(files, up.GetFile())
				}
				if (body == "" && len(files) == 0) || svcs == nil || svcs.Rooms == nil {
					return
				}
				thread := strings.TrimSpace(msgThread)
				sender := strings.TrimSpace(msgSender)
				setSending(true)
				setMsgText("")
				go func() {
					defer setSending(false)
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.Rooms.Send(bg, &roomsv1.SendRequest{
						Room:   roomID,
						Text:   body,
						Files:  files,
						Thread: thread,
						Name:   sender,
					})
					if err != nil {
						setMsgText(body)
						notice(rt.DescribeError(err).Message)
						return
					}
					if activeRoomObj != nil && activeRoomObj.GetReplica() && resp.GetEvent().GetSeq() == 0 {
						notice("Queued for " + cmp.Or(activeRoomObj.GetHome(), "the host"))
					}
				}()
			}
			sendLabel := "Send"
			if sending {
				sendLabel = "Sending..."
			}
			var composer element.Node
			if disbanded {
				composer = kit.StatusRow(t.FGDisabled, t.FGSecondary, "This room is disbanded. Its log is read-only.")
			} else {
				var compRows []element.Node
				if sendOptsOpen {
					compRows = append(compRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
						component.Input(component.InputProps{
							TextField: component.TextField{
								Field: component.Field[string]{
									Props: component.Props{ID: "room-send-thread", FlexGrow: 1, FlexBasis: style.Zero, Elevation: -1},
									Value: state.Bind(msgThread, setMsgThread),
								},
								Placeholder: "Thread (optional)",
							},
						}),
						component.Input(component.InputProps{
							TextField: component.TextField{
								Field: component.Field[string]{
									Props: component.Props{ID: "room-send-name", FlexGrow: 1, FlexBasis: style.Zero, Elevation: -1},
									Value: state.Bind(msgSender, setMsgSender),
								},
								Placeholder: "Sender name (optional)",
							},
						}),
					))
				}
				optsLbl := "Options"
				if strings.TrimSpace(msgThread) != "" || strings.TrimSpace(msgSender) != "" {
					optsLbl = "Options*"
				}
				compRows = append(compRows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						kit.AutoTextArea(kit.AutoTextAreaProps{
							ID:            "room-send-input",
							Value:         state.Bind(msgText, setMsgText),
							Placeholder:   "Message room (@handle to address)...",
							MinRows:       1,
							MaxRows:       5,
							SubmitOnEnter: true,
							InModal:       false,
							OnSubmit:      func(string) { sendMsg() },
						}),
					),
					kit.SecondaryBtn("room-send-opts", optsLbl, style.ToneAuto, func() { setSendOptsOpen(!sendOptsOpen) }),
					kit.SecondaryBtn("room-attach-btn", "Attach", style.ToneAuto, func() { setAttachRoom(roomID) }),
					kit.PrimaryBtn("room-send-btn", sendLabel, style.Primary, sendMsg),
				))
				composer = component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, compRows...)
			}
			bodyChildren = append(bodyChildren, composer)
			rightPane = component.Col(component.Props{
				Width:     style.Full,
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinHeight: style.Zero,
				Padding:   style.Edges{Right: 1, Bottom: 1},
				Gap:       1,
			}, bodyChildren...)
		}
	}

	roomsLabel := "Rooms"
	if len(data.Rooms) > 0 {
		roomsLabel = fmt.Sprintf("Rooms (%d)", len(data.Rooms))
	}
	pairingLabel := "Access control"
	if data.Access != nil && len(data.Access.GetPending()) > 0 {
		pairingLabel = fmt.Sprintf("Access control (%d)", len(data.Access.GetPending()))
	}
	botsLabel := "Bots"
	if len(data.Bots) > 0 {
		botsLabel = fmt.Sprintf("Bots (%d)", len(data.Bots))
	}

	items := []kit.SegmentOption{
		{ID: "rooms-nav-rooms", Label: roomsLabel, Value: "rooms"},
		{ID: "rooms-nav-chatapps", Label: "Chat apps", Value: "chatapps"},
		{ID: "rooms-nav-pairing", Label: pairingLabel, Value: "pairing"},
		{ID: "rooms-nav-bots", Label: botsLabel, Value: "bots"},
	}

	var overlays []element.Node
	if chatAppOpen.Kind != "" {
		if dlg := renderChatAppDialog(t, curApp, p, chatAppOpen, data, updateData, func() { setChatAppOpen(chatAppDialog{}) }); dlg != nil {
			overlays = append(overlays, dlg)
		}
	}
	if botOpen != "" {
		overlays = append(overlays, BotDialog(BotDialogProps{
			Runtime:    p.Runtime,
			Handle:     botOpen,
			OnClose:    func() { setBotOpen("") },
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
		}))
	}
	if createOpen {
		availProfiles := data.RoomCaps.GetProfiles()
		submitCreate := func() {
			if createBusy || svcs == nil || svcs.Rooms == nil {
				return
			}
			name := strings.TrimSpace(createName)
			if name == "" {
				notice("Enter a room name.")
				return
			}
			var members []*roomsv1.Member
			if len(availProfiles) > 0 {
				for _, prof := range createSelected {
					if prof = strings.TrimSpace(prof); prof != "" {
						members = append(members, &roomsv1.Member{Profile: prof, Handle: prof})
					}
				}
			} else {
				for _, part := range strings.Split(createMembers, ",") {
					prof := strings.TrimSpace(part)
					if prof == "" {
						continue
					}
					members = append(members, &roomsv1.Member{Profile: prof, Handle: prof})
				}
			}
			for _, peer := range data.RoomPeers {
				if slices.Contains(createPeers, peer.GetName()) {
					members = append(members, &roomsv1.Member{Peer: peer.GetName(), PeerProfile: peer.GetProfile(), Handle: peer.GetName()})
				}
			}
			if len(members) == 0 && shellSnap.Profile != "" {
				members = append(members, &roomsv1.Member{Profile: shellSnap.Profile, Handle: shellSnap.Profile})
			}
			if least := int(data.RoomCaps.GetLeastMembers()); least > 0 && len(members) < least {
				notice(fmt.Sprintf("Select at least %s.", kit.Plural(least, "member", "members")))
				return
			}
			if most := int(data.RoomCaps.GetMostMembers()); most > 0 && len(members) > most {
				notice(fmt.Sprintf("Select at most %s.", kit.Plural(most, "member", "members")))
				return
			}
			setCreateBusy(true)
			go func() {
				defer setCreateBusy(false)
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				resp, err := svcs.Rooms.Create(bg, &roomsv1.CreateRequest{Name: name, Members: members})
				if err != nil {
					notice(rt.DescribeError(err).Message)
					return
				}
				setCreateOpen(false)
				if resp.GetRoom() != nil {
					setActiveRoom(resp.GetRoom().GetId())
				}
				notice("Created room " + name)
			}()
		}
		createLabel := "Create"
		if createBusy {
			createLabel = "Creating..."
		}
		var membersField element.Node
		if len(availProfiles) > 0 {
			var profOpts []component.Choice[string]
			for _, prof := range availProfiles {
				profOpts = append(profOpts, component.Choice[string]{Item: component.Item{Label: prof}, Value: prof})
			}
			memLabel := "Member profiles"
			if least, most := data.RoomCaps.GetLeastMembers(), data.RoomCaps.GetMostMembers(); least > 0 && most > 0 {
				memLabel = fmt.Sprintf("Member profiles (%d–%d)", least, most)
			}
			membersField = component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text(memLabel, style.Style{FG: t.FGSecondary}),
				component.MultiSelect(component.MultiSelectProps[string]{
					Field: component.Field[[]string]{
						Props: component.Props{ID: "room-new-members", Width: style.Full, MaxHeight: style.Cells(5)},
						Value: state.Bind(createSelected, setCreateSelected),
					},
					Choices: component.Choices[string]{Options: profOpts},
				}),
			)
		} else {
			membersField = component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Member profiles (comma-separated)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "room-new-members", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(createMembers, setCreateMembers),
						},
						Placeholder: "default",
						OnSubmit:    func(string) { submitCreate() },
					},
				}),
			)
		}
		var peerField element.Node
		if len(data.RoomPeers) > 0 {
			var opts []component.Choice[string]
			for _, peer := range data.RoomPeers {
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: peer.GetName(), Description: peer.GetUrl()}, Value: peer.GetName()})
			}
			peerField = component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Peer members (optional)", style.Style{FG: t.FGSecondary}),
				component.MultiSelect(component.MultiSelectProps[string]{
					Field: component.Field[[]string]{
						Props: component.Props{ID: "room-new-peers", Width: style.Full, MaxHeight: style.Cells(5)},
						Value: state.Bind(createPeers, setCreatePeers),
					},
					Choices: component.Choices[string]{Options: opts},
				}),
			)
		}
		var linkInfo element.Node
		if lnk := data.RoomCaps.GetLink(); lnk != nil {
			if lnk.GetEnabled() {
				linkInfo = kit.StatusRow(t.Success, t.FGSecondary, "Remote rooms can add this profile at "+lnk.GetUrl())
			} else if why := cmp.Or(lnk.GetReasonWords(), lnk.GetAdvice()); why != "" {
				linkInfo = kit.StatusRow(t.FGDisabled, t.FGSecondary, why)
			}
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "rooms-create-modal",
			Title:    "New room",
			Subtitle: "Create a shared conversation with one or more profiles",
			MaxWidth: 62,
			OnClose:  func() { setCreateOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("room-new-cancel", "Cancel", style.ToneAuto, func() { setCreateOpen(false) }),
				kit.PrimaryBtn("room-new-submit", createLabel, style.Primary, submitCreate),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Room name", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "room-new-name", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(createName, setCreateName),
						},
						Placeholder: "e.g. Architecture review",
						MaxLength:   int(data.RoomCaps.GetNameChars()),
						OnSubmit:    func(string) { submitCreate() },
					},
				}),
			),
			membersField,
			peerField,
			linkInfo,
		))
	}

	if manageRoom != "" && data.RoomState.GetRoom().GetId() == manageRoom {
		overlays = append(overlays, roomManageDialog(roomManageProps{
			Runtime:    p.Runtime,
			Room:       data.RoomState.GetRoom(),
			Settings:   data.RoomState.GetSettings(),
			Caps:       data.RoomCaps,
			OnNavigate: p.OnNavigate,
			OnNotice:   p.OnNotice,
			OnClose:    func() { setManageRoom("") },
		}))
	}
	if attachRoom != "" && attachRoom == roomID {
		overlays = append(overlays, roomAttachDialog(roomAttachProps{Runtime: p.Runtime, RoomID: attachRoom, OnClose: func() { setAttachRoom("") }}))
	}

	if confirmDisband != nil {
		rm := confirmDisband
		lbl := cmp.Or(rm.GetName(), rm.GetId())
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "rooms-disband-confirm",
			Title:        "Disband " + lbl + "?",
			Message:      "Disbanding stops active room replies and closes member sessions. The log remains readable until retention expires.",
			ConfirmLabel: "Disband",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmDisband(nil) },
			OnConfirm: func() {
				setConfirmDisband(nil)
				if svcs == nil || svcs.Rooms == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					if _, err := svcs.Rooms.Disband(bg, &roomsv1.DisbandRequest{Room: rm.GetId()}); err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice("Disbanded " + lbl)
					}
				}()
			},
		}))
	}

	if confirmFixApp != nil {
		a := confirmFixApp
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "gw-fix-confirm",
			Title:        "Fix " + a.GetTitle() + "?",
			Message:      a.GetFixAsk(),
			ConfirmLabel: "Fix and reconnect",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setConfirmFixApp(nil) },
			OnConfirm: func() {
				setConfirmFixApp(nil)
				runGatewayFix(a, true)
			},
		}))
	}

	if confirmPairApprove != nil {
		pair := confirmPairApprove
		who := cmp.Or(pair.GetName(), pair.GetUser())
		msg := fmt.Sprintf("Allow %s (%s on %s) to message this profile?", who, pair.GetUser(), pair.GetPlatform())
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "pair-approve-confirm",
			Title:        "Approve " + who + "?",
			Message:      msg,
			Detail:       pair.GetGrants(),
			ConfirmLabel: "Approve",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setConfirmPairApprove(nil) },
			OnConfirm: func() {
				setConfirmPairApprove(nil)
				if svcs == nil || svcs.Access == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					_, err := svcs.Access.Approve(bg, &accessv1.ApproveRequest{
						Platform:  pair.GetPlatform(),
						Id:        pair.GetId(),
						RequestId: rand.Text(),
					})
					if err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice("Approved " + who)
					}
					reloadMeta()
				}()
			},
		}))
	}

	if confirmPairDeny != nil {
		pair := confirmPairDeny
		who := cmp.Or(pair.GetName(), pair.GetUser())
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "pair-deny-confirm",
			Title:        "Deny " + who + "?",
			Message:      fmt.Sprintf("Dismiss the pairing request from %s (%s on %s).", who, pair.GetUser(), pair.GetPlatform()),
			ConfirmLabel: "Deny",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirmPairDeny(nil) },
			OnConfirm: func() {
				setConfirmPairDeny(nil)
				if svcs == nil || svcs.Access == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					_, err := svcs.Access.Deny(bg, &accessv1.DenyRequest{
						Platform:  pair.GetPlatform(),
						Id:        pair.GetId(),
						RequestId: rand.Text(),
					})
					if err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice("Denied " + who)
					}
					reloadMeta()
				}()
			},
		}))
	}

	if confirmPairBlockPending != nil {
		pair := confirmPairBlockPending
		who := cmp.Or(pair.GetName(), pair.GetUser())
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "pair-block-pending-confirm",
			Title:        "Block " + who + "?",
			Message:      fmt.Sprintf("Permanently block %s (%s) on %s. Future messages and pairing requests from this user will be ignored.", who, pair.GetUser(), pair.GetPlatform()),
			ConfirmLabel: "Block",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmPairBlockPending(nil) },
			OnConfirm: func() {
				setConfirmPairBlockPending(nil)
				if svcs == nil || svcs.Access == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					_, err := svcs.Access.Deny(bg, &accessv1.DenyRequest{
						Platform:  pair.GetPlatform(),
						Id:        pair.GetId(),
						Block:     true,
						RequestId: rand.Text(),
					})
					if err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice("Blocked " + who)
					}
					reloadMeta()
				}()
			},
		}))
	}

	if confirmPairRevoke != nil {
		person := confirmPairRevoke
		who := cmp.Or(person.GetName(), person.GetUser())
		plat := cmp.Or(person.GetPlatform(), "shared allowlist")
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "pair-revoke-confirm",
			Title:        "Revoke access for " + who + "?",
			Message:      fmt.Sprintf("Removes %s (%s) from %s.", who, person.GetUser(), plat),
			ConfirmLabel: "Revoke",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmPairRevoke(nil) },
			OnConfirm: func() {
				setConfirmPairRevoke(nil)
				if svcs == nil || svcs.Access == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					resp, err := svcs.Access.Revoke(bg, &accessv1.PersonRequest{
						Platform:  person.GetPlatform(),
						User:      person.GetUser(),
						RequestId: rand.Text(),
					})
					if err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice(roomsFormatRevokeNotice(who, resp))
					}
					reloadMeta()
				}()
			},
		}))
	}

	if confirmPairBlockPerson != nil {
		person := confirmPairBlockPerson
		who := cmp.Or(person.GetName(), person.GetUser())
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "pair-block-person-confirm",
			Title:        "Block " + who + "?",
			Message:      fmt.Sprintf("Permanently blocks %s (%s) on %s, overriding any allowlist entries.", who, person.GetUser(), person.GetPlatform()),
			ConfirmLabel: "Block",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmPairBlockPerson(nil) },
			OnConfirm: func() {
				setConfirmPairBlockPerson(nil)
				if svcs == nil || svcs.Access == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Access.Block(bg, &accessv1.PersonRequest{
						Platform:  person.GetPlatform(),
						User:      person.GetUser(),
						Name:      person.GetName(),
						RequestId: rand.Text(),
					}); err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice("Blocked " + who)
					}
					reloadMeta()
				}()
			},
		}))
	}

	if confirmPairClearPlat != nil {
		plat := *confirmPairClearPlat
		title := "Clear all pending requests?"
		msg := "Dismisses every pending pairing request across all chat apps."
		if plat != "" {
			title = "Clear pending " + plat + " requests?"
			msg = "Dismisses all pending pairing requests on " + plat + "."
		}
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "pair-clear-confirm",
			Title:        title,
			Message:      msg,
			ConfirmLabel: "Clear pending",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmPairClearPlat(nil) },
			OnConfirm: func() {
				setConfirmPairClearPlat(nil)
				if svcs == nil || svcs.Access == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := svcs.Access.Clear(bg, &accessv1.ClearRequest{Platform: plat, RequestId: rand.Text()})
					if err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice("Cleared " + kit.Plural(int(resp.GetCleared()), "pending pairing request", "pending pairing requests"))
					}
					reloadMeta()
				}()
			},
		}))
	}

	if pairCodeOpen {
		submitCode := func() {
			code := strings.TrimSpace(pairCodeVal)
			if code == "" || svcs == nil || svcs.Access == nil {
				return
			}
			setPairCodeOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				resp, err := svcs.Access.Approve(bg, &accessv1.ApproveRequest{Code: code, RequestId: rand.Text()})
				if err != nil {
					notice(rt.DescribeError(err).Message)
				} else {
					who := cmp.Or(resp.GetPerson().GetName(), resp.GetPerson().GetUser())
					notice("Approved " + who)
				}
				reloadMeta()
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "pair-code-modal",
			Title:    "Approve pairing code",
			Subtitle: "Enter the verification code sent to the user on their chat app",
			MaxWidth: 56,
			OnClose:  func() { setPairCodeOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("pair-code-cancel", "Cancel", style.ToneAuto, func() { setPairCodeOpen(false) }),
				kit.PrimaryBtn("pair-code-submit", "Approve", style.Primary, submitCode),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Verification code", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "pair-code-input", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(pairCodeVal, setPairCodeVal),
						},
						Placeholder: "e.g. ABCD-1234",
						OnSubmit:    func(string) { submitCode() },
					},
				}),
			),
		))
	}

	if pairAddOpen {
		accessApps := data.Access.GetApps()
		submitAdd := func() {
			plat := strings.TrimSpace(pairAddPlat)
			uid := strings.TrimSpace(pairAddUser)
			if plat == "" || uid == "" || svcs == nil || svcs.Access == nil {
				return
			}
			setPairAddOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Access.Add(bg, &accessv1.PersonRequest{
					Platform:  plat,
					User:      uid,
					Name:      strings.TrimSpace(pairAddName),
					RequestId: rand.Text(),
				})
				if err != nil {
					notice(rt.DescribeError(err).Message)
				} else {
					notice("Added " + uid + " on " + plat)
				}
				reloadMeta()
			}()
		}
		var platControl element.Node
		var selectedGrants string
		if len(accessApps) > 0 {
			var opts []component.Choice[string]
			for _, a := range accessApps {
				opts = append(opts, component.Choice[string]{
					Item:  component.Item{Label: cmp.Or(a.GetTitle(), a.GetName()), Description: a.GetSummary()},
					Value: a.GetName(),
				})
				if a.GetName() == pairAddPlat {
					selectedGrants = a.GetGrants()
				}
			}
			platControl = component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "pair-add-plat", Width: style.Full, Elevation: style.Flat},
					Value: state.Bind(pairAddPlat, setPairAddPlat),
				},
				Choices:     component.Choices[string]{Options: opts},
				Placeholder: "Select platform...",
			})
		} else {
			platControl = component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "pair-add-plat", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
						Value: state.Bind(pairAddPlat, setPairAddPlat),
					},
					Placeholder: "telegram, slack, discord, matrix",
				},
			})
		}
		var grantsNote element.Node
		if strings.TrimSpace(selectedGrants) != "" {
			grantsNote = kit.TintPanel(t, style.Primary, 2, 0,
				component.Text(selectedGrants, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			)
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "pair-add-modal",
			Title:    "Add approved user",
			Subtitle: "Grant direct messaging access by platform user ID",
			MaxWidth: 58,
			OnClose:  func() { setPairAddOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("pair-add-cancel", "Cancel", style.ToneAuto, func() { setPairAddOpen(false) }),
				kit.PrimaryBtn("pair-add-submit", "Add user", style.Primary, submitAdd),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Platform", style.Style{FG: t.FGSecondary}),
				platControl,
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Platform user ID", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "pair-add-user", Width: style.Full, Elevation: style.Flat, AutoFocus: len(accessApps) > 0},
							Value: state.Bind(pairAddUser, setPairAddUser),
						},
						Placeholder: "Numeric ID or handle",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Display name (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "pair-add-name", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(pairAddName, setPairAddName),
						},
						Placeholder: "Optional label",
						OnSubmit:    func(string) { submitAdd() },
					},
				}),
			),
			grantsNote,
		))
	}

	if pairBlockOpen {
		accessApps := data.Access.GetApps()
		submitBlock := func() {
			plat := strings.TrimSpace(pairBlockPlat)
			uid := strings.TrimSpace(pairBlockUser)
			if plat == "" || uid == "" || svcs == nil || svcs.Access == nil {
				return
			}
			setPairBlockOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				_, err := svcs.Access.Block(bg, &accessv1.PersonRequest{
					Platform:  plat,
					User:      uid,
					Name:      strings.TrimSpace(pairBlockName),
					RequestId: rand.Text(),
				})
				if err != nil {
					notice(rt.DescribeError(err).Message)
				} else {
					notice("Blocked " + uid + " on " + plat)
				}
				reloadMeta()
			}()
		}
		var platControl element.Node
		if len(accessApps) > 0 {
			var opts []component.Choice[string]
			for _, a := range accessApps {
				opts = append(opts, component.Choice[string]{
					Item:  component.Item{Label: cmp.Or(a.GetTitle(), a.GetName())},
					Value: a.GetName(),
				})
			}
			platControl = component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "pair-block-plat", Width: style.Full, Elevation: style.Flat},
					Value: state.Bind(pairBlockPlat, setPairBlockPlat),
				},
				Choices:     component.Choices[string]{Options: opts},
				Placeholder: "Select platform...",
			})
		} else {
			platControl = component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "pair-block-plat", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
						Value: state.Bind(pairBlockPlat, setPairBlockPlat),
					},
					Placeholder: "telegram, slack, discord, matrix",
				},
			})
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "pair-block-modal",
			Title:    "Block user",
			Subtitle: "Permanently block a user ID on a platform, overriding allowlists",
			MaxWidth: 58,
			OnClose:  func() { setPairBlockOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("pair-block-cancel", "Cancel", style.ToneAuto, func() { setPairBlockOpen(false) }),
				kit.PrimaryBtn("pair-block-submit", "Block user", style.Danger, submitBlock),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Platform", style.Style{FG: t.FGSecondary}),
				platControl,
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Platform user ID", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "pair-block-user", Width: style.Full, Elevation: style.Flat, AutoFocus: len(accessApps) > 0},
							Value: state.Bind(pairBlockUser, setPairBlockUser),
						},
						Placeholder: "Numeric ID or handle",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Display name (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "pair-block-name", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(pairBlockName, setPairBlockName),
						},
						Placeholder: "Optional label",
						OnSubmit:    func(string) { submitBlock() },
					},
				}),
			),
		))
	}

	if botAddOpen {
		submitBot := func() {
			prof := strings.TrimSpace(botAddProfile)
			if prof == "" || svcs == nil || svcs.Bots == nil {
				return
			}
			setBotAddOpen(false)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				req := &botsv1.AddRequest{Name: prof}
				if ttl := strings.TrimSpace(botAddTitle); ttl != "" {
					req.Title = &ttl
				}
				if _, err := svcs.Bots.Add(bg, req); err != nil {
					notice(rt.DescribeError(err).Message)
				} else {
					notice("Registered bot " + prof)
				}
			}()
		}
		var profControl element.Node
		if len(data.BotOthers) > 0 {
			var opts []component.Choice[string]
			for _, prof := range data.BotOthers {
				opts = append(opts, component.Choice[string]{Item: component.Item{Label: prof}, Value: prof})
			}
			profControl = component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "bot-add-prof", Width: style.Full, Elevation: style.Flat},
					Value: state.Bind(botAddProfile, setBotAddProfile),
				},
				Choices:     component.Choices[string]{Options: opts},
				Placeholder: "Select local profile...",
			})
		} else {
			profControl = component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "bot-add-prof", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
						Value: state.Bind(botAddProfile, setBotAddProfile),
					},
					Placeholder: "Local profile name",
				},
			})
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "bot-add-modal",
			Title:    "Register bot",
			Subtitle: "Expose a local profile on the bot roster",
			MaxWidth: 58,
			OnClose:  func() { setBotAddOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("bot-add-cancel", "Cancel", style.ToneAuto, func() { setBotAddOpen(false) }),
				kit.PrimaryBtn("bot-add-submit", "Register", style.Primary, submitBot),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Profile name", style.Style{FG: t.FGSecondary}),
				profControl,
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Title (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "bot-add-title", Width: style.Full, Elevation: style.Flat, AutoFocus: len(data.BotOthers) > 0},
							Value: state.Bind(botAddTitle, setBotAddTitle),
						},
						Placeholder: "Display title",
						OnSubmit:    func(string) { submitBot() },
					},
				}),
			),
		))
	}

	if botEditTarget != nil {
		b := botEditTarget
		submitEdit := func() {
			if svcs == nil || svcs.Bots == nil {
				return
			}
			ttl := strings.TrimSpace(botEditTitle)
			setBotEditTarget(nil)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
				defer cancel()
				if _, err := svcs.Bots.Add(bg, &botsv1.AddRequest{Name: b.GetProfile(), Title: &ttl}); err != nil {
					notice(rt.DescribeError(err).Message)
				} else if ttl == "" {
					notice("Cleared title for @" + b.GetHandle())
				} else {
					notice("Updated title for @" + b.GetHandle())
				}
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "bot-edit-modal",
			Title:    "Edit title for @" + b.GetHandle(),
			Subtitle: "Leave blank to clear the custom display title",
			MaxWidth: 56,
			OnClose:  func() { setBotEditTarget(nil) },
			Actions: []element.Node{
				kit.SecondaryBtn("bot-edit-cancel", "Cancel", style.ToneAuto, func() { setBotEditTarget(nil) }),
				kit.PrimaryBtn("bot-edit-submit", "Save", style.Primary, submitEdit),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Title", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "bot-edit-title", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(botEditTitle, setBotEditTitle),
						},
						Placeholder: b.GetProfile(),
						OnSubmit:    func(string) { submitEdit() },
					},
				}),
			),
		))
	}

	if botMsgTarget != nil {
		b := botMsgTarget
		submitBotMsg := func() {
			body := strings.TrimSpace(botMsgText)
			if body == "" || svcs == nil || svcs.Bots == nil {
				return
			}
			setBotMsgTarget(nil)
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				if _, err := svcs.Bots.Send(bg, &botsv1.SendRequest{Bot: b.GetHandle(), Text: body}); err != nil {
					notice(rt.DescribeError(err).Message)
				} else {
					notice("Sent message to @" + b.GetHandle())
				}
			}()
		}
		overlays = append(overlays, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "bot-msg-modal",
			Title:    "Message @" + b.GetHandle(),
			Subtitle: b.GetName(),
			MaxWidth: 62,
			OnClose:  func() { setBotMsgTarget(nil) },
			Actions: []element.Node{
				kit.SecondaryBtn("bot-msg-cancel", "Cancel", style.ToneAuto, func() { setBotMsgTarget(nil) }),
				kit.PrimaryBtn("bot-msg-submit", "Send", style.Primary, submitBotMsg),
			},
		},
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Message", style.Style{FG: t.FGSecondary}),
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:            "bot-msg-input",
					Value:         state.Bind(botMsgText, setBotMsgText),
					Placeholder:   "Write a message...",
					MinRows:       2,
					MaxRows:       6,
					SubmitOnEnter: true,
					AutoFocus:     true,
					InModal:       true,
					OnSubmit:      func(string) { submitBotMsg() },
				}),
			),
		))
	}

	if confirmRemoveBot != nil {
		b := confirmRemoveBot
		overlays = append(overlays, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "bot-remove-confirm",
			Title:        "Remove @" + b.GetHandle() + " from roster?",
			Message:      "The profile and its existing sessions are kept; other bots will no longer message it by handle.",
			ConfirmLabel: "Remove",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmRemoveBot(nil) },
			OnConfirm: func() {
				setConfirmRemoveBot(nil)
				if svcs == nil || svcs.Bots == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					if _, err := svcs.Bots.Remove(bg, &botsv1.RemoveRequest{Bot: b.GetHandle(), RequestId: rand.Text()}); err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice("Removed @" + b.GetHandle())
					}
				}()
			},
		}))
	}

	state.UseLayoutEffect(c, func() state.Cleanup {
		if section != "chatapps_all" || !data.ChatAppsLoaded || !data.AccessLoaded || !data.BotsLoaded {
			return nil
		}
		if scrolledNavRef.Current == p.NavSeq {
			return nil
		}
		switch strings.ToLower(strings.TrimSpace(p.Target)) {
		case "bots":
			if botsSecRef.Current != nil {
				scrolledNavRef.Current = p.NavSeq
				botsSecRef.Current.ScrollIntoView(style.Start)
			}
		case "pairing":
			if pairingSecRef.Current != nil {
				scrolledNavRef.Current = p.NavSeq
				pairingSecRef.Current.ScrollIntoView(style.Start)
			}
		}
		return nil
	}, state.On(section, p.Target, p.NavSeq, data.ChatAppsLoaded, data.AccessLoaded, data.BotsLoaded))

	var content element.Node
	if p.Embedded || p.InlineFlow {
		content = rightPane
	} else {
		content = kit.SidebarWorkbench(t, "rooms-split", p.Viewport, "Rooms", items, section, setSection, extraLeft, rightPane)
	}
	children := append([]element.Node{content}, overlays...)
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

func accessOriginLabel(o accessv1.Origin) string {
	switch o {
	case accessv1.Origin_ORIGIN_APPROVED:
		return "paired"
	case accessv1.Origin_ORIGIN_LISTED:
		return "allowlist"
	case accessv1.Origin_ORIGIN_SHARED:
		return "shared"
	case accessv1.Origin_ORIGIN_ADDED:
		return "added"
	case accessv1.Origin_ORIGIN_LINKED:
		return "linked"
	default:
		return ""
	}
}

func roomsBotChatStateLabel(st string) string {
	switch st {
	case "working":
		return "working"
	case "waiting_approval":
		return "needs approval"
	case "waiting_clarify":
		return "needs an answer"
	case "paused":
		return "paused"
	default:
		return st
	}
}

func roomsResolveActor(actor *roomsv1.Actor, members map[string]*roomsv1.Member, isSystem bool) string {
	if actor != nil {
		if name := strings.TrimSpace(actor.GetName()); name != "" {
			return name
		}
		id := strings.TrimSpace(actor.GetId())
		if id != "" {
			if m, ok := members[id]; ok {
				if n := strings.TrimSpace(m.GetName()); n != "" {
					return n
				}
				if h := strings.TrimSpace(m.GetHandle()); h != "" {
					return "@" + h
				}
			}
			if id == "local" {
				return "You"
			}
		}
		switch actor.GetKind() {
		case "user":
			if prof := strings.TrimSpace(actor.GetProfile()); prof != "" {
				return prof
			}
			if id == "" || id == "local" {
				return "You"
			}
			return "User"
		case "system", "host":
			return "System"
		}
		if prof := strings.TrimSpace(actor.GetProfile()); prof != "" {
			return prof
		}
	}
	if isSystem {
		return "System"
	}
	return "Room"
}

func roomsFormatEvent(ev *roomsv1.Event) (string, bool, []*roomsv1.File, []string) {
	if ev == nil {
		return "", true, nil, nil
	}
	if m := ev.GetMessage(); m != nil && (strings.TrimSpace(m.GetText()) != "" || len(m.GetFiles()) > 0) {
		return strings.TrimSpace(m.GetText()), false, m.GetFiles(), nil
	}
	if rep := ev.GetReply(); rep != nil && (strings.TrimSpace(rep.GetText()) != "" || len(rep.GetFiles()) > 0) {
		return strings.TrimSpace(rep.GetText()), false, rep.GetFiles(), rep.GetTo()
	}
	if d := ev.GetDeferral(); d != nil && d.GetReasonWords() != "" {
		return "Reply deferred: " + d.GetReasonWords(), true, nil, nil
	}
	if cn := ev.GetCancellation(); cn != nil && cn.GetReasonWords() != "" {
		return cn.GetReasonWords(), true, nil, nil
	}
	if ev.GetSettings() != nil {
		return "Updated room settings", true, nil, nil
	}
	if mc := ev.GetMembership(); mc != nil {
		var handles []string
		for _, m := range mc.GetMembers() {
			handles = append(handles, "@"+m.GetHandle())
		}
		return "Changed members to " + strings.Join(handles, ", "), true, nil, nil
	}
	if cl := ev.GetClaim(); cl != nil {
		msg := fmt.Sprintf("New host took over at epoch %d", cl.GetEpoch())
		if cl.GetReason() != "" {
			msg += ": " + cl.GetReason()
		}
		return msg, true, nil, nil
	}
	if ls := ev.GetLoss(); ls != nil {
		return fmt.Sprintf("Room moved to another host at epoch %d", ls.GetEpoch()), true, nil, nil
	}
	if f := ev.GetFailure(); f != nil {
		if f.GetError() != "" {
			return "Reply failed: " + f.GetError(), true, nil, nil
		}
		if f.GetReasonWords() != "" {
			return f.GetReasonWords(), true, nil, nil
		}
	}
	if a := ev.GetActivity(); a != nil && a.GetReasonWords() != "" {
		return a.GetReasonWords(), true, nil, nil
	}
	if cr := ev.GetCreation(); cr != nil {
		return fmt.Sprintf("Created room %q with %s", cr.GetName(), strings.Join(cr.GetMembers(), ", ")), true, nil, nil
	}
	if rn := ev.GetRenaming(); rn != nil {
		return fmt.Sprintf("Renamed room to %q", rn.GetName()), true, nil, nil
	}
	if ev.GetDisbanding() != nil {
		return "Room disbanded", true, nil, nil
	}
	if ev.GetHalt() != nil {
		return "Stopped active replies", true, nil, nil
	}
	if ev.GetContinuation() != nil {
		return "Continued paused discussion", true, nil, nil
	}
	if out := ev.GetOutage(); out != nil && out.GetError() != "" {
		return out.GetError(), true, nil, nil
	}
	// Omit noisy low-level turn lifecycle events without user-facing content.
	switch ev.GetKind() {
	case "turn.started", "turn.settled", "turn.tools", "room.routed", "room.assignment", "room.activity":
		return "", true, nil, nil
	}
	return "", true, nil, nil
}
