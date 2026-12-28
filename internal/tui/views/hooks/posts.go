package hooks

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/google/uuid"

	hooksv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/hooks/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// postKey identifies an outgoing webhook.
func postKey(w *hooksv1.Webhook) string { return w.GetKey() }

// postsTab is the outgoing webhook table.
var postsTab = component.New(func(c *state.Ctx, props listingProps) element.Node {
	r := props.listed
	start := ""
	if props.at.Tab == tabPosts && props.at.Name != "" {
		for _, w := range r.GetWebhooks() {
			if name := props.at.Name; name == w.GetKey() || name == w.GetName() || name == w.GetUrl() {
				start = w.GetKey()
				break
			}
		}
	}
	selected, _ := useRow(c, start, r.GetWebhooks(), postKey)
	open := func(title, key, mode string) {
		props.env.Push(title, postPage(postPageProps{desk: props.desk, key: key, mode: mode}))
	}
	return kit.Body(kit.BodyProps{Plain: true, About: kit.T("icebath posts its events to these addresses."), Actions: []kit.Action{
		{Label: kit.T("New webhook"), Key: "a", Primary: true, Do: func() { open(kit.T("New webhook"), "", modeNew) }},
		{Label: kit.T("Incoming webhooks"), Key: "i", Do: func() { props.env.Open("webhooks", profileArg(props.profile)) }},
		props.again(),
	}},
		kit.Table(kit.TableProps[*hooksv1.Webhook]{
			Label: kit.T("Webhooks"), Items: r.GetWebhooks(), Key: postKey, Selected: selected, Filter: len(r.GetWebhooks()) > 8,
			Empty: kit.T("There are no outgoing webhooks. Add a webhook to send icebath's events to another service."),
			Columns: []kit.Column[*hooksv1.Webhook]{
				{Title: kit.T("State"), Width: 12, Text: (*hooksv1.Webhook).GetState, Tone: postTone},
				{Title: kit.T("Webhook"), Width: style.Fr(3), Text: (*hooksv1.Webhook).GetLabel},
				{Title: kit.T("Events"), Width: style.Fr(3), Text: func(w *hooksv1.Webhook) string { return titles(r, w.GetEvents()) }},
				{Title: kit.T("Tools"), Width: style.Fr(2), Text: (*hooksv1.Webhook).GetMatcherWords, Quiet: true},
			},
			OnOpen: func(w *hooksv1.Webhook) { open(w.GetLabel(), w.GetKey(), modeShow) },
			Actions: func(w *hooksv1.Webhook) []kit.Action {
				return postActions(props.desk, r, w, func() { open(w.GetLabel(), w.GetKey(), modeEdit) }, nil)
			},
		}),
	)
})

// profileArg returns the argument that opens a view in a profile. The argument is empty when profile is empty, which means the window's
// profile.
func profileArg(profile string) string {
	if profile == "" {
		return ""
	}
	return "@" + profile
}

// postTone returns the tone for a webhook's state.
func postTone(w *hooksv1.Webhook) style.Tone {
	switch {
	case w.GetPaused():
		return style.Danger
	case w.GetSigned():
		return style.Success
	}
	return style.Warning
}

// postActions returns the actions for an outgoing webhook. The function edit opens its editor, and leave is called after the webhook is
// removed.
func postActions(d desk, r *hooksv1.ListResponse, w *hooksv1.Webhook, edit, leave func()) []kit.Action {
	return []kit.Action{
		{Label: kit.T("Test"), Key: "t", Do: func() { testPost(d, r, w) }},
		{Label: kit.T("Edit"), Key: "e", Do: edit},
		{Label: kit.T("Remove"), Key: "d", Tone: style.Danger,
			Confirm: kit.T("Remove the webhook %s? icebath stops posting events to it, and its secret is deleted.", w.GetLabel()),
			Run: func(ctx context.Context) error {
				answer, err := d.hooks().RemoveWebhook(ctx, &hooksv1.RemoveWebhookRequest{
					Profile: d.profile, Key: w.GetKey(), RequestId: uuid.NewString(),
				})
				if err == nil && leave != nil {
					leave()
				}
				return d.changed(kit.T("Webhook removed"), answer, err)
			}},
	}
}

