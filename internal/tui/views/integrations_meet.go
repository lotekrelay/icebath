package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"strings"
	"time"

	googlemeetv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1"
	teamspipelinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

func intgCopyNotice(curApp *app.App, text, okMsg string, onNotice func(string)) {
	if onNotice == nil {
		return
	}
	if curApp == nil {
		onNotice("Clipboard unavailable")
		return
	}
	if err := curApp.Clipboard().Write(text); err != nil {
		onNotice("Copied in-app (terminal has no clipboard access)")
		return
	}
	onNotice(okMsg)
}

// transcriptTail is the number of trailing transcript lines loaded by default.
const transcriptTail = 200

type meetTranscriptProps struct {
	Runtime  *rt.Runtime
	CallID   string
	Node     string
	OnNotice func(string)
	OnClose  func()
}

// meetTranscriptDialog shows the transcript of a Meet call and refreshes it while the call is live.
var meetTranscriptDialog = component.New(func(c *state.Ctx, p meetTranscriptProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	resp, setResp := state.UseState[*googlemeetv1.TranscriptResponse](c, nil)
	errText, setErrText := state.UseState(c, "")
	last, setLast := state.UseState(c, transcriptTail)
	seq, setSeq := state.UseState(c, 0)

	tick := time.Duration(0)
	if resp.GetLive() {
		tick = 4 * time.Second
	}
	state.UseInterval(c, tick, func() { setSeq(seq + 1) })

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.Meet == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			got, err := svcs.Meet.Transcript(bg, &googlemeetv1.TranscriptRequest{Id: p.CallID, Node: p.Node, Last: int32(last)})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setResp(got)
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.CallID, p.Node, last, seq))

	var body, acts []element.Node
	sub := ""
	switch {
	case errText != "":
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	case resp == nil:
		body = append(body, kit.LoadingRow(t, "Loading transcript..."))
	default:
		sub = kit.Plural(int(resp.GetTotal()), "line", "lines")
		if resp.GetLive() {
			sub += " · live"
		}
		if len(resp.GetLines()) == 0 {
			body = append(body, component.Text("No transcript lines yet", style.Style{FG: t.FGSecondary}))
		} else {
			lines := make([]element.Node, 0, len(resp.GetLines()))
			for _, ln := range resp.GetLines() {
				lines = append(lines, component.Text(ln, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, lines...))
		}
		if resp.GetPath() != "" {
			body = append(body,
				kit.Hairline(t, 1),
				component.Text("Saved at: "+resp.GetPath(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			)
		}
		if last > 0 && int(resp.GetTotal()) > len(resp.GetLines()) {
			acts = append(acts, kit.SecondaryBtn("meet-tr-all", "Load all", style.ToneAuto, func() { setLast(0) }))
		}
		if len(resp.GetLines()) > 0 {
			acts = append(acts, kit.SecondaryBtn("meet-tr-copy", "Copy", style.ToneAuto, func() {
				intgCopyNotice(curApp, strings.Join(resp.GetLines(), "\n"), "Transcript copied", p.OnNotice)
			}))
		}
	}
	acts = append(acts, kit.PrimaryBtn("meet-tr-done", "Done", style.Primary, p.OnClose))
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "meet-transcript-modal",
		Title:    "Transcript",
		Subtitle: sub,
		MaxWidth: 88,
		OnClose:  p.OnClose,
		Actions:  acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...))
})

type intgTeamsJobProps struct {
	Runtime  *rt.Runtime
	JobID    string
	OnNotice func(string)
	OnClose  func()
}

