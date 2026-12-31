package compose

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath-server/v2/pkg/clipimage"
	"github.com/lotekrelay/icebath-server/v2/pkg/filedrop"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1/referencesv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/event"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// readMost is the size up to which a file of this computer is read to be sent to a server elsewhere, which takes no more in one message.
const readMost = 256 << 20

// source says what is attached.
type source uint8

const (
	clipboard source = iota // The image on the clipboard of this computer.
	pasting                 // The same, and the text on the clipboard when there is no image.
	picture                 // An image that was pasted as a data URL.
	dropped                 // Text that was pasted or dropped and may start with paths. It is in the field already.
	pages                   // Other pages of a PDF that is attached.
)

// attaching is one thing to attach.
type attaching struct {
	key    string
	from   source
	text   string // The pasted text, the data URL or the path.
	pages  string // The pages of a PDF, such as "2-5".
	old    string // The IDs of the attachments the new ones replace, separated by a space.
	id     string // The session, empty for the one that is being started.
	remote bool   // The server runs on another computer, which cannot read the files of this one.
}

// gained is what an attachment changes in the message field.
type gained struct {
	key   string
	swaps [][2]string       // Text in the field, and what goes in its place.
	paste string            // Text to put in at the caret.
	paths map[string]string // Where each PDF is, by its name.
	ids   []string          // The attachments the server staged.
}

// attachments is what the composer attaches and how that goes.
type attachments struct {
	link.Doing[attaching, gained]
	add   func(attaching)
	busy  bool                   // Something is still on its way to the server, or not yet among what the session says is attached.
	paths map[string]string      // Where each PDF attached from here is, by its name.
	fresh *state.RefObject[bool] // Something was added that is not drawn yet, so busy does not say so.
}

// useAttach gives the composer its attachments. They go to the server one after another. A conversation that has no session gets one
// first.
func useAttach(c *state.Ctx, w writing) attachments {
	chat := w.chat
	l, program := state.Use(c, link.Current), state.Use(c, app.Current)
	remote := state.Use(c, l.Server()).Remote()
	todo, setTodo := state.UseReducer(c, func(all []attaching, change func([]attaching) []attaching) []attaching { return change(all) }, nil)
	paths, setPaths := state.UseReducer(c, func(all map[string]string, more map[string]string) map[string]string {
		next := map[string]string{}
		for _, from := range []map[string]string{all, more} {
			for name, path := range from {
				next[name] = path
			}
		}
		return next
	}, nil)
	task := link.Task(c, link.Job[attaching, gained]{Name: "Attach", Inline: true,
		Run: func(ctx context.Context, client *icebath.Client, a attaching, tell func(gained)) (link.Outcome, error) {
			got, out, err := attach(ctx, client, chat.Profile, a, program.Clipboard().Read)
			got.key = a.key
			tell(got)
			return out, err
		}})

	next := state.UseEffectEvent(c, func() {
		if len(todo) > 0 && !task.Pending() && chat.ID != "" {
			a := todo[0]
			a.id = cmp.Or(a.id, chat.ID)
			task.Run(a)
			setTodo(func(all []attaching) []attaching { return slices.Clone(all[1:]) })
		}
	})
	state.UseEffect(c, func() state.Cleanup { next(); return nil }, state.On(len(todo), task.Pending(), chat.ID))

	// What waits for a session that could not be started is let go.
	began := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if began.Current && !chat.Beginning && chat.ID == "" {
			setTodo(func([]attaching) []attaching { return nil })
		}
		began.Current = chat.Beginning
		return nil
	}, state.On(chat.Beginning, chat.ID))

	apply := state.UseEffectEvent(c, func() {
		got := task.State()
		for _, s := range got.swaps {
			w.swap(s[0], s[1])
		}
		w.put(got.paste)
		setPaths(got.paths)
	})
	state.UseEffect(c, func() state.Cleanup {
		if task.State().key != "" {
			apply()
		}
		return nil
	}, state.On(task.State().key))

	// The answer to an attachment can be here before the session's stream tells of it. A message sent in between would go without it.
	seen, see := state.UseState(c, "")
	got := task.State()
	var there []*agentv1.Staged
	if now, has := chat.Now(); has {
		there = now.Attached().GetStaged()
	}
	shows := !slices.ContainsFunc(got.ids, func(id string) bool {
		return !slices.ContainsFunc(there, func(s *agentv1.Staged) bool { return s.GetId() == id })
	})
	state.UseEffect(c, func() state.Cleanup {
		if shows {
			see(got.key)
		}
		return nil
	}, state.On(shows, got.key))

	fresh := state.UseRef(c, false)
	state.UseLayoutEffect(c, func() state.Cleanup { fresh.Current = false; return nil }, state.OnCommit)
	return attachments{Doing: task, fresh: fresh, busy: task.Pending() || len(todo) > 0 || chat.Beginning || !shows && seen != got.key, paths: paths, add: func(a attaching) {
		a.key, a.remote, a.id, fresh.Current = rand.Text(), remote, chat.ID, true
		setTodo(func(all []attaching) []attaching { return append(slices.Clip(all), a) })
		chat.Begin(func(string) {})
	}}
}

