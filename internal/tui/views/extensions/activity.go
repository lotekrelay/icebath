package extensions

import (
	"context"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// idleTab lists the tasks that extensions run while nobody uses icebath, and lets the user pause them.
var idleTab = component.New(func(c *state.Ctx, props aboutProps) element.Node {
	d := props.desk
	tasks := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.IdleTasksResponse, error) {
		return d.api().IdleTasks(ctx, &extensionsv1.IdleTasksRequest{Profile: d.profile, Extension: props.extension})
	}, d.profile, props.extension, props.marks)
	// The server does not send a signal when a task has run, so the list reloads from time to time.
	state.UseInterval(c, 30*time.Second, tasks.Reload)
	return kit.Body(kit.BodyProps{
		Plain: true, Group: kit.T("Idle tasks"), About: kit.T("Extensions run these tasks while nobody uses icebath."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: tasks.Reload}},
	}, kit.Load(tasks, func(r *extensionsv1.IdleTasksResponse) element.Node {
		return component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*extensionsv1.IdleTaskState]{
				{Title: kit.T("State"), Width: 12, Text: func(t *extensionsv1.IdleTaskState) string {
					words,
						_ := idleWords(t)
					return words
				},
					Tone: func(t *extensionsv1.IdleTaskState) style.Tone { _, tone := idleWords(t); return tone }},
				{Title: kit.T("Task"), Width: style.Fr(2), Text: (*extensionsv1.IdleTaskState).GetTask},
			}
			if props.extension == "" {
				columns = append(columns, kit.Column[*extensionsv1.IdleTaskState]{Title: kit.T("Extension"), Width: style.Fr(2),
					Text: (*extensionsv1.IdleTaskState).GetExtension})
			}
			columns = append(columns, kit.Column[*extensionsv1.IdleTaskState]{Title: kit.T("Last run"), Width: 16,
				Text: func(t *extensionsv1.IdleTaskState) string { return kit.Or(short(t.GetLast()), "-") }})
			if size.W >= 95 {
				columns = append(columns, kit.Column[*extensionsv1.IdleTaskState]{Title: kit.T("Next run"), Width: 16,
					Text: func(t *extensionsv1.IdleTaskState) string { return kit.Or(short(t.GetNext()), "-") }})
			}
			columns = append(columns, kit.Column[*extensionsv1.IdleTaskState]{Title: kit.T("Result"), Width: style.Fr(3), Quiet: true,
				Text: func(t *extensionsv1.IdleTaskState) string { return kit.Or(t.GetError(), t.GetSummary()) }})
			return kit.Table(kit.TableProps[*extensionsv1.IdleTaskState]{
				Label: kit.T("Idle tasks"), Items: r.GetTasks(),
				Key:     func(t *extensionsv1.IdleTaskState) string { return t.GetExtension() + "/" + t.GetTask() },
				Empty:   kit.T("No extension has an idle task."),
				Columns: columns,
				OnOpen: func(t *extensionsv1.IdleTaskState) {
					words, tone := idleWords(t)
					took := ""
					if t.GetTook() > 0 {
						took = kit.Span(time.Duration(t.GetTook() * float64(time.Second)))
					}
					d.env.Show(t.GetTask(), kit.Facts(
						kit.Fact{Label: kit.T("Description"), Value: t.GetAbout()},
						kit.Fact{Label: kit.T("State"), Value: words, Tone: tone},
						kit.Fact{Label: kit.T("Extension"), Value: t.GetExtension()},
						kit.Fact{Label: kit.T("Last run"), Value: when(t.GetLast())},
						kit.Fact{Label: kit.T("Duration"), Value: took},
						kit.Fact{Label: kit.T("Result"), Value: t.GetSummary()},
						kit.Fact{Label: kit.T("Error"), Value: t.GetError(), Tone: style.Danger},
						kit.Fact{Label: kit.T("Next run"), Value: when(t.GetNext())},
						kit.Fact{Label: kit.T("Total runs"), Value: kit.Number(t.GetRuns())},
					))
				},
				Actions: func(t *extensionsv1.IdleTaskState) []kit.Action {
					pause := func(on bool) func(ctx context.Context) error {
						return func(ctx context.Context) error {
							_, err := d.api().PauseIdleTask(ctx, &extensionsv1.PauseIdleTaskRequest{Profile: d.profile,
								Extension: t.GetExtension(),
								Task:      t.GetTask(), Paused: on})
							if err == nil {
								tasks.Reload()
							}
							return err
						}
					}
					return []kit.Action{
						{Label: kit.T("Pause"), Key: "p", Hidden: t.GetPaused(), Run: pause(true)},
						{Label: kit.T("Resume"), Key: "p", Hidden: !t.GetPaused(), Run: pause(false)},
					}
				},
			})
		})
	}))
})

