package core

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/lotekrelay/icebath/v2"
	browserv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/browser/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/browser/v1/browserv1connect"
	mcpv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/mcp/v1/mcpv1connect"
	skillsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/skills/v1/skillsv1connect"
	terminalv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/terminal/v1/terminalv1connect"
)

// AskKind says what a prompt outside the transcript asks for.
type AskKind uint8

const (
	// AskSudo asks for a command's sudo password
	AskSudo AskKind = iota + 1
	// AskCode asks for a one-time code a website sent
	AskCode
	// AskSecret asks for a secret a skill needs
	AskSecret
	// AskConnect asks which MCP servers, plugins or skills to connect
	AskConnect
	// AskDevice asks whether a remote server may act on this computer
	AskDevice
)

// Ask is one prompt outside the shown session's transcript that waits for the user. Exactly one of its typed fields is set, by Kind.
type Ask struct {
	// Kind says what the prompt asks for
	Kind AskKind
	// ID is the prompt's ID, which its answer carries
	ID string
	// Session is the session the prompt belongs to, empty when it belongs to none
	Session string
	// Sudo is the sudo password prompt
	Sudo *terminalv1.SudoAsk
	// Code is the one-time code request
	Code *browserv1.CodeAsk
	// Secret is the skill secret prompt
	Secret *skillsv1.SecretAsk
	// Connect is the connection prompt
	Connect *mcpv1.Operation
	// Device is the action a remote server asks to take on this computer
	Device *icebath.DeviceConsent
}

// asks keeps a follower for every prompt stream, dismissed code IDs, and pending device prompts.
type asks struct {
	mu        sync.Mutex
	sudo      *icebath.SudoFollower
	secrets   *icebath.SecretsFollower
	connect   *icebath.ConnectionsFollower
	devices   []deviceAsk
	dismissed map[string]bool
}

// deviceAsk is one device consent prompt and where its answer goes.
type deviceAsk struct {
	id      string
	consent icebath.DeviceConsent
	answer  chan icebath.DeviceDecision
}

// followAsks follows every prompt stream that belongs to no one session.
func (a *App) followAsks(c *icebath.Client) {
	changed := func() { a.publishAsks() }
	a.asks.mu.Lock()
	a.asks.sudo = c.FollowSudo(a.ctx, &terminalv1.SudoAsksRequest{}, func(*terminalv1.SudoAsksResponse) { changed() }, icebath.FollowOptions{})
	a.asks.secrets = c.FollowSecrets(a.ctx, &skillsv1.SecretsRequest{}, func(*skillsv1.SecretsResponse) { changed() }, icebath.FollowOptions{})
	a.asks.connect = c.FollowConnections(a.ctx, &mcpv1.WatchRequest{}, func(*mcpv1.Operation, bool) { changed() }, icebath.FollowOptions{})
	a.asks.mu.Unlock()
}

// publishAsks gives the window every prompt that waits, oldest first within each kind.
func (a *App) publishAsks() {
	var codes *icebath.CodesFollower
	a.mu.Lock()
	if a.shown != nil {
		codes = a.shown.codes
	}
	a.mu.Unlock()
	a.asks.mu.Lock()
	sudo, secrets, connections := a.asks.sudo, a.asks.secrets, a.asks.connect
	devices := slices.Clone(a.asks.devices)
	var activeCodes []*browserv1.CodeAsk
	if codes != nil {
		activeCodes = codes.Pending()
	}
	if len(a.asks.dismissed) > 0 {
		still := make(map[string]bool, len(activeCodes))
		for _, ask := range activeCodes {
			still[ask.GetId()] = true
		}
		for id := range a.asks.dismissed {
			if !still[id] {
				delete(a.asks.dismissed, id)
			}
		}
	}
	var pendingCodes []*browserv1.CodeAsk
	for _, ask := range activeCodes {
		if !a.asks.dismissed[ask.GetId()] {
			pendingCodes = append(pendingCodes, ask)
		}
	}
	a.asks.mu.Unlock()
	var list []Ask
	for _, device := range devices {
		consent := device.consent
		list = append(list, Ask{Kind: AskDevice, ID: device.id, Session: consent.Session, Device: &consent})
	}
	if sudo != nil {
		for _, ask := range sudo.Pending() {
			list = append(list, Ask{Kind: AskSudo, ID: ask.GetId(), Session: ask.GetSession(), Sudo: ask})
		}
	}
	for _, ask := range pendingCodes {
		list = append(list, Ask{Kind: AskCode, ID: ask.GetId(), Session: ask.GetSession(), Code: ask})
	}
	if secrets != nil {
		for _, ask := range secrets.Pending() {
			list = append(list, Ask{Kind: AskSecret, ID: ask.GetId(), Session: ask.GetSession(), Secret: ask})
		}
	}
	if connections != nil {
		for _, op := range connections.Open() {
			list = append(list, Ask{Kind: AskConnect, ID: op.GetId(), Session: op.GetSession(), Connect: op})
		}
	}
	a.Asks.Set(list)
}

