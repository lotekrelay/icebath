package link

import (
	"cmp"
	"context"
	"strings"
	"sync"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
)

// changes is what the newest settings request of an action asked for. The refusal of a change that needs the person's consent names neither
// the setting nor the value, and the question says both.
type changes struct {
	mu      sync.Mutex
	profile string
	values  []*configv1.KeyValue
}

type changesKey struct{}

// watched returns conn as the calls of an action use it, which notes the settings requests for its question.
func watched(ctx context.Context, conn Conn) Conn {
	noted, ok := ctx.Value(changesKey{}).(*changes)
	if !ok {
		return conn
	}
	return connect.NewClient(through{conn}, func(next connect.ClientFunc) connect.ClientFunc {
		return func(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
			stream, err := next(ctx, spec)
			if err != nil || !strings.HasPrefix(spec.Procedure, "/"+configv1connect.ConfigServiceName+"/") {
				return stream, err
			}
			return noting{stream, noted}, nil
		}
	})
}

// through makes the calls of one connection on another.
type through struct{ conn Conn }

func (t through) NewClientStream(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
	return t.conn.CallClientStream(ctx, spec)
}

type noting struct {
	connect.ClientStream
	noted *changes
}

func (n noting) Send(message any) error {
	n.noted.note(message)
	return n.ClientStream.Send(message)
}

func (n *changes) note(message any) {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch ask := message.(type) {
	case *configv1.SetAllRequest:
		n.profile, n.values = ask.GetProfile(), ask.GetValues()
	case *configv1.SetRequest:
		n.profile, n.values = ask.GetProfile(), []*configv1.KeyValue{{Key: ask.GetKey(), Value: ask.GetValue()}}
	case *configv1.PutRequest:
		n.profile, n.values = ask.GetProfile(), []*configv1.KeyValue{{Key: ask.GetKey(), Value: ask.GetValue()}}
	case *configv1.UnsetRequest:
		n.profile, n.values = ask.GetProfile(), []*configv1.KeyValue{{Key: ask.GetKey(), Value: "null"}}
	}
}

// question returns what the person confirms after the server refused a change without their consent: the setting by its title, the server's
// text about the change, and an answer that names it. said is the sentence of the refusal, which stands alone when the action changed the
// setting through another service.
func (n *changes) question(ctx context.Context, conn Conn, said string) *Question {
	n.mu.Lock()
	profile, values := n.profile, n.values
	n.mu.Unlock()
	q := &Question{Title: "Change this?", Text: said, Yes: "Change it", Danger: true}
	settings := configv1connect.NewConfigServiceClient(conn)
	for _, value := range values {
		got, err := settings.Get(ctx, &configv1.GetRequest{Profile: profile, Key: value.GetKey()})
		if err != nil {
			continue // A table's entry that is not there yet has no title.
		}
		x := got.GetSetting()
		text := strings.TrimSpace(x.GetConsent())
		if len(values) > 1 && (text == "" || !strings.HasPrefix(said, text)) {
			continue // Another of the values is the one that needs it.
		}
		q.Yes = answer(x, value.GetValue())
		q.Title, q.Text = q.Yes+": "+titled(ctx, settings, profile, x)+"?", cmp.Or(text, said)
		return q
	}
	return q
}

// answer names the change a value makes to a setting.
func answer(x *configv1.Setting, text string) string {
	value, err := icebath.DecodeValue(text)
	if err != nil {
		return "Change it"
	}
	if x.GetKind() != configv1.Kind_KIND_TOGGLE {
		if value == nil {
			return "Remove"
		}
		return "Change it"
	}
	if value == nil {
		value, _ = icebath.DecodeValue(x.GetDefaultValue())
	}
	switch value {
	case true:
		return "Turn on"
	case false:
		return "Turn off"
	}
	return "Change it"
}

// titled names a setting with its section, since many have a title such as "Enabled".
func titled(ctx context.Context, settings configv1connect.ConfigServiceClient, profile string, x *configv1.Setting) string {
	all, err := settings.List(ctx, &configv1.ListRequest{Profile: profile, Bare: true})
	if err != nil {
		return x.GetTitle()
	}
	for _, section := range all.GetSections() {
		if section.GetKey() == cmp.Or(x.GetPlace(), x.GetSection()) {
			return section.GetTitle() + ", " + x.GetTitle()
		}
	}
	return x.GetTitle()
}
