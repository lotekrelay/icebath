package chatapps

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1/accessv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the chat app users view.
const (
	tabWaiting  = "waiting"
	tabApproved = "approved"
	tabBlocked  = "blocked"
	tabRules    = "rules"
)

// ask is the parsed argument for the chat app users view.
type ask struct {
	profile string // Profile to use instead of the window's profile
	tab     string // Tab to open first
	verb    string // Dialog to open right away with its fields filled in: approve, add or block
	app     string // Chat app
	user    string // User ID
	name    string // User name
	ref     string // Pairing request to select, or code to approve
}

// parsePairing reads the /pairing argument: an optional profile after an @, then either a verb and its operands or just a code.
func parsePairing(arg string) ask {
	words := split(arg)
	a := ask{tab: tabWaiting}
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		a.profile, words = words[0][1:], words[1:]
	}
	if len(words) == 0 {
		return a
	}
	verb, rest := strings.ToLower(words[0]), words[1:]
	at := func(i int) string {
		if i < len(rest) {
			return rest[i]
		}
		return ""
	}
	person := func() {
		a.app, a.user = strings.ToLower(at(0)), at(1)
		if len(rest) > 2 {
			a.name = strings.Join(rest[2:], " ")
		}
	}
	switch verb {
	case "list", "clear":
	case "approve":
		a.verb, a.ref = verb, strings.Join(rest, "")
	case "deny":
		a.ref = at(0)
	case "add", "block":
		a.verb = verb
		person()
		if verb == "add" {
			a.tab = tabApproved
		} else {
			a.tab = tabBlocked
		}
	case "revoke":
		a.tab = tabApproved
		person()
	case "unblock":
		a.tab = tabBlocked
		person()
	default:
		a.verb, a.ref = "approve", strings.Join(words, "")
	}
	return a
}

// people is the state shared by every tab in the chat app users view.
type people struct {
	env     *kit.Env
	profile string // Profile to use instead of the window's profile
	reload  func()
	listed  *accessv1.ListResponse
}

// client returns the client for chat app access.
func (p people) client() accessv1connect.AccessServiceClient {
	return accessv1connect.NewAccessServiceClient(p.env.Conn())
}

// app returns a chat app's title.
func (p people) app(name string) string {
	for _, a := range p.listed.GetApps() {
		if a.GetName() == name {
			return kit.Or(a.GetTitle(), name)
		}
	}
	return name
}

// settings opens one of the profile's settings or sections.
func (p people) settings(key string) {
	if p.profile != "" {
		key = "@" + p.profile + " " + key
	}
	p.env.Open(kit.SettingsView, key)
}

// told shows a success message and loads the users again.
func (p people) told(title, said string) {
	p.env.Notify(style.Success, title, said)
	p.reload()
}

