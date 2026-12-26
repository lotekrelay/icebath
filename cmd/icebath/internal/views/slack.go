package views

import (
	"context"
	"fmt"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	slackv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/slack/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/slack/v1/slackv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// slackView shows what a Slack app needs to talk to the agent: the complete app manifest, the steps that install it, and the slash
// commands it offers.
func slackView() View {
	return View{
		Target: "slack", Also: []string{"slackapp", "slackmanifest"}, Title: "Slack app", About: "Build the Slack app manifest and see the steps that install it",
		Group: GroupChannels, Words: "slack manifest app socket mode slash commands bot",
		Render: func(open Open) m.Node { return slackPage(open) },
	}
}

// slackAsk is how the user wants the Slack app built.
type slackAsk struct {
	// name is the app and bot name, and about its short description. The server writes its own when they are left out
	name, about string
	// long is the description for the app catalog, empty to leave it out
	long string
	// experience is how people talk to the app in Slack
	experience slackv1.Experience
	// address is the request URL written on each command. The server writes a placeholder when it is left out
	address string
}

// slackExperiences are the build form's options for how people talk to the app in Slack.
func slackExperiences(w *lang.Language) []kit.Option {
	return []kit.Option{
		{Value: "assistant", Title: w.T("Side-panel agent"), About: w.T("Threads in a side panel, and direct messages")},
		{Value: "agent", Title: w.T("Messages tab agent"), About: w.T("In the Messages tab, with the channel you look at passed along")},
		{Value: "none", Title: w.T("Plain bot"), About: w.T("Direct messages and mentions only")},
	}
}

// slackExperience returns the experience a choice of the build form stands for.
func slackExperience(choice string) slackv1.Experience {
	switch choice {
	case "agent":
		return slackv1.Experience_EXPERIENCE_AGENT
	case "none":
		return slackv1.Experience_EXPERIENCE_NONE
	}
	return slackv1.Experience_EXPERIENCE_ASSISTANT_UNSPECIFIED
}

// slackChoice returns the choice of the build form an experience stands for.
func slackChoice(experience slackv1.Experience) string {
	switch experience {
	case slackv1.Experience_EXPERIENCE_AGENT:
		return "agent"
	case slackv1.Experience_EXPERIENCE_NONE:
		return "none"
	}
	return "assistant"
}

// slackNote says in the window's language how the manifest is built: the way people talk to the app.
func slackNote(w *lang.Language, experience slackv1.Experience) string {
	switch experience {
	case slackv1.Experience_EXPERIENCE_AGENT:
		return w.T("Built as a Messages tab agent")
	case slackv1.Experience_EXPERIENCE_NONE:
		return w.T("Built as a plain bot")
	}
	return w.T("Built as a side-panel agent")
}

// slackCommandRows draws the slash commands the manifest offers, the names in one column with each description and usage beside its
// name, and the commands left out by Slack's limit.
func slackCommandRows(th m.Theme, w *lang.Language, commands []*slackv1.SlashCommand, left []string) []m.Node {
	rows := make([]m.Node, 0, len(commands)+1)
	column := 0
	for _, command := range commands {
		column = max(column, m.StringWidth("/"+command.GetName()))
	}
	column = min(column, 24)
	for _, command := range commands {
		spans := []m.Span{m.S(kit.OneLine(command.GetDescription()), m.NewStyle().FGColor(th.FGSecondary))}
		if usage := kit.OneLine(command.GetUsage()); usage != "" {
			spans = append(spans, m.S("  /"+command.GetName()+" "+usage, m.NewStyle().FGColor(kit.Faint(th))))
		}
		rows = append(rows, m.Row(m.Props{Key: command.GetName(), Style: m.NewStyle().WPct(100).GapAll(2)},
			m.Text("/"+command.GetName(), m.NewStyle().W(column).Fixed().FGColor(th.FGHighlight).NoWrapText().Truncate()),
			m.RichText(m.Props{Style: m.NewStyle().Flex(1).MinW(0).WrapMode(m.WrapWord)}, spans...),
		))
	}
	if len(left) > 0 {
		rows = append(rows, m.Text(w.T("Slack allows 50 slash commands for each app. These stay reachable as /icebath followed by the name: %s.",
			strings.Join(left, ", ")), m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	}
	return rows
}

// slackPage draws the complete Slack app manifest with the steps that install it, and the slash commands part on its own, and
// builds the manifest the way the user asks, saves it in the profile folder and copies it.
var slackPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	first, asked, keep := "app", slackAsk{}, false
	// /slackmanifest stands for the slash commands part of the manifest, so the view opens on it by that name.
	if strings.EqualFold(open.Name, "slackmanifest") {
		first = "commands"
	}
	for _, word := range strings.Fields(strings.ToLower(open.Argument)) {
		switch word {
		case "assistant", "agent", "none":
			asked.experience = slackExperience(word)
		case "save":
			keep = true
		case "commands":
			first = "commands"
		case "app", "manifest":
			first = "app"
		}
	}
	tab, setTab := m.UseState(c, first)
	build, setBuild := m.UseState(c, asked)
	saved, setSaved := m.UseState(c, (*slackv1.AppResponse)(nil))
	acted := m.UseRef(c, false)
	built := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*slackv1.AppResponse, error) {
		return slackv1connect.NewSlackServiceClient(conn).App(ctx, &slackv1.AppRequest{Name: build.name, Description: build.about,
			LongDescription: build.long, Experience: build.experience, RequestUrl: build.address})
	}, nil, build)
	portion := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*slackv1.ManifestResponse, error) {
		if tab != "commands" {
			return nil, nil
		}
		return slackv1connect.NewSlackServiceClient(conn).Manifest(ctx, &slackv1.ManifestRequest{RequestUrl: build.address})
	}, nil, tab, build.address)

	save := func() {
		run.Do(w.T("Slack app"), func(ctx context.Context, conn core.Conn) error {
			answer, err := slackv1connect.NewSlackServiceClient(conn).App(ctx, &slackv1.AppRequest{Name: build.name, Description: build.about,
				LongDescription: build.long, Experience: build.experience, RequestUrl: build.address, Save: true})
			if err != nil {
				return err
			}
			setSaved(answer)
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Slack app"), Text: w.T("Saved the manifest to %s.", kit.Tilde(answer.GetPath())), Key: "slack"})
			return nil
		})
	}
	edit := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Edit the Slack app"), Action: w.As("verb", "Build"), Close: close,
				About: w.T("Leave a field out to keep what icebath writes by default."),
				Fields: []kit.Field{
					{Key: "experience", Label: w.T("Messaging experience"), Kind: kit.FieldChoice, Options: slackExperiences(w),
						Value: slackChoice(build.experience)},
					{Key: "name", Label: w.T("Name"), Hint: "icebath", Value: build.name, Help: w.T("Slack shows up to 35 characters of the app name.")},
					{Key: "about", Label: w.T("Short description"), Value: build.about, Help: w.T("Slack keeps up to 140 characters.")},
					{Key: "long", Label: w.T("App catalog description"), Kind: kit.FieldLong, Value: build.long,
						Help: w.T("Write 175 to 4000 characters, or leave the field empty.")},
					{Key: "address", Label: w.T("Request URL"), Value: build.address,
						Help: w.T("Written on each command. Socket Mode does not use it.")},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					next := slackAsk{name: strings.TrimSpace(values["name"]), about: strings.TrimSpace(values["about"]),
						long: strings.TrimSpace(values["long"]), experience: slackExperience(values["experience"]),
						address: strings.TrimSpace(values["address"])}
					// The server checks the values first, so a value it refuses keeps the form open with its reason.
					_, err := core.Call(app, func(_ context.Context, conn core.Conn) (*slackv1.AppResponse, error) {
						return slackv1connect.NewSlackServiceClient(conn).App(ctx, &slackv1.AppRequest{Name: next.name, Description: next.about,
							LongDescription: next.long, Experience: next.experience, RequestUrl: next.address})
					})
					if err != nil {
						return err
					}
					setBuild(next)
					setSaved(nil)
					return nil
				}})
		})
	}
	copyText := func(text, said string) {
		clip.Copy(text)
		app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Slack app"), Text: said, Key: "slack-copy"})
	}

	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !built.Ready {
			return nil
		}
		acted.Current = true
		if keep {
			save()
		}
		return nil
	}, built.Ready)

	page := kit.PageProps{Title: w.T("Slack app"), Note: slackNote(w, build.experience), Tab: tab, OnTab: setTab, Close: open.Close,
		Busy: run.Busy || built.Loading && built.Ready,
		Tabs: []kit.Tab{{ID: "app", Title: w.T("App manifest")}, {ID: "commands", Title: w.T("Slash commands")}}}
	settings := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting("gateway.slack") }}
	chatapps := kit.Action{Key: "a", Title: w.T("chat apps"), Run: func() { nav.Open("chatapps", "slack") }}
	again := kit.Action{Key: "R", Title: w.T("refresh"), Run: func() {
		built.Reload()
		portion.Reload()
	}}

	if tab == "commands" {
		part := portion.Value
		page.Actions = []kit.Action{
			{Key: "c", Title: w.T("copy commands"), Main: true, Off: off(part.GetManifestJson() == "", w.T("The commands are still being read.")),
				Run: func() { copyText(part.GetManifestJson(), w.T("Copied the slash commands part of the manifest.")) }},
			settings, chatapps, again,
		}
		if part == nil {
			return m.Fragment(kit.Page(page, kit.Empty(kit.EmptyProps{Loading: portion.Problem == "", Problem: portion.Problem,
				Action: &kit.Action{Title: w.T("Refresh"), Run: again.Run}}))).Key("commands")
		}
		return m.Fragment(kit.Page(page, kit.Scroll("slack-commands",
			kit.Heading(th, w.N(len(part.GetCommands()), "%d slash command", "%d slash commands", len(part.GetCommands())),
				w.T("Merge this part into an existing app's manifest, so each command gets its own slash command in Slack.")),
			kit.Buttons("slack-commands-act", page.Actions[0], settings, chatapps),
			kit.Part(th, w.T("Commands"), slackCommandRows(th, w, part.GetCommands(), part.GetLeftOut())...),
			kit.Part(th, w.T("Manifest part"), kit.Block(th, part.GetManifestJson())),
		))).Key("commands")
	}

	manifest := built.Value
	if saved != nil {
		manifest = saved
	}
	copyAct := kit.Action{Key: "c", Title: w.T("copy manifest"), Main: true, Off: off(manifest.GetManifestJson() == "", w.T("The manifest is still being built.")),
		Run: func() { copyText(manifest.GetManifestJson(), w.T("Copied the Slack app manifest.")) }}
	editAct := kit.Action{Key: "e", Title: w.T("edit"), Run: edit}
	saveAct := kit.Action{Key: "w", Title: w.T("save to a file"), Off: off(manifest.GetManifestJson() == "", w.T("The manifest is still being built.")),
		Run: save}
	page.Actions = []kit.Action{copyAct, editAct, saveAct, settings, chatapps, again}
	if manifest == nil {
		return m.Fragment(kit.Page(page, kit.Empty(kit.EmptyProps{Loading: built.Problem == "", Problem: built.Problem,
			Action: &kit.Action{Title: w.T("Refresh"), Run: again.Run}}))).Key("app")
	}
	steps := make([]string, 0, len(manifest.GetSteps()))
	for n, step := range manifest.GetSteps() {
		steps = append(steps, fmt.Sprintf("%d. %s", n+1, step))
	}
	count := w.Number(len(manifest.GetCommands()))
	if left := len(manifest.GetLeftOut()); left > 0 {
		count = w.T("%s, plus %d more through /icebath", count, left)
	}
	return m.Fragment(kit.Page(page, kit.Scroll("slack-app",
		kit.Heading(th, w.T("Slack app manifest"), w.T("Paste it into Create New App, From an app manifest, or into your app's App Manifest.")),
		kit.Facts([]kit.Fact{
			{Name: w.T("Slash commands"), Value: count},
			{Name: w.T("Saved to"), Value: kit.Tilde(manifest.GetPath()), Code: true},
		}),
		kit.Buttons("slack-act", copyAct, editAct, saveAct, settings, chatapps),
		kit.Part(th, w.T("Steps"), kit.Prose(strings.Join(steps, "\n"))),
		kit.Part(th, w.T("Manifest"), kit.Block(th, manifest.GetManifestJson())),
	))).Key("app")
})
