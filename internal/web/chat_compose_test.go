package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	slashv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/slash/v1/slashv1connect"
)

// composeSettings gives the model images as they are, and has a message sent while a reply runs wait for its end.
func composeSettings(r *rig) {
	for key, value := range map[string]string{"agent.image_input_mode": "native", "agent.busy_input_mode": "queue"} {
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: key, Value: value})
	}
}

// composeTalk is talk with the settings these tests go by.
func composeTalk(t *testing.T, m *model, o options) *rig {
	t.Helper()
	prepare := o.Prepare
	o.Prepare = func(r *rig) {
		composeSettings(r)
		if prepare != nil {
			prepare(r)
		}
	}
	return talk(t, m, o)
}

// composeHolds waits until the field has exactly this text.
func (r *rig) composeHolds(text string) {
	r.t.Helper()
	r.Until("the text "+text+" in the field", message+`.value === `+quoted(text))
}

// composeEnter waits until the main button carries Enter and says that it does this.
func (r *rig) composeEnter(does string) {
	r.t.Helper()
	r.Until("Enter on the main button, which "+does, `(() => { const b = document.querySelector('.pane.active .composer .btn.go'); return b.title === `+quoted("Enter "+does)+` && b.querySelector('kbd')?.textContent === 'Enter' })()`)
}

// composeBusy sends a message whose reply goes on until the returned function is called. It returns the conversation.
func (r *rig) composeBusy(m *model, words string) (session string, end func()) {
	r.t.Helper()
	gate := make(chan struct{})
	m.On(words, say{Text: "Done with it.", Until: gate})
	r.Say(words)
	session = r.Session()
	r.Eventually("a reply that runs", func() bool { return r.composeRuns(session) })
	r.Eventually("the message at the model", func() bool { return composeAsked(m, words) })
	r.Until("the Stop button", `[...document.querySelectorAll('.pane.active .composer button')].some(b => b.textContent.startsWith('Stop'))`)
	return session, func() { close(gate) }
}

func (r *rig) composeRuns(session string) bool {
	for _, s := range ask(r, r.agent().Live, &agentv1.LiveRequest{}).GetSessions() {
		if s.GetSessionId() == session {
			return s.GetBusy()
		}
	}
	return false
}

func (r *rig) composeQueue(session string) []*agentv1.Pending {
	r.t.Helper()
	return ask(r, r.agent().ListQueue, &agentv1.ListQueueRequest{SessionId: session}).GetMessages()
}

func (r *rig) composeQueued(session string) (texts []string) {
	r.t.Helper()
	for _, p := range r.composeQueue(session) {
		texts = append(texts, p.GetText())
	}
	return texts
}

func (r *rig) composeStaged(session string) []*agentv1.Staged {
	r.t.Helper()
	return ask(r, r.agent().Attached, &agentv1.AttachedRequest{SessionId: session}).GetStaged()
}

// composeSaid is what the person said in a conversation, as the server has it.
func (r *rig) composeSaid(session string) (all []*sessionsv1.Message) {
	r.t.Helper()
	for _, stored := range r.Stored(session) {
		if stored.GetRole() == sessionsv1.Role_ROLE_USER {
			all = append(all, stored)
		}
	}
	return all
}

// composeAsked reports whether the model got a message with words in it.
func composeAsked(m *model, words string) bool {
	return slices.ContainsFunc(m.Asked(), func(s string) bool { return strings.Contains(s, words) })
}

func composePicture(width, height int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		for y := range height {
			m.Set(x, y, color.RGBA{uint8(40 + x*160/width), uint8(90 + y*120/height), 200, 255})
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, m)
	return out.Bytes()
}

// composeFile is a file as the page gets it from the desktop.
type composeFile struct {
	name, kind string
	data       []byte
}

