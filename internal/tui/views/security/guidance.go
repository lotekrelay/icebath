package security

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	securityguidancev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/securityguidance/v1/securityguidancev1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// guidanceSection is the settings section for security guidance.
const guidanceSection = "security_guidance"

// guidance makes the server calls for the security guidance view.
type guidance struct {
	env     *kit.Env
	profile string
}

func (g guidance) client() securityguidancev1connect.SecurityGuidanceServiceClient {
	return securityguidancev1connect.NewSecurityGuidanceServiceClient(g.env.Conn())
}

// set writes a security guidance setting. The view follows the status, so the change appears there automatically.
func (g guidance) set(ctx context.Context, title, name string, value any) error {
	return saveSetting(ctx, g.env, g.profile, title, guidanceSection+"."+name, value, nil)
}

// turnRule turns a pattern on or off. The setting lists the disabled patterns, so turnRule first fetches the server's current list.
func (g guidance) turnRule(ctx context.Context, rule *securityguidancev1.Rule) error {
	now, err := g.client().Status(ctx, &securityguidancev1.StatusRequest{Profile: g.profile})
	if err != nil {
		return err
	}
	off := []string{}
	for _, r := range now.GetRules() {
		if r.GetName() != rule.GetName() && !r.GetOn() {
			off = append(off, r.GetName())
		}
	}
	if rule.GetOn() {
		off = append(off, rule.GetName())
	}
	return g.set(ctx, rule.GetTitle(), "rules_off", off)
}

// responses returns the possible responses to dangerous code, as options.
func responses(now string) []kit.Choice {
	all := []kit.Choice{
		{Value: "warn", Label: kit.T("Warn"), About: kit.T("Allow the write and send guidance")},
		{Value: "first", Label: kit.T("Block once"), About: kit.T("Block the first dangerous write to a file, and allow it when the agent tries again")},
		{Value: "block", Label: kit.T("Block"), About: kit.T("Block every dangerous write and send guidance")},
	}
	for i := range all {
		if all[i].Value == now {
			all[i].Badge = kit.T("Current")
		}
	}
	return all
}

// responseName returns a response's display name.
func responseName(mode string) string {
	for _, r := range responses("") {
		if r.Value == mode {
			return r.Label
		}
	}
	return mode
}

// guidanceView shows security guidance. Its argument is [@profile] [status | rules | rule <name> | scan <path>].
var guidanceView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	profile, rest := splitProfile(arg)
	verb, ref := splitVerb(rest)
	g := guidance{env: env, profile: profile}
	status := kit.UseFollow(c, func(ctx context.Context, each func(*securityguidancev1.StatusResponse)) *icebath.Follower {
		return env.Client.FollowSecurityGuidance(ctx, &securityguidancev1.StatusRequest{Profile: profile}, each, icebath.FollowOptions{}).Follower
	}, profile)
	now := status.Value

	turn := kit.Action{Label: kit.T("Turn it on"), Key: "t", Primary: true, Disabled: now == nil,
		Run: func(ctx context.Context) error { return g.set(ctx, kit.T("Security guidance"), "enabled", true) }}
	if now.GetEnabled() {
		turn = kit.Action{Label: kit.T("Turn it off"), Key: "t", Tone: style.Danger,
			Confirm: kit.T("Turn security guidance off? The agent will not be warned when it writes dangerous code."),
			Run:     func(ctx context.Context) error { return g.set(ctx, kit.T("Security guidance"), "enabled", false) }}
	}
	repeat := kit.T("Warn on every match")
	if now.GetRepeat() {
		repeat = kit.T("Warn once per file")
	}
	start := "rules"
	if verb == "scan" {
		start = "scan"
	}
	rule, path := "", ""
	switch verb {
	case "rule":
		rule, _ = splitVerb(ref)
	case "scan":
		path = ref
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Security guidance checks the agent's code for dangerous patterns and suggests safer alternatives."),
		Actions: []kit.Action{
			turn,
			{Label: kit.T("Choose the response"), Key: "m", Disabled: now == nil, Do: func() {
				env.Choose(kit.Choosing{Title: kit.T("Response to dangerous code"), Options: responses(now.GetMode()),
					Pick: func(ctx context.Context, value string) error { return g.set(ctx, kit.T("Response"), "mode", value) }})
			}},
			{Label: repeat, Key: "w", Disabled: now == nil,
				Run: func(ctx context.Context) error {
					return g.set(ctx, kit.T("Repeat warnings"), "repeat", !now.GetRepeat())
				}},
			{Label: kit.T("Settings"), Key: "s", Do: func() { env.Open(kit.SettingsView, guidanceSection) }},
		},
	},
		aboutProfile(profile),
		kit.Load(status, func(r *securityguidancev1.StatusResponse) element.Node {
			tone := style.Success
			if !r.GetEnabled() {
				tone = style.Warning
			}
			often := kit.T("Once per file in a session")
			if r.GetRepeat() {
				often = kit.T("On every match")
			}
			return column(
				kit.Facts(
					kit.Fact{Label: kit.T("Dangerous code warnings"), Value: onOff(r.GetEnabled()), Tone: tone},
					kit.Fact{Label: kit.T("Response"), Value: kit.T("%s: it %s.", responseName(r.GetMode()), r.GetResponse())},
					kit.Fact{Label: kit.T("Warns"), Value: often},
					kit.Fact{Label: kit.T("Active patterns"), Value: kit.T("%d of %d", r.GetActive(), len(r.GetRules()))},
				),
				banners(style.Warning, r.GetOverrides()...),
				kit.Tabs(start,
					kit.Tab{ID: "rules", Label: kit.T("Patterns"), Badge: count(len(r.GetRules())),
						Content: rulesTab(rulesProps{guidance: g, rules: r.GetRules(), rule: rule})},
					kit.Tab{ID: "scan", Label: kit.T("Scan"), Content: scanTab(scanProps{guidance: g, path: path})},
				),
			)
		}),
	)
})

