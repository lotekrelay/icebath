// Package thread is what the parts of the conversation share: which conversation shows, what the server tells about it, the draft, the
// messages on their way, and how one part asks another for something.
//
// [Page] provides a [Chat] to everything inside it, and a part reads it with state.Use(c, thread.Current). Each part of the conversation
// is a package of its own that knows this one and not its siblings, apart from the few functions a sibling exports for it:
//
//	log      the transcript, its live edge and the reader of long output
//	compose  the message field, completion, attachments, the queue and the lines run with "!"
//	knobs    the row of what holds for this conversation, with a control for each
//	asks     what waits for the person, and the remedies of a failure
//	chats    the conversations and what is done with one
//	fleet    the subagents and the goal
//	ground   context, usage, history, checkpoints, folder, worktrees and processes
//	speak    voice
package thread

import (
	"cmp"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/pasted"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/setup"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// Current provides the conversation to its parts.
var Current = state.NewContext(Chat{})

// Chat is the conversation on screen.
type Chat struct {
	Profile string // The profile of the conversation, by name.
	ID      string // The session it goes on in, empty until the first message starts one.

	Talk      link.Data[link.Talk]                   // The followed session. It stays Loading while ID is empty.
	Knobs     link.Data[*agentv1.ChatResponse]       // What holds for the next message: model, effort, speed, account, and whether it can be answered.
	Start     state.Binding[Start]                   // Where a new conversation starts. It counts while ID is empty.
	Draft     state.Binding[Draft]                   // What is in the message field. Each conversation keeps its own.
	Field     *state.RefObject[component.TextHandle] // The message field, for the caret and the focus.
	Log       *state.RefObject[Transcript]           // The transcript, for scrolling it from the message field.
	Out       []Sending                              // The messages on their way, the oldest first.
	First     setup.First                            // First-run setup: its steps, and the message that waits for a model.
	Beginning bool                                   // [Chat.Begin] is starting the conversation. It ends with ID still empty when the start failed.
	Wide      bool                                   // The window has room for a panel beside the transcript.
	Rows      int                                    // The height of the page, for what stands at the live edge and leaves the transcript its share.
	Low       bool                                   // The window has few rows, so what stands above the message field keeps to one line.
	Panel     Panel                                  // The panel that is open.
	About     string                                 // What the panel was opened for, its argument.

	Visit shell.Visit // What the page was opened for last. Its Seq counts.
	At    Spot        // The message the person asked to see, for the log to show.
	Want  Want        // The control of the status row a command asked for, for knobs to open.

	barred string // Why no message goes to the conversation, in a sentence, when no connected window holds it.

	open  func(profile, id string, message int64)
	keep  func(profile, id string, d Draft)
	show  func(Panel, string)
	hide  func()
	send  func(Sending)
	begin func(func(id string))
	drop  func(key string)
	view  func(target, argument string) bool
	hold  func(Sending) bool
	back  func() Draft
}

// Transcript is what the transcript lets the other parts do with it. The log sets it with state.UseImperativeHandle.
type Transcript struct {
	Scroll func(pages int) // Scrolls by pages, up when negative.
	End    func()          // Goes back to the newest line and follows it again.
	Enter  func()          // Gives the focus to the newest turn, from where the arrows walk through the others.
}

// Spot is a message of the conversation the person asked to see.
type Spot struct {
	Message int64 // The ID of the stored message, 0 for the newest line.
	Seq     int   // Counts the times the person asked, so the same message can be asked for again.
}

// Want is a control a command asked for.
type Want struct {
	Control string // The server's name for it: "model", "reasoning" or "personality".
	Seq     int    // Counts the times it was asked for.
}

// Start says where and how a new conversation starts.
type Start struct {
	Directory string // The folder it works in, empty for the profile's.
	Title     string // Its title, empty to have the server name it.
	Worktree  string // "yes" for a git worktree of its own, "no" for none, and empty for what the profile's setting says.
	Name      string // The name of the worktree and its branch, empty for a generated one.
}

// Draft is what the message field holds, kept on this computer until it is sent.
type Draft struct {
	Text   string `json:"text,omitempty"`   // The text as it shows, with a label for each folded paste.
	Folds  []Fold `json:"folds,omitempty"`  // The pastes behind the labels.
	Edits  int64  `json:"edits,omitempty"`  // The stored user message the draft replaces, 0 for a new message.
	Queued string `json:"queued,omitempty"` // The queued message the draft replaces, empty for none.
	Why    string `json:"why,omitempty"`    // Why the message came back, in the server's words.
}

// Fold is a long paste that shows as a label in the text.
type Fold = pasted.Folded

// unfolded returns the pastes of a message that was sent with labels.
func unfolded(shown, sent string) []Fold {
	folds, _ := pasted.Unfolded(shown, sent)
	return folds
}

// Empty reports whether the draft holds nothing to send.
func (d Draft) Empty() bool { return d.Text == "" }

// Full returns the text the server gets, with every paste in place of its label.
func (d Draft) Full() string { return pasted.Expand(d.Text, d.Folds) }

// Way says how a message reaches the agent.
type Way string

const (
	Plain      Way = ""           // As the conversation's busy handling says.
	Redirect   Way = "redirect"   // The running model call starts over with the correction.
	Steer      Way = "steer"      // The agent reads it at its next step.
	Side       Way = "side"       // A side question, answered beside the conversation.
	Background Way = "background" // A task in a session of its own.
	Rewrite    Way = "rewrite"    // It takes the place of an earlier message, and everything after that goes.
	Requeue    Way = "requeue"    // It takes the place of a message that waits in the queue.
)

// Sending is a message on its way to the server. Two are the same when == says so.
type Sending struct {
	Key     string // Names the message, and makes a repeat harmless.
	Profile string
	ID      string // The session, empty to start one.
	Text    string // What the server gets.
	Shown   string // What the person sees, when it differs from Text.
	Way     Way
	Edits   int64  // The stored message it replaces, for Rewrite.
	Queued  string // The queued message it replaces, for Requeue.
	Staged  string // The IDs of the staged attachments that go along, separated by a space. "none" leaves them staged.
	Start   Start  // Where the session starts, when ID is empty.
	Quiet   bool   // It is a command line another part sends, which is not part of the draft and never comes back to it.
}

// Words returns what the person reads of the message.
func (s Sending) Words() string { return cmp.Or(s.Shown, s.Text) }

// Panel names what shows beside the transcript, or in its place in a narrow window.
type Panel string

// The panels of the conversation, with the package that draws each.
const (
	NoPanel   Panel = ""
	Chats     Panel = "chats"     // chats: every conversation, with search. The argument is the search.
	Recap     Panel = "recap"     // chats: what happened in this conversation.
	Queue     Panel = "queue"     // compose: the messages that wait.
	Lines     Panel = "lines"     // compose: the shell lines run in this conversation.
	Agents    Panel = "agents"    // fleet: the subagents, running and saved. The argument is a subagent's ID.
	Goal      Panel = "goal"      // fleet: the goal with its criteria, its checks and the automations.
	Context   Panel = "context"   // ground: what fills the context window, and the size of the prompt.
	Usage     Panel = "usage"     // ground: tokens and cost.
	History   Panel = "history"   // ground: the person's messages, going back to one, and the files a checkpoint restores.
	Processes Panel = "processes" // ground: the background processes of this conversation.
	Folder    Panel = "folder"    // ground: the working folder, its files and its worktrees.
	Settings  Panel = "settings"  // knobs: everything that holds for this conversation, and the profile's shortcuts.
	Defaults  Panel = "defaults"  // chat: the settings behind every conversation. The argument is the setting that is open.
	Voice     Panel = "voice"     // speak: voice.
	Reader    Panel = "reader"    // log: one long result, read from start to end. The argument says which.
)

// Titles are the titles of the panels.
var titles = map[Panel]string{Chats: "Conversations", Recap: "Recap", Queue: "Queue", Lines: "Shell lines", Agents: "Subagents", Goal: "Goal",
	Context: "Context", Usage: "Usage", History: "History", Processes: "Processes", Folder: "Folder", Settings: "This conversation", Defaults: "Chat settings",
	Voice: "Voice", Reader: "Reader"}

// Title returns what the header calls the panel.
func (p Panel) Title() string { return titles[p] }

// Now returns the followed session, and false until its opening snapshot arrived.
func (h Chat) Now() (link.Talk, bool) {
	talk, has := h.Talk.Value()
	return talk, has && talk.Transcript != nil
}

// State returns what the server says about the session, which is empty until it said anything.
func (h Chat) State() *agentv1.State {
	if talk, has := h.Now(); has {
		return talk.State()
	}
	return nil
}

// Busy reports whether a reply runs.
func (h Chat) Busy() bool {
	talk, has := h.Now()
	return has && talk.Busy()
}

// Mine reports whether this window may write to the conversation. Another window may hold it.
func (h Chat) Mine() bool {
	s := h.State()
	return s == nil || s.GetMine()
}

// Open shows another conversation, or an empty one when id is empty, with the focus on the message field.
func (h Chat) Open(profile, id string) { h.open(profile, id, 0) }

// OpenAt shows a conversation at one of its stored messages, such as one a search found.
func (h Chat) OpenAt(profile, id string, message int64) { h.open(profile, id, message) }

// Keep puts d into the message field of a conversation that need not be on screen, such as a clone that arrived after the person went elsewhere.
func (h Chat) Keep(profile, id string, d Draft) { h.keep(profile, id, d) }

// OpenWith shows a conversation with d in its message field, such as a branch with the text of the message it was made before.
func (h Chat) OpenWith(profile, id string, d Draft) {
	h.keep(profile, id, d)
	h.Open(profile, id)
}

// Show opens a panel. What the argument means is up to the panel. Esc closes it.
func (h Chat) Show(p Panel, argument string) { h.show(p, argument) }

// Hide closes the open panel.
func (h Chat) Hide() { h.hide() }

// Send puts a message on its way. While first-run setup is due and no model can answer, the message waits for one in [Chat.First], and a
// command goes out all the same. The message leaves the queue of [Chat.Out] once the server took it, and comes back into an empty draft
// with the reason when the server refuses it.
func (h Chat) Send(s Sending) {
	s.Key = cmp.Or(s.Key, key())
	s.Profile, s.ID, s.Start = h.Profile, h.ID, h.Start.Get()
	if !h.hold(s) {
		h.send(s)
	}
}

// TakeBack returns the message that waits for a model, with its pastes, and no longer sends it. The draft is empty when none waits.
func (h Chat) TakeBack() Draft { return h.back() }

// Say sends a command line or a message of another part, such as "/retry", and leaves the draft alone.
func (h Chat) Say(line string) { h.Send(Sending{Text: line, Quiet: true}) }

// Begin runs then with the session's ID, and starts the session first when the conversation has none, for work that needs one before the
// first message, such as an attachment.
func (h Chat) Begin(then func(id string)) { h.begin(then) }

// Drop takes a message that has not reached the server off its way.
func (h Chat) Drop(key string) { h.drop(key) }

// Write puts text into the message field in place of the draft and gives it the focus.
func (h Chat) Write(d Draft) {
	h.Draft.Set(d)
	h.Field.Current.Focus()
}

// Insert puts text into the message field at the caret and gives it the focus.
func (h Chat) Insert(text string) {
	h.Field.Current.Insert(text)
	h.Field.Current.Focus()
}

// Scroll scrolls the transcript by pages, up when negative.
func (h Chat) Scroll(pages int) {
	if do := h.Log.Current.Scroll; do != nil {
		do(pages)
	}
}

// End goes back to the newest line of the transcript.
func (h Chat) End() {
	if do := h.Log.Current.End; do != nil {
		do()
	}
}

// Enter gives the focus to the transcript.
func (h Chat) Enter() {
	if do := h.Log.Current.Enter; do != nil {
		do()
	}
}

// Handling returns what the conversation does with a message sent while a reply runs: "queue", "steer" or "interrupt".
func (h Chat) Handling() string {
	knobs, _ := h.Knobs.Value()
	return cmp.Or(h.State().GetBusyInputMode(), knobs.GetBusy(), "queue")
}
