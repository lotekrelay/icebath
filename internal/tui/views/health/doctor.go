package health

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	doctorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1/doctorv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// doctorStart is the doctor's parsed argument, which uses the same words as the /doctor command.
type doctorStart struct {
	profile string
	tab     string
	every   bool   // Shows good and dismissed findings too
	verb    string // "fix", "dismiss" or "restore". The view asks for confirmation when it opens.
	ref     string // The verb's finding. For fix, empty means every finding.
	ask     doctorAsk
}

// doctorAsk selects the checks for a run.
type doctorAsk struct {
	only    string // Areas and checks to run, one per line. Empty means all of them.
	live    bool   // Makes real requests too
	offline bool   // Skips checks that need the network
	on      bool   // Runs the checks. If it is false, the doctor waits until the user starts a run.
	round   int    // Counts the runs, so that the same checks can run again
}

// names returns the selected areas and checks. An empty result means all of them.
func (a doctorAsk) names() []string {
	return strings.FieldsFunc(a.only, func(r rune) bool { return r == '\n' })
}

// parseDoctor parses the doctor's argument: [@profile] [fix|live|offline|all|list] [area|check...], or fix, dismiss or restore with
// a finding.
func parseDoctor(arg string) doctorStart {
	profile, rest := splitProfile(arg)
	start := doctorStart{profile: profile, tab: "findings", ask: doctorAsk{on: true}}
	var only []string
	for _, word := range strings.Fields(rest) {
		switch lower := strings.ToLower(strings.TrimLeft(word, "-")); {
		case lower == "fix" || lower == "repair":
			start.verb = "fix"
		case lower == "dismiss" || lower == "restore":
			start.verb, start.every = lower, true
		case lower == "live":
			start.ask.live = true
		case lower == "offline":
			start.ask.offline = true
		case lower == "all":
			start.every = true
		case lower == "list" || lower == "checks":
			start.tab, start.ask.on = "checks", false
		case strings.Contains(word, "/"):
			start.ref = word
			name, _, _ := strings.Cut(word, "/")
			only = append(only, name)
		default:
			only = append(only, word)
		}
	}
	start.ask.only = strings.Join(only, "\n")
	return start
}

