package running

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1/runnerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/jobs"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// follow is a hook that follows the background services of this server and of the others that share its settings folder.
func follow(c *state.Ctx) link.Data[[]*runnerv1.Service] {
	return link.Live(c, func(ctx context.Context, w *icebath.Client, emit func([]*runnerv1.Service), opts icebath.FollowOptions) error {
		return w.FollowBackgroundServices(ctx, &runnerv1.ServicesRequest{}, func(all *runnerv1.ServicesResponse) { emit(all.GetServices()) }, opts).Wait()
	})
}

// entry is a row of the services: a service, or one of the processes it runs, which is controlled by itself.
type entry struct {
	service *runnerv1.Service
	unit    *runnerv1.Unit
	pid     int32 // The icebath instance that a control goes to, 0 for the one that answers.
}

// The groups of the list, in order.
const (
	needsYou = "Needs attention"
	onTheWay = "On the way"
	works    = "Working"
	halted   = "Stopped"
)

var groups = []string{needsYou, onTheWay, works, halted}

// entriesOf lists the services and their units, problems first.
func entriesOf(all []*runnerv1.Service) []entry {
	mine := map[string]bool{}
	for _, s := range all {
		for _, u := range s.GetUnits() {
			if !s.GetElsewhere() {
				mine[s.GetName()+"\n"+u.GetProfile()+"\n"+u.GetName()] = true
			}
		}
	}
	var rows []entry
	for _, s := range all {
		pid := int32(0)
		if s.GetElsewhere() {
			pid = s.GetPid()
		}
		rows = append(rows, entry{service: s, pid: pid})
		for _, u := range s.GetUnits() {
			at := pid
			if mine[s.GetName()+"\n"+u.GetProfile()+"\n"+u.GetName()] {
				if s.GetElsewhere() {
					continue // This instance lists the unit too, and controls it.
				}
				at = 0
			}
			rows = append(rows, entry{service: s, unit: u, pid: at})
		}
	}
	slices.SortStableFunc(rows, func(a, b entry) int {
		return slices.Index(groups, a.group()) - slices.Index(groups, b.group())
	})
	return rows
}

func (e entry) key() string {
	return strings.Join([]string{strconv.Itoa(int(e.pid)), e.service.GetName(), e.unit.GetProfile(), e.unit.GetName()}, "/")
}

func (e entry) name() string {
	switch {
	case e.unit == nil:
		return e.service.GetTitle()
	case e.unit.GetTitle() == e.service.GetTitle():
		return e.unit.GetTitle() + " process"
	}
	return e.unit.GetTitle()
}

func (e entry) verbs() []string {
	if e.unit != nil {
		return e.unit.GetVerbs()
	}
	return e.service.GetVerbs()
}

func (e entry) unwell() string {
	if e.unit != nil {
		return e.unit.GetUnwell()
	}
	return e.service.GetUnwell()
}

// moving reports whether a service is on its way to a state by itself: it stops, starts, or has not said yet whether it is ready.
func (e entry) moving() bool {
	if e.unit != nil {
		return e.unit.GetState() == "starting" || e.unit.GetState() == "waiting"
	}
	s := e.service
	switch {
	case s.GetHealth() == "failed":
		return false
	case s.GetStopping():
		return true
	case !s.GetWanted() || s.GetGone() != "":
		return false
	case !s.GetUp():
		return s.GetNext() == nil
	}
	return !s.GetReady() && s.GetUnready() == ""
}

func (e entry) group() string {
	switch {
	case e.moving():
		return onTheWay
	case e.unit != nil && (e.unit.GetState() == "failed" || e.unit.GetUnwell() != ""):
		return needsYou
	case e.unit != nil && e.unit.GetState() == "stopped":
		return halted
	case e.unit != nil:
		return works
	}
	switch e.service.GetHealth() {
	case "failed", "unwell":
		return needsYou
	case "stopped":
		return halted
	}
	return works
}

func (e entry) state() ui.State {
	switch e.group() {
	case onTheWay:
		return ui.Working
	case halted:
		return ui.Off
	case works:
		return ui.Good
	}
	if e.service.GetHealth() == "failed" && e.unit == nil || e.unit.GetState() == "failed" {
		return ui.Failed
	}
	return ui.Attention
}

