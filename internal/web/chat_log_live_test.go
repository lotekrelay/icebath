package web

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	toolsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/tools/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// TestChatLogLiveEnd holds a reply at each thing its live end shows: the reasoning, the to-do list, and subagents under the call that started
// them. All of it is the server's own.
func TestChatLogLiveEnd(t *testing.T) {
	m := newModel(t)
	think, plan, survey := make(chan struct{}), make(chan struct{}), make(chan struct{})
	todo := func(id, content, status, parent string) map[string]any {
		return map[string]any{"id": id, "content": content, "status": status, "parent": parent}
	}
	tasks := []any{map[string]any{"goal": "Survey the gateway", "context": "The repository"}, map[string]any{"goal": "Count the tests", "context": "The repository"}}
	m.On("Plan it", say{Think: "The person wants a plan before anything else, so the list of steps comes first.", Until: think, Tool: "todo", Args: map[string]any{"todos": []any{
		todo("1", "Find the leak", "completed", ""), todo("2", "Fix the reader", "in_progress", ""), todo("3", "Join it before the swap", "pending", "2")}}},
		say{Until: plan, Tool: "delegate_task", Args: map[string]any{"tasks": tasks}}, say{Text: "Both came back."})
	m.On("Survey the gateway", say{Until: survey, Text: "One reader."})
	m.On("Count the tests", say{Text: "There are nine."})
	r := talk(t, m, options{Prepare: logFree})
	r.Say("Plan it")
	session := r.Session()
	r.Until("the reasoning as it comes", `document.querySelector('.ticker')?.innerText.includes('wants a plan before anything else') && document.querySelector('.thought .workline').innerText.includes('Reasoning')`)
	r.Shot("live-reasoning")
	close(think)
	r.Until("the to-do list at the live end", `document.querySelector('.l-doing')?.innerText.includes('Fix the reader') && document.querySelector('.l-doing').innerText.includes('1 of 3 done')`)
	r.Until("the reasoning folded", `!document.querySelector('.ticker') && document.querySelector('.thought .workline').innerText.includes('Reasoned')`)
	var deep []string
	r.Eval(`[...document.querySelectorAll('.l-doing .step')].map(e => e.dataset.status + getComputedStyle(e).getPropertyValue('--depth').trim())`, &deep)
	if got := strings.Join(deep, " "); got != "completed0 in_progress0 pending1" {
		t.Errorf("The steps at the live end are %s.", got)
	}
	r.Shot("live-todo")
	close(plan)
	r.Until("the subagents under their call", `[...document.querySelectorAll('.tool')].some(e => e.querySelector('.fleet')?.innerText.includes('Survey the gateway') && e.querySelector('.fleet').innerText.includes('Count the tests'))`)
	r.Shot("live-agents")
	close(survey)
	r.Within(time.Minute, "the answer", `document.body.innerText.includes('Both came back.')`)
	r.Idle(session)
	r.Until("no live end", `!document.querySelector('.l-doing') && !document.querySelector('.going-on')`)
}

// TestChatLogMixture asks a mixture of models. The live end says how far the advice is.
func TestChatLogMixture(t *testing.T) {
	m := newModel(t)
	advice := make(chan struct{})
	m.On("Ask the council", say{Until: advice, Text: "Mind the timer."})
	r := talk(t, m, options{Prepare: func(r *rig) {
		using := ask(r, r.agent().Chat, &agentv1.ChatRequest{}).GetProvider()
		logSet(r, "agent.moa.presets", "{council: {provider: "+using+", model: model-a, reference_models: ['"+using+":model-b'], enabled: true}}")
		logSet(r, "agent.moa.active_preset", "council")
	}})
	r.Say("Ask the council")
	r.Until("that the advisers are asked", `document.querySelector('.mixing')?.innerText.includes('council: asks 1 model for advice')`)
	r.Shot("live-mixture")
	close(advice)
	r.Idle(r.Session())
	r.See("Mind the timer.")
	r.Until("no step left", `!document.querySelector('.mixing')`)
}

