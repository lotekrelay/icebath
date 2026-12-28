package tui

import (
	"slices"
	"strings"

	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

type shellProps struct {
	env  *kit.Env
	ctrl *chat.Controller
	asks *chat.Asks
}

// shell is the program after it has reached a server: a header with the current location, the chat or the open view, pending
// prompts, the composer, a line about the session, and the keys.
var shell = component.New(func(c *state.Ctx, props shellProps) element.Node {
	env, ctrl := props.env, props.ctrl
	pages := kit.UsePages(c)
	finding, find := state.UseState(c, false)
	chatting := len(pages) == 0

	commands := []component.Command{
		{Item: component.Item{ID: paletteID, Label: kit.T("Go to"), Group: kit.T("icebath")}, Keys: []string{"ctrl+k"}, Global: true,
			Run: func() { find(true) }},
		{Item: component.Item{Label: kit.T("Sessions"), Group: kit.T("icebath")}, Keys: []string{"ctrl+r"}, Global: true,
			Run: func() { env.Open("resume", "") }},
		{Item: component.Item{Label: kit.T("New session"), Group: kit.T("icebath")}, Keys: []string{"ctrl+n"}, Global: true,
			Run: env.NewSession},
		{Item: component.Item{Label: kit.T("Back"), Group: kit.T("icebath"), Disabled: chatting}, Keys: []string{"esc", "alt+left"},
			Run: func() { env.Back() }},
		{Item: component.Item{Label: kit.T("Chat"), Group: kit.T("icebath"), Disabled: chatting}, Keys: []string{"ctrl+l"}, Global: true,
			Run: env.Home},
		{Item: component.Item{Label: kit.T("Quit"), Group: kit.T("icebath")}, Keys: []string{"ctrl+q"}, Global: true,
			Run: ctrl.Quit},
	}
	component.UseCommands(c, commands...)

	open := make([]element.Node, len(pages))
	for i, p := range pages {
		open[i] = element.Activity(i == len(pages)-1, pageHost(pageProps{page: p, trail: trail(pages[:i+1])})).Key(p.Key)
	}
	return component.Col(component.Props{Width: style.Full, Height: style.Full},
		header(headerProps{env: env, pages: pages}),
		element.Activity(chatting, chat.Conversation(ctrl)),
		element.Fragment(open...),
		chat.Prompts(ctrl, props.asks),
		element.Activity(chatting, chat.Composer(ctrl)),
		chat.Status(ctrl),
		component.HelpBar(component.HelpBarProps{
			Props: component.Props{Style: style.Style{Padding: style.XY(2, 0), FlexShrink: style.Off}}, Expandable: true,
		}),
		palette(paletteProps{env: env, ctrl: ctrl, shown: state.Bind(finding, find)}),
	)
})

// paletteID identifies the command that opens the palette. The palette leaves this command out.
const paletteID = "palette"

// trail returns the page titles down to the open page.
func trail(pages []kit.Page) []string {
	titles := make([]string, len(pages))
	for i, p := range pages {
		titles[i] = p.Title
	}
	return titles
}

type headerProps struct {
	env   *kit.Env
	pages []kit.Page
}

// header is the line at the top: the program, its profile and server, and the open session or view.
var header = component.New(func(c *state.Ctx, props headerProps) element.Node {
	theme := state.Use(c, app.Theme)
	profile := kit.UseProfile(c)
	session := kit.UseSession(c)
	running := 0
	for _, task := range kit.UseTasks(c) {
		if !state.Use(c, task.State()).Ended {
			running++
		}
	}
	reach := props.env.Client.Reach()
	quiet, faint := style.Style{Ink: style.Ink{FG: theme.FGSecondary}}, style.Style{Ink: style.Ink{FG: theme.Border}}
	where := kit.T("this program")
	if reach.Server != "" {
		where = strings.TrimPrefix(strings.TrimPrefix(reach.Server, "http://"), "https://")
	}
	title := kit.Or(session.Title, kit.T("New session"))
	if n := len(props.pages); n > 0 {
		title = strings.Join(trail(props.pages), " › ")
	}
	var fell element.Node
	if reach.Fell != "" {
		fell = kit.Badge(kit.T("fallback"), style.Warning)
	}
	var tasks element.Node
	if running > 0 {
		tasks = component.Button(component.ButtonProps{Props: component.Props{
			Label: kit.N(running, "%d task running", "%d tasks running", running), TabIndex: -1,
			Style:     style.Style{Height: 1, Surface: style.Surface{Material: style.Plain}, Ink: style.Ink{FG: theme.Primary}},
			Listeners: kit.OnClick(func() { props.env.Open("tasks", "") }),
		}})
	}
	return component.Row(component.Props{Gap: 1, Height: 1, FlexShrink: style.Off, Padding: style.XY(2, 0), AlignItems: style.Center},
		component.Text("◆ icebath", style.Style{Ink: style.Ink{FG: theme.Primary, Attrs: style.Bold}, FlexShrink: style.Off}),
		component.Text("·", faint),
		component.Text(kit.Or(profile, "default"), quiet, style.Style{FlexShrink: style.Off}),
		component.Text("@", faint, style.Style{When: style.When{style.MaxWidth(79): {Display: style.DisplayNone}}}),
		component.Text(where, quiet, style.Style{
			TextWrap: style.WrapTruncate, When: style.When{style.MaxWidth(79): {Display: style.DisplayNone}},
		}),
		fell,
		component.Text("·", faint),
		component.Text(title, style.Style{Ink: style.Ink{FG: theme.FGHighlight, Attrs: style.Bold}, TextWrap: style.WrapTruncate}),
		component.Spacer(),
		tasks,
		component.ToastTrigger(component.ButtonProps{Props: component.Props{
			TabIndex: -1, Style: style.Style{Height: 1, Surface: style.Surface{Material: style.Plain}},
		}}),
	)
})

type pageProps struct {
	page  kit.Page
	trail []string
}

// pageHost shows a page. A failure in a view stays inside that view.
var pageHost = component.New(func(c *state.Ctx, props pageProps) element.Node {
	return component.Col(component.Props{Style: kit.Fill},
		element.ErrorBoundary(element.ErrorBoundaryProps{Fallback: broken},
			element.Suspense(kit.Loading(""), props.page.Node),
		),
	)
})

// broken replaces a view that has failed.
func broken(err error, _ element.ErrorInfo, reset func()) element.Node {
	return component.Card(component.CardProps{
		Props: component.Props{Style: style.Style{Surface: style.Surface{Tone: style.Danger}, Margin: style.XY(2, 1)}},
		Parts: component.Parts{
			Title: kit.T("This view failed"),
			Actions: component.Button(component.ButtonProps{Props: component.Props{
				Label: kit.T("Open again"), Listeners: kit.OnClick(reset),
			}}),
		},
	}, component.Text(kit.Said(err)))
}

type paletteProps struct {
	env   *kit.Env
	ctrl  *chat.Controller
	shown state.Binding[bool]
}

// palette lists every destination and action: every view, every slash command from the server, and the commands that are active on
// the screen.
var palette = component.New(func(c *state.Ctx, props paletteProps) element.Node {
	env, ctrl := props.env, props.ctrl
	mounted := state.Use(c, component.Commands)
	if !props.shown.Get() {
		// The list is built only when the palette opens, because it has hundreds of entries.
		return component.CommandPalette(component.CommandPaletteProps{Open: props.shown, Commands: []component.Command{}})
	}
	var all []component.Command
	for _, v := range env.Views() {
		all = append(all, component.Command{
			Item: component.Item{
				ID: "view:" + v.ID, Label: v.Title, Description: v.About, Group: kit.Or(v.Group, kit.T("Views")),
				Keywords: append(slices.Clone(v.Keywords), append([]string{v.ID}, v.Aliases...)...),
			},
			Run: func() { env.Open(v.ID, "") },
		})
	}
	for _, k := range mounted {
		if k.ID != paletteID && !k.Disabled {
			all = append(all, k)
		}
	}
	for _, k := range ctrl.Commands() {
		line := "/" + k.GetName()
		all = append(all, component.Command{
			Item: component.Item{
				ID: "slash:" + k.GetName(), Label: line, Description: k.GetHelp(), Group: kit.T("Commands"),
				Keywords: k.GetAliases(),
			},
			Run: func() {
				// A command that requires an argument goes to the composer, where the user completes it.
				env.Home()
				if k.GetArgumentRequired() {
					ctrl.SetDraft(line + " ")
					return
				}
				ctrl.Submit(line)
			},
		})
	}
	return component.CommandPalette(component.CommandPaletteProps{
		Open: props.shown, Commands: all, Grouped: true, MaxRows: 16,
		Filter: component.Filter{Placeholder: kit.T("Go to a view or run a command")},
	})
})
