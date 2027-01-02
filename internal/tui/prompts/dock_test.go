package prompts

import (
	"slices"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	mcpv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/mcp/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
	"github.com/lotekrelay/icebath/v3/internal/tui/theme"
)

func strPtr(s string) *string { return &s }

func renderDock(t *testing.T, size style.Size, props DockProps) *utility.Harness {
	t.Helper()
	root := component.New(func(c *state.Ctx, _ struct{}) element.Node {
		p := props
		p.Theme = state.Use(c, app.Theme)
		p.Viewport = state.Use(c, app.Viewport)
		return component.Box(component.Props{Width: style.Full, Height: style.Full}, Dock(p))
	})
	h := utility.Render(t, root(struct{}{}), &utility.Options{
		Options: app.Options{Size: size, Theme: theme.Dark},
	})
	h.Advance(80 * time.Millisecond)
	return h
}

func TestPromptDockApprovalChoicesMultiEditsAndDenyReason(t *testing.T) {
	var approvedScope agentv1.ApprovalScope
	var deniedReason string
	ap := &agentv1.Approval{
		Id:      "ap-1",
		Title:   "Apply patch",
		Reason:  "Modifies build config and hidden\u200btext",
		Command: "git apply patch.diff",
		Keys:    []string{"shell:git apply"},
		Edits: []*agentv1.Edit{
			{Path: "a.go", Before: strPtr("old\n"), After: strPtr("new\n")},
			{Path: "b.go", Before: strPtr("foo\n"), After: strPtr("bar\n")},
		},
		Choices: []*agentv1.Choice{
			{Value: "once", Label: "Run once"},
			{Value: "session", Label: "Trust session"},
			{Value: "deny", Label: "Reject"},
		},
	}
	h := renderDock(t, style.Size{W: 120, H: 40}, DockProps{
		Snap: rt.PromptSnapshot{Items: []rt.PromptItem{{Kind: rt.PromptApproval, Key: "ap-1", SessionID: "s1", Approval: ap}}},
		H: Handlers{
			OnApprove: func(_, _ string, sc agentv1.ApprovalScope) { approvedScope = sc },
			OnDeny:    func(_, _, reason string) { deniedReason = reason },
		},
	})
	if len(h.Find(utility.Query{Text: "Modifies build config"})) == 0 {
		t.Fatal("missing approval Reason alongside Title")
	}
	if len(h.Find(utility.Query{Text: "a.go"})) == 0 || len(h.Find(utility.Query{Text: "b.go"})) == 0 {
		t.Fatal("missing multi-edit previews for a.go and b.go")
	}
	if len(h.Find(utility.Query{Text: "shell:git apply"})) == 0 {
		t.Fatal("missing trust Keys display")
	}
	if len(h.Find(utility.Query{Text: "hidden characters"})) == 0 {
		t.Fatal("missing hidden Unicode warning")
	}
	if len(h.Find(utility.Query{Text: "Run once"})) == 0 || len(h.Find(utility.Query{Text: "Trust session"})) == 0 {
		t.Fatal("dynamic Choices labels not rendered")
	}

	h.Click(h.Get(utility.Query{ID: "ap-once"}))
	h.Advance(40 * time.Millisecond)
	if approvedScope != agentv1.ApprovalScope_APPROVAL_SCOPE_ONCE {
		t.Fatalf("approvedScope = %v, want ONCE", approvedScope)
	}

	// Deny with reason flow.
	h.Click(h.Get(utility.Query{ID: "ap-deny-reason-toggle"}))
	h.Advance(40 * time.Millisecond)
	h.Click(h.Get(utility.Query{ID: "ap-deny-reason"}))
	h.Type("not safe")
	h.Press("enter")
	h.Advance(40 * time.Millisecond)
	if deniedReason != "not safe" {
		t.Fatalf("deniedReason = %q, want %q", deniedReason, "not safe")
	}
}

func TestPromptDockCompact80x24FocusableAndReadOnly(t *testing.T) {
	var approved bool
	ap := &agentv1.Approval{
		Id:      "ap-compact",
		Title:   "Run tests",
		Command: "go test ./...",
	}
	h := renderDock(t, style.Size{W: 80, H: 24}, DockProps{
		Snap: rt.PromptSnapshot{Items: []rt.PromptItem{{Kind: rt.PromptApproval, Key: "ap-compact", SessionID: "s1", Approval: ap}}},
		H: Handlers{
			OnApprove: func(_, _ string, _ agentv1.ApprovalScope) { approved = true },
		},
	})
	btn := h.Get(utility.Query{ID: "ap-once"})
	btn.Focus()
	h.Advance(20 * time.Millisecond)
	h.Press("enter")
	h.Advance(40 * time.Millisecond)
	if !approved {
		t.Fatal("pressing Enter on focused compact approval button did not fire OnApprove")
	}

	// ReadOnly disables approval actions.
	approved = false
	hRO := renderDock(t, style.Size{W: 80, H: 24}, DockProps{
		ReadOnly: true,
		Snap:     rt.PromptSnapshot{Items: []rt.PromptItem{{Kind: rt.PromptApproval, Key: "ap-compact", SessionID: "s1", Approval: ap}}},
		H: Handlers{
			OnApprove: func(_, _ string, _ agentv1.ApprovalScope) { approved = true },
		},
	})
	hRO.Click(hRO.Get(utility.Query{ID: "ap-once"}))
	hRO.Advance(40 * time.Millisecond)
	if approved {
		t.Fatal("ReadOnly dock should not fire OnApprove")
	}
}

