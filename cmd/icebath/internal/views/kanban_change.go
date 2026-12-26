package views

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	kanbanv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/kanban/v1"
)

// move takes a task through one of its moves. A move that takes a reason, a time, a kind, a result, a reviewer or metadata asks for
// them first, and a move that stops a worker or archives the task asks before it goes ahead.
func (k kanbanKit) move(row *kanbanv1.Row, move *kanbanv1.Move) {
	if move == nil {
		return
	}
	w := k.w
	id, verb := row.GetId(), move.GetVerb()
	title := kit.OneLine(cmp.Or(row.GetTitle(), id))
	to := k.label(move.GetTo())
	// The board service says what a move does in a few words, which the dialog writes as a sentence.
	about := strings.TrimSuffix(w.Capital(kit.OneLine(move.GetAbout())), ".")
	switch {
	case move.GetStops():
		about = w.T("%s. This stops the worker running the task.", about)
	case about != "":
		about = w.T("%s.", about)
	}
	take := func(request *kanbanv1.MoveRequest) func(ctx context.Context, service kanbanService) (string, error) {
		return func(ctx context.Context, service kanbanService) (string, error) {
			answer, err := service.Move(ctx, request)
			return answer.GetMessage(), err
		}
	}
	asks := move.GetAsks() || move.GetUntil() || len(move.GetKinds()) > 0 || move.GetResult() || move.GetMetadata() || move.GetReviewer() ||
		move.GetDryRun()
	if !asks {
		request := &kanbanv1.MoveRequest{Board: k.board, Id: id, Verb: verb, RequestId: uuid.NewString()}
		if !move.GetStops() && move.GetTo() != kanbanArchived {
			k.do(take(request))
			return
		}
		k.nav.Ask(func(close func()) m.Node {
			return kit.Confirm(kit.ConfirmProps{Title: w.T("Move %s to %s?", title, to), About: about, Action: w.T("Move"), Danger: move.GetStops(),
				Close: close, Run: func(context.Context) error { return k.send(take(request)) }})
		})
		return
	}
	var fields []kit.Field
	if move.GetAsks() {
		fields = append(fields, kit.Field{Key: "reason", Label: cmp.Or(move.GetReason(), w.T("Reason")), Kind: kit.FieldLong,
			Needed: move.GetReasonRequired(), Help: w.T("It is kept on the task as a comment.")})
	}
	if move.GetUntil() {
		fields = append(fields, kit.Field{Key: "until", Label: w.T("Wake at"), Hint: w.T("2h, 1d, 09:30 or 2027-01-05 09:00"),
			Help: w.T("Leave it out to wait until you unblock the task.")})
	}
	if kinds := move.GetKinds(); len(kinds) > 0 {
		options := []kit.Option{{Value: "", Title: w.T("Not said")}}
		for _, kind := range kinds {
			options = append(options, kit.Option{Value: kind.GetValue(), Title: cmp.Or(kind.GetTitle(), kind.GetValue()), About: kind.GetAbout()})
		}
		fields = append(fields, kit.Field{Key: "kind", Label: w.T("Waits on"), Kind: kit.FieldChoice, Options: options})
	}
	if move.GetResult() {
		fields = append(fields, kit.Field{Key: "result", Label: w.T("Result"), Kind: kit.FieldLong, Value: row.GetResult()})
	}
	if move.GetReviewer() {
		options := append([]kit.Option{{Value: "", Title: w.T("The last reviewer")}}, k.assignees(false)...)
		fields = append(fields, kit.Field{Key: "reviewer", Label: w.T("Reviewer"), Kind: kit.FieldChoice, Options: options})
	}
	if move.GetMetadata() {
		fields = append(fields, kit.Field{Key: "metadata", Label: w.T("Handoff metadata"), Kind: kit.FieldLong, Hint: `{"files": 2}`,
			Help: w.T("A JSON object the next worker reads.")})
	}
	if move.GetDryRun() {
		fields = append(fields, kit.Field{Key: "dry", Label: w.T("Only check whether it can move"), Kind: kit.FieldToggle, Value: "false"})
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Move %s to %s", title, to), About: about, Fields: fields, Action: w.T("Move"), Close: close,
			Submit: func(_ context.Context, values map[string]string) error {
				request := &kanbanv1.MoveRequest{Board: k.board, Id: id, Verb: verb, Reason: strings.TrimSpace(values["reason"]), Kind: values["kind"],
					Result: strings.TrimSpace(values["result"]), Metadata: strings.TrimSpace(values["metadata"]), Reviewer: values["reviewer"],
					DryRun: values["dry"] == "true", RequestId: uuid.NewString()}
				if typed := strings.TrimSpace(values["until"]); typed != "" {
					at, err := kanbanWhen(w, typed, time.Now())
					if err != nil {
						return err
					}
					request.Until = timestamppb.New(at)
				}
				return k.send(take(request))
			}})
	})
}

// pickMove lets the user pick one of the moves open to a task, and takes it.
func (k kanbanKit) pickMove(row *kanbanv1.Row, moves []*kanbanv1.Move) {
	w := k.w
	options := make([]kit.Option, 0, len(moves))
	for _, move := range moves {
		badge := ""
		if move.GetStops() {
			badge = w.T("stops the worker")
		}
		options = append(options, kit.Option{Value: move.GetVerb(), Title: kit.OneLine(cmp.Or(move.GetTitle(), move.GetVerb())), About: k.label(move.GetTo()) + "  " +
			kit.OneLine(move.GetAbout()), Badge: badge})
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Move %s", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))), Options: options, Close: close,
			Submit: func(_ context.Context, verb string) error {
				at := slices.IndexFunc(moves, func(move *kanbanv1.Move) bool { return move.GetVerb() == verb })
				if at >= 0 {
					k.move(row, moves[at])
				}
				return nil
			}})
	})
}

