package views

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	kanbanv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// kanbanAsk calls the board service with the window's connection.
func kanbanAsk[T any](k kanbanKit, fn func(ctx context.Context, service kanbanService) (T, error)) (T, error) {
	return core.Call(k.app, func(ctx context.Context, conn core.Conn) (T, error) {
		return fn(ctx, kanbanv1connect.NewKanbanServiceClient(conn))
	})
}

// kanbanRead asks the board service for something in the background and passes the answer to then, which shows it. A failed call
// is reported to the user.
func kanbanRead[T any](k kanbanKit, fn func(ctx context.Context, service kanbanService) (T, error), then func(T)) {
	k.run.Do(k.w.T("Task board"), func(ctx context.Context, conn core.Conn) error {
		answer, err := fn(ctx, kanbanv1connect.NewKanbanServiceClient(conn))
		if err == nil {
			then(answer)
		}
		return err
	})
}

// kanbanPtr returns a pointer to value, for request fields that tell a value set from one left alone.
func kanbanPtr[T any](value T) *T {
	return &value
}

// said tells the user the sentence the server answered a change with.
func (k kanbanKit) said(text string) {
	if text = strings.TrimSpace(text); text != "" {
		k.app.Notify(core.Note{Tone: core.ToneGood, Title: k.w.T("Task board"), Text: text, Key: "kanban"})
	}
}

// warn tells the user something the view noticed, a sentence in the window's language.
func (k kanbanKit) warn(text string) {
	k.app.Notify(core.Note{Tone: core.ToneWarn, Title: k.w.T("Task board"), Text: text, Key: "kanban"})
}

// do changes the board in the background, tells the user what the server answered, and runs then once it worked.
func (k kanbanKit) do(fn func(ctx context.Context, service kanbanService) (string, error), then ...func()) {
	k.run.Do(k.w.T("Task board"), func(ctx context.Context, conn core.Conn) error {
		said, err := fn(ctx, kanbanv1connect.NewKanbanServiceClient(conn))
		if err == nil {
			k.said(said)
		}
		return err
	}, then...)
}

// send changes the board from a dialog and tells the user what the server answered. What went wrong stays with the dialog.
func (k kanbanKit) send(fn func(ctx context.Context, service kanbanService) (string, error)) error {
	said, err := kanbanAsk(k, fn)
	if err == nil {
		k.said(said)
	}
	return err
}

// columns returns the board's columns in display order.
func (k kanbanKit) columns() []*kanbanv1.Column {
	if columns := k.tasks.GetColumns(); len(columns) > 0 {
		return columns
	}
	return k.workflow.GetColumns()
}

// label returns what the board calls the column of status, and the status itself for a column it does not name.
func (k kanbanKit) label(status string) string {
	for _, column := range append(slices.Clone(k.tasks.GetColumns()), k.workflow.GetColumns()...) {
		if column.GetKey() == status {
			return cmp.Or(column.GetLabel(), status)
		}
	}
	if status == kanbanArchived {
		return k.w.T("Archived")
	}
	return status
}

// blocked returns what the board calls the block kind value.
func (k kanbanKit) blocked(value string) string {
	for _, move := range k.workflow.GetMoves() {
		for _, choice := range move.GetKinds() {
			if choice.GetValue() == value {
				return cmp.Or(choice.GetTitle(), value)
			}
		}
	}
	return value
}

// event returns the title and the meaning of the event kind.
func (k kanbanKit) event(kind string) (string, string) {
	for _, each := range k.kinds.GetKinds() {
		if each.GetKind() == kind {
			return cmp.Or(each.GetTitle(), kind), each.GetAbout()
		}
	}
	return kind, ""
}

// tally returns counts of tasks by status as facts: column by column in the board's order, then the statuses it has no column for.
func (k kanbanKit) tally(counts map[string]int32) []kit.Fact {
	var facts []kit.Fact
	seen := map[string]bool{}
	for _, column := range k.columns() {
		seen[column.GetKey()] = true
		if n := counts[column.GetKey()]; n > 0 {
			facts = append(facts, kit.Fact{Name: cmp.Or(column.GetLabel(), column.GetKey()), Value: k.w.Number(n)})
		}
	}
	for _, status := range slices.Sorted(maps.Keys(counts)) {
		if !seen[status] && counts[status] > 0 {
			facts = append(facts, kit.Fact{Name: k.label(status), Value: k.w.Number(counts[status])})
		}
	}
	return facts
}

