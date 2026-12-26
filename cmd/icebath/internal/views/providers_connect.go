package views

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	providerv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/provider/v1/providerv1connect"
)

// The ways to connect by an API key or by the environment variable set to it, which the view asks for in one form.
const (
	// providersKeyType is the type of the way that takes an API key the user pastes
	providersKeyType = "api-key"
	// providersEnvType is the type of the way that reads the key from an environment variable
	providersEnvType = "key-env"
)

// The ConnectRequest field names for a connection by key.
const (
	// providersKeyField holds the key itself
	providersKeyField = "api_key"
	// providersEnvField holds the name of the variable that holds the key
	providersEnvField = "key_env"
)

// providersAddOnly is the value of the choice that adds a provider without connecting an account to it.
const providersAddOnly = "\x00add"

// providersTarget is where a connection saves an account: one of the profile's providers, or a kind of provider, from which the
// server adds a new provider for the account.
type providersTarget struct {
	// profile is the profile that keeps the account, empty when it is the window's own profile
	profile string
	// provider is the configured provider, empty to add one of kind
	provider string
	// kind is the kind of provider, and address its server's address when the kind needs one
	kind, address string
	// account is the account to connect again, empty to connect another one, and accountTitle what it is called
	account, accountTitle string
	// label is the user-facing name of the provider or the kind
	label string
	// keyEnv are the variables the kind reads its key from, the first of which the environment way offers
	keyEnv []string
	// signup is where the user gets a key
	signup string
	// done hears the provider that keeps the account, once the account is saved
	done func(provider string)
}

// providersConnect lets the user pick a way to connect an account to target, and connects it that way.
func providersConnect(nav kit.Nav, target providersTarget) {
	var open func()
	open = func() {
		nav.Ask(func(close func()) m.Node {
			return providersWays(providersWaysProps{target: target, close: close, again: open})
		})
	}
	open()
}

// providersWaysProps describe the picker that lists the ways to connect an account.
type providersWaysProps struct {
	// target is where the account is saved, and close closes the picker
	target providersTarget
	close  func()
	// again shows the picker once more, and a form that goes back to the ways calls it
	again func()
}

// providersWays lists the ways the server offers to connect an account to a provider or a kind, in the order it offers them, and
// starts the way the user picks: a key or a variable asked in a form, a sign-in run in a dialog, or instructions for a way that runs
// outside icebath.
var providersWays = m.Component(func(c *m.Ctx, p providersWaysProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	target := p.target
	ways := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*providerv1.SignInMethodsResponse, error) {
		request := &providerv1.SignInMethodsRequest{Profile: target.profile, Provider: target.provider, Account: target.account}
		if target.provider == "" {
			request.Spec = target.kind
		}
		return providerv1connect.NewProviderServiceClient(conn).SignInMethods(ctx, request)
	}, nil)
	elsewhere := kit.UseLoad(c, func(ctx context.Context, _ core.Conn) (bool, error) {
		client := app.Client()
		return client != nil && client.BrowserElsewhere(ctx), nil
	}, nil)

	methods := ways.Value.GetMethods()
	options := make([]kit.Option, 0, len(methods)*2+1)
	for n, method := range methods {
		about := kit.OneLine(method.GetAbout())
		if method.GetReadsComputer() && elsewhere.Value {
			about = w.T("Uses credentials on the server host, not your local machine. %s", about)
		}
		// A way that signs in with a code also comes as a sign-in that the browser finishes by coming back, and the badges tell the two apart.
		browser := method.GetBrowser()
		twofold := browser != "" && !method.GetOutside()
		option := kit.Option{Value: strconv.Itoa(n), Title: kit.OneLine(cmp.Or(method.GetTitle(), method.GetName())), About: about}
		switch {
		case method.GetOutside():
			option.Badge = w.T("outside icebath")
		case twofold:
			option.Badge = w.T("with a code")
		}
		options = append(options, option)
		if twofold {
			options = append(options, kit.Option{Value: strconv.Itoa(n) + ":browser", About: w.Capital(kit.OneLine(browser)),
				Title: option.Title, Badge: w.T("in this browser")})
		}
	}
	if target.provider == "" && target.account == "" {
		options = append(options, kit.Option{Value: providersAddOnly, Title: w.T("Add without an account"),
			About: w.T("Add %s now and connect an account later", target.label)})
	}
	problem := ways.Problem
	if ways.Ready && len(methods) == 0 && problem == "" && target.provider != "" {
		problem = w.T("%s has no way to connect an account here. Its settings may be all it needs.", target.label)
	}
	title := w.T("Connect %s", target.label)
	if target.account != "" {
		title = w.T("Connect %s again", cmp.Or(target.accountTitle, target.account))
	}
	return kit.Pick(kit.PickProps{
		Title: title, Options: options, Loading: !ways.Ready && ways.Problem == "", Problem: problem, Close: p.close,
		Submit: func(_ context.Context, value string) error {
			if value == providersAddOnly {
				return providersAdd(app, target)
			}
			at, variant, _ := strings.Cut(value, ":")
			n, err := strconv.Atoi(at)
			if err != nil || n < 0 || n >= len(methods) {
				return nil
			}
			providersStart(nav, target, methods[n], variant == "browser", p.again)
			return nil
		},
	})
})