// doctorView is the doctor view. It owns the run, which continues while the user looks at another tab.
var doctorView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	client := doctorv1connect.NewDoctorServiceClient(env.Conn())
	start := state.UseMemo(c, func() doctorStart { return parseDoctor(arg) }, state.On(arg))
	d := state.UseMemo(c, func() *doctor {
		return &doctor{env: env, client: client, profile: start.profile, board: newBoard()}
	}, state.OnMount)
	ask, setAsk := state.UseState(c, start.ask)
	every, setEvery := state.UseState(c, start.every)
	tab, setTab := state.UseState(c, start.tab)
	now := state.Use(c, d.board.store)

	run := kit.UseStream(c, func(ctx context.Context, _ func(bool)) error {
		if !ask.on {
			return nil
		}
		return d.check(ctx, ask)
	}, ask)
	again := func(next doctorAsk) {
		next.on = true
		next.round++
		setAsk(next)
	}
	once(c, func() {
		switch start.verb {
		case "fix":
			env.Run(d.repairAction(start.ref, start.ask))
		case "dismiss", "restore":
			if start.ref != "" {
				env.Run(d.dismissAction(start.ref, start.verb == "restore", true))
			}
		}
	})

	live, online, all := kit.T("Include live checks"), kit.T("Skip the network"), kit.T("Show all findings")
	liveAction := kit.Action{Label: live, Key: "l",
		Confirm: kit.T("Live checks make real requests, such as a short reply from each model, which can cost money. Run them?"),
		Do: func() {
			next := ask
			next.live, next.offline = true, false
			again(next)
		}}
	if ask.live {
		liveAction = kit.Action{Label: kit.T("Skip live checks"), Key: "l", Do: func() {
			next := ask
			next.live = false
			again(next)
		}}
	}
	if ask.offline {
		online = kit.T("Include the network")
	}
	if every {
		all = kit.T("Show problems only")
	}
	runs := kit.Action{Label: kit.T("Check again"), Key: "r", Primary: true, Do: func() { again(ask) }}
	switch {
	case now.running:
		runs = kit.Action{Label: kit.T("Stop"), Key: "r", Tone: style.Danger, Do: func() {
			next := ask
			next.on = false
			setAsk(next)
		}}
	case !now.ran:
		runs.Label = kit.T("Run the checks")
	}
	repair := d.repairAction("", ask)
	repair.Disabled = now.running || now.counts().repairable == 0
	actions := []kit.Action{
		runs, repair,
		{Label: kit.T("Choose areas"), Key: "o", Do: func() { d.chooseAreas(ask, again) }},
		liveAction,
		{Label: online, Key: "n", Do: func() {
			next := ask
			next.offline = !ask.offline
			next.live = next.live && !next.offline
			again(next)
		}},
		{Label: all, Key: "a", Do: func() { setEvery(!every) }},
		{Label: kit.T("Check all areas"), Key: "x", Hidden: ask.only == "", Do: func() {
			next := ask
			next.only = ""
			again(next)
		}},
	}
	alone := func(name string) {
		next := ask
		next.only = name
		again(next)
		setTab("findings")
	}

	var failed element.Node
	if run.Err != nil {
		failed = kit.Banner(style.Danger, kit.Said(run.Err))
	}
	fixes := now.fixes()
	return kit.Body(kit.BodyProps{},
		toolbar(actions),
		aboutProfile(start.profile),
		failed,
		standing(standingProps{now: now, ask: ask}),
		tabs(state.Bind(tab, setTab),
			kit.Tab{ID: "findings", Label: kit.T("Findings"), Content: findingsTab(findingsProps{
				doctor: d, now: now, every: every, ask: ask, selected: start.ref, alone: alone,
			})},
			kit.Tab{ID: "fixes", Label: kit.T("What to do"), Badge: countBadge(len(fixes)), Content: fixesTab(fixes, now)},
			kit.Tab{ID: "checks", Label: kit.T("Checks"), Content: checksTab(checksProps{doctor: d, ask: ask, alone: alone})},
		),
	)
})

// countBadge returns the count to show next to a tab's name. It is empty when n is zero.
func countBadge(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// doctor makes the view's server calls and keeps the results.
type doctor struct {
	env     *kit.Env
	client  doctorv1connect.DoctorServiceClient
	profile string
	board   *board
}

// check runs the checks and puts each result on the board when it arrives.
func (d *doctor) check(ctx context.Context, ask doctorAsk) error {
	run := d.board.begin()
	defer d.board.end(run)
	stream, err := d.client.Run(ctx, &doctorv1.RunRequest{
		Profile: d.profile, Only: ask.names(), Live: ask.live, Offline: ask.offline,
	})
	if err != nil {
		return err
	}
	err = kit.Each(stream, func(r *doctorv1.RunResponse) {
		switch {
		case r.GetPlan() != nil:
			d.board.plan(run, r.GetPlan())
		case r.GetResult() != nil:
			d.board.result(run, r.GetResult())
		case r.GetSummary() != nil:
			d.board.summary(run, r.GetSummary())
		}
	})
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// repairAction returns the action that repairs a finding. If ref is empty, it repairs every repairable finding in a run.
func (d *doctor) repairAction(ref string, ask doctorAsk) kit.Action {
	a := kit.Action{
		Label: kit.T("Repair"), Key: "p", Tone: style.Warning,
		Confirm: kit.T("Repair the finding %s? The repair changes the installation, and the check runs again afterwards.", ref),
		Do:      func() { d.repair(ref, ask) },
	}
	if ref == "" {
		a.Label, a.Key = kit.T("Repair everything"), "P"
		a.Confirm = kit.T("Run the checks again and repair every finding that can be repaired? The repairs change the installation.")
	}
	return a
}

// repair runs the checks and their repairs as a task, which keeps running when the view closes.
func (d *doctor) repair(ref string, ask doctorAsk) {
	title := kit.T("Repair everything")
	request := &doctorv1.RunRequest{Profile: d.profile, Repair: true}
	if ref == "" {
		request.Only, request.Live, request.Offline = ask.names(), ask.live, ask.offline
	} else {
		title, request.Finding = kit.T("Repair %s", ref), ref
	}
	d.env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
		stream, err := d.client.Run(ctx, request)
		if err != nil {
			return err
		}
		planned, done := 0, 0
		return kit.Each(stream, func(r *doctorv1.RunResponse) {
			switch {
			case r.GetPlan() != nil:
				planned = len(r.GetPlan().GetChecks())
				log.Quiet(kit.N(planned, "Running %d check.", "Running %d checks.", planned))
				log.Progress(kit.T("Checking"), 0, float64(planned))
			case r.GetResult() != nil:
				done++
				log.Progress(r.GetResult().GetCheck().GetTitle(), float64(done), float64(planned))
				d.board.merge(r.GetResult())
				sayResult(log, r.GetResult(), ref != "")
			case r.GetSummary() != nil:
				saySummary(log, r.GetSummary(), ref)
			}
		})
	}})
}

