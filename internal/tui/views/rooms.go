package views

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	gatewayv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/v1"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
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
	Rev            uint64
	RoomsLoaded    bool
	RoomLoaded     bool
	ChatAppsLoaded bool
	AccessLoaded   bool
	BotsLoaded     bool
	Rooms          []*roomsv1.Room
	RoomCaps       *roomsv1.CapabilitiesResponse
	RoomState      *roomsv1.StateResponse
	Events         []*roomsv1.Event
	Gateway        *gatewayv1.ListResponse
	Access         *accessv1.ListResponse
	Bots           []*botsv1.Bot
	BotOthers      []string
	FixBusy        string
}

// RoomsViewProps configures the Rooms, Chat apps, Pairing, and Bots workbench.
type RoomsViewProps struct {
	Runtime    *rt.Runtime
	Viewport   style.Size
	InitialSec string
	NavSeq     uint64
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// RoomsView renders Rooms (live stream, create, approvals, controls), live Gateway Chat apps,
// Pairing access control, and Bots roster.
var RoomsView = component.New(func(c *state.Ctx, p RoomsViewProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(roomsData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	initSec := "rooms"
	switch p.InitialSec {
	case "chatapps", "pairing", "bots":
		initSec = p.InitialSec
	}
	section, setSection := state.UseState(c, initSec)
	activeRoom, setActiveRoom := state.UseState(c, "")
	msgText, setMsgText := state.UseState(c, "")
	sending, setSending := state.UseState(c, false)

	// Room modals
	createOpen, setCreateOpen := state.UseState(c, false)
	createName, setCreateName := state.UseState(c, "")
	createMembers, setCreateMembers := state.UseState(c, "")
	createBusy, setCreateBusy := state.UseState(c, false)
	confirmDisband, setConfirmDisband := state.UseState[*roomsv1.Room](c, nil)

	// Chat apps fix consent modal
	confirmFixApp, setConfirmFixApp := state.UseState[*gatewayv1.App](c, nil)

	// Pairing modals
	pairCodeOpen, setPairCodeOpen := state.UseState(c, false)
	pairCodeVal, setPairCodeVal := state.UseState(c, "")
	pairAddOpen, setPairAddOpen := state.UseState(c, false)
	pairAddPlat, setPairAddPlat := state.UseState(c, "")
	pairAddUser, setPairAddUser := state.UseState(c, "")
	pairAddName, setPairAddName := state.UseState(c, "")

	// Bots modals
	botAddOpen, setBotAddOpen := state.UseState(c, false)
	botAddProfile, setBotAddProfile := state.UseState(c, "")
	botAddTitle, setBotAddTitle := state.UseState(c, "")
	botMsgTarget, setBotMsgTarget := state.UseState[*botsv1.Bot](c, nil)
	botMsgText, setBotMsgText := state.UseState(c, "")
	confirmRemoveBot, setConfirmRemoveBot := state.UseState[*botsv1.Bot](c, nil)

	updateData := func(fn func(*roomsData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	reloadMeta := func() {
		svcs := p.Runtime.Services()
		if svcs == nil {
			updateData(func(d *roomsData) {
				d.AccessLoaded = true
				d.ChatAppsLoaded = true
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
					acc, _ := svcs.Access.List(bg, &accessv1.ListRequest{})
					updateData(func(d *roomsData) {
						d.AccessLoaded = true
						d.Access = acc
					})
				}()
			} else {
				updateData(func(d *roomsData) { d.AccessLoaded = true })
			}
			if svcs.Rooms != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					caps, _ := svcs.Rooms.Capabilities(bg, &roomsv1.CapabilitiesRequest{})
					updateData(func(d *roomsData) { d.RoomCaps = caps })
				}()
			}
			if svcs.Gateway != nil {
				wg.Add(1)
				go func() {
					defer wg.Done()
					gw, err := svcs.Gateway.List(bg, &gatewayv1.ListRequest{})
					if err == nil && gw != nil {
						updateData(func(d *roomsData) {
							d.ChatAppsLoaded = true
							d.Gateway = gw
						})
					}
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
		rf := cli.FollowRooms(p.Runtime.Ctx(), &roomsv1.WatchRequest{}, func(*roomsv1.WatchResponse) {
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
				if r := f.Roster(); r != nil {
					bts = append([]*botsv1.Bot(nil), r.GetBots()...)
					others = append([]string(nil), r.GetOthers()...)
				}
				updateData(func(d *roomsData) {
					d.BotsLoaded = true
					d.Bots = bts
					d.BotOthers = others
				})
			}
		}, icebath.FollowOptions{})
		bfPtr.Store(bf)

		gf := cli.FollowChatAppConnections(p.Runtime.Ctx(), &gatewayv1.ListRequest{}, func(resp *gatewayv1.ListResponse) {
			updateData(func(d *roomsData) {
				d.ChatAppsLoaded = true
				d.Gateway = resp
			})
		}, icebath.FollowOptions{})

		return func() {
			rf.Stop()
			bf.Stop()
			gf.Stop()
		}
	}, state.On(p.Runtime, shellSnap.Profile))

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
			d.RoomLoaded = roomID == ""
		})
		cli := p.Runtime.Client()
		if cli == nil || roomID == "" {
			return nil
		}
		var fPtr atomic.Pointer[icebath.RoomFollower]
		f := cli.FollowRoom(p.Runtime.Ctx(), &roomsv1.FollowRequest{Room: roomID}, func(icebath.RoomChange) {
			if curF := fPtr.Load(); curF != nil {
				evs := append([]*roomsv1.Event(nil), curF.Events()...)
				st := curF.State()
				updateData(func(d *roomsData) {
					d.RoomLoaded = true
					d.Events = evs
					d.RoomState = st
				})
			}
		}, icebath.FollowOptions{})
		fPtr.Store(f)
		return func() { f.Stop() }
	}, state.On(p.Runtime, roomID, shellSnap.Profile))

	state.UseEffect(c, func() state.Cleanup {
		setSection(initSec)
		return nil
	}, state.On(initSec, p.NavSeq))

	svcs := p.Runtime.Services()
	openNewRoom := func() {
		setCreateName("")
		defaultMems := shellSnap.Profile
		if data.RoomCaps != nil && len(data.RoomCaps.GetProfiles()) > 0 {
			maxShow := len(data.RoomCaps.GetProfiles())
			if maxShow > 2 {
				maxShow = 2
			}
			defaultMems = strings.Join(data.RoomCaps.GetProfiles()[:maxShow], ", ")
		}
		setCreateMembers(defaultMems)
		setCreateOpen(true)
	}

	runGatewayFix := func(a *gatewayv1.App, consented bool) {
		if svcs == nil || svcs.Gateway == nil || a == nil {
			return
		}
		updateData(func(d *roomsData) { d.FixBusy = a.GetName() })
		go func() {
			defer updateData(func(d *roomsData) { d.FixBusy = "" })
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			stream, err := svcs.Gateway.Fix(bg, &gatewayv1.FixRequest{App: a.GetName(), Consented: consented})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			defer stream.Close()
			var said string
			for {
				msg, rerr := stream.Receive()
				if rerr != nil {
					if !errors.Is(rerr, io.EOF) && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(rerr).Message)
					}
					break
				}
				if s := strings.TrimSpace(msg.GetSaid()); s != "" {
					said = s
				}
			}
			if said != "" && p.OnNotice != nil {
				p.OnNotice(said)
			}
		}()
	}

	var extraLeft []element.Node
	if section == "rooms" && len(data.Rooms) > 0 {
		extraLeft = append(extraLeft, component.Divider(component.Props{Width: style.Full, FG: t.Border}))
		for _, rm := range data.Rooms {
			r := rm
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
	switch section {
	case "chatapps":
		meta := ""
		if data.Gateway != nil && (data.Gateway.GetConnected() > 0 || data.Gateway.GetEnabled() > 0) {
			meta = fmt.Sprintf("%d connected · %d enabled", data.Gateway.GetConnected(), data.Gateway.GetEnabled())
		}
		headActs := []element.Node{
			kit.SecondaryBtn("chatapps-refresh", "Refresh", style.ToneAuto, reloadMeta),
		}
		rows := []element.Node{
			kit.SectionHead(t, "Chat apps", meta, headActs...),
		}
		if !data.ChatAppsLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading chat apps..."))
		} else if data.Gateway == nil || len(data.Gateway.GetApps()) == 0 {
			var emptyAct element.Node
			if p.OnNavigate != nil {
				emptyAct = kit.PrimaryBtn("chatapps-empty-cfg", "Open settings", style.Primary, func() {
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "gateway", Target: "gateway"})
				})
			}
			rows = append(rows, kit.EmptyState(t, "No chat apps configured", "Connect Telegram, Slack, Discord, or Matrix from Settings", emptyAct))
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
				if acc := strings.TrimSpace(a.GetAccount()); acc != "" {
					metaParts = append(metaParts, acc)
				} else if wh := strings.TrimSpace(a.GetWebhook()); wh != "" {
					metaParts = append(metaParts, wh)
				}
				desc := a.GetAbout()
				if note := strings.TrimSpace(a.GetNote()); note != "" {
					desc = note
				}
				if prob := strings.TrimSpace(a.GetProblem()); prob != "" {
					desc = prob
				}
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
									if _, err := svcs.Gateway.Reconnect(bg, &gatewayv1.ReconnectRequest{App: a.GetName()}); err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									} else if p.OnNotice != nil {
										p.OnNotice("Reconnecting " + a.GetTitle())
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
				if secKey := a.GetSection(); secKey != "" && p.OnNavigate != nil {
					right = append(right, component.Box(component.Props{
						Padding:    style.Edges{Right: 1},
						FlexShrink: style.Off,
					}, kit.PlainBtn("gw-cfg-"+a.GetName(), "Configure", t.FGSecondary, true, func() {
						p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: secKey, Target: secKey})
					})))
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
									if _, err := svcs.Gateway.Turn(bg, &gatewayv1.TurnRequest{App: appName, On: next}); err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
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
		rightPane = kit.ScrollBody(false, rows...)

	case "pairing":
		var pending []*accessv1.Pairing
		var approved, blocked []*accessv1.Person
		if data.Access != nil {
			pending = data.Access.GetPending()
			approved = data.Access.GetApproved()
			blocked = data.Access.GetBlocked()
		}
		headActs := []element.Node{
			kit.PrimaryBtn("pair-by-code", "Approve code", style.Primary, func() {
				setPairCodeVal("")
				setPairCodeOpen(true)
			}),
			kit.SecondaryBtn("pair-add-user", "+ Add user", style.ToneAuto, func() {
				setPairAddPlat("")
				setPairAddUser("")
				setPairAddName("")
				setPairAddOpen(true)
			}),
		}
		if len(pending) > 0 && svcs != nil && svcs.Access != nil {
			headActs = append(headActs, kit.SecondaryBtn("pair-clear-all", "Clear pending", style.Danger, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := svcs.Access.Clear(bg, &accessv1.ClearRequest{})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice(fmt.Sprintf("Cleared %d pending pairing requests", resp.GetCleared()))
					}
					reloadMeta()
				}()
			}))
		}
		headActs = append(headActs, kit.SecondaryBtn("pair-refresh", "Refresh", style.ToneAuto, reloadMeta))
		rows := []element.Node{
			kit.SectionHead(t, "Pairing", "Approve or manage direct-message access across chat apps", headActs...),
		}
		if !data.AccessLoaded {
			rows = append(rows, kit.LoadingRow(t, "Checking access lists..."))
		} else if len(pending) == 0 && len(approved) == 0 && len(blocked) == 0 {
			rows = append(rows, kit.EmptyState(t, "No pairing requests", "Incoming DM verification requests and approved senders appear here.", nil))
		} else {
			if len(pending) > 0 {
				var cardRows []element.Node
				for _, pr := range pending {
					pair := pr
					who := pair.GetName()
					if who == "" {
						who = pair.GetUser()
					}
					cardRows = append(cardRows, kit.ListRow(t, who, fmt.Sprintf("%s · %s", pair.GetPlatform(), pair.GetUser()), "",
						kit.PrimaryBtn("pair-ok-"+pair.GetId(), "Approve", style.Primary, func() {
							if svcs == nil || svcs.Access == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								_, err := svcs.Access.Approve(bg, &accessv1.ApproveRequest{Platform: pair.GetPlatform(), Id: pair.GetId()})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reloadMeta()
							}()
						}),
						kit.SecondaryBtn("pair-deny-"+pair.GetId(), "Deny", style.ToneAuto, func() {
							if svcs == nil || svcs.Access == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								_, err := svcs.Access.Deny(bg, &accessv1.DenyRequest{Platform: pair.GetPlatform(), Id: pair.GetId()})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reloadMeta()
							}()
						}),
						kit.SecondaryBtn("pair-blk-"+pair.GetId(), "Block", style.Danger, func() {
							if svcs == nil || svcs.Access == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								_, err := svcs.Access.Deny(bg, &accessv1.DenyRequest{Platform: pair.GetPlatform(), Id: pair.GetId(), Block: true})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reloadMeta()
							}()
						}),
					))
				}
				if card := kit.GroupCard(t, "Pending requests", fmt.Sprintf("%d waiting", len(cardRows)), nil, cardRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if len(approved) > 0 {
				var cardRows []element.Node
				for i, ap := range approved {
					person := ap
					who := person.GetName()
					if who == "" {
						who = person.GetUser()
					}
					plat := person.GetPlatform()
					if plat == "" {
						plat = "shared"
					}
					meta := fmt.Sprintf("%s · %s", plat, person.GetUser())
					if orig := accessOriginLabel(person.GetOrigin()); orig != "" {
						meta += " · " + orig
					}
					idSuffix := fmt.Sprintf("%d-%s", i, person.GetUser())
					cardRows = append(cardRows, kit.ListRow(t, who, meta, "",
						kit.SecondaryBtn("pair-rev-"+idSuffix, "Revoke", style.ToneAuto, func() {
							if svcs == nil || svcs.Access == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
								defer cancel()
								resp, err := svcs.Access.Revoke(bg, &accessv1.PersonRequest{Platform: person.GetPlatform(), User: person.GetUser()})
								if err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								} else if resp.GetStill() != "" && p.OnNotice != nil {
									p.OnNotice(resp.GetStill())
								}
								reloadMeta()
							}()
						}),
						kit.SecondaryBtn("pair-pblk-"+idSuffix, "Block", style.Danger, func() {
							if svcs == nil || svcs.Access == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Access.Block(bg, &accessv1.PersonRequest{Platform: person.GetPlatform(), User: person.GetUser(), Name: person.GetName()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
								reloadMeta()
							}()
						}),
					))
				}
				if card := kit.GroupCard(t, "Approved senders", fmt.Sprintf("%d approved", len(cardRows)), nil, cardRows...); card != nil {
					rows = append(rows, card)
				}
			}
			if len(blocked) > 0 {
				var cardRows []element.Node
				for i, bp := range blocked {
					person := bp
					who := person.GetName()
					if who == "" {
						who = person.GetUser()
					}
					idSuffix := fmt.Sprintf("%d-%s", i, person.GetUser())
					cardRows = append(cardRows, kit.ListRow(t, who, fmt.Sprintf("%s · %s", person.GetPlatform(), person.GetUser()), "",
						kit.SecondaryBtn("pair-unblk-"+idSuffix, "Unblock", style.ToneAuto, func() {
							if svcs == nil || svcs.Access == nil {
								return
							}
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Access.Unblock(bg, &accessv1.PersonRequest{Platform: person.GetPlatform(), User: person.GetUser()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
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
		rightPane = kit.ScrollBody(false, rows...)

	case "bots":
		meta := ""
		if len(data.Bots) > 0 {
			meta = fmt.Sprintf("%d registered", len(data.Bots))
		}
		var headActs []element.Node
		if svcs != nil && svcs.Bots != nil {
			headActs = append(headActs, kit.PrimaryBtn("bot-add-open", "+ Register bot", style.Primary, func() {
				defProf := ""
				if len(data.BotOthers) > 0 {
					defProf = data.BotOthers[0]
				}
				setBotAddProfile(defProf)
				setBotAddTitle("")
				setBotAddOpen(true)
			}))
		}
		rows := []element.Node{
			kit.SectionHead(t, "Bots", meta, headActs...),
		}
		if !data.BotsLoaded {
			rows = append(rows, kit.LoadingRow(t, "Loading bot roster..."))
		} else if len(data.Bots) == 0 {
			rows = append(rows, kit.EmptyState(t, "No bots registered", "Profiles and teammates appear here when added to the bot roster.", nil))
		} else {
			var cardRows []element.Node
			for _, botEntry := range data.Bots {
				b := botEntry
				dot := t.FGSecondary
				isPaused := b.GetStanding() != nil && b.GetStanding().GetPaused() != nil
				if isPaused {
					dot = t.Warning
				} else if (b.GetStanding() != nil && b.GetStanding().GetRunning() > 0) || (b.GetChat() != nil && b.GetChat().GetBusy()) {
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
				botMeta := "@" + b.GetHandle()
				if b.GetPeer() != "" {
					botMeta += " · " + b.GetPeer()
				} else if b.GetLinkLabel() != "" {
					botMeta += " · " + b.GetLinkLabel()
				}
				var right []element.Node
				if svcs != nil && svcs.Bots != nil {
					if isPaused {
						right = append(right, kit.PrimaryBtn("bot-unpause-"+b.GetHandle(), "Unpause", style.Primary, func() {
							go func() {
								bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
								defer cancel()
								if _, err := svcs.Bots.Unpause(bg, &botsv1.UnpauseRequest{Bot: b.GetHandle()}); err != nil && p.OnNotice != nil {
									p.OnNotice(rt.DescribeError(err).Message)
								}
							}()
						}))
					}
					right = append(right, kit.SecondaryBtn("bot-msg-"+b.GetHandle(), "Send", style.ToneAuto, func() {
						setBotMsgTarget(b)
						setBotMsgText("")
					}))
					if b.GetProfile() != "" && !b.GetSelf() {
						right = append(right, kit.SecondaryBtn("bot-rm-"+b.GetHandle(), "Remove", style.Danger, func() {
							setConfirmRemoveBot(b)
						}))
					}
				}
				cardRows = append(cardRows, kit.DotListRow(t, dot, b.GetName(), botMeta, desc, right...))
			}
			if card := kit.GroupCard(t, "", "", nil, cardRows...); card != nil {
				rows = append(rows, card)
			}
		}
		rightPane = kit.ScrollBody(false, rows...)

	default:
		if !data.RoomsLoaded {
			rightPane = kit.ScrollBody(false,
				kit.SectionHead(t, "Rooms", "Multi-agent and team channels",
					kit.PrimaryBtn("room-new-loading", "+ New room", style.Primary, openNewRoom),
				),
				kit.LoadingRow(t, "Loading rooms..."),
			)
		} else if roomID == "" {
			rightPane = kit.ScrollBody(false,
				kit.SectionHead(t, "Rooms", "Multi-agent and team channels",
					kit.PrimaryBtn("room-new-head", "+ New room", style.Primary, openNewRoom),
				),
				kit.EmptyState(t, "No rooms yet", "Create a room to collaborate with multiple profiles or peer agents.", nil),
			)
		} else {
			roomName := roomID
			var metaParts []string
			activeRoomObj := currentRoom
			if data.RoomState != nil && data.RoomState.GetRoom() != nil {
				activeRoomObj = data.RoomState.GetRoom()
			}
			if activeRoomObj != nil {
				if activeRoomObj.GetName() != "" {
					roomName = activeRoomObj.GetName()
				}
				if n := len(activeRoomObj.GetMembers()); n > 0 {
					metaParts = append(metaParts, fmt.Sprintf("%d members", n))
				}
				if activeRoomObj.GetReplica() && activeRoomObj.GetHome() != "" {
					metaParts = append(metaParts, "synced from "+activeRoomObj.GetHome())
				}
			}

			var roomActs []element.Node
			roomActs = append(roomActs, kit.SecondaryBtn("room-new-btn", "+ New room", style.ToneAuto, openNewRoom))
			if svcs != nil && svcs.Rooms != nil && activeRoomObj != nil {
				st := activeRoomObj.GetStatus()
				if st != nil && st.GetWorking() {
					roomActs = append(roomActs, kit.SecondaryBtn("room-stop-btn", "Stop", style.Danger, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							if _, err := svcs.Rooms.Stop(bg, &roomsv1.StopRequest{Room: roomID}); err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
						}()
					}))
				}
				if st != nil && st.GetPause() != nil && st.GetPause().GetPaused() {
					discID := st.GetPause().GetDiscussion()
					roomActs = append(roomActs, kit.PrimaryBtn("room-cont-btn", "Continue", style.Primary, func() {
						go func() {
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
							defer cancel()
							if _, err := svcs.Rooms.Continue(bg, &roomsv1.ContinueRequest{Room: roomID, Discussion: discID}); err != nil && p.OnNotice != nil {
								p.OnNotice(rt.DescribeError(err).Message)
							}
						}()
					}))
				}
				if activeRoomObj.GetDisbanded() == nil {
					rmCopy := activeRoomObj
					roomActs = append(roomActs, kit.SecondaryBtn("room-disband-btn", "Disband", style.Danger, func() {
						setConfirmDisband(rmCopy)
					}))
				}
			}

			var bodyChildren []element.Node
			bodyChildren = append(bodyChildren, kit.SectionHead(t, roomName, strings.Join(metaParts, " · "), roomActs...))

			// Narrow viewport room selector (below 104 cols the sidebar hides room list items)
			if p.Viewport.W < 104 && len(data.Rooms) > 1 {
				var opts []component.Choice[string]
				for _, rm := range data.Rooms {
					lbl := rm.GetName()
					if lbl == "" {
						lbl = rm.GetId()
					}
					opts = append(opts, component.Choice[string]{
						Item:  component.Item{Label: lbl},
						Value: rm.GetId(),
					})
				}
				bodyChildren = append(bodyChildren, component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "room-compact-picker", Width: style.Full},
						Value: state.Bind(roomID, setActiveRoom),
					},
					Choices: component.Choices[string]{Options: opts},
				}))
			}

			var timeline []element.Node
			if !data.RoomLoaded {
				timeline = append(timeline, kit.LoadingRow(t, "Loading room timeline..."))
			} else if len(data.Events) == 0 {
				timeline = append(timeline, kit.EmptyState(t, "No messages yet", "Send a message below to start the room conversation.", nil))
			} else {
				for i, ev := range data.Events {
					txt, isSystem := formatRoomEvent(ev)
					if txt == "" {
						continue
					}
					if i > 0 && len(timeline) > 0 {
						timeline = append(timeline, component.Divider(component.Props{Width: style.Full, FG: t.Border, FlexShrink: style.Off}))
					}
					who := ev.GetKind()
					if ev.GetActor() != nil && ev.GetActor().GetName() != "" {
						who = ev.GetActor().GetName()
					}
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
					if ts != "" {
						hdrSpans = append(hdrSpans, text.Span{Text: "  " + ts, Ink: style.Ink{FG: t.FGSecondary}})
					}
					timeline = append(timeline, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
						component.RichText(component.Props{Width: style.Full, TextWrap: style.WrapNone}, hdrSpans...),
						component.Text(txt, style.Style{FG: bodyColor, TextWrap: style.WrapWord}),
					))
				}
			}
			bodyChildren = append(bodyChildren, kit.ScrollBody(true, timeline...))

			// Inline room approval cards when a member reply is waiting for approval
			if activeRoomObj != nil && activeRoomObj.GetStatus() != nil && len(activeRoomObj.GetStatus().GetApprovals()) > 0 && svcs != nil && svcs.Rooms != nil {
				for _, apItem := range activeRoomObj.GetStatus().GetApprovals() {
					ap := apItem
					if ap.GetChoice() != "" {
						continue
					}
					title := ap.GetTitle()
					if title == "" {
						title = "Approval required"
					}
					var choiceBtns []element.Node
					for ci, ch := range ap.GetChoices() {
						choice := ch
						btnID := fmt.Sprintf("room-ap-%s-%d", ap.GetRequest(), ci)
						if ci == 0 {
							choiceBtns = append(choiceBtns, kit.PrimaryBtn(btnID, choice, style.Primary, func() {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
									defer cancel()
									_, err := svcs.Rooms.Approve(bg, &roomsv1.ApproveRequest{
										Room:       roomID,
										Member:     ap.GetMember(),
										Task:       ap.GetTask(),
										Generation: ap.GetGeneration(),
										Request:    ap.GetRequest(),
										Choice:     choice,
									})
									if err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
								}()
							}))
						} else {
							tone := style.ToneAuto
							if strings.Contains(strings.ToLower(choice), "deny") || strings.Contains(strings.ToLower(choice), "reject") {
								tone = style.Danger
							}
							choiceBtns = append(choiceBtns, kit.SecondaryBtn(btnID, choice, tone, func() {
								go func() {
									bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
									defer cancel()
									_, err := svcs.Rooms.Approve(bg, &roomsv1.ApproveRequest{
										Room:       roomID,
										Member:     ap.GetMember(),
										Task:       ap.GetTask(),
										Generation: ap.GetGeneration(),
										Request:    ap.GetRequest(),
										Choice:     choice,
									})
									if err != nil && p.OnNotice != nil {
										p.OnNotice(rt.DescribeError(err).Message)
									}
								}()
							}))
						}
					}
					var apNodes []element.Node
					apNodes = append(apNodes, component.Text(title, style.Style{FG: t.Warning, Attrs: style.Bold, TextWrap: style.WrapWord}))
					if ap.GetCommand() != "" {
						apNodes = append(apNodes, component.Text(ap.GetCommand(), style.Style{FG: t.FG, TextWrap: style.WrapWord}))
					}
					if ap.GetReason() != "" {
						apNodes = append(apNodes, component.Text(ap.GetReason(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
					}
					if len(choiceBtns) > 0 {
						apNodes = append(apNodes, component.Row(component.Props{Gap: 1, FlexWrap: style.On}, choiceBtns...))
					}
					bodyChildren = append(bodyChildren, kit.TintPanel(t, style.Warning, 2, 1, apNodes...))
				}
			}

			sendMsg := func() {
				if sending {
					return
				}
				body := strings.TrimSpace(msgText)
				if body == "" || svcs == nil || svcs.Rooms == nil {
					return
				}
				setSending(true)
				setMsgText("")
				go func() {
					defer setSending(false)
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					_, err := svcs.Rooms.Send(bg, &roomsv1.SendRequest{Room: roomID, Text: body})
					if err != nil {
						setMsgText(body)
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
					}
				}()
			}
			sendLabel := "Send"
			if sending {
				sendLabel = "Sending..."
			}
			bodyChildren = append(bodyChildren,
				component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "room-send-input", FlexGrow: 1, FlexBasis: style.Zero},
								Value: state.Bind(msgText, setMsgText),
							},
							Placeholder: "Message room...",
							OnSubmit:    func(string) { sendMsg() },
						},
					}),
					kit.PrimaryBtn("room-send-btn", sendLabel, style.Primary, sendMsg),
				),
			)
			rightPane = component.Col(component.Props{
				Width:     style.Full,
				FlexGrow:  1,
				FlexBasis: style.Zero,
				MinHeight: style.Zero,
				Padding:   style.Edges{Bottom: 1},
				Gap:       1,
			}, bodyChildren...)
		}
	}

	roomsLabel := "Rooms"
	if len(data.Rooms) > 0 {
		roomsLabel = fmt.Sprintf("Rooms (%d)", len(data.Rooms))
	}
	pairingLabel := "Pairing"
	if data.Access != nil && len(data.Access.GetPending()) > 0 {
		pairingLabel = fmt.Sprintf("Pairing (%d)", len(data.Access.GetPending()))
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
	if createOpen {
		submitCreate := func() {
			if createBusy || svcs == nil || svcs.Rooms == nil {
				return
			}
			name := strings.TrimSpace(createName)
			if name == "" {
				if p.OnNotice != nil {
					p.OnNotice("Enter a room name.")
				}
				return
			}
			var members []*roomsv1.Member
			for _, part := range strings.Split(createMembers, ",") {
				prof := strings.TrimSpace(part)
				if prof == "" {
					continue
				}
				members = append(members, &roomsv1.Member{Profile: prof, Handle: prof})
			}
			if len(members) == 0 && shellSnap.Profile != "" {
				members = append(members, &roomsv1.Member{Profile: shellSnap.Profile, Handle: shellSnap.Profile})
			}
			setCreateBusy(true)
			go func() {
				defer setCreateBusy(false)
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				resp, err := svcs.Rooms.Create(bg, &roomsv1.CreateRequest{Name: name, Members: members})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				setCreateOpen(false)
				if resp.GetRoom() != nil {
					setActiveRoom(resp.GetRoom().GetId())
				}
				if p.OnNotice != nil {
					p.OnNotice("Created room " + name)
				}
			}()
		}
		createLabel := "Create"
		if createBusy {
			createLabel = "Creating..."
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
						OnSubmit:    func(string) { submitCreate() },
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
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
			),
		))
	}

	if confirmDisband != nil {
		rm := confirmDisband
		lbl := rm.GetName()
		if lbl == "" {
			lbl = rm.GetId()
		}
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
					if _, err := svcs.Rooms.Disband(bg, &roomsv1.DisbandRequest{Room: rm.GetId()}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Disbanded " + lbl)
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
				resp, err := svcs.Access.Approve(bg, &accessv1.ApproveRequest{Code: code})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					who := resp.GetPerson().GetName()
					if who == "" {
						who = resp.GetPerson().GetUser()
					}
					p.OnNotice("Approved " + who)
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
					Platform: plat,
					User:     uid,
					Name:     strings.TrimSpace(pairAddName),
				})
				if err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					p.OnNotice("Added " + uid + " on " + plat)
				}
				reloadMeta()
			}()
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
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "pair-add-plat", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(pairAddPlat, setPairAddPlat),
						},
						Placeholder: "telegram, slack, discord, matrix",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Platform user ID", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "pair-add-user", Width: style.Full, Elevation: style.Flat},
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
				if _, err := svcs.Bots.Add(bg, req); err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					p.OnNotice("Registered bot " + prof)
				}
			}()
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
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "bot-add-prof", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(botAddProfile, setBotAddProfile),
						},
						Placeholder: "Local profile name",
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0},
				component.Text("Title (optional)", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "bot-add-title", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(botAddTitle, setBotAddTitle),
						},
						Placeholder: "Display title",
						OnSubmit:    func(string) { submitBot() },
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
				if _, err := svcs.Bots.Send(bg, &botsv1.SendRequest{Bot: b.GetHandle(), Text: body}); err != nil && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if p.OnNotice != nil {
					p.OnNotice("Sent message to @" + b.GetHandle())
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
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "bot-msg-input", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
							Value: state.Bind(botMsgText, setBotMsgText),
						},
						Placeholder: "Write a message...",
						OnSubmit:    func(string) { submitBotMsg() },
					},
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
					if _, err := svcs.Bots.Remove(bg, &botsv1.RemoveRequest{Bot: b.GetHandle()}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					} else if p.OnNotice != nil {
						p.OnNotice("Removed @" + b.GetHandle())
					}
				}()
			},
		}))
	}

	wb := kit.SidebarWorkbench(t, "rooms-split", p.Viewport, "Rooms", items, section, setSection, extraLeft, rightPane)
	if len(overlays) == 0 {
		return wb
	}
	children := append([]element.Node{wb}, overlays...)
	return component.Box(component.Props{Width: style.Full, Height: style.Full}, children...)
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

