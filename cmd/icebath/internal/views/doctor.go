package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/proto"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	doctorv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/doctor/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/doctor/v1/doctorv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// doctorView shows the doctor's checks by area, what each check found, and the repairs it offers.
func doctorView() View {
	return View{
		Target: "doctor", Title: "Doctor", About: "Check the installation, repair what the checks find, and dismiss findings you accept",
		Group: GroupSystem, Words: "diagnose diagnostics checkup health repair fix problems findings",
		Render: func(open Open) m.Node { return doctorPage(open) },
	}
}

// The doctor view's tabs: the checks with findings to look at, the checks with dismissed findings, and every check.
const (
	doctorFindings  = "findings"
	doctorDismissed = "dismissed"
	doctorEvery     = "every"
)

// doctorArgs is what an argument to the doctor view asks for, with the same words as /doctor.
type doctorArgs struct {
	// profile is the profile an "@profile" word gives
	profile string
	// only are the areas, checks and check name prefixes to run, and choose is the check to choose
	only   []string
	choose string
	// live adds the live checks, offline leaves out the checks that need the network, every opens the tab with every check, and list
	// lists the checks without running them
	live, offline, every, list bool
	// repair repairs what can be repaired, and finding is a single finding to repair
	repair  bool
	finding string
	// verb is "dismiss" or "restore", and ref is the finding to dismiss or restore
	verb, ref string
}

// doctorAsked reads what an argument to the doctor view asks for: an "@profile" word, the words fix, live, offline, all and list,
// the areas and checks to run, a finding to repair, and dismiss or restore with a finding.
func doctorAsked(argument string) doctorArgs {
	var asked doctorArgs
	words := strings.Fields(argument)
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) == 2 {
		if verb := strings.ToLower(words[0]); verb == "dismiss" || verb == "restore" {
			asked.verb, asked.ref, asked.choose = verb, words[1], doctorCheckOf(words[1])
			return asked
		}
	}
	var refs []string
	for _, word := range words {
		switch lower := strings.ToLower(strings.TrimLeft(word, "-")); {
		case lower == "fix" || lower == "repair":
			asked.repair = true
		case lower == "live":
			asked.live = true
		case lower == "offline":
			asked.offline = true
		case lower == "all":
			asked.every = true
		case lower == "list" || lower == "checks":
			asked.list = true
		case lower == "" || lower == "help":
		case strings.Contains(word, "/"):
			refs = append(refs, word)
		default:
			asked.only = append(asked.only, word)
		}
	}
	if asked.repair && len(refs) == 1 && len(asked.only) == 0 {
		asked.finding = refs[0]
	} else {
		for _, ref := range refs {
			asked.only = append(asked.only, doctorCheckOf(ref))
		}
	}
	switch {
	case len(refs) > 0:
		asked.choose = doctorCheckOf(refs[0])
	case len(asked.only) > 0:
		asked.choose = asked.only[0]
	}
	return asked
}

// doctorCheckOf returns the name of the check that reported a finding: the part of its reference before the slash.
func doctorCheckOf(ref string) string {
	name, _, _ := strings.Cut(ref, "/")
	return name
}

// doctorHeld is what the doctor view knows: the last result of each check, the runs in progress, and how the last run went.
type doctorHeld struct {
	// results are the last result of each check, by check name
	results map[string]*doctorv1.Result
	// planned and areas come from the plans that runs sent, while the full plan is not read yet
	planned []*doctorv1.Check
	areas   []*doctorv1.Area
	// waiting counts the runs in progress that wait for each check, by check name
	waiting map[string]int
	// runs counts the runs in progress
	runs int
	// ran says a run ended at least once
	ran bool
	// problem is why the last run failed
	problem string
}

// doctorPlanned records a plan that a run sent: each check in it waits for its result.
func doctorPlanned(held doctorHeld, plan *doctorv1.ChecksResponse) doctorHeld {
	waiting := maps.Clone(held.waiting)
	if waiting == nil {
		waiting = map[string]int{}
	}
	planned := slices.Clip(held.planned)
	for _, check := range plan.GetChecks() {
		waiting[check.GetName()]++
		if !slices.ContainsFunc(planned, func(known *doctorv1.Check) bool { return known.GetName() == check.GetName() }) {
			planned = append(planned, check)
		}
	}
	areas := slices.Clip(held.areas)
	for _, area := range plan.GetAreas() {
		if !slices.ContainsFunc(areas, func(known *doctorv1.Area) bool { return known.GetId() == area.GetId() }) {
			areas = append(areas, area)
		}
	}
	held.waiting, held.planned, held.areas = waiting, planned, areas
	return held
}

