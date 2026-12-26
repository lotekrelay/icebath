package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
	gatewayv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/gateway/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/gateway/v1/gatewayv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// chatappsFix runs the chat app's fix, which installs the program the app needs or turns on the setting its remedy gives and then
// reconnects it, and passes each progress line to tell. It returns what the fix did.
func chatappsFix(ctx context.Context, conn core.Conn, name string, tell func(string)) (string, error) {
	stream, err := gatewayv1connect.NewGatewayServiceClient(conn).Fix(ctx, &gatewayv1.FixRequest{App: name, Consented: true})
	if err != nil {
		return "", err
	}
	defer stream.Close()
	said := ""
	for {
		part, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			return said, nil
		}
		if err != nil {
			return "", err
		}
		if line := part.GetProgress(); line != "" {
			tell(line)
		}
		if text := part.GetSaid(); text != "" {
			said = text
		}
	}
}

// chatappsHandoff queues moving session to the chat app's home chat and follows the move until an icebath process connected to the
// app finished it, telling each stage it reaches. When ctx ends while no process claimed the move, it fails the move, so the session
// stays here.
func chatappsHandoff(ctx context.Context, conn core.Conn, w *lang.Language, session, name, title string, tell func(string)) (string, error) {
	client := gatewayv1connect.NewGatewayServiceClient(conn)
	queued, err := client.Handoff(ctx, &gatewayv1.HandoffRequest{Session: session, App: name, RequestId: uuid.NewString()})
	if err != nil {
		return "", err
	}
	if said := queued.GetMessage(); said != "" {
		tell(said)
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	seen := gatewayv1.HandoffStatus_HANDOFF_STATUS_UNSPECIFIED
	for {
		state, err := client.HandoffState(ctx, &gatewayv1.HandoffStateRequest{Session: session})
		if err != nil {
			if ctx.Err() != nil && seen != gatewayv1.HandoffStatus_HANDOFF_STATUS_RUNNING {
				_, _ = client.HandoffFail(context.WithoutCancel(ctx), &gatewayv1.HandoffFailRequest{Session: session})
			}
			return "", err
		}
		switch state.GetState() {
		case gatewayv1.HandoffStatus_HANDOFF_STATUS_COMPLETED:
			return w.T("The session continues in the home chat on %s.", title), nil
		case gatewayv1.HandoffStatus_HANDOFF_STATUS_FAILED:
			return "", errors.New(cmp.Or(state.GetError(), w.T("The handoff failed.")))
		case gatewayv1.HandoffStatus_HANDOFF_STATUS_RUNNING:
			if seen != gatewayv1.HandoffStatus_HANDOFF_STATUS_RUNNING {
				tell(w.T("An icebath process took the session over and moves it now."))
			}
		}
		seen = state.GetState()
		select {
		case <-ctx.Done():
			if seen != gatewayv1.HandoffStatus_HANDOFF_STATUS_RUNNING {
				_, _ = client.HandoffFail(context.WithoutCancel(ctx), &gatewayv1.HandoffFailRequest{Session: session})
			}
			return "", ctx.Err()
		case <-tick.C:
		}
	}
}

// chatappsHomeProps describe the home chat picker.
type chatappsHomeProps struct {
	// name and title are what the chat app is called, and section is its settings section key
	name, title, section string
	// close closes the picker
	close func()
}

// chatappsChoices are the chats a home chat picker offers, and the setting where a pick is saved.
type chatappsChoices struct {
	// key is the setting that keeps the home chat
	key string
	// options are the chats, in the order the server lists them
	options []*configv1.Option
	// custom says a typed address that no chat matches is taken too
	custom bool
	// note says why the list is not whole
	note string
}

// chatappsHomeKey finds the setting that keeps a chat app's home chat: the setting in its section that offers its chats as choices.
func chatappsHomeKey(ctx context.Context, conn core.Conn, w *lang.Language, section, picks string) (string, error) {
	listed, err := configv1connect.NewConfigServiceClient(conn).List(ctx, &configv1.ListRequest{Bare: true})
	if err != nil {
		return "", err
	}
	key := ""
	for _, setting := range listed.GetSettings() {
		if setting.GetPicks() != picks {
			continue
		}
		if setting.GetSection() == section || strings.HasPrefix(setting.GetKey(), section+".") {
			return setting.GetKey(), nil
		}
		if key == "" {
			key = setting.GetKey()
		}
	}
	if key == "" {
		return "", errors.New(w.T("This chat app has no home chat setting."))
	}
	return key, nil
}

// chatappsHome lets the user pick a chat app's home chat among the chats it reaches, or type a chat's address, and saves it.
var chatappsHome = m.Component(func(c *m.Ctx, p chatappsHomeProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	link := kit.UseLink(c)
	query, setQuery := m.UseState(c, "")
	asked := m.UseDebounce(c, strings.TrimSpace(query), 250*time.Millisecond)
	picks := "chat:" + p.name
	keyRef := m.UseRef(c, "")
	keyFor := m.UseRef(c, "")
	found := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (chatappsChoices, error) {
		want := strconv.FormatUint(link.Epoch, 10) + "\x00" + p.section + "\x00" + picks
		key := keyRef.Current
		if key == "" || keyFor.Current != want {
			var err error
			key, err = chatappsHomeKey(ctx, conn, w, p.section, picks)
			if err != nil {
				return chatappsChoices{}, err
			}
			keyRef.Current, keyFor.Current = key, want
		}
		answer, err := configv1connect.NewConfigServiceClient(conn).Options(ctx, &configv1.OptionsRequest{Key: key, Picks: picks,
			Query: asked})
		return chatappsChoices{key: key, options: answer.GetOptions(), custom: answer.GetAllowCustom(), note: answer.GetNote()}, err
	}, []string{"platforms"}, p.section, picks, asked)

	current := ""
	options := make([]kit.Option, 0, len(found.Value.options)+1)
	if found.Value.key != "" {
		options = append(options, kit.Option{Value: "", Title: w.T("No home chat"), About: w.T("Each delivery to this app gives its own chat")})
	}
	for _, option := range found.Value.options {
		if option.GetCurrent() {
			current = option.GetValue()
		}
		options = append(options, kit.Option{Value: option.GetValue(), Title: kit.OneLine(cmp.Or(option.GetTitle(), option.GetValue())),
			About: kit.OneLine(option.GetDescription()), Badge: option.GetBadge(), Group: option.GetGroup(), Off: option.GetUnavailable()})
	}
	problem := found.Problem
	if problem == "" && found.Ready && len(found.Value.options) == 0 {
		problem = found.Value.note
	}
	return kit.Pick(kit.PickProps{
		Title: w.T("Home chat for %s", p.title), Options: options, Current: current, Custom: found.Value.custom, Find: setQuery,
		Loading: !found.Ready && found.Problem == "", Problem: problem, Close: p.close,
		Submit: func(ctx context.Context, value string) error {
			saved := icebath.ResetValue
			if value != "" {
				encoded, err := icebath.EncodeValue(value)
				if err != nil {
					return err
				}
				saved = encoded
			}
			values := []*configv1.KeyValue{{Key: found.Value.key, Value: saved}}
			for _, option := range found.Value.options {
				if option.GetValue() != value {
					continue
				}
				for _, beside := range slices.Sorted(maps.Keys(option.GetSets())) {
					values = append(values, &configv1.KeyValue{Key: beside, Value: option.GetSets()[beside]})
				}
			}
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*configv1.SetAllResponse, error) {
				return configv1connect.NewConfigServiceClient(conn).SetAll(ctx, &configv1.SetAllRequest{Values: values})
			})
			if err == nil && answer.GetNote() != "" {
				app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Chat apps"), Text: answer.GetNote(), Key: "chatapps-home"})
			}
			return err
		},
	})
})

