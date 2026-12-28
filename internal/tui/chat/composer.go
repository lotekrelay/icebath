package chat

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/text"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/views/references"
)

// offer is a possible completion for the current input: a slash command, one of its arguments, or a file reference.
type offer struct {
	text  string // Replaces the input from the start of the token
	shown string // Label in the list
	about string // Short description
}

// offered is the set of completions for the token at the caret.
type offered struct {
	word     string // The token being completed
	from, to int    // Byte range in the draft that an offer replaces
	offers   []offer
}

// suggested is the best way to continue a line.
type suggested struct {
	line   string // The line to continue
	suffix string // Text to write after the line
}

// token returns the part of the draft to complete: the line up to the caret if it is a slash command, or the word at the caret if
// it starts with an @. The kind is '/' or '@', or 0 if there is nothing to complete.
func token(draft string, caret int) (kind byte, start int, word string) {
	caret = min(max(caret, 0), len(draft))
	before := draft[:caret]
	if strings.HasPrefix(draft, "/") && !strings.Contains(before, "\n") {
		return '/', 0, before
	}
	start = strings.LastIndexAny(before, " \t\n") + 1
	if word = before[start:]; strings.HasPrefix(word, "@") {
		return '@', start, word
	}
	return 0, 0, ""
}

// complete asks the server for a token's completions.
func (c *Controller) complete(ctx context.Context, kind byte, start int, word string) (offered, error) {
	session, _ := c.Session()
	switch kind {
	case '/':
		answer, err := c.slash.Complete(ctx, &slashv1.CompleteRequest{
			Line: word, Session: session, Folder: c.env.Folder, Surface: kit.Surface,
		})
		if err != nil {
			return offered{}, err
		}
		out := offered{word: word, from: int(answer.GetFrom()), to: len(word)}
		for _, o := range answer.GetOffers() {
			if o.GetText() == "" {
				continue // This row only describes an argument.
			}
			out.offers = append(out.offers, offer{text: o.GetText(), shown: kit.Or(o.GetShown(), o.GetText()), about: o.GetAbout()})
		}
		return out, nil
	case '@':
		answer, err := referencesv1connect.NewReferencesServiceClient(c.env.Conn()).Complete(ctx, &referencesv1.CompleteRequest{
			SessionId: session, Word: word, Directory: c.env.Folder, Limit: 12,
		})
		if err != nil {
			return offered{}, err
		}
		out := offered{word: word, from: start, to: start + len(word)}
		for _, o := range answer.GetOffers() {
			out.offers = append(out.offers, offer{text: o.GetText(), shown: kit.Or(o.GetDisplay(), o.GetText()), about: o.GetMeta()})
		}
		return out, nil
	}
	return offered{}, nil
}

type composerProps struct {
	ctrl *Controller
}

