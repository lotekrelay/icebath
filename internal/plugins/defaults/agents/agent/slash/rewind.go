package slash

import (
	"context"
	"strings"

	"github.com/lotekrelay/icebath/v2/internal/slash"
)

// Handles /rewind: lists user messages, inspects a specific message, rewinds and replaces a message, or branches the session before
// a message and opens the branch in the client. Inspecting a numbered message is read-only and opens the history view at that message.
func (c commands) rewind(ctx context.Context, call *slash.Call) (string, error) {
	said, branch, err := c.agent.Rewind(ctx, call.SessionID, call.Argument)
	switch argument := strings.TrimSpace(call.Argument); {
	case err != nil:
	case branch != "":
		call.Open(slash.OpenView("resume").WithArgument(branch))
	case numbered(argument):
		call.Open(slash.OpenView("history").WithArgument(argument))
	}
	return said, err
}

// Handles /history: lists the user messages sent in the session.
func (c commands) history(ctx context.Context, call *slash.Call) (string, error) {
	return c.agent.History(ctx, call.SessionID)
}

// Handles /replay: shows, lists or loads saved subagent fan-outs. Every form only reads, so each asks for the subagents view on the
// saved fan-outs, narrowed to what /replay was given after the word replay.
func (c commands) replay(ctx context.Context, call *slash.Call) (string, error) {
	said, err := c.agent.Replay(ctx, call.SessionID, call.Argument)
	if err == nil {
		call.Open(slash.OpenView("agents").WithArgument(strings.TrimSpace("replay " + strings.TrimSpace(call.Argument))))
	}
	return said, err
}

// Handles /replay-diff: compares the subagents of two replies.
func (c commands) replayDiff(ctx context.Context, call *slash.Call) (string, error) {
	return c.agent.ReplayDiff(ctx, call.SessionID, call.Argument)
}

// Handles /image: stages a file from the server's computer for the next message.
func (c commands) image(ctx context.Context, call *slash.Call) (string, error) {
	return c.agent.Image(ctx, call.SessionID, call.Argument)
}

// Handles /delete: deletes the session after the person confirms it. The session's watchers move to the one that takes its place with
// the renewed event, as after /new.
func (c commands) deleteSession(ctx context.Context, call *slash.Call) (string, error) {
	said, _, err := c.agent.DeleteSession(ctx, call.SessionID)
	return said, err
}
