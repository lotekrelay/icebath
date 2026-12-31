package chats_test

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"

	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// exports are the formats in the order of the form, with what the file of each has to hold.
var exports = []struct{ format, holds string }{{"md", "Ferns and hostas"}, {"jsonl", "Ferns and hostas"}, {"html", "Ferns and hostas"}, {"qmd", "Ferns and hostas"}, {"trace", "Ferns and hostas"}, {"trajectory", "Ferns and hostas"}}

func files(t *testing.T, folder string) []string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var all []string
	for _, e := range entries {
		all = append(all, filepath.Join(folder, e.Name()))
	}
	return all
}

// fill writes into the field with a label of the dialog on screen.
func fill(r *harness.Rig, label, text string) {
	r.T.Helper()
	r.TabTo("textbox", label)
	r.Keys("end", "ctrl+u")
	r.Type(text)
}

// TestExportInEveryFormatAndImport exports from one server, which ends with its part of the test, and imports into another.
func TestExportInEveryFormatAndImport(t *testing.T) {
	folder := t.TempDir()
	t.Run("export", func(t *testing.T) {
		r := open(t, nil, harness.Options{})
		pick(r, "Plan the garden")
		for i, one := range exports {
			into := filepath.Join(folder, one.format)
			r.Keys("e")
			r.See("Export Plan the garden")
			r.Until("the formats", func() bool { return strings.HasPrefix(r.Focus(), "radio") })
			for range i {
				r.Keys("down")
			}
			fill(r, "Folder", into)
			agree(r, "Export")
			r.Until("what was said in a file in the format "+one.format, func() bool {
				made := files(t, into)
				if len(made) != 1 {
					return false
				}
				data, err := os.ReadFile(made[0])
				return err == nil && strings.Contains(string(data), one.holds)
			})
			onList(r)
		}
		r.Shot("exported")

		// A file that is there stays, and the form keeps what the person chose.
		r.Keys("e")
		r.See("Export Plan the garden")
		fill(r, "Folder", filepath.Join(folder, "md"))
		agree(r, "Export")
		r.Until("the refusal", func() bool { return r.Shows("already") || r.Shows("exists") })
		r.Shot("export-refused")
		r.Keys("esc")
		onList(r)
	})
	if t.Failed() {
		return
	}
	exported := files(t, filepath.Join(folder, "jsonl"))[0]
	t.Run("import", func(t *testing.T) {
		clean := start(t, nil, harness.Options{Prepare: func(_ string, conn link.Conn) { keep(t, conn, usual()[3]) }})
		clean.Keys("alt+l")
		onList(clean)
		clean.Keys("i")
		clean.See("Import an export")
		clean.Type(filepath.Join(folder, "missing.jsonl"))
		clean.Keys("enter")
		clean.See("This file cannot be read")
		clean.Shot("import-refused")
		broken := filepath.Join(folder, "broken.jsonl")
		if err := os.WriteFile(broken, []byte("this is no conversation\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		clean.Keys("end", "ctrl+u")
		clean.Type(broken)
		clean.Keys("enter")
		clean.Gone("This file cannot be read")
		clean.Gone("Sent")
		clean.Until("the server's refusal", func() bool { return clean.Shows("Import an export") && clean.Shows("Line 1: ") })
		if got := len(all(t, clean.Conn)); got != 1 {
			t.Fatalf("A broken export left %d conversations.", got)
		}
		clean.Shot("import-broken")
		clean.Keys("end", "ctrl+u")
		clean.Type(exported)
		clean.Keys("enter")
		clean.Until("the conversation", func() bool {
			return slices.ContainsFunc(all(t, clean.Conn), func(s *sessionsv1.Session) bool { return s.GetId() == garden && s.GetTitle() == "Plan the garden" })
		})
		clean.See("Imported the export")
		onList(clean)
		clean.See("Plan the garden")
		clean.Shot("imported")
	})
}

// TestExportAndDelete deletes a conversation once its file is on this computer.
func TestExportAndDelete(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "kept")
	r := open(t, nil, harness.Options{})
	pick(r, "Plan the garden")
	r.Keys("e")
	r.See("Export Plan the garden")
	fill(r, "Folder", folder)
	r.TabTo("checkbox", "Delete the conversation once the file is safe")
	r.Keys("space")
	agree(r, "Export")
	r.Until("the file and no conversation", func() bool {
		return len(files(t, folder)) == 1 && !slices.ContainsFunc(all(t, r.Conn), func(s *sessionsv1.Session) bool { return s.GetId() == garden })
	})
}

// TestSendToADestination goes as far as the credential: the destinations are services on the internet, so the test leaves the needed value
// out, which the form refuses before anything is sent.
func TestSendToADestination(t *testing.T) {
	r := open(t, nil, harness.Options{})
	places, err := service(r.Conn).Destinations(background(t), &sessionsv1.DestinationsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(places.GetDestinations()) == 0 {
		t.Fatal("The server offers no destination any more.")
	}
	pick(r, "Plan the garden")
	r.Keys("e")
	r.Until("the formats", func() bool { return strings.HasPrefix(r.Focus(), "radio") })
	r.Keys("down", "down", "down", "down")
	r.See(places.GetDestinations()[0].GetTitle())
	r.Keys("tab", "down")
	for _, f := range places.GetDestinations()[0].GetFields() {
		r.See(f.GetTitle())
	}
	r.Shot("send")
	agree(r, "Send")
	r.Advance(500 * time.Millisecond)
	if !r.Shows("Export Plan the garden") {
		t.Fatal("The form closed without the value the destination needs.\n" + r.Text())
	}
	r.Shot("send-refused")
}

func TestTakeOverFromAnotherProgram(t *testing.T) {
	r := start(t, nil, harness.Options{Prepare: func(_ string, conn link.Conn) {
		home, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		folder := filepath.Join(home, ".claude", "projects", "-srv-bridge")
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, words := range map[string]string{"one": "Build the bridge", "two": "Paint the fence"} {
			var lines []string
			for i, said := range []string{words, "I will " + strings.ToLower(words) + " in blue."} {
				role := []string{"user", "assistant"}[i]
				line, _ := json.Marshal(map[string]any{"type": role, "sessionId": name, "cwd": "/srv/bridge", "timestamp": "2026-12-01T10:00:00Z", "message": map[string]any{"role": role, "content": said}})
				lines = append(lines, string(line))
			}
			if err := os.WriteFile(filepath.Join(folder, name+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		keep(t, conn, usual()[3])
	}})
	r.Keys("alt+l")
	onList(r)
	r.Keys("t")
	// It opens on the program that keeps some, with the keyboard on them.
	r.Until("the list of the program", func() bool { return r.Focus() == "listbox Conversations of Claude Code" })
	r.See("Build the bridge")
	r.See("OpenClaw none")
	r.Shot("adopt")
	r.Until("the row", func() bool { return selected(r) == "Build the bridge" || press(r, "down") })
	r.Keys("enter")
	r.See("I will build the bridge in blue.")
	r.Shot("adopt-preview")
	r.Keys("esc")
	r.Until("the row it came from", func() bool {
		return r.Focus() == "listbox Conversations of Claude Code" && selected(r) == "Build the bridge"
	})

	// The arrows go through the programs, and one without conversations says where it looked.
	r.Until("the tabs", func() bool { return r.Focus() == "tab Claude Code" || press(r, "shift+tab") })
	r.Keys("left")
	r.See("OpenClaw keeps no conversation in")
	r.Shot("adopt-none")
	r.Keys("right")
	r.See("Paint the fence")
	r.Until("the tab", func() bool { return r.Focus() == "tab Claude Code" })
	r.Until("the list again", func() bool { return r.Focus() == "listbox Conversations of Claude Code" || press(r, "tab") })
	r.Until("the row again", func() bool { return selected(r) == "Build the bridge" || press(r, "down") })
	r.Keys("enter")
	r.See("I will build the bridge in blue.")
	agree(r, "Take it over")
	r.See("TRANSCRIPT ")
	r.See("I will build the bridge in blue.")
	if !slices.ContainsFunc(all(t, r.Conn), func(s *sessionsv1.Session) bool {
		return s.GetSource() == "claude" && s.GetTitle() == "Imported from Claude Code: Build the bridge" && s.GetMessages() == 2
	}) {
		t.Fatalf("The server has no conversation of the other program: %v", all(t, r.Conn))
	}
	field(r)
}

func press(r *harness.Rig, key string) bool { r.Keys(key); return false }

func TestStartOverAsksFirst(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{})
	r.Type("before the change")
	r.Keys("enter")
	r.See("Understood.")
	r.Until("the reply to end", func() bool { return len(busy(r)) == 0 })
	first := all(t, r.Conn)[0]
	r.Keys("alt+x")
	r.Until("the whole recap", func() bool {
		if n := strings.Count(r.Text(), "Loading"); n > 1 {
			t.Fatalf("Recap says %d times that it loads.\n%s", n, r.Text())
		}
		return r.Shows("What it works with") && r.Shows("Last said") && r.Shows("The whole conversation") && !r.Shows("Loading")
	})
	r.Shot("recap")
	r.Keys("o")
	r.Until("the server's question", func() bool { return len(r.Root().Read(r.Link.Waiting())) == 1 })
	r.See("The server asks first")
	r.Keys("alt+r")
	r.See("Run /new?")
	r.Shot("renew")
	agree(r, "No")
	r.See("Cancelled /new. No changes were made.")
	r.Keys("esc")
	if got := get(t, r.Conn, first.GetId()); got.GetEnded() != nil {
		t.Fatal("The conversation ended although the person said no.")
	}
	r.Keys("alt+x")
	r.Until("the button", func() bool { return r.Shows("Start over") })
	r.TabTo("button", "Start over")
	r.Keys("enter")
	r.Until("the server's question", func() bool { return len(r.Root().Read(r.Link.Waiting())) == 1 })
	r.Keys("alt+r")
	r.See("Run /new?")
	agree(r, "Yes")
	r.Until("the end of the first one", func() bool { return get(t, r.Conn, first.GetId()).GetEnded() != nil })
	r.Until("the new one on screen", func() bool { return r.Shows("TRANSCRIPT ") && !r.Shows("TRANSCRIPT "+first.GetId()) })
}

func TestBeginContinuesTheLastOne(t *testing.T) {
	r := open(t, harness.NewModel(t), harness.Options{})
	pick(r, "Release notes")
	r.Keys("enter")
	r.See("TRANSCRIPT " + notes)
	pickAgain(r, "Plan the garden")
	r.Keys("n")
	r.See("Continue")
	field(r)
	r.Keys("up")
	r.Until("the recent ones", func() bool { return r.Focus() == "listbox Recent conversations" })
	if at := selected(r); at != "Release notes" {
		t.Fatalf("It offers to go on with %q.", at)
	}
	r.Shot("begin-last")
	r.Keys("enter")
	r.See("TRANSCRIPT " + notes)
}

// TestNoModel follows the button of an empty conversation when no provider is connected. It opens the window's sheet for a model, which Esc
// leaves without a word, and the band goes once a provider is there.
func TestNoModel(t *testing.T) {
	r := start(t, nil, harness.Options{Size: harness.Small})
	r.See("No provider is ready.")
	field(r)
	r.TabTo("button", "Connect a model")
	r.Shot("no-model-small")
	sheets := func() int { return len(r.Find(utility.Query{Role: "dialog"})) }
	r.Keys("enter")
	r.Until("the sheet for a model", func() bool { return sheets() == 1 })
	r.Until("its first step", func() bool { return !r.Shows("Loading") })
	r.Shot("no-model-sheet-small")
	r.Keys("esc")
	r.Until("the sheet to go", func() bool { return sheets() == 0 })
	r.See("No provider is ready.")
	model := harness.NewModel(t)
	model.Connect(t, r.Conn)
	r.Gone("No provider is ready.")
	r.See("Write what you want done.")
}

// serve runs this test binary as a server on a settings folder that outlives it, and returns its address and what kills it.
func serve(t *testing.T, root string) (string, func()) {
	t.Helper()
	const token = "harness-token-0123456789"
	program := exec.Command(os.Args[0])
	program.Env = append(os.Environ(), "ICEBATH_HARNESS_SERVER="+filepath.Join(root, "server"), "ICEBATH_SERVER_TOKEN="+token)
	for name, folder := range map[string]string{"ICEBATH_HOME": "icebath", "HOME": "home", "USERPROFILE": "home", "XDG_CONFIG_HOME": "config", "XDG_DATA_HOME": "data",
		"XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "XDG_RUNTIME_DIR": "run", "APPDATA": "config", "LOCALAPPDATA": "data"} {
		if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
			t.Fatal(err)
		}
		program.Env = append(program.Env, name+"="+filepath.Join(root, folder))
	}
	program.Stderr = os.Stderr
	if _, err := program.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := program.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	dead := false
	kill := func() {
		if !dead {
			dead = true
			_ = program.Process.Kill()
			_ = program.Wait()
		}
	}
	t.Cleanup(kill)
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal("The server did not start: ", err)
	}
	host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), "http://"), "/")
	return "http://icebath:" + token + "@" + host, kill
}

