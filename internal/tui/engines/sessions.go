package engines

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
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

func sessionName(s *sessionsv1.Session) string {
	if title := strings.TrimSpace(s.GetTitle()); title != "" {
		return title
	}
	return s.GetId()
}

// sessionDialogHeight fills short terminals and leaves a margin on taller ones.
func sessionDialogHeight(vp style.Size) style.Dimension {
	if vp.H < kit.RoomyFrom {
		return style.Cells(vp.H)
	}
	return style.Cells(min(vp.H-6, 38))
}

func formatExportKindLabel(f string) string {
	switch strings.ToLower(strings.TrimSpace(f)) {
	case "md", "markdown":
		return "Markdown"
	case "jsonl":
		return "JSONL"
	case "html":
		return "HTML"
	case "qmd":
		return "QMD"
	case "trace":
		return "Trace"
	case "trajectory":
		return "Dataset"
	case "":
		return "Default"
	default:
		return strings.ToUpper(f[:1]) + f[1:]
	}
}

func sessionInput(t style.Theme, id, label, placeholder string, value state.Binding[string], autoFocus, disabled bool, mask rune, onSubmit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        id,
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: autoFocus,
						Disabled:  disabled,
					},
					Value: value,
				},
				Placeholder: placeholder,
				OnSubmit:    func(string) { onSubmit() },
			},
			Mask: mask,
		}),
	)
}

func sessionSwitch(t style.Theme, id, label string, value state.Binding[bool], disabled bool) element.Node {
	return component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FG, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
		component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: id, Disabled: disabled},
				Value: value,
			},
		}),
	)
}

