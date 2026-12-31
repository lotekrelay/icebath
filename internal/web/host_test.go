package web

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// neutral is what this computer is called for everything a test starts. Pictures and the text of pages show it, so they show nothing of the
// person whose computer it is.
const neutral = "workshop"

var (
	// realHost is the real name of this computer. No test writes it anywhere.
	realHost string
	// renamed is whether this process and what it starts know the computer as neutral.
	renamed bool
)

// realName finds the real name as a word of its own. It is nil when there is nothing to look for: no name, or one that is an ordinary word of the
// client, such as server, which gives nobody away.
var realName = sync.OnceValue(func() *regexp.Regexp {
	if realHost == "" || realHost == neutral || realHost == "localhost" {
		return nil
	}
	name := regexp.MustCompile(`(?i)(^|[^\pL\pN_])` + regexp.QuoteMeta(realHost) + `($|[^\pL\pN_])`)
	word := errors.New("a word of the client")
	if filepath.WalkDir("app", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".js") {
			return err
		}
		text, err := os.ReadFile(path)
		if err == nil && name.Match(text) {
			return word
		}
		return err
	}) != nil {
		return nil
	}
	return name
})

// givesAway reports whether a text holds the real name of this computer.
func givesAway(text string) bool { return realName() != nil && realName().MatchString(text) }

// discreet is a text of a page for a log, without the real name.
func discreet(text string) string {
	if !givesAway(text) {
		return text
	}
	return realName().ReplaceAllString(text, "${1}"+neutral+"${2}")
}

// drawn is everything a picture of the page could show as text, with what stands in fields.
const drawn = `[document.title, document.body?.innerText ?? '', ...[...document.querySelectorAll('input,textarea')].map(e => e.value + ' ' + e.placeholder)].join('\n')`

// TestNothingNamesThisComputer looks for the real name where the client shows a name, and holds the check of the pictures to it.
func TestNothingNamesThisComputer(t *testing.T) {
	r := open(t, options{Fixtures: true, Path: "board"})
	if name, err := os.Hostname(); err != nil || name != neutral {
		t.Fatal("The tests know the real name of this computer. On Linux that takes a system that allows user namespaces. Elsewhere there is no way yet.")
	}
	r.Until("the neutral name", `document.querySelector('.top .chip').innerText.includes('`+neutral+`')`)
	r.Reach(neutral)
	r.Press("Enter")
	r.See("Attached to this server")
	var page string
	if r.Eval(drawn, &page); givesAway(page) {
		t.Fatal("The page shows the real name of this computer.")
	}
	dir := t.TempDir()
	if err := r.picture(dir, "fine"); err != nil {
		t.Fatal(err)
	}
	if realName() == nil {
		return
	}
	// A page that does show it gets no picture, and the text of it for a log has another name.
	r.Eval(`document.querySelector('.windows').append(`+quoted("on "+realHost+", here")+`)`, nil)
	if err := r.picture(dir, "wrong"); err == nil {
		t.Error("A page with the real name of this computer got a picture.")
	}
	if _, err := os.Stat(filepath.Join(dir, "wrong.png")); err == nil {
		t.Error("The picture with the real name was written.")
	}
	if text := r.text(); givesAway(text) || !strings.Contains(text, "on "+neutral+", here") {
		t.Error("The text of a page for a log holds the real name of this computer.")
	}
}

// TestTheOtherNameGivesNoRights holds the process with the neutral name to what the person may do. It had the right to set that name, and a
// process that kept it would read and write what a test means to be out of reach.
func TestTheOtherNameGivesNoRights(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "closed")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "secret")
	if err := os.WriteFile(file, []byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(file); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("A file nobody may read was read: %v", err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o700) }()
	if err := os.WriteFile(filepath.Join(dir, "new"), nil, 0o600); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("A file was made in a folder nobody may write: %v", err)
	}
	if status, err := os.ReadFile("/proc/self/status"); err == nil && !strings.Contains(string(status), "CapEff:\t0000000000000000") {
		t.Error("The tests run with rights the person does not have.")
	}
}
