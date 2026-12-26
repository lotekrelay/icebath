package core

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/lotekrelay/icebath/v2/pkg/clipimage"
	agentv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// attachLimit is the size limit in bytes for uploading a file to a remote server.
const attachLimit = 20 << 20

// textsKept is the maximum number of staged attachment descriptions cached in memory.
const textsKept = 128

// stagedTexts caches staged attachment text keyed by attachment ID, bounded to textsKept entries.
type stagedTexts struct {
	mu    sync.Mutex
	byID  map[string]string
	order []string
}

func (s *stagedTexts) set(id, text string) {
	if id == "" || text == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byID == nil {
		s.byID = make(map[string]string, 16)
	}
	if _, exists := s.byID[id]; !exists {
		if len(s.order) >= textsKept {
			delete(s.byID, s.order[0])
			s.order = s.order[1:]
		}
		s.order = append(s.order, id)
	}
	s.byID[id] = text
}

func (s *stagedTexts) get(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.byID[id]
}

// ensure returns the shown session's ID, and gives a conversation that has no session yet the session its first message would
// have created, since an attachment is staged in a session.
func (a *App) ensure(ctx context.Context) (string, error) {
	if id := a.Shown.Get().ID; id != "" {
		return id, nil
	}
	c := a.client.Load()
	if c == nil {
		return "", ErrOffline
	}
	a.mu.Lock()
	f := a.shown
	a.mu.Unlock()
	request := &sessionsv1.CreateRequest{Directory: a.Folder, RequestId: uuid.NewString()}
	if env, err := c.Environment(ctx, ""); err == nil {
		env.Create(request)
	}
	made, err := sessionsv1connect.NewSessionServiceClient(c.Conn()).Create(ctx, request)
	if err != nil {
		return "", err
	}
	id := made.GetSession().GetId()
	a.mu.Lock()
	same := a.shown == f
	a.mu.Unlock()
	shown := a.Shown.Get()
	if same && shown.ID == "" {
		a.open(id, shown.Unsent, shown.Lines)
	}
	return id, nil
}

// here reports whether the server reads this computer's files and clipboard itself: it runs in this process or is the settings
// folder's own server on this computer.
func (a *App) here() bool {
	reach := a.Link.Get().Reach
	return reach.Server == "" || reach.Local
}

// Attach stages the file at path for the next message: an image as an image, a PDF as its pages, and any other file as a
// reference. A server on another computer gets the file's bytes, since it cannot read the path.
func (a *App) Attach(ctx context.Context, path string) (*agentv1.AttachResponse, error) {
	id, err := a.ensure(ctx)
	if err != nil {
		return nil, err
	}
	request := &agentv1.AttachRequest{SessionId: id, Path: path, RequestId: uuid.NewString()}
	if !a.here() {
		w := a.Words.Get()
		info, err := os.Stat(path)
		if err != nil {
			return nil, fileReadError(w, err)
		}
		if info.IsDir() {
			return nil, errors.New(w.T("Folders cannot be attached to a remote session. Attach individual files instead."))
		}
		if info.Size() > attachLimit {
			return nil, errors.New(w.T("File exceeds the 20 MB limit for remote sessions."))
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fileReadError(w, err)
		}
		request.Path, request.Data, request.Name = "", data, filepath.Base(path)
	}
	return a.staged(Call(a, func(_ context.Context, conn Conn) (*agentv1.AttachResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Attach(ctx, request)
	}))
}

// fileReadError converts a local file-reading failure into a plain-English user message.
func fileReadError(w *lang.Language, err error) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return errors.New(w.T("File not found. Check the path and try again."))
	case errors.Is(err, os.ErrPermission):
		return errors.New(w.T("Permission denied while reading the file. Check its permissions and try again."))
	default:
		return errors.New(w.T("Could not read the file. Check the path and permissions, then try again."))
	}
}

// staged caches the server text for each staged attachment so attachment-only messages have fallback text.
func (a *App) staged(answer *agentv1.AttachResponse, err error) (*agentv1.AttachResponse, error) {
	if err != nil {
		return nil, err
	}
	for _, item := range answer.GetStaged() {
		a.texts.set(item.GetId(), answer.GetText())
	}
	return answer, nil
}

// AttachedText returns fallback message text for staged attachments sent without words.
func (a *App) AttachedText(staged []*agentv1.Staged) string {
	var lines []string
	for _, item := range staged {
		text := cmp.Or(a.texts.get(item.GetId()), item.GetReference(), item.GetName())
		if text != "" && (len(lines) == 0 || lines[len(lines)-1] != text) {
			lines = append(lines, text)
		}
	}
	return strings.Join(lines, "\n")
}

// AttachImage stages an image the user pasted as text, as a data URL, for the next message.
func (a *App) AttachImage(ctx context.Context, dataURL string) (*agentv1.AttachResponse, error) {
	id, err := a.ensure(ctx)
	if err != nil {
		return nil, err
	}
	return a.staged(Call(a, func(_ context.Context, conn Conn) (*agentv1.AttachResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Attach(ctx, &agentv1.AttachRequest{SessionId: id, Kind: "image", DataUrl: dataURL,
			RequestId: uuid.NewString()})
	}))
}

// PasteImage stages the image on this computer's clipboard for the next message. It returns clipimage.ErrNone when the clipboard
// has no image.
func (a *App) PasteImage(ctx context.Context) (*agentv1.AttachResponse, error) {
	sys := clipimage.Here()
	if err := clipimage.Blocker(sys, clipimage.Installed); err != nil {
		return nil, err
	}
	image, err := clipimage.Read(ctx, sys, clipimage.Run)
	if err != nil {
		return nil, err
	}
	id, err := a.ensure(ctx)
	if err != nil {
		return nil, err
	}
	return a.staged(Call(a, func(_ context.Context, conn Conn) (*agentv1.AttachResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).Attach(ctx, &agentv1.AttachRequest{SessionId: id, Kind: "image", Data: image.PNG,
			Name: "clipboard.png", RequestId: uuid.NewString()})
	}))
}

// Drop stages the images among the file paths that a file manager writes at the start of text when the user drops files on the
// terminal, and returns the text to keep in their place. It only asks a server that reads this computer's files.
func (a *App) Drop(ctx context.Context, text string) (*agentv1.DetectDropResponse, error) {
	if !a.here() {
		return &agentv1.DetectDropResponse{Text: text}, nil
	}
	id, err := a.ensure(ctx)
	if err != nil {
		return nil, err
	}
	return Call(a, func(_ context.Context, conn Conn) (*agentv1.DetectDropResponse, error) {
		return agentv1connect.NewAgentServiceClient(conn).DetectDrop(ctx, &agentv1.DetectDropRequest{SessionId: id, Text: text,
			RequestId: uuid.NewString()})
	})
}
