package voice

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	signinv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/signin/v1/signinv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Settings that this view changes. The settings view has the rest.
const (
	keySpeak     = "voice.speak_replies"
	keyHandsFree = "voice.hands_free"
	keyBargeIn   = "voice.barge_in"
	keyChatMode  = "voice.chat_mode"
	keyHear      = "stt.enabled"
	keyWake      = "wake_word.enabled"
	keyWakeInput = "wake_word.input_device"
	keyHereInput = "voice.here.input_device"
	keyHereSound = "voice.here.output_device"
)

// desk is the context for a part of the view: the Env and the profile to show. An empty profile means the window's profile.
type desk struct {
	env     *kit.Env
	profile string
}

// speech returns the speech service's client.
func (d desk) speech() speechv1connect.SpeechServiceClient {
	return speechv1connect.NewSpeechServiceClient(d.env.Conn())
}

// voices returns the voice service's client.
func (d desk) voices() speechv1connect.VoiceServiceClient {
	return speechv1connect.NewVoiceServiceClient(d.env.Conn())
}

// config returns the settings service's client.
func (d desk) config() configv1connect.ConfigServiceClient {
	return configv1connect.NewConfigServiceClient(d.env.Conn())
}

// session returns the chat's session ID, or an empty string if that session belongs to another profile.
func (d desk) session() string {
	s := d.env.Session()
	if d.profile != "" && s.Profile != d.profile {
		return ""
	}
	return s.ID
}

// useChanges returns a number that grows whenever one of the profile's speech settings changes, no matter who changed it. Queries take
// it as one of their deps.
func useChanges(c *state.Ctx, d desk) int {
	told := kit.UseStream(c, func(ctx context.Context, emit func(int)) error {
		n := 0
		err := d.env.Client.FollowSettings(ctx, d.profile, []string{"voice", "tts", "stt", "wake_word"}, func([]icebath.Change) {
			n++
			// The first call delivers the current values.
			if n > 1 {
				emit(n)
			}
		})
		if ctx.Err() != nil {
			return nil
		}
		return err
	}, d.profile)
	return told.Value
}

// set saves a setting and shows the server's note about it in a toast. If the server needs the user's consent first, set asks for it
// and saves again.
func (d desk) set(ctx context.Context, title, key string, value any) error {
	encoded, err := icebath.EncodeValue(value)
	if err != nil {
		return err
	}
	return d.write(ctx, title, func(ctx context.Context, consented bool) (string, error) {
		answer, err := d.config().Set(ctx, &configv1.SetRequest{Profile: d.profile, Key: key, Value: encoded, Consented: consented})
		return answer.GetNote(), err
	})
}

// write makes a change that answers with a note for the user. If the server refuses the change because it needs the user's consent,
// write asks for consent and makes the change again.
func (d desk) write(ctx context.Context, title string, change func(ctx context.Context, consented bool) (string, error)) error {
	note, err := change(ctx, false)
	if refusal, ok := icebath.RefusalOf(err); ok && refusal.Marked(icebath.DetailConfigConsent) {
		d.env.Confirm(kit.Confirmation{
			Title: title, Body: refusal.Message, Tone: style.Warning, Yes: kit.T("Turn it on"), No: kit.T("Leave it off"),
			Run: func(ctx context.Context) error {
				note, err := change(ctx, true)
				if err == nil {
					d.env.Notify(style.Success, title, kit.Or(note, kit.T("Saved.")))
				}
				return err
			},
		})
		return nil
	}
	if err == nil {
		d.env.Notify(style.Success, title, kit.Or(note, kit.T("Saved.")))
	}
	return err
}

// flip is an action that turns a setting on or off.
func (d desk) flip(turnOn, turnOff, keys, setting string, on bool) kit.Action {
	label := turnOn
	if on {
		label = turnOff
	}
	return kit.Action{Label: label, Key: keys, Run: func(ctx context.Context) error { return d.set(ctx, label, setting, !on) }}
}

// settings is an action that opens a settings section or a single setting.
func (d desk) settings(key string) kit.Action {
	arg := key
	if d.profile != "" {
		arg = "@" + d.profile + " " + key
	}
	return kit.Action{Label: kit.T("Settings"), Key: "g", Do: func() { d.env.Open(kit.SettingsView, arg) }}
}

// useVoice fetches the voice settings and the status of speech in both directions.
func useVoice(c *state.Ctx, d desk, deps ...any) kit.Query[*speechv1.VoiceReply] {
	return kit.UseQuery(c, func(ctx context.Context) (*speechv1.VoiceReply, error) {
		return d.speech().Voice(ctx, &speechv1.VoiceRequest{Profile: d.profile})
	}, append(deps, d.profile)...)
}

// signIns returns the sign-in service's client.
func (d desk) signIns() signinv1connect.SignInServiceClient {
	return signinv1connect.NewSignInServiceClient(d.env.Conn())
}

