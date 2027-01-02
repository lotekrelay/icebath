package views

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	curatorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/curator/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const curatorChangesPage = 50

type curatorPanelData struct {
	Rev        uint64
	Reloads    uint64
	Busy       bool
	Changes    *curatorv1.ChangesResponse
	ChangesFor string
	Snapshots  *curatorv1.SnapshotsResponse
	LoadErr    string
}

type curatorPanelProps struct {
	Runtime      *rt.Runtime
	Tab          string // "skills", "changes" or "snapshots"
	State        *curatorv1.StateResponse
	ChangesFor   string
	ReloadRev    uint64
	OnChangesFor func(string)
	OnTab        func(string)
	OnManage     func(string)
	OnCompare    func(*curatorv1.Snapshot)
	OnConfirm    func(*capConfirmAction)
	OnReload     func()
	OnNavigate   func(nav.Route)
	OnNotice     func(string)
}

// curatorAgo formats a server timestamp as a short relative time.
func curatorAgo(ts *timestamppb.Timestamp) string {
	if ts == nil || ts.AsTime().Unix() <= 0 {
		return ""
	}
	since := time.Since(ts.AsTime())
	if since < time.Minute {
		return "just now"
	}
	if since >= 48*time.Hour {
		return fmt.Sprintf("%dd ago", int(since.Hours()/24))
	}
	return kit.FormatDurationShort(since.Truncate(time.Minute)) + " ago"
}

