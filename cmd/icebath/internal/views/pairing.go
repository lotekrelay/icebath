package views

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	accessv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/gateway/access/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/gateway/access/v1/accessv1connect"
	gatewayv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// pairingView lists the chat app users who wait for a pairing code to be approved, the users who may message the agent, and the
// users who are blocked.
func pairingView() View {
	return View{
		Target: "pairing", Title: "Pairing", About: "Approve, add, revoke and block the chat app users who message the agent",
		Group: GroupChannels, Words: "access allowlist approve deny block unblock pairing code users people",
		Render: func(open Open) m.Node { return pairingPage(open) },
	}
}

// pairingData is what the view reads: the profile's access lists, and each chat app's settings section.
type pairingData struct {
	// access is the profile's access lists from AccessService
	access *accessv1.ListResponse
	// sections maps each chat app's name to its settings section key
	sections map[string]string
}

// pairingAsked is the view's argument: the words after /pairing.
type pairingAsked struct {
	// profile is the profile the words give, for the view to work in instead of the window's profile
	profile string
	// verb is the /pairing verb, and words are the words after it
	verb  string
	words []string
}

// pairingRead reads the words after /pairing: an optional @profile, then a verb and its words. A bare word that is not a verb is a
// pairing code to approve.
func pairingRead(argument string) pairingAsked {
	words := strings.Fields(argument)
	asked := pairingAsked{}
	if len(words) > 0 && strings.HasPrefix(words[0], "@") {
		asked.profile, words = strings.TrimPrefix(words[0], "@"), words[1:]
	}
	if len(words) == 0 {
		return asked
	}
	asked.verb, asked.words = strings.ToLower(words[0]), words[1:]
	switch asked.verb {
	case "list", "approve", "deny", "add", "revoke", "block", "unblock", "clear":
	default:
		asked.verb, asked.words = "approve", words
	}
	return asked
}

// pairingTab returns the tab a /pairing verb opens on.
func pairingTab(verb string) string {
	switch verb {
	case "revoke", "add":
		return "allowed"
	case "unblock", "block":
		return "blocked"
	}
	return "waiting"
}

// pairingSettings is the setting the view's settings open on: how the chat apps treat a sender who has no access yet.
const pairingSettings = "gateway.access.unauthorized_dm_behavior"

// pairingKey returns the key a user is listed under: their chat app and their user ID.
func pairingKey(platform, user string) string {
	return platform + "\x00" + user
}

// pairingCalled returns how a user reads: their name, or their ID when they have no name besides it.
func pairingCalled(name, user string) string {
	if name == "" || strings.EqualFold(name, user) {
		return user
	}
	return name
}

// pairingOrigin says where a user's access comes from.
func pairingOrigin(w *lang.Language, origin accessv1.Origin) string {
	switch origin {
	case accessv1.Origin_ORIGIN_APPROVED:
		return w.T("Approved")
	case accessv1.Origin_ORIGIN_LISTED:
		return w.T("Listed in the app's settings")
	case accessv1.Origin_ORIGIN_SHARED:
		return w.T("Listed for every chat app")
	case accessv1.Origin_ORIGIN_ADDED:
		return w.T("Added by you")
	}
	return ""
}

// pairingExpiry says when a pairing request expires, or that it expired.
func pairingExpiry(w *lang.Language, expires time.Time) string {
	switch {
	case expires.IsZero():
		return ""
	case !time.Now().Before(expires):
		return w.T("expired")
	}
	return w.T("expires %s", chatappsIn(w, expires))
}

