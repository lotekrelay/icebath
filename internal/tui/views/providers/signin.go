package providers

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tab IDs for the sign-ins view.
const (
	tabSubjects = "subjects"
	tabKinds    = "kinds"
)

// subjectOf reads the view's argument: a subject's kind, its name, or both.
func subjectOf(arg string) (kind, name string) {
	words := strings.Fields(arg)
	if len(words) == 0 || slices.Contains([]string{"login", "logins", "cancel"}, strings.ToLower(words[0])) {
		return "", ""
	}
	if kindWords(words[0]) != "" {
		return words[0], strings.Join(words[1:], " ")
	}
	return "", strings.Join(words, " ")
}

// kindWords returns the display name for a kind of subject. It is empty if this program does not recognize the kind.
func kindWords(kind string) string {
	switch kind {
	case icebath.SignInProvider:
		return kit.T("Provider")
	case icebath.SignInProviderKind:
		return kit.T("Kind of provider")
	case icebath.SignInMCP:
		return kit.T("MCP server")
	case icebath.SignInExtension:
		return kit.T("Extension")
	case icebath.SignInTool:
		return kit.T("Tool")
	case icebath.SignInProgram:
		return kit.T("Program")
	}
	return ""
}

// useSignIns lists the profile's sign-ins. The first answer arrives right away. A second, slower call can start programs that manage
// their own sign-in, and its answer replaces the first when it arrives. The result also reports whether that call is still running.
func useSignIns(c *state.Ctx, d desk, subject *signinv1.Subject) (kit.Query[*signinv1.ListResponse], bool) {
	list := func(look bool) func(ctx context.Context) (*signinv1.ListResponse, error) {
		return func(ctx context.Context) (*signinv1.ListResponse, error) {
			return d.signing().List(ctx, &signinv1.ListRequest{Profile: d.profile, Subject: subject, Look: look})
		}
	}
	quick := read(c, d, list(false), subject.GetKind(), subject.GetName(), subject.GetAccount())
	looked := read(c, d, list(true), subject.GetKind(), subject.GetName(), subject.GetAccount())
	if looked.Loaded && !looked.Pending {
		return looked, false
	}
	return quick, looked.Pending
}

// signIns is the view for everything the server signs in to.
var signIns = component.New(func(c *state.Ctx, props rootProps) element.Node {
	d := useDesk(c, props.profile)
	kind, name := subjectOf(props.arg)
	listed, looking := useSignIns(c, d, nil)
	var note element.Node
	if looking {
		note = component.Spinner(component.SpinnerProps{Label: kit.T("Checking programs that manage their own sign-in")})
	}
	return kit.Body(kit.BodyProps{
		About: d.about(kit.T("Everything the server signs in to. The server stores every key and sign-in, and never shows them.")),
		Actions: []kit.Action{
			{Label: kit.T("Sign out by kind"), Key: "a", Tone: style.Danger, Do: func() { d.signOutKind(listed.Value.GetSignIns()) }},
			{Label: kit.T("Providers"), Key: "p", Do: func() { d.env.Open(viewProviders, d.within("")) }},
			{Label: kit.T("Reload"), Key: "r", Do: d.touch},
		},
	}, note, kit.Load(listed, func(r *signinv1.ListResponse) element.Node {
		return subjects(subjectsProps{desk: d, listed: r.GetSignIns(), kind: kind, name: name})
	}))
})

type subjectsProps struct {
	desk
	listed     []*signinv1.SignIn
	kind, name string // Subject from the view's argument
}

// subjects shows the configured subjects, and in a second tab the kinds of provider that a sign-in would add.
var subjects = component.New(func(c *state.Ctx, props subjectsProps) element.Node {
	d := props.desk
	var ready, addable []*signinv1.SignIn
	for _, s := range props.listed {
		if s.GetSubject().GetKind() == icebath.SignInProviderKind {
			addable = append(addable, s)
		} else {
			ready = append(ready, s)
		}
	}
	// The argument opens its subject's page only once.
	state.UseEffect(c, func() state.Cleanup {
		if props.name != "" {
			for _, s := range props.listed {
				if at := s.GetSubject(); (props.kind == "" || at.GetKind() == props.kind) &&
					(strings.EqualFold(at.GetName(), props.name) || strings.EqualFold(s.GetTitle(), props.name)) {
					d.openSubject(s)
					break
				}
			}
		}
		return nil
	}, state.OnMount)
	start := tabSubjects
	if props.kind == icebath.SignInProviderKind {
		start = tabKinds
	}
	only := ""
	if props.name == "" && props.kind != icebath.SignInProviderKind {
		only = props.kind
	}
	return kit.Tabs(start,
		kit.Tab{ID: tabSubjects, Label: kit.T("Set up"), Badge: count(len(ready)), Content: subjectTable(subjectTableProps{desk: d, listed: ready, kind: only})},
		kit.Tab{ID: tabKinds, Label: kit.T("Providers to add"), Badge: count(len(addable)),
			Content: subjectTable(subjectTableProps{desk: d, listed: addable, adds: true})},
	)
})

