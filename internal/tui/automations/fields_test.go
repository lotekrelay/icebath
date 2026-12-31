package automations

import (
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
)

// TestAModelIsTakenWithTheProviderTheServerNames holds the choice of a model to what the server says of it: the keys it declares, and the value
// it gives each. A choice that leaves a declared key out is not taken, and says which.
func TestAModelIsTakenWithTheProviderTheServerNames(t *testing.T) {
	beside := []string{"cron.model_provider"}
	got, err := modelChosen(&configv1.Option{Value: "model-a", Sets: map[string]string{"cron.model_provider": `"acme"`}}, beside)
	if err != nil || got != (model{"acme", "model-a"}) {
		t.Errorf("The choice means %v, %v.", got, err)
	}
	for name, sets := range map[string]map[string]string{"another key": {"cron.provider": "acme"}, "no key": nil} {
		got, err := modelChosen(&configv1.Option{Value: "model-a", Title: "Model A", Sets: sets}, beside)
		if err == nil || got != (model{}) || !strings.Contains(err.Error(), "cron.model_provider") || !strings.Contains(err.Error(), "Model A") {
			t.Errorf("With %s the choice means %v, %v.", name, got, err)
		}
	}
	if _, err := modelChosen(&configv1.Option{Value: "model-a", Sets: map[string]string{"cron.model_provider": "acme"}}, nil); err == nil {
		t.Error("A choice whose provider the server does not declare is taken.")
	}
}

// TestAnEditSendsWhatChanged makes sure that a save never writes over what another client changed while the form was open.
func TestAnEditSendsWhatChanged(t *testing.T) {
	was := plan{name: "Report", prompt: "Look", schedule: "every 2h", deliver: "notice"}
	now := was
	now.schedule = " every 3h "
	c := now.changes(was)
	if c.GetSchedule() != "every 3h" || c.Name != nil || c.Prompt != nil || c.Deliver != nil || c.Model != nil || c.Attach != nil || c.CatchUp != nil {
		t.Errorf("The save sends %v.", c)
	}
}
