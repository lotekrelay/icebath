package views

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// extDialog names the open dialog of the Extensions section and the extension it is for.
type extDialog struct {
	Kind string
	Name string
}

// renderExtensionActions returns the section head buttons that open the catalog, packs, and project dialogs.
func renderExtensionActions(p CapabilitiesViewProps, open func(kind, name string), onRefresh func()) []element.Node {
	svcs := p.Runtime.Services()
	if svcs == nil || svcs.Extensions == nil {
		return nil
	}
	notice := func(msg string) {
		if p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	checkUpdates := func() {
		notice("Checking for extension updates...")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			resp, err := svcs.Extensions.CheckUpdates(bg, &extensionsv1.CheckUpdatesRequest{})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			var names []string
			for _, up := range resp.GetUpdates() {
				names = append(names, up.GetName())
			}
			msg := "No extension updates found"
			if len(names) > 0 {
				msg = "Updates available: " + strings.Join(names, ", ")
			}
			if resp.GetError() != "" {
				msg += " · " + resp.GetError()
			}
			notice(msg)
		}()
	}
	opts := []kit.SplitOption{
		{ID: "source", Label: "Install from URL or folder", Run: func() { open("source", "") }},
		{ID: "validate", Label: "Validate extension or pack", Run: func() { open("validate", "") }},
		{ID: "updates", Label: "Check for updates", Run: checkUpdates},
	}
	packs := func() { open("packs", "") }
	projects := func() { open("projects", "") }
	wide := p.Viewport.W >= kit.WideFrom
	if !wide {
		opts = append(opts,
			kit.SplitOption{ID: "packs", Label: "Packs", DividerBefore: true, Run: packs},
			kit.SplitOption{ID: "projects", Label: "Project extensions", Run: projects},
		)
		if p.OnNavigate != nil {
			opts = append(opts, kit.SplitOption{
				ID:            "settings",
				Label:         "Settings",
				DividerBefore: true,
				Run: func() {
					p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "extensions", Target: "extensions"})
				},
			})
		}
		if onRefresh != nil {
			opts = append(opts, kit.SplitOption{
				ID:            "refresh",
				Label:         "Refresh",
				DividerBefore: p.OnNavigate == nil,
				Run:           onRefresh,
			})
		}
	}
	acts := []element.Node{kit.SplitButton(kit.SplitButtonProps{
		ID:        "ext-catalog",
		Label:     "Catalog",
		Tone:      style.Primary,
		OnDefault: func() { open("catalog", "") },
		Options:   opts,
	})}
	if wide {
		acts = append(acts,
			kit.SecondaryBtn("ext-packs", "Packs", style.ToneAuto, packs),
			kit.SecondaryBtn("ext-projects", "Projects", style.ToneAuto, projects),
		)
	}
	return acts
}

// renderExtensionDialog returns the open dialog of the Extensions section, or nil.
func renderExtensionDialog(p CapabilitiesViewProps, data capData, open func(kind, name string), onRemove func(*extensionsv1.Extension)) element.Node {
	closeDialog := func() { open("", "") }
	switch dlg := data.ExtDialog; dlg.Kind {
	case "catalog", "source", "update":
		return extensionInstallDialog(extensionInstallProps{
			Runtime:  p.Runtime,
			Viewport: p.Viewport,
			Mode:     dlg.Kind,
			Name:     dlg.Name,
			OnClose:  closeDialog,
		})
	case "packs":
		return extensionPacksDialog(extensionPacksProps{Runtime: p.Runtime, OnClose: closeDialog})
	case "projects":
		return extensionProjectsDialog(extensionProjectsProps{Runtime: p.Runtime, OnNavigate: p.OnNavigate, OnClose: closeDialog})
	case "validate":
		return extensionValidateDialog(extensionValidateProps{Runtime: p.Runtime, OnClose: closeDialog})
	case "details":
		for _, ext := range data.Extensions {
			if ext.GetName() == dlg.Name {
				return extensionDetailsDialog(extensionDetailsProps{
					Runtime:    p.Runtime,
					Ext:        ext,
					RefreshRev: p.RefreshRev,
					OnSignIn:   p.OnSignIn,
					OnNavigate: p.OnNavigate,
					OnRemove:   onRemove,
					OnUpdate:   func() { open("update", dlg.Name) },
					OnClose:    closeDialog,
				})
			}
		}
	}
	return nil
}

