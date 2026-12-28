package cron

import (
	"context"
	"strings"
	"sync/atomic"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// editorProps are the props for editor.
type editorProps struct {
	job    *cronv1.Job           // Job to change. Nil means a new job.
	start  draft                 // Initial values for a new job
	done   func(job *cronv1.Job) // Called with the saved job
	cancel func()                // Called to leave without saving
}

// editor creates or changes a job. It sends only the changed fields.
var editor = component.New(func(c *state.Ctx, props editorProps) element.Node {
	env := kit.Use(c)
	creating := props.job == nil
	// The job can change on the server while the editor is open, so the user's changes are compared with the values from when it opened.
	was := state.UseMemo(c, func() draft {
		if creating {
			return draft{}
		}
		return draftOf(props.job)
	}, state.OnMount)
	start := was
	if creating {
		start = props.start
	}
	job := state.UseBinding(c, state.Default(start))
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	others := kit.UseQuery(c, func(ctx context.Context) (*cronv1.ListResponse, error) {
		return service(env).List(ctx, &cronv1.ListRequest{})
	})
	// A save can finish after the user has left the editor. In that case there is nothing to close, so done is not called.
	shows := state.UseMemo(c, func() *atomic.Bool { return new(atomic.Bool) }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		shows.Store(true)
		return func() { shows.Store(false) }
	}, state.OnMount)
	d := job.Get()
	send, wrong := d.changes(was, creating)

	save := kit.Action{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Disabled: busy, Do: func() {
		if wrong != nil {
			setFailed(wrong.Error())
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			answer, err := service(env).Save(env.Life(), &cronv1.SaveRequest{
				Id: props.job.GetId(), Changes: send, RequestId: uuid.NewString(),
			})
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			told(env, kit.T("%s is saved", answer.GetJob().GetTitle()), answer.GetNotices())
			if shows.Load() {
				props.done(answer.GetJob())
			}
		}()
	}}
	cancel := kit.Action{Label: kit.T("Cancel"), Do: props.cancel}
	if wrong != nil || len(kit.JSON(send)) > len("{}") {
		cancel.Confirm = kit.T("Leave the editor? Your changes will not be saved.")
		cancel.Do = nil
		cancel.Run = func(context.Context) error {
			props.cancel()
			return nil
		}
	}
	var problem element.Node
	switch {
	case busy:
		problem = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Saving")}})
	case failed != "":
		problem = kit.Banner(style.Danger, failed)
	}
	e := form{env: env, job: job, id: props.job.GetId(), creating: creating, was: props.job,
		unchanged: !creating && d.Schedule == was.Schedule && (d.Zone == was.Zone || props.job.GetKind() == "once")}
	return kit.Body(kit.BodyProps{Group: kit.T("Job editor"), Actions: []kit.Action{save, cancel}},
		problem,
		// The key keeps the selected tab when a problem appears above the tabs.
		component.Col(component.Props{Key: "fields", Style: kit.Fill}, kit.Tabs("",
			kit.Tab{ID: "task", Label: kit.T("Task"), Content: scroll(e.task()...)},
			kit.Tab{ID: "delivery", Label: kit.T("Delivery"), Content: scroll(e.delivery()...)},
			kit.Tab{ID: "model", Label: kit.T("Model"), Content: scroll(e.model()...)},
			kit.Tab{ID: "context", Label: kit.T("Context"), Content: contextTab(contextProps{form: e, jobs: others.Value.GetJobs()})},
			kit.Tab{ID: "script", Label: kit.T("Script"), Content: scroll(e.script()...)},
			kit.Tab{ID: "access", Label: kit.T("Access"), Content: accessTab(e)},
			kit.Tab{ID: "rules", Label: kit.T("Rules"), Content: scroll(e.rules()...)},
		)),
	)
})

// form builds the editor's inputs.
type form struct {
	env       *kit.Env
	job       state.Binding[draft]
	id        string      // The job's ID, empty when creating
	creating  bool        // Whether the job is new
	unchanged bool        // Whether the schedule is the same as the saved job's schedule
	was       *cronv1.Job // The saved job, nil when creating
}

// text returns a text field for a draft value.
func (f form) text(label, hint, place string, at func(*draft) *string) element.Node {
	return component.Input(component.InputProps{TextField: component.TextField{
		Field:       component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: f.job.Field(at)},
		Placeholder: place,
	}})
}

// lines returns a text area for a draft value with several lines.
func (f form) lines(label, hint string, rows int, at func(*draft) *string) element.Node {
	return component.TextArea(component.TextAreaProps{TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: f.job.Field(at)},
	}, Rows: rows, MaxRows: 12})
}

// toggle returns a switch for a draft value.
func (f form) toggle(label, hint string, at func(*draft) *bool) element.Node {
	return component.Switch(component.ToggleProps{Field: component.Field[bool]{
		Props: component.Props{Label: label}, Hint: hint, Value: f.job.Field(at),
	}})
}

