package providers

import (
	"context"
	"maps"
	"slices"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// connecting describes a sign-in's target.
type connecting struct {
	title   string                         // Display name
	subject icebath.SignInSubject          // Identity on the server
	address *field                         // Input for the server's address, or nil if the target does not take an address
	done    func(signed *icebath.SignedIn) // Called after a successful sign-in
}

// connectProvider connects a new account to a provider.
func (d desk) connectProvider(p *providerv1.Provider) {
	d.connect(connecting{title: p.GetDisplayName(), subject: icebath.SignInSubject{Kind: icebath.SignInProvider, Name: p.GetName()}})
}

// connectAccount signs in to an account again, or replaces its key.
func (d desk) connectAccount(p *providerv1.Provider, a *providerv1.Account) {
	d.connect(connecting{title: a.GetTitle(), subject: icebath.SignInSubject{Kind: icebath.SignInProvider, Name: p.GetName(), Account: a.GetName()}})
}

// connect asks the server for a target's sign-in methods, lets the user pick a method, and guides them through it.
func (d desk) connect(to connecting) {
	d.here(func() {
		d.env.Go(kit.T("Connect %s", to.title), func(ctx context.Context) error {
			answer, err := d.signing().List(ctx, &signinv1.ListRequest{Subject: &signinv1.Subject{
				Kind: to.subject.Kind, Name: to.subject.Name, Account: to.subject.Account,
			}})
			if err != nil {
				return err
			}
			var s *signinv1.SignIn
			if len(answer.GetSignIns()) > 0 {
				s = answer.GetSignIns()[0]
			}
			d.choose(to, s)
			return nil
		})
	})
}

// choose lets the user pick a sign-in method if there are several.
func (d desk) choose(to connecting, s *signinv1.SignIn) {
	methods := s.GetMethods()
	switch {
	case s.GetUnready() != "":
		d.env.Show(to.title, kit.Banner(style.Warning, s.GetUnready()))
		return
	case len(methods) == 0:
		d.env.Notify(style.Warning, to.title, kit.T("No sign-in method is available."))
		return
	case len(methods) == 1:
		d.begin(to, methods[0])
		return
	}
	options := make([]kit.Choice, len(methods))
	for i, m := range methods {
		options[i] = kit.Choice{Value: m.GetName(), Label: m.GetTitle(), About: m.GetAbout(), Badge: methodBadge(m)}
	}
	d.env.Choose(kit.Choosing{Title: kit.T("How to connect %s", to.title), Options: options, Pick: func(_ context.Context, name string) error {
		at := slices.IndexFunc(methods, func(m *signinv1.Method) bool { return m.GetName() == name })
		d.begin(to, methods[at])
		return nil
	}})
}

// methodBadge returns a badge for a sign-in method that runs outside icebath or on the server's computer.
func methodBadge(m *signinv1.Method) string {
	switch {
	case m.GetOutside():
		return kit.T("Outside icebath")
	case m.GetReadsComputer():
		return kit.T("On the server's computer")
	}
	return ""
}

// begin starts a sign-in with the picked method. If the method needs values first, it asks for them.
func (d desk) begin(to connecting, m *signinv1.Method) {
	if m.GetOutside() {
		// The server cannot run this method. It only explains how to sign in outside icebath.
		d.env.Show(m.GetTitle(), component.Markdown(component.MarkdownProps{Content: kit.Or(m.GetElsewhere(), m.GetAbout())}))
		return
	}
	d.env.Go(kit.T("Connect %s", to.title), func(ctx context.Context) error {
		notes := methodNotes(m, icebath.SameComputer(d.env.Client.Reach().Server))
		var fields []field
		if to.address != nil {
			fields = append(fields, *to.address)
		}
		if m.GetNeedsName() && to.subject.Account == "" {
			fields = append(fields, field{ID: "title", Label: kit.T("Account name"),
				Hint: kit.T("This kind of account already exists. If you leave it empty, the new account is named after its user.")})
		}
		if m.GetThrough() != nil {
			into, err := d.keepers(ctx, m.GetThrough())
			if err != nil {
				return err
			}
			if len(into) > 0 {
				fields = append(fields, field{ID: "into", Label: kit.T("Save the account to"), Value: into[0].Value, Choices: into})
			}
		}
		if m.GetBrowser() != "" {
			fields = append(fields, field{ID: "browser", Label: kit.T("How to sign in"), Choices: []kit.Choice{
				{Value: "", Label: kit.T("With a code")}, {Value: "true", Label: kit.T("In the browser"), About: m.GetBrowser()},
			}})
		}
		start := func(values map[string]string) {
			settings := map[string]string{}
			for _, name := range []string{"base_url", "browser"} {
				if value := strings.TrimSpace(values[name]); value != "" {
					settings[name] = value
				}
			}
			d.env.SignIn(kit.SignIn{
				Title: to.title, Subject: to.subject, Method: m.GetName(), Account: strings.TrimSpace(values["title"]), Into: values["into"],
				Settings: settings, Done: func(signed *icebath.SignedIn) {
					d.touch()
					if to.done != nil {
						to.done(signed)
					}
				},
			})
		}
		if len(fields) == 0 && len(notes) == 0 {
			start(nil)
			return nil
		}
		d.ask(sheet{Title: kit.T("%s: %s", to.title, m.GetTitle()), About: m.GetAbout(), Notes: notes, Fields: fields, Yes: kit.T("Continue"),
			Submit: func(_ context.Context, values map[string]string) error {
				start(values)
				return nil
			}})
		return nil
	})
}

// methodNotes returns the notes to show before a sign-in starts. The here argument reports whether the server runs on this computer.
func methodNotes(m *signinv1.Method, here bool) []string {
	var notes []string
	if m.GetReadsComputer() && !here {
		notes = append(notes, kit.T("This uses the server's computer, not yours."))
	}
	if m.GetExclusive() && m.GetNeedsName() {
		notes = append(notes, kit.T("Signing in again as the same user ends that user's earlier sign-in."))
	}
	for _, name := range slices.Sorted(maps.Keys(m.GetShared())) {
		notes = append(notes, name+": "+m.GetShared()[name])
	}
	return notes
}

// keepers returns the configured providers that can store an account from through, the kind of provider that owns a sign-in method.
func (d desk) keepers(ctx context.Context, through *signinv1.Subject) ([]kit.Choice, error) {
	listed, err := d.api().List(ctx, &providerv1.ListRequest{})
	if err != nil {
		return nil, err
	}
	var out []kit.Choice
	for _, p := range listed.GetProviders() {
		if strings.EqualFold(p.GetSpec(), through.GetName()) || strings.EqualFold(p.GetName(), through.GetName()) {
			out = append(out, kit.Choice{Value: p.GetName(), Label: p.GetDisplayName(), About: p.GetState()})
		}
	}
	return out, nil
}

// methodList shows sign-in methods with their descriptions.
func methodList(methods []*signinv1.Method) element.Node {
	rows := make([]element.Node, len(methods))
	for i, m := range methods {
		about := m.GetAbout()
		if m.GetOutside() {
			about = kit.Or(m.GetElsewhere(), about)
		}
		rows[i] = component.Col(component.Props{Key: m.GetName()},
			component.Row(component.Props{Gap: 1}, component.Text(m.GetTitle()), kit.Badge(methodBadge(m), style.Neutral)),
			component.Box(component.Props{Padding: style.Edges{Left: 2}}, kit.Quiet(about)),
		)
	}
	return component.Col(component.Props{}, rows...)
}