// capExtStandingLabel returns a plain-English status label for ext.
func capExtStandingLabel(ext *extensionsv1.Extension) string {
	lbl := strings.TrimSpace(ext.GetStandingLabel())
	if ext.GetStanding() == extensionsv1.Standing_STANDING_NEEDS_VALUES || strings.EqualFold(lbl, "needs values") {
		return "Needs configuration"
	}
	return lbl
}

// extStandingMeta returns the version of ext with its standing and any available update.
func extStandingMeta(ext *extensionsv1.Extension) string {
	var parts []string
	if ext.GetVersion() != "" {
		parts = append(parts, ext.GetVersion())
	}
	switch ext.GetStanding() {
	case extensionsv1.Standing_STANDING_NEEDS_VALUES:
		parts = append(parts, "needs setup")
	case extensionsv1.Standing_STANDING_BROKEN, extensionsv1.Standing_STANDING_FAILED, extensionsv1.Standing_STANDING_SAFE_MODE:
		parts = append(parts, strings.ToLower(ext.GetStandingLabel()))
	}
	if ext.GetUpdate() != nil {
		parts = append(parts, "update available")
	}
	return strings.Join(parts, " · ")
}

// extFact renders one label and value line, or nil when the value is empty.
func extFact(t style.Theme, label, value string) element.Node {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Start, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, Width: style.Cells(14), TextWrap: style.WrapWord, FlexShrink: style.Off}),
		component.Text(value, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
	)
}

// extGroup renders a bold heading over tightly stacked lines, or nil when there are none.
func extGroup(t style.Theme, title string, lines ...element.Node) element.Node {
	var valid []element.Node
	if title != "" {
		valid = append(valid, component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold}))
	}
	head := len(valid)
	for _, ln := range lines {
		if ln != nil {
			valid = append(valid, ln)
		}
	}
	if len(valid) == head {
		return nil
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, valid...)
}

// extBullets renders each non-empty line as a bullet.
func extBullets(t style.Theme, lines []string) []element.Node {
	var out []element.Node
	for _, ln := range lines {
		if ln = strings.TrimSpace(ln); ln != "" {
			out = append(out, kit.StatusRow(t.FGDisabled, t.FG, ln))
		}
	}
	return out
}

// extMessage renders a tinted message panel, or nil when msg is empty.
func extMessage(t style.Theme, tone style.Tone, msg string) element.Node {
	if strings.TrimSpace(msg) == "" {
		return nil
	}
	fg := t.Danger
	switch tone {
	case style.Warning:
		fg = t.Warning
	case style.Success:
		fg = t.Success
	}
	return kit.TintPanel(t, tone, 2, 0, component.Text(msg, style.Style{FG: fg, TextWrap: style.WrapWord}))
}

// extInput renders a labeled text field for the extension dialogs.
func extInput(t style.Theme, id, label, placeholder string, value string, set func(string), focus, secret bool, submit func()) element.Node {
	in := component.InputProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{ID: id, Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: focus},
				Value: state.Bind(value, set),
			},
			Placeholder: placeholder,
			OnSubmit: func(string) {
				if submit != nil {
					submit()
				}
			},
		},
	}
	if secret {
		in.Mask = '•'
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		component.Input(in),
	)
}

// extSwitchRow renders a label with a trailing switch.
func extSwitchRow(t style.Theme, id, label string, on bool, set func(bool)) element.Node {
	return component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
		component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: id},
				Value: state.Bind(on, set),
			},
		}),
	)
}

// extRows stacks rows with hairlines between them.
func extRows(t style.Theme, rows []element.Node) element.Node {
	if len(rows) == 0 {
		return nil
	}
	var out []element.Node
	for i, row := range rows {
		if i > 0 {
			out = append(out, kit.Hairline(t, 1))
		}
		out = append(out, row)
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, out...)
}

// extRowGroup renders a bold heading over a list of rows, or nil when there are none.
func extRowGroup(t style.Theme, title string, rows []element.Node) element.Node {
	if len(rows) == 0 {
		return nil
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off},
		component.Text(title, style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
		extRows(t, rows),
	)
}

func extTime(ts *timestamppb.Timestamp) string {
	if ts == nil {
		return ""
	}
	return ts.AsTime().Local().Format("Jan 2 15:04")
}

// extCommit shortens a commit hash or folder digest.
func extCommit(ref string) string {
	if len(ref) >= 32 {
		return ref[:8]
	}
	return ref
}