// doctorReported records the result of one check.
func doctorReported(held doctorHeld, result *doctorv1.Result) doctorHeld {
	results := maps.Clone(held.results)
	if results == nil {
		results = map[string]*doctorv1.Result{}
	}
	results[result.GetCheck().GetName()] = result
	held.results = results
	return doctorDone(held, result.GetCheck().GetName())
}

// doctorDone takes one waiting run off the check name.
func doctorDone(held doctorHeld, name string) doctorHeld {
	if held.waiting[name] <= 0 {
		return held
	}
	waiting := maps.Clone(held.waiting)
	waiting[name]--
	if waiting[name] <= 0 {
		delete(waiting, name)
	}
	held.waiting = waiting
	return held
}

// doctorFlip marks the finding ref dismissed or restored in the results that reported it.
func doctorFlip(results map[string]*doctorv1.Result, ref string, dismissed bool) map[string]*doctorv1.Result {
	next := maps.Clone(results)
	for name, result := range results {
		var copied *doctorv1.Result
		for n, finding := range result.GetFindings() {
			if finding.GetRef() != ref {
				continue
			}
			if copied == nil {
				var ok bool
				copied, ok = proto.Clone(next[name]).(*doctorv1.Result)
				if !ok {
					break
				}
				next[name] = copied
			}
			copied.GetFindings()[n].Dismissed = dismissed
		}
	}
	return next
}

// doctorFollow runs the checks request asks for, keeps what they find through setHeld, and passes each message to hear as well. It
// returns the summary at the end of the run.
func doctorFollow(ctx context.Context, conn core.Conn, request *doctorv1.RunRequest, setHeld func(func(doctorHeld) doctorHeld),
	hear func(*doctorv1.RunResponse)) (*doctorv1.Summary, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	setHeld(func(held doctorHeld) doctorHeld {
		held.runs++
		held.problem = ""
		return held
	})
	var planned []string
	reported := map[string]bool{}
	var summary *doctorv1.Summary
	stream, err := doctorv1connect.NewDoctorServiceClient(conn).Run(ctx, request)
	if err == nil {
		for {
			message, failed := stream.Receive()
			if failed != nil {
				if !errors.Is(failed, io.EOF) {
					err = failed
				}
				break
			}
			if ctx.Err() != nil {
				err = ctx.Err()
				break
			}
			switch {
			case message.GetPlan() != nil:
				for _, check := range message.GetPlan().GetChecks() {
					planned = append(planned, check.GetName())
				}
				setHeld(func(held doctorHeld) doctorHeld { return doctorPlanned(held, message.GetPlan()) })
			case message.GetResult() != nil:
				reported[message.GetResult().GetCheck().GetName()] = true
				setHeld(func(held doctorHeld) doctorHeld { return doctorReported(held, message.GetResult()) })
			case message.GetSummary() != nil:
				summary = message.GetSummary()
			}
			if hear != nil {
				hear(message)
			}
		}
		stream.Close()
	}
	setHeld(func(held doctorHeld) doctorHeld {
		for _, name := range planned {
			if !reported[name] {
				held = doctorDone(held, name)
			}
		}
		held.runs = max(0, held.runs-1)
		switch {
		case err == nil:
			held.ran = true
		case ctx.Err() == nil:
			held.problem = core.Said(err)
		}
		return held
	})
	return summary, err
}

// doctorWorst returns the worst status among the findings of result that count, and STATUS_UNSPECIFIED when none counts.
func doctorWorst(result *doctorv1.Result) doctorv1.Status {
	worst := doctorv1.Status_STATUS_UNSPECIFIED
	for _, finding := range result.GetFindings() {
		if !finding.GetDismissed() {
			worst = max(worst, finding.GetStatus())
		}
	}
	return worst
}

// doctorTone returns the tone for a finding status.
func doctorTone(status doctorv1.Status) core.Tone {
	switch status {
	case doctorv1.Status_STATUS_GOOD:
		return core.ToneGood
	case doctorv1.Status_STATUS_WARN:
		return core.ToneWarn
	case doctorv1.Status_STATUS_FAIL:
		return core.ToneError
	}
	return core.ToneInfo
}

