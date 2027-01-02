package views

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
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

	"github.com/lotekrelay/icebath/v3/internal/tui/engines"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

type mcpServerDialogProps struct {
	Runtime   *rt.Runtime
	Server    *mcpv1.Server // as McpService.List returns it, so masked secrets survive a save
	OnClose   func()
	OnSignIn  func(engines.SignInRequest)
	OnNotice  func(string)
	OnChanged func()
}

type mcpServerState struct {
	Rev   uint64
	Busy  bool
	Err   string
	Note  string
	Shown *mcpv1.Server
	Probe *mcpv1.ProbeResponse
}

// mcpServerForm is the form text last filled from, or saved to, the server's settings.
type mcpServerForm struct {
	Settings string
	Mode     string
	Patterns string
}

type mcpServerConfirm struct {
	Title   string
	Message string
	Label   string
	Run     func()
}

func indentJSON(raw string) string {
	var out bytes.Buffer
	if json.Indent(&out, []byte(raw), "", "  ") != nil {
		return raw
	}
	return out.String()
}

func toolsFormatCountMap(label string, m map[string]int32) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s: %d", k, m[k]))
	}
	return label + ": " + strings.Join(parts, ", ")
}

// mcpServerDialog edits one MCP server: its tools, tool filter, connection, keys, and raw settings.
var mcpServerDialog = component.New(func(c *state.Ctx, p mcpServerDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(mcpServerState{}))
	snap := state.Use(c, storeRef.Current)
	srv := p.Server
	if snap.Shown != nil {
		srv = snap.Shown
	}
	name := srv.GetName()

	tab, setTab := state.UseState(c, "tools")
	initMode, initPatterns := "exclude", srv.GetExclude()
	if srv.GetIncluded() {
		initMode, initPatterns = "include", srv.GetInclude()
	}
	filterMode, setFilterMode := state.UseState(c, initMode)
	patterns, setPatterns := state.UseState(c, strings.Join(initPatterns, ", "))
	initWay := "command"
	if srv.GetUrl() != "" {
		initWay = "address"
		if srv.GetAuth() == "oauth" {
			initWay = "signin"
		}
	}
	way, setWay := state.UseState(c, initWay)
	initCommand := ""
	if srv.GetCommand() != "" {
		initCommand = strs.Quote(append([]string{srv.GetCommand()}, srv.GetArgs()...)...)
	}
	command, setCommand := state.UseState(c, initCommand)
	url, setURL := state.UseState(c, srv.GetUrl())
	apiKey, setAPIKey := state.UseState(c, "")
	keyVar, setKeyVar := state.UseState(c, "")
	editing, setEditing := state.UseState(c, "")
	value, setValue := state.UseState(c, "")
	settings, setSettings := state.UseState(c, indentJSON(srv.GetSettings()))
	formRef := state.UseRef(c, mcpServerForm{Settings: settings, Mode: filterMode, Patterns: patterns})
	confirm, setConfirm := state.UseState[*mcpServerConfirm](c, nil)

	update := func(fn func(*mcpServerState)) {
		storeRef.Current.Update(func(cur mcpServerState) mcpServerState {
			fn(&cur)
			cur.Rev++
			return cur
		})
	}

	// run performs one request, shows the server's refusal in the dialog, and reloads the list after a change.
	run := func(done string, wait time.Duration, call func(context.Context, *rt.Services) ([]string, error)) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil || snap.Busy {
			return
		}
		update(func(s *mcpServerState) { s.Busy = true; s.Err = ""; s.Note = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), wait)
			defer cancel()
			issues, err := call(bg, svcs)
			update(func(s *mcpServerState) {
				s.Busy = false
				switch {
				case err != nil:
					s.Err = rt.DescribeError(err).Message
				case len(issues) > 0:
					s.Err = strings.Join(issues, "\n")
				default:
					s.Note = done
				}
			})
			if err == nil && len(issues) == 0 {
				p.OnChanged()
			}
		}()
	}

	load := func(probe bool) {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil {
			return
		}
		update(func(s *mcpServerState) { s.Busy = true; s.Err = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
			defer cancel()
			resp, err := svcs.MCP.Get(bg, &mcpv1.GetRequest{Name: name, Probe: probe})
			update(func(s *mcpServerState) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				s.Shown = resp.GetServer()
				if probe {
					s.Probe = resp.GetProbe()
				}
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		// A server that is off is not started until the user asks for its tools.
		load(p.Server.GetEnabled())
		return nil
	}, state.On(p.Runtime, name))

	// Saved settings refill the forms, except text the user is still editing.
	state.UseEffect(c, func() state.Cleanup {
		saved := mcpServerForm{Settings: indentJSON(srv.GetSettings()), Mode: initMode, Patterns: strings.Join(initPatterns, ", ")}
		held := formRef.Current
		if settings == held.Settings {
			setSettings(saved.Settings)
		}
		if filterMode == held.Mode && patterns == held.Patterns {
			setFilterMode(saved.Mode)
			setPatterns(saved.Patterns)
		}
		formRef.Current = saved
		return nil
	}, state.On(srv.GetSettings()))

	setTools := func(tools map[string]bool) {
		run("", 60*time.Second, func(ctx context.Context, svcs *rt.Services) ([]string, error) {
			resp, err := svcs.MCP.SetTools(ctx, &mcpv1.SetToolsRequest{Name: name, Tools: tools})
			if err == nil {
				update(func(s *mcpServerState) {
					next := &mcpv1.ProbeResponse{Ok: true, Tools: resp.GetTools()}
					if s.Probe != nil {
						next.Prompts = s.Probe.Prompts
						next.Resources = s.Probe.Resources
						next.Initialized = s.Probe.Initialized
						next.SchemaChars = s.Probe.SchemaChars
						next.Oauth = s.Probe.Oauth
						next.SignedIn = s.Probe.SignedIn
						next.Live = s.Probe.Live
					}
					s.Probe = next
				})
			}
			return nil, err
		})
	}

	saveFilter := func(clearAll bool) {
		var list []string
		for _, pat := range strings.Split(patterns, ",") {
			if pat = strings.TrimSpace(pat); pat != "" {
				list = append(list, pat)
			}
		}
		done := "Filter saved"
		if clearAll {
			done, list = "Filter cleared", nil
			setPatterns("")
			formRef.Current.Mode, formRef.Current.Patterns = filterMode, ""
		} else {
			formRef.Current.Mode, formRef.Current.Patterns = filterMode, patterns
		}
		run(done, 60*time.Second, func(ctx context.Context, svcs *rt.Services) ([]string, error) {
			_, err := svcs.MCP.SetFilter(ctx, &mcpv1.SetFilterRequest{Name: name, Mode: filterMode, Values: list, Clear: clearAll})
			if err == nil {
				if resp, perr := svcs.MCP.Get(ctx, &mcpv1.GetRequest{Name: name, Probe: snap.Probe.GetOk()}); perr == nil {
					update(func(s *mcpServerState) {
						s.Shown = resp.GetServer()
						if snap.Probe.GetOk() {
							s.Probe = resp.GetProbe()
						}
					})
				}
			}
			return nil, err
		})
	}

	saveConnection := func() {
		req := &mcpv1.ReconnectRequest{Name: name, Way: way}
		if way == "command" {
			words, err := strs.Shell(command)
			if err != nil || len(words) == 0 {
				msg := "Command is required."
				if err != nil {
					msg = err.Error()
				}
				update(func(s *mcpServerState) { s.Err = msg })
				return
			}
			req.Command, req.Args = words[0], words[1:]
		} else {
			req.Url = strings.TrimSpace(url)
		}
		send := func() {
			run("Connection saved", 30*time.Second, func(ctx context.Context, svcs *rt.Services) ([]string, error) {
				resp, err := svcs.MCP.Reconnect(ctx, req)
				if err == nil && resp.GetServer() != nil {
					update(func(s *mcpServerState) { s.Shown, s.Probe = resp.GetServer(), nil })
				}
				return resp.GetIssues(), err
			})
		}
		if (way == "command") == (srv.GetUrl() == "") {
			send()
			return
		}
		msg := "Removes the current command, arguments, and environment variables."
		if way == "command" {
			msg = "Removes the current URL, headers, and OAuth settings."
		}
		setConfirm(&mcpServerConfirm{Title: "Change connection type?", Message: msg, Label: "Change", Run: send})
	}

	saveKey := func() {
		if strings.TrimSpace(apiKey) == "" {
			update(func(s *mcpServerState) { s.Err = "API key is required." })
			return
		}
		run("API key saved", 30*time.Second, func(ctx context.Context, svcs *rt.Services) ([]string, error) {
			resp, err := svcs.MCP.SaveKey(ctx, &mcpv1.SaveKeyRequest{Name: name, Value: strings.TrimSpace(apiKey), EnvVar: strings.TrimSpace(keyVar)})
			if err == nil {
				setAPIKey("")
				setKeyVar(resp.GetEnvVar())
				update(func(s *mcpServerState) { s.Shown = resp.GetServer() })
			}
			return nil, err
		})
	}

	saveValue := func(variable, val string) {
		done := "Saved " + variable
		if val == "" {
			done = "Cleared " + variable
		}
		run(done, 30*time.Second, func(ctx context.Context, svcs *rt.Services) ([]string, error) {
			_, err := svcs.MCP.SetValue(ctx, &mcpv1.SetValueRequest{Name: variable, Value: val})
			if err == nil {
				setEditing("")
				setValue("")
				if resp, gerr := svcs.MCP.Get(ctx, &mcpv1.GetRequest{Name: name, Probe: false}); gerr == nil && resp.GetServer() != nil {
					update(func(s *mcpServerState) { s.Shown = resp.GetServer() })
				}
			}
			return nil, err
		})
	}

	signOutOAuth := func() {
		run("Signed out of "+name, 15*time.Second, func(ctx context.Context, svcs *rt.Services) ([]string, error) {
			if svcs.SignIn == nil {
				return nil, fmt.Errorf("sign-in service is unavailable")
			}
			_, err := svcs.SignIn.SignOut(ctx, &signinv1.SignOutRequest{
				Subject: &signinv1.Subject{Kind: icebath.SignInMCP, Name: name},
			})
			if err == nil {
				if resp, gerr := svcs.MCP.Get(ctx, &mcpv1.GetRequest{Name: name, Probe: false}); gerr == nil && resp.GetServer() != nil {
					update(func(s *mcpServerState) { s.Shown = resp.GetServer() })
				}
			}
			return nil, err
		})
	}

	saveSettings := func(check bool) {
		done := "Settings saved"
		if check {
			done = "Settings are valid"
		} else {
			formRef.Current.Settings = settings
		}
		run(done, 30*time.Second, func(ctx context.Context, svcs *rt.Services) ([]string, error) {
			if check {
				resp, err := svcs.MCP.Check(ctx, &mcpv1.CheckRequest{Name: name, Settings: settings})
				return resp.GetIssues(), err
			}
			resp, err := svcs.MCP.Save(ctx, &mcpv1.SaveRequest{Name: name, Settings: settings})
			if err == nil && len(resp.GetIssues()) == 0 {
				if gresp, gerr := svcs.MCP.Get(ctx, &mcpv1.GetRequest{Name: name, Probe: false}); gerr == nil && gresp.GetServer() != nil {
					update(func(s *mcpServerState) { s.Shown = gresp.GetServer() })
				}
			}
			return resp.GetIssues(), err
		})
	}

	testSettings := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil || snap.Busy {
			return
		}
		update(func(s *mcpServerState) { s.Busy = true; s.Err = ""; s.Note = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 45*time.Second)
			defer cancel()
			resp, err := svcs.MCP.Probe(bg, &mcpv1.ProbeRequest{Name: name, Settings: settings})
			update(func(s *mcpServerState) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				if !resp.GetOk() {
					msg := strings.TrimSpace(resp.GetError() + "\n" + resp.GetNextStep())
					if msg == "" {
						msg = "Connection test failed."
					}
					s.Err = msg
					return
				}
				s.Note = fmt.Sprintf("Connection succeeded · %s", kit.Plural(len(resp.GetTools()), "tool", "tools"))
			})
		}()
	}

	clearErr := func() {
		if snap.Err != "" {
			update(func(s *mcpServerState) { s.Err = "" })
		}
	}
	bindStr := func(val string, set func(string)) state.Binding[string] {
		return state.Bind(val, func(next string) {
			clearErr()
			set(next)
		})
	}

	tabs := []kit.SegmentOption{{Label: "Tools", Value: "tools"}, {Label: "Filter", Value: "filter"}}
	if srv.GetExtension() == "" {
		tabs = append(tabs, kit.SegmentOption{Label: "Connection", Value: "connection"})
	}
	tabs = append(tabs, kit.SegmentOption{Label: "Keys", Value: "keys"}, kit.SegmentOption{Label: "JSON", Value: "json"})
	subHeader := kit.SegmentedBar("mcp-edit-tab", tabs, tab, func(next string) {
		update(func(s *mcpServerState) { s.Err = ""; s.Note = "" })
		setTab(next)
	})
	var body []element.Node
	var acts []element.Node

	switch tab {
	case "filter":
		body = append(body,
			kit.SegmentedBar("mcp-edit-filter-mode", []kit.SegmentOption{
				{Label: "Allow only", Value: "include"},
				{Label: "Block", Value: "exclude"},
			}, filterMode, setFilterMode),
			renderToolsTextArea(t, "mcp-edit-filter", "Tool names or patterns", "search_*, get_issue", bindStr(patterns, setPatterns), 4, true, func() { saveFilter(false) }),
		)
		if len(srv.GetInclude()) > 0 || len(srv.GetExclude()) > 0 {
			acts = append(acts, kit.SecondaryBtn("mcp-edit-filter-clear", "Clear", style.ToneAuto, func() { saveFilter(true) }))
		}
		acts = append(acts, kit.PrimaryBtn("mcp-edit-filter-save", "Save", style.Primary, func() { saveFilter(false) }))

	case "connection":
		body = append(body, kit.SegmentedBar("mcp-edit-way", []kit.SegmentOption{
			{Label: "Command", Value: "command"},
			{Label: "URL", Value: "address"},
			{Label: "URL with OAuth", Value: "signin"},
		}, way, setWay))
		if way == "command" {
			body = append(body, renderToolsTextArea(t, "mcp-edit-command", "Command", "npx -y @modelcontextprotocol/server-github", bindStr(command, setCommand), 4, true, saveConnection))
		} else {
			body = append(body, renderToolsInput(t, "mcp-edit-url", "URL", "https://mcp.example.com/mcp", bindStr(url, setURL), 0, true, saveConnection))
		}
		acts = append(acts, kit.PrimaryBtn("mcp-edit-connection-save", "Save", style.Primary, saveConnection))

	case "keys":
		if srv.GetOauth() {
			stateLbl := "Signed out"
			if srv.GetNeedsAuth() {
				stateLbl = "Sign-in expired"
			} else if srv.GetSignedIn() {
				stateLbl = "Signed in"
			}
			var oauthBtns []element.Node
			if p.OnSignIn != nil {
				lbl := "Sign in"
				if srv.GetSignedIn() && !srv.GetNeedsAuth() {
					lbl = "Reconnect OAuth"
				}
				oauthBtns = append(oauthBtns, kit.SecondaryBtn("mcp-edit-oauth-signin", lbl, style.Primary, func() {
					p.OnSignIn(engines.SignInRequest{Kind: icebath.SignInMCP, Name: name})
				}))
			}
			if srv.GetSignedIn() {
				oauthBtns = append(oauthBtns, kit.SecondaryBtn("mcp-edit-oauth-signout", "Sign out", style.Danger, func() {
					setConfirm(&mcpServerConfirm{
						Title:   "Sign out of " + name + "?",
						Message: "Removes the saved OAuth credentials for this MCP server.",
						Label:   "Sign out",
						Run:     signOutOAuth,
					})
				}))
			}
			body = append(body, kit.ListRow(t, "OAuth sign-in", stateLbl, "", oauthBtns...), kit.Hairline(t, 1))
		}
		body = append(body,
			renderToolsInput(t, "mcp-edit-key", "API key", "Paste key...", bindStr(apiKey, setAPIKey), '•', true, saveKey),
			renderToolsInput(t, "mcp-edit-key-var", "Variable name (optional)", "MCP_"+strings.ToUpper(strings.ReplaceAll(name, "-", "_"))+"_API_KEY", bindStr(keyVar, setKeyVar), 0, false, saveKey),
		)
		for _, variable := range srv.GetValues() {
			missing := slices.Contains(srv.GetMissing(), variable)
			meta := "set"
			if missing {
				meta = "missing"
			}
			var right []element.Node
			if editing != variable {
				right = append(right, kit.SecondaryBtn("mcp-value-edit-"+variable, "Set value", style.ToneAuto, func() {
					setValue("")
					setEditing(variable)
				}))
				if !missing {
					right = append(right, kit.SecondaryBtn("mcp-value-clear-"+variable, "Clear", style.ToneAuto, func() {
						setConfirm(&mcpServerConfirm{
							Title:   "Clear " + variable + "?",
							Message: "Deletes the saved value from this profile. Other MCP servers using this variable will also lose access to it.",
							Label:   "Clear",
							Run:     func() { saveValue(variable, "") },
						})
					}))
				}
			}
			body = append(body, kit.Hairline(t, 1), kit.ListRow(t, variable, meta, "", right...))
			if editing == variable {
				save := func() {
					if strings.TrimSpace(value) != "" {
						saveValue(variable, strings.TrimSpace(value))
					}
				}
				body = append(body, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "mcp-value-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
								Value: state.Bind(value, setValue),
							},
							Placeholder: "Enter value...",
							OnSubmit:    func(string) { save() },
						},
						Mask: '•',
					}),
					kit.PrimaryBtn("mcp-value-save", "Save", style.Primary, save),
					kit.SecondaryBtn("mcp-value-cancel", "Cancel", style.ToneAuto, func() {
						setEditing("")
						setValue("")
					}),
				))
			}
		}
		acts = append(acts, kit.PrimaryBtn("mcp-edit-key-save", "Save key", style.Primary, saveKey))

	case "json":
		body = append(body, renderToolsJSON(t, "mcp-edit-json", state.Bind(settings, setSettings)))
		acts = append(acts,
			kit.SecondaryBtn("mcp-edit-test", "Test", style.ToneAuto, testSettings),
			kit.SecondaryBtn("mcp-edit-check", "Check", style.ToneAuto, func() { saveSettings(true) }),
			kit.PrimaryBtn("mcp-edit-json-save", "Save", style.Primary, func() { saveSettings(false) }),
		)

	default:
		probe := snap.Probe
		switch {
		case probe == nil && snap.Busy:
			body = append(body, kit.LoadingRow(t, "Loading tools..."))
		case probe == nil:
			body = append(body, kit.SettingRow(t, "Tools not loaded", "", "Connect once to list this server's tools.",
				kit.SecondaryBtn("mcp-edit-connect", "Connect", style.Primary, func() { load(true) }), false))
		case !probe.GetOk():
			msg := strings.TrimSpace(probe.GetError() + "\n" + probe.GetNextStep())
			body = append(body,
				kit.TintPanel(t, style.Danger, 2, 0, component.Text(msg, style.Style{FG: t.Danger, TextWrap: style.WrapWord})),
				kit.SecondaryBtn("mcp-edit-connect", "Retry", style.ToneAuto, func() { load(true) }),
			)
		case len(probe.GetTools()) == 0:
			body = append(body, component.Text("This server has no tools", style.Style{FG: t.FGSecondary}))
		default:
			var caps []string
			if probe.Prompts != nil {
				caps = append(caps, kit.Plural(int(probe.GetPrompts()), "prompt", "prompts"))
			}
			if probe.Resources != nil {
				caps = append(caps, kit.Plural(int(probe.GetResources()), "resource", "resources"))
			}
			if s := toolsFormatCountMap("Sampling", srv.GetSampling()); s != "" {
				caps = append(caps, s)
			}
			if s := toolsFormatCountMap("Elicitation", srv.GetElicitation()); s != "" {
				caps = append(caps, s)
			}
			if len(caps) > 0 {
				body = append(body, component.Text(strings.Join(caps, " · "), style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}))
			}
			on := 0
			all := map[bool]map[string]bool{true: {}, false: {}}
			schemaChars := probe.GetSchemaChars()
			var toolRows []element.Node
			for _, tl := range probe.GetTools() {
				tool := tl
				if tool.GetEnabled() {
					on++
				}
				all[true][tool.GetName()], all[false][tool.GetName()] = true, false
				var hints []string
				if tool.GetHints().GetReadOnly() {
					hints = append(hints, "read-only")
				}
				if tool.GetHints().GetDestructive() {
					hints = append(hints, "destructive")
				}
				if tool.GetHints().GetIdempotent() {
					hints = append(hints, "idempotent")
				}
				if tool.GetHints().GetOpenWorld() {
					hints = append(hints, "open-world")
				}
				if chars := schemaChars[tool.GetName()]; chars > 0 {
					hints = append(hints, fmt.Sprintf("%d chars", chars))
				}
				toolRows = append(toolRows, kit.Hairline(t, 1), kit.ListRow(t, tool.GetName(), strings.Join(hints, " · "), firstLine(tool.GetDescription(), 120),
					component.Switch(component.ToggleProps{
						Field: component.Field[bool]{
							Props: component.Props{ID: "mcp-tool-" + tool.GetName()},
							Value: state.Bind(tool.GetEnabled(), func(next bool) {
								setTools(map[string]bool{tool.GetName(): next})
							}),
						},
					}),
				))
			}
			body = append(body, kit.SettingRow(t, fmt.Sprintf("%d of %d on", on, len(probe.GetTools())), "", "",
				component.Row(component.Props{Gap: 1, FlexShrink: style.Off},
					kit.SecondaryBtn("mcp-tools-all", "All on", style.ToneAuto, func() { setTools(all[true]) }),
					kit.SecondaryBtn("mcp-tools-none", "All off", style.ToneAuto, func() { setTools(all[false]) }),
				), false))
			body = append(body, component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, toolRows...))
		}
	}

	if snap.Busy && (tab != "tools" || snap.Probe != nil) {
		body = append(body, kit.LoadingRow(t, "Saving..."))
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if snap.Note != "" {
		body = append(body, component.Text(snap.Note, style.Style{FG: t.Success, TextWrap: style.WrapWord}))
	}

	sub := srv.GetShown()
	target := srv.GetUrl()
	if target == "" && srv.GetCommand() != "" {
		target = strs.Quote(append([]string{srv.GetCommand()}, srv.GetArgs()...)...)
	}
	if target != "" {
		if sub != "" {
			sub += " · "
		}
		sub += firstLine(target, 100)
	}
	acts = append([]element.Node{kit.SecondaryBtn("mcp-edit-done", "Close", style.ToneAuto, p.OnClose)}, acts...)
	dlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:        "mcp-edit-dialog",
		Title:     name,
		Subtitle:  sub,
		SubHeader: subHeader,
		MaxWidth:  72,
		OnClose:   p.OnClose,
		Actions:   acts,
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))
	var confirmDlg element.Node
	if confirm != nil {
		confirmDlg = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mcp-edit-confirm",
			Title:        confirm.Title,
			Message:      confirm.Message,
			ConfirmLabel: confirm.Label,
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm(nil) },
			OnConfirm: func() {
				setConfirm(nil)
				confirm.Run()
			},
		})
	}
	return component.Col(component.Props{}, dlg, confirmDlg)
})