// status says how a service is doing, in the server's words where they do not count time. The server says "Up for 3 seconds" once, and
// the row counts on.
func (e entry) status(words *lang.Language) string {
	if e.unit != nil {
		return cmp.Or(e.unit.GetSaid(), e.unit.GetState())
	}
	s := e.service
	for_ := span(words, time.Since(s.GetSince().AsTime()))
	switch {
	case s.GetStopping() && s.GetLate():
		return "Stopping for " + for_ + ", past its limit"
	case s.GetUp() && !s.GetStopping() && s.GetReady():
		return "Up for " + for_
	case s.GetUp() && !s.GetStopping():
		return "Up for " + for_ + ", not ready"
	case s.GetNext() != nil && s.GetWanted() && s.GetGone() == "" && !s.GetUp():
		return "Starts again in " + span(words, time.Until(s.GetNext().AsTime()))
	}
	return s.GetSaid()
}

func (e entry) row(words *lang.Language) ui.Row {
	about := cmp.Or(e.unwell(), e.service.GetAbout())
	if e.unit != nil && e.unwell() == "" {
		about = "Runs for " + e.service.GetTitle()
	}
	if e.unit.GetProfile() != "" {
		about += ", profile " + e.unit.GetProfile()
	}
	if e.service.GetElsewhere() {
		about = fmt.Sprintf("In process %d. ", e.service.GetPid()) + about
	}
	status := e.status(words)
	if e.unit == nil && e.group() == works {
		status = "up" // How long is among its facts.
	}
	return ui.Row{State: e.state(), Name: e.name(), About: about, Status: status}
}

// order is what a control sends, with what its question says.
type order struct {
	name, unit, profile, verb string
	pid                       int32
	title, about              string
}

func (e entry) order(verb string) order {
	return order{e.service.GetName(), e.unit.GetName(), e.unit.GetProfile(), verb, e.pid, e.name(), e.service.GetAbout()}
}

// verbs are what the server's verbs are called here, with their keys. A verb that is not among them shows as the server names it.
var verbs = map[string][2]string{"up": {"Start", "s"}, "down": {"Stop", "x"}, "restart": {"Restart", "r"}, "once": {"Run once", "o"}}

// services is the part with the server's background services.
var services = component.View(func(c *state.Ctx) element.Node {
	words := link.Words(c)
	all := follow(c)
	begun, begin := state.UseState(c, map[string]jobs.Ref{})
	control := link.Do(c, link.Act[order]{Name: "Change a service",
		Ask: func(o order) *link.Question {
			if o.verb != "down" {
				return nil
			}
			q := link.Question{Title: "Stop " + o.title + "?", Text: o.about + ".\nIt stops in every icebath on this computer that uses this settings folder, and stays stopped until you start it again.",
				Yes: "Stop it", Danger: true}
			if o.unit != "" {
				q.Text = "This process of " + o.name + " stops, and what uses it goes without."
				if o.profile != "" {
					q.Text = "This process of " + o.name + " stops for the profile " + o.profile + ", and what uses it goes without."
				}
			}
			return &q
		},
		Call: func(ctx context.Context, conn link.Conn, o order) (link.Outcome, error) {
			done, err := runnerv1connect.NewRunnerServiceClient(conn).Control(ctx, &runnerv1.ControlRequest{Name: o.name, Verb: o.verb, Pid: o.pid,
				Unit: o.unit, Profile: o.profile, RequestId: rand.Text()})
			if err != nil {
				return link.Outcome{}, err
			}
			notes := strings.Join(done.GetNotes(), "\n")
			if done.GetRefusal() != "" {
				return link.Outcome{Tone: link.Broke, Said: done.GetRefusal(), Detail: strings.TrimSpace(done.GetDone() + "\n" + notes), Next: done.GetHint()}, nil
			}
			if done.GetJob() != nil {
				// The job shows where it was started and says how it goes.
				key := entry{service: &runnerv1.Service{Name: o.name}, unit: &runnerv1.Unit{Name: o.unit, Profile: o.profile}, pid: o.pid}.key()
				begin(map[string]jobs.Ref{key: jobs.Of(done.GetJob())})
				return link.Outcome{Detail: notes}, nil
			}
			return link.Outcome{Said: done.GetDone(), Detail: notes}, nil
		}})

	list, _ := all.Value()
	youngest := time.Duration(-1)
	for _, s := range list {
		if age := time.Since(s.GetSince().AsTime()); youngest < 0 || age < youngest {
			youngest = age
		}
		if s.GetNext() != nil {
			youngest = 0
		}
	}
	useClock(c, youngest)
	return ui.Show(all, func(all []*runnerv1.Service) element.Node {
		rows := entriesOf(all)
		return ui.Page(tally(words, rows), ui.Browse(ui.Browser[entry]{Label: "Services", Items: rows, Key: entry.key, Group: entry.group,
			Row:  func(e entry) ui.Row { return e.row(words) },
			Text: func(e entry) string { return e.service.GetName() + " " + e.unit.GetName() + " " + e.service.GetTitle() },
			Commands: func(e entry) []ui.Command {
				var some []ui.Command
				for _, verb := range e.verbs() {
					known, ok := verbs[verb]
					if !ok {
						known = [2]string{verb, ""}
					}
					if known[1] == "x" && begun[e.key()] != (jobs.Ref{}) {
						known[1] = "" // The key stops the job that shows here.
					}
					some = append(some, ui.Do(known[0], known[1], control, e.order(verb)))
				}
				return some
			},
			Detail: func(e entry) element.Node {
				return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, jobs.Card(begun[e.key()]), ui.Sheet(e.facts(words)...))
			}}))
	})
})

