package views

import (
	"cmp"
	"context"
	"errors"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	bitwardenv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/bitwarden/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/bitwarden/v1/bitwardenv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// secretsSelfHosted is the region BitwardenService offers for a server the user runs, where the user enters the server address.
const secretsSelfHosted = "own"

// secretsBitwardenActions returns what the user can do with the Bitwarden store beyond what every store offers: set it up for a
// project, save a new access token, and check the saved one. told hears what changed.
func secretsBitwardenActions(app *core.App, w *lang.Language, nav kit.Nav, run kit.Run, profile string, state *bitwardenv1.StateResponse,
	told func(string)) []kit.Action {
	loading := off(state == nil, w.T("The Bitwarden settings are still loading."))
	return []kit.Action{
		{Key: "a", Title: w.T("set up"), Off: loading, Run: func() { secretsBitwardenSetup(app, w, nav, profile, state, told) }},
		{Key: "u", Title: w.T("new token"), Off: loading, Run: func() { secretsBitwardenToken(app, w, nav, profile, state, told) }},
		{Key: "t", Title: w.T("check token"), Off: cmp.Or(loading, off(!state.GetTokenSet(), w.T("No access token is saved yet."))), Run: func() {
			run.Do(w.T("Secret stores"), func(ctx context.Context, conn core.Conn) error {
				answer, err := bitwardenv1connect.NewBitwardenServiceClient(conn).Validate(ctx, &bitwardenv1.ValidateRequest{Profile: profile})
				if err != nil {
					return err
				}
				said, tone := w.T("Bitwarden accepted the access token."), core.ToneGood
				switch {
				case answer.GetSkipped() != "":
					said, tone = answer.GetSkipped(), core.ToneInfo
				case answer.GetFailure() != nil:
					said, tone = secretsBitwardenFailure(answer.GetFailure()), core.ToneError
				}
				if answer.GetOddToken() {
					said += " " + w.T("The token does not start with 0., so it may not be a Secrets Manager access token.")
				}
				app.Notify(core.Note{Tone: tone, Title: w.T("Secret stores"), Text: said, Key: "secrets-bitwarden"})
				return nil
			})
		}},
	}
}

// secretsBitwardenFailure writes why Bitwarden refused a request and what to do about it.
func secretsBitwardenFailure(failure *bitwardenv1.Failure) string {
	return strings.TrimSpace(failure.GetText() + " " + failure.GetRemedy())
}

// secretsBitwardenSetup asks for the region, then for the access token and, for a server the user runs, its address, lists the projects
// the token sees on that server, and turns the store on for the project the user picks, showing what its next load does with each
// secret.
func secretsBitwardenSetup(app *core.App, w *lang.Language, nav kit.Nav, profile string, state *bitwardenv1.StateResponse, told func(string)) {
	regions := make([]kit.Option, 0, len(state.GetRegions()))
	for _, region := range state.GetRegions() {
		regions = append(regions, kit.Option{Value: region.GetId(), Title: cmp.Or(region.GetTitle(), region.GetId()), About: region.GetDetail()})
	}
	// pick asks for the region. The form after it goes back to this choice with its Back button.
	var pick func()
	// ask asks for what the region needs: the server address for a server the user runs, and the access token.
	ask := func(region string) {
		title := region
		address := ""
		for _, each := range state.GetRegions() {
			if each.GetId() == region {
				title, address = cmp.Or(each.GetTitle(), each.GetId()), each.GetServerUrl()
			}
		}
		help := state.GetTokenHelp()
		if state.GetTokenSet() {
			help = strings.TrimSpace(help + " " + w.T("Leave it blank to use the saved token."))
		}
		fields := []kit.Field{{Key: "token", Label: w.T("Access token"), Kind: kit.FieldSecret, Needed: !state.GetTokenSet(), Help: help}}
		if region == secretsSelfHosted {
			server := ""
			if state.GetRegion() == secretsSelfHosted {
				server = state.GetServerUrl()
			}
			fields = append([]kit.Field{{Key: "server", Label: w.T("Server address"), Value: server, Hint: "https://", Needed: true,
				Help: w.T("Your Bitwarden server's address, starting with https://.")}}, fields...)
		}
		heading := w.T("Set up Bitwarden")
		if title != "" {
			heading = w.T("Set up Bitwarden: %s", title)
		}
		nav.Ask(func(close func()) m.Node {
			var back func()
			if pick != nil {
				back = func() {
					close()
					pick()
				}
			}
			return kit.Form(kit.FormProps{
				Title: heading, Action: w.T("Next"), Close: close, Fields: fields, Back: back,
				About: w.T("Bitwarden Secrets Manager loads every secret in one project into the profile through the bws program."),
				Submit: func(ctx context.Context, values map[string]string) error {
					if region == secretsSelfHosted {
						address = strings.TrimSpace(values["server"])
					}
					token := strings.TrimSpace(values["token"])
					listed, err := core.Call(app, func(_ context.Context, conn core.Conn) (*bitwardenv1.ProjectsResponse, error) {
						return bitwardenv1connect.NewBitwardenServiceClient(conn).Projects(ctx, &bitwardenv1.ProjectsRequest{Profile: profile, Token: token,
							ServerUrl: address})
					})
					switch {
					case err != nil:
						return err
					case listed.GetFailure() != nil:
						return errors.New(secretsBitwardenFailure(listed.GetFailure()))
					case len(listed.GetProjects()) == 0:
						return errors.New(cmp.Or(listed.GetRemedy(), w.T("This token cannot see any project on this server. Give its machine account access to a project.")))
					}
					secretsBitwardenProject(app, w, nav, profile, state, token, address, listed.GetProjects(), told)
					return nil
				},
			})
		})
	}
	if len(regions) < 2 {
		region := state.GetRegion()
		if region == "" && len(regions) == 1 {
			region = regions[0].Value
		}
		ask(region)
		return
	}
	pick = func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Where your Bitwarden account is"), Options: regions, Current: state.GetRegion(), Close: close,
				Submit: func(_ context.Context, region string) error {
					ask(region)
					return nil
				}})
		})
	}
	pick()
}