// curatorPanel renders the Skills, Changes and Snapshots tabs of the skill curator with their dialogs.
var curatorPanel = component.New(func(c *state.Ctx, p curatorPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(curatorPanelData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)

	filter, setFilter := state.UseState(c, "")
	changesLimit, setChangesLimit := state.UseState(c, curatorChangesPage)
	pruneDays, setPruneDays := state.UseState(c, "")
	purgeDays, setPurgeDays := state.UseState(c, "")
	reason, setReason := state.UseState(c, "")
	changesFor := p.ChangesFor
	setChangesFor := func(next string) {
		if p.OnChangesFor != nil {
			p.OnChangesFor(next)
		}
	}
	confirmAction := func(act *capConfirmAction) {
		if p.OnConfirm != nil {
			p.OnConfirm(act)
		}
	}

	updateData := func(fn func(*curatorPanelData)) {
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

	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Curator == nil || p.Tab == "skills" {
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
		updateData(func(d *curatorPanelData) {
			d.LoadErr = ""
			if d.ChangesFor != changesFor {
				d.Changes = nil
			}
		})
		go func() {
			defer cancel()
			var ch *curatorv1.ChangesResponse
			var sn *curatorv1.SnapshotsResponse
			var err error
			if p.Tab == "changes" {
				ch, err = svcs.Curator.Changes(bg, &curatorv1.ChangesRequest{Skill: changesFor, Limit: int32(changesLimit)})
			} else {
				sn, err = svcs.Curator.Snapshots(bg, &curatorv1.SnapshotsRequest{})
			}
			if bg.Err() == context.Canceled {
				return
			}
			updateData(func(d *curatorPanelData) {
				if err != nil {
					d.LoadErr = rt.DescribeError(err).Message
					return
				}
				if ch != nil {
					d.Changes, d.ChangesFor = ch, changesFor
				}
				if sn != nil {
					d.Snapshots = sn
				}
			})
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, shellSnap.Profile, p.Tab, changesFor, changesLimit, data.Reloads, p.ReloadRev, p.State.GetRuns()))

	if svcs == nil || svcs.Curator == nil {
		return nil
	}

	// call runs one curator change, shows the server's message, and reloads.
	call := func(fn func(context.Context) (*curatorv1.ChangeResponse, error)) {
		updateData(func(d *curatorPanelData) { d.Busy = true })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			resp, err := fn(bg)
			updateData(func(d *curatorPanelData) {
				d.Busy = false
				d.Reloads++
			})
			if err != nil {
				notice(rt.DescribeError(err).Message)
			} else {
				notice(resp.GetMessage())
			}
			p.OnReload()
		}()
	}

	// sweep previews Prune or Purge and asks for confirmation with the matched skills.
	sweep := func(purge bool, typed string) {
		days := 0
		if v := strings.TrimSpace(typed); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 {
				notice("Enter a number of days.")
				return
			}
			days = n
		}
		method := svcs.Curator.Prune
		title, message, label := "Archive %s?", "Moves to the archive: ", "Archive"
		if purge {
			method = svcs.Curator.Purge
			title, message, label = "Delete %s?", "Deletes from the archive: ", "Delete"
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := method(bg, &curatorv1.PruneRequest{Days: int32(days), DryRun: true})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			names := resp.GetNames()
			if len(names) == 0 {
				notice(resp.GetMessage())
				return
			}
			count := kit.Plural(len(names), "skill", "skills")
			confirmAction(&capConfirmAction{
				ID:      "cur-sweep-confirm",
				Title:   fmt.Sprintf(title, count),
				Message: message + strings.Join(names, ", "),
				Label:   label,
				Run: func() {
					call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
						done, err := method(ctx, &curatorv1.PruneRequest{Days: int32(days)})
						return &curatorv1.ChangeResponse{Message: done.GetMessage()}, err
					})
				},
			})
		}()
	}

	restoreSnapshot := func(snap *curatorv1.Snapshot, folder string) {
		msg := "Replaces all current skills with the ones in this snapshot."
		title := "Restore all skills?"
		if folder != "" {
			msg = "Replaces the current " + folder + " with the copy in this snapshot."
			title = "Restore " + folder + "?"
		}
		confirmAction(&capConfirmAction{
			ID:      "cur-snap-restore-confirm",
			Title:   title,
			Message: msg,
			Label:   "Restore",
			Run: func() {
				if p.OnCompare != nil {
					p.OnCompare(nil)
				}
				call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
					return svcs.Curator.RestoreSnapshot(ctx, &curatorv1.RestoreSnapshotRequest{Id: snap.GetId(), Folder: folder})
				})
			},
		})
	}

	var out []element.Node
	switch p.Tab {
	case "changes":
		if changesFor != "" {
			out = append(out, kit.TintBar(t, style.Primary, 2,
				component.Text("Changes to "+changesFor, style.Style{FG: t.Primary, TextWrap: style.WrapTruncate}),
				kit.PlainBtn("cur-changes-all", "Show all", t.Primary, true, func() { setChangesFor("") }),
			))
		}
		switch {
		case data.LoadErr != "":
			out = append(out, kit.StatusRow(t.Danger, t.FG, data.LoadErr))
		case data.Changes == nil:
			out = append(out, kit.LoadingRow(t, "Loading skill changes..."))
		case len(data.Changes.GetChanges()) == 0 && !p.State.GetLogged():
			out = append(out, kit.EmptyState(t, "Change history is off", "Skill changes are not recorded.", kit.SecondaryBtn("cur-ledger-cfg", "Configure", style.ToneAuto, func() {
				if p.OnNavigate != nil {
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: "skills.ledger"})
				}
			})))
		case len(data.Changes.GetChanges()) == 0:
			out = append(out, kit.EmptyState(t, "No changes recorded", "Edits to skills by you, the agent or the curator appear here.", nil))
		default:
			var changeRows []element.Node
			for _, ch := range data.Changes.GetChanges() {
				change := ch
				meta := []string{strings.ReplaceAll(change.GetAction(), "_", " ")}
				if change.GetActor() != "" {
					meta = append(meta, change.GetActor())
				}
				if ago := curatorAgo(change.GetWhen()); ago != "" {
					meta = append(meta, ago)
				}
				desc := ""
				if change.GetInto() != "" {
					desc = "Merged into " + change.GetInto()
				} else if change.GetBefore() != change.GetAfter() {
					desc = fmt.Sprintf("%d → %d files", change.GetBefore(), change.GetAfter())
				}
				changeRows = append(changeRows, kit.ListRow(t, change.GetSkill(), strings.Join(meta, " · "), desc,
					kit.SecondaryBtn("cur-revert-"+change.GetId(), "Revert", style.Warning, func() {
						confirmAction(&capConfirmAction{
							ID:      "cur-revert-confirm",
							Title:   "Revert change to " + change.GetSkill() + "?",
							Message: "Restores the skill's files to their state before this change.",
							Label:   "Revert",
							Run: func() {
								call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
									return svcs.Curator.Revert(ctx, &curatorv1.RevertRequest{Id: change.GetId()})
								})
							},
						})
					}),
				))
			}
			if card := kit.GroupCard(t, "", "", nil, changeRows...); card != nil {
				out = append(out, card)
			}
			if len(changeRows) >= changesLimit {
				out = append(out, component.Row(component.Props{FlexShrink: style.Off},
					kit.SecondaryBtn("cur-changes-more", "Show more", style.ToneAuto, func() { setChangesLimit(changesLimit + curatorChangesPage) }),
				))
			}
		}

	case "snapshots":
		take := func() {
			if data.Busy {
				return
			}
			why := strings.TrimSpace(reason)
			setReason("")
			call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
				return svcs.Curator.TakeSnapshot(ctx, &curatorv1.TakeSnapshotRequest{Reason: why})
			})
		}
		snapRows := []element.Node{
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "cur-snap-reason", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
							Value: state.Bind(reason, setReason),
						},
						Placeholder: "Reason (optional)",
						OnSubmit:    func(string) { take() },
					},
				}),
				kit.PrimaryBtn("cur-snap-take", "Take snapshot", style.Primary, take),
			),
		}
		sub := ""
		if data.Snapshots != nil {
			sub = "Automatic snapshots are off"
			if data.Snapshots.GetEnabled() {
				sub = fmt.Sprintf("Taken before each run, last %d kept", data.Snapshots.GetKeep())
			}
		}
		switch {
		case data.LoadErr != "":
			snapRows = append(snapRows, kit.StatusRow(t.Danger, t.FG, data.LoadErr))
		case data.Snapshots == nil:
			snapRows = append(snapRows, kit.LoadingRow(t, "Loading snapshots..."))
		case len(data.Snapshots.GetSnapshots()) == 0:
			snapRows = append(snapRows, component.Text("No snapshots yet", style.Style{FG: t.FGSecondary}))
		default:
			for _, sn := range data.Snapshots.GetSnapshots() {
				snap := sn
				title := snap.GetReason()
				if title == "" {
					title = snap.GetId()
				}
				desc := fmt.Sprintf("%s · %s", kit.Plural(int(snap.GetSkillFiles()), "skill", "skills"), kit.FormatBytes(snap.GetBytes()))
				if snap.GetRun() != "" {
					desc += " · run " + snap.GetRun()
				}
				snapRows = append(snapRows, kit.ListRow(t, title, curatorAgo(snap.GetCreated()), desc,
					kit.SecondaryBtn("cur-snap-diff-"+snap.GetId(), "Compare", style.ToneAuto, func() {
						if p.OnCompare != nil {
							p.OnCompare(snap)
						}
					}),
					kit.SecondaryBtn("cur-snap-restore-"+snap.GetId(), "Restore", style.Warning, func() { restoreSnapshot(snap, "") }),
					kit.SecondaryBtn("cur-snap-rm-"+snap.GetId(), "Remove", style.Danger, func() {
						confirmAction(&capConfirmAction{
							ID:      "cur-snap-rm-confirm",
							Title:   "Remove snapshot?",
							Message: "This permanently deletes snapshot " + snap.GetId() + ".",
							Label:   "Remove",
							Run: func() {
								call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
									return svcs.Curator.RemoveSnapshot(ctx, &curatorv1.RemoveSnapshotRequest{Id: snap.GetId()})
								})
							},
						})
					}),
				))
			}
		}
		out = append(out, kit.GroupCard(t, "Snapshots", sub, nil, snapRows...))

	default:
		daysInput := func(id, value string, def int32, set func(string), submit func()) element.Node {
			ph := "days"
			if def > 0 {
				ph = kit.Plural(int(def), "day", "days")
			}
			return component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Width: style.Cells(14)},
						Value: state.Bind(value, set),
					},
					Placeholder: ph,
					OnSubmit:    func(string) { submit() },
				},
			})
		}
		prune := func() { sweep(false, pruneDays) }
		purge := func() { sweep(true, purgeDays) }
		out = append(out, kit.GroupCard(t, "Cleanup", "", nil,
			kit.ListRow(t, "Archive unused skills", "", "Managed skills not used for this many days",
				daysInput("cur-prune-days", pruneDays, p.State.GetArchiveAfter(), setPruneDays, prune),
				kit.SecondaryBtn("cur-prune", "Archive", style.ToneAuto, prune),
			),
			kit.ListRow(t, "Delete archived skills", "", "Skills archived longer than this many days",
				daysInput("cur-purge-days", purgeDays, p.State.GetArchiveTtl(), setPurgeDays, purge),
				kit.SecondaryBtn("cur-purge", "Delete", style.Danger, purge),
			),
		))

		sks := p.State.GetSkills()
		if len(sks) > 8 {
			out = append(out, component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "cur-skills-filter", Width: style.Full, FlexShrink: style.Off},
						Value: state.Bind(filter, setFilter),
					},
					Placeholder: fmt.Sprintf("Filter %s...", kit.Plural(len(sks), "skill", "skills")),
				},
				Prefix: "⌕ ",
			}))
		}
		q := strings.ToLower(strings.TrimSpace(filter))
		var skillRows []element.Node
		for _, s := range sks {
			sk := s
			if q != "" && !strings.Contains(strings.ToLower(sk.GetName()+" "+sk.GetState()+" "+sk.GetProvenance()+" "+sk.GetDescription()), q) {
				continue
			}
			dot := t.FGDisabled
			switch sk.GetState() {
			case "active":
				dot = t.Success
			case "stale":
				dot = t.Warning
			}
			var act element.Node
			if sk.GetState() == "archived" {
				act = kit.SecondaryBtn("cur-restore-"+sk.GetName(), "Restore", style.Primary, func() {
					call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
						return svcs.Curator.Restore(ctx, &curatorv1.SkillRequest{Name: sk.GetName()})
					})
				})
			} else {
				act = kit.SecondaryBtn("cur-manage-"+sk.GetName(), "Manage", style.ToneAuto, func() {
					if p.OnManage != nil {
						p.OnManage(sk.GetName())
					}
				})
			}
			skillRows = append(skillRows, kit.DotListRow(t, dot, sk.GetName(), curatorSkillMeta(sk), sk.GetDescription(), act))
		}
		if len(sks) == 0 {
			out = append(out, kit.EmptyState(t, "No skills installed", "", nil))
		} else if len(skillRows) == 0 {
			out = append(out, kit.EmptyState(t, "No skills match \""+filter+"\"", "", nil))
		} else {
			out = append(out, kit.GroupCard(t, "", "", nil, skillRows...))
		}

		if lh := p.State.GetLockHold(); lh != nil {
			dot := t.Warning
			status := "Advisory only (OS lock not enforced)"
			if lh.GetEnforced() {
				dot = t.Success
				status = "OS-enforced lock protection"
			}
			var descParts []string
			if lh.GetText() != "" {
				descParts = append(descParts, lh.GetText())
			}
			if lh.GetWhy() != "" {
				descParts = append(descParts, lh.GetWhy())
			}
			if len(lh.GetLimits()) > 0 {
				descParts = append(descParts, strings.Join(lh.GetLimits(), "; "))
			}
			var right []element.Node
			if p.OnNavigate != nil {
				right = append(right, kit.SecondaryBtn("cur-lock-hold-settings", "Settings", style.ToneAuto, func() {
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "skills.lock_hold", Target: "skills.lock_hold"})
				}))
			}
			out = append(out, kit.GroupCard(t, "Skill lock enforcement", "", nil,
				kit.DotListRow(t, dot, status, "", strings.Join(descParts, " · "), right...),
			))
		}
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, out...)
})

