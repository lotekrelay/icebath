package views

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
)

// mcpSettingsProps are the parts of the JSON editor for server settings.
type mcpSettingsProps struct {
	// Profile is the profile the server belongs to, the window's profile when blank
	Profile string
	// Name is the server's name, and Named lets the user type the name, for a server that is not saved yet
	Name  string
	Named bool
	// Settings are its settings as JSON, with secrets masked
	Settings string
	// Done hears that the settings were saved, and Close closes the editor
	Done, Close func()
}

// mcpSettings edits a server's settings in JSON. It checks them while the user types, tries them on the server once, adds a bearer
// token to their headers, signs in with them, and saves them. The server refuses settings that are not safe.
var mcpSettings = m.Component(func(c *m.Ctx, p mcpSettingsProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	app := kit.UseApp(c)
	nav := kit.UseNav(c)
	win := m.UseWindowSize(c)
	name, setName := m.UseState(c, p.Name)
	text, setText := m.UseState(c, mcpPretty(p.Settings))
	refused, setRefused := m.UseState(c, []string(nil))
	tried, setTried := m.UseState(c, "")
	triedWell, setTriedWell := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	busy, setBusy := m.UseState(c, "")
	life := m.UseRef[context.Context](c, nil)
	m.UseEffect(c, func() m.Cleanup {
		ctx, cancel := context.WithCancel(app.Context())
		life.Current = ctx
		return cancel
	}, m.OnMount)
	typedName := m.UseDebounce(c, strings.TrimSpace(name), 400*time.Millisecond)
	typed := m.UseDebounce(c, text, 400*time.Millisecond)
	checked := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*mcpv1.CheckResponse, error) {
		if typedName == "" {
			return nil, nil
		}
		return mcpService(conn).Check(ctx, &mcpv1.CheckRequest{Name: typedName, Settings: typed})
	}, nil, typedName, typed)

	work := func(what string, fn func(ctx context.Context, conn core.Conn) error) {
		if busy != "" {
			return
		}
		if strings.TrimSpace(name) == "" {
			setProblem(w.T("Give the server a name first."))
			return
		}
		setBusy(what)
		setProblem("")
		ctx := life.Current
		if ctx == nil {
			ctx = app.Context()
		}
		go func() {
			conn, err := app.Conn()
			if err == nil {
				err = fn(ctx, conn)
			}
			if ctx.Err() != nil {
				return
			}
			setBusy("")
			if err != nil {
				setProblem(app.Say(err))
			}
		}()
	}
	save := func() {
		work("save", func(ctx context.Context, conn core.Conn) error {
			answer, err := mcpService(conn).Save(ctx, &mcpv1.SaveRequest{Profile: p.Profile, Name: strings.TrimSpace(name), Settings: text})
			if err != nil {
				return err
			}
			if issues := answer.GetIssues(); len(issues) > 0 {
				setRefused(issues)
				return errors.New(w.T("The server refused these settings."))
			}
			if p.Done != nil {
				p.Done()
			}
			p.Close()
			return nil
		})
	}
	try := func() {
		setTried("")
		work("try", func(ctx context.Context, conn core.Conn) error {
			probe, err := mcpService(conn).Probe(ctx, &mcpv1.ProbeRequest{Profile: p.Profile, Name: strings.TrimSpace(name), Settings: text})
			if err != nil {
				return err
			}
			said, err := mcpTested(w, probe, func(string) {})
			setTriedWell(err == nil)
			if err != nil {
				said = app.Say(err)
			}
			setTried(said)
			return nil
		})
	}
	token := func() {
		server := strings.TrimSpace(name)
		if server == "" {
			setProblem(w.T("Give the server a name first."))
			return
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Add a token to the headers"), Secret: true, Action: w.T("Add"), Close: close,
				About: w.T("icebath keeps the token in the profile's keys file. The settings send it in a bearer header, and the token itself stays out of them."),
				Submit: func(ctx context.Context, given string) error {
					var settings map[string]any
					if err := json.Unmarshal([]byte(text), &settings); err != nil {
						return errors.New(w.T("Fix the settings first. They are not a valid JSON object: %s", app.Say(err)))
					}
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*mcpv1.SaveBearerResponse, error) {
						return mcpService(conn).SaveBearer(ctx, &mcpv1.SaveBearerRequest{Profile: p.Profile, Name: server, Token: strings.TrimSpace(given)})
					})
					if err != nil {
						return err
					}
					var headers map[string]any
					if err := json.Unmarshal([]byte(answer.GetHeaders()), &headers); err != nil {
						return err
					}
					merged, _ := settings["headers"].(map[string]any)
					if merged == nil {
						merged = map[string]any{}
					}
					for key, value := range headers {
						merged[key] = value
					}
					settings["headers"] = merged
					out, err := json.MarshalIndent(settings, "", "  ")
					if err != nil {
						return err
					}
					setText(string(out))
					app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("MCP servers"), Key: "mcp",
						Text: w.T("Saved the token as %s. Save the settings to use it.", answer.GetKey())})
					return nil
				}})
		})
	}

	signin := func() {
		server := strings.TrimSpace(name)
		if server == "" {
			setProblem(w.T("Give the server a name first."))
			return
		}
		settings := text
		nav.Ask(func(close func()) m.Node {
			return mcpSignin(mcpSigninProps{Title: w.T("Sign in to %s", server), Profile: p.Profile, Server: server, Settings: settings,
				Close: close})
		})
	}

	rows := make([]m.Node, 0, 8)
	if p.Named {
		rows = append(rows, m.Col(m.Props{Style: m.NewStyle().WPct(100)},
			m.Text(w.T("Name"), kit.Line().FGColor(th.FG)),
			m.Input(m.InputProps{ID: "mcp-settings-name", AutoFocus: true, Value: &name, Placeholder: w.T("notes"),
				OnChange: func(next string) { setName(next); setProblem("") }, Style: m.NewStyle().WPct(100)})))
	}
	rows = append(rows, m.TextArea(m.TextAreaProps{ID: "mcp-settings-text", AutoFocus: !p.Named, Value: &text, MinRows: 8,
		MaxRows: max(8, win.H-20), SoftWrap: true, ShowLineNumbers: true, ExternalEditor: true,
		OnChange: func(next string) { setText(next); setRefused(nil); setProblem("") }, Style: m.NewStyle().WPct(100)}))
	rows = append(rows, kit.Quiet(th, w.T("Secrets are masked and preserved when saving.")))
	switch {
	case len(refused) > 0:
		rows = append(rows, kit.Items(th, core.ToneError, refused...))
	case checked.Problem != "":
		rows = append(rows, m.Text(checked.Problem, m.NewStyle().FGColor(th.Warning).WrapMode(m.WrapWord)))
	case len(checked.Value.GetIssues()) > 0:
		rows = append(rows, kit.Items(th, core.ToneWarn, checked.Value.GetIssues()...))
	case checked.Ready && checked.Value != nil && typed == text:
		rows = append(rows, m.Text(w.T("The settings pass the check."), m.NewStyle().FGColor(th.Success)))
	}
	if tried != "" {
		ink := th.Error
		if triedWell {
			ink = th.Success
		}
		rows = append(rows, m.Text(tried, m.NewStyle().FGColor(ink).WrapMode(m.WrapWord)))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	title := w.T("Edit %s in JSON", p.Name)
	if p.Named {
		title = w.T("New server from settings")
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: title, Width: kit.DialogWidth(win.W, 100), OnClose: p.Close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
			m.Button(m.ButtonProps{ID: "mcp-settings-token", Label: w.T("Add a token"), Variant: m.ButtonFlat, Compact: true, OnClick: token}),
			m.Button(m.ButtonProps{ID: "mcp-settings-signin", Label: w.T("Sign in with them"), Variant: m.ButtonFlat, Compact: true,
				OnClick: signin}),
			m.Button(m.ButtonProps{ID: "mcp-settings-try", Label: w.T("Try them"), Variant: m.ButtonFlat, Compact: true, Loading: busy == "try",
				OnClick: try}),
			m.Spacer(),
			m.Button(m.ButtonProps{ID: "mcp-settings-no", Label: w.T("Cancel"), Variant: m.ButtonFlat, Compact: true, OnClick: p.Close}),
			m.Button(m.ButtonProps{ID: "mcp-settings-yes", Label: w.T("Save"), Variant: m.ButtonSolid, Compact: true, Loading: busy == "save",
				OnClick: save}),
		),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, rows...))
})
