package engines

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type programsData struct {
	Rev        uint64
	Loaded     bool
	Programs   []*packagesv1.Program
	Runs       []*packagesv1.Run
	Updates    *packagesv1.UpdatesResponse
	UpdatesErr string
	Verify     *packagesv1.VerifyResponse
	VerifyErr  string
	Looking    string // "updates" or "verify" while that call runs
	Busy       string
	BusyName   string
	Progress   *packagesv1.Progress
	Stop       context.CancelFunc
	Result     *programResult
	Text       *programText
	Resolve    *packagesv1.ResolveResponse
	ResolveCmd string
	ResolveErr string
	Resolving  bool
}

// programResult is how the last program task ended.
type programResult struct {
	OK    bool
	Said  string
	Lines []*packagesv1.Line
}

// programEnvEntry is one environment variable returned by PackageService.Env.
type programEnvEntry struct {
	Key    string
	Value  string
	Secret bool
}

// programText is a read-only text shown in a dialog.
type programText struct {
	Title      string
	Body       string
	EnvEntries []programEnvEntry
}

// programConfirm is a program task waiting for confirmation.
type programConfirm struct {
	Title   string
	Message string
	Label   string
	Tone    style.Tone
	Run     func()
}

// ProgramsPanelProps configures the managed programs panel.
type ProgramsPanelProps struct {
	Runtime    *rt.Runtime
	Programs   []*packagesv1.Program
	Compact    bool
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// ProgramsPanel lists managed programs with their updates, file verification and run history.
var ProgramsPanel = component.New(func(c *state.Ctx, p ProgramsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	shell := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(programsData{}))
	muRef := state.UseRef(c, &sync.Mutex{})
	data := state.Use(c, storeRef.Current)
	tab, setTab := state.UseState(c, "programs")
	filter, setFilter := state.UseState(c, "")
	manage, setManage := state.UseState(c, "")
	pinVersion, setPinVersion := state.UseState(c, "")
	openRun, setOpenRun := state.UseState[*packagesv1.Run](c, nil)
	confirm, setConfirm := state.UseState[*programConfirm](c, nil)
	resolveOpen, setResolveOpen := state.UseState(c, false)
	resolveInput, setResolveInput := state.UseState(c, "")
	envRevealed, setEnvRevealed := state.UseState(c, false)

	updateData := func(fn func(*programsData)) {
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
	svcs := p.Runtime.Services()
	ready := svcs != nil && svcs.Packages != nil

	reload := func() {
		if !ready {
			updateData(func(d *programsData) { d.Loaded = true })
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			list, listErr := svcs.Packages.List(bg, &packagesv1.ListRequest{})
			hist, _ := svcs.Packages.History(bg, &packagesv1.HistoryRequest{})
			updateData(func(d *programsData) {
				d.Loaded = true
				if listErr == nil {
					d.Programs = list.GetPrograms()
				}
				d.Runs = hist.GetRuns()
			})
			if listErr != nil {
				notice(rt.DescribeError(listErr).Message)
			}
		}()
	}
	state.UseEffect(c, func() state.Cleanup {
		reload()
		return nil
	}, state.On(p.Runtime, shell.Profile, shell.ServerAddress, shell.Connected))

	findUpdates := func() {
		if !ready {
			return
		}
		claimed := false
		updateData(func(d *programsData) {
			if d.Looking == "" {
				claimed = true
				d.Looking, d.UpdatesErr = "updates", ""
			}
		})
		if !claimed {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 2*time.Minute)
			defer cancel()
			resp, err := svcs.Packages.Updates(bg, &packagesv1.UpdatesRequest{})
			updateData(func(d *programsData) {
				d.Looking = ""
				d.Updates = resp
				if err != nil {
					d.UpdatesErr = rt.DescribeError(err).Message
				}
			})
		}()
	}
	verify := func(repair bool) {
		if !ready {
			return
		}
		claimed := false
		updateData(func(d *programsData) {
			if d.Looking == "" {
				claimed = true
				d.Looking, d.VerifyErr = "verify", ""
			}
		})
		if !claimed {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 5*time.Minute)
			defer cancel()
			resp, err := svcs.Packages.Verify(bg, &packagesv1.VerifyRequest{Repair: repair})
			updateData(func(d *programsData) {
				d.Looking = ""
				d.Verify = resp
				if err != nil {
					d.VerifyErr = rt.DescribeError(err).Message
				}
			})
		}()
	}
	resolveCmd := func(cmd, prog string) {
		if !ready {
			return
		}
		cmd = strings.TrimSpace(cmd)
		prog = strings.TrimSpace(prog)
		if cmd == "" && prog == "" {
			return
		}
		label := cmp.Or(cmd, prog)
		updateData(func(d *programsData) {
			d.Resolving = true
			d.ResolveCmd = label
			d.ResolveErr = ""
			d.Resolve = nil
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.Packages.Resolve(bg, &packagesv1.ResolveRequest{Command: cmd, Program: prog})
			updateData(func(d *programsData) {
				d.Resolving = false
				d.Resolve = resp
				if err != nil {
					d.ResolveErr = rt.DescribeError(err).Message
				}
			})
		}()
	}

	// run follows one streaming program task and keeps its output for the result bar.
	run := func(name, label string, open func(context.Context) (icebath.Stream[packagesv1.Event], error)) {
		if !ready {
			return
		}
		bg, cancel := context.WithCancel(p.Runtime.Ctx())
		started := false
		updateData(func(d *programsData) {
			if d.Busy == "" {
				started = true
				d.Busy, d.BusyName, d.Progress, d.Result, d.Stop = label, name, nil, nil, cancel
			}
		})
		if !started {
			cancel()
			notice("Another program task is running")
			return
		}
		go func() {
			defer cancel()
			var lines []*packagesv1.Line
			var warnings, failed []string
			var refusal, good string
			var done *packagesv1.Done
			fail := func(s *packagesv1.Step) {
				said := strings.TrimSpace(s.GetName() + ": " + s.GetDetail())
				if s.GetOk() || slices.Contains(failed, said) {
					return
				}
				failed = append(failed, said)
				if tail := strings.TrimSpace(s.GetLogTail()); tail != "" {
					lines = append(lines, &packagesv1.Line{Text: tail, Tone: packagesv1.Tone_TONE_DETAIL})
				}
			}
			stream, err := open(bg)
			if err == nil {
				defer stream.Close()
				for {
					ev, rerr := stream.Receive()
					if rerr != nil {
						if !errors.Is(rerr, io.EOF) {
							err = rerr
						}
						break
					}
					if ln := ev.GetLine(); ln != nil {
						lines = append(lines, ln)
						if ln.GetTone() == packagesv1.Tone_TONE_GOOD {
							good = ln.GetText()
						}
					}
					if pr := ev.GetProgress(); pr != nil {
						updateData(func(d *programsData) { d.Progress = pr })
					}
					if s := ev.GetStep(); s != nil {
						fail(s)
					}
					if w := ev.GetWarning(); w != "" {
						warnings = append(warnings, w)
					}
					if r := ev.GetRefusal(); r != "" {
						refusal = r
					}
					if dn := ev.GetDone(); dn != nil {
						done = dn
						for _, s := range dn.GetFailed() {
							fail(s)
						}
					}
				}
			}
			res := &programResult{OK: done.GetOk(), Lines: lines}
			switch {
			case bg.Err() != nil:
				res.Said = "Stopped"
			case err != nil:
				res.Said = rt.DescribeError(err).Message
			case res.OK && len(warnings) > 0:
				res.Said = strings.Join(warnings, "\n")
			case res.OK:
				last := ""
				if len(lines) > 0 {
					last = lines[len(lines)-1].GetText()
				}
				res.Said = cmp.Or(good, last, "Done")
			default:
				res.Said = cmp.Or(refusal, done.GetError(), strings.Join(failed, "\n"), "Task failed")
			}
			updateData(func(d *programsData) {
				d.Busy, d.BusyName, d.Progress, d.Stop = "", "", nil, nil
				// A plain success only needs the notice.
				if !res.OK || len(warnings) > 0 || len(lines) > 1 {
					d.Result = res
				}
				d.Updates = nil
				d.Verify = nil
			})
			notice(res.Said)
			reload()
		}()
	}
	install := func(name, title string) {
		run(name, "Installing "+title+"...", func(bg context.Context) (icebath.Stream[packagesv1.Event], error) {
			return svcs.Packages.Install(bg, &packagesv1.InstallRequest{Names: []string{name}, RequestId: rand.Text()})
		})
	}
	reinstall := func(name, title string) {
		run(name, "Reinstalling "+title+"...", func(bg context.Context) (icebath.Stream[packagesv1.Event], error) {
			return svcs.Packages.Install(bg, &packagesv1.InstallRequest{Names: []string{name}, Again: true, RequestId: rand.Text()})
		})
	}
	installDefaults := func() {
		run("", "Installing missing defaults...", func(bg context.Context) (icebath.Stream[packagesv1.Event], error) {
			return svcs.Packages.Install(bg, &packagesv1.InstallRequest{RequestId: rand.Text()})
		})
	}
	check := func(names []string, label string) {
		run(strings.Join(names, " "), label, func(bg context.Context) (icebath.Stream[packagesv1.Event], error) {
			return svcs.Packages.Check(bg, &packagesv1.CheckRequest{Names: names})
		})
	}
	update := func(names []string, label string) {
		run(strings.Join(names, " "), label, func(bg context.Context) (icebath.Stream[packagesv1.Event], error) {
			return svcs.Packages.Update(bg, &packagesv1.UpdateRequest{Names: names})
		})
	}
	pin := func(name, version, label string) {
		run(name, label, func(bg context.Context) (icebath.Stream[packagesv1.Event], error) {
			return svcs.Packages.Pin(bg, &packagesv1.PinRequest{Name: name, Version: version})
		})
	}
	remove := func(name, title string) {
		run(name, "Removing "+title+"...", func(bg context.Context) (icebath.Stream[packagesv1.Event], error) {
			return svcs.Packages.Remove(bg, &packagesv1.RemoveRequest{Names: []string{name}})
		})
	}
	clean := func() {
		run("", "Cleaning up...", func(bg context.Context) (icebath.Stream[packagesv1.Event], error) {
			return svcs.Packages.Clean(bg, &packagesv1.CleanRequest{})
		})
	}
	showEnv := func(names []string, title string) {
		if !ready {
			return
		}
		setEnvRevealed(false)
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Packages.Env(bg, &packagesv1.EnvRequest{Names: names})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			var vars []string
			var entries []programEnvEntry
			for _, k := range slices.Sorted(maps.Keys(resp.GetEnv())) {
				v := resp.GetEnv()[k]
				vars = append(vars, k+"="+v)
				entries = append(entries, programEnvEntry{Key: k, Value: v, Secret: setLooksSecretVar(k)})
			}
			body := cmp.Or(strings.Join(vars, "\n"), "No environment variables needed")
			updateData(func(d *programsData) { d.Text = &programText{Title: title, Body: body, EnvEntries: entries} })
		}()
	}
	showLog := func(name, path string) {
		if !ready {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
			defer cancel()
			resp, err := svcs.Packages.Log(bg, &packagesv1.LogRequest{Path: path})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			updateData(func(d *programsData) { d.Text = &programText{Title: "Log · " + name, Body: resp.GetText()} })
		}()
	}

	programs := data.Programs
	if programs == nil {
		programs = p.Programs
	}
	titleOf := func(name string) string {
		for _, pr := range programs {
			if pr.GetName() == name {
				return cmp.Or(pr.GetTitle(), name)
			}
		}
		return name
	}
	nameOfSet := func(setTitle string) string {
		for _, pr := range programs {
			if pr.GetName() == setTitle || strings.EqualFold(pr.GetTitle(), setTitle) {
				return pr.GetName()
			}
		}
		return setTitle
	}
	actionFor := func(prog *packagesv1.Program, verb string) *packagesv1.Action {
		for _, a := range prog.GetActions() {
			if a.GetVerb() == verb {
				return a
			}
		}
		return nil
	}

	// act runs one of the server's actions for a program, asking first when the server gives a question.
	act := func(prog *packagesv1.Program, a *packagesv1.Action) {
		name, title := prog.GetName(), cmp.Or(prog.GetTitle(), prog.GetName())
		var do func()
		switch a.GetVerb() {
		case "install":
			do = func() { install(name, title) }
		case "check":
			do = func() { check([]string{name}, "Checking "+title+"...") }
		case "update":
			do = func() { update([]string{name}, "Updating "+title+"...") }
		case "reset":
			do = func() { pin(name, "", "Resetting "+title+"...") }
		case "remove":
			do = func() { remove(name, title) }
		case "env":
			do = func() { showEnv([]string{name}, "Environment · "+title) }
		default:
			return
		}
		setManage("")
		if a.GetConfirm() == "" {
			do()
			return
		}
		tone := style.Primary
		if a.GetVerb() == "remove" {
			tone = style.Danger
		}
		label := programVerbLabel(a.GetVerb())
		setConfirm(&programConfirm{Title: label + " " + title + "?", Message: a.GetConfirm(), Label: label, Tone: tone, Run: do})
	}

	// Every block keeps its slot, nil when hidden, so focus and scroll stay put as blocks come and go.
	progCheckBtn := kit.SplitButton(kit.SplitButtonProps{
		ID:        "prog-check-all",
		Label:     "Check all",
		OnDefault: func() { check(nil, "Checking installed programs...") },
		Options: []kit.SplitOption{
			{ID: "defaults", Label: "Install missing defaults", Run: func() {
				setConfirm(&programConfirm{
					Title:   "Install missing defaults?",
					Message: "Installs required programs and default helper packages that have not been removed from this profile.",
					Label:   "Install",
					Tone:    style.Primary,
					Run:     installDefaults,
				})
			}},
			{ID: "resolve", Label: "Find command", Run: func() {
				setResolveInput("")
				updateData(func(d *programsData) { d.Resolve, d.ResolveCmd, d.ResolveErr, d.Resolving = nil, "", "", false })
				setResolveOpen(true)
			}},
			{ID: "env", Label: "Environment", Run: func() { showEnv(nil, "Environment") }},
			{ID: "clean", Label: "Clean up", DividerBefore: true, Danger: true, Run: func() {
				setConfirm(&programConfirm{
					Title:   "Clean up programs?",
					Message: "This deletes unused downloads and stale Python environments.",
					Label:   "Clean up",
					Tone:    style.Danger,
					Run:     clean,
				})
			}},
		},
	})
	var top []element.Node
	if p.Compact {
		top = append(top, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
			component.Text("Managed programs", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
			progCheckBtn,
		))
	} else {
		top = append(top, kit.SectionHead(t, "Programs", "Server-managed helper runtimes and CLI binaries", progCheckBtn))
	}
	top = append(top, kit.SegmentedBar("prog-tab", []kit.SegmentOption{
		{ID: "prog-tab-programs", Label: "Programs", Value: "programs"},
		{ID: "prog-tab-updates", Label: "Updates", Value: "updates"},
		{ID: "prog-tab-verify", Label: "Verify", Value: "verify"},
		{ID: "prog-tab-history", Label: "History", Value: "history"},
	}, tab, func(next string) {
		setTab(next)
		switch {
		case next == "updates" && data.Updates == nil:
			findUpdates()
		case next == "verify" && data.Verify == nil:
			verify(false)
		case next == "history":
			reload()
		}
	}))

	var busyRow, resultBar, dialog element.Node
	if data.Busy != "" {
		label := cmp.Or(data.Progress.GetText(), data.Busy)
		stop := data.Stop
		busyCols := []element.Node{
			component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, JustifyContent: style.SpaceBetween, FlexShrink: style.Off},
				component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, kit.LoadingRow(t, label)),
				kit.SecondaryBtn("prog-stop", "Stop", style.Danger, func() {
					if stop != nil {
						stop()
					}
				}),
			),
		}
		if pr := data.Progress; pr != nil && pr.GetTotal() > 0 {
			busyCols = append(busyCols, component.Progress(component.ProgressProps{
				Props:       component.Props{Width: style.Full},
				Value:       float64(pr.GetDone()),
				Max:         float64(pr.GetTotal()),
				ShowPercent: true,
			}))
		}
		busyRow = component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, busyCols...)
	}
	if res := data.Result; res != nil {
		tone, fg := style.Success, t.Success
		if !res.OK {
			tone, fg = style.Danger, t.Danger
		}
		acts := []element.Node{}
		if len(res.Lines) > 1 {
			acts = append(acts, kit.SecondaryBtn("prog-output", "Output", style.ToneAuto, func() {
				var out []string
				for _, ln := range res.Lines {
					out = append(out, ln.GetText())
				}
				updateData(func(d *programsData) { d.Text = &programText{Title: "Output", Body: strings.Join(out, "\n")} })
			}))
		}
		acts = append(acts, kit.SecondaryBtn("prog-result-dismiss", "Dismiss", style.ToneAuto, func() {
			updateData(func(d *programsData) { d.Result = nil })
		}))
		resultBar = kit.TintBar(t, tone, 2,
			component.Text(res.Said, style.Style{FG: fg, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, acts...),
		)
	}

	var nodes []element.Node
	switch tab {
	case "updates":
		nodes = append(nodes, renderProgramUpdates(t, data, titleOf, nameOfSet, findUpdates, func(names []string, label string) {
			msg := "This updates " + strings.TrimSuffix(strings.TrimPrefix(label, "Updating "), "...") + " for every profile on this computer."
			setConfirm(&programConfirm{Title: "Update programs?", Message: msg, Label: "Update", Tone: style.Primary, Run: func() { update(names, label) }})
		})...)
	case "verify":
		nodes = append(nodes, renderProgramVerify(t, data, titleOf, verify, func() {
			setConfirm(&programConfirm{
				Title:   "Repair uv cache?",
				Message: "This deletes corrupt cache entries so they are downloaded again.",
				Label:   "Repair",
				Tone:    style.Warning,
				Run:     func() { verify(true) },
			})
		}, func(badNames []string) {
			setConfirm(&programConfirm{
				Title:   "Repair programs?",
				Message: "Checks and reinstalls broken or modified programs: " + strings.Join(badNames, ", ") + ".",
				Label:   "Repair",
				Tone:    style.Warning,
				Run:     func() { check(badNames, "Repairing programs...") },
			})
		})...)
	case "history":
		nodes = append(nodes, renderProgramHistory(t, data, titleOf, func(r *packagesv1.Run) { setOpenRun(r) })...)
	default:
		if len(programs) == 0 {
			if !data.Loaded {
				nodes = append(nodes, kit.LoadingRow(t, "Loading programs..."))
			} else {
				nodes = append(nodes, kit.EmptyState(t, "No managed programs reported", "", nil))
			}
			break
		}
		nodes = append(nodes, component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "prog-filter", Width: style.Full, Elevation: style.Flat},
					Value: state.Bind(filter, setFilter),
				},
				Placeholder: "Filter programs...",
			},
			Prefix: "⌕ ",
		}))
		q := strings.ToLower(strings.TrimSpace(filter))
		var rows []element.Node
		for _, pr := range programs {
			prog := pr
			if q != "" {
				hay := strings.ToLower(prog.GetName() + " " + prog.GetTitle() + " " + prog.GetAbout() + " " + prog.GetFeature())
				if !strings.Contains(hay, q) {
					continue
				}
			}
			dot, meta := programDot(t, prog), programMeta(prog)
			var acts []element.Node
			btnLabel := ""
			var btnRun func()
			title := cmp.Or(prog.GetTitle(), prog.GetName())
			switch prog.GetState() {
			case packagesv1.State_STATE_ABSENT:
				btnLabel = "Install"
				btnRun = func() {
					if a := actionFor(prog, "install"); a != nil {
						act(prog, a)
						return
					}
					install(prog.GetName(), title)
				}
			case packagesv1.State_STATE_OUTDATED:
				btnLabel = "Update"
				btnRun = func() {
					if a := actionFor(prog, "update"); a != nil {
						act(prog, a)
						return
					}
					update([]string{prog.GetName()}, "Updating "+title+"...")
				}
			case packagesv1.State_STATE_BROKEN:
				btnLabel = "Repair"
				btnRun = func() {
					if a := actionFor(prog, "check"); a != nil {
						act(prog, a)
						return
					}
					check([]string{prog.GetName()}, "Repairing "+title+"...")
				}
			}
			if data.BusyName == prog.GetName() {
				acts = append(acts,
					component.Spinner(component.SpinnerProps{Props: component.Props{FG: t.Primary, FlexShrink: style.Off}}),
					component.Text(strings.Fields(data.Busy)[0]+"...", style.Style{FG: t.FGSecondary, TextWrap: style.WrapNone}),
				)
				rows = append(rows, kit.DotListRow(t, dot, prog.GetTitle(), meta, prog.GetAbout(), acts...))
				continue
			}
			if btnLabel != "" {
				acts = append(acts, kit.SecondaryBtn("prog-inst-"+prog.GetName(), btnLabel, style.Primary, btnRun))
			}
			if len(prog.GetActions()) > 0 || prog.GetSection() != "" {
				acts = append(acts, kit.SecondaryBtn("prog-manage-"+prog.GetName(), "Manage", style.ToneAuto, func() {
					setPinVersion("")
					setManage(prog.GetName())
				}))
			}
			rows = append(rows, kit.DotListRow(t, dot, prog.GetTitle(), meta, prog.GetAbout(), acts...))
		}
		if len(rows) == 0 && q != "" {
			nodes = append(nodes, kit.EmptyState(t, "No matching programs", "Clear the filter to view all programs.", nil))
		} else if card := kit.GroupCard(t, "", "", nil, rows...); card != nil {
			nodes = append(nodes, card)
		}
	}

	// Dialogs
	if manage != "" {
		for _, pr := range programs {
			prog := pr
			if prog.GetName() == manage {
				var onOpenSection func()
				if prog.GetSection() != "" && p.OnNavigate != nil {
					sec := prog.GetSection()
					onOpenSection = func() {
						setManage("")
						p.OnNavigate(nav.ResolveConfigRoute(sec, sec))
					}
				}
				dialog = programManageDialog(t, prog, pinVersion, setPinVersion,
					func(a *packagesv1.Action) { act(prog, a) },
					func(a *packagesv1.Action, version string) {
						if strings.ContainsAny(version, " \t") {
							notice("Version cannot contain spaces")
							return
						}
						title := cmp.Or(prog.GetTitle(), prog.GetName())
						doPin := func() { pin(prog.GetName(), version, "Pinning "+title+"...") }
						setManage("")
						if a != nil && a.GetConfirm() != "" {
							setConfirm(&programConfirm{
								Title:   "Pin " + title + "?",
								Message: a.GetConfirm(),
								Label:   "Pin",
								Tone:    style.Primary,
								Run:     doPin,
							})
							return
						}
						doPin()
					},
					func() {
						title := cmp.Or(prog.GetTitle(), prog.GetName())
						setManage("")
						setConfirm(&programConfirm{
							Title:   "Reinstall " + title + "?",
							Message: "Reinstall this program? Features using it will pause briefly.",
							Label:   "Reinstall",
							Tone:    style.Warning,
							Run:     func() { reinstall(prog.GetName(), title) },
						})
					},
					func() {
						setManage("")
						setResolveInput(prog.GetName())
						setResolveOpen(true)
						resolveCmd("", prog.GetName())
					},
					onOpenSection,
					func() { setManage("") },
				)
				break
			}
		}
	}
	if resolveOpen {
		closeResolve := func() { setResolveOpen(false) }
		dialog = programResolveDialog(t, resolveInput, setResolveInput, data.Resolving, data.ResolveCmd, data.ResolveErr, data.Resolve,
			func(cmd string) { resolveCmd(cmd, "") },
			closeResolve,
		)
	}
	if openRun != nil && data.Text == nil {
		dialog = programRunDialog(t, openRun, titleOf, showLog, func() { setOpenRun(nil) })
	}
	if data.Text != nil {
		closeText := func() {
			setEnvRevealed(false)
			updateData(func(d *programsData) { d.Text = nil })
		}
		displayBody := data.Text.Body
		hasSecrets := false
		if len(data.Text.EnvEntries) > 0 {
			var lines []string
			for _, e := range data.Text.EnvEntries {
				val := e.Value
				if e.Secret {
					hasSecrets = true
					if !envRevealed {
						val = "••••••••"
					}
				}
				lines = append(lines, e.Key+"="+val)
			}
			displayBody = strings.Join(lines, "\n")
		}
		fullBody := data.Text.Body
		var textActs []element.Node
		if hasSecrets {
			lbl := "Show secrets"
			if envRevealed {
				lbl = "Hide secrets"
			}
			textActs = append(textActs, kit.SecondaryBtn("prog-text-reveal", lbl, style.ToneAuto, func() {
				setEnvRevealed(!envRevealed)
			}))
		}
		if curApp != nil && strings.TrimSpace(fullBody) != "" {
			textActs = append(textActs, kit.SecondaryBtn("prog-text-copy", "Copy", style.ToneAuto, func() {
				curApp.Clipboard().Write(fullBody)
				notice("Copied to clipboard")
			}))
		}
		textActs = append(textActs, kit.SecondaryBtn("prog-text-done", "Close", style.ToneAuto, closeText))
		dialog = kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "prog-text-dialog",
			Title:    data.Text.Title,
			MaxWidth: 96,
			OnClose:  closeText,
			Actions:  textActs,
		}, component.Box(component.Props{Width: style.Full, BG: kit.CodeEditorBG(t), Padding: style.XY(1, 0)},
			component.Text(strings.TrimSpace(safetext.CleanText(displayBody)), style.Style{FG: t.FG, TextWrap: style.WrapWord}),
		))
	}
	if confirm != nil {
		dialog = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "prog-confirm",
			Title:        confirm.Title,
			Message:      confirm.Message,
			ConfirmLabel: confirm.Label,
			ConfirmTone:  confirm.Tone,
			OnCancel:     func() { setConfirm(nil) },
			OnConfirm: func() {
				setConfirm(nil)
				confirm.Run()
			},
		})
	}
	body := component.Col(component.Props{Key: tab, Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, append(top, busyRow, resultBar, body, dialog)...)
})