// pairingView shows who may message the agent, who is waiting for approval, and who is blocked.
var pairingView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	at := state.UseMemo(c, func() ask { return parsePairing(arg) }, state.OnMount)
	listed := kit.UseQuery(c, func(ctx context.Context) (*accessv1.ListResponse, error) {
		return accessv1connect.NewAccessServiceClient(env.Conn()).List(ctx, &accessv1.ListRequest{Profile: at.profile})
	})
	// The server does not stream new requests, so the list is polled every few seconds.
	state.UseInterval(c, 10*time.Second, listed.Reload)
	p := people{env: env, profile: at.profile, reload: listed.Reload, listed: listed.Value}

	first := state.UseRef(c, true)
	opened := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		if !listed.Loaded || opened.Current {
			return nil
		}
		opened.Current = true
		switch at.verb {
		case "approve":
			p.approveCode(at.ref)
		case "add":
			p.add(at.app, at.user, at.name)
		case "block":
			p.block(at.app, at.user, at.name)
		}
		return nil
	}, state.On(listed.Loaded))

	about := kit.T("People can message the agent once you approve them. An unknown person gets a code to give you.")
	if at.profile != "" {
		about = kit.T("Chat app users in the profile %s.", at.profile)
	}
	return kit.Body(kit.BodyProps{About: about, Actions: []kit.Action{
		{Label: kit.T("Approve a code"), Key: "c", Primary: true, Do: func() { p.approveCode("") }},
		{Label: kit.T("Add a user"), Key: "n", Do: func() { p.add("", "", "") }},
		{Label: kit.T("Block a user"), Key: "x", Do: func() { p.block("", "", "") }},
		{Label: kit.T("Clear the codes"), Key: "z", Tone: style.Danger, Disabled: len(p.listed.GetPending()) == 0, Do: p.clear},
		{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
	}}, component.Col(component.Props{Key: "people", Style: kit.Fill}, kit.Load(listed, func(r *accessv1.ListResponse) element.Node {
		var problems element.Node
		if len(r.GetProblems()) > 0 {
			problems = kit.Banner(style.Warning, strings.Join(r.GetProblems(), "\n"))
		}
		return component.Col(component.Props{Style: kit.Fill},
			problems,
			component.Col(component.Props{Key: "tabs", Style: kit.Fill}, kit.Tabs(at.tab,
				kit.Tab{ID: tabWaiting, Label: kit.T("Waiting"), Badge: count(len(r.GetPending())), Content: waitingTab(waitingProps{p, at.ref, first})},
				kit.Tab{ID: tabApproved, Label: kit.T("Approved"), Badge: count(len(r.GetApproved())),
					Content: personsTab(personsProps{people: p, first: first, start: personKey(at.app, at.user)})},
				kit.Tab{ID: tabBlocked, Label: kit.T("Blocked"), Badge: count(len(r.GetBlocked())),
					Content: personsTab(personsProps{people: p, first: first, start: personKey(at.app, at.user), blocked: true})},
				kit.Tab{ID: tabRules, Label: kit.T("By chat app"), Content: rulesTab(p)},
			)),
		)
	})))
})

// waitingProps are the props of waitingTab.
type waitingProps struct {
	people
	ref   string                 // Request to select first, by its ID or the start of its ID
	first *state.RefObject[bool] // True until one of the view's tables takes the focus
}

