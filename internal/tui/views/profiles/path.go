package profiles

import (
	"context"
	"slices"
	"strings"

	shellpathv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/shellpath/v1/shellpathv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// pathView reports how shells find icebath and offers repairs for any problems. The argument "setup" shows only the repairable items.
var pathView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	verb, _, _ := strings.Cut(arg, " ")
	only, setOnly := state.UseState(c, strings.EqualFold(verb, "setup"))
	client := shellpathv1connect.NewShellPathServiceClient(env.Conn())
	report := kit.UseQuery(c, func(ctx context.Context) (*shellpathv1.ReportResponse, error) {
		return client.Report(ctx, &shellpathv1.ReportRequest{})
	})
	setUp := func(label, key string, primary bool, files []string) kit.Action {
		return kit.Action{Label: label, Key: key, Primary: primary, Disabled: len(files) == 0,
			Confirm: kit.T("This writes the following files on the server's computer:\n\n%s\n\nContinue?", strings.Join(files, "\n")),
			Run: func(ctx context.Context) error {
				r, err := client.SetUp(ctx, &shellpathv1.SetUpRequest{Files: files})
				if err != nil {
					return err
				}
				report.Reload()
				env.Show(kit.T("Set up PATH"), steps(r))
				return nil
			}}
	}
	var files []string
	for _, it := range report.Value.GetItems() {
		if it.GetRepairs() {
			files = merge(files, it.GetFiles())
		}
	}
	filter := kit.T("Show repairable items")
	if only {
		filter = kit.T("Show everything")
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("See how shells on the server's computer find the icebath program and the profile launchers."),
		Actions: []kit.Action{
			setUp(kit.T("Repair everything"), "s", true, files),
			{Label: filter, Key: "o", Do: func() { setOnly(!only) }},
			{Label: kit.T("Reload"), Key: "r", Do: report.Reload},
		},
	}, kit.Load(report, func(r *shellpathv1.ReportResponse) element.Node {
		var above []element.Node
		if r.GetSettling() != "" {
			above = append(above, kit.Banner(style.Warning, kit.T("The server is finishing its installation: %s.", r.GetSettling())))
		}
		if r.GetRunning() != "" {
			above = append(above, kit.Banner(style.Warning, openShells(r.GetRunning(), r.GetHere())))
		}
		items := r.GetItems()
		if only {
			items = slices.DeleteFunc(slices.Clone(items), func(it *shellpathv1.Item) bool { return !it.GetRepairs() })
		}
		return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, stack(above),
			checks(checksProps{items: items, only: only, repair: func(it *shellpathv1.Item) kit.Action {
				return setUp(kit.T("Repair this"), "e", false, it.GetFiles())
			}}))
	}))
})

// openShells returns the advice for shells that are already open. If the client is on another computer, the text says that the advice is
// for shells on the server's computer.
func openShells(said string, here bool) string {
	if here {
		return kit.T("In a shell that is already open: %s", said)
	}
	return kit.T("In a shell that is already open on the server's computer: %s", said)
}

// merge adds the files from more that are not in files yet.
func merge(files, more []string) []string {
	for _, f := range more {
		if !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	return files
}

// steps shows the result of each repair step.
func steps(r *shellpathv1.SetUpResponse) element.Node {
	var all []element.Node
	for _, line := range r.GetLines() {
		_, tone := outcome(line.GetState())
		all = append(all, kit.Toned(line.GetText(), tone))
	}
	if r.GetRunning() != "" {
		all = append(all, kit.Quiet(kit.T("In a shell that is already open: %s", r.GetRunning())))
	}
	return component.Col(component.Props{}, all...)
}

// outcome returns the word and the tone for a check's or a step's result.
func outcome(code string) (string, style.Tone) {
	switch code {
	case "good":
		return kit.T("OK"), style.Success
	case "warn":
		return kit.T("Warning"), style.Warning
	case "bad":
		return kit.T("Broken"), style.Danger
	}
	return kit.T("Note"), style.Neutral
}

// areaOf returns the label for a check's group in the report.
func areaOf(group string) string {
	switch group {
	case "Shells":
		return kit.T("Shells")
	case "Profile launchers":
		return kit.T("Profile launchers")
	case "Programs":
		return kit.T("Programs")
	case "This computer":
		return kit.T("This computer")
	}
	return group
}

// checksProps are the props for checks.
type checksProps struct {
	items  []*shellpathv1.Item
	only   bool // Only repairable items are listed
	repair func(it *shellpathv1.Item) kit.Action
}

// checks is the report's table, with the selected check's details below it.
var checks = component.New(func(c *state.Ctx, props checksProps) element.Node {
	selected, setSelected := state.UseState(c, "")
	var now *shellpathv1.Item
	for _, it := range props.items {
		if it.GetKey() == selected {
			now = it
		}
	}
	if now == nil && len(props.items) > 0 {
		now = props.items[0]
	}
	empty := kit.T("The report is empty.")
	if props.only {
		empty = kit.T("There is nothing to repair.")
	}
	var detail element.Node
	if now != nil {
		detail = component.Col(component.Props{FlexShrink: style.Off, Height: 8}, kit.Panel(now.GetTitle(), scroll(
			kit.Facts(
				kit.Fact{Label: kit.T("Found"), Value: now.GetValue()},
				kit.Fact{Label: kit.T("Profile"), Value: now.GetProfile()},
				kit.Fact{Label: kit.T("Meaning"), Value: now.GetDetail()},
				kit.Fact{Label: kit.T("Fix"), Value: now.GetFix()},
				kit.Fact{Label: kit.T("Files to write"), Value: strings.Join(now.GetFiles(), "\n")},
			))))
	}
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})},
		kit.Table(kit.TableProps[*shellpathv1.Item]{
			Label: kit.T("Checks"), Items: props.items, Key: (*shellpathv1.Item).GetKey, Empty: empty,
			Selected: state.Bind(now.GetKey(), setSelected),
			Columns: []kit.Column[*shellpathv1.Item]{
				{Title: kit.T("State"), Width: 11, Text: func(it *shellpathv1.Item) string { said, _ := outcome(it.GetState()); return said },
					Tone: func(it *shellpathv1.Item) style.Tone { _, tone := outcome(it.GetState()); return tone }},
				{Title: kit.T("Part"), Width: 18, Quiet: true, Text: func(it *shellpathv1.Item) string { return areaOf(it.GetGroup()) }},
				{Title: kit.T("Check"), Width: style.Fr(2), Text: (*shellpathv1.Item).GetTitle},
				{Title: kit.T("Found"), Width: style.Fr(4), Text: (*shellpathv1.Item).GetValue},
			},
			Actions: func(it *shellpathv1.Item) []kit.Action {
				if !it.GetRepairs() {
					return nil
				}
				return []kit.Action{props.repair(it)}
			},
		}), detail)
})