// composer is the message field. It accepts messages, slash commands with completions, file references, and dropped files.
var composer = component.New(func(c *state.Ctx, props composerProps) element.Node {
	theme := state.Use(c, app.Theme)
	ctrl := props.ctrl
	draft := state.Use(c, ctrl.draft)
	past := state.Use(c, ctrl.history)
	state.Use(c, ctrl.rev)
	caret, setCaret := state.UseState(c, 0)
	picked, setPicked := state.UseState(c, 0)
	closed, setClosed := state.UseState(c, "")
	back, setBack := state.UseState(c, 0) // Position in the message history, counted from the latest message. 0 means a new draft.
	field := state.UseRef(c, component.TextHandle{})

	kind, start, word := token(draft, caret)
	asked := state.UseDebounce(c, string(kind)+"\x00"+word, 90*time.Millisecond)
	found := kit.UseQuery(c, func(ctx context.Context) (offered, error) {
		if kind == 0 || asked != string(kind)+"\x00"+word {
			return offered{}, nil
		}
		return ctrl.complete(ctx, kind, start, word)
	}, asked)
	offers := found.Value.offers
	if kind == 0 || closed == word || asked != string(kind)+"\x00"+word || found.Value.word != word {
		offers = nil // The current answer belongs to earlier input.
	}
	if len(offers) == 1 && offers[0].text == draft[min(found.Value.from, len(draft)):min(found.Value.to, len(draft))] {
		offers = nil // The input already matches the only completion.
	}
	at := min(picked, max(len(offers)-1, 0))

	// This suggestion continues the line when the caret is at its end. It completes a command, an argument, or an earlier message
	// with the same beginning.
	line := ""
	if caret >= len(draft) && strings.TrimSpace(draft) != "" && !strings.Contains(draft, "\n") {
		line = draft
	}
	sought := state.UseDebounce(c, line, 180*time.Millisecond)
	hint := kit.UseQuery(c, func(ctx context.Context) (suggested, error) {
		if sought == "" {
			return suggested{}, nil
		}
		session, _ := ctrl.Session()
		answer, err := ctrl.slash.Suggest(ctx, &slashv1.SuggestRequest{
			Line: sought, Session: session, Folder: ctrl.env.Folder, Surface: kit.Surface,
		})
		if err != nil {
			return suggested{}, nil // A suggestion is optional, so a failure is ignored.
		}
		return suggested{line: sought, suffix: answer.GetSuffix()}, nil
	}, sought)
	rest := ""
	if hint.Value.line == draft && line != "" && len(offers) == 0 {
		rest = hint.Value.suffix
	}

	// The pasted link's preview shows only while the link is still in the draft.
	preview := state.Use(c, ctrl.linked)
	pasted := ""
	if at := ctrl.link.Load(); at != nil {
		pasted = *at
	}
	if preview != nil && (pasted == "" || !strings.Contains(draft, pasted)) {
		preview = nil
	}
	attach := func() {
		if reference := preview.GetReference(); reference != "" {
			ctrl.draft.Set(strings.Replace(draft, pasted, reference, 1))
		}
		ctrl.linked.Set(nil)
	}

	take := func(o offer) {
		from, to := min(found.Value.from, len(draft)), min(found.Value.to, len(draft))
		insert := o.text
		if !strings.HasSuffix(insert, "/") && !strings.HasSuffix(insert, ":") && !strings.HasSuffix(insert, " ") {
			insert += " "
		}
		field.Current.Replace(from, to, insert)
		setPicked(0)
	}
	send := func(value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		ctrl.draft.Set("")
		setBack(0)
		setClosed("")
		ctrl.Submit(value)
	}
	recall := func(to int) {
		to = min(max(to, 0), len(past))
		setBack(to)
		if to == 0 {
			ctrl.draft.Set("")
			return
		}
		ctrl.draft.Set(past[len(past)-to])
	}
	keys := func(ev *event.KeyEvent) {
		handled := true
		switch {
		case len(offers) > 0 && (ev.Matches("down") || ev.Matches("ctrl+n")):
			setPicked((at + 1) % len(offers))
		case len(offers) > 0 && (ev.Matches("up") || ev.Matches("ctrl+p")):
			setPicked((at - 1 + len(offers)) % len(offers))
		case len(offers) > 0 && (ev.Matches("tab") || ev.Matches("enter")):
			take(offers[at])
		case len(offers) > 0 && ev.Matches("escape"):
			setClosed(word)
		case rest != "" && (ev.Matches("tab") || ev.Matches("right") || ev.Matches("ctrl+e")):
			field.Current.Insert(rest)
		case preview != nil && ev.Matches("tab"):
			attach()
		case preview != nil && ev.Matches("escape"):
			ctrl.linked.Set(nil)
		case ev.Matches("up") && (draft == "" || back > 0) && len(past) > 0:
			recall(back + 1)
		case ev.Matches("down") && back > 0:
			recall(back - 1)
		default:
			handled = false
		}
		if handled {
			ev.StopPropagation()
			ev.PreventDefault()
		}
	}

	var list element.Node
	if len(offers) > 0 {
		first := max(0, min(at-3, len(offers)-8))
		rows := make([]element.Node, 0, 8)
		for i := first; i < len(offers) && i < first+8; i++ {
			o := offers[i]
			look := style.Style{Padding: style.XY(1, 0)}
			if i == at {
				look.BG = theme.Selection
			}
			rows = append(rows, component.Row(component.Props{
				Style: look, Listeners: kit.OnClick(func() { take(o) }),
			},
				component.Text(o.shown, style.Style{Ink: style.Ink{FG: theme.FGHighlight}, FlexShrink: style.Off}),
				component.Text("  "+oneLine(o.about), style.Style{Ink: style.Ink{FG: theme.FGSecondary}, TextWrap: style.WrapTruncate}),
			))
		}
		list = component.Col(component.Props{
			Margin: style.XY(1, 0), Border: style.Border{Frame: style.FrameRounded, Color: theme.Border}, FlexShrink: style.Off,
		}, rows...)
	}

	t := ctrl.Transcript()
	placeholder := kit.T("Message the agent, / for commands, @ for files")
	if t.Busy() {
		placeholder = kit.T("Type to steer the reply or queue a message. Ctrl+C stops the reply")
	}
	var going element.Node
	if rest != "" {
		// The text that Tab inserts at the end of the draft.
		going = component.RichText(component.Props{Padding: style.XY(1, 0), TextWrap: style.WrapTruncate},
			text.Span{Text: "⇥ ", Ink: style.Ink{FG: theme.Primary}},
			text.Span{Text: oneLine(tail(draft, 1)), Ink: style.Ink{FG: theme.FGSecondary}},
			text.Span{Text: rest, Ink: style.Ink{FG: theme.FGHighlight}},
		)
	}
	var link element.Node
	if preview != nil {
		link = component.Col(component.Props{
			Margin: style.XY(1, 0), Padding: style.XY(1, 0), FlexShrink: style.Off,
			Border: style.Border{Frame: style.FrameRounded, Color: theme.Border},
		},
			references.Card(preview),
			component.Row(component.Props{Gap: 2},
				component.Button(component.ButtonProps{Props: component.Props{
					Label: kit.T("Attach") + "  tab", TabIndex: -1, Disabled: preview.GetReference() == "",
					Style:     style.Style{Height: 1, Surface: style.Surface{Material: style.Plain}, Ink: style.Ink{FG: theme.Primary}},
					Listeners: kit.OnClick(attach),
				}}),
				component.Button(component.ButtonProps{Props: component.Props{
					Label: kit.T("Keep the link") + "  esc", TabIndex: -1,
					Style:     style.Style{Height: 1, Surface: style.Surface{Material: style.Plain}},
					Listeners: kit.OnClick(func() { ctrl.linked.Set(nil) }),
				}}),
			),
		)
	}
	return component.Col(component.Props{FlexShrink: style.Off},
		list,
		link,
		staged(ctrl, t.Attached().GetStaged()),
		component.Box(component.Props{
			Margin: style.XY(1, 0), Padding: style.XY(1, 0),
			Border: style.Border{Frame: style.FrameRounded, Color: theme.Border},
			When:   style.When{style.FocusWithin: {Border: style.Border{Color: theme.BorderFocused}}},
			Listeners: event.Listeners{
				Capture: event.Handlers{OnKeyDown: keys, OnPaste: func(ev *event.ClipboardEvent) {
					// Dragging a file onto a terminal pastes the file's path.
					if paths, rest := leading(ev.Text); len(paths) > 0 {
						ev.PreventDefault()
						ev.StopPropagation()
						ctrl.pasted(ev.Text, paths, rest, func(said string) { field.Current.Insert(said) })
						return
					}
					ctrl.look(ev.Text)
				}},
				Handlers: event.Handlers{OnDrop: func(ev *event.DragEvent) {
					if len(ev.Files) > 0 {
						ev.PreventDefault()
						ctrl.dropped(ev.Files, func(reference string) { field.Current.Insert(reference + " ") })
					}
				}},
			},
		},
			component.TextArea(component.TextAreaProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{
							ID: "composer", AutoFocus: true,
							Style: style.Style{Surface: style.Surface{Material: style.Plain}},
						},
						Value: state.Bind(draft, func(next string) {
							ctrl.draft.Set(next)
							if back > 0 {
								setBack(0)
							}
						}),
					},
					Ref:         field,
					Placeholder: placeholder,
					OnSubmit:    send,
					OnCaretMove: func(at component.TextCaret) { setCaret(at.Offset) },
				},
				Rows: 1, MaxRows: 10, SubmitOnEnter: true, ExternalEditor: true,
				OnEditorError: func(err error) { ctrl.env.Fail(kit.T("Open the editor"), err) },
			}),
			going,
		),
	)
})