// option is a value in a choose list.
type option struct{ value, label string }

// choose returns a list of options for a draft value.
func (f form) choose(label, hint string, at func(*draft) *string, options ...option) element.Node {
	choices := make([]component.Choice[string], len(options))
	for i, o := range options {
		choices[i] = component.Choice[string]{Item: component.Item{ID: kit.Or(o.value, "default"), Label: o.label}, Value: o.value}
	}
	return component.Select(component.SelectProps[string]{
		Field:   component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: f.job.Field(at)},
		Choices: component.Choices[string]{Options: choices},
	})
}

// pick returns a text field with a button that opens a server picker's choices.
func (f form) pick(label, hint, picks, key string, at func(*draft) *string, taken func(*configv1.Option)) element.Node {
	value := f.job.Field(at)
	return withPick(label, hint, value, func() {
		f.env.PickOption(kit.OptionPick{Title: label, Picks: picks, Key: key, Pick: func(_ context.Context, o *configv1.Option) error {
			value.Set(o.GetValue())
			if taken != nil {
				taken(o)
			}
			return nil
		}})
	})
}

// deliverField edits delivery addresses. Choosing an address in the picker adds it to the list.
func deliverField(env *kit.Env, label, hint string, value state.Binding[string]) element.Node {
	return withPick(label, hint, value, func() {
		env.PickOption(kit.OptionPick{Title: label, Picks: "deliver", Pick: func(_ context.Context, o *configv1.Option) error {
			value.Update(func(now string) string {
				var all []string
				for _, address := range strings.Split(now, ",") {
					if address = strings.TrimSpace(address); address != "" && address != o.GetValue() {
						all = append(all, address)
					}
				}
				return strings.Join(append(all, o.GetValue()), ", ")
			})
			return nil
		}})
	})
}

// task returns the inputs for the job's prompt and schedule.
func (f form) task() []element.Node {
	d := f.job.Get()
	var next element.Node
	if f.unchanged {
		next = kit.Facts(runFacts(f.was)[:2]...)
	} else {
		next = preview(previewProps{schedule: d.Schedule, zone: d.Zone, job: f.id})
	}
	all := []element.Node{
		f.text(kit.T("Name"), kit.T("Leave empty to use the start of the prompt."), "",
			func(d *draft) *string { return &d.Name }),
		f.lines(kit.T("Prompt"), kit.T("Tell the agent what to do in each run. It cannot see this chat, so include everything it needs."), 4,
			func(d *draft) *string { return &d.Prompt }),
		f.text(kit.T("Schedule"), scheduleForms(), "every 2h", func(d *draft) *string { return &d.Schedule }),
		next,
		zoneField(f.env, f.job.Field(func(d *draft) *string { return &d.Zone })),
	}
	if f.creating {
		all = append(all, f.toggle(kit.T("Start paused"), kit.T("The job waits until you resume it."),
			func(d *draft) *bool { return &d.Paused }))
		if d.Paused {
			all = append(all, f.text(kit.T("Reason"), kit.T("A note about why the job is paused."), "",
				func(d *draft) *string { return &d.PausedReason }))
		}
	}
	return all
}

// delivery returns the inputs for where the results go.
func (f form) delivery() []element.Node {
	settings := []option{{"", kit.T("Same as in the settings")}, {"on", kit.T("On")}, {"off", kit.T("Off")}}
	return []element.Node{
		deliverField(f.env, kit.T("Deliver to"),
			kit.T("Places separated by commas. If a place ends in a colon, add the rest, such as a chat. If you leave this empty, a new job sends a notice."),
			f.job.Field(func(d *draft) *string { return &d.Deliver })),
		deliverField(f.env, kit.T("Report failures to"), kit.T("Leave empty to send failures to the same place as the results."),
			f.job.Field(func(d *draft) *string { return &d.FailureDeliver })),
		f.choose(kit.T("Heading"), kit.T("Whether each result starts with the job's name."),
			func(d *draft) *string { return &d.Wrap }, settings...),
		f.choose(kit.T("Join the chat"),
			kit.T("Whether the result joins the conversation in the chat that receives it, so that a reply can continue from it."),
			func(d *draft) *string { return &d.Mirror }, settings...),
	}
}

