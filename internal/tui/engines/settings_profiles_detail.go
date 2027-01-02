package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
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

type profileDetail struct {
	Rev     uint64
	Loaded  bool
	Busy    bool
	Err     string
	Said    string
	Profile *profilev1.Profile
	Persona *profilev1.PersonaResponse
	Aliases *profilev1.AliasesResponse
	Info    *profilev1.InfoResponse
}

// ProfileDialogProps configures the detail dialog of one profile.
type ProfileDialogProps struct {
	Runtime     *rt.Runtime
	Name        string
	DefaultName string
	OnClose     func()
	OnRenamed   func(name string)
	OnReload    func()
	OnNotice    func(string)
}

// ProfileDialog shows and edits one profile: name, startup, skills, description, persona, shell aliases, and distribution.
var ProfileDialog = component.New(func(c *state.Ctx, p ProfileDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(profileDetail{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)

	tab, setTab := state.UseState(c, "general")
	nameVal, setNameVal := state.UseState(c, "")
	descVal, setDescVal := state.UseState(c, "")
	personaVal, setPersonaVal := state.UseState(c, "")
	aliasVal, setAliasVal := state.UseState(c, "")
	replaceConfig, setReplaceConfig := state.UseState(c, false)
	confirm, setConfirm := state.UseState(c, "")
	windows, setWindows := state.UseState(c, int32(0))

	update := func(fn func(*profileDetail)) {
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

	// fill copies the loaded texts into the inputs; later reloads keep unsaved edits.
	load := func(bg context.Context, name string, fill bool) {
		shown, err := svcs.Profiles.Show(bg, &profilev1.ShowRequest{Name: name})
		if err != nil {
			update(func(s *profileDetail) { s.Loaded = true; s.Err = rt.DescribeError(err).Message })
			return
		}
		persona, perr := svcs.Profiles.Persona(bg, &profilev1.PersonaRequest{Name: name})
		aliases, aerr := svcs.Profiles.Aliases(bg, &profilev1.AliasesRequest{})
		info, ierr := svcs.Profiles.Info(bg, &profilev1.InfoRequest{Name: name})
		prof := shown.GetProfile()
		if fill {
			setNameVal(cmp.Or(prof.GetDisplayName(), prof.GetName()))
			setDescVal(prof.GetDescription())
			setPersonaVal(persona.GetText())
		}
		update(func(s *profileDetail) {
			s.Loaded = true
			s.Profile = prof
			s.Persona = persona
			s.Aliases = aliases
			s.Info = info
			if err := cmp.Or(perr, aerr, ierr); err != nil {
				s.Err = rt.DescribeError(err).Message
			}
		})
	}

	state.UseEffect(c, func() state.Cleanup {
		if svcs == nil || svcs.Profiles == nil {
			update(func(s *profileDetail) { s.Loaded = true; s.Err = "Disconnected from server" })
			return nil
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			load(bg, p.Name, true)
		}()
		return nil
	}, state.On(p.Runtime, p.Name))

	run := func(timeout time.Duration, fn func(context.Context) (string, error)) {
		if svcs == nil || svcs.Profiles == nil || storeRef.Current.Get().Busy {
			return
		}
		update(func(s *profileDetail) { s.Busy = true; s.Err = ""; s.Said = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), timeout)
			defer cancel()
			msg, err := fn(bg)
			update(func(s *profileDetail) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				} else {
					s.Said = msg
				}
			})
			if err == nil {
				load(bg, p.Name, false)
				if p.OnReload != nil {
					p.OnReload()
				}
			}
		}()
	}

	prof := snap.Profile
	isDefault := p.Name == p.DefaultName

	rename := func(others bool) {
		next := strings.TrimSpace(nameVal)
		if next == "" || svcs == nil || svcs.Profiles == nil || storeRef.Current.Get().Busy {
			return
		}
		active := p.Runtime.ShellStore.Get().Profile == p.Name
		setConfirm("")
		update(func(s *profileDetail) { s.Busy = true; s.Err = ""; s.Said = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
			defer cancel()
			resp, err := svcs.Profiles.Rename(bg, &profilev1.RenameRequest{Old: p.Name, New: next, Others: others, RequestId: rand.Text()})
			if err == nil && resp.GetWindows() > 0 && !others {
				update(func(s *profileDetail) { s.Busy = false })
				setWindows(resp.GetWindows())
				setConfirm("rename")
				return
			}
			// The server does not move the client that asked for the rename, so follow the new name here.
			if err == nil && active && !isDefault {
				err = p.Runtime.SwitchProfile(bg, resp.GetName())
			}
			update(func(s *profileDetail) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				} else if len(resp.GetFailed()) > 0 {
					s.Err = strings.Join(resp.GetFailed(), " ")
				} else {
					said := "Renamed to " + resp.GetName()
					if done := resp.GetDone(); len(done) > 0 {
						said += " (" + strings.Join(done, ", ") + ")"
					}
					s.Said = said
				}
			})
			if err != nil {
				return
			}
			if resp != nil && !isDefault {
				p.OnRenamed(resp.GetName())
			} else {
				load(bg, p.Name, false)
			}
			if p.OnReload != nil {
				p.OnReload()
			}
		}()
	}

	remove := func() {
		if svcs == nil || svcs.Profiles == nil || storeRef.Current.Get().Busy {
			return
		}
		others := windows > 0
		active := p.Runtime.ShellStore.Get().Profile == p.Name
		setConfirm("")
		update(func(s *profileDetail) { s.Busy = true; s.Err = ""; s.Said = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			resp, err := svcs.Profiles.Delete(bg, &profilev1.DeleteRequest{Name: p.Name, Others: others, RequestId: rand.Text()})
			update(func(s *profileDetail) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				} else {
					s.Err = resp.GetFailure()
				}
			})
			if err != nil {
				return
			}
			if resp.GetWindows() > 0 && !others {
				setWindows(resp.GetWindows())
				setConfirm("delete")
				return
			}
			if p.OnReload != nil {
				p.OnReload()
			}
			if resp.GetFailure() != "" {
				return
			}
			if active {
				if err := p.Runtime.SwitchProfile(bg, p.DefaultName); err != nil {
					notice(rt.DescribeError(err).Message)
				}
				if p.OnReload != nil {
					p.OnReload()
				}
			}
			if len(resp.GetFailed()) > 0 {
				notice(strings.Join(resp.GetFailed(), " "))
			} else if len(resp.GetDone()) > 0 {
				notice("Deleted " + p.Name + " (" + strings.Join(resp.GetDone(), ", ") + ")")
			} else {
				notice("Deleted " + p.Name)
			}
			p.OnClose()
		}()
	}

	saveDesc := func(req *profilev1.DescribeRequest, done string) {
		req.Name = p.Name
		req.RequestId = rand.Text()
		run(2*time.Minute, func(bg context.Context) (string, error) {
			resp, err := svcs.Profiles.Describe(bg, req)
			if err != nil {
				return "", err
			}
			for _, d := range resp.GetProfiles() {
				if !d.GetOk() {
					return "", errors.New(d.GetReason())
				}
				setDescVal(d.GetDescription())
			}
			return done, nil
		})
	}

	updateDist := func() {
		setConfirm("")
		run(5*time.Minute, func(bg context.Context) (string, error) {
			resp, err := svcs.Profiles.Update(bg, &profilev1.UpdateRequest{Name: p.Name, ForceConfig: replaceConfig, RequestId: rand.Text()})
			if err != nil {
				return "", err
			}
			return strings.TrimSpace("Updated to " + cmp.Or(resp.GetPlan().GetManifest().GetVersion(), "the latest version")), nil
		})
	}

	toggle := func(id string, on bool, fn func(bool)) element.Node {
		return component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: id, Disabled: snap.Busy},
				Value: state.Bind(on, fn),
			},
		})
	}
	facts := func(pairs ...string) element.Node {
		var lines []element.Node
		for i := 0; i+1 < len(pairs); i += 2 {
			if strings.TrimSpace(pairs[i+1]) == "" {
				continue
			}
			lines = append(lines, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Start, FlexShrink: style.Off},
				component.Text(pairs[i], style.Style{FG: t.FGSecondary, Width: style.Cells(14), TextWrap: style.WrapNone, FlexShrink: style.Off}),
				component.Text(pairs[i+1], style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			))
		}
		return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...)
	}
	textArea := func(id, placeholder, val string, set func(string), rows int) element.Node {
		editorBG := kit.CodeEditorBG(t)
		still := style.Style{BG: editorBG}
		when := style.When{style.Hovered: still, style.Focused: still, style.FocusVisible: still}
		return component.Box(component.Props{Width: style.Full, BG: editorBG, Padding: style.XY(1, 0), When: when},
			component.TextArea(component.TextAreaProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Width: style.Full, BG: editorBG, Border: style.Border{Frame: style.FrameNone}, When: when},
						Value: state.Bind(val, set),
					},
					Placeholder: placeholder,
				},
				Rows:           rows,
				MaxRows:        rows + 6,
				ExternalEditor: true,
			}))
	}
	btnRow := func(btns ...element.Node) element.Node {
		return component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, JustifyContent: style.End, FlexShrink: style.Off}, btns...)
	}

	tabs := []kit.SegmentOption{
		{Label: "General", Value: "general"},
		{Label: "Description", Value: "description"},
		{Label: "Persona", Value: "persona"},
		{Label: "Aliases", Value: "aliases"},
	}
	if snap.Info.GetFound() {
		tabs = append(tabs, kit.SegmentOption{Label: "Distribution", Value: "distribution"})
	}
	tabBar := kit.SegmentedBar("prof-tab", tabs, tab, func(next string) {
		setTab(next)
		update(func(s *profileDetail) { s.Err = ""; s.Said = "" })
	})
	var body []element.Node
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	} else if snap.Said != "" {
		body = append(body, kit.TintPanel(t, style.Neutral, 2, 0,
			component.Text(snap.Said, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
		))
	}

	var tabActions []element.Node
	switch {
	case !snap.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading profile..."))
	case prof == nil:
	case tab == "description":
		descHint := "Short summary shown in the profile list and switcher."
		if prof.GetDescriptionAuto() {
			descHint = "Auto-generated summary shown in the profile list and switcher."
		}
		body = append(body,
			component.Text(descHint, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			textArea("prof-desc-input", "Describe what this profile is used for", descVal, setDescVal, 4),
		)
		canGenerate := (shellSnap.PrimaryModel != "" || prof.GetModel() != "") && !snap.Busy
		genTip := "Summarize this profile's persona and settings with a model"
		if shellSnap.PrimaryModel == "" && prof.GetModel() == "" {
			genTip = "Configure a model first to generate a description"
		}
		if prof.GetDescription() != "" {
			tabActions = append(tabActions, kit.SecondaryBtn("prof-desc-clear", "Clear", style.ToneAuto, func() {
				saveDesc(&profilev1.DescribeRequest{Clear: true}, "Description cleared")
			}))
		}
		tabActions = append(tabActions,
			kit.MarkTall(component.Button(component.ButtonProps{
				Props: component.Props{
					ID:         "prof-desc-generate",
					Label:      "Generate",
					Tooltip:    genTip,
					Material:   style.Tint,
					Tone:       style.ToneAuto,
					Disabled:   !canGenerate,
					FlexShrink: style.Off,
					OnClick: func(*event.MouseEvent) {
						if !canGenerate {
							return
						}
						saveDesc(&profilev1.DescribeRequest{Auto: true, Overwrite: true}, "Description generated")
					},
				},
			})),
			kit.PrimaryBtn("prof-desc-save", "Save", style.Primary, func() {
				text := strings.TrimSpace(descVal)
				saveDesc(&profilev1.DescribeRequest{Text: text, Clear: text == ""}, "Description saved")
			}),
		)
	case tab == "persona":
		body = append(body,
			component.Text(snap.Persona.GetPath(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			textArea("prof-persona-input", "Persona instructions...", personaVal, setPersonaVal, 8),
		)
		tabActions = append(tabActions, kit.PrimaryBtn("prof-persona-save", "Save", style.Primary, func() {
			text := personaVal
			run(15*time.Second, func(bg context.Context) (string, error) {
				_, err := svcs.Profiles.Persona(bg, &profilev1.PersonaRequest{Name: p.Name, Text: &text})
				return "Persona saved", err
			})
		}))
	case tab == "aliases":
		setAlias := func(alias string, drop bool) {
			run(15*time.Second, func(bg context.Context) (string, error) {
				resp, err := svcs.Profiles.Alias(bg, &profilev1.AliasRequest{Name: p.Name, Alias: alias, Remove: drop, RequestId: rand.Text()})
				if err == nil && !drop {
					setAliasVal("")
				}
				return resp.GetNote(), err
			})
		}
		body = append(body, component.Text("Shell commands that start icebath with this profile", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		aliasCount := 0
		for _, a := range snap.Aliases.GetAliases() {
			alias := a
			if alias.GetProfile() != p.Name {
				continue
			}
			aliasCount++
			body = append(body, kit.ListRow(t, alias.GetAlias(), "", alias.GetPath(),
				kit.SecondaryBtn("prof-alias-rm-"+alias.GetAlias(), "Remove", style.Danger, func() { setAlias(alias.GetAlias(), true) }),
			))
		}
		if aliasCount == 0 {
			body = append(body, component.Text("No shell aliases configured for this profile yet.", style.Style{FG: t.FGSecondary}))
		}
		if snap.Aliases != nil && !snap.Aliases.GetOnPath() && snap.Said == "" {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, snap.Aliases.GetFolder()+" is not on PATH"))
		}
		body = append(body, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "prof-alias-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Elevation: style.Flat},
						Value: state.Bind(aliasVal, setAliasVal),
					},
					Placeholder: p.Name,
					OnSubmit:    func(v string) { setAlias(strings.TrimSpace(v), false) },
				},
			}),
			kit.PrimaryBtn("prof-alias-add", "Add alias", style.Primary, func() { setAlias(strings.TrimSpace(aliasVal), false) }),
		))
	case tab == "distribution":
		m := snap.Info.GetManifest()
		installed := m.GetInstalledAt()
		if at, err := time.Parse(time.RFC3339, installed); err == nil {
			installed = at.Local().Format("Jan 2 2006 15:04")
		}
		body = append(body, facts(
			"Name", m.GetName(),
			"Version", m.GetVersion(),
			"Description", m.GetDescription(),
			"Author", m.GetAuthor(),
			"License", m.GetLicense(),
			"Requires", m.GetRequires(),
			"Source", m.GetSource(),
			"Installed", installed,
			"Managed files", strings.Join(m.GetOwned(), ", "),
		))
		body = append(body, manifestEnvRows(t, m)...)
		body = append(body,
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Replace config.yaml", "", "Overwrite this profile's settings when updating", toggle("prof-dist-config", replaceConfig, setReplaceConfig), false),
			btnRow(kit.PrimaryBtn("prof-dist-update", "Update", style.Primary, func() {
				if replaceConfig {
					setConfirm("update")
					return
				}
				updateDist()
			})),
		)
	default:
		nameLabel := "Name"
		if isDefault {
			nameLabel = "Display name"
		}
		if why := prof.GetUnusable(); why != "" {
			body = append(body, kit.StatusRow(t.Danger, t.Danger, why))
		}
		if where := prof.GetElsewhere(); where != "" {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, where))
		}
		if shared := prof.GetShared(); len(shared) > 0 {
			body = append(body, kit.StatusRow(t.Warning, t.FGSecondary, "Uses the same bot as the default profile: "+strings.Join(shared, ", ")))
		}
		if un := prof.GetUnsettled(); len(un) > 0 {
			body = append(body, kit.DotListRow(t, t.Warning, "Unfinished cleanup", "", strings.Join(un, " "),
				kit.SecondaryBtn("prof-settle", "Retry", style.ToneAuto, func() {
					run(time.Minute, func(bg context.Context) (string, error) {
						resp, err := svcs.Profiles.Settle(bg, &profilev1.SettleRequest{Name: p.Name, RequestId: rand.Text()})
						return settleSummary(p.Name, resp), err
					})
				}),
			))
		}
		serving := ""
		if prof.GetServed() {
			serving = "Schedules and chat apps are running"
		}
		var startCtrl element.Node
		switch {
		case !prof.GetSticky():
			startCtrl = setActionBtn("prof-startup", "Set as default", false, style.ToneAuto, snap.Busy, func() {
				run(15*time.Second, func(bg context.Context) (string, error) {
					resp, err := svcs.Profiles.SetOpening(bg, &profilev1.SetOpeningRequest{Name: p.Name})
					return "Start profile: " + resp.GetProfile().GetName(), err
				})
			})
		case !isDefault:
			startCtrl = setActionBtn("prof-startup", "Use "+cmp.Or(p.DefaultName, "default"), false, style.ToneAuto, snap.Busy, func() {
				run(15*time.Second, func(bg context.Context) (string, error) {
					resp, err := svcs.Profiles.SetOpening(bg, &profilev1.SetOpeningRequest{Name: ""})
					return "Start profile: " + resp.GetProfile().GetName(), err
				})
			})
		default:
			startCtrl = component.Text("Default start profile", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone})
		}
		yesNo := func(b bool) string {
			if b {
				return "Present"
			}
			return "None"
		}
		openWindows := ""
		if prof.GetWindows() > 0 {
			openWindows = kit.Plural(int(prof.GetWindows()), "other client", "other clients")
		}
		body = append(body,
			component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text(nameLabel, style.Style{FG: t.FGSecondary}),
				component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "prof-name-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Elevation: style.Flat},
								Value: state.Bind(nameVal, setNameVal),
							},
							OnSubmit: func(string) { rename(false) },
						},
					}),
					kit.SecondaryBtn("prof-rename", "Rename", style.ToneAuto, func() { rename(false) }),
				),
			),
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Start profile", "", "Default profile used on server startup and API calls",
				startCtrl, false),
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Bundled skills", "", "Install all bundled skills, not only the essential ones",
				toggle("prof-bundled", prof.GetBundled(), func(on bool) {
					run(30*time.Second, func(bg context.Context) (string, error) {
						resp, err := svcs.Profiles.Bundled(bg, &profilev1.BundledRequest{Name: p.Name, On: on})
						return resp.GetNote(), err
					})
				}), false),
			kit.Hairline(t, 1),
			kit.SettingRow(t, "Sync imports", "", "Keep settings imported from other agents in sync",
				toggle("prof-sync", prof.GetSyncImports(), func(on bool) {
					run(30*time.Second, func(bg context.Context) (string, error) {
						resp, err := svcs.Profiles.SyncImports(bg, &profilev1.SyncImportsRequest{Name: p.Name, On: on})
						return resp.GetNote(), err
					})
				}), false),
			kit.Hairline(t, 1),
			facts(
				"Model", strings.Trim(prof.GetProvider()+" / "+prof.GetModel(), " /"),
				"Skills", fmt.Sprintf("%d", prof.GetSkills()),
				"Keys (.env)", yesNo(prof.GetHasEnv()),
				"Persona", yesNo(prof.GetHasSoul()),
				"Open clients", openWindows,
				"Folder", prof.GetPath(),
				"Bot", prof.GetBotTitle(),
				"Previous names", strings.Join(prof.GetPreviousNames(), ", "),
				"Status", serving,
			),
		)
	}

	var actions []element.Node
	if snap.Busy {
		actions = append(actions, component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}))
	}
	if prof != nil && !isDefault && tab == "general" {
		actions = append(actions, kit.SecondaryBtn("prof-delete", "Delete", style.Danger, func() {
			setWindows(prof.GetWindows())
			setConfirm("delete")
		}))
	}
	actions = append(actions, kit.SecondaryBtn("prof-dialog-done", "Close", style.ToneAuto, p.OnClose))
	actions = append(actions, tabActions...)

	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "prof-dialog",
		Title:     p.Name,
		SubHeader: tabBar,
		MaxWidth:  76,
		MinWidth:  60,
		OnClose:   p.OnClose,
		Actions:   actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))}

	inUse := ""
	if windows > 0 {
		inUse = fmt.Sprintf("Open in %s.", kit.Plural(int(windows), "other client", "other clients"))
	}
	switch confirm {
	case "delete":
		if inUse != "" {
			inUse += " They will switch to the " + p.DefaultName + " profile."
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "prof-delete-confirm",
			Title:        "Delete " + p.Name + "?",
			Message:      "This permanently deletes the profile folder with its settings, keys, and sessions.",
			Detail:       inUse,
			ConfirmLabel: "Delete",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm("") },
			OnConfirm:    remove,
		}))
	case "rename":
		renameMsg := "Rename profile " + p.Name + " to " + strings.TrimSpace(nameVal) + "?"
		if inUse != "" {
			renameMsg = inUse + " They will switch to the new name."
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "prof-rename-confirm",
			Title:        "Rename " + p.Name + "?",
			Message:      renameMsg,
			ConfirmLabel: "Rename",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirm("") },
			OnConfirm:    func() { rename(true) },
		}))
	case "update":
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "prof-update-confirm",
			Title:        "Update " + p.Name + "?",
			Message:      "This overwrites config.yaml in this profile with the version from the distribution.",
			ConfirmLabel: "Update",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm("") },
			OnConfirm:    updateDist,
		}))
	}
	return element.Fragment(nodes...)
})

// manifestEnvRows lists the environment variables a distribution needs.
func manifestEnvRows(t style.Theme, m *profilev1.Manifest) []element.Node {
	var rows []element.Node
	for _, env := range m.GetEnv() {
		dot, meta := t.FGDisabled, "Optional"
		if env.GetRequired() {
			dot, meta = t.Warning, "Required"
		}
		if env.GetSet() {
			dot, meta = t.Success, "Set"
		}
		if def := env.GetDefault(); def != "" {
			meta += " · default " + def
		}
		rows = append(rows, kit.DotListRow(t, dot, env.GetName(), meta, env.GetDescription()))
	}
	return rows
}