// assign gives a task to a profile or to nobody. A task a worker runs asks first, since its worker stops.
func (k kanbanKit) assign(row *kanbanv1.Row) {
	w := k.w
	id := row.GetId()
	working := row.GetRun() != 0 || row.GetLive()
	k.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Assign %s", kit.OneLine(cmp.Or(row.GetTitle(), id))), Options: k.assignees(true),
			Current: cmp.Or(row.GetAssignee(), "none"), Custom: true, Close: close,
			Submit: func(_ context.Context, value string) error {
				to := value
				if to == "none" {
					to = ""
				}
				if !working || to == row.GetAssignee() {
					return k.send(func(ctx context.Context, service kanbanService) (string, error) {
						answer, err := service.Assign(ctx, &kanbanv1.AssignRequest{Board: k.board, Id: id, Assignee: to, RequestId: uuid.NewString()})
						return answer.GetMessage(), err
					})
				}
				k.nav.Ask(func(close func()) m.Node {
					return kit.Prompt(kit.PromptProps{Title: w.T("Stop the worker and reassign?"), Action: w.T("Reassign"), Close: close,
						About: w.T("A worker runs this task. It stops, and the task goes to %s.", cmp.Or(to, w.T("nobody"))), Hint: w.T("Why it stops"),
						Submit: func(_ context.Context, reason string) error {
							return k.send(func(ctx context.Context, service kanbanService) (string, error) {
								answer, err := service.Assign(ctx, &kanbanv1.AssignRequest{Board: k.board, Id: id, Assignee: to, Reclaim: true,
									Reason: strings.TrimSpace(reason), RequestId: uuid.NewString()})
								return answer.GetMessage(), err
							})
						}})
				})
				return nil
			}})
	})
}

// edit changes a task's title, details, priority and writable folders, and a done task's result, summary and metadata.
func (k kanbanKit) edit(whole *kanbanv1.TaskResponse) {
	w := k.w
	row := whole.GetTask()
	id := row.GetId()
	done := row.GetStatus() == kanbanDone
	metadata := ""
	for _, run := range whole.GetRuns() {
		if run.GetMetadata() != "" {
			metadata = kanbanJSON(run.GetMetadata())
		}
	}
	priority := strconv.Itoa(int(row.GetPriority()))
	writable := strings.Join(row.GetWritable(), "\n")
	fields := []kit.Field{
		{Key: "title", Label: w.T("Title"), Value: row.GetTitle(), Needed: true},
		{Key: "body", Label: w.T("Details"), Kind: kit.FieldLong, Value: row.GetBody()},
		{Key: "priority", Label: w.T("Priority"), Value: priority, Help: w.T("Higher numbers go first.")},
		{Key: "writable", Label: w.T("Folders it may also edit"), Kind: kit.FieldLong, Value: writable,
			Help: w.T("One absolute folder path on the host per line, edited without asking.")},
	}
	if done {
		fields = append(fields,
			kit.Field{Key: "result", Label: w.T("Result"), Kind: kit.FieldLong, Value: row.GetResult()},
			kit.Field{Key: "summary", Label: w.T("Handoff summary"), Kind: kit.FieldLong, Value: whole.GetLatestSummary()},
			kit.Field{Key: "metadata", Label: w.T("Handoff metadata"), Kind: kit.FieldLong, Value: metadata, Help: w.T("A JSON object.")},
		)
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Edit %s", kit.OneLine(cmp.Or(row.GetTitle(), id))), Fields: fields, Action: w.T("Save"), Close: close,
			Submit: func(_ context.Context, values map[string]string) error {
				request := &kanbanv1.SaveRequest{Board: k.board, Id: id, RequestId: uuid.NewString()}
				changed := false
				if title := strings.TrimSpace(values["title"]); title != row.GetTitle() {
					request.Title, changed = kanbanPtr(title), true
				}
				if body := values["body"]; body != row.GetBody() {
					request.Body, changed = kanbanPtr(body), true
				}
				if values["priority"] != priority {
					n, err := kanbanNumber(w, values["priority"])
					if err != nil {
						return err
					}
					request.Priority, changed = kanbanPtr(int32(n)), true
				}
				if folders := kanbanLines(values["writable"]); strings.Join(folders, "\n") != writable {
					request.Writable, changed = &kanbanv1.Folders{Folders: folders}, true
				}
				if done && (values["result"] != row.GetResult() || values["summary"] != whole.GetLatestSummary() || values["metadata"] != metadata) {
					request.Result, request.Summary, changed = kanbanPtr(values["result"]), kanbanPtr(values["summary"]), true
					if strings.TrimSpace(values["metadata"]) != "" {
						request.Metadata = kanbanPtr(strings.TrimSpace(values["metadata"]))
					}
				}
				if !changed {
					return nil
				}
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Save(ctx, request)
					return answer.GetMessage(), err
				})
			}})
	})
}

// rename gives a task another title.
func (k kanbanKit) rename(row *kanbanv1.Row) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))), Value: row.GetTitle(),
			Action: w.T("Rename"), Close: close,
			Submit: func(_ context.Context, title string) error {
				if title = strings.TrimSpace(title); title == row.GetTitle() {
					return nil
				}
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Save(ctx, &kanbanv1.SaveRequest{Board: k.board, Id: row.GetId(), Title: kanbanPtr(title),
						RequestId: uuid.NewString()})
					return answer.GetMessage(), err
				})
			}})
	})
}

// comment writes a comment on a task for its worker to read.
func (k kanbanKit) comment(row *kanbanv1.Row) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Comment on %s", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))), Action: w.As("verb", "Comment"),
			Close: close, Fields: []kit.Field{{Key: "text", Label: w.As("noun", "Comment"), Kind: kit.FieldLong, Needed: true,
				Help: w.T("The task's worker reads it.")}},
			Submit: func(_ context.Context, values map[string]string) error {
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Comment(ctx, &kanbanv1.CommentRequest{Board: k.board, Id: row.GetId(), Text: strings.TrimSpace(values["text"]),
						RequestId: uuid.NewString()})
					return answer.GetMessage(), err
				})
			}})
	})
}

