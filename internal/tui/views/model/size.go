package model

import (
	"context"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	promptv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/prompt/v1/promptv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// measure is the prompt size view's state while it is open.
type measure struct {
	profile string                // Another profile to measure. Empty means the window's profile.
	surface *state.Store[string]  // Surface to measure. Empty means this window's surface.
	folder  *state.Store[*string] // Folder on the server's computer. Nil means the chat's folder.
}

// newMeasure parses the argument to /size: an optional profile after an @, and an optional surface.
func newMeasure(arg string) *measure {
	words := strings.Fields(arg)
	m := &measure{surface: state.NewStore(""), folder: state.NewStore[*string](nil)}
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		m.profile, words = words[0][1:], words[1:]
	}
	if len(words) > 0 {
		m.surface.Set(words[0])
	}
	return m
}

// prompts returns a client for the server's prompt service.
func prompts(env *kit.Env) promptv1connect.PromptServiceClient {
	return promptv1connect.NewPromptServiceClient(env.Conn())
}

// sizeView measures a new session's prompt: its parts, its tools, its files, and the differences between surfaces.
var sizeView = component.New(func(c *state.Ctx, m *measure) element.Node {
	env, session, profile := kit.Use(c), kit.UseSession(c), kit.UseProfile(c)
	surface, chosen := state.Use(c, m.surface), state.Use(c, m.folder)
	if m.profile != "" && m.profile != profile {
		return elsewhere(elsewhereProps{profile: m.profile, surface: surface})
	}
	folder := session.Folder
	if folder == "" && icebath.SameComputer(env.Client.Reach().Server) {
		folder = env.Folder
	}
	if chosen != nil {
		folder = *chosen
	}
	return measured(measuredProps{measure: m, surface: surface, folder: folder})
})

// measuredProps are the props of measured.
type measuredProps struct {
	*measure
	surface string
	folder  string
}

// measured shows the prompt size for a surface and a folder.
var measured = component.New(func(c *state.Ctx, props measuredProps) element.Node {
	env := kit.Use(c)
	surfaces := kit.UseQuery(c, func(ctx context.Context) (*promptv1.SurfacesResponse, error) {
		return prompts(env).Surfaces(ctx, &promptv1.SurfacesRequest{})
	})
	sized := kit.UseQuery(c, func(ctx context.Context) (*promptv1.SizeResponse, error) {
		return prompts(env).Size(ctx, &promptv1.SizeRequest{Directory: props.folder, Platform: props.surface})
	}, props.folder, props.surface)
	small := state.Use(c, state.Select(app.Viewport, func(size style.Size) bool { return size.W < 95 }))
	here := kit.T("Folder")
	actions := []kit.Action{
		{Label: kit.T("Surface"), Key: "s", Do: func() {
			var all []kit.Choice
			for _, o := range surfaces.Value.GetSurfaces() {
				one := kit.Choice{Value: o.GetName(), Label: o.GetTitle(), About: o.GetName()}
				if o.GetName() == surfaces.Value.GetCaller() {
					one.Badge = kit.T("This window")
				}
				all = append(all, one)
			}
			env.Choose(kit.Choosing{
				Title: kit.T("Where the session runs"), Options: all, Custom: true,
				Pick: func(_ context.Context, name string) error {
					props.measure.surface.Set(name)
					return nil
				},
			})
		}},
		{Label: here, Key: "f", Do: func() {
			env.Prompt(kit.Prompt{
				Title: here, Label: kit.T("Folder on the server's computer"), Value: props.folder, Optional: true, Yes: kit.T("Measure"),
				Hint: kit.T("The prompt includes the folder's project instructions. Leave the folder empty to measure a session without a folder."),
				Submit: func(_ context.Context, path string) error {
					path = strings.TrimSpace(path)
					props.measure.folder.Set(&path)
					return nil
				},
			})
		}},
		{Label: kit.T("Measure again"), Key: "r", Do: sized.Reload},
	}
	return kit.Body(kit.BodyProps{About: kit.T("Everything a new session sends to the model before your first message."), Actions: actions},
		kit.Load(sized, func(r *promptv1.SizeResponse) element.Node {
			return column(
				kit.Facts(
					kit.Fact{Label: kit.T("Prompt"), Value: kit.T("%s, %s characters", kit.Size(float64(r.GetBytes())), kit.Number(r.GetChars()))},
					kit.Fact{Label: kit.T("Tools"), Value: joined(
						kit.N(r.GetTools(), "%s tool", "%s tools", kit.Number(r.GetTools())), kit.Size(float64(r.GetToolBytes())))},
					kit.Fact{Label: kit.T("Surface"), Value: surfaceTitle(surfaces.Value, r.GetPlatform())},
					kit.Fact{Label: here, Value: kit.Or(props.folder, kit.T("None"))},
					kit.Fact{Label: kit.T("Model"), Value: kit.Or(r.GetModel(), kit.T("None"))},
				),
				kit.Tabs("",
					kit.Tab{ID: "parts", Label: kit.T("Parts"), Content: landed(len(r.GetSections()) > 0, partTable(r, small))},
					kit.Tab{ID: "tools", Label: kit.T("Tools"), Content: landed(len(r.GetToolsets()) > 0, toolTable(r))},
					kit.Tab{ID: "files", Label: kit.T("Files"), Content: landed(len(r.GetContextFiles()) > 0, fileTable(env, r))},
					kit.Tab{ID: "surfaces", Label: kit.T("Every surface"), Content: everySurface(everyProps{
						surfaces: surfaces.Value, folder: props.folder, pick: props.measure.surface.Set,
					})},
				),
			)
		}),
	)
})

