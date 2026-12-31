package tasks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	kanbanv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/kanban/v1/kanbanv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// people are the choices for who works on a card, nobody first.
func people(all []string, now string) []component.Choice[string] {
	options := []component.Choice[string]{choice("", "Nobody yet", "It waits until somebody takes it")}
	if now != "" && !slices.Contains(all, now) {
		all = append(slices.Clone(all), now)
	}
	for _, name := range all {
		options = append(options, choice(name, "@"+flat(name), ""))
	}
	return options
}

// draft is a card that is being written.
type draft struct {
	title, body, assignee, priority, project string
	rough                                    bool
}

// newCard is the form for a card. It offers an assignee from the start, since nobody works on a card without one.
var newCard = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	l := state.Use(c, link.Current)
	here := state.Use(c, l.Server())
	now, _ := p.d.tasks.Value()
	make := link.Do(c, link.Act[draft]{Name: "Add the card", Call: func(ctx context.Context, conn link.Conn, d draft) (link.Outcome, error) {
		n, err := priority(d.priority)
		if err != nil {
			return link.Outcome{}, err
		}
		title, body := strings.TrimSpace(d.title), strings.TrimSpace(d.body)
		made, err := kanbanv1connect.NewKanbanServiceClient(conn).Save(ctx, &kanbanv1.SaveRequest{Board: p.d.slug, Title: &title, Body: &body, Priority: &n,
			Assignee: d.assignee, Project: d.project, Triage: d.rough, RequestId: request()})
		if err != nil {
			return link.Outcome{}, err
		}
		p.d.tasks.Reload()
		p.d.follow(made.GetTask().GetId())
		p.shut()
		say(l, "Add the card", true, quiet(made.GetMessage()))
		return link.Outcome{}, nil
	}})
	first := draft{priority: "0"}
	if slices.Contains(now.GetAssignees(), here.Profile) {
		first.assignee = here.Profile
	} else if len(now.GetAssignees()) == 1 {
		first.assignee = now.GetAssignees()[0]
	}
	projects := []component.Choice[string]{choice("", cmp.Or(now.GetProjectName(), "None"), "What the board says")}
	for _, project := range now.GetProjects() {
		if project.GetId() != now.GetProject() {
			projects = append(projects, choice(project.GetId(), flat(project.GetName()), ""))
		}
	}
	return dialog(dialogProps[draft]{title: "New card", yes: "Add the card", start: first, shut: p.shut, submit: make.Submit, fields: func(d state.Binding[draft]) element.Node {
		var project element.Node
		if len(projects) > 1 {
			project = pick("Project", "", false, d.Field(func(d *draft) *string { return &d.project }), projects)
		}
		return component.Col(component.Props{Gap: 1},
			entry{label: "What has to be done", first: true, needed: true}.draw(d.Field(func(d *draft) *string { return &d.title })),
			pick("Who works on it", "", false, d.Field(func(d *draft) *string { return &d.assignee }), people(now.GetAssignees(), "")),
			entry{label: "Details", hint: "Everything the worker has to know."}.prose(d.Field(func(d *draft) *string { return &d.body }), 3),
			project,
			entry{label: "Priority", hint: "Higher goes first.", check: func(text string) error { _, err := priority(text); return err }}.draw(d.Field(func(d *draft) *string { return &d.priority })),
			flag("It is only an idea", "It waits in Triage until the planner wrote it up.", d.Field(func(d *draft) *bool { return &d.rough })))
	}})
})

// priority reads a priority the person typed, where nothing means 0.
func priority(text string) (int32, error) {
	if text = strings.TrimSpace(text); text == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil {
		return 0, errors.New("The priority is a whole number, such as 0 or 5.")
	}
	return int32(n), nil
}