// composeGive dispatches a real drop or paste event at the element of a selector, with files and a text in its DataTransfer. It reports whether
// the page took it, which keeps the browser from acting on it.
func (r *rig) composeGive(event, at, text string, files ...composeFile) bool {
	r.t.Helper()
	var b strings.Builder
	for _, f := range files {
		fmt.Fprintf(&b, "d.items.add(new File([Uint8Array.from(atob(%s), c => c.charCodeAt(0))], %s, { type: %s }));", quoted(base64.StdEncoding.EncodeToString(f.data)), quoted(f.name), quoted(f.kind))
	}
	if text != "" {
		fmt.Fprintf(&b, "d.setData('text/plain', %s);", quoted(text))
	}
	made := "new DragEvent('" + event + "', { dataTransfer: d, bubbles: true, cancelable: true })"
	if event == "paste" {
		made = "new ClipboardEvent('paste', { clipboardData: d, bubbles: true, cancelable: true })"
	}
	var taken bool
	r.Eval("(() => { const d = new DataTransfer(); "+b.String()+" return !document.querySelector("+quoted(at)+").dispatchEvent("+made+") })()", &taken)
	return taken
}

const composeField = ".page:not([hidden]) .pane.active textarea[aria-label=Message]"

func (r *rig) composePaste(text string, files ...composeFile) {
	r.t.Helper()
	if !r.composeGive("paste", composeField, text, files...) && text != "" {
		// What the page leaves to the browser goes in at the caret.
		r.Eval("document.execCommand('insertText', false, "+quoted(text)+")", nil)
	}
}

// composeCall sends a call of the browser's window, which holds the conversations it started. The terminal is refused in those.
func (r *rig) composeCall(module, service, method, request string) {
	r.t.Helper()
	r.Eval("(async () => { const { send } = await import('/webapp/js/link/call.js'), m = await import('/webapp/js/gen/"+module+".js'); await send(m."+service+"."+method+"("+request+")) })()", nil)
}

// composeHandle sets what the conversation does with a message sent while a reply runs.
func (r *rig) composeHandle(session, mode string) {
	r.t.Helper()
	// The page has heard the end of the reply before, unless one runs, so what the stream tells next is about this change.
	if !r.composeRuns(session) {
		r.Until("no Stop button", `![...document.querySelectorAll('.pane.active .composer button')].some(b => b.textContent.startsWith('Stop'))`)
	}
	r.composeCall("plugins_agent", "AgentService", "SetBusy", "{ sessionId: "+quoted(session)+", mode: "+quoted(mode)+" }")
}

// TestChatComposeArrival types on arrival, in a conversation of the terminal with the draft that was handed over.
func TestChatComposeArrival(t *testing.T) {
	m := newModel(t)
	var session string
	r := open(t, options{Door: true, Prepare: func(r *rig) {
		m.Connect(t, r.Conn)
		session = begin(r, "Say hello.")
	}})
	watch(r, session)
	r.Go(r.LaunchURL(url.Values{"to": {"chat"}, "session": {session}, "draft": {"and mention the ping timer in the"}, "terminal": {"atlas"}}))
	r.composeHolds("and mention the ping timer in the")
	r.Until("the focus in the message field", `document.activeElement === `+message)
	r.Until("the caret behind the draft", message+`.selectionStart === `+message+`.value.length`)
	r.Type(" client")
	r.composeHolds("and mention the ping timer in the client")
	r.Press("Escape")
	r.composeHolds("and mention the ping timer in the client")
	r.Press("Enter")
	r.composeHolds("")
	r.Eventually("the message in the terminal's conversation", func() bool {
		return strings.Contains(fmt.Sprint(r.Stored(session)), "and mention the ping timer in the client")
	})
}

