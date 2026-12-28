package storage

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// summaryModel is the setting for the model that writes the summaries.
const summaryModel = "auxiliary.trajectory_summary.model"

// compressProps are the props of compressForm.
type compressProps struct {
	t     *training
	start *trajectoriesv1.CompressOptions
	shut  func()
}

// askCompress asks how to compress trajectories, starts the job and opens its page.
func (t *training) askCompress(env *kit.Env, start *trajectoriesv1.CompressOptions) {
	env.Dialog(kit.Dialog{Title: kit.T("Compress trajectories"), Width: 88, Body: func(shut func()) element.Node {
		return compressForm(compressProps{t: t, start: start, shut: shut})
	}})
}

// compressDraft has the options exactly as typed.
type compressDraft struct {
	input, output, tokenizer, model string
	target, summary, sample, seed   string
	dry                             bool
}

// options parses the draft. The error describes an invalid field.
func (d compressDraft) options(env *kit.Env) (*trajectoriesv1.CompressOptions, error) {
	o := &trajectoriesv1.CompressOptions{
		Input: serverPath(env, d.input), Output: serverPath(env, d.output), Tokenizer: strings.TrimSpace(d.tokenizer),
		Model: strings.TrimSpace(d.model), Dry: d.dry,
	}
	if o.GetInput() == "" {
		return nil, errors.New(kit.T("Enter the file or folder to compress."))
	}
	var failed error
	whole := func(typed, label string, bits int) int64 {
		if typed = strings.TrimSpace(typed); typed == "" {
			return 0
		}
		n, err := strconv.ParseInt(typed, 10, bits)
		if err != nil {
			failed = errors.New(kit.T("\"%s\" must be a whole number.", label))
		}
		return n
	}
	o.Target, o.Summary = int32(whole(d.target, kit.T("Maximum tokens"), 32)), int32(whole(d.summary, kit.T("Summary tokens"), 32))
	o.Seed = whole(d.seed, kit.T("Random seed"), 64)
	if typed := strings.TrimSuffix(strings.TrimSpace(d.sample), "%"); typed != "" {
		share, err := strconv.ParseFloat(typed, 64)
		if err != nil {
			failed = errors.New(kit.T("\"%s\" must be a number from 0 to 100.", kit.T("Percentage to use")))
		}
		o.Sample = share
	}
	return o, failed
}

