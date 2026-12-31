package knobs_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// TestCommandsOpenControls types the commands the server answers with a control, before the first message and after it.
func TestCommandsOpenControls(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{})
	r.See("model-a")
	for _, round := range []string{"a new conversation", "one that goes on"} {
		for _, one := range []struct{ line, title string }{{"/model", "Model"}, {"/reasoning", "Reasoning effort"}, {"/personality", "Personality"}} {
			r.Type(one.line)
			r.Keys("enter")
			r.Until("the control of "+one.line+" in "+round, func() bool {
				return r.Shows("Type to filter") && len(r.Find(utility.Query{Role: "dialog", Label: one.title})) == 1
			})
			r.Keys("esc")
			settled(r)
		}
	}
	// Coming back to the page opens nothing.
	r.Go("Providers")
	r.See("The page of providers")
	r.Keys("esc")
	field(r)
	if r.Shows("Type to filter") {
		t.Fatalf("Coming back opened a control again:\n%s", r.Text())
	}
}

// TestKeptByTheAdministrator has the administrator's file hold an entry of each table and the approval mode. The server refuses to take
// them away, and the panel says so.
func TestKeptByTheAdministrator(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(`agent:
  aliases:
    firm: {model: model-b}
  quick_commands:
    house: {type: exec, command: echo rules}
  prompt:
    personalities:
      formal: {system_prompt: Answer formally.}
approvals:
  mode: smart
`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ICEBATH_MANAGED_DIR", dir)
	r := start(t, nil, harness.Options{})
	panel(r, "2")
	r.Until("the shortcuts to have the focus", func() bool { return r.Focus() == "listbox Shortcuts" })
	r.See("firm")
	for _, name := range []string{"firm", "/house", "formal"} {
		r.Keys("home")
		r.Until("the entry "+name, func() bool {
			if find(r, name) {
				return true
			}
			r.Keys("down")
			return false
		})
		r.Keys("x")
		r.See("This cannot be undone")
		r.Keys("y")
		r.Gone("This cannot be undone")
		r.See("dministrator")
		shot(r, "kept"+filepath.Base(name))
		if n := len(lists(t, r)); n != 3 {
			t.Fatalf("The administrator's entries went: %v", lists(t, r))
		}
	}
	r.Keys("esc")
	r.Gone("New shortcut")
	r.Keys("alt+o")
	r.See("What holds here")
	r.Type("yolo")
	r.Keys("enter")
	r.See("Your administrator allows nothing that asks less than Smart")
	if r.Shows("Never") {
		t.Fatalf("The picker offers what the administrator rules out:\n%s", r.Text())
	}
	shot(r, "approvals-pinned")
}

// TestInTheLight looks at the package on a light terminal.
func TestInTheLight(t *testing.T) {
	r := start(t, harness.NewModel(t), harness.Options{Light: true})
	r.Type("hello")
	r.Keys("enter")
	r.See("% of")
	for _, one := range []struct{ key, name string }{{"alt+m", "model"}, {"alt+e", "effort"}, {"alt+s", "speed"}} {
		r.Keys(one.key)
		r.See("Applies to")
		if one.name == "model" {
			r.See("model-b")
		}
		shot(r, "light-"+one.name)
		r.Keys("esc")
		settled(r)
	}
	r.Keys("alt+o")
	r.See("What holds here")
	shot(r, "light-menu")
	r.Keys("esc")
	field(r)
	panel(r, "")
	r.See("Messages while busy")
	shot(r, "light-settings")
	r.Keys("2")
	r.See("Pirate")
	shot(r, "light-shortcuts")
	r.Keys("s")
	r.See("New shortcut")
	r.Until("the form", func() bool { return r.Focused() != nil && r.Focused().Role() == "textbox" })
	shot(r, "light-form")
	r.Keys("esc", "3")
	r.See("Fallback models")
	shot(r, "light-checks")
	r.Keys("esc")
	field(r)
	choose(r, "yolo", "never")
	r.See("Let the agent do more")
	shot(r, "light-ask")
	r.Keys("y")
	settled(r)
	r.See("Approvals are off")
	shot(r, "light-off")
}

// TestAConversationOfASubagent looks at the row of a conversation no window can write to: one a subagent of a schedule works in.
func TestAConversationOfASubagent(t *testing.T) {
	model := harness.NewModel(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	model.On("Hand it over", harness.Say{Tool: "delegate_task", Args: map[string]any{"tasks": []any{map[string]any{"goal": "Count the stars"}}}}, harness.Say{Text: "It works on it."})
	model.On("Count the stars", harness.Say{Text: "Many.", Until: hold})
	r, _ := behind(t, model)
	jobs := cronv1connect.NewCronServiceClient(r.Conn)
	saved, err := jobs.Save(background(t), &cronv1.SaveRequest{Changes: &cronv1.Changes{Name: new("Work"), Prompt: new("Hand it over"), Schedule: new("every 24h")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.Run(background(t), &cronv1.RunRequest{Id: saved.GetJob().GetId()}); err != nil {
		t.Fatal(err)
	}
	other = ""
	r.Until("the subagent's conversation", func() bool {
		listed, err := sessionsv1connect.NewSessionServiceClient(r.Conn).List(background(t), &sessionsv1.ListRequest{Filter: &sessionsv1.Filter{Relations: []string{"subagent"}, IncludeChildren: true}})
		if err != nil || len(listed.GetSessions()) != 1 {
			return false
		}
		other = listed.GetSessions()[0].GetId()
		return slices.ContainsFunc(model.Asked(), func(asked string) bool { return strings.Contains(asked, "Count the stars") })
	})
	r.Keys("alt+f11")
	r.See("This conversation takes no messages here")
	rows(t, r, "subagent", "model-a", "messages here")
}
