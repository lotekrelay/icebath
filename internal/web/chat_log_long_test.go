package web

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
)

const (
	logLongID   = "20260101_000001_aaaaaa"
	logFirstID  = "20260101_000002_bbbbbb"
	logSecondID = "20260101_000003_cccccc"
)

// logTurns returns stored turns of four messages each: a question, a command, its output and the answer.
func logTurns(from, to int, at time.Time) []*sessionsv1.Message {
	var all []*sessionsv1.Message
	for i := from; i < to; i++ {
		n, call := strconv.Itoa(i), "call-"+strconv.Itoa(i)
		for k, m := range []*sessionsv1.Message{
			{Role: sessionsv1.Role_ROLE_USER, Text: "Question " + n + " about the harbour."},
			{Role: sessionsv1.Role_ROLE_ASSISTANT, ToolCalls: []*sessionsv1.ToolCall{{Id: call, Name: "terminal", Arguments: `{"command":"measure ` + n + `"}`}}},
			{Role: sessionsv1.Role_ROLE_TOOL, ToolCallId: call, ToolName: "terminal", Text: `{"output":"depth ` + n + `\nwidth ` + n + `","exit_code":0,"error":null}`},
			{Role: sessionsv1.Role_ROLE_ASSISTANT, Text: "Answer " + n + ".\n\nThe harbour is **" + n + "** feet deep, with `buoy-" + n + "` at its mouth.\n\n- It fills at noon.\n- It empties at six."},
		} {
			m.Time = timestamppb.New(at.Add(time.Duration(4*i+k) * time.Second))
			all = append(all, m)
		}
	}
	return all
}

// logKeep stores a conversation of 5,000 messages, and one that was summarized once and goes on in a second part.
func logKeep(r *rig) {
	r.t.Helper()
	at := time.Now().Add(-48 * time.Hour)
	session := func(id, title string) *sessionsv1.Session {
		return &sessionsv1.Session{Id: id, Title: title, TitleSource: "user", Source: "tui", Created: timestamppb.New(at), Updated: timestamppb.New(at)}
	}
	first, second := session(logFirstID, "The harbour"), session(logSecondID, "The harbour")
	first.EndReason, first.Ended = "compression", timestamppb.New(at.Add(2*time.Hour))
	second.ParentId, second.Relation, second.Created = logFirstID, "continuation", timestamppb.New(at.Add(2*time.Hour))
	summary := &sessionsv1.Message{Role: sessionsv1.Role_ROLE_USER, Summary: true, Text: "The harbour was measured many times.", Time: timestamppb.New(at.Add(2 * time.Hour))}
	ask(r, r.sessions().Import, &sessionsv1.ImportRequest{Transcripts: []*sessionsv1.Transcript{
		{Session: session(logLongID, "A long one"), Messages: logTurns(0, 1250, at)},
		{Session: first, Messages: logTurns(0, 400, at)},
		{Session: second, Messages: append([]*sessionsv1.Message{summary}, logTurns(400, 420, at.Add(2*time.Hour))...)},
	}})
}

// logHit is the stored message a search finds in a session.
func logHit(r *rig, words, session string) int64 {
	r.t.Helper()
	for _, h := range ask(r, r.sessions().Search, &sessionsv1.SearchRequest{Query: words, Limit: 50}).GetHits() {
		if h.GetSessionId() == session {
			return h.GetId()
		}
	}
	r.t.Fatalf("The search for %s finds nothing in %s.", words, session)
	return 0
}

// logFrames measures how long the page is held up at a time while something happens. logWorst reads the longest of them.
const (
	logFrames = `(() => { window.stalls = []; let last = performance.now(); const tick = () => { const now = performance.now(); window.stalls.push(now - last); last = now; window.ticking = requestAnimationFrame(tick) }; tick() })()`
	logStalls = `(() => { cancelAnimationFrame(window.ticking); const all = window.stalls.sort((a, b) => a - b); return [all[all.length >> 1], all[Math.floor(all.length * .95)], all.at(-1), all.length] })()`
)