// idleWords returns an idle task's state in words, and its tone.
func idleWords(t *extensionsv1.IdleTaskState) (string, style.Tone) {
	switch {
	case t.GetPaused():
		return kit.T("Paused"), style.Warning
	case !t.GetRegistered():
		return kit.T("Not loaded"), style.Neutral
	case t.GetStatus() == "error":
		return kit.T("Failed"), style.Danger
	case t.GetStatus() == "ok":
		return kit.T("Succeeded"), style.Success
	}
	return kit.T("Waiting"), style.Neutral
}

// signInsTab lists the OAuth clients that extensions declare, and lets the user sign in and out.
var signInsTab = component.New(func(c *state.Ctx, props aboutProps) element.Node {
	d := props.desk
	read := kit.UseQuery(c, func(ctx context.Context) (*signinv1.ListResponse, error) {
		return d.signIns().List(ctx, &signinv1.ListRequest{Profile: d.profile, Subject: &signinv1.Subject{Kind: icebath.SignInExtension}})
	}, d.profile, props.marks)
	var all []*signinv1.SignIn
	for _, s := range read.Value.GetSignIns() {
		name, _, _ := strings.Cut(s.GetSubject().GetName(), ":")
		if props.extension == "" || name == props.extension {
			all = append(all, s)
		}
	}
	return kit.Body(kit.BodyProps{
		Plain: true, Group: kit.T("Sign-ins"),
		About:   kit.T("Extensions use these accounts. icebath keeps the credentials, and extensions never see them."),
		Actions: []kit.Action{{Label: kit.T("Reload"), Key: "r", Do: read.Reload}},
	}, kit.Load(read, func(*signinv1.ListResponse) element.Node {
		return component.Responsive(component.Props{Style: kit.Fill}, func(size style.Size) element.Node {
			columns := []kit.Column[*signinv1.SignIn]{
				{Title: kit.T("State"), Width: 14, Text: func(s *signinv1.SignIn) string { words, _ := signInWords(s); return words },
					Tone: func(s *signinv1.SignIn) style.Tone { _, tone := signInWords(s); return tone }},
				{Title: kit.T("Sign-in"), Width: style.Fr(2), Text: (*signinv1.SignIn).GetTitle},
				{Title: kit.T("Signed in as"), Width: style.Fr(2), Text: (*signinv1.SignIn).GetIdentity},
			}
			if size.W >= 95 {
				columns = append(columns, kit.Column[*signinv1.SignIn]{Title: kit.T("Permissions"), Width: style.Fr(2), Quiet: true,
					Text: func(s *signinv1.SignIn) string { return list(s.GetScopes()) }})
			}
			columns = append(columns, kit.Column[*signinv1.SignIn]{Title: kit.T("Details"), Width: style.Fr(3), Quiet: true,
				Text: func(s *signinv1.SignIn) string { return kit.Or(s.GetUnready(), s.GetDetail()) }})
			return kit.Table(kit.TableProps[*signinv1.SignIn]{
				Label: kit.T("Extension sign-ins"), Items: all,
				Key:     func(s *signinv1.SignIn) string { return s.GetSubject().GetName() },
				Empty:   kit.T("No extension needs a sign-in."),
				Columns: columns,
				OnOpen:  func(s *signinv1.SignIn) { d.env.Show(s.GetTitle(), signInFacts(s)) },
				Actions: func(s *signinv1.SignIn) []kit.Action { return signInActions(d, s, read.Reload) },
			})
		})
	}))
})

// signInWords returns a sign-in's state in words, and its tone.
func signInWords(s *signinv1.SignIn) (string, style.Tone) {
	switch s.GetState() {
	case signinv1.State_STATE_SIGNED_IN:
		return kit.T("Signed in"), style.Success
	case signinv1.State_STATE_REVOKED:
		return kit.T("Refused"), style.Danger
	case signinv1.State_STATE_CHANGED:
		return kit.T("Changed"), style.Warning
	case signinv1.State_STATE_SIGNED_OUT:
		return kit.T("Signed out"), style.Neutral
	case signinv1.State_STATE_UNNEEDED:
		return kit.T("Not needed"), style.Neutral
	}
	return kit.T("Unknown"), style.Neutral
}

