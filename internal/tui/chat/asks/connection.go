package asks

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"net/url"
	"strings"

	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/signin"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// targets returns what a prompt connects or suggests.
func targets(op *mcpv1.Operation) []string {
	all := make([]string, 0, len(op.GetTargets()))
	for _, t := range op.GetTargets() {
		all = append(all, reveal(t.GetName()))
	}
	return append(all, op.GetDisplay().GetSuggested()...)
}

// stage says how far each row is, which decides what can be done with it.
func stage(op *mcpv1.Operation) string {
	var out strings.Builder
	for _, t := range op.GetTargets() {
		fmt.Fprintln(&out, t.GetName(), t.GetState(), t.GetResolved(), t.GetConnectUrl(), len(t.GetRequired()), launches(t))
	}
	return out.String()
}

// launches names what connecting a row runs or contacts.
func launches(t *mcpv1.Target) string {
	l := t.GetLaunch()
	return fmt.Sprintf("%q %q %q %q", l.GetKind(), l.GetTarget(), l.GetCwd(), l.GetEnv())
}

// states say how a row stands, with the words for it.
var states = map[string]struct {
	mark  ui.State
	words string
}{
	"pending": {ui.Attention, "waits for you"}, "initiated": {ui.Working, "connecting"}, "connected": {ui.Good, "connected"},
	"skipped": {ui.Off, "skipped"}, "failed": {ui.Failed, "failed"}, "not_connected": {ui.Off, "not connected"},
}

// values are what the person typed for a row, by row and by name.
type values map[string]map[string]string

func (v values) with(row, name, value string) values {
	next := maps.Clone(v)
	if next == nil {
		next = values{}
	}
	env := maps.Clone(next[row])
	if env == nil {
		env = map[string]string{}
	}
	env[name] = value
	next[row] = env
	return next
}

// lacks reports whether a row needs a value the person has not given.
func (v values) lacks(t *mcpv1.Target) bool {
	for _, need := range t.GetRequired() {
		if need.GetRequired() && need.GetDefault() == "" && v[t.GetName()][need.GetName()] == "" {
			return true
		}
	}
	return false
}

// following is the row whose sign-in page the person opened last, and how often they opened one.
type following struct {
	name  string
	times int
}

// returns is the address the browser comes back to, which a prompt gives only as a part of the link.
func returns(address string) string {
	at, err := url.Parse(address)
	if err != nil {
		return ""
	}
	return at.Query().Get("redirect_uri")
}