// chatappsMuteProps describe the picker that mutes a chat.
type chatappsMuteProps struct {
	// name and title are what the chat app is called
	name, title string
	// done hears that a chat was muted or unmuted, and close closes the picker
	done, close func()
}

// chatappsMuteLengths are how long the user may mute a chat for, besides until they unmute it.
var chatappsMuteLengths = []time.Duration{30 * time.Minute, time.Hour, 2 * time.Hour, 8 * time.Hour, 24 * time.Hour, 7 * 24 * time.Hour}

// chatappsMute lets the user pick one of a chat app's chats and unmutes it when it is muted, or asks how long to mute it.
var chatappsMute = m.Component(func(c *m.Ctx, p chatappsMuteProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	nav := kit.UseNav(c)
	chats := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) ([]*gatewayv1.Chat, error) {
		answer, err := gatewayv1connect.NewGatewayServiceClient(conn).Chats(ctx, &gatewayv1.ChatsRequest{App: p.name})
		return answer.GetChats(), err
	}, []string{"platforms"})

	// mute mutes the chat address for length, until the user unmutes it when length is zero, or unmutes it when unmute is set.
	mute := func(ctx context.Context, address string, length time.Duration, unmute bool) error {
		request := &gatewayv1.MuteRequest{App: p.name, Chat: address, Off: unmute}
		if length > 0 {
			request.Duration = durationpb.New(length)
		}
		answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*gatewayv1.MuteResponse, error) {
			return gatewayv1connect.NewGatewayServiceClient(conn).Mute(ctx, request)
		})
		if err != nil {
			return err
		}
		if said := answer.GetMessage(); said != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Chat apps"), Text: said, Key: "chatapps-mute"})
		}
		if p.done != nil {
			p.done()
		}
		return nil
	}

	options := make([]kit.Option, 0, len(chats.Value))
	for _, chat := range chats.Value {
		badge := ""
		switch {
		case chat.GetMuted():
			badge = w.T("muted")
		case chat.GetHome():
			badge = w.As("chat", "home")
		}
		options = append(options, kit.Option{Value: chat.GetAddress(), Title: kit.OneLine(cmp.Or(chat.GetTitle(), chat.GetAddress())),
			About: chatappsChatNote(w, chat), Badge: badge})
	}
	problem := chats.Problem
	if chats.Ready && len(options) == 0 && problem == "" {
		problem = w.T("No chats are known yet. A chat shows up here once the bot talks in it.")
	}
	return kit.Pick(kit.PickProps{
		Title: w.T("Mute or unmute a chat on %s", p.title), Options: options, Loading: !chats.Ready && chats.Problem == "", Problem: problem,
		Close: p.close,
		Submit: func(ctx context.Context, address string) error {
			for _, chat := range chats.Value {
				if chat.GetAddress() == address && chat.GetMuted() {
					return mute(ctx, address, 0, true)
				}
			}
			lengths := make([]kit.Option, 0, len(chatappsMuteLengths)+1)
			for _, length := range chatappsMuteLengths {
				lengths = append(lengths, kit.Option{Value: length.String(), Title: w.As("duration", "For %s", w.Span(length))})
			}
			lengths = append(lengths, kit.Option{Value: "0s", Title: w.T("Until you unmute it")})
			nav.Ask(func(close func()) m.Node {
				return kit.Pick(kit.PickProps{Title: w.T("Mute for how long"), Options: lengths, Custom: true, Close: close,
					Submit: func(ctx context.Context, value string) error {
						length, err := time.ParseDuration(strings.TrimSpace(value))
						if err != nil || length < 0 {
							return errors.New(w.T("Write a length such as 45m or 3h."))
						}
						return mute(ctx, address, length, false)
					}})
			})
			return nil
		},
	})
})
