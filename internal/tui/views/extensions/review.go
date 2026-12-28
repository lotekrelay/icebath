package extensions

import (
	"context"
	"strings"
	"sync"

	"github.com/google/uuid"

	extensionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/extensions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// waiting is the content that the server has fetched for a review and keeps until it is installed or cancelled. It is safe to use
// from any goroutine.
type waiting[R interface{ GetToken() string }] struct {
	cancel func(token string) // Tells the server to discard the fetched content

	mu    sync.Mutex
	value R
	have  bool // value is set
	taken bool // The install is running or has finished
	left  bool // The page is not shown because it was closed or another view covers it
	busy  int  // Number of loads in progress
}

// fetch loads the content to review, or returns it if it is already loaded. If the user leaves before a load finishes, the load
// still finishes, but its result is discarded.
func (w *waiting[R]) fetch(ctx, life context.Context, load func(ctx context.Context) (R, error)) (R, error) {
	w.mu.Lock()
	if w.taken || w.have {
		defer w.mu.Unlock()
		return w.value, nil
	}
	w.left = false
	w.busy++
	w.mu.Unlock()
	type answer struct {
		value R
		err   error
	}
	got := make(chan answer, 1)
	go func() {
		value, err := load(life)
		w.put(value, err == nil, ctx.Err() != nil)
		got <- answer{value, err}
	}()
	select {
	case a := <-got:
		return a.value, a.err
	case <-ctx.Done():
		var none R
		return none, ctx.Err()
	}
}

// put ends a load, and keeps its result unless the page no longer needs it.
func (w *waiting[R]) put(value R, ok, late bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.busy--
	switch {
	case !ok:
	case late || w.left || w.taken || w.have:
		go w.cancel(value.GetToken())
	default:
		w.value, w.have = value, true
	}
}

// enter records that the page is shown, and reports whether its content was discarded while it was hidden and must be fetched
// again.
func (w *waiting[R]) enter() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	again := w.left && !w.have && !w.taken && w.busy == 0
	w.left = false
	return again
}

// take records that the install has started, so that leaving the page does not cancel the review.
func (w *waiting[R]) take() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.taken = true
}

// give records that the install has failed, so that the fetched content is available for another try.
func (w *waiting[R]) give() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.taken = false
	if w.left && w.have {
		w.have = false
		go w.cancel(w.value.GetToken())
	}
}

// leave records that the page is not shown, and discards the fetched content unless it is being installed.
func (w *waiting[R]) leave() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.left = true
	if w.have && !w.taken {
		w.have = false
		go w.cancel(w.value.GetToken())
	}
}

// inspecting returns a function that loads the review of a source.
func inspecting(d desk, source, ref string) func(ctx context.Context) (*extensionsv1.Review, error) {
	return func(ctx context.Context) (*extensionsv1.Review, error) {
		return d.api().Inspect(ctx, &extensionsv1.InspectRequest{Profile: d.profile, Source: strings.TrimSpace(source),
			Ref: strings.TrimSpace(ref), RequestId: uuid.NewString()})
	}
}

// useHeld discards the fetched content when the review page closes or another view covers it, and fetches it again when the page
// comes back.
func useHeld[R interface{ GetToken() string }](c *state.Ctx, held *waiting[R], reload func()) {
	state.UseEffect(c, func() state.Cleanup {
		if held.enter() {
			reload()
		}
		return held.leave
	}, state.OnMount)
}

type reviewProps struct {
	desk
	load  func(ctx context.Context) (*extensionsv1.Review, error) // Fetches the review
	leave func()                                                  // Closes the page
}

// reviewPage shows an extension's details and requested permissions before an install or an update, asks for the values it needs,
// and installs it. Closing the page before the install cancels the review.
var reviewPage = component.New(func(c *state.Ctx, props reviewProps) element.Node {
	d := props.desk
	held := state.UseMemo(c, func() *waiting[*extensionsv1.Review] {
		return &waiting[*extensionsv1.Review]{cancel: func(token string) {
			_, err := d.api().Cancel(d.env.Life(), &extensionsv1.CancelRequest{Profile: d.profile, Token: token})
			d.env.Fail(kit.T("Cancel the review"), err)
		}}
	}, state.OnMount)
	review := kit.UseQuery(c, func(ctx context.Context) (*extensionsv1.Review, error) {
		return held.fetch(ctx, d.env.Life(), props.load)
	})
	useHeld(c, held, review.Reload)
	done, setDone := state.UseState(c, (*extensionsv1.InstallResponse)(nil))
	if done != nil {
		return installedPage(installedPageProps{desk: d, answer: done, leave: props.leave})
	}
	if !review.Loaded && review.Err == nil {
		return kit.Loading(kit.T("Fetching and checking the extension. Nothing is installed yet."))
	}
	return kit.Load(review, func(r *extensionsv1.Review) element.Node {
		return reviewBody(reviewBodyProps{desk: d, review: r, held: held, loading: review.Pending, done: setDone, leave: props.leave})
	})
})