// waitingTab lists the people who have messaged the agent and are waiting for approval.
var waitingTab = component.New(func(c *state.Ctx, props waitingProps) element.Node {
	pending := props.listed.GetPending()
	start := ""
	for _, asking := range pending {
		if props.ref != "" && strings.HasPrefix(asking.GetId(), strings.ToLower(props.ref)) {
			start = asking.GetId()
		}
	}
	selected := state.UseBinding(c, state.Default(start))
	focus := useFocus(c, props.first)
	lifetime := kit.Span(time.Duration(props.listed.GetLifetime()) * time.Second)
	return kit.Table(kit.TableProps[*accessv1.Pairing]{
		Label: kit.T("Waiting for approval"), Items: pending, Key: (*accessv1.Pairing).GetId, Selected: selected, Focus: focus,
		Empty: kit.T("Nobody is waiting for approval. A code from a chat app is valid for %s.", lifetime),
		Columns: []kit.Column[*accessv1.Pairing]{
			{Title: kit.T("Name"), Width: style.Fr(2), Text: func(a *accessv1.Pairing) string { return kit.Or(a.GetName(), a.GetUser()) }},
			{Title: kit.T("Chat app"), Width: 16, Text: func(a *accessv1.Pairing) string { return props.app(a.GetPlatform()) }},
			{Title: kit.T("User ID"), Width: style.Fr(2), Quiet: true, Text: (*accessv1.Pairing).GetUser},
			{Title: kit.T("Asked"), Width: 18, Text: func(a *accessv1.Pairing) string { return ago(a.GetAsked()) }},
			{Title: kit.T("Expires"), Width: 16, Text: func(a *accessv1.Pairing) string { return kit.Short(local(a.GetExpires())) }},
		},
		OnOpen: func(a *accessv1.Pairing) {
			props.env.Show(kit.Or(a.GetName(), a.GetUser()), kit.Facts(
				kit.Fact{Label: kit.T("Name"), Value: a.GetName()},
				kit.Fact{Label: kit.T("Chat app"), Value: props.app(a.GetPlatform())},
				kit.Fact{Label: kit.T("User ID"), Value: a.GetUser()},
				kit.Fact{Label: kit.T("Also known as"), Value: strings.Join(a.GetAliases(), ", ")},
				kit.Fact{Label: kit.T("Asked"), Value: when(a.GetAsked())},
				kit.Fact{Label: kit.T("Expires"), Value: when(a.GetExpires())},
				kit.Fact{Label: kit.T("Request"), Value: a.GetId()},
			))
		},
		Actions: func(a *accessv1.Pairing) []kit.Action {
			name, app := kit.Or(a.GetName(), a.GetUser()), props.app(a.GetPlatform())
			deny := func(block bool) func(ctx context.Context) error {
				return func(ctx context.Context) error {
					_, err := props.client().Deny(ctx, &accessv1.DenyRequest{
						Profile: props.profile, Platform: a.GetPlatform(), Id: a.GetId(), Block: block, RequestId: uuid.NewString(),
					})
					if err != nil {
						return err
					}
					said := kit.T("They can ask for another code later.")
					if block {
						said = kit.T("They are blocked, and the agent does not answer them.")
					}
					props.told(kit.T("%s is denied", name), said)
					return nil
				}
			}
			return []kit.Action{
				{Label: kit.T("Approve"), Key: "a", Tone: style.Success, Primary: true,
					Confirm: kit.T("Let %s message the agent on %s? They can then use everything the agent can do there.", name, app),
					Run: func(ctx context.Context) error {
						answer, err := props.client().Approve(ctx, &accessv1.ApproveRequest{
							Profile: props.profile, Platform: a.GetPlatform(), Id: a.GetId(), RequestId: uuid.NewString(),
						})
						if err == nil {
							props.approved(answer.GetPerson())
						}
						return err
					}},
				{Label: kit.T("Deny"), Key: "d", Tone: style.Danger, Run: deny(false),
					Confirm: kit.T("Deny %s? The code stops working. They can ask for another code later.", name)},
				{Label: kit.T("Deny and block"), Key: "b", Tone: style.Danger, Run: deny(true),
					Confirm: kit.T("Deny %s and block them on %s? They cannot ask again until you unblock them.", name, app)},
			}
		},
	})
})

// personKey returns the key that identifies a user in the lists.
func personKey(app, user string) string {
	if user == "" {
		return ""
	}
	return app + "/" + user
}

// personsProps are the props of personsTab.
type personsProps struct {
	people
	start   string                 // Key for the user to select first
	first   *state.RefObject[bool] // True until one of the view's tables takes the focus
	blocked bool                   // Lists the blocked users instead of the approved users
}

