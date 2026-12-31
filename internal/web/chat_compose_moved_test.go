package web

import (
	"strings"
	"testing"

	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

// composeProfiles opens a new conversation in the profile default beside a second one, work, which has the same model.
func composeProfiles(t *testing.T, m *model) *rig {
	t.Helper()
	r := composeTalk(t, m, options{Prepare: func(r *rig) {
		ask(r, profilev1connect.NewProfileServiceClient(r.Conn).Create, &profilev1.CreateRequest{Name: "work", Clone: true})
	}})
	r.watchCalls()
	return r
}

// composeInWork sends a message from a new conversation of the profile work and returns its text as the server has it.
func (r *rig) composeInWork(text string) string {
	r.t.Helper()
	r.Visit("chat")
	r.Until("a new conversation", `location.pathname === '/webapp/chat' && document.activeElement === `+message)
	r.Until("no attachment", composeChips+`.length === 0`)
	r.Type(text)
	r.Press("Enter")
	session := r.Session()
	var said string
	r.Eventually("the message in work", func() bool {
		for _, m := range ask(r, r.sessions().Page, &sessionsv1.PageRequest{Id: session, Profile: "work", View: "display"}).GetMessages() {
			if m.GetRole() == sessionsv1.Role_ROLE_USER {
				said = m.GetText()
			}
		}
		return said != ""
	})
	return said
}

// TestChatComposeUploadStaysWithItsProfile lets the window move to another profile while a file goes up. The file stays with the conversation it
// was given to, and no message of the other profile carries it.
func TestChatComposeUploadStaysWithItsProfile(t *testing.T) {
	m := newModel(t)
	r := composeProfiles(t, m)
	r.Allow("404", "400")
	r.Say("Say hello.")
	session := r.Session()
	r.Idle(session)
	r.Eval(`window.hold = 'AgentService/Attach'`, nil)
	r.composeGive("drop", ".pane.active .talk", "", composeFile{"late.txt", "text/plain", []byte("Leeks come late.")})
	r.Until("the upload on its way", `window.waits.length > 0`)
	r.moves("work")
	if said := r.composeInWork("Only for work"); said != "Only for work" {
		t.Errorf("The message in work says %q.", said)
	}
	r.Eval(`window.let()`, nil)
	r.Eventually("the file with its own conversation", func() bool { return len(r.composeStaged(session)) == 1 })
	r.Until("no attachment in work", composeChips+`.length === 0 && `+message+`.value === ''`)
	var sent string
	r.Eval(`window.sent.filter(s => /^(Attach|Detach) /.test(s)).join()`, &sent)
	if sent != "Attach default" {
		t.Errorf("The page sent %q for the file.", sent)
	}
}

// TestChatComposeBeginStaysWithItsProfile lets the window move while the conversation for a file is being started. The file begins none in the other
// profile, and says why it did not go once the person is back.
func TestChatComposeBeginStaysWithItsProfile(t *testing.T) {
	m := newModel(t)
	r := composeProfiles(t, m)
	r.Eval(`window.hold = 'SessionService/Create'`, nil)
	r.composeGive("drop", ".pane.active .talk", "", composeFile{"early.txt", "text/plain", []byte("Leeks come early.")})
	r.Press("Enter") // The message waits for the file, in default alone.
	r.Until("the conversation on its way", `window.waits.length > 0`)
	r.moves("work")
	r.Until("nothing of the file", composeChips+`.length === 0`)
	r.Eval(`window.let()`, nil)
	if said := r.composeInWork("Nothing goes with this"); said != "Nothing goes with this" {
		t.Errorf("The message in work says %q.", said)
	}
	var sent string
	r.Eval(`window.sent.filter(s => /^Attach /.test(s)).join()`, &sent)
	if sent != "" {
		t.Errorf("The page sent %q for a file whose conversation the window had left.", sent)
	}
	r.moves("default")
	r.Visit("chat")
	r.Until("why the file did not go", composeChips+`.some(c => c.includes('early.txt') && c.includes('went somewhere else'))`)
	r.Shot("left-behind")
	if composeAsked(m, "early.txt") || strings.Contains(strings.Join(m.Asked(), " "), "Leeks come early") {
		t.Error("The file reached the model.")
	}
}