// providersAdd adds a provider of target's kind without an account, and passes its name to target.done.
func providersAdd(app *core.App, target providersTarget) error {
	answer, err := providersCall(app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.AddResponse, error) {
		return service.Add(ctx, &providerv1.AddRequest{Profile: target.profile, Spec: target.kind, BaseUrl: target.address,
			RequestId: uuid.NewString()})
	})
	if err != nil {
		return err
	}
	if target.done != nil {
		target.done(answer.GetProvider().GetName())
	}
	return nil
}

// providersStart starts connecting an account to target the way method does: it shows instructions for a way that runs outside
// icebath, asks for a key or a variable in a form, and runs every other way as a sign-in, asking first for the title of the account
// when the provider has an account connected that way already. browser runs a sign-in by code in the browser instead, and ways shows
// the ways to connect again, for a form that goes back to them.
func providersStart(nav kit.Nav, target providersTarget, method *providerv1.SignInMethod, browser bool, ways func()) {
	kind, kindType := method.GetKind(), strings.TrimSpace(method.GetType())
	switch {
	case method.GetOutside():
		nav.Ask(func(close func()) m.Node {
			return providersElsewhere(providersElsewhereProps{target: target, method: method, close: close})
		})
	case kind == providerv1.SignInKind_SIGN_IN_KIND_API_KEY && kindType == providersKeyType,
		kind == providerv1.SignInKind_SIGN_IN_KIND_KEY_ENV && kindType == providersEnvType:
		nav.Ask(func(close func()) m.Node {
			return providersKey(providersKeyProps{target: target, method: method, close: close, back: func() {
				close()
				ways()
			}})
		})
	case method.GetNeedsName() && target.account == "":
		nav.Ask(func(close func()) m.Node {
			return providersNaming(providersNamingProps{target: target, method: method, browser: browser, close: close})
		})
	default:
		nav.Ask(func(close func()) m.Node {
			return providersSignIn(providersSignInProps{target: target, method: method, browser: browser, close: close})
		})
	}
}

// providersElsewhereProps describe the instructions for a way that runs outside icebath.
type providersElsewhereProps struct {
	// target is where the account would be saved, method the way, and close closes the dialog
	target providersTarget
	method *providerv1.SignInMethod
	close  func()
}

// providersElsewhere shows how to connect an account in a way that runs outside icebath.
var providersElsewhere = m.Component(func(c *m.Ctx, p providersElsewhereProps) m.Node {
	w := kit.UseWords(c)
	text := cmp.Or(p.method.GetElsewhere(), p.method.GetAbout(), w.T("This way runs outside icebath."))
	return kit.Show(kit.ShowProps{Title: w.T("%s outside icebath", kit.OneLine(cmp.Or(p.method.GetTitle(), p.target.label))), Prose: text,
		Close: p.close})
})

// providersNamingProps describe the question that asks what to call the account a sign-in adds.
type providersNamingProps struct {
	// target is where the account is saved, method the way it signs in, and browser whether it signs in by code in the browser
	target  providersTarget
	method  *providerv1.SignInMethod
	browser bool
	// close closes the question
	close func()
}

