package connection

import (
	"testing"

	webappv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/webapp/v1"
)

// TestBrowsersOfOneNameAreToldApart holds the list to one thing that differs for each row.
func TestBrowsersOfOneNameAreToldApart(t *testing.T) {
	const password = "with the password"
	old, young := "Mozilla/5.0 (X11; Linux x86_64; rv:139.0) Gecko/20100101 Firefox/139.0", "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"
	chrome := "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	for name, c := range map[string]struct{ agents, says []string }{
		"alone":             {[]string{old, chrome}, []string{password, password}},
		"another version":   {[]string{old, young}, []string{"... rv:139.0) Gecko/20100101 Firefox/139.0", "... rv:140.0) Gecko/20100101 Firefox/140.0"}},
		"the same":          {[]string{old, old}, []string{"ID a", "ID b"}},
		"two of three":      {[]string{old, old, young}, []string{"ID a", "ID b", "... rv:140.0) Gecko/20100101 Firefox/140.0"}},
		"one unknown":       {[]string{"curl/8.1"}, []string{"curl/8.1"}},
		"unknown ones":      {[]string{"curl/8.1", "wget/1.2", ""}, []string{"curl/8.1", "wget/1.2", "gave no name"}},
		"hidden characters": {[]string{"cu\x1brl/8.1"}, []string{"curl/8.1"}},
	} {
		var all []*webappv1.Browser
		for i, agent := range c.agents {
			all = append(all, &webappv1.Browser{Id: string(rune('a' + i)), UserAgent: agent, SignIn: webappv1.SignIn_SIGN_IN_PASSWORD})
		}
		for i, b := range all {
			if got := apart(all, b); got != c.says[i] {
				t.Errorf("%s: browser %d is told apart by %q, not %q.", name, i, got, c.says[i])
			}
		}
	}
}
