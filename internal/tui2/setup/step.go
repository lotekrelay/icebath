package setup

import (
	"context"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui2/link"
	"github.com/lotekrelay/icebath/v3/internal/tui2/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui2/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui2/ui"
)

type stageProps struct {
	step     *setupv1.Step
	blank    bool   // It is the step the blank mode starts with, when nothing else configures it.
	done     func() // The step is configured: goes on to the next one.
	reviewed func() // The person looked at the step's own settings and is through with it.
	answered func() // A model answered.
}

// stage is the open step, drawn by what configures it: a setting, the settings of another page, or setup itself.
var stage = component.New(func(c *state.Ctx, p stageProps) element.Node {
	switch {
	case p.step.GetSetting() != "":
		return setting(p)
	case p.blank && p.step.GetArea() == "" && p.step.GetSlash() == "":
		return blank(p)
	}
	return elsewhere(p)
})

// pickerOf returns the kind of a picker without its parameter.
func pickerOf(picks string) string {
	kind, _, _ := strings.Cut(picks, ":")
	return kind
}

// setting takes a step that one setting configures, by choosing from what the server offers for it.
var setting = component.New(func(c *state.Ctx, p stageProps) element.Node {
	key := p.step.GetSetting()
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Key: key})
	}, key)
	return signin.Steady(key, listed, func(o *configv1.OptionsResponse) element.Node {
		if pickerOf(o.GetPicks()) == "model" {
			return Model(ModelProps{Setting: key, Step: p.step.GetId(), Done: func() { p.answered(); p.done() }})
		}
		return options(optionsProps{stageProps: p, listed: o})
	})
})

type optionsProps struct {
	stageProps
	listed *configv1.OptionsResponse
}

var options = component.New(func(c *state.Ctx, p optionsProps) element.Node {
	list := state.UseRef(c, component.ListHandle{})
	name := signin.UseSearch(c, len(p.listed.GetOptions()) > 8)
	ui.UseArrival(c, func() ui.Target { return list.Current })
	save := link.Do(c, link.Act[string]{Name: "Save " + p.step.GetTitle(), Inline: true, Done: func(string, link.Outcome) { p.done() },
		Call: func(ctx context.Context, conn link.Conn, value string) (link.Outcome, error) {
			written, err := icebath.EncodeValue(value)
			if err != nil {
				return link.Outcome{}, err
			}
			_, err = configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: p.step.GetSetting(), Value: written, Consented: link.Consented(ctx)})
			return link.Outcome{}, err
		}})
	now := ""
	for _, o := range p.listed.GetOptions() {
		if o.GetCurrent() {
			now = o.GetValue()
		}
	}
	return component.Col(ui.Filling(component.Props{Gap: 1}), ui.Quiet(p.step.GetFound().GetSaid(), ui.Prose), ui.Outcome(save),
		component.List(component.ListProps[*configv1.Option]{Collection: component.Collection[*configv1.Option]{
			Props: component.Props{ID: name, Label: p.step.GetTitle(), Style: ui.Fill}, Ref: list, Items: p.listed.GetOptions(), Selected: state.Default(now),
			Filter:  component.Filter{Show: len(p.listed.GetOptions()) > 8, Placeholder: "Press / to search"},
			ItemKey: (*configv1.Option).GetValue, ItemText: func(o *configv1.Option) string { return o.GetTitle() + " " + o.GetDescription() + " " + o.GetValue() },
			OnActivate: func(e component.Entry[*configv1.Option]) {
				if !e.Item.GetUnavailable() {
					save.Run(e.Item.GetValue())
				}
			}},
			Render: func(e component.Entry[*configv1.Option]) element.Node {
				mark := ui.Plain
				if on, going := save.On(); going && on == e.Item.GetValue() {
					mark = ui.Working
				} else if e.Item.GetCurrent() {
					mark = ui.Good
				}
				title := e.Item.GetTitle()
				if title == "" {
					title = e.Item.GetValue()
				}
				return component.Row(component.Props{Gap: 1, MinWidth: style.Zero}, ui.Mark(mark), component.Text(title, ui.Line, style.Style{Width: 24, FlexShrink: style.Off}),
					ui.Quiet(strings.TrimSpace(e.Item.GetBadge()+" "+e.Item.GetDescription()), ui.Line))
			}}))
})

// elsewhere takes a step that other settings configure: it says what the server found, leads there, and runs the step's check.
var elsewhere = component.New(func(c *state.Ctx, p stageProps) element.Node {
	nav := state.Use(c, shell.Current)
	prove := useProve(c, func() {})
	mark := ui.Attention
	if p.step.GetFound().GetDone() {
		mark = ui.Good
	}
	commands := []ui.Command{ui.Can("Keep it and go on", "", p.reviewed), ui.Can("Change it", "", func() {
		if p.step.GetSlash() != "" {
			nav.Say(p.step.GetSlash())
		} else if !nav.Setting(p.step.GetArea()) {
			nav.Say("/settings " + p.step.GetArea())
		}
	})}
	if p.step.GetProves() {
		commands = append(commands, ui.Do("Check that it works", "", prove, p.step.GetId()))
	}
	return component.Col(component.Props{Gap: 1}, ui.Status(mark, p.step.GetFound().GetSaid()), ui.Outcome(prove),
		signin.Buttons(false, commands...))
})

// blank turns the optional features off, after it listed them.
var blank = component.New(func(c *state.Ctx, p stageProps) element.Node {
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*setupv1.BlankResponse, error) {
		return setupv1connect.NewSetupServiceClient(conn).PreviewBlank(ctx, &setupv1.PreviewBlankRequest{})
	})
	apply := link.Do(c, link.Act[struct{}]{Name: "Turn the features off", Done: func(struct{}, link.Outcome) { p.done() },
		Call: func(ctx context.Context, conn link.Conn, _ struct{}) (link.Outcome, error) {
			done, err := setupv1connect.NewSetupServiceClient(conn).ApplyBlank(ctx, &setupv1.ApplyBlankRequest{})
			out := link.Outcome{Said: done.GetSaid()}
			if done.GetBackupPath() != "" {
				out.Detail = "The settings from before are in " + done.GetBackupPath() + "."
			}
			return out, err
		}})
	return signin.Steady("blank", listed, func(all *setupv1.BlankResponse) element.Node {
		facts := make([]ui.Fact, len(all.GetBlanks()))
		for i, b := range all.GetBlanks() {
			facts[i] = ui.Fact{Label: b.GetTitle(), Value: b.GetSaid()}
			if b.GetAlready() {
				facts[i].State, facts[i].Notes = ui.Good, []string{"It is so already."}
			}
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}),
			component.ScrollView(component.ScrollViewProps{Props: component.Props{Label: "What changes", Style: ui.Fill}}, ui.Sheet(facts...)),
			signin.Buttons(false, ui.Do("Turn these off", "", apply, struct{}{}), ui.Can("Leave them on", "", p.reviewed)))
	})
})

// useProve is a hook that runs a step's live check. worked runs once it passed.
func useProve(c *state.Ctx, worked func()) link.Doing[string, struct{}] {
	profile := signin.Within(c)
	return link.Do(c, link.Act[string]{Name: "Check", Inline: true, Done: func(string, link.Outcome) { worked() },
		Call: func(ctx context.Context, conn link.Conn, step string) (link.Outcome, error) {
			tried, err := setupv1connect.NewSetupServiceClient(conn).Prove(ctx, &setupv1.ProveRequest{Profile: profile, Step: step})
			return link.Judge(tried.GetWorked(), tried.GetSaid(), ""), err
		}})
}
