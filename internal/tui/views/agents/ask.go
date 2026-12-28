package agents

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Kinds of questions and tasks asked outside the conversation.
const (
	askedSide       = "btw"
	askedBackground = "background"
	askedOnce       = "once"
	askedRun        = "run"
)

// asked is something the user asked outside the conversation, with its answer once it has arrived.
type asked struct {
	id       string
	kind     string
	question string
	answer   string
	waiting  bool
	failed   bool
	session  string // The session that did the work, if it can be opened
	profile  string // That session's profile
	at       time.Time
}

// answers maps each window's Env to everything asked from that window, so that an answer is not lost when the view closes before
// it arrives.
var answers sync.Map

// answersOf returns everything asked from the window, newest first.
func answersOf(env *kit.Env) *state.Store[[]asked] {
	store, _ := answers.LoadOrStore(env, state.NewStore([]asked(nil)))
	return store.(*state.Store[[]asked])
}

// note adds an entry, or updates it if it is already in the list.
func note(env *kit.Env, a asked) {
	answersOf(env).Update(func(all []asked) []asked {
		all = slices.Clone(all)
		if i := slices.IndexFunc(all, func(o asked) bool { return o.id == a.id }); i >= 0 {
			all[i] = a
			return all
		}
		return append([]asked{a}, all...)
	})
}

// kindOf returns a kind's label.
func kindOf(kind string) string {
	switch kind {
	case askedSide:
		return kit.T("Side question")
	case askedBackground:
		return kit.T("Background task")
	case askedOnce:
		return kit.T("Single question")
	}
	return kit.T("Run")
}

// ask offers ways to ask a model or the agent for something without sending a message in the chat, and lists the results.
var ask = component.New(func(c *state.Ctx, props partProps) element.Node {
	env, s := kit.Use(c), props.session
	all := state.Use(c, answersOf(env))
	key := func(a asked) string { return a.id }
	selected := useRow(c, props.at.row(tabAsk), keysOf(all, key))
	none := s.ID == ""
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Side question"), Key: "b", Disabled: none, Do: func() { askSide(env, s) }},
		{Label: kit.T("Background task"), Key: "g", Disabled: none, Do: func() { askBackground(env, s) }},
		{Label: kit.T("Correct the reply"), Key: "c", Disabled: none || !props.beat.busy, Do: func() { askRedirect(env, s) }},
		{Label: kit.T("Message from someone else"), Key: "i", Disabled: none, Do: func() { askInject(env, s) }},
		{Label: kit.T("Ask a model one question"), Key: "q", Do: func() { askOnce(env, s) }},
		{Label: kit.T("Run a message to completion"), Key: "u", Do: func() { askTarget(env, s, nil) }},
		{Label: kit.T("Run with an image"), Key: "v", Do: func() { askImage(env, s) }},
	}}, focused(kit.Table(kit.TableProps[asked]{
		Label: kit.T("Questions and answers"), Items: all, Key: key, Selected: selected, NoSort: true,
		Empty:  kit.T("Questions and tasks here stay out of the chat's conversation. The answers appear in this list."),
		OnOpen: func(a asked) { env.Push(kindOf(a.kind), answerPage(a.id)) },
		Actions: func(a asked) []kit.Action {
			return []kit.Action{
				{Label: kit.T("Read"), Key: "w", Do: func() { env.Push(kindOf(a.kind), answerPage(a.id)) }},
				{Label: kit.T("Open the session"), Key: "o", Hidden: a.session == "", Do: func() { env.OpenSession(a.session, a.profile) }},
				{Label: kit.T("Remove from the list"), Key: "d", Disabled: a.waiting, Do: func() {
					answersOf(env).Update(func(all []asked) []asked {
						return slices.DeleteFunc(slices.Clone(all), func(o asked) bool { return o.id == a.id })
					})
				}},
			}
		},
		Columns: []kit.Column[asked]{
			{Title: kit.T("Kind"), Width: 16, Text: func(a asked) string { return kindOf(a.kind) }},
			{Title: kit.T("Asked"), Width: style.Fr(1), Text: func(a asked) string { return a.question }},
			{Title: kit.T("Answer"), Width: style.Fr(1), Quiet: true, Text: func(a asked) string {
				if a.waiting {
					return kit.T("Waiting")
				}
				return a.answer
			}, Tone: func(a asked) style.Tone {
				if a.failed {
					return style.Danger
				}
				return style.ToneAuto
			}},
			{Title: kit.T("Asked at"), Width: 9, Quiet: true, Text: func(a asked) string { return kit.Short(a.at) }},
		},
	})))
})