// shownNumber returns a number as text to edit, or an empty string when it is zero.
func shownNumber(n int64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

// compressForm asks for a compression's options. Empty fields use the profile's settings, which show as placeholders.
var compressForm = component.New(func(c *state.Ctx, props compressProps) element.Node {
	env := kit.Use(c)
	usual := kit.UseQuery(c, func(ctx context.Context) (*trajectoriesv1.FilesResponse, error) {
		return trajectories(env).Files(ctx, &trajectoriesv1.FilesRequest{Profile: props.t.profile})
	})
	defaults := usual.Value.GetDefaults()
	o := props.start
	sample := ""
	if o.GetSample() != 0 {
		sample = strconv.FormatFloat(o.GetSample(), 'g', -1, 64)
	}
	d, setDraft := state.UseState(c, compressDraft{
		input: o.GetInput(), output: o.GetOutput(), tokenizer: o.GetTokenizer(), model: o.GetModel(), dry: o.GetDry(), sample: sample,
		target: shownNumber(int64(o.GetTarget())), summary: shownNumber(int64(o.GetSummary())), seed: shownNumber(o.GetSeed()),
	})
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	begin := func() {
		if busy {
			return
		}
		options, err := d.options(env)
		if err != nil {
			setFailed(err.Error())
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			answer, err := trajectories(env).Compress(env.Life(), &trajectoriesv1.CompressRequest{
				Profile: props.t.profile, Options: options, RequestId: uuid.NewString(),
			})
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			props.shut()
			props.t.tab.Set(partJobs)
			props.t.job.Set(answer.GetJob().GetId())
			env.Push(kit.T("Compression"), jobPage(jobPageProps{t: props.t, id: answer.GetCompression().GetId()}))
		}()
	}
	pickModel := func() {
		env.PickOption(kit.OptionPick{
			Title: kit.T("Summary model"), Picks: "model", Key: summaryModel,
			Pick: func(_ context.Context, picked *configv1.Option) error {
				changed := d
				changed.model = modelOf(picked)
				setDraft(changed)
				return nil
			},
		})
	}
	field := func(label, hint, place, value string, set func(d *compressDraft, value string)) element.Node {
		return component.Input(component.InputProps{TextField: component.TextField{
			Field: component.Field[string]{
				Props: component.Props{Label: label}, Hint: hint,
				Value: state.Bind(value, func(next string) {
					changed := d
					set(&changed, next)
					setDraft(changed)
				}),
			},
			Placeholder: place, OnSubmit: func(string) { begin() },
		}})
	}
	var status element.Node
	switch {
	case busy:
		status = component.Spinner(component.SpinnerProps{Label: kit.T("Working")})
	case failed != "":
		status = kit.Banner(style.Danger, failed)
	case usual.Err != nil:
		status = kit.Banner(style.Warning, kit.Said(usual.Err))
	}
	return component.Col(component.Props{Gap: 1},
		component.ScrollView(component.ScrollViewProps{Height: 15}, component.Col(component.Props{Gap: 1},
			field(kit.T("File or folder"), kit.T("A JSONL file with trajectories, or a folder with such files, on the server's computer."), usual.Value.GetFolder(), d.input,
				func(d *compressDraft, v string) { d.input = v }),
			component.Switch(component.ToggleProps{Field: component.Field[bool]{
				Props: component.Props{Label: kit.T("Only count")}, Hint: kit.T("Shows how much a compression would save without writing summaries or files."),
				Value: state.Bind(d.dry, func(on bool) {
					changed := d
					changed.dry = on
					setDraft(changed)
				}),
			}}),
			field(kit.T("Tokenizer"), kit.T("The tokenizer for the model you train: its name on the model hub, or a folder on the server's computer."),
				defaults.GetTokenizer(), d.tokenizer, func(d *compressDraft, v string) { d.tokenizer = v }),
			field(kit.T("Maximum tokens"), kit.T("Longer trajectories are shortened to this number of tokens."), shownNumber(int64(defaults.GetTarget())), d.target,
				func(d *compressDraft, v string) { d.target = v }),
			field(kit.T("Summary tokens"), kit.T("A summary of this length replaces the middle."), shownNumber(int64(defaults.GetSummary())), d.summary,
				func(d *compressDraft, v string) { d.summary = v }),
			field(kit.T("Summary model"), kit.T("If you leave it empty, the helper model for trajectory summaries is used."), "provider:model", d.model,
				func(d *compressDraft, v string) { d.model = v }),
			component.Row(component.Props{}, component.Button(component.ButtonProps{
				Label: kit.T("Choose a model"), Height: 1, OnClick: kit.Clicked(pickModel),
			})),
			field(kit.T("Output"), kit.T("If you leave it empty, the output is saved next to the input under a new name."), "", d.output,
				func(d *compressDraft, v string) { d.output = v }),
			field(kit.T("Percentage to use"), kit.T("Compresses a random part of the trajectories. If you leave it empty, all of them are compressed."), "100", d.sample,
				func(d *compressDraft, v string) { d.sample = v }),
			field(kit.T("Random seed"), kit.T("The same seed picks the same trajectories again."), shownNumber(defaults.GetSeed()), d.seed,
				func(d *compressDraft, v string) { d.seed = v }),
		)),
		status,
		component.Row(component.Props{Gap: 1, JustifyContent: style.End},
			component.Button(component.ButtonProps{Label: kit.T("Cancel"), Height: 1, OnClick: kit.Clicked(props.shut)}),
			component.Button(component.ButtonProps{Props: component.Props{
				Label: kit.T("Start"), Disabled: busy, Listeners: kit.OnClick(begin),
				Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Solid, Tone: style.Primary}},
			}}),
		),
	)
})

// modelOf returns the picked model in the form provider:model.
func modelOf(picked *configv1.Option) string {
	for key, provider := range picked.GetSets() {
		if provider = strings.Trim(provider, `"'`); provider != "" && strings.HasSuffix(key, "provider") {
			return provider + ":" + picked.GetValue()
		}
	}
	return picked.GetValue()
}