// staged shows the attachments for the next message, with a button for removing each attachment.
func staged(ctrl *Controller, files []*agentv1.Staged) element.Node {
	if len(files) == 0 {
		return nil
	}
	chips := make([]element.Node, 0, len(files)+1)
	for _, f := range files {
		label := kit.Or(f.GetName(), f.GetPath(), f.GetKind())
		if f.GetSize() > 0 {
			label += "  " + kit.Size(float64(f.GetSize()))
		}
		chips = append(chips, component.Button(component.ButtonProps{
			Props: component.Props{
				Label: label, Tooltip: kit.T("Remove from the next message"),
				Style:     style.Style{Height: 1, Surface: style.Surface{Material: style.Tint, Tone: style.Secondary}},
				Listeners: kit.OnClick(func() { ctrl.detach(f.GetId()) }),
			},
			Icon: component.IconClose,
		}))
	}
	chips = append(chips, component.Button(component.ButtonProps{Props: component.Props{
		Label: kit.T("Show attachments"), TabIndex: -1,
		Style:     style.Style{Height: 1, Surface: style.Surface{Material: style.Plain}},
		Listeners: kit.OnClick(ctrl.Attachments),
	}}))
	return component.Row(component.Props{Gap: 1, Padding: style.XY(2, 0), FlexWrap: style.On, FlexShrink: style.Off}, chips...)
}

