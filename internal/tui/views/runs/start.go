package runs

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	batchv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/batch/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// draft is the text entered in the batch form. An empty field uses the profile's setting.
type draft struct {
	Dataset, Name           string
	Provider, Model         string
	Effort, Speed           string
	Distribution            string
	Restricted              bool   // Every row gets the toolsets below instead of drawing them from a distribution
	Toolsets, Writable      string // One per line
	Workers, Size           string
	Turns, Samples, Retries string
	Timeout                 string // Duration, such as 10m
	Reasoning, Compress     string // Empty, switchOn or switchOff
	Instructions, Prefill   string
}

// Values for a choice that is on, off or left to the settings.
const (
	switchOn  = "on"
	switchOff = "off"
)

// options converts a draft to batch options, or returns an error that describes the invalid field.
func (d draft) options() (*batchv1.Options, error) {
	o := &batchv1.Options{
		Name: strings.TrimSpace(d.Name), Dataset: strings.TrimSpace(d.Dataset), Distribution: d.Distribution, Restricted: d.Restricted,
		Provider: strings.TrimSpace(d.Provider), Model: strings.TrimSpace(d.Model), Effort: strings.TrimSpace(d.Effort), Speed: d.Speed,
		Instructions: d.Instructions, Prefill: strings.TrimSpace(d.Prefill), Writable: lines(d.Writable),
	}
	if o.Dataset == "" {
		return nil, errors.New(kit.T("Choose the dataset first."))
	}
	if d.Restricted {
		o.Distribution, o.Toolsets = "", lines(d.Toolsets)
	}
	for _, n := range []struct {
		label, text string
		to          *int32
	}{
		{kit.T("Workers"), d.Workers, &o.Workers}, {kit.T("Rows per sub-batch"), d.Size, &o.BatchSize},
		{kit.T("Model calls per row"), d.Turns, &o.MaxTurns}, {kit.T("Rows to run"), d.Samples, &o.MaxSamples},
	} {
		value, err := whole(n.label, n.text)
		if err != nil {
			return nil, err
		}
		*n.to = value
	}
	if strings.TrimSpace(d.Retries) != "" {
		value, err := whole(kit.T("Retries"), d.Retries)
		if err != nil {
			return nil, err
		}
		o.Retries = proto.Int32(value)
	}
	if text := strings.ReplaceAll(d.Timeout, " ", ""); text != "" {
		limit, err := time.ParseDuration(text)
		if err != nil || limit < time.Second || limit.Seconds() > math.MaxInt32 {
			return nil, errors.New(kit.T("%s: enter a duration, such as 90s, 10m or 2h.", kit.T("Time limit per row")))
		}
		o.RowTimeout = int32(limit / time.Second)
	}
	if d.Reasoning != "" {
		o.RequireReasoning = proto.Bool(d.Reasoning == switchOn)
	}
	if d.Compress != "" {
		o.Compress = proto.Bool(d.Compress == switchOn)
	}
	return o, nil
}

// whole parses a number from the form. Empty text returns zero, which means the setting applies.
func whole(label, text string) (int32, error) {
	if text = strings.TrimSpace(text); text == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(text, 10, 32)
	if err != nil || n < 0 {
		return 0, errors.New(kit.T("%s: enter a whole number, such as 10.", label))
	}
	return int32(n), nil
}

// lines returns a text's non-empty lines.
func lines(text string) []string {
	var all []string
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			all = append(all, line)
		}
	}
	return all
}

// addLine adds a line to a text unless the text already has it.
func addLine(text, line string) string {
	all := lines(text)
	if !oneOf(line, all...) {
		all = append(all, line)
	}
	return strings.Join(all, "\n")
}

// starterProps are the props of starter.
type starterProps struct {
	from   draft
	done   func(name string) // Called with the started batch's name
	cancel func()            // Called when the user leaves without starting a batch
}