// providersNaming asks for the title of an account a sign-in adds to a provider that has an account connected that way already, and
// starts the sign-in with it.
var providersNaming = m.Component(func(c *m.Ctx, p providersNamingProps) m.Node {
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	return kit.Prompt(kit.PromptProps{
		Title: w.T("Account name"), Action: w.T("Continue"), Close: p.close, Hint: w.T("Work"),
		About: w.T("%s already has an account connected this way. Give this account a name to tell them apart, or leave it blank to use its sign-in identity.",
			p.target.label),
		Submit: func(_ context.Context, title string) error {
			nav.Ask(func(close func()) m.Node {
				return providersSignIn(providersSignInProps{target: p.target, method: p.method, browser: p.browser, title: strings.TrimSpace(title),
					close: close})
			})
			return nil
		},
	})
})

// providersKeyProps describe the form that connects an account by a key or by the variable set to it.
type providersKeyProps struct {
	// target is where the account is saved, method the way, close closes the form, and back shows the ways to connect again
	target      providersTarget
	method      *providerv1.SignInMethod
	close, back func()
}

// providersKey asks for an API key, or the environment variable that holds it, with the title of the account when the provider has
// an account connected that way already, and connects the account with it. The server checks a key with the provider before it keeps
// it, and the form shows its refusal.
var providersKey = m.Component(func(c *m.Ctx, p providersKeyProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	target, method := p.target, p.method
	byVariable := method.GetKind() == providerv1.SignInKind_SIGN_IN_KIND_KEY_ENV
	var fields []kit.Field
	if method.GetNeedsName() && target.account == "" {
		fields = append(fields, kit.Field{Key: "title", Label: w.T("Account name"), Hint: w.T("Work"),
			Help: w.T("The provider has an account connected this way already, and the name tells them apart.")})
	}
	about := kit.OneLine(method.GetAbout())
	if byVariable {
		first := ""
		if len(target.keyEnv) > 0 {
			first = target.keyEnv[0]
		}
		var shared []string
		for _, name := range slices.Sorted(maps.Keys(method.GetShared())) {
			shared = append(shared, w.T("%s: %s", name, kit.OneLine(method.GetShared()[name])))
		}
		fields = append(fields, kit.Field{Key: "value", Label: w.T("Environment variable"), Value: first, Needed: true, Hint: w.T("The variable with the key"),
			Help: strings.Join(shared, "\n")})
	} else {
		help := ""
		if target.signup != "" {
			help = w.T("Get a key at %s.", target.signup)
		}
		fields = append(fields, kit.Field{Key: "value", Label: w.T("API key"), Kind: kit.FieldSecret, Needed: true, Help: help})
	}
	title := w.T("Connect %s", target.label)
	if target.account != "" {
		title = w.T("Replace the key for %s", cmp.Or(target.accountTitle, target.account))
	}
	return kit.Form(kit.FormProps{
		Title: title, About: about, Fields: fields, Action: w.T("Connect"), Close: p.close, Back: p.back,
		Submit: func(_ context.Context, values map[string]string) error {
			field := providersKeyField
			if byVariable {
				field = providersEnvField
			}
			request := &providerv1.ConnectRequest{Profile: target.profile, Provider: target.provider, Account: target.account,
				Title: strings.TrimSpace(values["title"]), Fields: map[string]string{field: providersYAML(strings.TrimSpace(values["value"]))},
				RequestId: uuid.NewString()}
			if target.provider == "" {
				request.Spec, request.BaseUrl = target.kind, target.address
			}
			answer, err := providersCall(app, func(ctx context.Context, service providerv1connect.ProviderServiceClient) (*providerv1.ConnectResponse, error) {
				return service.Connect(ctx, request)
			})
			if err != nil {
				return err
			}
			account := kit.OneLine(cmp.Or(answer.GetAccount().GetTitle(), answer.GetAccount().GetName()))
			label := providersLabel(answer.GetProvider())
			if answer.GetAdded() {
				providersTell(app, w.T("Added %s and connected the account %s.", label, account))
			} else {
				providersTell(app, w.T("Connected the account %s to %s.", account, label))
			}
			if target.done != nil {
				target.done(answer.GetProvider().GetName())
			}
			return nil
		},
	})
})