// Attachments shows the server's list of attachments for the session's next message, with every detail about each file and the
// actions for removing one or all of them.
func (c *Controller) Attachments() {
	c.env.Dialog(kit.Dialog{Title: kit.T("Attached to the next message"), Width: 96, Body: func(shut func()) element.Node {
		return attachments(attachmentsProps{ctrl: c, shut: shut})
	}})
}

type attachmentsProps struct {
	ctrl *Controller
	shut func()
}

var attachments = component.New(func(c *state.Ctx, props attachmentsProps) element.Node {
	ctrl := props.ctrl
	state.Use(c, ctrl.rev) // The list reloads when the session reports a change.
	session, profile := ctrl.Session()
	staged := len(ctrl.Transcript().Attached().GetStaged())
	listed := kit.UseQuery(c, func(ctx context.Context) (*agentv1.AttachedResponse, error) {
		return ctrl.agent.Attached(ctx, &agentv1.AttachedRequest{SessionId: session, Profile: profile})
	}, session, staged)
	return kit.Load(listed, func(r *agentv1.AttachedResponse) element.Node {
		return component.Col(component.Props{Gap: 1},
			kit.Table(kit.TableProps[*agentv1.Staged]{
				Label: kit.T("Attachments"), Items: r.GetStaged(), Rows: 10, Focus: true, NoSort: true,
				Key:   func(f *agentv1.Staged) string { return f.GetId() },
				Empty: kit.T("Nothing is attached to the next message."),
				Columns: []kit.Column[*agentv1.Staged]{
					{Title: kit.T("Name"), Width: style.Fr(2), Text: func(f *agentv1.Staged) string {
						return kit.Or(f.GetName(), f.GetPath(), f.GetReference())
					}},
					{Title: kit.T("Kind"), Width: 14, Text: func(f *agentv1.Staged) string { return kit.Or(f.GetMimeType(), f.GetKind()) }},
					{Title: kit.T("Size"), Width: 10, Align: style.End, Text: func(f *agentv1.Staged) string {
						if f.GetSize() <= 0 {
							return "-"
						}
						return kit.Size(float64(f.GetSize()))
					}},
					{Title: kit.T("Details"), Width: 14, Quiet: true, Text: func(f *agentv1.Staged) string {
						switch {
						case f.GetWidth() > 0 && f.GetHeight() > 0:
							return kit.T("%d by %d", f.GetWidth(), f.GetHeight())
						case f.GetPage() > 0:
							return kit.T("page %d", f.GetPage())
						}
						return ""
					}},
					{Title: kit.T("From"), Width: style.Fr(2), Quiet: true, Text: func(f *agentv1.Staged) string {
						if f.GetUploaded() {
							return kit.T("Sent from this window")
						}
						return kit.Or(f.GetPath(), f.GetDocument(), f.GetReference())
					}},
				},
				Actions: func(f *agentv1.Staged) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Remove"), Key: "d", Do: func() { ctrl.detach(f.GetId()) }},
						{Label: kit.T("Remove all"), Key: "x", Tone: style.Danger, Run: func(ctx context.Context) error {
							_, err := ctrl.agent.Detach(ctx, &agentv1.DetachRequest{SessionId: session, Profile: profile, All: true})
							return err
						}},
					}
				},
			}),
			kit.Buttons(kit.Action{Label: kit.T("Close"), Do: props.shut}),
		)
	})
})

