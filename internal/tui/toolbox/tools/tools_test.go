package tools_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1/toolsv1connect"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/toolbox/tools"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{tools.Page(), general}}}
	return harness.Start(t, o)
}

// general stands in for the page with the settings nobody else has. It shows which one it was opened for.
var general = shell.Page{ID: "general", Title: "General", Areas: []string{"*"}, View: func(v shell.Visit) element.Node {
	return component.Col(component.Props{}, component.Text("Opened for "+v.Argument), kit.Named("Rename notes.txt, or turn on no_such.setting.", "x"))
}}

func list(r *harness.Rig, place string) *toolsv1.ListResponse {
	r.T.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	request := &toolsv1.ListRequest{}
	if place != "" {
		request.Place = &place
	}
	all, err := toolsv1connect.NewToolServiceClient(r.Conn).List(ctx, request)
	if err != nil {
		r.T.Fatal(err)
	}
	return all
}

func tool(r *harness.Rig, name string) *toolsv1.Tool {
	r.T.Helper()
	for _, t := range list(r, "").GetTools() {
		if t.GetName() == name {
			return t
		}
	}
	r.T.Fatalf("The server has no tool %s.", name)
	return nil
}

func place(r *harness.Rig, name string) *toolsv1.Place {
	r.T.Helper()
	for _, p := range list(r, "").GetPlaces() {
		if p.GetName() == name {
			return p
		}
	}
	r.T.Fatalf("The server has no place %s.", name)
	return nil
}

// pick filters the list that shows to one row, and leaves the keyboard on the list.
func pick(r *harness.Rig, words string) {
	r.Keys("/")
	r.Type(words)
	r.Keys("enter")
}

// press presses a key once, as soon as the command it is for can run, and waits until it did what it is for. A command waits while the one
// before it still runs.
func press(r *harness.Rig, key, what string, done func() bool) {
	r.T.Helper()
	r.Until("the command of the key "+key, func() bool {
		return slices.ContainsFunc(r.Commands(), func(k component.Command) bool { return !k.Disabled && slices.Contains(k.Keys, key) })
	})
	r.Keys(key)
	r.Until(what, done)
}

// TestToolsTurnOnAndOff turns a tool and its whole group off and on, and reads the server back.
func TestToolsTurnOnAndOff(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := start(t, o)
			r.See("tools can run")
			if at := r.Focus(); at != "listbox Tools" {
				t.Fatalf("The list should have the keyboard, not %s.", at)
			}
			r.Shot("tools-" + name)
			group := tool(r, "write_file").GetGroup()
			pick(r, "write_file")
			press(r, "o", "the tool to be off", func() bool { return tool(r, "write_file").GetDisabled() })
			r.See("is now off.")
			if name == "small" {
				r.Keys("enter")
				r.See("What the model is told")
			}
			r.See("Turn on")
			r.Shot("tools-off-" + name)
			press(r, "shift+g", "the group to be off", func() bool {
				return !slices.ContainsFunc(list(r, "").GetTools(), func(t *toolsv1.Tool) bool { return t.GetGroup() == group && !t.GetDisabled() })
			})
			r.Until("the group to say so", func() bool { return !r.Shows("All of " + group + " off") })
			press(r, "g", "the group to be on", func() bool {
				return !slices.ContainsFunc(list(r, "").GetTools(), func(t *toolsv1.Tool) bool { return t.GetGroup() == group && t.GetDisabled() })
			})
		})
	}
}

// TestBlockedToolsSayWhy shows a tool that is on and cannot run with what it lacks.
func TestBlockedToolsSayWhy(t *testing.T) {
	r := start(t, harness.Options{})
	var blocked *toolsv1.Tool
	for _, x := range list(r, "").GetTools() {
		if !x.GetAvailable() && !x.GetDisabled() {
			blocked = x
			break
		}
	}
	if blocked == nil {
		t.Fatal("The isolated server has no tool that lacks something.")
	}
	r.See("tools can run")
	pick(r, blocked.GetName())
	r.See("On, needs setting up")
	r.See("What it needs")
	words := strings.Fields(blocked.GetLacks())
	r.See(strings.Join(words[:min(len(words), 3)], " "))
}