// answerPage shows a question and its answer.
var answerPage = component.New(func(c *state.Ctx, id string) element.Node {
	env := kit.Use(c)
	all := state.Use(c, answersOf(env))
	i := slices.IndexFunc(all, func(a asked) bool { return a.id == id })
	if i < 0 {
		return kit.Empty(kit.T("This answer is no longer in the list."))
	}
	a := all[i]
	var answer element.Node
	switch {
	case a.waiting:
		answer = kit.Loading(kit.T("Waiting for the answer"))
	case a.failed:
		answer = kit.Banner(style.Danger, a.answer)
	case a.answer == "":
		answer = kit.Quiet(kit.T("The answer is empty."))
	default:
		answer = component.Selectable(component.SelectableProps{}, markdown(a.answer))
	}
	return kit.Body(kit.BodyProps{Scroll: true, Actions: []kit.Action{
		{Label: kit.T("Copy the answer"), Key: "y", Disabled: a.answer == "", Do: func() { env.Copy(a.answer) }},
		{Label: kit.T("Open the session"), Key: "o", Hidden: a.session == "", Do: func() { env.OpenSession(a.session, a.profile) }},
	}}, kit.Section(kit.T("Asked"), component.Text(a.question)), kit.Section(kit.T("Answer"), answer))
})

// sideStart limits how long to wait for the session's events to start before the question is sent anyway.
const sideStart = 20 * time.Second

// aside asks something in a session that answers later with an event, and records the answer when it arrives. It follows the
// session before start sends the question, so that a quick answer is not missed.
func aside(ctx context.Context, env *kit.Env, s kit.Session, a asked, start func(ctx context.Context) (task string, err error)) error {
	life, stop := context.WithCancel(env.Life())
	var mu sync.Mutex
	came := map[string]*agentv1.SideResult{}
	ready, heard := make(chan struct{}, 1), make(chan struct{}, 1)
	wake := func(c chan struct{}) {
		select {
		case c <- struct{}{}:
		default:
		}
	}
	follower := env.Client.FollowSession(life, s.ID, icebath.SessionOptions{Profile: s.Profile, Events: func(e icebath.SessionEvent) {
		if e.Event.GetSnapshotEnd() != nil {
			wake(ready)
		}
		if side := e.Event.GetSide(); side != nil {
			mu.Lock()
			came[side.GetTaskId()] = side
			mu.Unlock()
			wake(heard)
		}
	}})
	select {
	case <-ready:
	case <-follower.Done():
		stop()
		return follower.Err()
	case <-ctx.Done():
		stop()
		return ctx.Err()
	case <-time.After(sideStart):
	}
	task, err := start(ctx)
	if err != nil {
		stop()
		return err
	}
	a.id, a.waiting, a.at = task, true, time.Now()
	note(env, a)
	go func() {
		defer stop()
		for {
			mu.Lock()
			side := came[task]
			mu.Unlock()
			if side != nil {
				a.waiting, a.answer, a.failed = false, side.GetText(), side.GetFailed()
				if a.session = side.GetSessionId(); a.session != "" {
					a.profile = s.Profile
				}
				note(env, a)
				tone := style.Success
				if a.failed {
					tone = style.Danger
				}
				env.Notify(tone, kindOf(a.kind), brief(a.answer))
				return
			}
			select {
			case <-heard:
			case <-life.Done():
				return
			case <-follower.Done():
				if life.Err() == nil {
					a.waiting, a.failed, a.answer = false, true, kit.Or(kit.Said(follower.Err()), kit.T("The session is gone, and the answer is lost."))
					note(env, a)
				}
				return
			}
		}
	}()
	return nil
}

// askSide asks a question about the session without adding it to the conversation.
func askSide(env *kit.Env, s kit.Session) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Side question"), Label: kit.T("Question"), Lines: true, Yes: kit.T("Ask"),
		Hint: kit.T("A model that has read the session answers. The conversation does not change, and a running reply continues."),
		Submit: func(ctx context.Context, text string) error {
			return aside(ctx, env, s, asked{kind: askedSide, question: text}, func(ctx context.Context) (string, error) {
				r, err := service(env).Btw(ctx, &agentv1.BtwRequest{SessionId: s.ID, Profile: s.Profile, Text: text, RequestId: newRequest()})
				return r.GetTaskId(), err
			})
		},
	})
}

