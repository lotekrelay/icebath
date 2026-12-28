package model

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// settingOf returns a setting with a value to save.
func settingOf(key string, value any) icebath.SettingValue {
	return icebath.SettingValue{Key: key, Value: value}
}

// chain returns the profile's fallback models.
func (w *window) chain() []string {
	w.Helper()
	answer, err := config(w.env).Get(context.Background(), &configv1.GetRequest{Key: keyFallbacks})
	if err != nil {
		w.Fatal(err)
	}
	return (&settings{found: map[string]*configv1.Setting{keyFallbacks: answer.GetSetting()}}).chain()
}

func TestReasoning(t *testing.T) {
	w := start(t, true, wide)
	id := w.session()
	w.open("reasoning", "high")
	w.see("How much the model thinks")
	w.see("model-a")
	w.see("Thinks at length")
	w.show("Reasoning efforts")
	w.h.Press("u")
	w.until("the session's effort", func() bool { r := w.chat(id); return r.GetOwnEffort() && r.GetEffort() == "high" })
	w.see("chosen for this session")
	w.h.Press("x")
	w.until("the default effort", func() bool { return !w.chat(id).GetOwnEffort() })
	w.h.Press("m")
	w.until("the model's effort", func() bool { return w.chat(id).GetModelEffort() == "high" })
	w.see("chosen for this model")
	w.h.Press("f")
	w.until("no effort for the model", func() bool { return w.chat(id).GetModelEffort() == "" })
	w.h.Press("g")
	w.until("the effort for new sessions", func() bool { return w.chat("").GetEffort() == "high" && w.chat(id).GetEffort() == "high" })
	w.see("the default for new sessions")
	w.h.Press("z")
	w.see("Let the model choose the effort")
	w.h.Press("y")
	w.until("no effort for new sessions", func() bool { return w.chat("").GetEffort() == "" })

	// Without a session, the same keys change the profile.
	w.h.Act(func() { w.env.SetSession(kit.Session{}) })
	w.open("reasoning", "low")
	w.see("Use for new sessions")
	w.see("Thinks briefly")
	w.h.Press("m")
	w.until("the model's effort in the profile", func() bool { return w.chat("").GetModelEffort() == "low" })
	w.see("chosen for this model")
	w.h.Press("f")
	w.until("no effort for the model in the profile", func() bool { return w.chat("").GetModelEffort() == "" })
	w.h.Press("enter")
	w.until("the profile's effort", func() bool { return w.chat("").GetEffort() == "low" })
}

func TestPersonalities(t *testing.T) {
	w := start(t, true, tall)
	w.open("personality", "")
	w.see("The agent talks in its own way")
	w.show("Personalities")
	w.h.Press("a")
	w.see("Who the agent is")
	w.write("Name", "calm")
	w.write("Tone", "warm and patient")
	w.show("Personality form")
	w.button("Save")
	w.gone("Who the agent is")
	w.open("personality", "calm")
	w.see("warm and patient")
	w.h.Press("u")
	w.see("● calm")
	w.show("Personality in use")

	w.h.Press("d")
	w.see("Remove the personality calm?")
	w.h.Press("y")
	w.until("no saved personalities", func() bool {
		r, err := agent(w.env).Personalities(context.Background(), &agentv1.PersonalitiesRequest{})
		return err == nil && len(r.GetPersonalities()) == 0
	})
	w.see("● none")

	// In a session, the choice applies to the session and the profile.
	w.session()
	w.open("personality", "pirate")
	w.see("Tech-savvy pirate")
	w.h.Press("u")
	w.see("● pirate")
	w.open("personality", "none")
	w.see("● pirate")
	w.h.Press("u")
	w.see("● none")
}

func TestQuickCommands(t *testing.T) {
	w := start(t, false, wide)
	w.open("quick-commands", "")
	w.see("There are no quick commands")
	w.h.Press("a")
	w.see("runs on the server's computer")
	w.write("Name", "hello")
	w.write("Command to run", "echo good morning")
	w.show("Quick command form")
	w.button("Save")
	w.gone("runs on the server's computer")
	w.see("echo good morning")
	w.show("Quick commands")
	w.h.Press("u")
	w.see("good morning")
	w.h.Press("esc")
	w.h.Press("d")
	w.see("Remove the quick command /hello?")
	w.h.Press("y")
	w.see("There are no quick commands")
	r, err := agent(w.env).QuickCommands(context.Background(), &agentv1.QuickCommandsRequest{})
	if err != nil || len(r.GetCommands()) != 0 {
		t.Fatalf("The quick commands are %v, %v.", r, err)
	}
}

func TestSize(t *testing.T) {
	w := start(t, true, wide)
	w.open("size", "")
	w.see("Per message")
	w.show("Prompt size")
	w.tab("Tools")
	w.see("Toolset")
	w.show("Prompt tools")
	w.tab("Files")
	w.show("Prompt files")
	w.tab("Every surface")
	w.see("(this window)")
	w.gone("...")
	w.show("Every surface")
	w.h.Press("s")
	w.see("Where the session runs")
	w.h.Type("Jobs")
	w.pick()
	w.gone("Where the session runs")
	w.see("Surface  Jobs")
	w.open("size", "@default desktop")
	w.see("Surface  Desktop apps")

	// The chosen folder has an instructions file.
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "AGENTS.md"), []byte("Water the roses."), 0o600); err != nil {
		t.Fatal(err)
	}
	w.h.Press("f")
	w.see("Folder on the server's computer")
	w.h.Press("ctrl+u")
	w.h.Type(folder)
	w.h.Press("enter")
	w.gone("Folder on the server's computer")
	w.tab("Files")
	w.see("AGENTS.md")

	// The slash command measures another profile, and explains the problem when the profile does not exist.
	w.open("size", "@garden")
	w.see("A new session's prompt in the profile garden.")
	w.gone("Loading")
	w.show("Another profile")
}