// DismissCode hides the pending one-time code prompt id and stops the active turn if one is running.
func (a *App) DismissCode(id string) {
	if id == "" {
		return
	}
	a.asks.mu.Lock()
	if a.asks.dismissed == nil {
		a.asks.dismissed = map[string]bool{}
	}
	a.asks.dismissed[id] = true
	a.asks.mu.Unlock()
	a.publishAsks()
	if a.Shown.Get().Busy() {
		a.Stop()
	}
}

// AnswerSudo gives the sudo prompt id its password, and declines it with an empty password.
func (a *App) AnswerSudo(ctx context.Context, id, password string) error {
	_, err := reach(a, func(conn Conn) (*terminalv1.AnswerSudoResponse, error) {
		return terminalv1connect.NewSudoServiceClient(conn).Answer(ctx, &terminalv1.AnswerSudoRequest{Id: id, Password: password,
			RequestId: uuid.NewString()})
	})
	return err
}

// AnswerCode gives the code request id the one-time code the user typed, and reports whether the browser still waited for it.
func (a *App) AnswerCode(ctx context.Context, id, code string) (bool, error) {
	answer, err := reach(a, func(conn Conn) (*browserv1.CodeReply, error) {
		return browserv1connect.NewBrowserServiceClient(conn).Code(ctx, &browserv1.CodeRequest{Id: id, Code: code, RequestId: uuid.NewString()})
	})
	return answer.GetAccepted(), err
}

// AnswerSecret gives the skill secret prompt id its value, and skips it with an empty value.
func (a *App) AnswerSecret(ctx context.Context, id, value string) error {
	_, err := reach(a, func(conn Conn) (*skillsv1.AnswerSecretResponse, error) {
		return skillsv1connect.NewSkillsServiceClient(conn).AnswerSecret(ctx, &skillsv1.AnswerSecretRequest{Id: id, Value: value,
			RequestId: uuid.NewString()})
	})
	return err
}

// Respond answers rows in the connection prompt op. settle ends the prompt at once, and said is what the user typed instead of answering a
// prompt that offers servers.
func (a *App) Respond(ctx context.Context, op *mcpv1.Operation, answers []*mcpv1.TargetAnswer, settle bool, said string) error {
	_, err := reach(a, func(conn Conn) (*mcpv1.RespondResponse, error) {
		return mcpv1connect.NewMcpServiceClient(conn).Respond(ctx, &mcpv1.RespondRequest{Id: op.GetId(), Session: op.GetSession(),
			Answers: answers, Settle: settle, Said: said, RequestId: uuid.NewString()})
	})
	return err
}

// Retry runs the rows names of the connection prompt op again.
func (a *App) Retry(ctx context.Context, op *mcpv1.Operation, names []string) error {
	_, err := reach(a, func(conn Conn) (*mcpv1.RetryResponse, error) {
		return mcpv1connect.NewMcpServiceClient(conn).Retry(ctx, &mcpv1.RetryRequest{Id: op.GetId(), Session: op.GetSession(), Names: names,
			RequestId: uuid.NewString()})
	})
	return err
}

// Callback gives a waiting sign-in the address the user's browser ended on.
func (a *App) Callback(ctx context.Context, signin, pasted string) error {
	_, err := reach(a, func(conn Conn) (*mcpv1.CallbackResponse, error) {
		return mcpv1connect.NewMcpServiceClient(conn).Callback(ctx, &mcpv1.CallbackRequest{Id: signin, Pasted: pasted, RequestId: uuid.NewString()})
	})
	return err
}

// reach runs fn with the window's connection.
func reach[T any](a *App, fn func(conn Conn) (T, error)) (T, error) {
	conn, err := a.Conn()
	if err != nil {
		var zero T
		return zero, err
	}
	return fn(conn)
}

// consentWait is how long a device prompt waits for the user before it is denied.
const consentWait = 10 * time.Minute

// consent asks the user whether a remote server may take one action on this computer, and denies it when ctx ends.
func (a *App) consent(ctx context.Context, ask icebath.DeviceConsent) icebath.DeviceDecision {
	waiting := deviceAsk{id: uuid.NewString(), consent: ask, answer: make(chan icebath.DeviceDecision, 1)}
	a.asks.mu.Lock()
	a.asks.devices = append(a.asks.devices, waiting)
	a.asks.mu.Unlock()
	a.publishAsks()
	defer func() {
		a.asks.mu.Lock()
		a.asks.devices = slices.DeleteFunc(a.asks.devices, func(held deviceAsk) bool { return held.id == waiting.id })
		a.asks.mu.Unlock()
		a.publishAsks()
	}()
	select {
	case decision := <-waiting.answer:
		return decision
	case <-ctx.Done():
	case <-a.ctx.Done():
	case <-time.After(consentWait):
	}
	return icebath.DeviceDeny
}

// AnswerDevice gives the device prompt id the user's decision.
func (a *App) AnswerDevice(id string, decision icebath.DeviceDecision) {
	a.asks.mu.Lock()
	defer a.asks.mu.Unlock()
	for _, held := range a.asks.devices {
		if held.id == id {
			select {
			case held.answer <- decision:
			default:
			}
		}
	}
}