// sayResult writes a check's repairs to a task's log, followed by the check's findings after them. A check without repairs is
// written only with all.
func sayResult(log *kit.Log, r *doctorv1.Result, all bool) {
	title := r.GetCheck().GetTitle()
	for _, repair := range r.GetRepairs() {
		if repair.GetError() != "" {
			log.Say(style.Danger, kit.T("%s: the repair failed. %s", title, repair.GetError()))
		} else {
			log.Say(style.Success, kit.T("%s: repaired. %s", title, repair.GetSaid()))
		}
	}
	if len(r.GetRepairs()) == 0 && !all {
		return
	}
	for _, f := range r.GetFindings() {
		if f.GetDismissed() {
			continue
		}
		sign, _, tone := statusSign(f.GetStatus())
		log.Say(tone, sign+" "+title+": "+f.GetText())
	}
}

// saySummary writes a repair run's summary to a task's log.
func saySummary(log *kit.Log, s *doctorv1.Summary, ref string) {
	if s.GetRepaired()+s.GetUnrepaired() == 0 {
		if ref != "" {
			log.Line(kit.T("%s does not need a repair right now.", ref))
		} else {
			log.Line(kit.T("Nothing needed a repair."))
		}
		return
	}
	if n := s.GetRepaired(); n > 0 {
		log.Say(style.Success, kit.N(n, "%d finding was repaired.", "%d findings were repaired.", n))
	}
	if n := s.GetUnrepaired(); n > 0 {
		log.Say(style.Danger, kit.N(n, "%d repair failed.", "%d repairs failed.", n))
	}
	if n := s.GetWarnings() + s.GetFailures(); n > 0 {
		log.Say(style.Warning, kit.N(n, "%d problem remains.", "%d problems remain.", n))
	}
}

