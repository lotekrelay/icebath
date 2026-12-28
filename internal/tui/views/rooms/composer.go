package rooms

import (
	"context"
	"maps"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	roomsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/rooms/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// draft is an unsent message.
type draft struct {
	Text   string
	ID     string          // Message ID from a failed attempt. Sending again with the same ID posts the message only once.
	Thread string          // Target thread. Empty means the main thread.
	Name   string          // Sender name. Empty means the profile's name.
	With   map[string]bool // Attached uploads by file ID
}

// attach returns the draft with a file attached, or detached if on is false.
func (d draft) attach(file string, on bool) draft {
	d.With = maps.Clone(d.With)
	if d.With == nil {
		d.With = map[string]bool{}
	}
	d.With[file], d.ID = on, ""
	return d
}

// files returns the uploaded files that are attached to the message.
func (d draft) files(uploads []*roomsv1.Upload) []*roomsv1.File {
	var out []*roomsv1.File
	for _, u := range uploads {
		if d.With[u.GetFile().GetId()] {
			out = append(out, u.GetFile())
		}
	}
	return out
}

// composerProps are the props of composer.
type composerProps struct {
	room    *roomsv1.Room
	uploads []*roomsv1.Upload
	draft   state.Binding[draft]
	field   *state.RefObject[component.TextHandle]
	leave   func() // Moves the focus out of the field
}

// mention returns the word under the caret without its @, and the word's position. Ok is false if the word does not start with an @.
func mention(text string, caret int) (start int, word string, ok bool) {
	before := text[:min(max(caret, 0), len(text))]
	start = strings.LastIndexAny(before, " \t\n") + 1
	word, ok = strings.CutPrefix(before[start:], "@")
	return start, word, ok
}

// handle is a word that mentions someone in a room when it follows an @.
type handle struct{ word, about string }

// handles returns the handles that complete the typed text.
func handles(r *roomsv1.Room, typed string) []handle {
	all := make([]handle, 0, len(r.GetMembers())+1)
	for _, m := range r.GetMembers() {
		all = append(all, handle{m.GetHandle(), memberName(m)})
	}
	all = append(all, handle{"all", kit.T("Every member")})
	var out []handle
	for _, h := range all {
		if strings.HasPrefix(strings.ToLower(h.word), strings.ToLower(typed)) && !strings.EqualFold(h.word, typed) {
			out = append(out, h)
		}
	}
	return out
}

// composer is the field for writing to the room. The files for the message are listed above it.
var composer = component.New(func(c *state.Ctx, props composerProps) element.Node {
	env := kit.Use(c)
	theme := state.Use(c, app.Theme)
	d := props.draft.Get()
	caret, setCaret := state.UseState(c, 0)
	picked, setPicked := state.UseState(c, 0)
	closed, setClosed := state.UseState(c, -1) // Position of the word for which the user dismissed the suggestions

	start, word, ok := mention(d.Text, caret)
	var offers []handle
	if ok && start != closed {
		offers = handles(props.room, word)
	}
	at := min(picked, max(len(offers)-1, 0))
	take := func(h handle) {
		props.field.Current.Replace(start, start+1+len(word), "@"+h.word+" ")
		setPicked(0)
	}
	send := func(text string) {
		files := d.files(props.uploads)
		if strings.TrimSpace(text) == "" && len(files) == 0 {
			return
		}
		id := kit.Or(d.ID, uuid.NewString())
		sent := draft{Thread: d.Thread, Name: d.Name}
		props.draft.Set(sent)
		env.Go(kit.T("Send the message"), func(ctx context.Context) error {
			_, err := service(env).Send(ctx, &roomsv1.SendRequest{
				Room: props.room.GetId(), Text: text, Files: files, Id: id, Thread: d.Thread, Name: d.Name,
			})
			switch {
			case err != nil:
				// Put the message back into the field for another attempt, unless the user has started a new message.
				props.draft.Update(func(now draft) draft {
					if now.Text != "" {
						return now
					}
					d.Text, d.ID = text, id
					return d
				})
			case props.room.GetReplica():
				told(env, props.room, "")
			}
			return err
		})
	}
	keys := func(ev *event.KeyEvent) {
		switch {
		case len(offers) > 0 && ev.Matches("down"):
			setPicked((at + 1) % len(offers))
		case len(offers) > 0 && ev.Matches("up"):
			setPicked((at - 1 + len(offers)) % len(offers))
		case len(offers) > 0 && (ev.Matches("tab") || ev.Matches("enter")):
			take(offers[at])
		case len(offers) > 0 && ev.Matches("escape"):
			setClosed(start)
		case ev.Matches("escape"):
			props.leave()
		default:
			return
		}
		ev.StopPropagation()
		ev.PreventDefault()
	}
	drop := func(ev *event.DragEvent) {
		if len(ev.Files) == 0 {
			return
		}
		ev.PreventDefault()
		env.Go(kit.T("Attach the files"), func(ctx context.Context) error {
			for _, f := range ev.Files {
				if err := upload(ctx, env, props.room, props.draft, f.Path); err != nil {
					return err
				}
			}
			return nil
		})
	}

	return component.Col(component.Props{FlexShrink: style.Off},
		offerList(offers, at, theme, take),
		chips(env, props),
		component.Box(component.Props{
			Padding: style.XY(1, 0), Border: style.Border{Frame: style.FrameRounded, Color: theme.Border},
			When: style.When{style.FocusWithin: {Border: style.Border{Color: theme.BorderFocused}}},
			Listeners: event.Listeners{
				Capture: event.Handlers{OnKeyDown: keys}, Handlers: event.Handlers{OnDrop: drop},
			},
		}, component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: fieldID, AutoFocus: true, Style: style.Style{Surface: style.Surface{Material: style.Plain}}},
					Value: state.Bind(d.Text, func(next string) {
						props.draft.Update(func(d draft) draft { d.Text, d.ID = next, ""; return d })
						if !strings.Contains(next, "@") {
							setClosed(-1)
						}
					}),
				},
				Ref: props.field, Placeholder: kit.T("Write to the room, @ for a member, Esc for the conversation"), OnSubmit: send,
				OnCaretMove: func(at component.TextCaret) { setCaret(at.Offset) },
			},
			Rows: 1, MaxRows: 6, SubmitOnEnter: true, ExternalEditor: true,
			OnEditorError: func(err error) { env.Fail(kit.T("Open the editor"), err) },
		})),
	)
})

