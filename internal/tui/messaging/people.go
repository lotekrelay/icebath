package messaging

import (
	"cmp"
	"context"
	"strings"
	"time"

	accessv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/gateway/access/v1/accessv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// useAccess is a hook that reads who may write to the agent. The server says when somebody asks, and requests run out by themselves, so it
// is read again now and then.
func useAccess(c *state.Ctx) link.Data[*accessv1.ListResponse] {
	list := link.Load(c, func(ctx context.Context, conn link.Conn) (*accessv1.ListResponse, error) {
		return accessv1connect.NewAccessServiceClient(conn).List(ctx, &accessv1.ListRequest{})
	}).On(c, "pairing", "platforms")
	state.UseInterval(c, 30*time.Second, list.Reload)
	return list
}

// asking counts the people who wait for a decision.
func asking(c *state.Ctx) shell.Count {
	now, _ := useAccess(c).Value()
	return shell.Count{N: len(now.GetPending()), Urgent: len(now.GetPending()) > 0}
}

func appOf(now *accessv1.ListResponse, name string) *accessv1.App {
	for _, app := range now.GetApps() {
		if app.GetName() == name {
			return app
		}
	}
	return nil
}

func titleOf(now *accessv1.ListResponse, name string) string {
	if name == "" {
		return "every chat app"
	}
	return cmp.Or(appOf(now, name).GetTitle(), name)
}

func called(name, user string) string { return flat(cmp.Or(name, user)) }

// people is the page of who may write to the agent in chat apps.
var people = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "asking")
	shell.UseVisit(c, v, func(v shell.Visit) {
		switch {
		case settingsform.Asked(v):
			show(settingsform.ID)
		case v.Target == "connector":
			show("shared")
		default:
			show("asking")
		}
	})
	return ui.Parts("People", state.Bind(at, show), ui.Part{ID: "asking", Label: "Asking", Content: askingList()}, ui.Part{ID: "allowed", Label: "Allowed", Content: allowedList()},
		ui.Part{ID: "blocked", Label: "Blocked", Content: blockedList()}, ui.Part{ID: "shared", Label: "Shared bots", Content: connector()}, settingsform.Part("people", v))
})

// person is somebody in a chat app, as the server names them.
type person struct{ platform, id, user, name string }

func (p person) called() string { return called(p.name, p.user) }

// grant says what somebody who is let in may do.
func grant(now *accessv1.ListResponse, platform string) string {
	return "They can message the agent in " + titleOf(now, platform) + ", and it answers them, until you remove them. For everybody else the rule of the app counts. " + appOf(now, platform).GetSummary()
}

func pendingRow(now *accessv1.ListResponse) func(*accessv1.Pairing) ui.Row {
	return func(p *accessv1.Pairing) ui.Row {
		return ui.Row{State: ui.Attention, Name: called(p.GetName(), p.GetUser()), About: titleOf(now, p.GetPlatform()), Status: "waits for you"}
	}
}