// useAccount fetches the sign-in for a tool's account.
func useAccount(c *state.Ctx, d desk, tool string) kit.Query[*signinv1.SignIn] {
	return kit.UseQuery(c, func(ctx context.Context) (*signinv1.SignIn, error) {
		answer, err := d.signIns().List(ctx, &signinv1.ListRequest{
			Profile: d.profile, Subject: &signinv1.Subject{Kind: icebath.SignInTool, Name: tool},
		})
		if err != nil || len(answer.GetSignIns()) == 0 {
			return nil, err
		}
		return answer.GetSignIns()[0], nil
	}, d.profile, tool)
}

// accountActions returns the actions for a tool's account: sign in, check the saved sign-in, and sign out. Each action calls done when
// it succeeds.
func (d desk) accountActions(account *signinv1.SignIn, tool, title string, done func()) []kit.Action {
	subject := &signinv1.Subject{Kind: icebath.SignInTool, Name: tool}
	in := signedIn(account)
	label := kit.T("Sign in")
	if in {
		label = kit.T("Sign in again")
	}
	return []kit.Action{
		{Label: label, Key: "i", Primary: !in, Do: func() {
			d.env.SignIn(kit.SignIn{
				Title: title, Subject: icebath.SignInSubject{Kind: icebath.SignInTool, Name: tool},
				Done: func(*icebath.SignedIn) { done() },
			})
		}},
		{Label: kit.T("Check the sign-in"), Key: "y", Hidden: !account.GetRenews(), Run: func(ctx context.Context) error {
			answer, err := d.signIns().Renew(ctx, &signinv1.RenewRequest{Profile: d.profile, Subject: subject})
			if err == nil {
				d.env.Notify(style.Success, title, answer.GetSaid())
				done()
			}
			return err
		}},
		{Label: kit.T("Sign out"), Key: "o", Tone: style.Danger, Hidden: !account.GetSignsOut(),
			Confirm: kit.T("Sign out of %s? The saved sign-in is removed from this profile.", title),
			Run: func(ctx context.Context) error {
				answer, err := d.signIns().SignOut(ctx, &signinv1.SignOutRequest{
					Profile: d.profile, Subject: subject, RequestId: uuid.NewString(),
				})
				if err == nil {
					d.env.Notify(style.Success, title, answer.GetSaid())
					done()
				}
				return err
			}},
	}
}

// signedIn reports whether a sign-in is ready to use.
func signedIn(account *signinv1.SignIn) bool {
	switch account.GetState() {
	case signinv1.State_STATE_SIGNED_IN, signinv1.State_STATE_UNNEEDED:
		return true
	}
	return false
}

// accountStanding shows in a banner who is signed in, or what the sign-in still needs. It returns nil until the account is loaded.
func accountStanding(account *signinv1.SignIn) element.Node {
	if account == nil {
		return nil
	}
	if signedIn(account) {
		said := kit.T("Signed in.")
		if account.GetIdentity() != "" {
			said = kit.T("Signed in as %s.", account.GetIdentity())
		}
		tone := style.Success
		if missing := account.GetMissingScopes(); len(missing) > 0 {
			said, tone = joined(said, kit.T("These permissions are missing: %s. Sign in again to grant them.", strings.Join(missing, ", "))), style.Warning
		}
		return kit.Banner(tone, joined(said, account.GetDetail()))
	}
	return kit.Banner(style.Warning, kit.Or(joined(account.GetDetail(), account.GetUnready()), kit.T("You are not signed in.")))
}

// told shows in a toast why a form was refused, and returns the error. In a form taller than the screen, the form's own error message
// can be out of sight.
func (d desk) told(title string, err error) error {
	d.env.Fail(title, err)
	return err
}

// joined joins sentences into one text and skips the empty ones.
func joined(sentences ...string) string {
	kept := make([]string, 0, len(sentences))
	for _, s := range sentences {
		if s != "" {
			kept = append(kept, s)
		}
	}
	return strings.Join(kept, " ")
}

// onOff returns the word for a switch's state.
func onOff(on bool) string {
	if on {
		return kit.T("On")
	}
	return kit.T("Off")
}

// yesNo returns the word for a yes or no answer.
func yesNo(yes bool) string {
	if yes {
		return kit.T("Yes")
	}
	return kit.T("No")
}

// good returns the tone for something that should be true.
func good(yes bool) style.Tone {
	if yes {
		return style.Success
	}
	return style.Warning
}

// seconds formats a number of seconds in words.
func seconds(n float64) string {
	return kit.Span(time.Duration(n * float64(time.Second)))
}

// scroll stacks children vertically and scrolls them together.
func scroll(children ...element.Node) element.Node {
	return component.ScrollView(component.ScrollViewProps{Props: component.Props{Style: kit.Fill}},
		component.Col(component.Props{Gap: 1}, children...))
}

// stack stacks children vertically and fills the remaining room.
func stack(children ...element.Node) element.Node {
	return component.Col(component.Props{Style: style.Merge(kit.Fill, style.Style{Gap: 1})}, children...)
}

// toolbar shows actions as rows of buttons without empty lines between them, and makes their keys work.
var toolbar = component.New(func(c *state.Ctx, actions []kit.Action) element.Node {
	kit.UseActions(c, kit.T("This view"), actions...)
	return kit.Buttons(actions...)
})