// testPost posts a sample event to a webhook and shows the result.
func testPost(d desk, r *hooksv1.ListResponse, w *hooksv1.Webhook) {
	title := kit.T("Test %s", w.GetLabel())
	test := func(ctx context.Context, event string) error {
		answer, err := d.hooks().TestWebhook(ctx, &hooksv1.TestWebhookRequest{
			Profile: d.profile, Key: w.GetKey(), Event: event, RequestId: uuid.NewString(),
		})
		if err != nil {
			return err
		}
		tone := style.Danger
		if answer.GetOk() {
			tone = style.Success
		} else if answer.GetPaused() {
			tone = style.Warning
		}
		d.env.Show(title, kit.Facts(kit.Fact{Label: kit.T("Result"), Value: answer.GetSaid(), Tone: tone},
			kit.Fact{Label: kit.T("HTTP status"), Value: numberText(answer.GetStatus())}))
		return nil
	}
	if len(w.GetEvents()) < 2 {
		d.env.Go(title, func(ctx context.Context) error { return test(ctx, "") })
		return
	}
	events := make([]kit.Choice, len(w.GetEvents()))
	for i, e := range w.GetEvents() {
		events[i] = kit.Choice{Value: e, Label: pointOf(r, e).GetTitle(), About: e}
	}
	d.env.Choose(kit.Choosing{Title: kit.T("Which event should the sample use?"), Options: events, Pick: test})
}

// postPageProps are the props for postPage.
type postPageProps struct {
	desk
	key  string // Webhook key. Empty means a new webhook.
	mode string
}

// postPage is an outgoing webhook's page. It follows the webhook, updates when it changes and also shows its editor.
var postPage = component.New(func(c *state.Ctx, props postPageProps) element.Node {
	at, goTo := state.UseState(c, props)
	leave := func() { props.env.Back() }
	show := func(key string) { goTo(postPageProps{key: key}) }
	return kit.Load(useHooks(c, props.desk), func(r *hooksv1.ListResponse) element.Node {
		if at.mode == modeNew {
			return postEditor(postEditorProps{desk: props.desk, listed: r, done: show, cancel: leave})
		}
		i := slices.IndexFunc(r.GetWebhooks(), func(w *hooksv1.Webhook) bool { return w.GetKey() == at.key })
		if i < 0 {
			return kit.Empty(kit.T("This webhook was removed."), kit.Action{Label: kit.T("Back"), Do: leave})
		}
		w := r.GetWebhooks()[i]
		if at.mode == modeEdit {
			cancel := func() { show(at.key) }
			if props.mode == modeEdit {
				cancel = leave
			}
			return postEditor(postEditorProps{desk: props.desk, listed: r, webhook: w, done: show, cancel: cancel})
		}
		signed := kit.T("No")
		if w.GetSigned() {
			signed = kit.T("Yes, with its secret.")
			if w.GetSecretEnv() != "" {
				signed = kit.T("Yes, with the secret in the variable %s.", w.GetSecretEnv())
			}
		}
		paused := ""
		if w.GetPaused() {
			paused = kit.T("Nothing is posted, because %s.", w.GetPausedBy())
		}
		edit := func() { goTo(postPageProps{key: at.key, mode: modeEdit}) }
		return kit.Body(kit.BodyProps{Group: kit.T("This webhook"), Actions: postActions(props.desk, r, w, edit, leave)}, scroll(
			component.Row(component.Props{Gap: 1}, kit.Strong(w.GetLabel()), kit.Badge(w.GetState(), postTone(w))),
			kit.Facts(
				kit.Fact{Label: kit.T("Paused"), Value: paused, Tone: style.Danger},
				kit.Fact{Label: kit.T("Address"), Value: w.GetUrl()},
				kit.Fact{Label: kit.T("Events"), Value: titles(r, w.GetEvents())},
				kit.Fact{Label: kit.T("Never happen"), Value: titles(r, w.GetUnfired()), Tone: style.Warning,
					Hint: kit.T("Nothing in this version of icebath causes these events.")},
				kit.Fact{Label: kit.T("Tools"), Value: w.GetMatcherWords(), Hint: w.GetMatcher()},
				kit.Fact{Label: kit.T("Signed"), Value: signed},
				kit.Fact{Label: kit.T("Timeout"), Value: seconds(w.GetTimeout())},
				kit.Fact{Label: kit.T("Settings key"), Value: w.GetKey()},
			),
		))
	})
})

