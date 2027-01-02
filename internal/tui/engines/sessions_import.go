package engines

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

const (
	sessionImportPage  = 25
	sessionPreviewPage = 20
)

// sessionSource names one session file, by the handle of a listed one or by its path on the server.
type sessionSource struct {
	Handle   string
	Path     string
	Importer string
}

type sessionImportState struct {
	Rev       uint64
	Loaded    bool
	Busy      bool
	Err       string
	Importers []*sessionsv1.Importer

	Listed     string // importer the sessions below belong to
	Folder     string
	Sessions   []*sessionsv1.Importable
	NextOffset int32
	Unreadable int32
	Imported   map[string]string // handle to session ID

	Source   *sessionSource
	SavedID  string // session ID of an earlier import of the source
	Preview  *sessionsv1.PreviewResponse
	Messages []*sessionsv1.Message
	Choices  []*sessionsv1.Importer
}

// SessionImportDialogProps configures the import dialog for sessions of other coding agents.
type SessionImportDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnOpen   func(id string)
	OnNotice func(string)
}

// SessionImportDialog lists, previews, and imports sessions other coding agents left on the server's computer.
var SessionImportDialog = component.New(func(c *state.Ctx, p SessionImportDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	storeRef := state.UseRef(c, state.NewStore(sessionImportState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	seqRef := state.UseRef[uint64](c, 0)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)
	path, setPath := state.UseState(c, "")
	fromFile, setFromFile := state.UseState(c, false)

	update := func(fn func(*sessionImportState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	cancelActive := func() {
		muRef.Current.Lock()
		fn := cancelRef.Current
		cancelRef.Current = nil
		muRef.Current.Unlock()
		if fn != nil {
			fn()
		}
	}
	run := func(call func(ctx context.Context, svcs *rt.Services) error) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Sessions == nil {
			update(func(s *sessionImportState) { s.Loaded, s.Err = true, "Disconnected from server" })
			return
		}
		cancelActive()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		muRef.Current.Lock()
		seqRef.Current++
		seq := seqRef.Current
		cancelRef.Current = cancel
		muRef.Current.Unlock()

		update(func(s *sessionImportState) { s.Busy, s.Err = true, "" })
		go func() {
			defer cancel()
			err := call(bg, svcs)
			muRef.Current.Lock()
			stale := seqRef.Current != seq || bg.Err() != nil
			muRef.Current.Unlock()
			if stale {
				return
			}
			update(func(s *sessionImportState) {
				s.Loaded, s.Busy = true, false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
				}
			})
		}()
	}

	list := func(ctx context.Context, svcs *rt.Services, importer string, offset int32) error {
		resp, err := svcs.Sessions.Importable(ctx, &sessionsv1.ImportableRequest{Importer: importer, Limit: sessionImportPage, Offset: offset})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		update(func(s *sessionImportState) {
			if offset == 0 {
				s.Listed, s.Sessions, s.Unreadable, s.NextOffset, s.Folder = importer, nil, 0, 0, ""
			}
			if err != nil || s.Listed != importer {
				return
			}
			s.Folder = resp.GetFolder()
			s.Sessions = append(append([]*sessionsv1.Importable(nil), s.Sessions...), resp.GetSessions()...)
			s.Unreadable += resp.GetUnreadable()
			s.NextOffset = resp.GetNextOffset()
		})
		return err
	}

	state.UseEffect(c, func() state.Cleanup {
		run(func(ctx context.Context, svcs *rt.Services) error {
			resp, err := svcs.Sessions.Importers(ctx, &sessionsv1.ImportersRequest{})
			if err != nil {
				return err
			}
			importers := resp.GetImporters()
			update(func(s *sessionImportState) { s.Importers = importers })
			if len(importers) == 0 {
				return nil
			}
			// Probe all importers concurrently (bounded) so large folders do not starve subsequent importers.
			type probeRes struct {
				resp *sessionsv1.ImportableResponse
				err  error
			}
			results := make([]probeRes, len(importers))
			var wg sync.WaitGroup
			sem := make(chan struct{}, 4)
			for i, imp := range importers {
				wg.Add(1)
				go func(idx int, name string) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					pCtx, pCancel := context.WithTimeout(ctx, 10*time.Second)
					defer pCancel()
					r, e := svcs.Sessions.Importable(pCtx, &sessionsv1.ImportableRequest{Importer: name, Limit: sessionImportPage, Offset: 0})
					results[idx] = probeRes{resp: r, err: e}
				}(i, imp.GetName())
			}
			wg.Wait()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			pick := 0
			for i, res := range results {
				if res.err == nil && len(res.resp.GetSessions()) > 0 {
					pick = i
					break
				}
			}
			chosen := importers[pick]
			chosenRes := results[pick]
			update(func(s *sessionImportState) {
				s.Listed = chosen.GetName()
				s.Sessions = nil
				s.Unreadable = 0
				s.NextOffset = 0
				s.Folder = ""
				if chosenRes.err == nil && chosenRes.resp != nil {
					s.Folder = chosenRes.resp.GetFolder()
					s.Sessions = append([]*sessionsv1.Importable(nil), chosenRes.resp.GetSessions()...)
					s.Unreadable = chosenRes.resp.GetUnreadable()
					s.NextOffset = chosenRes.resp.GetNextOffset()
				}
			})
			return chosenRes.err
		})
		return cancelActive
	}, state.On(p.Runtime))

	if fromFile {
		return ArchiveDialog(ArchiveDialogProps{
			Runtime: p.Runtime,
			Action:  ArchiveImportSessions,
			OnClose: func() { setFromFile(false) },
			OnDone: func(msg string) {
				p.OnNotice(msg)
				p.Runtime.RefreshSessions()
			},
		})
	}

	preview := func(src sessionSource, offset int32) {
		run(func(ctx context.Context, svcs *rt.Services) error {
			resp, err := svcs.Sessions.Preview(ctx, &sessionsv1.PreviewRequest{
				Handle: src.Handle, Path: src.Path, Importer: src.Importer, Offset: offset, Limit: sessionPreviewPage,
			})
			if err != nil {
				return err
			}
			update(func(s *sessionImportState) {
				s.Source = &src
				if len(resp.GetChoices()) > 0 {
					s.Choices, s.Preview, s.Messages = resp.GetChoices(), nil, nil
					return
				}
				if offset == 0 {
					s.Messages = nil
				}
				s.Choices, s.Preview, s.SavedID = nil, resp, resp.GetImported()
				s.Messages = append(append([]*sessionsv1.Message(nil), s.Messages...), resp.GetMessages()...)
			})
			return nil
		})
	}
	adopt := func(src sessionSource) {
		run(func(ctx context.Context, svcs *rt.Services) error {
			resp, err := svcs.Sessions.Adopt(ctx, &sessionsv1.AdoptRequest{Handle: src.Handle, Path: src.Path, Importer: src.Importer})
			if err != nil {
				return err
			}
			if len(resp.GetChoices()) > 0 {
				update(func(s *sessionImportState) { s.Source, s.Choices, s.Preview = &src, resp.GetChoices(), nil })
				return nil
			}
			update(func(s *sessionImportState) {
				if src.Handle != "" {
					next := map[string]string{src.Handle: resp.GetSessionId()}
					for k, v := range s.Imported {
						next[k] = v
					}
					s.Imported = next
				}
				s.SavedID = resp.GetSessionId()
			})
			p.Runtime.RefreshSessions()
			return nil
		})
	}
	open := func(id string) {
		p.OnClose()
		p.OnOpen(id)
	}
	back := func() {
		cancelActive()
		update(func(s *sessionImportState) {
			s.Busy, s.Source, s.Preview, s.Messages, s.Choices, s.Err = false, nil, nil, nil, nil, ""
		})
	}
	previewPath := func() {
		if v := strings.TrimSpace(path); v != "" {
			preview(sessionSource{Path: v}, 0)
		}
	}

	title, subtitle := "Import sessions", "Import from other coding agents"
	var subHeader element.Node
	var body []element.Node
	var footer element.Node
	viewKey := "loading"
	actions := []element.Node{kit.SecondaryBtn("sess-import-close", "Close", style.ToneAuto, p.OnClose)}
	if snap.Err != "" {
		body = append(body, sessionError(t, snap.Err))
	}

	switch {
	case !snap.Loaded:
		body = append(body, kit.LoadingRow(t, "Looking for sessions..."))

	case snap.Source != nil && len(snap.Choices) > 0:
		viewKey = "choices"
		subtitle = "Select the source agent for this file"
		src := *snap.Source
		var rows []element.Node
		for i, ch := range snap.Choices {
			if i > 0 {
				rows = append(rows, kit.Hairline(t, 1))
			}
			choice := ch
			rows = append(rows, kit.ListRow(t, choice.GetTitle(), "", choice.GetFolder(),
				kit.SecondaryBtn("sess-import-choice-"+choice.GetName(), "Select", style.Primary, func() {
					next := src
					next.Importer = choice.GetName()
					preview(next, 0)
				}),
			))
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...))
		actions = []element.Node{kit.SecondaryBtn("sess-import-back", "Back", style.ToneAuto, back)}

	case snap.Source != nil && snap.Preview != nil:
		viewKey = "preview"
		src, pv := *snap.Source, snap.Preview
		title = pv.GetTitle()
		if title == "" {
			title = filepath.Base(src.Path)
		}
		parts := []string{pv.GetImporter().GetTitle(), kit.Plural(int(pv.GetTotal()), "message", "messages")}
		if pv.GetModified() != nil {
			parts = append(parts, sessionTime(pv.GetModified().AsTime()))
		}
		if pv.GetDirectory() != "" {
			parts = append(parts, pv.GetDirectory())
		}
		subtitle = strings.Join(parts, " · ")
		msgCount := 0
		for i, m := range snap.Messages {
			if node := renderSessionMessage(t, m, nil); node != nil {
				if msgCount > 0 {
					body = append(body, kit.Hairline(t, 1))
				}
				msgCount++
				body = append(body, component.Box(component.Props{Key: fmt.Sprintf("preview-%d", i), Width: style.Full, FlexShrink: style.Off}, node))
			}
		}
		if shown := pv.GetOffset() + int32(len(pv.GetMessages())); shown < pv.GetTotal() {
			body = append(body, kit.PlainBtn("sess-import-preview-more", fmt.Sprintf("Load more (%d left)", pv.GetTotal()-shown), t.Primary, true, func() { preview(src, shown) }))
		}
		actions = []element.Node{kit.SecondaryBtn("sess-import-back", "Back", style.ToneAuto, back)}
		if id := snap.SavedID; id != "" {
			actions = append(actions, kit.PrimaryBtn("sess-import-open", "Open session", style.Primary, func() { open(id) }))
		} else {
			actions = append(actions, kit.PrimaryBtn("sess-import-adopt", "Import", style.Primary, func() { adopt(src) }))
		}

	default:
		viewKey = "list-" + snap.Listed
		var opts []kit.SegmentOption
		listed := ""
		for _, imp := range snap.Importers {
			opts = append(opts, kit.SegmentOption{Label: imp.GetTitle(), Value: imp.GetName()})
			if imp.GetName() == snap.Listed {
				listed = imp.GetTitle()
			}
		}
		if len(opts) > 0 {
			subHeader = kit.SegmentedBar("sess-import-agent", opts, snap.Listed, func(name string) {
				run(func(ctx context.Context, svcs *rt.Services) error { return list(ctx, svcs, name, 0) })
			})
		}
		if len(snap.Sessions) == 0 && !snap.Busy {
			hint := ""
			if snap.Folder != "" {
				hint = "Looked in " + snap.Folder
			}
			emptyTitle := "No sessions found"
			if strings.TrimSpace(listed) != "" {
				emptyTitle = "No " + listed + " sessions found"
			}
			body = append(body, kit.EmptyState(t, emptyTitle, hint, nil))
		}
		var rows []element.Node
		for i, s := range snap.Sessions {
			if i > 0 {
				rows = append(rows, kit.Hairline(t, 1))
			}
			item := s
			src := sessionSource{Handle: item.GetHandle(), Importer: snap.Listed}
			meta := kit.Plural(int(item.GetMessages()), "message", "messages")
			if item.GetModified() != nil {
				meta += " · " + sessionTime(item.GetModified().AsTime())
			}
			action := kit.SecondaryBtn(fmt.Sprintf("sess-import-add-%d", i), "Import", style.Primary, func() { adopt(src) })
			if id := snap.Imported[item.GetHandle()]; id != "" {
				action = kit.SecondaryBtn(fmt.Sprintf("sess-import-open-%d", i), "Open", style.ToneAuto, func() { open(id) })
			}
			desc := meta
			if item.GetDirectory() != "" {
				desc += " · " + item.GetDirectory()
			}
			rows = append(rows, kit.ListRow(t, item.GetTitle(), "", desc,
				kit.PlainBtn(fmt.Sprintf("sess-import-preview-%d", i), "Preview", t.FGSecondary, false, func() { preview(src, 0) }),
				action,
			))
		}
		if len(rows) > 0 {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, rows...))
		}
		if snap.NextOffset > 0 {
			next, agent := snap.NextOffset, snap.Listed
			body = append(body, kit.PlainBtn("sess-import-more", "Load more", t.Primary, true, func() {
				run(func(ctx context.Context, svcs *rt.Services) error { return list(ctx, svcs, agent, next) })
			}))
		}
		if snap.Unreadable > 0 {
			body = append(body, component.Text(fmt.Sprintf("%s skipped: empty or unreadable", kit.Plural(int(snap.Unreadable), "file", "files")), style.Style{FG: t.FGSecondary}))
		}
		body = append(body,
			kit.Hairline(t, 1),
			sessionInput(t, "sess-import-path", "Session file on the server", "/path/to/session.jsonl", state.Bind(path, setPath), false, snap.Busy, 0, previewPath),
		)
		if strings.TrimSpace(path) != "" {
			body = append(body, component.Row(component.Props{Width: style.Full, JustifyContent: style.End, FlexShrink: style.Off},
				kit.SecondaryBtn("sess-import-path-preview", "Preview file", style.ToneAuto, previewPath),
			))
		}
		footer = kit.PlainBtn("sess-import-archive", "Import icebath export", t.Primary, true, func() { setFromFile(true) })
	}
	if snap.Loaded && snap.Busy {
		footer = component.Text("Loading...", style.Style{FG: t.FGSecondary})
	}

	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:         "sess-import-dialog",
		Title:      title,
		Subtitle:   subtitle,
		SubHeader:  subHeader,
		MaxWidth:   84,
		Height:     sessionDialogHeight(vp),
		OnClose:    p.OnClose,
		FooterLeft: footer,
		Actions:    actions,
	}, kit.KeyedScrollBody("sess-import-"+viewKey, false, body...))
})