// surfaceTitle returns a surface's title. A surface that the server does not list, such as a chat app, shows its name instead.
func surfaceTitle(all *promptv1.SurfacesResponse, name string) string {
	for _, o := range all.GetSurfaces() {
		if o.GetName() == name {
			return o.GetTitle()
		}
	}
	return kit.Humanize(name)
}

// share draws part as a percentage of whole, followed by a bar.
func share(part, whole int64) string {
	if whole <= 0 {
		return ""
	}
	of := float64(part) / float64(whole)
	percent := kit.Number(int64(of*100+0.5)) + "%"
	return strings.Repeat(" ", max(0, 4-len(percent))) + percent + " " + strings.Repeat("█", int(of*10+0.5))
}

// tierChanges describes how often a tier's parts change. Parts that rarely change stay in the provider's cache and cost less.
func tierChanges(tier string) string {
	switch tier {
	case "identity", "stable":
		return kit.T("Never changes")
	case "project":
		return kit.T("Per project")
	case "kept":
		return kit.T("Per session")
	case "turn":
		return kit.T("Per message")
	}
	return kit.Humanize(tier)
}

// tierTitle returns a tier's display name.
func tierTitle(tier string) string {
	switch tier {
	case "identity":
		return kit.T("identity")
	case "stable":
		return kit.T("fixed guidance")
	case "project":
		return kit.T("project")
	case "kept":
		return kit.T("session")
	case "turn":
		return kit.T("message")
	}
	return kit.Humanize(tier)
}

// partRow is a prompt part, or the total for all parts that change equally often.
type partRow struct {
	*promptv1.Part
	total bool
}

// partTable lists the prompt's parts in the order they are sent, followed by a total for each tier. A small window leaves out the character
// counts.
func partTable(r *promptv1.SizeResponse, small bool) element.Node {
	var rows []partRow
	for _, p := range r.GetSections() {
		rows = append(rows, partRow{Part: p})
	}
	for _, p := range r.GetTiers() {
		rows = append(rows, partRow{Part: p, total: true})
	}
	columns := []kit.Column[partRow]{
		{Title: kit.T("Part"), Width: style.Fr(2), Text: func(p partRow) string {
			if p.total {
				return kit.T("Total: %s", tierTitle(kit.Or(p.GetTier(), p.GetName())))
			}
			return kit.Humanize(p.GetName())
		}, Tone: func(p partRow) style.Tone {
			if p.total {
				return style.Primary
			}
			return style.Neutral
		}},
		{Title: kit.T("Changes"), Width: 15, Quiet: true, Text: func(p partRow) string { return tierChanges(kit.Or(p.GetTier(), p.GetName())) }},
	}
	if !small {
		columns = append(columns, kit.Column[partRow]{Title: kit.T("Characters"), Width: 11, Align: style.End,
			Text: func(p partRow) string { return kit.Number(p.GetChars()) }})
	}
	columns = append(columns,
		kit.Column[partRow]{Title: kit.T("Size"), Width: 10, Align: style.End, Text: func(p partRow) string { return kit.Size(float64(p.GetBytes())) }},
		kit.Column[partRow]{Title: kit.T("Share"), Width: 16, Text: func(p partRow) string { return share(p.GetBytes(), r.GetBytes()) }},
	)
	return kit.Table(kit.TableProps[partRow]{
		Label: kit.T("Prompt parts"), Items: rows, NoSort: true, Empty: kit.T("The prompt is empty."),
		Columns: columns,
	})
}