func programVerbLabel(verb string) string {
	if verb == "" {
		return ""
	}
	if verb == "env" {
		return "Environment"
	}
	return strings.ToUpper(verb[:1]) + verb[1:]
}

func programDot(t style.Theme, prog *packagesv1.Program) style.Color {
	switch prog.GetState() {
	case packagesv1.State_STATE_ABSENT:
		return t.FGDisabled
	case packagesv1.State_STATE_OUTDATED, packagesv1.State_STATE_UNSUPPORTED:
		return t.Warning
	case packagesv1.State_STATE_BROKEN:
		return t.Danger
	case packagesv1.State_STATE_SYSTEM:
		if prog.GetSystem() == "" {
			return t.Warning
		}
	}
	return t.Success
}

func programMeta(prog *packagesv1.Program) string {
	ver := prog.GetVersion()
	switch prog.GetState() {
	case packagesv1.State_STATE_SYSTEM:
		return cmp.Or(prog.GetSystem(), "not found")
	case packagesv1.State_STATE_UNSUPPORTED:
		return strings.TrimSpace(ver + " unsupported")
	case packagesv1.State_STATE_ABSENT:
		ver = "not installed"
	case packagesv1.State_STATE_BROKEN:
		ver = strings.TrimSpace(ver + " broken")
	case packagesv1.State_STATE_CURRENT:
		ver = cmp.Or(ver, "installed")
	}
	if prog.GetPinned() != "" && prog.GetPinned() != prog.GetVersion() {
		ver += " → " + prog.GetPinned()
	}
	return ver
}