// remove archives a task, and deletes an archived one for good. Both ask first.
func (k kanbanKit) remove(row *kanbanv1.Row) {
	w := k.w
	title := kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))
	gone := row.GetStatus() == kanbanArchived
	props := kit.ConfirmProps{Title: w.T("Archive %s?", title), Action: w.T("Archive"),
		About: w.T("It leaves the board, and you can reopen it. A worker that runs it stops.")}
	if gone {
		props = kit.ConfirmProps{Title: w.T("Delete %s for good?", title), Action: w.T("Delete"), Danger: true,
			About: w.T("Its comments, attempts, attachments and history are deleted with it.")}
	}
	k.nav.Ask(func(close func()) m.Node {
		props.Close = close
		props.Run = func(context.Context) error {
			return k.send(func(ctx context.Context, service kanbanService) (string, error) {
				answer, err := service.Remove(ctx, &kanbanv1.RemoveRequest{Board: k.board, Id: row.GetId(), Delete: gone, RequestId: uuid.NewString()})
				return answer.GetMessage(), err
			})
		}
		return kit.Confirm(props)
	})
}

// reclaim stops a task's worker and sends the task back to its queue.
func (k kanbanKit) reclaim(row *kanbanv1.Row) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Stop the worker on %s?", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))), Action: w.T("Stop"),
			About: w.T("The attempt ends and the task goes back to its queue."), Hint: w.T("Why it stops"), Close: close,
			Submit: func(_ context.Context, reason string) error {
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Reclaim(ctx, &kanbanv1.ReclaimRequest{Board: k.board, Id: row.GetId(), Reason: strings.TrimSpace(reason),
						RequestId: uuid.NewString()})
					return answer.GetMessage(), err
				})
			}})
	})
}

// links offers what can change in what a task waits on: wait on another task, make another one wait on it, or drop a dependency.
func (k kanbanKit) links(whole *kanbanv1.TaskResponse) {
	w := k.w
	row := whole.GetTask()
	id := row.GetId()
	options := []kit.Option{
		{Value: "wait", Title: w.T("Wait on another task"), About: w.T("This task starts once the other one is done")},
		{Value: "block", Title: w.T("Make another task wait on this one"), About: w.T("The other task starts once this one is done")},
	}
	for _, parent := range whole.GetParents() {
		options = append(options, kit.Option{Value: "parent\x00" + parent.GetId(), Title: w.T("Stop waiting on %s", kit.OneLine(parent.GetTitle())),
			About: k.label(parent.GetStatus()), Group: w.T("Drop a dependency")})
	}
	for _, child := range whole.GetChildren() {
		options = append(options, kit.Option{Value: "child\x00" + child.GetId(), Title: w.T("Let %s stop waiting on this one", kit.OneLine(child.GetTitle())),
			About: k.label(child.GetStatus()), Group: w.T("Drop a dependency")})
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("Dependencies for %s", kit.OneLine(cmp.Or(row.GetTitle(), id))), Options: options, Close: close,
			Submit: func(_ context.Context, value string) error {
				switch value {
				case "wait":
					k.relate(row, true)
					return nil
				case "block":
					k.relate(row, false)
					return nil
				}
				side, other, _ := strings.Cut(value, "\x00")
				parent, child := other, id
				if side == "child" {
					parent, child = id, other
				}
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Unlink(ctx, &kanbanv1.LinkRequest{Board: k.board, Parent: parent, Child: child, RequestId: uuid.NewString()})
					return answer.GetMessage(), err
				})
			}})
	})
}

// relate lets the user pick the task a task waits on, or the task that waits on it when waits is false, and adds the dependency.
func (k kanbanKit) relate(row *kanbanv1.Row, waits bool) {
	w := k.w
	id := row.GetId()
	title := w.T("%s waits on", kit.OneLine(cmp.Or(row.GetTitle(), id)))
	if !waits {
		title = w.T("Waits on %s", kit.OneLine(cmp.Or(row.GetTitle(), id)))
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: title, Options: k.choices(id), Close: close,
			Submit: func(_ context.Context, other string) error {
				parent, child := other, id
				if !waits {
					parent, child = id, other
				}
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Link(ctx, &kanbanv1.LinkRequest{Board: k.board, Parent: parent, Child: child, RequestId: uuid.NewString()})
					return answer.GetMessage(), err
				})
			}})
	})
}

// unlink drops the dependency of child on parent.
func (k kanbanKit) unlink(parent, child string) {
	k.do(func(ctx context.Context, service kanbanService) (string, error) {
		answer, err := service.Unlink(ctx, &kanbanv1.LinkRequest{Board: k.board, Parent: parent, Child: child, RequestId: uuid.NewString()})
		return answer.GetMessage(), err
	})
}

// choices returns the board's tasks as choices under the column each is in, leaving out the task except.
func (k kanbanKit) choices(except string) []kit.Option {
	var options []kit.Option
	for _, column := range k.columns() {
		for _, row := range k.tasks.GetTasks() {
			if row.GetStatus() != column.GetKey() || row.GetId() == except {
				continue
			}
			options = append(options, kit.Option{Value: row.GetId(), Title: kit.OneLine(cmp.Or(row.GetTitle(), row.GetId())), About: k.note(row),
				Badge: row.GetId(), Group: cmp.Or(column.GetLabel(), column.GetKey())})
		}
	}
	return options
}

// kanbanFollowing is what follows a task: the chats and sessions it tells, and the chat apps' home channels.
type kanbanFollowing struct {
	// follows are the task's subscriptions, and homes the home channels and whether the task tells each
	follows []*kanbanv1.Subscription
	homes   []*kanbanv1.HomeChannel
}

