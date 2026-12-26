package views

import (
	"context"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	approvalsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
)

// yoloView is the dialog that turns approval prompts off or on, for the session the window shows and for the sessions the window
// starts.
func yoloView() View {
	return View{
		Target: "yolo", Title: "Approvals off", About: "Let the agent run risky commands without asking, or make it ask again",
		Group: GroupSafety, Words: "skip approvals unattended trust dangerous ask prompts", Dialog: true,
		Render: func(open Open) m.Node { return yoloDialog(open) },
	}
}

// yoloDialog says in plain words what turning approvals off means, shows whether the shown session and the sessions the window starts
// ask before risky commands, and turns each one off or on only when the user presses its button.
var yoloDialog = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	mountCtx := viewMountContext(c)
	shown := m.UseStoreSelect(c, app.Shown, approvalsSelect)
	starts := m.UseStore(c, app.Yolo)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*approvalsv1.ListResponse, error) {
		return approvalsv1connect.NewApprovalsServiceClient(conn).List(ctx, &approvalsv1.ListRequest{Session: shown.id})
	}, nil, shown.id, shown.yolo, shown.mode)

	skipped := shown.yolo
	if listed.Ready && !listed.Loading {
		skipped = listed.Value.GetSkipped()
	}
	skip := func(on bool) {
		if busy || shown.id == "" {
			return
		}
		ctx := mountCtx()
		id := shown.id
		setBusy(true)
		setProblem("")
		go func() {
			conn, err := app.Conn()
			var answer *approvalsv1.SkipResponse
			if err == nil {
				answer, err = approvalsv1connect.NewApprovalsServiceClient(conn).Skip(ctx, &approvalsv1.SkipRequest{Session: id, On: on})
			}
			if ctx.Err() != nil {
				return
			}
			setBusy(false)
			if err != nil {
				setProblem(app.Say(err))
				return
			}
			tone := core.ToneGood
			if on {
				tone = core.ToneWarn
			}
			app.Notify(core.Note{Tone: tone, Title: w.T("Approvals"), Text: answer.GetNote(), Key: "yolo"})
			listed.Reload()
		}()
	}
	start := func(on bool) {
		if err := app.SetYolo(on); err != nil {
			setProblem(app.Say(err))
			return
		}
		setProblem("")
		said, tone := w.T("New sessions started from this window ask before risky commands again."), core.ToneGood
		if on {
			said, tone = w.T("New sessions started from this window begin with approvals off."), core.ToneWarn
		}
		app.Notify(core.Note{Tone: tone, Title: w.T("Approvals"), Text: said, Key: "yolo-window"})
	}

	line := func(key, title, state string, risky bool, button m.Node) m.Node {
		ink := th.FGSecondary
		if risky {
			ink = th.Warning
		}
		return m.Row(m.Props{Key: key, Style: m.NewStyle().WPct(100).GapAll(2).Align(m.AlignCenter)},
			m.Col(m.Props{Style: m.NewStyle().Flex(1).MinW(0)},
				m.Text(title, kit.Line().Bold().FGColor(th.FG)),
				m.Text(state, m.NewStyle().FGColor(ink).WrapMode(m.WrapWord)),
			),
			button,
		)
	}
	turn := func(id string, skipping bool, run func(bool)) m.Node {
		if skipping {
			return m.Button(m.ButtonProps{ID: id, Label: w.T("Turn approvals on"), Variant: m.ButtonSolid, Role: m.RolePrimary, Compact: true,
				Loading: busy, OnClick: func() { run(false) }})
		}
		return m.Button(m.ButtonProps{ID: id, Label: w.T("Turn approvals off"), Variant: m.ButtonFlat, Role: m.RoleDanger, Compact: true,
			Loading: busy, OnClick: func() { run(true) }})
	}

	rows := []m.Node{
		m.Text(w.T("With approvals off, the agent runs risky commands without asking you first. It can change and delete files, install "+
			"programs, and reach the network automatically. Commands your rules always refuse stay refused, and you can turn approvals on again "+
			"here at any time."), m.NewStyle().FGColor(th.FGHighlight).WrapMode(m.WrapWord)),
	}
	switch {
	case shown.id == "":
		rows = append(rows, line("session", w.T("This session"),
			w.T("There is no session yet. The session your next message starts follows the setting below."), false, nil))
	case skipped:
		rows = append(rows, line("session", w.T("This session"), w.T("Approvals are off. The agent runs risky commands without asking."),
			true, turn("yolo-session", true, skip)))
	default:
		rows = append(rows, line("session", w.T("This session"), w.T("The agent asks you before risky commands."), false,
			turn("yolo-session", false, skip)))
	}
	if starts {
		rows = append(rows, line("window", w.T("Sessions this window starts"),
			w.T("Approvals are off from their first message."), true, turn("yolo-window", true, start)))
	} else {
		rows = append(rows, line("window", w.T("Sessions this window starts"), w.T("They ask you before risky commands."), false,
			turn("yolo-window", false, start)))
	}
	listedNow := listed.Value
	var notes []string
	switch {
	case listedNow.GetLaunched():
		notes = append(notes, w.T("icebath was started with ICEBATH_YOLO_MODE set, so no session asks before risky commands."))
	case listedNow.GetEffectiveMode() == "off" && !skipped:
		notes = append(notes, w.T("The active approval mode is off, so this session will not ask either way. Change the mode under Approvals."))
	}
	if pinned := listedNow.GetPinnedMode(); pinned != "" {
		notes = append(notes, w.T("Your administrator pins the approval mode to %s, and a session cannot ask less than that.",
			approvalsTitle(listedNow, nil, pinned)))
	}
	if winning := listedNow.GetWinning(); winning != "" {
		notes = append(notes, winning)
	}
	if len(notes) > 0 {
		rows = append(rows, kit.Items(th, core.ToneWarn, notes...))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	if listed.Problem != "" && !listed.Ready {
		rows = append(rows, m.Text(listed.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: w.T("Approvals off"), Width: kit.DialogWidth(win.W, 76), Role: m.RoleWarning, OnClose: open.Close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "yolo-mode", Label: w.T("Approval mode"), Variant: m.ButtonFlat, Compact: true, OnClick: func() {
				open.Close()
				nav.Open("approvals", "mode")
			}}),
			m.Button(m.ButtonProps{ID: "yolo-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, AutoFocus: true,
				OnClick: open.Close}),
		),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})