// starter is the form for starting a batch. Empty fields use the profile's settings, which show as placeholders.
var starter = component.New(func(c *state.Ctx, props starterProps) element.Node {
	env := kit.Use(c)
	options := useStartOptions(c)
	sets := kit.UseQuery(c, func(ctx context.Context) (*toolsv1.ListResponse, error) {
		return toolsv1connect.NewToolServiceClient(env.Conn()).List(ctx, &toolsv1.ListRequest{})
	})
	value := state.UseBinding(c, state.Default(props.from))
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	// Only a form that is still open moves on to the batch. After the user has left the form, there is nothing to close.
	shows := state.UseMemo(c, func() *atomic.Bool { return new(atomic.Bool) }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		shows.Store(true)
		return func() { shows.Store(false) }
	}, state.OnMount)

	start := kit.Action{Label: kit.T("Start"), Key: "ctrl+s", Global: true, Primary: true, Disabled: busy, Do: func() {
		send, err := value.Get().options()
		if err != nil {
			setFailed(err.Error())
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			answer, err := batchClient(env).Start(env.Life(), &batchv1.StartRequest{Options: send, RequestId: uuid.NewString()})
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			env.Done(kit.T("The batch %s has started", answer.GetJob().GetId()))
			if shows.Load() {
				props.done(answer.GetJob().GetId())
			}
		}()
	}}
	cancel := kit.Action{Label: kit.T("Cancel"), Do: props.cancel}
	if value.Get() != props.from {
		cancel.Confirm = kit.T("Leave the form? Your changes will be lost.")
	}
	var problem element.Node
	switch {
	case busy:
		problem = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Starting the batch")}})
	case failed != "":
		problem = kit.Banner(style.Danger, failed)
	case options.Err != nil:
		problem = kit.Banner(style.Warning, kit.Said(options.Err))
	}
	f := startForm{env: env, value: value, options: options.Value, sets: sets.Value.GetSets(),
		here: icebath.SameComputer(env.Client.Reach().Server)}
	return kit.Body(kit.BodyProps{
		About: kit.T("The agent runs once for each prompt in the dataset, and writes to the batch's folders without asking. " +
			"Fields you leave empty use your settings."),
		Group: kit.T("New batch"), Actions: []kit.Action{start, cancel},
	},
		problem,
		component.Col(component.Props{Key: "fields", Style: kit.Fill}, kit.Tabs("",
			kit.Tab{ID: "data", Label: kit.T("Dataset"), Content: scroll(f.data()...)},
			kit.Tab{ID: "model", Label: kit.T("Model"), Content: scroll(f.model()...)},
			kit.Tab{ID: "tools", Label: kit.T("Tools"), Content: scroll(f.tools()...)},
			kit.Tab{ID: "limits", Label: kit.T("Limits"), Content: scroll(f.limits()...)},
			kit.Tab{ID: "output", Label: kit.T("Trajectories"), Content: scroll(f.output()...)},
		)),
	)
})

// startForm builds the controls for starter.
type startForm struct {
	env     *kit.Env
	value   state.Binding[draft]
	options *batchv1.StartOptionsResponse // Nil until they have loaded
	sets    []*toolsv1.Set                // The profile's toolsets
	here    bool                          // The server runs on this computer, so files can be chosen here
}

// text returns an input for a text field in the draft. The place is its placeholder.
func (f startForm) text(label, hint, place string, at func(*draft) *string) element.Node {
	return component.Input(component.InputProps{TextField: component.TextField{
		Field: component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: f.value.Field(at)}, Placeholder: place,
	}})
}

// area returns a multi-line input for a text field in the draft. If add is not nil, a button next to the input offers entries to add.
func (f startForm) area(label, hint, place string, at func(*draft) *string, add func(state.Binding[string])) element.Node {
	value := f.value.Field(at)
	var button element.Node
	if add != nil {
		button = component.Button(component.ButtonProps{Props: component.Props{
			Label: kit.T("Add"), Tooltip: label, Listeners: kit.OnClick(func() { add(value) }),
			Style: style.Style{Height: 1, FlexShrink: style.Off, Margin: style.Edges{Top: 1}},
		}})
	}
	return component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
		component.TextArea(component.TextAreaProps{Rows: 3, MaxRows: 10, TextField: component.TextField{
			Field: component.Field[string]{Props: component.Props{Label: label, Style: kit.Fill}, Hint: hint, Value: value}, Placeholder: place,
		}}), button)
}

// choose returns a list of options for a text field in the draft.
func (f startForm) choose(label, hint string, at func(*draft) *string, options ...component.Choice[string]) element.Node {
	return component.Select(component.SelectProps[string]{
		Field:   component.Field[string]{Props: component.Props{Label: label}, Hint: hint, Value: f.value.Field(at)},
		Choices: component.Choices[string]{Options: options, Filter: component.Filter{Show: len(options) > 10}},
	})
}

