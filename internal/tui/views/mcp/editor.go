package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// serversKey is the setting that contains a profile's servers.
const serversKey = "tools.mcp.servers"

// checkAfter is how long the editor waits after the last key press before it requests a check.
const checkAfter = 400 * time.Millisecond

// emptySettings is the initial text for a new server's settings.
const emptySettings = `{"command": "", "args": [], "env": {}}`

// openEditor opens a server's settings for editing. Without a name it starts a new server, from the given settings if there are any.
func openEditor(d desk, name, settings string) {
	title := kit.T("Settings for %s", name)
	if name == "" {
		title = kit.T("New server from settings")
	}
	d.env.Push(title, editor(editorProps{desk: d, name: name, fixed: name != "", settings: settings}))
}

// editorProps are the props of editor.
type editorProps struct {
	desk     desk
	name     string // The server's name
	fixed    bool   // The server is already saved under this name, so the name cannot change
	settings string // The initial settings, as JSON
	folder   string // Folder that a git install created for the server
}

// editor edits a server's settings as JSON. The settings are checked while the user types.
var editor = component.New(func(c *state.Ctx, props editorProps) element.Node {
	d, env := props.desk, props.desk.env
	start := pretty(kit.Or(props.settings, emptySettings))
	name, setName := state.UseState(c, props.name)
	text, setText := state.UseState(c, start)
	busy, setBusy := state.UseState(c, false)
	failed, setFailed := state.UseState(c, "")
	settled, known := state.UseDebounce(c, text, checkAfter), state.UseDebounce(c, name, checkAfter)
	checked := kit.UseQuery(c, func(ctx context.Context) (*mcpv1.CheckResponse, error) {
		return d.api().Check(ctx, &mcpv1.CheckRequest{Name: known, Settings: settled})
	}, known, settled)
	listed := asked(c, kit.UseQuery(c, func(ctx context.Context) (*mcpv1.ListResponse, error) {
		return d.api().List(ctx, &mcpv1.ListRequest{Profile: d.profile})
	}, d.profile), "")
	// The editor closes itself after a save only if it is still open.
	shows := state.UseMemo(c, func() *atomic.Bool { return new(atomic.Bool) }, state.OnMount)
	state.UseEffect(c, func() state.Cleanup {
		shows.Store(true)
		return func() { shows.Store(false) }
	}, state.OnMount)
	edited := text != start || name != props.name

	save := func() {
		if busy {
			return
		}
		setBusy(true)
		setFailed("")
		go func() {
			answer, err := d.api().Save(env.Life(), &mcpv1.SaveRequest{Profile: d.profile, Name: name, Settings: text})
			if err == nil {
				err = refused(answer.GetIssues())
			}
			setBusy(false)
			if err != nil {
				setFailed(kit.Said(err))
				return
			}
			changed()
			env.Done(kit.T("%s is saved", name))
			if shows.Load() {
				env.Back()
			}
		}()
	}
	try := func(ctx context.Context) error {
		request := &mcpv1.ProbeRequest{Profile: d.profile, Name: name, Settings: text}
		if props.fixed && !edited {
			// The saved settings have the secrets that are masked here.
			request.Settings = ""
		} else if hides, err := d.masked(ctx, text); err != nil {
			return err
		} else if hides {
			return errors.New(kit.T("A secret is masked here, so these settings cannot be tested before they are saved."))
		}
		d.probe(kit.T("Test %s", name), request)
		return nil
	}
	token := func() {
		env.Prompt(kit.Prompt{
			Title: kit.T("Save a bearer token"), Label: kit.T("Token"), Secret: true, Yes: kit.T("Save"),
			Hint: kit.T("It is saved in the profile's keys file right away. The settings here get a header that refers to it."),
			Submit: func(ctx context.Context, value string) error {
				var settings map[string]any
				if err := json.Unmarshal([]byte(text), &settings); err != nil {
					return errors.New(kit.T("The settings are not a JSON object, so the header cannot be added."))
				}
				answer, err := d.api().SaveBearer(ctx, &mcpv1.SaveBearerRequest{Profile: d.profile, Name: name, Token: value})
				if err != nil {
					return err
				}
				if err := addHeaders(settings, answer.GetHeaders()); err != nil {
					return err
				}
				encoded, err := json.Marshal(settings)
				if err != nil {
					return err
				}
				setText(pretty(string(encoded)))
				env.Notify(style.Success, kit.T("The token is saved"), kit.T("The header refers to it as ${%s}. Save the settings to use it.", answer.GetKey()))
				return nil
			},
		})
	}
	replaces := ""
	if !props.fixed && serverOf(listed.Value, name) != nil {
		replaces = kit.T("A server called %s already exists. Replace its settings with these?", name)
	}
	cancel := kit.Action{Label: kit.T("Cancel"), Do: func() { env.Back() }}
	if edited {
		cancel.Confirm = kit.T("Leave the editor? Your changes are not saved.")
	}

	verdict := kit.Toned(kit.T("No problems found."), style.Success)
	switch issues := checked.Value.GetIssues(); {
	case busy:
		verdict = component.Spinner(component.SpinnerProps{Props: component.Props{Label: kit.T("Saving")}})
	case failed != "":
		verdict = kit.Banner(style.Danger, failed)
	case checked.Err != nil:
		verdict = kit.Banner(style.Warning, kit.Said(checked.Err))
	case len(issues) > 0:
		verdict = kit.Banner(style.Warning, strings.Join(issues, "\n"))
	case checked.Pending || settled != text:
		verdict = kit.Quiet(kit.T("Checking"))
	}
	var called, cloned element.Node
	if !props.fixed {
		called = component.Input(component.InputProps{TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Label: kit.T("Name"), AutoFocus: true}, Value: state.Bind(name, setName),
			Hint: kit.T("Lowercase letters, digits, dashes and underscores."),
		}}})
	}
	if props.folder != "" {
		cloned = kit.Quiet(kit.T("Its files are in %s.", props.folder))
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Enter the settings as a JSON object: command, args and env for a program, or url and headers for an address. Masked secrets keep their saved values."),
		Actions: []kit.Action{
			{Label: kit.T("Save"), Key: "ctrl+s", Global: true, Primary: true, Tone: style.Primary, Disabled: busy || name == "",
				Confirm: replaces, Do: save},
			{Label: kit.T("Test"), Key: "ctrl+t", Global: true, Disabled: name == "", Run: try},
			{Label: kit.T("Save a bearer token"), Key: "ctrl+o", Global: true, Disabled: name == "", Do: token},
			cancel,
		},
	}, called, cloned, component.TextArea(component.TextAreaProps{
		TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Label: kit.T("Settings"), AutoFocus: props.fixed, Style: kit.Fill}, Value: state.Bind(text, setText),
		}},
		Lines: component.Lines{LineNumbers: true}, ExternalEditor: true, OnEditorError: func(err error) { env.Fail(kit.T("Settings"), err) },
	}), verdict)
})

// masked reports whether settings contain the text that the server shows instead of a secret.
func (d desk) masked(ctx context.Context, settings string) (bool, error) {
	answer, err := d.settings().Get(ctx, &configv1.GetRequest{Profile: d.profile, Key: serversKey})
	if err != nil {
		return false, err
	}
	return answer.GetMask() != "" && strings.Contains(settings, answer.GetMask()), nil
}

// addHeaders adds headers, given as JSON, to a server's settings. A new header replaces any header with the same name, ignoring case.
func addHeaders(settings map[string]any, headers string) error {
	var add map[string]any
	if err := json.Unmarshal([]byte(headers), &add); err != nil {
		return err
	}
	all, _ := settings["headers"].(map[string]any)
	if all == nil {
		all = map[string]any{}
	}
	for name, value := range add {
		for held := range all {
			if strings.EqualFold(held, name) {
				delete(all, held)
			}
		}
		all[name] = value
	}
	settings["headers"] = all
	return nil
}