// detach removes an attachment from the next message.
func (c *Controller) detach(id string) {
	session, profile := c.Session()
	c.env.Go(kit.T("Remove the attachment"), func(ctx context.Context) error {
		_, err := c.agent.Detach(ctx, &agentv1.DetachRequest{SessionId: session, Profile: profile, Id: id})
		return err
	})
}

// ensure returns the open session, starting a new session if necessary.
func (c *Controller) ensure(ctx context.Context) (id, profile string, err error) {
	if id, profile = c.Session(); id != "" {
		return id, profile, nil
	}
	request := &sessionsv1.CreateRequest{Directory: c.env.Folder, RequestId: uuid.NewString()}
	if about, err := c.env.Client.Environment(ctx, ""); err == nil {
		about.Create(request)
	}
	made, err := sessionsv1connect.NewSessionServiceClient(c.env.Conn()).Create(ctx, request)
	if err != nil {
		return "", "", err
	}
	c.Open(made.GetSession().GetId(), made.GetSession().GetProfile())
	return made.GetSession().GetId(), made.GetSession().GetProfile(), nil
}

// pictures lists the file extensions that are attached as pictures.
var pictures = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true}

// dropped attaches files that were dropped on the composer. A picture is staged for the next message. Any other file or folder
// becomes a reference in the text if the server can read it from this computer, and a file that the server cannot read is uploaded.
func (c *Controller) dropped(files []event.File, insert func(reference string)) {
	c.env.Go(kit.T("Attach the files"), func(ctx context.Context) error {
		same := icebath.SameComputer(c.env.Client.Reach().Server)
		for _, f := range files {
			picture := !f.IsDir && pictures[strings.ToLower(filepath.Ext(f.Path))]
			if same && !picture {
				answer, err := referencesv1connect.NewReferencesServiceClient(c.env.Conn()).Reference(ctx,
					&referencesv1.ReferenceRequest{Path: f.Path, Folder: f.IsDir})
				if err != nil {
					return err
				}
				insert(answer.GetText())
				continue
			}
			if f.IsDir {
				c.Say(style.Warning, kit.T("The server cannot read the folder %s because it is on this computer. Attach its files one by one.", f.Path))
				continue
			}
			session, profile, err := c.ensure(ctx)
			if err != nil {
				return err
			}
			request := &agentv1.AttachRequest{
				SessionId: session, Profile: profile, Name: filepath.Base(f.Path), RequestId: uuid.NewString(),
			}
			if same {
				request.Path = f.Path
			} else if request.Data, err = os.ReadFile(f.Path); err != nil {
				return err
			}
			answer, err := c.agent.Attach(ctx, request)
			if err != nil {
				return err
			}
			if note := answer.GetNote(); note != "" {
				c.Say(style.Neutral, note)
			}
		}
		return nil
	})
}

