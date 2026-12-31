package settings_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	setupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/setup/v1/setupv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// plan returns the run as the server has it now.
func plan(t *testing.T, conn link.Conn) *setupv1.PlanResponse {
	t.Helper()
	got, err := setupv1connect.NewSetupServiceClient(conn).Plan(background(t), &setupv1.PlanRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func step(p *setupv1.PlanResponse, id string) *setupv1.Step {
	if i := slices.IndexFunc(p.GetSteps(), func(s *setupv1.Step) bool { return s.GetId() == id }); i >= 0 {
		return p.GetSteps()[i]
	}
	return nil
}

// TestSetupOnAServerThatIsSetUp opens the page, which starts nothing, runs setup, takes a step that the server proves with a real reply,
// and reads that the run is over.
func TestSetupOnAServerThatIsSetUp(t *testing.T) {
	m := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { m.Connect(t, conn) }})
	r.Go("Setup")
	r.See("Filter steps")
	has(r, "listbox steps")
	r.Advance(time.Second)
	if plan(t, r.Conn).GetProgress().GetStarted() != nil {
		t.Fatal("Opening the page started a run.")
	}
	r.Shot("setup-wide")
	r.Keys("g")
	has(r, "listbox Language")
	if plan(t, r.Conn).GetProgress().GetStarted() == nil {
		t.Fatal("The steps show and the server has no run.")
	}
	r.Shot("setup-running")
	r.Keys("enter")
	has(r, "listbox Models")
	r.Keys("down", "enter")
	r.See("Setup is over, and the agent can reply.")
	r.Shot("setup-over")
	r.Until("the server to finish the run", func() bool { return plan(t, r.Conn).GetProgress().GetFinished() != nil })
	r.See("Run setup again")
	has(r, "listbox steps")
	now := plan(t, r.Conn)
	finished := now.GetProgress().GetFinished() != nil
	proved := slices.ContainsFunc(now.GetSteps(), func(s *setupv1.Step) bool { return s.GetProves() && s.GetProved() && s.GetNeeded() })
	providers, err := providerv1connect.NewProviderServiceClient(r.Conn).List(background(t), &providerv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !finished || !proved || providers.GetPrimaryModel() != "model-b" || len(m.Asked()) == 0 {
		t.Fatalf("The run should be finished with model-b proven by a reply. Finished %v, proved %v, model %s, %d replies.", finished, proved, providers.GetPrimaryModel(), len(m.Asked()))
	}

	// Again, and left before its end: the whole run is skipped.
	r.See("Run setup again")
	r.Keys("g")
	r.Until("the new run", func() bool { return plan(t, r.Conn).GetProgress().GetFinished() == nil })

	// Left for later, the same run goes on.
	began := plan(t, r.Conn).GetProgress().GetStarted().AsTime()
	r.TabTo("button", "Leave it for later")
	r.Keys("enter")
	r.See("Go on with setup")
	has(r, "listbox steps")
	r.Keys("g")
	r.See("Skip setup")
	if again := plan(t, r.Conn).GetProgress().GetStarted().AsTime(); !again.Equal(began) {
		t.Fatalf("Going on began another run at %s in place of the one from %s.", again, began)
	}
	r.TabTo("button", "Skip setup")
	r.Keys("enter")
	r.See("Setup is over")
	has(r, "listbox steps")
	if plan(t, r.Conn).GetDue() {
		t.Fatal("The skipped run is still open.")
	}
}

// TestSetupOnAFreshServer skips every step of the run on a server without anything, one at a time, and brings one back.
func TestSetupOnAFreshServer(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.Go("Setup")
	r.See("The agent cannot reply yet.")
	r.Advance(time.Second)
	if plan(t, r.Conn).GetProgress().GetStarted() != nil {
		t.Fatal("Opening the page started a run.")
	}
	r.Shot("setup-small")
	r.Keys("g")
	has(r, "listbox Language")
	skipped := func() []string { return plan(t, r.Conn).GetProgress().GetSkipped() }
	for n := 0; n < 12 && !r.Shows("Setup is over"); n++ {
		before := skipped()
		r.Until("a step to skip, or the end", func() bool { return r.Shows("Skip this step") || r.Shows("Setup is over") || r.Shows("Skip setup") })
		if !r.Shows("Skip this step") {
			break
		}
		r.TabTo("button", "Skip this step")
		r.Keys("enter")
		r.Until("the server to skip the step", func() bool { return len(skipped()) > len(before) || !plan(t, r.Conn).GetDue() })
	}
	if len(skipped()) == 0 {
		t.Fatal("No step was skipped.")
	}
	if plan(t, r.Conn).GetDue() {
		r.TabTo("button", "Skip setup")
		r.Keys("enter")
	}
	r.See("Setup is over. The agent cannot reply yet.")
	has(r, "listbox steps")
	r.Shot("setup-skipped-small")

	// A skipped step comes back from the list.
	id := skipped()[0]
	pick(r, "small", step(plan(t, r.Conn), id).GetTitle())
	r.TabTo("button", "Bring it back")
	r.Keys("enter")
	r.Until("the step to wait again", func() bool { return !slices.Contains(skipped(), id) })
}

// TestResetAsksFirst brings every setting back to its default once the person agreed, and keeps a copy of the file.
func TestResetAsksFirst(t *testing.T) {
	m := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { m.Connect(t, conn) }})
	r.Go("Agent")
	r.See("Max steps")
	r.Keys("/")
	r.Type("agent.max_turns")
	r.Keys("enter")
	has(r, "textbox")
	r.Type("9")
	r.Keys("enter")
	r.Until("the setting", func() bool { return setting(t, r.Conn, "agent.max_turns").GetValue() == "9" })
	r.Go("Setup")
	r.See("Filter steps")
	r.Keys("shift+x")
	r.See("Reset every setting of this profile?")
	r.Shot("setup-reset")
	r.Keys("esc")
	r.Gone("Reset every setting of this profile?")
	if setting(t, r.Conn, "agent.max_turns").GetValue() != "9" {
		t.Fatal("The settings went although the person said no.")
	}
	r.Keys("shift+x")
	r.See("Reset every setting of this profile?")
	r.Keys("y")
	r.Until("the defaults", func() bool { return !setting(t, r.Conn, "agent.max_turns").GetChanged() })
	r.Until("where the copy is", func() bool { return strings.Contains(r.Text(), "Reset the settings") })
}