// attach brings one thing to the server. What it returns first counts for a failure too.
func attach(ctx context.Context, w *icebath.Client, profile string, a attaching, read func(context.Context) (string, error)) (got gained, _ link.Outcome, _ error) {
	var ids []string
	defer func() { got.ids = append(got.ids, ids...) }()
	agent := agentv1connect.NewAgentServiceClient(link.ConnOf(ctx, w))
	give := func(r *agentv1.AttachRequest) (*agentv1.AttachResponse, error) {
		r.SessionId, r.Profile, r.RequestId = a.id, profile, rand.Text()
		done, err := agent.Attach(ctx, r)
		for _, s := range done.GetStaged() {
			ids = append(ids, s.GetId())
		}
		return done, err
	}
	switch a.from {
	case clipboard, pasting:
		image, err := onClipboard(ctx)
		if _, cannot := errors.AsType[*blocked](err); cannot && !a.remote {
			// This program cannot read the clipboard, and the server on the same computer may have what it takes.
			_, theirs := give(&agentv1.AttachRequest{Clipboard: true})
			if theirs == nil {
				return gained{}, link.Outcome{}, nil
			}
			err = theirs
		}
		if err == nil {
			_, err = give(&agentv1.AttachRequest{Kind: "image", Data: image, Name: "clipboard.png"})
		} else if a.from == pasting {
			if text, failed := read(ctx); failed == nil && text != "" {
				return gained{paste: text}, link.Outcome{}, nil
			}
		}
		return gained{}, link.Outcome{}, err
	case picture:
		_, err := give(&agentv1.AttachRequest{DataUrl: a.text})
		return gained{}, link.Outcome{}, err
	case pages:
		r, err := request(a.text, a.remote)
		if err != nil {
			return gained{}, link.Outcome{}, err
		}
		r.Pages = a.pages
		done, err := give(r)
		if err != nil {
			return gained{}, link.Outcome{}, err
		}
		for _, id := range strings.Fields(a.old) {
			if _, err := agent.Detach(ctx, &agentv1.DetachRequest{SessionId: a.id, Profile: profile, Id: id}); err != nil {
				return gained{}, link.Outcome{}, err
			}
		}
		return gained{}, link.Outcome{Tone: link.Note, Said: done.GetNote()}, nil
	}
	if a.remote {
		if here := filedrop.Detect(a.text, ""); here != nil && len(here.Files) > 0 {
			return sendFiles(a, here, give)
		}
	}
	return drop(ctx, w, profile, a, give)
}

// drop has the server find the paths a text starts with. It takes the images at once, and the other files are attached when the text is
// nothing but paths, so a sentence that starts with a path stays a sentence.
func drop(ctx context.Context, w *icebath.Client, profile string, a attaching, give func(*agentv1.AttachRequest) (*agentv1.AttachResponse, error)) (gained, link.Outcome, error) {
	found, err := agentv1connect.NewAgentServiceClient(link.ConnOf(ctx, w)).DetectDrop(ctx, &agentv1.DetectDropRequest{SessionId: a.id, Profile: profile, Text: a.text, RequestId: rand.Text()})
	if err != nil || !found.GetMatched() {
		return gained{}, link.Outcome{}, err
	}
	rest := behind(a.text, found.GetText())
	got := gained{paths: map[string]string{}}
	var notes []string
	taken := false
	for _, f := range found.GetFiles() {
		switch {
		case f.GetStaged() != nil:
			taken = true
			got.ids = append(got.ids, f.GetStaged().GetId())
		case rest == "":
			done, err := give(&agentv1.AttachRequest{Path: quoted(f.GetPath())})
			if err != nil {
				notes = append(notes, link.Sentence(err))
				continue
			}
			taken = true
			got.paths[f.GetName()] = f.GetPath()
			if done.GetNote() != "" {
				notes = append(notes, done.GetNote())
			}
		default:
			return got, link.Outcome{}, nil
		}
	}
	put := rest
	for _, r := range found.GetRefused() {
		if info, err := os.Stat(r.GetPath()); err == nil && info.IsDir() && !a.remote && rest == "" {
			at, err := referencesv1connect.NewReferencesServiceClient(link.ConnOf(ctx, w)).Reference(ctx, &referencesv1.ReferenceRequest{Path: r.GetPath(), Folder: true})
			if err != nil {
				return got, link.Outcome{}, err
			}
			put, taken = strings.TrimSpace(put+" "+at.GetText())+" ", true
			continue
		}
		if rest == "" || taken {
			notes = append(notes, r.GetPath()+" was not attached. "+r.GetReason())
		}
	}
	if taken {
		got.swaps = [][2]string{{a.text, put}}
	}
	return got, noted(notes, taken), nil
}

