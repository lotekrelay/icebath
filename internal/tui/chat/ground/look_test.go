package ground_test

import (
	"path/filepath"
	"testing"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// TestLooks walks through every panel and takes its picture in each size and look. What has the keyboard keeps it through all of them.
func TestLooks(t *testing.T) {
	r := start(t, harness.Options{})
	shot := func(name string) {
		t.Helper()
		focus := r.Focus()
		r.Shot(name + "-dark")
		r.Keys("alt+t")
		r.Shot(name + "-light")
		r.Keys("alt+t")
		r.Resize(harness.Small)
		r.Until("the small window", func() bool { return !r.chat().Wide })
		r.Shot(name + "-small")
		r.Resize(harness.Wide)
		r.Until("the focus back on "+focus, func() bool { return r.chat().Wide && r.Focus() == focus })
	}
	r.See("on main")
	shot("where")
	r.open("alt+1", "Instructions")
	shot("prompt")
	r.Keys("esc")
	r.model.On("Change the greeting", harness.Say{Tool: "patch", Args: map[string]any{"path": filepath.Join(r.project, "main.go"), "old_string": "println(\"one\")", "new_string": "println(\"two\")\n\tprintln(\"three\")"}},
		harness.Say{Tool: "write", Args: map[string]any{"path": filepath.Join(r.project, "extra.go"), "content": "package main\n\nvar extra = 1\n"}}, harness.Say{Text: "Both files are written."})
	r.say("Look at the project and tell me what it does.")
	r.say("Change the greeting to two and add a file with an extra variable, please, and keep the rest of the program as it is.")
	r.model.On("Start the server", harness.Say{Tool: "terminal", Args: map[string]any{"command": "for i in 1 2 3; do echo \"line $i\"; done; sleep 60", "background": true}}, harness.Say{Text: "It runs."})
	r.say("Start the server in the background.")
	r.open("alt+1", "What fills it")
	shot("context")
	r.open("alt+2", "Model calls")
	shot("usage")
	r.open("alt+h", "Go back")
	shot("history")
	r.Keys("enter")
	r.See("Messages ")
	shot("reader")
	r.Keys("esc", "2")
	r.See("Storage")
	shot("checkpoints")
	r.Keys("enter")
	r.See("This file")
	shot("checkpoint")
	r.Keys("esc", "s")
	r.See("What clearing out would do")
	shot("storage")
	r.open("alt+3", "line 3")
	shot("processes")
	r.open("alt+4", "Repository")
	r.Gone("Loading")
	shot("folder")
	r.Keys("2")
	r.See("notes.md")
	shot("files")
	r.Keys("end", "up", "enter")
	r.See("Edit")
	shot("file")
}