// doctorStatus returns the word for a finding status.
func doctorStatus(w *lang.Language, status doctorv1.Status) string {
	switch status {
	case doctorv1.Status_STATUS_GOOD:
		return w.T("passed")
	case doctorv1.Status_STATUS_NOTE:
		return w.T("note")
	case doctorv1.Status_STATUS_WARN:
		return w.T("warning")
	case doctorv1.Status_STATUS_FAIL:
		return w.T("failure")
	}
	return ""
}

// doctorOpen reports whether a finding wants attention: it did not pass and was not dismissed.
func doctorOpen(finding *doctorv1.Finding) bool {
	return !finding.GetDismissed() && finding.GetStatus() > doctorv1.Status_STATUS_GOOD
}

// doctorFixable returns the findings of result that a repair can fix.
func doctorFixable(result *doctorv1.Result) []*doctorv1.Finding {
	var fixable []*doctorv1.Finding
	for _, finding := range result.GetFindings() {
		if doctorOpen(finding) && finding.GetRepairable() && finding.GetRef() != "" {
			fixable = append(fixable, finding)
		}
	}
	return fixable
}

// doctorReach returns the label for what a check reaches.
func doctorReach(w *lang.Language, reach doctorv1.Reach) string {
	switch reach {
	case doctorv1.Reach_REACH_LOCAL:
		return w.T("This computer")
	case doctorv1.Reach_REACH_ONLINE:
		return w.T("The network")
	case doctorv1.Reach_REACH_LIVE:
		return w.T("Live calls that may cost money or time")
	}
	return ""
}

// doctorDismissable returns the findings of result that the user can dismiss, or with restore set the dismissed findings they can
// restore.
func doctorDismissable(result *doctorv1.Result, restore bool) []*doctorv1.Finding {
	var found []*doctorv1.Finding
	for _, finding := range result.GetFindings() {
		switch {
		case finding.GetRef() == "":
		case restore && finding.GetDismissed():
			found = append(found, finding)
		case !restore && doctorOpen(finding):
			found = append(found, finding)
		}
	}
	return found
}

// doctorCounts are the findings that count across every check, by status, with those a repair fixes and those dismissed.
type doctorCounts struct {
	// failures, warnings and notes count the findings with each status
	failures, warnings, notes int
	// fixable counts the findings a repair fixes, and dismissed the findings the user dismissed
	fixable, dismissed int
}

// doctorCount counts the findings of results.
func doctorCount(results map[string]*doctorv1.Result) doctorCounts {
	var counts doctorCounts
	for _, result := range results {
		for _, finding := range result.GetFindings() {
			switch {
			case finding.GetDismissed():
				counts.dismissed++
				continue
			case finding.GetStatus() == doctorv1.Status_STATUS_FAIL:
				counts.failures++
			case finding.GetStatus() == doctorv1.Status_STATUS_WARN:
				counts.warnings++
			case finding.GetStatus() == doctorv1.Status_STATUS_NOTE:
				counts.notes++
			}
			if doctorOpen(finding) && finding.GetRepairable() {
				counts.fixable++
			}
		}
	}
	return counts
}

// doctorNote says in one short line how the checks are doing: how many still run, or the failures and warnings they found and how
// many a repair fixes. Notes count only when nothing worse was found, and the tabs count the rest.
func doctorNote(w *lang.Language, held doctorHeld) string {
	if n := len(held.waiting); n > 0 {
		return w.N(n, "%d check to go", "%d checks to go", n)
	}
	counts := doctorCount(held.results)
	var parts []string
	if counts.failures > 0 {
		parts = append(parts, w.N(counts.failures, "%d failure", "%d failures", counts.failures))
	}
	if counts.warnings > 0 {
		parts = append(parts, w.N(counts.warnings, "%d warning", "%d warnings", counts.warnings))
	}
	if counts.notes > 0 && len(parts) == 0 {
		parts = append(parts, w.N(counts.notes, "%d note", "%d notes", counts.notes))
	}
	if counts.fixable > 0 {
		parts = append(parts, w.T("%d repairable", counts.fixable))
	}
	if len(parts) == 0 && held.ran {
		parts = append(parts, w.T("every check passed"))
	}
	return strings.Join(parts, ", ")
}

