package views

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/strs"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

// renderToolsInput renders one labeled input of the Tools view dialogs.
func renderToolsInput(t style.Theme, id, label, placeholder string, value state.Prop[string], mask rune, focus bool, submit func()) element.Node {
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:        id,
						Width:     style.Full,
						Material:  style.Panel,
						Elevation: style.Flat,
						AutoFocus: focus,
					},
					Value: value,
				},
				Placeholder: placeholder,
				OnSubmit:    func(string) { submit() },
			},
			Mask: mask,
		}),
	)
}

// renderToolsTextArea renders one labeled auto-growing multi-line text area inside Tools dialogs.
func renderToolsTextArea(t style.Theme, id, label, placeholder string, value state.Binding[string], maxRows int, focus bool, submit func()) element.Node {
	if maxRows <= 0 {
		maxRows = 4
	}
	return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
		component.Text(label, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		kit.AutoTextArea(kit.AutoTextAreaProps{
			ID:            id,
			Value:         value,
			Placeholder:   placeholder,
			MinRows:       1,
			MaxRows:       maxRows,
			SubmitOnEnter: submit != nil,
			AutoFocus:     focus,
			InModal:       true,
			OnSubmit: func(string) {
				if submit != nil {
					submit()
				}
			},
		}),
	)
}

// renderToolsJSON renders the JSON editor of the MCP dialogs.
func renderToolsJSON(t style.Theme, id string, value state.Prop[string]) element.Node {
	editorBG := kit.CodeEditorBG(t)
	still := style.When{
		style.Hovered:      {BG: editorBG},
		style.Focused:      {BG: editorBG},
		style.FocusVisible: {BG: editorBG},
	}
	return component.Box(component.Props{Width: style.Full, BG: editorBG, Padding: style.XY(1, 0), When: still, FlexShrink: style.Off},
		component.TextArea(component.TextAreaProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{
						ID:     id,
						Width:  style.Full,
						BG:     editorBG,
						Border: style.Border{Frame: style.FrameNone},
						When:   still,
					},
					Value: value,
				},
			},
			Lines:          component.Lines{LineNumbers: true},
			Rows:           8,
			MaxRows:        14,
			ActiveLine:     true,
			ExternalEditor: true,
		}))
}

type toolsPastedMCPServer struct {
	Name     string
	Settings string
}

// toolsParseMCPServersJSON detects pasted {"mcpServers": {"name": {...}, ...}} bundles.
func toolsParseMCPServersJSON(raw string) ([]toolsPastedMCPServer, bool) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &top); err != nil {
		return nil, false
	}
	block, ok := top["mcpServers"]
	if !ok {
		return nil, false
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(block, &servers); err != nil || len(servers) == 0 {
		return nil, false
	}
	names := make([]string, 0, len(servers))
	for k := range servers {
		names = append(names, k)
	}
	slices.Sort(names)
	out := make([]toolsPastedMCPServer, 0, len(names))
	for _, n := range names {
		out = append(out, toolsPastedMCPServer{Name: strings.TrimSpace(n), Settings: string(servers[n])})
	}
	return out, true
}

func toolsSplitWords(raw string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	}) {
		if w = strings.TrimSpace(w); w != "" {
			out = append(out, w)
		}
	}
	return out
}

type mcpAddDialogProps struct {
	Runtime  *rt.Runtime
	Servers  []*mcpv1.Server
	OnClose  func()
	OnNotice func(string)
	OnDone   func()
}

type mcpAddState struct {
	Rev       uint64
	Busy      bool
	Err       string
	Note      string
	DoneTitle string
	Preview   string
	Done      bool
	Link      string
	Code      string
	Status    string
	Paste     bool
	Catalog   *mcpv1.CatalogResponse
}