// option returns an option for choose.
func option(value, label, about string) component.Choice[string] {
	return component.Choice[string]{Item: component.Item{ID: kit.Or(value, "default"), Label: label, Description: about}, Value: value}
}

// file returns an input for a file path on the server's computer. If the server runs on this computer, a button opens a file picker.
func (f startForm) file(label, hint, place string, at func(*draft) *string, extensions ...string) element.Node {
	value := f.value.Field(at)
	if !f.here {
		return withPick(label, hint, place, value, nil)
	}
	return withPick(label, hint, place, value, func() {
		f.env.PickFile(kit.FilePick{Title: label, Extensions: extensions, Pick: func(_ context.Context, path string) error {
			value.Set(path)
			return nil
		}})
	})
}

// pick returns a text field with a button that opens a server picker.
func (f startForm) pick(label, hint, picks string, at func(*draft) *string, taken func(*configv1.Option)) element.Node {
	value := f.value.Field(at)
	return withPick(label, hint, "", value, func() {
		f.env.PickOption(kit.OptionPick{Title: label, Picks: picks, Pick: func(_ context.Context, o *configv1.Option) error {
			value.Set(o.GetValue())
			if taken != nil {
				taken(o)
			}
			return nil
		}})
	})
}

// asSet returns the label for the choice that uses the settings, including the current value if it is known.
func asSet(now string) string {
	if now == "" {
		return kit.T("Use the setting")
	}
	return kit.T("Use the setting (%s)", now)
}

// onOff returns the choices on, off and the current setting. The now argument is the current setting's value.
func (f startForm) onOff(now bool) []component.Choice[string] {
	set := ""
	switch {
	case f.options == nil:
	case now:
		set = kit.T("on")
	default:
		set = kit.T("off")
	}
	return []component.Choice[string]{option("", asSet(set), ""), option(switchOn, kit.T("On"), ""), option(switchOff, kit.T("Off"), "")}
}

// data returns the controls for the batch's dataset.
func (f startForm) data() []element.Node {
	hint := kit.T("A file on the server's computer with one JSON object per line, each with a \"prompt\".")
	return []element.Node{
		f.file(kit.T("Dataset"), hint, "~/prompts.jsonl", func(d *draft) *string { return &d.Dataset }, ".jsonl", ".json"),
		f.text(kit.T("Name"), kit.T("Up to 64 letters, digits, dots, dashes and underscores. The default is the file name."), "",
			func(d *draft) *string { return &d.Name }),
		f.text(kit.T("Rows to run"), kit.T("Only this many rows from the start of the file, such as 5 for a trial. Leave it empty to run all rows."), kit.T("All"),
			func(d *draft) *string { return &d.Samples }),
	}
}

// model returns the controls for the model that answers the prompts.
func (f startForm) model() []element.Node {
	set := words(f.options.GetDefaults().GetSpeed())
	return []element.Node{
		f.pick(kit.T("Model"), kit.T("Leave it empty to use the profile's default model."), "model", func(d *draft) *string { return &d.Model },
			func(o *configv1.Option) {
				// The server returns a model's provider as a settings value, which can be in quotes.
				for key, provider := range o.GetSets() {
					if strings.HasSuffix(key, "provider") {
						f.value.Field(func(d *draft) *string { return &d.Provider }).Set(strings.Trim(provider, `"'`))
					}
				}
			}),
		f.pick(kit.T("Provider"), kit.T("Leave it empty to use the profile's default provider."), "provider",
			func(d *draft) *string { return &d.Provider }, nil),
		f.pick(kit.T("Effort"), kit.T("How much the model thinks. Leave it empty to use the default."), "effort",
			func(d *draft) *string { return &d.Effort }, nil),
		f.choose(kit.T("Speed"), kit.T("How fast the provider answers, if it offers a choice. Slower answers can cost less."),
			func(d *draft) *string { return &d.Speed },
			option("", asSet(set), ""), option("normal", kit.T("Normal"), ""), option("slow", kit.T("Slow"), ""),
			option("fast", kit.T("Fast"), ""), option("ultrafast", kit.T("Ultrafast"), "")),
		f.area(kit.T("Instructions"), kit.T("Extra instructions for the agent with each prompt. The trajectories do not include them."), "",
			func(d *draft) *string { return &d.Instructions }, nil),
		f.file(kit.T("Opening messages"), kit.T("A JSON file on the server's computer with messages to put at the start of every model call."), "",
			func(d *draft) *string { return &d.Prefill }, ".json"),
	}
}