// TestChatLogLong opens a conversation of 5,000 messages, goes through it, and streams a reply under it.
func TestChatLogLong(t *testing.T) {
	m := newModel(t)
	m.On("one more", say{Text: strings.Repeat("The tide comes in slowly. ", 160) + "High water.", Pause: 4 * time.Millisecond})
	r := talk(t, m, options{Prepare: logKeep})
	r.Eval(`window.held = 0; new PerformanceObserver(all => { for (const e of all.getEntries()) window.held += e.duration }).observe({ type: 'longtask' })`, nil)
	began := time.Now()
	r.Visit("chat/" + logLongID)
	// The newest messages are there at once, and the rest comes above them without moving them.
	r.Within(time.Minute, "the newest messages", logLast+`?.textContent.includes('buoy-1249')`)
	first := time.Since(began).Round(10 * time.Millisecond)
	var early int
	r.Eval(`document.querySelectorAll('.tn').length`, &early)
	t.Logf("The newest messages showed after %v, in %d turns.", first, early)
	r.Within(time.Minute, "the end of the conversation", logLast+`?.textContent.includes('buoy-1249')`)
	r.Within(time.Minute, "all of it", `document.querySelectorAll('.tn').length === 1250`)
	r.Until("its end", `(() => { const t = `+logTalk+`; return t.scrollHeight - t.clientHeight - t.scrollTop < 30 })()`)
	var held float64
	took := time.Since(began).Round(10 * time.Millisecond)
	r.Eval(`new Promise(done => setTimeout(() => done(window.held), 100))`, &held)
	t.Logf("A conversation of 5,000 messages opened in %v, of which the page worked %.0f ms.", took, held)
	r.Shot("long")
	var draw float64
	r.Eval(`(async () => { const t = `+logTalk+`, from = performance.now(); for (let i = 0; i < 20; i++) { t.scrollBy(0, -900); await new Promise(requestAnimationFrame) } return (performance.now() - from) / 20 })()`, &draw)
	t.Logf("Scrolling through it takes %.1f ms a page.", draw)
	r.Eval(`document.querySelector('.back-down').click()`, nil)
	r.Until("the end again", `!document.querySelector('.back-down')`)
	r.Eval(message+`.focus()`, nil)
	r.Say("one more")
	r.See("The tide comes in")
	r.Eval(logFrames, nil)
	r.Within(time.Minute, "the end of the reply", `!document.querySelector('.going-on') && document.body.textContent.includes('High water.')`)
	var stalls []float64
	r.Eval(logStalls, &stalls)
	t.Logf("A frame under 5,000 messages takes %.1f ms in the middle of %.0f, %.1f ms at the 95th percentile and %.1f ms at most.", stalls[0], stalls[3], stalls[1], stalls[2])
	if stalls[0] > 60 {
		t.Errorf("The reply stutters: a frame takes %.1f ms.", stalls[0])
	}
}

// TestChatLogLongReply streams a reply of 100,000 words.
func TestChatLogLongReply(t *testing.T) {
	r := talk(t, newModel(t), options{})
	r.Say("Write a book")
	session := r.Session()
	r.Idle(session)
	r.Until("the short reply", `document.querySelector('.says')?.innerText === 'Understood.' && !document.querySelector('.going-on')`)
	logSend(r, session, logMessage(&sessionsv1.Message{Role: sessionsv1.Role_ROLE_USER, Id: 9000, Uid: "book", Text: "Now the whole of it"}), &agentv1.WatchResponse{Event: &agentv1.WatchResponse_Busy{Busy: true}})
	r.Until("the reply to begin", `document.querySelector('.going-on')`)
	r.Eval(logFrames, nil)
	// The words come through the stream's own way in, 100 at a time, 1,000 times.
	began := time.Now()
	r.Eval(`Promise.all([import('/webapp/js/link/sessions.js'), import('/webapp/js/gen/plugins_agent.js'), import('/webapp/js/core/signal.js')]).then(([s, g, c]) => new Promise((done) => c.root((end) => {
		const on = s.follow('', `+quoted(session)+`); let i = 0
		const words = (n) => 'Part ' + n + ' of the book is **here** and says `+"`word`"+`' + ' word'.repeat(91) + '.' + (n % 3 ? '' : '\n\n')
		const more = () => { for (const l of [...on.listeners]) l.event(g.WatchResponse.decode({ delta: { text: words(i++) } })); if (i < 1000) setTimeout(more, 2); else { end(); done() } }
		more()
	})))`, nil)
	r.Within(time.Minute, "the last words", `document.querySelectorAll('.says')[1]?.innerText.includes('Part 999 of')`)
	var stalls []float64
	r.Eval(logStalls, &stalls)
	t.Logf("100,000 words came in %v. A frame takes %.1f ms in the middle of %.0f, %.1f ms at the 95th percentile and %.1f ms at most.", time.Since(began).Round(10*time.Millisecond), stalls[0], stalls[3], stalls[1], stalls[2])
	var words int
	r.Eval(`document.querySelectorAll('.says')[1].innerText.split(/\s+/).filter(Boolean).length`, &words)
	if words < 99_000 {
		var gaps string
		r.Eval(`(() => { const all = [...document.querySelectorAll('.says')[1].innerText.matchAll(/Part (\d+) of/g)].map(m => +m[1]); return all.length + ' parts from ' + all[0] + ', gaps after ' + all.filter((n, i) => i && all[i - 1] !== n - 1).slice(0, 9).join() })()`, &gaps)
		t.Errorf("Only %d words show: %s.", words, gaps)
	}
	if stalls[0] > 60 {
		t.Errorf("The reply stutters: a frame takes %.1f ms.", stalls[0])
	}
	logSend(r, session, &agentv1.WatchResponse{Event: &agentv1.WatchResponse_Busy{Busy: false}})
	r.Until("the end of it", `!document.querySelector('.going-on')`)
}

