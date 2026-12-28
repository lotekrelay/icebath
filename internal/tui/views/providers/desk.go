package providers

import (
	"context"

	icebath "github.com/lotekrelay/icebath-server/v2"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// desk is the context that a view's parts share: the Env, the displayed profile, and a counter for changes made in the view. Every page
// reloads when the counter changes. An empty profile means the window's profile.
type desk struct {
	env     *kit.Env
	profile string
	changed *state.Store[int]
	page    func(pageProps) element.Node // Builds a provider page, so that parts of a provider page can open another provider
}

// useDesk returns a view's desk.
func useDesk(c *state.Ctx, profile string) desk {
	env := kit.Use(c)
	if profile == kit.UseProfile(c) {
		profile = ""
	}
	return desk{
		env: env, profile: profile, changed: state.UseMemo(c, func() *state.Store[int] { return state.NewStore(0) }, state.OnMount),
		page: func(props pageProps) element.Node { return providerPage(props) },
	}
}

// api returns the provider service client.
func (d desk) api() providerv1connect.ProviderServiceClient {
	return providerv1connect.NewProviderServiceClient(d.env.Conn())
}

// signing returns the sign-in service client.
func (d desk) signing() signinv1connect.SignInServiceClient {
	return signinv1connect.NewSignInServiceClient(d.env.Conn())
}

// touch reloads all of the view's pages.
func (d desk) touch() {
	d.changed.Update(func(n int) int { return n + 1 })
}

// done shows a change's result in a toast and reloads the pages. The said text is the server's own message if it sent one.
func (d desk) done(title, said string) {
	d.env.Notify(style.Success, title, said)
	d.touch()
}

// about returns a view's description. If the view shows a different profile than the window, the description starts with that profile's
// name.
func (d desk) about(said string) string {
	if d.profile != "" {
		return kit.T("You are viewing the profile %s. %s", d.profile, said)
	}
	return said
}

// here runs work that requires the window's own profile, such as a sign-in. If the view shows another profile, it first asks to switch
// the window to that profile.
func (d desk) here(work func()) {
	if d.profile == "" {
		work()
		return
	}
	d.env.Confirm(kit.Confirmation{
		Title: kit.T("Switch to the profile %s", d.profile),
		Body:  kit.T("A sign-in is saved in this window's profile. Switch the window to %s and continue?", d.profile),
		Run: func(ctx context.Context) error {
			err := d.env.SwitchProfile(ctx, d.profile)
			if err == nil {
				work()
			}
			return err
		},
	})
}

// settingKeys are the settings that affect the provider views. The last two are the provider and the model for new sessions. When the
// user picks a model for new sessions, it is saved to settingModel.
var settingKeys = []string{"providers", "models.overrides", "agent.provider", settingModel}

const settingModel = "agent.model"

// useProviders loads the profile's providers. It reloads them after every change made in the view, and when their settings change
// elsewhere.
func useProviders(c *state.Ctx, d desk) kit.Query[*providerv1.ListResponse] {
	told := kit.UseStream(c, func(ctx context.Context, emit func(int)) error {
		n := 0
		// The first call reports the current values, not a change.
		_ = d.env.Client.FollowSettings(ctx, d.profile, settingKeys, func([]icebath.Change) {
			n++
			emit(n)
		})
		return nil
	}, d.profile)
	state.UseEffect(c, func() state.Cleanup {
		if told.Value > 1 {
			d.touch()
		}
		return nil
	}, state.On(told.Value))
	return read(c, d, func(ctx context.Context) (*providerv1.ListResponse, error) {
		return d.api().List(ctx, &providerv1.ListRequest{Profile: d.profile})
	})
}