// toolTable lists the toolsets that are described to the model.
func toolTable(r *promptv1.SizeResponse) element.Node {
	return kit.Table(kit.TableProps[*promptv1.Toolset]{
		Label: kit.T("Toolsets"), Items: r.GetToolsets(), Key: (*promptv1.Toolset).GetName, NoSort: true,
		Empty: kit.T("The session has no tools."),
		Columns: []kit.Column[*promptv1.Toolset]{
			{Title: kit.T("Toolset"), Width: style.Fr(2), Text: func(t *promptv1.Toolset) string {
				if strings.HasPrefix(t.GetName(), "(") {
					return kit.T("Other tools")
				}
				name := kit.Humanize(t.GetName())
				return strings.ToUpper(name[:1]) + name[1:]
			}},
			{Title: kit.T("Tools"), Width: 7, Align: style.End, Text: func(t *promptv1.Toolset) string { return kit.Number(t.GetTools()) }},
			{Title: kit.T("Size"), Width: 10, Align: style.End, Text: func(t *promptv1.Toolset) string { return kit.Size(float64(t.GetBytes())) }},
			{Title: kit.T("Share"), Width: 16, Text: func(t *promptv1.Toolset) string { return share(t.GetBytes(), r.GetToolBytes()) }},
		},
	})
}

// fileTable lists the prompt's files, including the ones that were left out.
func fileTable(env *kit.Env, r *promptv1.SizeResponse) element.Node {
	return kit.Table(kit.TableProps[*promptv1.ContextFile]{
		Label: kit.T("Prompt files"), Items: r.GetContextFiles(), Key: (*promptv1.ContextFile).GetPath, NoSort: true,
		Empty: kit.T("No prompt files were found, such as AGENTS.md or SOUL.md."),
		Columns: []kit.Column[*promptv1.ContextFile]{
			{Title: kit.T("File"), Width: style.Fr(3), Text: (*promptv1.ContextFile).GetPath},
			{Title: kit.T("Type"), Width: style.Fr(2), Quiet: true, Text: (*promptv1.ContextFile).GetLabel},
			{Title: kit.T("State"), Width: 12, Text: func(f *promptv1.ContextFile) string { return fileState(f.GetStatus()) },
				Tone: func(f *promptv1.ContextFile) style.Tone {
					switch {
					case f.GetStatus() == "loaded":
						return style.Success
					case f.GetLoaded():
						return style.Warning
					}
					return style.Neutral
				}},
			{Title: kit.T("Characters"), Width: 11, Align: style.End, Text: func(f *promptv1.ContextFile) string { return kit.Number(f.GetChars()) }},
			{Title: kit.T("Tokens"), Width: 8, Align: style.End, Text: func(f *promptv1.ContextFile) string { return kit.Number(f.GetTokens()) }},
		},
		OnOpen: func(f *promptv1.ContextFile) { env.Copy(f.GetPath()) },
		Actions: func(f *promptv1.ContextFile) []kit.Action {
			return []kit.Action{{Label: kit.T("Copy path"), Key: "y", Do: func() { env.Copy(f.GetPath()) }}}
		},
	})
}

// fileState returns the display name for a prompt file's status.
func fileState(status string) string {
	switch status {
	case "loaded":
		return kit.T("Read")
	case "truncated":
		return kit.T("Cut short")
	case "flagged":
		return kit.T("Suspicious")
	case "shadowed":
		return kit.T("Hidden")
	case "blocked":
		return kit.T("Blocked")
	case "empty":
		return kit.T("Empty")
	case "unreadable":
		return kit.T("Unreadable")
	case "skipped":
		return kit.T("Left out")
	}
	return kit.Humanize(status)
}

// everyProps are the props of everySurface.
type everyProps struct {
	surfaces *promptv1.SurfacesResponse
	folder   string
	pick     func(name string)
}

// surfaceRow is a surface with its prompt size, once that is known.
type surfaceRow struct {
	surface *promptv1.Surface
	size    *promptv1.SizeResponse
	err     error
}

// surfaceRows wraps the surfaces measured so far in a type that a stream can emit.
type surfaceRows struct {
	rows []surfaceRow
}