// TestLostReply kills the server during a reply and starts another on its folder. The conversation has to say what was lost, and both ways
// out have to work.
func TestLostReply(t *testing.T) {
	for _, way := range []string{"Discard", "Continue", "Delete"} {
		t.Run(way, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			model := harness.NewModel(t)
			release := make(chan struct{})
			model.On("was interrupted", harness.Say{Text: "Three, four, many more."})
			model.On("count the stars", harness.Say{Text: "One, two, many.", Until: release})
			o := harness.Options{Joins: true, Light: way == "Discard"}
			if way == "Delete" {
				o.Size = harness.Small
			}
			r := start(t, nil, o)
			address, kill := serve(t, root)
			r.Save(address)
			r.Until("the other server", func() bool { return r.Link.Here().Remote() && r.Link.Here().Connected })
			model.Connect(t, r.Conn)
			set(t, r.Conn, "sessions.auto_continue.enabled", "false")
			field(r)
			r.Type("count the stars")
			r.Keys("enter")
			r.Until("the reply at the model", func() bool { return len(busy(r)) == 1 && len(model.Asked()) > 0 })
			r.See("TRANSCRIPT ")
			id := busy(r)[0].GetSessionId()
			kill()
			address, _ = serve(t, root)
			r.Save(address)
			r.Until("the server that took its place", func() bool {
				lost, err := service(r.Conn).Lost(t.Context(), &sessionsv1.LostRequest{Session: id})
				return err == nil && len(lost.GetAdmissions()) == 1
			})
			r.See("was interrupted after it began")
			r.See("The reply to \"count the stars\" w")
			r.See("Notice from the server")
			field(r)
			r.Shot("lost-" + strings.ToLower(way))
			if way == "Delete" { // The lost reply blocks the delete until the person agrees to discard it.
				r.Keys("alt+l")
				onList(r)
				r.Keys("d")
				r.See("Delete count the stars?")
				agree(r, "Delete")
				r.See("Clear what blocks it")
				agree(r, "Clear and delete")
				r.Until("the delete", func() bool { return len(all(t, r.Conn)) == 0 })
				return
			}
			r.TabTo("button", way)
			if way == "Continue" {
				close(release)
			}
			r.Keys("enter")
			r.Until("nothing lost", func() bool {
				lost, err := service(r.Conn).Lost(t.Context(), &sessionsv1.LostRequest{Session: id})
				return err == nil && len(lost.GetAdmissions()) == 0
			})
			r.Gone("The reply to \"count the stars\" w")
			if way == "Continue" {
				r.See("Three, four, many more.")
			}
		})
	}
}