// sendFiles sends the bytes of files on this computer to a server that cannot read them.
func sendFiles(a attaching, here *filedrop.Drop, give func(*agentv1.AttachRequest) (*agentv1.AttachResponse, error)) (gained, link.Outcome, error) {
	rest := strings.TrimSpace(here.Rest)
	got := gained{paths: map[string]string{}}
	var notes []string
	taken := false
	for _, f := range here.Files {
		if !f.Image && rest != "" {
			continue
		}
		r, err := request(f.Path, true)
		var done *agentv1.AttachResponse
		if err == nil {
			done, err = give(r)
		}
		if err != nil {
			notes = append(notes, filepath.Base(f.Path)+" was not attached. "+link.Sentence(err))
			continue
		}
		taken = true
		got.paths[filepath.Base(f.Path)] = f.Path
		if done.GetNote() != "" {
			notes = append(notes, done.GetNote())
		}
	}
	for _, r := range here.Refused {
		notes = append(notes, r.Path+" was not attached. "+r.Err.Error())
	}
	if taken {
		got.swaps = [][2]string{{a.text, rest}}
	}
	return got, noted(notes, taken), nil
}

// noted returns the outcome of an attachment with what the server said about it.
func noted(notes []string, taken bool) link.Outcome {
	out := link.Outcome{Said: strings.Join(notes, "\n")}
	switch {
	case len(notes) > 0 && taken:
		out.Tone = link.Warned
	case len(notes) > 0:
		out.Tone = link.Broke
	}
	return out
}

// request returns what attaches the file at path: its path for a server on this computer, else its bytes.
func request(path string, remote bool) (*agentv1.AttachRequest, error) {
	if !remote {
		return &agentv1.AttachRequest{Path: quoted(path)}, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("The file cannot be read on this computer: %w", err)
	}
	if info.Size() > readMost {
		return nil, fmt.Errorf("The file is larger than the server takes from another computer. Copy it to the server and attach it by its path there.")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("The file cannot be read on this computer: %w", err)
	}
	return &agentv1.AttachRequest{Data: data, Name: filepath.Base(path)}, nil
}

// behind returns the words that followed the paths in text, given what the server put in place of the paths.
func behind(text, put string) string {
	text = strings.TrimSpace(text)
	n := 0
	for n < len(text) && n < len(put) && text[len(text)-1-n] == put[len(put)-1-n] {
		n++
	}
	if n == len(put) || n > 0 && put[len(put)-1-n] == '\n' {
		return put[len(put)-n:]
	}
	return ""
}

// quoted writes a path the way a shell reads it back, as it is when nothing in it needs quotes.
func quoted(path string) string {
	if !strings.ContainsFunc(path, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("/._-+,:@%", r)
	}) {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// blocked is why this program cannot read images from the clipboard at all.
type blocked struct{ error }

// onClipboard returns the image on this computer's clipboard as a PNG.
func onClipboard(ctx context.Context) ([]byte, error) {
	sys := clipimage.Here()
	if err := clipimage.Blocker(sys, clipimage.Installed); err != nil {
		if missing, ok := errors.AsType[*clipimage.Missing](err); ok {
			err = errors.New(missing.Error() + " " + missing.Remedy())
		}
		return nil, &blocked{err}
	}
	image, err := clipimage.Read(ctx, sys, clipimage.Run)
	if errors.Is(err, clipimage.ErrNone) && clipimage.Has(ctx, sys, clipimage.Run) {
		err = clipimage.ErrUnread
	}
	return image.PNG, err
}

// chip is an attachment as it shows: one image, one file, or the pages of one PDF.
type chip struct {
	ids         []string
	name, about string
	document    string // The name of the PDF the pages are from.
}

func chipsOf(size func(float64) string, staged []*agentv1.Staged) []chip {
	var all []chip
	at := map[string]int{}
	for _, s := range staged {
		if s.GetDocument() == "" {
			all = append(all, chip{ids: []string{s.GetId()}, name: s.GetName(), about: size(float64(s.GetSize()))})
			continue
		}
		i, has := at[s.GetDocument()]
		if !has {
			i = len(all)
			at[s.GetDocument()] = i
			all = append(all, chip{name: s.GetDocument(), document: s.GetDocument(), about: fmt.Sprintf("page %d", s.GetPage())})
		} else {
			first, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(all[i].about, "pages "), "page "), " ")
			all[i].about = fmt.Sprintf("pages %s to %d", first, s.GetPage())
		}
		all[i].ids = append(all[i].ids, s.GetId())
	}
	return all
}

