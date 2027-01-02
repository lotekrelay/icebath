package views

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	verifyv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/verify/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type boardVerifyData struct {
	Rev        uint64
	DetectBusy bool
	DetectErr  string
	Recipe     *verifyv1.Recipe
	RecipeRoot string
	RunBusy    bool
	RunLive    string
	RunErr     string
	Report     *verifyv1.Report
	Steps      []string
}

// boardVerifyHandle hoists Verify.Run state and cancellation above tab mounts so running verification survives tab switches.
type boardVerifyHandle struct {
	Store   *state.Store[boardVerifyData]
	Mu      *sync.Mutex
	Cancel  context.CancelFunc
	Folder  string
	Profile string
}

func newBoardVerifyHandle() *boardVerifyHandle {
	return &boardVerifyHandle{
		Store: state.NewStore(boardVerifyData{}),
		Mu:    &sync.Mutex{},
	}
}

func (h *boardVerifyHandle) Stop() {
	if h == nil {
		return
	}
	h.Mu.Lock()
	cf := h.Cancel
	h.Cancel = nil
	h.Mu.Unlock()
	if cf != nil {
		cf()
	}
}

type boardVerifyProps struct {
	Runtime       *rt.Runtime
	Viewport      style.Size
	Folder        string
	FolderChoices []component.Choice[string]
	Status        *verifyv1.StatusResponse
	StatusErr     string
	Loaded        bool
	Inline        bool
	Handle        *boardVerifyHandle
	OnFolder      func(string)
	OnReload      func()
	OnNavigate    func(nav.Route)
	OnNotice      func(string)
}