// summary says on one line how many tasks counts holds in each column, such as "Ready 2 · Running 1".
func (k kanbanKit) summary(counts map[string]int32) string {
	parts := make([]string, 0, len(counts))
	for _, fact := range k.tally(counts) {
		parts = append(parts, fact.Name+" "+fact.Value)
	}
	return strings.Join(parts, " · ")
}

// row returns the board's row for the task id, nil when the board does not list that task.
func (k kanbanKit) row(id string) *kanbanv1.Row {
	for _, row := range k.tasks.GetTasks() {
		if row.GetId() == id {
			return row
		}
	}
	return nil
}

// title returns the title of the task id, and the ID itself for a task the board does not list.
func (k kanbanKit) title(id string) string {
	if row := k.row(id); row != nil {
		return kit.OneLine(cmp.Or(row.GetTitle(), id))
	}
	return id
}

// withTask passes fn the whole task id: the detail pane's copy when the pane read that task, or a fresh read from the board service.
func (k kanbanKit) withTask(id string, fn func(*kanbanv1.TaskResponse)) {
	if k.whole != nil && k.whole.GetTask().GetId() == id {
		fn(k.whole)
		return
	}
	kanbanRead(k, func(ctx context.Context, service kanbanService) (*kanbanv1.TaskResponse, error) {
		return service.Task(ctx, &kanbanv1.TaskRequest{Board: k.board, Id: id})
	}, fn)
}

// withRow passes fn the board's row for the task id, or the task the board service reads when the board leaves it out.
func (k kanbanKit) withRow(id string, fn func(*kanbanv1.Row)) {
	if row := k.row(id); row != nil {
		fn(row)
		return
	}
	k.withTask(id, func(whole *kanbanv1.TaskResponse) { fn(whole.GetTask()) })
}

// moves returns the moves open to the task, from the detail pane when the pane read this task and from the board's row otherwise.
func (k kanbanKit) moves(row *kanbanv1.Row) []*kanbanv1.Move {
	if k.whole != nil && k.whole.GetTask().GetId() == row.GetId() {
		return k.whole.GetMoves()
	}
	return row.GetMoves()
}

// note says in one quiet line what is worth knowing about a task at a glance.
func (k kanbanKit) note(row *kanbanv1.Row) string {
	w := k.w
	parts := []string{cmp.Or(row.GetAssignee(), w.T("unassigned"))}
	if priority := row.GetPriority(); priority != 0 {
		parts = append(parts, w.T("priority %d", priority))
	}
	if kind := row.GetBlockKind(); kind != "" && row.GetStatus() == kanbanBlocked {
		parts = append(parts, k.blocked(kind))
	}
	if n := row.GetParents(); n > 0 && row.GetStatus() != kanbanDone && row.GetStatus() != kanbanArchived {
		parts = append(parts, w.N(n, "after %d task", "after %d tasks", n))
	}
	if until := kanbanTime(row.GetUntil()); !until.IsZero() {
		parts = append(parts, w.T("wakes %s", kanbanSoon(w, until)))
	}
	if n := row.GetFailures(); n > 0 {
		parts = append(parts, w.N(n, "failed %d time", "failed %d times", n))
	}
	if row.GetGoal() {
		parts = append(parts, w.T("goal"))
	}
	if role := row.GetRole(); role != "" {
		parts = append(parts, kanbanRole(w, role))
	}
	return kit.OneLine(strings.Join(parts, " · "))
}

// moveTitle returns the title the board service gives the move named verb. A move missing from the board's workflow keeps its verb as
// its title.
func (k kanbanKit) moveTitle(verb string) string {
	for _, move := range k.workflow.GetMoves() {
		if move.GetVerb() == verb && move.GetTitle() != "" {
			return move.GetTitle()
		}
	}
	return verb
}

// kanbanOutcome returns how an attempt ended in words, from the outcome word the board service records, such as "gave up" for gave_up.
func kanbanOutcome(outcome string) string {
	return strings.ReplaceAll(outcome, "_", " ")
}

// kanbanTone returns how a task is doing: failing, waiting on someone, running or finished, or neither.
func kanbanTone(row *kanbanv1.Row) core.Tone {
	switch {
	case row.GetFailures() > 0 && row.GetLastError() != "":
		return core.ToneError
	case row.GetStatus() == kanbanBlocked:
		return core.ToneWarn
	case row.GetStatus() == kanbanDone, row.GetLive():
		return core.ToneGood
	}
	return core.ToneInfo
}