// signInFacts shows sign-in details, including the hosts that receive the code and the credential.
func signInFacts(s *signinv1.SignIn) element.Node {
	words, tone := signInWords(s)
	facts := []kit.Fact{
		{Label: kit.T("Description"), Value: s.GetAbout()},
		{Label: kit.T("State"), Value: words, Tone: tone},
		{Label: kit.T("Details"), Value: s.GetDetail()},
		{Label: kit.T("Setup needed"), Value: s.GetUnready(), Tone: style.Warning},
		{Label: kit.T("Signed in as"), Value: s.GetIdentity()},
		{Label: kit.T("Expires"), Value: when(s.GetExpires())},
		{Label: kit.T("Permissions"), Value: list(s.GetScopes())},
		{Label: kit.T("Missing permissions"), Value: list(s.GetMissingScopes()), Tone: style.Warning},
		{Label: kit.T("Sign-in page"), Value: s.GetPageHost()},
		{Label: kit.T("Receives the code"), Value: s.GetTokenHost()},
		{Label: kit.T("Receives the credential"), Value: list(s.GetHosts())},
	}
	for _, more := range s.GetDetails() {
		facts = append(facts, kit.Fact{Label: more.GetName(), Value: more.GetValue()})
	}
	return kit.Facts(facts...)
}

// signInActions returns the actions for a sign-in.
func signInActions(d desk, s *signinv1.SignIn, done func()) []kit.Action {
	in := s.GetState() == signinv1.State_STATE_SIGNED_IN
	start := func() {
		d.env.SignIn(kit.SignIn{
			Title: s.GetTitle(), Subject: icebath.SignInSubject{Kind: s.GetSubject().GetKind(), Name: s.GetSubject().GetName()},
			Done: func(*icebath.SignedIn) { done() },
		})
	}
	label := kit.T("Sign in")
	if in {
		label = kit.T("Sign in again")
	}
	sign := kit.Action{Label: label, Key: "i", Primary: !in, Do: start}
	if d.profile != "" && d.profile != d.env.Profile() {
		// A sign-in applies to the window's profile, so the window switches to the extension's profile first.
		sign.Do = nil
		sign.Confirm = kit.T("A sign-in applies to this window's profile. Switch the window to %s and sign in there?", d.profile)
		sign.Run = func(ctx context.Context) error {
			if err := d.env.SwitchProfile(ctx, d.profile); err != nil {
				return err
			}
			start()
			return nil
		}
	}
	return []kit.Action{
		sign,
		{Label: kit.T("Renew"), Key: "n", Hidden: !s.GetRenews() || !s.GetSignsOut(), Run: func(ctx context.Context) error {
			answer, err := d.signIns().Renew(ctx, &signinv1.RenewRequest{Profile: d.profile, Subject: s.GetSubject(),
				RequestId: uuid.NewString()})
			if err == nil {
				d.env.Notify(style.Success, s.GetTitle(), answer.GetSaid())
				done()
			}
			return err
		}},
		{Label: kit.T("Sign out"), Key: "o", Tone: style.Danger, Hidden: !s.GetSignsOut(),
			Confirm: kit.T("Sign out of %s? The extension cannot use the account until you sign in again.", s.GetTitle()),
			Run: func(ctx context.Context) error {
				answer, err := d.signIns().SignOut(ctx, &signinv1.SignOutRequest{Profile: d.profile, Subject: s.GetSubject(),
					RequestId: uuid.NewString()})
				if err == nil {
					d.env.Notify(style.Success, s.GetTitle(), answer.GetSaid())
					done()
				}
				return err
			}},
	}
}

// mostEvents is the maximum number of events that the view keeps.
const mostEvents = 500

// happened is an extension event with a unique number.
type happened struct {
	*extensionsv1.ExtensionEvent
	id int64
}

// heard is everything the view has received from extensions since it opened.
type heard struct {
	open    bool       // The server has confirmed that it is sending events
	events  []happened // Newest first
	missed  uint64     // Events that the server skipped because they came too fast
	counted int64      // Number of the newest event
}