// pairingPage draws the users who wait, who may message the agent and who are blocked, and the chat apps with their access
// policies, and approves, denies, adds, revokes, blocks and unblocks users.
var pairingPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	asked := pairingRead(open.Argument)
	profile := asked.profile
	tab, setTab := m.UseState(c, pairingTab(asked.verb))
	picked, setPicked := m.UseState(c, "")
	acted := m.UseRef(c, false)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (pairingData, error) {
		access, err := accessv1connect.NewAccessServiceClient(conn).List(ctx, &accessv1.ListRequest{Profile: profile})
		if err != nil {
			return pairingData{}, err
		}
		sections := map[string]string{}
		if apps, err := gatewayv1connect.NewGatewayServiceClient(conn).List(ctx, &gatewayv1.ListRequest{Profile: profile}); err == nil {
			for _, gate := range apps.GetApps() {
				sections[gate.GetName()] = gate.GetSection()
			}
		}
		return pairingData{access: access, sections: sections}, nil
	}, []string{"pairing", "platforms"}, profile)

	access := listed.Value.access
	titles := map[string]string{}
	for _, chatapp := range access.GetApps() {
		titles[chatapp.GetName()] = cmp.Or(chatapp.GetTitle(), chatapp.GetName())
	}
	title := func(platform string) string {
		if platform == "" {
			return w.T("every chat app")
		}
		return cmp.Or(titles[platform], platform)
	}
	// byApp orders users by their chat app's title, the users every chat app shares last, so each app's users form one group.
	byApp := func(a, b string) int {
		switch {
		case a == b:
			return 0
		case a == "":
			return 1
		case b == "":
			return -1
		}
		return strings.Compare(title(a), title(b))
	}
	pending := slices.Clone(access.GetPending())
	slices.SortStableFunc(pending, func(a, b *accessv1.Pairing) int { return byApp(a.GetPlatform(), b.GetPlatform()) })
	approved := slices.Clone(access.GetApproved())
	slices.SortStableFunc(approved, func(a, b *accessv1.Person) int { return byApp(a.GetPlatform(), b.GetPlatform()) })
	blocked := slices.Clone(access.GetBlocked())
	slices.SortStableFunc(blocked, func(a, b *accessv1.Person) int { return byApp(a.GetPlatform(), b.GetPlatform()) })
	choices := make([]kit.Option, 0, len(access.GetApps()))
	for _, chatapp := range access.GetApps() {
		choices = append(choices, kit.Option{Value: chatapp.GetName(), Title: cmp.Or(chatapp.GetTitle(), chatapp.GetName()),
			About: kit.OneLine(chatapp.GetSummary())})
	}
	tell := func(text string) {
		if text != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Pairing"), Text: text, Key: "pairing"})
		}
	}
	// call runs fn with the access service and reloads the lists when it succeeds.
	call := func(ctx context.Context, fn func(service accessv1connect.AccessServiceClient) error) error {
		_, err := core.Call(app, func(_ context.Context, conn core.Conn) (struct{}, error) {
			return struct{}{}, fn(accessv1connect.NewAccessServiceClient(conn))
		})
		if err == nil {
			listed.Reload()
		}
		return err
	}

	approveCode := func(code string) {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Approve a pairing code"), Value: code, Hint: w.T("Pairing code"), Action: w.T("Approve"),
				About: w.T("Type the code the bot gave the sender. They can message the agent once you approve it."), Close: close,
				Submit: func(ctx context.Context, typed string) error {
					return call(ctx, func(service accessv1connect.AccessServiceClient) error {
						answer, err := service.Approve(ctx, &accessv1.ApproveRequest{Profile: profile, Code: strings.TrimSpace(typed),
							RequestId: uuid.NewString()})
						if err == nil {
							person := answer.GetPerson()
							tell(w.T("%[1]s can message the agent on %[2]s now.", pairingCalled(person.GetName(), person.GetUser()),
								title(person.GetPlatform())))
						}
						return err
					})
				}})
		})
	}
	// person asks for a chat app user and adds them to the users who may message the agent, or blocks them when block is set.
	person := func(platform, user, name string, block bool) {
		formTitle, action := w.T("Let a user message the agent"), w.T("Add")
		about := w.T("The user can message the agent without a pairing code.")
		if block {
			formTitle, action = w.T("Block a user"), w.T("Block")
			about = w.T("The user can no longer message the agent. A block wins over every allowlist.")
		}
		if platform == "" && len(choices) > 0 {
			platform = choices[0].Value
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: formTitle, About: about, Action: action, Close: close,
				Fields: []kit.Field{
					{Key: "app", Label: w.T("Chat app"), Kind: kit.FieldChoice, Options: choices, Value: platform, Needed: true},
					{Key: "user", Label: w.T("User ID"), Help: w.T("The user's ID on the chat app, not their display name."), Value: user,
						Needed: true},
					{Key: "name", Label: w.T("Name"), Hint: w.T("Shown beside the ID"), Value: name},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					request := &accessv1.PersonRequest{Profile: profile, Platform: values["app"], User: strings.TrimSpace(values["user"]),
						Name: strings.TrimSpace(values["name"]), RequestId: uuid.NewString()}
					return call(ctx, func(service accessv1connect.AccessServiceClient) error {
						var answer *accessv1.PersonResponse
						var err error
						if block {
							answer, err = service.Block(ctx, request)
						} else {
							answer, err = service.Add(ctx, request)
						}
						if err == nil {
							who := pairingCalled(answer.GetPerson().GetName(), answer.GetPerson().GetUser())
							// The list the user lands on shows the user just added or blocked.
							setPicked(pairingKey(answer.GetPerson().GetPlatform(), answer.GetPerson().GetUser()))
							if block {
								setTab("blocked")
								tell(w.T("Blocked %[1]s on %[2]s.", who, title(answer.GetPerson().GetPlatform())))
							} else {
								setTab("allowed")
								tell(w.T("%[1]s can message the agent on %[2]s now.", who, title(answer.GetPerson().GetPlatform())))
							}
						}
						return err
					})
				}})
		})
	}
	clearCodes := func(platform string) {
		heading := w.T("Clear every waiting pairing code?")
		if platform != "" {
			heading = w.T("Clear the waiting pairing codes on %s?", title(platform))
		}
		nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: heading, Danger: true, Action: w.T("Clear"), Close: close,
				About: w.T("The waiting requests are dropped. A sender gets a new code when they message again."),
				Run: func(ctx context.Context) error {
					return call(ctx, func(service accessv1connect.AccessServiceClient) error {
						answer, err := service.Clear(ctx, &accessv1.ClearRequest{Profile: profile, Platform: platform, RequestId: uuid.NewString()})
						if err == nil {
							tell(w.N(answer.GetCleared(), "Cleared %d pairing code.", "Cleared %d pairing codes.", answer.GetCleared()))
						}
						return err
					})
				}})
		})
	}
	settings := func(platform string) {
		if section := listed.Value.sections[platform]; section != "" {
			nav.Setting(section)
			return
		}
		nav.Setting(pairingSettings)
	}

	// A /pairing verb opens its dialog once the lists load.
	m.UseEffect(c, func() m.Cleanup {
		if acted.Current || !listed.Ready {
			return nil
		}
		acted.Current = true
		word := func(n int) string {
			if n < len(asked.words) {
				return asked.words[n]
			}
			return ""
		}
		switch asked.verb {
		case "approve":
			approveCode(strings.Join(asked.words, ""))
		case "add":
			person(strings.ToLower(word(0)), word(1), strings.Join(asked.words[min(2, len(asked.words)):], " "), false)
		case "block":
			person(strings.ToLower(word(0)), word(1), "", true)
		case "clear":
			clearCodes(strings.ToLower(word(0)))
		}
		return nil
	}, listed.Ready)

	choose := picked
	switch {
	case picked != "":
	case asked.verb == "deny":
		if len(asked.words) > 0 {
			prefix := strings.ToLower(asked.words[0])
			for _, waiting := range access.GetPending() {
				if strings.HasPrefix(waiting.GetId(), prefix) {
					choose = waiting.GetId()
					break
				}
			}
		}
	case asked.verb == "revoke" || asked.verb == "unblock":
		if len(asked.words) > 1 {
			choose = pairingKey(strings.ToLower(asked.words[0]), asked.words[1])
		}
	}

	note := w.N(len(access.GetPending()), "%d request waiting", "%d requests waiting", len(access.GetPending()))
	if profile != "" {
		note = w.T("%[1]s in profile %[2]s", note, profile)
	}
	page := kit.PageProps{Title: w.T("Pairing"), Note: note, Tab: tab, OnTab: setTab, Close: open.Close, Busy: listed.Loading && listed.Ready,
		Tabs: []kit.Tab{
			{ID: "waiting", Title: w.T("Waiting"), Count: len(access.GetPending())},
			{ID: "allowed", Title: w.T("Allowed"), Count: len(access.GetApproved())},
			{ID: "blocked", Title: w.T("Blocked"), Count: len(access.GetBlocked())},
			{ID: "apps", Title: w.T("Apps"), Count: len(access.GetApps())},
		}}
	approve := kit.Action{Key: "a", Title: w.T("approve code"), Run: func() { approveCode("") }}
	add := kit.Action{Key: "n", Title: w.T("add user"), Off: off(len(choices) == 0, w.T("No chat app is set up yet.")),
		Run: func() { person("", "", "", false) }}
	general := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(pairingSettings) }}
	loading := !listed.Ready && listed.Problem == ""
	ready := "0"
	if listed.Ready {
		ready = "1"
	}
	// peopleFacts are what the detail pane says about an allowed or blocked user.
	peopleFacts := func(who *accessv1.Person) []kit.Fact {
		at := chatappsTime(who.GetAt())
		since := ""
		if !at.IsZero() {
			since = roomsClock(w, at)
		}
		return []kit.Fact{
			{Name: w.T("User ID"), Value: who.GetUser(), Code: true},
			{Name: w.T("Name"), Value: who.GetName()},
			{Name: w.T("Also known as"), Value: strings.Join(who.GetAliases(), ", ")},
			{Name: w.T("Chat app"), Value: title(who.GetPlatform())},
			{Name: w.T("Access from"), Value: pairingOrigin(w, who.GetOrigin())},
			{Name: w.T("Since"), Value: since},
		}
	}
	peopleRow := func(who *accessv1.Person) kit.Row {
		group := title(who.GetPlatform())
		if who.GetPlatform() == "" {
			group = w.T("Every chat app")
		}
		// A user with a name shows their ID beside it, so two users with one name stay apart.
		note := kit.OneLine(pairingOrigin(w, who.GetOrigin()))
		if called := pairingCalled(who.GetName(), who.GetUser()); called != who.GetUser() {
			note = strings.TrimPrefix(kit.OneLine(who.GetUser())+"  "+note, "  ")
		}
		return kit.Row{Key: pairingKey(who.GetPlatform(), who.GetUser()), Title: kit.OneLine(pairingCalled(who.GetName(), who.GetUser())),
			Note: strings.TrimSpace(note), Group: group, Plain: true,
			Find: who.GetUser() + " " + strings.Join(who.GetAliases(), " ")}
	}

	switch tab {
	case "allowed":
		page.Actions = []kit.Action{add, approve, general}
		return m.Fragment(kit.Browse(kit.BrowseProps[*accessv1.Person]{
			Page: page, ID: "pairing-allowed", Items: approved, Choose: choose, Row: peopleRow,
			Empty: kit.EmptyProps{Loading: loading, Problem: listed.Problem, Title: w.T("Nobody is allowed yet"),
				About:  w.T("Users you approve or add here can message the agent on the chat apps."),
				Action: &kit.Action{Title: w.T("Add a user"), Run: add.Run}},
			Detail: func(who *accessv1.Person) m.Node {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, pairingCalled(who.GetName(), who.GetUser()), w.T("Can message the agent on %s", title(who.GetPlatform()))),
					kit.Facts(peopleFacts(who)))
			},
			Actions: func(who *accessv1.Person) []kit.Action {
				name := pairingCalled(who.GetName(), who.GetUser())
				request := func() *accessv1.PersonRequest {
					return &accessv1.PersonRequest{Profile: profile, Platform: who.GetPlatform(), User: who.GetUser(), Name: who.GetName(),
						RequestId: uuid.NewString()}
				}
				return []kit.Action{
					{Key: "d", Title: w.T("revoke"), Danger: true, Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Revoke access for %s?", name), Danger: true, Action: w.T("Revoke"), Close: close,
								About: w.T("They can no longer message the agent on %s, unless another rule lets them.", title(who.GetPlatform())),
								Run: func(ctx context.Context) error {
									return call(ctx, func(service accessv1connect.AccessServiceClient) error {
										answer, err := service.Revoke(ctx, request())
										if err != nil {
											return err
										}
										if still := answer.GetStill(); still != "" {
											app.Notify(core.Note{Tone: core.ToneWarn, Title: w.T("Pairing"), Text: still, Key: "pairing"})
											return nil
										}
										said := w.T("%s can no longer message the agent.", name)
										if places := answer.GetSettings(); len(places) > 0 {
											said += " " + w.T("Removed from %s.", w.List(places...))
										}
										tell(said)
										return nil
									})
								}})
						})
					}},
					{Key: "b", Title: w.T("block"), Danger: true, Off: off(who.GetPlatform() == "", w.T("Block this user on one chat app.")),
						Run: func() {
							nav.Ask(func(close func()) m.Node {
								return kit.Confirm(kit.ConfirmProps{Title: w.T("Block %s?", name), Danger: true, Action: w.T("Block"), Close: close,
									About: w.T("They can no longer message the agent on %s. A block wins over every allowlist.", title(who.GetPlatform())),
									Run: func(ctx context.Context) error {
										return call(ctx, func(service accessv1connect.AccessServiceClient) error {
											_, err := service.Block(ctx, request())
											if err == nil {
												tell(w.T("Blocked %[1]s on %[2]s.", name, title(who.GetPlatform())))
											}
											return err
										})
									}})
							})
						}},
				}
			},
		})).Key("allowed" + ready)
	case "blocked":
		page.Actions = []kit.Action{
			{Key: "b", Title: w.T("block user"), Off: off(len(choices) == 0, w.T("No chat app is set up yet.")), Run: func() { person("", "", "", true) }},
			general,
		}
		return m.Fragment(kit.Browse(kit.BrowseProps[*accessv1.Person]{
			Page: page, ID: "pairing-blocked", Items: blocked, Choose: choose, Row: peopleRow,
			Empty: kit.EmptyProps{Loading: loading, Problem: listed.Problem, Title: w.T("Nobody is blocked"),
				About:  w.T("A blocked user cannot message the agent. A block wins over every allowlist."),
				Action: &kit.Action{Title: w.T("Block a user"), Off: page.Actions[0].Off, Run: page.Actions[0].Run}},
			Detail: func(who *accessv1.Person) m.Node {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, pairingCalled(who.GetName(), who.GetUser()), w.T("Blocked on %s", title(who.GetPlatform()))),
					kit.Facts(peopleFacts(who)))
			},
			Actions: func(who *accessv1.Person) []kit.Action {
				name := pairingCalled(who.GetName(), who.GetUser())
				unblock := func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Unblock %s?", name), Action: w.T("Unblock"), Close: close,
							About: w.T("They become an unknown user on %s again and can ask for a pairing code.", title(who.GetPlatform())),
							Run: func(ctx context.Context) error {
								return call(ctx, func(service accessv1connect.AccessServiceClient) error {
									_, err := service.Unblock(ctx, &accessv1.PersonRequest{Profile: profile, Platform: who.GetPlatform(),
										User: who.GetUser(), RequestId: uuid.NewString()})
									if err == nil {
										tell(w.T("Unblocked %s.", name))
									}
									return err
								})
							}})
					})
				}
				return []kit.Action{
					{Key: "enter", Also: []string{"d"}, Title: w.T("unblock"), Main: true, Run: unblock},
				}
			},
		})).Key("blocked" + ready)
	case "apps":
		page.Actions = []kit.Action{approve}
		return m.Fragment(kit.Browse(kit.BrowseProps[*accessv1.App]{
			Page: page, ID: "pairing-apps", Items: access.GetApps(),
			Empty: kit.EmptyProps{Loading: loading, Problem: listed.Problem, Title: w.T("No chat apps yet"),
				About:  w.T("Access rules apply to the chat apps the profile connects."),
				Action: &kit.Action{Title: w.T("Open chat apps"), Run: func() { nav.Open("chatapps", "") }}},
			Row: func(chatapp *accessv1.App) kit.Row {
				return kit.Row{Key: chatapp.GetName(), Title: cmp.Or(chatapp.GetTitle(), chatapp.GetName()), Note: kit.OneLine(chatapp.GetSummary()),
					Tone: core.ToneGood, Plain: !chatapp.GetOn(), Dim: !chatapp.GetOn()}
			},
			Detail: func(chatapp *accessv1.App) m.Node {
				waiting, allowed, blocked := 0, 0, 0
				for _, asking := range access.GetPending() {
					if asking.GetPlatform() == chatapp.GetName() {
						waiting++
					}
				}
				for _, who := range access.GetApproved() {
					if who.GetPlatform() == chatapp.GetName() {
						allowed++
					}
				}
				for _, who := range access.GetBlocked() {
					if who.GetPlatform() == chatapp.GetName() {
						blocked++
					}
				}
				state := w.T("Off")
				if chatapp.GetOn() {
					state = w.T("On")
				}
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, cmp.Or(chatapp.GetTitle(), chatapp.GetName()), chatapp.GetSummary()),
					kit.Facts([]kit.Fact{
						{Name: w.T("Name"), Value: chatapp.GetName(), Code: true},
						{Name: w.T("State"), Value: state},
						{Name: w.T("Waiting"), Value: w.Number(waiting)},
						{Name: w.T("Allowed"), Value: w.Number(allowed)},
						{Name: w.T("Blocked"), Value: w.Number(blocked)},
					}))
			},
			Actions: func(chatapp *accessv1.App) []kit.Action {
				name := chatapp.GetName()
				waiting := slices.ContainsFunc(access.GetPending(), func(asking *accessv1.Pairing) bool { return asking.GetPlatform() == name })
				return []kit.Action{
					{Key: "enter", Title: w.T("open in chat apps"), Main: true, Run: func() { nav.Open("chatapps", name) }},
					{Key: "n", Title: w.T("add user"), Run: func() { person(name, "", "", false) }},
					{Key: "x", Title: w.T("clear codes"), Danger: true, Off: off(!waiting, w.T("No pairing code is waiting on this chat app.")),
						Run: func() { clearCodes(name) }},
					{Key: "s", Title: w.T("settings"), Run: func() { settings(name) }},
				}
			},
		})).Key("apps" + ready)
	}
	page.Actions = []kit.Action{approve, add, {Key: "x", Title: w.T("clear codes"), Danger: true,
		Off: off(len(access.GetPending()) == 0, w.T("No pairing code is waiting.")), Run: func() { clearCodes("") }}, general}
	lifetime := ""
	if seconds := access.GetLifetime(); seconds > 0 {
		lifetime = w.Span(time.Duration(seconds) * time.Second)
	}
	return m.Fragment(kit.Browse(kit.BrowseProps[*accessv1.Pairing]{
		Page: page, ID: "pairing-waiting", Items: pending, Choose: choose,
		Empty: kit.EmptyProps{Loading: loading, Problem: listed.Problem, Title: w.T("Nobody is waiting"),
			About:  w.T("When someone unknown messages the bot, they get a pairing code and wait here until you approve them."),
			Action: &kit.Action{Title: w.T("Approve a code"), Run: approve.Run}},
		Row: func(asking *accessv1.Pairing) kit.Row {
			return kit.Row{Key: asking.GetId(), Title: kit.OneLine(pairingCalled(asking.GetName(), asking.GetUser())),
				Note: pairingExpiry(w, chatappsTime(asking.GetExpires())), Group: title(asking.GetPlatform()), Tone: core.ToneWarn,
				Find: asking.GetUser() + " " + asking.GetId() + " " + strings.Join(asking.GetAliases(), " ")}
		},
		Detail: func(asking *accessv1.Pairing) m.Node {
			return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Heading(th, pairingCalled(asking.GetName(), asking.GetUser()), w.T("Wants to message the agent on %s", title(asking.GetPlatform()))),
				kit.Facts([]kit.Fact{
					{Name: w.T("User ID"), Value: asking.GetUser(), Code: true},
					{Name: w.T("Name"), Value: asking.GetName()},
					{Name: w.T("Also known as"), Value: strings.Join(asking.GetAliases(), ", ")},
					{Name: w.T("Chat app"), Value: title(asking.GetPlatform())},
					{Name: w.T("Asked"), Value: kit.Since(w, chatappsTime(asking.GetAsked()))},
					{Name: w.T("Expires"), Value: pairingExpiry(w, chatappsTime(asking.GetExpires()))},
					{Name: w.T("Request"), Value: asking.GetId(), Code: true},
					{Name: w.T("Codes expire after"), Value: lifetime},
				}))
		},
		Actions: func(asking *accessv1.Pairing) []kit.Action {
			name := pairingCalled(asking.GetName(), asking.GetUser())
			platform, id := asking.GetPlatform(), asking.GetId()
			deny := func(block bool) {
				heading, action, about := w.T("Deny %s?", name), w.T("Deny"), w.T("They can ask for a new code later.")
				if block {
					heading, action = w.T("Deny and block %s?", name), w.T("Block")
					about = w.T("They can no longer message the agent on %s.", title(platform))
				}
				nav.Ask(func(close func()) m.Node {
					return kit.Confirm(kit.ConfirmProps{Title: heading, Danger: true, Action: action, About: about, Close: close,
						Run: func(ctx context.Context) error {
							return call(ctx, func(service accessv1connect.AccessServiceClient) error {
								_, err := service.Deny(ctx, &accessv1.DenyRequest{Profile: profile, Platform: platform, Id: id, Block: block,
									RequestId: uuid.NewString()})
								if err == nil && block {
									tell(w.T("Blocked %[1]s on %[2]s.", name, title(platform)))
								}
								return err
							})
						}})
				})
			}
			return []kit.Action{
				{Key: "enter", Title: w.T("approve"), Main: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Approve %s?", name), Action: w.T("Approve"), Close: close,
							About: w.T("They can message the agent on %s starting now.", title(platform)),
							Run: func(ctx context.Context) error {
								return call(ctx, func(service accessv1connect.AccessServiceClient) error {
									_, err := service.Approve(ctx, &accessv1.ApproveRequest{Profile: profile, Platform: platform, Id: id,
										RequestId: uuid.NewString()})
									if err == nil {
										tell(w.T("%[1]s can message the agent on %[2]s now.", name, title(platform)))
									}
									return err
								})
							}})
					})
				}},
				{Key: "d", Title: w.T("deny"), Danger: true, Run: func() { deny(false) }},
				{Key: "b", Title: w.T("block"), Danger: true, Run: func() { deny(true) }},
			}
		},
	})).Key("waiting" + ready)
})