// connection shows what the agent wants to connect: what each row runs or contacts, what it needs and how it stands. A prompt without
// rows offers servers instead.
var connection = component.New(func(c *state.Ctx, a asking) element.Node {
	l, words, low := state.Use(c, link.Current), link.Words(c), state.Use(c, thread.Current).Low
	typed, write := state.UseState(c, values(nil))
	said, say := state.UseState(c, "")
	opened, follow := state.UseState(c, following{})
	retried, retry := state.UseState(c, "") // The row that was tried again last.
	op := a.Connection
	respond := func(answer *mcpv1.RespondRequest) {
		answer.Id, answer.Session, answer.Profile, answer.RequestId = op.GetId(), a.Session, a.Profile, rand.Text()
		a.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
			_, err := mcpv1connect.NewMcpServiceClient(conn).Respond(ctx, answer)
			return link.Outcome{}, err
		})
	}
	f := face{asking: a, mark: ui.Attention, title: "Connect for the agent", into: "See everything",
		no: &choice{label: "Go on without the rest", run: func() { respond(&mcpv1.RespondRequest{Settle: true}) }}}
	var forms []func(first bool) element.Node
	for _, t := range op.GetTargets() {
		name := t.GetName()
		f.about += launches(t)
		again := retried == name && !a.give.Pending()
		row := func(status string) func() {
			return func() {
				respond(&mcpv1.RespondRequest{Answers: []*mcpv1.TargetAnswer{{Name: name, Status: status, Env: typed[name]}}})
			}
		}
		f.body = append(f.body, target(words, t, false, again))
		apart := style.Edges{}
		if len(f.whole) > 0 {
			apart.Top = 1
		}
		f.whole = append(f.whole, component.Col(component.Props{Padding: apart, FlexShrink: style.Off}, target(words, t, true, again)))
		if t.GetResolved() {
			continue
		}
		for _, need := range t.GetRequired() {
			label := reveal(cmp.Or(need.GetPrompt(), need.GetName()))
			if len(op.GetTargets()) > 1 {
				label = reveal(name) + ": " + label
			}
			// A field shows one line of its label and of what it holds by itself, so what is longer shows in full above.
			if cut, long := short(label, longest); long {
				f.body, f.whole = append(f.body, component.Text(label, inFull)), append(f.whole, component.Text(label, inFull))
				label = cut
			}
			if _, long := short(reveal(need.GetDefault()), longest); long {
				full := component.Text(reveal(need.GetName())+" is this without a value of yours: "+reveal(need.GetDefault()), inFull)
				f.body, f.whole = append(f.body, full), append(f.whole, full)
			}
			input := component.InputProps{Placeholder: need.GetDefault(), OnSubmit: func(string) {}, Key: name + " " + need.GetName(), Label: label,
				Required: need.GetRequired(), Value: state.Bind(typed[name][need.GetName()], func(v string) { write(typed.with(name, need.GetName(), v)) })}
			if need.GetSecret() {
				input.Mask = '•'
			}
			forms = append(forms, func(first bool) element.Node { input.AutoFocus = first; return component.Input(input) })
			f.into = "Fill in what it needs"
		}
		shown, _ := short(reveal(name), 24) // The row shows all of it.
		switch {
		case t.GetConnectUrl() != "":
			open := func() {
				a.give.Run(func(ctx context.Context, _ link.Conn) (link.Outcome, error) {
					if err := l.Browse(ctx, t.GetConnectUrl()); err != nil {
						return link.Outcome{Tone: link.Broke, Said: "The page did not open in a browser. " + link.Sentence(err), Next: "Open the address yourself: " + t.GetConnectUrl()}, nil
					}
					return link.Did("The page is open in your browser."), nil
				})
			}
			if t.GetSignin() != "" {
				open = func() {
					follow(following{name, opened.times + 1})
					if !a.over && !a.inside {
						a.enter(true)
					}
				}
				f.into = "Sign in to " + shown
				step := &signinv1.Step{Id: t.GetSignin(), Link: t.GetConnectUrl(), Redirect: returns(t.GetConnectUrl()), Open: opened.name == name}
				key := fmt.Sprint(name, " ", opened.times)
				forms = append(forms, func(first bool) element.Node {
					part := element.Node(signin.Follow(signin.FollowProps{Profile: a.Profile, Step: step}).Key(key))
					if first || opened.name == name {
						part = signin.Holding(part)
					}
					return part
				}, func(bool) element.Node {
					return buttons(low, false, []ui.Command{ui.Can("Stop signing in to "+shown, "", func() {
						a.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
							_, err := signinv1connect.NewSignInServiceClient(conn).Cancel(ctx, &signinv1.CancelRequest{Profile: a.Profile, Id: t.GetSignin()})
							return link.Outcome{}, err
						})
					})})
				})
			}
			f.choices = append(f.choices, choice{label: "Open the sign-in page of " + shown, run: open})
		case t.GetState() == "failed":
			f.choices = append(f.choices, choice{label: "Try " + shown + " again", grants: true, run: func() {
				if len(typed[name]) > 0 { // Values the person changed go along with a new approval.
					row("approved")()
					return
				}
				retry(name)
				a.give.Run(func(ctx context.Context, conn link.Conn) (link.Outcome, error) {
					_, err := mcpv1connect.NewMcpServiceClient(conn).Retry(ctx, &mcpv1.RetryRequest{Id: op.GetId(), Session: a.Session, Profile: a.Profile, Names: []string{name}, RequestId: rand.Text()})
					return link.Outcome{}, err
				})
			}})
		case t.GetState() == "pending":
			f.choices = append(f.choices, choice{label: "Connect " + shown, grants: true, off: typed.lacks(t), run: row("approved")})
		}
		f.choices = append(f.choices, choice{label: "Skip " + shown, run: row("skipped")})
	}
	if offer := op.GetDisplay(); offer != nil {
		f.title, f.no.label = "The agent offers to connect a server", "Go on without one"
		f.body = []element.Node{ui.Quiet("Say which one the agent should connect.")}
		for _, name := range offer.GetSuggested() {
			f.choices = append(f.choices, choice{label: "Connect " + reveal(name), run: func() { respond(&mcpv1.RespondRequest{Said: "Connect " + name}) }})
		}
		f.into, f.whole = "Or say which one", nil
		if a.inside {
			f.field = entry(entryProps{label: "Or say which one", hint: "Enter sends it", text: state.Bind(said, say), send: func(words string) {
				if a.still && strings.TrimSpace(words) != "" {
					respond(&mcpv1.RespondRequest{Said: words})
				}
			}})
		}
	}
	if len(forms) > 0 {
		f.extra = func(first bool) element.Node {
			all := make([]element.Node, len(forms))
			for i, form := range forms {
				all[i] = form(first && i == 0)
			}
			// In a window with few rows the answers stay in view and what has no room scrolls. It is the same view at every size, so what is
			// typed stays when the size changes.
			shrink, least := style.Switch(style.Off), style.Cells(0)
			if low {
				shrink, least = style.On, style.Cells(3)
			}
			return component.ScrollView(component.ScrollViewProps{Label: "What it needs", MinHeight: least, FlexShrink: shrink}, all...)
		}
	}
	return frame(f)
})

