package views

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	packagesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// runsTab lists the profile's runs newest first, with the chosen run's steps, the logs its failed steps left, and a way to send it again.
func (s programsScope) runsTab() m.Node {
	w, th := s.w, s.th
	history := s.history
	return kit.Browse(kit.BrowseProps[*packagesv1.Run]{
		Page:  s.frame(),
		ID:    "program-runs",
		Items: history.Value.GetRuns(),
		Wide:  true,
		Empty: kit.EmptyProps{Loading: !history.Ready && history.Problem == "", Problem: history.Problem, Title: w.T("No runs yet"),
			About:  w.T("Each install, removal, check, update, pin and clean in this profile is kept here with its steps."),
			Action: &kit.Action{Title: w.T("check every program"), Run: func() { s.checkAsk(nil) }}},
		Row: func(one *packagesv1.Run) kit.Row {
			return programsRunRow(w, one)
		},
		Detail: func(one *packagesv1.Run) m.Node {
			return programsRunDetail(w, th, one)
		},
		Actions: func(one *packagesv1.Run) []kit.Action {
			return s.runActions(one)
		},
	})
}

// programsRunKey tells one run from the profile's other runs: its start, its kind and what it was asked for.
func programsRunKey(one *packagesv1.Run) string {
	return strconv.FormatInt(one.GetStarted().GetSeconds(), 10) + "." + strconv.Itoa(int(one.GetStarted().GetNanos())) + "." +
		strconv.Itoa(int(one.GetKind())) + "." + strings.Join(one.GetNames(), ",")
}

// programsRunTitle returns a run's title: what it did and to which programs.
func programsRunTitle(w *lang.Language, one *packagesv1.Run) string {
	names := w.List(one.GetNames()...)
	every := len(one.GetNames()) == 0
	switch one.GetKind() {
	case packagesv1.Kind_KIND_INSTALL:
		if every {
			return w.T("Install the required programs and defaults")
		}
		return w.T("Install %s", names)
	case packagesv1.Kind_KIND_REMOVE:
		return w.T("Remove %s", names)
	case packagesv1.Kind_KIND_CHECK:
		if every {
			return w.T("Check every program")
		}
		return w.T("Check %s", names)
	case packagesv1.Kind_KIND_UPDATE:
		if every {
			return w.T("Update every program")
		}
		return w.T("Update %s", names)
	case packagesv1.Kind_KIND_PIN:
		return w.T("Pin %s", names)
	case packagesv1.Kind_KIND_CLEAN:
		return w.T("Clean the program store")
	}
	return w.T("Run for %s", cmp.Or(names, w.T("every program")))
}

// programsRunRow says how one run reads in the list: what it did, when, and how it ended.
func programsRunRow(w *lang.Language, one *packagesv1.Run) kit.Row {
	started := programsAt(one.GetStarted())
	row := kit.Row{Key: programsRunKey(one), Title: programsRunTitle(w, one), Note: kit.Since(w, started), Group: kit.Day(w, started),
		Find: strings.Join(one.GetNames(), " ")}
	switch {
	case one.GetRunning():
		row.Busy, row.Badge = true, w.T("running")
	case one.GetFinished() == nil:
		row.Tone, row.Badge = core.ToneWarn, w.T("cut short")
	case !one.GetOk():
		row.Tone, row.Badge = core.ToneError, w.T("failed")
	case len(one.GetWarnings()) > 0 || one.GetRefusal() != "":
		row.Tone, row.Badge = core.ToneWarn, w.T("warnings")
	default:
		row.Tone = core.ToneGood
	}
	return row
}

// programsRunDetail says how a run went: when it ran, how it ended, each step in order, and its warnings and refusal.
func programsRunDetail(w *lang.Language, th m.Theme, one *packagesv1.Run) m.Node {
	started, finished := programsAt(one.GetStarted()), programsAt(one.GetFinished())
	outcome, tone := w.T("Succeeded"), core.ToneGood
	switch {
	case one.GetRunning():
		outcome, tone = w.T("Still running"), core.ToneInfo
	case finished.IsZero():
		outcome, tone = w.T("Cut short when its server process stopped. Its steps say how far it got."), core.ToneWarn
	case !one.GetOk():
		outcome, tone = w.T("Failed"), core.ToneError
	}
	took := ""
	if !finished.IsZero() && !started.IsZero() {
		took = kit.Took(finished.Sub(started))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, programsRunTitle(w, one), programsWhen(w, started)),
		kit.Facts([]kit.Fact{
			{Name: w.T("Outcome"), Value: outcome, Tone: tone},
			{Name: w.T("Started"), Value: programsWhen(w, started)},
			{Name: w.T("Finished"), Value: programsWhen(w, finished)},
			{Name: w.T("Took"), Value: took},
			{Name: w.T("Programs"), Value: cmp.Or(w.List(one.GetNames()...), w.T("Every program"))},
			{Name: w.T("Refused"), Value: one.GetRefusal(), Tone: core.ToneError},
		}),
		kit.Part(th, w.T("Steps"), programsSteps(w, th, one.GetSteps())),
		kit.Part(th, w.T("Warnings"), kit.Items(th, core.ToneWarn, one.GetWarnings()...)),
	)
}