// tally counts the services by how they are doing.
func tally(words *lang.Language, rows []entry) []element.Node {
	n := map[string]int{}
	for _, e := range rows {
		n[e.group()]++
	}
	var bar []element.Node
	add := func(group string, at ui.State, one, other string) {
		if n[group] > 0 {
			bar = append(bar, ui.Status(at, words.N(n[group], one, other, n[group])))
		}
	}
	add(needsYou, ui.Attention, "1 needs attention", "%d need attention")
	add(onTheWay, ui.Working, "1 is on its way", "%d are on their way")
	add(works, ui.Good, "1 works", "%d work")
	add(halted, ui.Off, "1 is stopped", "%d are stopped")
	return bar
}

// facts are everything the server says about a service or a unit.
func (e entry) facts(words *lang.Language) []ui.Fact {
	var all []ui.Fact
	add := func(f ui.Fact) {
		if f.Value != "" {
			all = append(all, f)
		}
	}
	when := func(at time.Time) string { return words.When(at.Local()) }
	add(ui.Fact{Label: "Problem", Value: e.unwell(), State: e.state()})
	if u := e.unit; u != nil {
		add(ui.Fact{Label: "State", Value: e.status(words)})
		if u.GetSince() != nil {
			add(ui.Fact{Label: "Since", Value: when(u.GetSince().AsTime())})
		}
		add(ui.Fact{Label: "Part of", Value: e.service.GetTitle(), Notes: []string{e.service.GetAbout()}})
		add(ui.Fact{Label: "Profile", Value: cmp.Or(u.GetProfile(), "Every profile")})
		if u.GetPid() != 0 {
			add(ui.Fact{Label: "Process", Value: strconv.Itoa(int(u.GetPid()))})
		}
		return all
	}
	s := e.service
	add(ui.Fact{Label: "What it does", Value: s.GetAbout()})
	add(ui.Fact{Label: "State", Value: e.status(words), Notes: []string{"Since " + when(s.GetSince().AsTime())}})
	if s.GetOnce() {
		add(ui.Fact{Label: "Runs", Value: "Once", Notes: []string{"It does not start again after it ends."}})
	}
	if s.GetHeld() {
		add(ui.Fact{Label: "Stays stopped", Value: "Until you start it", Notes: []string{"In every icebath on this computer that uses this settings folder."}})
	}
	if s.GetDeaths() > 0 {
		f := ui.Fact{Label: "Crashes", Value: fmt.Sprintf("%d in %d starts", s.GetDeaths(), s.GetStarts()), State: ui.Attention}
		if s.GetFailing() > 0 {
			f.Notes = []string{words.N(int(s.GetFailing()), "The last run ended within ten seconds.", "The last %d runs ended within ten seconds each.", s.GetFailing())}
		}
		add(f)
	}
	if end := s.GetLast(); end != nil {
		add(ui.Fact{Label: "Last end", Value: cmp.Or(end.GetCause(), end.GetKind()), Notes: []string{when(end.GetAt().AsTime()) + ", after it ran for " + span(words, end.GetRan().AsDuration())}})
	}
	if s.GetNext() != nil {
		add(ui.Fact{Label: "Next start", Value: when(s.GetNext().AsTime())})
	}
	add(ui.Fact{Label: "Profiles", Value: strings.Join(s.GetProfiles(), ", ")})
	where := "This icebath"
	switch {
	case s.GetElsewhere() && s.GetServer():
		where = "Another icebath server"
	case s.GetElsewhere():
		where = "Another program with icebath in it"
	}
	add(ui.Fact{Label: "Runs in", Value: where + ", process " + strconv.Itoa(int(s.GetPid()))})
	if s.GetLimit() != nil {
		add(ui.Fact{Label: "Time to stop", Value: "At most " + words.Span(s.GetLimit().AsDuration())})
	}
	for _, u := range s.GetUnits() {
		row := entry{service: s, unit: u}
		f := ui.Fact{Label: row.name(), Value: row.status(words), State: row.state()}
		if u.GetUnwell() != "" {
			f.Notes = []string{u.GetUnwell()}
		}
		add(f)
	}
	return all
}