// carry returns the text a message goes out with, given what is attached. A file is read through its reference in the text, and an image
// needs some words to go with.
func carry(text string, staged []*agentv1.Staged) string {
	var names []string
	for _, s := range staged {
		switch ref := s.GetReference(); {
		case ref != "" && !strings.Contains(text, ref):
			text = strings.TrimSpace(text + "\n" + ref)
		case ref == "" && s.GetDocument() != "" && !slices.Contains(names, s.GetDocument()):
			names = append(names, s.GetDocument())
		case ref == "" && s.GetDocument() == "":
			names = append(names, s.GetName())
		}
	}
	if strings.TrimSpace(text) != "" {
		return text
	}
	return "[User attached: " + strings.Join(names, ", ") + "]"
}

type chipsProps struct {
	chat   thread.Chat
	chips  []chip
	attach attachments
	detach link.Doing[string, struct{}]
}

// chipsView shows what goes along with the next message. Each one is a button that takes it off again.
var chipsView = component.New(func(c *state.Ctx, p chipsProps) element.Node {
	document, choose := state.UseState(c, "")
	spec, setSpec := state.UseState(c, "")
	var nodes []element.Node
	for _, a := range p.chips {
		ids := strings.Join(a.ids, " ")
		off := func() {
			p.detach.Run(ids)
			p.chat.Field.Current.Focus()
		}
		label := component.Row(component.Props{Gap: 1, MinWidth: style.Zero}, component.Text(a.name, ui.Line, style.Style{MaxWidth: 32}), ui.Quiet(a.about, ui.Line), ui.Quiet("✕", ui.Line))
		on, going := p.detach.On()
		nodes = append(nodes, component.Button(component.ButtonProps{Key: ids, Tooltip: "Take " + a.name + " off the message", FlexShrink: style.Off,
			State: style.Busy.If(going && on == ids), OnClick: func(*event.MouseEvent) { off() },
			OnKeyDown: func(ev *event.KeyEvent) {
				if ev.Matches("backspace") || ev.Matches("delete") {
					ev.PreventDefault()
					off()
				}
			}}, label))
		if p.attach.paths[a.document] == "" {
			continue
		}
		if document == a.document {
			nodes = append(nodes, component.Input(component.InputProps{TextField: component.TextField{Placeholder: "Pages, such as 2-5", OnSubmit: func(string) {
				p.attach.add(attaching{from: pages, text: p.attach.paths[a.document], pages: spec, old: ids})
				choose("")
				p.chat.Field.Current.Focus()
			}, Field: component.Field[string]{Props: component.Props{Key: "pages" + ids, Label: "Pages of " + a.name, Width: 22, AutoFocus: true,
				OnKeyDown: func(ev *event.KeyEvent) {
					if ev.Matches("esc") {
						ev.PreventDefault()
						ev.StopPropagation()
						choose("")
						p.chat.Field.Current.Focus()
					}
				}}, Value: state.Bind(spec, setSpec)}}}))
			continue
		}
		nodes = append(nodes, component.Button(component.ButtonProps{Key: "choose" + ids, Label: "Pages", Tooltip: "Attach other pages of this PDF", FlexShrink: style.Off,
			OnClick: func(*event.MouseEvent) { setSpec(""); choose(a.document) }}))
	}
	if p.attach.busy {
		nodes = append(nodes, component.Spinner(component.SpinnerProps{Label: "Attaching"}))
	}
	return component.Row(component.Props{Label: "Attachments", Role: "group", ColumnGap: 1, RowGap: style.Zero, FlexWrap: style.On, FlexShrink: style.Off, AlignItems: style.Center}, nodes...)
})