type mcpValuesDialogProps struct {
	Runtime   *rt.Runtime
	MCP       *mcpv1.ListResponse
	OnClose   func()
	OnNotice  func(string)
	OnChanged func()
}

type mcpValuesState struct {
	Rev     uint64
	Loading bool
	Busy    bool
	Err     string
	Note    string
	HasMap  map[string]bool
}

// mcpValuesDialog manages profile-level ${NAME} MCP variables using McpService.HasValue and SetValue.
var mcpValuesDialog = component.New(func(c *state.Ctx, p mcpValuesDialogProps) element.Node {
	t := state.Use(c, app.Theme)
	storeRef := state.UseRef(c, state.NewStore(mcpValuesState{Loading: true, HasMap: map[string]bool{}}))
	snap := state.Use(c, storeRef.Current)
	newName, setNewName := state.UseState(c, "")
	newVal, setNewVal := state.UseState(c, "")
	editing, setEditing := state.UseState(c, "")
	editVal, setEditVal := state.UseState(c, "")
	confirmClear, setConfirmClear := state.UseState(c, "")

	type valueRow struct {
		Name string
		Kept bool
		Used []string
	}
	byName := map[string]*valueRow{}
	for _, k := range p.MCP.GetKept() {
		byName[k] = &valueRow{Name: k, Kept: true}
	}
	for _, srv := range p.MCP.GetServers() {
		for _, v := range srv.GetValues() {
			row, ok := byName[v]
			if !ok {
				row = &valueRow{Name: v}
				byName[v] = row
			}
			row.Used = append(row.Used, srv.GetName())
		}
	}
	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	slices.Sort(names)
	namesKey := strings.Join(names, ",")

	update := func(fn func(*mcpValuesState)) {
		storeRef.Current.Update(func(cur mcpValuesState) mcpValuesState {
			fn(&cur)
			cur.Rev++
			return cur
		})
	}

	probeValues := func() {
		svcs := p.Runtime.Services()
		if svcs == nil || svcs.MCP == nil {
			update(func(s *mcpValuesState) { s.Loading = false })
			return
		}
		if len(names) == 0 {
			update(func(s *mcpValuesState) { s.Loading = false; s.HasMap = map[string]bool{} })
			return
		}
		update(func(s *mcpValuesState) { s.Loading = true; s.Err = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			results := make(map[string]bool, len(names))
			var mu sync.Mutex
			var wg sync.WaitGroup
			for _, vname := range names {
				n := vname
				wg.Add(1)
				go func() {
					defer wg.Done()
					resp, err := svcs.MCP.HasValue(bg, &mcpv1.HasValueRequest{Name: n})
					if err == nil {
						mu.Lock()
						results[n] = resp.GetSet()
						mu.Unlock()
					}
				}()
			}
			wg.Wait()
			update(func(s *mcpValuesState) {
				s.Loading = false
				s.HasMap = results
			})
		}()
	}

	state.UseEffect(c, func() state.Cleanup {
		probeValues()
		return nil
	}, state.On(p.Runtime, namesKey))

	saveVal := func(varName, val string) {
		svcs := p.Runtime.Services()
		varName = strings.TrimSpace(varName)
		if svcs == nil || svcs.MCP == nil || snap.Busy {
			return
		}
		if varName == "" {
			update(func(s *mcpValuesState) { s.Err = "Variable name is required." })
			return
		}
		update(func(s *mcpValuesState) { s.Busy = true; s.Err = ""; s.Note = "" })
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
			defer cancel()
			_, err := svcs.MCP.SetValue(bg, &mcpv1.SetValueRequest{Name: varName, Value: val})
			update(func(s *mcpValuesState) {
				s.Busy = false
				if err != nil {
					s.Err = rt.DescribeError(err).Message
					return
				}
				if val == "" {
					s.Note = "Cleared " + varName
				} else {
					s.Note = "Saved " + varName
				}
			})
			if err == nil {
				setEditing("")
				setEditVal("")
				setNewName("")
				setNewVal("")
				if p.OnChanged != nil {
					p.OnChanged()
				}
				probeValues()
			}
		}()
	}

	addNew := func() {
		if strings.TrimSpace(newVal) == "" {
			update(func(s *mcpValuesState) { s.Err = "Value is required." })
			return
		}
		saveVal(newName, strings.TrimSpace(newVal))
	}

	clearValsErr := func() {
		if snap.Err != "" {
			update(func(s *mcpValuesState) { s.Err = "" })
		}
	}
	bindValStr := func(val string, set func(string)) state.Binding[string] {
		return state.Bind(val, func(next string) {
			clearValsErr()
			set(next)
		})
	}

	body := []element.Node{
		component.Text("Values referenced as ${NAME} in MCP server settings are stored in this profile's keys file.", style.Style{FG: t.FGSecondary, TextWrap: style.WrapWord}),
		renderToolsInput(t, "mcp-vals-new-name", "Variable name", "GITHUB_TOKEN", bindValStr(newName, setNewName), 0, false, addNew),
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.End, FlexShrink: style.Off},
			component.Box(component.Props{FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
				renderToolsInput(t, "mcp-vals-new-val", "Value", "Enter value...", bindValStr(newVal, setNewVal), '•', false, addNew),
			),
			kit.PrimaryBtn("mcp-vals-add", "Save value", style.Primary, addNew),
		),
	}
	if snap.Err != "" {
		body = append(body, kit.TintPanel(t, style.Danger, 2, 0,
			component.Text(snap.Err, style.Style{FG: t.Danger, TextWrap: style.WrapWord}),
		))
	}
	if snap.Note != "" {
		body = append(body, component.Text(snap.Note, style.Style{FG: t.Success, TextWrap: style.WrapWord}))
	}
	if snap.Loading && len(names) > 0 {
		body = append(body, kit.LoadingRow(t, "Checking saved values..."))
	} else if len(names) == 0 {
		body = append(body, component.Text("No MCP values saved or referenced yet.", style.Style{FG: t.FGSecondary}))
	} else {
		for _, vname := range names {
			row := byName[vname]
			isSet := snap.HasMap[vname]
			dot := t.Warning
			meta := "not set"
			if row.Kept && isSet {
				dot = t.Success
				meta = "saved in profile"
			} else if isSet {
				dot = t.Success
				meta = "from environment"
			}
			desc := "Unused by configured servers"
			if len(row.Used) > 0 {
				desc = "Used by: " + strings.Join(row.Used, ", ")
			}
			var right []element.Node
			if editing != vname {
				btnLbl := "Set"
				if isSet {
					btnLbl = "Change"
				}
				vn := vname
				right = append(right, kit.SecondaryBtn("mcp-vals-edit-"+vn, btnLbl, style.ToneAuto, func() {
					setEditVal("")
					setEditing(vn)
				}))
				if row.Kept {
					right = append(right, kit.SecondaryBtn("mcp-vals-clear-"+vn, "Clear", style.ToneAuto, func() {
						setConfirmClear(vn)
					}))
				}
			}
			body = append(body, kit.Hairline(t, 1), kit.DotListRow(t, dot, vname, meta, desc, right...))
			if editing == vname {
				vn := vname
				saveEdit := func() {
					if strings.TrimSpace(editVal) != "" {
						saveVal(vn, strings.TrimSpace(editVal))
					}
				}
				body = append(body, component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
					component.Input(component.InputProps{
						TextField: component.TextField{
							Field: component.Field[string]{
								Props: component.Props{ID: "mcp-vals-edit-input", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero, Material: style.Panel, Elevation: style.Flat, AutoFocus: true},
								Value: state.Bind(editVal, setEditVal),
							},
							Placeholder: "Enter value...",
							OnSubmit:    func(string) { saveEdit() },
						},
						Mask: '•',
					}),
					kit.PrimaryBtn("mcp-vals-edit-save", "Save", style.Primary, saveEdit),
					kit.SecondaryBtn("mcp-vals-edit-cancel", "Cancel", style.ToneAuto, func() { setEditing("") }),
				))
			}
		}
	}

	dlg := kit.ModalDialog(t, kit.ModalDialogProps{
		ID:       "mcp-values-dialog",
		Title:    "MCP secrets",
		Subtitle: kit.Plural(len(names), "variable", "variables"),
		MaxWidth: 72,
		OnClose:  p.OnClose,
		Actions:  []element.Node{kit.PrimaryBtn("mcp-vals-done", "Done", style.Primary, p.OnClose)},
	}, component.Col(component.Props{Width: style.Full, Gap: 1}, body...))

	var confirmDlg element.Node
	if confirmClear != "" {
		vn := confirmClear
		msg := "Deletes the saved value from this profile."
		if row, ok := byName[vn]; ok && len(row.Used) > 0 {
			msg = "Deletes the saved value from this profile. Servers using it: " + strings.Join(row.Used, ", ") + "."
		}
		confirmDlg = kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "mcp-vals-clear-confirm",
			Title:        "Clear " + vn + "?",
			Message:      msg,
			ConfirmLabel: "Clear",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirmClear("") },
			OnConfirm: func() {
				setConfirmClear("")
				saveVal(vn, "")
			},
		})
	}
	return component.Col(component.Props{}, dlg, confirmDlg)
})