type rulesProps struct {
	guidance guidance
	rules    []*securityguidancev1.Rule
	rule     string
}

// rulesTab lists the patterns and lets the user turn each one on or off.
var rulesTab = component.New(func(c *state.Ctx, props rulesProps) element.Node {
	env := kit.Use(c)
	return lead(kit.Table(kit.TableProps[*securityguidancev1.Rule]{
		Label: kit.T("Patterns"), Items: props.rules, Key: (*securityguidancev1.Rule).GetName, Filter: true,
		Selected: startRow(props.rules, (*securityguidancev1.Rule).GetName, props.rule),
		Columns: []kit.Column[*securityguidancev1.Rule]{
			{Title: kit.T("State"), Width: 8, Text: func(r *securityguidancev1.Rule) string {
				if r.GetBroken() != "" {
					return kit.T("Broken")
				}
				return onOff(r.GetOn())
			}, Tone: func(r *securityguidancev1.Rule) style.Tone {
				switch {
				case r.GetBroken() != "":
					return style.Danger
				case r.GetActive():
					return style.Success
				}
				return style.Neutral
			}},
			{Title: kit.T("Pattern"), Width: style.Fr(1), Text: (*securityguidancev1.Rule).GetTitle},
			{Title: kit.T("Detects"), Width: style.Fr(2), Quiet: true, Text: (*securityguidancev1.Rule).GetAbout},
			{Title: kit.T("Matches"), Width: 14, Text: (*securityguidancev1.Rule).GetState},
		},
		OnOpen: func(r *securityguidancev1.Rule) {
			env.Show(r.GetTitle(), kit.Facts(
				kit.Fact{Label: kit.T("Detects"), Value: r.GetAbout()},
				kit.Fact{Label: kit.T("Name"), Value: r.GetName()},
				kit.Fact{Label: kit.T("Turned on"), Value: yesNo(r.GetOn())},
				kit.Fact{Label: kit.T("Checks the agent's code"), Value: yesNo(r.GetActive())},
				kit.Fact{Label: kit.T("Warned"), Value: kit.Number(r.GetWarned())},
				kit.Fact{Label: kit.T("Blocked"), Value: kit.Number(r.GetRefused())},
				kit.Fact{Label: kit.T("Matches"), Value: kit.Or(r.GetTally(), r.GetState())},
				kit.Fact{Label: kit.T("Problem"), Value: r.GetBroken(), Tone: style.Danger},
			))
		},
		Actions: func(r *securityguidancev1.Rule) []kit.Action {
			if r.GetOn() {
				return []kit.Action{{Label: kit.T("Turn the pattern off"), Key: "o", Tone: style.Warning,
					Confirm: kit.T("Stop checking for \"%s\"? The agent will not be warned about it.", r.GetTitle()),
					Run:     func(ctx context.Context) error { return props.guidance.turnRule(ctx, r) }}}
			}
			return []kit.Action{{Label: kit.T("Turn the pattern on"), Key: "o",
				Run: func(ctx context.Context) error { return props.guidance.turnRule(ctx, r) }}}
		},
	}))
})

