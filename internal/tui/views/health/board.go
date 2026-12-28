package health

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"time"

	"google.golang.org/protobuf/proto"

	doctorv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/doctor/v1"
	"github.com/lotekrelay/matrix/state"
)

// board keeps the doctor's findings: a run's results as they arrive, updated by later repairs and dismissals.
type board struct {
	store *state.Store[sheet]
}

// sheet is a board's content. It is never changed in place.
type sheet struct {
	run     int // Counts the runs. Results from a replaced run are ignored.
	running bool
	ran     bool // Whether a run was started
	areas   []*doctorv1.Area
	checks  []*doctorv1.Check           // The plan, in report order
	results map[string]*doctorv1.Result // Keyed by check name
	started time.Time
	took    time.Duration
}

// newBoard returns an empty board.
func newBoard() *board {
	return &board{store: state.NewStore(sheet{})}
}

// begin clears the board for a new run and returns the run's number.
func (b *board) begin() int {
	return b.store.Update(func(s sheet) sheet {
		return sheet{run: s.run + 1, running: true, ran: true, results: map[string]*doctorv1.Result{}, started: time.Now(), areas: s.areas}
	}).run
}

// change applies a run's change to the sheet, unless another run has started since.
func (b *board) change(run int, fn func(sheet) sheet) {
	b.store.Update(func(s sheet) sheet {
		if s.run != run {
			return s
		}
		return fn(s)
	})
}

// plan puts a run's planned checks on the board.
func (b *board) plan(run int, plan *doctorv1.ChecksResponse) {
	b.change(run, func(s sheet) sheet {
		s.areas, s.checks = plan.GetAreas(), plan.GetChecks()
		return s
	})
}

// result adds a check's result to a run.
func (b *board) result(run int, r *doctorv1.Result) {
	b.change(run, func(s sheet) sheet { return s.with(r) })
}

// summary ends a run and records its duration from the server's summary.
func (b *board) summary(run int, sum *doctorv1.Summary) {
	b.change(run, func(s sheet) sheet {
		s.running, s.took = false, time.Duration(sum.GetTook())*time.Millisecond
		return s
	})
}

// end ends a run that was stopped or failed before its summary arrived.
func (b *board) end(run int) {
	b.change(run, func(s sheet) sheet {
		if s.running {
			s.running, s.took = false, time.Since(s.started)
		}
		return s
	})
}

// merge replaces a check's earlier result with its result after a repair.
func (b *board) merge(r *doctorv1.Result) {
	b.store.Update(func(s sheet) sheet {
		s.ran = true
		return s.with(r)
	})
}

// dismiss marks a finding as dismissed, or makes it count again.
func (b *board) dismiss(ref string, dismissed bool) {
	b.store.Update(func(s sheet) sheet {
		for name, r := range s.results {
			for i, f := range r.GetFindings() {
				if f.GetRef() == ref {
					next := proto.CloneOf(r)
					next.Findings[i].Dismissed = dismissed
					s.results = maps.Clone(s.results)
					s.results[name] = next
					return s
				}
			}
		}
		return s
	})
}

// with returns the sheet with a check's result added or replaced.
func (s sheet) with(r *doctorv1.Result) sheet {
	name := r.GetCheck().GetName()
	s.results = maps.Clone(s.results)
	if s.results == nil {
		s.results = map[string]*doctorv1.Result{}
	}
	s.results[name] = r
	if !slices.ContainsFunc(s.checks, func(k *doctorv1.Check) bool { return k.GetName() == name }) {
		s.checks = append(slices.Clone(s.checks), r.GetCheck())
	}
	return s
}

// areaTitle returns the title for an area name or a check name. It returns the name itself when there is no title.
func (s sheet) areaTitle(name string) string {
	for _, a := range s.areas {
		if a.GetId() == name {
			return a.GetTitle()
		}
	}
	for _, k := range s.checks {
		if k.GetName() == name {
			return cmp.Or(k.GetTitle(), name)
		}
	}
	return name
}

// findingRow is a finding together with its check.
type findingRow struct {
	key     string
	area    string
	check   *doctorv1.Check
	finding *doctorv1.Finding
	repairs []*doctorv1.Repair // Repairs made for this finding
	took    time.Duration
}

// rows returns the problems and notes in report order. With every, it also returns good and dismissed findings.
func (s sheet) rows(every bool) []findingRow {
	var out []findingRow
	seen := map[string]int{}
	for _, k := range s.checks {
		r := s.results[k.GetName()]
		for _, f := range r.GetFindings() {
			key := cmp.Or(f.GetRef(), k.GetName())
			if seen[key]++; seen[key] > 1 {
				key += " " + strconv.Itoa(seen[key])
			}
			if !every && (f.GetDismissed() || f.GetStatus() == doctorv1.Status_STATUS_GOOD) {
				continue
			}
			row := findingRow{key: key, area: s.areaTitle(k.GetArea()), check: k, finding: f, took: time.Duration(r.GetTook()) * time.Millisecond}
			for _, repair := range r.GetRepairs() {
				if repair.GetRef() == f.GetRef() {
					row.repairs = append(row.repairs, repair)
				}
			}
			out = append(out, row)
		}
	}
	return out
}

// counts has a board's totals. A dismissed finding appears only in the dismissed count.
type counts struct {
	good, notes, warnings, failures, dismissed, repairable int
}

// counts adds up the findings.
func (s sheet) counts() counts {
	var n counts
	for _, r := range s.results {
		for _, f := range r.GetFindings() {
			if f.GetDismissed() {
				n.dismissed++
				continue
			}
			switch f.GetStatus() {
			case doctorv1.Status_STATUS_GOOD:
				n.good++
			case doctorv1.Status_STATUS_NOTE:
				n.notes++
			case doctorv1.Status_STATUS_WARN:
				n.warnings++
			case doctorv1.Status_STATUS_FAIL:
				n.failures++
			}
			if f.GetRepairable() {
				n.repairable++
			}
		}
	}
	return n
}

// fixes returns the suggested fixes for the problems, in report order and without duplicates.
func (s sheet) fixes() []string {
	var out []string
	for _, r := range s.rows(false) {
		if fix := r.finding.GetFix(); fix != "" && !slices.Contains(out, fix) {
			out = append(out, fix)
		}
	}
	return out
}
