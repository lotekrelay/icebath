package localmodels

import (
	"strings"
	"time"

	llamacppv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/llamacpp/v1"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// good is the tone for a success.
const good = style.Success

// count returns a number for a tab's badge, or an empty string for zero.
func count(n int) string {
	if n == 0 {
		return ""
	}
	return kit.Number(n)
}

// size formats a number of bytes, or returns an empty string for zero.
func size(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	return kit.Size(float64(bytes))
}

// yesNo returns the word for yes or no.
func yesNo(yes bool) string {
	if yes {
		return kit.T("Yes")
	}
	return kit.T("No")
}

// tokens formats a context window in thousands of tokens, the usual unit for models, or returns an empty string for zero.
func tokens(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n < 1024:
		return kit.Number(n)
	}
	return kit.T("%sK", kit.Number(n/1024))
}

// speed formats a model's output speed, or returns an empty string if the speed is unknown.
func speed(perSecond float64) string {
	switch {
	case perSecond <= 0:
		return ""
	case perSecond < 10:
		return kit.T("%s a second", kit.Number(float64(int(perSecond*10))/10))
	}
	return kit.T("%s a second", kit.Number(int(perSecond+0.5)))
}

// list joins words with commas and skips empty words.
func list(words ...string) string {
	var all []string
	for _, w := range words {
		if w != "" {
			all = append(all, w)
		}
	}
	return strings.Join(all, ", ")
}

// sentences joins texts with spaces and skips empty texts.
func sentences(texts ...string) string {
	var all []string
	for _, t := range texts {
		if t = strings.TrimSpace(t); t != "" {
			all = append(all, t)
		}
	}
	return strings.Join(all, " ")
}

// moment formats a time as a date followed by its age, or returns an empty string if the time is not set.
func moment(at time.Time) string {
	if at.IsZero() || at.Unix() <= 0 {
		return ""
	}
	return kit.T("%s (%s)", kit.When(at), kit.Ago(at))
}

// abilities lists what a model can do besides text.
func abilities(tools, thinks, sees bool) string {
	var all []string
	if tools {
		all = append(all, kit.T("tools"))
	}
	if thinks {
		all = append(all, kit.T("reasoning"))
	}
	if sees {
		all = append(all, kit.T("images"))
	}
	return strings.Join(all, ", ")
}

// loadedOf returns a model's entry in the list of loaded models, or nil when the model is not loaded.
func loadedOf(r *llamacppv1.OverviewResponse, model string) *llamacppv1.Loaded {
	for _, l := range r.GetLoaded() {
		if l.GetId() == model {
			return l
		}
	}
	return nil
}

// loadWords returns a label for a model's loading progress, and its tone.
func loadWords(l *llamacppv1.Loaded) (string, style.Tone) {
	switch {
	case l == nil:
		return "", style.Neutral
	case l.GetStatus() != "loading":
		return kit.T("In memory"), style.Success
	case l.GetPercent() > 0:
		return kit.T("Loading, %d%%", l.GetPercent()), style.Primary
	}
	return kit.T("Loading"), style.Primary
}

// modelState returns a label for a downloaded model's state, and its tone.
func modelState(r *llamacppv1.OverviewResponse, m *llamacppv1.Model) (string, style.Tone) {
	loaded, tone := loadWords(loadedOf(r, m.GetId()))
	switch {
	case m.GetProblem() != "":
		return kit.T("Broken"), style.Danger
	case r.GetPrimary() == m.GetId() && loaded == "":
		return kit.T("Default"), style.Primary
	case r.GetPrimary() == m.GetId():
		return kit.T("Default, %s", strings.ToLower(loaded)), tone
	case loaded != "":
		return loaded, tone
	}
	return kit.T("On disk"), style.Neutral
}

// rungState returns a label for an engine's state on the server's computer, and its tone.
func rungState(r *llamacppv1.OverviewResponse, e *llamacppv1.Rung) (string, style.Tone) {
	switch {
	case e.GetFailed() != "":
		return kit.T("Failed"), style.Danger
	case e.GetOut():
		return kit.T("Cannot run"), style.Neutral
	case r.GetEngine() == e.GetBackend():
		return kit.T("In use"), style.Success
	case e.GetInstalled() != "":
		return kit.T("Installed"), style.Primary
	}
	return kit.T("Not installed"), style.Neutral
}

// engineTitle returns an engine's display name.
func engineTitle(r *llamacppv1.OverviewResponse, backend string) string {
	for _, e := range r.GetLadder() {
		if e.GetBackend() == backend {
			return kit.Or(e.GetTitle(), backend)
		}
	}
	return backend
}