// offerList shows the members that match the typed handle.
func offerList(offers []handle, at int, theme style.Theme, take func(handle)) element.Node {
	if len(offers) == 0 {
		return nil
	}
	rows := make([]element.Node, len(offers))
	for i, h := range offers {
		look := style.Style{Padding: style.XY(1, 0)}
		if i == at {
			look.BG = theme.Selection
		}
		rows[i] = component.Row(component.Props{Style: look, Listeners: kit.OnClick(func() { take(h) })},
			component.Text("@"+h.word+"  ", style.Style{FlexShrink: style.Off}), kit.Quiet(h.about))
	}
	return component.Col(component.Props{
		Border: style.Border{Frame: style.FrameRounded, Color: theme.Border}, FlexShrink: style.Off,
	}, rows...)
}

// chips shows the uploaded files that are not sent yet, each with a switch that attaches it to this message. It also shows the
// message's thread and sender name if they are not the defaults.
func chips(env *kit.Env, props composerProps) element.Node {
	d := props.draft.Get()
	var row []element.Node
	for _, u := range props.uploads {
		id := u.GetFile().GetId()
		on := d.With[id]
		tip, tone, icon := kit.T("Send it with this message"), style.Neutral, component.IconPlus
		if on {
			tip, tone, icon = kit.T("Leave it out of this message"), style.Secondary, component.IconCheck
		}
		row = append(row, component.Button(component.ButtonProps{
			Props: component.Props{
				Key: id, Label: u.GetFile().GetName(), Tooltip: tip,
				Style:     style.Style{Height: 1, Surface: style.Surface{Material: style.Tint, Tone: tone}},
				Listeners: kit.OnClick(func() { props.draft.Update(func(d draft) draft { return d.attach(id, !on) }) }),
			},
			Icon: icon,
		}))
	}
	as := kit.T("Thread and name")
	switch {
	case d.Thread != "" && d.Name != "":
		as = kit.T("As %s in the thread %s", d.Name, d.Thread)
	case d.Thread != "":
		as = kit.T("In the thread %s", d.Thread)
	case d.Name != "":
		as = kit.T("As %s", d.Name)
	}
	row = append(row,
		kit.Buttons(
			kit.Action{Label: kit.T("Attach a file"), Do: func() { pickUpload(env, props.room, props.draft) }},
			kit.Action{Label: as, Do: func() { askThread(env, props.draft) }},
		))
	return component.Row(component.Props{Gap: 1, FlexWrap: style.On, FlexShrink: style.Off}, row...)
}

// askThread asks for a message's thread and sender name.
func askThread(env *kit.Env, written state.Binding[draft]) {
	d := written.Get()
	env.Ask(kit.T("Thread and name"), kit.FormProps{
		Message: &roomsv1.SendRequest{Thread: d.Thread, Name: d.Name}, Only: []string{"thread", "name"}, Yes: kit.T("Use"),
		Labels: map[string]string{"thread": kit.T("Thread"), "name": kit.T("Your name")},
		Hints: map[string]string{
			"thread": kit.T("Members read all messages in a thread together. If you leave it empty, the message goes to the main thread."),
			"name":   kit.T("The name members see. If you leave it empty, your profile's name is used."),
		},
		OnSubmit: func(_ context.Context, m proto.Message) error {
			asked := m.(*roomsv1.SendRequest)
			written.Update(func(d draft) draft {
				d.Thread, d.Name, d.ID = strings.TrimSpace(asked.GetThread()), strings.TrimSpace(asked.GetName()), ""
				return d
			})
			return nil
		},
	})
}

// pickUpload asks for a file on this computer and uploads it for the next message.
func pickUpload(env *kit.Env, r *roomsv1.Room, written state.Binding[draft]) {
	env.PickFile(kit.FilePick{Title: kit.T("File for the room"), Pick: func(ctx context.Context, path string) error {
		return upload(ctx, env, r, written, path)
	}})
}

// upload stores a file from this computer in the room and attaches it to the next message.
func upload(ctx context.Context, env *kit.Env, r *roomsv1.Room, written state.Binding[draft], path string) error {
	answer, err := env.Client.UploadRoomFile(ctx, "", r.GetId(), path)
	if err != nil {
		return err
	}
	written.Update(func(d draft) draft { return d.attach(answer.GetFile().GetId(), true) })
	env.Notify(style.Success, kit.T("The file is uploaded"), kit.T("%s is attached to your next message.", answer.GetFile().GetName()))
	return nil
}