func TestPromptDockQuestionsMultiSelectOtherAndBack(t *testing.T) {
	submitted := map[string][]string{}
	qb := &agentv1.Questions{
		Id:   "q-batch",
		From: "planner",
		Questions: []*agentv1.Question{
			{Id: "q1", Text: "First question", Choices: []string{"Alpha", "Beta"}},
			{Id: "q2", Text: "Pick features", MultiSelect: true, Choices: []string{"Auth", "Logs"}},
			{Id: "q3", Text: "Choose target", Closed: false, Choices: []string{"Prod"}},
		},
		// Pre-answer q1 so qStep starts at q2 (index 1).
		Answers: map[string]*agentv1.Answer{
			"q1": {Values: []string{"Alpha"}},
		},
	}
	h := renderDock(t, style.Size{W: 120, H: 36}, DockProps{
		Snap: rt.PromptSnapshot{Items: []rt.PromptItem{{Kind: rt.PromptQuestions, Key: "q-batch", SessionID: "s1", Questions: qb}}},
		H: Handlers{
			OnAnswerQ: func(_, _, qID string, vals []string) { submitted[qID] = append([]string(nil), vals...) },
		},
	})
	if len(h.Find(utility.Query{Text: "planner"})) == 0 {
		t.Fatal("missing From attribution")
	}
	if len(h.Find(utility.Query{Text: "Pick features"})) == 0 {
		t.Fatal("qStep did not start at first unanswered question (q2)")
	}
	// Back button steps back to q1.
	h.Click(h.Get(utility.Query{ID: "q-back"}))
	h.Advance(40 * time.Millisecond)
	if len(h.Find(utility.Query{Text: "First question"})) == 0 {
		t.Fatal("Back button did not return to q1")
	}
	// Submit q1 keeping Alpha, moving to q2.
	h.Click(h.Get(utility.Query{ID: "q-submit"}))
	h.Advance(40 * time.Millisecond)
	// Now on q2 (MultiSelect): check both Auth and Logs, then submit.
	h.Click(h.Get(utility.Query{ID: "q-opt-0"}))
	h.Click(h.Get(utility.Query{ID: "q-opt-1"}))
	h.Click(h.Get(utility.Query{ID: "q-submit"}))
	h.Advance(40 * time.Millisecond)
	// Now on q3 (!Closed): type custom Other answer and submit.
	h.Click(h.Get(utility.Query{ID: "q-other"}))
	h.Type("Staging")
	h.Click(h.Get(utility.Query{ID: "q-submit"}))
	h.Advance(60 * time.Millisecond)

	if !slices.Equal(submitted["q1"], []string{"Alpha"}) {
		t.Fatalf("q1 = %v, want [Alpha]", submitted["q1"])
	}
	if !slices.Equal(submitted["q2"], []string{"Auth", "Logs"}) {
		t.Fatalf("q2 = %v, want [Auth Logs]", submitted["q2"])
	}
	if !slices.Equal(submitted["q3"], []string{"Staging"}) {
		t.Fatalf("q3 = %v, want [Staging]", submitted["q3"])
	}
}

func TestPromptDockConnectionLabelsAndCountdown(t *testing.T) {
	if got := connectionActionLabel("display"); got != "Suggested connections" {
		t.Fatalf("connectionActionLabel(display) = %q", got)
	}
	if got := connectionActionLabel("install"); got != "MCP connection" {
		t.Fatalf("connectionActionLabel(install) = %q", got)
	}
	if got := connectionActionLabel("authorize"); got != "MCP sign-in" {
		t.Fatalf("connectionActionLabel(authorize) = %q", got)
	}

	op := &mcpv1.Operation{
		Id:       "op-auth",
		Session:  "s1",
		Action:   "connect",
		Deadline: timestamppb.New(time.Now().Add(90 * time.Second)),
		Targets: []*mcpv1.Target{{
			Name:       "github",
			State:      "initiated",
			ConnectUrl: "https://example.com/oauth/authorize?client_id=abc&scope=repo+read:org&state=xyz1234567890",
			Signin:     "si-1",
		}},
	}
	h := renderDock(t, style.Size{W: 80, H: 24}, DockProps{
		Snap: rt.PromptSnapshot{Items: []rt.PromptItem{{Kind: rt.PromptConnection, Key: "op-auth", SessionID: "s1", Connection: op}}},
	})
	if len(h.Find(utility.Query{Text: "Times out in"})) == 0 {
		t.Fatal("missing 'Times out in' countdown")
	}
	if len(h.Find(utility.Query{Text: "Continues in"})) > 0 {
		t.Fatal("stale 'Continues in' wording still rendered")
	}
}
