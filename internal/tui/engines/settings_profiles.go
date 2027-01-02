package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type profilesSnapshot struct {
	Rev      uint64
	Loaded   bool
	Busy     bool
	Err      string
	Profiles *profilev1.ListResponse
	Aliases  []*profilev1.ShellAlias
}

// ProfilesPanelProps configures the profile list in Settings or the header Profiles dialog.
type ProfilesPanelProps struct {
	Runtime   *rt.Runtime
	Profiles  *profilev1.ListResponse
	Compact   bool
	NewName   string
	OnNewName func(string)
	OnArchive func(action ArchiveAction, target string)
	OnReload  func()
	OnNotice  func(string)
}

// ProfilesPanel lists profiles with switch, export, create, install, and detail controls plus leftover cleanup rows.
var ProfilesPanel = component.New(func(c *state.Ctx, p ProfilesPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(profilesSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	localNewName, setLocalNewName := state.UseState(c, "")
	detail, setDetail := state.UseState(c, "")
	installOpen, setInstallOpen := state.UseState(c, false)
	importOpen, setImportOpen := state.UseState(c, false)
	importTarget, setImportTarget := state.UseState(c, "")

	// Advanced Create Profile options modal state
	createOpen, setCreateOpen := state.UseState(c, false)
	createClone, setCreateClone := state.UseState(c, false)
	createFrom, setCreateFrom := state.UseState(c, "")
	createAll, setCreateAll := state.UseState(c, false)
	createChannels, setCreateChannels := state.UseState(c, false)
	createNoCreds, setCreateNoCreds := state.UseState(c, false)
	createIsolated, setCreateIsolated := state.UseState(c, false)
	createNoSkills, setCreateNoSkills := state.UseState(c, false)
	createSync, setCreateSync := state.UseState(c, false)
	createDesc, setCreateDesc := state.UseState(c, "")
	createSoul, setCreateSoul := state.UseState(c, "")
	createProvider, setCreateProvider := state.UseState(c, "")
	createModel, setCreateModel := state.UseState(c, "")

	update := func(fn func(*profilesSnapshot)) {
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
	newName := p.NewName
	setNewName := p.OnNewName
	if setNewName == nil {
		newName = localNewName
		setNewName = setLocalNewName
	}

	loadProfiles := func() {
		if svcs == nil || svcs.Profiles == nil {
			update(func(s *profilesSnapshot) { s.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			var listResp *profilev1.ListResponse
			if p.Profiles == nil {
				listResp, _ = svcs.Profiles.List(bg, &profilev1.ListRequest{})
			}
			aliasResp, _ := svcs.Profiles.Aliases(bg, &profilev1.AliasesRequest{})
			update(func(s *profilesSnapshot) {
				s.Loaded = true
				if listResp != nil {
					s.Profiles = listResp
				}
				if aliasResp != nil {
					s.Aliases = aliasResp.GetAliases()
				}
			})
		}()
	}

	// Reload profiles (when self-hosted) and aliases whenever runtime, profile, or parent list changes.
	state.UseEffect(c, func() state.Cleanup {
		loadProfiles()
		return nil
	}, state.On(p.Runtime, shellSnap.Profile, p.Profiles))

	reloadAll := func() {
		if p.OnReload != nil {
			p.OnReload()
		}
		loadProfiles()
	}

	run := func(timeout time.Duration, fn func(context.Context) (string, error)) {
		if svcs == nil || svcs.Profiles == nil || storeRef.Current.Get().Busy {
			return
		}
		update(func(s *profilesSnapshot) { s.Busy = true })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), timeout)
			defer cancel()
			msg, err := fn(bg)
			update(func(s *profilesSnapshot) { s.Busy = false })
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			notice(msg)
			reloadAll()
		}()
	}

	submitCreate := func(req *profilev1.CreateRequest) {
		req.Name = strings.TrimSpace(req.Name)
		if req.Name == "" {
			return
		}
		req.RequestId = rand.Text()
		run(30*time.Second, func(bg context.Context) (string, error) {
			resp, err := svcs.Profiles.Create(bg, req)
			if err != nil {
				return "", err
			}
			setNewName("")
			setCreateOpen(false)
			return setCreateProfileSummary(req.Name, resp), nil
		})
	}

	profiles := p.Profiles
	if profiles == nil {
		profiles = snap.Profiles
	}

	hasModel := shellSnap.PrimaryModel != ""
	missingDesc := 0
	for _, pr := range profiles.GetProfiles() {
		if pr.GetModel() != "" {
			hasModel = true
		}
		if strings.TrimSpace(pr.GetDescription()) == "" && pr.GetUnusable() == "" {
			missingDesc++
		}
	}
	canAutoDescribe := hasModel && missingDesc > 0 && !snap.Busy
	descTip := "Use a model to summarize profiles missing a description"
	switch {
	case !hasModel:
		descTip = "Configure a model first to auto-describe profiles"
	case missingDesc == 0:
		descTip = "All profiles already have descriptions"
	}

	var headActs []element.Node
	if snap.Busy {
		headActs = append(headActs, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
	}
	headActs = append(headActs,
		kit.MarkTall(component.Button(component.ButtonProps{
			Props: component.Props{
				ID:         "prof-describe-all",
				Label:      "Auto-describe",
				Tooltip:    descTip,
				Material:   style.Tint,
				Tone:       style.ToneAuto,
				Disabled:   !canAutoDescribe,
				FlexShrink: style.Off,
				OnClick: func(*event.MouseEvent) {
					if !canAutoDescribe {
						return
					}
					update(func(s *profilesSnapshot) { s.Err = "" })
					run(3*time.Minute, func(bg context.Context) (string, error) {
						resp, err := svcs.Profiles.Describe(bg, &profilev1.DescribeRequest{Auto: true, All: true, RequestId: rand.Text()})
						if err != nil {
							return "", err
						}
						if len(resp.GetProfiles()) == 0 {
							return "All profiles already have descriptions", nil
						}
						done := 0
						var failNames []string
						firstReason := ""
						for _, d := range resp.GetProfiles() {
							if !d.GetOk() {
								failNames = append(failNames, d.GetName())
								if firstReason == "" {
									firstReason = strings.TrimSpace(d.GetReason())
								}
								continue
							}
							done++
						}
						if len(failNames) > 0 {
							var errSummary string
							if done > 0 {
								errSummary = fmt.Sprintf("Described %s; %d failed (%s)", kit.Plural(done, "profile", "profiles"), len(failNames), strings.Join(failNames, ", "))
							} else {
								errSummary = fmt.Sprintf("Could not describe %s", kit.Plural(len(failNames), "profile", "profiles"))
							}
							if firstReason != "" {
								errSummary += ": " + firstReason
							}
							update(func(s *profilesSnapshot) { s.Err = errSummary })
							return "", nil
						}
						return "Described " + kit.Plural(done, "profile", "profiles"), nil
					})
				},
			},
		})),
		kit.SecondaryBtn("prof-install-btn", "Install", style.ToneAuto, func() { setInstallOpen(true) }),
		kit.SecondaryBtn("prof-import-btn", "Import archive", style.ToneAuto, func() {
			setImportTarget("")
			setImportOpen(true)
		}),
	)
	var nodes []element.Node
	if !p.Compact {
		nodes = append(nodes, kit.SectionHead(t, "Profiles", "Isolated configurations and sessions", headActs...))
	} else if len(headActs) > 0 {
		nodes = append(nodes, component.Row(component.Props{Width: style.Full, JustifyContent: style.End, AlignItems: style.Center, Gap: 1, FlexWrap: style.On, FlexShrink: style.Off}, headActs...))
	}
	if !snap.Loaded && profiles == nil {
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, append(nodes, kit.LoadingRow(t, "Loading profiles..."))...)
	}
	if snap.Err != "" {
		nodes = append(nodes, kit.TintBar(t, style.Danger, 2,
			component.Text(snap.Err, style.Style{FG: t.Danger, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.SecondaryBtn("prof-err-dismiss", "Dismiss", style.ToneAuto, func() {
				update(func(s *profilesSnapshot) { s.Err = "" })
			}),
		))
	}

	var rows []element.Node
	for _, pr := range profiles.GetProfiles() {
		prof := pr
		isActive := prof.GetName() == profiles.GetActive()
		var metaParts []string
		if isActive {
			metaParts = append(metaParts, "Active")
		}
		if prof.GetName() == profiles.GetOpeningProfile() && len(profiles.GetProfiles()) > 1 {
			metaParts = append(metaParts, "Start profile")
		}
		if dn := prof.GetDisplayName(); dn != "" {
			metaParts = append(metaParts, dn)
		}
		if prof.GetModel() != "" {
			metaParts = append(metaParts, prof.GetModel())
		}
		if w := prof.GetWindows(); w > 0 {
			metaParts = append(metaParts, kit.Plural(int(w), "other client", "other clients"))
		}
		desc := prof.GetDescription()
		unusable := prof.GetUnusable()
		if unusable != "" {
			desc = unusable
		}
		var acts []element.Node
		if !isActive {
			acts = append(acts, setActionBtn("prof-use-"+prof.GetName(), "Switch", true, style.Primary, unusable != "", func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if err := p.Runtime.SwitchProfile(bg, prof.GetName()); err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					reloadAll()
				}()
			}))
		}
		if p.OnArchive != nil {
			acts = append(acts, kit.SecondaryBtn("prof-exp-"+prof.GetName(), "Export", style.ToneAuto, func() {
				p.OnArchive(ArchiveExportProfile, prof.GetName())
			}))
		}
		acts = append(acts, kit.SecondaryBtn("prof-detail-"+prof.GetName(), "Details", style.ToneAuto, func() { setDetail(prof.GetName()) }))
		rows = append(rows, kit.ListRow(t, prof.GetName(), strings.Join(metaParts, " · "), desc, acts...))
	}

	quickCreate := func() {
		submitCreate(&profilev1.CreateRequest{Name: newName})
	}
	rows = append(rows, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "prof-new-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
					Value: state.Bind(newName, setNewName),
				},
				Placeholder: "New profile name...",
				OnSubmit:    func(string) { quickCreate() },
			},
		}),
		kit.PrimaryBtn("prof-create-btn", "Create", style.Primary, quickCreate),
		kit.SecondaryBtn("prof-create-opts", "Options", style.ToneAuto, func() {
			setCreateClone(false)
			setCreateFrom(profiles.GetActive())
			setCreateAll(false)
			setCreateChannels(false)
			setCreateNoCreds(false)
			setCreateIsolated(false)
			setCreateNoSkills(false)
			setCreateSync(false)
			setCreateDesc("")
			setCreateSoul("")
			setCreateProvider("")
			setCreateModel("")
			setCreateOpen(true)
		}),
	))
	if card := kit.GroupCard(t, "", "", nil, rows...); card != nil {
		nodes = append(nodes, card)
	}

	var cleanupRows []element.Node
	for _, u := range profiles.GetUnfinished() {
		name := u.GetName()
		cleanupRows = append(cleanupRows, kit.DotListRow(t, t.Warning, name, "Deleted profile", strings.Join(u.GetUnsettled(), " "),
			kit.SecondaryBtn("prof-settle-"+name, "Retry", style.ToneAuto, func() {
				run(time.Minute, func(bg context.Context) (string, error) {
					resp, err := svcs.Profiles.Settle(bg, &profilev1.SettleRequest{Name: name, RequestId: rand.Text()})
					return settleSummary(name, resp), err
				})
			}),
		))
	}
	for _, a := range snap.Aliases {
		alias := a
		if !alias.GetOrphan() {
			continue
		}
		cleanupRows = append(cleanupRows, kit.DotListRow(t, t.Warning, alias.GetAlias(), "Shell alias", "Its profile "+alias.GetProfile()+" no longer exists.",
			kit.SecondaryBtn("prof-orphan-"+alias.GetAlias(), "Remove", style.Danger, func() {
				run(15*time.Second, func(bg context.Context) (string, error) {
					resp, err := svcs.Profiles.Alias(bg, &profilev1.AliasRequest{Name: alias.GetProfile(), Alias: alias.GetAlias(), Remove: true, RequestId: rand.Text()})
					return resp.GetNote(), err
				})
			}),
		))
	}
	if card := kit.GroupCard(t, "Unfinished cleanup", "", nil, cleanupRows...); card != nil {
		nodes = append(nodes, card)
	}

	if createOpen {
		var fromOpts []component.Choice[string]
		for _, pr := range profiles.GetProfiles() {
			fromOpts = append(fromOpts, component.Choice[string]{
				Item:  component.Item{Label: pr.GetName()},
				Value: pr.GetName(),
			})
		}
		toggleRow := func(id, title, desc string, val bool, set func(bool)) element.Node {
			return kit.SettingRow(t, title, "", desc,
				component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: id},
						Value: state.Bind(val, set),
					},
				}), false)
		}
		fieldCol := func(id, lbl, ph, val string, set func(string)) element.Node {
			return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text(lbl, style.Style{FG: t.FGSecondary}),
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: id, Width: style.Full, Elevation: style.Flat},
							Value: state.Bind(val, set),
						},
						Placeholder: ph,
					},
				}),
			)
		}
		areaCol := func(id, lbl, ph, val string, set func(string), minRows, maxRows int) element.Node {
			return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text(lbl, style.Style{FG: t.FGSecondary}),
				kit.AutoTextArea(kit.AutoTextAreaProps{
					ID:          id,
					Value:       state.Bind(val, set),
					Placeholder: ph,
					MinRows:     minRows,
					MaxRows:     maxRows,
					InModal:     true,
				}),
			)
		}
		runFullCreate := func() {
			submitCreate(&profilev1.CreateRequest{
				Name:          p.NewName,
				Clone:         createClone,
				From:          strings.TrimSpace(createFrom),
				All:           createClone && createAll,
				Channels:      createClone && createChannels,
				NoCredentials: createNoCreds,
				Isolated:      createIsolated,
				NoSkills:      createNoSkills,
				SyncImports:   createSync,
				Description:   strings.TrimSpace(createDesc),
				Soul:          strings.TrimSpace(createSoul),
				Provider:      strings.TrimSpace(createProvider),
				Model:         strings.TrimSpace(createModel),
			})
		}
		cBody := []element.Node{
			fieldCol("prof-create-name", "Profile name", "e.g. research", p.NewName, p.OnNewName),
			areaCol("prof-create-desc", "Description (optional)", "What this profile is used for", createDesc, setCreateDesc, 1, 4),
			component.Row(component.Props{Width: style.Full, Gap: 1},
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, fieldCol("prof-create-provider", "Provider (optional)", "e.g. anthropic", createProvider, setCreateProvider)),
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, fieldCol("prof-create-model", "Model (optional)", "e.g. claude-sonnet-4-5", createModel, setCreateModel)),
			),
			areaCol("prof-create-soul", "Persona / SOUL.md (optional)", "Initial persona instructions...", createSoul, setCreateSoul, 2, 6),
			kit.Hairline(t, 1),
			toggleRow("prof-create-clone", "Clone existing profile", "Copy settings from another profile", createClone, setCreateClone),
		}
		if createClone {
			cBody = append(cBody,
				kit.Hairline(t, 1),
				kit.SettingRow(t, "Clone from", "", "Source profile to copy settings from",
					component.Select(component.SelectProps[string]{
						Field: component.Field[string]{
							Props: component.Props{ID: "prof-create-from", Width: style.Cells(24), Elevation: style.Flat},
							Value: state.Bind(createFrom, setCreateFrom),
						},
						Choices: component.Choices[string]{Options: fromOpts},
					}), false),
				kit.Hairline(t, 1),
				toggleRow("prof-create-all", "Copy all files", "Copy all profile files except session history", createAll, setCreateAll),
				kit.Hairline(t, 1),
				toggleRow("prof-create-channels", "Copy chat apps", "Copy messaging channel configurations", createChannels, setCreateChannels),
			)
		}
		cBody = append(cBody,
			kit.Hairline(t, 1),
			toggleRow("prof-create-nocreds", "Skip credentials", "Do not copy API keys, sign-ins, or model settings", createNoCreds, setCreateNoCreds),
			kit.Hairline(t, 1),
			toggleRow("prof-create-isolated", "Isolated sign-ins", "Copy sign-ins into this profile instead of sharing default sign-ins", createIsolated, setCreateIsolated),
			kit.Hairline(t, 1),
			toggleRow("prof-create-noskills", "Skip bundled skills", "Do not install bundled skills into this profile", createNoSkills, setCreateNoSkills),
			kit.Hairline(t, 1),
			toggleRow("prof-create-sync", "Sync imports", "Keep imported agent configurations in sync with their sources", createSync, setCreateSync),
		)
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "prof-create-dialog",
			Title:    "Create profile",
			MaxWidth: 72,
			OnClose:  func() { setCreateOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("prof-create-cancel", "Cancel", style.ToneAuto, func() { setCreateOpen(false) }),
				setActionBtn("prof-create-submit", "Create profile", true, style.Primary, snap.Busy || strings.TrimSpace(p.NewName) == "", runFullCreate),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, cBody...)))
	}

	if importOpen {
		startImport := func() {
			tgt := strings.TrimSpace(importTarget)
			setImportOpen(false)
			p.OnArchive(ArchiveImportProfile, tgt)
		}
		nodes = append(nodes, kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "prof-import-name-dialog",
			Title:    "Import profile archive",
			Subtitle: "Choose an optional profile name before selecting the .tar.gz archive.",
			MaxWidth: 58,
			OnClose:  func() { setImportOpen(false) },
			Actions: []element.Node{
				kit.SecondaryBtn("prof-import-name-cancel", "Cancel", style.ToneAuto, func() { setImportOpen(false) }),
				kit.PrimaryBtn("prof-import-name-next", "Choose file", style.Primary, startImport),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Target profile name (optional)", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "prof-import-name", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
						Value: state.Bind(importTarget, setImportTarget),
					},
					Placeholder: "Leave blank to use archive name",
					OnSubmit:    func(string) { startImport() },
				},
			}),
		)))
	}

	// Dialogs are keyed so they keep their state when cards above them come and go.
	if detail != "" {
		nodes = append(nodes, ProfileDialog(ProfileDialogProps{
			Runtime:     p.Runtime,
			Name:        detail,
			DefaultName: profiles.GetDefaultProfile(),
			OnClose:     func() { setDetail("") },
			OnRenamed:   setDetail,
			OnReload:    reloadAll,
			OnNotice:    p.OnNotice,
		}).Key("prof-dialog"))
	}
	if installOpen {
		nodes = append(nodes, ProfileInstallDialog(ProfileInstallDialogProps{
			Runtime:  p.Runtime,
			OnClose:  func() { setInstallOpen(false) },
			OnReload: reloadAll,
			OnNotice: p.OnNotice,
		}).Key("prof-install"))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})

