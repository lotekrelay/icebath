package chats

import (
	"context"
	"strings"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

// clipMost is how many bytes go on the clipboard at once. Many terminals drop a clipboard write whose encoded form is longer than about
// 100,000 characters, and say nothing about it.
const clipMost = 74_000

// useCopy is a hook that puts what was said in a conversation on the clipboard, from its first part to its newest.
func useCopy(c *state.Ctx) link.Doing[spot, struct{}] {
	program, words := state.Use(c, app.Current), link.Words(c)
	return link.Do(c, link.Act[spot]{Name: "Copy the conversation", Call: func(ctx context.Context, conn link.Conn, at spot) (link.Outcome, error) {
		got, err := sessionsv1connect.NewSessionServiceClient(conn).Export(ctx, &sessionsv1.ExportRequest{Merged: true, Lineage: true, Capped: true,
			Filter: &sessionsv1.Filter{Profile: at.Profile, Ids: []string{at.ID}, IncludeArchived: true, IncludeHidden: true, IncludeChildren: true, IncludeEmpty: true}})
		if err != nil {
			return link.Outcome{}, err
		}
		text, n := "", 0
		for _, t := range got.GetTranscripts() {
			part, said := written(t)
			text, n = text+part, n+said
		}
		switch {
		case n == 0:
			return link.Outcome{Tone: link.Note, Said: "Nothing was said in this conversation yet, so nothing was copied."}, nil
		case len(text) > clipMost:
			return link.Outcome{Tone: link.Broke, Said: "It is " + words.Size(float64(len(text))) + ", and a terminal copies about " + words.Size(clipMost) + " at most.",
				Next: "Export it to a file with E in the list."}, nil
		}
		if err := program.Clipboard().Write(text); err != nil {
			return link.Outcome{Tone: link.Broke, Said: "This terminal lets no program use the clipboard, so nothing was copied.", Next: "Export it to a file with E in the list.", Err: err}, nil
		}
		return link.Did("Copied " + count(words, n, "message", "messages") + ", " + words.Size(float64(len(text))) + "."), nil
	}})
}

// written returns what a person reads of a transcript as Markdown, and how many messages that is.
func written(t *sessionsv1.Transcript) (string, int) {
	var out strings.Builder
	out.WriteString("# " + named(t.GetSession()) + "\n")
	n := 0
	for _, m := range t.GetMessages() {
		speaker := map[sessionsv1.Role]string{sessionsv1.Role_ROLE_USER: "You", sessionsv1.Role_ROLE_ASSISTANT: "The agent"}[m.GetRole()]
		text := strings.TrimSpace(m.GetText())
		if m.GetShown() != "" && m.GetDisplay() == "" {
			text = strings.TrimSpace(m.GetShown())
		}
		if speaker == "" || text == "" || m.GetRemoved() || m.GetModelOnly() || m.GetSummary() || m.GetDisplay() == "hidden" {
			continue
		}
		out.WriteString("\n**" + speaker + "**\n\n" + text + "\n")
		n++
	}
	return out.String(), n
}
