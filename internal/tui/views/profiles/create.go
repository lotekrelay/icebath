package profiles

import (
	"context"
	"strings"

	"github.com/google/uuid"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// The starting points for a new profile.
const (
	startFresh    = ""
	startSettings = "settings"
	startAll      = "all"
)

// The choices for a new profile's sign-ins and keys.
const (
	signInsShared = ""
	signInsCopy   = "copy"
	signInsNone   = "none"
)

// draft is a new profile while the user fills in the form.
type draft struct {
	Name, Description string
	Start             string // startFresh, startSettings or startAll
	From              string // Profile to copy from. Empty means the window's profile.
	Channels, Sync    bool   // The chat apps are copied, and imports stay in sync. Both apply only to a copy.
	NoSkills          bool   // Leaves out the bundled skills. It applies only to a fresh profile.
	SignIns           string // signInsShared, signInsCopy or signInsNone
	Model, Provider   string
	Persona           string
}

// request returns the request that creates the profile. It omits the choices that do not apply to the selected starting point.
func (d draft) request() *profilev1.CreateRequest {
	r := &profilev1.CreateRequest{
		Name: strings.TrimSpace(d.Name), Description: d.Description, Soul: d.Persona, Model: d.Model, Provider: d.Provider,
		NoCredentials: d.SignIns == signInsNone, Isolated: d.SignIns == signInsCopy, RequestId: uuid.NewString(),
	}
	if d.Start == startFresh {
		r.NoSkills = d.NoSkills
		return r
	}
	r.From, r.Channels, r.SyncImports = d.From, d.Channels, d.Sync
	r.Clone, r.All = d.Start == startSettings, d.Start == startAll
	return r
}

// creatorProps are the props for creator.
type creatorProps struct {
	start draft
	done  func(name string) // Called with the new profile's name
}

// creator is the page for creating a profile.
var creator = component.New(func(c *state.Ctx, props creatorProps) element.Node {
	env := kit.Use(c)
	d, set := state.UseState(c, props.start)
	form := state.Bind(d, set)
	job := useWork(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*profilev1.ListResponse, error) {
		return service(env).List(ctx, &profilev1.ListRequest{})
	})
	create := func() {
		job.run(kit.T("Creating the profile"), func(ctx context.Context, _ func(string)) error {
			r, err := service(env).Create(ctx, d.request())
			if err != nil {
				return err
			}
			props.done(r.GetProfile().GetName())
			report(env, r)
			return nil
		})
	}
	from := []option{{"", kit.T("This window's profile")}}
	for _, p := range listed.Value.GetProfiles() {
		from = append(from, option{p.GetName(), title(p)})
	}
	var source, channels, sync, skills element.Node
	if d.Start == startFresh {
		skills = toggle(kit.T("Leave out the bundled skills"), kit.T("The profile starts without the skills that come with icebath."),
			form.Field(func(d *draft) *bool { return &d.NoSkills }))
	} else {
		source = choose(kit.T("Copy from"), "", form.Field(func(d *draft) *string { return &d.From }), from...)
		channels = toggle(kit.T("Copy the chat apps"), kit.T("A bot can belong to only one profile, so give the copy its own bots afterwards."),
			form.Field(func(d *draft) *bool { return &d.Channels }))
		sync = toggle(kit.T("Keep imports in sync"), kit.T("Imports from other agents are updated when their sources change."),
			form.Field(func(d *draft) *bool { return &d.Sync }))
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Each profile has its own settings, keys, sessions, skills and persona."),
		Actions: []kit.Action{
			{Label: kit.T("Create the profile"), Key: "ctrl+s", Global: true, Primary: true,
				Disabled: job.busy != "" || strings.TrimSpace(d.Name) == "", Do: create},
		},
	},
		job.status(),
		scroll(
			component.Input(component.InputProps{TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{Label: kit.T("Name"), AutoFocus: true}, Hint: kit.T("Use lowercase letters, digits, dashes and underscores."),
					Value: form.Field(func(d *draft) *string { return &d.Name }),
				},
				OnSubmit: func(string) { create() },
			}}),
			choose(kit.T("Start from"), "", form.Field(func(d *draft) *string { return &d.Start }),
				option{startFresh, kit.T("A fresh profile")},
				option{startSettings, kit.T("Another profile's settings")},
				option{startAll, kit.T("Everything in another profile except its sessions")}),
			source, channels, sync, skills,
			choose(kit.T("Keys and sign-ins"), "", form.Field(func(d *draft) *string { return &d.SignIns }),
				option{signInsShared, kit.T("Copy the keys, and share the default profile's sign-ins")},
				option{signInsCopy, kit.T("Copy the keys, and copy the sign-ins from this window's profile")},
				option{signInsNone, kit.T("None")}),
			withPick(kit.T("Model"), kit.T("If you leave it empty, the new profile uses the same model as its starting point."), kit.T("Choose"),
				form.Field(func(d *draft) *string { return &d.Model }), func() {
					env.PickOption(kit.OptionPick{Title: kit.T("Model"), Picks: "model", Key: "cron.model",
						Pick: func(_ context.Context, o *configv1.Option) error {
							// The key only makes the server include each model's provider, as a settings value that can be in quotes.
							provider := strings.Trim(o.GetSets()["cron.model_provider"], `"'`)
							form.Update(func(now draft) draft {
								now.Model = o.GetValue()
								now.Provider = kit.Or(provider, now.Provider)
								return now
							})
							return nil
						}})
				}),
			withPick(kit.T("Provider"), kit.T("The model's provider."), kit.T("Choose"),
				form.Field(func(d *draft) *string { return &d.Provider }), func() {
					env.PickOption(kit.OptionPick{Title: kit.T("Provider"), Picks: "provider", Pick: func(_ context.Context, o *configv1.Option) error {
						form.Field(func(d *draft) *string { return &d.Provider }).Set(o.GetValue())
						return nil
					}})
				}),
			area(kit.T("Description"), kit.T("Describe the profile's strengths. Agents that assign work to profiles read this."),
				form.Field(func(d *draft) *string { return &d.Description })),
			area(kit.T("Persona"), kit.T("Describe who the agent is in this profile. If you leave it empty, the profile uses the standard persona."),
				form.Field(func(d *draft) *string { return &d.Persona })),
		))
})