// Ways for a webhook to sign its posts, in the editor.
const (
	signKeep     = "keep"     // With the current secret
	signSecret   = "secret"   // With a secret that the user types
	signVariable = "variable" // With the secret in an environment variable
	signNot      = ""         // Not signed
)

// postDraft is the editor's draft for an outgoing webhook.
type postDraft struct {
	URL, Name, Matcher, Timeout string
	Events                      []string
	Sign                        string // signKeep, signSecret, signVariable or signNot
	Secret, Variable            string
}

// draftOfPost returns a draft with a webhook's current values.
func draftOfPost(w *hooksv1.Webhook) postDraft {
	d := postDraft{URL: w.GetUrl(), Name: w.GetName(), Matcher: w.GetMatcher(), Timeout: numberText(w.GetTimeout()),
		Events: slices.Clone(w.GetEvents()), Variable: w.GetSecretEnv()}
	switch {
	case w.GetSecretEnv() != "":
		d.Sign = signVariable
	case w.GetSigned():
		d.Sign = signKeep
	}
	return d
}

// check returns an error when the draft is missing the secret or the variable for signing.
func (d postDraft) check() error {
	switch {
	case d.Sign == signSecret && strings.TrimSpace(d.Secret) == "":
		return errors.New(kit.T("Enter the secret for signing the events."))
	case d.Sign == signVariable && strings.TrimSpace(d.Variable) == "":
		return errors.New(kit.T("Enter the name of the variable that contains the secret."))
	}
	return nil
}

// add returns the request that adds the webhook d. The tool pattern is included only when tool is true, which means that one of the
// events is a tool call.
func (d postDraft) add(tool bool) (*hooksv1.AddWebhookRequest, error) {
	timeout, err := whole(kit.T("Timeout"), d.Timeout)
	if err != nil {
		return nil, err
	}
	if err := d.check(); err != nil {
		return nil, err
	}
	out := &hooksv1.AddWebhookRequest{Url: d.URL, Events: d.Events, Name: d.Name, Timeout: timeout}
	if tool {
		out.Matcher = d.Matcher
	}
	switch d.Sign {
	case signSecret:
		out.Secret = d.Secret
	case signVariable:
		out.SecretEnv = d.Variable
	}
	return out, nil
}

// edit returns the request that changes the webhook was into the webhook d. Its field list is empty when nothing is different.
func (d postDraft) edit(was postDraft, tool bool) (*hooksv1.EditWebhookRequest, error) {
	timeout, err := whole(kit.T("Timeout"), d.Timeout)
	if err != nil {
		return nil, err
	}
	if err := d.check(); err != nil {
		return nil, err
	}
	if !tool {
		d.Matcher = ""
	}
	out := &hooksv1.EditWebhookRequest{Url: d.URL, Events: d.Events, Name: d.Name, Matcher: d.Matcher, Timeout: timeout}
	field := func(name string, differs bool) {
		if differs {
			out.Fields = append(out.Fields, name)
		}
	}
	field("url", d.URL != was.URL)
	field("events", !slices.Equal(d.Events, was.Events))
	field("name", d.Name != was.Name)
	field("matcher", d.Matcher != was.Matcher)
	field("timeout", strings.TrimSpace(d.Timeout) != was.Timeout)
	// The variable has priority over a stored secret, so choosing one of the two removes the other.
	switch d.Sign {
	case signSecret:
		out.Secret = d.Secret
		field("secret", true)
		field("secret_env", was.Variable != "")
	case signVariable:
		out.SecretEnv = d.Variable
		field("secret_env", d.Variable != was.Variable)
		field("secret", was.Sign == signKeep)
	case signNot:
		field("secret", was.Sign != signNot)
		field("secret_env", was.Variable != "")
	}
	return out, nil
}