// doctorPlan returns every check the view lists in report order, with their areas: the full plan and the checks that only a run
// planned.
func doctorPlan(plan *doctorv1.ChecksResponse, held doctorHeld) ([]*doctorv1.Check, []*doctorv1.Area) {
	checks := slices.Clone(plan.GetChecks())
	for _, check := range held.planned {
		if !slices.ContainsFunc(checks, func(known *doctorv1.Check) bool { return known.GetName() == check.GetName() }) {
			checks = append(checks, check)
		}
	}
	areas := slices.Clone(plan.GetAreas())
	for _, area := range held.areas {
		if !slices.ContainsFunc(areas, func(known *doctorv1.Area) bool { return known.GetId() == area.GetId() }) {
			areas = append(areas, area)
		}
	}
	at := func(id string) int {
		if n := slices.IndexFunc(areas, func(area *doctorv1.Area) bool { return area.GetId() == id }); n >= 0 {
			return n
		}
		return len(areas)
	}
	slices.SortStableFunc(checks, func(a, b *doctorv1.Check) int {
		if by := at(a.GetArea()) - at(b.GetArea()); by != 0 {
			return by
		}
		return int(a.GetOrder() - b.GetOrder())
	})
	return checks, areas
}

// doctorArea returns the title of the area id.
func doctorArea(areas []*doctorv1.Area, id string) string {
	for _, area := range areas {
		if area.GetId() == id {
			return cmp.Or(area.GetTitle(), id)
		}
	}
	return id
}

// doctorText writes what a check found as plain text, for the clipboard.
func doctorText(w *lang.Language, check *doctorv1.Check, result *doctorv1.Result) string {
	lines := []string{check.GetTitle() + " (" + check.GetName() + ")"}
	for _, finding := range result.GetFindings() {
		line := "- " + doctorStatus(w, finding.GetStatus()) + ": " + kit.OneLine(finding.GetText())
		if detail := kit.OneLine(finding.GetDetail()); detail != "" {
			line += " (" + detail + ")"
		}
		if finding.GetDismissed() {
			line += ", " + w.T("dismissed")
		}
		lines = append(lines, line)
		if fix := kit.OneLine(finding.GetFix()); fix != "" {
			lines = append(lines, "  "+w.T("Fix: %s", fix))
		}
		if ref := finding.GetRef(); ref != "" {
			lines = append(lines, "  "+w.T("Finding: %s", ref))
		}
	}
	for _, repair := range result.GetRepairs() {
		if repair.GetError() != "" {
			lines = append(lines, "- "+w.T("Repair failed: %s", kit.OneLine(repair.GetError())))
		} else {
			lines = append(lines, "- "+w.T("Repaired: %s", kit.OneLine(repair.GetSaid())))
		}
	}
	return strings.Join(lines, "\n")
}

// doctorTell tells, line by line, what a repair run sent.
func doctorTell(w *lang.Language, message *doctorv1.RunResponse, tell func(string)) {
	switch {
	case message.GetPlan() != nil:
		n := len(message.GetPlan().GetChecks())
		tell(w.N(n, "Running %d check", "Running %d checks", n))
	case message.GetResult() != nil:
		result := message.GetResult()
		title := kit.OneLine(cmp.Or(result.GetCheck().GetTitle(), result.GetCheck().GetName()))
		for _, repair := range result.GetRepairs() {
			if repair.GetError() != "" {
				tell(w.T("%s: the repair failed. %s", title, kit.OneLine(repair.GetError())))
			} else {
				tell(w.T("%s: %s", title, kit.OneLine(cmp.Or(repair.GetSaid(), w.T("repaired")))))
			}
		}
		for _, finding := range result.GetFindings() {
			if doctorOpen(finding) {
				tell(w.T("%s: %s", title, kit.OneLine(finding.GetText())))
			}
		}
	}
}

// doctorEnded says how a repair run ended.
func doctorEnded(w *lang.Language, summary *doctorv1.Summary) string {
	var parts []string
	if n := int(summary.GetRepaired()); n > 0 {
		parts = append(parts, w.N(n, "%d repair worked", "%d repairs worked", n))
	}
	if n := int(summary.GetUnrepaired()); n > 0 {
		parts = append(parts, w.N(n, "%d repair failed", "%d repairs failed", n))
	}
	if len(parts) == 0 {
		return w.T("No finding needed a repair.")
	}
	return strings.Join(parts, ", ") + "."
}

