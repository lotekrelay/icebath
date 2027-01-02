package tui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	connect "connectrpc.com/connect/v2"
	icebath "github.com/lotekrelay/icebath-server/v2"
	"github.com/lotekrelay/icebath-server/v2/pkg/clipimage"
	"github.com/lotekrelay/icebath-server/v2/pkg/filedrop"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	referencesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/references/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// maxInlineAttachment is the server's limit for files sent as bytes.
const maxInlineAttachment = 256 << 20

// queuedEdit is the queued message loaded in the composer, with the draft it replaced.
type queuedEdit struct {
	SessionID string
	ID        string
	Draft     string
}

// composerTools holds the shell side of completion, attachments, the message queue, and workspace files.
type composerTools struct {
	r      *rt.Runtime
	sess   rt.SessionSnapshot
	text   state.Binding[string]
	latest *state.RefObject[string]
	notice func(string)

	edit         queuedEdit
	setEdit      func(queuedEdit)
	attachOpen   bool
	setAttach    func(bool)
	filesOpen    bool
	setFiles     func(bool)
	clearOpen    bool
	setClearOpen func(bool)
}

func useComposerTools(c *state.Ctx, r *rt.Runtime, text state.Binding[string]) *composerTools {
	ct := &composerTools{r: r, sess: state.Use(c, r.SessionStore), text: text, latest: state.UseRef(c, ""), notice: func(string) {}}
	ct.latest.Current = text.Get()
	ct.edit, ct.setEdit = state.UseState(c, queuedEdit{})
	ct.attachOpen, ct.setAttach = state.UseState(c, false)
	ct.filesOpen, ct.setFiles = state.UseState(c, false)
	ct.clearOpen, ct.setClearOpen = state.UseState(c, false)
	return ct
}

func (ct *composerTools) commands(openChat func()) []component.Command {
	return []component.Command{
		{
			Item: component.Item{ID: "attach-file", Label: "Attach file", Group: "Session"},
			Run:  func() { openChat(); ct.setAttach(true) },
		},
		{
			Item: component.Item{ID: "attach-clipboard", Label: "Attach clipboard image", Group: "Session"},
			Run:  func() { openChat(); ct.attachClipboard() },
		},
		{
			Item: component.Item{ID: "workspace-files", Label: "Workspace files", Group: "Session"},
			Run:  func() { ct.setFiles(true) },
		},
	}
}

func (ct *composerTools) props(history []string) chat.ComposeProps {
	p := chat.ComposeProps{
		OnComplete:  ct.complete,
		OnDropText:  ct.dropText,
		OnLongPaste: ct.longPaste,
		OnEditStart: ct.startEdit,
		OnEditSave:  ct.saveEdit,
		OnEditCancel: func() {
			ct.text.Set(ct.edit.Draft)
			ct.setEdit(queuedEdit{})
		},
		OnMoveQueued: ct.moveQueued,
		OnSendHeld:   ct.sendHeld,
		OnClearQueue: func() { ct.setClearOpen(true) },
		OnDetach:     ct.detach,
		OnDetachAll:  func() { ct.detach(nil) },
		History:      history,
	}
	if ct.edit.SessionID == ct.sess.SessionID {
		p.EditingID = ct.edit.ID
	}
	return p
}

// closeOverlay closes any open composer dialog or cancels an active queue-item edit.
func (ct *composerTools) closeOverlay() bool {
	if ct.clearOpen {
		ct.setClearOpen(false)
		return true
	}
	if ct.attachOpen {
		ct.setAttach(false)
		return true
	}
	if ct.filesOpen {
		ct.setFiles(false)
		return true
	}
	if ct.edit.ID != "" && ct.edit.SessionID == ct.sess.SessionID {
		ct.text.Set(ct.edit.Draft)
		ct.setEdit(queuedEdit{})
		return true
	}
	return false
}