// kanbanModes returns the ways a chat or a session follows a task as choices.
func kanbanModes(k kanbanKit) []kit.Option {
	w := k.w
	return []kit.Option{
		{Value: "notify", Title: w.T("Tell"), About: w.T("A note arrives each time the task finishes or gets stuck")},
		{Value: "notify+wake", Title: w.T("Tell and wake"), About: w.T("A note arrives, and the agent wakes to act on it")},
		{Value: "wake", Title: w.T("Wake"), About: w.T("The agent wakes to act on the news, without a note")},
	}
}

// follow offers who hears about a task: this session, another session, a chat, a chat app's home channel, or no longer one that
// follows it already.
func (k kanbanKit) follow(row *kanbanv1.Row, reload func()) {
	w := k.w
	id := row.GetId()
	kanbanRead(k, func(ctx context.Context, service kanbanService) (kanbanFollowing, error) {
		follows, err := service.Subscriptions(ctx, &kanbanv1.SubscriptionsRequest{Board: k.board, Id: id})
		if err != nil {
			return kanbanFollowing{}, err
		}
		homes, err := service.HomeChannels(ctx, &kanbanv1.HomeChannelsRequest{Board: k.board, Id: id})
		if err != nil {
			return kanbanFollowing{follows: follows.GetSubscriptions()}, nil
		}
		return kanbanFollowing{follows: follows.GetSubscriptions(), homes: homes.GetChannels()}, nil
	}, func(found kanbanFollowing) {
		var options []kit.Option
		here := slices.ContainsFunc(found.follows, func(sub *kanbanv1.Subscription) bool {
			return sub.GetApp() == "session" && sub.GetChat() == k.session
		})
		if k.session != "" && !here {
			options = append(options, kit.Option{Value: "session", Title: w.T("Follow it in this session"),
				About: w.T("The session the window shows hears about the task")})
		}
		options = append(options,
			kit.Option{Value: "other", Title: w.T("Follow it in another session"), About: w.T("Named by its session ID")},
			kit.Option{Value: "chat", Title: w.T("Follow it in a chat"), About: w.T("A chat in a chat app hears about the task")},
		)
		for _, home := range found.homes {
			badge := w.T("off")
			if home.GetSubscribed() {
				badge = w.T("on")
			}
			options = append(options, kit.Option{Value: "home\x00" + home.GetApp(), Title: kit.OneLine(cmp.Or(home.GetAppTitle(), home.GetApp()) + ": " +
				home.GetName()), About: home.GetTarget(), Badge: badge, Group: w.T("Home channels")})
		}
		for n, sub := range found.follows {
			options = append(options, kit.Option{Value: "drop\x00" + strconv.Itoa(n), Title: w.T("Stop following in %s", k.follower(sub)),
				About: sub.GetMode(), Group: w.T("Followed by")})
		}
		k.nav.Ask(func(close func()) m.Node {
			return kit.Pick(kit.PickProps{Title: w.T("Who hears about %s", kit.OneLine(cmp.Or(row.GetTitle(), id))), Options: options, Close: close,
				Submit: func(_ context.Context, value string) error {
					kind, rest, _ := strings.Cut(value, "\x00")
					switch kind {
					case "session":
						k.subscribe(row, &kanbanv1.SubscribeRequest{Session: k.session}, reload)
					case "other":
						k.nav.Ask(func(close func()) m.Node {
							return kit.Prompt(kit.PromptProps{Title: w.T("Follow it in another session"), About: w.T("Paste the session ID."),
								Action: w.T("Next"), Close: close,
								Submit: func(_ context.Context, session string) error {
									if session = strings.TrimSpace(session); session != "" {
										k.subscribe(row, &kanbanv1.SubscribeRequest{Session: session}, reload)
									}
									return nil
								}})
						})
					case "chat":
						k.chat(row, found.homes, reload)
					case "home":
						at := slices.IndexFunc(found.homes, func(home *kanbanv1.HomeChannel) bool { return home.GetApp() == rest })
						if at >= 0 {
							k.home(row, found.homes[at], reload)
						}
					case "drop":
						if n, err := strconv.Atoi(rest); err == nil && n < len(found.follows) {
							k.unfollow(row, found.follows[n], reload)
						}
					}
					return nil
				}})
		})
	})
}

// subscribe asks how the chat or session request names follows a task, and subscribes it.
func (k kanbanKit) subscribe(row *kanbanv1.Row, request *kanbanv1.SubscribeRequest, reload func()) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Pick(kit.PickProps{Title: w.T("How it follows %s", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))), Options: kanbanModes(k),
			Current: "notify", Close: close,
			Submit: func(_ context.Context, mode string) error {
				request.Board, request.Id, request.Mode = k.board, row.GetId(), mode
				err := k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Subscribe(ctx, request)
					return answer.GetMessage(), err
				})
				if err == nil && reload != nil {
					reload()
				}
				return err
			}})
	})
}