func setCreateProfileSummary(name string, resp *profilev1.CreateResponse) string {
	created := cmp.Or(resp.GetProfile().GetName(), name)
	msg := "Created profile " + created
	var details []string
	if src := resp.GetSource(); src != "" {
		details = append(details, "cloned from "+src)
	} else if launch := resp.GetLaunch(); launch != "" {
		details = append(details, "seeded from "+launch)
	}
	if resp.GetKeys() {
		details = append(details, "keys copied")
	}
	if len(resp.GetSeeded()) > 0 {
		details = append(details, "seeded: "+strings.Join(resp.GetSeeded(), ", "))
	}
	if len(resp.GetExtensions()) > 0 {
		details = append(details, kit.Plural(len(resp.GetExtensions()), "extension", "extensions"))
	}
	if len(details) > 0 {
		msg += " (" + strings.Join(details, "; ") + ")"
	}
	if notes := resp.GetNotes(); len(notes) > 0 {
		msg += ". " + strings.Join(notes, " ")
	}
	if warns := resp.GetWarnings(); len(warns) > 0 {
		msg += ". Warnings: " + strings.Join(warns, " ")
	}
	return msg
}

// settleSummary describes the result of a cleanup retry, listing the steps that failed again.
func settleSummary(name string, resp *profilev1.SettleResponse) string {
	switch {
	case len(resp.GetFailed()) > 0:
		return strings.Join(resp.GetFailed(), " ")
	case resp.GetNothing():
		return "No cleanup pending for " + name
	case len(resp.GetDone()) > 0:
		return "Cleanup finished for " + name + ": " + strings.Join(resp.GetDone(), ", ")
	default:
		return "Cleanup finished for " + name
	}
}