// moves offers the moves a card can take, each with the column it leads to.
func moves(p sheetProps) element.Node {
	var all []offer
	for _, m := range p.at.moves {
		all = append(all, offer{title: m.GetTitle(), about: "to " + cmp.Or(p.d.label(m.GetTo()), m.GetTo()) + ": " + m.GetAbout(), run: func() { p.d.take(p.at.task, []*kanbanv1.Move{m}) }})
	}
	if len(all) == 0 {
		return frame("Move “"+p.row().GetTitle()+"”", p.shut, ui.Quiet("The server has no move for this card right now.", ui.Prose))
	}
	return menu("Move “"+p.row().GetTitle()+"”", p.shut, all)
}

// filled is what the person fills in for a move.
type filled struct{ reason, until, kind, reviewer, result, metadata string }

// moveCard is the form for a move. The server says which fields the move takes, and it draws those.
var moveCard = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	words := link.Words(c)
	m, row := p.at.moves[0], p.row()
	whole := func(f filled) (taking, error) {
		t := taking{form: true, board: p.d.slug, id: row.GetId(), verb: m.GetVerb(), reason: strings.TrimSpace(f.reason), kind: f.kind, reviewer: f.reviewer, result: strings.TrimSpace(f.result), metadata: strings.TrimSpace(f.metadata)}
		if m.GetStops() {
			t.stops = flat(row.GetTitle())
		}
		var err error
		t.until, err = wakes(f.until, time.Now())
		return t, err
	}
	filling := state.UseRef(c, filled{})
	check := ui.Can("Only check whether it can", "", func() {
		if t, err := whole(filling.Current); err == nil {
			t.dry, t.form = true, false
			p.d.acts.move.Run(t)
		}
	})
	title := m.GetTitle() + ": " + row.GetTitle()
	return dialog(dialogProps[filled]{title: title, yes: cmp.Or(m.GetTitle(), "Move"), danger: m.GetStops(), shut: p.shut,
		about: sentence(words, cmp.Or(p.d.label(m.GetTo()), m.GetTo())+": "+m.GetAbout()),
		submit: func(ctx context.Context, f filled) error {
			t, err := whole(f)
			if err != nil {
				return err
			}
			if err := p.d.acts.move.Submit(ctx, t); err != nil {
				return stayed(err)
			}
			p.d.follow(row.GetId())
			p.shut()
			return nil
		},
		fields: func(f state.Binding[filled]) element.Node {
			filling.Current = f.Get()
			var parts []element.Node
			add := func(node element.Node) { parts = append(parts, node) }
			if m.GetStops() {
				add(ui.Status(ui.Attention, "A worker is on this card. This move stops it."))
			}
			if len(m.GetKinds()) > 0 {
				options := []component.Choice[string]{choice("", "Not said", "")}
				for _, k := range m.GetKinds() {
					options = append(options, choice(k.GetValue(), k.GetTitle(), k.GetAbout()))
				}
				add(pick("What it waits for", "", true, f.Field(func(f *filled) *string { return &f.kind }), options))
			}
			if m.GetUntil() {
				add(wakeField(wakeProps{f.Field(func(f *filled) *string { return &f.until })}))
			}
			if m.GetAsks() {
				hint := "It is kept as a comment on the card."
				if m.GetReasonRequired() {
					hint = "This move needs it. " + hint
				}
				add(entry{label: cmp.Or(m.GetReason(), "Why"), hint: hint, needed: m.GetReasonRequired(), first: len(m.GetKinds()) == 0 && !m.GetUntil()}.prose(f.Field(func(f *filled) *string { return &f.reason }), 2))
			}
			if m.GetReviewer() {
				options := []component.Choice[string]{choice("", "Whoever reviewed it last", "")}
				for _, name := range p.d.assignees() {
					options = append(options, choice(name, "@"+flat(name), ""))
				}
				add(pick("Reviewer", "", false, f.Field(func(f *filled) *string { return &f.reviewer }), options))
			}
			if m.GetResult() {
				add(entry{label: "Result", hint: "What came of it. Cards that wait for this one read it."}.prose(f.Field(func(f *filled) *string { return &f.result }), 2))
			}
			if m.GetMetadata() {
				add(entry{label: "Data for other programs", example: `{"tests": 12}`, hint: "A JSON object, or nothing.", check: object}.draw(f.Field(func(f *filled) *string { return &f.metadata })))
			}
			if m.GetDryRun() {
				add(component.Row(component.Props{}, ui.Button(check, false)))
			}
			return component.Col(component.Props{Gap: 1}, parts...)
		}})
})