// kanbanSeverity returns the tone for a diagnostic's severity.
func kanbanSeverity(severity string) core.Tone {
	switch severity {
	case "error", "critical":
		return core.ToneError
	case "warning":
		return core.ToneWarn
	}
	return core.ToneInfo
}

// kanbanRole returns the view's label for the part a task plays in a swarm.
func kanbanRole(w *lang.Language, role string) string {
	switch role {
	case kanbanRoot:
		return w.T("swarm root")
	case "swarm_worker":
		return w.T("swarm worker")
	case "swarm_verifier":
		return w.T("swarm verifier")
	case "swarm_synthesizer":
		return w.T("swarm synthesizer")
	}
	return role
}

// kanbanFind returns the words the board's filter finds a task by.
func kanbanFind(row *kanbanv1.Row) string {
	return strings.Join(append([]string{row.GetId(), row.GetTitle(), row.GetAssignee(), row.GetProject(), row.GetTenant(), row.GetBody(),
		row.GetRole(), row.GetBranch()}, row.GetSkills()...), " ")
}

// kanbanTime returns the time in stamp as local time, and the zero time when stamp is unset.
func kanbanTime(stamp *timestamppb.Timestamp) time.Time {
	at := kit.At(stamp)
	if at.Unix() <= 0 {
		return time.Time{}
	}
	return at
}

// kanbanAt returns the date and time in stamp, and nothing when stamp is unset.
func kanbanAt(w *lang.Language, stamp *timestamppb.Timestamp) string {
	at := kanbanTime(stamp)
	if at.IsZero() {
		return ""
	}
	return w.When(at)
}

// kanbanAgo returns how long ago stamp was, and nothing when it holds no time.
func kanbanAgo(w *lang.Language, stamp *timestamppb.Timestamp) string {
	return kit.Since(w, kanbanTime(stamp))
}

// kanbanSoon returns a time that comes soon in its shortest form: the time of day within a day, the day and the time after that.
func kanbanSoon(w *lang.Language, at time.Time) string {
	if gap := time.Until(at); gap > -20*time.Hour && gap < 20*time.Hour {
		return w.Clock(at)
	}
	return w.DayMonth(at) + " " + w.Clock(at)
}

// kanbanLasted returns how long the span from start to end took, up to this moment when end holds no time, and nothing without a start.
func kanbanLasted(start, end *timestamppb.Timestamp) string {
	from := kanbanTime(start)
	if from.IsZero() {
		return ""
	}
	to := kanbanTime(end)
	if to.IsZero() {
		to = time.Now()
	}
	return kit.Took(to.Sub(from))
}

// kanbanNumber reads a whole number the user typed. Nothing reads as 0.
func kanbanNumber(w *lang.Language, typed string) (int, error) {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(typed)
	if err != nil {
		return 0, errors.New(w.T("%s is not a whole number.", typed))
	}
	return n, nil
}

// kanbanSpan reads a length of time the user typed, such as 30m, 2h, 1d or 1w. Nothing reads as no time.
func kanbanSpan(w *lang.Language, typed string) (time.Duration, error) {
	typed = strings.ToLower(strings.TrimSpace(typed))
	if typed == "" {
		return 0, nil
	}
	if span, err := time.ParseDuration(typed); err == nil && span >= 0 {
		return span, nil
	}
	for suffix, unit := range map[string]time.Duration{"d": 24 * time.Hour, "w": 7 * 24 * time.Hour} {
		if count, found := strings.CutSuffix(typed, suffix); found {
			if n, err := strconv.Atoi(count); err == nil && n >= 0 {
				return time.Duration(n) * unit, nil
			}
		}
	}
	return 0, errors.New(w.T("%s is not a length of time. Write it like 30m, 2h or 1d.", typed))
}

