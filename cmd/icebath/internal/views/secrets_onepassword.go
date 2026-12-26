package views

import (
	"cmp"
	"context"
	"errors"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	onepasswordv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/onepassword/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/onepassword/v1/onepasswordv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// secretsAccountPicker is the picker kind of the 1Password accounts op knows on the server's computer.
const secretsAccountPicker = "onepassword-account"

// secretsOnePasswordActions returns what the user can do with the 1Password store beyond what every store offers: set it up with an
// account or a service account token, save a new token, and read the guide to op. told hears what changed.
func secretsOnePasswordActions(app *core.App, w *lang.Language, nav kit.Nav, profile, label string, state *onepasswordv1.StateResponse,
	told func(string)) []kit.Action {
	loading := off(state == nil, w.T("The 1Password settings are still loading."))
	return []kit.Action{
		{Key: "a", Title: w.T("set up"), Off: loading, Run: func() { secretsOnePasswordSetup(app, w, nav, profile, label, state, told) }},
		{Key: "u", Title: w.T("new token"), Off: loading, Run: func() { secretsOnePasswordToken(app, w, nav, profile, label, state, told) }},
		{Key: "o", Title: w.T("guide"), Off: off(state.GetDocs() == "", w.T("There is no guide to op.")),
			Run: func() { nav.Link(state.GetDocs()) }},
	}
}

// secretsOnePasswordSetup asks how op signs in, with an account it knows or with a service account token, and sets the store up that way.
func secretsOnePasswordSetup(app *core.App, w *lang.Language, nav kit.Nav, profile, label string, state *onepasswordv1.StateResponse,
	told func(string)) {
	ways := []kit.Option{
		{Value: "account", Title: w.T("An account on the server's computer"), About: w.T("op signs in with an account it knows there")},
		{Value: "token", Title: w.T("A service account token"), About: state.GetTokenHelp()},
	}
	current := "account"
	if state.GetTokenSet() && state.GetAccount() == "" {
		current = "token"
	}
	// pick asks how op signs in. The token form after it goes back to this choice with its Back button.
	var pick func()
	pick = func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Set up %s", label), Options: ways, Current: current, Close: close,
				Submit: func(_ context.Context, way string) error {
					secretsOnePasswordWay(app, w, nav, profile, label, state, told, way, pick)
					return nil
				}})
		})
	}
	pick()
}

// secretsOnePasswordWay sets the 1Password store up the way the user picked: with an account op knows, or with a service account token
// in a form. The form's Back button runs back.
func secretsOnePasswordWay(app *core.App, w *lang.Language, nav kit.Nav, profile, label string, state *onepasswordv1.StateResponse,
	told func(string), way string, back func()) {
	if way == "account" {
		nav.Ask(func(close func()) m.Node {
			return secretsAccounts(secretsAccountsProps{profile: profile, label: label, current: state.GetAccount(), done: told, close: close})
		})
		return
	}
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("Set up %s with a token", label), Action: w.As("verb", "Set up"), Close: close, About: state.GetTokenHelp(),
			Back: func() {
				close()
				back()
			},
			Fields: []kit.Field{
				{Key: "token", Label: w.T("Service account token"), Kind: kit.FieldSecret, Needed: !state.GetTokenSet(),
					Help: secretsSaved(w, state.GetTokenSet())},
				{Key: "variable", Label: w.T("Saved as"), Value: state.GetTokenEnv(), Help: w.T("The variable that keeps the token.")},
				{Key: "program", Label: w.T("op program"), Value: state.GetBinaryPath(), Hint: "op",
					Help: w.T("Leave it blank to use op from PATH.")},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				return secretsOnePasswordRun(ctx, app, w, label, &onepasswordv1.SetupRequest{Profile: profile,
					Token: strings.TrimSpace(values["token"]), TokenEnv: strings.TrimSpace(values["variable"]),
					BinaryPath: strings.TrimSpace(values["program"])}, told)
			},
		})
	})
}

// secretsSaved says that a saved token is used when the field is left blank, and nothing when no token is saved.
func secretsSaved(w *lang.Language, saved bool) string {
	if !saved {
		return ""
	}
	return w.T("Leave it blank to use the saved token.")
}

