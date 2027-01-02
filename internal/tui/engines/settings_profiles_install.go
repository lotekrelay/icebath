package engines

import (
	"context"
	"crypto/rand"
	"os"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type profileInstallState struct {
	Rev    uint64
	Busy   string
	Err    string
	Plan   *profilev1.Plan
	Source string
	Name   string
	Upload string
}

// ProfileInstallDialogProps configures the distribution install dialog.
type ProfileInstallDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnReload func()
	OnNotice func(string)
}

// ProfileInstallDialog previews a profile distribution with Plan and installs it.
var ProfileInstallDialog = component.New(func(c *state.Ctx, p ProfileInstallDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(profileInstallState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	source, setSource := state.UseState(c, "")
	name, setName := state.UseState(c, "")
	confirm, setConfirm := state.UseState(c, false)

	update := func(fn func(*profileInstallState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	svcs := p.Runtime.Services()

	// Editing either input drops the plan, so Install always runs what was previewed.
	edit := func(set func(string)) func(string) {
		return func(v string) {
			set(v)
			update(func(s *profileInstallState) { s.Plan = nil; s.Err = "" })
		}
	}

	preview := func() {
		src, as := strings.TrimSpace(source), strings.TrimSpace(name)
		if src == "" || storeRef.Current.Get().Busy != "" || svcs == nil || svcs.Profiles == nil {
			return
		}
		update(func(s *profileInstallState) { *s = profileInstallState{Rev: s.Rev, Busy: "Reading distribution..."} })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Minute)
			defer cancel()
			upload := ""
			expanded := expandHomePath(src)
			if fi, err := os.Stat(expanded); err == nil {
				if !fi.IsDir() {
					// Upload local .tar.gz / .tgz archive files for both local and remote servers.
					f, openErr := os.Open(expanded)
					if openErr != nil {
						update(func(s *profileInstallState) { s.Busy = ""; s.Err = rt.DescribeError(openErr).Message })
						return
					}
					up, upErr := p.Runtime.Client().UploadProfile(bg, f, nil)
					_ = f.Close()
					if upErr != nil {
						update(func(s *profileInstallState) { s.Busy = ""; s.Err = rt.DescribeError(upErr).Message })
						return
					}
					src, upload = "", up.ID
				} else if !shell.Local {
					// A remote server cannot read a folder on this computer, so upload it as a distribution archive.
					var up icebath.UploadedArchive
					up, err = p.Runtime.Client().UploadDistribution(bg, expanded, nil)
					if err != nil {
						update(func(s *profileInstallState) { s.Busy = ""; s.Err = rt.DescribeError(err).Message })
						return
					}
					src, upload = "", up.ID
				}
			}
			resp, err := svcs.Profiles.Plan(bg, &profilev1.PlanRequest{Source: src, Upload: upload, Name: as})
			update(func(s *profileInstallState) {
				s.Busy = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Plan, s.Source, s.Name, s.Upload = resp.GetPlan(), src, as, upload
			})
		}()
	}

	install := func() {
		setConfirm(false)
		if snap.Plan == nil || storeRef.Current.Get().Busy != "" {
			return
		}
		req := &profilev1.InstallRequest{
			Source:    snap.Source,
			Upload:    snap.Upload,
			Name:      snap.Name,
			Force:     snap.Plan.GetExisting(),
			RequestId: rand.Text(),
		}
		update(func(s *profileInstallState) { s.Busy = "Installing..."; s.Err = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Minute)
			defer cancel()
			resp, err := svcs.Profiles.Install(bg, req)
			if err != nil {
				update(func(s *profileInstallState) { s.Busy = ""; s.Err = rt.DescribeError(err).Message })
				return
			}
			if p.OnNotice != nil {
				p.OnNotice("Installed " + resp.GetPlan().GetManifest().GetName())
			}
			if p.OnReload != nil {
				p.OnReload()
			}
			p.OnClose()
		}()
	}

	field := func(id, label, placeholder, val string, set func(string), focus bool) element.Node {
		return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(label, style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: id, Width: style.Full, Elevation: style.Flat, AutoFocus: focus},
						Value: state.Bind(val, edit(set)),
					},
					Placeholder: placeholder,
					OnSubmit:    func(string) { preview() },
				},
			}),
		)
	}
	body := []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Git URL, folder, or .tar.gz archive", style.Style{FG: t.FGSecondary}),
			kit.AutoTextArea(kit.AutoTextAreaProps{
				ID:            "prof-inst-source",
				Value:         state.Bind(source, edit(setSource)),
				Placeholder:   "e.g. github.com/user/repo or ~/profile.tar.gz",
				MinRows:       1,
				MaxRows:       3,
				SubmitOnEnter: true,
				AutoFocus:     true,
				InModal:       true,
				OnSubmit:      func(string) { preview() },
			}),
		),
		field("prof-inst-name", "Profile name (optional)", "Name from the distribution", name, setName, false),
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if snap.Busy != "" {
		body = append(body, kit.LoadingRow(t, snap.Busy))
	}
	if plan := snap.Plan; plan != nil {
		m := plan.GetManifest()
		body = append(body, kit.Hairline(t, 1), kit.ListRow(t, m.GetName(), m.GetVersion(), m.GetDescription()))
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			kit.TextOrNil("From "+plan.GetProvenance(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			kit.TextOrNil("To "+plan.GetTarget(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		))
		if plan.GetHasCron() {
			body = append(body, kit.StatusRow(t.Warning, t.FG, "Includes scheduled jobs"))
		}
		if plan.GetExisting() {
			msg := "This profile already exists and will be overwritten."
			if plan.GetDistribution() {
				msg = "This profile was previously installed from a distribution and will be updated."
			}
			if plan.GetPreservesConfig() {
				msg += " Its config.yaml is kept."
			}
			body = append(body, kit.StatusRow(t.Warning, t.FG, msg))
		}
		body = append(body, manifestEnvRows(t, m)...)
	}

	actions := []element.Node{kit.SecondaryBtn("prof-inst-cancel", "Cancel", style.ToneAuto, p.OnClose)}
	if snap.Plan == nil {
		actions = append(actions, kit.PrimaryBtn("prof-inst-preview", "Preview", style.Primary, preview))
	} else {
		actions = append(actions, kit.PrimaryBtn("prof-inst-run", "Install", style.Primary, func() {
			if snap.Plan.GetExisting() {
				setConfirm(true)
				return
			}
			install()
		}))
	}
	nodes := []element.Node{kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "prof-install-dialog",
		Title:    "Install profile distribution",
		MaxWidth: 78,
		OnClose:  p.OnClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))}
	if confirm && snap.Plan != nil {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "prof-inst-confirm",
			Title:        "Overwrite " + snap.Plan.GetManifest().GetName() + "?",
			Message:      "This replaces the distribution's files in " + snap.Plan.GetTarget() + ".",
			ConfirmLabel: "Overwrite",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm(false) },
			OnConfirm:    install,
		}))
	}
	return element.Fragment(nodes...)
})