// jobKind returns a label for a job's kind.
func jobKind(kind string) string {
	switch kind {
	case "install":
		return kit.T("Install")
	case "download":
		return kit.T("Download")
	case "use":
		return kit.T("Use")
	case "check":
		return kit.T("Check")
	case "load":
		return kit.T("Load")
	case "serve":
		return kit.T("Start")
	}
	return kit.Humanize(kind)
}

// jobTitle returns a job's kind and subject, as in "Download: vendor/model".
func jobTitle(j *runnerv1.Job) string {
	return kit.T("%s: %s", jobKind(j.GetKind()), j.GetTitle())
}

// jobState returns a label for a job's state, and its tone.
func jobState(state string) (string, style.Tone) {
	switch state {
	case "running":
		return kit.T("Running"), style.Primary
	case "paused":
		return kit.T("Paused"), style.Warning
	case "stopped":
		return kit.T("Stopped"), style.Warning
	case "done":
		return kit.T("Done"), style.Success
	case "failed":
		return kit.T("Failed"), style.Danger
	case "cut":
		return kit.T("Cut off"), style.Danger
	}
	return kit.Humanize(state), style.Neutral
}

// jobAmount returns a job's progress, speed and remaining time as text.
func jobAmount(j *runnerv1.Job) string {
	number := func(n int64) string {
		if j.GetUnit() == "bytes" {
			return kit.Size(float64(n))
		}
		return kit.Number(n)
	}
	amount := ""
	switch {
	case j.GetUnit() == "", j.GetState() != "running" && j.GetDone() == 0:
	case j.GetUnit() == "percent":
		amount = kit.T("%s%%", kit.Number(j.GetDone()))
	case j.GetTotal() > 0:
		amount = kit.T("%s of %s", number(j.GetDone()), number(j.GetTotal()))
	default:
		amount = number(j.GetDone())
	}
	if amount != "" && j.GetUnit() != "bytes" && j.GetUnit() != "percent" {
		amount += " " + j.GetUnit()
	}
	rate, left := "", ""
	if j.GetRate() > 0 && j.GetUnit() == "bytes" {
		rate = kit.T("%s a second", kit.Size(j.GetRate()))
	}
	if d := j.GetLeft().AsDuration().Round(time.Second); d > 0 {
		left = kit.T("%s left", kit.Span(d))
	}
	return list(amount, rate, left)
}

// jobShare returns how much of a job is done, from 0 to 1, or -1 if that is unknown.
func jobShare(j *runnerv1.Job) float64 {
	total := float64(j.GetTotal())
	if total <= 0 && j.GetUnit() == "percent" {
		total = 100
	}
	if total <= 0 {
		return -1
	}
	return min(max(float64(j.GetDone())/total, 0), 1)
}

// jobPercent returns how much of a job is done in percent, for a table column.
func jobPercent(j *runnerv1.Job) string {
	share := jobShare(j)
	if share < 0 || j.GetState() == "done" {
		return ""
	}
	return kit.T("%d%%", int(share*100))
}

// running counts the running jobs.
func running(jobs []*runnerv1.Job) int {
	n := 0
	for _, j := range jobs {
		if j.GetState() == "running" {
			n++
		}
	}
	return n
}

// first returns the label from a label and tone pair.
func first(words string, _ style.Tone) string { return words }

// second returns the tone from a label and tone pair.
func second(_ string, tone style.Tone) style.Tone { return tone }

// pick is a table's row selection.
type pick struct {
	selected *state.Store[string] // Selected row's key, or empty until the user moves the selection
	ref      string               // Name for the initial row, in any letter case
}

// newPick returns a selection that starts on the row with the name ref, or on the first row if no row matches.
func newPick(ref string) pick {
	return pick{selected: state.NewStore(""), ref: ref}
}

// useRow binds a table's selection to p. The key and name functions return an item's key and name. The initial selection is the row with
// the name p.ref, or the first row. If the selected row disappears, the first row is selected again.
func useRow[R any](c *state.Ctx, p pick, items []R, key, name func(R) string) state.Binding[string] {
	selected, start := state.Use(c, p.selected), ""
	for i, item := range items {
		if key(item) == selected {
			return state.Bind(selected, p.selected.Set)
		}
		if i == 0 || selected == "" && p.ref != "" && strings.EqualFold(name(item), p.ref) {
			start = key(item)
		}
	}
	return state.Bind(start, p.selected.Set)
}

// scroll stacks children in the remaining space and scrolls if they need more.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// page is the content for a separate page, with a heading, the actions, and the children below them.
func page(title, badge string, tone style.Tone, about string, actions []kit.Action, children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Padding: style.XY(1, 0), Gap: 1})},
		component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, kit.Strong(title), kit.Badge(badge, tone), kit.Quiet(about)),
		kit.Body(kit.BodyProps{Plain: true, Actions: actions}, children...))
}