// target shows a row of a prompt. What it runs or contacts always shows, since that is what connecting it allows.
func target(words *lang.Language, t *mcpv1.Target, whole, again bool) element.Node {
	is, known := states[t.GetState()]
	if !known {
		is.words = strings.ReplaceAll(t.GetState(), "_", " ")
	}
	if again && t.GetState() == "failed" {
		is.words = "failed again"
	}
	lines := []element.Node{component.Row(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Mark(is.mark),
		component.Text(reveal(t.GetName()), style.Style{TextWrap: style.WrapChar, MinWidth: style.Zero, FlexShrink: style.On}), ui.Quiet(is.words, style.Style{FlexShrink: style.Off}))}
	// Each text gets the whole width and wraps at any character, so nothing of a long command or address is cut.
	put := func(text string, wrap style.TextWrap) {
		if text != "" {
			lines = append(lines, component.Row(component.Props{Padding: style.Edges{Left: 2}, FlexShrink: style.Off},
				ui.Quiet(reveal(text), style.Style{TextWrap: wrap, FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero})))
		}
	}
	add := func(text string) { put(text, style.WrapWord) }
	if launch := t.GetLaunch(); launch != nil && !t.GetResolved() {
		verb := "Runs "
		if launch.GetKind() == "remote" {
			verb = "Contacts "
		}
		put(verb+launch.GetTarget(), style.WrapChar)
		if launch.GetCwd() != "" {
			put("In the folder "+launch.GetCwd(), style.WrapChar)
		}
		if env := launch.GetEnv(); len(env) > 0 {
			add("Gets the variables " + strings.Join(env, ", "))
		}
	}
	add(t.GetPhase())
	add(t.GetDetail())
	add(t.GetDiscoveryError())
	if at, err := url.Parse(t.GetConnectUrl()); err == nil && at.Host != "" && !whole {
		add("Signs in at " + at.Scheme + "://" + at.Host)
	}
	add(t.GetInstructions())
	if whole {
		if t.GetSignin() == "" { // The sign-in shows its own link.
			put(t.GetConnectUrl(), style.WrapChar)
		}
		if n := len(t.GetTools()); n > 0 {
			add(words.N(n, "%s tool: %s", "%s tools: %s", words.Number(n), strings.Join(t.GetTools(), ", ")))
		}
	}
	return component.Col(component.Props{Key: t.GetName(), FlexShrink: style.Off}, lines...)
}