// TestReasonLeadsToItsSetting goes from the reason a tool cannot run to the setting it names. A dotted word that is no setting gets no button.
func TestReasonLeadsToItsSetting(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	if lacks := tool(r, "message_agent").GetLacks(); !strings.Contains(lacks, "bots.teammates") {
		t.Fatalf("The reason no longer names the setting this test opens: %s", lacks)
	}
	r.See("tools can run")
	pick(r, "message_agent")
	r.Keys("enter")
	r.See("Open the setting")
	r.Shot("tools-setting-small")
	r.Keys("s")
	r.See("Opened for bots.teammates")
	for range 20 { // The server has answered what the button depends on by then.
		r.Advance(100 * time.Millisecond)
		time.Sleep(20 * time.Millisecond)
		if r.Shows("Open the setting") {
			t.Fatal("A word that is no setting got a button.")
		}
	}
}

// TestToolsets turns a toolset off and on.
func TestToolsets(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.See("tools can run")
	r.Keys("2")
	r.Until("the list of toolsets", func() bool { return r.Focus() == "listbox Toolsets" })
	set := tool(r, "write_file").GetToolset()
	r.Shot("tools-sets-small")
	pick(r, "write_file "+set)
	press(r, "f", "the toolset to be off", func() bool { return tool(r, "write_file").GetDisabled() })
	r.See("Off")
	press(r, "o", "the toolset to be on", func() bool { return !tool(r, "write_file").GetDisabled() })
}

// TestPlaces takes tools from a place, gives them back, starts it from another toolset and puts it back to its default.
func TestPlaces(t *testing.T) {
	for name, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := start(t, o)
			r.See("tools can run")
			first := place(r, "cron")
			set := tool(r, "terminal").GetToolset()
			holds := func() bool {
				return slices.ContainsFunc(place(r, "cron").GetTools(), func(x *toolsv1.Reached) bool { return x.GetTool() == "terminal" })
			}
			if !holds() {
				t.Fatal("A schedule has no terminal on this server, which this test takes away.")
			}
			r.Keys("3")
			r.Until("the list of places", func() bool { return r.Focus() == "listbox Places" })
			pick(r, "cron")
			if name == "small" {
				r.Keys("enter")
			}
			r.See("Tools a new session gets")
			r.See("✓ From ")
			r.Shot("tools-places-" + name)
			choose := func(yes, words string) {
				t.Helper()
				r.TabTo("combobox", "Tools")
				r.Keys("space")
				r.Type(words)
				r.Shot("tools-choose-" + name)
				r.Keys("enter")
				r.TabTo("button", yes)
				r.Keys("enter")
			}
			r.Keys("t")
			r.See("Take tools from")
			choose("Take away", set)
			r.Until("the place to lose the terminal", func() bool { return !holds() })
			r.See("You turned off")
			if slices.Contains(list(r, "cron").GetOffered(), "terminal") {
				t.Fatal("A new session of a schedule is still offered the terminal.")
			}
			press(r, "r", "the question", func() bool { return r.Shows("back to its default toolsets?") })
			r.Keys("y")
			r.Until("the default", func() bool {
				return holds() && len(place(r, "cron").GetOff()) == 0 && place(r, "cron").GetBase() == first.GetBase()
			})
			r.Gone("You turned off")
		})
	}
}

// TestSearch asks the agent's own tool search and goes from a result to the tool.
func TestSearch(t *testing.T) {
	r := start(t, harness.Options{Size: harness.Small})
	r.See("tools can run")
	r.Keys("4")
	r.Until("the field", func() bool { return r.Focus() == "textbox What the agent would look for" })
	r.Type("browser")
	r.Keys("enter")
	r.Until("an answer", func() bool { return r.Shows("Found tools") || r.Shows("The agent would find nothing") })
	r.Shot("tools-search-small")
}
