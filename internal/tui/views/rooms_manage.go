package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type roomManageData struct {
	Rev              uint64
	Busy             bool
	FilesLoaded      bool
	FilesLoadingMore bool
	FilesMore        bool
	FilesCursor      int64
	Files            []*roomsv1.Attachment
	FileBusy         string
	PeersLoaded      bool
	Peers            *roomsv1.PeersResponse
	WorkLoaded       bool
	Work             *roomsv1.WorkResponse
	Replica          *roomsv1.ReplicaStateResponse
}

type roomManageProps struct {
	Runtime    *rt.Runtime
	Room       *roomsv1.Room
	Settings   *roomsv1.ContextSet
	Caps       *roomsv1.CapabilitiesResponse
	OnNavigate func(nav.Route)
	OnNotice   func(string)
	OnClose    func()
}

// roomManageDialog renders one room's members, settings, files, sharing, and hosting.
var roomManageDialog = component.New(func(c *state.Ctx, p roomManageProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	storeRef := state.UseRef(c, state.NewStore(roomManageData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	roomID := p.Room.GetId()
	disbanded := p.Room.GetDisbanded() != nil
	home, _ := os.UserHomeDir()
	section, setSection := state.UseState(c, "members")

	seats, setSeats := state.UseState(c, p.Room.GetMembers())
	seatsEdited, setSeatsEdited := state.UseState(c, false)

	name, setName := state.UseState(c, p.Room.GetName())
	purpose, setPurpose := state.UseState(c, p.Settings.GetPurpose())
	notes, setNotes := state.UseState(c, p.Settings.GetNotes())
	routing, setRouting := state.UseState(c, p.Settings.GetRouting())
	lead, setLead := state.UseState(c, p.Settings.GetLead())
	settingsEdited, setSettingsEdited := state.UseState(c, false)

	// Reset local drafts when switching rooms.
	state.UseEffect(c, func() state.Cleanup {
		setSeats(p.Room.GetMembers())
		setSeatsEdited(false)
		setName(p.Room.GetName())
		setPurpose(p.Settings.GetPurpose())
		setNotes(p.Settings.GetNotes())
		setRouting(p.Settings.GetRouting())
		setLead(p.Settings.GetLead())
		setSettingsEdited(false)
		return nil
	}, state.On(roomID))

	// Sync clean fields when FollowRoom delivers updated room/settings revisions.
	state.UseEffect(c, func() state.Cleanup {
		if !seatsEdited {
			setSeats(p.Room.GetMembers())
		}
		if !settingsEdited {
			setName(p.Room.GetName())
			setPurpose(p.Settings.GetPurpose())
			setNotes(p.Settings.GetNotes())
			setRouting(p.Settings.GetRouting())
			setLead(p.Settings.GetLead())
		}
		return nil
	}, state.On(
		p.Room.GetRevision(),
		p.Room.GetName(),
		p.Settings.GetPurpose(),
		p.Settings.GetNotes(),
		p.Settings.GetRouting(),
		p.Settings.GetLead(),
	))

	folder, setFolder := state.UseState(c, home)
	sharePeer, setSharePeer := state.UseState(c, "")
	unsharePeer, setUnsharePeer := state.UseState(c, "")
	promoteReason, setPromoteReason := state.UseState(c, "")
	confirmPromote, setConfirmPromote := state.UseState(c, false)
	demoteTo, setDemoteTo := state.UseState(c, "")
	demoteEpoch, setDemoteEpoch := state.UseState(c, "")
	confirmDemote, setConfirmDemote := state.UseState(c, false)

	updateData := func(fn func(*roomManageData)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}

	svcs := p.Runtime.Services()

	loadFiles := func(before int64) {
		if svcs == nil || svcs.Rooms == nil {
			updateData(func(d *roomManageData) { d.FilesLoaded = true })
			return
		}
		if before != 0 && storeRef.Current.Get().FilesLoadingMore {
			return
		}
		if before != 0 {
			updateData(func(d *roomManageData) { d.FilesLoadingMore = true })
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			resp, err := svcs.Rooms.Files(bg, &roomsv1.FilesRequest{Room: roomID, Before: before, Disbanded: true})
			if err != nil {
				notice(rt.DescribeError(err).Message)
			}
			updateData(func(d *roomManageData) {
				d.FilesLoaded = true
				d.FilesLoadingMore = false
				if err != nil {
					return
				}
				if before == 0 {
					d.Files = slices.Clone(resp.GetFiles())
				} else {
					seen := make(map[string]bool, len(d.Files))
					for _, f := range d.Files {
						seen[f.GetFile().GetId()] = true
					}
					next := slices.Clone(d.Files)
					for _, f := range resp.GetFiles() {
						if id := f.GetFile().GetId(); id == "" || !seen[id] {
							if id != "" {
								seen[id] = true
							}
							next = append(next, f)
						}
					}
					d.Files = next
				}
				d.FilesMore = resp.GetMore()
				d.FilesCursor = resp.GetCursor()
			})
		}()
	}

	loadPeers := func() {
		if svcs == nil || svcs.Rooms == nil {
			updateData(func(d *roomManageData) { d.PeersLoaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			resp, err := svcs.Rooms.Peers(bg, &roomsv1.PeersRequest{Room: roomID})
			if err != nil {
				notice(rt.DescribeError(err).Message)
			}
			updateData(func(d *roomManageData) {
				d.PeersLoaded = true
				if err == nil {
					d.Peers = resp
				}
			})
		}()
	}

	loadHosting := func() {
		if svcs == nil || svcs.Rooms == nil {
			updateData(func(d *roomManageData) { d.WorkLoaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			work, err := svcs.Rooms.Work(bg, &roomsv1.WorkRequest{Room: roomID})
			var replica *roomsv1.ReplicaStateResponse
			if p.Room.GetReplica() {
				var rerr error
				if replica, rerr = svcs.Rooms.ReplicaState(bg, &roomsv1.ReplicaStateRequest{Room: roomID}); rerr != nil {
					err = rerr
				}
			}
			if err != nil {
				notice(rt.DescribeError(err).Message)
			}
			updateData(func(d *roomManageData) {
				d.WorkLoaded = true
				d.Work = work
				d.Replica = replica
			})
		}()
	}

	// Load files only when opening the Files tab or switching rooms (not on every incoming room message).
	state.UseEffect(c, func() state.Cleanup {
		if section == "files" {
			loadFiles(0)
		}
		return nil
	}, state.On(section, roomID))

	shares := ""
	for _, s := range p.Room.GetShares() {
		shares += fmt.Sprintf("%s %t %s %d\n", s.GetPeer(), s.GetRemoving(), s.GetError(), s.GetPushed())
	}
	state.UseEffect(c, func() state.Cleanup {
		switch section {
		case "sharing":
			loadPeers()
		case "hosting":
			loadHosting()
		}
		return nil
	}, state.On(section, roomID, p.Room.GetReplica(), p.Room.GetQueued(), shares))

	// A copied room answers with seq 0 while the change waits for its host.
	saved := func(ev *roomsv1.Event, msg string) string {
		if p.Room.GetReplica() && ev.GetSeq() == 0 {
			return "Queued for " + cmp.Or(p.Room.GetHome(), "the host")
		}
		return msg
	}

	tabs := []kit.SegmentOption{
		{Label: "Members", Value: "members"},
		{Label: "Settings", Value: "settings"},
		{Label: "Files", Value: "files"},
	}
	if !p.Room.GetReplica() && !disbanded {
		tabs = append(tabs, kit.SegmentOption{Label: "Sharing", Value: "sharing"})
	}
	tabs = append(tabs, kit.SegmentOption{Label: "Replication (advanced)", Value: "hosting"})
	activeSection := section
	if activeSection == "sharing" && (p.Room.GetReplica() || disbanded) {
		activeSection = "members"
	}

	memberHandle := func(id string) string {
		for _, m := range p.Room.GetMembers() {
			if m.GetId() == id {
				return "@" + m.GetHandle()
			}
		}
		return id
	}

	var body []element.Node
	if disbanded {
		body = append(body, kit.StatusRow(t.FGDisabled, t.FGSecondary, "Disbanded room — settings and members are read-only."))
	}
	actions := []element.Node{kit.SecondaryBtn("room-manage-done", "Close", style.ToneAuto, p.OnClose)}

	switch activeSection {
	case "settings":
		saveSettings := func() {
			if disbanded {
				return
			}
			newName := strings.TrimSpace(name)
			if data.Busy || svcs == nil || svcs.Rooms == nil {
				return
			}
			if newName == "" {
				notice("Enter a room name.")
				return
			}
			renamed := newName != p.Room.GetName()
			changed := purpose != p.Settings.GetPurpose() || notes != p.Settings.GetNotes() || routing != p.Settings.GetRouting() || lead != p.Settings.GetLead()
			if !renamed && !changed {
				return
			}
			updateData(func(d *roomManageData) { d.Busy = true })
			go func() {
				defer updateData(func(d *roomManageData) { d.Busy = false })
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
				defer cancel()
				msg := ""
				if renamed {
					resp, err := svcs.Rooms.Rename(bg, &roomsv1.RenameRequest{Room: roomID, Name: newName})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					msg = saved(resp.GetEvent(), "Renamed room to "+newName)
				}
				if changed {
					req := &roomsv1.ConfigureRequest{Room: roomID, Purpose: purpose, Notes: notes, Routing: &routing}
					if routing == "lead" {
						req.Lead = &lead
					}
					resp, err := svcs.Rooms.Configure(bg, req)
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					msg = saved(resp.GetEvent(), "Saved room settings")
				}
				setSettingsEdited(false)
				notice(msg)
			}()
		}
		var routes []kit.SegmentOption
		modes := p.Caps.GetRouting()
		if len(modes) == 0 {
			modes = []string{"everyone", "lead", "auto"}
		}
		for _, mode := range modes {
			lbl := mode
			switch mode {
			case "everyone":
				lbl = "Everyone"
			case "lead":
				lbl = "Lead"
			case "auto":
				lbl = "Auto"
			}
			routes = append(routes, kit.SegmentOption{ID: "room-routing-" + mode, Label: lbl, Value: mode})
		}
		routeDesc := "Every member replies"
		switch routing {
		case "lead":
			routeDesc = "The lead member assigns replies"
		case "auto":
			routeDesc = "The server picks who replies"
		}
		body = append(body,
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Room name", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "room-set-name", Width: style.Full, Elevation: style.Flat, Disabled: disbanded},
							Value: state.Bind(name, func(v string) { setName(v); setSettingsEdited(true) }),
						},
						MaxLength: int(p.Caps.GetNameChars()),
						OnSubmit:  func(string) { saveSettings() },
					},
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Purpose", style.Style{FG: t.FGSecondary}),
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:          "room-set-purpose",
					Value:       state.Bind(purpose, func(v string) { setPurpose(v); setSettingsEdited(true) }),
					Placeholder: "e.g. Review the storage design",
					MinRows:     1,
					MaxRows:     3,
					Disabled:    disbanded,
					InModal:     true,
				}),
			),
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Shared notes", style.Style{FG: t.FGSecondary}),
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:          "room-set-notes",
					Value:       state.Bind(notes, func(v string) { setNotes(v); setSettingsEdited(true) }),
					Placeholder: "Context every member sees",
					MinRows:     1,
					MaxRows:     5,
					Disabled:    disbanded,
					InModal:     true,
				}),
			),
			kit.Hairline(t, 1),
		)
		if disbanded {
			body = append(body, kit.ListRow(t, "Reply routing", cmp.Or(routing, "everyone"), routeDesc))
			if routing == "lead" && lead != "" {
				body = append(body, kit.ListRow(t, "Lead member", memberHandle(lead), ""))
			}
		} else {
			body = append(body, kit.SettingRow(t, "Reply routing", "", routeDesc, kit.SegmentedBar("room-routing", routes, routing, func(mode string) {
				setRouting(mode)
				setSettingsEdited(true)
				if mode == "lead" && lead == "" && len(p.Room.GetMembers()) > 0 {
					setLead(p.Room.GetMembers()[0].GetId())
				}
			}), false))
			if routing == "lead" {
				var leads []component.Choice[string]
				for _, m := range p.Room.GetMembers() {
					leads = append(leads, component.Choice[string]{Item: component.Item{Label: "@" + m.GetHandle()}, Value: m.GetId()})
				}
				body = append(body, kit.SettingRow(t, "Lead member", "", "", kit.MarkTall(component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "room-set-lead", Width: style.Cells(26)},
						Value: state.Bind(lead, func(v string) { setLead(v); setSettingsEdited(true) }),
					},
					Choices:     component.Choices[string]{Options: leads},
					Placeholder: "Select member",
				})), false))
			}
			lbl := "Save"
			if data.Busy {
				lbl = "Saving..."
			}
			actions = append(actions, kit.PrimaryBtn("room-set-save", lbl, style.Primary, saveSettings))
		}

	case "files":
		actions = append([]element.Node{kit.SecondaryBtn("room-files-refresh", "Refresh", style.ToneAuto, func() { loadFiles(0) })}, actions...)
		if !data.FilesLoaded {
			body = append(body, kit.LoadingRow(t, "Loading files..."))
		} else if len(data.Files) == 0 {
			body = append(body, kit.EmptyState(t, "No files yet", "Files attached to room messages appear here.", nil))
		} else {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Download folder on this computer", style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "room-files-folder", Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(folder, setFolder),
						},
						Placeholder: home,
					},
				}),
			), kit.Hairline(t, 1))
			for i, at := range data.Files {
				if i > 0 {
					body = append(body, kit.Hairline(t, 1))
				}
				file := at.GetFile()
				meta := []string{kit.FormatBytes(file.GetSize())}
				if who := cmp.Or(at.GetActor().GetName(), memberHandle(at.GetActor().GetId())); who != "" {
					meta = append(meta, who)
				}
				if at.GetAt() != nil {
					meta = append(meta, roomTime(at.GetAt()))
				}
				desc := ""
				if recipients := at.GetTo(); len(recipients) > 0 {
					var handles []string
					for _, recID := range recipients {
						handles = append(handles, memberHandle(recID))
					}
					desc = "Sent to " + strings.Join(handles, ", ")
				}
				lbl := "Download"
				if data.FileBusy == file.GetId() {
					lbl = "Downloading..."
				}
				body = append(body, kit.ListRow(t, file.GetName(), strings.Join(meta, " · "), desc,
					kit.SecondaryBtn(fmt.Sprintf("room-file-get-%d", i), lbl, style.ToneAuto, func() {
						cli := p.Runtime.Client()
						if cli == nil || data.FileBusy != "" {
							return
						}
						dir := expandRoomPath(folder)
						if dir == "" {
							dir = home
						}
						updateData(func(d *roomManageData) { d.FileBusy = file.GetId() })
						go func() {
							defer updateData(func(d *roomManageData) { d.FileBusy = "" })
							bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
							defer cancel()
							path, err := cli.SaveRoomFile(bg, "", roomID, file.GetId(), dir)
							if err != nil {
								notice(rt.DescribeError(err).Message)
								return
							}
							notice("Saved " + path)
						}()
					}),
				))
			}
			if data.FilesMore {
				moreLbl := "Load older"
				if data.FilesLoadingMore {
					moreLbl = "Loading..."
				}
				body = append(body, kit.SecondaryBtn("room-files-more", moreLbl, style.ToneAuto, func() { loadFiles(data.FilesCursor) }))
			}
		}

	case "sharing":
		if !data.PeersLoaded {
			body = append(body, kit.LoadingRow(t, "Loading peers..."))
		} else if len(data.Peers.GetPeers()) == 0 {
			var act element.Node
			if p.OnNavigate != nil {
				act = kit.SecondaryBtn("room-share-peers", "Open peers", style.ToneAuto, func() {
					p.OnNavigate(nav.Route{View: nav.ViewIntegrations, Section: "peers", Target: "peers"})
				})
			}
			body = append(body, kit.EmptyState(t, "No peers configured", "Add a peer server to share this room with its users.", act))
		} else {
			if reached := data.Peers.GetReachedAt(); reached != "" {
				body = append(body, component.Text("Peers reach this server at "+reached, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			} else {
				body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, "No public URL set for this server"))
			}
			body = append(body, kit.Hairline(t, 1))
			for idx, pr := range data.Peers.GetPeers() {
				if idx > 0 {
					body = append(body, kit.Hairline(t, 1))
				}
				peer := pr.GetName()
				var share *roomsv1.Share
				for _, s := range data.Peers.GetShares() {
					if s.GetPeer() == peer {
						share = s
					}
				}
				dot := t.FGDisabled
				meta := "not shared"
				desc := cmp.Or(pr.GetNote(), pr.GetUrl())
				var right []element.Node
				switch {
				case share.GetRemoving():
					dot, meta = t.Warning, "removing"
				case share != nil:
					dot, meta = t.Success, "shared"
					if share.GetSynced() != nil {
						meta += " · synced " + roomTime(share.GetSynced())
					}
					if share.GetError() != "" {
						dot, desc = t.Danger, share.GetError()
					}
					right = append(right, kit.SecondaryBtn("room-unshare-"+peer, "Unshare", style.Danger, func() { setUnsharePeer(peer) }))
				case !pr.GetKeyed():
					meta = "no API key"
				default:
					right = append(right, kit.SecondaryBtn("room-share-"+peer, "Share", style.ToneAuto, func() { setSharePeer(peer) }))
				}
				body = append(body, kit.DotListRow(t, dot, peer, meta, desc, right...))
			}
			actions = append([]element.Node{kit.SecondaryBtn("room-share-refresh", "Refresh", style.ToneAuto, loadPeers)}, actions...)
		}

	case "hosting":
		if !data.WorkLoaded {
			body = append(body, kit.LoadingRow(t, "Loading hosting details..."))
			break
		}
		hostName := func(id string) string {
			if id != "" && id == p.Caps.GetAuthority() {
				return "This server"
			}
			if id != "" && id == p.Room.GetAuthority() && p.Room.GetHome() != "" {
				return p.Room.GetHome()
			}
			return id
		}
		copyInstID := func(inst string) element.Node {
			if inst == "" {
				return nil
			}
			return kit.SecondaryBtn("room-host-copy-id", "Copy ID", style.ToneAuto, func() {
				if curApp == nil {
					notice("Clipboard unavailable")
				} else if err := curApp.Clipboard().Write(inst); err != nil {
					notice("Copied in-app (terminal has no clipboard access)")
				} else {
					notice("Copied installation ID")
				}
			})
		}
		var statusSection []element.Node
		if rs := data.Replica; p.Room.GetReplica() && rs != nil {
			meta := "never synced"
			if rs.GetSynced() != nil {
				meta = "synced " + roomTime(rs.GetSynced())
			}
			statusSection = append(statusSection, kit.DotListRow(t, t.Primary, "Synced from "+cmp.Or(rs.GetHome(), rs.GetAuthority()), meta,
				fmt.Sprintf("%s · %d of %d events · profile %s", rs.GetUrl(), rs.GetKept(), rs.GetKnown(), rs.GetThrough()),
				copyInstID(rs.GetAuthority())))
			for _, q := range rs.GetQueued() {
				dot, qMeta := t.Warning, "waiting for host"
				if q.GetError() != "" {
					dot, qMeta = t.Danger, "refused"
				}
				if q.GetQueued() != nil {
					qMeta += " · " + roomTime(q.GetQueued())
				}
				statusSection = append(statusSection, kit.DotListRow(t, dot, cmp.Or(q.GetOpWords(), q.GetOp()), qMeta, q.GetError()))
			}
		} else if !p.Room.GetHere() {
			inst := p.Room.GetAuthority()
			instDesc := ""
			if inst != "" {
				instDesc = "Installation " + inst
			}
			statusSection = append(statusSection, kit.DotListRow(t, t.FGDisabled, "Hosted on another server", fmt.Sprintf("epoch %d", p.Room.GetEpoch()), instDesc, copyInstID(inst)))
		} else {
			inst := cmp.Or(p.Caps.GetAuthority(), p.Room.GetAuthority())
			instDesc := ""
			if inst != "" {
				instDesc = "Installation " + inst
			}
			statusSection = append(statusSection, kit.DotListRow(t, t.Success, "Hosted on this server", fmt.Sprintf("epoch %d", p.Room.GetEpoch()), instDesc, copyInstID(inst)))
		}

		var hostSections []element.Node
		hostSections = append(hostSections, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, statusSection...))

		histNodes := []element.Node{component.Text("History", style.Style{FG: t.FGHighlight, Attrs: style.Bold})}
		for _, sp := range data.Work.GetSpans() {
			histNodes = append(histNodes, kit.ListRow(t, hostName(sp.GetAuthority()), fmt.Sprintf("epoch %d · from event %d", sp.GetEpoch(), sp.GetFrom()), ""))
		}
		hostSections = append(hostSections, kit.Hairline(t, 1), component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, histNodes...))

		if len(data.Work.GetRecords()) > 0 {
			recNodes := []element.Node{component.Text("Host reports", style.Style{FG: t.FGHighlight, Attrs: style.Bold})}
			for idx, rec := range data.Work.GetRecords() {
				if idx > 0 {
					recNodes = append(recNodes, kit.Hairline(t, 1))
				}
				meta := fmt.Sprintf("epoch %d · event %d · %d unresolved", rec.GetEpoch(), rec.GetThrough(), len(rec.GetTasks()))
				if n := len(rec.GetRuns()); n > 0 {
					meta += " · " + kit.Plural(n, "peer run", "peer runs")
				}
				if rec.GetStopSeq() > 0 {
					meta += fmt.Sprintf(" · stopped at event %d", rec.GetStopSeq())
				}
				if rec.GetCaptured() != nil {
					meta += " · " + roomTime(rec.GetCaptured())
				}
				var lines []string
				for _, task := range rec.GetTasks() {
					lines = append(lines, fmt.Sprintf("%s: %s, attempt %d", cmp.Or(task.GetAnswers(), memberHandle(task.GetMember())), task.GetStatus(), task.GetGeneration()))
				}
				for _, run := range rec.GetRuns() {
					runDesc := fmt.Sprintf("Peer run %s (%s on %s, attempt %d)", cmp.Or(run.GetRun(), run.GetTask()), cmp.Or(run.GetProfile(), memberHandle(run.GetMember())), hostName(run.GetInstallation()), run.GetGeneration())
					lines = append(lines, runDesc)
				}
				if words := rec.GetPartialWords(); words != "" {
					lines = append(lines, words)
				}
				lines = append(lines, rec.GetLimits()...)
				recNodes = append(recNodes, kit.ListRow(t, hostName(rec.GetAuthority()), meta, strings.Join(lines, "\n")))
			}
			hostSections = append(hostSections, kit.Hairline(t, 1), component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, recNodes...))
		}

		if !disbanded && p.Room.GetReplica() {
			hostSections = append(hostSections, kit.Hairline(t, 1), component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Takeover reason (optional)", style.Style{FG: t.FGSecondary}),
				component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "room-promote-reason", FlexGrow: 1, FlexBasis: style.Zero, Elevation: style.Flat},
								Value: state.Bind(promoteReason, setPromoteReason),
							},
							Placeholder: "e.g. Old host is offline",
							OnSubmit:    func(string) { setConfirmPromote(true) },
						},
					}),
					kit.SecondaryBtn("room-promote", "Host here", style.Warning, func() { setConfirmPromote(true) }),
				),
			))
		} else if !disbanded && p.Room.GetHere() {
			askDemote := func() {
				epoch, err := strconv.ParseInt(strings.TrimSpace(demoteEpoch), 10, 64)
				if strings.TrimSpace(demoteTo) == "" || err != nil || epoch < 1 {
					notice("Enter the new host's installation ID and epoch.")
					return
				}
				setConfirmDemote(true)
			}
			hostSections = append(hostSections, kit.Hairline(t, 1), component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Hand over hosting to another server", style.Style{FG: t.FGSecondary}),
				component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "room-demote-id", FlexGrow: 1, FlexBasis: style.Zero, Elevation: style.Flat},
								Value: state.Bind(demoteTo, setDemoteTo),
							},
							Placeholder: "Installation ID",
						},
					}),
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "room-demote-epoch", Width: style.Cells(12), Elevation: style.Flat},
								Value: state.Bind(demoteEpoch, setDemoteEpoch),
							},
							Placeholder: "Epoch",
							OnSubmit:    func(string) { askDemote() },
						},
					}),
					kit.SecondaryBtn("room-demote", "Hand over", style.Danger, askDemote),
				),
			))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, hostSections...))

	default:
		editSeat := func(i int, fn func(*roomsv1.Member)) {
			next := slices.Clone(seats)
			next[i] = proto.CloneOf(next[i])
			fn(next[i])
			setSeats(next)
			setSeatsEdited(true)
		}
		taken := map[string]bool{}
		head := func(label string) element.Node {
			return component.Text(label, style.Style{FG: t.FGSecondary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapTruncate})
		}
		var seatRows []element.Node
		for i, m := range seats {
			who := m.GetProfile()
			if m.GetPeer() != "" {
				who = cmp.Or(m.GetPeerProfile(), "default") + " on " + m.GetPeer()
			} else {
				taken[m.GetProfile()] = true
			}
			dot := t.Success
			switch m.GetLink() {
			case "unavailable":
				dot = t.Danger
			case "reauthorize":
				dot = t.Warning
			}
			up := func() {
				next := slices.Clone(seats)
				next[i-1], next[i] = next[i], next[i-1]
				setSeats(next)
				setSeatsEdited(true)
			}
			var move element.Node = component.Box(component.Props{Width: style.Cells(5), FlexShrink: style.Off})
			if !disbanded && i > 0 {
				move = kit.SecondaryBtn(fmt.Sprintf("room-seat-up-%d", i), "↑", style.ToneAuto, up)
			}
			var rmBtn element.Node
			if !disbanded {
				rmBtn = kit.SecondaryBtn(fmt.Sprintf("room-seat-rm-%d", i), "Remove", style.Danger, func() {
					setSeats(slices.Delete(slices.Clone(seats), i, i+1))
					setSeatsEdited(true)
				})
			}
			seatRows = append(seatRows, component.Col(component.Props{Key: "seat-" + cmp.Or(m.GetId(), m.GetProfile()), Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Box(component.Props{Width: style.Cells(16), FlexShrink: style.Off}, kit.StatusRow(dot, t.FG, who)),
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: fmt.Sprintf("room-seat-handle-%d", i), FlexGrow: 1, FlexBasis: style.Zero, Elevation: style.Flat, Disabled: disbanded},
								Value: state.Bind(m.GetHandle(), func(v string) { editSeat(i, func(m *roomsv1.Member) { m.Handle = v }) }),
							},
							Placeholder: "Handle",
						},
					}),
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: fmt.Sprintf("room-seat-name-%d", i), FlexGrow: 1, FlexBasis: style.Zero, Elevation: style.Flat, Disabled: disbanded},
								Value: state.Bind(m.GetName(), func(v string) { editSeat(i, func(m *roomsv1.Member) { m.Name = v }) }),
							},
							Placeholder: "Display name",
						},
					}),
					move,
					rmBtn,
				),
				kit.TextOrNil(m.GetLinkError(), style.Style{FG: t.Danger, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}),
			))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			append([]element.Node{component.Row(component.Props{Width: style.Full, Gap: 1},
				component.Box(component.Props{Width: style.Cells(16), FlexShrink: style.Off}, head("Profile")),
				head("Handle"),
				head("Display name"),
				component.Box(component.Props{Width: style.Cells(16), FlexShrink: style.Off}),
			)}, seatRows...)...,
		))
		if !disbanded {
			var spare []component.Choice[string]
			for _, prof := range p.Caps.GetProfiles() {
				if !taken[prof] {
					spare = append(spare, component.Choice[string]{Item: component.Item{Label: prof}, Value: prof})
				}
			}
			if len(spare) > 0 {
				body = append(body, component.Select(component.SelectProps[string]{
					Field: component.Field[string]{
						Props: component.Props{ID: "room-seat-add", Width: style.Full},
						Value: state.Bind("", func(prof string) {
							if prof == "" {
								return
							}
							setSeats(append(slices.Clone(seats), &roomsv1.Member{Profile: prof, Handle: prof}))
							setSeatsEdited(true)
						}),
					},
					Choices:     component.Choices[string]{Options: spare},
					Placeholder: "Add profile...",
				}))
			}
		}
		if !disbanded && seatsEdited {
			lbl := "Save members"
			if data.Busy {
				lbl = "Saving..."
			}
			actions = append(actions, kit.PrimaryBtn("room-seats-save", lbl, style.Primary, func() {
				if data.Busy || svcs == nil || svcs.Rooms == nil {
					return
				}
				updateData(func(d *roomManageData) { d.Busy = true })
				go func() {
					defer updateData(func(d *roomManageData) { d.Busy = false })
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					resp, err := svcs.Rooms.EditMembers(bg, &roomsv1.EditMembersRequest{Room: roomID, Revision: p.Room.GetRevision(), Members: seats})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					setSeatsEdited(false)
					if p.Room.GetReplica() {
						notice("Queued for " + cmp.Or(p.Room.GetHome(), "the host"))
						return
					}
					setSeats(resp.GetRoom().GetMembers())
					notice("Saved room members")
				}()
			}))
		}
	}

	layers := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "room-manage-dialog",
		Title:     cmp.Or(p.Room.GetName(), roomID),
		SubHeader: kit.SegmentedBar("room-manage", tabs, activeSection, setSection),
		MaxWidth:  84,
		OnClose:   p.OnClose,
		Actions:   actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))}

	if sharePeer != "" {
		peer := sharePeer
		layers = append(layers, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "room-share-confirm",
			Title:        "Share with " + peer + "?",
			Message:      "Users on " + peer + " can read the full room history and post messages.",
			ConfirmLabel: "Share",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { setSharePeer("") },
			OnConfirm: func() {
				setSharePeer("")
				if svcs == nil || svcs.Rooms == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Rooms.Share(bg, &roomsv1.ShareRequest{Room: roomID, Peer: peer})
					if err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice(cmp.Or(resp.GetShare().GetError(), "Shared with "+peer))
					}
					loadPeers()
				}()
			},
		}))
	}
	if unsharePeer != "" {
		peer := unsharePeer
		layers = append(layers, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "room-unshare-confirm",
			Title:        "Stop sharing with " + peer + "?",
			Message:      "This removes the room copy on " + peer + " at the next sync.",
			ConfirmLabel: "Unshare",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setUnsharePeer("") },
			OnConfirm: func() {
				setUnsharePeer("")
				if svcs == nil || svcs.Rooms == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					resp, err := svcs.Rooms.Unshare(bg, &roomsv1.UnshareRequest{Room: roomID, Peer: peer, RequestId: rand.Text()})
					if err != nil {
						notice(rt.DescribeError(err).Message)
					} else {
						notice(cmp.Or(resp.GetShare().GetError(), "Stopped sharing with "+peer))
					}
					loadPeers()
				}()
			},
		}))
	}
	if confirmPromote {
		layers = append(layers, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "room-promote-confirm",
			Title:        "Host this room here?",
			Message:      "This server takes over from " + cmp.Or(p.Room.GetHome(), "the current host") + " and runs all replies. The previous host must yield the room when it reconnects.",
			ConfirmLabel: "Host here",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmPromote(false) },
			OnConfirm: func() {
				setConfirmPromote(false)
				if svcs == nil || svcs.Rooms == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
					defer cancel()
					resp, err := svcs.Rooms.Promote(bg, &roomsv1.PromoteRequest{Room: roomID, Reason: strings.TrimSpace(promoteReason), RequestId: rand.Text()})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					msg := fmt.Sprintf("Room hosted here at epoch %d", resp.GetEpoch())
					if n := resp.GetApplied(); n > 0 {
						msg += fmt.Sprintf(", queued changes applied: %d", n)
					}
					if failed := resp.GetFailed(); len(failed) > 0 {
						msg += ". Failed: " + strings.Join(failed, " ")
					}
					notice(msg)
				}()
			},
		}))
	}
	if confirmDemote {
		layers = append(layers, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "room-demote-confirm",
			Title:        "Yield this room?",
			Message:      "This server stops all replies in the room and stops recording new messages.",
			ConfirmLabel: "Yield",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmDemote(false) },
			OnConfirm: func() {
				setConfirmDemote(false)
				epoch, _ := strconv.ParseInt(strings.TrimSpace(demoteEpoch), 10, 64)
				host := strings.TrimSpace(demoteTo)
				if svcs == nil || svcs.Rooms == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
					defer cancel()
					if _, err := svcs.Rooms.Demote(bg, &roomsv1.DemoteRequest{Room: roomID, Authority: host, Epoch: epoch}); err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					notice("Yielded room to " + host)
					loadHosting()
				}()
			},
		}))
	}
	return component.Box(component.Props{}, layers...)
})

func roomTime(ts *timestamppb.Timestamp) string {
	at := ts.AsTime().Local()
	if at.Format(time.DateOnly) == time.Now().Format(time.DateOnly) {
		return at.Format("15:04")
	}
	return at.Format("Jan 2 15:04")
}