// model returns the inputs for the job's model, provider, effort and speed.
func (f form) model() []element.Node {
	uses := []option{
		{modelFollow, kit.T("The jobs model, even when it changes")},
		{modelKeep, kit.T("Today's main model, even if the main model changes later")},
		{modelOwn, kit.T("A specific model")},
	}
	all := []element.Node{f.choose(kit.T("Model to use"), "", func(d *draft) *string { return &d.Uses }, uses...)}
	if f.job.Get().Uses == modelOwn {
		all = append(all,
			f.pick(kit.T("Model"), kit.T("Choosing a model from the list also sets the provider."), "model", "cron.model",
				func(d *draft) *string { return &d.Model }, func(o *configv1.Option) {
					// The server sends the model's provider as a settings value, which can be in quotes.
					if provider := strings.Trim(o.GetSets()["cron.model_provider"], `"'`); provider != "" {
						f.job.Field(func(d *draft) *string { return &d.Provider }).Set(provider)
					}
				}),
			f.pick(kit.T("Provider"), kit.T("Leave empty to use the main provider."), "provider", "",
				func(d *draft) *string { return &d.Provider }, nil))
	}
	return append(all,
		f.pick(kit.T("Effort"), kit.T("How much the model thinks. Leave empty to use the default."), "effort", "",
			func(d *draft) *string { return &d.Effort }, nil),
		f.choose(kit.T("Speed"), kit.T("How fast the provider answers, if it offers a choice of speeds."), func(d *draft) *string { return &d.Speed },
			option{"", kit.T("Same as in the settings")}, option{"normal", speedWords("normal")}, option{"slow", speedWords("slow")},
			option{"fast", speedWords("fast")}, option{"ultrafast", speedWords("ultrafast")}))
}

// listField edits a list with one item per line. If add is set, a button beside the list calls it.
func (f form) listField(label, hint string, at func(*draft) *string, add func(value state.Binding[string])) element.Node {
	value := f.job.Field(at)
	var button element.Node
	if add != nil {
		button = component.Button(component.ButtonProps{Props: component.Props{
			Label: kit.T("Add"), Tooltip: label, Listeners: kit.OnClick(func() { add(value) }),
			Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
		}})
	}
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
		component.TextArea(component.TextAreaProps{Rows: 2, MaxRows: 8, TextField: component.TextField{
			Field:       component.Field[string]{Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value},
			Placeholder: kit.T("One per line"),
		}}), button)
}

// offer returns an add function for listField that lets the user choose from options.
func (f form) offer(title string, options []kit.Choice) func(state.Binding[string]) {
	return func(value state.Binding[string]) {
		f.env.Choose(kit.Choosing{Title: title, Options: options, Custom: true, Pick: func(_ context.Context, picked string) error {
			value.Update(func(now string) string { return addLine(now, picked) })
			return nil
		}})
	}
}

// contextProps are the props for contextTab.
type contextProps struct {
	form form
	jobs []*cronv1.Job // The profile's jobs
}

// contextTab shows the inputs for the context that each run gets in addition to its prompt.
var contextTab = component.New(func(c *state.Ctx, props contextProps) element.Node {
	f := props.form
	skills := kit.UseQuery(c, func(ctx context.Context) (*skillsv1.ListResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(f.env.Conn()).List(ctx, &skillsv1.ListRequest{})
	})
	known := make([]kit.Choice, 0, len(skills.Value.GetSkills()))
	for _, s := range skills.Value.GetSkills() {
		known = append(known, kit.Choice{Value: s.GetName(), About: s.GetDescription()})
	}
	from := f.job.Field(func(d *draft) *[]string { return &d.From })
	var options []component.Choice[string]
	listed := map[string]bool{}
	for _, j := range props.jobs {
		if j.GetId() != f.id {
			listed[j.GetId()] = true
			options = append(options, component.Choice[string]{
				Item: component.Item{ID: j.GetId(), Label: j.GetTitle(), Description: j.GetSchedule()}, Value: j.GetId(),
			})
		}
	}
	for _, id := range from.Get() {
		if !listed[id] {
			options = append(options, component.Choice[string]{Item: component.Item{Label: id}, Value: id})
		}
	}
	var reads element.Node = kit.Quiet(kit.T("Once you have other jobs, this job can read their latest answers."))
	if len(options) > 0 {
		reads = component.MultiSelect(component.MultiSelectProps[string]{
			Field: component.Field[[]string]{
				Props: component.Props{Label: kit.T("Read other jobs"), Style: style.Style{MaxHeight: 10}},
				Hint:  kit.T("Each run starts with these jobs' latest answers."), Value: from,
			},
			Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: len(options) > 8}},
		})
	}
	return scroll(
		f.listField(kit.T("Skills"), kit.T("Each run loads these skills, in this order."), func(d *draft) *string { return &d.Skills },
			f.offer(kit.T("Skills"), known)),
		f.toggle(kit.T("Read the previous answer"), kit.T("Each run can see the previous run's answer, so it can tell what is new."),
			func(d *draft) *bool { return &d.Continuity }),
		f.toggle(kit.T("One chat for all runs"),
			kit.T("All runs share one chat, and you can open it and send messages. Otherwise, each run has its own chat."),
			func(d *draft) *bool { return &d.Attach }),
		reads,
	)
})