func (ct *composerTools) overlays(t style.Theme) []element.Node {
	var out []element.Node
	if ct.attachOpen {
		out = append(out, engines.AttachDialog(engines.AttachDialogProps{
			Runtime:  ct.r,
			Folder:   ct.r.CWD(),
			OnAttach: ct.attachFile,
			OnClose:  func() { ct.setAttach(false) },
		}))
	}
	if ct.filesOpen {
		out = append(out, engines.WorkspaceDialog(engines.WorkspaceDialogProps{
			Runtime:           ct.r,
			SessionID:         ct.sess.SessionID,
			OnClose:           func() { ct.setFiles(false) },
			OnNotice:          ct.notice,
			OnInsert:          ct.insert,
			OnAttach: func(path, pages string) {
				go func() {
					bg, cancel := context.WithTimeout(ct.r.Ctx(), 15*time.Second)
					defer cancel()
					if err := ct.attachFile(bg, path, pages); err != nil {
						ct.notice(rt.DescribeError(err).Message)
					}
				}()
			},
			OnAttachClipboard: ct.attachClipboard,
		}))
	}
	if ct.clearOpen {
		out = append(out, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "queue-clear-dialog",
			Title:        "Clear the queue?",
			Message:      "This removes all queued messages without sending them.",
			ConfirmLabel: "Clear all",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { ct.setClearOpen(false) },
			OnConfirm:    func() { ct.setClearOpen(false); ct.clearQueue() },
		}))
	}
	return out
}

// insert appends txt to the message in the composer.
func (ct *composerTools) insert(txt string) {
	cur := ct.latest.Current
	if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
		cur += " "
	}
	ct.text.Set(cur + txt + " ")
}