// dismissAction returns the action that dismisses a finding, or counts it again with restore. With ask, the action asks for
// confirmation first, which the view does when its argument requested the change.
func (d *doctor) dismissAction(ref string, restore, ask bool) kit.Action {
	a := kit.Action{Label: kit.T("Dismiss"), Key: "d", Run: func(ctx context.Context) error {
		_, err := d.client.Dismiss(ctx, &doctorv1.DismissRequest{
			Profile: d.profile, Ref: ref, Restore: restore, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		d.board.dismiss(ref, !restore)
		if restore {
			d.env.Notify(style.Success, kit.T("Finding counted again"), ref)
		} else {
			d.env.Notify(style.Success, kit.T("Finding dismissed"), kit.T("Press a to show all findings if you want to count it again."))
		}
		return nil
	}}
	if restore {
		a.Label = kit.T("Count again")
	}
	if ask {
		a.Confirm = kit.T("Dismiss the finding %s? Dismissed findings are not counted.", ref)
		if restore {
			a.Confirm = kit.T("Count the finding %s again?", ref)
		}
	}
	return a
}

// chooseAreas asks the user which areas and checks to run.
func (d *doctor) chooseAreas(ask doctorAsk, run func(doctorAsk)) {
	d.env.Dialog(kit.Dialog{Title: kit.T("What to check"), Width: 72, Body: func(shut func()) element.Node {
		return areaPick(areaPickProps{doctor: d, ask: ask, shut: shut, run: run})
	}})
}

type areaPickProps struct {
	doctor *doctor
	ask    doctorAsk
	shut   func()
	run    func(doctorAsk)
}

// areaPick lets the user pick several areas to check.
var areaPick = component.New(func(c *state.Ctx, props areaPickProps) element.Node {
	picked, setPicked := state.UseState(c, props.ask.names())
	plan := kit.UseQuery(c, func(ctx context.Context) (*doctorv1.ChecksResponse, error) {
		return props.doctor.client.Checks(ctx, &doctorv1.ChecksRequest{Profile: props.doctor.profile, Live: true})
	})
	run := func() {
		props.shut()
		next := props.ask
		next.only = strings.Join(picked, "\n")
		props.run(next)
	}
	return kit.Load(plan, func(r *doctorv1.ChecksResponse) element.Node {
		count := map[string]int{}
		for _, check := range r.GetChecks() {
			count[check.GetArea()]++
		}
		options := make([]component.Choice[string], 0, len(r.GetAreas())+len(picked))
		for _, area := range r.GetAreas() {
			options = append(options, component.Choice[string]{Value: area.GetId(), Item: component.Item{
				ID: area.GetId(), Label: area.GetTitle(), Badge: kit.Number(count[area.GetId()]),
			}})
		}
		// The list also has the selected single checks, so that the user can remove them here.
		for _, name := range props.ask.names() {
			if !slices.ContainsFunc(options, func(o component.Choice[string]) bool { return o.Value == name }) {
				options = append(options, component.Choice[string]{Value: name, Item: component.Item{ID: name, Label: name}})
			}
		}
		return component.Col(component.Props{Gap: 1},
			kit.Quiet(kit.T("If you do not choose any, all areas are checked. To run a single check, use the Checks tab.")),
			component.MultiSelect(component.MultiSelectProps[string]{
				Field: component.Field[[]string]{
					Props: component.Props{Label: kit.T("Areas"), AutoFocus: true, Style: style.Style{MaxHeight: 16}},
					Value: state.Bind(picked, setPicked),
				},
				Choices:  component.Choices[string]{Options: options},
				OnSubmit: func([]string) { run() },
			}),
			component.Row(component.Props{Gap: 1, JustifyContent: style.End}, kit.Buttons(
				kit.Action{Label: kit.T("Cancel"), Do: props.shut},
				kit.Action{Label: kit.T("Check these"), Primary: true, Do: run},
			)),
		)
	})
})

type standingProps struct {
	now sheet
	ask doctorAsk
}

// standing shows the run's progress and finding counts in two lines.
var standing = component.New(func(_ *state.Ctx, props standingProps) element.Node {
	now, n := props.now, props.now.counts()
	what := []string{kit.T("All areas.")}
	if names := props.ask.names(); len(names) > 0 {
		for i, name := range names {
			names[i] = now.areaTitle(name)
		}
		what[0] = kit.T("Only %s.", strings.Join(names, ", "))
	}
	if props.ask.live {
		what = append(what, kit.T("Live checks are included."))
	}
	if props.ask.offline {
		what = append(what, kit.T("The network is skipped."))
	}
	var progress element.Node
	switch {
	case now.running:
		done, planned := len(now.results), len(now.checks)
		bar := component.ProgressProps{
			Props:         component.Props{Label: kit.T("Checking"), Style: style.Style{Width: 24}},
			Indeterminate: planned == 0,
		}
		if planned > 0 {
			bar.Value, bar.Max = float64(min(done, planned)), float64(planned)
		}
		var share element.Node
		if planned > 0 {
			share = kit.Quiet(kit.T("%d of %d", done, planned))
		}
		progress = component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, component.Progress(bar), share)
	case now.ran:
		said := kit.N(len(now.results), "%d check.", "%d checks.", len(now.results))
		if now.took > 0 {
			said = kit.N(len(now.results), "%[1]d check in %[2]s.", "%[1]d checks in %[2]s.", len(now.results), took(now.took))
		}
		progress = component.Box(component.Props{FlexShrink: style.Off}, kit.Quiet(said))
	}
	badges := []element.Node{
		tally(n.failures, "%d failure", "%d failures", style.Danger),
		tally(n.warnings, "%d warning", "%d warnings", style.Warning),
		tally(n.notes, "%d note", "%d notes", style.Primary),
		tally(n.good, "%d fine", "%d fine", style.Success),
		tally(n.repairable, "%d can be repaired", "%d can be repaired", style.Secondary),
		tally(n.dismissed, "%d dismissed", "%d dismissed", style.Neutral),
	}
	return component.Col(component.Props{FlexShrink: style.Off},
		component.Row(component.Props{Gap: 1, FlexWrap: style.On}, badges...),
		component.Row(component.Props{Gap: 2}, progress, kit.Quiet(strings.Join(what, " "))),
	)
})

// took formats a duration. From one second up, it rounds to a tenth of a second. It returns an empty string when d is not positive.
func took(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d >= time.Second {
		d = d.Round(100 * time.Millisecond)
	}
	return kit.Span(d)
}

// tally returns a count as a colored badge, or nil when the count is zero.
func tally(n int, one, other string, tone style.Tone) element.Node {
	if n == 0 {
		return nil
	}
	return kit.Badge(kit.N(n, one, other, n), tone)
}

// statusSign returns a finding status's sign, meaning and tone.
func statusSign(s doctorv1.Status) (sign, meaning string, tone style.Tone) {
	switch s {
	case doctorv1.Status_STATUS_GOOD:
		return "✓", kit.T("Fine"), style.Success
	case doctorv1.Status_STATUS_NOTE:
		return "·", kit.T("Note"), style.Primary
	case doctorv1.Status_STATUS_WARN:
		return "!", kit.T("Warning"), style.Warning
	case doctorv1.Status_STATUS_FAIL:
		return "✗", kit.T("Failure"), style.Danger
	}
	return "?", kit.T("Unknown"), style.Neutral
}

// reachWord describes how far a check reaches.
func reachWord(r doctorv1.Reach) string {
	switch r {
	case doctorv1.Reach_REACH_LOCAL:
		return kit.T("This computer")
	case doctorv1.Reach_REACH_ONLINE:
		return kit.T("Network")
	case doctorv1.Reach_REACH_LIVE:
		return kit.T("Live request")
	}
	return "-"
}

type findingsProps struct {
	doctor   *doctor
	now      sheet
	every    bool
	ask      doctorAsk
	selected string
	alone    func(name string)
}

// findingsTab lists the findings and shows the selected finding in full beside the list.
var findingsTab = component.New(func(c *state.Ctx, props findingsProps) element.Node {
	selected, setSelected := state.UseState(c, props.selected)
	rows := props.now.rows(props.every)
	at := max(slices.IndexFunc(rows, func(r findingRow) bool { return r.key == selected }), 0)
	if len(rows) == 0 {
		switch {
		case props.now.running:
			return kit.Loading(kit.T("Checking"))
		case !props.now.ran:
			return kit.Empty(kit.T("No checks have run yet. Press r to run the checks, or choose a single check on the Checks tab."))
		case len(props.now.results) == 0:
			return kit.Empty(kit.T("No checks match your selection."))
		}
		return kit.Empty(kit.T("No problems were found. Press a to show all findings."))
	}
	d := props.doctor
	selection := selected
	if rows[at].key != selected {
		selection = rows[at].key
	}
	table := kit.Table(kit.TableProps[findingRow]{
		Label: kit.T("Findings"), Items: rows, Filter: true,
		Key:      func(r findingRow) string { return r.key },
		Selected: state.Bind(selection, setSelected),
		Columns: []kit.Column[findingRow]{
			{Title: " ", Width: 3, Text: func(r findingRow) string { sign, _, _ := statusSign(r.finding.GetStatus()); return sign }, Tone: findingTone},
			{Title: kit.T("Check"), Width: 24, Text: func(r findingRow) string { return r.check.GetTitle() }},
			{Title: kit.T("Finding"), Width: style.Fr(1), Text: func(r findingRow) string { return r.finding.GetText() }, Tone: findingTone},
		},
		OnOpen: func(r findingRow) {
			d.env.Push(r.check.GetTitle(), findingPage(findingPageProps{doctor: d, key: r.key, ask: props.ask}))
		},
		Actions: func(r findingRow) []kit.Action {
			return append(d.findingActions(r, props.ask), kit.Action{
				Label: kit.T("Run only this check"), Key: "w", Do: func() { props.alone(r.check.GetName()) },
			})
		},
	})
	return kit.Split("doctor-findings", 0.6, lead(table), kit.Panel(rows[at].check.GetTitle(), scroll(findingDetail(rows[at]))))
})

// findingTone returns a finding's tone, which is neutral for a dismissed finding.
func findingTone(r findingRow) style.Tone {
	if r.finding.GetDismissed() {
		return style.Neutral
	}
	_, _, tone := statusSign(r.finding.GetStatus())
	return tone
}

// findingActions returns the available actions for a finding.
func (d *doctor) findingActions(r findingRow, ask doctorAsk) []kit.Action {
	ref := r.finding.GetRef()
	repair := d.repairAction(ref, ask)
	repair.Hidden = !r.finding.GetRepairable()
	dismiss := d.dismissAction(ref, r.finding.GetDismissed(), false)
	dismiss.Hidden = ref == "" || r.finding.GetStatus() == doctorv1.Status_STATUS_GOOD && !r.finding.GetDismissed()
	return []kit.Action{repair, dismiss, {
		Label: kit.T("Copy"), Key: "c", Do: func() { d.env.Copy(findingText(r)) },
	}}
}

// findingText returns a finding as plain text.
func findingText(r findingRow) string {
	_, meaning, _ := statusSign(r.finding.GetStatus())
	lines := []string{meaning + ": " + r.check.GetTitle() + ": " + r.finding.GetText()}
	for _, more := range []string{r.finding.GetDetail(), r.finding.GetFix(), r.finding.GetRef()} {
		if more != "" {
			lines = append(lines, more)
		}
	}
	return strings.Join(lines, "\n")
}

// findingDetail shows everything about a finding.
func findingDetail(r findingRow) element.Node {
	_, meaning, tone := statusSign(r.finding.GetStatus())
	var dismissed, fix, repairs element.Node
	if r.finding.GetDismissed() {
		dismissed = kit.Badge(kit.T("Dismissed"), style.Neutral)
	}
	if r.finding.GetFix() != "" {
		fix = kit.Section(kit.T("What to do"), component.Text(r.finding.GetFix()))
	}
	if len(r.repairs) > 0 {
		said := make([]element.Node, len(r.repairs))
		for i, repair := range r.repairs {
			if repair.GetError() != "" {
				said[i] = kit.Toned("✗ "+repair.GetError(), style.Danger)
			} else {
				said[i] = kit.Toned("✓ "+repair.GetSaid(), style.Success)
			}
		}
		repairs = kit.Section(kit.T("Repairs made"), said...)
	}
	repairable := ""
	if r.finding.GetRepairable() {
		repairable = kit.T("icebath can repair this")
	}
	client := ""
	if r.check.GetClient() {
		client = kit.T("This client")
	}
	return component.Selectable(component.SelectableProps{}, component.Col(component.Props{Gap: 1},
		component.Row(component.Props{Gap: 1, FlexWrap: style.On}, kit.Badge(meaning, tone), dismissed),
		kit.Strong(r.finding.GetText()),
		textOrNil(r.finding.GetDetail()),
		fix, repairs,
		kit.Facts(
			kit.Fact{Label: kit.T("Repair"), Value: repairable},
			kit.Fact{Label: kit.T("Area"), Value: r.area},
			kit.Fact{Label: kit.T("Check"), Value: r.check.GetName()},
			kit.Fact{Label: kit.T("Finding"), Value: r.finding.GetRef()},
			kit.Fact{Label: kit.T("Reaches"), Value: reachWord(r.check.GetReach())},
			kit.Fact{Label: kit.T("Ran in"), Value: client},
			kit.Fact{Label: kit.T("Took"), Value: took(r.took)},
		),
	))
}

// textOrNil returns text as a node, or nil when the text is empty.
func textOrNil(said string) element.Node {
	if said == "" {
		return nil
	}
	return component.Text(said)
}

type findingPageProps struct {
	doctor *doctor
	key    string
	ask    doctorAsk
}

// findingPage shows a finding on its own page and updates it after repairs and later runs.
var findingPage = component.New(func(c *state.Ctx, props findingPageProps) element.Node {
	now := state.Use(c, props.doctor.board.store)
	rows := now.rows(true)
	at := slices.IndexFunc(rows, func(r findingRow) bool { return r.key == props.key })
	if at < 0 {
		if now.running {
			return kit.Loading(kit.T("Checking"))
		}
		return kit.Empty(kit.T("The check no longer reports this finding."))
	}
	return kit.Body(kit.BodyProps{Actions: props.doctor.findingActions(rows[at], props.ask)}, scroll(findingDetail(rows[at])))
})

// fixesTab lists the suggested fixes for the problems.
func fixesTab(fixes []string, now sheet) element.Node {
	if len(fixes) == 0 {
		if now.running {
			return kit.Loading(kit.T("Checking"))
		}
		return kit.Empty(kit.T("There is nothing to do."))
	}
	rows := make([]element.Node, len(fixes))
	for i, fix := range fixes {
		rows[i] = component.Row(component.Props{Gap: 1},
			fixed(3, kit.Quiet(kit.Number(i+1)+".")),
			component.Text(fix, style.Style{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero}))
	}
	return scroll(component.Selectable(component.SelectableProps{}, component.Col(component.Props{}, rows...)))
}

type checksProps struct {
	doctor *doctor
	ask    doctorAsk
	alone  func(name string)
}

// checksTab lists a run's checks without running them.
var checksTab = component.New(func(c *state.Ctx, props checksProps) element.Node {
	ask := props.ask
	plan := kit.UseQuery(c, func(ctx context.Context) (*doctorv1.ChecksResponse, error) {
		return props.doctor.client.Checks(ctx, &doctorv1.ChecksRequest{
			Profile: props.doctor.profile, Only: ask.names(), Live: ask.live, Offline: ask.offline,
		})
	}, ask.only, ask.live, ask.offline)
	return kit.Load(plan, func(r *doctorv1.ChecksResponse) element.Node {
		areas := map[string]string{}
		for _, area := range r.GetAreas() {
			areas[area.GetId()] = area.GetTitle()
		}
		return lead(kit.Table(kit.TableProps[*doctorv1.Check]{
			Label: kit.T("Checks"), Items: r.GetChecks(), Filter: true, Empty: kit.T("No checks match your selection."),
			Key: (*doctorv1.Check).GetName, Selected: first(r.GetChecks(), (*doctorv1.Check).GetName),
			Columns: []kit.Column[*doctorv1.Check]{
				{Title: kit.T("Area"), Width: 18, Quiet: true, Text: func(k *doctorv1.Check) string { return kit.Or(areas[k.GetArea()], k.GetArea()) }},
				{Title: kit.T("Check"), Width: style.Fr(1), Text: func(k *doctorv1.Check) string { return k.GetTitle() }},
				{Title: kit.T("Name"), Width: style.Fr(1), Quiet: true, Text: func(k *doctorv1.Check) string { return k.GetName() }},
				{Title: kit.T("Reaches"), Width: 14, Text: func(k *doctorv1.Check) string {
					if k.GetClient() {
						return kit.T("This client")
					}
					return reachWord(k.GetReach())
				}},
			},
			OnOpen: func(k *doctorv1.Check) { props.alone(k.GetName()) },
			Actions: func(k *doctorv1.Check) []kit.Action {
				return []kit.Action{
					{Label: kit.T("Run only this check"), Key: "w", Do: func() { props.alone(k.GetName()) }},
					{Label: kit.T("Run only its area"), Key: "e", Do: func() { props.alone(k.GetArea()) }},
				}
			},
		}))
	})
})
