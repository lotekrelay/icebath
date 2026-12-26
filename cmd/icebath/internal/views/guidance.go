package views

import (
	"cmp"
	"context"
	"errors"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	securityguidancev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/securityguidance/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/securityguidance/v1/securityguidancev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// guidanceSection is the settings section of security guidance, and guidanceModeKey the setting of how it answers a dangerous write.
const (
	guidanceSection = "security_guidance"
	guidanceModeKey = "security_guidance.mode"
)

// The security guidance view's tabs.
const (
	guidanceTabStatus   = "status"
	guidanceTabPatterns = "patterns"
)

// guidanceView is the view for warnings the agent gets when it writes dangerous code: whether they are on, how a dangerous write is
// answered, and every pattern with its matches.
func guidanceView() View {
	return View{
		Target: "security-guidance", Title: "Security guidance", About: "Warn the agent when it writes dangerous code, or block the write",
		Group: GroupSafety, Words: "dangerous code patterns warnings block scan injection unsafe",
		Render: func(open Open) m.Node { return guidancePage(open) },
	}
}

// guidanceOpening is what the security guidance view opens on.
type guidanceOpening struct {
	// tab is the tab that shows first
	tab string
	// choose is the pattern to choose
	choose string
	// scan is a path to scan as the view opens
	scan string
	// respond opens the choice of how a dangerous write is answered
	respond bool
}

// guidanceOpen reads what the security guidance view is opened with: status, rules, rule with a name, scan with a path, or on, off
// and mode.
func guidanceOpen(argument string) guidanceOpening {
	word, rest, _ := strings.Cut(strings.TrimSpace(argument), " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(word) {
	case "", "status":
		return guidanceOpening{tab: guidanceTabStatus}
	case "rules":
		return guidanceOpening{tab: guidanceTabPatterns}
	case "rule":
		name, _, _ := strings.Cut(rest, " ")
		return guidanceOpening{tab: guidanceTabPatterns, choose: name}
	case "scan":
		return guidanceOpening{tab: guidanceTabPatterns, scan: rest}
	case "on", "off", "mode":
		return guidanceOpening{tab: guidanceTabStatus, respond: true}
	}
	return guidanceOpening{tab: guidanceTabPatterns, choose: word}
}

// guidancePage draws the security guidance status and its patterns, which the server sends, switches guidance and each pattern,
// sets how a dangerous write is answered, and scans a file or a text.
var guidancePage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	link := kit.UseLink(c)
	clip := m.UseClipboard(c)
	opening := guidanceOpen(open.Argument)
	tab, setTab := m.UseState(c, opening.tab)
	folder := m.UseStoreSelect(c, app.Shown, func(s core.Shown) string { return approvalsSelect(s).folder })
	localFolder := ""
	if link.Reach.Local || link.Reach.Server == "" {
		localFolder = app.Folder
	}
	status, ready := kit.UseFollow(c, func(ctx context.Context, app *core.App, each func(*securityguidancev1.StatusResponse)) func() {
		client := app.Client()
		if client == nil {
			return nil
		}
		return client.FollowSecurityGuidance(ctx, &securityguidancev1.StatusRequest{}, each, icebath.FollowOptions{}).Stop
	})
	modes := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Key: guidanceModeKey})
	}, nil)

	command := func(lines ...string) {
		run.Do(w.T("Security guidance"), func(ctx context.Context, conn core.Conn) error {
			said := make([]string, 0, len(lines))
			for _, line := range lines {
				answer, err := securityguidancev1connect.NewSecurityGuidanceServiceClient(conn).Command(ctx, &securityguidancev1.CommandRequest{
					Line: line, Cwd: cmp.Or(folder, localFolder)})
				if err != nil {
					return err
				}
				said = append(said, answer.GetSaid())
			}
			app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Security guidance"), Text: strings.Join(said, " "), Key: "guidance"})
			return nil
		})
	}
	respond := func() {
		current := "off"
		if status.GetEnabled() {
			current = status.GetMode()
		}
		options := []kit.Option{{Value: "off", Title: w.T("Off"), About: w.T("The agent writes dangerous code without a warning")}}
		for _, option := range modes.Value.GetOptions() {
			options = append(options, kit.Option{Value: option.GetValue(), Title: cmp.Or(option.GetTitle(), option.GetValue()),
				About: option.GetDescription(), Off: option.GetUnavailable()})
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("When the agent writes dangerous code"), Options: options, Current: current, Close: close,
				Loading: modes.Loading && !modes.Ready, Problem: modes.Problem,
				Submit: func(_ context.Context, value string) error {
					switch {
					case value == "off":
						command("off")
					case !status.GetEnabled():
						command("on", "mode "+value)
					default:
						command("mode " + value)
					}
					return nil
				}})
		})
	}
	scan := func(path string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Scan for dangerous code"), Action: w.T("Scan"), Close: close,
				About: w.T("See which patterns a file or a piece of code matches, and the guidance the agent would receive."),
				Fields: []kit.Field{
					{Key: "path", Label: w.T("File"), Value: path, Hint: "src/server.js",
						Help: w.T("A file on the host, or where the code below would be written. A relative path starts in the session's folder.")},
					{Key: "text", Label: w.As("source code", "Code"), Kind: kit.FieldLong, Help: w.T("Code to scan instead of the file.")},
				},
				Submit: func(_ context.Context, values map[string]string) error {
					if strings.TrimSpace(values["path"]) == "" && strings.TrimSpace(values["text"]) == "" {
						return errors.New(w.T("Write the path to a file, or paste the code to scan."))
					}
					answer, err := core.Call(app, func(ctx context.Context, conn core.Conn) (*securityguidancev1.ScanResponse, error) {
						return securityguidancev1connect.NewSecurityGuidanceServiceClient(conn).Scan(ctx, &securityguidancev1.ScanRequest{
							Path: strings.TrimSpace(values["path"]), Text: values["text"], Cwd: cmp.Or(folder, localFolder)})
					})
					if err != nil {
						return err
					}
					nav.Ask(func(close func()) m.Node {
						return kit.Show(kit.ShowProps{Title: cmp.Or(answer.GetPath(), w.As("noun", "Scan")), Prose: guidanceScanned(w, answer), Close: close})
					})
					return nil
				},
			})
		})
	}
	m.UseEffect(c, func() m.Cleanup {
		if opening.scan != "" {
			scan(opening.scan)
		}
		return nil
	}, m.OnMount)
	asked := m.UseRef(c, false)
	m.UseEffect(c, func() m.Cleanup {
		if opening.respond && ready && modes.Ready && !asked.Current {
			asked.Current = true
			respond()
		}
		return nil
	}, ready, modes.Ready)

	rules := status.GetRules()
	note := w.T("Off")
	if status.GetEnabled() {
		note = w.T("On")
	}
	loading := off(!ready, w.T("Security guidance is still loading."))
	actions := []kit.Action{
		{Key: "m", Title: w.T("mode"), Run: respond, Main: tab == guidanceTabStatus, Off: loading},
		{Key: "t", Title: w.T("scan"), Run: func() { scan("") }},
		{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(guidanceSection) }},
	}
	if tab == guidanceTabStatus {
		turn := kit.Action{Key: "space", Title: w.T("turn on"), Off: loading, Run: func() { command("on") }}
		if status.GetEnabled() {
			turn = kit.Action{Key: "space", Title: w.T("turn off"), Off: loading, Run: func() { command("off") }}
		}
		actions = append([]kit.Action{turn}, actions...)
	}
	page := kit.PageProps{
		Title: w.T("Security guidance"), Note: note, Actions: actions, Close: open.Close, Busy: run.Busy, Tab: tab, OnTab: setTab,
		Tabs: []kit.Tab{
			{ID: guidanceTabStatus, Title: w.T("Status")},
			{ID: guidanceTabPatterns, Title: w.T("Patterns"), Count: len(rules)},
		},
	}
	if !ready {
		page.Note = ""
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: true}))
	}

	if tab == guidanceTabStatus {
		repeat := w.T("Once for each file in a session")
		if status.GetRepeat() {
			repeat = w.T("On every matching write")
		}
		heading, about := w.T("Security guidance is off"), w.T("The agent writes code without warnings about dangerous patterns.")
		if status.GetEnabled() {
			heading = w.T("Security guidance is on")
			about = strings.TrimSuffix(w.Capital(status.GetResponse()), ".") + "."
		}
		return m.Fragment(kit.Page(page, kit.Scroll("guidance-status",
			kit.Heading(th, heading, about),
			kit.Facts([]kit.Fact{
				{Name: w.T("Warns"), Value: repeat},
				{Name: w.T("Patterns checking"), Value: w.T("%d of %d", status.GetActive(), len(rules))},
			}),
			kit.Buttons("guidance-status-act", actions[:3]...),
			kit.Part(th, w.T("Set by the environment"), kit.Items(th, core.ToneWarn, status.GetOverrides()...)),
		))).Key(guidanceTabStatus)
	}

	return m.Fragment(kit.Browse(kit.BrowseProps[*securityguidancev1.Rule]{
		Page: page, ID: "guidance-patterns", Items: rules, Choose: opening.choose,
		Empty: kit.EmptyProps{Title: w.T("No patterns"), About: w.T("The server has no dangerous code patterns to check.")},
		Row: func(rule *securityguidancev1.Rule) kit.Row {
			row := kit.Row{Key: rule.GetName(), Title: kit.OneLine(cmp.Or(rule.GetTitle(), rule.GetName())), Note: kit.OneLine(rule.GetAbout()),
				Tone: core.ToneGood, Find: rule.GetName()}
			if rule.GetBroken() != "" || rule.GetWarned()+rule.GetRefused() > 0 {
				row.Badge = rule.GetState()
			}
			switch {
			case rule.GetBroken() != "":
				row.Tone = core.ToneError
			case !rule.GetOn():
				row.Plain, row.Dim = true, true
			case !rule.GetActive():
				row.Tone = core.ToneWarn
			}
			return row
		},
		Detail: func(rule *securityguidancev1.Rule) m.Node {
			checking := w.T("Checks what the agent writes")
			switch {
			case !rule.GetOn():
				checking = w.T("Switched off for this profile")
			case rule.GetBroken() != "":
				checking = w.T("Not checking, since the pattern does not compile")
			case !rule.GetActive():
				checking = w.T("Not checking while security guidance is off")
			}
			matches := ""
			if rule.GetBroken() == "" {
				matches = rule.GetState()
			}
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, kit.OneLine(cmp.Or(rule.GetTitle(), rule.GetName())), rule.GetAbout()),
				kit.Facts([]kit.Fact{
					{Name: w.T("Pattern"), Value: rule.GetName(), Code: true},
					{Name: w.T("State"), Value: checking},
					{Name: w.T("Matches"), Value: matches},
					{Name: w.T("Does not compile"), Value: rule.GetBroken(), Tone: core.ToneError},
				}),
				kit.Quiet(th, rule.GetTally()),
			)
		},
		Actions: func(rule *securityguidancev1.Rule) []kit.Action {
			name, on := rule.GetName(), !rule.GetOn()
			title := w.T("turn on")
			if rule.GetOn() {
				title = w.T("turn off")
			}
			flip := func() {
				run.Do(w.T("Security guidance"), func(ctx context.Context, conn core.Conn) error {
					answer, err := securityguidancev1connect.NewSecurityGuidanceServiceClient(conn).Rule(ctx, &securityguidancev1.RuleRequest{
						Name: name, On: on})
					if err == nil {
						app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Security guidance"), Text: answer.GetSaid(), Key: "guidance-rule"})
					}
					return err
				})
			}
			return []kit.Action{
				{Key: "enter", Also: []string{"space"}, Title: title, Main: true, Run: flip},
				{Key: "c", Title: w.T("copy name"), Run: func() { clip.Copy(name) }},
			}
		},
	})).Key(guidanceTabPatterns)
})

// guidanceScanned writes what a scan found as Markdown: the server's sentence, each pattern that matched, and the guidance the agent
// receives for them.
func guidanceScanned(w *lang.Language, answer *securityguidancev1.ScanResponse) string {
	parts := []string{answer.GetSaid()}
	if len(answer.GetFindings()) > 0 {
		lines := make([]string, 0, len(answer.GetFindings()))
		for _, finding := range answer.GetFindings() {
			line := "- **" + cmp.Or(finding.GetTitle(), finding.GetName()) + "**"
			if about := finding.GetAbout(); about != "" {
				line += ": " + about
			}
			lines = append(lines, line)
		}
		parts = append(parts, strings.Join(lines, "\n"))
	}
	if guidance := strings.TrimSpace(answer.GetGuidance()); guidance != "" {
		parts = append(parts, "### "+w.T("Guidance the agent receives"), guidance)
	}
	return strings.Join(parts, "\n\n")
}
