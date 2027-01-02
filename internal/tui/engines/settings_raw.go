package engines

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"sync"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type rawFileState struct {
	Rev         uint64
	Loaded      bool
	FileName    string
	FilePath    string
	FileKind    string
	Exists      bool
	SeedConfirm bool
	Err         string
	Notes       []string
	Seq         int
	ConsentWhy  string
	ConsentDo   func()
}

// RawFileDialogProps configures the standalone raw config.yaml / .env editor modal.
type RawFileDialogProps struct {
	Runtime  *rt.Runtime
	Kind     string // "yaml", "shared", or "env"
	Files    *configv1.FilesResponse
	OnClose  func()
	OnSaved  func()
	OnNotice func(string)
}

// RawFileDialog loads and edits config.yaml, shared config.yaml, or .env directly in a modal.
var RawFileDialog = component.New(func(c *state.Ctx, p RawFileDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(rawFileState{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	editorText, setEditorText := state.UseState(c, "")
	editorRef := state.UseRef(c, component.TextHandle{})

	updateData := func(fn func(*rawFileState)) {
		muRef.Current.Lock()
		defer muRef.Current.Unlock()
		cur := storeRef.Current.Get()
		fn(&cur)
		cur.Rev++
		storeRef.Current.Set(cur)
	}
	notice := func(msg string) {
		if msg != "" && p.OnNotice != nil {
			p.OnNotice(msg)
		}
	}
	closeDialog := func() {
		if p.OnClose != nil {
			p.OnClose()
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil {
			notice("Disconnected from server.")
			closeDialog()
			return nil
		}
		kind := p.Kind
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
			defer cancel()
			files := p.Files
			if files == nil {
				files, _ = svcs.Config.Files(bg, &configv1.FilesRequest{})
			}
			var targetPath, displayName string
			switch kind {
			case "env":
				displayName = ".env"
				if files != nil {
					targetPath = files.GetEnv()
				}
			case "shared":
				displayName = "shared config.yaml"
				if files != nil {
					targetPath = files.GetShared()
				}
			default:
				kind = "yaml"
				displayName = "config.yaml"
				if files != nil {
					targetPath = files.GetOwn()
					if targetPath == "" {
						targetPath = files.GetShared()
					}
				}
			}
			if targetPath == "" {
				notice("No " + displayName + " file available for this profile.")
				closeDialog()
				return
			}
			resp, err := svcs.Config.Read(bg, &configv1.ReadRequest{Path: targetPath})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				closeDialog()
				return
			}
			var notes []string
			if kind != "env" {
				if chk, chkErr := svcs.Config.Check(bg, &configv1.CheckRequest{}); chkErr == nil {
					notes = chk.GetDiagnostics()
				}
			}
			textContent := ""
			if resp.GetExists() {
				textContent = resp.GetText()
			}
			setEditorText(textContent)
			updateData(func(d *rawFileState) {
				d.Loaded = true
				d.FileName = displayName
				d.FilePath = targetPath
				d.FileKind = kind
				d.Exists = resp.GetExists()
				d.SeedConfirm = false
				d.Err = ""
				d.Notes = notes
				d.Seq++
			})
		}()
		return nil
	}, state.On(p.Runtime, p.Kind))

	state.UseLayoutEffect(c, func() state.Cleanup {
		if data.Loaded {
			editorRef.Current.Select(0, 0)
		}
		return nil
	}, state.On(data.Loaded, data.Seq))

	seedRaw := func(path, name string) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil || path == "" {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			if _, err := svcs.Config.Seed(bg, &configv1.SeedRequest{Path: path, RequestId: rand.Text()}); err != nil {
				updateData(func(d *rawFileState) { d.SeedConfirm = false; d.Err = rt.DescribeError(err).Message })
				return
			}
			resp, err := svcs.Config.Read(bg, &configv1.ReadRequest{Path: path})
			if err != nil {
				updateData(func(d *rawFileState) { d.SeedConfirm = false; d.Err = rt.DescribeError(err).Message })
				return
			}
			setEditorText(resp.GetText())
			updateData(func(d *rawFileState) {
				d.SeedConfirm = false
				d.Exists = resp.GetExists()
				d.Err = ""
				d.Seq++
			})
			notice("Created " + name + " with default template")
			if p.OnSaved != nil {
				p.OnSaved()
			}
		}()
	}

	var writeRaw func(path, name, kind, content string, consented bool)
	writeRaw = func(path, name, kind, content string, consented bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Config.Write(bg, &configv1.WriteRequest{Path: path, Text: content, RequestId: rand.Text(), Consented: consented})
			if err != nil {
				desc := rt.DescribeError(err)
				if desc.NeedsConsent && !consented {
					updateData(func(d *rawFileState) {
						d.ConsentWhy = desc.Message
						d.ConsentDo = func() { writeRaw(path, name, kind, content, true) }
					})
					return
				}
				updateData(func(d *rawFileState) { d.Err = desc.Message })
				return
			}
			if msg := resp.GetProblem(); msg != "" {
				errPrefix := "Saved, but the YAML is invalid: "
				if kind == "env" {
					errPrefix = "Saved, but .env has syntax errors: "
				}
				updateData(func(d *rawFileState) { d.Err = errPrefix + msg })
				if p.OnSaved != nil {
					p.OnSaved()
				}
				return
			}
			msg := "Saved " + name
			if chk, chkErr := svcs.Config.Check(bg, &configv1.CheckRequest{}); chkErr == nil && len(chk.GetDiagnostics()) > 0 {
				msg += ". See Environment for problems."
			}
			notice(msg)
			if p.OnSaved != nil {
				p.OnSaved()
			}
			closeDialog()
		}()
	}

	if !data.Loaded {
		return nil
	}
	fname := data.FileName
	fpath := data.FilePath
	fkind := data.FileKind
	if fpath == "" {
		fpath = fname
	}
	var rawNodes []element.Node
	if data.Err != "" {
		rawNodes = append(rawNodes, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(data.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if !data.Exists {
		rawNodes = append(rawNodes, kit.TintBar(t, style.Primary, 2,
			component.Text("This file doesn't exist yet. Save to create it, or seed default comments.", style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			kit.SecondaryBtn("raw-seed-btn", "Seed defaults", style.ToneAuto, func() {
				updateData(func(d *rawFileState) { d.SeedConfirm = true })
			}),
		))
	}
	if n := len(data.Notes); n > 0 {
		notes := data.Notes
		if n > 3 {
			notes = append(slices.Clone(notes[:3]), fmt.Sprintf("%d more in Environment", n-3))
		}
		var lines []element.Node
		for _, line := range notes {
			lines = append(lines, component.Text(line, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		}
		rawNodes = append(rawNodes, kit.TintPanel(t, style.Warning, 2, 0, lines...))
	}
	editorBG := kit.CodeEditorBG(t)
	rawNodes = append(rawNodes, component.Box(component.Props{
		Width:   style.Full,
		BG:      editorBG,
		Padding: style.XY(1, 0),
		When: style.When{
			style.Hovered:      {BG: editorBG},
			style.Focused:      {BG: editorBG},
			style.FocusVisible: {BG: editorBG},
		},
	}, component.TextArea(component.TextAreaProps{
		TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{
					ID:        "settings-raw-editor",
					Width:     style.Full,
					BG:        editorBG,
					Border:    style.Border{Frame: style.FrameNone},
					AutoFocus: true,
					When: style.When{
						style.Hovered:      {BG: editorBG},
						style.Focused:      {BG: editorBG},
						style.FocusVisible: {BG: editorBG},
					},
				},
				Value: state.Bind(editorText, setEditorText),
			},
			Ref: editorRef,
		},
		Lines:          component.Lines{LineNumbers: true},
		Rows:           16,
		MaxRows:        22,
		ActiveLine:     true,
		ExternalEditor: true,
	})))

	nodes := []element.Node{
		kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "settings-raw-dialog",
			Title:    "Edit " + fname,
			Subtitle: fpath,
			MaxWidth: 88,
			OnClose:  closeDialog,
			Actions: []element.Node{
				kit.SecondaryBtn("raw-cancel", "Cancel", style.ToneAuto, closeDialog),
				kit.PrimaryBtn("raw-save", "Save file", style.Primary, func() {
					writeRaw(fpath, fname, fkind, editorText, false)
				}),
			},
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rawNodes...)),
	}
	if data.SeedConfirm {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "settings-seed-confirm",
			Title:        "Create " + fname + " with defaults?",
			Message:      "This writes a new " + fname + " populated with commented defaults to " + fpath + ".",
			ConfirmLabel: "Create file",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Primary,
			OnCancel:     func() { updateData(func(d *rawFileState) { d.SeedConfirm = false }) },
			OnConfirm:    func() { seedRaw(fpath, fname) },
		}))
	}
	if data.ConsentWhy != "" && data.ConsentDo != nil {
		do := data.ConsentDo
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "settings-consent-dialog",
			Title:        "Confirm change to " + fname,
			Message:      data.ConsentWhy,
			ConfirmLabel: "Confirm",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { updateData(func(d *rawFileState) { d.ConsentWhy, d.ConsentDo = "", nil }) },
			OnConfirm: func() {
				updateData(func(d *rawFileState) { d.ConsentWhy, d.ConsentDo = "", nil })
				do()
			},
		}))
	}
	return element.Fragment(nodes...)
})