// chat asks for the chat that follows a task: its chat app, chat, thread and kind, and how it follows.
func (k kanbanKit) chat(row *kanbanv1.Row, homes []*kanbanv1.HomeChannel, reload func()) {
	w := k.w
	apps := []kit.Option{}
	seen := map[string]bool{}
	for _, home := range homes {
		if !seen[home.GetApp()] {
			seen[home.GetApp()] = true
			apps = append(apps, kit.Option{Value: home.GetApp(), Title: cmp.Or(home.GetAppTitle(), home.GetApp())})
		}
	}
	app := kit.Field{Key: "app", Label: w.T("Chat app"), Hint: w.T("The chat app's name"), Needed: true}
	if len(apps) > 0 {
		app = kit.Field{Key: "app", Label: w.T("Chat app"), Kind: kit.FieldChoice, Options: apps, Value: apps[0].Value, Needed: true}
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Follow it in a chat"), Action: w.T("Follow"), Close: close,
			About: w.T("The chat hears about %s.", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))),
			Fields: []kit.Field{
				app,
				{Key: "chat", Label: w.T("Chat ID"), Needed: true},
				{Key: "thread", Label: w.T("Thread ID"), Help: w.T("Leave it out for the chat itself.")},
				{Key: "kind", Label: w.T("Kind of chat"), Kind: kit.FieldChoice, Value: "dm", Options: []kit.Option{
					{Value: "dm", Title: w.T("Direct message")}, {Value: "group", Title: w.As("chat", "Group")}, {Value: "channel", Title: w.As("chat", "Channel")},
					{Value: "thread", Title: w.T("Thread")}}},
				{Key: "user", Label: w.T("User ID"), Help: w.T("Who the updates are for, when the chat app needs to know.")},
				{Key: "scope", Label: w.T("Server or workspace"), Help: w.T("Where the chat lives, when the chat app has more than one.")},
				{Key: "owner", Label: w.T("Chat app profile"), Hint: k.profile},
				{Key: "mode", Label: w.T("How it follows"), Kind: kit.FieldChoice, Value: "notify", Options: kanbanModes(k)},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				err := k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Subscribe(ctx, &kanbanv1.SubscribeRequest{Board: k.board, Id: row.GetId(), Mode: values["mode"],
						App: strings.TrimSpace(values["app"]), Chat: strings.TrimSpace(values["chat"]), Thread: strings.TrimSpace(values["thread"]),
						Kind: values["kind"], User: strings.TrimSpace(values["user"]), Scope: strings.TrimSpace(values["scope"]),
						Owner: strings.TrimSpace(values["owner"])})
					return answer.GetMessage(), err
				})
				if err == nil && reload != nil {
					reload()
				}
				return err
			}})
	})
}

// unfollow stops a chat or a session from following a task, after asking.
func (k kanbanKit) unfollow(row *kanbanv1.Row, sub *kanbanv1.Subscription, reload func()) {
	w := k.w
	request := &kanbanv1.UnsubscribeRequest{Board: k.board, Id: row.GetId(), RequestId: uuid.NewString()}
	if sub.GetApp() == "session" {
		request.Session = sub.GetChat()
	} else {
		request.App, request.Chat, request.Thread = sub.GetApp(), sub.GetChat(), sub.GetThread()
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop following in %s?", k.follower(sub)), Action: w.T("Stop"), Close: close,
			About: w.T("It no longer hears about %s.", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))),
			Run: func(context.Context) error {
				err := k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Unsubscribe(ctx, request)
					return answer.GetMessage(), err
				})
				if err == nil && reload != nil {
					reload()
				}
				return err
			}})
	})
}

// home turns on or off whether a task tells a chat app's home channel.
func (k kanbanKit) home(row *kanbanv1.Row, home *kanbanv1.HomeChannel, reload func()) {
	on := !home.GetSubscribed()
	k.do(func(ctx context.Context, service kanbanService) (string, error) {
		request := &kanbanv1.HomeSubscribeRequest{Board: k.board, Id: row.GetId(), App: home.GetApp(), RequestId: uuid.NewString()}
		var answer *kanbanv1.HomeChannelsResponse
		var err error
		if on {
			answer, err = service.HomeSubscribe(ctx, request)
		} else {
			answer, err = service.HomeUnsubscribe(ctx, request)
		}
		return answer.GetMessage(), err
	}, func() {
		if reload != nil {
			reload()
		}
	})
}

// workspace sets where a task's next attempt works. kind, when set, is the kind of workspace a fix suggested.
func (k kanbanKit) workspace(row *kanbanv1.Row, kind string) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Workspace for %s", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))), Action: w.As("verb", "Set"), Close: close,
			About: w.T("Where the next attempt works on the host."),
			Fields: []kit.Field{
				{Key: "kind", Label: w.T("Kind"), Kind: kit.FieldChoice, Value: cmp.Or(kind, row.GetWorkspaceKind(), "scratch"), Options: kanbanWorkspaces(w, "")},
				{Key: "path", Label: w.T("Folder"), Value: row.GetWorkspacePath(), Hint: "/srv/repo",
					Help: w.T("For a worktree, the repository. For a folder, the folder itself. Leave it out to let icebath choose.")},
				{Key: "branch", Label: w.T("Branch"), Value: row.GetBranch(), Help: w.T("For a worktree. Leave it out, and icebath chooses the branch.")},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.SetWorkspace(ctx, &kanbanv1.SetWorkspaceRequest{Board: k.board, Id: row.GetId(),
						Workspace: kanbanPlace(values["kind"], values["path"]), Branch: strings.TrimSpace(values["branch"])})
					return answer.GetMessage(), err
				})
			}})
	})
}

// kanbanModelProps describe the picker for a task's model.
type kanbanModelProps struct {
	// k is what the picker works with, and row the task that gets the picked model
	k   kanbanKit
	row *kanbanv1.Row
	// close closes the picker
	close func()
}