// complete answers the composer's completion popover.
func (ct *composerTools) complete(ctx context.Context, ask chat.CompletionAsk) (chat.Completion, error) {
	svcs := ct.r.Services()
	if svcs == nil || svcs.Slash == nil || svcs.References == nil {
		return chat.Completion{}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var out chat.Completion
	switch ask.Kind {
	case chat.CompletionPreview:
		var err error
		out.Preview, err = ct.preview(ctx, ask.Word)
		return out, err
	case chat.CompletionReference:
		resp, err := svcs.References.Complete(ctx, &referencesv1.CompleteRequest{SessionId: ct.sess.SessionID, Word: ask.Word, Directory: ct.r.CWD()})
		if err != nil {
			return out, err
		}
		for _, o := range resp.GetOffers() {
			label := o.GetDisplay()
			if label == "" {
				label = o.GetText()
			}
			out.Offers = append(out.Offers, chat.CompletionOffer{Text: o.GetText(), Label: label, Detail: o.GetMeta()})
		}
		return out, nil
	case chat.CompletionSlash:
		resp, err := svcs.Slash.Complete(ctx, &slashv1.CompleteRequest{Line: ask.Word, Session: ct.sess.SessionID, Folder: ct.r.CWD(), Surface: icebath.KindTUI})
		if err != nil {
			return out, err
		}
		// The server counts From in runes.
		out.From = len(string([]rune(ask.Word)[:min(int(resp.GetFrom()), len([]rune(ask.Word)))]))
		picks := false
		seen := map[string]bool{}
		for _, o := range resp.GetOffers() {
			if seen[o.GetShown()] {
				continue
			}
			seen[o.GetShown()] = true
			picks = picks || o.GetText() != ""
			out.Offers = append(out.Offers, chat.CompletionOffer{Text: o.GetText(), Label: o.GetShown(), Detail: o.GetAbout(), Hint: o.GetText() == ""})
		}
		if picks {
			return out, nil
		}
	}
	// With nothing to list, offer the single best continuation, such as an earlier message.
	sug, err := svcs.Slash.Suggest(ctx, &slashv1.SuggestRequest{Line: ask.Word, Session: ct.sess.SessionID, Folder: ct.r.CWD(), Surface: icebath.KindTUI})
	if err == nil && sug.GetSuffix() != "" {
		detail := ""
		if sug.GetSource() == "history" {
			detail = "Earlier message"
		}
		full := ask.Word + sug.GetSuffix()
		out.Offers = append(out.Offers, chat.CompletionOffer{Text: full[out.From:], Label: full[strings.LastIndex(ask.Word, "\n")+1:], Detail: detail})
	}
	return out, nil
}

// preview describes the pull request or issue a link or reference points to, or returns nil when it has no preview.
func (ct *composerTools) preview(ctx context.Context, link string) (*chat.ReferencePreview, error) {
	refs := ct.r.Services().References
	card, err := refs.Preview(ctx, &referencesv1.PreviewRequest{Link: link})
	if err != nil {
		if connect.CodeOf(err) == connect.CodeInvalidArgument || ctx.Err() != nil {
			return nil, err
		}
		return &chat.ReferencePreview{Name: "No preview", Detail: rt.DescribeError(err).Message}, nil
	}
	out := &chat.ReferencePreview{Name: card.GetName(), State: card.GetState(), Title: card.GetTitle(),
		Excerpt: strings.Join(strings.Fields(card.GetExcerpt()), " "), Reference: card.GetReference()}
	switch card.GetStage() {
	case referencesv1.Stage_STAGE_ACTIVE:
		out.Tone = style.Primary
	case referencesv1.Stage_STAGE_DONE:
		out.Tone = style.Success
	case referencesv1.Stage_STAGE_DROPPED:
		out.Tone = style.Danger
	}
	var facts []string
	add := func(prefix, v string) {
		if v != "" {
			facts = append(facts, prefix+v)
		}
	}
	switch card.GetKind() {
	case "pull_request":
		if pr, err := refs.PullRequest(ctx, &referencesv1.PullRequestRequest{Link: card.GetUrl()}); err == nil {
			add("by ", pr.GetAuthor())
			if pr.GetHeadRef() != "" {
				add("", pr.GetHeadRef()+" → "+pr.GetBaseRef())
			}
			if pr.Additions != nil && pr.Deletions != nil {
				add("", fmt.Sprintf("+%d -%d", pr.GetAdditions(), pr.GetDeletions()))
			}
			if pr.ChangedFiles != nil {
				unit := " files"
				if pr.GetChangedFiles() == 1 {
					unit = " file"
				}
				add("", fmt.Sprint(pr.GetChangedFiles())+unit)
			}
		}
	case "issue":
		if is, err := refs.Issue(ctx, &referencesv1.IssueRequest{Link: card.GetUrl()}); err == nil {
			add("", is.GetPriorityLabel())
			add("", is.GetTeamName())
			add("", is.GetProjectName())
			add("assigned to ", is.GetAssignee())
			for _, l := range is.GetLabels() {
				add("", l.GetName())
			}
		}
	}
	if len(facts) == 0 {
		for _, f := range card.GetFacts() {
			add(f.GetTitle()+" ", f.GetValue())
		}
	}
	if card.GetStale() {
		facts = append(facts, "cached")
	}
	out.Detail = strings.Join(facts, " · ")
	return out, nil
}

// ensureSession returns the open session, or creates one in the working directory for attachments to belong to.
func (ct *composerTools) ensureSession(ctx context.Context) (string, error) {
	if sid := ct.r.ActiveSessionID(); sid != "" {
		return sid, nil
	}
	svcs, cli := ct.r.Services(), ct.r.Client()
	if svcs == nil || svcs.Sessions == nil || cli == nil {
		return "", errors.New("Disconnected from server")
	}
	req := &sessionsv1.CreateRequest{Directory: ct.r.CWD(), Source: icebath.KindTUI, RequestId: rand.Text()}
	if env, err := cli.Environment(ctx, ""); err == nil && env != nil {
		env.Create(req)
	}
	resp, err := svcs.Sessions.Create(ctx, req)
	if err != nil {
		return "", err
	}
	sid := resp.GetSession().GetId()
	ct.r.OpenSession(sid)
	go ct.r.RefreshSessions()
	return sid, nil
}

// attach stages one file of this computer: by path when the server runs here, else as bytes.
func (ct *composerTools) attach(ctx context.Context, sid, path, pages string) (*agentv1.AttachResponse, error) {
	req := &agentv1.AttachRequest{SessionId: sid, Pages: pages, RequestId: rand.Text()}
	if ct.r.ShellStore.Get().Local {
		req.Path = quotePath(path)
	} else {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New(filepath.Base(path) + " is not a regular file.")
		}
		if info.Size() > maxInlineAttachment {
			return nil, fmt.Errorf("%s is over the %s limit for remote servers.", filepath.Base(path), kit.FormatBytes(maxInlineAttachment))
		}
		if req.Data, err = os.ReadFile(path); err != nil {
			return nil, err
		}
		req.Name = filepath.Base(path)
	}
	return ct.r.Services().Agent.Attach(ctx, req)
}

