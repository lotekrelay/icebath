package meetings

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	googlemeetv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/googlemeet/v1/googlemeetv1connect"
	teamspipelinev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/teamspipeline/v1/teamspipelinev1connect"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) { harness.Main(m) }

// looks are the three ways a page is looked at.
var looks = map[string]struct {
	size  style.Size
	light bool
}{"wide": {harness.Wide, false}, "light": {harness.Wide, true}, "small": {harness.Small, false}}

// start opens the page on a server whose bot has no browser to start: the setting names a stand-in that ends at once, so nothing of this
// computer runs and nothing reaches Google.
func start(t *testing.T, size style.Size, light bool, prepare func(profile string)) *harness.Rig {
	t.Helper()
	return harness.Start(t, harness.Options{Places: []shell.Place{{ID: "toolbox", Title: "Toolbox", Letter: "b", Pages: []shell.Page{Page()}}}, Size: size, Light: light,
		Prepare: func(dir string, conn link.Conn) {
			none := filepath.Join(dir, "no-browser")
			if err := os.WriteFile(none, []byte("#!/bin/sh\necho 'This stand-in is no browser.' >&2\nexit 3\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := configv1connect.NewConfigServiceClient(conn).Set(context.Background(), &configv1.SetRequest{Key: "browser.executable_path", Value: none, Consented: true}); err != nil {
				t.Fatal(err)
			}
			if prepare != nil {
				prepare(profile(t, conn))
			}
		}})
}

// profile returns the folder of the profile, which the server names for its settings file.
func profile(t *testing.T, conn link.Conn) string {
	t.Helper()
	files, err := configv1connect.NewConfigServiceClient(conn).Files(context.Background(), &configv1.FilesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(files.GetEnv())
}

func write(t *testing.T, value any, path ...string) {
	t.Helper()
	at := filepath.Join(path...)
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		t.Fatal(err)
	}
	data, ok := value.(string)
	if !ok {
		text, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		data = string(text)
	}
	if err := os.WriteFile(at, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func now(r *harness.Rig) *googlemeetv1.StatusResponse {
	r.T.Helper()
	s, err := googlemeetv1connect.NewMeetServiceClient(r.Conn).Status(context.Background(), &googlemeetv1.NodeRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	return s
}

// A call is asked for by its address. An address that is no call is refused in the form, and the bot without a browser fails with the
// server's reason, in the call's own row.
func TestJoin(t *testing.T) {
	for name, look := range looks {
		t.Run(name, func(t *testing.T) {
			size := look.size
			r := start(t, size, look.light, nil)
			r.See("No calls")
			r.Shot("meet-empty-" + name)
			r.Keys("n")
			r.See("Join a Google Meet call")
			r.Type("https://example.com/room")
			r.Keys("enter")
			r.See("Only Google Meet URLs are supported")
			r.Shot("meet-refused-" + name)
			r.Keys("end", "ctrl+u")
			r.Type("https://meet.google.com/abc-defg-hij")
			r.Keys("enter")
			r.Gone("Join a Google Meet call")
			r.Until("the server to have the call", func() bool { return now(r).GetCall().GetUrl() == "https://meet.google.com/abc-defg-hij" })
			r.See("meet.google.com/abc-defg-hij")
			r.Until("the call to end without a browser", func() bool { return now(r).GetCall().GetState() == left })
			r.See("Failed")
			if size == harness.Small {
				r.Keys("enter")
			}
			r.See("code 3 during startup.")
			r.Shot("meet-failed-" + name)
		})
	}
}

// A call that is on shows how it changes and what was said so far. The person has the bot say something and leave. The call is one another
// icebath runs, as its files tell it.
func TestCall(t *testing.T) {
	for name, look := range looks {
		t.Run(name, func(t *testing.T) {
			const id = "abc-defg-hij-20261201T100000"
			var dir string
			call := map[string]any{"id": id, "url": "https://meet.google.com/abc-defg-hij", "mode": "speak", "name": "icebath bot", "summary": true, "asked": time.Now().Add(-time.Minute)}
			set := func(state string, lines ...string) {
				one := map[string]any{"state": state, "lines": len(lines), "joined": time.Now(), "captioning": true, "mic": "off"}
				for k, v := range call {
					one[k] = v
				}
				write(t, strings.Join(append(lines, ""), "\n"), dir, "meet", "calls", id, "transcript.txt")
				write(t, one, dir, "meet", "calls", id, "status.json")
			}
			r := start(t, look.size, look.light, func(at string) {
				dir = at
				set(left)
			})
			r.See("Left")
			// The bot of another icebath has the call, so the one of this server leaves it alone.
			held, err := os.OpenFile(filepath.Join(dir, "meet", "bot.lock"), os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				t.Fatal(err)
			}
			write(t, call, dir, "meet", "active.json")
			set(joins)
			r.See("Joining")
			r.Shot("meet-joining-" + name)
			set(lobby)
			r.See("Waiting to be let in")
			set(inCall, "Ada: Good morning", "Ben: Shall we \u202estart?")
			r.See("In the call")
			if look.size == harness.Small {
				r.Keys("enter")
			}
			r.See("Ada: Good morning")
			if strings.Contains(r.Text(), "\u202e") {
				t.Fatal("What a person said turned the text around.")
			}
			set(inCall, "Ada: Good morning", "Ben: Shall we start?", "Ada: Yes, first the budget")
			r.See("first the budget")
			r.Shot("meet-call-" + name)
			r.Keys("s")
			r.See("Say something in the call")
			r.Type("I take notes")
			r.Keys("enter")
			r.See("the bot will say it")
			if queue, err := os.ReadFile(filepath.Join(dir, "meet", "calls", id, "say.jsonl")); err != nil || !strings.Contains(string(queue), "I take notes") {
				t.Fatalf("The server queued %q, %v", queue, err)
			}
			r.Keys("x")
			r.See("Have the bot leave")
			r.Keys("left", "enter")
			r.Until("the server to end the call", func() bool { _, err := os.Stat(filepath.Join(dir, "meet", "active.json")); return os.IsNotExist(err) })
			r.See("on its way out")
			call["reason"] = "asked" // What the bot writes as it leaves.
			set(left, "Ada: Good morning")
			r.See("You had it leave.")
			r.Shot("meet-left-" + name)
		})
	}
}

// Signing the bot in opens the server's own way, and without a browser it fails with the reason.
func TestSignIn(t *testing.T) {
	r := start(t, harness.Small, true, nil)
	r.See("Joins as a guest.")
	r.Keys("i")
	r.See("Browser window")
	r.Shot("meet-signin-small-light")
	r.Keys("enter")
	r.See("exited with code 3")
	r.Shot("meet-signin-failed-small-light")
}

func jobOf(r *harness.Rig, id string) *teamspipelinev1.Job {
	r.T.Helper()
	all, err := teamspipelinev1connect.NewTeamsPipelineServiceClient(r.Conn).Jobs(context.Background(), &teamspipelinev1.JobsRequest{})
	if err != nil {
		r.T.Fatal(err)
	}
	for _, j := range all.GetJobs() {
		if j.GetId() == id {
			return j
		}
	}
	return nil
}

// Teams summaries are red while nothing is set up. A meeting shows its summary and where it went, one that failed comes first, and running it
// again fails for the missing app registration.
func TestTeams(t *testing.T) {
	for name, look := range looks {
		t.Run(name, func(t *testing.T) {
			size := look.size
			at := time.Now().Add(-time.Hour).UTC()
			r := start(t, size, look.light, func(dir string) {
				write(t, map[string]any{"sinks": map[string]any{}, "jobs": map[string]any{
					"good": map[string]any{"id": "good", "event": "e1", "status": "completed", "created": at, "updated": at, "delivered": map[string]string{"slack:#team": "Delivered."},
						"meeting": map[string]any{"id": "m1", "subject": "Budget", "start": at, "end": at.Add(30 * time.Minute), "participants": []string{"Ada", "Ben"}},
						"summary": map[string]any{"title": "Budget round", "summary": "We agreed on the budget.", "key_decisions": []string{"Spend less"}}},
					"bad": map[string]any{"id": "bad", "event": "e2", "status": "failed", "created": at, "updated": at.Add(-time.Hour), "error": "The transcript was not found.", "meeting": map[string]any{"id": "m2", "subject": "Planning"}},
				}}, dir, "teams_pipeline", "state.json")
			})
			r.Keys("2")
			r.See("Not set up")
			r.See("Budget round")
			text := r.Text()
			if strings.Index(text, "Planning") > strings.Index(text, "Budget round") {
				t.Fatal("The meeting that failed does not come first.")
			}
			r.Gone("Loading")
			r.Shot("teams-" + name)
			open := func(words string) {
				r.Keys("/", "end", "ctrl+u")
				r.Type(words)
				r.Keys("enter")
				r.Until("the list to have the keyboard", func() bool { return strings.HasPrefix(r.Focus(), "listbox") })
				if size == harness.Small {
					r.Keys("enter")
				}
			}
			open("Budget round")
			r.See("slack:#team")
			r.See("We agreed on the budget.")
			r.Shot("teams-summary-" + name)
			if size == harness.Small {
				r.Keys("esc")
			}
			open("Planning")
			r.See("The transcript was not")
			before := jobOf(r, "bad").GetUpdated().AsTime()
			r.Keys("r")
			r.Until("the run to end", func() bool {
				j := jobOf(r, "bad")
				return j.GetUpdated().AsTime().After(before) || r.Shows("Run the meeting again")
			})
			if jobOf(r, "bad").GetStatus() == "completed" {
				t.Fatal("The server summed up a meeting it cannot read.")
			}
			r.See("Run the meeting again")
			r.Shot("teams-run-failed-" + name)
		})
	}
}