// kanbanModelPick lets the user pick the model a task's next attempt uses, or its profile's model, and then its reasoning effort.
var kanbanModelPick = m.Component(func(c *m.Ctx, p kanbanModelProps) m.Node {
	w := kit.UseWords(c)
	models := kit.UseLoad(c, kanbanModels, nil)
	k, row := p.k, p.row
	current := ""
	if row.GetModel() != "" {
		current = row.GetProvider() + "\x00" + row.GetModel()
	}
	set := func(value, effort string, effortSet bool) error {
		provider, model, _ := strings.Cut(value, "\x00")
		request := &kanbanv1.SetModelRequest{Board: k.board, Id: row.GetId(), Model: kanbanPtr(model), Provider: kanbanPtr(provider),
			RequestId: uuid.NewString()}
		if effortSet {
			request.Effort = kanbanPtr(effort)
		}
		return k.send(func(ctx context.Context, service kanbanService) (string, error) {
			answer, err := service.SetModel(ctx, request)
			return answer.GetMessage(), err
		})
	}
	return kit.Pick(kit.PickProps{
		Title: w.T("Model for %s", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))), Current: current, Close: p.close,
		Options: kanbanModelOptions(models.Value, kit.Option{Value: "", Title: w.T("The profile's model"), About: w.T("The task does not set a model")}),
		Loading: models.Loading && !models.Ready, Problem: models.Problem,
		Submit: func(_ context.Context, value string) error {
			efforts := kanbanEffortOptions(models.Value, value, kit.Option{Value: "", Title: w.T("The model's default")})
			if len(efforts) < 2 {
				return set(value, "", false)
			}
			k.nav.Ask(func(close func()) m.Node {
				return kit.Pick(kit.PickProps{Title: w.T("Reasoning effort for %s", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))), Options: efforts,
					Current: row.GetEffort(), Close: close,
					Submit: func(_ context.Context, effort string) error { return set(value, effort, true) }})
			})
			return nil
		},
	})
})

// model lets the user pick the model and the reasoning effort for a task's next attempt.
func (k kanbanKit) model(row *kanbanv1.Row) {
	k.nav.Ask(func(close func()) m.Node { return kanbanModelPick(kanbanModelProps{k: k, row: row, close: close}) })
}

// claim claims a ready task or one in review by hand, for work done outside icebath. A task with an open attempt gets a heartbeat that
// renews the claim instead.
func (k kanbanKit) claim(row *kanbanv1.Row) {
	w := k.w
	title := kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))
	if row.GetRun() != 0 {
		k.nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Heartbeat on %s", title), Action: w.T("Send"), Close: close, Hint: w.T("What happened since"),
				About: w.T("A heartbeat says the work continues, and renews a claim by hand."),
				Submit: func(_ context.Context, note string) error {
					return k.send(func(ctx context.Context, service kanbanService) (string, error) {
						answer, err := service.Heartbeat(ctx, &kanbanv1.HeartbeatRequest{Board: k.board, Id: row.GetId(), Note: strings.TrimSpace(note),
							RequestId: uuid.NewString()})
						return answer.GetMessage(), err
					})
				}})
		})
		return
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Claim %s by hand", title), Action: w.T("Claim"), Close: close,
			About: w.T("You work on the task outside icebath. Its workspace is made ready, and heartbeats keep the claim."),
			Fields: []kit.Field{
				{Key: "ttl", Label: w.T("Claim lasts"), Hint: "15m", Help: w.T("How long the claim lasts without a heartbeat. Leave it out for the default.")},
				{Key: "author", Label: w.T("Who works on it"), Hint: k.profile},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				ttl, err := kanbanSpan(w, values["ttl"])
				if err != nil {
					return err
				}
				return k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Claim(ctx, &kanbanv1.ClaimRequest{Board: k.board, Id: row.GetId(), TtlSeconds: int64(ttl / time.Second),
						Author: strings.TrimSpace(values["author"]), RequestId: uuid.NewString()})
					return answer.GetMessage(), err
				})
			}})
	})
}

// split has the helper model split a task in triage into subtasks routed to profiles.
func (k kanbanKit) split(row *kanbanv1.Row) {
	kanbanRead(k, func(ctx context.Context, service kanbanService) (*kanbanv1.PlanResponse, error) {
		return service.Decompose(ctx, &kanbanv1.PlanRequest{Board: k.board, Id: row.GetId(), Session: k.session, RequestId: uuid.NewString()})
	}, func(answer *kanbanv1.PlanResponse) { k.planned("decompose", answer) })
}

// estimate asks the helper model how many tokens a task takes and how big it is.
func (k kanbanKit) estimate(row *kanbanv1.Row) {
	w := k.w
	title := kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))
	kanbanRead(k, func(ctx context.Context, service kanbanService) (*kanbanv1.EstimateResponse, error) {
		return service.Estimate(ctx, &kanbanv1.EstimateRequest{Board: k.board, Id: row.GetId(), RequestId: uuid.NewString()})
	}, func(answer *kanbanv1.EstimateResponse) {
		k.nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: w.T("Estimate for %s", title), Prose: kanbanEstimate(k, answer), Failed: !answer.GetOk(), Close: close})
		})
	})
}

// kanbanEstimate says what an estimate contains: the tokens and the size, and why, or why there is none.
func kanbanEstimate(k kanbanKit, answer *kanbanv1.EstimateResponse) string {
	w := k.w
	if !answer.GetOk() {
		return cmp.Or(answer.GetReason(), w.T("The helper model did not give an estimate."))
	}
	said := w.T("About %s tokens over a whole run.", kit.Short(answer.GetTokens()))
	if size := answer.GetComplexity(); size != "" {
		said = w.T("About %s tokens over a whole run, size %s.", kit.Short(answer.GetTokens()), size)
	}
	if why := strings.TrimSpace(answer.GetRationale()); why != "" {
		said += "\n\n" + why
	}
	return said
}

// context shows what a task's worker is given to start from.
func (k kanbanKit) context(row *kanbanv1.Row) {
	w := k.w
	kanbanRead(k, func(ctx context.Context, service kanbanService) (*kanbanv1.TextResponse, error) {
		return service.Context(ctx, &kanbanv1.ContextRequest{Board: k.board, Id: row.GetId()})
	}, func(answer *kanbanv1.TextResponse) {
		k.nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: w.T("Worker context for %s", kit.OneLine(cmp.Or(row.GetTitle(), row.GetId()))),
				Prose: cmp.Or(answer.GetText(), w.T("The worker is given nothing yet.")), Close: close})
		})
	})
}

