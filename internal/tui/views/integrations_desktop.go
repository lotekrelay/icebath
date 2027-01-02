package views

import (
	"context"
	"crypto/rand"
	"image"
	"time"

	botdesktopv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/botdesktop/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pictures"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type desktopShotProps struct {
	Runtime  *rt.Runtime
	Viewport style.Size
	OnClose  func()
}

// desktopShotDialog captures the virtual desktop and shows it as a cell image.
var desktopShotDialog = component.New(func(c *state.Ctx, p desktopShotProps) element.Node {
	t := state.Use(c, app.Theme)
	img, setImg := state.UseState[image.Image](c, nil)
	path, setPath := state.UseState(c, "")
	errText, setErrText := state.UseState(c, "")
	busy, setBusy := state.UseState(c, true)
	seq, setSeq := state.UseState(c, 0)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Desktop == nil {
			setBusy(false)
			setErrText("Disconnected from server")
			return nil
		}
		setBusy(true)
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		go func() {
			defer cancel()
			shot, err := svcs.Desktop.Thumbnail(bg, &botdesktopv1.ThumbnailRequest{RequestId: rand.Text()})
			if bg.Err() == context.Canceled {
				return
			}
			setBusy(false)
			switch {
			case err != nil:
				setErrText(rt.DescribeError(err).Message)
				return
			case shot.GetSuppressed() == "human_has_control":
				setErrText("Screenshots are blocked while a user controls the desktop.")
				return
			case shot.GetSuppressed() != "":
				setErrText(shot.GetSuppressed())
				return
			case len(shot.GetData()) == 0:
				setErrText("The virtual desktop is not running.")
				return
			}
			got, err := pictures.Decode(shot.GetData(), 0, 0)
			if err != nil {
				setErrText(err.Error())
				return
			}
			setErrText("")
			setPath(shot.GetPath())
			setImg(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, seq))

	var body []element.Node
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Warning, 2, 0,
			component.Text(errText, style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
		))
	} else if img == nil {
		body = append(body, kit.LoadingRow(t, "Capturing screenshot..."))
	} else {
		body = append(body, imageCells(img, "Virtual desktop screenshot", p.Viewport, 102, 15))
	}
	lbl := "Refresh"
	if busy && img != nil {
		lbl = "Capturing..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "desk-shot-modal",
		Title:    "Screenshot",
		Subtitle: path,
		MaxWidth: 108,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("desk-shot-refresh", lbl, style.ToneAuto, func() {
				if !busy {
					setSeq(seq + 1)
				}
			}),
			kit.PrimaryBtn("desk-shot-done", "Done", style.Primary, p.OnClose),
		},
	}, body...)
})

type desktopPasswordProps struct {
	Runtime *rt.Runtime
	AskID   string
	Command string
	OnDone  func()
}

// desktopPasswordDialog answers the sudo password request of a running package install.
var desktopPasswordDialog = component.New(func(c *state.Ctx, p desktopPasswordProps) element.Node {
	t := state.Use(c, app.Theme)
	pass, setPass := state.UseState(c, "")
	errText, setErrText := state.UseState(c, "")
	cancelFailed, setCancelFailed := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)

	send := func(value string, isCancel bool) {
		svcs := p.Runtime.Services()
		if busy {
			return
		}
		if svcs == nil || svcs.Desktop == nil {
			if isCancel {
				p.OnDone()
			} else {
				setErrText("Disconnected from server")
			}
			return
		}
		setBusy(true)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			_, err := svcs.Desktop.Password(bg, &botdesktopv1.PasswordRequest{Id: p.AskID, Password: value, RequestId: rand.Text()})
			setBusy(false)
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				if isCancel {
					setCancelFailed(true)
				}
				return
			}
			setPass("")
			p.OnDone()
		}()
	}
	submit := func() {
		if pass != "" {
			send(pass, false)
		}
	}
	// An empty password cancels the install on the server; only dismiss locally if the cancel RPC itself failed.
	cancelInstall := func() {
		if cancelFailed {
			p.OnDone()
			return
		}
		send("", true)
	}

	var body []element.Node
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0},
		component.Text("Password", style.Style{FG: t.FGSecondary}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "desk-pass-input", Width: style.Full, Elevation: style.Flat, AutoFocus: true},
					Value: state.Bind(pass, setPass),
				},
				OnSubmit: func(string) { submit() },
			},
			Mask: '•',
		}),
	))
	if p.Command != "" {
		body = append(body, component.Text(p.Command, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	cancelLbl := "Cancel install"
	if cancelFailed {
		cancelLbl = "Dismiss"
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "desk-pass-modal",
		Title:    "sudo password",
		Subtitle: "Required to install virtual desktop packages",
		MaxWidth: 60,
		OnClose:  cancelInstall,
		Actions: []element.Node{
			kit.SecondaryBtn("desk-pass-cancel", cancelLbl, style.ToneAuto, cancelInstall),
			kit.PrimaryBtn("desk-pass-submit", "Continue", style.Primary, submit),
		},
	}, body...)
})
