package updates

import (
	"strings"
	"testing"

	icebath "github.com/lotekrelay/icebath-server/v2"
	uninstallv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/uninstall/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// TestUninstallIsToldAsItEnded reads the messages of a run that no test may start: an item that failed is never a full success.
func TestUninstallIsToldAsItEnded(t *testing.T) {
	var now removed
	for _, event := range []*uninstallv1.Event{{Kind: &uninstallv1.Event_Step{Step: "Stopping 1 running item"}},
		{Kind: &uninstallv1.Event_Done{Done: &uninstallv1.Done{Title: "Profile activity", Outcome: "stopped"}}}} {
		var out *link.Outcome
		if now, out = tally(removal{}, now, event); out != nil {
			t.Fatal("The uninstall ended before its account.")
		}
	}
	if now.step != "Stopping 1 running item" || len(now.done) != 1 {
		t.Fatalf("The page holds %+v.", now)
	}
	account := &uninstallv1.Account{Scope: &uninstallv1.Scope{Mode: "program"}, Later: "/tmp/later.log", Ends: true, Notes: []string{"Install it again with the script."},
		Done: []*uninstallv1.Done{{Title: "Profile activity", Outcome: "stopped"}, {Title: "icebath program", Outcome: "failed", Why: "Permission denied."}}}
	now, out := tally(removal{}, now, &uninstallv1.Event{Kind: &uninstallv1.Event_Account{Account: account}})
	if out == nil || out.Tone != link.Warned || len(now.done) != 2 {
		t.Fatalf("The uninstall reads as %+v.", out)
	}
	for _, want := range []string{"1 of its items could not be removed", "Install it again with the script.", "/tmp/later.log", "The server stops now."} {
		if !strings.Contains(out.Text(), want) {
			t.Errorf("The outcome lacks %q: %s", want, out.Text())
		}
	}
	account.Done = account.Done[:1]
	if out := closing(account); out.Tone != link.Good {
		t.Errorf("A clean uninstall reads as %+v.", out)
	}
}

func TestScopeNamesOnlyWhatWasChosen(t *testing.T) {
	if s := (removal{mode: "program", every: true}).scope(); s.GetEveryProfile() || len(s.GetProfiles()) > 0 {
		t.Errorf("Removing the program names profiles: %v", s)
	}
	if s := (removal{mode: "data", profiles: "home\nwork"}).scope(); s.GetEveryProfile() || len(s.GetProfiles()) != 2 {
		t.Errorf("The chosen profiles are not in the scope: %v", s)
	}
}

// TestCutUpdateBelongsToOnePlace holds a cut update to where it ran: its request ID starts another update on any other server and in any
// other profile.
func TestCutUpdateBelongsToOnePlace(t *testing.T) {
	remote := func(address, profile string) place {
		return placeOf(link.Server{Profile: profile, Reach: icebath.Reach{Server: address}})
	}
	own := func(address string) place {
		return placeOf(link.Server{Profile: "default", Reach: icebath.Reach{Server: address, Local: true}})
	}
	if own("http://127.0.0.1:1111") != own("http://127.0.0.1:2222") {
		t.Error("The folder's own server is another place after it restarts on another port.")
	}
	if remote("https://a.example", "default") == remote("https://b.example", "default") || remote("https://a.example", "default") == remote("https://a.example", "work") ||
		remote("https://a.example", "default") == own("http://127.0.0.1:1111") {
		t.Error("Another server or another profile passes for the place of the update.")
	}
}