// post puts a value on the blackboard shared by the swarm rooted at a task.
func (k kanbanKit) post(row *kanbanv1.Row, reload func()) {
	w := k.w
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Post on the blackboard"), Action: w.T("Post"), Close: close,
			About: w.T("Every task in the swarm reads the latest value of each key."),
			Fields: []kit.Field{
				{Key: "key", Label: w.As("identifier", "Key"), Hint: w.T("findings"), Needed: true},
				{Key: "value", Label: w.T("Value"), Kind: kit.FieldLong, Hint: `"done", 3 or {"files": 2}`, Needed: true,
					Help: w.T("JSON. Text that is not JSON is posted as a string.")},
				{Key: "author", Label: w.T("Posted by"), Hint: k.profile},
			},
			Submit: func(_ context.Context, values map[string]string) error {
				err := k.send(func(ctx context.Context, service kanbanService) (string, error) {
					answer, err := service.Post(ctx, &kanbanv1.PostRequest{Board: k.board, Root: row.GetId(), Key: strings.TrimSpace(values["key"]),
						Value: strings.TrimSpace(values["value"]), Author: strings.TrimSpace(values["author"]), RequestId: uuid.NewString()})
					return answer.GetMessage(), err
				})
				if err == nil && reload != nil {
					reload()
				}
				return err
			}})
	})
}

// copy puts a task's ID on the clipboard.
func (k kanbanKit) copy(id string) {
	k.clip.Copy(id)
	k.app.Notify(core.Note{Tone: core.ToneGood, Title: k.w.T("Task board"), Text: k.w.T("Copied %s.", id), Key: "kanban"})
}

// words runs /kanban words on the board and shows what they answered.
func (k kanbanKit) words(words string) {
	words = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(words), "/kanban"))
	kanbanRead(k, func(ctx context.Context, service kanbanService) (*kanbanv1.CommandResponse, error) {
		return service.Command(ctx, &kanbanv1.CommandRequest{Board: k.board, Words: words, Session: k.session, RequestId: uuid.NewString()})
	}, func(answer *kanbanv1.CommandResponse) {
		k.nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: "/kanban " + words, Text: cmp.Or(answer.GetOutput(), k.w.T("No output.")),
				Failed: !answer.GetOk(), Close: close})
		})
	})
}

// create asks for a task to add, starting from the values in draft, and adds it to the board. More options and the tasks it waits on
// each take a separate step.
func (k kanbanKit) create(draft *kanbanv1.SaveRequest) {
	w := k.w
	start := "plain"
	switch {
	case draft.GetTriage():
		start = "triage"
	case draft.GetBlocked():
		start = "blocked"
	}
	fields := []kit.Field{
		{Key: "title", Label: w.T("Title"), Value: draft.GetTitle(), Hint: w.T("Fix the login timeout"), Needed: true},
		{Key: "body", Label: w.T("Details"), Kind: kit.FieldLong, Value: draft.GetBody(),
			Hint: w.T("What done looks like, where to look, what to leave alone")},
		{Key: "assignee", Label: w.T("Assignee"), Kind: kit.FieldChoice, Value: cmp.Or(draft.GetAssignee(), "none"), Options: k.assignees(true)},
		{Key: "priority", Label: w.T("Priority"), Value: strconv.Itoa(int(draft.GetPriority())), Help: w.T("Higher numbers go first.")},
		{Key: "start", Label: w.As("verb", "Starts"), Kind: kit.FieldChoice, Value: start, Options: []kit.Option{
			{Value: "plain", Title: w.T("On the board as usual")},
			{Value: "triage", Title: w.T("In triage"), About: w.T("The helper model writes it up first")},
			{Value: "blocked", Title: w.T("Blocked"), About: w.T("It waits until you unblock it")},
		}},
	}
	if k.session != "" {
		fields = append(fields, kit.Field{Key: "follow", Label: w.T("Follow it in this session"), Kind: kit.FieldToggle, Value: "true",
			Help: w.T("The session the window shows hears when it finishes or gets stuck.")})
	}
	fields = append(fields,
		kit.Field{Key: "waits", Label: w.T("Wait on other tasks"), Kind: kit.FieldToggle, Value: strconv.FormatBool(len(draft.GetParents()) > 0),
			Help: w.T("You pick them on the next step, and then the task is created.")},
		kit.Field{Key: "more", Label: w.T("Set more options"), Kind: kit.FieldToggle, Value: "false",
			Help: w.T("Workspace, project, skills, model, limits and more, on the next step before the task is created.")},
	)
	k.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("New task"), Action: w.T("Create"), Close: close, Fields: fields,
			About: w.T("A task is work for an agent profile. A worker starts on it once it is ready and has an assignee."),
			Submit: func(_ context.Context, values map[string]string) error {
				priority, err := kanbanNumber(w, values["priority"])
				if err != nil {
					return err
				}
				draft.Title, draft.Priority = kanbanPtr(strings.TrimSpace(values["title"])), kanbanPtr(int32(priority))
				draft.Body = nil
				if body := strings.TrimSpace(values["body"]); body != "" {
					draft.Body = kanbanPtr(body)
				}
				draft.Assignee = values["assignee"]
				draft.Triage, draft.Blocked = values["start"] == "triage", values["start"] == "blocked"
				draft.Session = ""
				if values["follow"] == "true" {
					draft.Session = k.session
				}
				return k.creating(draft, values["more"] == "true", values["waits"] == "true")
			}})
	})
}