// intgTeamsJobDialog loads one Teams meeting job via TeamsPipelineService.Job and exposes its summary,
// participants, join link, delivery results, retry status, and Run(force) actions.
var intgTeamsJobDialog = component.New(func(c *state.Ctx, p intgTeamsJobProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	job, setJob := state.UseState[*teamspipelinev1.Job](c, nil)
	errText, setErrText := state.UseState(c, "")
	busy, setBusy := state.UseState(c, false)
	confirmForce, setConfirmForce := state.UseState(c, false)
	seq, setSeq := state.UseState(c, 0)

	state.UseEffect(c, func() state.Cleanup {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.TeamsPipeline == nil {
			setErrText("Disconnected from server")
			return nil
		}
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
		go func() {
			defer cancel()
			resp, err := svcs.TeamsPipeline.Job(bg, &teamspipelinev1.JobRequest{Id: p.JobID})
			if bg.Err() == context.Canceled {
				return
			}
			if err != nil {
				setErrText(rt.DescribeError(err).Message)
				return
			}
			setErrText("")
			setJob(resp.GetJob())
		}()
		return func() { cancel() }
	}, state.On(p.Runtime, p.JobID, seq))

	runJob := func(force bool) {
		svcs := p.Runtime.Services()
		if busy || svcs == nil || svcs.TeamsPipeline == nil {
			return
		}
		setBusy(true)
		go func() {
			defer setBusy(false)
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
			defer cancel()
			resp, err := svcs.TeamsPipeline.Run(bg, &teamspipelinev1.RunRequest{
				Id:        p.JobID,
				Force:     force,
				RequestId: rand.Text(),
			})
			if err != nil {
				if p.OnNotice != nil {
					p.OnNotice(rt.DescribeError(err).Message)
				}
				return
			}
			if resp.GetJob() != nil {
				setJob(resp.GetJob())
			}
			if p.OnNotice != nil && resp.GetSaid() != "" {
				p.OnNotice(resp.GetSaid())
			}
			setSeq(seq + 1)
		}()
	}

	var body []element.Node
	title := "Meeting job"
	sub := p.JobID
	if errText != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(errText, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	} else if job == nil {
		body = append(body, kit.LoadingRow(t, "Loading meeting details..."))
	} else {
		title = cmp.Or(job.GetTitle(), job.GetId(), "Meeting job")
		var subBits []string
		if st := strings.ReplaceAll(job.GetStatus(), "_", " "); st != "" {
			subBits = append(subBits, st)
		}
		if strat := strings.ReplaceAll(job.GetStrategy(), "_", " "); strat != "" {
			subBits = append(subBits, strat)
		}
		if job.GetTries() > 0 {
			subBits = append(subBits, kit.Plural(int(job.GetTries()), "attempt", "attempts"))
		}
		sub = strings.Join(subBits, " · ")

		var facts []element.Node
		addFact := func(label, val string) {
			if strings.TrimSpace(val) != "" {
				facts = append(facts, kit.ListRow(t, label, val, ""))
			}
		}
		if job.GetStart() != nil || job.GetEnd() != nil {
			when := ""
			if job.GetStart() != nil {
				when = job.GetStart().AsTime().Local().Format("Jan 2, 15:04")
			}
			if job.GetEnd() != nil {
				if when != "" {
					when += " – " + job.GetEnd().AsTime().Local().Format("15:04")
				} else {
					when = job.GetEnd().AsTime().Local().Format("Jan 2, 15:04")
				}
			}
			addFact("Scheduled", when)
		}
		if len(job.GetParticipants()) > 0 {
			addFact("Participants", strings.Join(job.GetParticipants(), ", "))
		}
		if job.GetNext() != nil {
			addFact("Next retry", job.GetNext().AsTime().Local().Format("Jan 2, 15:04"))
		}
		if job.GetJoinUrl() != "" {
			joinURL := job.GetJoinUrl()
			facts = append(facts, kit.ListRow(t, "Join link", joinURL, "",
				kit.SecondaryBtn("teams-job-copy-url", "Copy link", style.ToneAuto, func() {
					intgCopyNotice(curApp, joinURL, "Join link copied", p.OnNotice)
				}),
			))
		}
		if len(facts) > 0 {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, facts...))
		}
		if errMsg := strings.TrimSpace(job.GetError()); errMsg != "" {
			body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
				component.Text(errMsg, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
			))
		}
		if deliv := job.GetDelivered(); len(deliv) > 0 {
			if len(body) > 0 {
				body = append(body, kit.Hairline(t, 1))
			}
			var dNodes []element.Node
			dNodes = append(dNodes, component.Text("Delivered", style.Style{FG: t.FGHighlight, Attrs: style.Bold}))
			for _, d := range deliv {
				dNodes = append(dNodes, kit.StatusRow(t.Success, t.FGSecondary, d))
			}
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off}, dNodes...))
		}
		if len(body) > 0 {
			body = append(body, kit.Hairline(t, 1))
		}
		if sum := strings.TrimSpace(job.GetSummary()); sum != "" {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Summary", style.Style{FG: t.FGHighlight, Attrs: style.Bold}),
				component.Text(sum, style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			))
		} else {
			body = append(body, component.Text("No summary generated yet.", style.Style{FG: t.FGSecondary}))
		}
	}

	var acts []element.Node
	acts = append(acts, kit.SecondaryBtn("teams-job-refresh", "Refresh", style.ToneAuto, func() { setSeq(seq + 1) }))
	if job != nil {
		if sum := strings.TrimSpace(job.GetSummary()); sum != "" {
			acts = append(acts, kit.SecondaryBtn("teams-job-copy-sum", "Copy summary", style.ToneAuto, func() {
				intgCopyNotice(curApp, sum, "Summary copied", p.OnNotice)
			}))
		}
		runLbl := "Re-run"
		if busy {
			runLbl = "Running..."
		}
		acts = append(acts,
			kit.SecondaryBtn("teams-job-rerun", runLbl, style.ToneAuto, func() { runJob(false) }),
			kit.SecondaryBtn("teams-job-force", "Force re-deliver", style.Warning, func() { setConfirmForce(true) }),
		)
	}
	acts = append(acts, kit.PrimaryBtn("teams-job-done", "Close", style.Primary, p.OnClose))

	var nested element.Node
	if confirmForce {
		nested = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "teams-job-force-confirm",
			Title:        "Force re-deliver summary?",
			Message:      "Re-runs this job and re-sends the summary even to targets that already received delivery.",
			ConfirmLabel: "Force re-deliver",
			ConfirmTone:  style.Warning,
			OnCancel:     func() { setConfirmForce(false) },
			OnConfirm: func() {
				setConfirmForce(false)
				runJob(true)
			},
		})
	}
	return element.Fragment(
		kit.ModalDialog(t, kit.ModalDialogProps{
			ID:       "teams-job-modal",
			Title:    title,
			Subtitle: sub,
			MaxWidth: 88,
			OnClose:  p.OnClose,
			Actions:  acts,
		}, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, body...)),
		nested,
	)
})
