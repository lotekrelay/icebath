package providers

import (
	"context"
	"strings"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

func TestSignIns(t *testing.T) {
	v := newVendor(t)
	v.keys = []string{"key-1"}
	env := start(t)
	added(t, env, &providerv1.AddRequest{Spec: "custom", Name: "home", Title: "Home", BaseUrl: v.URL + "/v1"})
	w := open(t, env, viewSignIns, "", wide)
	w.see("Home")
	w.gone("Checking programs")
	w.print()
	w.tab("Providers to add")
	w.see("Sign-in methods")
	w.print()

	w.tab("Set up")
	env.Open(viewSignIns, "provider home")
	w.see("A self-hosted or rented model server")
	w.print()
	w.press("Sign in")
	w.see("How to connect")
	w.pick("Paste a key")
	w.see("Your answer")
	w.write("Your answer", "key-1")
	w.Press("enter")
	w.see("You are signed in")
	w.press("Close")
	w.see("Connect another account")
	w.print()
	w.press("Sign out")
	w.see("The saved sign-in is deleted from the server")
	w.print()
	w.press("Sign out")
	w.gone("The saved sign-in is deleted from the server")
	w.gone("Connect another account")

	// A sign-in that another client started shows as running and can be cancelled.
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	flow, err := deskOf(env).signing().Start(ctx, &signinv1.StartRequest{
		Subject: &signinv1.Subject{Kind: icebath.SignInProvider, Name: "home"}, Method: "api-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	asked, ended := make(chan struct{}), make(chan *signinv1.Step, 1)
	go func() {
		var last *signinv1.Step
		_ = kit.Each(flow, func(step *signinv1.Step) {
			last = step
			if step.GetAsk() != "" {
				close(asked)
			}
		})
		ended <- last
	}()
	select {
	case <-asked:
	case last := <-ended:
		t.Fatalf("the sign-in ended with %v before it asked for anything", last)
	}
	env.Open(viewSignIns, "provider")
	w.see("Only this kind: Provider")
	w.see("Signing in")
	w.print()
	w.press("Cancel the sign-in")
	w.gone("Signing in")
	if last := <-ended; last.GetFailure() != signinv1.Failure_FAILURE_CANCELLED {
		t.Fatalf("the sign-in ended with %v", last)
	}

	// Sign out of all sign-ins with the same kind.
	if _, err := api(env).Connect(context.Background(), &providerv1.ConnectRequest{
		Provider: "home", Fields: map[string]string{"api_key": "key-1"},
	}); err != nil {
		t.Fatal(err)
	}
	w.press("Reload")
	w.see("Connect another account")
	w.press("Sign out by kind")
	w.see("Choose the sign-ins to end")
	w.pick("Provider Home")
	w.see("Sign out of Home?")
	w.print()
	w.Press("y")
	w.see("Not needed")
	if n := len(provider(t, env, "home").GetAccounts()); n != 0 {
		t.Fatalf("%d accounts are left", n)
	}
}

// TestRenew makes the calls that renew a sign-in. Only browser sign-ins can be renewed, so the server returns an error for a key.
func TestRenew(t *testing.T) {
	v := newVendor(t)
	env := start(t)
	added(t, env, &providerv1.AddRequest{Spec: "custom", Name: "home", Title: "Home", BaseUrl: v.URL + "/v1"})
	if _, err := api(env).Connect(context.Background(), &providerv1.ConnectRequest{
		Provider: "home", Title: "Key", Fields: map[string]string{"api_key": "key-1"},
	}); err != nil {
		t.Fatal(err)
	}
	d, p := deskOf(env), provider(t, env, "home")
	account := p.GetAccounts()[0]
	account.Actions = append(account.Actions, providerv1.AccountAction_ACCOUNT_ACTION_RENEW)
	signIn := &signinv1.SignIn{Subject: &signinv1.Subject{Kind: icebath.SignInProvider, Name: "home"}, Renews: true}
	for _, actions := range [][]kit.Action{d.accountActions(p, account, true, nil, nil), d.signInActions(signIn, true)} {
		found := false
		for _, a := range actions {
			if !a.Hidden && strings.HasPrefix(a.Label, "Renew") {
				found = true
				if err := a.Run(context.Background()); err == nil {
					t.Error("a key was renewed")
				} else {
					t.Log(kit.Said(err))
				}
			}
		}
		if !found {
			t.Error("there is no way to renew")
		}
	}
}

// TestMethods shows the information about a sign-in method before the sign-in starts.
func TestMethods(t *testing.T) {
	env := start(t)
	w := open(t, env, viewSignIns, "", wide)
	w.see("Set up")
	d := deskOf(env)
	to := connecting{title: "Acme", subject: icebath.SignInSubject{Kind: icebath.SignInProviderKind, Name: "acme"}}
	d.choose(to, &signinv1.SignIn{Methods: []*signinv1.Method{{Name: "out", Title: "Browser", Outside: true, Elsewhere: "Run `acme login` in a terminal."}}})
	w.see("acme login")
	w.print()
	w.Press("esc")
	w.gone("acme login")
	d.choose(to, &signinv1.SignIn{Unready: "Set Acme's address first."})
	w.see("Set Acme's address first")
	w.Press("esc")
	w.gone("Set Acme's address first")
	d.begin(to, &signinv1.Method{Name: "device", Title: "Acme account", Browser: "Opens the browser on this computer", NeedsName: true, Exclusive: true,
		Shared: map[string]string{"ACME_TOKEN": "The acme program reads it too."}})
	w.see("ACME_TOKEN")
	w.see("How to sign in")
	w.print()
	if notes := methodNotes(&signinv1.Method{ReadsComputer: true}, false); len(notes) != 1 {
		t.Errorf("the notes for another computer are %q", notes)
	}
}

func TestProxy(t *testing.T) {
	env := start(t)
	w := open(t, env, viewProxy, "", wide)
	w.see("Who can reach it")
	w.print()
	w.press("Reload")
	w.see("Off")
	set := configv1connect.NewConfigServiceClient(env.Conn())
	if _, err := set.Set(context.Background(), &configv1.SetRequest{Key: "signin_proxy.address", Value: "0.0.0.0:0"}); err != nil {
		t.Fatal(err)
	}
	if _, err := set.Set(context.Background(), &configv1.SetRequest{Key: "signin_proxy.enabled", Value: "true", Consented: true}); err != nil {
		t.Fatal(err)
	}
	w.press("Reload")
	w.see("On")
	w.print()
}