// TestChatLogEarlier reads what came before a summary, and shows what a search found far from the end.
func TestChatLogEarlier(t *testing.T) {
	var hit int64
	r := talk(t, newModel(t), options{Prepare: func(r *rig) {
		logKeep(r)
		hit = logHit(r, `"buoy-150"`, logFirstID)
		// A conversation of more messages than this opens with its last part alone.
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "sessions.max_resume_messages", Value: "100"})
	}})
	r.Visit("chat/" + logSecondID)
	r.See("buoy-419 at its mouth")
	// Going up to the beginning reads what came before it, and what the person looks at stays where it is.
	var at []float64
	r.Eval(`(async () => {
		const box = `+logTalk+`, held = [...document.querySelectorAll('.tn')].find(e => e.textContent.includes('Question 400 '))
		box.scrollTop = box.scrollHeight - 1500
		await new Promise(done => setTimeout(done, 100))
		box.scrollTop = 0
		const before = held.getBoundingClientRect().top
		for (let i = 0; i < 400 && ![...document.querySelectorAll('.tn')].some(e => e.textContent.includes('Question 399 ')); i++) await new Promise(done => setTimeout(done, 25))
		await new Promise(done => setTimeout(done, 200))
		return [before, [...document.querySelectorAll('.tn')].find(e => e.textContent.includes('Question 400 ')).getBoundingClientRect().top, document.querySelectorAll('.tn').length]
	})()`, &at)
	if at[2] < 40 || at[2] > 200 {
		t.Fatalf("One page of what came before makes %v turns.", at[2])
	}
	if diff := at[1] - at[0]; diff > 2 || diff < -2 {
		t.Errorf("Reading what came before moved what the person looks at from %v to %v.", at[0], at[1])
	}
	r.See("summarized for the agent")
	r.Shot("earlier")
	r.Visit("chat/" + logSecondID + "?message=" + strconv.FormatInt(hit, 10))
	r.Until("the message that was found, marked", `document.querySelector('.l-marked')?.innerText.includes('buoy-150')`)
	r.Until("it in view", `(() => { const e = document.querySelector('.l-marked').getBoundingClientRect(), b = `+logTalk+`.getBoundingClientRect(); return e.top >= b.top - 2 && e.bottom <= b.bottom + 2 })()`)
	r.See("Back to now")
	r.Shot("found")
	r.Eval(`document.querySelector('.back-down').click()`, nil)
	r.See("buoy-419 at its mouth")
	r.Until("the address without it", `!location.search.includes('message=')`)
	r.Gone("Back to now")
	// The same in a conversation that was never summarized.
	r.Visit("chat/" + logLongID + "?message=" + strconv.FormatInt(logHit(r, `"buoy-37"`, logLongID), 10))
	r.Within(time.Minute, "the message, marked", `document.querySelector('.l-marked')?.innerText.includes('buoy-37 ')`)
	r.Until("it in view", `(() => { const e = document.querySelector('.l-marked').getBoundingClientRect(), b = `+logTalk+`.getBoundingClientRect(); return e.top >= b.top - 2 && e.bottom <= b.bottom + 2 })()`)
	r.Allow("404")
	r.Visit("chat/" + logSecondID + "?message=987654")
	r.See("This message is no longer part of the conversation.")
}