// stayed is why a form stays open: the server's refusal, or nothing when the person answered no to a question about it.
func stayed(err error) error {
	if errors.Is(err, context.Canceled) {
		return errors.New("Nothing was changed.")
	}
	return err
}

// object checks that text is a JSON object, or nothing.
func object(text string) error {
	var held map[string]any
	if strings.TrimSpace(text) != "" && json.Unmarshal([]byte(text), &held) != nil {
		return errors.New(`Write a JSON object, such as {"tests": 12}.`)
	}
	return nil
}

type wakeProps struct{ value state.Binding[string] }

// wakeField takes the time a scheduled card wakes at, and says what it understood.
var wakeField = component.New(func(c *state.Ctx, p wakeProps) element.Node {
	words := link.Words(c)
	understood := "Without a time it waits until somebody unblocks it."
	if at, err := wakes(p.value.Get(), time.Now()); err == nil && !at.IsZero() {
		understood = "It wakes on " + words.When(at) + "."
	}
	return component.Col(component.Props{}, entry{label: "Wakes at", example: "2h, tomorrow 9:00 or 2027-01-15 14:30", first: true,
		suggest: []string{"1h", "tomorrow 9:00", "1w"}, check: func(text string) error { _, err := wakes(text, time.Now()); return err }}.draw(p.value), ui.Quiet(understood))
})

// wakes reads a time the person typed in the time zone of this computer: a span such as 90m, 2h, 3d or 1w, a time of day, "tomorrow" with
// or without one, or a date with or without one. Nothing is no time.
func wakes(text string, now time.Time) (time.Time, error) {
	text = strings.Join(strings.Fields(strings.ToLower(text)), " ")
	if text == "" {
		return time.Time{}, nil
	}
	at, known := time.Time{}, false
	day := func(date time.Time, clock string) {
		clock = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(clock), "at "))
		if clock == "" {
			clock = "9:00"
		}
		if of, err := time.Parse("15:04", clock); err == nil {
			at, known = time.Date(date.Year(), date.Month(), date.Day(), of.Hour(), of.Minute(), 0, 0, now.Location()), true
		}
	}
	span := strings.TrimSpace(strings.TrimPrefix(text, "in "))
	date, clock, _ := strings.Cut(text, " ")
	switch {
	case strings.HasPrefix(text, "tomorrow"):
		day(now.AddDate(0, 0, 1), strings.TrimPrefix(text, "tomorrow"))
	case strings.HasPrefix(text, "today"):
		day(now, strings.TrimPrefix(text, "today"))
	case len(date) == len(time.DateOnly) && strings.Count(date, "-") == 2:
		if of, err := time.ParseInLocation(time.DateOnly, date, now.Location()); err == nil {
			day(of, clock)
		}
	case strings.Contains(text, ":"):
		if day(now, text); known && !at.After(now) {
			at = at.AddDate(0, 0, 1)
		}
	case strings.HasSuffix(span, "d"), strings.HasSuffix(span, "w"):
		if n, err := strconv.Atoi(span[:len(span)-1]); err == nil && n > 0 {
			days := n
			if strings.HasSuffix(span, "w") {
				days = 7 * n
			}
			at, known = now.AddDate(0, 0, days), true
		}
	default:
		if d, err := time.ParseDuration(strings.ReplaceAll(span, " ", "")); err == nil {
			at, known = now.Add(d), true
		}
	}
	switch {
	case !known:
		return time.Time{}, errors.New("Write a time such as 2h, tomorrow 9:00 or 2027-01-15 14:30.")
	case !at.After(now):
		return time.Time{}, errors.New("That time has passed already.")
	}
	return at, nil
}

