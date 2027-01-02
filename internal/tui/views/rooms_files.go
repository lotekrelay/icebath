package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// expandRoomPath resolves a leading ~ to the home folder.
func expandRoomPath(p string) string {
	p = strings.TrimSpace(p)
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, p[1:])
}

type roomAttachProps struct {
	Runtime *rt.Runtime
	RoomID  string
	OnClose func()
}

// roomAttachDialog uploads a file from this computer for the next room message.
var roomAttachDialog = component.New(func(c *state.Ctx, p roomAttachProps) element.Node {
	t := state.Use(c, app.Theme)
	path, setPath := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	upload := func() {
		cli := p.Runtime.Client()
		target := expandRoomPath(path)
		if cli == nil || busy || target == "" {
			return
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
			defer cancel()
			if _, err := cli.UploadRoomFile(bg, "", p.RoomID, target); err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			p.OnClose()
		}()
	}

	body := []element.Node{
		component.Col(component.Props{Width: style.Full, Gap: 0},
			component.Text("File on this computer", style.Style{FG: t.FGSecondary}),
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "room-attach-path", Width: style.Full, Elevation: style.Flat, AutoFocus: true, Disabled: busy},
						Value: state.Bind(path, setPath),
					},
					Placeholder: "~/report.pdf",
					OnSubmit:    func(string) { upload() },
				},
			}),
		),
	}
	if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	lbl := "Attach"
	if busy {
		lbl = "Uploading..."
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "room-attach-dialog",
		Title:    "Attach file",
		Subtitle: "Sent with your next message",
		MaxWidth: 62,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("room-attach-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("room-attach-submit", lbl, style.Primary, upload),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// renderRoomUploads renders one line per file waiting for the next message.
func renderRoomUploads(t style.Theme, p RoomsViewProps, roomID string, uploads []*roomsv1.Upload) element.Node {
	if len(uploads) == 0 {
		return nil
	}
	var rows []element.Node
	for _, up := range uploads {
		id := up.GetUpload()
		meta := kit.FormatBytes(up.GetFile().GetSize())
		if exp := up.GetExpires(); exp != nil {
			meta += " · expires " + roomTime(exp)
		}
		rows = append(rows, component.Row(component.Props{Key: id, Width: style.Full, Gap: 2, AlignItems: style.Center, FlexShrink: style.Off},
			component.Text("Attached: "+up.GetFile().GetName(), style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			component.Text(meta, style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone, FlexShrink: style.Off}),
			kit.PlainBtn("room-upload-rm-"+id, "Remove", t.Danger, true, func() {
				svcs := p.Runtime.Services()
				if svcs == nil || svcs.Rooms == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					if _, err := svcs.Rooms.Withdraw(bg, &roomsv1.WithdrawRequest{Room: roomID, Upload: id}); err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
				}()
			}),
		))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...)
}

type roomPendingProps struct {
	Runtime  *rt.Runtime
	Room     *roomsv1.Room
	OnNotice func(string)
}

// roomPendingPanel renders replies and room steps that wait for a retry or a discard.
var roomPendingPanel = component.New(func(c *state.Ctx, p roomPendingProps) element.Node {
	t := state.Use(c, app.Theme)
	confirmDiscard, setConfirmDiscard := state.UseState[*roomsv1.Pending](c, nil)
	svcs := p.Runtime.Services()
	st := p.Room.GetStatus()
	if svcs == nil || svcs.Rooms == nil || len(st.GetPending()) == 0 {
		return nil
	}
	handle := func(id string) string {
		for _, m := range p.Room.GetMembers() {
			if m.GetId() == id {
				return "@" + m.GetHandle()
			}
		}
		return id
	}

	var nodes []element.Node
	for _, item := range st.GetPending() {
		pend := item
		title := "Room stalled"
		if pend.GetMember() != "" {
			title = handle(pend.GetMember()) + " reply " + pend.GetStatus()
			if pend.GetStatus() == "indeterminate" {
				title = handle(pend.GetMember()) + " reply status unknown"
			}
		}
		reason := cmp.Or(pend.GetReasonWords(), pend.GetReason())
		if pend.GetMember() == "" && st.GetError() != "" {
			reason = strings.TrimSpace(reason + " " + st.GetError())
		}
		var acts []element.Node
		if pend.GetRetry() {
			acts = append(acts, kit.PrimaryBtn("room-retry-"+pend.GetTask(), "Retry", style.Primary, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					_, err := svcs.Rooms.Retry(bg, &roomsv1.RetryRequest{
						Room:       p.Room.GetId(),
						Task:       pend.GetTask(),
						Generation: pend.GetGeneration(),
						Cancels:    pend.GetCancels(),
						RequestId:  rand.Text(),
					})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
				}()
			}))
		}
		if pend.GetDiscard() {
			acts = append(acts, kit.SecondaryBtn("room-discard-"+pend.GetTask(), "Discard", style.Danger, func() { setConfirmDiscard(pend) }))
		}
		spans := []text.Span{{Text: title, Ink: style.Ink{FG: t.Warning, Attrs: style.Bold}}}
		if trimmed := strings.TrimSpace(reason); trimmed != "" {
			spans = append(spans, text.Span{Text: " — " + trimmed, Ink: style.Ink{FG: t.FGSecondary}})
		}
		nodes = append(nodes, kit.TintBar(t, style.Warning, 2,
			component.RichText(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}, spans...),
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, acts...),
		))
	}

	if confirmDiscard != nil {
		pend := confirmDiscard
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "room-discard-confirm",
			Title:        "Discard reply from " + handle(pend.GetMember()) + "?",
			Message:      "The discussion continues without this reply.",
			ConfirmLabel: "Discard",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmDiscard(nil) },
			OnConfirm: func() {
				setConfirmDiscard(nil)
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					_, err := svcs.Rooms.Discard(bg, &roomsv1.DiscardRequest{
						Room:       p.Room.GetId(),
						Task:       pend.GetTask(),
						Generation: pend.GetGeneration(),
						Cancels:    pend.GetCancels(),
						RequestId:  rand.Text(),
					})
					if err != nil && p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
				}()
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, nodes...)
})