// creating takes a task being made to its next step: the form with more options, the picker for the tasks it waits on, or the board.
func (k kanbanKit) creating(draft *kanbanv1.SaveRequest, more, waits bool) error {
	w := k.w
	switch {
	case more:
		k.nav.Ask(func(close func()) m.Node {
			return kanbanModelForm(kanbanModelFormProps{form: func(models []kanbanModel) kit.FormProps { return k.extra(draft, waits, models, close) }})
		})
		return nil
	case waits:
		k.nav.Ask(func(close func()) m.Node {
			return kit.Many(kit.ManyProps{Title: w.T("What %s waits on", kit.OneLine(draft.GetTitle())), Options: k.choices(""),
				Chosen: draft.GetParents(), Action: w.T("Create"), Close: close,
				About: w.T("The task starts once every selected task is done."),
				Submit: func(_ context.Context, parents []string) error {
					draft.Parents = parents
					return k.add(draft)
				}})
		})
		return nil
	}
	return k.add(draft)
}

// extra returns the form with the options beyond the usual ones for a task being made.
func (k kanbanKit) extra(draft *kanbanv1.SaveRequest, waits bool, models []kanbanModel, close func()) kit.FormProps {
	w := k.w
	return kit.FormProps{Title: w.T("More options"), Action: w.T("Create"), Close: close,
		About: w.T("Each one is set once, when the task is created."),
		Fields: []kit.Field{
			{Key: "workspace", Label: w.T("Workspace"), Kind: kit.FieldChoice, Options: kanbanWorkspaces(w, w.T("As the board sets it"))},
			{Key: "path", Label: w.T("Workspace folder"), Hint: "/srv/repo",
				Help: w.T("For a worktree, the repository. For a folder, the folder itself on the host.")},
			{Key: "branch", Label: w.T("Branch"), Help: w.T("For a worktree. Leave it out, and icebath chooses the branch.")},
			{Key: "project", Label: w.T("Project"), Kind: kit.FieldChoice,
				Options: k.projects(w.T("The board's project"), k.tasks.GetProjectName(), w.T("No project"))},
			{Key: "skills", Label: w.T("Skills"), Hint: "skill-a, skill-b", Help: w.T("Skills for the worker to load.")},
			{Key: "model", Label: w.T("Model"), Kind: kit.FieldChoice,
				Options: kanbanModelOptions(models, kit.Option{Value: "", Title: w.T("The profile's model")})},
			{Key: "effort", Label: w.T("Reasoning effort"), Kind: kit.FieldChoice,
				Options: kanbanEffortOptions(models, "", kit.Option{Value: "", Title: w.T("The model's default")})},
			{Key: "contract", Label: w.T("Done means"), Hint: w.T("local-only, owner/repo, or a pull request link"),
				Help: w.T("The task counts as done once this is true.")},
			{Key: "goal", Label: w.T("Work in a goal loop"), Kind: kit.FieldToggle, Value: "false",
				Help: w.T("The worker keeps going until a judge finds the goal met.")},
			{Key: "turns", Label: w.T("Most goal turns"), Hint: "0", Help: w.T("0 has no limit.")},
			{Key: "runtime", Label: w.T("Longest attempt"), Hint: "30m", Help: w.T("Leave it out for no limit.")},
			{Key: "retries", Label: w.T("Failures in a row that block it"), Hint: "0", Help: w.T("0 uses the Failure limit setting.")},
			{Key: "tenant", Label: w.T("Tenant")},
			{Key: "key", Label: w.As("identifier", "Key"), Help: w.T("A second task made with the same key returns this one.")},
			{Key: "by", Label: w.T("Created by"), Hint: k.profile},
			{Key: "file", Label: w.T("Details from a file"), Hint: "/srv/notes/plan.md",
				Help: w.T("A text file on the host to use instead of the details above.")},
		},
		Submit: func(_ context.Context, values map[string]string) error {
			turns, err := kanbanNumber(w, values["turns"])
			if err != nil {
				return err
			}
			retries, err := kanbanNumber(w, values["retries"])
			if err != nil {
				return err
			}
			runtime, err := kanbanSpan(w, values["runtime"])
			if err != nil {
				return err
			}
			provider, model, _ := strings.Cut(values["model"], "\x00")
			draft.Workspace, draft.Branch = kanbanPlace(values["workspace"], values["path"]), strings.TrimSpace(values["branch"])
			draft.Project, draft.Skills = values["project"], kanbanWords(values["skills"])
			draft.Model, draft.Provider, draft.Effort = model, provider, values["effort"]
			draft.Contract, draft.Goal, draft.GoalTurns = strings.TrimSpace(values["contract"]), values["goal"] == "true", int32(turns)
			draft.MaxRuntimeSeconds, draft.MaxRetries = int64(runtime/time.Second), int32(retries)
			draft.Tenant, draft.Key, draft.CreatedBy = strings.TrimSpace(values["tenant"]), strings.TrimSpace(values["key"]), strings.TrimSpace(values["by"])
			if file := strings.TrimSpace(values["file"]); file != "" {
				draft.BodyPath, draft.Body = file, nil
			}
			return k.creating(draft, false, waits)
		},
	}
}

// add creates the task draft describes and opens it on the board.
func (k kanbanKit) add(draft *kanbanv1.SaveRequest) error {
	draft.Board, draft.Id, draft.RequestId = k.board, "", uuid.NewString()
	answer, err := kanbanAsk(k, func(ctx context.Context, service kanbanService) (*kanbanv1.TaskResponse, error) {
		return service.Save(ctx, draft)
	})
	if err != nil {
		return err
	}
	k.said(answer.GetMessage())
	if id := answer.GetTask().GetId(); id != "" && k.show != nil {
		k.show(id)
	}
	return nil
}

// kanbanModelFormProps describe a form that offers the models from the server's providers.
type kanbanModelFormProps struct {
	// form builds the form from the models the providers offer, which arrive after the form first shows
	form func(models []kanbanModel) kit.FormProps
}

// kanbanModelForm draws a form with choices that include the models from every ready provider, read while the form shows.
var kanbanModelForm = m.Component(func(c *m.Ctx, p kanbanModelFormProps) m.Node {
	models := kit.UseLoad(c, kanbanModels, nil)
	return kit.Form(p.form(models.Value))
})