// askBackground gives the agent a task to work on in a separate session.
func askBackground(env *kit.Env, s kit.Session) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Background task"), Label: kit.T("Task"), Lines: true, Yes: kit.T("Start"),
		Hint: kit.T("The agent works on it in a separate session with this session's model, folder and settings."),
		Submit: func(ctx context.Context, text string) error {
			return aside(ctx, env, s, asked{kind: askedBackground, question: text}, func(ctx context.Context) (string, error) {
				r, err := service(env).Background(ctx, &agentv1.BackgroundRequest{SessionId: s.ID, Profile: s.Profile, Text: text, RequestId: newRequest()})
				return r.GetTaskId(), err
			})
		},
	})
}

// askRedirect corrects the running reply.
func askRedirect(env *kit.Env, s kit.Session) {
	env.Prompt(kit.Prompt{
		Title: kit.T("Correct the reply"), Label: kit.T("Correction"), Lines: true, Yes: kit.T("Correct"),
		Hint: kit.T("The model restarts its current step with this in mind."),
		Submit: func(ctx context.Context, text string) error {
			r, err := service(env).Redirect(ctx, &agentv1.RedirectRequest{SessionId: s.ID, Profile: s.Profile, Text: text, RequestId: newRequest()})
			if err != nil {
				return err
			}
			switch r.GetStatus() {
			case "redirected":
				env.Notify(style.Success, kit.T("Reply corrected"), kit.T("The model restarts its step with the correction."))
			case "steered":
				env.Notify(style.Success, kit.T("Correction accepted"), kit.T("The reply reads it at its next step."))
			case "queued":
				env.Notify(style.Primary, kit.T("Correction queued"), kit.T("The running reply cannot use it, so it is sent with the next reply."))
			default:
				return errors.New(kit.T("The reply has already ended. Send the correction as a message in the chat."))
			}
			return nil
		},
	})
}

// askInject sends a message into the session on someone else's behalf.
func askInject(env *kit.Env, s kit.Session) {
	env.Ask(kit.T("Message from someone else"), kit.FormProps{
		Message: &agentv1.InjectRequest{SessionId: s.ID, Profile: s.Profile}, Only: []string{"from", "text", "display"}, Lines: []string{"display"},
		Labels: map[string]string{"from": kit.T("Sender"), "text": kit.T("Message"), "display": kit.T("Text shown in the chat")},
		Hints: map[string]string{
			"from":    kit.T("The name of a person or a program. The agent reads the message under this name and knows that it is not from you."),
			"text":    kit.T("The message waits for the current reply to end. If no reply is running, it starts a new reply."),
			"display": kit.T("If you leave it empty, the chat shows the message itself."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			r, err := service(env).Inject(ctx, m.(*agentv1.InjectRequest))
			if err != nil {
				return err
			}
			switch r.GetOutcome() {
			case "started":
				env.Notify(style.Success, kit.T("Message sent"), kit.T("The agent replies to it."))
			case "queued":
				env.Notify(style.Success, kit.T("Message queued"), kit.T("The agent reads it after the current reply."))
			default:
				return errors.New(kit.T("The server does not have this session open, so nothing was sent. Send a message in the chat first."))
			}
			return nil
		},
	})
}

// askOnce asks a model a question outside any conversation.
func askOnce(env *kit.Env, s kit.Session) {
	request := &agentv1.OneShotRequest{Profile: s.Profile}
	var models []kit.Choice
	if s.ID != "" {
		models = []kit.Choice{{Value: s.ID, Label: kit.T("This session's model")}}
	}
	hide := []string{"profile"}
	if models == nil {
		hide = append(hide, "session_id")
	}
	env.Ask(kit.T("Ask a model one question"), kit.FormProps{
		Message: request, Hide: hide, Lines: []string{"input"}, Yes: kit.T("Ask"),
		Labels: map[string]string{
			"session_id": kit.T("Model"), "template": kit.T("Template"), "instructions": kit.T("Instructions"), "input": kit.T("Input"),
			"variables": kit.T("Values for the template"), "task": kit.T("Helper task"), "temperature": kit.T("Temperature"),
			"max_tokens": kit.T("Maximum tokens"),
		},
		Hints: map[string]string{
			"session_id":   kit.T("If you do not choose a model, the helper task below decides which model answers."),
			"template":     kit.T("A template writes the instructions and the input from the values below and replaces anything you wrote."),
			"instructions": kit.T("Tell the model what to do with the input."),
			"input":        kit.T("The text for the model to read. It does not see anything else."),
			"variables":    kit.T("The commit message template uses diff, recent_commits and avoid."),
			"task":         kit.T("Each helper task has its model in the settings. If you leave it empty, the model for writing titles is used."),
			"temperature":  kit.T("How freely the model answers, starting at 0. The default is 0.3."),
			"max_tokens":   kit.T("The maximum answer length. The default is 1,024 tokens."),
		},
		Choices: map[string][]kit.Choice{
			"session_id": models, "template": {{Value: "commit_message", Label: kit.T("Commit message"), About: kit.T("Describes a diff")}},
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*agentv1.OneShotRequest)
			at := time.Now()
			r, err := service(env).OneShot(ctx, request)
			if err != nil {
				return err
			}
			id := request.GetRequestId()
			note(env, asked{
				id: id, kind: askedOnce, at: at, answer: r.GetText(),
				question: kit.Or(request.GetInput(), request.GetInstructions(), kit.Humanize(request.GetTemplate())),
			})
			env.Push(kindOf(askedOnce), answerPage(id))
			return nil
		},
	})
}