// TestChatLogCut changes a file by more than a live event carries. The transcript has the server send the rest by itself.
func TestChatLogCut(t *testing.T) {
	m := newModel(t)
	var long strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&long, "line %d of a file that is written anew\n", i)
	}
	r := talk(t, m, options{Prepare: func(r *rig) {
		logFree(r)
		m.On("Write it", say{Tool: "write_file", Args: map[string]any{"path": filepath.Join(logFolder(r), "long.txt"), "content": long.String()}}, say{Text: "Written."})
	}})
	// What the page asks for on its socket tells that it was the transcript that asked.
	r.Say("Write it")
	session := r.Session()
	r.Within(time.Minute, "the answer", `document.body.innerText.includes('Written.')`)
	r.Idle(session)
	var cut bool
	for _, stored := range r.Stored(session) {
		cut = cut || len(stored.GetResult().GetDiff()) > 2900
	}
	if !cut {
		t.Fatal("The server has no difference of 3,000 lines.")
	}
	r.Press("Alt+J", "Enter")
	r.Until("the difference with its counts", `document.querySelector('.tool .up')?.innerText === '+3000' && document.querySelectorAll('.tool .diff .a').length > 10`)
	r.Until("no word of a beginning", `!document.querySelector('.tn').innerText.includes('This is the beginning')`)
	r.Shot("cut")
	r.Reach("Read all of it")
	r.Press("Enter")
	r.Until("the reader", `document.querySelector('.reader .diff')`)
	r.Eval(`document.querySelector('.reader-form').scrollTop = 1e9`, nil)
	r.Until("its last line", `document.querySelector('.reader .diff').innerText.includes('line 2999 of a file')`)
}

// TestChatLogLater goes on from a message far from the end until the stretch meets the newest one.
func TestChatLogLater(t *testing.T) {
	var hit int64
	r := talk(t, newModel(t), options{Prepare: func(r *rig) {
		logKeep(r)
		hit = logHit(r, `"buoy-340"`, logFirstID)
		logSet(r, "sessions.max_resume_messages", "100")
	}})
	r.Visit("chat/" + logSecondID + "?message=" + strconv.FormatInt(hit, 10))
	r.Until("the message", `document.querySelector('.l-marked')?.innerText.includes('buoy-340')`)
	turns := 0
	r.Eval(`document.querySelectorAll('.tn').length`, &turns)
	for range 4 {
		var more bool
		r.Eval(`(() => { const b = [...document.querySelectorAll('.more-of button')].find(b => b.innerText.includes('Show later messages')); b?.focus(); return !!b })()`, &more)
		if !more {
			break
		}
		if turns > 0 {
			r.Shot("later")
		}
		r.Press("Enter")
		r.Until("more of it", `document.querySelectorAll('.tn').length > `+strconv.Itoa(turns))
		r.Eval(`document.querySelectorAll('.tn').length`, &turns)
	}
	r.Until("the newest message below it, with no gap", `(() => { const all = [...document.querySelectorAll('.tn')].map(e => /Question (\d+) /.exec(e.textContent)?.[1]).filter(Boolean).map(Number); return all.at(-1) === 419 && all.every((n, i) => !i || n === all[i - 1] + 1) && !document.body.innerText.includes('Show later messages') })()`)
}

