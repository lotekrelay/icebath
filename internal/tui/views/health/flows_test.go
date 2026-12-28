package health

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	logsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/logs/v1/logsv1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// TestRepair repairs a finding in the profile's folder, which is inside the test's own folder, and dismisses another finding.
func TestRepair(t *testing.T) {
	env := kittest.Start(t, Views()...)
	h := open(t, env, "doctor", "offline fix profile.folder/soul", wide)
	waits(t, h, "Repair the finding profile.folder/soul?")
	shot(t, h)
	h.Press("y")
	waits(t, h, "Done in")
	waits(t, h, "1 finding was repaired")
	shot(t, h)
	h.Press("esc")
	leaves(t, h, "Done in")
	leaves(t, h, "SOUL.md is missing")
	leaves(t, h, "Checking")

	env.Home()
	if !env.Open("doctor", "offline config.files") {
		t.Fatal("the doctor view did not open")
	}
	waits(t, h, "No settings file yet")
	ready(t, h, "grid")
	h.Press("d")
	waits(t, h, "1 dismissed")
	leaves(t, h, "No settings file yet")
	h.Press("a")
	waits(t, h, "Count again")
	shot(t, h)
	h.Press("d")
	leaves(t, h, "1 dismissed")
	waits(t, h, "1 note")
}

// pastes is a paste server for the test.
type pastes struct {
	mu   sync.Mutex
	held map[string]string
}

func (p *pastes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.Method == http.MethodDelete {
		delete(p.held, r.URL.Path)
		return
	}
	body, _ := io.ReadAll(r.Body)
	p.held["/one"] = string(body)
	_, _ = io.WriteString(w, "http://"+r.Host+"/one")
}

func (p *pastes) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.held)
}

func TestShareAndDelete(t *testing.T) {
	kept := &pastes{held: map[string]string{}}
	site := httptest.NewServer(kept)
	defer site.Close()
	env := kittest.Start(t, Views()...)
	_, err := configv1connect.NewConfigServiceClient(env.Conn()).Set(context.Background(), &configv1.SetRequest{
		Key: "debug.address", Value: site.URL + "/",
	})
	if err != nil {
		t.Fatal(err)
	}
	h := open(t, env, "debug", "", wide)
	waits(t, h, "This is the public summary")
	h.Press("s")
	waits(t, h, "This uploads the debug summary")
	shot(t, h)
	h.Press("y")
	waits(t, h, "Done in")
	h.Press("esc")
	leaves(t, h, "Done in")
	waits(t, h, "Give these addresses")
	shot(t, h)
	if kept.count() != 1 {
		t.Fatalf("the paste server has %d reports", kept.count())
	}

	env.Home()
	env.Open("debug", "pending")
	waits(t, h, site.URL+"/one")
	ready(t, h, "grid")
	h.Press("d")
	waits(t, h, "stops working for everyone")
	h.Press("y")
	waits(t, h, "Delete shared reports")
	shot(t, h)
	if kept.count() != 0 {
		t.Errorf("the paste server still has %d reports", kept.count())
	}
	h.Press("esc")
	waits(t, h, "No shared reports are waiting")
}

// TestLogGrows follows a plain text log while the test writes to it.
func TestLogGrows(t *testing.T) {
	env := kittest.Start(t, Views()...)
	files, err := logsv1connect.NewLogsServiceClient(env.Conn()).Files(context.Background(), &logsv1.FilesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(files.GetFiles()[0].GetPaths()[0]), "my program.log")
	// The server creates the folder when it writes its first line, and a fast test can get here before that.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(line string) {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}
	write("2026-12-01 10:00:00 INFO the first line")
	h := open(t, env, "logs", "my program", wide)
	waits(t, h, "the first line")
	write("2026-12-01 10:00:01 ERROR the oven is on fire")
	waits(t, h, "the oven is on fire")
	waits(t, h, "2 records")
	shot(t, h)

	h.Press("l")
	waits(t, h, "Minimum level to show")
	for range 5 {
		h.Press("down")
	}
	h.Press("enter")
	waits(t, h, "Level: errors")
	waits(t, h, "1 record.")
	leaves(t, h, "the first line")
}

func TestReportText(t *testing.T) {
	if got := tail("github.com/a/b.(*C).D", 0); got != "b.(*C).D" {
		t.Errorf("tail = %q", got)
	}
	if got := tail("/x/y/z.go:3", 1); got != "y/z.go:3" {
		t.Errorf("tail = %q", got)
	}
	if got := parseSystem("deep chat apps"); got.look.section != "chat apps" || got.look.depth != 2 {
		t.Errorf("parseSystem = %+v", got)
	}
	if got := parseDebug("@work full 50"); got.profile != "work" || !got.want.full || got.want.lines != 50 {
		t.Errorf("parseDebug = %+v", got)
	}
	if got := parseDebug("delete https://a https://b"); strings.Join(got.remove, " ") != "https://a https://b" || got.tab != "shared" {
		t.Errorf("parseDebug = %+v", got)
	}
}
