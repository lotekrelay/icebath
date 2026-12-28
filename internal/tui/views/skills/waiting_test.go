package skills

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	cronv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/cron/v1/cronv1connect"
	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// writer gives the server a model that writes a skill. The skill's name follows the last colon in the prompt.
func writer(t *testing.T, env *kit.Env) {
	t.Helper()
	kittest.Model(t, env, func(asked kittest.Asked) kittest.Reply {
		role, text := asked.Last()
		if role == "tool" {
			return kittest.Reply{Text: "The skill is written."}
		}
		skill := strings.TrimSpace(text[strings.LastIndex(text, ":")+1:])
		args, _ := json.Marshal(map[string]any{"operations": []map[string]string{{"action": "create", "name": skill,
			"content": "---\nname: " + skill + "\ndescription: How to get ready for a trip.\n---\n\n# Trips\n\nTake the passport.\n"}}})
		return kittest.Reply{Tool: "skill_manage", Args: string(args)}
	})
}

// wants makes the agent write a skill in a scheduled job. The job runs unattended, so the change waits for an answer.
func wants(t *testing.T, env *kit.Env, skill string) {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), time.Minute)
	defer stop()
	jobs := cronv1connect.NewCronServiceClient(env.Conn())
	name, prompt, schedule := "Write "+skill, "Write the skill:"+skill, "every 24h"
	saved, err := jobs.Save(ctx, &cronv1.SaveRequest{Changes: &cronv1.Changes{Name: &name, Prompt: &prompt, Schedule: &schedule}})
	if err != nil {
		t.Fatal(err)
	}
	ran, err := jobs.Run(ctx, &cronv1.RunRequest{Id: saved.GetJob().GetId(), Wait: true})
	if err != nil {
		t.Fatal(err)
	}
	waits, err := service(env).Waiting(ctx, &skillsv1.WaitingRequest{Scope: scopeOf(env)})
	if err != nil {
		t.Fatal(err)
	}
	if len(waits.GetWrites()) == 0 {
		t.Fatalf("no change is waiting after the job, which ended with %s %s", ran.GetOutcome(), ran.GetFailure())
	}
}

func TestWaiting(t *testing.T) {
	env := kittest.Start(t, Views()...)
	writer(t, env)
	w := open(t, env, "skills", "pending", wide)
	w.see("without asking")
	w.Press("w")
	w.see("The agent asks before")
	wants(t, env, "packing")
	w.see("Take the passport")
	w.print()

	// The editor shows the change, and approving it writes the skill.
	w.Press("e")
	w.see("as JSON")
	w.print()
	w.Press("esc")
	w.gone("as JSON")
	w.Press("a")
	w.see("No skill changes are waiting")
	found := false
	for _, s := range listed(t, env).GetSkills() {
		found = found || s.GetName() == "packing"
	}
	if !found {
		t.Error("the skill was not written")
	}

	wants(t, env, "sailing")
	w.see("sailing")
	w.Press("x")
	w.see("Reject this change?")
	w.Press("y")
	w.see("No skill changes are waiting")

	// A change can be edited while it is waiting.
	wants(t, env, "hiking")
	waits, err := service(env).Waiting(context.Background(), &skillsv1.WaitingRequest{Scope: scopeOf(env)})
	if err != nil {
		t.Fatal(err)
	}
	w.see("hiking")
	revise(env, waits.GetWrites()[0])
	w.see("as JSON")
	w.press("Save")
	w.gone("as JSON")
	w.see("Edited by you")
	w.print()
}