// quotePath writes a path so the server reads it as one token.
func quotePath(path string) string {
	if strings.Contains(path, "'") {
		return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
	}
	return "'" + path + "'"
}

// attachFile stages the typed path for the attach dialog. A folder is added to the message as a reference.
func (ct *composerTools) attachFile(ctx context.Context, typed, pages string) error {
	typed = strings.TrimSpace(typed)
	path := typed
	if !filedrop.Looks(typed) && !filepath.IsAbs(typed) {
		path = filepath.Join(ct.r.CWD(), typed)
	}
	found := filedrop.Detect(path, ct.r.CWD())
	if found == nil {
		found = filedrop.Detect(quotePath(path), ct.r.CWD())
	}
	switch {
	case found != nil && len(found.Files) > 0:
		path = found.Files[0].Path
	case found != nil && len(found.Refused) > 0 && errors.Is(found.Refused[0].Err, filedrop.ErrFolder):
		return ct.insertFolder(ctx, found.Refused[0].Path)
	case found != nil && len(found.Refused) > 0:
		return found.Refused[0].Err
	default:
		return errors.New("File not found: " + typed)
	}
	sid, err := ct.ensureSession(ctx)
	if err != nil {
		return err
	}
	resp, err := ct.attach(ctx, sid, path, pages)
	if err != nil {
		return err
	}
	ct.notice(resp.GetNote())
	return nil
}

func (ct *composerTools) insertFolder(ctx context.Context, path string) error {
	if !ct.r.ShellStore.Get().Local {
		return errors.New("Folders on this computer can't be attached to a remote server.")
	}
	resp, err := ct.r.Services().References.Reference(ctx, &referencesv1.ReferenceRequest{Path: path, Folder: true})
	if err != nil {
		return err
	}
	ct.insert(resp.GetText())
	return nil
}

// attachClipboard stages the clipboard image of this computer.
func (ct *composerTools) attachClipboard() {
	go func() {
		bg, cancel := context.WithTimeout(ct.r.Ctx(), 30*time.Second)
		defer cancel()
		req := &agentv1.AttachRequest{RequestId: rand.Text()}
		if ct.r.ShellStore.Get().Local {
			req.Clipboard = true
		} else {
			img, err := clipimage.Read(bg, clipimage.Here(), clipimage.Run)
			if err != nil {
				ct.notice(err.Error())
				return
			}
			req.Kind, req.Name, req.Data = "image", "clipboard.png", img.PNG
		}
		sid, err := ct.ensureSession(bg)
		if err == nil {
			req.SessionId = sid
			_, err = ct.r.Services().Agent.Attach(bg, req)
		}
		if err != nil {
			ct.notice(rt.DescribeError(err).Message)
		}
	}()
}

// dropText stages the files whose paths were pasted or dropped at the start of the message.
// A paste is large when it takes a quarter of the context left, or 100k characters when the context size is unknown.
const (
	largePasteShare = 0.25
	largePasteChars = 100_000
)