// report shows the result after a profile is created.
func report(env *kit.Env, r *profilev1.CreateResponse) {
	name := r.GetProfile().GetName()
	done := []string{kit.T("It is in %s.", r.GetPath())}
	switch {
	case r.GetLaunch() != "" && r.GetKeys():
		done = append(done, kit.T("The keys from %s were copied into it.", r.GetLaunch()))
	case r.GetSource() != "":
		done = append(done, kit.T("It is based on %s.", r.GetSource()))
	}
	if all := r.GetExtensions(); len(all) > 0 {
		done = append(done, kit.T("It has these extensions: %s.", kit.Language().List(all...)))
	}
	if r.GetImportSync() {
		done = append(done, kit.T("Its imports are kept in sync with their sources."))
	}
	done = append(append(done, r.GetSeeded()...), r.GetNotes()...)
	env.Dialog(kit.Dialog{Title: kit.T("%s is ready", name), Width: 84, Body: func(shut func()) element.Node {
		var warned []element.Node
		for _, w := range r.GetWarnings() {
			warned = append(warned, kit.Banner(style.Warning, w))
		}
		return component.Col(component.Props{Gap: 1}, stack(warned), lines(done...),
			kit.Buttons(
				kit.Action{Label: kit.T("Switch to it"), Primary: true, Run: func(ctx context.Context) error {
					shut()
					return switchTo(ctx, env, name)
				}},
				kit.Action{Label: kit.T("Close"), Do: shut}))
	}})
}