type subjectTableProps struct {
	desk
	listed []*signinv1.SignIn
	kind   string // Initial kind filter
	adds   bool   // The rows are kinds of provider, which do not have a state
}

// subjectTable is the table of sign-in subjects.
var subjectTable = component.New(func(c *state.Ctx, props subjectTableProps) element.Node {
	d := props.desk
	kind, narrow := state.UseState(c, props.kind)
	shown := props.listed
	if kind != "" {
		shown = slices.DeleteFunc(slices.Clone(shown), func(s *signinv1.SignIn) bool { return s.GetSubject().GetKind() != kind })
	}
	var above element.Node
	if kind != "" {
		above = component.Row(component.Props{Gap: 1, FlexShrink: style.Off, AlignItems: style.Center},
			kit.Quiet(kit.T("Only this kind: %s.", kit.Or(kindWords(kind), kind))), kit.Buttons(kit.Action{Label: kit.T("Show all"), Do: func() { narrow("") }}))
	}
	return stack(above, component.Responsive(component.Props{Key: "sign-ins", Style: kit.Fill}, func(size style.Size) element.Node {
		return kit.Table(kit.TableProps[*signinv1.SignIn]{
			Label: kit.T("Sign-ins"), Items: shown, Key: subjectKey, Filter: len(shown) > 8, Columns: subjectColumns(props.adds, size.W >= 95),
			OnOpen: d.openSubject, Empty: kit.T("There are no sign-ins to show."),
			Actions: func(s *signinv1.SignIn) []kit.Action { return d.signInActions(s, false) },
		})
	}))
})

// subjectColumns returns the table's columns. Kinds of provider show their sign-in methods, and other subjects show their state.
func subjectColumns(adds, wide bool) []kit.Column[*signinv1.SignIn] {
	columns := []kit.Column[*signinv1.SignIn]{{Title: kit.T("Name"), Width: style.Fr(3), Text: (*signinv1.SignIn).GetTitle}}
	if adds {
		columns = append(columns,
			kit.Column[*signinv1.SignIn]{Title: kit.T("Sign-in methods"), Width: style.Fr(3), Text: methodTitles},
			kit.Column[*signinv1.SignIn]{Title: kit.T("Description"), Width: style.Fr(4), Quiet: true, Text: (*signinv1.SignIn).GetAbout})
	} else {
		columns = append(columns,
			kit.Column[*signinv1.SignIn]{Title: kit.T("Kind"), Width: 16, Text: subjectKind},
			kit.Column[*signinv1.SignIn]{Title: kit.T("State"), Width: 20, Text: func(s *signinv1.SignIn) string { words, _ := signInState(s); return words },
				Tone: func(s *signinv1.SignIn) style.Tone { _, tone := signInState(s); return tone }},
			kit.Column[*signinv1.SignIn]{Title: kit.T("Signed in as"), Width: style.Fr(3), Text: func(s *signinv1.SignIn) string { return kit.Or(s.GetIdentity(), "-") }})
		if wide {
			columns = append(columns, kit.Column[*signinv1.SignIn]{Title: kit.T("Expires"), Width: 16, Quiet: true, Text: func(s *signinv1.SignIn) string {
				if s.GetExpires() == nil {
					return "-"
				}
				return kit.Short(s.GetExpires().AsTime())
			}})
		}
	}
	return columns
}

// subjectKey returns a subject's unique key.
func subjectKey(s *signinv1.SignIn) string {
	at := s.GetSubject()
	return at.GetKind() + "\x00" + at.GetName() + "\x00" + at.GetAccount()
}

// subjectKind returns the display name for a sign-in's kind of subject.
func subjectKind(s *signinv1.SignIn) string {
	kind := s.GetSubject().GetKind()
	return kit.Or(kindWords(kind), kit.Humanize(kind))
}

// methodTitles returns a sign-in's method titles, separated by commas.
func methodTitles(s *signinv1.SignIn) string {
	titles := make([]string, len(s.GetMethods()))
	for i, m := range s.GetMethods() {
		titles[i] = m.GetTitle()
	}
	return kit.Or(strings.Join(titles, ", "), "-")
}