// Choices for the session that receives a run's message.
const (
	runNew    = "new"
	runHere   = "here"
	runLatest = "latest"
	runNamed  = "named"
	runTitled = "titled"
)

// askImage asks for an image on this computer to send with a run.
func askImage(env *kit.Env, s kit.Session) {
	env.PickFile(kit.FilePick{
		Title: kit.T("Image for the message"), Extensions: []string{".png", ".jpg", ".jpeg", ".gif", ".webp"},
		Pick: func(_ context.Context, path string) error {
			data, err := os.ReadFile(path)
			if err != nil {
				return errors.New(kit.T("The file %s could not be read.", path))
			}
			askTarget(env, s, &sessionsv1.Media{MimeType: http.DetectContentType(data), Data: data})
			return nil
		},
	})
}

// askTarget asks which session should receive a run's message, then asks for the message.
func askTarget(env *kit.Env, s kit.Session, image *sessionsv1.Media) {
	options := []kit.Choice{{Value: runNew, Label: kit.T("A new session"), About: kit.T("Created for this message")}}
	if s.ID != "" {
		options = append(options, kit.Choice{Value: runHere, Label: kit.T("This session"), About: s.Title})
	}
	options = append(options,
		kit.Choice{Value: runLatest, Label: kit.T("The newest session"), About: kit.T("In a folder you choose")},
		kit.Choice{Value: runNamed, Label: kit.T("Another session"), About: kit.T("By its ID or title")},
		kit.Choice{Value: runTitled, Label: kit.T("A session by title"), About: kit.T("Created if it does not exist")},
	)
	env.Choose(kit.Choosing{Title: kit.T("Where to send the message"), Options: options, Pick: func(_ context.Context, target string) error {
		askRun(env, s, target, image)
		return nil
	}})
}

