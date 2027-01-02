package views

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/lotekrelay/icebath-server/v2/pkg/fsx"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type extPacksState struct {
	Rev    uint64
	Busy   string
	Err    string
	Said   string
	Packs  *extensionsv1.PacksResponse
	Review *extensionsv1.PackReview
	Steps  []*extensionsv1.PackStep
	Left   []string
}

type extensionPacksProps struct {
	Runtime *rt.Runtime
	OnClose func()
}

// extensionPacksDialog lists installed packs, installs and removes them, and exports the profile's extensions as a pack.
var extensionPacksDialog = component.New(func(c *state.Ctx, p extensionPacksProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(extPacksState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	ctxRef := state.UseRef[context.Context](c, nil)
	snap := state.Use(c, storeRef.Current)

	home, _ := os.UserHomeDir()
	mode, setMode := state.UseState(c, "list")
	source, setSource := state.UseState(c, "")
	agreed, setAgreed := state.UseState(c, map[string]bool{})
	values, setValues := state.UseState(c, map[string]map[string]string{})
	confirm, setConfirm := state.UseState[*capConfirmAction](c, nil)
	exportName, setExportName := state.UseState(c, "my-icebath-pack")
	exportPath, setExportPath := state.UseState(c, filepath.Join(home, "my-icebath-pack.yaml"))
	exportOn, setExportOn := state.UseState(c, true)
	overwrite, setOverwrite := state.UseState(c, false)

	update := func(fn func(*extPacksState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	svcs := p.Runtime.Services()
	ready := svcs != nil && svcs.Extensions != nil

	load := func() {
		if !ready {
			update(func(s *extPacksState) { s.Err = "Disconnected from server" })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 12*time.Second)
			defer cancel()
			resp, err := svcs.Extensions.Packs(bg, &extensionsv1.PacksRequest{})
			update(func(s *extPacksState) {
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Packs = resp
			})
		}()
	}
	discard := func(token string) {
		if token == "" || !ready {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			_, _ = svcs.Extensions.CancelPack(bg, &extensionsv1.CancelPackRequest{Token: token})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		ctx, cancel := context.WithCancel(p.Runtime.Ctx())
		ctxRef.Current = ctx
		load()
		return func() {
			cancel()
			if cur := storeRef.Current.Get(); cur.Busy == "" {
				discard(cur.Review.GetToken())
			}
		}
	}, state.On(p.Runtime))

	backToList := func() {
		token := ""
		update(func(s *extPacksState) {
			token = s.Review.GetToken()
			s.Review, s.Steps, s.Left, s.Err, s.Said = nil, nil, nil, "", ""
		})
		discard(token)
		setMode("list")
		load()
	}
	openMode := func(m string) {
		update(func(s *extPacksState) { s.Err, s.Said, s.Left = "", "", nil })
		setMode(m)
	}

	showPack := func() {
		src := strings.TrimSpace(source)
		if src == "" || snap.Busy != "" || !ready {
			return
		}
		ctx := ctxRef.Current
		update(func(s *extPacksState) { s.Busy, s.Err = "Fetching and scanning...", "" })
		setAgreed(map[string]bool{})
		setValues(map[string]map[string]string{})
		go func() {
			bg, cancel := context.WithTimeout(ctx, 10*time.Minute)
			defer cancel()
			resp, err := svcs.Extensions.ShowPack(bg, &extensionsv1.ShowPackRequest{Source: src})
			if ctx.Err() != nil {
				discard(resp.GetToken())
				return
			}
			update(func(s *extPacksState) {
				s.Busy = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Review = resp
			})
		}()
	}

	// Parts the user switched on that the scan flagged as dangerous.
	var flagged, flaggedTitles []string
	for _, part := range snap.Review.GetParts() {
		if part.GetReview().GetDangerous() && agreed[part.GetName()] {
			flagged = append(flagged, part.GetName())
			flaggedTitles = append(flaggedTitles, part.GetTitle())
		}
	}
	installPack := func() {
		rev := snap.Review
		if rev == nil || snap.Busy != "" || !ready {
			return
		}
		req := &extensionsv1.InstallPackRequest{Token: rev.GetToken(), Anyway: flagged, Values: map[string]*extensionsv1.PackValues{}}
		for name, on := range agreed {
			if on {
				req.Agreed = append(req.Agreed, name)
			}
		}
		for name, given := range values {
			kept := map[string]string{}
			for k, v := range given {
				if v = strings.TrimSpace(v); v != "" {
					kept[k] = v
				}
			}
			if len(kept) > 0 {
				req.Values[name] = &extensionsv1.PackValues{Values: kept}
			}
		}
		update(func(s *extPacksState) { s.Busy, s.Err = "Installing pack...", "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Minute)
			defer cancel()
			resp, err := svcs.Extensions.InstallPack(bg, req)
			update(func(s *extPacksState) {
				// The server drops the review on every install attempt.
				s.Busy, s.Review = "", nil
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Steps = resp.GetSteps()
			})
			setValues(map[string]map[string]string{})
		}()
	}

	removePack := func(name string, take bool) {
		if !ready || snap.Busy != "" {
			return
		}
		update(func(s *extPacksState) { s.Busy, s.Err = "Removing pack...", "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			resp, err := svcs.Extensions.RemovePack(bg, &extensionsv1.RemovePackRequest{Name: name, Take: take})
			update(func(s *extPacksState) {
				s.Busy = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Steps = resp.GetSteps()
			})
			load()
		}()
	}

	exportPack := func() {
		path := fsx.ExpandHome(strings.TrimSpace(exportPath))
		if path == "" || snap.Busy != "" || !ready {
			return
		}
		name, on, ow := strings.TrimSpace(exportName), exportOn, overwrite
		update(func(s *extPacksState) { s.Busy, s.Err, s.Said, s.Left = "Exporting...", "", "", nil })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), time.Minute)
			defer cancel()
			resp, err := svcs.Extensions.ExportPack(bg, &extensionsv1.ExportPackRequest{Name: name, On: on})
			if err == nil {
				err = writePackFile(path, resp.GetText(), ow)
			}
			update(func(s *extPacksState) {
				s.Busy = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Said, s.Left = "Exported pack to "+path, resp.GetLeft()
			})
		}()
	}

	title, subtitle := "Extension packs", ""
	var body, actions []element.Node
	add := func(n element.Node) {
		if n != nil {
			body = append(body, n)
		}
	}
	add(extMessage(t, style.Danger, snap.Err))
	add(extMessage(t, style.Success, snap.Said))

	switch {
	case snap.Steps != nil:
		title = "Pack results"
		var rows []element.Node
		for _, st := range snap.Steps {
			dot := t.Success
			if !st.GetDone() {
				dot = t.Danger
			}
			rows = append(rows, kit.DotListRow(t, dot, st.GetPart(), "", st.GetSaid()))
		}
		add(extGroup(t, "", rows...))
		actions = append(actions, kit.PrimaryBtn("ext-pack-done", "Done", style.Primary, backToList))

	case snap.Review != nil:
		rev := snap.Review
		title = strings.TrimSpace("Install " + rev.GetName() + " " + rev.GetVersion())
		add(kit.TextOrNil(rev.GetDescription(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		add(extGroup(t, "", extFact(t, "Author", rev.GetAuthor()), extFact(t, "Source", rev.GetSource())))
		var parts []element.Node
		for _, pt := range rev.GetParts() {
			part := pt
			name := part.GetName()
			ptitle := part.GetTitle()
			if ptitle == "" {
				ptitle = part.GetShown()
			}
			meta := extCommit(part.GetRef())
			dot := t.Success
			var right []element.Node
			switch {
			case part.GetProblem() != "":
				dot = t.Danger
			case part.GetInstalled():
				meta += " · installed"
			case len(part.GetAsks()) > 0 || part.GetReview().GetDangerous():
				dot = t.Warning
				right = append(right, component.Switch(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: "ext-pack-agree-" + name, Tooltip: "Include in install"},
						Value: state.Bind(agreed[name], func(on bool) {
							next := map[string]bool{name: on}
							for k, v := range agreed {
								if k != name {
									next[k] = v
								}
							}
							setAgreed(next)
						}),
					},
				}))
			}
			lines := []element.Node{kit.DotListRow(t, dot, ptitle, meta, part.GetProblem(), right...)}
			if len(part.GetAsks()) > 0 {
				lines = append(lines, extGroup(t, "Needs approval", extBullets(t, part.GetAsks())...))
			}
			if part.GetReview() != nil {
				lines = append(lines, renderExtReview(t, part.GetReview())...)
				lines = append(lines, renderExtNeeds(t, "ext-pack-need-"+name+"-", part.GetReview().GetMissing(), values[name], func(v map[string]string) {
					next := map[string]map[string]string{name: v}
					for k, old := range values {
						if k != name {
							next[k] = old
						}
					}
					setValues(next)
				}))
			}
			parts = append(parts, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, lines...))
		}
		add(extRowGroup(t, "Extensions", parts))
		var settings []element.Node
		for _, st := range rev.GetSettings() {
			stitle := st.GetTitle()
			if stitle == "" {
				stitle = st.GetKey()
			}
			desc := strings.TrimSpace(st.GetFrom() + " → " + st.GetTo())
			if st.GetKept() {
				desc = "Keeps existing value: " + st.GetFrom()
			}
			if st.GetProblem() != "" {
				desc = st.GetProblem()
			}
			settings = append(settings, kit.ListRow(t, stitle, st.GetExtension(), desc))
		}
		add(extGroup(t, "Settings", settings...))
		var skills []element.Node
		for _, sk := range rev.GetSkills() {
			dot, sname := t.Success, sk.GetName()
			if sname == "" {
				sname = sk.GetId()
			}
			var meta []string
			for _, m := range []string{sk.GetSource(), sk.GetTrust()} {
				if m != "" {
					meta = append(meta, m)
				}
			}
			if sk.GetInstalled() {
				meta = append(meta, "installed")
			}
			if sk.GetProblem() != "" {
				dot = t.Danger
			}
			skills = append(skills, kit.DotListRow(t, dot, sname, strings.Join(meta, " · "), sk.GetProblem()))
		}
		add(extGroup(t, "Skills", skills...))
		if snap.Busy == "" {
			actions = append(actions,
				kit.SecondaryBtn("ext-pack-back", "Cancel", style.ToneAuto, backToList),
				kit.PrimaryBtn("ext-pack-install", "Install pack", style.Primary, func() {
					if len(flagged) == 0 {
						installPack()
						return
					}
					setConfirm(&capConfirmAction{
						ID:      "ext-pack-anyway-confirm",
						Title:   "Install flagged extensions?",
						Message: "The security scan flagged dangerous content in " + strings.Join(flaggedTitles, ", ") + ".",
						Label:   "Install anyway",
						Run:     installPack,
					})
				}),
			)
		}

	case mode == "install":
		title = "Install pack"
		add(extInput(t, "ext-pack-source", "HTTPS URL or pack file on the server", "~/packs/team.yaml", source, setSource, true, false, showPack))
		if snap.Busy == "" {
			actions = append(actions,
				kit.SecondaryBtn("ext-pack-back", "Back", style.ToneAuto, backToList),
				kit.PrimaryBtn("ext-pack-review", "Review pack", style.Primary, showPack),
			)
		}

	case mode == "export":
		title = "Export pack"
		subtitle = "Saves extensions, changed settings, and hub skills without keys"
		add(extInput(t, "ext-pack-name", "Pack name", "my-icebath-pack", exportName, setExportName, true, false, exportPack))
		add(extInput(t, "ext-pack-path", "Save to", filepath.Join(home, "my-icebath-pack.yaml"), exportPath, setExportPath, false, false, exportPack))
		add(extSwitchRow(t, "ext-pack-only-on", "Enabled extensions only", exportOn, setExportOn))
		add(extSwitchRow(t, "ext-pack-overwrite", "Overwrite existing file", overwrite, setOverwrite))
		add(extGroup(t, "Not included", extBullets(t, snap.Left)...))
		if snap.Busy == "" {
			actions = append(actions,
				kit.SecondaryBtn("ext-pack-back", "Back", style.ToneAuto, backToList),
				kit.PrimaryBtn("ext-pack-export", "Export", style.Primary, exportPack),
			)
		}

	default:
		if snap.Packs == nil {
			if snap.Err == "" {
				add(kit.LoadingRow(t, "Loading packs..."))
			}
		} else if len(snap.Packs.GetPacks()) == 0 {
			add(kit.EmptyState(t, "No packs installed", "A pack installs a set of extensions, settings, and skills together.", nil))
		}
		var rows []element.Node
		for _, pk := range snap.Packs.GetPacks() {
			pack := pk
			name := pack.GetName()
			var meta []string
			for _, m := range []string{pack.GetVersion(), pack.GetAuthor(), extTime(pack.GetInstalled())} {
				if m != "" {
					meta = append(meta, m)
				}
			}
			dot := t.Success
			var notes []element.Node
			if len(pack.GetGaps()) > 0 {
				dot = t.Warning
				for _, gap := range pack.GetGaps() {
					notes = append(notes, component.Text(gap, style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
				}
			}
			contents := append([]string(nil), pack.GetParts()...)
			contents = append(contents, pack.GetSkills()...)
			if n := len(pack.GetSeeded()); n > 0 {
				contents = append(contents, kit.Plural(n, "setting", "settings"))
			}
			only := append(append([]string(nil), pack.GetOnly()...), pack.GetOnlySkills()...)
			remove := func() {
				setConfirm(&capConfirmAction{
					ID:      "ext-pack-rm-confirm",
					Title:   "Remove pack " + name + "?",
					Message: "Removes the pack record. Installed extensions, skills, and settings remain.",
					Label:   "Remove",
					Run:     func() { removePack(name, false) },
				})
			}
			rmBtn := element.Node(kit.SecondaryBtn("ext-pack-rm-"+name, "Remove", style.Danger, remove))
			if len(only) > 0 {
				rmBtn = kit.SplitButton(kit.SplitButtonProps{
					ID:        "ext-pack-rm-" + name,
					Label:     "Remove",
					Tone:      style.Danger,
					OnDefault: remove,
					Options: []kit.SplitOption{{ID: "take", Label: "Remove with contents", Run: func() {
						setConfirm(&capConfirmAction{
							ID:      "ext-pack-take-confirm",
							Title:   "Remove pack " + name + " and its contents?",
							Message: "Uninstalls " + strings.Join(only, ", ") + ".",
							Label:   "Remove all",
							Run:     func() { removePack(name, true) },
						})
					}}},
				})
			}
			rows = append(rows, kit.AlignedDotListRow(t, dot, name, strings.Join(meta, " · "), strings.Join(contents, ", "), append([]element.Node{
				kit.TextOrNil(pack.GetSource(), style.Style{FG: t.FGDisabled, TextWrap: style.WrapWord}),
			}, notes...), 0, rmBtn))
		}
		add(extRows(t, rows))
		if snap.Busy == "" {
			actions = append(actions,
				kit.SecondaryBtn("ext-pack-close", "Close", style.ToneAuto, p.OnClose),
				kit.SecondaryBtn("ext-pack-export-open", "Export", style.ToneAuto, func() { openMode("export") }),
				kit.PrimaryBtn("ext-pack-install-open", "Install pack", style.Primary, func() { openMode("install") }),
			)
		}
	}
	if snap.Busy != "" {
		add(kit.LoadingRow(t, snap.Busy))
	}

	dlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "ext-packs-dialog",
		Title:    title,
		Subtitle: subtitle,
		MaxWidth: 84,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	var confirmNode element.Node
	if confirm != nil {
		cd := confirm
		confirmNode = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           cd.ID,
			Title:        cd.Title,
			Message:      cd.Message,
			ConfirmLabel: cd.Label,
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm(nil) },
			OnConfirm: func() {
				setConfirm(nil)
				cd.Run()
			},
		})
	}
	return component.Box(component.Props{}, dlg, confirmNode)
})

// writePackFile saves an exported pack on this computer, refusing to replace a file unless overwrite is set.
func writePackFile(path, text string, overwrite bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("%s already exists. Turn on Overwrite existing file to replace it.", path)
		}
		return err
	}
	if _, err := f.WriteString(text); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
