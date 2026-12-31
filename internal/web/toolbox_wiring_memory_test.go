package web

import (
	"slices"
	"strings"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1/memoryv1connect"
)

// wiringNotes returns the entries of a note file as the server has them.
func wiringNotes(r *rig, target string) []string {
	r.t.Helper()
	for _, found := range ask(r, memoryv1connect.NewMemoryServiceClient(r.Conn).State, &memoryv1.StateRequest{}).GetTargets() {
		if found.GetName() == target {
			return found.GetEntries()
		}
	}
	return nil
}

// TestToolboxMemory corrects a memory, forgets another, takes a waiting change and turns one down, and looks at it all over time.
func TestToolboxMemory(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "memory/memory", Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		client := memoryv1connect.NewMemoryServiceClient(r.Conn)
		for _, text := range []string{"The tests run with make check.", "Deploys go out on Mondays.", "The door on the second floor sticks."} {
			ask(r, client.Add, &memoryv1.AddRequest{Target: "memory", Text: text})
		}
		ask(r, client.Add, &memoryv1.AddRequest{Target: "user", Text: "Likes short answers."})
	}})
	client := memoryv1connect.NewMemoryServiceClient(r.Conn)
	r.Until("the notes", wiringPage+`?.querySelectorAll('.grid tbody tr[data-row]').length === 3`)
	r.Press("Escape")
	r.Until("characters", wiringPage+`.querySelector('.facts').innerText.includes('characters')`)
	r.Shot("memory")

	r.Reach("The tests run with make check.")
	r.Press("ArrowDown", "Enter")
	r.Until("the entry", inDialog+` && document.activeElement.value === 'Deploys go out on Mondays.'`)
	r.Clear()
	r.Type("Deploys go out on Tuesdays.")
	r.Shot("memory-correct")
	r.Reach("Save it")
	r.Press("Enter")
	r.Eventually("the corrected entry", func() bool { return slices.Contains(wiringNotes(r, "memory"), "Deploys go out on Tuesdays.") })
	r.Until("the page with it", `!`+inDialog+` && `+wiringPage+`.innerText.includes('on Tuesdays')`)
	r.Reach("The tests run with make check.")
	r.Press("End", "Delete")
	r.Until("the question", inDialog+`?.innerText.includes('The door on the second floor sticks.')`)
	r.ReachBack("Forget it")
	r.Press("Enter")
	want := []string{"The tests run with make check.", "Deploys go out on Tuesdays."}
	r.Eventually("exactly the two entries", func() bool { return slices.Equal(wiringNotes(r, "memory"), want) })

	// More than there is room for stays in the form, with the reason.
	r.Press("n")
	r.Until("the form", inDialog+` && document.activeElement.matches('textarea')`)
	r.Type("The release notes are written by whoever merged last.")
	r.Reach("Add it")
	r.Press("Enter")
	r.Eventually("the new entry", func() bool { return len(wiringNotes(r, "memory")) == 3 })
	r.Until("no dialog", `!`+inDialog)

	// The agent asks before it writes, and what nobody answered in time waits. One change is taken and one is turned down.
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "approvals.timeout", Value: "2", Consented: true})
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "memory.write_approval", Value: "true", Consented: true})
	m.On("remember this", say{Tool: "memory", Args: map[string]any{"target": "memory", "operations": []any{map[string]any{"action": "add", "content": "The staging server restarts at noon."}}}}, say{Text: "Asked."})
	m.On("remember that", say{Tool: "memory", Args: map[string]any{"target": "user", "operations": []any{map[string]any{"action": "add", "content": "Is called by the wrong name."}}}}, say{Text: "Asked."})
	begin(r, "Please remember this.")
	begin(r, "Please remember that.")
	r.Eventually("two waiting changes", func() bool { return len(ask(r, client.State, &memoryv1.StateRequest{}).GetPending()) == 2 })
	r.Visit("memory?tab=pending")
	r.Until("both", wiringPage+`.querySelectorAll('.ask .diff').length === 2`)
	r.Shot("memory-pending")
	for range 2 {
		var first string
		r.Eval(wiringPage+`.querySelector('.ask .diff').innerText`, &first)
		n := len(ask(r, client.State, &memoryv1.StateRequest{}).GetPending())
		if strings.Contains(first, "staging") {
			r.Reach("Take it")
		} else {
			r.Reach("Turn it down")
		}
		r.Press("Enter")
		r.Eventually("one less", func() bool { return len(ask(r, client.State, &memoryv1.StateRequest{}).GetPending()) == n-1 })
		r.Until("one less on the page", wiringPage+`.querySelectorAll('.ask .diff').length === `+string(rune('0'+n-1)))
	}
	if !slices.Contains(wiringNotes(r, "memory"), "The staging server restarts at noon.") || slices.Contains(wiringNotes(r, "user"), "Is called by the wrong name.") {
		t.Errorf("After the answers the server holds %q and %q.", wiringNotes(r, "memory"), wiringNotes(r, "user"))
	}

	// What it learned, over time.
	r.Visit("memory?tab=journey")
	r.Until("the chart and the entries", wiringPage+`.querySelector('svg.chart') && `+wiringPage+`.querySelectorAll('.srv').length >= 4`)
	r.Shot("memory-journey")
	r.Visit("memory?tab=services")
	r.Until("the services", wiringPage+`.querySelector('.tabbody .srv, .tabbody .empty, .tabbody .line')`)
	r.Shot("memory-services")

	// Erasing says what it would take before it takes it.
	r.Visit("memory/user?tab=notes")
	r.Until("the notes about the person", wiringPage+`.querySelector('.srv[aria-current] b') && `+wiringPage+`.querySelectorAll('.grid tbody tr[data-row]').length === 1`)
	r.Reach("Erase")
	r.Press("Enter")
	r.Until("what it would take", inDialog+`?.querySelector('.line')`)
	r.Shot("memory-erase")
	if len(wiringNotes(r, "user")) != 1 {
		t.Error("Looking at what would be erased erased it.")
	}
	r.Reach("Erase them")
	r.Press("Enter")
	r.Eventually("nothing about the person", func() bool { return len(wiringNotes(r, "user")) == 0 })
	if len(wiringNotes(r, "memory")) != 4 {
		t.Errorf("The other notes are %q.", wiringNotes(r, "memory"))
	}
}