// hearing is the received events, with a function that starts over.
type hearing struct {
	kit.Query[*heard]
	clear func()
}

// useEvents listens to the events that extensions send to clients. The names are separated by spaces, and an empty string means
// every event.
func useEvents(c *state.Ctx, d desk, names string) hearing {
	// The received events are kept while another page covers the view, which stops the stream until the view is back.
	kept := state.UseMemo(c, func() *atomic.Pointer[heard] { return &atomic.Pointer[heard]{} }, state.On(d.profile, names))
	got := kit.UseFollow(c, func(ctx context.Context, each func(*heard)) *icebath.Follower {
		var now heard
		if before := kept.Load(); before != nil {
			now = *before
			now.open = false
		}
		return d.env.Client.FollowExtensionEvents(ctx, &extensionsv1.EventsRequest{Profile: d.profile, Names: strings.Fields(names)},
			func(e *extensionsv1.ExtensionEvent) {
				next := now
				if e.GetSequence() == 0 {
					next.open = true
				} else {
					next.counted++
					next.missed += e.GetDropped()
					next.events = append([]happened{{e, next.counted}}, now.events...)
					next.events = next.events[:min(len(next.events), mostEvents)]
				}
				now = next
				kept.Store(&next)
				each(&next)
			}, icebath.FollowOptions{})
	}, d.profile, names)
	return hearing{Query: got, clear: func() {
		kept.Store(nil)
		got.Reload()
	}}
}

type eventsProps struct {
	heard    hearing
	names    string
	setNames func(string)
}

// eventsTab shows extension events when they arrive.
var eventsTab = component.New(func(c *state.Ctx, props eventsProps) element.Node {
	env := kit.Use(c)
	now := props.heard.Value
	if now == nil {
		now = &heard{}
	}
	status := kit.Quiet(kit.T("Connecting"))
	switch {
	case props.heard.Err != nil:
		status = kit.Banner(style.Danger, kit.Said(props.heard.Err))
	case now.open && props.names != "":
		status = kit.Quiet(kit.T("Listening for: %s", props.names))
	case now.open:
		status = kit.Quiet(kit.T("Listening for all events since you opened this view."))
	}
	var missed element.Node
	if now.missed > 0 {
		missed = kit.Banner(style.Warning, kit.N(now.missed, "%d event was skipped because it came too fast.",
			"%d events were skipped because they came too fast.", now.missed))
	}
	return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Events"), Actions: []kit.Action{
		{Label: kit.T("Choose events"), Key: "n", Do: func() {
			env.Prompt(kit.Prompt{
				Title: kit.T("Events to listen for"), Label: kit.T("Names"), Value: props.names, Optional: true, Yes: kit.T("Listen"),
				Hint: kit.T("Enter full names such as \"weather.changed\", or the start of a name with a dot at the end, such as " +
					"\"weather.\". Separate them with spaces. Leave it empty to listen for all events."),
				Submit: func(_ context.Context, names string) error { props.setNames(strings.TrimSpace(names)); return nil },
			})
		}},
		{Label: kit.T("Start over"), Key: "r", Do: props.heard.clear},
	}}, status, missed, kit.Table(kit.TableProps[happened]{
		Label: kit.T("Events"), Items: now.events, Key: func(e happened) string { return kit.Number(e.id) },
		Empty: kit.T("No events yet."),
		Columns: []kit.Column[happened]{
			{Title: kit.T("When"), Width: 16, Text: func(e happened) string { return short(e.GetAt()) }},
			{Title: kit.T("Extension"), Width: style.Fr(1), Text: func(e happened) string { return e.GetExtension() }},
			{Title: kit.T("Event"), Width: style.Fr(1), Text: func(e happened) string { return e.GetEvent() }},
			{Title: kit.T("Data"), Width: style.Fr(3), Quiet: true, Text: func(e happened) string {
				if e.GetPayload() == nil {
					return ""
				}
				return kit.JSON(e.GetPayload())
			}},
		},
		OnOpen: func(e happened) {
			said := "{}"
			if e.GetPayload() != nil {
				said = kit.PrettyJSON(e.GetPayload())
			}
			env.Show(e.GetName(), component.Col(component.Props{Gap: 1}, kit.Quiet(when(e.GetAt())),
				component.CodeBlock(component.CodeBlockProps{Code: said, Language: "json"})))
		},
	}))
})