// TestChatLogDeeds walks through the turns with the keyboard and does everything a turn offers.
func TestChatLogDeeds(t *testing.T) {
	m := newModel(t)
	m.On("First question", say{Text: "The **first** answer.\n\n```go\nfunc one() {}\n```"})
	m.On("Second question", say{Text: "The second answer."})
	m.On("Third question", say{Text: "The third answer."})
	r := talk(t, m, options{})
	for _, q := range []string{"First question", "Second question", "Third question"} {
		r.Say(q)
		r.Idle(r.Session())
		r.Until("the answer to "+q, logLast+`.innerText.includes(`+quoted(q)+`) && `+logLast+`.innerText.includes('answer.') && !document.querySelector('.going-on')`)
	}
	session := r.Session()
	r.Eval(`navigator.clipboard.writeText = (t) => { window.copied = t; return Promise.resolve() }`, nil)
	r.Press("Alt+J")
	r.Until("the focus on the last turn", `document.activeElement === `+logLast)
	r.Press("ArrowUp", "ArrowUp")
	r.Until("the focus on the first turn", `document.activeElement === document.querySelector('.tn') && document.activeElement.innerText.includes('First question')`)
	r.Press("c")
	r.Until("the reply copied as it was written", `window.copied === 'The **first** answer.\n\n`+"```go\\nfunc one() {}\\n```"+`'`)
	r.Shot("deeds")
	// The overview has every turn on two lines, and Enter goes to one.
	r.Press("o")
	r.Until("the overview", `document.querySelectorAll('button.turn').length === 3 && document.querySelector('button.turn .a').innerText.startsWith('The first answer.')`)
	r.Shot("overview")
	r.Press("ArrowDown", "Enter")
	r.Until("the second turn in full", `!document.querySelector('button.turn') && document.activeElement === document.querySelectorAll('.tn')[1]`)
	r.Press("ArrowUp")
	r.Reach("Copy")
	// The button of the code copies the code alone.
	r.Eval(`document.querySelector('.tn .codebox .btn').focus()`, nil)
	r.Press("Enter")
	r.Until("the code copied", `window.copied === 'func one() {}'`)
	// A selection over the text copies the text without marks and buttons.
	var chosen string
	r.Eval(`(() => { getSelection().selectAllChildren(document.querySelector('.tn')); const d = new DataTransfer(), e = new ClipboardEvent('copy', { clipboardData: d, bubbles: true, cancelable: true }); document.querySelector('.tn .says').dispatchEvent(e); getSelection().removeAllRanges(); return d.getData('text/plain') })()`, &chosen)
	if !strings.Contains(chosen, "First question") || !strings.Contains(chosen, "The first answer.") || !strings.Contains(chosen, "func one() {}") || strings.Contains(chosen, "Copy") || strings.Contains(chosen, "Branch") {
		t.Errorf("A selection copies %q.", chosen)
	}
	// React, and read it back.
	r.Eval(`document.querySelectorAll('.tn')[1].focus()`, nil)
	r.Press("r")
	r.Until("the reactions", `document.activeElement.getAttribute('aria-label') === '👍'`)
	r.Shot("react")
	r.Press("ArrowRight", "ArrowRight", "ArrowRight", "Enter")
	reaction := func() string {
		for _, stored := range r.Stored(session) {
			if strings.Contains(stored.GetText(), "The second answer.") {
				for _, x := range stored.GetReactions() {
					return x.GetEmoji()
				}
			}
		}
		return ""
	}
	r.Eventually("the reaction", func() bool { return reaction() == "🎉" })
	r.Until("the reaction on the reply", `document.querySelectorAll('.tn')[1].querySelector('.mood')?.innerText.includes('🎉')`)
	r.Eval(`document.querySelectorAll('.tn')[1].querySelector('.mood').focus()`, nil)
	r.Press("Enter")
	r.Eventually("no reaction", func() bool { return reaction() == "" })
	r.Until("the reaction to go", `!document.querySelector('.mood')`)
	// A letter that means nothing here goes to the message.
	r.Press("Alt+J", "h", "i")
	r.Until("the letters in the field", message+`.value === 'hi' && document.activeElement === `+message)
	r.Clear()
	// Edit the second question. Everything after it goes.
	m.On("Another question", say{Text: "Another answer."})
	r.Press("Alt+J", "ArrowUp", "ArrowUp", "ArrowDown", "e")
	r.Until("the question in the field", message+`.value === 'Second question' && document.activeElement === `+message)
	r.Clear()
	r.Type("Another question")
	r.Press("Enter")
	r.See("Another answer.")
	r.Idle(session)
	r.Gone("Third question")
	r.Eventually("the conversation without what came after", func() bool {
		all := logAll(r, session)
		return strings.Contains(all, "Another question") && !strings.Contains(all, "Second question") && !strings.Contains(all, "Third question")
	})
	// Try again asks the same once more.
	r.Until("the end of the reply", `!document.querySelector('.going-on')`)
	asked := len(m.Asked())
	r.Press("Alt+J", "t")
	r.Eventually("the question once more", func() bool { return len(m.Asked()) > asked })
	r.Idle(session)
	// A branch from the first turn has the first turn alone.
	r.Until("the end of the reply", `!document.querySelector('.going-on')`)
	r.Press("Alt+J", "ArrowUp", "b")
	r.Until("another conversation", `location.pathname !== '/webapp/chat/`+session+`'`)
	branch := r.Session()
	r.Eventually("the first turn alone", func() bool {
		all := logAll(r, branch)
		return strings.Contains(all, "First question") && !strings.Contains(all, "Another question")
	})
	if !strings.Contains(logAll(r, session), "Another question") {
		t.Error("Branching changed the conversation.")
	}
}