// askingList shows who asks to write to the agent, and lets them in or refuses them.
var askingList = component.View(func(c *state.Ctx) element.Node {
	words, list := link.Words(c), useAccess(c)
	now, _ := list.Value()
	adding, add := state.UseState(c, false)
	typing, typeCode := state.UseState(c, false)
	reload := func(person, link.Outcome) { list.Reload() }

	approve := link.Do(c, link.Act[person]{Name: "Let the person in", Done: reload, Ask: func(p person) *link.Question {
		return &link.Question{Title: "Let " + p.called() + " in?", Text: grant(now, p.platform) + "\nThe name is what the chat app gives. Their ID there is " + clean(p.user) + ".", Yes: "Let them in", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, p person) (link.Outcome, error) {
		_, err := accessv1connect.NewAccessServiceClient(conn).Approve(ctx, &accessv1.ApproveRequest{Platform: p.platform, Id: p.id})
		return link.Did(p.called() + " may message the agent in " + titleOf(now, p.platform) + "."), err
	}})
	deny := link.Do(c, link.Act[person]{Name: "Refuse the person", Done: reload, Ask: func(p person) *link.Question {
		return &link.Question{Title: "Refuse " + p.called() + "?", Text: "Their code stops working. They may ask again later.", Yes: "Refuse", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, p person) (link.Outcome, error) {
		_, err := accessv1connect.NewAccessServiceClient(conn).Deny(ctx, &accessv1.DenyRequest{Platform: p.platform, Id: p.id})
		return link.Did("The request of " + p.called() + " is refused."), err
	}})
	block := link.Do(c, link.Act[person]{Name: "Refuse and block the person", Done: reload, Ask: func(p person) *link.Question {
		return &link.Question{Title: "Block " + p.called() + "?", Text: "The agent ignores them in " + titleOf(now, p.platform) + " from then on, even where another rule lets them in.", Yes: "Block", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, p person) (link.Outcome, error) {
		_, err := accessv1connect.NewAccessServiceClient(conn).Deny(ctx, &accessv1.DenyRequest{Platform: p.platform, Id: p.id, Block: true})
		return link.Did(p.called() + " is blocked in " + titleOf(now, p.platform) + "."), err
	}})
	clear := link.Do(c, link.Act[string]{Name: "Refuse everybody", Done: func(string, link.Outcome) { list.Reload() }, Ask: func(string) *link.Question {
		return &link.Question{Title: "Refuse everybody who asks?", Text: "Every code that waits stops working. They may ask again later.", Yes: "Refuse all", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, app string) (link.Outcome, error) {
		done, err := accessv1connect.NewAccessServiceClient(conn).Clear(ctx, &accessv1.ClearRequest{Platform: app})
		return link.Did(plural(int(done.GetCleared()), "request is gone.", "requests are gone.")), err
	}})
	code := ui.Can("Somebody gave me their code", "c", func() { typeCode(true) })
	page := []ui.Command{code, ui.Can("Add somebody by ID", "a", func() { add(true) })}
	if len(now.GetPending()) > 1 {
		page = append(page, ui.Do("Refuse everybody", "shift+x", clear, ""))
	}
	var dialog element.Node
	switch {
	case adding:
		dialog = box("Add somebody", func() { add(false) }, addPerson(addProps{list: now, reload: list.Reload, shut: func() { add(false) }}))
	case typing:
		dialog = box("Let somebody in by their code", func() { typeCode(false) }, codeForm(codeProps{now, list.Reload, func() { typeCode(false) }}))
	}
	return element.Fragment(component.Col(ui.Filling(component.Props{Gap: 1}), ui.Buttons(false, page...), ui.Show(list, func(now *accessv1.ListResponse) element.Node {
		return component.Col(ui.Filling(component.Props{Gap: 1}), problems(now), ui.Browse(ui.Browser[*accessv1.Pairing]{Label: "People who ask", Items: now.GetPending(), Page: page, Row: pendingRow(now),
			Key: func(p *accessv1.Pairing) string { return p.GetPlatform() + "/" + p.GetId() },
			Commands: func(p *accessv1.Pairing) []ui.Command {
				who := person{p.GetPlatform(), p.GetId(), p.GetUser(), p.GetName()}
				return []ui.Command{ui.Do("Let them in", "y", approve, who), ui.Do("Refuse", "n", deny, who), ui.Do("Refuse and block", "b", block, who)}
			},
			Detail: func(p *accessv1.Pairing) element.Node {
				var left element.Node
				if p.GetExpires() != nil {
					left = until(untilProps{p.GetExpires().AsTime(), "The request runs out in", "The request ran out."})
				}
				return column(left, component.Text(called(p.GetName(), p.GetUser())+" messaged the agent in "+titleOf(now, p.GetPlatform())+" and got a pairing code.", ui.Prose),
					facts(ui.Fact{Label: "ID there", Value: clean(p.GetUser())}, ui.Fact{Label: "Also called", Value: flat(words.List(p.GetAliases()...))}, ui.Fact{Label: "Asked", Value: ago(words, p.GetAsked())}),
					section("If you let them in", component.Text(grant(now, p.GetPlatform()), ui.Prose)))
			},
			Empty: nothing("Nobody asks", "Somebody the agent does not know who messages it gets a code, and shows here."+rulesOf(now), code)}))
	})), dialog)
})

// rulesOf says what happens to a stranger in each chat app that is on.
func rulesOf(now *accessv1.ListResponse) string {
	var all strings.Builder
	for _, app := range now.GetApps() {
		if app.GetOn() {
			all.WriteString("\n" + app.GetTitle() + ": " + app.GetSummary())
		}
	}
	return all.String()
}

func problems(now *accessv1.ListResponse) element.Node {
	var all []element.Node
	for _, problem := range now.GetProblems() {
		all = append(all, ui.Status(ui.Attention, problem))
	}
	return element.Fragment(all...)
}

type codeProps struct {
	list   *accessv1.ListResponse
	reload func()
	shut   func()
}

var codeForm = component.New(func(c *state.Ctx, p codeProps) element.Node {
	words, l := link.Words(c), state.Use(c, link.Current)
	redeem := link.Do(c, link.Act[string]{Name: "Let somebody in by their code", Inline: true, Done: func(string, link.Outcome) { p.reload(); p.shut() }, Call: func(ctx context.Context, conn link.Conn, code string) (link.Outcome, error) {
		done, err := accessv1connect.NewAccessServiceClient(conn).Approve(ctx, &accessv1.ApproveRequest{Code: strings.TrimSpace(code)})
		if err == nil {
			who := done.GetPerson()
			l.Tell(link.Notice{ID: "access", Tone: link.Good, Title: called(who.GetName(), who.GetUser()) + " may message the agent in " + titleOf(p.list, who.GetPlatform())})
		}
		return link.Outcome{}, err
	}})
	typed, set := state.UseState(c, "")
	refused, refuse := state.UseState(c, "") // The code the server refused last.
	return component.Form(component.FormProps[string]{Field: component.Field[string]{Value: state.Bind(typed, func(next string) { redeem.Clear(); set(next) })}, Action: func(ctx context.Context, code string) error {
		if err := redeem.Submit(ctx, code); err != nil {
			refuse(code) // The field shows why.
		}
		return nil
	}, Render: func(code state.Binding[string]) element.Node {
		input := field("Pairing code", "A code works for "+words.Span(time.Duration(p.list.GetLifetime())*time.Second)+" after it was sent.", code)
		input.Required = true
		if out, over := redeem.Outcome(); over && !out.OK() && typed == refused {
			input.Err = out
		}
		return column(component.Text("The code lets in the person who got it from the agent. They can message the agent then, and it answers them, until you remove them.", ui.Prose), arriving(input), sends(sendsProps{yes: "Let them in", busy: redeem.Pending(), shut: p.shut}))
	}})
})

type addProps struct {
	list   *accessv1.ListResponse
	block  bool // It blocks the person instead.
	reload func()
	shut   func()
}

// addPerson lets somebody in by their ID, or blocks them.
var addPerson = component.New(func(c *state.Ctx, p addProps) element.Node {
	name, yes, about := "Add the person", "Let them in", "They can message the agent at once, without a code, and it answers them, until you remove them."
	if p.block {
		name, yes, about = "Block the person", "Block them", "The agent ignores them from then on, even where another rule lets them in."
	}
	add := link.Do(c, link.Act[person]{Name: name, Inline: true, Done: func(person, link.Outcome) { p.reload(); p.shut() }, Call: func(ctx context.Context, conn link.Conn, who person) (link.Outcome, error) {
		request := &accessv1.PersonRequest{Platform: who.platform, User: strings.TrimSpace(who.user), Name: strings.TrimSpace(who.name)}
		if p.block {
			_, err := accessv1connect.NewAccessServiceClient(conn).Block(ctx, request)
			return link.Outcome{}, err
		}
		_, err := accessv1connect.NewAccessServiceClient(conn).Add(ctx, request)
		return link.Outcome{}, err
	}})
	first := person{}
	var apps component.Choices[string]
	for _, on := range []bool{true, false} {
		for _, app := range p.list.GetApps() {
			if app.GetOn() == on {
				first.platform = cmp.Or(first.platform, app.GetName())
				apps.Options = append(apps.Options, component.Choice[string]{Item: component.Item{ID: app.GetName(), Label: app.GetTitle(), Description: app.GetSummary(), Badge: map[bool]string{false: "off"}[on]}, Value: app.GetName()})
			}
		}
	}
	apps.Filter.Show = len(apps.Options) > 12
	return component.Form(component.FormProps[person]{Field: component.Field[person]{Value: state.Default(first)}, Action: add.Submit, Render: func(who state.Binding[person]) element.Node {
		id := field("Their ID there", "The ID the chat app has for them, not the name it shows.", who.Field(func(p *person) *string { return &p.user }))
		id.Required, id.AutoFocus = true, true
		return column(component.Text(about, ui.Prose), ui.Select(component.SelectProps[string]{Choices: apps, Field: component.Field[string]{Props: component.Props{Label: "Chat app"}, Value: who.Field(func(p *person) *string { return &p.platform })}}),
			component.Input(id), component.Input(field("Name", "What this list calls them. It may stay empty.", who.Field(func(p *person) *string { return &p.name }))), went(add), sends(sendsProps{yes: yes, busy: add.Pending(), shut: p.shut}))
	}})
})

// origins say why somebody may write to the agent.
var origins = map[accessv1.Origin]string{
	accessv1.Origin_ORIGIN_APPROVED: "You approved their request", accessv1.Origin_ORIGIN_LISTED: "The settings of the chat app list them", accessv1.Origin_ORIGIN_SHARED: "The settings list them for every chat app",
	accessv1.Origin_ORIGIN_ADDED: "You added them by their ID", accessv1.Origin_ORIGIN_LINKED: "The chat app linked them",
}

func keyOf(p *accessv1.Person) string {
	return strings.Join([]string{p.GetPlatform(), p.GetUser(), p.GetOrigin().String(), p.GetThrough()}, "/")
}

// useRevoke is a hook that takes somebody's access away.
func useRevoke(c *state.Ctx, now *accessv1.ListResponse, done func()) link.Doing[person, struct{}] {
	return link.Do(c, link.Act[person]{Name: "Remove the access", Done: func(person, link.Outcome) { done() }, Ask: func(p person) *link.Question {
		return &link.Question{Title: "Remove the access of " + p.called() + "?", Text: "They are taken off every list that lets them in, and the agent stops answering them in " + titleOf(now, p.platform) + ". They may ask again.", Yes: "Remove", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, p person) (link.Outcome, error) {
		gone, err := accessv1connect.NewAccessServiceClient(conn).Revoke(ctx, &accessv1.PersonRequest{Platform: p.platform, User: p.user})
		if err != nil {
			return link.Outcome{}, err
		}
		out := link.Outcome{Said: p.called() + " has no access any more."}
		var detail []string
		if len(gone.GetSettings()) > 0 {
			detail = append(detail, "Taken out of "+strings.Join(gone.GetSettings(), ", ")+".")
		}
		if gone.GetStill() != "" || len(gone.GetProblems()) > 0 {
			out.Tone, out.Said = link.Warned, cmp.Or(gone.GetStill(), "Not every link of "+p.called()+" may be gone.")
			detail = append(detail, gone.GetProblems()...)
		}
		out.Detail = strings.Join(detail, "\n")
		return out, nil
	}})
}

var allowedList = component.View(func(c *state.Ctx) element.Node {
	nav, words, list := state.Use(c, shell.Current), link.Words(c), useAccess(c)
	now, _ := list.Value()
	adding, add := state.UseState(c, false)
	revoke := useRevoke(c, now, list.Reload)
	block := link.Do(c, link.Act[person]{Name: "Block the person", Done: func(person, link.Outcome) { list.Reload() }, Ask: func(p person) *link.Question {
		return &link.Question{Title: "Block " + p.called() + "?", Text: "The agent ignores them in " + titleOf(now, p.platform) + ", even where another rule lets them in.", Yes: "Block", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, p person) (link.Outcome, error) {
		_, err := accessv1connect.NewAccessServiceClient(conn).Block(ctx, &accessv1.PersonRequest{Platform: p.platform, User: p.user, Name: p.name})
		return link.Did(p.called() + " is blocked in " + titleOf(now, p.platform) + "."), err
	}})
	more := ui.Can("Add somebody by ID", "a", func() { add(true) })
	var dialog element.Node
	if adding {
		dialog = box("Add somebody", func() { add(false) }, addPerson(addProps{list: now, reload: list.Reload, shut: func() { add(false) }}))
	}
	return element.Fragment(component.Col(ui.Filling(component.Props{Gap: 1}), ui.Buttons(false, more), ui.Show(list, func(now *accessv1.ListResponse) element.Node {
		return component.Col(ui.Filling(component.Props{Gap: 1}), problems(now), ui.Browse(ui.Browser[*accessv1.Person]{Label: "Allowed people", Items: now.GetApproved(), Key: keyOf, Page: []ui.Command{more},
			Text: func(p *accessv1.Person) string { return p.GetUser() + " " + strings.Join(p.GetAliases(), " ") },
			Row: func(p *accessv1.Person) ui.Row {
				return ui.Row{State: ui.Good, Name: called(p.GetName(), p.GetUser()), About: origins[p.GetOrigin()], Status: titleOf(now, p.GetPlatform())}
			},
			Commands: func(p *accessv1.Person) []ui.Command {
				if p.GetPlatform() == "" {
					return []ui.Command{ui.Can("Change the list", "s", func() { nav.Setting("gateway.access") })}
				}
				who := person{p.GetPlatform(), "", p.GetUser(), p.GetName()}
				return []ui.Command{ui.Do("Remove the access", "x", revoke, who), ui.Do("Block", "b", block, who)}
			},
			Detail: func(p *accessv1.Person) element.Node {
				through := ""
				if p.GetThrough() != "" {
					through = titleOf(now, p.GetThrough())
				}
				return facts(ui.Fact{Label: "May", Value: "Message the agent in " + titleOf(now, p.GetPlatform())}, ui.Fact{Label: "Because", Value: origins[p.GetOrigin()]}, ui.Fact{Label: "Linked by", Value: through},
					ui.Fact{Label: "ID there", Value: clean(p.GetUser())}, ui.Fact{Label: "Also called", Value: flat(words.List(p.GetAliases()...))}, ui.Fact{Label: "Since", Value: when(words, p.GetAt())})
			},
			Empty: nothing("Nobody is allowed yet", "People get in by asking with a code, or when you add them by their ID.", more)}))
	})), dialog)
})

var blockedList = component.View(func(c *state.Ctx) element.Node {
	words, list := link.Words(c), useAccess(c)
	now, _ := list.Value()
	adding, add := state.UseState(c, false)
	unblock := link.Do(c, link.Act[person]{Name: "Unblock the person", Done: func(person, link.Outcome) { list.Reload() }, Ask: func(p person) *link.Question {
		return &link.Question{Title: "Unblock " + p.called() + "?", Text: "The rules of " + titleOf(now, p.platform) + " count for them again. " + appOf(now, p.platform).GetSummary(), Yes: "Unblock", Danger: true}
	}, Call: func(ctx context.Context, conn link.Conn, p person) (link.Outcome, error) {
		_, err := accessv1connect.NewAccessServiceClient(conn).Unblock(ctx, &accessv1.PersonRequest{Platform: p.platform, User: p.user})
		return link.Did(p.called() + " is no longer blocked."), err
	}})
	more := ui.Can("Block somebody", "a", func() { add(true) })
	var dialog element.Node
	if adding {
		dialog = box("Block somebody", func() { add(false) }, addPerson(addProps{list: now, block: true, reload: list.Reload, shut: func() { add(false) }}))
	}
	return element.Fragment(component.Col(ui.Filling(component.Props{Gap: 1}), ui.Buttons(false, more), ui.Show(list, func(now *accessv1.ListResponse) element.Node {
		return ui.Browse(ui.Browser[*accessv1.Person]{Label: "Blocked people", Items: now.GetBlocked(), Key: keyOf, Page: []ui.Command{more},
			Row: func(p *accessv1.Person) ui.Row {
				return ui.Row{State: ui.Off, Name: called(p.GetName(), p.GetUser()), About: titleOf(now, p.GetPlatform()), Status: "blocked"}
			},
			Commands: func(p *accessv1.Person) []ui.Command {
				return []ui.Command{ui.Do("Unblock", "u", unblock, person{p.GetPlatform(), "", p.GetUser(), p.GetName()})}
			},
			Detail: func(p *accessv1.Person) element.Node {
				return column(component.Text("The agent ignores them, even where another rule lets them in.", ui.Prose),
					facts(ui.Fact{Label: "ID there", Value: clean(p.GetUser())}, ui.Fact{Label: "Since", Value: when(words, p.GetAt())}))
			},
			Empty: nothing("Nobody is blocked", "A blocked person is ignored, even where another rule lets them in.", more)})
	})), dialog)
})
