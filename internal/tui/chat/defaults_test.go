package chat_test

import (
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/chat"
	"github.com/lotekrelay/icebath/v3/internal/tui/chat/speak"
	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

// TestSettingsOfChat reaches the settings behind conversations the ways a person does: from the menu of the conversation, by a link to one
// of them, and from the search of the page that holds every other setting. Each opens in the panel, and a change is what the server reports.
func TestSettingsOfChat(t *testing.T) {
	for name, o := range sizes {
		t.Run(name, func(t *testing.T) {
			var nav shell.Nav
			general := component.New(func(c *state.Ctx, v shell.Visit) element.Node {
				nav = state.Use(c, shell.Current)
				return settingsform.Everything("general", v)
			})
			o.Places = []shell.Place{chat.Place(speak.Sound{}), {ID: "settings", Title: "Settings", Letter: "g", Pages: []shell.Page{{ID: "general", Title: "General", Areas: []string{"*"},
				View: func(v shell.Visit) element.Node { return general(v) }}}}}
			model := harness.NewModel(t) // Without one the steps of setup have the keyboard.
			o.Prepare = func(_ string, conn link.Conn) { model.Connect(t, conn) }
			r := harness.Start(t, o)
			header := func() string { return strings.SplitN(r.Text(), "\n", 2)[0] }
			holds := func(key string) *configv1.Setting {
				got, err := configv1connect.NewConfigServiceClient(r.Conn).Get(background(t), &configv1.GetRequest{Key: key})
				if err != nil {
					t.Fatal(err)
				}
				return got.GetSetting()
			}

			// From the menu: turn a switch and read it back.
			inField(r)
			r.Keys("alt+o")
			r.Until("the menu", func() bool { return r.Focus() != "textbox Message" })
			r.Type("Chat settings")
			r.Until("its line", func() bool { return strings.Count(r.Text(), "Chat settings") >= 2 })
			r.Keys("enter")
			r.Until("the panel", func() bool { return strings.Contains(header(), "Chat settings") && r.Shows("Session retention") })
			r.Shot("defaults-" + name)
			before := holds("sessions.show_subagents").String()
			r.Keys("/")
			r.Type("Show subagents")
			r.Until("the setting alone", func() bool { return !r.Shows("Session retention") })
			r.Keys("enter", "space")
			r.Until("the server to hold the change", func() bool { return holds("sessions.show_subagents").String() != before })
			for i := 0; strings.Contains(header(), "Chat settings") || r.Focus() != "textbox Message"; i++ {
				if i > 6 {
					t.Fatalf("Esc does not lead back to the message:\n%s", r.Text())
				}
				r.Keys("esc")
				r.Advance(200 * time.Millisecond)
			}

			// By a link to one of them.
			r.Go("General")
			r.See("General")
			r.Until("the page", func() bool { return nav.Behind() != "" })
			r.Act(func() {
				if !nav.Setting("sessions.retention_days") {
					t.Error("No page answers for the setting.")
				}
			})
			r.Until("the setting in Chat", func() bool {
				return strings.HasPrefix(strings.TrimSpace(header()), "ice┃bath") && r.Shows("Session retention") && !strings.Contains(header(), "General")
			})
			r.Shot("defaults-asked-" + name)

			// From the search of every setting.
			r.Go("General")
			r.Until("the keyboard on the page", func() bool { return strings.Contains(header(), "General") && r.Focus() != "nothing" })
			r.Keys("/")
			r.Type("Reply concurrency")
			r.See("Reply concurrency")
			r.Shot("defaults-search-" + name)
			r.Keys("enter")
			r.Until("the setting in Chat", func() bool { return !strings.Contains(header(), "General") && r.Shows("Reply concurrency") })

			// One key of a section that lives on another page.
			r.Act(func() { nav.Setting("agent.busy_input_mode") })
			r.Until("the setting in Chat", func() bool { return !strings.Contains(header(), "General") && r.Shows("Messages while busy") })
		})
	}
}

// TestDefaultsAndPanelsAgree changes a default in the panel of settings and looks at the panel and the row that show it, and changes what
// one conversation does and sees the default stay.
func TestDefaultsAndPanelsAgree(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, model, harness.Options{})
	hold := make(chan struct{})
	model.On("go on", harness.Say{Text: "Done.", Until: hold})
	say(r, "hello")
	r.See("Understood.")
	idle(r)
	configs := configv1connect.NewConfigServiceClient(r.Conn)
	holds := func(key string) *configv1.Setting {
		got, err := configs.Get(background(t), &configv1.GetRequest{Key: key})
		if err != nil {
			t.Fatal(err)
		}
		return got.GetSetting()
	}
	panel := func(name string) {
		t.Helper()
		inField(r)
		r.Keys("alt+o")
		r.Until("the menu", func() bool { return r.Focus() != "textbox Message" })
		r.Type(name)
		r.Until("its line", func() bool { return strings.Count(r.Text(), name) >= 2 })
		r.Keys("enter")
		r.Until("the panel "+name, func() bool { return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], "/ "+name) })
	}
	leave := func() {
		t.Helper()
		for range 8 {
			if r.Focus() == "textbox Message" {
				return
			}
			r.Keys("esc")
			r.Advance(200 * time.Millisecond)
		}
		t.Fatalf("Esc does not lead back to the message:\n%s", r.Text())
	}

	// The threshold of the summary, set in the settings and shown by the Context panel.
	panel("Context")
	r.See("(75%)")
	leave()
	panel("Chat settings")
	r.Until("the settings", func() bool { return r.Focus() != "nothing" && r.Shows("Session retention") })
	r.Keys("/")
	r.Type("context.compression.threshold")
	r.See("Start at")
	r.Shot("defaults-threshold")
	r.Keys("enter", "enter")
	r.Until("the editor of the setting", func() bool {
		return strings.HasPrefix(r.Focus(), "textbox") || strings.HasPrefix(r.Focus(), "spinbutton")
	})
	r.See("Esc goes back to Chat settings")
	r.Keys("end", "backspace", "backspace", "backspace")
	r.Type("85") // The server starts at 75% or later in a window of this size.
	r.Keys("enter")
	r.Until("the server to hold the threshold", func() bool {
		return strings.Contains(holds("context.compression.threshold").String(), "85")
	})
	leave()
	panel("Context")
	r.See("(85%)")
	leave()

	// What Enter does while a reply runs, by default and for this conversation.
	say(r, "go on")
	r.See("Enter stops the reply and sends")
	if _, err := configs.Set(background(t), &configv1.SetRequest{Key: "agent.busy_input_mode", Value: "queue", Consented: true}); err != nil {
		t.Fatal(err)
	}
	r.See("Enter queues it")
	say(r, "/busy steer")
	r.See("Enter steers the reply")
	if got := holds("agent.busy_input_mode").String(); !strings.Contains(got, "queue") {
		t.Fatalf("The default changed with the conversation: %s", got)
	}
	close(hold)
}
