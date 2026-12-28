package memory

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	memoryv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/memory/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

const lintSkill = `---
name: lint-first
description: Lint the project before every commit
---

Lint first
==========
Run the linter, and fix what it says.
`

func TestJourney(t *testing.T) {
	env := kittest.Start(t, Views()...)
	skills := filepath.Join(home(t, env), "skills")
	put(t, filepath.Join(skills, "coding", "lint-first", "SKILL.md"), lintSkill)
	put(t, filepath.Join(skills, ".usage.json"),
		`{"lint-first": {"created_by": "agent", "use_count": 3, "state": "active", "created_at": "2026-05-04T10:00:00Z"}}`)
	remember(t, env, "memory", "Lint the project with golangci before every commit.")
	remember(t, env, "user", "Likes short answers.")

	// The server takes a moment to look for new skills again.
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		r, err := notes(env).Journey(context.Background(), &memoryv1.JourneyRequest{Kind: kindSkill})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.GetNodes()) == 1 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the server does not see the skill")
		}
	}

	w := open(t, env, "journey", "", wide)
	w.see("1 skill, 2 notes")
	w.print("The timeline")
	w.click("tab", "Tree")
	w.see("Likes short answers.")
	w.print("The tree")
	w.click("tab", "List")
	w.see("lint-first")
	w.print("The list")

	// The server runs the search, and the same tab stays open.
	w.Press("s")
	w.Type("golangci")
	w.gone("Likes short answers.")
	w.see("golangci before")
	w.Press("esc")

	w = open(t, env, "journey", "show lint-first", wide)
	w.see("Run the linter")
	w.print("A skill")
	w.Press("e")
	w.see("This is the skill's document")
	w.click("textbox", "Text")
	w.Press("ctrl+end")
	w.Type("Then commit.")
	w.print("The editor")
	w.Press("ctrl+s")
	w.gone("This is the skill's document")
	w.see("Then commit.")
	w.quiet()
	w.Press("d")
	w.see("Archive the skill lint-first?")
	w.Press("y")
	w.see("2 notes")
	w.quiet()

	// Editing a note changes its ID, and the open page follows the new ID.
	w.click("tab", "List")
	w.see("Likes short answers.")
	w.click("row", "")
	w.see("Kind")
	w.Press("e")
	w.see("Every new session reads this note")
	w.click("textbox", "Text")
	w.Press("ctrl+end")
	w.Type(" Always.")
	w.Press("ctrl+s")
	w.gone("Every new session reads this note")
	w.see("Always.")
	w.print("An edited note")
	w.quiet()
	w.Press("d")
	w.see("Remove this note?")
	w.Press("y")
	w.see("1 note")

	w = open(t, env, "journey", "find nothing-like-this", narrow)
	w.see("Nothing on the journey matches your search")
	w.print("The journey in a small terminal")
}
