package engines

import (
	"context"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	remotev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/remote/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type savedServerSnapshot struct {
	Rev      uint64
	Profiles []string
	Saved    *remotev1.GetResponse
	Busy     string
	Err      string
	Tested   *remotev1.CheckResponse
}

// SavedServerDialogProps configures the saved server dialog.
type SavedServerDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnNotice func(string)
}

// SavedServerDialog tests, saves, or removes the server a profile's clients use on the server's computer.
var SavedServerDialog = component.New(func(c *state.Ctx, p SavedServerDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(savedServerSnapshot{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	snap := state.Use(c, storeRef.Current)
	profile, setProfile := state.UseState(c, shell.Profile)
	addr, setAddr := state.UseState(c, "")
	pass, setPass := state.UseState(c, "")
	passReveal, setPassReveal := state.UseState(c, false)
	removing, setRemoving := state.UseState(c, false)

	update := func(fn func(*savedServerSnapshot)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Profiles == nil {
			return nil
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			resp, err := svcs.Profiles.List(bg, &profilev1.ListRequest{})
			if err != nil {
				return
			}
			var names []string
			for _, pr := range resp.GetProfiles() {
				names = append(names, pr.GetName())
			}
			update(func(s *savedServerSnapshot) { s.Profiles = names })
		}()
		return nil
	}, state.On(p.Runtime, shell.ServerAddress))

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		update(func(s *savedServerSnapshot) { s.Saved, s.Tested, s.Err = nil, nil, "" })
		f := cli.FollowSavedServer(p.Runtime.Ctx(), &remotev1.GetRequest{Profile: profile}, func(resp *remotev1.GetResponse) {
			update(func(s *savedServerSnapshot) { s.Saved = resp })
		}, icebath.FollowOptions{})
		return func() { f.Stop() }
	}, state.On(p.Runtime, shell.ServerAddress, profile))

	svcs := p.Runtime.Services()
	claimBusy := func(label string) bool {
		if svcs == nil || svcs.Remote == nil {
			return false
		}
		ok := false
		update(func(s *savedServerSnapshot) {
			if s.Busy == "" {
				ok = true
				s.Busy, s.Err, s.Tested = label, "", nil
			}
		})
		return ok
	}

	test := func() {
		if !claimBusy("Testing connection...") {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.Remote.Check(bg, &remotev1.CheckRequest{Profile: profile, Address: strings.TrimSpace(addr), Password: pass})
			update(func(s *savedServerSnapshot) {
				s.Busy = ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Tested = resp
			})
		}()
	}

	set := func(clear bool) {
		if svcs == nil || svcs.Remote == nil {
			return
		}
		if !clear && strings.TrimSpace(addr) == "" {
			update(func(s *savedServerSnapshot) { s.Err = "Enter a server address." })
			return
		}
		if !claimBusy("Saving...") {
			return
		}
		// Saving for the active local profile moves this client too, so it waits for running work like Connect does.
		moves := (shell.Local || shell.ServerAddress == "") && profile == shell.Profile
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			fail := func(msg string) { update(func(s *savedServerSnapshot) { s.Busy, s.Err = "", msg }) }
			if cli := p.Runtime.Client(); cli != nil && moves && !clear {
				target, err := icebath.Normalize(strings.TrimSpace(addr), pass)
				if err != nil {
					fail(rt.DescribeError(err).Message)
					return
				}
				blk, err := cli.SwitchBlock(bg, profile, target)
				if err != nil {
					fail(rt.DescribeError(err).Message)
					return
				}
				if msg := blk.Summary("switch servers"); msg != "" {
					fail(msg)
					return
				}
			}
			resp, err := svcs.Remote.Set(bg, &remotev1.SetRequest{Profile: profile, Address: strings.TrimSpace(addr), Password: pass, Clear: clear})
			if err != nil {
				fail(rt.DescribeError(err).Message)
				return
			}
			update(func(s *savedServerSnapshot) { s.Busy = "" })
			if p.OnNotice != nil {
				p.OnNotice(resp.GetNote())
			}
			if clear {
				setAddr("")
				setPass("")
			} else {
				p.OnClose()
			}
		}()
	}

	var body []element.Node
	if len(snap.Profiles) > 1 {
		choices := make([]component.Choice[string], 0, len(snap.Profiles))
		for _, name := range snap.Profiles {
			choices = append(choices, component.Choice[string]{Item: component.Item{Label: name}, Value: name})
		}
		body = append(body, kit.SettingRow(t, "Profile", "", "", kit.MarkTall(component.Select(component.SelectProps[string]{
			Field: component.Field[string]{
				Props: component.Props{ID: "saved-profile", Width: style.Cells(26), Elevation: style.Flat},
				Value: state.Bind(profile, setProfile),
			},
			Choices: component.Choices[string]{Options: choices},
		})), false))
	}

	saved := snap.Saved
	switch {
	case saved == nil:
		body = append(body, kit.LoadingRow(t, "Loading saved server..."))
	case saved.GetProblem() != "":
		body = append(body, kit.StatusRow(t.Danger, t.Danger, saved.GetProblem()))
	case saved.GetShown() == "":
		body = append(body, kit.StatusRow(t.FGDisabled, t.FGSecondary, "No saved server. Clients use this server."))
	default:
		line := saved.GetShown()
		if saved.GetHasPassword() {
			line += " · password saved"
		} else {
			line += " · no password"
		}
		body = append(body, kit.StatusRow(t.Success, t.FG, line))
		if saved.GetCleartext() {
			body = append(body, kit.StatusRow(t.Warning, t.Warning, "Not encrypted. Use https to protect the password."))
		}
	}

	passMask := '•'
	revealLbl := "Show"
	if passReveal {
		passMask = 0
		revealLbl = "Hide"
	}
	body = append(body,
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Address", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "saved-addr", Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
						Value: state.Bind(addr, setAddr),
					},
					Placeholder: "https://host:7433 or invite link",
					OnSubmit:    func(string) { set(false) },
				},
			}),
		),
		component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Password", style.Style{FG: t.FGSecondary}),
			component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "saved-pass", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat},
							Value: state.Bind(pass, setPass),
						},
						Placeholder: "Password",
						OnSubmit:    func(string) { set(false) },
					},
					Mask: passMask,
				}),
				kit.SecondaryBtn("saved-pass-reveal", revealLbl, style.ToneAuto, func() { setPassReveal(!passReveal) }),
			),
		),
	)
	if snap.Busy != "" {
		body = append(body, kit.LoadingRow(t, snap.Busy))
	}
	if snap.Err != "" {
		body = append(body, kit.StatusRow(t.Danger, t.Danger, snap.Err))
	}
	if snap.Tested != nil {
		tone := t.Danger
		if snap.Tested.GetAnswers() {
			tone = t.Success
		}
		body = append(body, kit.StatusRow(tone, tone, describeServerCheck(snap.Tested)))
	}

	var acts []element.Node
	if saved.GetShown() != "" || saved.GetProblem() != "" {
		acts = append(acts, kit.SecondaryBtn("saved-remove", "Remove", style.Danger, func() { setRemoving(true) }))
	}
	acts = append(acts,
		kit.SecondaryBtn("saved-test", "Test", style.ToneAuto, test),
		kit.PrimaryBtn("saved-save", "Save", style.Primary, func() { set(false) }),
	)
	nodes := []element.Node{
		kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "server-saved-dialog",
			Title:    "Saved server",
			Subtitle: "Default server for clients on this host",
			MaxWidth: 64,
			OnClose:  p.OnClose,
			Actions:  acts,
		}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...)),
	}
	if removing {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "saved-remove-confirm",
			Title:        "Remove saved server?",
			Message:      "This deletes the saved address and password for profile " + profile + ".",
			ConfirmLabel: "Remove",
			OnCancel:     func() { setRemoving(false) },
			OnConfirm: func() {
				setRemoving(false)
				set(true)
			},
		}))
	}
	return component.Col(component.Props{}, nodes...)
})