// look requests a preview for a pasted link if one of the server's services supports the link's host. A link stays plain text when
// it has no preview or the preview fails.
func (c *Controller) look(pasted string) {
	link := strings.TrimSpace(pasted)
	hosts := c.hosts.Load()
	if hosts == nil || link == "" || strings.ContainsAny(link, " \t\n") {
		return
	}
	address := link
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	at, err := url.Parse(address)
	if err != nil || !slices.Contains(*hosts, strings.TrimPrefix(strings.ToLower(at.Hostname()), "www.")) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(c.env.Life(), 20*time.Second)
		defer cancel()
		answer, err := referencesv1connect.NewReferencesServiceClient(c.env.Conn()).Preview(ctx, &referencesv1.PreviewRequest{Link: link})
		if err != nil {
			return
		}
		c.link.Store(&link)
		c.linked.Set(answer)
	}()
}

// leading returns the local files and folders at the start of text, in the format a terminal uses for dragged files: paths
// separated by spaces, each with escaped spaces, in quotes, or as a file URL. The rest is the text after the paths.
func leading(text string) (paths []event.File, rest string) {
	rest = strings.TrimLeft(text, " \t\r\n")
	for rest != "" {
		word, after, ok := word(rest)
		if !ok {
			break
		}
		path := strings.TrimPrefix(word, "file://")
		if strings.HasPrefix(path, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				path = filepath.Join(home, path[2:])
			}
		}
		if !filepath.IsAbs(path) {
			break
		}
		info, err := os.Stat(path)
		if err != nil {
			break
		}
		paths = append(paths, event.File{Path: filepath.Clean(path), IsDir: info.IsDir()})
		rest = strings.TrimLeft(after, " \t\r\n")
	}
	if len(paths) == 0 {
		return nil, text
	}
	return paths, rest
}

// word returns the first word of text the way a shell reads it, without quotes and escapes, and the text after it.
func word(text string) (word, after string, ok bool) {
	var b strings.Builder
	quote := byte(0)
	for i := 0; i < len(text); i++ {
		switch ch := text[i]; {
		case quote != 0 && ch == quote:
			quote = 0
		case quote != 0:
			b.WriteByte(ch)
		case ch == '\'' || ch == '"':
			quote = ch
		case ch == '\\' && i+1 < len(text):
			i++
			b.WriteByte(text[i])
		case ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r':
			return b.String(), text[i:], b.Len() > 0
		default:
			b.WriteByte(ch)
		}
	}
	return b.String(), "", quote == 0 && b.Len() > 0
}

// pasted handles text that starts with files on this computer. If the server runs on this computer, it reads the files itself,
// stages the pictures, and returns the text that replaces the paths. If it runs elsewhere, the client uploads the files like
// dropped files.
func (c *Controller) pasted(text string, paths []event.File, rest string, insert func(said string)) {
	if !icebath.SameComputer(c.env.Client.Reach().Server) {
		if rest != "" {
			insert(rest)
		}
		c.dropped(paths, func(reference string) { insert(reference + " ") })
		return
	}
	c.env.Go(kit.T("Attach the files"), func(ctx context.Context) error {
		session, profile, err := c.ensure(ctx)
		if err != nil {
			insert(text)
			return err
		}
		answer, err := c.agent.DetectDrop(ctx, &agentv1.DetectDropRequest{
			SessionId: session, Profile: profile, Text: text, RequestId: uuid.NewString(),
		})
		if err != nil || !answer.GetMatched() {
			insert(text)
			return err
		}
		for _, no := range answer.GetRefused() {
			c.Say(style.Warning, kit.T("%s cannot be attached: %s", no.GetPath(), no.GetReason()))
		}
		insert(answer.GetText())
		return nil
	})
}

// width returns the number of cells that a text occupies.
func width(s string) int {
	return text.Width(s)
}