// signInState returns a sign-in's state in words, and its tone.
func signInState(s *signinv1.SignIn) (string, style.Tone) {
	switch {
	case s.GetFlow() != "":
		return kit.T("Signing in"), style.Primary
	case s.GetUnready() != "":
		return kit.T("Needs setup"), style.Warning
	}
	switch s.GetState() {
	case signinv1.State_STATE_SIGNED_IN:
		return kit.T("Signed in"), style.Success
	case signinv1.State_STATE_SIGNED_OUT:
		return kit.T("Signed out"), style.Neutral
	case signinv1.State_STATE_REVOKED:
		return kit.T("No longer accepted"), style.Danger
	case signinv1.State_STATE_CHANGED:
		return kit.T("Changed"), style.Warning
	case signinv1.State_STATE_UNNEEDED:
		return kit.T("Not needed"), style.Neutral
	}
	return kit.T("Unknown"), style.Neutral
}

// signInActions returns a sign-in's actions.
func (d desk) signInActions(s *signinv1.SignIn, all bool) []kit.Action {
	at, title := s.GetSubject(), s.GetTitle()
	kind := at.GetKind() == icebath.SignInProviderKind
	label := kit.T("Sign in")
	switch {
	case kind:
		label = kit.T("Sign in and add")
	case s.GetState() == signinv1.State_STATE_SIGNED_IN && at.GetKind() == icebath.SignInProvider:
		label = kit.T("Connect another account")
	case s.GetSignsOut():
		label = kit.T("Sign in again")
	}
	return []kit.Action{
		{Label: label, Key: "s", Primary: true, Disabled: s.GetUnready() == "" && len(s.GetMethods()) == 0, Do: func() { d.signIn(s) }},
		{Label: kit.T("Cancel the sign-in"), Key: "x", Tone: style.Warning, Hidden: s.GetFlow() == "", Run: func(ctx context.Context) error {
			_, err := d.signing().Cancel(ctx, &signinv1.CancelRequest{Id: s.GetFlow(), Profile: d.profile})
			if err == nil {
				d.done(title, kit.T("The sign-in is cancelled."))
			}
			return err
		}},
		{Label: kit.T("Renew"), Key: "n", Hidden: !s.GetRenews(), Run: func(ctx context.Context) error {
			answer, err := d.signing().Renew(ctx, &signinv1.RenewRequest{Subject: at, Profile: d.profile, RequestId: uuid.NewString()})
			if err == nil {
				d.done(title, answer.GetSaid())
			}
			return err
		}},
		{Label: kit.T("Open the provider"), Key: "o", Hidden: !all || at.GetKind() != icebath.SignInProvider,
			Do: func() { d.env.Open(viewProviders, d.within(at.GetName())) }},
		{Label: kit.T("Sign out"), Key: "d", Tone: style.Danger, Hidden: !s.GetSignsOut(), Do: func() { d.signOut(s) }},
	}
}

// signIn guides the user through a sign-in. If a kind of provider needs an address, it asks for the address first.
func (d desk) signIn(s *signinv1.SignIn) {
	at := s.GetSubject()
	to := connecting{title: s.GetTitle(), subject: icebath.SignInSubject{Kind: at.GetKind(), Name: at.GetName(), Account: at.GetAccount()}}
	if at.GetKind() != icebath.SignInProviderKind {
		d.connect(to)
		return
	}
	d.env.Go(kit.T("Connect %s", s.GetTitle()), func(ctx context.Context) error {
		spec, err := d.kind(ctx, at.GetName())
		if err != nil {
			return err
		}
		if spec != nil {
			to.address = addressField(spec)
		}
		d.connect(to)
		return nil
	})
}

// signOut asks which accounts to sign out, and signs them out.
func (d desk) signOut(s *signinv1.SignIn) {
	at := s.GetSubject()
	var fields []field
	if at.GetKind() == icebath.SignInProvider && at.GetAccount() == "" {
		fields = []field{{ID: "all", Label: kit.T("Accounts to sign out"), Choices: []kit.Choice{
			{Value: "", Label: kit.T("The account in use")}, {Value: "all", Label: kit.T("All accounts")},
		}}}
	}
	d.ask(sheet{
		Title: kit.T("Sign out of %s", s.GetTitle()), Yes: kit.T("Sign out"), Tone: style.Danger, Fields: fields,
		About: kit.T("The saved sign-in is deleted from the server. Anything that needs it stops working until you sign in again."),
		Submit: func(ctx context.Context, values map[string]string) error {
			answer, err := d.signing().SignOut(ctx, &signinv1.SignOutRequest{
				Subject: at, All: values["all"] != "", Profile: d.profile, RequestId: uuid.NewString(),
			})
			if err == nil {
				d.done(s.GetTitle(), answer.GetSaid())
			}
			return err
		},
	})
}