// askRun asks for a run's message and settings.
func askRun(env *kit.Env, s kit.Session, target string, image *sessionsv1.Media) {
	request := &agentv1.RunRequest{}
	only := []string{"text"}
	choice := []string{"provider", "model", "effort", "surface", "overrides", "yolo", "quiet"}
	switch target {
	case runHere:
		request.SessionId, request.Profile = s.ID, s.Profile
	case runLatest:
		request.ContinueLatest, request.Directory = true, serverFolder(env, s)
		only = append(only, "directory")
	case runNamed:
		only = append([]string{"ref"}, only...)
	case runTitled:
		request.CreateIfMissing, request.Directory = true, serverFolder(env, s)
		only = append([]string{"continue_title", "create_if_missing"}, append(only, "directory", "worktree")...)
	default:
		request.Directory = serverFolder(env, s)
		only = append(only, "directory", "worktree", "unattended")
	}
	title := kit.T("Run a message to completion")
	if image != nil {
		request.Media = []*sessionsv1.Media{image}
		title = kit.T("Run a message with an image")
	}
	env.Ask(title, kit.FormProps{
		Message: request, Only: append(only, choice...), Yes: kit.T("Run"),
		Labels: map[string]string{
			"text": kit.T("Message"), "directory": kit.T("Folder"), "ref": kit.T("Session"), "continue_title": kit.T("Title"),
			"create_if_missing": kit.T("Create it if it does not exist"), "provider": kit.T("Provider"), "model": kit.T("Model"),
			"effort": kit.T("Reasoning effort"), "surface": kit.T("Client type"), "overrides": kit.T("Session settings"),
			"yolo": kit.T("Never ask for approval in this session"), "unattended": kit.T("Approve everything in this reply"),
			"worktree": kit.T("Work in a new Git worktree"), "quiet": kit.T("Show only the result"),
		},
		Hints: map[string]string{
			"text":              kit.T("Tell the agent what to do. The run ends with its reply."),
			"continue_title":    kit.T("Enter the title of the session to continue."),
			"create_if_missing": kit.T("Otherwise the run fails if no session has this title."),
			"worktree":          kit.T("The session gets its own checkout from the folder's repository. If you do not choose, the settings decide."),
			"overrides":         kit.T("These override the profile's settings for this session only."),
			"directory":         kit.T("A folder on the server's computer. If you leave it empty, the run uses the profile's working folder."),
			"ref":               kit.T("The session's ID, the start of its ID, or its title."),
			"provider":          kit.T("If you leave it empty, the session's provider stays the same."), "model": kit.T("If you leave it empty, the session's model stays the same."),
			"effort":     kit.T("For example, low, medium or high. If you leave it empty, the session's effort stays the same."),
			"yolo":       kit.T("Potentially harmful commands run without asking you."),
			"unattended": kit.T("Potentially harmful commands run without asking you, until the reply has ended."),
			"quiet":      kit.T("The log leaves out the agent's intermediate steps."),
			"surface":    kit.T("The client that shows the agent's output, such as cli or webapp. The default is the command line."),
		},
		OnSubmit: func(ctx context.Context, m proto.Message) error {
			request := m.(*agentv1.RunRequest)
			if strings.TrimSpace(request.GetText()) == "" && len(request.GetMedia()) == 0 {
				return errors.New(kit.T("Write a message first."))
			}
			if about, err := env.Client.Environment(ctx, request.GetProfile()); err == nil {
				about.Run(request)
			}
			startRun(env, request)
			return nil
		},
	})
}

// serverFolder returns the folder to suggest in a form: the session's folder, or this program's folder when the server runs on the
// same computer.
func serverFolder(env *kit.Env, s kit.Session) string {
	if s.Folder != "" {
		return s.Folder
	}
	if icebath.SameComputer(env.Client.Reach().Server) {
		return env.Folder
	}
	return ""
}

// startRun runs a message to completion and shows the progress in a task's log.
func startRun(env *kit.Env, request *agentv1.RunRequest) {
	a := asked{id: request.GetRequestId(), kind: askedRun, question: kit.Or(request.GetText(), kit.T("An image")), waiting: true, at: time.Now()}
	note(env, a)
	env.Task(kit.Task{
		Title: kit.T("Run a message"),
		Run: func(ctx context.Context, log *kit.Log) error {
			log.Progress(kit.T("Finding the session"), 0, 0)
			r, err := env.Client.Run(ctx, request, func(e *agentv1.RunEvent) {
				if started := e.GetStarted(); started != nil {
					a.session, a.profile = started.GetSessionId(), started.GetProfile()
					note(env, a)
				}
				runSaid(log, e)
			}, icebath.FollowOptions{})
			a.waiting = false
			if err != nil {
				a.failed, a.answer = true, kit.Said(err)
				note(env, a)
				return err
			}
			a.session = kit.Or(r.GetSessionId(), a.session)
			a.failed = r.GetVerdict() == agentv1.RunVerdict_RUN_VERDICT_FAILED
			a.answer = kit.Or(r.GetReply(), r.GetFailure(), r.GetHalted())
			if a.failed {
				a.answer = kit.Or(r.GetFailure(), r.GetReply())
			}
			note(env, a)
			resultSaid(log, r)
			if a.failed {
				return errors.New(kit.Or(r.GetFailure(), kit.T("The reply failed.")))
			}
			return nil
		},
	})
}