// boardVerifySection renders the Verify tab with folder selection, recipe detection, phase options, stop control, and full report output.
var boardVerifySection = component.New(func(c *state.Ctx, p boardVerifyProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	sess := state.Use(c, p.Runtime.SessionStore)
	localHandleRef := state.UseRef(c, newBoardVerifyHandle())
	handle := p.Handle
	if handle == nil {
		handle = localHandleRef.Current
	}
	detectCancelRef := state.UseRef[context.CancelFunc](c, nil)
	data := state.Use(c, handle.Store)

	useBootstrap, setUseBootstrap := state.UseState(c, true)
	useBuild, setUseBuild := state.UseState(c, true)
	useTest, setUseTest := state.UseState(c, true)
	useStart, setUseStart := state.UseState(c, false)
	showOpts, setShowOpts := state.UseState(c, false)
	saveRecipe, setSaveRecipe := state.UseState(c, false)
	portStr, setPortStr := state.UseState(c, "")
	timeoutStr, setTimeoutStr := state.UseState(c, "")
	readyStr, setReadyStr := state.UseState(c, "")
	showChanged, setShowChanged := state.UseState(c, false)

	updateData := func(fn func(*boardVerifyData)) {
		handle.Mu.Lock()
		defer handle.Mu.Unlock()
		cur := handle.Store.Get()
		fn(&cur)
		cur.Rev++
		handle.Store.Set(cur)
	}

	stopRun := func() {
		handle.Stop()
	}
	stopDetect := func() {
		if detectCancelRef.Current != nil {
			detectCancelRef.Current()
			detectCancelRef.Current = nil
		}
	}

	// Cancel in-flight verification and reset state on profile or folder change.
	detect := func(save bool) {
		svcs := p.Runtime.Services()
		folder := strings.TrimSpace(p.Folder)
		if svcs == nil || svcs.Verify == nil || folder == "" {
			return
		}
		stopDetect()
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
		detectCancelRef.Current = cancel
		updateData(func(d *boardVerifyData) {
			d.DetectBusy = true
			d.DetectErr = ""
		})
		go func() {
			defer cancel()
			stream, err := svcs.Verify.Run(bg, &verifyv1.RunRequest{
				Folder:     folder,
				DetectOnly: true,
				Save:       save,
				SessionId:  sess.SessionID,
			})
			if err != nil {
				if errors.Is(bg.Err(), context.Canceled) {
					return
				}
				updateData(func(d *boardVerifyData) {
					d.DetectBusy = false
					d.DetectErr = rt.DescribeError(err).Message
				})
				return
			}
			defer stream.Close()
			var rep *verifyv1.Report
			for {
				ev, rerr := stream.Receive()
				if rerr != nil {
					if rerr != io.EOF && !errors.Is(bg.Err(), context.Canceled) {
						updateData(func(d *boardVerifyData) { d.DetectErr = rt.DescribeError(rerr).Message })
					}
					break
				}
				if r := ev.GetReport(); r != nil {
					rep = r
				}
			}
			if errors.Is(bg.Err(), context.Canceled) {
				return
			}
			updateData(func(d *boardVerifyData) {
				d.DetectBusy = false
				if rep != nil && rep.GetRecipe() != nil {
					d.Recipe = rep.GetRecipe()
					d.RecipeRoot = rep.GetRoot()
					d.DetectErr = ""
				}
			})
			if save && rep.GetRecipe().GetSaved() != "" && p.OnNotice != nil {
				p.OnNotice("Saved recipe to " + projectPath(rep.GetRecipe().GetSaved()))
			}
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		folderNow := strings.TrimSpace(p.Folder)
		handle.Mu.Lock()
		sameTarget := handle.Profile == shellSnap.Profile && handle.Folder == folderNow
		prevHadData := handle.Store.Get().Recipe != nil || handle.Store.Get().RunBusy || handle.Store.Get().Report != nil
		handle.Profile = shellSnap.Profile
		handle.Folder = folderNow
		handle.Mu.Unlock()

		if !sameTarget {
			stopRun()
			stopDetect()
			updateData(func(d *boardVerifyData) {
				d.DetectBusy = false
				d.Recipe = nil
				d.RecipeRoot = ""
				d.DetectErr = ""
				d.RunBusy = false
				d.RunLive = ""
				d.RunErr = ""
				d.Report = nil
				d.Steps = nil
			})
			if folderNow != "" {
				detect(false)
			}
		} else if !prevHadData && folderNow != "" {
			detect(false)
		}
		return func() {
			stopDetect()
			// Only cancel Verify.Run on unmount when not hoisted to a parent handle.
			if p.Handle == nil {
				stopRun()
			}
		}
	}, state.On(p.Runtime, shellSnap.Profile, p.Folder))

	runVerify := func() {
		svcs := p.Runtime.Services()
		folder := strings.TrimSpace(p.Folder)
		if svcs == nil || svcs.Verify == nil || data.RunBusy || folder == "" {
			return
		}
		var port int32
		if txt := strings.TrimSpace(portStr); txt != "" {
			n, err := strconv.ParseInt(txt, 10, 32)
			if err != nil || n < 1 || n > 65535 {
				updateData(func(d *boardVerifyData) { d.RunErr = "Port must be between 1 and 65535" })
				return
			}
			port = int32(n)
		}
		var cmdTimeout float64
		if txt := strings.TrimSpace(timeoutStr); txt != "" {
			v, err := strconv.ParseFloat(txt, 64)
			if err != nil || v <= 0 {
				updateData(func(d *boardVerifyData) { d.RunErr = "Command timeout must be greater than 0 seconds" })
				return
			}
			cmdTimeout = v
		}
		var readyTimeout float64
		if txt := strings.TrimSpace(readyStr); txt != "" {
			v, err := strconv.ParseFloat(txt, 64)
			if err != nil || v <= 0 {
				updateData(func(d *boardVerifyData) { d.RunErr = "Readiness timeout must be greater than 0 seconds" })
				return
			}
			readyTimeout = v
		}

		var phases []string
		if rec := data.Recipe; rec != nil {
			avail := 0
			if len(rec.GetBootstrap()) > 0 {
				avail++
				if useBootstrap {
					phases = append(phases, "bootstrap")
				}
			}
			if len(rec.GetBuild()) > 0 {
				avail++
				if useBuild {
					phases = append(phases, "build")
				}
			}
			if len(rec.GetTest()) > 0 {
				avail++
				if useTest {
					phases = append(phases, "test")
				}
			}
			if strings.TrimSpace(rec.GetStart()) != "" {
				avail++
				if useStart {
					phases = append(phases, "start")
				}
			}
			if avail > 0 && len(phases) == 0 {
				updateData(func(d *boardVerifyData) { d.RunErr = "Select at least one phase to run" })
				return
			}
		}

		stopRun()
		bg, cancel := context.WithCancel(p.Runtime.Ctx())
		handle.Mu.Lock()
		handle.Cancel = cancel
		handle.Mu.Unlock()
		updateData(func(d *boardVerifyData) {
			d.RunBusy = true
			d.RunLive = "Running verification..."
			d.RunErr = ""
			d.Steps = nil
		})
		go func() {
			defer cancel()
			stream, err := svcs.Verify.Run(bg, &verifyv1.RunRequest{
				Folder:       folder,
				Phases:       phases,
				SkipStart:    !useStart,
				Save:         saveRecipe,
				SessionId:    sess.SessionID,
				Port:         port,
				Timeout:      cmdTimeout,
				ReadyTimeout: readyTimeout,
			})
			if err != nil {
				canceled := errors.Is(bg.Err(), context.Canceled)
				updateData(func(d *boardVerifyData) {
					d.RunBusy = false
					d.RunLive = ""
					if !canceled {
						d.RunErr = rt.DescribeError(err).Message
					}
				})
				if !canceled && p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			defer stream.Close()
			var finalRep *verifyv1.Report
			for {
				ev, recvErr := stream.Receive()
				if recvErr != nil {
					if recvErr != io.EOF {
						if errors.Is(bg.Err(), context.Canceled) {
							updateData(func(d *boardVerifyData) { d.RunLive = "Stopped" })
						} else {
							msg := rt.DescribeError(recvErr).Message
							updateData(func(d *boardVerifyData) { d.RunErr = msg })
							if p.OnNotice != nil {
								p.OnNotice(msg)
							}
						}
					}
					break
				}
				if s := ev.GetStatus(); s != "" {
					updateData(func(d *boardVerifyData) {
						d.RunLive = s
						d.Steps = append(d.Steps, s)
					})
				}
				if rep := ev.GetReport(); rep != nil {
					finalRep = rep
					updateData(func(d *boardVerifyData) {
						d.Report = rep
						if rep.GetRecipe() != nil {
							d.Recipe = rep.GetRecipe()
							d.RecipeRoot = rep.GetRoot()
						}
					})
				}
			}
			canceled := errors.Is(bg.Err(), context.Canceled)
			updateData(func(d *boardVerifyData) {
				d.RunBusy = false
				if !canceled && finalRep != nil {
					d.RunLive = ""
				}
			})
			if p.OnNotice != nil {
				switch {
				case canceled:
					p.OnNotice("Verification stopped")
				case finalRep != nil && finalRep.GetOk():
					p.OnNotice("Verification passed")
				case finalRep != nil:
					p.OnNotice("Verification finished with failures")
				}
			}
			if p.OnReload != nil {
				p.OnReload()
			}
		}()
	}

	statusTxt := boardVerifyStatusLabel(p.Status.GetStatus())
	if data.RunLive != "" {
		statusTxt = data.RunLive
	}

	var acts []element.Node
	if data.RunBusy {
		acts = append(acts,
			component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}),
			kit.SecondaryBtn("verify-stop", "Stop", style.Danger, stopRun),
		)
	} else {
		runBtn := kit.PrimaryBtn("verify-run", "Run verify", style.Primary, runVerify)
		if p.Inline {
			runBtn = kit.SecondaryBtn("verify-run", "Run verify", style.Primary, runVerify)
		}
		acts = append(acts,
			kit.SecondaryBtn("verify-detect", "Detect", style.ToneAuto, func() { detect(false) }),
			runBtn,
		)
	}
	if p.OnNavigate != nil {
		acts = append(acts, kit.SecondaryBtn("verify-settings", "Settings", style.ToneAuto, func() {
			p.OnNavigate(nav.ResolveConfigRoute("tools.verify", "tools.verify"))
		}))
	}

	var rows []element.Node
	rows = append(rows,
		kit.SectionHead(t, "Verification", statusTxt, acts...),
		boardFolderPicker(boardFolderPickerProps{
			ID:       "verify-folder",
			Value:    p.Folder,
			Choices:  p.FolderChoices,
			Viewport: p.Viewport,
			OnChange: p.OnFolder,
		}),
	)

	if p.StatusErr != "" {
		rows = append(rows, boardErr(t, p.StatusErr))
	}
	if data.RunErr != "" {
		rows = append(rows, boardErr(t, data.RunErr))
	}
	if p.Status.GetStatus() == "disabled" {
		rows = append(rows, kit.TintBar(t, style.Warning, 2,
			component.Text("Verification tracking is turned off in Settings.", style.Style{FG: t.Warning, TextWrap: style.WrapWord}),
		))
	}

	if changed := p.Status.GetChangedPaths(); len(changed) > 0 {
		toggleLbl := "Show files"
		if showChanged {
			toggleLbl = "Hide files"
		}
		rows = append(rows, kit.TintBar(t, style.Warning, 2,
			component.Text(kit.Plural(len(changed), "file", "files")+" modified since last verification", style.Style{FG: t.Warning, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.SecondaryBtn("verify-changed-toggle", toggleLbl, style.ToneAuto, func() { setShowChanged(!showChanged) }),
		))
		if showChanged {
			var files []element.Node
			for _, fp := range changed {
				files = append(files, component.Text(fp, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			rows = append(rows, kit.GroupCard(t, "Changed files", kit.Plural(len(changed), "file", "files"), nil,
				component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, files...),
			))
		}
	}

	// Detected Recipe & Phase Controls
	if data.DetectBusy && data.Recipe == nil {
		rows = append(rows, kit.LoadingRow(t, "Detecting verification recipe..."))
	} else if data.DetectErr != "" && data.Recipe == nil {
		rows = append(rows, boardErr(t, data.DetectErr))
	}
	if rec := data.Recipe; rec != nil {
		sourceTag := "auto-detected"
		if rec.GetManifest() {
			sourceTag = "from .icebath/environment.json"
		}
		sub := projectJoin(rec.GetKind(), sourceTag)
		var recAct element.Node
		if !rec.GetManifest() {
			recAct = kit.SecondaryBtn("verify-save-recipe", "Save recipe", style.ToneAuto, func() { detect(true) })
		}

		phaseCheck := func(id, label string, on bool, set func(bool), cmds []string) element.Node {
			if len(cmds) == 0 {
				return nil
			}
			return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Checkbox(component.ToggleProps{
					Field: component.Field[bool]{
						Props: component.Props{ID: id, Label: label, Disabled: data.RunBusy},
						Value: state.Bind(on, set),
					},
				}),
				component.Text(strings.Join(cmds, "\n"), style.Style{FG: t.FGSecondary, Padding: style.Edges{Left: 3}, TextWrap: style.WrapWord}),
			)
		}
		var recRows []element.Node
		for _, n := range []element.Node{
			phaseCheck("verify-phase-bootstrap", "Bootstrap", useBootstrap, setUseBootstrap, rec.GetBootstrap()),
			phaseCheck("verify-phase-build", "Build", useBuild, setUseBuild, rec.GetBuild()),
			phaseCheck("verify-phase-test", "Test", useTest, setUseTest, rec.GetTest()),
		} {
			if n != nil {
				recRows = append(recRows, n)
			}
		}
		if startCmd := strings.TrimSpace(rec.GetStart()); startCmd != "" {
			startDesc := startCmd
			if rec.GetPort() > 0 {
				startDesc += fmt.Sprintf(" (port %d%s)", rec.GetPort(), rec.GetReadinessPath())
			}
			recRows = append(recRows, phaseCheck("verify-phase-start", "Startup readiness", useStart, setUseStart, []string{startDesc}))
		}
		if len(rec.GetEvidence()) > 0 {
			recRows = append(recRows, boardFacts(t, [2]string{"Detected from", strings.Join(rec.GetEvidence(), ", ")}))
		}
		if rec.GetSaved() != "" {
			recRows = append(recRows, kit.StatusRow(t.Success, t.FGSecondary, "Saved to "+projectPath(rec.GetSaved())))
		}
		recRows = append(recRows, kit.SettingRow(t, "Run options", "", "Timeouts, port override, and saving recipe", boardSwitch("verify-options", showOpts, setShowOpts), false))
		if showOpts {
			recRows = append(recRows,
				kit.SettingRow(t, "Save recipe on run", "", "Writes .icebath/environment.json in the project", boardSwitch("verify-save", saveRecipe, setSaveRecipe), false),
				component.Row(component.Props{Width: style.Full, Gap: 1, FlexWrap: style.On, FlexShrink: style.Off},
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(16)},
						boardField(t, "Port override", boardInput("verify-port", portStr, setPortStr, "Recipe default", false, nil))),
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(16)},
						boardField(t, "Command timeout (s)", boardInput("verify-timeout", timeoutStr, setTimeoutStr, "Default", false, nil))),
					component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Cells(16)},
						boardField(t, "Ready timeout (s)", boardInput("verify-ready-timeout", readyStr, setReadyStr, "Default", false, nil))),
				),
			)
		}
		if card := kit.GroupCard(t, cmp.Or(rec.GetName(), "Recipe"), sub, recAct, recRows...); card != nil {
			rows = append(rows, card)
		}
	}

	// Live progress while running
	if data.RunBusy && len(data.Steps) > 0 {
		var stepRows []element.Node
		for _, s := range data.Steps {
			stepRows = append(stepRows, kit.StatusRow(t.Primary, t.FGSecondary, s))
		}
		rows = append(rows, kit.GroupCard(t, "Progress", kit.Plural(len(data.Steps), "step", "steps"), nil, stepRows...))
	}

	// Report / Evidence / Empty state
	if rep := data.Report; rep != nil {
		verdictDot := t.Danger
		verdictTxt := "Failed"
		if rep.GetOk() {
			verdictDot = t.Success
			verdictTxt = "Passed"
		}
		var repRows []element.Node
		for _, ph := range rep.GetPhases() {
			pDot := t.Danger
			pState := fmt.Sprintf("exit %d · %.1fs", ph.GetExitCode(), ph.GetSeconds())
			if ph.GetOk() {
				pDot = t.Success
				pState = fmt.Sprintf("ok · %.1fs", ph.GetSeconds())
			} else if ph.GetTimedOut() {
				pState = fmt.Sprintf("timed out · %.1fs", ph.GetSeconds())
			}
			desc := ph.GetCommand()
			if tail := strings.TrimSpace(ph.GetTail()); tail != "" && !ph.GetOk() {
				desc = desc + "\n" + tail
			}
			repRows = append(repRows, kit.DotListRow(t, pDot, ph.GetPhase(), pState, desc))
		}
		if rd := rep.GetReadiness(); rd != nil {
			rDot := t.Danger
			rState := fmt.Sprintf("not ready · %.1fs", rd.GetSeconds())
			if rd.GetReady() {
				rDot = t.Success
				rState = fmt.Sprintf("ready · %.1fs", rd.GetSeconds())
			}
			if rd.Status != nil {
				rState = fmt.Sprintf("HTTP %d · %s", rd.GetStatus(), rState)
			}
			var parts []string
			if rd.GetUrl() != "" {
				parts = append(parts, rd.GetUrl())
			}
			if rd.GetError() != "" {
				parts = append(parts, rd.GetError())
			}
			if tail := strings.TrimSpace(rd.GetTail()); tail != "" && !rd.GetReady() {
				parts = append(parts, tail)
			}
			repRows = append(repRows, kit.DotListRow(t, rDot, "Readiness", rState, strings.Join(parts, "\n")))
		}
		for _, note := range rep.GetNotes() {
			if strings.TrimSpace(note) != "" {
				repRows = append(repRows, kit.StatusRow(t.Primary, t.FGSecondary, note))
			}
		}
		if card := kit.GroupCard(t, "Latest run", projectPath(rep.GetRoot()), kit.StatusDot(verdictDot, t.FGSecondary, verdictTxt), repRows...); card != nil {
			rows = append(rows, card)
		}
	} else if p.Status != nil && p.Status.GetEvidence() != nil {
		ev := p.Status.GetEvidence()
		evDot := t.Danger
		if strings.EqualFold(ev.GetStatus(), "passed") {
			evDot = t.Success
		}
		meta := boardVerifyStatusLabel(ev.GetStatus())
		if ev.GetExitCode() != 0 || !strings.EqualFold(ev.GetStatus(), "passed") {
			meta = fmt.Sprintf("exit %d · %s", ev.GetExitCode(), meta)
		}
		if ev.GetKind() != "" {
			meta = ev.GetKind() + " · " + meta
		}
		rows = append(rows, kit.GroupCard(t, "Last verification", ev.GetCreatedAt(), nil,
			kit.DotListRow(t, evDot, ev.GetCommand(), meta, ev.GetOutputSummary()),
		))
	} else if !p.Loaded {
		rows = append(rows, kit.LoadingRow(t, "Checking verification status..."))
	} else if p.StatusErr == "" {
		rows = append(rows, kit.EmptyState(t, "No verification run yet", "Checks build, tests, and startup readiness for the selected folder.", nil))
	}

	if p.Inline {
		return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, rows...)
	}
	return kit.ScrollBody(false, rows...)
})