// TestChatLogTail lets a request arrive at the end, for a person who is there and for one who is not.
func TestChatLogTail(t *testing.T) {
	m := newModel(t)
	hold := make(chan struct{})
	m.On("Say a lot", say{Text: strings.Repeat("A line of it.\n\n", 60)})
	m.On("Now the command", say{Until: hold, Tool: "terminal", Args: map[string]any{"command": "rm -rf /var/tmp/nothing-of-anyone"}}, say{Text: "Gone."})
	r := talk(t, m, options{})
	r.Say("Say a lot")
	r.Idle(r.Session())
	r.Until("the reply", `document.querySelectorAll('.says p').length === 60 && !document.querySelector('.going-on')`)
	r.Say("Now the command")
	close(hold)
	r.Until("the request on screen", `(() => { const t = `+logTalk+`.querySelector('.l-tail'), b = `+logTalk+`.getBoundingClientRect(), e = t.getBoundingClientRect(); return e.height > 60 && e.bottom <= b.bottom + 1 && t.innerText.includes('rm -rf') })()`)
	r.Until("that it waits", `document.querySelector('.going-on').innerText.includes('Waits for you')`)
	r.Shot("tail")
	r.Press("Alt+J", "Home")
	r.See("A request waits below")
	r.Shot("tail-below")
	r.Press("End")
	r.Gone("A request waits below")
	r.Eval(message+`.focus()`, nil)
	// A card takes no answer in the moment after it came.
	time.Sleep(700 * time.Millisecond)
	r.Press("Ctrl+Alt+0")
	r.See("Gone.")
}

// TestChatLogResize reads back the size the page tells the server. Only the window that holds the conversation tells one.
func TestChatLogResize(t *testing.T) {
	r := talk(t, newModel(t), options{Launch: url.Values{"to": {"chat"}}})
	r.Say("Hello")
	session := r.Session()
	r.Idle(session)
	size := func() (columns, rows int32) {
		stream, err := r.agent().Watch(t.Context(), &agentv1.WatchRequest{SessionId: session})
		if err != nil {
			t.Fatal(err)
		}
		defer stream.Close()
		for {
			e, err := stream.Receive()
			if err != nil {
				t.Fatal(err)
			}
			if s := e.GetState(); s != nil {
				columns, rows = s.GetColumns(), s.GetRows()
			}
			if e.GetSnapshotEnd() != nil {
				return columns, rows
			}
		}
	}
	var wide, narrow int32
	r.Eventually("the size", func() bool { wide, _ = size(); return wide > 60 })
	r.Size(600, 900)
	r.Eventually("the size of the smaller window", func() bool { narrow, _ = size(); return narrow > 40 && narrow < wide })
	t.Logf("%d columns, then %d.", wide, narrow)
}