// TestChatComposeWays sends in every way a message can go while a reply runs, and reads each back from the server.
func TestChatComposeWays(t *testing.T) {
	m := newModel(t)
	r := composeTalk(t, m, options{})
	r.Until("nothing said about Enter over an empty field", `!document.querySelector('.composer .btn.go kbd') && !document.querySelector('.composer .enters')`)
	r.Type("hello")
	r.composeEnter("sends")
	r.Clear()
	session, end := r.composeBusy(m, "work for long")

	r.Type("open a pull request")
	r.composeEnter("queues it")
	r.See("Correct it now")
	r.Until("one line of buttons", `(() => { const b = document.querySelector('.composer .b'); return b.clientHeight < 45 })()`)
	r.Shot("busy")
	r.Press("Enter")
	r.Eventually("a queued message", func() bool {
		q := r.composeQueue(session)
		return len(q) == 1 && q[0].GetText() == "open a pull request" && q[0].GetState() == agentv1.PendingState_PENDING_STATE_QUEUED
	})
	r.See("Next, when this reply ends")
	r.See("1 queued")

	// Shift+Enter breaks the line, and the field grows with it.
	r.Type("no, the other branch")
	r.Press("Shift+Enter")
	r.Type("and only that")
	r.composeHolds("no, the other branch\nand only that")
	r.Until("a higher field", message+`.clientHeight >= 44`)
	r.Press("Alt+Enter")
	r.composeHolds("")
	r.Eventually("the correction at the model", func() bool { return composeAsked(m, "no, the other branch") })
	if q := r.composeQueued(session); len(q) != 1 {
		t.Errorf("The correction changed the queue to %q.", q)
	}

	r.Type("what is a leek")
	r.Press("Alt+X")
	r.Eventually("the side question at the model", func() bool { return composeAsked(m, "what is a leek") })
	r.Type("count the plants")
	r.Press("Alt+Z")
	r.Eventually("the background work at the model", func() bool { return composeAsked(m, "count the plants") })
	end()
	r.Idle(session)
	for _, said := range r.composeSaid(session) {
		if strings.Contains(said.GetText(), "leek") || strings.Contains(said.GetText(), "count the plants") {
			t.Errorf("%q went into the conversation.", said.GetText())
		}
	}

	r.composeHandle(session, "steer")
	_, end = r.composeBusy(m, "steady work")
	r.Type("go left")
	r.composeEnter("steers the reply")
	r.Press("Enter")
	r.Eventually("a message that steers", func() bool {
		return slices.ContainsFunc(r.composeQueue(session), func(p *agentv1.Pending) bool {
			return p.GetText() == "go left" && p.GetState() == agentv1.PendingState_PENDING_STATE_STEERING
		})
	})
	end()
	r.Idle(session)

	r.composeHandle(session, "interrupt")
	_, end = r.composeBusy(m, "endless work")
	r.Type("clear the table")
	r.composeEnter("stops the reply and sends")
	r.See("Queue it")
	r.Press("Alt+Enter")
	r.Eventually("a queued message", func() bool { return slices.Contains(r.composeQueued(session), "clear the table") })
	if !r.composeRuns(session) {
		t.Error("Queueing stopped the reply.")
	}
	r.Type("stop, do this")
	r.Press("Enter")
	r.Eventually("the interrupting message at the model", func() bool { return composeAsked(m, "stop, do this") })
	end()
	r.Idle(session)
	r.Shot("idle")
}

