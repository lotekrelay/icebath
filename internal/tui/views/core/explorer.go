package core

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/protodoc"
)

// call is a single server call.
type call struct {
	method  protoreflect.MethodDescriptor
	service string
}

// calls returns every server call, grouped by service.
func calls() []call {
	var all []call
	for _, service := range kit.Services() {
		for i := range service.Methods().Len() {
			all = append(all, call{method: service.Methods().Get(i), service: serviceName(service)})
		}
	}
	return all
}

// serviceName returns a service's name without its package.
func serviceName(service protoreflect.ServiceDescriptor) string {
	return string(service.Name())
}

// explorer lists every server call with its description from the protocol. Enter opens the call with a form for its request. The
// view's argument is a service or call name that starts the search.
func explorer(arg string) element.Node {
	return explorerView(arg)
}

var explorerView = component.New(func(c *state.Ctx, arg string) element.Node {
	env := kit.Use(c)
	all := state.UseMemo(c, calls, state.OnMount)
	open := func(k call) {
		env.Push(k.service+"."+string(k.method.Name()), caller(k))
	}
	var query state.Prop[string]
	if arg != "" {
		query = state.Default(arg)
	}
	return kit.Body(kit.BodyProps{
		About: kit.T("Every call that the server answers. Most calls are easier to use from their own view, but this view lists all of them."),
	},
		component.List(component.ListProps[call]{
			Collection: component.Collection[call]{
				Props:      component.Props{Label: kit.T("Calls"), AutoFocus: true, Style: kit.Fill},
				Items:      all,
				ItemKey:    func(k call) string { return string(k.method.FullName()) },
				ItemText:   func(k call) string { return k.service + " " + string(k.method.Name()) + " " + protodoc.For(k.method) },
				Filter:     component.Filter{Show: true, Query: query, Placeholder: kit.N(len(all), "Find in %d call", "Find in %d calls", len(all))},
				OnActivate: func(e component.Entry[call]) { open(e.Item) },
			},
			Group: func(k call) string { return k.service },
			Render: func(e component.Entry[call]) element.Node {
				return component.Row(component.Props{Gap: 2},
					component.Text(string(e.Item.method.Name()), style.Style{Width: 22, FlexShrink: style.Off, TextWrap: style.WrapTruncate}),
					kit.Badge(kindOf(e.Item.method), style.Neutral),
					kit.Quiet(oneLine(protodoc.For(e.Item.method))),
				)
			},
		}),
	)
})

// kindOf returns a short label for a method's kind.
func kindOf(m protoreflect.MethodDescriptor) string {
	switch {
	case m.IsStreamingClient() && m.IsStreamingServer():
		return kit.T("two-way stream")
	case m.IsStreamingClient():
		return kit.T("upload")
	case m.IsStreamingServer():
		return kit.T("stream")
	case kit.Long(m):
		return kit.T("long")
	case kit.Repeats(m) == "reads":
		return kit.T("reads")
	}
	return ""
}

// caller is the page for a single call: its description, a form for its request, and its answers.
var caller = component.New(func(c *state.Ctx, k call) element.Node {
	env := kit.Use(c)
	answers, setAnswers := state.UseState(c, []proto.Message(nil))
	request := state.UseMemo(c, func() proto.Message {
		m := kit.NewMessage(k.method.Input())
		if m == nil {
			return nil
		}
		// A call about a session starts with the chat's session.
		session := env.Session()
		for _, name := range []protoreflect.Name{"session_id", "session"} {
			if fd := m.ProtoReflect().Descriptor().Fields().ByName(name); fd != nil && fd.Kind() == protoreflect.StringKind && !fd.IsList() {
				m.ProtoReflect().Set(fd, protoreflect.ValueOfString(session.ID))
			}
		}
		return m
	}, state.OnMount)
	if request == nil {
		return kit.Body(kit.BodyProps{}, kit.Banner(style.Warning, kit.T("This program does not recognize this call's request.")))
	}
	if k.method.IsStreamingClient() {
		return kit.Body(kit.BodyProps{About: protodoc.For(k.method), Scroll: true},
			kit.Banner(style.Neutral, kit.T("This call takes a stream of requests, so you can only make it from its own view: an upload, a voice conversation, or offering this computer to an agent.")),
			kit.Facts(kit.Fact{Label: kit.T("Route"), Value: kit.Procedure(k.method)}),
		)
	}
	send := func(ctx context.Context, filled proto.Message) error {
		var got []proto.Message
		setAnswers(nil)
		return env.Call(ctx, k.method, filled, func(answer proto.Message) {
			got = append(got, answer)
			if len(got) > 200 {
				got = got[len(got)-200:]
			}
			setAnswers(append([]proto.Message(nil), got...))
		})
	}
	shown := make([]element.Node, 0, len(answers))
	for i := len(answers) - 1; i >= 0 && i >= len(answers)-50; i-- {
		shown = append(shown, kit.Panel(kit.T("Answer %d", i+1), kit.Detail(kit.DetailProps{Message: answers[i], Empty: len(answers) == 1})))
	}
	return kit.Body(kit.BodyProps{About: protodoc.For(k.method), Scroll: true},
		kit.Facts(
			kit.Fact{Label: kit.T("Route"), Value: kit.Procedure(k.method)},
			kit.Fact{Label: kit.T("Kind"), Value: kindOf(k.method)},
		),
		kit.Form(kit.FormProps{Message: request, Profile: true, Yes: kit.T("Call"), OnSubmit: send}),
		element.Fragment(shown...),
	)
})

// oneLine returns text as a single line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
