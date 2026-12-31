package web

import (
	"strings"
	"testing"

	peersv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/peers/v1/peersv1connect"
	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1/botsv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
)

// msgBot reads a bot of the roster.
func msgBot(r *rig, handle string) *botsv1.Bot {
	r.t.Helper()
	for _, b := range ask(r, botsv1connect.NewBotsServiceClient(r.Conn).Roster, &botsv1.RosterRequest{}).GetBots() {
		if b.GetHandle() == handle {
			return b
		}
	}
	return nil
}

// msgHostile is what somebody who means harm may write: a link, HTML, and characters that hide or turn text around.
const msgHostile = "See [the notes](https://example.com/notes) <img src=x onerror=\"document.title='owned'\"> <b>bold</b> and pay\u202efdp.exe\u200b now"

// msgHarmless holds a text somebody wrote to what the page may do with it: HTML is text, hidden characters show, and a link goes the way the window opens
// every link of the outside.
func (r *rig) msgHarmless(where string) {
	r.t.Helper()
	r.Until("the text in "+where, `document.querySelector(`+quoted(where)+`)?.innerText.includes('the notes')`)
	var got struct {
		Tags, Hidden, Escaped, Text bool
		Title                       string
	}
	r.Eval(`(() => { const e = document.querySelector(`+quoted(where)+`), t = e.innerText; return { tags: !!e.querySelector('img,b,script'), hidden: /[\u202e\u200b]/.test(t), escaped: /202e/i.test(t) && /200b/i.test(t), text: t.includes('<img src=x') && t.includes('<b>bold</b>'), title: document.title } })()`, &got)
	if got.Tags || got.Hidden || !got.Escaped || !got.Text || got.Title == "owned" {
		r.t.Errorf("What somebody wrote does more than show in %s: %+v", where, got)
	}
	r.Eval(`window.open = (...args) => { window.openedLink = args; return null }`, nil)
	r.Eval(`document.querySelector(`+quoted(where)+`).querySelector('a, .outward').click()`, nil)
	r.Until("the link going the window's way", `window.openedLink?.[0] === 'https://example.com/notes' && window.openedLink[2].includes('noopener')`)
	r.See("The page opened in a new tab.")
}