func formatRoomEvent(ev *roomsv1.Event) (string, bool) {
	if ev == nil {
		return "", true
	}
	if m := ev.GetMessage(); m != nil && strings.TrimSpace(m.GetText()) != "" {
		return m.GetText(), false
	}
	if rep := ev.GetReply(); rep != nil && strings.TrimSpace(rep.GetText()) != "" {
		return rep.GetText(), false
	}
	if f := ev.GetFailure(); f != nil {
		if f.GetError() != "" {
			return "Reply failed: " + f.GetError(), true
		}
		if f.GetReasonWords() != "" {
			return f.GetReasonWords(), true
		}
	}
	if a := ev.GetActivity(); a != nil && a.GetReasonWords() != "" {
		return a.GetReasonWords(), true
	}
	if cr := ev.GetCreation(); cr != nil {
		return fmt.Sprintf("Created room %q with %s", cr.GetName(), strings.Join(cr.GetMembers(), ", ")), true
	}
	if rn := ev.GetRenaming(); rn != nil {
		return fmt.Sprintf("Renamed room to %q", rn.GetName()), true
	}
	if ev.GetDisbanding() != nil {
		return "Room disbanded", true
	}
	if ev.GetHalt() != nil {
		return "Stopped active replies", true
	}
	if ev.GetContinuation() != nil {
		return "Continued paused discussion", true
	}
	if out := ev.GetOutage(); out != nil && out.GetError() != "" {
		return out.GetError(), true
	}
	// Omit noisy low-level turn lifecycle events without user-facing content.
	switch ev.GetKind() {
	case "turn.started", "turn.settled", "turn.tools", "room.routed", "room.assignment":
		return "", true
	}
	return ev.GetKind(), true
}