// secretsBitwardenProject lets the user pick the project the Bitwarden store loads, or type its ID or a ${NAME} reference, then sets the
// store up for it and shows what the next load does.
func secretsBitwardenProject(app *core.App, w *lang.Language, nav kit.Nav, profile string, state *bitwardenv1.StateResponse, token,
	address string, projects []*bitwardenv1.Project, told func(string)) {
	options := make([]kit.Option, 0, len(projects))
	for _, project := range projects {
		options = append(options, kit.Option{Value: project.GetId(), Title: cmp.Or(project.GetName(), project.GetId()), About: project.GetId()})
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Bitwarden project"), Options: options, Current: state.GetProjectId(), Custom: true, Close: close,
			Submit: func(ctx context.Context, project string) error {
				preview, err := core.Call(app, func(_ context.Context, conn core.Conn) (*bitwardenv1.Preview, error) {
					return bitwardenv1connect.NewBitwardenServiceClient(conn).Setup(ctx, &bitwardenv1.SetupRequest{Profile: profile, Token: token,
						ServerUrl: address, ProjectId: project})
				})
				if err != nil {
					return err
				}
				told(w.T("Bitwarden is on and loads the project."))
				lines := []string{w.T("Bitwarden is set up. Its next load does this with each secret in the project:")}
				for _, row := range preview.GetRows() {
					lines = append(lines, "- `"+row.GetName()+"`: "+row.GetSaid())
				}
				if len(preview.GetRows()) == 0 {
					lines = append(lines, w.T("The project has no secrets yet."))
				}
				for _, warning := range preview.GetWarnings() {
					lines = append(lines, "", "> "+warning)
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Show(kit.ShowProps{Title: w.T("Bitwarden"), Prose: strings.Join(lines, "\n"), Close: close})
				})
				return nil
			}})
	})
}

// secretsBitwardenToken asks for a new access token and saves it, after Bitwarden accepts it unless the user asks to skip the check.
func secretsBitwardenToken(app *core.App, w *lang.Language, nav kit.Nav, profile string, state *bitwardenv1.StateResponse, told func(string)) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("New Bitwarden access token"), Action: w.T("Save"), Close: close, About: state.GetTokenHelp(),
			Fields: []kit.Field{
				{Key: "token", Label: w.T("Access token"), Kind: kit.FieldSecret, Needed: true},
				{Key: "verify", Label: w.T("Check it with Bitwarden first"), Kind: kit.FieldToggle, Value: "true"},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*bitwardenv1.TokenResponse, error) {
					return bitwardenv1connect.NewBitwardenServiceClient(conn).Token(ctx, &bitwardenv1.TokenRequest{Profile: profile,
						Token: strings.TrimSpace(values["token"]), Verify: values["verify"] == "true"})
				})
				switch {
				case err != nil:
					return err
				case answer.GetFailure() != nil:
					return errors.New(secretsBitwardenFailure(answer.GetFailure()))
				case answer.GetBinaryMissing():
					return errors.New(cmp.Or(answer.GetRemedy(), w.T("bws could not be found or installed, so the token was not saved.")))
				}
				said := []string{w.T("Saved the token as %s in %s.", answer.GetTokenEnv(), kit.Tilde(answer.GetEnvPath()))}
				if values["verify"] == "true" {
					said = append(said, w.N(answer.GetProjects(), "It sees %d project.", "It sees %d projects.", answer.GetProjects()))
				}
				if hidden := answer.GetHiddenProject(); hidden != "" {
					said = append(said, w.T("It cannot see %s, the project in the settings.", hidden))
				}
				if answer.GetDisabled() {
					said = append(said, w.T("Bitwarden is off, so the token is used once you turn it on."))
				}
				if answer.GetOddToken() {
					said = append(said, w.T("The token does not start with 0., so it may not be a Secrets Manager access token."))
				}
				if remedy := answer.GetRemedy(); remedy != "" {
					said = append(said, remedy)
				}
				told(strings.Join(said, " "))
				return nil
			},
		})
	})
}