type curatorManageDialogProps struct {
	Runtime    *rt.Runtime
	SkillName  string
	State      *curatorv1.StateResponse
	OnChanges  func(string)
	OnReload   func()
	OnClose    func()
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// curatorManageDialog renders the skill pin/lock/adopt/archive modal as a root overlay.
var curatorManageDialog = component.New(func(c *state.Ctx, p curatorManageDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	busy, setBusy := state.UseState(c, false)
	svcs := p.Runtime.Services()
	if svcs == nil || svcs.Curator == nil || p.SkillName == "" {
		return nil
	}
	var sk *curatorv1.Skill
	for _, s := range p.State.GetSkills() {
		if s.GetName() == p.SkillName && s.GetState() != "archived" {
			sk = s
			break
		}
	}
	if sk == nil {
		return nil
	}
	name := sk.GetName()
	call := func(fn func(context.Context) (*curatorv1.ChangeResponse, error)) {
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			resp, err := fn(bg)
			setBusy(false)
			if p.OnNotice != nil {
				if err != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				} else if resp.GetMessage() != "" {
					p.OnNotice(resp.GetMessage())
				}
			}
			if p.OnReload != nil {
				p.OnReload()
			}
		}()
	}
	toggle := func(id string, on bool, set func(bool)) element.Node {
		return component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: id, Disabled: busy},
				Value: state.Bind(on, set),
			},
		})
	}
	var body []element.Node
	if sk.GetEligible() {
		body = append(body, kit.SettingRow(t, "Pinned", "", "The curator leaves a pinned skill unchanged", toggle("cur-pin", sk.GetPinned(), func(on bool) {
			call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
				return svcs.Curator.Pin(ctx, &curatorv1.PinRequest{Name: name, Pinned: on})
			})
		}), false), kit.Hairline(t, 1))
	}
	lockDesc := "The agent cannot edit a locked skill."
	if lh := p.State.GetLockHold(); lh != nil {
		if lh.GetEnforced() {
			lockDesc += " Enforced by the OS."
		} else {
			lockDesc += " Advisory only (not OS-enforced)."
		}
		if lh.GetText() != "" {
			lockDesc += " " + lh.GetText()
		}
	}
	body = append(body, kit.SettingRow(t, "Locked", "", lockDesc, toggle("cur-lock", sk.GetLocked(), func(on bool) {
		call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
			return svcs.Curator.Lock(ctx, &curatorv1.LockRequest{Name: name, Locked: on})
		})
	}), false))
	if lh := p.State.GetLockHold(); lh != nil {
		if lh.GetWhy() != "" {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, lh.GetWhy()))
		}
		for _, lim := range lh.GetLimits() {
			body = append(body, component.Text("• "+lim, style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 2}, TextWrap: style.WrapWord}))
		}
		if p.OnNavigate != nil {
			body = append(body, component.Row(component.Props{FlexShrink: style.Off},
				kit.PlainBtn("cur-manage-lock-settings", "Lock hold settings", t.Primary, true, func() {
					p.OnClose()
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "skills.lock_hold", Target: "skills.lock_hold"})
				}),
			))
		}
	}
	if sk.GetEligible() && !sk.GetTended() {
		body = append(body, kit.Hairline(t, 1), kit.SettingRow(t, "Not managed by the curator", "", "Adopt the skill to let the curator maintain it",
			kit.SecondaryBtn("cur-adopt", "Adopt", style.Primary, func() {
				call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
					return svcs.Curator.Adopt(ctx, &curatorv1.SkillRequest{Name: name})
				})
			}), false))
	}
	if !sk.GetEligible() {
		body = append(body, component.Text("The curator does not manage "+sk.GetProvenance()+" skills.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	actions := []element.Node{
		kit.SecondaryBtn("cur-skill-changes", "Changes", style.ToneAuto, func() {
			p.OnClose()
			if p.OnChanges != nil {
				p.OnChanges(name)
			}
		}),
	}
	if sk.GetEligible() {
		actions = append(actions, kit.SecondaryBtn("cur-archive", "Archive", style.Warning, func() {
			p.OnClose()
			call(func(ctx context.Context) (*curatorv1.ChangeResponse, error) {
				return svcs.Curator.Archive(ctx, &curatorv1.SkillRequest{Name: name})
			})
		}))
	}
	actions = append(actions, kit.PrimaryBtn("cur-manage-done", "Done", style.Primary, p.OnClose))
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "cur-manage-dialog",
		Title:    name,
		Subtitle: curatorSkillMeta(sk),
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type curatorDiffDialogProps struct {
	Runtime   *rt.Runtime
	Snapshot  *curatorv1.Snapshot
	OnConfirm func(*capConfirmAction)
	OnReload  func()
	OnClose   func()
	OnNotice  func(string)
}

// curatorDiffDialog compares a snapshot against current skills as a root overlay.
var curatorDiffDialog = component.New(func(c *state.Ctx, p curatorDiffDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	resp, setResp := state.UseState[*curatorv1.SnapshotDiffResponse](c, nil)
	loadErr, setLoadErr := state.UseState(c, "")
	openFile, setOpenFile := state.UseState(c, "")
	snap := p.Snapshot
	svcs := p.Runtime.Services()

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Curator == nil || snap == nil {
			return nil
		}
		setResp(nil)
		setLoadErr("")
		setOpenFile("")
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			got, err := svcs.Curator.SnapshotDiff(bg, &curatorv1.SnapshotRequest{Id: snap.GetId()})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setLoadErr(rt.DescribeError(err).Message)
				return
			}
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(snap))

	if svcs == nil || svcs.Curator == nil || snap == nil {
		return nil
	}

	restoreSnapshot := func(folder string) {
		msg := "Replaces all current skills with the ones in this snapshot."
		title := "Restore all skills?"
		if folder != "" {
			msg = "Replaces the current " + folder + " with the copy in this snapshot."
			title = "Restore " + folder + "?"
		}
		if p.OnConfirm == nil {
			return
		}
		p.OnConfirm(&capConfirmAction{
			ID:      "cur-snap-restore-confirm",
			Title:   title,
			Message: msg,
			Label:   "Restore",
			Run: func() {
				p.OnClose()
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
					defer cancel()
					res, err := svcs.Curator.RestoreSnapshot(bg, &curatorv1.RestoreSnapshotRequest{Id: snap.GetId(), Folder: folder})
					if p.OnNotice != nil {
						if err != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						} else if res.GetMessage() != "" {
							p.OnNotice(res.GetMessage())
						}
					}
					if p.OnReload != nil {
						p.OnReload()
					}
				}()
			},
		})
	}

	sub := ""
	var body []element.Node
	switch {
	case loadErr != "":
		body = append(body, kit.StatusRow(t.Danger, t.FG, loadErr))
	case resp == nil:
		body = append(body, kit.LoadingRow(t, "Comparing snapshot..."))
	default:
		sub = "Compared with the current skills"
		if resp.GetAgainst() != "" {
			sub = "Compared with snapshot " + resp.GetAgainst()
		}
		if len(resp.GetChanges()) == 0 {
			body = append(body, component.Text("No differences", style.Style{FG: t.FGSecondary}))
		}
		for _, f := range resp.GetSkills() {
			folder := f
			body = append(body, kit.ListRow(t, folder, "skill", "",
				kit.SecondaryBtn("cur-snap-skill-"+folder, "Restore skill", style.Warning, func() { restoreSnapshot(folder) }),
			))
		}
		if len(resp.GetSkills()) > 0 {
			body = append(body, kit.Hairline(t, 1))
		}
		for i, ch := range resp.GetChanges() {
			change := ch
			dot := t.Warning
			switch change.GetKind() {
			case "added":
				dot = t.Success
			case "removed":
				dot = t.Danger
			}
			isOpen := openFile == change.GetPath()
			var right []element.Node
			if change.GetDiff() != "" {
				lbl := "Show diff"
				if isOpen {
					lbl = "Hide diff"
				}
				right = append(right, kit.PlainBtn(fmt.Sprintf("cur-diff-file-%d", i), lbl, t.Primary, true, func() {
					if isOpen {
						setOpenFile("")
					} else {
						setOpenFile(change.GetPath())
					}
				}))
			}
			body = append(body, kit.DotListRow(t, dot, change.GetPath(), change.GetKind(), "", right...))
			if isOpen {
				body = append(body, component.DiffView(component.DiffViewProps{
					Props:    component.Props{ID: "cur-diff-view", Width: style.Full, MaxHeight: style.Cells(16), FlexShrink: style.Off},
					FileName: change.GetPath(),
					Patch:    change.GetDiff(),
					WordDiff: true,
				}))
			}
		}
	}
	title := snap.GetReason()
	if title == "" {
		title = snap.GetId()
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "cur-diff-dialog",
		Title:    title,
		Subtitle: sub,
		MaxWidth: 100,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("cur-diff-restore", "Restore all", style.Warning, func() { restoreSnapshot("") }),
			kit.PrimaryBtn("cur-diff-done", "Done", style.Primary, p.OnClose),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

func curatorSkillMeta(sk *curatorv1.Skill) string {
	parts := []string{sk.GetState()}
	if sk.GetProvenance() != "" {
		parts = append(parts, sk.GetProvenance())
	}
	if n := sk.GetUses(); n > 0 {
		parts = append(parts, kit.Plural64(n, "use", "uses"))
	}
	if v := sk.GetViews(); v > 0 {
		parts = append(parts, kit.Plural64(v, "view", "views"))
	}
	if pt := sk.GetPatches(); pt > 0 {
		parts = append(parts, kit.Plural64(pt, "patch", "patches"))
	}
	if ago := curatorAgo(sk.GetLastActive()); ago != "" {
		parts = append(parts, "active "+ago)
	}
	if sk.GetPinned() {
		parts = append(parts, "pinned")
	}
	if sk.GetLocked() {
		parts = append(parts, "locked")
	}
	if sk.GetNeeded() {
		parts = append(parts, "in use")
	}
	return strings.Join(parts, " · ")
}