// TestMessagingBots makes a profile a bot, writes to it and reads the answer, sends one again that failed, and takes the bot away.
func TestMessagingBots(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "bots", Prepare: func(r *rig) { m.Connect(t, r.Conn); msgProfiles(r, "reviewer") }})
	r.Allow("400")
	m.On("Review this", say{Text: msgHostile})
	r.Until("the bots", `document.querySelector('.page:not([hidden]) .split, .page:not([hidden]) .empty')`)
	r.Press("Escape")
	if msgBot(r, "reviewer") != nil {
		ask(r, botsv1connect.NewBotsServiceClient(r.Conn).Remove, &botsv1.RemoveRequest{Bot: "reviewer"})
	}
	r.Press("n")
	r.Until("the form", inDialog+`?.querySelector('select')`)
	r.Type("reviewer")
	r.Reach("Title")
	r.Type("Second pair of eyes")
	r.Press("Enter")
	r.Eventually("the bot", func() bool { return msgBot(r, "reviewer").GetTitle() == "Second pair of eyes" })
	r.Until("the bot on the page", `location.pathname === '/webapp/bots/reviewer' && `+msgDetail+`?.querySelector('h2')?.innerText === '@reviewer'`)
	r.Reach("Message @reviewer")
	r.Type("Review this please")
	r.Press("Enter")
	r.Within(4*patience, "the answer", `document.querySelector('.msg .answer')`)
	r.Until("a settled message", `document.querySelector('.msg .st').innerText === 'answered'`)
	r.msgHarmless(".msg .answer")
	r.Shot("bots")
	r.ReachBack("Details")
	r.Press("Enter")
	r.Until("all of it", inDialog+`?.querySelector('.kv')?.innerText.includes('Message ID')`)
	r.Press("Escape")
	r.Until("the dialog to go", `!`+inDialog)

	// A message the bot could not answer says why, and goes again as a new one.
	client := botsv1connect.NewBotsServiceClient(r.Conn)
	count := func() int {
		return len(ask(r, client.Messages, &botsv1.MessagesRequest{Bot: "reviewer"}).GetMessages())
	}
	m.On("break now", say{Fail: 401})
	r.Reach("Message @reviewer")
	r.Type("break now")
	r.Press("Enter")
	r.Within(4*patience, "the failure", `document.querySelector('.msg .st.fail') && document.querySelector('.msg .outcome.bad')`)
	before := count()
	r.ReachBack("Send again")
	r.Press("Enter")
	r.Eventually("one more message", func() bool { return count() == before+1 })

	menu := func(downs int) {
		t.Helper()
		r.ReachBack("More for reviewer")
		r.Press("Enter")
		r.Until("the menu", `document.activeElement.innerText === 'Change its title'`)
		for range downs {
			r.Press("ArrowDown")
		}
		r.Press("Enter")
	}
	menu(0)
	r.Until("the title", inDialog+` && document.activeElement.value === 'Second pair of eyes'`)
	r.Clear()
	r.Type("Critic")
	r.Press("Enter")
	r.Eventually("the title", func() bool { return msgBot(r, "reviewer").GetTitle() == "Critic" })
	r.Until("the dialog to go", `!`+inDialog)
	r.Within(4*patience, "no message on its way", `![...document.querySelectorAll('.msg .btn')].some(b => b.innerText === 'Stop')`)
	was := ask(r, client.Chat, &botsv1.ChatRequest{Bot: "reviewer"}).GetSession()
	menu(1)
	r.msgConfirms("Start @reviewer afresh?")
	r.See("Its next message starts a new conversation.")
	if now := ask(r, client.Chat, &botsv1.ChatRequest{Bot: "reviewer"}).GetSession(); now == was {
		t.Fatal("The bot goes on in its old conversation.")
	}
	menu(2)
	r.msgConfirms("Remove @reviewer?")
	r.Eventually("no bot", func() bool { return msgBot(r, "reviewer") == nil })
	names := []string{}
	for _, p := range ask(r, profilev1connect.NewProfileServiceClient(r.Conn).List, &profilev1.ListRequest{}).GetProfiles() {
		names = append(names, p.GetName())
	}
	if !strings.Contains(strings.Join(names, " "), "reviewer") {
		t.Fatalf("Removing the bot took its profile: %v", names)
	}
}

// msgPaired reads the icebaths a server is paired with.
func msgPaired(r *rig) []*peersv1.Peer {
	r.t.Helper()
	return ask(r, peersv1connect.NewPeersServiceClient(r.Conn).List, &peersv1.ListRequest{}).GetPeers()
}

// msgPairingLine opens the dialog that lets another icebath in, and gives the line it holds.
func (r *rig) msgPairingLine() string {
	r.t.Helper()
	r.Eval(`document.activeElement.blur()`, nil)
	r.Press("i")
	r.Until("the line, hidden", inDialog+`?.querySelector('.line-code pre')?.innerText.includes('•')`)
	r.Shot("peers-invite")
	r.Reach("Show it")
	r.Press("Enter")
	r.Until("the line", inDialog+`.querySelector('.line-code pre').innerText.length > 60`)
	var line string
	r.Eval(inDialog+`.querySelector('.line-code pre').innerText`, &line)
	r.Press("Escape")
	r.Until("the dialog to go", `!`+inDialog)
	return line
}