func sessionError(t style.Theme, msg string) element.Node {
	return kit.TintPanel(t, style.Danger, 2, 0,
		component.Text(msg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
	)
}

// SessionRenameDialogProps configures the rename dialog of one session.
type SessionRenameDialogProps struct {
	Runtime  *rt.Runtime
	Session  *sessionsv1.Session
	OnClose  func()
	OnNotice func(string)
}

// SessionRenameDialog renames a session through Client.RenameSession.
var SessionRenameDialog = component.New(func(c *state.Ctx, p SessionRenameDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	title, setTitle := state.UseState(c, p.Session.GetTitle())
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	save := func() {
		cli := p.Runtime.Client()
		next := strings.TrimSpace(title)
		if cli == nil || busy || next == "" {
			return
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := cli.RenameSession(bg, p.Session, &sessionsv1.RenameRequest{Title: next})
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			p.OnNotice("Renamed session to " + resp.GetTitle())
			p.OnClose()
			p.Runtime.RefreshSessions()
		}()
	}

	body := []element.Node{sessionInput(t, "sess-rename-title", "Title", "Session title", state.Bind(title, setTitle), true, busy, 0, save)}
	if errMsg != "" {
		body = append(body, sessionError(t, errMsg))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "sess-rename-dialog",
		Title:    "Rename session",
		MaxWidth: 60,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("sess-rename-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("sess-rename-save", "Rename", style.Primary, save),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// SessionCreateDialogProps configures the new session dialog.
type SessionCreateDialogProps struct {
	Runtime *rt.Runtime
	OnClose func()
	OnOpen  func(id string)
}

// SessionCreateDialog creates a session with a chosen folder, title, and optional git worktree.
var SessionCreateDialog = component.New(func(c *state.Ctx, p SessionCreateDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	folder, setFolder := state.UseState(c, p.Runtime.CWD())
	title, setTitle := state.UseState(c, "")
	worktree, setWorktree := state.UseState(c, false)
	treeName, setTreeName := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	requestID := state.UseRef(c, rand.Text())

	create := func() {
		svcs := p.Runtime.Services()
		cli := p.Runtime.Client()
		if svcs == nil || svcs.Sessions == nil || cli == nil || busy {
			return
		}
		req := &sessionsv1.CreateRequest{
			Directory: strings.TrimSpace(folder),
			Title:     strings.TrimSpace(title),
			RequestId: requestID.Current,
		}
		// Left unset when off, so the profile's worktree setting still applies.
		if worktree {
			on := true
			req.Worktree = &on
			req.WorktreeName = strings.TrimSpace(treeName)
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			if env, err := cli.Environment(bg, ""); err == nil && env != nil {
				env.Create(req)
			}
			resp, err := svcs.Sessions.Create(bg, req)
			setBusy(false)
			if err != nil {
				requestID.Current = rand.Text()
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			p.OnClose()
			p.OnOpen(resp.GetSession().GetId())
			p.Runtime.RefreshSessions()
		}()
	}

	body := []element.Node{
		sessionInput(t, "sess-new-folder", "Working directory", "/path/to/project", state.Bind(folder, setFolder), true, busy, 0, create),
		sessionInput(t, "sess-new-title", "Title (optional)", "Auto-named from first message", state.Bind(title, setTitle), false, busy, 0, create),
		kit.Hairline(t, 1),
		sessionSwitch(t, "sess-new-worktree", "Use a new git worktree", state.Bind(worktree, setWorktree), busy),
	}
	if worktree {
		body = append(body, sessionInput(t, "sess-new-worktree-name", "Worktree name (optional)", "Generated", state.Bind(treeName, setTreeName), false, busy, 0, create))
	}
	if busy {
		body = append(body, kit.LoadingRow(t, "Creating session..."))
	}
	if errMsg != "" {
		body = append(body, sessionError(t, errMsg))
	}
	var dlgHeight style.Dimension
	var content element.Node = component.Col(component.Props{Width: style.Full, Gap: 1}, body...)
	if vp.H < kit.RoomyFrom {
		dlgHeight = sessionDialogHeight(vp)
		content = kit.ScrollBody(false, body...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "sess-new-dialog",
		Title:    "New session",
		MaxWidth: 68,
		Height:   dlgHeight,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("sess-new-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("sess-new-create", "Create", style.Primary, create),
		},
	}, content)
})

type sessionUploadState struct {
	Rev          uint64
	Loaded       bool
	Running      bool
	Done         bool
	Err          string
	Lines        []string
	Destinations []*sessionsv1.Destination
}

// SessionUploadDialogProps configures the upload dialog of one session.
type SessionUploadDialogProps struct {
	Runtime *rt.Runtime
	Session *sessionsv1.Session
	OnClose func()
}

// SessionUploadDialog uploads a session's trace or trajectory to one of the server's destinations.
var SessionUploadDialog = component.New(func(c *state.Ctx, p SessionUploadDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	vp := state.Use(c, app.Viewport)
	storeRef := state.UseRef(c, state.NewStore(sessionUploadState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)

	destName, setDestName := state.UseState(c, "")
	format, setFormat := state.UseState(c, "")
	values, setValues := state.UseState(c, map[string]string{})
	keep, setKeep := state.UseState(c, false)
	redact, setRedact := state.UseState(c, true)
	lineage, setLineage := state.UseState(c, false)

	update := func(fn func(*sessionUploadState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}

	profile := p.Session.GetProfile()
	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Sessions == nil {
			update(func(s *sessionUploadState) { s.Loaded, s.Err = true, "Disconnected from server" })
			return nil
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Sessions.Destinations(bg, &sessionsv1.DestinationsRequest{Profile: profile})
			update(func(s *sessionUploadState) {
				s.Loaded = true
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Destinations = resp.GetDestinations()
			})
		}()
		return nil
	}, state.On(p.Runtime, profile))

	// Closing the dialog cancels a running upload.
	state.UseEffect(c, func() state.Cleanup {
		return func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
		}
	}, state.OnMount)

	var dest *sessionsv1.Destination
	for _, d := range snap.Destinations {
		if dest == nil || d.GetName() == destName {
			dest = d
		}
	}
	kind := ""
	for _, f := range dest.GetFormats() {
		if kind == "" || f == format {
			kind = f
		}
	}

	upload := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Sessions == nil || dest == nil || snap.Running {
			return
		}
		req := &sessionsv1.SaveRequest{
			Format:      kind,
			Session:     p.Session.GetId(),
			Profile:     profile,
			Destination: dest.GetName(),
			Redact:      redact,
			Raw:         !redact,
			Lineage:     lineage && (kind == "trajectory" || kind == "md" || kind == "qmd"),
			Values:      map[string]string{},
		}
		for _, f := range dest.GetFields() {
			if v := strings.TrimSpace(values[f.GetKey()]); v != "" {
				req.Values[f.GetKey()] = v
				req.Keep = req.Keep || (keep && f.GetKeeps())
			}
		}
		update(func(s *sessionUploadState) { s.Running, s.Err, s.Lines = true, "", nil })
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			stream, err := svcs.Sessions.Save(bg, req)
			if err == nil {
				defer stream.Close()
				for {
					resp, recvErr := stream.Receive()
					if recvErr != nil {
						if errors.Is(recvErr, io.EOF) {
							recvErr = errors.New("Upload ended before completion.")
						}
						err = recvErr
						break
					}
					line := strings.TrimSpace(resp.GetLine())
					if resp.GetFailed() {
						if line == "" {
							line = "Upload failed"
						}
						err = errors.New(line)
						break
					}
					if line != "" {
						update(func(s *sessionUploadState) { s.Lines = append(append([]string(nil), s.Lines...), line) })
					}
					if resp.GetDone() {
						break
					}
				}
			}
			update(func(s *sessionUploadState) {
				s.Running = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Done = true
			})
		}()
	}

	var subHeader element.Node
	var body []element.Node
	switch {
	case !snap.Loaded:
		body = append(body, kit.LoadingRow(t, "Loading destinations..."))
	case dest == nil && snap.Err == "":
		body = append(body, kit.EmptyState(t, "No upload destinations", "Configure an upload extension in Tools → Extensions.", nil))
	case dest != nil && !snap.Done:
		if len(snap.Destinations) > 1 {
			var opts []kit.SegmentOption
			for _, d := range snap.Destinations {
				opts = append(opts, kit.SegmentOption{Label: d.GetTitle(), Value: d.GetName()})
			}
			subHeader = kit.SegmentedBar("sess-upload-dest", opts, dest.GetName(), setDestName)
		} else {
			body = append(body, component.Text(dest.GetTitle(), style.Style{FG: t.FGHighlight, Attrs: style.Bold}))
		}
		if about := strings.TrimSpace(dest.GetAbout()); about != "" {
			body = append(body, component.Text(about, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
		}
		if len(dest.GetFormats()) > 1 {
			var opts []kit.SegmentOption
			for _, f := range dest.GetFormats() {
				opts = append(opts, kit.SegmentOption{Label: formatExportKindLabel(f), Value: f})
			}
			body = append(body,
				kit.SegmentedBar("sess-upload-format", opts, kind, setFormat),
				kit.Hairline(t, 1),
			)
		}
		canKeep := false
		for i, f := range dest.GetFields() {
			key := f.GetKey()
			set := func(v string) {
				next := make(map[string]string, len(values)+1)
				for k, old := range values {
					next[k] = old
				}
				next[key] = v
				setValues(next)
			}
			if f.GetToggle() {
				body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
					sessionSwitch(t, "sess-upload-field-"+key, f.GetTitle(), state.Bind(values[key] == "true", func(on bool) {
						if on {
							set("true")
						} else {
							set("")
						}
					}), snap.Running),
					kit.TextOrNil(f.GetAbout(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				))
				continue
			}
			label := f.GetTitle()
			placeholder := ""
			if f.GetSaved() {
				placeholder = "Saved in this profile"
			} else if !f.GetNeeded() {
				label += " (optional)"
			}
			var mask rune
			if f.GetSecret() {
				mask = '•'
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				sessionInput(t, "sess-upload-field-"+key, label, placeholder, state.Bind(values[key], set), i == 0, snap.Running, mask, upload),
				kit.TextOrNil(f.GetAbout(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			))
			canKeep = canKeep || (f.GetKeeps() && strings.TrimSpace(values[key]) != "")
		}
		var switches []element.Node
		if canKeep {
			switches = append(switches, sessionSwitch(t, "sess-upload-keep", "Save in this profile", state.Bind(keep, setKeep), snap.Running))
		}
		redactNodes := []element.Node{sessionSwitch(t, "sess-upload-redact", "Mask secrets before uploading", state.Bind(redact, setRedact), snap.Running)}
		if !redact {
			redactNodes = append(redactNodes, component.Text("Unmasked secrets may be included in the upload.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
		}
		switches = append(switches, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, redactNodes...))
		if kind == "trajectory" || kind == "md" || kind == "qmd" {
			switches = append(switches, sessionSwitch(t, "sess-upload-lineage", "Include full continuation lineage", state.Bind(lineage, setLineage), snap.Running))
		}
		body = append(body, kit.Hairline(t, 1))
		for i, sw := range switches {
			if i > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			body = append(body, sw)
		}
	}
	if len(snap.Lines) > 0 {
		body = append(body, component.Text(strings.Join(snap.Lines, "\n"), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	if snap.Running {
		body = append(body, kit.LoadingRow(t, "Uploading..."))
	}
	if snap.Done {
		body = append(body, kit.TintPanel(t, style.Success, 2, 0, component.Text("Uploaded "+sessionName(p.Session), style.Style{FG: t.Success, TextWrap: style.WrapWord})))
	}
	if snap.Err != "" {
		body = append(body, sessionError(t, snap.Err))
	}

	var actions []element.Node
	if snap.Done || (snap.Loaded && dest == nil) {
		actions = append(actions, kit.SecondaryBtn("sess-upload-close", "Close", style.ToneAuto, p.OnClose))
	} else {
		actions = append(actions, kit.SecondaryBtn("sess-upload-cancel", "Cancel", style.ToneAuto, p.OnClose))
		if dest != nil && !snap.Running {
			actions = append(actions, kit.PrimaryBtn("sess-upload-start", "Upload", style.Primary, upload))
		}
	}
	var dlgHeight style.Dimension
	var content element.Node = component.Col(component.Props{Width: style.Full, Gap: 1}, body...)
	if vp.H < kit.RoomyFrom || (dest != nil && !snap.Done && len(dest.GetFields()) > 2) {
		dlgHeight = sessionDialogHeight(vp)
		content = kit.ScrollBody(false, body...)
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "sess-upload-dialog",
		Title:     "Upload session",
		Subtitle:  sessionName(p.Session),
		SubHeader: subHeader,
		MaxWidth:  68,
		Height:    dlgHeight,
		OnClose:   p.OnClose,
		Actions:   actions,
	}, content)
})