// assignCard says who works on a card, with what each of them has on the board already.
var assignCard = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	words := link.Words(c)
	loads := link.Load(c, func(ctx context.Context, conn link.Conn) (*kanbanv1.AssigneesResponse, error) {
		return kanbanv1connect.NewKanbanServiceClient(conn).Assignees(ctx, &kanbanv1.AssigneesRequest{Board: p.d.slug})
	}, p.d.slug)
	busy := map[string]string{}
	all, _ := loads.Value()
	for _, a := range all.GetAssignees() {
		if n := a.GetCounts()[statusRunning]; n > 0 {
			busy[a.GetName()] = "works on " + counted(words, int(n), "card", "cards")
		} else if n := a.GetCounts()[statusReady]; n > 0 {
			busy[a.GetName()] = counted(words, int(n), "card waits", "cards wait") + " for it"
		}
	}
	row := p.row()
	options := people(p.d.assignees(), row.GetAssignee())
	for i := range options {
		options[i].Description = cmp.Or(busy[options[i].Value], options[i].Description)
	}
	about := ""
	if row.GetLive() {
		about = "A worker is on this card. It is stopped before the card changes hands."
	}
	return dialog(dialogProps[string]{title: "Who works on “" + row.GetTitle() + "”?", about: about, yes: "Assign", start: row.GetAssignee(), shut: p.shut,
		submit: func(ctx context.Context, to string) error {
			if err := p.d.acts.assign.Submit(ctx, giving{cardOf(p.d.slug, row), to, true}); err != nil {
				return stayed(err)
			}
			p.shut()
			return nil
		},
		fields: func(to state.Binding[string]) element.Node { return pick("Assignee", "", true, to, options) }})
})

// edited is what can be changed about a card that exists.
type edited struct{ title, body, priority string }

var editCard = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	l, row := state.Use(c, link.Current), p.row()
	save := link.Do(c, link.Act[edited]{Name: "Change the card", Call: func(ctx context.Context, conn link.Conn, e edited) (link.Outcome, error) {
		n, err := priority(e.priority)
		if err != nil {
			return link.Outcome{}, err
		}
		// Only what the person changed is sent, since the card's history tells of each field that is.
		ask := &kanbanv1.SaveRequest{Board: p.d.slug, Id: row.GetId(), RequestId: request()}
		if title := strings.TrimSpace(e.title); title != row.GetTitle() {
			ask.Title = &title
		}
		if e.body != row.GetBody() {
			ask.Body = &e.body
		}
		if n != row.GetPriority() {
			ask.Priority = &n
		}
		if ask.Title == nil && ask.Body == nil && ask.Priority == nil {
			p.shut()
			return link.Outcome{}, nil
		}
		done, err := kanbanv1connect.NewKanbanServiceClient(conn).Save(ctx, ask)
		if err == nil {
			p.d.tasks.Reload()
			p.shut()
			say(l, "Change the card", true, quiet(done.GetMessage()))
		}
		return link.Outcome{}, err
	}})
	return dialog(dialogProps[edited]{title: "Edit the card", yes: "Save", start: edited{row.GetTitle(), row.GetBody(), strconv.Itoa(int(row.GetPriority()))}, shut: p.shut, submit: save.Submit,
		fields: func(e state.Binding[edited]) element.Node {
			return component.Col(component.Props{Gap: 1},
				entry{label: "What has to be done", first: true, needed: true}.draw(e.Field(func(e *edited) *string { return &e.title })),
				entry{label: "Details"}.prose(e.Field(func(e *edited) *string { return &e.body }), 5),
				entry{label: "Priority", hint: "Higher goes first.", check: func(text string) error { _, err := priority(text); return err }}.draw(e.Field(func(e *edited) *string { return &e.priority })))
		}})
})