// doctorPage draws the doctor's checks by area in three tabs, and runs them, repairs what they find, and dismisses and restores
// findings.
var doctorPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	clipboard := m.UseClipboard(c)
	asked := m.UseMemo(c, func() doctorArgs { return doctorAsked(open.Argument) }, m.OnMount)
	first := doctorFindings
	if asked.every || asked.list {
		first = doctorEvery
	}
	tab, setTab := m.UseState(c, first)
	live, setLive := m.UseState(c, asked.live)
	offline, setOffline := m.UseState(c, asked.offline)
	held, setHeld := m.UseUpdater(c, doctorHeld{})
	plan := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*doctorv1.ChecksResponse, error) {
		return doctorv1connect.NewDoctorServiceClient(conn).Checks(ctx, &doctorv1.ChecksRequest{Profile: asked.profile, Live: true})
	}, nil)
	life := m.UseRef[context.Context](c, nil)
	whole := m.UseRef[context.CancelFunc](c, nil)
	fresh := m.UseRef(c, true)

	// begin runs checks in the background. A full run stops the full run before it.
	begin := func(request *doctorv1.RunRequest) {
		base := life.Current
		if base == nil {
			base = app.Context()
		}
		ctx, cancel := context.WithCancel(base)
		if len(request.GetOnly()) == 0 && request.GetFinding() == "" {
			if whole.Current != nil {
				whole.Current()
			}
			whole.Current = cancel
		}
		update := func(fn func(doctorHeld) doctorHeld) {
			if base.Err() != nil {
				return
			}
			setHeld(fn)
		}
		go func() {
			defer cancel()
			conn, err := app.Conn()
			if err == nil {
				_, err = doctorFollow(ctx, conn, request, update, nil)
			}
			if err != nil && ctx.Err() == nil {
				app.Fail(w.T("Doctor"), err)
			}
		}()
	}
	request := func(only []string, liveToo bool) *doctorv1.RunRequest {
		return &doctorv1.RunRequest{Profile: asked.profile, Only: only, Live: liveToo, Offline: offline}
	}
	runAll := func(liveToo bool) { begin(request(nil, liveToo)) }
	repair := func(title string, ask *doctorv1.RunRequest) {
		base := life.Current
		update := func(fn func(doctorHeld) doctorHeld) {
			if base != nil && base.Err() != nil {
				return
			}
			setHeld(fn)
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Task(kit.TaskProps{Title: title, Close: close,
				Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
					summary, err := doctorFollow(ctx, conn, ask, update, func(message *doctorv1.RunResponse) { doctorTell(w, message, tell) })
					if err != nil {
						return "", err
					}
					return doctorEnded(w, summary), nil
				}})
		})
	}
	// confirmRepair says what a repair fixes, since a repair can change the computer, such as by installing a program, and repairs once
	// the user agrees.
	confirmRepair := func(title string, fixes []*doctorv1.Finding, ask *doctorv1.RunRequest) {
		// Each line says what the repair fixes, since the findings in one check often share their fix's words.
		lines := make([]string, 0, len(fixes))
		for _, finding := range fixes {
			if line := kit.OneLine(cmp.Or(finding.GetText(), finding.GetFix())); !slices.Contains(lines, line) {
				lines = append(lines, line)
			}
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.N(len(fixes), "Repair %d finding?", "Repair %d findings?", len(fixes)),
				Detail: strings.Join(lines, "\n"), Action: w.T("Repair"), Close: close,
				About: w.T("The repair runs on the server and can change its computer, such as by installing a program. The check runs again after it."),
				Run: func(context.Context) error {
					repair(title, ask)
					return nil
				}})
		})
	}
	dismiss := func(ref string, restore bool) {
		run.Do(w.T("Doctor"), func(ctx context.Context, conn core.Conn) error {
			_, err := doctorv1connect.NewDoctorServiceClient(conn).Dismiss(ctx, &doctorv1.DismissRequest{Profile: asked.profile, Ref: ref,
				Restore: restore, RequestId: uuid.NewString()})
			if err == nil {
				setHeld(func(held doctorHeld) doctorHeld {
					held.results = doctorFlip(held.results, ref, !restore)
					return held
				})
			}
			return err
		})
	}
	// pick acts on a finding: at once when there is a single one, and on the finding the user picks when there are several.
	pick := func(title string, findings []*doctorv1.Finding, act func(ref string)) {
		if len(findings) == 1 {
			act(findings[0].GetRef())
			return
		}
		options := make([]kit.Option, 0, len(findings))
		for _, finding := range findings {
			options = append(options, kit.Option{Value: finding.GetRef(), Title: kit.OneLine(finding.GetText()),
				About: kit.OneLine(cmp.Or(finding.GetDetail(), finding.GetFix())), Badge: doctorStatus(w, finding.GetStatus())})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: title, Options: options, Close: close,
				Submit: func(_ context.Context, ref string) error {
					act(ref)
					return nil
				}})
		})
	}

	// The checks run when the view opens and again whenever the client reaches another server or profile. The argument acts once.
	m.UseEffect(c, func() m.Cleanup {
		if link.Phase != core.Connected {
			return nil
		}
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		setHeld(func(doctorHeld) doctorHeld { return doctorHeld{} })
		stop := func() {
			cancel()
			whole.Current = nil
		}
		if !fresh.Current {
			runAll(live)
			return stop
		}
		fresh.Current = false
		switch {
		case asked.verb != "":
			ref, restore := asked.ref, asked.verb == "restore"
			run.Do(w.T("Doctor"), func(_ context.Context, conn core.Conn) error {
				_, err := doctorv1connect.NewDoctorServiceClient(conn).Dismiss(ctx, &doctorv1.DismissRequest{Profile: asked.profile, Ref: ref,
					Restore: restore, RequestId: uuid.NewString()})
				return err
			}, func() {
				if ctx.Err() == nil {
					runAll(asked.live)
				}
			})
		case asked.list:
		case asked.repair:
			repair(w.T("Repairing"), &doctorv1.RunRequest{Profile: asked.profile, Only: asked.only, Live: asked.live, Offline: asked.offline,
				Repair: true, Finding: asked.finding})
		default:
			begin(request(asked.only, asked.live))
		}
		return stop
	}, link.Epoch, link.Phase)

	checks, areas := doctorPlan(plan.Value, held)
	var findings, dismissed []*doctorv1.Check
	for _, check := range checks {
		result := held.results[check.GetName()]
		if doctorWorst(result) > doctorv1.Status_STATUS_GOOD {
			findings = append(findings, check)
		}
		if len(doctorDismissable(result, true)) > 0 {
			dismissed = append(dismissed, check)
		}
	}
	counts := doctorCount(held.results)
	liveTitle, networkTitle := w.T("add live"), w.T("skip network")
	if live {
		liveTitle = w.T("skip live")
	}
	if offline {
		networkTitle = w.T("use network")
	}

	actions := []kit.Action{
		{Key: "R", Title: w.T("check all"), Run: func() { runAll(live) }},
		{Key: "l", Title: liveTitle, Run: func() {
			setLive(!live)
			if !live {
				runAll(true)
			}
		}},
		{Key: "w", Title: networkTitle, Run: func() {
			setOffline(!offline)
			begin(&doctorv1.RunRequest{Profile: asked.profile, Live: live, Offline: !offline})
		}},
		{Key: "f", Title: w.T("repair all"), Off: off(counts.fixable == 0, w.T("No finding can be repaired automatically.")), Run: func() {
			var lines []string
			for _, check := range checks {
				for _, finding := range doctorFixable(held.results[check.GetName()]) {
					lines = append(lines, kit.OneLine(check.GetTitle())+": "+kit.OneLine(cmp.Or(finding.GetText(), finding.GetFix())))
				}
			}
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.N(len(lines), "Repair %d finding?", "Repair %d findings?", len(lines)),
					Detail: strings.Join(lines, "\n"), Action: w.T("Repair"), Close: close,
					About: w.T("Each repair runs on the server, can take a few minutes and can change its computer, such as by installing a program. The checks run again after their repairs."),
					Run: func(context.Context) error {
						repair(w.T("Repairing"), &doctorv1.RunRequest{Profile: asked.profile, Live: live, Offline: offline, Repair: true})
						return nil
					}})
			})
		}},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("doctor") }},
	}
	page := kit.PageProps{
		Title: w.T("Doctor"), Note: doctorNote(w, held), Close: open.Close, Actions: actions,
		Busy: held.runs > 0 || run.Busy || plan.Loading && plan.Ready,
		Tabs: []kit.Tab{{ID: doctorFindings, Title: w.T("Findings"), Count: len(findings)}, {ID: doctorDismissed, Title: w.T("Dismissed"),
			Count: len(dismissed)}, {ID: doctorEvery, Title: w.T("All checks"), Count: len(checks)}},
		Tab: tab, OnTab: setTab,
	}

	items, empty := checks, kit.EmptyProps{Loading: !plan.Ready && plan.Problem == "" && len(checks) == 0,
		Problem: cmp.Or(plan.Problem, held.problem), Title: w.T("No checks"), About: w.T("The server has no doctor checks for this profile.")}
	switch tab {
	case doctorFindings:
		items = findings
		again := kit.Action{Title: w.T("Run the live checks too"), Run: func() {
			setLive(true)
			runAll(true)
		}}
		if live {
			again = kit.Action{Title: w.T("Recheck all"), Run: func() { runAll(true) }}
		}
		empty = kit.EmptyProps{Loading: !held.ran && held.runs > 0, Problem: held.problem, Title: w.T("Everything checks out"),
			About: w.T("No check found anything to look at. Live checks make real calls that may cost money or time."), Action: &again}
		if !held.ran && held.runs == 0 {
			empty = kit.EmptyProps{Title: w.T("The checks have not run"), About: w.T("The doctor checks the installation and repairs what it can."),
				Action: &kit.Action{Title: w.T("Run every check"), Run: func() { runAll(live) }}}
		}
	case doctorDismissed:
		items = dismissed
		empty = kit.EmptyProps{Title: w.T("Nothing is dismissed"),
			About: w.T("Dismissed findings are excluded from the counts. You can restore them from this tab.")}
	}

	return m.Box(m.Props{Key: tab, Style: kit.Fill()}, kit.Browse(kit.BrowseProps[*doctorv1.Check]{
		Page: page, ID: "doctor-" + tab, Items: items, Choose: asked.choose, Empty: empty, Wide: true,
		Row: func(check *doctorv1.Check) kit.Row {
			name := check.GetName()
			result, done := held.results[name]
			worst := doctorWorst(result)
			row := kit.Row{Key: name, Title: kit.OneLine(check.GetTitle()), Group: doctorArea(areas, check.GetArea()), Tone: doctorTone(worst),
				Busy: held.waiting[name] > 0, Find: name + " " + check.GetArea()}
			for _, finding := range result.GetFindings() {
				row.Find += " " + finding.GetText() + " " + finding.GetRef()
				if row.Note == "" && finding.GetStatus() == worst && !finding.GetDismissed() {
					row.Note = kit.OneLine(finding.GetText())
				}
			}
			switch {
			case !done && check.GetReach() == doctorv1.Reach_REACH_LIVE:
				row.Note, row.Dim = w.T("live check, not run yet"), true
			case !done:
				row.Note, row.Dim = w.T("not run yet"), true
			}
			switch {
			case len(doctorFixable(result)) > 0:
				row.Badge = w.T("repairable")
			case worst <= doctorv1.Status_STATUS_GOOD && len(doctorDismissable(result, true)) > 0:
				row.Badge = w.T("dismissed")
			case check.GetClient():
				row.Badge = w.T("this client")
			case check.GetReach() == doctorv1.Reach_REACH_LIVE:
				row.Badge = w.T("live")
			}
			return row
		},
		Detail: func(check *doctorv1.Check) m.Node {
			result := held.results[check.GetName()]
			reach := doctorReach(w, check.GetReach())
			runner := w.T("The server")
			if check.GetClient() {
				runner = w.T("This icebath client")
			}
			took := ""
			if result != nil {
				took = kit.Took(time.Duration(result.GetTook()) * time.Millisecond)
			}
			parts := []m.Node{
				kit.Heading(th, kit.OneLine(check.GetTitle()), doctorArea(areas, check.GetArea())),
				kit.Facts([]kit.Fact{
					{Name: w.As("noun", "Check"), Value: check.GetName(), Code: true},
					{Name: w.T("Reaches"), Value: reach},
					{Name: w.T("Runs in"), Value: runner},
					{Name: w.T("Took"), Value: took},
				}),
			}
			if held.waiting[check.GetName()] > 0 {
				parts = append(parts, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Checking")}))
			}
			if result == nil && held.waiting[check.GetName()] == 0 {
				parts = append(parts, kit.Quiet(th, w.T("This check has not run yet.")))
			}
			// A finding has its own buttons only when other findings have actions too, since the view's buttons act on a lone finding.
			acting := 0
			for _, finding := range result.GetFindings() {
				if finding.GetRef() != "" && (finding.GetDismissed() || doctorOpen(finding)) {
					acting++
				}
			}
			var shown []m.Node
			for n, finding := range result.GetFindings() {
				ref := finding.GetRef()
				key := cmp.Or(ref, strconv.Itoa(n))
				ink := th.FG
				if finding.GetDismissed() {
					ink = th.FGSecondary
				}
				state := ""
				if finding.GetDismissed() {
					state = w.T("Dismissed, so it is left out of the counts")
				}
				var acts []kit.Action
				if doctorOpen(finding) && finding.GetRepairable() && ref != "" {
					acts = append(acts, kit.Action{Title: w.T("repair"), Main: true, Run: func() {
						confirmRepair(w.T("Repairing"), []*doctorv1.Finding{finding}, &doctorv1.RunRequest{Profile: asked.profile, Repair: true,
							Finding: ref, Live: live || check.GetReach() == doctorv1.Reach_REACH_LIVE, Offline: offline})
					}})
				}
				switch {
				case ref == "":
				case finding.GetDismissed():
					acts = append(acts, kit.Action{Title: w.T("restore"), Run: func() { dismiss(ref, true) }})
				case doctorOpen(finding):
					acts = append(acts, kit.Action{Title: w.T("dismiss"), Run: func() { dismiss(ref, false) }})
				}
				body := []m.Node{
					m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
						kit.Dot(th, doctorTone(finding.GetStatus())),
						m.Text(kit.Clean(finding.GetText()), m.NewStyle().Flex(1).MinW(0).FGColor(ink).WrapMode(m.WrapWord))),
					m.Col(m.Props{Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2)},
						kit.Facts([]kit.Fact{
							{Name: w.T("Detail"), Value: finding.GetDetail()},
							{Name: w.T("Fix"), Value: finding.GetFix()},
							{Name: w.T("Reference"), Value: ref, Code: true},
							{Name: w.T("State"), Value: state},
						})),
				}
				if len(acts) > 0 && acting > 1 {
					body = append(body, m.Box(m.Props{Style: m.NewStyle().WPct(100).PadTRBL(0, 0, 0, 2)}, kit.Buttons("doctor-finding-"+key, acts...)))
				}
				shown = append(shown, m.Col(m.Props{Key: key, Style: m.NewStyle().WPct(100).GapAll(0)}, body...))
			}
			if len(shown) > 0 {
				parts = append(parts, kit.Part(th, w.T("Found"), m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, shown...)))
			}
			var worked, failed []string
			for _, repaired := range result.GetRepairs() {
				if repaired.GetError() != "" {
					failed = append(failed, repaired.GetError())
				} else {
					worked = append(worked, cmp.Or(repaired.GetSaid(), w.T("Repaired %s", repaired.GetRef())))
				}
			}
			parts = append(parts, kit.Part(th, w.T("Repairs"), kit.Items(th, core.ToneGood, worked...), kit.Items(th, core.ToneError, failed...)))
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...)
		},
		Actions: func(check *doctorv1.Check) []kit.Action {
			name := check.GetName()
			result := held.results[name]
			liveToo := live || check.GetReach() == doctorv1.Reach_REACH_LIVE
			fixable := doctorFixable(result)
			restore := tab == doctorDismissed || len(doctorDismissable(result, false)) == 0
			toggle := doctorDismissable(result, restore)
			again := kit.Action{Key: "t", Title: w.T("recheck"), Off: off(held.waiting[name] > 0, w.T("This check is running.")),
				Run: func() { begin(request([]string{name}, liveToo)) }}
			// Enter repairs a check a repair can fix, and runs any other check again, which t does too.
			acts := []kit.Action{again}
			if len(fixable) > 0 {
				acts = []kit.Action{{Key: "enter", Title: w.T("repair"), Main: true, Run: func() {
					ask := &doctorv1.RunRequest{Profile: asked.profile, Live: liveToo, Offline: offline, Repair: true, Only: []string{name}}
					if len(fixable) == 1 {
						ask.Only, ask.Finding = nil, fixable[0].GetRef()
					}
					confirmRepair(w.T("Repairing %s", kit.OneLine(check.GetTitle())), fixable, ask)
				}}, again}
			} else {
				acts[0].Key, acts[0].Also, acts[0].Main = "enter", []string{"t"}, true
			}
			acts = append(acts, kit.Action{Key: "T", Title: w.T("check area"), Run: func() { begin(request([]string{check.GetArea()}, live)) }})
			title, verb := w.T("dismiss"), w.T("Dismiss which finding?")
			if restore {
				title, verb = w.T("restore"), w.T("Restore which finding?")
			}
			acts = append(acts, kit.Action{Key: "space", Title: title, Off: off(len(toggle) == 0, w.T("This check has no finding to dismiss or restore.")),
				Run: func() { pick(verb, toggle, func(ref string) { dismiss(ref, restore) }) }})
			acts = append(acts, kit.Action{Key: "c", Title: w.T("copy"), Quiet: result == nil, Off: off(result == nil, w.T("This check has not run yet.")),
				Run: func() {
					clipboard.Copy(doctorText(w, check, result))
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Doctor"), Text: w.T("Copied check findings to clipboard."), Key: "doctor-copy"})
				}})
			return acts
		},
	}))
})