// TestChatComposeText checks what the field knows about its text by itself.
func TestChatComposeText(t *testing.T) {
	r := composeTalk(t, nil, options{})
	var wrong []string
	r.Eval(`(async () => {
  const { apart, behind, carry, linksIn, looksLikePath, mend, placeOf, quoted, wordsAt } = await import('/webapp/js/chat/compose/text.js')
  const wrong = [], is = (what, got, want) => { if (JSON.stringify(got) !== JSON.stringify(want)) wrong.push(what + ': ' + JSON.stringify(got) + ', not ' + JSON.stringify(want)) }
  is('spoken words behind a word', apart('the upload test', 'Look at', ''), ' the upload test')
  is('before a word', apart('at', 'Look ', 'the test'), 'at ')
  is('before a comma', apart('here', 'Look', ', then'), ' here')
  is('in an empty field', apart('Look', '', ''), 'Look')
  const folds = [{ label: '[[ [9 lines] ]]', text: 'x' }]
  is('written into a label', mend('a [[ [9 lines] ]] b', 'a [[ [9 liZnes] ]] b', folds), { text: 'a [[ [9 lines] ]]Z b', caret: 18 })
  is('cut from a label', mend('a [[ [9 lines] ]] b', 'a [[ [9 lines] ] b', folds), { text: 'a  b', caret: 2 })
  is('beside a label', mend('a [[ [9 lines] ]] b', 'aa [[ [9 lines] ]] b', folds).caret, -1)
  is('paths', ['/etc/hosts', '/status', '~/a', './a', '"/my file"', 'C:\\a', 'and/or', 'file:///a', '/help me/now'].map(looksLikePath), [true, false, true, true, true, true, false, true, false])
  is('a reference in quotes', wordsAt('see @file:"my no', 16), { line: '', ref: '@file:"my no' })
  is('an address is no reference', wordsAt('me@home', 7).ref, '')
  is('code points', placeOf('a🥬b', 2), 3)
  is('links', linksIn('see https://a.b/c, and (https://d.e/f).'), ['https://a.b/c', 'https://d.e/f'])
  is('what follows a path', [behind('/a/b.png look', 'look'), behind('/a/b.png', '[User attached image: b.png]')], ['look', ''])
  is('quotes', [quoted('/a/b.txt'), quoted("/a/it's here")], ['/a/b.txt', "'/a/it'\\''s here'"])
  is('a reference goes once', carry('read @file:a', [{ reference: '@file:a' }, { reference: '@file:b' }]), 'read @file:a\n@file:b')
  return wrong
})()`, &wrong)
	for _, w := range wrong {
		t.Error(w)
	}
}

// TestChatComposeStops stops the reply from the button and with Esc, whose name stands on the button only while Esc would.
func TestChatComposeStops(t *testing.T) {
	m := newModel(t)
	r := composeTalk(t, m, options{})
	session, end := r.composeBusy(m, "work for long")
	defer end()
	r.Until("Esc on the button", `[...document.querySelectorAll('.composer button')].find(b => b.textContent.startsWith('Stop')).textContent.includes('Esc')`)
	r.Press("Alt+Q")
	r.Until("the other key while a panel is open", `[...document.querySelectorAll('.composer button')].find(b => b.textContent.startsWith('Stop')).textContent.includes('Alt')`)
	r.Press("Escape")
	r.Until("the focus back in the field", `document.activeElement === `+message)
	r.Reach("Stop")
	r.Press("Enter")
	r.Eventually("the end of the reply", func() bool { return !r.composeRuns(session) })
	r.Until("the focus in the field", `document.activeElement === `+message)
}

// composeCommand returns a command the server offers that fits.
func composeCommand(r *rig, what string, fits func(*slashv1.Command) bool) *slashv1.Command {
	r.t.Helper()
	all := ask(r, slashv1connect.NewSlashServiceClient(r.Conn).List, &slashv1.ListRequest{Surface: "webapp"}).GetCommands()
	at := slices.IndexFunc(all, fits)
	if at < 0 {
		r.t.Fatalf("The server offers no command that %s.", what)
	}
	return all[at]
}

const composeOffers = `[...document.querySelectorAll('.composer .slash:not([hidden]) .o')]`

