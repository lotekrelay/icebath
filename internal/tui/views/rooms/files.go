package rooms

import (
	"context"
	"slices"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// filesProps are the props of filesTab.
type filesProps struct {
	*followed
	draft state.Binding[draft]
}

// filePage is the part of a room's file list that is loaded so far.
type filePage struct {
	files  []*roomsv1.Attachment
	cursor int64 // Start of the next page, or 0 after the last page
}

// filesTab lists the uploads that are not sent yet and the files in the room's messages.
var filesTab = component.New(func(c *state.Ctx, props filesProps) element.Node {
	env := kit.Use(c)
	r := props.room
	pages, setPages := state.UseState(c, 1)
	// The files are loaded again when a new event includes files.
	newest := int64(0)
	for _, e := range slices.Backward(props.events) {
		if _, files, _ := speech(e); len(files) > 0 {
			newest = e.GetSeq()
			break
		}
	}
	read := kit.UseQuery(c, func(ctx context.Context) (*filePage, error) {
		all := &filePage{}
		for range pages {
			page, err := service(env).Files(ctx, &roomsv1.FilesRequest{Room: r.GetId(), Before: all.cursor, Limit: 100, Disbanded: true})
			if err != nil {
				return nil, err
			}
			all.files, all.cursor = append(all.files, page.GetFiles()...), 0
			if page.GetMore() {
				all.cursor = page.GetCursor()
			}
			if all.cursor == 0 {
				break
			}
		}
		return all, nil
	}, r.GetId(), newest, pages)
	known := castOf(r.GetMembers(), props.events)

	var waits element.Node
	if len(props.uploads) > 0 {
		waits = kit.Section(kit.T("Waiting for a message"), uploadTable(env, r, props.uploads, props.draft))
	}
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Upload a file"), Key: "u", Primary: true, Disabled: !live(r), Do: func() { pickUpload(env, r, props.draft) }},
		{Label: kit.T("Show more"), Key: "m", Hidden: read.Value == nil || read.Value.cursor == 0, Do: func() { setPages(pages + 1) }},
		{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
	}}, waits, kit.Load(read, func(p *filePage) element.Node {
		return focused(kit.Table(kit.TableProps[*roomsv1.Attachment]{
			Label: kit.T("Room files"), Items: p.files, Filter: len(p.files) > 10,
			Key:   func(a *roomsv1.Attachment) string { return a.GetEvent() + "/" + a.GetFile().GetId() },
			Empty: kit.T("No message in this room includes a file."),
			Columns: []kit.Column[*roomsv1.Attachment]{
				{Title: kit.T("Name"), Width: style.Fr(3), Text: func(a *roomsv1.Attachment) string { return a.GetFile().GetName() }},
				{Title: kit.T("Kind"), Width: 9, Quiet: true, Text: func(a *roomsv1.Attachment) string { return kindWords(a.GetFile()) }},
				{Title: kit.T("Size"), Width: 9, Align: style.End, Text: func(a *roomsv1.Attachment) string { return kit.Size(float64(a.GetFile().GetSize())) }},
				{Title: kit.T("From"), Width: style.Fr(1), Text: func(a *roomsv1.Attachment) string { return senderOf(a, known) }},
				{Title: kit.T("When"), Width: 14, Quiet: true, Text: func(a *roomsv1.Attachment) string { return short(a.GetAt()) }},
			},
			OnOpen: func(a *roomsv1.Attachment) {
				env.Show(a.GetFile().GetName(), kit.Facts(
					kit.Fact{Label: kit.T("From"), Value: senderOf(a, known)},
					kit.Fact{Label: kit.T("For"), Value: kit.Or(list(known.names(a.GetTo())), kit.T("Every member"))},
					kit.Fact{Label: kit.T("When"), Value: when(a.GetAt())},
					kit.Fact{Label: kit.T("Size"), Value: kit.Size(float64(a.GetFile().GetSize()))},
					kit.Fact{Label: kit.T("Type"), Value: a.GetFile().GetMime()},
					kit.Fact{Label: kit.T("Event"), Value: kit.Number(a.GetSeq())},
					kit.Fact{Label: kit.T("ID"), Value: a.GetFile().GetId()},
				))
			},
			Actions: func(a *roomsv1.Attachment) []kit.Action {
				return []kit.Action{{Label: kit.T("Save on this computer"), Key: "s", Do: func() {
					saveFiles(env, r, []*roomsv1.File{a.GetFile()})
				}}}
			},
		}))
	}))
})

// senderOf returns the name of the file's sender.
func senderOf(a *roomsv1.Attachment, known cast) string {
	if a.GetActor().GetKind() == "member" {
		return known.name(a.GetActor().GetId())
	}
	return actorName(a.GetActor())
}

// kindWords returns the label for a file's kind.
func kindWords(f *roomsv1.File) string {
	switch f.GetKind() {
	case "image":
		return kit.T("Picture")
	case "pdf":
		return kit.T("PDF")
	}
	return kit.T("File")
}

// uploadTable lists the uploads that are not sent yet.
func uploadTable(env *kit.Env, r *roomsv1.Room, uploads []*roomsv1.Upload, written state.Binding[draft]) element.Node {
	with := func(u *roomsv1.Upload) bool { return written.Get().With[u.GetFile().GetId()] }
	return kit.Table(kit.TableProps[*roomsv1.Upload]{
		Label: kit.T("Waiting for a message"), Items: uploads, Key: (*roomsv1.Upload).GetUpload, Rows: 4,
		Columns: []kit.Column[*roomsv1.Upload]{
			{Title: kit.T("Name"), Width: style.Fr(3), Text: func(u *roomsv1.Upload) string { return u.GetFile().GetName() }},
			{Title: kit.T("Size"), Width: 9, Align: style.End, Text: func(u *roomsv1.Upload) string { return kit.Size(float64(u.GetFile().GetSize())) }},
			{Title: kit.T("Your message"), Width: 13, Text: func(u *roomsv1.Upload) string {
				if with(u) {
					return kit.T("Attached")
				}
				return kit.T("Not attached")
			}},
			{Title: kit.T("Kept until"), Width: 16, Quiet: true, Text: func(u *roomsv1.Upload) string {
				return kit.Or(short(u.GetExpires()), kit.T("It is sent"))
			}},
		},
		Actions: func(u *roomsv1.Upload) []kit.Action {
			id := u.GetFile().GetId()
			along := kit.Action{Label: kit.T("Attach"), Key: "g", Do: func() {
				written.Update(func(d draft) draft { return d.attach(id, true) })
			}}
			if with(u) {
				along = kit.Action{Label: kit.T("Detach"), Key: "g", Do: func() {
					written.Update(func(d draft) draft { return d.attach(id, false) })
				}}
			}
			return []kit.Action{along, {
				Label: kit.T("Withdraw"), Key: "d", Tone: style.Danger,
				Confirm: kit.T("Delete %s from the room? No message includes it yet.", u.GetFile().GetName()),
				Run: func(ctx context.Context) error {
					_, err := service(env).Withdraw(ctx, &roomsv1.WithdrawRequest{Room: r.GetId(), Upload: u.GetUpload()})
					if err == nil {
						env.Done(kit.T("The file is withdrawn"))
					}
					return err
				},
			}}
		},
	})
}