type extDetailsState struct {
	Rev     uint64
	Busy    string
	Err     string
	Said    string
	Changed string
	Tasks   []*extensionsv1.IdleTaskState
	SignIns []*signinv1.SignIn
}

type extensionDetailsProps struct {
	Runtime    *rt.Runtime
	Ext        *extensionsv1.Extension
	RefreshRev int
	OnSignIn   func(engines.SignInRequest)
	OnNavigate func(nav.Route)
	OnRemove   func(*extensionsv1.Extension)
	OnUpdate   func()
	OnClose    func()
}

// extensionDetailsDialog shows one installed extension with its permissions, sign-ins, idle tasks, and maintenance actions.
var extensionDetailsDialog = component.New(func(c *state.Ctx, p extensionDetailsProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(extDetailsState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	missingVals, setMissingVals := state.UseState(c, map[string]string{})
	showMissingForm, setShowMissingForm := state.UseState(c, false)
	signOutConfirm, setSignOutConfirm := state.UseState[*signinv1.SignIn](c, nil)

	update := func(fn func(*extDetailsState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	svcs := p.Runtime.Services()
	ext := p.Ext
	name := ext.GetName()

	loadTasks := func() {
		if svcs == nil || svcs.Extensions == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Extensions.IdleTasks(bg, &extensionsv1.IdleTasksRequest{Extension: name})
			update(func(s *extDetailsState) {
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Tasks = resp.GetTasks()
			})
		}()
	}
	loadSignIns := func() {
		if svcs == nil || svcs.SignIn == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.SignIn.List(bg, &signinv1.ListRequest{Subject: &signinv1.Subject{Kind: icebath.SignInExtension}})
			if err != nil {
				return
			}
			var mine []*signinv1.SignIn
			for _, si := range resp.GetSignIns() {
				sn := si.GetSubject().GetName()
				if sn == name || strings.HasPrefix(sn, name+":") {
					mine = append(mine, si)
				}
			}
			update(func(s *extDetailsState) { s.SignIns = mine })
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		loadTasks()
		loadSignIns()
		return nil
	}, state.On(name, ext.GetRunning(), p.RefreshRev))

	// run performs one action and shows either its error, a success line, or a warning.
	run := func(label string, fn func(context.Context) (said, changed string, err error)) {
		if svcs == nil || svcs.Extensions == nil || snap.Busy != "" {
			return
		}
		update(func(s *extDetailsState) { s.Busy, s.Err, s.Said, s.Changed = label, "", "", "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			said, changed, err := fn(bg)
			update(func(s *extDetailsState) {
				s.Busy = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Said, s.Changed = said, changed
			})
			loadTasks()
			loadSignIns()
		}()
	}

	saveMissing := func() {
		if svcs == nil || svcs.Config == nil || snap.Busy != "" {
			return
		}
		pairs := map[string]string{}
		for _, k := range ext.GetMissing() {
			if v := strings.TrimSpace(missingVals[k]); v != "" {
				pairs[k] = v
			}
		}
		if len(pairs) == 0 {
			update(func(s *extDetailsState) { s.Err = "Enter at least one value to save." })
			return
		}
		run("Saving values...", func(bg context.Context) (string, string, error) {
			for k, v := range pairs {
				if _, err := svcs.Config.Put(bg, &configv1.PutRequest{Key: k, Value: v}); err != nil {
					return "", "", err
				}
			}
			setMissingVals(map[string]string{})
			setShowMissingForm(false)
			return "Saved values to profile .env", "", nil
		})
	}

	var body []element.Node
	add := func(n element.Node) {
		if n != nil {
			body = append(body, n)
		}
	}
	add(kit.TextOrNil(ext.GetDescription(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	if snap.Err != ext.GetFailed() {
		add(extMessage(t, style.Danger, snap.Err))
	}
	add(extMessage(t, style.Success, snap.Said))
	add(extMessage(t, style.Warning, snap.Changed))
	add(extMessage(t, style.Danger, ext.GetProblem()))
	add(extMessage(t, style.Danger, ext.GetFailed()))
	if missing := ext.GetMissing(); len(missing) > 0 {
		if showMissingForm && svcs != nil && svcs.Config != nil {
			var fields []element.Node
			for i, m := range missing {
				varName := m
				fields = append(fields, extInput(t, "ext-missing-"+varName, varName, "Enter value", missingVals[varName], func(v string) {
					next := make(map[string]string, len(missingVals)+1)
					for k, old := range missingVals {
						next[k] = old
					}
					next[varName] = v
					setMissingVals(next)
				}, i == 0, true, saveMissing))
			}
			fields = append(fields, component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
				kit.PrimaryBtn("ext-missing-save", "Save values", style.Primary, saveMissing),
				kit.SecondaryBtn("ext-missing-cancel", "Cancel", style.ToneAuto, func() { setShowMissingForm(false) }),
			))
			add(extGroup(t, "Missing values", fields...))
		} else {
			missRow := []element.Node{
				component.Text("Missing: "+strings.Join(missing, ", "), style.Style{FG: t.Warning, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			}
			if svcs != nil && svcs.Config != nil {
				missRow = append(missRow, kit.PlainBtn("ext-missing-edit", "Set values", t.Primary, true, func() {
					setShowMissingForm(true)
				}))
			}
			add(kit.TintPanel(t, style.Warning, 2, 0,
				component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, FlexShrink: style.Off}, missRow...),
			))
		}
	}

	if len(snap.SignIns) > 0 {
		var siRows []element.Node
		for i, item := range snap.SignIns {
			si := item
			siTitle := si.GetTitle()
			if siTitle == "" {
				siTitle = si.GetSubject().GetName()
			}
			dot := t.FGDisabled
			meta := "signed out"
			switch si.GetState() {
			case signinv1.State_STATE_SIGNED_IN:
				dot = t.Success
				meta = "signed in"
				if si.GetIdentity() != "" {
					meta += " · " + si.GetIdentity()
				}
			case signinv1.State_STATE_REVOKED, signinv1.State_STATE_CHANGED:
				dot = t.Warning
				meta = "sign in again"
			}
			desc := si.GetDetail()
			if desc == "" {
				desc = si.GetAbout()
			}
			if si.GetUnready() != "" {
				dot = t.Warning
				desc = si.GetUnready()
			}
			var right []element.Node
			if p.OnSignIn != nil && si.GetUnready() == "" {
				btnLbl := "Sign in"
				tone := style.Primary
				if si.GetState() == signinv1.State_STATE_SIGNED_IN {
					btnLbl, tone = "Reconnect", style.ToneAuto
				}
				right = append(right, kit.SecondaryBtn(fmt.Sprintf("ext-signin-%d", i), btnLbl, tone, func() {
					p.OnSignIn(engines.SignInRequest{
						Kind:  icebath.SignInExtension,
						Name:  si.GetSubject().GetName(),
						Title: siTitle,
					})
				}))
			}
			if si.GetSignsOut() && svcs != nil && svcs.SignIn != nil {
				right = append(right, kit.SecondaryBtn(fmt.Sprintf("ext-signout-%d", i), "Sign out", style.Danger, func() {
					setSignOutConfirm(si)
				}))
			}
			siRows = append(siRows, kit.DotListRow(t, dot, siTitle, meta, desc, right...))
		}
		add(extRowGroup(t, "Sign-ins", siRows))
	}

	hasSection := false
	addSection := func(n element.Node) {
		if n == nil {
			return
		}
		if hasSection {
			add(kit.Hairline(t, 1))
		}
		hasSection = true
		add(n)
	}

	source := ext.GetSource()
	if ext.GetUrl() != "" {
		source = strings.TrimPrefix(source+" · "+ext.GetUrl(), " · ")
	}
	if ext.GetCommit() != "" {
		source += " @ " + extCommit(ext.GetCommit())
	}
	available := ""
	if up := ext.GetUpdate(); up != nil {
		available = extCommit(up.GetFrom()) + " → " + extCommit(up.GetTo())
	}
	addSection(extGroup(t, "",
		extFact(t, "Status", capExtStandingLabel(ext)),
		extFact(t, "Version", ext.GetVersion()),
		extFact(t, "Update", available),
		extFact(t, "Runtime", ext.GetRuntime()),
		extFact(t, "Author", ext.GetAuthor()),
		extFact(t, "License", ext.GetLicense()),
		extFact(t, "Source", source),
		extFact(t, "Homepage", ext.GetHomepage()),
		extFact(t, "Installed", extTime(ext.GetInstalled())),
		extFact(t, "Updated", extTime(ext.GetUpdated())),
		extFact(t, "Packs", strings.Join(ext.GetPacks(), ", ")),
		extFact(t, "Works with", strings.Join(ext.GetWorks(), ", ")),
		extFact(t, "Tags", strings.Join(ext.GetTags(), ", ")),
	))
	var adds []element.Node
	for _, ad := range ext.GetAdds() {
		names := ad.GetNames()
		if ad.GetSlash() {
			names = nil
			for _, n := range ad.GetNames() {
				names = append(names, "/"+strings.TrimPrefix(n, "/"))
			}
		}
		adds = append(adds, extFact(t, ad.GetNoun(), strings.Join(names, ", ")))
	}
	addSection(extGroup(t, "Provides", adds...))
	addSection(extGroup(t, "Permissions", extBullets(t, ext.GetGrants())...))

	var taskRows []element.Node
	for _, tk := range snap.Tasks {
		task := tk
		tname := task.GetTask()
		dot := t.Success
		var meta []string
		switch {
		case task.GetPaused():
			dot = t.FGDisabled
			meta = append(meta, "paused")
		case task.GetError() != "":
			dot = t.Danger
		case !task.GetRegistered():
			dot = t.FGDisabled
			meta = append(meta, "inactive")
		}
		meta = append(meta, kit.Plural(int(task.GetRuns()), "run", "runs"))
		if last := extTime(task.GetLast()); last != "" {
			meta = append(meta, "last "+last)
		}
		if next := extTime(task.GetNext()); next != "" && !task.GetPaused() && task.GetRegistered() {
			meta = append(meta, "next "+next)
		}
		desc := task.GetAbout()
		if task.GetSummary() != "" {
			desc = task.GetSummary()
		}
		if task.GetError() != "" {
			desc = task.GetError()
		}
		var taskRight []element.Node
		if task.GetRegistered() {
			lbl := "Pause"
			if task.GetPaused() {
				lbl = "Resume"
			}
			taskRight = append(taskRight, kit.SecondaryBtn("ext-idle-"+tname, lbl, style.ToneAuto, func() {
				run(lbl+" "+tname+"...", func(bg context.Context) (string, string, error) {
					_, err := svcs.Extensions.PauseIdleTask(bg, &extensionsv1.PauseIdleTaskRequest{Extension: name, Task: tname, Paused: !task.GetPaused()})
					return "", "", err
				})
			}))
		}
		taskRows = append(taskRows, kit.DotListRow(t, dot, tname, strings.Join(meta, " · "), desc, taskRight...))
	}
	addSection(extRowGroup(t, "Idle tasks", taskRows))

	var actions []element.Node
	if snap.Busy != "" {
		actions = append(actions, kit.LoadingRow(t, snap.Busy))
	} else {
		actions = append(actions, kit.SecondaryBtn("ext-details-close", "Close", style.ToneAuto, p.OnClose))
		if ext.GetOn() && ext.GetRuntime() != "" {
			actions = append(actions, kit.SecondaryBtn("ext-restart", "Restart", style.ToneAuto, func() {
				run("Restarting...", func(bg context.Context) (string, string, error) {
					_, err := svcs.Extensions.Restart(bg, &extensionsv1.RestartRequest{Name: name})
					return "Extension restarted", "", err
				})
			}))
		}
		actions = append(actions, kit.SecondaryBtn("ext-verify", "Verify files", style.ToneAuto, func() {
			run("Verifying...", func(bg context.Context) (string, string, error) {
				resp, err := svcs.Extensions.Verify(bg, &extensionsv1.VerifyRequest{Name: name})
				if err != nil {
					return "", "", err
				}
				if resp.GetOk() {
					return "Files match the installed version", "", nil
				}
				if resp.GetReason() != "" {
					return "", resp.GetReason(), nil
				}
				return "", "Files do not match the installed version", nil
			})
		}))
		if ext.GetSettings() != "" && p.OnNavigate != nil {
			actions = append(actions, kit.SecondaryBtn("ext-details-cfg", "Configure", style.ToneAuto, func() {
				p.OnClose()
				p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: ext.GetSettings(), Target: ext.GetSettings()})
			}))
		}
		if p.OnRemove != nil {
			actions = append(actions, kit.SecondaryBtn("ext-details-rm", "Remove", style.Danger, func() {
				p.OnClose()
				p.OnRemove(ext)
			}))
		}
		if ext.GetUpdate() != nil {
			actions = append(actions, kit.PrimaryBtn("ext-update", "Update", style.Primary, p.OnUpdate))
		} else if ext.GetSource() != "" {
			actions = append(actions, kit.SecondaryBtn("ext-update", "Update", style.ToneAuto, p.OnUpdate))
		}
	}

	title := ext.GetTitle()
	if title == "" {
		title = name
	}
	mainDlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "ext-details-dialog",
		Title:    title,
		MaxWidth: 84,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	var confirmNode element.Node
	if signOutConfirm != nil {
		si := signOutConfirm
		siTitle := si.GetTitle()
		if siTitle == "" {
			siTitle = si.GetSubject().GetName()
		}
		confirmNode = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "ext-signout-confirm",
			Title:        "Sign out of " + siTitle + "?",
			Message:      "Removes saved OAuth credentials for " + siTitle + " in this profile.",
			ConfirmLabel: "Sign out",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setSignOutConfirm(nil) },
			OnConfirm: func() {
				setSignOutConfirm(nil)
				run("Signing out...", func(bg context.Context) (string, string, error) {
					_, err := svcs.SignIn.SignOut(bg, &signinv1.SignOutRequest{Subject: si.GetSubject()})
					return "Signed out of " + siTitle, "", err
				})
			},
		})
	}
	return component.Box(component.Props{}, mainDlg, confirmNode)
})

type extensionValidateProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// extensionValidateDialog checks an extension folder or pack file on the server against the install rules.
var extensionValidateDialog = component.New(func(c *state.Ctx, p extensionValidateProps) element.Node {
	t := state.Use(c, app.Theme)
	path, setPath := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	report, setReport := state.UseState[*extensionsv1.ValidateResponse](c, nil)

	validate := func() {
		svcs := p.Runtime.Services()
		target := strings.TrimSpace(path)
		if target == "" || busy || svcs == nil || svcs.Extensions == nil {
			return
		}
		setBusy(true)
		setErrMsg("")
		setReport(nil)
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			resp, err := svcs.Extensions.Validate(bg, &extensionsv1.ValidateRequest{Path: target})
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			setReport(resp)
		}()
	}

	body := []element.Node{extInput(t, "ext-validate-path", "Extension folder or pack file on the server", "~/code/my-extension", path, setPath, true, false, validate)}
	if busy {
		body = append(body, kit.LoadingRow(t, "Validating..."))
	}
	if msg := extMessage(t, style.Danger, errMsg); msg != nil {
		body = append(body, msg)
	}
	if report != nil {
		kind := "Extension"
		if report.GetPack() {
			kind = "Pack"
		}
		name := report.GetTitle()
		if name == "" {
			name = report.GetName()
		}
		if name == "" {
			name = kind
		}
		verdict := extMessage(t, style.Success, name+" is valid")
		switch report.GetVerdict() {
		case extensionsv1.Verdict_VERDICT_WARNED:
			verdict = extMessage(t, style.Warning, name+" is valid, with warnings")
		case extensionsv1.Verdict_VERDICT_REFUSED:
			verdict = extMessage(t, style.Danger, name+" cannot be installed")
		}
		var findings []element.Node
		for _, f := range report.GetFindings() {
			dot := t.FGDisabled
			switch f.GetLevel() {
			case extensionsv1.FindingLevel_FINDING_LEVEL_WARNED:
				dot = t.Warning
			case extensionsv1.FindingLevel_FINDING_LEVEL_REFUSED:
				dot = t.Danger
			}
			where := f.GetFile()
			if f.GetLine() > 0 {
				where = fmt.Sprintf("%s:%d", where, f.GetLine())
			}
			if where != "" {
				where += "  "
			}
			findings = append(findings, kit.StatusRow(dot, t.FG, where+f.GetText()))
		}
		var provides []element.Node
		for _, reg := range report.GetRegistered() {
			provides = append(provides, extFact(t, reg.GetNoun(), strings.Join(reg.GetNames(), ", ")))
		}
		for _, n := range []element.Node{
			verdict,
			extGroup(t, "", extFact(t, "Type", kind), extFact(t, "Path", report.GetPath())),
			extGroup(t, "Findings", findings...),
			extGroup(t, "Provides", provides...),
			extGroup(t, "Permissions", extBullets(t, report.GetAllows())...),
		} {
			if n != nil {
				body = append(body, n)
			}
		}
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "ext-validate-dialog",
		Title:    "Validate extension or pack",
		MaxWidth: 76,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("ext-validate-close", "Close", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("ext-validate-run", "Validate", style.Primary, validate),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