// everySurface measures the prompt for each surface in turn and compares the results.
var everySurface = component.New(func(c *state.Ctx, props everyProps) element.Node {
	env := kit.Use(c)
	all := kit.UseStream(c, func(ctx context.Context, emit func(*surfaceRows)) error {
		rows := make([]surfaceRow, len(props.surfaces.GetSurfaces()))
		tell := func() { emit(&surfaceRows{rows: append([]surfaceRow(nil), rows...)}) }
		for i, o := range props.surfaces.GetSurfaces() {
			rows[i].surface = o
		}
		tell()
		for i := range rows {
			rows[i].size, rows[i].err = prompts(env).Size(ctx, &promptv1.SizeRequest{
				Directory: props.folder, Platform: rows[i].surface.GetName(),
			})
			if ctx.Err() != nil {
				return nil
			}
			tell()
		}
		return nil
	}, props.folder, props.surfaces)
	// measured returns a function that formats a surface's size once its prompt has been measured.
	measured := func(value func(r *promptv1.SizeResponse) string) func(o surfaceRow) string {
		return func(o surfaceRow) string {
			switch {
			case o.err != nil:
				return "-"
			case o.size == nil:
				return "..."
			}
			return value(o.size)
		}
	}
	return kit.Load(all, func(found *surfaceRows) element.Node {
		if found == nil {
			return nil
		}
		var wrong element.Node
		for _, o := range found.rows {
			if o.err != nil {
				wrong = kit.Banner(style.Warning, kit.Said(o.err))
			}
		}
		return column(wrong, focused(kit.Table(kit.TableProps[surfaceRow]{
			Label: kit.T("Surfaces"), Items: found.rows, Key: func(o surfaceRow) string { return o.surface.GetName() }, NoSort: true,
			Columns: []kit.Column[surfaceRow]{
				{Title: kit.T("Surface"), Width: style.Fr(2), Text: func(o surfaceRow) string {
					if o.surface.GetName() == props.surfaces.GetCaller() {
						return kit.T("%s (this window)", o.surface.GetTitle())
					}
					return o.surface.GetTitle()
				}},
				{Title: kit.T("Prompt"), Width: 11, Align: style.End, Text: measured(func(r *promptv1.SizeResponse) string {
					return kit.Size(float64(r.GetBytes()))
				})},
				{Title: kit.T("Tools"), Width: 7, Align: style.End, Text: measured(func(r *promptv1.SizeResponse) string {
					return kit.Number(r.GetTools())
				})},
				{Title: kit.T("Tool size"), Width: 14, Align: style.End, Text: measured(func(r *promptv1.SizeResponse) string {
					return kit.Size(float64(r.GetToolBytes()))
				})},
				{Title: kit.T("Total"), Width: 11, Align: style.End, Text: measured(func(r *promptv1.SizeResponse) string {
					return kit.Size(float64(r.GetBytes() + r.GetToolBytes()))
				})},
			},
			OnOpen: func(o surfaceRow) { props.pick(o.surface.GetName()) },
			Actions: func(o surfaceRow) []kit.Action {
				return []kit.Action{{Label: kit.T("Show parts"), Key: "u", Do: func() { props.pick(o.surface.GetName()) }}}
			},
		})))
	})
})

// elsewhereProps are the props of elsewhere.
type elsewhereProps struct {
	profile, surface string
}

// elsewhere shows another profile's prompt size. The call that measures parts only works in the window's profile, so this view runs the
// slash command instead. To see the tables, the user can switch the window to the other profile.
var elsewhere = component.New(func(c *state.Ctx, props elsewhereProps) element.Node {
	env, session := kit.Use(c), kit.UseSession(c)
	said := kit.UseQuery(c, func(ctx context.Context) (*agentv1.CommandResponse, error) {
		return agent(env).Command(ctx, &agentv1.CommandRequest{
			SessionId: session.ID, Line: strings.TrimSpace("/size @" + props.profile + " " + props.surface), Surface: kit.Surface,
			Folder: kit.Or(session.Folder, env.Folder), RequestId: uuid.NewString(),
		})
	}, props.profile, props.surface)
	return kit.Body(kit.BodyProps{
		About: kit.T("A new session's prompt in the profile %s.", props.profile), Scroll: true,
		Actions: []kit.Action{
			{Label: kit.T("Switch to this profile"), Key: "p", Primary: true,
				Run: func(ctx context.Context) error { return env.SwitchProfile(ctx, props.profile) }},
			{Label: kit.T("Measure again"), Key: "r", Do: said.Reload},
		},
	}, kit.Load(said, func(r *agentv1.CommandResponse) element.Node {
		return component.Markdown(component.MarkdownProps{Content: r.GetOutput()})
	}))
})