// moreOf lists what is done to a card less often. The board knows only the row of a card, so the rest is read first.
var moreOf = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	slug, id := p.d.slug, p.row().GetId()
	whole := link.Load(c, func(ctx context.Context, conn link.Conn) (*kanbanv1.TaskResponse, error) {
		return kanbanv1connect.NewKanbanServiceClient(conn).Task(ctx, &kanbanv1.TaskRequest{Board: slug, Id: id})
	}, slug, id)
	return frame("“"+p.row().GetTitle()+"”", p.shut, ui.Show(whole, func(t *kanbanv1.TaskResponse) element.Node {
		return offers(menuProps{"More for the card", more(p.d, t), p.shut})
	}))
})

func more(d desk, t *kanbanv1.TaskResponse) []offer {
	row := t.GetTask()
	at := cardOf(d.slug, row)
	open := func(kind string) func() { return func() { d.open(sheet{kind: kind, task: t}) } }
	all := []offer{{"Edit", "The title, the details and the priority", open(sheetEdit)}}
	if row.GetStatus() == statusTriage {
		all = append(all, offer{"Write it up", "The planner turns the idea into a task", func() { d.acts.plan.Run(planning{at, false}) }},
			offer{"Split it", "The planner makes cards of its own from it", func() { d.acts.plan.Run(planning{at, true}) }})
	}
	all = append(all, offer{"Wait for another card", "It starts once that one is done", open(sheetLink)})
	for _, parent := range t.GetParents() {
		all = append(all, offer{"Stop waiting for " + flat(parent.GetTitle()), "", func() { d.acts.untie.Run(tie{d.slug, parent.GetId(), row.GetId()}) }})
	}
	all = append(all, offer{"Attach a file", "Its worker gets it", open(sheetAttach)})
	for _, file := range t.GetAttachments() {
		all = append(all, offer{"Save " + flat(file.GetName()), "to this computer", func() { d.open(sheet{kind: sheetSave, task: t, paper: file}) }},
			offer{"Remove " + flat(file.GetName()), "", func() { d.acts.tear.Run(paper{board: d.slug, name: flat(file.GetName()), id: file.GetId()}) }})
	}
	all = append(all, offer{"Model", "What the next attempt runs on", open(sheetModel)}, offer{"Where it works", "The folder of the next attempt", open(sheetWorkspace)},
		offer{"What the worker is told", "Everything the card hands to it", open(sheetContext)}, offer{"The worker's log", "", open(sheetLog)}, offer{"Tell a chat app", "when the card is done or blocked", open(sheetTell)})
	if row.GetStatus() == statusArchived {
		all = append(all, offer{"Delete for good", "", func() { d.acts.remove.Run(at) }})
	} else {
		all = append(all, offer{"Archive", "It leaves the board", func() { d.acts.remove.Run(at) }})
	}
	return all
}

// linkCard has a card wait for another one.
var linkCard = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	l, row := state.Use(c, link.Current), p.row()
	add := link.Do(c, link.Act[string]{Name: "Wait for the card", Call: func(ctx context.Context, conn link.Conn, parent string) (link.Outcome, error) {
		done, err := kanbanv1connect.NewKanbanServiceClient(conn).Link(ctx, &kanbanv1.LinkRequest{Board: p.d.slug, Parent: parent, Child: row.GetId(), RequestId: request()})
		if err == nil {
			p.d.tasks.Reload()
			p.shut()
			say(l, "Wait for the card", true, warned(done.GetMessage()))
		}
		return link.Outcome{}, err
	}})
	now, _ := p.d.tasks.Value()
	var options []component.Choice[string]
	for _, t := range now.GetTasks() {
		if t.GetId() != row.GetId() && t.GetStatus() != statusArchived {
			options = append(options, choice(t.GetId(), flat(t.GetTitle()), p.d.label(t.GetStatus())))
		}
	}
	if len(options) == 0 {
		return frame("Wait for another card", p.shut, ui.Quiet("There is no other card on this board.", ui.Prose))
	}
	return dialog(dialogProps[string]{title: "Wait for another card", about: "“" + flat(row.GetTitle()) + "” starts once the other card is done.", yes: "Wait for it", start: options[0].Value, shut: p.shut, submit: add.Submit,
		fields: func(parent state.Binding[string]) element.Node { return pick("Card", "", true, parent, options) }})
})