// script returns the inputs for programs that run before the agent or instead of it.
func (f form) script() []element.Node {
	all := []element.Node{
		f.text(kit.T("Script"), kit.T("A file in the profile's scripts folder. It runs before each run, and the agent reads its output."), "",
			func(d *draft) *string { return &d.Script }),
		f.text(kit.T("Interpreter"), kit.T("The program that runs the script. You need this only if the file extension does not make it clear."), "",
			func(d *draft) *string { return &d.Interpreter }),
		f.toggle(kit.T("Script only"), kit.T("Delivers the script's output without running the agent."), func(d *draft) *bool { return &d.NoAgent }),
		f.text(kit.T("Watch"), kit.T("A web address or a script. The agent runs only when the page or the script's output has changed."), "",
			func(d *draft) *string { return &d.Monitor }),
		f.lines(kit.T("Keep only items that"),
			kit.T("A rule in plain words for scoring the items in the script's output. Leave empty to keep every item."), 2,
			func(d *draft) *string { return &d.Criteria }),
	}
	if f.job.Get().Criteria != "" {
		all = append(all,
			f.text(kit.T("Lowest score"), kit.T("From 0 to 10. Items with a lower score are dropped. Leave empty to use 7."), "7",
				func(d *draft) *string { return &d.Threshold }),
			f.choose(kit.T("Item format"), "", func(d *draft) *string { return &d.ItemFormat },
				option{"", kit.T("Default")}, option{"text", kit.T("Text")}, option{"json", "JSON"}))
	}
	return all
}

// accessTab shows the inputs for the tools and folders available to a run.
var accessTab = component.New(func(c *state.Ctx, f form) element.Node {
	sets := kit.UseQuery(c, func(ctx context.Context) (*toolsv1.ListResponse, error) {
		return toolsv1connect.NewToolServiceClient(f.env.Conn()).List(ctx, &toolsv1.ListRequest{})
	})
	known := make([]kit.Choice, 0, len(sets.Value.GetSets()))
	for _, s := range sets.Value.GetSets() {
		known = append(known, kit.Choice{Value: s.GetName(), Label: s.GetTitle(), About: s.GetAbout()})
	}
	// The folders are on the server's computer, so the file picker is offered only when the server runs on this computer.
	here := icebath.SameComputer(f.env.Client.Reach().Server)
	folder := f.job.Field(func(d *draft) *string { return &d.Folder })
	hint := kit.T("The full path to a folder on the server's computer. Leave empty to start runs in the profile's folder.")
	start := f.text(kit.T("Folder"), hint, "", func(d *draft) *string { return &d.Folder })
	var more func(state.Binding[string])
	if here {
		start = withPick(kit.T("Folder"), hint, folder, func() {
			f.env.PickFile(kit.FilePick{Title: kit.T("Folder"), Folder: true, Pick: func(_ context.Context, path string) error {
				folder.Set(path)
				return nil
			}})
		})
		more = func(value state.Binding[string]) {
			f.env.PickFile(kit.FilePick{Title: kit.T("Folder"), Folder: true, Pick: func(_ context.Context, path string) error {
				value.Update(func(now string) string { return addLine(now, path) })
				return nil
			}})
		}
	}
	all := []element.Node{f.toggle(kit.T("Limit the tools"),
		kit.T("Runs can use only the toolsets listed below. If the list is empty, runs cannot use any tools."),
		func(d *draft) *bool { return &d.Restricted })}
	if f.job.Get().Restricted {
		all = append(all, f.listField(kit.T("Toolsets"), "", func(d *draft) *string { return &d.Toolsets }, f.offer(kit.T("Toolsets"), known)))
	}
	return scroll(append(all, start,
		f.listField(kit.T("May write to"), kit.T("Folders that runs can write to without asking, in addition to their own folder."),
			func(d *draft) *string { return &d.Writable }, more))...)
})

// rules returns the inputs for how often and how long the job runs.
func (f form) rules() []element.Node {
	return []element.Node{
		f.text(kit.T("Number of runs"),
			kit.T("The job is completed after this many runs. If you leave this empty, the job keeps repeating, or runs once if its schedule is a single time."), "",
			func(d *draft) *string { return &d.Times }),
		f.text(kit.T("Longest run"), kit.T("A run is stopped after this time, such as 30m. Leave empty for no limit."), "",
			func(d *draft) *string { return &d.Limit }),
		f.choose(kit.T("Missed runs"), kit.T("How to handle runs that came due while icebath was not running."),
			func(d *draft) *string { return &d.MissedRuns },
			option{"", kit.T("Same as in the settings")}, option{"run", kit.T("Run once, late")}, option{"skip", kit.T("Skip")}),
		f.text(kit.T("Late start"), kit.T("How late a run can still start, such as 10m. Leave empty to use the default."), "",
			func(d *draft) *string { return &d.Grace }),
	}
}
