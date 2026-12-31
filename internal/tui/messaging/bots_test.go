package messaging_test

import (
	"slices"
	"testing"

	"github.com/lotekrelay/matrix/style"

	botsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/bots/v1/botsv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
)

func bot(t *testing.T, conn link.Conn, handle string) *botsv1.Bot {
	t.Helper()
	for _, b := range ask(t, botsv1connect.NewBotsServiceClient(conn).Roster, &botsv1.RosterRequest{}).GetBots() {
		if b.GetHandle() == handle {
			return b
		}
	}
	return nil
}

// TestABotIsMadeAndMessaged makes a profile a bot, writes to it and reads the answer, sees a message that fails and sends it again, changes
// its title, and takes the bot away.
func TestABotIsMadeAndMessaged(t *testing.T) {
	sizes(t, func(t *testing.T, name string, size style.Size) {
		m := harness.NewModel(t)
		r := start(t, harness.Options{Size: size, Prepare: func(_ string, conn link.Conn) {
			m.Connect(t, conn)
			profiles(t, conn, "reviewer")
			if bot(t, conn, "reviewer") != nil {
				ask(t, botsv1connect.NewBotsServiceClient(conn).Remove, &botsv1.RemoveRequest{Bot: "reviewer"})
			}
		}})
		m.On("Review this", harness.Say{Text: hostile})
		r.Go("Bots")
		r.See("Add a bot")
		can(r, "Add a bot", "n")
		r.See("A bot is a profile")
		r.Keys("space", "down", "enter")
		r.See("reviewer")
		r.TabTo("textbox", "Title")
		r.Type("Second pair of eyes")
		r.Shot("bots-new-" + name)
		r.Keys("enter")
		r.Until("the bot", func() bool { return bot(t, r.Conn, "reviewer").GetTitle() == "Second pair of eyes" })
		r.See("@reviewer")
		pick(r, "reviewer")
		if name == "small" {
			r.Keys("enter")
			r.See("Second pair of eyes")
		}
		r.Shot("bots-" + name)
		can(r, "Messages", "m")
		r.See("Nobody messaged @reviewer yet.")
		r.Type("Review this please")
		r.Keys("enter")
		harmless(t, r)
		r.See("answered")
		r.Shot("bot-messages-" + name)
		m.On("break now", harness.Say{Fail: 401})
		r.Type("break now")
		r.Keys("enter")
		r.See("failed")
		press(r, "Send it again")
		service := botsv1connect.NewBotsServiceClient(r.Conn)
		r.Until("the message sent again", func() bool {
			n := 0
			for _, one := range ask(t, service.Messages, &botsv1.MessagesRequest{Bot: "reviewer"}).GetMessages() {
				if one.GetText() == "break now" {
					n++
				}
			}
			return n == 2
		})
		press(r, "Everything about it")
		r.See("Message ID")
		r.Shot("bot-message-" + name)
		r.Keys("esc")
		r.Gone("Message ID")
		r.Keys("esc")
		can(r, "Change its title", "t")
		r.See("The title of @reviewer")
		fill(r, "Title", "Reviewer")
		r.Keys("enter")
		r.Until("the new title", func() bool { return bot(t, r.Conn, "reviewer").GetTitle() == "Reviewer" })
		r.Gone("The title of @reviewer")
		can(r, "Remove the bot", "x")
		r.See("Remove @reviewer?")
		r.Keys("y")
		r.Until("no bot", func() bool { return bot(t, r.Conn, "reviewer") == nil })
		if !slices.ContainsFunc(ask(t, profilev1connect.NewProfileServiceClient(r.Conn).List, &profilev1.ListRequest{}).GetProfiles(), func(p *profilev1.Profile) bool { return p.GetName() == "reviewer" }) {
			t.Fatal("Removing the bot took its profile.")
		}
	})
}
