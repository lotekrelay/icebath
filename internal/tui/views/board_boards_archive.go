package views

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// boardLocalPath expands ~/ in a path on this computer.
func boardLocalPath(path string) string {
	path = strings.TrimSpace(path)
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

// boardWriteFile writes an archive on this computer, readable by this account only.
func boardWriteFile(path string, content []byte, overwrite bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	return errors.Join(err, f.Close())
}

type boardExportProps struct {
	Runtime  *rt.Runtime
	Viewport style.Size
	Board    *kanbanv1.Board
	OnClose  func()
}

// boardExport saves a board archive to a file on this computer or a path on the server.
var boardExport = component.New(func(c *state.Ctx, p boardExportProps) element.Node {
	t := state.Use(c, app.Theme)
	home, _ := os.UserHomeDir()
	dest, setDest := state.UseState(c, "local")
	path, setPath := state.UseState(c, filepath.Join(home, "icebath-board-"+p.Board.GetSlug()+".tar.gz"))
	serverPath, setServerPath := state.UseState(c, "")
	files, setFiles := state.UseState(c, true)
	logs, setLogs := state.UseState(c, false)
	overwrite, setOverwrite := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	done, setDone := state.UseState(c, "")
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelRun := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelRun() }
	}, state.On(p.Board.GetSlug()))

	closeModal := func() {
		cancelRun()
		p.OnClose()
	}

	run := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			setErrMsg("Disconnected from server")
			return
		}
		if busy {
			return
		}
		if dest == "server" {
			setBusy(true)
			setErrMsg("")
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
			cancelRef.Current = cancel
			go func() {
				defer cancel()
				resp, err := svcs.Kanban.ExportBoard(bg, &kanbanv1.ExportBoardRequest{
					Slug:            p.Board.GetSlug(),
					To:              strings.TrimSpace(serverPath),
					SkipAttachments: !files,
					Logs:            logs,
					Content:         false,
					RequestId:       rand.Text(),
				})
				if errors.Is(bg.Err(), context.Canceled) {
					return
				}
				setBusy(false)
				if err != nil {
					setErrMsg(rt.DescribeError(err).Message)
					return
				}
				setDone("Saved on server: " + resp.GetArchive() + " (" + kit.FormatBytes(resp.GetSize()) + ", " + boardCount(int(resp.GetCounts()["tasks"]), "task") + ")")
			}()
			return
		}

		target := boardLocalPath(path)
		if target == "" {
			setErrMsg("File path is required")
			return
		}
		if _, err := os.Stat(target); err == nil && !overwrite {
			setErrMsg("File already exists")
			return
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			setErrMsg(err.Error())
			return
		}
		setBusy(true)
		setErrMsg("")
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			resp, err := svcs.Kanban.ExportBoard(bg, &kanbanv1.ExportBoardRequest{
				Slug:            p.Board.GetSlug(),
				SkipAttachments: !files,
				Logs:            logs,
				Content:         true,
				RequestId:       rand.Text(),
			})
			if err == nil {
				err = boardWriteFile(target, resp.GetContent(), overwrite)
			}
			if errors.Is(bg.Err(), context.Canceled) {
				return
			}
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			setDone("Saved " + target + " (" + kit.FormatBytes(resp.GetSize()) + ", " + boardCount(int(resp.GetCounts()["tasks"]), "task") +
				")\nServer copy: " + resp.GetArchive())
		}()
	}

	clearErr := func(fn func(string)) func(string) {
		return func(v string) {
			if errMsg != "" {
				setErrMsg("")
			}
			fn(v)
		}
	}
	body := []element.Node{
		kit.SegmentedBar("kb-export-dest", []kit.SegmentOption{
			{Label: "This computer", Value: "local"},
			{Label: "Server path", Value: "server"},
		}, dest, func(v string) {
			setErrMsg("")
			setDest(v)
		}),
		kit.Hairline(t, 1),
	}
	if dest == "server" {
		body = append(body, boardField(t, "Destination path on server (optional)", boardInput("kb-export-server-path", serverPath, clearErr(setServerPath), "Default boards folder", true, run)))
	} else {
		body = append(body, boardField(t, "Destination .tar.gz file on this computer", boardInput("kb-export-path", path, clearErr(setPath), "", true, run)))
	}
	body = append(body,
		kit.SettingRow(t, "Attachments", "", "", boardSwitch("kb-export-files", files, setFiles), false),
		kit.SettingRow(t, "Worker logs", "", "", boardSwitch("kb-export-logs", logs, setLogs), false),
	)
	if dest == "local" {
		body = append(body, kit.SettingRow(t, "Overwrite existing file", "", "", boardSwitch("kb-export-overwrite", overwrite, setOverwrite), false))
	}
	if busy {
		body = append(body, kit.LoadingRow(t, "Exporting..."))
	}
	if done != "" {
		body = append(body, kit.TintPanel(t, style.Success, 2, 0, component.Text(done, style.Style{FG: t.Success, TextWrap: style.WrapWord})))
	}
	body = append(body, boardErr(t, errMsg))

	actions := []element.Node{kit.PrimaryBtn("kb-export-done", "Done", style.Primary, closeModal)}
	if done == "" {
		actions = []element.Node{kit.SecondaryBtn("kb-export-cancel", "Cancel", style.ToneAuto, closeModal)}
		if !busy {
			actions = append(actions, kit.PrimaryBtn("kb-export-start", "Export", style.Primary, run))
		}
	}
	name := p.Board.GetName()
	if name == "" {
		name = p.Board.GetSlug()
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "kb-export-dialog",
		Title:    "Export " + name,
		MaxWidth: 68,
		Height:   boardCompactHeight(p.Viewport, 30),
		OnClose:  closeModal,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type boardImportProps struct {
	Runtime  *rt.Runtime
	Viewport style.Size
	OnBoard  func(string)
	OnNotice func(string)
	OnClose  func()
}

// boardImport creates a board from an archive file on this computer or a path on the server.
var boardImport = component.New(func(c *state.Ctx, p boardImportProps) element.Node {
	t := state.Use(c, app.Theme)
	sourceKind, setSourceKind := state.UseState(c, "local")
	path, setPath := state.UseState(c, "")
	slug, setSlug := state.UseState(c, "")
	use, setUse := state.UseState(c, false)
	busy, setBusy := state.UseState(c, false)
	errMsg, setErrMsg := state.UseState(c, "")
	done, setDone := state.UseState[*kanbanv1.ImportBoardResponse](c, nil)
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	cancelRun := func() {
		if cancelRef.Current != nil {
			cancelRef.Current()
			cancelRef.Current = nil
		}
	}

	state.UseEffect(c, func() state.Cleanup {
		return func() { cancelRun() }
	}, state.OnMount)

	closeModal := func() {
		cancelRun()
		p.OnClose()
	}

	run := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Kanban == nil {
			setErrMsg("Disconnected from server")
			return
		}
		if busy {
			return
		}
		raw := strings.TrimSpace(path)
		if raw == "" {
			setErrMsg("File path is required")
			return
		}
		setBusy(true)
		setErrMsg("")
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			req := &kanbanv1.ImportBoardRequest{
				Slug:      strings.TrimSpace(slug),
				Use:       use,
				RequestId: rand.Text(),
			}
			var err error
			if sourceKind == "server" {
				req.Path = raw
			} else {
				var content []byte
				content, err = os.ReadFile(boardLocalPath(raw))
				if err == nil && len(content) == 0 {
					err = errors.New("File is empty")
				}
				req.Content = content
			}
			var resp *kanbanv1.ImportBoardResponse
			if err == nil {
				resp, err = svcs.Kanban.ImportBoard(bg, req)
			}
			if errors.Is(bg.Err(), context.Canceled) {
				return
			}
			setBusy(false)
			if err != nil {
				setErrMsg(rt.DescribeError(err).Message)
				return
			}
			setDone(resp)
			p.OnNotice("Imported board " + resp.GetName())
		}()
	}

	clearErr := func(fn func(string)) func(string) {
		return func(v string) {
			if errMsg != "" {
				setErrMsg("")
			}
			fn(v)
		}
	}
	var body []element.Node
	if done == nil {
		pathLbl := "Source .tar.gz file on this computer"
		pathHint := "~/icebath-board.tar.gz"
		if sourceKind == "server" {
			pathLbl = "Archive path on server"
			pathHint = "/path/on/server/board.tar.gz"
		}
		body = append(body,
			kit.SegmentedBar("kb-import-source", []kit.SegmentOption{
				{Label: "This computer", Value: "local"},
				{Label: "Server path", Value: "server"},
			}, sourceKind, func(v string) {
				setErrMsg("")
				setSourceKind(v)
			}),
			kit.Hairline(t, 1),
			boardField(t, pathLbl, boardInput("kb-import-path", path, clearErr(setPath), pathHint, true, run)),
			boardField(t, "Slug (optional)", boardInput("kb-import-slug", slug, clearErr(setSlug), "From the archive", false, run)),
			kit.SettingRow(t, "Default board", "", "", boardSwitch("kb-import-use", use, setUse), false),
		)
	} else {
		said, _, _ := strings.Cut(done.GetMessage(), "\n")
		if done.GetRenamed() {
			said += "\nSlug \"" + done.GetRequested() + "\" was already in use; imported as \"" + done.GetBoard() + "\"."
		}
		facts := [][2]string{
			{"Tasks", strconv.Itoa(int(done.GetCounts()["tasks"]))},
			{"Attachments", strconv.Itoa(int(done.GetRestored()))},
			{"Folder", done.GetFolder()},
		}
		if parked := done.GetParked(); parked > 0 {
			facts = append(facts, [2]string{"Parked in triage", strconv.Itoa(int(parked))})
		}
		body = append(body,
			kit.TintPanel(t, style.Success, 2, 0, component.Text(said, style.Style{FG: t.Success, TextWrap: style.WrapWord})),
			boardFacts(t, facts...),
		)
		for _, w := range done.GetWarnings() {
			body = append(body, kit.StatusRow(t.Warning, t.FG, w))
		}
	}
	if busy {
		body = append(body, kit.LoadingRow(t, "Importing..."))
	}
	body = append(body, boardErr(t, errMsg))

	var actions []element.Node
	switch {
	case done != nil:
		actions = []element.Node{
			kit.SecondaryBtn("kb-import-done", "Done", style.ToneAuto, closeModal),
			kit.PrimaryBtn("kb-import-open", "Open board", style.Primary, func() {
				if p.OnBoard != nil {
					p.OnBoard(done.GetBoard())
				}
				closeModal()
			}),
		}
	case busy:
		actions = []element.Node{kit.SecondaryBtn("kb-import-cancel", "Cancel", style.ToneAuto, closeModal)}
	default:
		actions = []element.Node{
			kit.SecondaryBtn("kb-import-cancel", "Cancel", style.ToneAuto, closeModal),
			kit.PrimaryBtn("kb-import-start", "Import", style.Primary, run),
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "kb-import-dialog",
		Title:    "Import board",
		MaxWidth: 68,
		Height:   boardCompactHeight(p.Viewport, 30),
		OnClose:  closeModal,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})
