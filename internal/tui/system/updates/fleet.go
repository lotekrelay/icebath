package updates

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"time"

	updatev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/update/v1/updatev1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// readEvery is how often the page reads the running processes again, which no stream sends.
const readEvery = 5 * time.Second

// fleet lists every icebath process on the server's computer with the build it runs, and restarts them.
var fleet = component.New(func(c *state.Ctx, s shared) element.Node {
	words := link.Words(c)
	waiting, wait := state.UseState[*updatev1.RestartServerResponse](c, nil)
	live := link.Load(c, func(ctx context.Context, conn link.Conn) (*updatev1.FleetResponse, error) {
		return updatev1connect.NewUpdateServiceClient(conn).Fleet(ctx, &updatev1.FleetRequest{})
	})
	state.UseInterval(c, readEvery, live.Reload)
	again := link.Do(c, link.Act[updatev1.ServerRestart]{Name: "Restart this server", Inline: true,
		Ask: func(how updatev1.ServerRestart) *link.Question {
			switch how {
			case updatev1.ServerRestart_SERVER_RESTART_WHEN_IDLE:
				return &link.Question{Title: "Restart this server when it is idle?", Yes: "Restart it",
					Text: "It serves normally until the replies, runs and background work in progress finish, and restarts then."}
			case updatev1.ServerRestart_SERVER_RESTART_NOW:
				return &link.Question{Title: "Restart this server now?", Yes: "Restart now", Danger: true, Text: "The work in progress stops: replies, runs and background work."}
			}
			return nil
		},
		Call: func(ctx context.Context, conn link.Conn, how updatev1.ServerRestart) (link.Outcome, error) {
			done, err := updatev1connect.NewUpdateServiceClient(conn).RestartServer(ctx, &updatev1.RestartServerRequest{How: how, RequestId: rand.Text()})
			if err != nil {
				return link.Outcome{}, err
			}
			wait(nil)
			if done.GetWaiting() {
				wait(done)
			}
			return link.Outcome{Tone: link.Note, Said: done.GetSaid()}, nil
		}})
	commands := []ui.Command{
		ui.Do("Restart the outdated ones", "o", s.restart, struct{}{}),
		ui.Do("Restart this server", "t", again, updatev1.ServerRestart_SERVER_RESTART_WHEN_IDLE),
		ui.Do("Restart it now", "shift+t", again, updatev1.ServerRestart_SERVER_RESTART_NOW),
		ui.Do("Cancel a restart", "x", again, updatev1.ServerRestart_SERVER_RESTART_CANCEL),
	}
	held := ui.Outcome(again)
	if waiting != nil {
		held = ui.Status(ui.Working, waiting.GetSaid()+"\nThe restart waits for "+cmp.Or(waiting.GetWaitsFor(), "the work in progress")+".")
	}
	return ui.Page([]element.Node{ui.Buttons(false, commands...)}, held, ui.Outcome(s.restart), ui.Show(live, func(f *updatev1.FleetResponse) element.Node {
		disk := ui.Quiet("Installed on disk: " + build(f.GetInstalled()))
		if f.GetInstalled() == nil {
			disk = ui.Status(ui.Attention, "The installed program cannot be read, so whether these run an older build is not known.")
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), component.Row(component.Props{FlexShrink: style.Off}, disk), ui.Browse(ui.Browser[*updatev1.Member]{
			Label: "Processes", Items: f.GetMembers(), Page: commands, Key: func(m *updatev1.Member) string { return fmt.Sprint(m.GetPid(), m.GetSince().AsTime().Unix()) },
			Row: func(m *updatev1.Member) ui.Row {
				at, word := stands(m)
				if f.GetInstalled() == nil && m.GetState() == "current" {
					at, word = ui.Plain, "build not compared"
				}
				return ui.Row{State: at, Name: member(m), About: m.GetBuild().GetShown() + ", profile " + m.GetProfile(), Status: word}
			},
			Detail: func(m *updatev1.Member) element.Node {
				facts := []ui.Fact{{Label: "Build", Value: build(m.GetBuild())}, {Label: "Kind", Value: purpose(m.GetPurpose())}, {Label: "Profile", Value: m.GetProfile()},
					{Label: "Started by", Value: cmp.Or(m.GetSupervisor(), "Hand, so nothing starts it again")}, {Label: "Process", Value: fmt.Sprint(m.GetPid())}, {Label: "Program", Value: safetext.CleanText(m.GetProgram())}}
				if m.GetPurpose() == "embedded" && m.GetSupervisor() == "" {
					facts[3].Value = "The program it runs in"
				}
				if m.GetSince() != nil {
					facts = append(facts, ui.Fact{Label: "Runs since", Value: words.When(m.GetSince().AsTime().Local())})
				}
				return ui.Sheet(facts...)
			},
			Empty: ui.Empty("No icebath process", "The server found no running icebath process, not even itself.", ui.Can("Look again", "", live.Reload)),
		}))
	}))
})

func member(m *updatev1.Member) string {
	if m.GetSelf() {
		return "This server"
	}
	return fmt.Sprintf("%s %d", map[string]string{"server": "Server", "embedded": "Program"}[m.GetPurpose()], m.GetPid())
}

func stands(m *updatev1.Member) (ui.State, string) {
	switch m.GetState() {
	case "current":
		return ui.Good, "installed build"
	case "stale":
		return ui.Attention, "older build"
	case "external":
		return ui.Off, "another installation"
	}
	return ui.Plain, m.GetState()
}