// attachFile gives a card a file of this computer.
var attachFile = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	attach := link.Do(c, link.Act[string]{Name: "Attach the file", Call: func(ctx context.Context, conn link.Conn, path string) (link.Outcome, error) {
		path = home(path)
		content, err := os.ReadFile(path)
		switch {
		case err != nil:
			return link.Outcome{Tone: link.Broke, Said: "The file could not be read: " + safe(err.Error()) + "."}, nil
		case len(content) == 0:
			return link.Outcome{Tone: link.Broke, Said: safe(path) + " is empty."}, nil
		}
		_, err = kanbanv1connect.NewKanbanServiceClient(conn).Attach(ctx, &kanbanv1.AttachRequest{Board: p.d.slug, Id: p.row().GetId(), Name: filepath.Base(path), Content: content, RequestId: request()})
		if err == nil {
			p.d.tasks.Reload()
			p.shut()
		}
		return link.Outcome{}, err
	}})
	return dialog(dialogProps[string]{title: "Attach a file", about: "The board keeps a copy, and the worker of the card gets it.", yes: "Attach", shut: p.shut, submit: attach.Submit,
		fields: func(path state.Binding[string]) element.Node {
			return entry{label: "File on this computer", example: "~/notes/plan.md", first: true, needed: true}.draw(path)
		}})
})