// TestChatComposeCommands completes commands with what the server offers, and runs one.
func TestChatComposeCommands(t *testing.T) {
	r := composeTalk(t, newModel(t), options{})
	r.Say("Say hello.")
	session := r.Session()
	r.Idle(session)
	offered := ask(r, slashv1connect.NewSlashServiceClient(r.Conn).Complete, &slashv1.CompleteRequest{Line: "/co", Session: session, Surface: "webapp"}).GetOffers()
	r.Type("/co")
	r.Until("the offers of the server, in its order", composeOffers+`.length === `+fmt.Sprint(len(offered))+` && `+composeOffers+`[0].innerText.startsWith(`+quoted(strings.TrimSpace(offered[0].GetShown()))+`)`)
	r.Until("the marked letters", composeOffers+`[0].querySelector('mark')?.textContent === '/co'`)
	r.Until("the usage and the help", composeOffers+`[0].querySelector('.help').textContent.length > 5 && `+composeOffers+`.some(o => o.querySelector('.u').textContent)`)
	r.Until("a list that stands over the field and covers nothing", `(() => { const s = document.querySelector('.composer .slash').getBoundingClientRect(), t = document.querySelector('.pane.active .talk').getBoundingClientRect(), b = document.querySelector('.composer .box').getBoundingClientRect(); return t.bottom <= s.top + 1 && s.bottom <= b.top + 2 })()`)
	r.Shot("commands")
	r.Press("ArrowDown")
	r.Until("the second", composeOffers+`[1].getAttribute('aria-selected') === 'true' && `+message+`.getAttribute('aria-activedescendant') === `+composeOffers+`[1].id`)
	r.Press("ArrowUp", "ArrowUp")
	r.Until("the last, around the end", composeOffers+`.at(-1).getAttribute('aria-selected') === 'true'`)
	r.Press("Escape")
	r.Until("a closed list and the text", composeOffers+`.length === 0 && `+message+`.value === '/co'`)
	r.Type("m")
	r.Press("Backspace")
	if r.Has(".composer .slash:not([hidden])") {
		t.Error("The list the person closed opened again for the same word.")
	}
	r.Clear()

	// Tab takes one and leaves the line to the person.
	r.Type("/stat")
	r.Until("the command", composeOffers+`.some(o => o.innerText.startsWith('/status'))`)
	r.Press("Tab")
	r.Until("the name", message+`.value.trim() === '/status'`)
	r.Until("the focus in the field", `document.activeElement === `+message)
	r.Clear()

	// Enter on a name that is not finished takes the command and runs it, also when it is pressed before the server answered.
	r.Type("/statu")
	r.Press("Enter")
	r.composeHolds("")
	r.Eventually("the answer of the command", func() bool { return r.composeNoted(session, "Session") })

	// A command that needs an argument stays.
	needs := composeCommand(r, "needs an argument", func(c *slashv1.Command) bool { return c.GetArgumentRequired() && len(c.GetVerbs()) == 0 })
	r.Type("/" + needs.GetName())
	r.Until("its usage", `document.querySelector('.composer .tells')?.textContent.includes(`+quoted(needs.GetUsage())+`)`)
	r.Press("Enter")
	r.composeHolds("/" + needs.GetName() + " ")
	r.Clear()

	// A message that begins with a path is no command.
	r.Type("/etc/hosts is wrong")
	r.composeEnter("sends")
	r.Press("Enter")
	r.composeHolds("")
	r.Eventually("the message on the server", func() bool { return strings.HasPrefix(r.composeLast(session).GetText(), "/etc/hosts") })
	r.Idle(session)

	// The rest of the line stands in gray.
	r.Type("/statu")
	r.Until("the command", composeOffers+`.length > 0`)
	r.Press("Escape")
	r.Until("the suggestion", `document.querySelector('.composer .layer i')?.textContent.startsWith('s')`)
	r.Shot("suggestion")
	r.Press("ArrowRight")
	r.Until("the suggestion in the text", message+`.value.trim() === '/status'`)
	r.Clear()
	r.Type("Say hel")
	r.Until("the rest of an earlier message", `document.querySelector('.composer .layer i')?.textContent === 'lo.'`)
	r.Press("Tab")
	r.composeHolds("Say hello.")
}

// composeNoted reports whether the server shows a notice with words in a conversation.
func (r *rig) composeNoted(session, words string) bool {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(r.t.Context(), 5*time.Second)
	defer cancel()
	stream, err := agentv1connect.NewAgentServiceClient(r.Conn).Watch(ctx, &agentv1.WatchRequest{SessionId: session})
	if err != nil {
		return false
	}
	defer stream.Close()
	for {
		e, err := stream.Receive()
		if err != nil || e.GetSnapshotEnd() != nil {
			return false
		}
		if strings.Contains(e.GetNoted().GetText(), words) || strings.Contains(e.GetNotice(), words) {
			return true
		}
	}
}