// tools returns the controls for the rows' tools and writable folders.
func (f startForm) tools() []element.Node {
	ways := []component.Choice[string]{option("", asSet(f.options.GetDefaults().GetDistribution()), "")}
	for _, d := range f.options.GetDistributions() {
		ways = append(ways, option(d.GetName(), d.GetName(), d.GetDescription()))
	}
	all := []element.Node{component.Switch(component.ToggleProps{Field: component.Field[bool]{
		Props: component.Props{Label: kit.T("The same tools for every row")},
		Hint:  kit.T("When this is off, each row's tools are drawn at random from a distribution."),
		Value: f.value.Field(func(d *draft) *bool { return &d.Restricted }),
	}})}
	if f.value.Get().Restricted {
		known := make([]kit.Choice, len(f.sets))
		for i, s := range f.sets {
			known[i] = kit.Choice{Value: s.GetName(), Label: s.GetTitle(), About: s.GetAbout()}
		}
		all = append(all, f.area(kit.T("Toolsets"), kit.T("If you leave this empty, rows run without tools."), kit.T("One per line"),
			func(d *draft) *string { return &d.Toolsets }, func(value state.Binding[string]) {
				f.env.Choose(kit.Choosing{Title: kit.T("Toolsets"), Options: known, Custom: true, Pick: func(_ context.Context, name string) error {
					value.Update(func(now string) string { return addLine(now, name) })
					return nil
				}})
			}))
	} else {
		all = append(all, f.choose(kit.T("Distribution"), "", func(d *draft) *string { return &d.Distribution }, ways...))
	}
	var folder func(state.Binding[string])
	if f.here {
		folder = func(value state.Binding[string]) {
			f.env.PickFile(kit.FilePick{Title: kit.T("Folder"), Folder: true, Pick: func(_ context.Context, path string) error {
				value.Update(func(now string) string { return addLine(now, path) })
				return nil
			}})
		}
	}
	return append(all, f.area(kit.T("Writable folders"),
		kit.T("Folders on the server's computer where rows can write without asking, in addition to their own folders."), kit.T("One per line"),
		func(d *draft) *string { return &d.Writable }, folder))
}

// limits returns the controls for parallel work, time limits and retries.
func (f startForm) limits() []element.Node {
	set := f.options.GetDefaults()
	place := func(n int32) string {
		if f.options == nil {
			return ""
		}
		return kit.Number(n)
	}
	longest := kit.T("No limit")
	if set.GetRowTimeout() > 0 {
		longest = kit.Span(time.Duration(set.GetRowTimeout()) * time.Second)
	}
	return []element.Node{
		f.text(kit.T("Workers"), kit.T("How many sub-batches run at the same time."), place(set.GetWorkers()), func(d *draft) *string { return &d.Workers }),
		f.text(kit.T("Rows per sub-batch"), kit.T("A worker runs the rows in a sub-batch one after another."), place(set.GetBatchSize()),
			func(d *draft) *string { return &d.Size }),
		f.text(kit.T("Model calls per row"), kit.T("A row ends after this many model calls."), place(set.GetMaxTurns()), func(d *draft) *string { return &d.Turns }),
		f.text(kit.T("Time limit per row"), kit.T("A row fails after this time, such as 10m."), longest, func(d *draft) *string { return &d.Timeout }),
		f.text(kit.T("Retries"), kit.T("How many times to retry a failed row."), place(set.GetRetries()), func(d *draft) *string { return &d.Retries }),
	}
}

// output returns the controls for the batch's trajectories.
func (f startForm) output() []element.Node {
	set := f.options.GetDefaults()
	return []element.Node{
		f.choose(kit.T("Require reasoning"), kit.T("Leaves out rows where no reply shows the model's reasoning."),
			func(d *draft) *string { return &d.Reasoning }, f.onOff(set.GetRequireReasoning())...),
		f.choose(kit.T("Compress at the end"), kit.T("Shortens the trajectories to the size in the trajectory settings."),
			func(d *draft) *string { return &d.Compress }, f.onOff(set.GetCompress())...),
	}
}