// signOutKind asks for a kind of subject and signs out of all sign-ins with that kind.
func (d desk) signOutKind(listed []*signinv1.SignIn) {
	var options []kit.Choice
	for _, s := range listed {
		kind := s.GetSubject().GetKind()
		if !s.GetSignsOut() {
			continue
		}
		if at := slices.IndexFunc(options, func(o kit.Choice) bool { return o.Value == kind }); at >= 0 {
			options[at].About += ", " + s.GetTitle()
			continue
		}
		options = append(options, kit.Choice{Value: kind, Label: subjectKind(s), About: s.GetTitle()})
	}
	if len(options) == 0 {
		d.env.Notify(style.Neutral, kit.T("Sign out"), kit.T("You are not signed in to anything."))
		return
	}
	d.env.Choose(kit.Choosing{Title: kit.T("Choose the sign-ins to end"), Options: options, Pick: func(_ context.Context, kind string) error {
		at := slices.IndexFunc(options, func(o kit.Choice) bool { return o.Value == kind })
		d.env.Confirm(kit.Confirmation{
			Title: kit.T("Sign out by kind"), Tone: style.Danger,
			Body: kit.T("Sign out of %s? The saved sign-ins are deleted from the server.", options[at].About),
			Run: func(ctx context.Context) error {
				answer, err := d.signing().SignOut(ctx, &signinv1.SignOutRequest{
					Subject: &signinv1.Subject{Kind: kind}, All: true, Profile: d.profile, RequestId: uuid.NewString(),
				})
				if err == nil {
					d.done(kit.T("Signed out"), answer.GetSaid())
				}
				return err
			},
		})
		return nil
	}})
}

// openSubject opens a sign-in's page.
func (d desk) openSubject(s *signinv1.SignIn) {
	at := s.GetSubject()
	d.env.Push(s.GetTitle(), subjectPage(subjectProps{desk: d, kind: at.GetKind(), name: at.GetName(), account: at.GetAccount()}))
}

type subjectProps struct {
	desk
	kind, name, account string
}

// subjectPage is a sign-in's page. It shows the state, the permissions and the available sign-in methods.
var subjectPage = component.New(func(c *state.Ctx, props subjectProps) element.Node {
	d := props.desk
	listed, looking := useSignIns(c, d, &signinv1.Subject{Kind: props.kind, Name: props.name, Account: props.account})
	var note element.Node
	if looking {
		note = component.Spinner(component.SpinnerProps{Label: kit.T("Checking the sign-in")})
	}
	return kit.Load(listed, func(r *signinv1.ListResponse) element.Node {
		if len(r.GetSignIns()) == 0 {
			return kit.Empty(kit.T("This sign-in no longer exists."))
		}
		s := r.GetSignIns()[0]
		var unready, detail element.Node
		if s.GetUnready() != "" {
			unready = kit.Banner(style.Warning, s.GetUnready())
		}
		if s.GetDetail() != "" {
			detail = component.Text(s.GetDetail())
		}
		return kit.Body(kit.BodyProps{About: s.GetAbout(), Actions: d.signInActions(s, true), Group: kit.T("This sign-in")},
			note, scroll(unready, detail, kit.Facts(signInFacts(s)...), kit.Section(kit.T("Sign-in methods"), methodList(s.GetMethods()))))
	})
})

// signInFacts returns the details on a sign-in's page.
func signInFacts(s *signinv1.SignIn) []kit.Fact {
	words, tone := signInState(s)
	renews := ""
	if s.GetRenews() {
		renews = kit.T("Yes, automatically before it expires")
		if s.GetExpires() == nil {
			renews = kit.T("Yes")
		}
	}
	facts := []kit.Fact{
		{Label: kit.T("State"), Value: words, Tone: tone},
		{Label: kit.T("Kind"), Value: subjectKind(s)},
		{Label: kit.T("Signed in as"), Value: s.GetIdentity()},
		{Label: kit.T("Expires"), Value: when(s.GetExpires())},
		{Label: kit.T("Can be renewed"), Value: renews},
		{Label: kit.T("Permissions"), Value: strings.Join(s.GetScopes(), "\n")},
		{Label: kit.T("Missing permissions"), Value: strings.Join(s.GetMissingScopes(), "\n"), Tone: style.Warning},
		{Label: kit.T("Sign-in page"), Value: s.GetPageHost()},
		{Label: kit.T("Code recipient"), Value: s.GetTokenHost()},
		{Label: kit.T("Sign-in recipients"), Value: strings.Join(s.GetHosts(), ", ")},
	}
	for _, detail := range s.GetDetails() {
		facts = append(facts, kit.Fact{Label: detail.GetName(), Value: detail.GetValue()})
	}
	return facts
}
