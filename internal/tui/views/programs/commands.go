package programs

import (
	"context"
	"sort"
	"strings"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// namesIn returns the names in a text that separates them with spaces or commas.
func namesIn(typed string) []string {
	return strings.FieldsFunc(typed, func(r rune) bool { return r == ' ' || r == ',' || r == '\n' || r == '\t' })
}

// commandsProps are the props of commandsTab.
type commandsProps struct {
	desk
	programs []*packagesv1.Program
	words    []string // The command to look up right away, optionally followed by its program
}

// commandsTab shows where the server finds a command.
var commandsTab = component.New(func(c *state.Ctx, props commandsProps) element.Node {
	var start foundProps
	if len(props.words) > 0 {
		start.command = props.words[0]
	}
	if len(props.words) > 1 {
		start.program = props.words[1]
	}
	command, setCommand := state.UseState(c, start.command)
	program, setProgram := state.UseState(c, start.program)
	sent, send := state.UseState(c, start)
	names := make([]string, 0, len(props.programs))
	for _, p := range props.programs {
		if !p.GetPython() && !p.GetKept() {
			names = append(names, p.GetName())
		}
	}
	find := func() { send(foundProps{command: strings.TrimSpace(command), program: strings.TrimSpace(program)}) }
	field := func(label, hint, value string, set func(string), focus bool, suggestions []string) element.Node {
		return component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: label, AutoFocus: focus, Style: kit.Fill}, Hint: hint, Value: state.Bind(value, set),
				},
				OnSubmit: func(string) { find() },
			},
			Suggestions: suggestions,
		})
	}
	content := kit.Empty(kit.T("Enter a command to see which file the agent runs for it. The command itself is not started."))
	if sent.command != "" || sent.program != "" {
		content = found(foundProps{desk: props.desk, command: sent.command, program: sent.program})
	}
	return fill(
		component.Row(component.Props{Gap: 2, FlexShrink: style.Off},
			field(kit.T("Command"), kit.T("A name such as node, or a full path."), command, setCommand, true, nil),
			field(kit.T("Program"), kit.T("The program that provides the command. Optional."), program, setProgram, false, names),
		),
		kit.Buttons(kit.Action{Label: kit.T("Find"), Primary: true, Do: find}),
		content,
	)
})

// foundProps are the props of found.
type foundProps struct {
	desk
	command string
	program string
}

// found shows a command's resolved path and every place the server searched.
var found = component.New(func(c *state.Ctx, props foundProps) element.Node {
	asked := kit.UseQuery(c, func(ctx context.Context) (*packagesv1.ResolveResponse, error) {
		return props.client().Resolve(ctx, &packagesv1.ResolveRequest{
			Profile: props.profile, Command: props.command, Program: props.program,
		})
	}, props.command, props.program, props.profile)
	useChanges(c, asked.Reload)
	return kit.Load(asked, func(r *packagesv1.ResolveResponse) element.Node {
		name := kit.Or(props.command, props.program)
		said := kit.Banner(style.Warning, kit.T("%s was not found on the server's computer.", name))
		if r.GetFound() != packagesv1.Found_FOUND_MISSING {
			said = kit.Banner(style.Success, kit.T("%s runs %s.", name, clean(r.GetPath())))
		}
		return fill(said,
			kit.Facts(kit.Fact{Label: kit.T("Found"), Value: foundWhere(r.GetFound())}),
			kit.Table(kit.TableProps[*packagesv1.Candidate]{
				Label: kit.T("Places"), Items: r.GetCandidates(), NoSort: true, Empty: kit.T("No places were searched."),
				Columns: []kit.Column[*packagesv1.Candidate]{
					{Title: kit.T("Present"), Width: 9, Text: func(p *packagesv1.Candidate) string { return first(candidate(p)) },
						Tone: func(p *packagesv1.Candidate) style.Tone { return second(candidate(p)) }},
					{Title: kit.T("Place"), Width: 22, Text: func(p *packagesv1.Candidate) string { return source(p.GetSource()) }},
					{Title: kit.T("Path"), Width: style.Fr(1), Text: func(p *packagesv1.Candidate) string {
						if p.GetExcluded() != "" {
							return kit.T("%s. %s", clean(p.GetValue()), clean(p.GetExcluded()))
						}
						return clean(p.GetValue())
					}},
				},
				Actions: func(p *packagesv1.Candidate) []kit.Action {
					return []kit.Action{{Label: kit.T("Copy the path"), Key: "c", Do: func() { props.env.Copy(p.GetValue()) }}}
				},
			}),
		)
	})
})