// postEditorProps are the props for postEditor.
type postEditorProps struct {
	desk
	listed  *hooksv1.ListResponse
	webhook *hooksv1.Webhook // Webhook to change. Nil creates a new webhook.
	done    func(key string) // Called with the webhook's key after a save
	cancel  func()           // Called to leave without saving
}

// postEditor creates or changes an outgoing webhook.
var postEditor = component.New(func(c *state.Ctx, props postEditorProps) element.Node {
	was := state.UseMemo(c, func() postDraft { return draftOfPost(props.webhook) }, state.OnMount)
	draft := state.UseBinding(c, state.Default(was))
	saves := useSaving(c)
	r, d := props.listed, draft.Get()
	tool := slices.ContainsFunc(d.Events, func(e string) bool { return pointOf(r, e).GetTool() })
	key := state.UseMemo(c, func() *string { return new(string) }, state.OnMount)

	save := func() {
		saves.run(func(ctx context.Context) error {
			*key = props.webhook.GetKey()
			if props.webhook == nil {
				request, err := d.add(tool)
				if err != nil {
					return err
				}
				request.Profile, request.RequestId = props.profile, uuid.NewString()
				answer, err := props.hooks().AddWebhook(ctx, request)
				*key = answer.GetKey()
				return props.changed(kit.T("Webhook added"), answer, err)
			}
			request, err := d.edit(was, tool)
			if err != nil || len(request.GetFields()) == 0 {
				return err
			}
			request.Profile, request.Key, request.RequestId = props.profile, *key, uuid.NewString()
			answer, err := props.hooks().EditWebhook(ctx, request)
			return props.changed(kit.T("Webhook changed"), answer, err)
		}, func() { props.done(*key) })
	}
	f := form[postDraft]{desk: props.desk, draft: draft}
	events := make([]kit.Choice, len(r.GetDescribed()))
	for i, p := range r.GetDescribed() {
		events[i] = kit.Choice{Value: p.GetName(), Label: p.GetTitle(), Group: p.GetGroup()}
	}
	signs := []kit.Choice{{Value: signNot, Label: kit.T("Not signed")}, {Value: signSecret, Label: kit.T("With a new secret")},
		{Value: signVariable, Label: kit.T("With a secret in a variable")}}
	if was.Sign == signKeep {
		signs = slices.Insert(signs, 0, kit.Choice{Value: signKeep, Label: kit.T("With the current secret")})
	}
	var tools, matched, secret element.Node
	if tool {
		tools = matcherField(f, func(d *postDraft) *string { return &d.Matcher })
		matched = matchNote(matchProps{desk: props.desk, pattern: d.Matcher})
	}
	switch d.Sign {
	case signSecret:
		secret = f.secret(kit.T("Secret"), kit.T("The receiver uses it to check that a post comes from icebath."),
			func(d *postDraft) *string { return &d.Secret })
	case signVariable:
		secret = f.text(kit.T("Variable"), kit.T("The name of an environment variable in the profile. Nothing is posted until the variable is set."),
			"HOOK_SECRET", func(d *postDraft) *string { return &d.Variable })
	}
	dirty := !reflect.DeepEqual(d, was)
	return kit.Body(kit.BodyProps{Group: kit.T("Webhook editor"), Actions: saves.actions(kit.T("Save"), dirty, save, props.cancel)},
		saves.status(),
		scroll(
			f.text(kit.T("Address"), kit.T("icebath posts the events to this address."), "https://example.com/hook",
				func(d *postDraft) *string { return &d.URL }),
			f.text(kit.T("Name"), kit.T("If you leave it empty, the webhook's address is shown instead."), "", func(d *postDraft) *string { return &d.Name }),
			f.several(kit.T("Events"), kit.T("The events to post."), func(d *postDraft) *[]string { return &d.Events }, events...),
			tools, matched,
			f.choose(kit.T("Signature"), kit.T("Lets the receiver check that a post comes from icebath."),
				func(d *postDraft) *string { return &d.Sign }, signs...),
			secret,
			f.text(kit.T("Timeout"), kit.T("The number of seconds to wait for an answer. Leave it empty for the default."), "10",
				func(d *postDraft) *string { return &d.Timeout }),
		),
	)
})
