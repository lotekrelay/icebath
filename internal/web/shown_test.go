package web

import (
	"os"
	"regexp"
	"testing"
)

// TestTheSharedTestsAskThePageThatShows reads the tests every place runs beside its own. A selector on the whole document finds the page of
// another place too, as soon as one stands before the page that is meant.
func TestTheSharedTestsAskThePageThatShows(t *testing.T) {
	// What is meant to be anywhere: parts of the window, what lies over it, the door, a page by its name, and the checks that go over the whole window.
	anywhere := regexp.MustCompile(`^(\.page|\[role=dialog\]|\.toast|\.top|\.app|\.side-open|\.pal|\.pi\b|\.windows|\.link-out|\.ask|\.judged|#door-password|\.why-here|button,|dd,|input,textarea)`)
	asks := regexp.MustCompile(`document\.querySelector(?:All)?\('([^'\n]*)'\)`)
	for _, file := range []string{"hidden_test.go", "look_test.go", "place_test.go", "request_test.go", "settings_test.go", "shell_test.go"} {
		text, err := os.ReadFile(file)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, found := range asks.FindAllSubmatch(text, -1) {
			if !anywhere.Match(found[1]) {
				t.Errorf("%s looks for %s in the whole document. Use shown or shownAll, which look in the page that shows.", file, found[1])
			}
		}
	}
}