func programManageDialog(
	t style.Theme,
	prog *packagesv1.Program,
	pinVersion string,
	setPinVersion func(string),
	onAct func(*packagesv1.Action),
	onPin func(*packagesv1.Action, string),
	onReinstall func(),
	onResolve func(),
	onOpenSection func(),
	onClose func(),
) element.Node {
	used := "No"
	if prog.GetUsed() {
		used = "Yes"
	}
	if prog.GetShared() {
		used += " · shared with other profiles"
	}
	size := ""
	if prog.GetSize() > 0 {
		size = kit.FormatBytes(prog.GetSize())
	}
	var flags []string
	if prog.GetProvided() {
		flags = append(flags, "System package")
	} else if prog.GetDefault() {
		flags = append(flags, "Default")
	} else if prog.GetOptional() {
		flags = append(flags, "Optional")
	} else {
		flags = append(flags, "Required")
	}
	if prog.GetRemoved() {
		flags = append(flags, "Removed from profile")
	}
	if prog.GetUpdated() {
		flags = append(flags, "Updated past build pin")
	}
	buildVer := ""
	if prog.GetBuild() != "" && prog.GetBuild() != prog.GetPinned() {
		buildVer = prog.GetBuild()
	}
	body := []element.Node{component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		settingsFactRow(t, "Status", programMeta(prog)),
		settingsFactRow(t, "Pinned", prog.GetPinned()),
		settingsFactRow(t, "Build version", buildVer),
		settingsFactRow(t, "Feature", prog.GetFeature()),
		settingsFactRow(t, "Role", strings.Join(flags, " · ")),
		settingsFactRow(t, "In use", used),
		settingsFactRow(t, "Needed by", strings.Join(prog.GetNeededBy(), ", ")),
		settingsFactRow(t, "Unsupported", prog.GetUnsupported()),
		settingsFactRow(t, "Size", size),
	)}
	if prog.GetNote() != "" {
		body = append(body, component.Text(prog.GetNote(), style.Style{FG: t.Warning, TextWrap: style.WrapWord}))
	}
	for _, actItem := range prog.GetActions() {
		a := actItem
		label := programVerbLabel(a.GetVerb())
		body = append(body, kit.Hairline(t, 1))
		if a.GetVerb() == "pin" {
			submit := func(v string) {
				if v = strings.TrimSpace(v); v != "" {
					onPin(a, v)
				}
			}
			body = append(body, kit.SettingRow(t, label, "", a.GetAbout(), kit.MarkTall(component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
				component.Input(component.InputProps{
					TextField: component.TextField{
						Field: component.Field[string]{
							Props: component.Props{ID: "prog-pin-version", Width: style.Cells(24), Material: style.Panel, Elevation: style.Flat},
							Value: state.Bind(pinVersion, setPinVersion),
						},
						Placeholder: cmp.Or(prog.GetPinned(), "Version"),
						OnSubmit:    submit,
					},
				}),
				kit.SecondaryBtn("prog-act-pin", label, style.ToneAuto, func() { submit(pinVersion) }),
			)), false))
			continue
		}
		tone := style.ToneAuto
		if a.GetVerb() == "remove" {
			tone = style.Danger
		}
		btn := label
		if a.GetVerb() == "env" {
			btn = "Show"
		}
		body = append(body, kit.ListRow(t, label, "", a.GetAbout(), kit.SecondaryBtn("prog-act-"+a.GetVerb(), btn, tone, func() { onAct(a) })))
	}
	canReinstall := !prog.GetProvided() && !prog.GetKept() && (prog.GetState() == packagesv1.State_STATE_CURRENT || prog.GetState() == packagesv1.State_STATE_OUTDATED || prog.GetState() == packagesv1.State_STATE_BROKEN)
	if canReinstall {
		body = append(body, kit.Hairline(t, 1),
			kit.ListRow(t, "Reinstall", "", "Download and reinstall this program",
				kit.SecondaryBtn("prog-act-reinstall", "Reinstall", style.ToneAuto, onReinstall),
			),
		)
	}
	if !prog.GetKept() && !prog.GetPython() {
		body = append(body, kit.Hairline(t, 1),
			kit.ListRow(t, "Command path", "", "Check where this program resolves on PATH and in the managed store",
				kit.SecondaryBtn("prog-act-resolve", "Find command", style.ToneAuto, onResolve),
			),
		)
	}
	var actions []element.Node
	if onOpenSection != nil {
		actions = append(actions, kit.SecondaryBtn("prog-act-settings", "Open settings", style.ToneAuto, onOpenSection))
	}
	actions = append(actions, kit.SecondaryBtn("prog-manage-done", "Close", style.ToneAuto, onClose))
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "prog-manage-dialog",
		Title:    cmp.Or(prog.GetTitle(), prog.GetName()),
		Subtitle: prog.GetAbout(),
		MaxWidth: 76,
		OnClose:  onClose,
		Actions:  actions,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
}

