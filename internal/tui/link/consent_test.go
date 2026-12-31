package link

import (
	"context"
	"io"
	"testing"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
)

// standIn answers settings requests like a server that wants consent for each change of a setting, whichever way it goes. No setting of
// the real one asks before it is turned off.
type standIn struct{ setting *configv1.Setting }

const refusal = "Commands run without a check. Confirm it."

func (s standIn) NewClientStream(_ context.Context, spec connect.Spec) (connect.ClientStream, error) {
	return &answered{server: s, spec: spec}, nil
}

type answered struct {
	server    standIn
	spec      connect.Spec
	consented bool
	done      bool
}

func (a *answered) SendHeaders() error { return nil }
func (a *answered) CloseSend() error   { return nil }
func (a *answered) Close() error       { return nil }

func (a *answered) Send(message any) error {
	if ask, ok := message.(interface{ GetConsented() bool }); ok {
		a.consented = ask.GetConsented()
	}
	return nil
}

func (a *answered) Receive(message any) error {
	if a.done {
		return io.EOF
	}
	a.done = true
	switch into := message.(type) {
	case *configv1.GetResponse:
		proto.Merge(into, &configv1.GetResponse{Setting: a.server.setting})
	case *configv1.ListResponse:
		proto.Merge(into, &configv1.ListResponse{Sections: []*configv1.Section{{Key: "security", Title: "Security"}}})
	default:
		if !a.consented {
			return connect.NewError(connect.CodeFailedPrecondition, refusal).WithDetail(&connect.ErrorDetail{Type: icebath.DetailConfigConsent})
		}
	}
	return nil
}

// TestARefusalAsksWhatIsBeingDone turns a switch on and off, resets it, changes a number and removes a text on a server that wants consent
// for each. The question names the setting and the change, and never assumes that something is turned on.
func TestARefusalAsksWhatIsBeingDone(t *testing.T) {
	toggle := &configv1.Setting{Key: "security.check", Section: "security", Title: "Check commands", Kind: configv1.Kind_KIND_TOGGLE,
		Value: "true", DefaultValue: "true", Consent: "Commands run without a check."}
	other := &configv1.Setting{Key: "security.depth", Section: "security", Title: "Depth", Kind: configv1.Kind_KIND_NUMBER, Value: "3", DefaultValue: "1"}
	set := func(value string) func(context.Context, configv1connect.ConfigServiceClient) error {
		return func(ctx context.Context, settings configv1connect.ConfigServiceClient) error {
			_, err := settings.Set(ctx, &configv1.SetRequest{Key: "security.check", Value: value, Consented: Consented(ctx)})
			return err
		}
	}
	for name, test := range map[string]struct {
		setting *configv1.Setting
		call    func(context.Context, configv1connect.ConfigServiceClient) error
		want    Question
	}{
		"off":    {toggle, set("false"), Question{Title: "Turn off: Security, Check commands?", Text: toggle.GetConsent(), Yes: "Turn off", Danger: true}},
		"on":     {toggle, set("true"), Question{Title: "Turn on: Security, Check commands?", Text: toggle.GetConsent(), Yes: "Turn on", Danger: true}},
		"reset":  {toggle, set("null"), Question{Title: "Turn on: Security, Check commands?", Text: toggle.GetConsent(), Yes: "Turn on", Danger: true}},
		"number": {other, set("9"), Question{Title: "Change it: Security, Depth?", Text: refusal, Yes: "Change it", Danger: true}},
		"remove": {other, set("null"), Question{Title: "Remove: Security, Depth?", Text: refusal, Yes: "Remove", Danger: true}},
		"several": {toggle, func(ctx context.Context, settings configv1connect.ConfigServiceClient) error {
			_, err := settings.SetAll(ctx, &configv1.SetAllRequest{Values: []*configv1.KeyValue{{Key: "security.check", Value: "false"}, {Key: "other", Value: "1"}}})
			return err
		}, Question{Title: "Turn off: Security, Check commands?", Text: toggle.GetConsent(), Yes: "Turn off", Danger: true}},
		"another service": {toggle, func(context.Context, configv1connect.ConfigServiceClient) error {
			return connect.NewError(connect.CodeFailedPrecondition, refusal).WithDetail(&connect.ErrorDetail{Type: icebath.DetailConfigConsent})
		}, Question{Title: "Change this?", Text: refusal, Yes: "Change it", Danger: true}},
	} {
		t.Run(name, func(t *testing.T) {
			conn := connect.NewClient(standIn{test.setting})
			noted := &changes{}
			ctx := context.WithValue(t.Context(), changesKey{}, noted)
			err := test.call(ctx, configv1connect.NewConfigServiceClient(watched(ctx, conn)))
			out := refused(err, func(said string) *Question { return noted.question(ctx, conn, said) })
			if out.Ask == nil {
				t.Fatalf("The refusal should ask, not say %q.", out.Said)
			}
			if *out.Ask != test.want {
				t.Fatalf("The question is %+v, not %+v.", *out.Ask, test.want)
			}
			if again := refused(err, nil); again.Ask != nil {
				t.Fatal("A change the person agreed to asks again.")
			}
			if name != "off" {
				return
			}
			agreed := context.WithValue(ctx, consentKey{}, true)
			if err := test.call(agreed, configv1connect.NewConfigServiceClient(watched(agreed, conn))); err != nil {
				t.Fatalf("The change the person agreed to should go through: %v", err)
			}
		})
	}
}