// candidate reports whether a place has the command, as a label and its tone.
func candidate(p *packagesv1.Candidate) (string, style.Tone) {
	switch {
	case p.GetExcluded() != "":
		return kit.T("Not used"), style.Warning
	case p.GetPresent():
		return kit.T("Yes"), style.Success
	}
	return kit.T("No"), style.Neutral
}

// foundWhere describes how a command was found.
func foundWhere(f packagesv1.Found) string {
	switch f {
	case packagesv1.Found_FOUND_EXPLICIT:
		return kit.T("At the path you gave")
	case packagesv1.Found_FOUND_PATH:
		return kit.T("On the profile's PATH")
	case packagesv1.Found_FOUND_STORE:
		return kit.T("Among the programs that icebath installed")
	case packagesv1.Found_FOUND_KNOWN_DIR:
		return kit.T("In a folder where tools install outside of PATH")
	}
	return kit.T("Nowhere")
}

// source describes the place where the server looked for a candidate.
func source(name string) string {
	switch {
	case name == "explicit":
		return kit.T("The path you gave")
	case name == "store":
		return kit.T("icebath's programs")
	case strings.HasPrefix(name, "known_dir:"):
		return kit.T("Outside of PATH")
	}
	return name
}

// variablesProps are the props of variables.
type variablesProps struct {
	desk
	names []string // Programs to show variables for. Empty means all programs.
}

// variable is an environment variable and its value.
type variable struct {
	name, value string
}

// variables shows the environment variables that installed programs need outside of icebath.
var variables = component.New(func(c *state.Ctx, props variablesProps) element.Node {
	d := props.desk
	names, setNames := state.UseState(c, props.names)
	asked := kit.UseQuery(c, func(ctx context.Context) (*packagesv1.EnvResponse, error) {
		return d.client().Env(ctx, &packagesv1.EnvRequest{Names: names})
	}, names)
	useChanges(c, asked.Reload)
	var rows []variable
	for name, value := range asked.Value.GetEnv() {
		rows = append(rows, variable{name: name, value: value})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	about := kit.T("The environment variables that installed programs need to run outside of icebath.")
	if len(names) > 0 {
		about = kit.T("The environment variables that %s needs to run outside of icebath.", list(names))
	}
	return kit.Body(kit.BodyProps{Plain: true, About: about, Actions: []kit.Action{
		{Label: kit.T("Choose programs"), Key: "n", Do: func() {
			d.env.Prompt(kit.Prompt{
				Title: kit.T("Variables for specific programs"), Label: kit.T("Programs"), Value: list(names), Optional: true, Yes: kit.T("Show"),
				Hint: kit.T("Program names, separated by spaces or commas. Leave it empty to include all programs."),
				Submit: func(_ context.Context, typed string) error {
					setNames(namesIn(typed))
					return nil
				},
			})
		}},
		{Label: kit.T("Copy all as shell commands"), Key: "e", Disabled: len(rows) == 0, Do: func() { d.env.Copy(exports(rows)) }},
		{Label: kit.T("Reload"), Key: "r", Do: asked.Reload},
	}},
		kit.Load(asked, func(*packagesv1.EnvResponse) element.Node {
			return kit.Table(kit.TableProps[variable]{
				Label: kit.T("Variables"), Items: rows, Key: func(v variable) string { return v.name },
				Empty: kit.T("No installed program needs any variables."),
				Columns: []kit.Column[variable]{
					{Title: kit.T("Name"), Width: 26, Text: func(v variable) string { return clean(v.name) }},
					{Title: kit.T("Value"), Width: style.Fr(1), Text: func(v variable) string { return clean(v.value) }},
				},
				OnOpen: func(v variable) { d.env.Show(clean(v.name), component.Text(clean(v.value))) },
				Actions: func(v variable) []kit.Action {
					return []kit.Action{{Label: kit.T("Copy the value"), Key: "c", Do: func() { d.env.Copy(v.value) }}}
				},
			})
		}),
	)
})

// exports returns variables as export commands for a shell.
func exports(rows []variable) string {
	var b strings.Builder
	for _, v := range rows {
		b.WriteString("export " + v.name + "='" + strings.ReplaceAll(v.value, "'", `'\''`) + "'\n")
	}
	return b.String()
}
