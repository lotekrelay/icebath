package views

import (
	"cmp"
	"context"
	"slices"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
)

// mcpValue is one value servers reference as ${NAME}: whether it is saved or set otherwise, and who uses it.
type mcpValue struct {
	// name is the variable's name
	name string
	// kept says the profile's keys file has it, and set says it is set at all, there or in the environment
	kept, set bool
	// users are the servers with settings that reference it
	users []string
}

// mcpValues draws the values tab: every value the profile saved for its servers or a server's settings reference, whether each is set,
// and who uses it.
var mcpValues = m.Component(func(c *m.Ctx, p mcpTabProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	clip := m.UseClipboard(c)
	listed := p.listed
	kept := listed.Value.GetKept()
	users := map[string][]string{}
	for _, server := range listed.Value.GetServers() {
		for _, name := range append(slices.Clone(server.GetValues()), server.GetMissing()...) {
			if !slices.Contains(users[name], server.GetName()) {
				users[name] = append(users[name], server.GetName())
			}
		}
	}
	names := slices.Clone(kept)
	for name := range users {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	asked := strings.Join(names, " ")
	known := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (map[string]bool, error) {
		set := map[string]bool{}
		for _, name := range names {
			if slices.Contains(kept, name) {
				set[name] = true
				continue
			}
			answer, err := mcpService(conn).HasValue(ctx, &mcpv1.HasValueRequest{Profile: p.profile, Name: name})
			if err != nil {
				return nil, err
			}
			set[name] = answer.GetSet()
		}
		return set, nil
	}, nil, p.profile, asked)
	again := func() {
		listed.Reload()
		known.Reload()
	}
	items := make([]mcpValue, 0, len(names))
	for _, name := range names {
		items = append(items, mcpValue{name: name, kept: slices.Contains(kept, name), set: known.Value[name], users: users[name]})
	}

	save := func(name string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Set %s", name), Secret: true, Action: w.T("Save"), Close: close,
				About: w.T("icebath keeps it in the profile's keys file. A server's settings reference it as ${%s}.", name),
				Submit: func(ctx context.Context, value string) error {
					if value == "" {
						return nil
					}
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.SetValueResponse, error) {
						return mcpService(conn).SetValue(ctx, &mcpv1.SetValueRequest{Profile: p.profile, Name: name, Value: value})
					})
					if err == nil {
						again()
					}
					return err
				}})
		})
	}
	create := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Add a value"), Action: w.T("Add"), Close: close,
				About: w.T("A value keeps a secret or a setting apart from the settings that use it, which reference it as ${NAME}."),
				Fields: []kit.Field{
					{Key: "name", Label: w.T("Name"), Hint: "SERVICE_TOKEN", Needed: true,
						Help: w.T("Letters, digits and _, not starting with a digit.")},
					{Key: "value", Label: w.T("Value"), Kind: kit.FieldSecret, Needed: true},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.SetValueResponse, error) {
						return mcpService(conn).SetValue(ctx, &mcpv1.SetValueRequest{Profile: p.profile, Name: strings.TrimSpace(values["name"]),
							Value: values["value"]})
					})
					if err == nil {
						again()
					}
					return err
				}})
		})
	}

	note := ""
	if len(kept) > 0 {
		note = w.N(len(kept), "%d saved value", "%d saved values", len(kept))
	}
	return kit.Browse(kit.BrowseProps[mcpValue]{
		Page: mcpFrame(w, p, (listed.Loading && listed.Ready) || (known.Loading && known.Ready), note, []kit.Action{
			{Key: "n", Title: w.T("add"), Run: create},
			{Key: "R", Title: w.T("refresh"), Quiet: true, Run: again},
		}),
		ID:     "mcp-values",
		Items:  items,
		Choose: p.place.item,
		Empty: kit.EmptyProps{Loading: !listed.Ready && listed.Problem == "", Problem: cmp.Or(listed.Problem, known.Problem),
			Title:  w.T("No values yet"),
			About:  w.T("A value keeps a secret or a setting a server needs apart from its settings, which reference it as ${NAME}."),
			Action: &kit.Action{Title: w.T("Add a value"), Run: create}},
		Row: func(value mcpValue) kit.Row {
			row := kit.Row{Key: value.name, Title: value.name, Tone: core.ToneWarn, Badge: w.T("not set"),
				Note: w.T("not used by any server"), Find: strings.Join(value.users, " ")}
			if len(value.users) > 0 {
				row.Note = w.T("used by %s", w.List(value.users...))
			}
			switch {
			case value.kept:
				row.Tone, row.Badge = core.ToneGood, w.T("saved")
			case !known.Ready:
				row.Tone, row.Badge = core.ToneInfo, ""
			case value.set:
				row.Tone, row.Badge = core.ToneInfo, w.T("from the environment")
			}
			return row
		},
		Detail: func(value mcpValue) m.Node {
			state := w.T("Not set. The servers that use it lack it until you set it.")
			tone := core.ToneWarn
			switch {
			case value.kept:
				state, tone = w.T("Saved in the profile's keys file"), core.ToneGood
			case !known.Ready:
				state, tone = "", core.ToneInfo
			case value.set:
				state, tone = w.T("Set in the server's environment, not saved with the profile"), core.ToneInfo
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, value.name, w.T("A value that MCP server settings use")),
				kit.Facts([]kit.Fact{
					{Name: w.T("State"), Value: state, Tone: tone},
					{Name: w.T("Written as"), Value: "${" + value.name + "}", Code: true},
					{Name: w.T("Used by"), Value: w.List(value.users...)},
				}),
				kit.Quiet(th, w.T("icebath never shows a value. Setting it again replaces it.")),
			)
		},
		Actions: func(value mcpValue) []kit.Action {
			name := value.name
			return []kit.Action{
				{Key: "enter", Title: w.T("set"), Main: true, Run: func() { save(name) }},
				{Key: "c", Title: w.T("copy"), Run: func() {
					mcpCopy(app, clip, "${"+name+"}", w.T("Copied ${%s} to clipboard.", name))
				}},
				{Key: "d", Title: w.T("remove"), Danger: true, Off: off(!value.kept, w.T("It is not saved in the profile's keys file.")), Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", name), Danger: true, Action: w.T("Remove"), Close: close,
							About: w.T("The servers that reference ${%s} lose it until you set it again.", name),
							Run: func(ctx context.Context) error {
								_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.SetValueResponse, error) {
									return mcpService(conn).SetValue(ctx, &mcpv1.SetValueRequest{Profile: p.profile, Name: name})
								})
								if err == nil {
									again()
								}
								return err
							}})
					})
				}},
			}
		},
	})
})