// TestChatLogEditSummarized edits a question a summary took. The page says why it cannot, and goes on from there in a branch.
func TestChatLogEditSummarized(t *testing.T) {
	m := newModel(t)
	r := talk(t, m, options{Prepare: logKeep})
	// The server refuses a request ID for an imported conversation, and the page asks again without one.
	r.Allow("400")
	r.Visit("chat/" + logSecondID)
	r.Within(time.Minute, "all of it", `document.querySelectorAll('.tn').length === 420`)
	r.Eval(`document.querySelectorAll('.tn')[10].focus()`, nil)
	r.Press("e")
	r.See("A summary took the place of this message")
	r.Shot("edit-summarized")
	r.Reach("Branch from here")
	r.Press("Enter")
	r.Until("the branch with the question in the field", `!location.pathname.endsWith(`+quoted(logSecondID)+`) && `+message+`.value === 'Question 10 about the harbour.'`)
	branch := r.Session()
	all := logAll(r, branch)
	if !strings.Contains(all, "Question 9 about") || strings.Contains(all, "Question 10 about") {
		t.Errorf("The branch does not end just before the question.")
	}
	if !strings.Contains(logAll(r, logSecondID), "Question 419 about") {
		t.Error("The conversation itself changed.")
	}
}

// TestChatLogDrag selects text with the pointer, over a question, an answer and its code, and copies it with the browser's own key.
func TestChatLogDrag(t *testing.T) {
	m := newModel(t)
	m.On("Show me", say{Text: "The **first** answer.\n\n```go\nfunc one() {}\n```\n\nThe last words."})
	r := talk(t, m, options{})
	r.Say("Show me")
	r.Idle(r.Session())
	r.Until("the end", `!document.querySelector('.going-on') && document.body.innerText.includes('The last words.')`)
	var at struct{ X1, Y1, X2, Y2 float64 }
	r.Eval(`(() => { const a = document.querySelector('.said .asked-words').getBoundingClientRect(), b = [...document.querySelectorAll('.md p')].at(-1); const range = document.createRange(); range.selectNodeContents(b); const c = range.getBoundingClientRect(); return { X1: a.left + 1, Y1: a.top + a.height / 2, X2: c.right - 1, Y2: c.top + c.height / 2 } })()`, &at)
	mouse := func(kind string, x, y float64, buttons int) {
		r.must(r.b.call(r.session, "Input.dispatchMouseEvent", map[string]any{"type": kind, "x": x, "y": y, "button": "left", "buttons": buttons, "clickCount": 1}, nil))
	}
	mouse("mousePressed", at.X1, at.Y1, 1)
	for i := 1; i <= 8; i++ {
		mouse("mouseMoved", at.X1+(at.X2-at.X1)*float64(i)/8, at.Y1+(at.Y2-at.Y1)*float64(i)/8, 1)
	}
	mouse("mouseReleased", at.X2, at.Y2, 0)
	r.Shot("drag")
	r.Eval(`document.addEventListener('copy', (e) => { window.copied = e.clipboardData.getData('text/plain'); window.kinds = [...e.clipboardData.types].join() })`, nil)
	r.must(r.b.call(r.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": "c", "code": "KeyC", "modifiers": 2, "windowsVirtualKeyCode": 67, "commands": []string{"copy"}}, nil))
	r.must(r.b.call(r.session, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": "c", "code": "KeyC", "modifiers": 2, "windowsVirtualKeyCode": 67}, nil))
	r.Until("the text copied", `!!window.copied`)
	var copied, kinds string
	r.Eval(`window.copied`, &copied)
	r.Eval(`window.kinds`, &kinds)
	if strings.Join(strings.Fields(copied), " ") != "Show me The first answer. func one() {} The last words." || kinds != "text/plain" {
		t.Errorf("Dragging over the turn copies %q as %s.", copied, kinds)
	}
}

// logTone is a second of a quiet tone as a WAV file.
func logTone() []byte {
	const rate = 8000
	data := make([]byte, 0, 2*rate)
	for i := range rate {
		data = binary.LittleEndian.AppendUint16(data, uint16(int16((i%20-10)*200)))
	}
	head := []byte("RIFF")
	head = binary.LittleEndian.AppendUint32(head, uint32(36+len(data)))
	head = append(head, "WAVEfmt "...)
	for _, n := range []uint32{16, 1 | 1<<16, rate, 2 * rate, 2 | 16<<16} {
		head = binary.LittleEndian.AppendUint32(head, n)
	}
	head = append(head, "data"...)
	return append(binary.LittleEndian.AppendUint32(head, uint32(len(data))), data...)
}

// TestChatLogPlays plays a video and a recording, muted, read from the folder the commands run in. No tool of the isolated server makes one, so the
// test tells the page of them. The files come from the server.
func TestChatLogPlays(t *testing.T) {
	r := talk(t, newModel(t), options{Prepare: func(r *rig) { logFile(r, "tone.wav", string(logTone())) }})
	r.Say("Hello")
	session := r.Session()
	r.Idle(session)
	r.See("Understood.")
	var film string
	r.Eval(`(async () => {
		const c = document.createElement('canvas'); c.width = 160; c.height = 90
		const g = c.getContext('2d'), rec = new MediaRecorder(c.captureStream(20), { mimeType: 'video/webm' }), parts = []
		rec.ondataavailable = (e) => parts.push(e.data)
		const done = new Promise(ok => { rec.onstop = ok })
		rec.start()
		for (let i = 0; i < 20; i++) { g.fillStyle = i % 2 ? '#9cc7e8' : '#e3122b'; g.fillRect(0, 0, 160, 90); await new Promise(ok => setTimeout(ok, 50)) }
		rec.stop(); await done
		const bytes = new Uint8Array(await new Blob(parts).arrayBuffer())
		return btoa(Array.from(bytes, b => String.fromCharCode(b)).join(''))
	})()`, &film)
	data, err := base64.StdEncoding.DecodeString(film)
	if err != nil || len(data) < 200 {
		t.Fatalf("The browser made no video: %d bytes, %v.", len(data), err)
	}
	logFile(r, "storm.webm", string(data))
	kind := toolsv1.ToolViewKind_TOOL_VIEW_KIND_MEDIA_VIDEO
	events := []*agentv1.WatchResponse{{Event: &agentv1.WatchResponse_Busy{Busy: true}}}
	for i, name := range []string{"storm.webm", "tone.wav"} {
		path := filepath.Join(logFolder(r), name)
		value, err := structpb.NewValue(map[string]any{"success": true, "file": path})
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, logMessage(&sessionsv1.Message{Role: sessionsv1.Role_ROLE_ASSISTANT, Id: int64(3000 + 2*i), Uid: "c" + name, ToolCalls: []*sessionsv1.ToolCall{{Id: name, Name: "x", Labels: []*sessionsv1.ToolLabel{{App: "Record", Text: "Record", Preview: name, ViewKind: kind}}}}}),
			logMessage(&sessionsv1.Message{Role: sessionsv1.Role_ROLE_TOOL, Id: int64(3001 + 2*i), Uid: "r" + name, ToolCallId: name, Result: &toolsv1.ToolResult{Kind: kind, Data: value}}))
	}
	logSend(r, session, events...)
	r.Until("both offered and none loaded", `[...document.querySelectorAll('.medium button')].filter(b => b.innerText === 'Load and play it').length === 2 && !document.querySelector('.medium video, .medium audio')`)
	for range 2 {
		r.Eval(`[...document.querySelectorAll('.medium button')].find(b => b.innerText === 'Load and play it').focus()`, nil)
		r.Press("Enter")
		r.Until("one more", `!document.querySelector('.medium .st.run')`)
	}
	r.Until("the video and the recording", `document.querySelector('.medium video')?.videoWidth === 160 && Math.abs(document.querySelector('.medium audio')?.duration - 1) < 0.01`)
	r.Eval(`Promise.all([...document.querySelectorAll('.medium video, .medium audio')].map(e => { e.muted = true; return e.play() }))`, nil)
	r.Until("both to play", `[...document.querySelectorAll('.medium video, .medium audio')].every(e => e.currentTime > 0.1)`)
	r.Shot("plays")
}