// kanbanWhen reads a time to come that the user typed: a length of time from this moment (2h, in 30m, +1d), a time of day (09:30, today or
// tomorrow), or a date with or without a time.
func kanbanWhen(w *lang.Language, typed string, now time.Time) (time.Time, error) {
	text := strings.TrimSpace(typed)
	wrong := errors.New(w.T("Write the wake time like 2h, 1d, 09:30 or 2027-01-05 09:00."))
	if text == "" {
		return time.Time{}, wrong
	}
	relative := strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(strings.ToLower(text), "in ")), "+")
	if span, err := kanbanSpan(w, relative); err == nil && span > 0 {
		return now.Add(span), nil
	}
	if at, err := time.Parse(time.RFC3339, text); err == nil {
		return kanbanAhead(w, at, now)
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02"} {
		if at, err := time.ParseInLocation(layout, text, now.Location()); err == nil {
			return kanbanAhead(w, at, now)
		}
	}
	for _, layout := range []string{"15:04", "15:04:05"} {
		if clock, err := time.ParseInLocation(layout, text, now.Location()); err == nil {
			at := time.Date(now.Year(), now.Month(), now.Day(), clock.Hour(), clock.Minute(), clock.Second(), 0, now.Location())
			if !at.After(now) {
				at = at.AddDate(0, 0, 1)
			}
			return at, nil
		}
	}
	return time.Time{}, wrong
}

// kanbanAhead returns at when it lies after now, and otherwise an error saying the wake time has passed.
func kanbanAhead(w *lang.Language, at, now time.Time) (time.Time, error) {
	if !at.After(now) {
		return time.Time{}, errors.New(w.T("The wake time has passed. Pick a time to come."))
	}
	return at, nil
}

// kanbanLines returns the lines of text that say something, trimmed.
func kanbanLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// kanbanWords returns the words of text, split at commas and white space.
func kanbanWords(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' })
}

// kanbanPayload returns what an event's JSON payload has as facts, its fields in the order of their names, each name read as words
// and each field without a value left out.
func kanbanPayload(w *lang.Language, payload string) []kit.Fact {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return nil
	}
	var fields map[string]any
	if json.Unmarshal([]byte(payload), &fields) != nil {
		return []kit.Fact{{Name: w.T("Value"), Value: payload}}
	}
	facts := make([]kit.Fact, 0, len(fields))
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		value := kanbanValue(fields[name])
		switch value {
		case "", "[]", "{}", "null":
			continue
		}
		facts = append(facts, kit.Fact{Name: w.Capital(strings.ReplaceAll(name, "_", " ")), Value: value})
	}
	return facts
}

