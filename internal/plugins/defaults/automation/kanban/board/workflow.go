package board

import "slices"

// Column represents a board column status and display label.
type Column struct {
	Key, Label string
}

// Columns lists board columns in display order.
var Columns = []Column{{Triage, "Triage"}, {Todo, "Todo"}, {Scheduled, "Scheduled"}, {Ready, "Ready"}, {Running, "Running"},
	{Blocked, "Blocked"}, {Review, "Review"}, {Done, "Done"}}

// Choice is one value a move field takes, with its label and meaning.
type Choice struct {
	Value, Title, About string
}

// Kinds lists the block reasons offered by the block transition.
var Kinds = []Choice{{Value: NeedsInput, Title: "Input", About: "A user's answer"},
	{Value: Dependency, Title: "Dependency", About: "Another task"},
	{Value: Capability, Title: "Capability", About: "An agent able to do it"},
	{Value: Transient, Title: "Retry", About: "A failure that may pass"}}

// Move defines a manual status transition: verb, display title, target column, summary, allowed source statuses, and request fields.
type Move struct {
	Verb, Title, To, About string
	From                   []string
	// Whether the move takes a reason, the label of that field, and whether the reason is required.
	Asks   bool
	Reason string
	Needs  bool
	// Whether the move takes a wake time.
	Until bool
	// Block kinds accepted by the move, empty when unused.
	Kinds []Choice
	// Whether the move takes a reviewer profile, a result, and JSON metadata.
	Reviewer, Result, Metadata bool
	// Whether the move can be checked without changing the task.
	DryRun bool
}

// Moves lists all user-accessible status transitions in display order.
var Moves = []Move{
	{Verb: "specify", Title: "Specify", To: Todo, About: "written up by the helper model, then ready when unblocked",
		From: []string{Triage}},
	{Verb: "promote", Title: "Promote", To: Ready, About: "ready for a worker to pick up", From: []string{Todo, Blocked}, Asks: true,
		Reason: "Why", DryRun: true},
	{Verb: "unblock", Title: "Unblock", To: Ready, About: "back to work", From: []string{Blocked, Scheduled}, Asks: true, Reason: "Answer"},
	{Verb: "request-review", Title: "Request review", To: Review, About: "done, waiting for a review", From: []string{Ready, Running},
		Asks: true, Reason: "Summary", Reviewer: true, Metadata: true},
	{Verb: "request-changes", Title: "Request changes", To: Ready, About: "back to its implementer with the changes the review asks for",
		From: []string{Running}, Asks: true, Reason: "Changes", Needs: true},
	{Verb: "reopen-review", Title: "Reopen for changes", To: Ready, About: "back for changes", From: []string{Review}, Asks: true,
		Reason: "Changes"},
	{Verb: "block", Title: "Block", To: Blocked, About: "waiting on a person", From: []string{Ready, Running}, Asks: true, Reason: "Why",
		Kinds: Kinds},
	{Verb: "schedule", Title: "Schedule", To: Scheduled, About: "waiting on a time", From: []string{Todo, Ready, Running, Blocked},
		Asks: true, Reason: "Why", Until: true},
	{Verb: "complete", Title: "Complete", To: Done, About: "done", From: []string{Ready, Running, Blocked, Review}, Asks: true,
		Reason: "Resolution", Result: true, Metadata: true},
	{Verb: "reopen", Title: "Reopen", To: Ready, About: "back to work", From: []string{Done, Archived}, Asks: true, Reason: "Why"},
	{Verb: "archive", Title: "Archive", To: Archived, About: "off the board (it can be reopened)",
		From: []string{Triage, Todo, Scheduled, Ready, Running, Blocked, Review, Done}},
}

// MovesFrom returns all transitions valid from status.
func MovesFrom(status string) []Move {
	var moves []Move
	for _, move := range Moves {
		if slices.Contains(move.From, status) {
			moves = append(moves, move)
		}
	}
	return moves
}

// MovesOf returns the transitions valid for task: those for its current status, plus the block move for an unclassified blocked task
// without an open run so its block reason can be recorded while staying blocked.
func MovesOf(task Task) []Move {
	unclassified := task.Status == Blocked && task.BlockKind == "" && task.Run == 0
	var moves []Move
	for _, move := range Moves {
		switch {
		case slices.Contains(move.From, task.Status):
			moves = append(moves, move)
		case move.Verb == "block" && unclassified:
			move.Title, move.About, move.From = "Set block reason", "block reason recorded while staying blocked", []string{Blocked}
			moves = append(moves, move)
		}
	}
	return moves
}

// Allowed returns the moves a task can take now (MovesOf): promote and complete wait while open parents remain, and request-changes
// needs a running review attempt (lane is the lane of the task's open run).
func Allowed(task Task, parents int, lane string) []Move {
	var moves []Move
	for _, move := range MovesOf(task) {
		switch {
		case parents > 0 && (move.Verb == "promote" || move.Verb == "complete"):
		case move.Verb == "request-changes" && lane != Review:
		default:
			moves = append(moves, move)
		}
	}
	return moves
}

// Taking returns the move named verb among moves, and whether it is there.
func Taking(moves []Move, verb string) (Move, bool) {
	at := slices.IndexFunc(moves, func(move Move) bool { return move.Verb == verb })
	if at < 0 {
		return Move{}, false
	}
	return moves[at], true
}