type reviewBodyProps struct {
	desk
	review  *extensionsv1.Review
	held    *waiting[*extensionsv1.Review]
	loading bool // The review is loading again
	done    func(*extensionsv1.InstallResponse)
	leave   func()
}

// reviewBody is the review's content, with fields for the values that the extension needs.
var reviewBody = component.New(func(c *state.Ctx, props reviewBodyProps) element.Node {
	d, r := props.desk, props.review
	values, setValues := state.UseState(c, map[string]string{})
	busy, setBusy := state.UseState(c, false)
	title, yes := kit.T("Install %s", r.GetTitle()), kit.T("Install")
	if r.GetReplaces() {
		title, yes = kit.T("Update %s", r.GetTitle()), kit.T("Update")
	}
	install := func() {
		props.held.take()
		setBusy(true)
		d.env.Task(kit.Task{Title: title, Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Installing the reviewed files"), 0, 0)
			if r.GetBuilds() {
				log.Quiet(kit.T("The code is compiled on the server's computer, which can take a few minutes."))
			}
			answer, err := d.api().Install(ctx, &extensionsv1.InstallRequest{Profile: d.profile, Token: r.GetToken(),
				Values: filled(values), Anyway: r.GetDangerous(), RequestId: uuid.NewString()})
			if err != nil {
				return err
			}
			log.Say(style.Success, kit.T("%s %s is installed.", answer.GetExtension().GetTitle(), answer.GetExtension().GetVersion()))
			for _, l := range activated(answer.GetActivation()) {
				log.Say(l.tone, l.said)
			}
			props.done(answer)
			return nil
		}, Done: func(err error) {
			setBusy(false)
			if err != nil {
				props.held.give()
			}
		}})
	}
	act := kit.Action{Label: yes, Key: "i", Primary: true, Disabled: busy || props.loading, Do: install}
	if r.GetDangerous() {
		act.Label, act.Tone = kit.T("%s anyway", yes), style.Danger
		act.Confirm = kit.T("The security scan found something dangerous in %s. It can harm this computer and read your data. Continue "+
			"only if you have read the findings and trust its author.", r.GetTitle())
	}
	return kit.Body(kit.BodyProps{Group: title, Actions: []kit.Action{act,
		{Label: kit.T("Cancel"), Key: "x", Disabled: busy, Do: props.leave}}},
		scroll(append(reviewParts(r), needs(r.GetMissing(), values, setValues))...))
})

// filled returns the values that the user entered.
func filled(values map[string]string) map[string]string {
	out := map[string]string{}
	for name, value := range values {
		if value != "" {
			out[name] = value
		}
	}
	return out
}