// TestMessagingPeers pairs two isolated icebaths with each other from two browsers, sends work from one to the other, and unpairs them.
func TestMessagingPeers(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "peers", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400", "404", "503")
	r.See("No other icebath yet")
	r.Press("Escape")
	other := r.msgSecond(t)
	m.Connect(t, other.Conn)
	other.tab = newTab(t)
	other.Size(1440, 900)
	other.Allow("400")
	other.Go(other.LaunchURL(nil))
	other.Until("the window", "document.querySelector('.app .page:not([hidden])')")
	other.Visit("peers")
	other.See("No other icebath yet")
	other.Press("Escape")

	pair := func(at *rig, line, name string) {
		t.Helper()
		at.Press("n")
		at.Until("the form", inDialog+` && document.activeElement.type === 'password'`)
		// A line that is not one is refused where it was pasted.
		at.Type("not a line")
		at.See("That is not a pairing line.")
		at.Clear()
		at.Type(line)
		at.See("It is read.")
		at.Reach("Name here")
		at.Type("Not A Name!")
		at.Press("Enter")
		at.Until("the refusal, with everything kept", inDialog+`?.querySelector('.e, .outcome.bad')?.innerText.length > 5 && [...`+inDialog+`.querySelectorAll('input')].some(i => i.value === 'Not A Name!')`)
		at.Shot("peers-refused")
		at.ReachBack("Name here")
		at.Clear()
		at.Type(name)
		at.Press("Enter")
		at.Eventually("the pairing", func() bool {
			all := msgPaired(at)
			return len(all) == 1 && all[0].GetName() == name && all[0].GetKeyed()
		})
		at.Within(2*patience, "an answer from the other side", `!`+inDialog+` && `+msgDetail+`?.querySelector('.dh .st')?.innerText === 'answers'`)
	}
	pair(r, other.msgPairingLine(), "studio")
	pair(other, r.msgPairingLine(), "atlas")
	r.Shot("peers")
	var leaked bool
	r.Eval(`/icebath-pair:[A-Za-z0-9]{20}/.test(document.documentElement.outerHTML + JSON.stringify({ ...localStorage, ...sessionStorage }))`, &leaked)
	if leaked {
		t.Error("The page keeps the pairing line.")
	}

	// Work for the other one, whose answer is somebody else's text.
	m.On("Summarize", say{Text: msgHostile})
	r.msgTabTo("About studio", "Work")
	r.Reach("What studio should do")
	r.Type("Summarize the logs")
	r.Reach("Send it")
	r.Press("Enter")
	r.Within(4*patience, "the answer", `document.querySelector('.msg .md')`)
	r.msgHarmless(".msg .md")
	r.Shot("peers-work")

	r.Reach("Forget")
	r.Press("Enter")
	r.Eventually("no run", func() bool {
		return len(ask(r, peersv1connect.NewPeersServiceClient(r.Conn).Runs, &peersv1.RunsRequest{}).GetRuns()) == 0
	})

	// A new key on one side cuts the other one off, which says so.
	other.Eval(`document.activeElement.blur()`, nil)
	other.Press("i")
	other.Until("the dialog", inDialog+`?.querySelector('.line-code')`)
	other.Reach("Replace the key")
	other.Press("Enter")
	other.Until("the question", `document.body.innerText.includes('Replace the key of this profile?') && document.activeElement.innerText === 'Cancel'`)
	other.Press("Shift+Tab", "Enter")
	other.See("The old key works no more.")
	other.Press("Escape")
	other.Until("the dialog to go", `!`+inDialog)
	r.ReachBack("Check again")
	r.Press("Enter")
	r.Within(2*patience, "the refused key", msgDetail+`.querySelector('.dh .st').innerText === 'answers, and refuses this key'`)
	r.Shot("peers-cut-off")

	unpair := func(at *rig, name string) {
		t.Helper()
		at.ReachBack("Unpair")
		at.Press("Enter")
		at.msgConfirms("Unpair " + name + "?")
		at.Eventually("no pairing", func() bool { return len(msgPaired(at)) == 0 })
	}
	unpair(r, "studio")
	if len(msgPaired(other)) != 1 {
		t.Fatal("Unpairing one side unpaired the other.")
	}
	unpair(other, "atlas")
}