func programResolveDialog(
	t style.Theme,
	input string,
	setInput func(string),
	resolving bool,
	lastCmd string,
	errMsg string,
	resp *packagesv1.ResolveResponse,
	onResolve func(string),
	onClose func(),
) element.Node {
	submit := func(v string) {
		if v = strings.TrimSpace(v); v != "" {
			onResolve(v)
		}
	}
	body := []element.Node{
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "prog-resolve-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Elevation: style.Flat},
						Value: state.Bind(input, setInput),
					},
					Placeholder: "Command name or path (e.g. git, node, ffmpeg)",
					OnSubmit:    submit,
				},
			}),
			kit.PrimaryBtn("prog-resolve-btn", "Resolve", style.Primary, func() { submit(input) }),
		),
	}
	if resolving {
		body = append(body, kit.LoadingRow(t, "Resolving "+lastCmd+"..."))
	} else if errMsg != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	} else if resp != nil {
		foundLbl := "Not found"
		dot := t.Warning
		switch resp.GetFound() {
		case packagesv1.Found_FOUND_EXPLICIT:
			foundLbl, dot = "Explicit path", t.Success
		case packagesv1.Found_FOUND_PATH:
			foundLbl, dot = "Profile PATH", t.Success
		case packagesv1.Found_FOUND_STORE:
			foundLbl, dot = "Managed store", t.Success
		case packagesv1.Found_FOUND_KNOWN_DIR:
			foundLbl, dot = "Known directory", t.Success
		}
		summary := foundLbl
		if resp.GetPath() != "" {
			summary += " · " + resp.GetPath()
		}
		body = append(body, kit.StatusRow(dot, t.FG, summary))
		var candRows []element.Node
		for _, cand := range resp.GetCandidates() {
			cDot := t.FGDisabled
			stateTxt := "not present"
			if cand.GetPresent() && cand.GetExcluded() == "" {
				cDot, stateTxt = t.Success, "usable"
			} else if cand.GetPresent() {
				cDot, stateTxt = t.Warning, "excluded"
			}
			desc := cand.GetExcluded()
			candRows = append(candRows, kit.DotListRow(t, cDot, cmp.Or(cand.GetValue(), cand.GetSource()), cand.GetSource()+" · "+stateTxt, desc))
		}
		if card := kit.GroupCard(t, "Search order", "", nil, candRows...); card != nil {
			body = append(body, card)
		}
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "prog-resolve-dialog",
		Title:    "Find command",
		Subtitle: "See where a command resolves on the server host",
		MaxWidth: 80,
		OnClose:  onClose,
		Actions:  []element.Node{kit.SecondaryBtn("prog-resolve-close", "Close", style.ToneAuto, onClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
}

func renderProgramUpdates(t style.Theme, data programsData, titleOf, nameOfSet func(string) string, find func(), update func(names []string, label string)) []element.Node {
	if data.Looking == "updates" {
		return []element.Node{kit.LoadingRow(t, "Checking for updates...")}
	}
	again := kit.SecondaryBtn("prog-updates-check", "Check for updates", style.ToneAuto, find)
	if data.UpdatesErr != "" {
		return []element.Node{kit.EmptyState(t, "Update check failed", data.UpdatesErr, again)}
	}
	up := data.Updates
	if up == nil {
		return []element.Node{kit.EmptyState(t, "No update check yet", "", again)}
	}
	var rows []element.Node
	newer := 0
	for _, nItem := range up.GetPrograms() {
		n := nItem
		title := titleOf(n.GetName())
		if n.GetFailure() != "" {
			rows = append(rows, kit.DotListRow(t, t.Warning, title, n.GetPinned(), n.GetFailure()))
			continue
		}
		newer++
		meta := n.GetPinned() + " → " + n.GetNewest()
		if n.GetRebuilt() {
			meta = n.GetPinned() + " rebuilt"
		}
		rows = append(rows, kit.DotListRow(t, t.Primary, title, meta, "",
			kit.SecondaryBtn("prog-update-"+n.GetName(), "Update", style.Primary, func() {
				update([]string{n.GetName()}, "Updating "+title+"...")
			}),
		))
	}
	for _, s := range up.GetSets() {
		setTitle := s
		setName := nameOfSet(setTitle)
		newer++
		rows = append(rows, kit.DotListRow(t, t.Primary, setTitle, "Python environment", "",
			kit.SecondaryBtn("prog-update-set-"+setName, "Update", style.Primary, func() {
				update([]string{setName}, "Updating "+setTitle+"...")
			}),
		))
	}
	if envs := up.GetEnvironments(); len(envs) > 0 {
		rows = append(rows, kit.ListRow(t, "Python environments", kit.Plural(len(envs), "package", "packages"), strings.Join(envs, ", ")))
	}
	if held := up.GetHeld(); len(held) > 0 {
		rows = append(rows, kit.ListRow(t, "Held back", "below the minimum release age", strings.Join(held, ", ")))
	}
	acts := []element.Node{again}
	if newer > 0 || len(up.GetEnvironments()) > 0 {
		acts = append(acts, kit.PrimaryBtn("prog-update-all", "Update all", style.Primary, func() {
			update(nil, "Updating all programs...")
		}))
	}
	nodes := []element.Node{component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, acts...)}
	if len(rows) == 0 {
		rows = append(rows, kit.StatusRow(t.Success, t.FG, "All programs are up to date"))
	}
	return append(nodes, kit.GroupCard(t, "", "", nil, rows...))
}

func renderProgramVerify(t style.Theme, data programsData, titleOf func(string) string, verify func(repair bool), repairCache func(), repairPrograms func([]string)) []element.Node {
	if data.Looking == "verify" {
		return []element.Node{kit.LoadingRow(t, "Verifying program files...")}
	}
	again := kit.SecondaryBtn("prog-verify", "Verify files", style.ToneAuto, func() { verify(false) })
	if data.VerifyErr != "" {
		return []element.Node{kit.EmptyState(t, "Verification failed", data.VerifyErr, again)}
	}
	res := data.Verify
	if res == nil {
		return []element.Node{kit.EmptyState(t, "Files not verified yet", "", again)}
	}
	var bad, good []element.Node
	var badNames []string
	skipped := 0
	for _, v := range res.GetPrograms() {
		dot, word, problem := t.Success, "verified", false
		switch v.GetVerdict() {
		case packagesv1.Verdict_VERDICT_OK:
		case packagesv1.Verdict_VERDICT_PROVIDED, packagesv1.Verdict_VERDICT_SYSTEM:
			word = "system copy"
		case packagesv1.Verdict_VERDICT_STAGED:
			word = "staged"
		case packagesv1.Verdict_VERDICT_ABSENT, packagesv1.Verdict_VERDICT_UNSUPPORTED:
			if v.GetOptional() || v.GetVerdict() == packagesv1.Verdict_VERDICT_UNSUPPORTED {
				skipped++
				continue
			}
			dot, word, problem = t.Warning, "not installed", true
		case packagesv1.Verdict_VERDICT_OUTDATED:
			dot, word, problem = t.Warning, "outdated", true
		case packagesv1.Verdict_VERDICT_BROKEN:
			dot, word, problem = t.Danger, "broken", true
		case packagesv1.Verdict_VERDICT_TAMPERED:
			dot, word, problem = t.Danger, "modified", true
		case packagesv1.Verdict_VERDICT_UNREADABLE:
			dot, word, problem = t.Danger, "unreadable", true
		default:
			dot, word, problem = t.Warning, "unknown", true
		}
		row := kit.DotListRow(t, dot, titleOf(v.GetName()), strings.TrimSpace(v.GetVersion()+" "+word), v.GetDetail())
		if problem {
			bad = append(bad, row)
			if v.GetName() != "" {
				badNames = append(badNames, v.GetName())
			}
		} else {
			good = append(good, row)
		}
	}
	cacheDot, cacheMeta := t.Success, "no corrupt entries"
	cacheDesc := res.GetCache()
	var cacheActs []element.Node
	if len(res.GetRepaired()) > 0 {
		cacheMeta = "repaired " + strings.Join(res.GetRepaired(), ", ")
	}
	if len(res.GetCorrupt()) > 0 || res.GetCacheError() != "" {
		cacheDot = t.Danger
		cacheMeta = fmt.Sprintf("%d corrupt", len(res.GetCorrupt()))
		cacheDesc = cmp.Or(res.GetCacheError(), strings.Join(res.GetCorrupt(), ", "))
		cacheActs = append(cacheActs, kit.SecondaryBtn("prog-cache-repair", "Repair", style.Warning, repairCache))
	}
	summary := kit.StatusRow(t.Success, t.FG, "All required programs verified")
	if !res.GetOk() {
		summary = kit.StatusRow(t.Danger, t.FG, fmt.Sprintf("%s found", kit.Plural(len(bad)+len(cacheActs), "problem", "problems")))
	}
	rows := append([]element.Node{summary}, bad...)
	rows = append(rows, good...)
	rows = append(rows, kit.DotListRow(t, cacheDot, "uv cache", cacheMeta, cacheDesc, cacheActs...))
	if skipped > 0 {
		rows = append(rows, component.Text(fmt.Sprintf("%s not installed", kit.Plural(skipped, "optional or unsupported program", "optional or unsupported programs")), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
	}
	topActs := []element.Node{again}
	if len(badNames) > 0 {
		topActs = append(topActs, kit.SecondaryBtn("prog-verify-repair", "Repair programs", style.Warning, func() {
			repairPrograms(badNames)
		}))
	}
	return []element.Node{
		component.Row(component.Props{Gap: 1, AlignItems: style.Center, FlexShrink: style.Off}, topActs...),
		kit.GroupCard(t, "", "", nil, rows...),
	}
}

func programRunTitle(r *packagesv1.Run, titleOf func(string) string) string {
	verb := map[packagesv1.Kind]string{
		packagesv1.Kind_KIND_INSTALL: "Install",
		packagesv1.Kind_KIND_REMOVE:  "Remove",
		packagesv1.Kind_KIND_CHECK:   "Check",
		packagesv1.Kind_KIND_UPDATE:  "Update",
		packagesv1.Kind_KIND_PIN:     "Pin",
		packagesv1.Kind_KIND_CLEAN:   "Clean up",
	}[r.GetKind()]
	if verb == "" {
		verb = "Run"
	}
	if r.GetKind() == packagesv1.Kind_KIND_CLEAN {
		return verb
	}
	if len(r.GetNames()) == 0 {
		return verb + " all"
	}
	var names []string
	for _, n := range r.GetNames() {
		names = append(names, titleOf(n))
	}
	return verb + " " + strings.Join(names, ", ")
}

func programRunState(t style.Theme, r *packagesv1.Run) (style.Color, string) {
	switch {
	case r.GetRunning():
		return t.Primary, "running"
	case r.GetFinished() == nil:
		return t.Warning, "interrupted"
	case r.GetOk():
		return t.Success, "succeeded"
	}
	return t.Danger, "failed"
}

func renderProgramHistory(t style.Theme, data programsData, titleOf func(string) string, onOpen func(*packagesv1.Run)) []element.Node {
	if !data.Loaded {
		return []element.Node{kit.LoadingRow(t, "Loading history...")}
	}
	if len(data.Runs) == 0 {
		return []element.Node{kit.EmptyState(t, "No program runs yet", "", nil)}
	}
	var rows []element.Node
	for i, r := range data.Runs {
		dot, word := programRunState(t, r)
		meta := word + " · " + r.GetStarted().AsTime().Local().Format("Jan 2 15:04")
		if r.GetFinished() != nil {
			if took := kit.FormatDurationShort(r.GetFinished().AsTime().Sub(r.GetStarted().AsTime())); took != "" && took != "0s" {
				meta += " · " + took
			}
		}
		desc := r.GetRefusal()
		for _, s := range r.GetSteps() {
			if desc == "" && !s.GetOk() {
				desc = s.GetName() + ": " + s.GetDetail()
			}
		}
		rows = append(rows, kit.DotListRow(t, dot, programRunTitle(r, titleOf), meta, desc,
			kit.SecondaryBtn(fmt.Sprintf("prog-run-%d", i), "Details", style.ToneAuto, func() { onOpen(r) }),
		))
	}
	return []element.Node{kit.GroupCard(t, "", "", nil, rows...)}
}

func programRunDialog(t style.Theme, r *packagesv1.Run, titleOf func(string) string, onLog func(name, path string), onClose func()) element.Node {
	_, word := programRunState(t, r)
	var body []element.Node
	if r.GetRefusal() != "" {
		body = append(body, kit.StatusRow(t.Danger, t.FG, r.GetRefusal()))
	}
	for i, s := range r.GetSteps() {
		if i > 0 {
			body = append(body, kit.Hairline(t, 1))
		}
		dot, line := t.Success, s.GetName()
		if !s.GetOk() {
			dot = t.Danger
		}
		if s.GetDetail() != "" {
			line += ": " + s.GetDetail()
		}
		row := []element.Node{component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}, kit.StatusRow(dot, t.FG, line))}
		if s.GetLog() != "" {
			row = append(row, kit.SecondaryBtn(fmt.Sprintf("prog-log-%d", i), "Log", style.ToneAuto, func() { onLog(s.GetName(), s.GetLog()) }))
		}
		body = append(body, component.Row(component.Props{Width: style.Full, Gap: 2, AlignItems: style.Center, FlexShrink: style.Off}, row...))
	}
	for _, w := range r.GetWarnings() {
		body = append(body, kit.StatusRow(t.Warning, t.FG, w))
	}
	if len(body) == 0 {
		body = append(body, component.Text("No steps recorded", style.Style{FG: t.FGSecondary}))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "prog-run-dialog",
		Title:    programRunTitle(r, titleOf),
		Subtitle: word + " · " + r.GetStarted().AsTime().Local().Format("Jan 2 15:04"),
		MaxWidth: 76,
		OnClose:  onClose,
		Actions:  []element.Node{kit.SecondaryBtn("prog-run-done", "Close", style.ToneAuto, onClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
}