type scanProps struct {
	guidance guidance
	path     string // File to scan as soon as the tab opens
}

// scanTab scans a file or some text for the patterns and shows the matches.
var scanTab = component.New(func(c *state.Ctx, props scanProps) element.Node {
	env := kit.Use(c)
	folder := serverFolder(env, kit.UseSession(c))
	found, setFound := state.UseState[*securityguidancev1.ScanResponse](c, nil)
	scan := func(ctx context.Context, request *securityguidancev1.ScanRequest) error {
		request.Profile = props.guidance.profile
		answer, err := props.guidance.client().Scan(ctx, request)
		if err == nil {
			setFound(answer)
		}
		return err
	}
	state.UseEffect(c, func() state.Cleanup {
		if props.path != "" {
			env.Go(kit.T("Scan a file"), func(ctx context.Context) error {
				return scan(ctx, &securityguidancev1.ScanRequest{Path: props.path, Cwd: folder})
			})
		}
		return nil
	}, state.OnMount)

	ask := func(title string, only []string, hints map[string]string) func() {
		return func() {
			env.Ask(title, kit.FormProps{
				Message: &securityguidancev1.ScanRequest{Cwd: folder}, Only: only, Yes: kit.T("Scan"), Hints: hints,
				Labels: map[string]string{"path": kit.T("File"), "text": kit.T("Text"), "cwd": kit.T("Folder")},
				OnSubmit: func(ctx context.Context, m proto.Message) error {
					return scan(ctx, m.(*securityguidancev1.ScanRequest))
				},
			})
		}
	}
	pick := func() {
		env.PickFile(kit.FilePick{Title: kit.T("File to scan"), Pick: func(ctx context.Context, path string) error {
			if icebath.SameComputer(env.Client.Reach().Server) {
				return scan(ctx, &securityguidancev1.ScanRequest{Path: path})
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return errors.New(kit.T("The file %s could not be read: %s.", path, err.Error()))
			}
			return scan(ctx, &securityguidancev1.ScanRequest{Path: filepath.Base(path), Text: string(content)})
		}})
	}
	var result element.Node = kit.Quiet(kit.T("Scan a file or some text to see the guidance the agent would get. Scanning does not change anything."))
	if found != nil {
		result = scanned(found)
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Scan"), Actions: []kit.Action{
		{Label: kit.T("Choose a local file"), Key: "f", Primary: true, Do: pick},
		{Label: kit.T("Scan a file on the server"), Key: "p", Do: ask(kit.T("Scan a file"), []string{"path", "cwd"}, map[string]string{
			"path": kit.T("The path to the file on the server's computer."),
			"cwd":  kit.T("The starting folder for a relative path, on the server's computer."),
		})},
		{Label: kit.T("Scan text"), Key: "x", Do: ask(kit.T("Scan text"), []string{"path", "text"}, map[string]string{
			"path": kit.T("The name of a file to treat the text as, such as app.py. Some patterns only check certain file types."),
			"text": kit.T("The code to scan."),
		})},
	}}, scroll(result))
})

// scanned shows a scan's results.
func scanned(r *securityguidancev1.ScanResponse) element.Node {
	tone := style.Success
	if len(r.GetFindings()) > 0 {
		tone = style.Warning
	}
	all := []element.Node{kit.Banner(tone, r.GetSaid()), kit.Facts(kit.Fact{Label: kit.T("File"), Value: r.GetPath()})}
	// The guidance includes the reminder for every matching pattern. It starts with a line that separates it from a tool's answer.
	told := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(r.GetGuidance()), "---"))
	for _, f := range r.GetFindings() {
		reminder := ""
		if !strings.Contains(told, strings.TrimSpace(f.GetReminder())) {
			reminder = strings.TrimSpace(f.GetReminder())
		}
		all = append(all, component.Col(component.Props{},
			kit.Toned(f.GetTitle(), style.Warning), kit.Quiet(f.GetAbout()), kit.Quiet(reminder)))
	}
	if told != "" {
		all = append(all, kit.Section(kit.T("Guidance for the agent"), component.Text(told)))
	}
	return component.Col(component.Props{Gap: 1}, all...)
}
