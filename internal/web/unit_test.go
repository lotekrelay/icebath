package web

import (
	"testing"
)

// TestCore runs testdata/fixtures/unit in the browser: the reactive core, keyed lists, the messages, and the values settings travel in.
func TestCore(t *testing.T) {
	r := open(t, options{Fixtures: true})
	for _, browser := range []string{"new", "old"} {
		r.Go("http://" + r.Address + "/webapp/unit.html?" + browser)
		r.Until("the unit tests", "document.title === 'ran' && location.search === '?"+browser+"'")
		var results []struct {
			Name string
			OK   bool
			Why  string
		}
		r.Eval("window.results", &results)
		if len(results) < 30 {
			t.Fatalf("Only %d tests ran.", len(results))
		}
		for _, result := range results {
			t.Run(browser+"/"+result.Name, func(t *testing.T) {
				if !result.OK {
					t.Error(result.Why)
				}
			})
		}
	}
}
