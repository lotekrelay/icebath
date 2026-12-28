package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTheNoticesAreCurrent verifies that THIRD_PARTY_NOTICES is what this command writes for the versions go.mod requires, so a release
// never carries notices from another build.
func TestTheNoticesAreCurrent(t *testing.T) {
	root, want, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, fileName))
	if err != nil {
		t.Fatalf("%v. Run make notices.", err)
	}
	if string(got) == want {
		return
	}
	titles := func(text string) map[string]bool {
		out := map[string]bool{}
		for _, section := range strings.Split(text, "\n"+sectionLine+"\n")[1:] {
			title, _, _ := strings.Cut(section, "\n")
			out[title] = true
		}
		return out
	}
	have, need := titles(string(got)), titles(want)
	for title := range need {
		if !have[title] {
			t.Errorf("%s lacks the section %q", fileName, title)
		}
	}
	for title := range have {
		if !need[title] {
			t.Errorf("%s has the section %q, which the program no longer links at that version", fileName, title)
		}
	}
	t.Fatalf("%s does not match the modules go.mod requires. Run make notices.", fileName)
}