// personsTab lists the approved users or the blocked users.
var personsTab = component.New(func(c *state.Ctx, props personsProps) element.Node {
	selected := state.UseBinding(c, state.Default(props.start))
	focus := useFocus(c, props.first)
	// A user can be approved in more than one way, so a repeated user's key also includes the origin. The first entry keeps the plain
	// key.
	seen, keys := map[string]int{}, map[*accessv1.Person]string{}
	items := props.listed.GetApproved()
	label, empty := kit.T("Approved users"), kit.T("Nobody is approved. Approve a code that someone got in a chat app, or add a user by their ID there.")
	if props.blocked {
		items, label, empty = props.listed.GetBlocked(), kit.T("Blocked users"), kit.T("Nobody is blocked.")
	}
	for _, p := range items {
		key := personKey(p.GetPlatform(), p.GetUser())
		if seen[key]++; seen[key] > 1 {
			key += "/" + p.GetOrigin().String()
		}
		keys[p] = key
	}
	columns := []kit.Column[*accessv1.Person]{
		{Title: kit.T("Name"), Width: style.Fr(2), Text: func(p *accessv1.Person) string { return kit.Or(p.GetName(), p.GetUser()) }},
		{Title: kit.T("Chat app"), Width: 16, Text: props.where},
		{Title: kit.T("User ID"), Width: style.Fr(2), Quiet: true, Text: (*accessv1.Person).GetUser},
	}
	if !props.blocked {
		columns = append(columns, kit.Column[*accessv1.Person]{Title: kit.T("How"), Width: 24, Text: props.how})
	}
	columns = append(columns, kit.Column[*accessv1.Person]{Title: kit.T("Since"), Width: 16,
		Text: func(p *accessv1.Person) string { return kit.Short(local(p.GetAt())) }})
	return kit.Table(kit.TableProps[*accessv1.Person]{
		Label: label, Items: items, Key: func(p *accessv1.Person) string { return keys[p] }, Selected: selected,
		Filter: len(items) > 8, Focus: focus, Empty: empty, Columns: columns,
		OnOpen: func(p *accessv1.Person) {
			how := kit.Fact{Label: kit.T("How"), Value: props.how(p)}
			if props.blocked {
				how.Value = kit.T("Blocked")
			}
			props.env.Show(kit.Or(p.GetName(), p.GetUser()), kit.Facts(
				kit.Fact{Label: kit.T("Name"), Value: p.GetName()},
				kit.Fact{Label: kit.T("Chat app"), Value: props.where(p)},
				kit.Fact{Label: kit.T("User ID"), Value: p.GetUser()},
				kit.Fact{Label: kit.T("Also known as"), Value: strings.Join(p.GetAliases(), ", ")},
				how,
				kit.Fact{Label: kit.T("Since"), Value: when(p.GetAt())},
			))
		},
		Actions: func(p *accessv1.Person) []kit.Action {
			name, app := kit.Or(p.GetName(), p.GetUser()), props.where(p)
			// An entry in the list for all chat apps does not belong to a single app, so only the settings can change it.
			shared := p.GetPlatform() == ""
			return []kit.Action{
				{Label: kit.T("Revoke"), Key: "d", Tone: style.Danger, Hidden: props.blocked || shared,
					Confirm: kit.T("Revoke %s's access on %s? The agent stops answering them there.", name, app),
					Run:     func(ctx context.Context) error { return props.revoke(ctx, p) }},
				{Label: kit.T("Block"), Key: "b", Tone: style.Danger, Hidden: props.blocked || shared,
					Do: func() { props.block(p.GetPlatform(), p.GetUser(), p.GetName()) }},
				{Label: kit.T("Change the list in the settings"), Key: "e", Hidden: !shared,
					Do: func() { props.settings("gateway.access.allowed_users") }},
				{Label: kit.T("Unblock"), Key: "u", Hidden: !props.blocked,
					Confirm: kit.T("Unblock %s on %s? They are unknown there again and can ask for a code.", name, app),
					Run: func(ctx context.Context) error {
						_, err := props.client().Unblock(ctx, props.request(p.GetPlatform(), p.GetUser(), ""))
						if err == nil {
							props.told(kit.T("%s is unblocked", name), "")
						}
						return err
					}},
			}
		},
	})
})

// where returns the title for a user's chat app.
func (p people) where(person *accessv1.Person) string {
	if person.GetPlatform() == "" {
		return kit.T("All chat apps")
	}
	return p.app(person.GetPlatform())
}

// how describes how a user was approved.
func (p people) how(person *accessv1.Person) string {
	switch person.GetOrigin() {
	case accessv1.Origin_ORIGIN_APPROVED:
		return kit.T("Approved with a code")
	case accessv1.Origin_ORIGIN_LISTED:
		return kit.T("Listed in the settings")
	case accessv1.Origin_ORIGIN_SHARED:
		return kit.T("Listed for all apps")
	case accessv1.Origin_ORIGIN_ADDED:
		return kit.T("Added by you")
	case accessv1.Origin_ORIGIN_LINKED:
		return kit.T("Linked by %s", p.app(person.GetThrough()))
	}
	return kit.Enum(person.GetOrigin())
}