// longPaste stores a large paste as a file on the server and inserts the server's placeholder in its place.
func (ct *composerTools) longPaste(pasted string, insert func(string)) bool {
	svcs := ct.r.Services()
	if svcs == nil || svcs.Profiles == nil {
		return false
	}
	chars := utf8.RuneCountInString(pasted)
	large := chars > largePasteChars
	if sess := ct.r.SessionStore.Get(); sess.ContextMax > 0 {
		left := max(sess.ContextMax-sess.ContextUse, 1)
		large = float64(chars)/4 > largePasteShare*float64(left)
	}
	if !large {
		return false
	}
	origSID := ct.r.ActiveSessionID()
	origDraft := ct.latest.Current
	go func() {
		bg, cancel := context.WithTimeout(ct.r.Ctx(), 15*time.Second)
		defer cancel()
		resp, err := svcs.Profiles.CollapsePaste(bg, &profilev1.CollapsePasteRequest{Text: pasted, RequestId: rand.Text()})
		// Abort inserting if the user switched sessions or cleared the composer while CollapsePaste was in flight.
		if ct.r.ActiveSessionID() != origSID || (origDraft != "" && ct.latest.Current == "") {
			return
		}
		if err != nil {
			insert(pasted)
			ct.notice(rt.DescribeError(err).Message)
			return
		}
		if resp.GetPlaceholder() == "" {
			insert(pasted)
			return
		}
		insert(resp.GetPlaceholder())
		ct.notice(fmt.Sprintf("Saved %d-line paste as a file", resp.GetLines()))
	}()
	return true
}

func (ct *composerTools) dropText(pasted string) {
	found := filedrop.Detect(pasted, ct.r.CWD())
	if found == nil {
		return
	}
	origSID := ct.r.ActiveSessionID()
	go func() {
		bg, cancel := context.WithTimeout(ct.r.Ctx(), 60*time.Second)
		defer cancel()
		expectedSID := origSID
		replace := func(with string) {
			if ct.r.ActiveSessionID() != expectedSID {
				return
			}
			trimmed := strings.TrimRight(pasted, "\r\n")
			cur := ct.latest.Current
			if rest, ok := strings.CutPrefix(cur, trimmed); ok {
				ct.text.Set(with + strings.TrimLeft(rest, "\r\n"))
			}
		}
		rest := strings.TrimSpace(found.Rest)
		if rest == "" && len(found.Files) == 0 && len(found.Refused) == 1 {
			ref := found.Refused[0]
			if errors.Is(ref.Err, filedrop.ErrFolder) {
				replace("")
				if ct.r.ActiveSessionID() == expectedSID {
					ct.latest.Current = ""
					if err := ct.insertFolder(bg, ref.Path); err != nil {
						ct.notice(rt.DescribeError(err).Message)
					}
				}
			}
			return
		}
		if len(found.Files) == 0 {
			return
		}
		sid, err := ct.ensureSession(bg)
		if err != nil {
			ct.notice(rt.DescribeError(err).Message)
			return
		}
		expectedSID = sid
		// The server stages the images itself. Other files are attached only when the text is nothing but paths.
		var paths, refused []string
		staged := 0
		if ct.r.ShellStore.Get().Local {
			resp, err := ct.r.Services().Agent.DetectDrop(bg, &agentv1.DetectDropRequest{SessionId: sid, Text: pasted, RequestId: rand.Text()})
			if err != nil {
				ct.notice(rt.DescribeError(err).Message)
				return
			}
			for _, f := range resp.GetFiles() {
				if f.GetStaged() != nil {
					staged++
				} else {
					paths = append(paths, f.GetPath())
				}
			}
			for _, ref := range resp.GetRefused() {
				refused = append(refused, filepath.Base(ref.GetPath())+": "+ref.GetReason())
			}
		} else {
			for _, f := range found.Files {
				if f.Image || rest == "" {
					paths = append(paths, f.Path)
				}
			}
			for _, ref := range found.Refused {
				refused = append(refused, filepath.Base(ref.Path)+": "+ref.Err.Error())
			}
		}
		if rest == "" || !ct.r.ShellStore.Get().Local {
			for _, path := range paths {
				resp, err := ct.attach(bg, sid, path, "")
				if err != nil {
					refused = append(refused, filepath.Base(path)+": "+rt.DescribeError(err).Message)
					continue
				}
				staged++
				ct.notice(resp.GetNote())
			}
		}
		if staged > 0 {
			replace(rest)
		}
		if staged > 0 || rest == "" {
			ct.notice(strings.Join(refused, "\n"))
		}
	}()
}

