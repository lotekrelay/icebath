package views

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	lspv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/lsp/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type lspAddDialogProps struct {
	Runtime  *rt.Runtime
	OnClose  func()
	OnNotice func(string)
	OnDone   func()
}

// lspAddDialog registers a custom language server.
var lspAddDialog = component.New(func(c *state.Ctx, p lspAddDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	name, setName := state.UseState(c, "")
	command, setCommand := state.UseState(c, "")
	types, setTypes := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	submit := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.LSP == nil || busy {
			return
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			_, err := svcs.LSP.Add(bg, &lspv1.AddRequest{Name: strings.TrimSpace(name), Command: strings.TrimSpace(command), Types: types})
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if p.OnNotice != nil {
				p.OnNotice("Added " + strings.TrimSpace(name))
			}
			p.OnDone()
			p.OnClose()
		}()
	}

	bindStr := func(val string, set func(string)) state.Binding[string] {
		return state.Bind(val, func(next string) {
			if errMsg != "" {
				setErrMsg("")
			}
			set(next)
		})
	}

	body := []element.Node{
		renderToolsInput(t, "lsp-add-name", "Name", "my-server", bindStr(name, setName), 0, true, submit),
		renderToolsTextArea(t, "lsp-add-command", "Command", "gopls serve", bindStr(command, setCommand), 4, false, submit),
		renderToolsTextArea(t, "lsp-add-types", "File extensions", ".go, .mod", bindStr(types, setTypes), 3, false, submit),
	}
	if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "lsp-add-dialog",
		Title:    "Add language server",
		MaxWidth: 62,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("lsp-add-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("lsp-add-submit", "Add", style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type lspEditDialogProps struct {
	Runtime  *rt.Runtime
	Server   *lspv1.Server
	Saved    map[string]any
	OnClose  func()
	OnNotice func(string)
	OnDone   func()
}

// lspEditDialog updates the startup command (and extensions for custom servers) of a language server.
var lspEditDialog = component.New(func(c *state.Ctx, p lspEditDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	srv := p.Server
	sid := srv.GetId()
	initCmd := srv.GetCommand()
	if initCmd == "" && p.Saved != nil {
		if raw, ok := p.Saved["command"].(string); ok {
			initCmd = raw
		}
	}
	command, setCommand := state.UseState(c, initCmd)
	types, setTypes := state.UseState(c, strings.Join(srv.GetExtensions(), ", "))
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")

	submit := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Config == nil || busy {
			return
		}
		cmd := strings.TrimSpace(command)
		if srv.GetAdded() && cmd == "" {
			setErrMsg("Startup command is required.")
			return
		}
		setBusy(true)
		setErrMsg("")
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			cmdVal := "null"
			if cmd != "" {
				if b, err := json.Marshal(cmd); err == nil {
					cmdVal = string(b)
				} else {
					cmdVal = cmd
				}
			}
			if _, err := svcs.Config.Set(bg, &configv1.SetRequest{
				Key:       "tools.lsp.servers." + sid + ".command",
				Value:     cmdVal,
				Consented: true,
			}); err != nil {
				setBusy(false)
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			if srv.GetAdded() {
				var exts []string
				for _, tok := range strings.FieldsFunc(types, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
					tok = strings.TrimSpace(tok)
					if tok == "" {
						continue
					}
					if !strings.HasPrefix(tok, ".") {
						tok = "." + tok
					}
					exts = append(exts, tok)
				}
				if len(exts) == 0 {
					setBusy(false)
					setErrMsg("Provide at least one file extension, such as .go or .mod.")
					return
				}
				extJSON, _ := json.Marshal(exts)
				if _, err := svcs.Config.Set(bg, &configv1.SetRequest{
					Key:       "tools.lsp.servers." + sid + ".extensions",
					Value:     string(extJSON),
					Consented: true,
				}); err != nil {
					setBusy(false)
					setErrMsg(rt.DescribeError(err).Message)
					return
				}
			}
			setBusy(false)
			if p.OnNotice != nil {
				p.OnNotice("Saved language server " + sid)
			}
			p.OnDone()
			p.OnClose()
		}()
	}

	bindStr := func(val string, set func(string)) state.Binding[string] {
		return state.Bind(val, func(next string) {
			if errMsg != "" {
				setErrMsg("")
			}
			set(next)
		})
	}

	var body []element.Node
	cmdPlaceholder := "gopls serve"
	if !srv.GetAdded() {
		cmdPlaceholder = "Leave blank to use default binary"
	}
	body = append(body, renderToolsTextArea(t, "lsp-edit-command", "Command", cmdPlaceholder, bindStr(command, setCommand), 4, true, submit))
	if srv.GetAdded() {
		body = append(body, renderToolsTextArea(t, "lsp-edit-types", "File extensions", ".go, .mod", bindStr(types, setTypes), 3, false, submit))
	} else {
		body = append(body, component.Text("File extensions: "+strings.Join(srv.GetExtensions(), ", "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "lsp-edit-dialog",
		Title:    "Edit language server · " + sid,
		MaxWidth: 62,
		OnClose:  p.OnClose,
		Actions: []element.Node{
			kit.SecondaryBtn("lsp-edit-cancel", "Cancel", style.ToneAuto, p.OnClose),
			kit.PrimaryBtn("lsp-edit-submit", "Save", style.Primary, submit),
		},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type lspInstallTarget struct {
	Server string
	All    bool
}

type lspInstallDialogProps struct {
	Runtime    *rt.Runtime
	Target     lspInstallTarget
	OnClose    func()
	OnNavigate func(nav.Route)
	OnNotice   func(string)
	OnDone     func()
}

type lspInstallState struct {
	Rev         uint64
	Busy        bool
	Done        bool
	Canceled    bool
	HasExitCode bool
	ExitCode    int32
	Err         string
	Lines       []string
	Outcome     *lspv1.Outcome
}

// lspInstallDialog streams LspService.Install output, exit code, and missing prerequisites with Settings links.
var lspInstallDialog = component.New(func(c *state.Ctx, p lspInstallDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(lspInstallState{Busy: true}))
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)

	update := func(fn func(*lspInstallState)) {
		storeRef.Current.Update(func(cur lspInstallState) lspInstallState {
			fn(&cur)
			cur.Rev++
			return cur
		})
	}

	appendChunk := func(raw string) {
		raw = strings.ReplaceAll(raw, "\r\n", "\n")
		parts := strings.Split(raw, "\n")
		update(func(s *lspInstallState) {
			for _, line := range parts {
				if strings.TrimSpace(line) == "" {
					continue
				}
				s.Lines = append(s.Lines, line)
			}
			if len(s.Lines) > 200 {
				s.Lines = append([]string(nil), s.Lines[len(s.Lines)-200:]...)
			}
		})
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.LSP == nil {
			update(func(s *lspInstallState) {
				s.Busy = false
				s.Done = true
				s.Err = "Language server service is unavailable."
			})
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			stream, err := svcs.LSP.Install(bg, &lspv1.InstallRequest{
				Server: p.Target.Server,
				All:    p.Target.All,
			})
			if err != nil {
				update(func(s *lspInstallState) {
					s.Busy = false
					s.Done = true
					if bg.Err() != nil {
						s.Canceled = true
					} else {
						s.Err = rt.DescribeError(err).Message
					}
				})
				return
			}
			defer stream.Close()
			var exitCode int32
			hasExitCode := false
			var lastOutcome *lspv1.Outcome
			for {
				ev, rerr := stream.Receive()
				if rerr != nil {
					if errors.Is(rerr, io.EOF) {
						succeeded := hasExitCode && exitCode == 0
						update(func(s *lspInstallState) {
							s.Busy = false
							s.Done = true
							s.HasExitCode = hasExitCode
							s.ExitCode = exitCode
							if !succeeded && s.Err == "" {
								if lastOutcome != nil && len(lastOutcome.GetNeeds()) > 0 {
									s.Err = "Installation blocked by missing prerequisites."
								} else if !hasExitCode {
									s.Err = "Installation ended before reporting an exit code."
								} else {
									s.Err = "Installation did not complete."
								}
							}
						})
						if p.OnDone != nil {
							p.OnDone()
						}
						if succeeded && p.OnNotice != nil {
							msg := strings.TrimSpace(lastOutcome.GetDone())
							if msg == "" {
								if p.Target.All {
									msg = "Installed language servers"
								} else {
									msg = "Installed " + p.Target.Server
								}
							}
							p.OnNotice(msg)
						}
					} else {
						update(func(s *lspInstallState) {
							s.Busy = false
							s.Done = true
							if bg.Err() != nil {
								s.Canceled = true
							} else {
								s.Err = rt.DescribeError(rerr).Message
							}
						})
						if p.OnDone != nil {
							p.OnDone()
						}
					}
					return
				}
				switch k := ev.GetKind().(type) {
				case *lspv1.InstallEvent_Out:
					appendChunk(k.Out)
				case *lspv1.InstallEvent_Err:
					appendChunk(k.Err)
				case *lspv1.InstallEvent_Outcome:
					lastOutcome = k.Outcome
					update(func(s *lspInstallState) { s.Outcome = k.Outcome })
				case *lspv1.InstallEvent_ExitCode:
					exitCode = k.ExitCode
					hasExitCode = true
					update(func(s *lspInstallState) { s.HasExitCode = true; s.ExitCode = k.ExitCode })
				}
			}
		}()
		return func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
		}
	}, state.On(p.Runtime, p.Target.Server, p.Target.All))

	title := "Install " + p.Target.Server
	if p.Target.All {
		title = "Install language servers"
	}

	var body []element.Node
	if snap.Busy {
		body = append(body, kit.LoadingRow(t, "Installing..."))
	} else if snap.Canceled {
		body = append(body, kit.StatusRow(t.Warning, t.Warning, "Installation canceled"))
	} else if snap.HasExitCode && snap.ExitCode == 0 {
		msg := strings.TrimSpace(snap.Outcome.GetDone())
		if msg == "" {
			msg = "Installation completed."
		}
		body = append(body, kit.StatusRow(t.Success, t.Success, msg))
	} else if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if out := snap.Outcome; out != nil {
		if done := strings.TrimSpace(out.GetDone()); done != "" && !(snap.HasExitCode && snap.ExitCode == 0) {
			body = append(body, component.Text(done, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
		}
		for i, nd := range out.GetNeeds() {
			need := nd
			var act element.Node
			if need.GetSetting() != "" && p.OnNavigate != nil {
				key := need.GetSetting()
				act = kit.SecondaryBtn(
					"lsp-need-setting-"+strings.ReplaceAll(key, ".", "-"),
					"Open setting",
					style.ToneAuto,
					func() {
						p.OnClose()
						p.OnNavigate(nav.Route{View: nav.ViewSettings, Section: "config", Target: key})
					},
				)
			}
			hint := need.GetText()
			if need.GetSetting() != "" && need.GetValue() != "" {
				hint += " (" + need.GetSetting() + " = " + need.GetValue() + ")"
			}
			label := "Missing prerequisite"
			if len(need.GetServers()) > 0 {
				label = strings.Join(need.GetServers(), ", ")
			}
			if i > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			if act != nil {
				body = append(body, kit.ListRow(t, label, "", hint, act))
			} else {
				body = append(body, kit.ListRow(t, label, "", hint))
			}
		}
	}
	if len(snap.Lines) > 0 {
		editorBG := kit.CodeEditorBG(t)
		body = append(body, component.Box(component.Props{
			Width:      style.Full,
			BG:         editorBG,
			Padding:    style.XY(1, 0),
			FlexShrink: style.Off,
		}, component.Text(strings.Join(snap.Lines, "\n"), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord})))
	}

	var acts []element.Node
	if snap.Busy {
		acts = append(acts, kit.SecondaryBtn("lsp-inst-cancel", "Cancel", style.Danger, func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
		}))
	} else {
		acts = append(acts, kit.PrimaryBtn("lsp-inst-close", "Close", style.Primary, p.OnClose))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "lsp-install-dialog",
		Title:    title,
		MaxWidth: 72,
		OnClose: func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
			p.OnClose()
		},
		Actions: acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

type backendPrepareTarget struct {
	Name  string
	Title string
}

type backendPrepareDialogProps struct {
	Runtime  *rt.Runtime
	Target   backendPrepareTarget
	OnClose  func()
	OnNotice func(string)
	OnDone   func()
}

type backendPrepareState struct {
	Rev      uint64
	Busy     bool
	Done     bool
	Canceled bool
	Err      string
	Lines    []string
}

// backendPrepareDialog streams BackendService.Prepare build output and errors with cancellation.
var backendPrepareDialog = component.New(func(c *state.Ctx, p backendPrepareDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(backendPrepareState{Busy: true}))
	cancelRef := state.UseRef[context.CancelFunc](c, nil)
	snap := state.Use(c, storeRef.Current)

	update := func(fn func(*backendPrepareState)) {
		storeRef.Current.Update(func(cur backendPrepareState) backendPrepareState {
			fn(&cur)
			cur.Rev++
			return cur
		})
	}

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Backend == nil {
			update(func(s *backendPrepareState) {
				s.Busy = false
				s.Done = true
				s.Err = "Sandbox backend service is unavailable."
			})
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			stream, err := svcs.Backend.Prepare(bg, &terminalv1.PrepareRequest{
				Backend: p.Target.Name,
				Folder:  p.Runtime.CWD(),
			})
			if err != nil {
				update(func(s *backendPrepareState) {
					s.Busy = false
					s.Done = true
					if bg.Err() != nil {
						s.Canceled = true
					} else {
						s.Err = rt.DescribeError(err).Message
					}
				})
				return
			}
			defer stream.Close()
			var doneSeen bool
			var finalErr string
			for {
				resp, rerr := stream.Receive()
				if rerr != nil {
					if errors.Is(rerr, io.EOF) {
						succeeded := doneSeen && finalErr == ""
						update(func(s *backendPrepareState) {
							s.Busy = false
							s.Done = true
							if finalErr != "" {
								s.Err = finalErr
							} else if !doneSeen && s.Err == "" {
								s.Err = "Preparation ended before finishing."
							}
						})
						if p.OnDone != nil {
							p.OnDone()
						}
						if succeeded && p.OnNotice != nil {
							p.OnNotice("Prepared " + p.Target.Title)
						}
					} else {
						update(func(s *backendPrepareState) {
							s.Busy = false
							s.Done = true
							if bg.Err() != nil {
								s.Canceled = true
							} else {
								s.Err = rt.DescribeError(rerr).Message
							}
						})
						if p.OnDone != nil {
							p.OnDone()
						}
					}
					return
				}
				if line := strings.TrimRight(resp.GetLine(), "\r\n"); line != "" {
					update(func(s *backendPrepareState) {
						s.Lines = append(s.Lines, line)
						if len(s.Lines) > 200 {
							s.Lines = append([]string(nil), s.Lines[len(s.Lines)-200:]...)
						}
					})
				}
				if resp.GetDone() {
					doneSeen = true
					finalErr = strings.TrimSpace(resp.GetError())
				}
			}
		}()
		return func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
		}
	}, state.On(p.Runtime, p.Target.Name))

	var body []element.Node
	if snap.Busy {
		body = append(body, kit.LoadingRow(t, "Preparing "+p.Target.Title+"..."))
	} else if snap.Canceled {
		body = append(body, kit.StatusRow(t.Warning, t.Warning, "Preparation canceled"))
	} else if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	} else {
		body = append(body, kit.StatusRow(t.Success, t.Success, p.Target.Title+" is ready"))
	}
	if len(snap.Lines) > 0 {
		editorBG := kit.CodeEditorBG(t)
		body = append(body, component.Box(component.Props{
			Width:      style.Full,
			BG:         editorBG,
			Padding:    style.XY(1, 0),
			FlexShrink: style.Off,
		}, component.Text(strings.Join(snap.Lines, "\n"), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord})))
	}

	var acts []element.Node
	if snap.Busy {
		acts = append(acts, kit.SecondaryBtn("sb-prep-cancel", "Cancel", style.Danger, func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
		}))
	} else {
		acts = append(acts, kit.PrimaryBtn("sb-prep-close", "Close", style.Primary, p.OnClose))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "sb-prepare-dialog",
		Title:    "Prepare " + p.Target.Title,
		MaxWidth: 72,
		OnClose: func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
			p.OnClose()
		},
		Actions: acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})