// TestRecapSinceTheLastVisit leaves a conversation, has something said in it, and comes back.
func TestRecapSinceTheLastVisit(t *testing.T) {
	model := harness.NewModel(t)
	model.On("look around", harness.Say{Tool: "terminal", Args: map[string]any{"command": "echo hello"}}, harness.Say{Text: "It is quiet here."})
	r := start(t, model, harness.Options{})
	r.Type("look around")
	r.Keys("enter")
	r.See("It is quiet here.")
	r.Until("the reply to end", func() bool { return len(busy(r)) == 0 })
	id := strings.TrimPrefix(all(t, r.Conn)[0].GetId(), "local-") // The transcript breaks the line there.
	r.Keys("alt+x")
	r.See("Tools lately")
	r.See("1 call")
	if r.Shows("Since you were here") {
		t.Fatal("The first visit has nothing to compare with.\n" + r.Text())
	}
	r.Keys("esc")
	field(r)
	r.Keys("alt+l")
	onList(r)
	r.Keys("n")
	r.Gone(id)
	field(r)
	r.See("Continue")
	r.Keys("up")
	r.Until("the recent ones", func() bool { return r.Focus() == "listbox Recent conversations" })
	r.Keys("enter")
	r.See(id)
	r.Keys("alt+x")
	r.See("Since you were here")
	r.See("Nothing new.")
	r.Shot("recap-since")
	r.See("Warnings")
	r.TabTo("button", "Warnings")
	r.Keys("enter")
	r.See("is turned off")
	r.Shot("recap-warnings")
}

// TestRecapAndTakeOverInOtherWindows looks at both on a light terminal and in a small one.
func TestRecapAndTakeOverInOtherWindows(t *testing.T) {
	for name, o := range map[string]harness.Options{"light": {Light: true}, "small": {Size: harness.Small}} {
		t.Run(name, func(t *testing.T) {
			r := open(t, nil, o)
			pick(r, "Release notes")
			r.Keys("enter")
			r.See("TRANSCRIPT " + notes)
			field(r)
			r.Keys("alt+x")
			r.See("The whole conversation")
			r.See("The sprocket release adds two gears.")
			r.Until("all of it", func() bool { return !r.Shows("Loading") })
			r.Until("the focus on the recap", func() bool { return strings.HasSuffix(r.Focus(), "Recap") })
			r.Shot("recap-" + name)
			r.Keys("end")
			r.See("Warnings")
			r.Shot("recap-end-" + name)
			r.Keys("esc")
			if name == "small" { // A wide window goes back to the list, which stood open beside the conversation.
				field(r)
				r.Keys("alt+l")
			}
			onList(r)
			r.Keys("t")
			r.See("OpenClaw keeps no conversation in")
			r.Shot("adopt-none-" + name)
			r.Keys("esc")
			onList(r)
		})
	}
}
