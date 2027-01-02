package engines

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type procSnapshot struct {
	Rev    uint64
	Loaded bool
	Procs  []*terminalv1.Process
}

type procOutSnapshot struct {
	Rev       uint64
	ProcID    string
	Text      string
	Truncated bool
	Hidden    bool
	HasStream bool
}

// ProcessesPanelProps configures the live background process inspector & interactive stdin console.
type ProcessesPanelProps struct {
	Runtime  *rt.Runtime
	OnNotice func(string)
}

// ProcessesPanel streams ProcessService via Client.FollowProcesses + Client.FollowProcess live output,
// supporting interactive stdin, EOF, stop, and stop-all with confirmation.
var ProcessesPanel = component.New(func(c *state.Ctx, p ProcessesPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	shellSnap := state.Use(c, p.Runtime.ShellStore)
	storeRef := state.UseRef(c, state.NewStore(procSnapshot{}))
	outRef := state.UseRef(c, state.NewStore(procOutSnapshot{}))
	snap := state.Use(c, storeRef.Current)
	outSnap := state.Use(c, outRef.Current)
	selected, setSelected := state.UseState(c, "")
	stdinVal, setStdinVal := state.UseState(c, "")
	confirmStopAll, setConfirmStopAll := state.UseState(c, false)

	state.UseEffect(c, func() state.Cleanup {
		cli := p.Runtime.Client()
		if cli == nil {
			storeRef.Current.Set(procSnapshot{Rev: 1, Loaded: true})
			return nil
		}
		var mu sync.Mutex
		var rev uint64
		var fp *icebath.ProcessesFollower

		syncList := func(listed bool) {
			mu.Lock()
			curF := fp
			if curF == nil {
				mu.Unlock()
				return
			}
			rev++
			r := rev
			procs := append([]*terminalv1.Process(nil), curF.Processes()...)
			isListed := listed || curF.Listed() || len(procs) > 0
			mu.Unlock()
			storeRef.Current.Set(procSnapshot{
				Rev:    r,
				Loaded: isListed,
				Procs:  procs,
			})
		}

		f := cli.FollowProcesses(p.Runtime.Ctx(), &terminalv1.WatchRequest{}, func(msg *terminalv1.WatchResponse) {
			syncList(msg != nil && msg.GetListed())
		}, icebath.FollowOptions{})
		mu.Lock()
		fp = f
		mu.Unlock()
		syncList(false)
		return func() { f.Stop() }
	}, state.On(p.Runtime, shellSnap.Profile))

	var cur *terminalv1.Process
	runningCount := 0
	for _, pr := range snap.Procs {
		if strings.EqualFold(pr.GetStatus(), "running") {
			runningCount++
		}
		if pr.GetId() == selected {
			cur = pr
		}
	}
	if cur == nil && len(snap.Procs) > 0 {
		cur = snap.Procs[0]
	}

	curID := ""
	if cur != nil {
		curID = cur.GetId()
	}

	// Stream live masked process output for the selected process via Client.FollowProcess.
	state.UseEffect(c, func() state.Cleanup {
		if curID == "" {
			outRef.Current.Set(procOutSnapshot{})
			return nil
		}
		cli := p.Runtime.Client()
		if cli == nil {
			return nil
		}
		outRef.Current.Set(procOutSnapshot{ProcID: curID})
		var mu sync.Mutex
		var rev uint64
		var buf strings.Builder
		const maxBytes = 64 * 1024

		pf := cli.FollowProcess(p.Runtime.Ctx(), &terminalv1.FollowRequest{Id: curID, Offset: 0}, func(piece icebath.ProcessOutput) {
			mu.Lock()
			if piece.Over {
				buf.Reset()
			}
			if piece.Text != "" {
				buf.WriteString(piece.Text)
				if buf.Len() > maxBytes {
					trimmed := buf.String()[buf.Len()-maxBytes:]
					buf.Reset()
					buf.WriteString(trimmed)
				}
			}
			rev++
			next := procOutSnapshot{
				Rev:       rev,
				ProcID:    curID,
				Text:      buf.String(),
				Truncated: piece.Truncated,
				Hidden:    piece.Hidden != nil,
				HasStream: true,
			}
			mu.Unlock()
			outRef.Current.Set(next)
		}, icebath.FollowOptions{})
		return func() { pf.Stop() }
	}, state.On(p.Runtime, curID, shellSnap.Profile))

	if len(snap.Procs) == 0 {
		if !snap.Loaded {
			return kit.LoadingRow(t, "Loading background processes...")
		}
		return kit.EmptyState(t, "No background processes", "Processes launched by the agent appear here with live output and interactive stdin.", nil)
	}

	svcs := p.Runtime.Services()
	var listRows []element.Node
	for _, pr := range snap.Procs {
		proc := pr
		active := proc.GetId() == cur.GetId()
		dot := t.FGSecondary
		if strings.EqualFold(proc.GetStatus(), "running") {
			dot = t.Success
		} else if proc.GetHasExitCode() && proc.GetExitCode() != 0 {
			dot = t.Danger
		}
		meta := fmt.Sprintf("%s · pid %d · %s", proc.GetId(), proc.GetPid(), proc.GetStatus())
		if !strings.EqualFold(proc.GetStatus(), "running") && proc.GetHasExitCode() {
			meta += fmt.Sprintf(" (exit %d)", proc.GetExitCode())
		}
		var right []element.Node
		if active {
			right = append(right, component.Text("Inspecting", style.Style{FG: t.Primary, Attrs: style.Bold, TextWrap: style.WrapNone}))
		} else {
			pid := proc.GetId()
			right = append(right, kit.SecondaryBtn("proc-select-"+pid, "Inspect", style.ToneAuto, func() {
				setSelected(pid)
				setStdinVal("")
			}))
		}
		listRows = append(listRows, kit.DotListRow(t, dot, proc.GetCommand(), meta, proc.GetCwd(), right...))
	}

	var listHeaderRight element.Node
	if runningCount > 1 && svcs != nil && svcs.Processes != nil {
		listHeaderRight = kit.SecondaryBtn("proc-stop-all", fmt.Sprintf("Stop all (%d)", runningCount), style.Danger, func() {
			setConfirmStopAll(true)
		})
	}

	liveOutput := cur.GetOutputTail()
	if outSnap.ProcID == cur.GetId() && outSnap.HasStream && outSnap.Text != "" {
		liveOutput = outSnap.Text
	}
	if strings.TrimSpace(liveOutput) == "" {
		liveOutput = "(no output yet)"
	}

	var detailActions []element.Node
	isRunning := strings.EqualFold(cur.GetStatus(), "running")
	if isRunning && svcs != nil && svcs.Processes != nil {
		procID := cur.GetId()
		if cur.GetInteractive() {
			detailActions = append(detailActions, kit.SecondaryBtn("proc-eof-"+procID, "Send EOF", style.ToneAuto, func() {
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
					defer cancel()
					resp, err := svcs.Processes.Input(bg, &terminalv1.InputRequest{Id: procID, End: true})
					if err != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(err).Message)
						}
						return
					}
					if resp.GetError() != "" {
						if p.OnNotice != nil {
							p.OnNotice(resp.GetError())
						}
						return
					}
					if p.OnNotice != nil {
						p.OnNotice("Sent EOF to " + procID)
					}
				}()
			}))
		}
		detailActions = append(detailActions, kit.SecondaryBtn("proc-kill-"+procID, "Stop", style.Danger, func() {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
				defer cancel()
				resp, err := svcs.Processes.Kill(bg, &terminalv1.KillRequest{Id: procID})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				if resp.GetError() != "" {
					if p.OnNotice != nil {
						p.OnNotice(resp.GetError())
					}
					return
				}
				if p.OnNotice != nil {
					p.OnNotice("Stopped process " + procID)
				}
			}()
		}))
	}

	var detailBody []element.Node
	detailMeta := fmt.Sprintf("pid %d · %s", cur.GetPid(), cur.GetStatus())
	if cur.GetCwd() != "" {
		detailMeta += " · " + cur.GetCwd()
	}
	detailBody = append(detailBody, kit.ListRow(t, cur.GetCommand(), detailMeta, "", detailActions...))
	if outSnap.ProcID == cur.GetId() && outSnap.Truncated {
		detailBody = append(detailBody, component.Text("Older output was truncated by the server.", style.Style{FG: t.FGSecondary}))
	}
	if outSnap.ProcID == cur.GetId() && outSnap.Hidden {
		detailBody = append(detailBody, component.Text("Live stream paused by agent; process continues running.", style.Style{FG: t.FGSecondary}))
	}
	detailBody = append(detailBody, component.ScrollView(component.ScrollViewProps{
		Props: component.Props{
			ID:     "proc-output-scroll",
			Width:  style.Full,
			Height: style.Cells(14),
		},
		FollowEnd: true,
	}, component.Text(liveOutput, style.Style{FG: t.FG, TextWrap: style.WrapWord})))

	if cur.GetInteractive() && isRunning && svcs != nil && svcs.Processes != nil {
		procID := cur.GetId()
		send := func(line string) {
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 8*time.Second)
				defer cancel()
				resp, err := svcs.Processes.Input(bg, &terminalv1.InputRequest{
					Id:    procID,
					Text:  line,
					Enter: true,
				})
				if err != nil {
					if p.OnNotice != nil {
						p.OnNotice(rt.DescribeError(err).Message)
					}
					return
				}
				if resp.GetError() != "" && p.OnNotice != nil {
					p.OnNotice(resp.GetError())
				}
			}()
		}
		detailBody = append(detailBody, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "proc-stdin", FlexGrow: 1, FlexBasis: style.Zero},
						Value: state.Bind(stdinVal, setStdinVal),
					},
					Placeholder: "Send stdin line...",
					OnSubmit: func(v string) {
						send(v)
						setStdinVal("")
					},
				},
			}),
			kit.PrimaryBtn("proc-send", "Send", style.Primary, func() {
				send(stdinVal)
				setStdinVal("")
			}),
		))
	}

	var nodes []element.Node
	if listCard := kit.GroupCard(t, "Background processes", fmt.Sprintf("%d total · %d running", len(snap.Procs), runningCount), listHeaderRight, listRows...); listCard != nil {
		nodes = append(nodes, listCard)
	}
	if detailCard := kit.GroupCard(t, "Live output", cur.GetId(), nil, detailBody...); detailCard != nil {
		nodes = append(nodes, detailCard)
	}
	if confirmStopAll {
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "proc-stop-all-confirm",
			Title:        "Stop all running processes?",
			Message:      fmt.Sprintf("This will stop all %d running background processes in this profile.", runningCount),
			ConfirmLabel: "Stop all",
			CancelLabel:  "Cancel",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmStopAll(false) },
			OnConfirm: func() {
				setConfirmStopAll(false)
				if svcs == nil || svcs.Processes == nil {
					return
				}
				// Collect every distinct SessionId (including "" for non-session processes) from running processes,
				// because StopRequest{SessionId: ""} only kills non-session processes.
				sessionIDs := runningProcessSessionIDs(snap.Procs)
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Second)
					defer cancel()
					var totalKilled int32
					var firstErr error
					for _, sid := range sessionIDs {
						resp, err := svcs.Processes.Stop(bg, &terminalv1.StopRequest{
							SessionId: sid,
							RequestId: rand.Text(),
						})
						if err != nil {
							if firstErr == nil {
								firstErr = err
							}
							continue
						}
						totalKilled += resp.GetKilled()
					}
					if totalKilled == 0 && firstErr != nil {
						if p.OnNotice != nil {
							p.OnNotice(rt.DescribeError(firstErr).Message)
						}
						return
					}
					if p.OnNotice != nil {
						msg := "Stopped " + kit.Plural(int(totalKilled), "process", "processes")
						if firstErr != nil {
							msg += " (" + rt.DescribeError(firstErr).Message + ")"
						}
						p.OnNotice(msg)
					}
				}()
			},
		}))
	}

	return component.Col(component.Props{Width: style.Full, Gap: 1}, nodes...)
})

func runningProcessSessionIDs(procs []*terminalv1.Process) []string {
	seen := map[string]bool{}
	var sessionIDs []string
	for _, pr := range procs {
		if !strings.EqualFold(pr.GetStatus(), "running") {
			continue
		}
		sid := pr.GetSessionId()
		if !seen[sid] {
			seen[sid] = true
			sessionIDs = append(sessionIDs, sid)
		}
	}
	if len(sessionIDs) == 0 {
		return []string{""}
	}
	return sessionIDs
}