// secretsOnePasswordRun sets the 1Password store up as request asks, and refuses when op is missing or did not sign in, saying what to do.
func secretsOnePasswordRun(ctx context.Context, app *core.App, w *lang.Language, label string, request *onepasswordv1.SetupRequest, told func(string)) error {
	answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*onepasswordv1.SetupResponse, error) {
		return onepasswordv1connect.NewOnePasswordServiceClient(conn).Setup(ctx, request)
	})
	switch {
	case err != nil:
		return err
	case answer.GetBinaryMissing():
		return errors.New(cmp.Or(answer.GetRemedy(), w.T("op was not found, so nothing was saved.")))
	case answer.GetNotSignedIn():
		return errors.New(cmp.Or(answer.GetRemedy(), w.T("op did not sign in, so nothing was saved.")))
	}
	said := []string{w.T("%s is on.", label)}
	if identity := answer.GetIdentity(); identity != "" {
		said = []string{w.T("%s is on, signed in as %s.", label, identity)}
	}
	switch {
	case answer.GetSavedToken():
		said = append(said, w.T("Saved the token as %s in %s.", answer.GetTokenEnv(), kit.Tilde(answer.GetEnvPath())))
	case answer.GetEnvToken():
		said = append(said, w.T("It uses the token already in %s.", answer.GetTokenEnv()))
	}
	if remedy := answer.GetRemedy(); remedy != "" {
		said = append(said, remedy)
	}
	told(strings.Join(said, " "))
	return nil
}

// secretsOnePasswordToken asks for a new service account token and saves it, after op signs in with it unless the user asks to skip
// the check.
func secretsOnePasswordToken(app *core.App, w *lang.Language, nav kit.Nav, profile, label string, state *onepasswordv1.StateResponse,
	told func(string)) {
	nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{
			Title: w.T("New %s token", label), Action: w.T("Save"), Close: close, About: state.GetTokenHelp(),
			Fields: []kit.Field{
				{Key: "token", Label: w.T("Service account token"), Kind: kit.FieldSecret, Needed: true},
				{Key: "verify", Label: w.T("Sign in with it first"), Kind: kit.FieldToggle, Value: "true"},
			},
			Submit: func(ctx context.Context, values map[string]string) error {
				answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*onepasswordv1.TokenResponse, error) {
					return onepasswordv1connect.NewOnePasswordServiceClient(conn).Token(ctx, &onepasswordv1.TokenRequest{Profile: profile,
						Token: strings.TrimSpace(values["token"]), Verify: values["verify"] == "true"})
				})
				switch {
				case err != nil:
					return err
				case answer.GetBinaryMissing():
					return errors.New(cmp.Or(answer.GetRemedy(), w.T("op was not found, so the token was not saved.")))
				case answer.GetRejected():
					return errors.New(cmp.Or(answer.GetRemedy(), w.T("op refused the token, so it was not saved.")))
				}
				said := []string{w.T("Saved the token as %s in %s.", answer.GetTokenEnv(), kit.Tilde(answer.GetEnvPath()))}
				if identity := answer.GetIdentity(); identity != "" {
					said = append(said, w.T("op signed in as %s.", identity))
				}
				if answer.GetDisabled() {
					said = append(said, w.T("%s is off, so the token is used once you turn it on.", label))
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

// secretsAccountsProps configure the picker that chooses the 1Password account for op.
type secretsAccountsProps struct {
	// profile is the profile with the store, empty to use the window profile
	profile string
	// label is the store's name for people
	label string
	// current is the account in the settings, empty when op signs in to its default account
	current string
	// done hears what the setup said
	done func(string)
	// close closes the picker
	close func()
}

// secretsAccounts lets the user pick the account op signs in to from the accounts it knows on the server's computer, or type another
// sign-in address, and sets the store up with it.
var secretsAccounts = m.Component(func(c *m.Ctx, p secretsAccountsProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*configv1.OptionsResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Profile: p.profile, Picks: secretsAccountPicker})
	}, nil, p.profile)
	options := []kit.Option{{Value: "", Title: w.T("Default op account"), About: w.T("The account op uses by default")}}
	for _, option := range listed.Value.GetOptions() {
		if option.GetValue() == "" {
			continue
		}
		options = append(options, kit.Option{Value: option.GetValue(), Title: cmp.Or(option.GetTitle(), option.GetValue()),
			About: option.GetDescription(), Badge: option.GetBadge(), Group: option.GetGroup(), Off: option.GetUnavailable()})
	}
	return kit.Pick(kit.PickProps{Title: w.T("Account for %s", p.label), Options: options, Current: p.current,
		Loading: listed.Loading && !listed.Ready, Problem: listed.Problem, About: listed.Value.GetNote(),
		Custom: !listed.Ready || listed.Value.GetAllowCustom(), Close: p.close,
		Submit: func(ctx context.Context, account string) error {
			return secretsOnePasswordRun(ctx, app, w, p.label, &onepasswordv1.SetupRequest{Profile: p.profile, Account: account}, p.done)
		}})
})