// kanbanValue returns a JSON value as text: a string unchanged, anything else as JSON.
func kanbanValue(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// kanbanGist returns an event's payload on one line, each field as its name and value.
func kanbanGist(w *lang.Language, payload string) string {
	facts := kanbanPayload(w, payload)
	parts := make([]string, 0, len(facts))
	for _, fact := range facts {
		parts = append(parts, strings.TrimSpace(fact.Name+" "+fact.Value))
	}
	return kit.OneLine(strings.Join(parts, ", "))
}

// kanbanJSON returns JSON text indented to read, and the text as it is when it is not JSON.
func kanbanJSON(text string) string {
	var out bytes.Buffer
	if err := json.Indent(&out, []byte(strings.TrimSpace(text)), "", "  "); err != nil {
		return text
	}
	return out.String()
}

// assignees returns the profiles a task can go to as choices: those that can take tasks first, then every other one the board
// names, each with a count of its tasks. none puts the choice of nobody, valued "none", first.
func (k kanbanKit) assignees(none bool) []kit.Option {
	w := k.w
	var options []kit.Option
	if none {
		options = append(options, kit.Option{Value: "none", Title: w.T("Nobody"), About: w.T("The task waits for an assignee")})
	}
	held := map[string]*kanbanv1.Assignee{}
	for _, each := range k.people.GetAssignees() {
		held[each.GetName()] = each
	}
	seen := map[string]bool{}
	for _, name := range k.tasks.GetAssignees() {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		options = append(options, kit.Option{Value: name, Title: name, About: k.summary(held[name].GetCounts()), Group: w.T("Can take tasks")})
	}
	for _, each := range k.people.GetAssignees() {
		name := each.GetName()
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		badge := ""
		if !each.GetOnDisk() {
			badge = w.T("not on this computer")
		}
		options = append(options, kit.Option{Value: name, Title: name, About: k.summary(each.GetCounts()), Badge: badge,
			Group: w.T("Named on the board")})
	}
	return options
}

// projects returns the projects a task or a board can be linked to as choices. first is the choice of no particular project, valued
// nothing, and none the choice of no project at all, valued "none", which a blank none leaves out.
func (k kanbanKit) projects(first, firstAbout, none string) []kit.Option {
	options := []kit.Option{{Value: "", Title: first, About: firstAbout}}
	if none != "" {
		options = append(options, kit.Option{Value: "none", Title: none})
	}
	listed := k.tasks.GetProjects()
	if len(listed) == 0 {
		listed = k.boards.GetProjects()
	}
	for _, project := range listed {
		options = append(options, kit.Option{Value: project.GetId(), Title: cmp.Or(project.GetName(), project.GetSlug(), project.GetId()),
			About: project.GetSlug()})
	}
	return options
}

// kanbanWorkspaces returns the kinds of workspace a task works in as choices, after first, the choice valued nothing, when it is set.
func kanbanWorkspaces(w *lang.Language, first string) []kit.Option {
	var options []kit.Option
	if first != "" {
		options = append(options, kit.Option{Value: "", Title: first})
	}
	return append(options,
		kit.Option{Value: "scratch", Title: w.T("Scratch folder"), About: w.T("A new folder, deleted when the task is done")},
		kit.Option{Value: "worktree", Title: w.T("Git worktree"), About: w.T("A repository worktree on its own branch")},
		kit.Option{Value: "dir", Title: w.T("Folder"), About: w.T("A folder that already exists")},
	)
}

// kanbanPlace returns the workspace a request takes from its kind and the path the user typed.
func kanbanPlace(kind, path string) string {
	if kind == "" {
		return ""
	}
	if path = strings.TrimSpace(path); path != "" && kind != "scratch" {
		return kind + ":" + path
	}
	return kind
}

// kanbanModel is one model a provider that is ready offers, with the reasoning efforts it takes.
type kanbanModel struct {
	// provider is the provider's name, and group heads its models among the choices
	provider, group string
	// id is the model's ID, and title is what the user reads
	id, title string
	// about says what the model is
	about string
	// efforts are the reasoning efforts the model takes
	efforts []string
}

// kanbanModels reads every ready provider's models, the way a session's model picker lists them.
func kanbanModels(ctx context.Context, conn core.Conn) ([]kanbanModel, error) {
	service := providerv1connect.NewProviderServiceClient(conn)
	listed, err := service.List(ctx, &providerv1.ListRequest{})
	if err != nil {
		return nil, err
	}
	var all []kanbanModel
	for _, provider := range listed.GetProviders() {
		if provider.GetDisabled() || provider.GetHidden() || !provider.GetReady() {
			continue
		}
		answer, err := service.Models(ctx, &providerv1.ModelsRequest{Provider: provider.GetName(), Cached: true})
		if err == nil && (answer.GetFallback() || len(answer.GetModels()) == 0) {
			answer, err = service.Models(ctx, &providerv1.ModelsRequest{Provider: provider.GetName()})
		}
		if err != nil {
			continue
		}
		details := map[string]*providerv1.Model{}
		for _, detail := range answer.GetDetails() {
			details[detail.GetId()] = detail
		}
		for _, id := range answer.GetModels() {
			detail := details[id]
			all = append(all, kanbanModel{provider: provider.GetName(), group: strings.TrimSpace(provider.GetDisplayName() + "  " + provider.GetName()),
				id: id, title: cmp.Or(detail.GetTitle(), id), about: kit.OneLine(detail.GetDescription()), efforts: detail.GetEfforts()})
		}
	}
	return all, nil
}

// kanbanModelOptions returns models as choices valued by provider and model, after first, the choice valued nothing.
func kanbanModelOptions(models []kanbanModel, first kit.Option) []kit.Option {
	options := []kit.Option{first}
	for _, model := range models {
		options = append(options, kit.Option{Value: model.provider + "\x00" + model.id, Title: model.title, About: model.about, Group: model.group})
	}
	return options
}

// kanbanEffortOptions returns the reasoning efforts as choices, each once in the order the models list them, after first, the choice
// valued nothing. When picked is set, only the picked model's efforts are kept.
func kanbanEffortOptions(models []kanbanModel, picked string, first kit.Option) []kit.Option {
	options := []kit.Option{first}
	seen := map[string]bool{}
	for _, model := range models {
		if picked != "" && model.provider+"\x00"+model.id != picked {
			continue
		}
		for _, effort := range model.efforts {
			if effort != "" && !seen[effort] {
				seen[effort] = true
				options = append(options, kit.Option{Value: effort, Title: effort})
			}
		}
	}
	return options
}
