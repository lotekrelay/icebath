package chats

import (
	"context"
	"crypto/rand"
	"time"

	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat/thread"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// lost is the line about the replies the server lost when it stopped. The conversation takes no message until the person settles them.
var lost = component.View(func(c *state.Ctx) element.Node {
	chat, l, words := state.Use(c, thread.Current), state.Use(c, link.Current), link.Words(c)
	connected := state.Use(c, l.Server()).Connected
	read := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Admission, error) {
		if chat.ID == "" {
			return nil, nil
		}
		all, err := sessionsv1connect.NewSessionServiceClient(conn).Lost(ctx, &sessionsv1.LostRequest{Session: chat.ID, Profile: chat.Profile})
		return all.GetAdmissions(), err
	}, chat.ID, chat.Profile, chat.Busy()).On(c, link.TopicSessions)
	drop := link.Do(c, link.Act[spot]{Name: "Discard the lost reply", Done: func(spot, link.Outcome) { read.Reload() }, Call: func(ctx context.Context, conn link.Conn, at spot) (link.Outcome, error) {
		_, err := sessionsv1connect.NewSessionServiceClient(conn).Discard(ctx, &sessionsv1.DiscardRequest{Session: at.ID, Profile: at.Profile, RequestId: rand.Text()})
		return link.Outcome{}, err
	}})
	all, _ := read.Value()
	if err := read.Err(); err != nil && connected && !chat.Busy() {
		return component.Row(component.Props{Key: "lost", ColumnGap: 2, FlexWrap: style.On, Role: "alert"},
			ui.Status(ui.Failed, "Whether a reply was lost could not be read. "+link.Sentence(err)), ui.Button(ui.Can("Try again", "", read.Reload), false))
	}
	if len(all) == 0 || chat.Busy() {
		return nil
	}
	newest := all[len(all)-1]
	said := "The reply to \"" + oneLine(newest.GetText()) + "\" was interrupted " + stopped(words, newest) + "."
	if len(all) > 1 {
		said = words.Number(len(all)) + " replies were interrupted. The last one was to \"" + oneLine(newest.GetText()) + "\" " + stopped(words, newest) + "."
	}
	resume := ui.Can("Continue", "", func() { chat.Say("/continue") })
	resume.Description = "The agent goes on with the reply from where it stopped"
	discard := ui.Do("Discard", "", drop, spot{chat.Profile, chat.ID})
	discard.Description = "The reply stays unfinished, and the conversation takes new messages"
	// The buttons follow the sentence, and stand under it where the line has no room for both.
	return component.Row(component.Props{Key: "lost", Gap: 1, Role: "status", Label: said}, ui.Mark(ui.Attention),
		component.Row(ui.Filling(component.Props{ColumnGap: 2, FlexWrap: style.On}), component.Text(said, style.Style{TextWrap: style.WrapTruncate, MaxHeight: 2}), ui.Buttons(false, resume, discard)))
})

// stopped says when a reply was interrupted: when it began, which is all the server knows.
func stopped(words *lang.Language, a *sessionsv1.Admission) string {
	started := a.GetStarted()
	if started == nil {
		started = a.GetCreated()
	}
	at := started.AsTime().Local()
	if sameDay(at, time.Now()) {
		return "after it began at " + words.Clock(at)
	}
	return "after it began on " + words.When(at)
}
