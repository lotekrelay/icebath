package rt

import (
	"context"
	"sync"
	"sync/atomic"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	browserv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/browser/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"
	terminalv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/terminal/v1"
	"github.com/lotekrelay/matrix/state"
)

// PromptKind identifies one of the 7 client-answered prompt kinds in the Unified Prompt Dock.
type PromptKind string

const (
	PromptApproval   PromptKind = "approval"
	PromptDevice     PromptKind = "device"
	PromptQuestions  PromptKind = "questions"
	PromptSudo       PromptKind = "sudo"
	PromptCode       PromptKind = "browser_code"
	PromptSecret     PromptKind = "secret"
	PromptConnection PromptKind = "mcp_connection"
)

// DeviceAskItem holds an active local Device Bridge consent prompt awaiting the user's decision.
type DeviceAskItem struct {
	ID      uint64
	Ask     icebath.DeviceConsent
	replyCh chan icebath.DeviceDecision
}

// PromptItem represents a single prompt slot in the unified queue.
type PromptItem struct {
	Kind       PromptKind
	Key        string
	SessionID  string
	Approval   *agentv1.Approval
	Device     *DeviceAskItem
	Questions  *agentv1.Questions
	Sudo       *terminalv1.SudoAsk
	Code       *browserv1.CodeAsk
	Secret     *skillsv1.SecretAsk
	Connection *mcpv1.Operation
}

// PromptSnapshot is an immutable snapshot pushed to Matrix via state.Store.
type PromptSnapshot struct {
	Rev   uint64
	Items []PromptItem
	Index int
}

// PromptBroker aggregates all 7 client-answered prompt streams into one concurrency-safe reactive Store.
type PromptBroker struct {
	mu          sync.Mutex
	rev         atomic.Uint64
	nextDevID   atomic.Uint64
	sessionID   string
	approvals   []*agentv1.Approval
	questions   *agentv1.Questions
	deviceAsks  []*DeviceAskItem
	sudos       []*terminalv1.SudoAsk
	codes       []*browserv1.CodeAsk
	secrets     []*skillsv1.SecretAsk
	connections []*mcpv1.Operation
	index       int

	Store *state.Store[PromptSnapshot]
}

// NewPromptBroker initializes the unified 7-kind prompt store.
func NewPromptBroker() *PromptBroker {
	return &PromptBroker{
		Store: state.NewStore(PromptSnapshot{}),
	}
}

func (b *PromptBroker) publishLocked() {
	var all []PromptItem
	// Local device authorization takes highest visual urgency
	for _, d := range b.deviceAsks {
		all = append(all, PromptItem{Kind: PromptDevice, Key: "dev:" + d.Ask.Session, SessionID: d.Ask.Session, Device: d})
	}
	for _, a := range b.approvals {
		all = append(all, PromptItem{Kind: PromptApproval, Key: "ap:" + a.GetId(), SessionID: b.sessionID, Approval: a})
	}
	if b.questions != nil && b.questions.GetId() != "" {
		all = append(all, PromptItem{Kind: PromptQuestions, Key: "q:" + b.questions.GetId(), SessionID: b.sessionID, Questions: b.questions})
	}
	for _, s := range b.sudos {
		all = append(all, PromptItem{Kind: PromptSudo, Key: "sudo:" + s.GetId(), SessionID: s.GetSession(), Sudo: s})
	}
	for _, c := range b.codes {
		all = append(all, PromptItem{Kind: PromptCode, Key: "code:" + c.GetId(), SessionID: c.GetSession(), Code: c})
	}
	for _, sc := range b.secrets {
		all = append(all, PromptItem{Kind: PromptSecret, Key: "sec:" + sc.GetId(), SessionID: sc.GetSession(), Secret: sc})
	}
	for _, op := range b.connections {
		if op.GetSettled() == "" {
			all = append(all, PromptItem{Kind: PromptConnection, Key: "mcp:" + op.GetId(), SessionID: op.GetSession(), Connection: op})
		}
	}
	idx := b.index
	if idx >= len(all) {
		idx = max(0, len(all)-1)
	}
	b.index = idx
	b.Store.Set(PromptSnapshot{
		Rev:   b.rev.Add(1),
		Items: all,
		Index: idx,
	})
}

func (b *PromptBroker) SetSessionPrompts(sessionID string, approvals []*agentv1.Approval, questions *agentv1.Questions) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sessionID = sessionID
	b.approvals = append([]*agentv1.Approval(nil), approvals...)
	b.questions = questions
	b.publishLocked()
}

func (b *PromptBroker) SetSudos(list []*terminalv1.SudoAsk) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sudos = append([]*terminalv1.SudoAsk(nil), list...)
	b.publishLocked()
}

func (b *PromptBroker) SetCodes(list []*browserv1.CodeAsk) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.codes = append([]*browserv1.CodeAsk(nil), list...)
	b.publishLocked()
}

func (b *PromptBroker) SetSecrets(list []*skillsv1.SecretAsk) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.secrets = append([]*skillsv1.SecretAsk(nil), list...)
	b.publishLocked()
}

func (b *PromptBroker) SetConnections(list []*mcpv1.Operation) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.connections = append([]*mcpv1.Operation(nil), list...)
	b.publishLocked()
}

// Next cycles the active prompt card in the unified deck.
func (b *PromptBroker) Next() {
	b.mu.Lock()
	defer b.mu.Unlock()
	snap := b.Store.Get()
	if len(snap.Items) <= 1 {
		return
	}
	b.index = (b.index + 1) % len(snap.Items)
	b.publishLocked()
}

// Prev cycles backward through pending prompts.
func (b *PromptBroker) Prev() {
	b.mu.Lock()
	defer b.mu.Unlock()
	snap := b.Store.Get()
	if len(snap.Items) <= 1 {
		return
	}
	b.index = (b.index - 1 + len(snap.Items)) % len(snap.Items)
	b.publishLocked()
}

// SelectByKey activates the pending prompt matching key (used when jumping from the Notifications drawer).
func (b *PromptBroker) SelectByKey(key string) {
	if key == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	snap := b.Store.Get()
	for i, it := range snap.Items {
		if it.Key == key {
			b.index = i
			b.publishLocked()
			return
		}
	}
}

// AskDevice implements icebath.DeviceOptions.Consent: blocks until the user decides in the TUI
// or ctx cancels (server withdrawn / mode switched).
func (b *PromptBroker) AskDevice(ctx context.Context, ask icebath.DeviceConsent) icebath.DeviceDecision {
	item := &DeviceAskItem{
		ID:      b.nextDevID.Add(1),
		Ask:     ask,
		replyCh: make(chan icebath.DeviceDecision, 1),
	}
	b.mu.Lock()
	b.deviceAsks = append(b.deviceAsks, item)
	b.publishLocked()
	b.mu.Unlock()

	defer func() {
		b.mu.Lock()
		next := b.deviceAsks[:0]
		for _, cur := range b.deviceAsks {
			if cur.ID != item.ID {
				next = append(next, cur)
			}
		}
		b.deviceAsks = next
		b.publishLocked()
		b.mu.Unlock()
	}()

	select {
	case dec := <-item.replyCh:
		return dec
	case <-ctx.Done():
		return icebath.DeviceDeny
	}
}

// ResolveDevice sends the user's local decision for an active Device Bridge ask.
func (b *PromptBroker) ResolveDevice(id uint64, decision icebath.DeviceDecision) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, cur := range b.deviceAsks {
		if cur.ID == id {
			select {
			case cur.replyCh <- decision:
			default:
			}
			return
		}
	}
}