// request builds a request for a user.
func (p people) request(app, user, name string) *accessv1.PersonRequest {
	return &accessv1.PersonRequest{Profile: p.profile, Platform: app, User: user, Name: name, RequestId: uuid.NewString()}
}

// approved confirms that a user can message the agent.
func (p people) approved(person *accessv1.Person) {
	p.told(kit.T("%s is approved", kit.Or(person.GetName(), person.GetUser())),
		kit.T("They can message the agent on %s.", p.app(person.GetPlatform())))
}

// approveCode asks for a pairing code and approves the user who received it.
func (p people) approveCode(code string) {
	p.env.Prompt(kit.Prompt{
		Title: kit.T("Approve a code"), Label: kit.T("Code"), Value: code, Placeholder: "ABCD2345", Yes: kit.T("Approve"),
		Hint: kit.T("The code from the chat app. Whoever received it can message the agent there."),
		Submit: func(ctx context.Context, code string) error {
			answer, err := p.client().Approve(ctx, &accessv1.ApproveRequest{Profile: p.profile, Code: code, RequestId: uuid.NewString()})
			if err == nil {
				p.approved(answer.GetPerson())
			}
			return err
		},
	})
}

// askPerson asks for a chat app user and passes the request to send.
func (p people) askPerson(title, yes string, tone style.Tone, from *accessv1.PersonRequest, hint string,
	send func(ctx context.Context, request *accessv1.PersonRequest) error) {
	apps := make([]kit.Choice, 0, len(p.listed.GetApps()))
	for _, on := range []bool{true, false} {
		for _, a := range p.listed.GetApps() {
			if a.GetOn() == on {
				apps = append(apps, kit.Choice{Value: a.GetName(), Label: kit.Or(a.GetTitle(), a.GetName()), About: a.GetSummary()})
			}
		}
	}
	from.RequestId = ""
	p.env.Ask(title, kit.FormProps{
		Message: from, Yes: yes, Tone: tone, Choices: map[string][]kit.Choice{"platform": apps},
		Labels: map[string]string{"platform": kit.T("Chat app"), "user": kit.T("User ID"), "name": kit.T("Name")},
		Hints: map[string]string{
			"platform": hint,
			"user":     kit.T("The user's ID in the chat app."),
			"name":     kit.T("An optional name to show here."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error { return send(ctx, m.(*accessv1.PersonRequest)) },
	})
}

// add lets a user message the agent without a code.
func (p people) add(app, user, name string) {
	p.askPerson(kit.T("Add a user"), kit.T("Add"), style.Primary, p.request(app, user, name),
		kit.T("The user can message the agent there without a code."),
		func(ctx context.Context, request *accessv1.PersonRequest) error {
			answer, err := p.client().Add(ctx, request)
			if err == nil {
				p.approved(answer.GetPerson())
			}
			return err
		})
}

// block makes the agent ignore a user, even if they are on another list.
func (p people) block(app, user, name string) {
	p.askPerson(kit.T("Block a user"), kit.T("Block"), style.Danger, p.request(app, user, name),
		kit.T("The agent ignores the user there, even if they are on another list."),
		func(ctx context.Context, request *accessv1.PersonRequest) error {
			answer, err := p.client().Block(ctx, request)
			if err == nil {
				person := answer.GetPerson()
				p.told(kit.T("%s is blocked", kit.Or(person.GetName(), person.GetUser())), "")
			}
			return err
		})
}

// revoke removes a user's access and shows any access that remains.
func (p people) revoke(ctx context.Context, person *accessv1.Person) error {
	answer, err := p.client().Revoke(ctx, p.request(person.GetPlatform(), person.GetUser(), ""))
	if err != nil {
		return err
	}
	name := kit.Or(answer.GetPerson().GetName(), answer.GetPerson().GetUser())
	var said []string
	if len(answer.GetSettings()) > 0 {
		said = append(said, kit.T("Removed from the settings: %s.", strings.Join(answer.GetSettings(), ", ")))
	}
	for _, app := range answer.GetLinks() {
		said = append(said, kit.T("The %s link was removed.", p.app(app)))
	}
	title, tone := kit.T("%s no longer has access", name), style.Success
	if answer.GetStill() != "" {
		title, tone = kit.T("%s still has access", name), style.Warning
		said = append(said, answer.GetStill())
	}
	if len(answer.GetProblems()) > 0 {
		tone = style.Warning
		said = append(said, answer.GetProblems()...)
	}
	p.env.Notify(tone, title, strings.Join(said, " "))
	p.reload()
	return nil
}

// clear asks which chat app's pending codes to drop, and drops them.
func (p people) clear() {
	const all = "*"
	waiting := map[string]int{}
	for _, a := range p.listed.GetPending() {
		waiting[a.GetPlatform()]++
	}
	options := []kit.Choice{{Value: all, Label: kit.T("All chat apps"), Badge: count(len(p.listed.GetPending()))}}
	for _, a := range p.listed.GetApps() {
		if n := waiting[a.GetName()]; n > 0 {
			options = append(options, kit.Choice{Value: a.GetName(), Label: kit.Or(a.GetTitle(), a.GetName()), Badge: count(n)})
		}
	}
	p.env.Choose(kit.Choosing{Title: kit.T("Choose which codes to clear"), Options: options, Pick: func(_ context.Context, app string) error {
		where := kit.T("all chat apps")
		if app == all {
			app = ""
		} else {
			where = p.app(app)
		}
		p.env.Confirm(kit.Confirmation{
			Title: kit.T("Clear the codes"), Tone: style.Danger, Yes: kit.T("Clear"), No: kit.T("Cancel"),
			Body: kit.T("Drop all pending codes for %s? They stop working, and people get a new code when they write again.", where),
			Run: func(ctx context.Context) error {
				answer, err := p.client().Clear(ctx, &accessv1.ClearRequest{Profile: p.profile, Platform: app, RequestId: uuid.NewString()})
				if err == nil {
					p.told(kit.N(answer.GetCleared(), "%d code is cleared", "%d codes are cleared", answer.GetCleared()), "")
				}
				return err
			},
		})
		return nil
	}})
}

// rulesTab shows who can message the agent on each chat app.
var rulesTab = component.New(func(c *state.Ctx, p people) element.Node {
	return kit.Table(kit.TableProps[*accessv1.App]{
		Label: kit.T("Chat apps"), Items: p.listed.GetApps(), Key: (*accessv1.App).GetName, Filter: len(p.listed.GetApps()) > 8,
		Empty: kit.T("This profile has no chat apps."),
		Columns: []kit.Column[*accessv1.App]{
			{Title: kit.T("Chat app"), Width: 22, Text: func(a *accessv1.App) string { return kit.Or(a.GetTitle(), a.GetName()) }},
			{Title: kit.T("On"), Width: 6, Text: func(a *accessv1.App) string { return yes(a.GetOn()) },
				Tone: func(*accessv1.App) style.Tone { return style.Success }},
			{Title: kit.T("Who can message the agent"), Width: style.Fr(1), Text: (*accessv1.App).GetSummary},
		},
		Actions: func(a *accessv1.App) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Add a user"), Key: "a", Do: func() { p.add(a.GetName(), "", "") }},
				{Label: kit.T("App settings"), Key: "e", Do: func() { p.settings("gateway." + a.GetName()) }},
				{Label: kit.T("Settings for all apps"), Key: "s", Do: func() { p.settings("gateway.access") }},
			}
		},
	})
})