// reviewParts shows an extension's details before the install, with the most important ones first.
func reviewParts(r *extensionsv1.Review) []element.Node {
	var danger, report element.Node
	switch {
	case r.GetDangerous():
		danger = kit.Banner(style.Danger, kit.T("The security scan found something dangerous. Read the findings before you continue."))
	case r.GetCaution():
		danger = kit.Banner(style.Warning, kit.T("The security scan found possible problems. Read the findings before you continue."))
	}
	if r.GetReport() != "" {
		report = component.Text(r.GetReport())
	}
	var wider, replaces, about element.Node
	if r.GetWidened() {
		wider = kit.Banner(style.Warning, kit.T("This version requests more permissions than the installed version."))
	}
	if r.GetReplaces() {
		replaces = kit.Quiet(kit.T("It replaces the installed version %s.", kit.Or(r.GetReplacedVersion(), "-")))
	}
	if r.GetDescription() != "" {
		about = component.Text(r.GetDescription())
	}
	grants := bullets(r.GetGrants())
	if grants == nil {
		grants = kit.Quiet(kit.T("It does not request any permissions."))
	}
	return []element.Node{
		component.Row(component.Props{Gap: 1}, kit.Strong(r.GetTitle()), kit.Quiet(r.GetVersion()),
			kit.Badge(kit.Humanize(r.GetTier()), style.Primary)),
		danger, wider, replaces, about,
		kit.Section(kit.T("Requested permissions"), grants),
		sectionOf(kit.T("Security scan"), report),
		sectionOf(kit.T("Notes"), bullets(r.GetNotes())),
		kit.Section(kit.T("Details"), kit.Facts(
			kit.Fact{Label: kit.T("Runs as"), Value: runtimeWords(r.GetRuntime())},
			kit.Fact{Label: kit.T("Compiled here"), Value: yes(r.GetBuilds()),
				Hint: kit.T("Go code is compiled on the server's computer during the install.")},
			kit.Fact{Label: kit.T("Source"), Value: sourceWords(r.GetSource())},
			kit.Fact{Label: kit.T("Address"), Value: r.GetUrl()},
			kit.Fact{Label: kit.T("Commit"), Value: r.GetCommit()},
			kit.Fact{Label: kit.T("Author"), Value: r.GetAuthor()},
			kit.Fact{Label: kit.T("License"), Value: r.GetLicense()},
			kit.Fact{Label: kit.T("Tags"), Value: list(r.GetTags())},
			kit.Fact{Label: kit.T("Works well with"), Value: list(r.GetWorks())},
			kit.Fact{Label: kit.T("Agent Plugins format"), Value: yes(r.GetPortable())},
			kit.Fact{Label: kit.T("Name"), Value: r.GetName()},
		)),
	}
}

// needs shows a field for each unset value that an extension needs, or returns nil if every value is set.
func needs(missing []*extensionsv1.Need, values map[string]string, set func(map[string]string)) element.Node {
	if len(missing) == 0 {
		return nil
	}
	fields := []element.Node{kit.Quiet(kit.T("The values are saved in the profile's keys file. You can leave a value empty and set it " +
		"later."))}
	for _, n := range missing {
		hint := n.GetDescription()
		if n.GetUrl() != "" {
			hint = strings.TrimSpace(hint + " " + kit.T("Get it at %s.", n.GetUrl()))
		}
		in := component.InputProps{TextField: component.TextField{Field: component.Field[string]{
			Props: component.Props{Key: n.GetName(), Label: n.GetName()}, Hint: hint,
			Value: state.Bind(values[n.GetName()], func(next string) {
				all := map[string]string{}
				for name, value := range values {
					all[name] = value
				}
				all[n.GetName()] = next
				set(all)
			}),
		}}}
		if n.GetSecret() {
			in.Mask = '•'
		}
		fields = append(fields, component.Input(in))
	}
	return kit.Section(kit.T("Required values"), component.Col(component.Props{Gap: 1}, fields...))
}

type installedPageProps struct {
	desk
	answer *extensionsv1.InstallResponse
	leave  func()
}

// installedPage shows an extension's status after the install, and the next steps.
var installedPage = component.New(func(c *state.Ctx, props installedPageProps) element.Node {
	d, e := props.desk, props.answer.GetExtension()
	now := lines(activated(props.answer.GetActivation()))
	if now == nil {
		now = kit.Quiet(kit.T("The extension is not in use yet."))
	}
	return kit.Body(kit.BodyProps{Actions: []kit.Action{
		{Label: kit.T("Show extension"), Key: "o", Primary: true, Do: func() { d.open("extensions", "show "+e.GetName()) }},
		{Label: kit.T("Settings"), Key: "s", Hidden: e.GetSettings() == "", Do: func() { d.open(kit.SettingsView, e.GetSettings()) }},
		{Label: kit.T("Close"), Key: "x", Do: props.leave},
	}},
		kit.Banner(severityOf(e), kit.T("%s %s is installed. State: %s.", e.GetTitle(), e.GetVersion(), standing(e))),
		scroll(kit.Section(kit.T("Current status"), now)))
})

// severityOf returns the tone for an extension's state after an install. A neutral state counts as a success.
func severityOf(e *extensionsv1.Extension) style.Tone {
	if tone := severity(e.GetSeverity()); tone != style.Neutral {
		return tone
	}
	return style.Success
}