// detach removes the staged attachments with ids, or every one when ids is empty.
func (ct *composerTools) detach(ids []string) {
	ct.agentCall(func(ctx context.Context, sid string) (string, error) {
		agent := ct.r.Services().Agent
		if len(ids) == 0 {
			_, err := agent.Detach(ctx, &agentv1.DetachRequest{SessionId: sid, All: true})
			return "", err
		}
		for _, id := range ids {
			if _, err := agent.Detach(ctx, &agentv1.DetachRequest{SessionId: sid, Id: id}); err != nil {
				return "", err
			}
		}
		return "", nil
	})
}

func (ct *composerTools) startEdit(id, txt string) {
	draft := ct.latest.Current
	if ct.edit.ID != "" && ct.edit.SessionID == ct.sess.SessionID {
		draft = ct.edit.Draft
	}
	ct.setEdit(queuedEdit{SessionID: ct.sess.SessionID, ID: id, Draft: draft})
	ct.text.Set(txt)
}

func (ct *composerTools) saveEdit(id, txt string) {
	edit := ct.edit
	ct.agentCall(func(ctx context.Context, sid string) (string, error) {
		_, err := ct.r.Services().Agent.EditQueued(ctx, &agentv1.EditQueuedRequest{SessionId: sid, Id: id, Text: txt})
		if err != nil {
			// The agent may have read the message already. The text stays in the composer to send as a new one.
			if strings.TrimSpace(txt) != "" {
				ct.setEdit(queuedEdit{})
			}
			return "", err
		}
		ct.setEdit(queuedEdit{})
		ct.text.Set(edit.Draft)
		return "", nil
	})
}

func (ct *composerTools) moveQueued(id string, to int) {
	ct.agentCall(func(ctx context.Context, sid string) (string, error) {
		_, err := ct.r.Services().Agent.MoveQueued(ctx, &agentv1.MoveQueuedRequest{SessionId: sid, Id: id, To: int32(to)})
		return "", err
	})
}

func (ct *composerTools) sendHeld() {
	ct.agentCall(func(ctx context.Context, sid string) (string, error) {
		_, err := ct.r.Services().Agent.ReleaseQueue(ctx, &agentv1.ReleaseQueueRequest{SessionId: sid, RequestId: rand.Text()})
		return "", err
	})
}

func (ct *composerTools) clearQueue() {
	ct.agentCall(func(ctx context.Context, sid string) (string, error) {
		resp, err := ct.r.Services().Agent.ClearQueue(ctx, &agentv1.ClearQueueRequest{SessionId: sid})
		return resp.GetSaid(), err
	})
}

// agentCall runs one call for the open session and shows the server's sentence. A change the strip above the composer
// already shows returns none, since a notice would cover its buttons.
func (ct *composerTools) agentCall(call func(ctx context.Context, sid string) (string, error)) {
	svcs := ct.r.Services()
	sid := ct.sess.SessionID
	if svcs == nil || svcs.Agent == nil || sid == "" {
		return
	}
	go func() {
		bg, cancel := context.WithTimeout(ct.r.Ctx(), 10*time.Second)
		defer cancel()
		said, err := call(bg, sid)
		if err != nil {
			said = rt.DescribeError(err).Message
		}
		ct.notice(said)
	}()
}
