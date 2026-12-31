package asks_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

func ask(questions ...map[string]any) harness.Say {
	all := make([]any, len(questions))
	for i, q := range questions {
		all[i] = q
	}
	return harness.Say{Tool: "clarify", Args: map[string]any{"questions": all}}
}

// batch asks for one choice, several, and words.
var batch = ask(map[string]any{"question": "Which database should the tests use?", "choices": []any{"Postgres", "SQLite", "Neither of them"}},
	map[string]any{"question": "Which systems have to work?", "choices": []any{"Linux", "macOS", "Windows"}, "multi_select": true},
	map[string]any{"question": "What is the project called?"})

// TestQuestions answers questions by keyboard while a draft waits.
func TestQuestions(t *testing.T) {
	model := harness.NewModel(t)
	model.On("ASK all", batch, harness.Say{Text: "Thank you."})
	model.On("ASK one", ask(map[string]any{"question": "Which editor?", "choices": []any{"Vim", "Emacs"}}), harness.Say{Text: "Noted."})
	model.On("ASK less", batch, harness.Say{Text: "Never mind."})
	r := start(t, model, harness.Options{Size: harness.Small})
	first := func(words string) {
		t.Helper()
		send(r, words)
		r.See("question 1 of 3")
		ready(r)
	}

	first("ASK all")
	r.Type("my draft")
	look(r, "question-one")
	r.Press("alt+2")
	r.Press("alt+2") // Too soon to answer the next question too.
	r.See("question 2 of 3")
	ready(r)
	if !r.Shows("Send 0 chosen") {
		t.Fatal("The second press chose something.\n", r.Text())
	}
	r.Keys("alt+1", "alt+3", "alt+2", "alt+2")
	r.See("Send 2 chosen")
	look(r, "question-many")

	// The conversation is left half way. The batch goes on where it was.
	id := r.Root().Read(r.Link.Ongoing())[0].GetSessionId()
	afresh(r)
	r.See("1 waiting for you")
	ready(r)
	r.Keys("alt+1") // It answers nothing here.
	look(r, "elsewhere")
	r.Act(func() { shown.Open("", id) })
	r.See("question 2 of 3")
	ready(r)
	r.Keys("alt+1", "alt+3", "alt+2", "alt+2", "alt+4")
	r.See("question 3 of 3")
	ready(r)
	focused(r)
	r.Keys("alt+g")
	r.Type("Icicle 1")
	look(r, "question-words")
	r.Keys("enter")
	over(r, "Thank you.")
	r.Gone("The agent asks")
	for _, words := range []string{"SQLite", "Linux", "Windows", "Icicle 1"} {
		told(r, model, words)
	}
	if strings.Contains(strings.Join(model.Told(), ""), `user_response\":[\"macOS`) {
		t.Fatal("A choice that was taken back was sent.")
	}
	focused(r)
	r.See("my draft")
	r.Keys("ctrl+c")

	// A choice in words of the person's own. Esc goes out of the field and leaves the reply alone.
	send(r, "ASK one")
	r.See("Which editor?")
	ready(r)
	r.Keys("alt+g")
	r.Type("nano")
	r.Keys("esc")
	focused(r)
	r.Advance(300 * time.Millisecond)
	if !r.Shows("Which editor?") || !r.Shows("A reply runs") {
		t.Fatal("Esc in the answer stopped the reply.\n", r.Text())
	}
	r.Keys("alt+g", "enter")
	over(r, "Noted.")
	told(r, model, "nano")

	// Ending a batch half way keeps what was answered.
	first("ASK less")
	r.Keys("alt+1")
	r.See("question 2 of 3")
	r.See("Answer no more")
	ready(r)
	r.Keys("alt+0")
	over(r, "Never mind.")
	told(r, model, "Postgres")
	focused(r)
}