// mcpAddDialog adds an MCP server from a command, a URL, the catalog, or raw JSON settings.
var mcpAddDialog = component.New(func(c *state.Ctx, p mcpAddDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	curApp := state.Use(c, app.Current)
	storeRef := state.UseRef(c, state.NewStore(mcpAddState{}))
	snap := state.Use(c, storeRef.Current)
	pasteRef := state.UseRef(c, make(chan string, 1))
	cancelRef := state.UseRef[context.CancelFunc](c, nil)

	mode, setMode := state.UseState(c, "command")
	name, setName := state.UseState(c, "")
	command, setCommand := state.UseState(c, "")
	env, setEnv := state.UseState(c, "")
	url, setURL := state.UseState(c, "")
	auth, setAuth := state.UseState(c, "")
	flow, setFlow := state.UseState(c, "")
	token, setToken := state.UseState(c, "")
	include, setInclude := state.UseState(c, "")
	replace, setReplace := state.UseState(c, false)
	keep, setKeep := state.UseState(c, false)
	settings, setSettings := state.UseState(c, "{\n  \"command\": \"\",\n  \"args\": []\n}")
	paste, setPaste := state.UseState(c, "")
	filter, setFilter := state.UseState(c, "")
	entry, setEntry := state.UseState[*mcpv1.Entry](c, nil)
	values, setValues := state.UseState(c, map[string]string{})

	update := func(fn func(*mcpAddState)) {
		storeRef.Current.Update(func(cur mcpAddState) mcpAddState {
			fn(&cur)
			cur.Rev++
			return cur
		})
	}
	fail := func(msg string) {
		update(func(s *mcpAddState) { s.Busy = false; s.Err = msg })
	}
	clearErr := func() {
		if snap.Err != "" {
			update(func(s *mcpAddState) { s.Err = "" })
		}
	}
	bindStr := func(val string, set func(string)) state.Binding[string] {
		return state.Bind(val, func(next string) {
			clearErr()
			set(next)
		})
	}

	hasServer := func(target string) bool {
		for _, s := range p.Servers {
			if s.GetName() == target {
				return true
			}
		}
		return false
	}

	loadCatalog := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			cat, err := svcs.MCP.Catalog(bg, &mcpv1.CatalogRequest{})
			if err != nil {
				fail(rt.DescribeError(err).Message)
				return
			}
			update(func(s *mcpAddState) { s.Catalog = cat })
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		loadCatalog()
		return func() {
			if cancelRef.Current != nil {
				cancelRef.Current()
			}
		}
	}, state.On(p.Runtime))

	finish := func(notice, note string) {
		p.OnDone()
		if p.OnNotice != nil {
			p.OnNotice(notice)
		}
		if note == "" {
			p.OnClose()
			return
		}
		update(func(s *mcpAddState) { s.Busy = false; s.Done = true; s.DoneTitle = notice; s.Note = note })
	}

	runAdd := func(req *mcpv1.AddRequest) {
		svcs := p.Runtime.Services()
		cli := p.Runtime.Client()
		if svcs == nil || svcs.MCP == nil || cli == nil || snap.Busy {
			return
		}
		update(func(s *mcpAddState) { *s = mcpAddState{Rev: s.Rev, Busy: true, Catalog: s.Catalog} })
		bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Minute)
		cancelRef.Current = cancel
		go func() {
			defer cancel()
			switch {
			case icebath.RemoteShell():
				req.Remote = true
			case cli.BrowserElsewhere(bg):
				req.Remote, req.Relay = true, true
			default:
				req.Here, req.Relay = true, true
			}
			stream, err := svcs.MCP.Add(bg, req)
			if err != nil {
				fail(rt.DescribeError(err).Message)
				return
			}
			defer stream.Close()
			for {
				ev, err := stream.Receive()
				if err != nil {
					if errors.Is(err, io.EOF) {
						fail("The server ended the request before it finished.")
					} else if bg.Err() == nil {
						fail(rt.DescribeError(err).Message)
					}
					return
				}
				if step := ev.GetSignIn(); step != nil {
					go followMCPAddSignIn(bg, cli, step, update, pasteRef.Current)
					continue
				}
				done := ev.GetDone()
				if done == nil {
					continue
				}
				if !done.GetAdded() {
					errText := strings.TrimSpace(done.GetError() + "\n" + strings.Join(done.GetIssues(), "\n"))
					if done.GetClass() == "values_required" && len(done.GetMissing()) > 0 {
						var missNames []string
						for _, m := range done.GetMissing() {
							missNames = append(missNames, m.GetName())
						}
						missNote := "Required values: " + strings.Join(missNames, ", ")
						if errText == "" {
							errText = missNote
						} else if !strings.Contains(errText, missNames[0]) {
							errText += "\n" + missNote
						}
					}
					update(func(s *mcpAddState) {
						s.Busy, s.Link, s.Code, s.Status, s.Paste = false, "", "", "", false
						s.Err = errText
					})
					if done.GetClass() == "auth_required" && req.GetUrl() != "" {
						setAuth("header")
					}
					return
				}
				notice := "Added " + done.GetName()
				if !done.GetEnabled() {
					notice += " (off)"
				}
				finish(notice, strings.TrimSpace(done.GetNotice()))
				return
			}
		}()
	}

	previewCatalogConfig := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil || entry == nil || snap.Busy {
			return
		}
		nonSecret := map[string]string{}
		for _, spec := range entry.GetRequires() {
			if spec.GetSecret() {
				continue
			}
			if v := strings.TrimSpace(values[spec.GetName()]); v != "" {
				nonSecret[spec.GetName()] = v
			}
		}
		update(func(s *mcpAddState) { s.Busy = true; s.Err = ""; s.Preview = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			resp, err := svcs.MCP.InstallConfig(bg, &mcpv1.InstallConfigRequest{
				Entry:  entry.GetName(),
				Values: nonSecret,
			})
			update(func(s *mcpAddState) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Preview = indentJSON(resp.GetSettings())
			})
		}()
	}

	saveJSON := func(check bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil || snap.Busy {
			return
		}
		if bundle, isBundle := toolsParseMCPServersJSON(settings); isBundle {
			if !check && !replace {
				var existing []string
				for _, item := range bundle {
					if hasServer(item.Name) {
						existing = append(existing, item.Name)
					}
				}
				if len(existing) > 0 {
					fail("Existing MCP servers would be overwritten: " + strings.Join(existing, ", ") + ". Enable Replace existing to overwrite.")
					return
				}
			}
			update(func(s *mcpAddState) { s.Busy = true; s.Err = ""; s.Note = "" })
			go func() {
				bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 30*time.Second)
				defer cancel()
				for _, item := range bundle {
					resp, err := svcs.MCP.Check(bg, &mcpv1.CheckRequest{Name: item.Name, Settings: item.Settings})
					if err != nil {
						fail(item.Name + ": " + rt.DescribeError(err).Message)
						return
					}
					if len(resp.GetIssues()) > 0 {
						fail(item.Name + ": " + strings.Join(resp.GetIssues(), "\n"))
						return
					}
				}
				if check {
					update(func(s *mcpAddState) {
						s.Busy = false
						s.Note = fmt.Sprintf("Settings are valid (%s)", kit.Plural(len(bundle), "server", "servers"))
					})
					return
				}
				for _, item := range bundle {
					resp, err := svcs.MCP.Save(bg, &mcpv1.SaveRequest{Name: item.Name, Settings: item.Settings})
					if err != nil {
						fail(item.Name + ": " + rt.DescribeError(err).Message)
						return
					}
					if len(resp.GetIssues()) > 0 {
						fail(item.Name + ": " + strings.Join(resp.GetIssues(), "\n"))
						return
					}
				}
				if len(bundle) == 1 {
					finish("Added "+bundle[0].Name, "")
				} else {
					finish("Added "+kit.Plural(len(bundle), "MCP server", "MCP servers"), "")
				}
			}()
			return
		}

		srvName := strings.TrimSpace(name)
		if !check && !replace && hasServer(srvName) {
			fail("An MCP server named " + srvName + " already exists.")
			return
		}
		update(func(s *mcpAddState) { s.Busy = true; s.Err = ""; s.Note = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			var issues []string
			var err error
			if check {
				var resp *mcpv1.CheckResponse
				resp, err = svcs.MCP.Check(bg, &mcpv1.CheckRequest{Name: srvName, Settings: settings})
				issues = resp.GetIssues()
			} else {
				var resp *mcpv1.SaveResponse
				resp, err = svcs.MCP.Save(bg, &mcpv1.SaveRequest{Name: srvName, Settings: settings})
				issues = resp.GetIssues()
			}
			switch {
			case err != nil:
				fail(rt.DescribeError(err).Message)
			case len(issues) > 0:
				fail(strings.Join(issues, "\n"))
			case check:
				update(func(s *mcpAddState) { s.Busy = false; s.Note = "Settings are valid" })
			default:
				finish("Added "+srvName, "")
			}
		}()
	}

	// updateSource downloads an installed source entry again and runs its setup steps.
	updateSource := func(e *mcpv1.Entry) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil || snap.Busy {
			return
		}
		setEntry(e)
		update(func(s *mcpAddState) {
			s.Busy = true
			s.Err = ""
			s.Note = ""
			s.Status = "Downloading " + e.GetName() + "..."
		})
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 10*time.Minute)
			defer cancel()
			resp, err := svcs.MCP.GitInstall(bg, &mcpv1.GitInstallRequest{Entry: e.GetName()})
			update(func(s *mcpAddState) {
				s.Busy, s.Status = false, ""
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				var lines []string
				for _, line := range strings.Split(strings.TrimSpace(resp.GetOutput()), "\n") {
					lines = append(lines, strings.TrimSpace(line))
				}
				s.Note = strings.Join(lines, "\n")
				if resp.GetError() != "" {
					s.Err = resp.GetError()
					return
				}
				s.Done = true
				s.Note = strings.TrimSpace(s.Note + "\nInstalled in " + resp.GetDir())
			})
			if err == nil && resp.GetError() == "" {
				p.OnDone()
			}
		}()
	}

	submit := func() {
		if snap.Busy {
			return
		}
		req := &mcpv1.AddRequest{
			Name:                strings.TrimSpace(name),
			KeepWhenUnreachable: keep,
			Replace:             replace,
			Include:             toolsSplitWords(include),
		}
		switch mode {
		case "command":
			words, err := strs.Shell(command)
			if err != nil {
				fail(err.Error())
				return
			}
			if req.Name == "" || len(words) == 0 {
				fail("Name and command are required.")
				return
			}
			pairs, err := strs.Shell(env)
			if err != nil {
				fail(err.Error())
				return
			}
			req.Command, req.Args, req.Env = words[0], words[1:], map[string]string{}
			for _, pair := range pairs {
				key, val, ok := strings.Cut(pair, "=")
				if !ok {
					fail("Write environment variables as NAME=value.")
					return
				}
				req.Env[key] = val
			}
		case "url":
			if req.Name == "" || strings.TrimSpace(url) == "" {
				fail("Name and URL are required.")
				return
			}
			req.Url, req.Auth = strings.TrimSpace(url), auth
			if auth == "header" {
				req.Token = strings.TrimSpace(token)
			}
			if auth == "oauth" {
				req.Flow = flow
			}
		case "catalog":
			if entry == nil {
				return
			}
			req = &mcpv1.AddRequest{
				Entry:   entry.GetName(),
				Values:  values,
				Replace: replace,
				Include: toolsSplitWords(include),
				Flow:    flow,
			}
		default:
			saveJSON(false)
			return
		}
		runAdd(req)
	}

	resetState := func() {
		update(func(s *mcpAddState) { *s = mcpAddState{Rev: s.Rev, Catalog: s.Catalog} })
	}
	nameInput := func() element.Node {
		return renderToolsInput(t, "mcp-add-name", "Name", "github", bindStr(name, setName), 0, true, submit)
	}
	keepRow := func() element.Node {
		return kit.SettingRow(t, "Save if unreachable", "", "Saves the server disabled if it cannot connect.", component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "mcp-add-keep"},
				Value: state.Bind(keep, setKeep),
			},
		}), false)
	}
	replaceRow := func(conflictName string) element.Node {
		return kit.SettingRow(t, "Replace existing server", "", "Overwrite existing server \""+conflictName+"\".", component.Switch(component.ToggleProps{
			Field: component.Field[bool]{
				Props: component.Props{ID: "mcp-add-replace"},
				Value: state.Bind(replace, setReplace),
			},
		}), false)
	}
	flowBar := func() element.Node {
		return component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text("Sign-in flow", style.Style{FG: t.FGSecondary}),
			kit.SegmentedBar("mcp-add-flow", []kit.SegmentOption{
				{Label: "Auto", Value: ""},
				{Label: "Browser", Value: "browser"},
				{Label: "Device code", Value: "device"},
			}, flow, setFlow),
		)
	}
	includeInput := func() element.Node {
		return renderToolsTextArea(t, "mcp-add-include", "Only include these tools (optional)", "search_issues, get_issue", bindStr(include, setInclude), 4, false, submit)
	}

	var subHeader element.Node
	var body []element.Node
	title := "Add MCP server"
	submitLbl := "Add"
	switch {
	case snap.Done:
		// Only the closing note is shown once the server is added.
	case snap.Busy && (mode != "json") && snap.Preview == "":
		// The form is replaced by progress and sign-in while the request runs.
	case entry != nil:
		title = "Install " + entry.GetName()
		submitLbl = "Install"
		target := entry.GetUrl()
		if target == "" {
			target = strs.Quote(append([]string{entry.GetCommand()}, entry.GetArgs()...)...)
		}
		body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
			component.Text(entry.GetDescription(), style.Style{FG: t.FG, TextWrap: style.WrapWord}),
			component.Text(target, style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
			kit.TextOrNil(entry.GetSource(), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		))
		missing := map[string]bool{}
		for _, spec := range entry.GetMissing() {
			missing[spec.GetName()] = true
		}
		for i, spec := range entry.GetRequires() {
			key := spec.GetName()
			label := spec.GetPrompt()
			if label == "" {
				label = key
			}
			placeholder := spec.GetDefault()
			switch {
			case placeholder != "":
			case !spec.GetRequired():
				placeholder = "Optional"
			case !missing[key]:
				placeholder = "Saved"
			default:
				placeholder = key
			}
			var mask rune
			if spec.GetSecret() {
				mask = '•'
			}
			body = append(body, renderToolsInput(t, "mcp-add-value-"+key, label, placeholder, state.Bind(values[key], func(v string) {
				next := make(map[string]string, len(values)+1)
				for k, held := range values {
					next[k] = held
				}
				next[key] = v
				setValues(next)
			}), mask, i == 0, submit))
		}
		if entry.GetAuth() == "oauth" {
			body = append(body, flowBar())
		}
		body = append(body, includeInput())
		if hasServer(entry.GetName()) {
			body = append(body, replaceRow(entry.GetName()))
		}
		if snap.Preview != "" {
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
				component.Text("Generated settings preview", style.Style{FG: t.FGSecondary}),
				component.Box(component.Props{Width: style.Full, BG: kit.CodeEditorBG(t), Padding: style.XY(1, 0), FlexShrink: style.Off},
					component.Text(snap.Preview, style.Style{FG: t.FG, TextWrap: style.WrapWord})),
			))
		}
	default:
		subHeader = kit.SegmentedBar("mcp-add-mode", []kit.SegmentOption{
			{Label: "Command", Value: "command"},
			{Label: "URL", Value: "url"},
			{Label: "Catalog", Value: "catalog"},
			{Label: "JSON", Value: "json"},
		}, mode, func(next string) {
			resetState()
			setMode(next)
		})
		trimmedName := strings.TrimSpace(name)
		switch mode {
		case "command":
			body = append(body,
				nameInput(),
				renderToolsTextArea(t, "mcp-add-command", "Command", "npx -y @modelcontextprotocol/server-github", bindStr(command, setCommand), 4, false, submit),
				renderToolsTextArea(t, "mcp-add-env", "Environment variables (optional)", "GITHUB_TOKEN=${GITHUB_TOKEN} LOG_LEVEL=info", bindStr(env, setEnv), 4, false, submit),
				includeInput(),
			)
			if trimmedName != "" && hasServer(trimmedName) {
				body = append(body, replaceRow(trimmedName))
			}
			body = append(body, keepRow())
		case "url":
			body = append(body,
				nameInput(),
				renderToolsInput(t, "mcp-add-url", "URL", "https://mcp.example.com/mcp", bindStr(url, setURL), 0, false, submit),
				component.Col(component.Props{Width: style.Full, Gap: 0, FlexShrink: style.Off},
					component.Text("Authentication", style.Style{FG: t.FGSecondary}),
					kit.SegmentedBar("mcp-add-auth", []kit.SegmentOption{
						{Label: "Detect", Value: ""},
						{ID: "mcp-add-auth-token", Label: "Token", Value: "header"},
						{Label: "OAuth", Value: "oauth"},
					}, auth, setAuth),
				),
			)
			if auth == "header" {
				body = append(body, renderToolsInput(t, "mcp-add-token", "Token", "Paste token...", bindStr(token, setToken), '•', false, submit))
			}
			if auth == "oauth" {
				body = append(body, flowBar())
			}
			body = append(body, includeInput())
			if trimmedName != "" && hasServer(trimmedName) {
				body = append(body, replaceRow(trimmedName))
			}
			body = append(body, keepRow())
		case "json":
			bundle, isBundle := toolsParseMCPServersJSON(settings)
			if !isBundle {
				body = append(body, nameInput())
			} else {
				var names []string
				for _, b := range bundle {
					names = append(names, b.Name)
				}
				body = append(body, kit.StatusRow(t.Primary, t.FG, "Detected mcpServers bundle: "+strings.Join(names, ", ")))
			}
			body = append(body,
				component.Text("Paste single server JSON or an {\"mcpServers\": {...}} object.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
				renderToolsJSON(t, "mcp-add-json", bindStr(settings, setSettings)),
			)
			if isBundle {
				var conflicts []string
				for _, b := range bundle {
					if hasServer(b.Name) {
						conflicts = append(conflicts, b.Name)
					}
				}
				if len(conflicts) > 0 {
					body = append(body, replaceRow(strings.Join(conflicts, ", ")))
				}
			} else if trimmedName != "" && hasServer(trimmedName) {
				body = append(body, replaceRow(trimmedName))
			}
		case "catalog":
			if snap.Catalog == nil {
				if snap.Err == "" {
					body = append(body, kit.LoadingRow(t, "Loading catalog..."))
				}
				break
			}
			body = append(body, component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "mcp-catalog-filter", Width: style.Full, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
						Value: state.Bind(filter, setFilter),
					},
					Placeholder: "Filter catalog...",
				},
				Prefix: "⌕ ",
			}))
			q := strings.ToLower(strings.TrimSpace(filter))
			var catRows []element.Node
			for _, e := range snap.Catalog.GetEntries() {
				ent := e
				if q != "" && !strings.Contains(strings.ToLower(ent.GetName()+" "+ent.GetDescription()), q) {
					continue
				}
				desc := ent.GetDescription()
				var act element.Node
				switch {
				case ent.GetProblem() != "":
					desc = ent.GetProblem()
					act = component.Text("Unavailable", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone})
				case ent.GetInstalled() && ent.GetFromSource():
					act = kit.SecondaryBtn("mcp-catalog-update-"+ent.GetName(), "Update", style.ToneAuto, func() { updateSource(ent) })
				case ent.GetInstalled():
					act = component.Text("Installed", style.Style{FG: t.FGDisabled, TextWrap: style.WrapNone})
				default:
					act = kit.SecondaryBtn("mcp-catalog-install-"+ent.GetName(), "Install", style.Primary, func() {
						resetState()
						setValues(map[string]string{})
						setEntry(ent)
					})
				}
				meta := ent.GetAuth()
				switch meta {
				case "api_key":
					meta = "API key"
				case "oauth":
					meta = "OAuth"
				case "none":
					meta = ""
				}
				if len(catRows) > 0 {
					catRows = append(catRows, kit.Hairline(t, 1))
				}
				catRows = append(catRows, kit.ListRow(t, ent.GetName(), meta, desc, act))
			}
			if len(catRows) == 0 {
				body = append(body, component.Text("No matching servers", style.Style{FG: t.FGSecondary}))
			} else {
				body = append(body, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, catRows...))
			}
		}
	}

	if snap.Link != "" {
		body = append(body, component.Row(component.Props{Width: style.Full, JustifyContent: style.SpaceBetween, AlignItems: style.Center, Gap: 2, FlexShrink: style.Off},
			component.Text(snap.Link, style.Style{FG: t.Primary, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, TextWrap: style.WrapWord}),
			kit.SecondaryBtn("mcp-add-copy-link", "Copy link", style.ToneAuto, func() {
				if curApp != nil {
					_ = curApp.Clipboard().Write(snap.Link)
				}
				if p.OnNotice != nil {
					p.OnNotice("Copied link")
				}
			}),
		))
	}
	if snap.Code != "" {
		body = append(body, component.Text("Code: "+snap.Code, style.Style{FG: t.FGHighlight, Attrs: style.Bold}))
	}
	sendPaste := func() {
		select {
		case pasteRef.Current <- strings.TrimSpace(paste):
			setPaste("")
		default:
		}
	}
	if snap.Paste {
		body = append(body, renderToolsInput(t, "mcp-add-paste", "Redirect URL", "http://127.0.0.1:...", state.Bind(paste, setPaste), 0, true, sendPaste))
	}
	if snap.Busy {
		lbl := snap.Status
		if lbl == "" {
			lbl = "Connecting..."
		}
		body = append(body, kit.LoadingRow(t, lbl))
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if snap.Note != "" {
		body = append(body, component.Text(snap.Note, style.Style{FG: t.FG, TextWrap: style.WrapWord}))
	}

	var acts []element.Node
	switch {
	case snap.Done:
		switch {
		case entry != nil:
			title = "Installed " + entry.GetName()
			if entry.GetInstalled() {
				title = "Updated " + entry.GetName()
			}
		case strings.TrimSpace(snap.DoneTitle) != "":
			title = strings.TrimSpace(snap.DoneTitle)
		case strings.TrimSpace(name) != "":
			title = "Added " + strings.TrimSpace(name)
		default:
			title = "MCP server added"
		}
		acts = append(acts, kit.PrimaryBtn("mcp-add-done", "Done", style.Primary, p.OnClose))
	case entry != nil && !snap.Busy:
		acts = append(acts, kit.SecondaryBtn("mcp-add-back", "Back", style.ToneAuto, func() {
			resetState()
			setEntry(nil)
		}))
	default:
		acts = append(acts, kit.SecondaryBtn("mcp-add-cancel", "Cancel", style.ToneAuto, p.OnClose))
	}
	if snap.Paste {
		acts = append(acts, kit.PrimaryBtn("mcp-add-paste-submit", "Submit", style.Primary, sendPaste))
	}
	if !snap.Done && !snap.Busy && entry != nil && !entry.GetInstalled() {
		acts = append(acts, kit.SecondaryBtn("mcp-add-preview", "Preview config", style.ToneAuto, previewCatalogConfig))
	}
	if !snap.Done && !snap.Busy && mode == "json" {
		acts = append(acts, kit.SecondaryBtn("mcp-add-check", "Check", style.ToneAuto, func() { saveJSON(true) }))
	}
	if !snap.Done && !snap.Busy && (mode != "catalog" || (entry != nil && !entry.GetInstalled())) {
		acts = append(acts, kit.PrimaryBtn("mcp-add-submit", submitLbl, style.Primary, submit))
	}
	return kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "mcp-add-dialog",
		Title:     title,
		SubHeader: subHeader,
		MaxWidth:  72,
		OnClose:   p.OnClose,
		Actions:   acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
})

// followMCPAddSignIn runs the browser sign-in that McpService.Add started before it saves the server.
func followMCPAddSignIn(ctx context.Context, cli *icebath.Client, step *signinv1.Step, update func(func(*mcpAddState)), pasted <-chan string) {
	err := cli.FollowSignIn(ctx, step, icebath.SignInOptions{
		Show: func(link, code string) {
			update(func(s *mcpAddState) { s.Link, s.Code, s.Status = link, code, "Waiting for sign-in..." })
		},
		Paste: func(ctx context.Context, ask icebath.SignInPaste) (string, error) {
			update(func(s *mcpAddState) { s.Paste, s.Err = true, ask.Refused })
			defer update(func(s *mcpAddState) { s.Paste = false })
			select {
			case link := <-pasted:
				return link, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		},
	})
	if err != nil && ctx.Err() == nil {
		update(func(s *mcpAddState) { s.Err = rt.DescribeError(err).Message })
	}
}