// saveFile saves a file of a card to this computer.
func saveFile(p sheetProps) element.Node {
	name := filepath.Base(filepath.Clean("/" + strings.ReplaceAll(p.at.paper.GetName(), `\`, "/")))
	return dialog(dialogProps[string]{title: "Save " + p.at.paper.GetName(), yes: "Save", start: filepath.Join("~", name), shut: p.shut,
		submit: func(ctx context.Context, path string) error {
			if err := p.d.acts.save.Submit(ctx, paper{board: p.d.slug, name: flat(p.at.paper.GetName()), to: home(path), id: p.at.paper.GetId()}); err != nil {
				return err
			}
			p.shut()
			return nil
		},
		fields: func(path state.Binding[string]) element.Node {
			return entry{label: "File on this computer", hint: "A file that is there already is never replaced.", first: true, needed: true}.draw(path)
		}})
}

// engine is what the next attempt of a card runs on. A model is named by its provider and itself.
type engine struct{ model, effort string }

// between separates a provider from its model in the value of a choice.
const between = "\x00"

// modelOf chooses the model and the effort of a card's next attempt.
var modelOf = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	l, row := state.Use(c, link.Current), p.row()
	type offered struct {
		provider *providerv1.Provider
		models   []*providerv1.Model
	}
	offers := link.Load(c, func(ctx context.Context, conn link.Conn) ([]offered, error) {
		service := providerv1connect.NewProviderServiceClient(conn)
		listed, err := service.List(ctx, &providerv1.ListRequest{})
		if err != nil {
			return nil, err
		}
		var all []offered
		for _, provider := range listed.GetProviders() {
			if got, err := service.Models(ctx, &providerv1.ModelsRequest{Provider: provider.GetName(), Cached: true}); err == nil {
				all = append(all, offered{provider, got.GetDetails()})
			}
		}
		return all, nil
	})
	efforts := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*configv1.Option, error) {
		got, err := configv1connect.NewConfigServiceClient(conn).Get(ctx, &configv1.GetRequest{Key: "agent.reasoning_effort"})
		return got.GetSetting().GetOptions(), err
	})
	save := link.Do(c, link.Act[engine]{Name: "Change the model", Call: func(ctx context.Context, conn link.Conn, e engine) (link.Outcome, error) {
		provider, model, _ := strings.Cut(e.model, between)
		done, err := kanbanv1connect.NewKanbanServiceClient(conn).SetModel(ctx, &kanbanv1.SetModelRequest{Board: p.d.slug, Id: row.GetId(), Model: &model, Provider: &provider, Effort: &e.effort, RequestId: request()})
		if err == nil {
			p.d.tasks.Reload()
			p.shut()
			say(l, "Change the card", true, quiet(done.GetMessage()))
		}
		return link.Outcome{}, err
	}})
	return frame("The next attempt of “"+row.GetTitle()+"”", p.shut, ui.Show(offers, func(all []offered) element.Node {
		now := engine{effort: row.GetEffort()}
		models, seen := []component.Choice[string]{choice("", "The one of the profile", "")}, false
		if row.GetModel() != "" {
			now.model = row.GetProvider() + between + row.GetModel()
		}
		for _, o := range all {
			for _, m := range o.models {
				value := o.provider.GetName() + between + m.GetId()
				seen = seen || value == now.model
				models = append(models, choice(value, flat(m.GetId()), flat(cmp.Or(o.provider.GetDisplayName(), o.provider.GetName()))))
			}
		}
		if now.model != "" && !seen {
			models = append(models, choice(now.model, flat(row.GetModel()), flat(row.GetProvider())))
		}
		levels := []component.Choice[string]{choice("", "The one of the profile", "")}
		options, _ := efforts.Value()
		for _, o := range options {
			if o.GetValue() != "" {
				levels = append(levels, choice(o.GetValue(), o.GetTitle(), o.GetDescription()))
			}
		}
		return element.New(renderDialog[engine], dialogProps[engine]{yes: "Use it", start: now, shut: p.shut, submit: save.Submit, fields: func(e state.Binding[engine]) element.Node {
			return component.Col(component.Props{Gap: 1}, pick("Model", "", true, e.Field(func(e *engine) *string { return &e.model }), models),
				pick("Reasoning effort", "", false, e.Field(func(e *engine) *string { return &e.effort }), levels))
		}})
	}))
})

// ground is where the next attempt of a card works.
type ground struct{ kind, path, branch string }

// workspaceOf chooses the folder of a card's next attempt.
var workspaceOf = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	l, row := state.Use(c, link.Current), p.row()
	save := link.Do(c, link.Act[ground]{Name: "Change where it works", Call: func(ctx context.Context, conn link.Conn, g ground) (link.Outcome, error) {
		where := g.kind
		if path := strings.TrimSpace(g.path); path != "" && g.kind != "scratch" {
			where += ":" + path
		}
		if g.kind != "worktree" {
			g.branch = ""
		}
		done, err := kanbanv1connect.NewKanbanServiceClient(conn).SetWorkspace(ctx, &kanbanv1.SetWorkspaceRequest{Board: p.d.slug, Id: row.GetId(), Workspace: where, Branch: strings.TrimSpace(g.branch)})
		if err == nil {
			p.d.tasks.Reload()
			p.shut()
			say(l, "Change the card", true, quiet(done.GetMessage()))
		}
		return link.Outcome{}, err
	}})
	return dialog(dialogProps[ground]{title: "Where “" + row.GetTitle() + "” works", yes: "Work there", start: ground{cmp.Or(row.GetWorkspaceKind(), "scratch"), row.GetWorkspacePath(), row.GetBranch()}, shut: p.shut, submit: save.Submit,
		fields: func(g state.Binding[ground]) element.Node {
			var path, branch element.Node
			kind := g.Get().kind
			if kind != "scratch" {
				path = entry{label: "Folder on the server's computer", example: "/home/me/project", hint: "A full path. Empty takes the folder of the project."}.draw(g.Field(func(g *ground) *string { return &g.path }))
			}
			if kind == "worktree" {
				branch = entry{label: "Branch", hint: "Empty names one after the card."}.draw(g.Field(func(g *ground) *string { return &g.branch }))
			}
			return component.Col(component.Props{Gap: 1}, pick("Workspace", "", true, g.Field(func(g *ground) *string { return &g.kind }), []component.Choice[string]{
				choice("scratch", "A folder of its own", "Empty at the start, and gone with the card"), choice("worktree", "A worktree", "A checkout and a branch of its own"), choice("dir", "A folder that is there", "It works on the files themselves")}), path, branch)
		}})
})

func contextOf(p sheetProps) element.Node {
	slug, id := p.d.slug, p.row().GetId()
	return frame("What the worker is told", p.shut, reader(readerProps{label: "What the worker is told", keys: slug + "/" + id, none: "The card hands nothing to its worker.",
		read: func(ctx context.Context, conn link.Conn) (string, error) {
			got, err := kanbanv1connect.NewKanbanServiceClient(conn).Context(ctx, &kanbanv1.ContextRequest{Board: slug, Id: id})
			return got.GetText(), err
		}}))
}

// logRead is how much of the end of a worker's log is read, in bytes.
const logRead = 256 << 10

func logOf(p sheetProps) element.Node {
	slug, id := p.d.slug, p.row().GetId()
	return frame("The log of “"+p.row().GetTitle()+"”", p.shut, reader(readerProps{label: "The worker's log", keys: slug + "/" + id, live: p.row().GetLive(), none: "No worker wrote anything for this card.", read: logged(slug, id, logRead)}))
}

// logged reads the end of the log of a card's workers.
func logged(slug, id string, tail int64) func(context.Context, link.Conn) (string, error) {
	return func(ctx context.Context, conn link.Conn) (string, error) {
		got, err := kanbanv1connect.NewKanbanServiceClient(conn).Log(ctx, &kanbanv1.LogRequest{Board: slug, Id: id, Tail: tail})
		if connect.CodeOf(err) == connect.CodeNotFound {
			return "", nil // No worker ran yet, so there is no log.
		}
		text := got.GetText()
		if got.GetTruncated() {
			_, text, _ = strings.Cut(text, "\n") // The first line is cut somewhere.
			text = "Only the end shows.\n" + text
		}
		return text, err
	}
}

// tellApps says which chat apps hear when a card is done or blocked.
var tellApps = component.New(func(c *state.Ctx, p sheetProps) element.Node {
	slug, id := p.d.slug, p.row().GetId()
	homes := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*kanbanv1.HomeChannel, error) {
		got, err := kanbanv1connect.NewKanbanServiceClient(conn).HomeChannels(ctx, &kanbanv1.HomeChannelsRequest{Board: slug, Id: id})
		return got.GetChannels(), err
	}, slug, id)
	return frame("Who hears when this card is done or blocked", p.shut, ui.Show(homes, func(all []*kanbanv1.HomeChannel) element.Node {
		if len(all) == 0 {
			return ui.Quiet("No chat app has a home chat yet. Connect one under Messaging, and choose its home chat there.", ui.Prose)
		}
		offers := make([]offer, len(all))
		for i, home := range all {
			does := "Tell "
			if home.GetSubscribed() {
				does = "No longer tell "
			}
			offers[i] = offer{does + cmp.Or(flat(home.GetAppTitle()), home.GetApp()), "in " + flat(home.GetName()), func() { p.d.acts.tell.Run(notifying{slug, id, home.GetApp(), home.GetSubscribed()}) }}
		}
		return element.Node(offersOf(menuProps{"Chat apps", offers, p.shut}))
	}))
})

func offersOf(p menuProps) element.Node { return offers(p) }

// startCards starts the ready cards without waiting for the next pass, or says what would start and what holds the rest back.
func startCards(p sheetProps) element.Node {
	return menu("Start ready cards", p.shut, []offer{
		{"Start them now", "without waiting for the next look at the board", func() { p.d.acts.pass.Run(passing{board: p.d.slug}) }},
		{"Say what would start", "and why the others wait", func() { p.d.acts.pass.Run(passing{board: p.d.slug, dry: true}) }},
	})
}