// programsSteps draws a run's steps in order, each with a mark that says whether it worked, and nothing when there are no steps.
func programsSteps(w *lang.Language, th m.Theme, steps []*packagesv1.Step) m.Node {
	if len(steps) == 0 {
		return nil
	}
	rows := make([]m.Node, 0, len(steps))
	for n, step := range steps {
		tone := core.ToneGood
		if !step.GetOk() {
			tone = core.ToneError
		}
		detail := kit.OneLine(step.GetDetail())
		if step.GetLog() != "" {
			detail = strings.TrimSpace(detail + " " + w.T("(log kept)"))
		}
		rows = append(rows, m.Row(m.Props{Key: strconv.Itoa(n), Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Dot(th, tone),
			m.Text(kit.OneLine(step.GetName()), kit.Line().FGColor(th.FG).Shrink(1).MinW(6)),
			m.Text(detail, m.NewStyle().Flex(1).MinW(0).FGColor(th.FGSecondary).WrapMode(m.WrapWord)),
		))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)
}

// runActions returns what the user can do with a run: read the logs its failed steps left, and send it again once it ended.
func (s programsScope) runActions(one *packagesv1.Run) []kit.Action {
	w := s.w
	var acts []kit.Action
	if again := s.again(one); again != nil {
		acts = append(acts, kit.Action{Key: "enter", Title: w.T("run again"), Main: true, Run: again})
	}
	var logs []*packagesv1.Step
	for _, step := range one.GetSteps() {
		if !step.GetOk() && step.GetLog() != "" {
			logs = append(logs, step)
		}
	}
	switch len(logs) {
	case 0:
	case 1:
		step := logs[0]
		acts = append(acts, kit.Action{Key: "o", Title: w.T("open log"), Run: func() { s.readLog(w.T("Log for %s", step.GetName()), step.GetLog()) }})
	default:
		acts = append(acts, kit.Action{Key: "o", Title: w.T("open a log"), Run: func() { s.pickLog(logs) }})
	}
	return acts
}

// again returns what sends a run again with its original request, nil while it runs and for a pin, since the record does not keep the
// pinned version.
func (s programsScope) again(one *packagesv1.Run) func() {
	if one.GetRunning() {
		return nil
	}
	w, names := s.w, one.GetNames()
	switch one.GetKind() {
	case packagesv1.Kind_KIND_INSTALL:
		if len(names) == 0 {
			return s.installAll
		}
		return func() {
			s.confirm(w.T("Install %s?", w.List(names...)), w.T("Downloads and installs what is missing, and keeps what is already installed at its pin."),
				w.T("Install"), false, func() { s.install(names, nil, "", false) })
		}
	case packagesv1.Kind_KIND_CHECK:
		return func() { s.checkAsk(names) }
	case packagesv1.Kind_KIND_UPDATE:
		if len(names) == 0 {
			return s.updateAll
		}
		return func() {
			s.confirm(w.T("Update %s?", w.List(names...)), w.T("Pins the newest version for every profile on this host and installs it."),
				w.T("Update"), false, func() { s.update(names) })
		}
	case packagesv1.Kind_KIND_REMOVE:
		return func() {
			s.confirm(w.T("Remove %s?", w.List(names...)),
				w.T("This profile stops using them, and their files are deleted when no other profile uses them."), w.T("Remove"), true,
				func() { s.remove(names) })
		}
	case packagesv1.Kind_KIND_CLEAN:
		return s.clean
	}
	return nil
}

// pickLog asks which failed step's log to read, and shows it.
func (s programsScope) pickLog(steps []*packagesv1.Step) {
	w := s.w
	options := make([]kit.Option, 0, len(steps))
	titles := map[string]string{}
	for _, step := range steps {
		options = append(options, kit.Option{Value: step.GetLog(), Title: kit.OneLine(step.GetName()), About: kit.OneLine(step.GetDetail())})
		titles[step.GetLog()] = step.GetName()
	}
	s.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Which log?"), Options: options, Close: close,
			Submit: func(_ context.Context, path string) error {
				s.readLog(w.T("Log for %s", titles[path]), path)
				return nil
			}})
	})
}
