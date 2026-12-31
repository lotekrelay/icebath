package safety

import (
	"context"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	guidancev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1/securityguidancev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// patternsOff is the setting that turns patterns off, by the name the service gives it.
const patternsOff = "security_guidance.rules_off"

// flip turns a pattern on or off.
type flip struct {
	name, title, about string
	on                 bool // It becomes on.
}

// warnings lists the dangerous patterns the server looks for in what the agent writes, with how often each was found.
var warnings = component.View(func(c *state.Ctx) element.Node {
	scanning, scan := state.UseState(c, false)
	status := link.Live(c, func(ctx context.Context, w *icebath.Client, emit func(*guidancev1.StatusResponse), opts icebath.FollowOptions) error {
		return w.FollowSecurityGuidance(ctx, nil, emit, opts).Wait()
	})
	turn := link.Do(c, link.Act[flip]{Name: "Change a pattern",
		Ask: func(f flip) *link.Question {
			if f.on {
				return &link.Question{Title: "Look for this pattern again?", Text: f.title + ": " + sentence(f.about), Yes: "Turn it on"}
			}
			return &link.Question{Title: "Stop looking for this pattern?", Text: f.title + ": " + sentence(f.about) + "\nThe agent can then write such code and nobody is warned.", Yes: "Turn it off", Danger: true}
		},
		Call: func(ctx context.Context, conn link.Conn, f flip) (link.Outcome, error) {
			settings := configv1connect.NewConfigServiceClient(conn)
			now, err := settings.Get(ctx, &configv1.GetRequest{Key: patternsOff})
			if err != nil {
				return link.Outcome{}, err
			}
			value, _ := icebath.DecodeValue(now.GetSetting().GetValue())
			items, _ := value.([]any)
			items = slices.DeleteFunc(slices.Clone(items), func(item any) bool { return item == f.name })
			if !f.on {
				items = append(items, f.name)
			}
			text, err := icebath.EncodeValue(items)
			if err != nil {
				return link.Outcome{}, err
			}
			saved, err := settings.Set(ctx, &configv1.SetRequest{Key: patternsOff, Value: text, Consented: link.Consented(ctx)})
			return link.Did(saved.GetNote()), err
		}})
	page := []ui.Command{ui.Can("Scan a file or a text", "s", func() { scan(true) })}
	var dialog element.Node
	if scanning {
		dialog = scanner(func() { scan(false) })
	}
	return element.Fragment(ui.Show(status, func(now *guidancev1.StatusResponse) element.Node {
		var lines []element.Node
		if !now.GetEnabled() {
			lines = append(lines, ui.Status(ui.Attention, "Code warnings are off. Nothing checks what the agent writes."))
		} else {
			lines = append(lines, ui.Status(ui.Good, "A dangerous write: icebath "+sentence(now.GetResponse())))
		}
		for _, override := range now.GetOverrides() {
			lines = append(lines, ui.Status(ui.Attention, override))
		}
		return ui.Page([]element.Node{ui.Buttons(false, page...)}, told(lines...), ui.Browse(ui.Browser[*guidancev1.Rule]{
			Label: "Patterns", Items: now.GetRules(), Page: page, Key: (*guidancev1.Rule).GetName, Text: (*guidancev1.Rule).GetName,
			Row: func(r *guidancev1.Rule) ui.Row {
				row := ui.Row{State: ui.Good, Name: r.GetTitle(), About: r.GetAbout(), Status: r.GetState()}
				switch {
				case r.GetBroken() != "":
					row.State = ui.Failed
				case !r.GetOn():
					row.State, row.Status = ui.Off, "off"
				case !r.GetActive():
					row.State = ui.Off
				case r.GetWarned()+r.GetRefused() > 0:
					row.State = ui.Attention
				}
				return row
			},
			Commands: func(r *guidancev1.Rule) []ui.Command {
				label := "Turn it on"
				if r.GetOn() {
					label = "Turn it off"
				}
				return []ui.Command{ui.Do(label, "o", turn, flip{r.GetName(), r.GetTitle(), r.GetAbout(), !r.GetOn()})}
			},
			Detail: func(r *guidancev1.Rule) element.Node {
				var broken element.Node
				if r.GetBroken() != "" {
					broken = ui.Status(ui.Failed, r.GetBroken())
				}
				checks := ui.Fact{Label: "Looked for", Value: "Yes", State: ui.Good}
				if !r.GetActive() {
					checks.Value, checks.State = "No", ui.Off
				}
				facts := []ui.Fact{checks, {Label: "Name", Value: r.GetName()}}
				if r.GetTally() != "" {
					facts = append(facts, ui.Fact{Label: "Found", Value: r.GetTally()})
				}
				return detail(component.Text(sentence(r.GetAbout()), ui.Prose), broken, ui.Sheet(facts...))
			},
			Empty: ui.Empty("No patterns", "The server looks for none.", page[0]),
		}))
	}), dialog)
})

// scanned is what to scan: a file on the server's computer, or a text as if it were written to that file.
type scanned struct {
	typed      bool
	path, text string
}

// scanner looks at a file or a text the way the agent's own writes are looked at.
var scanner = component.New(func(c *state.Ctx, close func()) element.Node {
	found, keep := state.UseState[*guidancev1.ScanResponse](c, nil)
	scan := link.Do(c, link.Act[scanned]{Name: "Scan", Inline: true, Call: func(ctx context.Context, conn link.Conn, s scanned) (link.Outcome, error) {
		request := &guidancev1.ScanRequest{Path: strings.TrimSpace(s.path)}
		if s.typed {
			request.Text, request.Cwd = s.text, "/"
		}
		done, err := securityguidancev1connect.NewSecurityGuidanceServiceClient(conn).Scan(ctx, request)
		if err != nil {
			return link.Outcome{}, err
		}
		keep(done)
		out := link.Did(done.GetSaid())
		if len(done.GetFindings()) > 0 {
			out.Tone = link.Warned
		}
		return out, nil
	}})
	var results []element.Node
	for _, f := range found.GetFindings() {
		results = append(results, part(f.GetTitle(), ui.Quiet(sentence(f.GetAbout()), ui.Prose), component.Text(f.GetReminder(), ui.Prose)))
	}
	return window("Scan a file or a text", 88, close,
		component.Form(component.FormProps[scanned]{Action: scan.Submit, Field: component.Field[scanned]{Value: state.Default(scanned{})}, Render: func(s state.Binding[scanned]) element.Node {
			var text element.Node
			hint := "A path on the server's computer."
			if s.Get().typed {
				hint = "What the text would be saved as, such as app.js. The patterns go by it."
				text = component.TextArea(component.TextAreaProps{Label: "Text", Rows: 5, Value: s.Field(func(s *scanned) *string { return &s.text })})
			}
			return component.Col(component.Props{Gap: 1},
				component.RadioGroup(component.RadioGroupProps[bool]{Field: component.Field[bool]{Label: "What to scan", Value: s.Field(func(s *scanned) *bool { return &s.typed })},
					Choices: component.Choices[bool]{Options: []component.Choice[bool]{option("file", "A file", "", false), option("text", "A text", "", true)}}}),
				typed(field{label: "File", hint: hint, need: true, first: true}, s.Field(func(s *scanned) *string { return &s.path })), text,
				component.Row(component.Props{}, component.Button(component.ButtonProps{Label: "Scan it", Submit: true})))
		}}),
		ui.Outcome(scan), component.ScrollView(component.ScrollViewProps{Label: "What was found"}, detail(results...)))
})