// fakes puts programs in front of every other one for the server and what it runs.
func fakes(t *testing.T, programs map[string]string) string {
	dir := t.TempDir()
	for name, text := range programs {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// bare is a computer that has sudo and a package manager, which do nothing, and none of the programs of the agent's desktop.
func bare(t *testing.T) string {
	dir := fakes(t, map[string]string{"sudo": sudo, "pacman": "exit 1\n"})
	t.Setenv("PATH", dir)
	return dir
}

// sudo asks for a password like the real one, takes "frost", and only writes down what it would run.
const sudo = `dir="${0%/*}"
echo "$*" >> "$dir/asked"
case "$1" in -n) echo "sudo: a password is required" >&2; exit 1;; -k|-K) exit 0;; esac
if [ "$1" = -A ]; then given=$("$SUDO_ASKPASS"); else read -r given; fi
if [ "$given" != frost ]; then echo "Sorry, try again." >&2; echo "sudo: 1 incorrect password attempt" >&2; exit 1; fi
echo "$*" >> "$dir/ran"
echo "sudo ran"
`

// TestPasswords has the server ask for a password for sudo and for the value a skill needs, each given once and refused once.
func TestPasswords(t *testing.T) {
	model := harness.NewModel(t)
	model.On("ROOT", run("sudo true"), harness.Say{Text: "Sudo is over."})
	dir := fakes(t, map[string]string{"sudo": sudo})
	did := func(name string) string { text, _ := os.ReadFile(filepath.Join(dir, name)); return string(text) }
	home := ""
	r := start(t, model, harness.Options{Size: harness.Small, Prepare: func(at string, _ link.Conn) {
		home = at
		for _, name := range []string{"glacier", "moraine"} {
			folder := filepath.Join(home, "profiles", "default", "skills", name)
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			text := "---\nname: " + name + "\ndescription: Reads the " + name + ".\nrequired_environment_variables:\n  - name: " + strings.ToUpper(name) + "_KEY\n    prompt: Your key for the " + name +
				" service\n    help: Find it at https://" + name + ".example/keys\n    required_for: reading the thickness\n---\nMeasure the ice.\n"
			if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			model.On("SKILL "+name, harness.Say{Tool: "skill_view", Args: map[string]any{"name": name}}, harness.Say{Text: "Done with " + name + "."})
		}
	}})
	secret := func(value string) {
		t.Helper()
		r.Keys("alt+g")
		r.Type(value)
		if r.Shows(value) {
			t.Fatal("The value shows.\n", r.Text())
		}
	}

	// A skill that needs a variable. The server keeps the value and the agent never sees it.
	kept := func() bool {
		found := false
		_ = filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() {
				text, _ := os.ReadFile(path)
				found = found || strings.Contains(string(text), "cold-123")
			}
			return nil
		})
		return found
	}
	send(r, "SKILL moraine")
	r.See("moraine needs MORAINE_KEY")
	r.See("skipped in")
	ready(r)
	focused(r)
	r.Keys("alt+0")
	over(r, "Done with moraine.")
	send(r, "SKILL glacier")
	r.See("glacier needs GLACIER_KEY")
	ready(r)
	secret("cold-123")
	look(r, "secret")
	if kept() {
		t.Fatal("The server had the value before Enter.")
	}
	r.Keys("enter")
	over(r, "Done with glacier.")
	if !kept() {
		t.Fatal("The server did not save the value.")
	}

	// The agent runs sudo. The server asks for the password as a secret question of the session.
	send(r, "ROOT please")
	r.Until("the password request", func() bool {
		if r.Shows("Allow this?") {
			ready(r)
			r.Keys("alt+1")
		}
		return r.Shows("sudo password")
	})
	ready(r)
	secret("frost")
	look(r, "sudo-question")
	r.Keys("enter")
	over(r, "Sudo is over.")
	if !strings.Contains(did("ran"), "true") {
		t.Fatal("Sudo did not get the password: ", model.Told())
	}
	for _, value := range []string{"frost", "cold-123"} {
		if strings.Contains(strings.Join(model.Told(), ""), value) {
			t.Fatal("The agent was told ", value)
		}
	}

	// Installing packages for the agent's desktop asks outside any session. The package manager never runs: the sudo of the test only
	// writes down what it was asked to run, on a computer that has none of the desktop's programs.
	dir = bare(t)
	send(r, "/desktop install")
	r.See("Password for sudo")
	ready(r)
	focused(r)
	look(r, "sudo")
	r.Keys("alt+0")
	r.Gone("Password for sudo")
	r.See("declined")
	if did("ran") != "" {
		t.Fatal("Sudo ran although the password was declined.")
	}
	send(r, "/desktop install")
	r.See("Password for sudo")
	ready(r)
	secret("snow")
	r.Keys("enter")
	r.See("The last password was wrong.")
	ready(r)
	focused(r)
	secret("frost")
	look(r, "sudo-again")
	r.Keys("enter")
	r.Gone("Password for sudo")
	r.Until("sudo to run the install", func() bool { return strings.Contains(did("ran"), "pacman -S") })
	focused(r)
}