// runSaid describes a run's event in the log.
func runSaid(log *kit.Log, e *agentv1.RunEvent) {
	if started := e.GetStarted(); started != nil {
		if started.GetCreated() {
			log.Say(style.Primary, kit.T("Started the session %s with %s.", started.GetSessionId(), kit.Or(started.GetModel(), kit.T("no model"))))
		} else {
			log.Say(style.Primary, kit.T("Continuing the session %s with %s.", started.GetSessionId(), kit.Or(started.GetModel(), kit.T("no model"))))
		}
		log.Progress(kit.T("Waiting for the reply"), 0, 0)
		return
	}
	switch w := e.GetWatched().GetEvent().(type) {
	case *agentv1.WatchResponse_Delta:
		log.Progress(kit.T("The agent is writing"), 0, 0)
	case *agentv1.WatchResponse_Message:
		m := w.Message
		switch m.GetRole() {
		case sessionsv1.Role_ROLE_USER:
			log.Say(style.Secondary, "> "+kit.Or(m.GetShown(), m.GetText()))
		case sessionsv1.Role_ROLE_ASSISTANT:
			if m.GetText() != "" {
				log.Line(m.GetText())
			}
			for _, call := range m.GetToolCalls() {
				log.Quiet(callSaid(call))
				log.Progress(callSaid(call), 0, 0)
			}
		case sessionsv1.Role_ROLE_TOOL:
			if m.GetFailed() {
				log.Say(style.Warning, kit.T("The tool %s failed.", kit.Humanize(m.GetToolName())))
			}
			log.Progress(kit.T("Waiting for the reply"), 0, 0)
		}
	case *agentv1.WatchResponse_Notice:
		log.Quiet(w.Notice)
	case *agentv1.WatchResponse_Noted:
		log.Quiet(w.Noted.GetText())
	case *agentv1.WatchResponse_Activity:
		if w.Activity != "" {
			log.Quiet(w.Activity)
		}
	case *agentv1.WatchResponse_Subagent:
		if kind := w.Subagent.GetKind(); kind == "start" || kind == "complete" {
			said, _ := statusOf(w.Subagent.GetStatus())
			log.Quiet(kit.T("Subagent \"%s\": %s", line(w.Subagent.GetGoal()), said))
		}
	case *agentv1.WatchResponse_Approvals:
		for _, p := range w.Approvals.GetPending() {
			log.Say(style.Warning, kit.T("Approval is needed for: %s", p.GetCommand()))
		}
	case *agentv1.WatchResponse_Questions:
		for _, q := range w.Questions.GetQuestions() {
			log.Say(style.Warning, kit.T("The agent asks: %s", q.GetText()))
		}
	}
}

// callSaid describes a tool call.
func callSaid(call *sessionsv1.ToolCall) string {
	var said []string
	for _, l := range call.GetLabels() {
		said = append(said, strings.TrimSpace(l.GetText()+" "+line(l.GetPreview())))
	}
	return kit.Or(strings.Join(said, ", "), kit.Humanize(call.GetName()))
}

// resultSaid logs how a run ended.
func resultSaid(log *kit.Log, r *agentv1.RunResult) {
	switch r.GetVerdict() {
	case agentv1.RunVerdict_RUN_VERDICT_COMPLETED:
		log.Say(style.Success, kit.T("The reply is finished."))
	case agentv1.RunVerdict_RUN_VERDICT_PARTIAL:
		log.Say(style.Warning, kit.T("The reply was cut short."))
	case agentv1.RunVerdict_RUN_VERDICT_UNFINISHED:
		log.Say(style.Warning, kit.T("The reply reached its step or time limit."))
	case agentv1.RunVerdict_RUN_VERDICT_INTERRUPTED:
		log.Say(style.Warning, kit.Or(r.GetHalted(), kit.T("The reply was stopped.")))
	case agentv1.RunVerdict_RUN_VERDICT_EMPTY:
		log.Say(style.Warning, kit.T("The reply is finished but empty."))
	case agentv1.RunVerdict_RUN_VERDICT_WAITING_FOR_INPUT:
		if r.GetWaitingOn() == "approval" {
			log.Say(style.Warning, kit.T("The agent is waiting for your approval. Open the session to respond."))
		} else {
			log.Say(style.Warning, kit.T("The agent is waiting for an answer. Open the session to respond."))
		}
	}
	if r.GetVerdict() == agentv1.RunVerdict_RUN_VERDICT_FAILED && r.GetRetryable() {
		log.Quiet(kit.T("Sending the message again may help."))
	}
	spent := parts(usageSaid(r.GetUsage()), costSaid(r.GetUsage()), r.GetModel(), kit.Humanize(r.GetTier()),
		kit.Span((time.Duration(r.GetDurationMs()) * time.Millisecond).Round(100*time.Millisecond)))
	log.Quiet(kit.T("Used: %s", strings.Join(spent, ", ")))
	if helpers := usageSaid(r.GetHelpersTotal()); helpers != "" {
		log.Quiet(kit.T("Used by helper tasks, such as writing the title: %s", helpers))
	}
	for _, said := range r.GetEnded() {
		log.Line(said)
	}
	log.Quiet(kit.T("You can read the answer and open the session under \"Ask\"."))
}
