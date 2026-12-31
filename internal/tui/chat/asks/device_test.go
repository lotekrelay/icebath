package asks_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
)

// TestDevice has an agent on another server run commands on this computer, which the person allows, denies, and allows for the
// conversation.
func TestDevice(t *testing.T) {
	model := harness.NewModel(t)
	r := harness.Start(t, harness.Options{Size: harness.Small, Joins: true, Places: page()})
	r.Move(harness.Other(t))
	model.Connect(t, r.Link.Client().Conn())
	if err := r.Link.Client().SetDeviceMode(icebath.DeviceAsk); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	touch := func(name string) harness.Say {
		return harness.Say{Tool: "terminal", Args: map[string]any{"command": "echo cold > " + filepath.Join(dir, name), "device": "user"}}
	}
	made := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	for _, name := range []string{"one", "two", "three", "four"} {
		model.On("TOUCH "+name, touch(name), harness.Say{Text: "Done with " + name + "."})
	}
	asks := func(name string) {
		t.Helper()
		send(r, "TOUCH "+name)
		r.See("Allow this on your computer?")
		ready(r)
		focused(r)
		if made(name) {
			t.Fatal("The command ran without an answer.")
		}
	}
	asks("one")
	look(r, "device")
	r.Type("y")
	r.Keys("backspace", "alt+0")
	over(r, "Done with one.")
	if made("one") {
		t.Fatal("The denied command ran.")
	}
	asks("two")
	r.Keys("alt+1")
	over(r, "Done with two.")
	if !made("two") {
		t.Fatal("The allowed command did not run: ", strings.Join(model.Told(), "\n"))
	}
	asks("three")
	r.Keys("alt+2")
	over(r, "Done with three.")
	send(r, "TOUCH four")
	over(r, "Done with four.")
	if !made("three") || !made("four") {
		t.Fatal("Allowing for the conversation did not last: ", strings.Join(model.Told(), "\n"))
	}
}
