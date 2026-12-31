package web

import (
	"context"
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	approvalsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/approvals/v1/approvalsv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
)

// TestSafetyModeThatWasNotSaved keeps the session store locked while a mode is chosen. The mode counts at once, the server says that it could not save it,
// the page says what the record has instead, and choosing it again saves it.
func TestSafetyModeThatWasNotSaved(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Path: "approvals?tab=modes", Prepare: func(r *rig) { m.Connect(t, r.Conn); session = begin(r, "Hello.") }})
	r.Press("Escape")
	r.Eventually("the reply", func() bool { return len(m.Asked()) > 0 })
	r.Until("the conversation", safetyShows(`$.querySelectorAll('.modes .srv').length === 2`))
	r.Eval(`document.querySelectorAll('.page:not([hidden]) .modes .srv')[1].focus()`, nil)
	r.Until("its modes", safetyShows(`$.querySelector('.d .modelist')?.innerText.includes('Same as profile') && !$.querySelector('.modelist[aria-busy]')`))
	// The window follows the conversation of the terminal before it may change it, and it asks for that a moment after the list is there.
	r.Until("the window beside the terminal", `import('/webapp/js/link/sessions.js').then((s) => s.writing(`+quoted(session)+`).can === true)`)
	record := func() string {
		return ask(r, sessionsv1connect.NewSessionServiceClient(r.Conn).Get, &sessionsv1.GetRequest{Id: session}).GetSession().GetApprovalMode()
	}

	// Whichever file holds the sessions, nobody else writes in it while its lock is held here.
	var files []string
	if err := filepath.WalkDir(r.Dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(path) == "sessions.db" {
			files = append(files, path)
		}
		return nil
	}); err != nil || len(files) == 0 {
		t.Fatalf("The session store was not found: %v", err)
	}
	var held []*sql.Conn
	for _, file := range files {
		db, err := sql.Open("sqlite", "file:"+file+"?_pragma=busy_timeout(10000)")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		conn, err := db.Conn(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
	}
	t.Logf("Locked %q", files)
	r.Eval(`document.querySelector('.page:not([hidden]) .modelist [data-row]').focus()`, nil)
	r.Press("End", "ArrowUp", "Space")
	r.safetyAsks("Ask less in this conversation?", "Ask less")
	r.safetyAnswer("Ask less")
	r.Within(time.Minute, "what the server says", safetyShows(`$.querySelector('.d .outcome')?.innerText.includes('could not save this choice')`))
	r.Shot("modes-unsaved")
	if got := ask(r, approvalsv1connect.NewApprovalsServiceClient(r.Conn).List, &approvalsv1.ListRequest{Session: session}).GetSessionMode(); got != "smart" {
		t.Fatalf("The mode is %q.", got)
	}
	if got := record(); got != "" {
		t.Fatalf("The record has %q although the store was locked.", got)
	}
	for _, conn := range held {
		if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
	}
	r.Within(time.Minute, "that the record says something else", safetyShows(`$.querySelector('.d').innerText.includes('icebath has not saved this choice.')`))
	r.Reach("Save it again")
	r.Press("Enter")
	r.safetyAsks("Ask less in this conversation?", "Ask less")
	r.safetyAnswer("Ask less")
	r.Eventually("the record", func() bool { return record() == "smart" })
	r.Until("the note gone", safetyShows(`!$.querySelector('.d').innerText.includes('icebath has not saved this choice.')`))
}
