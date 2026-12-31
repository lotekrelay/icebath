package settingsform_test

import (
	"cmp"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settingsform"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

func TestMain(m *testing.M) { harness.Main(m) }

// tabbed is a page as the package comment shows it: something of its own, and its settings as the last tab.
var tabbed = component.New(func(c *state.Ctx, v shell.Visit) element.Node {
	at, show := state.UseState(c, "own")
	shell.UseVisit(c, v, func(v shell.Visit) {
		if settingsform.Asked(v) {
			show(settingsform.ID)
		}
	})
	return ui.Parts("Agent", state.Bind(at, show), ui.Part{ID: "own", Label: "Own", Content: ui.Quiet("What the page itself shows.")}, settingsform.Part("agent", v))
})

func places() []shell.Place {
	return []shell.Place{{ID: "settings", Title: "Settings", Letter: "e", Pages: []shell.Page{
		{ID: "general", Title: "General", Areas: []string{"*"}, View: func(v shell.Visit) element.Node { return settingsform.Everything("general", v) }},
		{ID: "agent", Title: "Agent", Areas: []string{"agent", "delegation"}, View: func(v shell.Visit) element.Node { return tabbed(v) }},
		// A page that has one key and one sub-section of a section another page has.
		{ID: "talk", Title: "Talk", Areas: []string{"agent.busy_input_mode", "agent.prompt"}, View: func(v shell.Visit) element.Node { return settingsform.Tab("talk", v) }},
	}}}
}

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = places()
	r := harness.Start(t, o)
	r.See("Filter ")
	return r
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// setting returns a setting as the server has it now.
func setting(t *testing.T, conn link.Conn, key string) *configv1.Setting {
	t.Helper()
	got, err := configv1connect.NewConfigServiceClient(conn).Get(background(t), &configv1.GetRequest{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSetting()
}

// set changes a setting as another client does.
func set(t *testing.T, conn link.Conn, key, value string) {
	t.Helper()
	if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: key, Value: value, Consented: true}); err != nil {
		t.Fatal(err)
	}
}

// find filters the list to one setting by its key and puts the keyboard on it.
func find(r *harness.Rig, key, title string) {
	r.T.Helper()
	r.Keys("/", "end", "ctrl+u")
	r.Type(key)
	r.Until("the setting "+title, func() bool {
		hosts := r.Find(utility.Query{Role: "option"})
		return len(hosts) > 0 && strings.HasPrefix(hosts[0].Label(), title)
	})
	r.Keys("down")
	has(r, "listbox")
	r.Keys("home")
}

// holds waits until the server has a value for a setting.
func holds(r *harness.Rig, key, want string) {
	r.T.Helper()
	r.Until("the server to hold "+key+" = "+want, func() bool { return setting(r.T, r.Conn, key).GetValue() == want })
}

// has waits until a control with a role has the keyboard.
func has(r *harness.Rig, role string) {
	r.T.Helper()
	r.Until("a "+role+" to have the keyboard, not "+r.Focus(), func() bool { return strings.HasPrefix(r.Focus(), role) })
}

// sizes runs a test in a wide and in a small window.
func sizes(t *testing.T, run func(t *testing.T, r *harness.Rig, size string)) {
	for size, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(size, func(t *testing.T) { run(t, start(t, o), size) })
	}
}

func TestEveryShape(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		// A switch, from its editor. TestASearchChangesNothing has the one in the list.
		find(r, "widgets.weather.enabled", "Weather")
		r.Keys("enter")
		has(r, "switch")
		r.Keys("space")
		holds(r, "widgets.weather.enabled", "true")
		r.Keys("space")
		holds(r, "widgets.weather.enabled", "false")
		r.Keys("/") // The search is a key away from the editor too, also where the setting hides it.
		has(r, "searchbox")
		if size == "small" {
			r.Keys("esc", "esc") // Out of the search, then back to the setting it came from.
			r.See("Fetch weather from Open-Meteo")
			r.Keys("esc")
		} else {
			r.Keys("down")
		}

		// Text.
		find(r, "api.model_name", "Model name")
		r.Keys("enter")
		r.Type("house model")
		r.Shot("text-" + size)
		r.Keys("enter")
		holds(r, "api.model_name", "house model")
		r.Keys("esc")

		// A duration: the server refuses one out of bounds, the text stays, and a good one saves.
		find(r, "widgets.weather.refresh", "Weather refresh")
		r.Keys("enter", "end", "ctrl+u")
		r.Type("1")
		r.Keys("enter")
		r.See("Weather refresh takes at least 5m.")
		r.Shot("refused-" + size)
		if at := r.Focus(); !strings.HasPrefix(at, "textbox") {
			t.Fatalf("The field should keep the keyboard, not %s.", at)
		}
		r.Type("h")
		r.Keys("enter")
		holds(r, "widgets.weather.refresh", "60")
		r.Keys("esc")

		// A number.
		find(r, "api.max_concurrent_runs", "Concurrent requests")
		r.Keys("enter", "end", "ctrl+u")
		r.Type("7")
		r.Keys("enter")
		holds(r, "api.max_concurrent_runs", "7")
		r.Keys("esc")

		// One of several choices.
		find(r, "approvals.mode", "Mode")
		r.Keys("enter")
		has(r, "combobox")
		r.Keys("enter")
		r.See("Skip approval requests")
		r.Shot("choice-" + size)
		r.Keys("home", "enter")
		holds(r, "approvals.mode", "manual")
		r.Keys("esc")

		// A choice out of many.
		find(r, "general.timezone", "Time zone")
		r.Keys("enter")
		has(r, "combobox")
		r.Keys("enter")
		r.Type("Asia/Tok")
		r.See("Asia/Tokyo")
		r.Keys("enter")
		holds(r, "general.timezone", "Asia/Tokyo")
	})
}

// lists waits until the server has these items in a list.
func lists(r *harness.Rig, key string, want ...string) {
	r.T.Helper()
	r.Until("the server to list "+strings.Join(want, ", ")+" in "+key, func() bool {
		return slices.Equal(icebath.ValueList(setting(r.T, r.Conn, key).GetValue()), want)
	})
}

// table returns the entries of a table as the server has them now.
func table(r *harness.Rig, key string) map[string]any {
	r.T.Helper()
	value, err := icebath.DecodeValue(setting(r.T, r.Conn, key).GetValue())
	if err != nil {
		r.T.Fatal(err)
	}
	all, _ := value.(map[string]any)
	return all
}

// agree answers the server's question about a setting with yes.
func agree(r *harness.Rig, key string) {
	r.T.Helper()
	r.See(setting(r.T, r.Conn, key).GetConsent()[:24])
	r.Keys("y")
}

func TestLists(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		// A list of text: add two, change one, take one out.
		find(r, "approvals.deny", "Blocked")
		r.Keys("enter")
		has(r, "textbox")
		r.Type("rm -rf *")
		r.Keys("enter")
		lists(r, "approvals.deny", "rm -rf *")
		r.Type("curl *")
		r.Keys("enter")
		lists(r, "approvals.deny", "rm -rf *", "curl *")
		r.TabTo("listbox", "Blocked items")
		r.Keys("home", "enter")
		r.See("Save Enter")
		has(r, "textbox")
		r.See("Change " + setting(t, r.Conn, "approvals.deny").GetEntry().GetNoun() + " 1")
		r.Shot("list-" + size)
		r.Keys("end")
		r.Type("/x")
		r.Keys("enter")
		agree(r, "approvals.deny") // What it blocked before is blocked no more.
		lists(r, "approvals.deny", "rm -rf */x", "curl *")
		r.TabTo("listbox", "Blocked items")
		r.Keys("home", "delete")
		agree(r, "approvals.deny")
		lists(r, "approvals.deny", "curl *")
		r.Keys("esc")

		// Several of the choices the server lists.
		before := icebath.ValueList(setting(t, r.Conn, "backup.skip").GetValue())
		find(r, "backup.skip", "Excluded files")
		r.Keys("enter")
		has(r, "combobox")
		r.Until("the choices", func() bool { r.Keys("enter"); return r.Shows("Filter") && !r.Shows("Filter 3") })
		r.Shot("several-" + size)
		r.Keys("enter")
		r.Until("one more choice", func() bool {
			return len(icebath.ValueList(setting(t, r.Conn, "backup.skip").GetValue())) == len(before)+1
		})
		r.Keys("esc")

		// The order of a list that has one.
		order := icebath.ValueList(setting(t, r.Conn, "widgets.ticker.sources").GetValue())
		find(r, "widgets.ticker.sources", "Ticker sources")
		r.Keys("enter")
		has(r, "combobox")
		r.TabTo("listbox", "Ticker sources items")
		r.Keys("home", "shift+down")
		order[0], order[1] = order[1], order[0]
		lists(r, "widgets.ticker.sources", order...)
		r.Shot("ordered-" + size)
	})
}

// TestListsNameTheirItems opens a list of typed text for each word the server has for an item, and for a list without one, and changes the
// first item. The field says what it changes in the server's word.
func TestListsNameTheirItems(t *testing.T) {
	r := start(t, harness.Options{})
	settings := configv1connect.NewConfigServiceClient(r.Conn)
	all, err := settings.List(background(t), &configv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, x := range all.GetSettings() {
		noun := cmp.Or(x.GetEntry().GetNoun(), "item")
		if x.GetKind() != configv1.Kind_KIND_LIST || seen[noun] || x.GetSecret() || x.GetInternal() || x.GetCustom() || x.GetLocked() != "" || x.GetEntryOf() != "" || x.GetCoveredBy() != "" ||
			x.GetPicks() != "" || len(x.GetOptions()) > 0 || len(x.GetNames()) > 0 || strings.HasPrefix(x.GetKey(), "agent.") || strings.HasPrefix(x.GetKey(), "delegation.") {
			continue
		}
		first := append(icebath.ValueList(x.GetValue()), "")[0]
		for _, value := range []string{"alpha", "/alpha", "https://alpha.example", "alpha.example", "10.0.0.0/8", "42", "alpha=beta"} {
			if first != "" {
				break
			}
			if saved, err := settings.Set(background(t), &configv1.SetRequest{Key: x.GetKey(), Value: "['" + value + "']", Consented: true}); err == nil {
				first = append(icebath.ValueList(saved.GetSettings()[0].GetValue()), "")[0]
			}
		}
		if first == "" {
			t.Logf("%s takes none of the words of this test.", x.GetKey())
			continue
		}
		seen[noun] = true
		find(r, x.GetKey(), x.GetTitle())
		r.Keys("enter")
		has(r, "textbox")
		r.Until("the page to hear of "+first, func() bool {
			return slices.ContainsFunc(r.Find(utility.Query{Role: "listbox"}), func(h *element.Host) bool { return h.Label() == x.GetTitle()+" items" })
		})
		r.TabTo("listbox", x.GetTitle()+" items")
		r.Keys("home", "enter")
		has(r, "textbox")
		r.See("Change " + noun + " 1")
		r.Keys("esc", "esc")
		has(r, "listbox Settings")
	}
	t.Logf("Words for an item: %v", slices.Sorted(maps.Keys(seen)))
	if len(seen) < 5 || !seen["item"] {
		t.Fatalf("The server has too few kinds of lists for this test: %v", seen)
	}
}

func TestTables(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		find(r, "peers.list", "Connections")
		r.Keys("enter")
		has(r, "button")
		r.Keys("enter")
		r.See("Remote icebath server URL.")
		r.Type("home")
		r.Keys("tab")
		r.Type("not an address")
		r.Keys("enter")
		r.Until("the refusal", func() bool { return r.Shows("must start with") })
		r.Shot("entry-refused-" + size)
		if len(table(r, "peers.list")) != 0 {
			t.Fatal("The server took a refused entry.")
		}
		r.Keys("end", "ctrl+u")
		r.Type("http://127.0.0.1:1")
		r.Keys("enter")
		r.Until("the entry", func() bool { return len(table(r, "peers.list")) == 1 })
		r.Gone("Remote icebath server URL.")
		has(r, "listbox Connections entries")

		// A name that is taken is refused on its field.
		r.TabTo("button", "New peer")
		r.Keys("enter")
		r.See("Remote icebath server URL.")
		r.Type("home")
		r.Keys("tab")
		r.Type("http://127.0.0.1:2")
		r.Keys("enter")
		r.See("already holds a peer named home")
		r.Keys("esc")
		r.Gone("Remote icebath server URL.")

		// The fields of an entry are a form of their own.
		r.TabTo("listbox", "Connections entries")
		r.Shot("table-" + size)
		r.Keys("enter")
		r.See("/ home")
		has(r, "listbox home")
		r.Keys("end", "enter")
		has(r, "textbox")
		r.Type("my other one")
		r.Shot("field-" + size)
		r.Keys("enter")
		r.Until("the note", func() bool {
			home, _ := table(r, "peers.list")["home"].(map[string]any)
			return home["note"] == "my other one"
		})
		r.Keys("esc")
		has(r, "listbox home")
		r.Shot("entry-" + size)

		// Rename keeps what it holds.
		r.Keys("e")
		r.See("Rename home")
		r.Keys("end", "ctrl+u")
		r.Type("cabin")
		r.Keys("enter")
		r.Until("the new name", func() bool {
			cabin, _ := table(r, "peers.list")["cabin"].(map[string]any)
			return cabin["note"] == "my other one" && len(table(r, "peers.list")) == 1
		})
		r.Gone("Rename home")

		// Removing asks first.
		if size == "small" {
			r.TabTo("listbox", "Connections entries")
		} else {
			r.Keys("enter")
			r.TabTo("listbox", "Connections entries")
		}
		r.Until("the renamed entry", func() bool { return r.Shows("cabin") })
		r.Keys("enter")
		r.See("/ cabin")
		r.Keys("x")
		r.See("Remove cabin?")
		r.Shot("remove-" + size)
		r.Keys("esc")
		r.Gone("Remove cabin?")
		if len(table(r, "peers.list")) != 1 {
			t.Fatal("The entry went although the person said no.")
		}
		r.Keys("x")
		r.See("Remove cabin?")
		r.Keys("y")
		r.Until("the table to be empty", func() bool { return len(table(r, "peers.list")) == 0 })
	})
}

func TestSecretNeverShows(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		const first, second = "hunter22222", "correct-horse-battery"
		find(r, "server.token", "Password")
		r.Keys("enter")
		has(r, "textbox")
		for _, value := range []string{first, second} {
			r.Type(value)
			if r.Shows(value) {
				t.Fatal("The secret shows as it is typed.")
			}
			r.Keys("enter")
			r.See("Saved key in")
			r.Until("the server to hold "+value, func() bool {
				got, err := configv1connect.NewConfigServiceClient(r.Conn).Value(background(t), &configv1.ValueRequest{Key: "server.token", Raw: true})
				return err == nil && got.GetJson() == `"`+value+`"`
			})
			r.Until("the field to be empty", func() bool { return r.Shows("Type a new value to replace it") })
			if r.Shows(value) || r.Shows("ICEBATH_SECRET_SERVER_TOKEN_") && !r.Shows("Saved key in") {
				t.Fatalf("The secret shows:\n%s", r.Text())
			}
		}
		r.Shot("secret-" + size)
		r.TabTo("button", "Remove the saved value")
		r.Keys("enter")
		r.See("Remove Password?")
		r.Keys("y")
		r.Until("the secret to go", func() bool { return icebath.ValueText(setting(t, r.Conn, "server.token").GetValue()) == "" })
	})
}

func TestResetAndConsent(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		set(t, r.Conn, "api.model_name", `"other"`)
		find(r, "api.model_name", "Model name")
		r.See("changed")
		r.Keys("enter")
		has(r, "textbox")
		r.TabTo("button", "Back to the default")
		r.Keys("enter")
		r.Until("the default", func() bool { return !setting(t, r.Conn, "api.model_name").GetChanged() })
		r.Keys("esc")
		if size == "small" {
			has(r, "listbox")
		}

		// The server's own words, and nothing happens on no.
		want := setting(t, r.Conn, "relay.enabled").GetConsent()
		find(r, "relay.enabled", "Enabled")
		r.Keys("enter")
		has(r, "switch")
		r.Keys("space")
		r.See(want[:24])
		r.See("Turn on: Relay, Enabled?")
		r.Shot("consent-" + size)
		r.Keys("esc")
		r.Gone(want[:24])
		if setting(t, r.Conn, "relay.enabled").GetValue() != "false" {
			t.Fatal("The server turned it on although the person said no.")
		}
		r.Keys("space")
		r.See(want[:24])
		r.Keys("y")
		holds(r, "relay.enabled", "true")
		r.Keys("space")
		holds(r, "relay.enabled", "false")
	})
}

func TestChangesElsewhere(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		find(r, "api.model_name", "Model name")
		r.Keys("enter")
		has(r, "textbox")
		r.Type("half a na")
		set(t, r.Conn, "api.model_name", `"theirs"`)
		set(t, r.Conn, "api.max_concurrent_runs", "3")
		r.See("The setting changed elsewhere while you typed.")
		r.See("It is theirs now.")
		r.Shot("elsewhere-" + size)
		has(r, "textbox")
		r.Type("me")
		r.Keys("enter")
		holds(r, "api.model_name", "half a name")
		r.Keys("esc")
		find(r, "api.max_concurrent_runs", "Concurrent requests")
		r.See("3 requests")
	})
}

func TestDraftsStay(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		find(r, "api.model_name", "Model name")
		r.Keys("enter")
		has(r, "textbox")
		r.Type("not saved yet")
		r.Go("Agent")
		r.See("What the page itself shows.")
		r.Keys("esc")
		r.See("not saved yet")
		has(r, "textbox")
		r.Keys("esc")
		r.Gone("not saved yet")
		if got := setting(t, r.Conn, "api.model_name"); got.GetChanged() {
			t.Fatalf("The draft was saved as %s.", got.GetValue())
		}
	})
}

func TestSearchOpensOtherPages(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		header := func() string { return strings.SplitN(r.Text(), "\n", 2)[0] }

		// Words that no page has: the list says so, and Enter does nothing.
		r.Keys("/")
		r.Type("zzqqxx")
		r.Keys("enter")
		r.See("No setting on any page holds these words.")
		r.Shot("search-none-" + size)
		r.Keys("enter")
		if at := r.Focus(); !strings.HasPrefix(at, "searchbox") || !strings.Contains(header(), "General") {
			t.Fatalf("Enter on no match went to %s:\n%s", at, r.Text())
		}

		// Words that this page and another have: Enter opens the first, which is here.
		r.Keys("end", "ctrl+u")
		r.Type("concurrent")
		r.See("Concurrent requests")
		r.Keys("enter")
		has(r, "textbox")
		r.See("api.max_concurrent_runs")
		r.Keys("esc")
		if size == "small" {
			has(r, "listbox")
		}

		// The title of a setting of another page comes before a setting here that only mentions the words.
		r.Keys("/", "end", "ctrl+u")
		r.Type("max steps")
		r.Until("the best match first", func() bool {
			hosts := r.Find(utility.Query{Role: "option"})
			return len(hosts) > 1 && hosts[0].Label() == "Max steps"
		})
		r.Shot("search-best-" + size)
		r.Keys("down")

		// Words that only another page has: Enter at once, without an arrow, lands there with the setting open.
		r.Keys("/", "end", "ctrl+u")
		r.Type("agent.max_turns")
		r.Keys("enter")
		r.See("Maximum model calls per reply.")
		has(r, "textbox")
		r.Until("the page that owns it", func() bool { return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], "Agent") })
		r.Shot("opened-" + size)
		r.Keys("esc")
		for range 3 {
			if strings.Contains(header(), "General") {
				break
			}
			r.Keys("esc")
		}
		r.See("On other pages")
		r.Shot("search-" + size)
		// The same from the list, and the selection follows the matches.
		has(r, "searchbox") // The keyboard is where the person left it.
		r.Keys("down")
		has(r, "listbox")
		r.Keys("enter")
		r.Until("the page that owns it again", func() bool { return strings.Contains(header(), "Agent") })
		has(r, "textbox")
		r.Type("12")
		r.Keys("enter")
		holds(r, "agent.max_turns", "12")

		// From the palette, for a setting a service manages.
		r.Keys("ctrl+k")
		r.Type("quick commands")
		r.Until("the setting in the search", func() bool {
			return strings.Contains(r.Text(), "Settings") && strings.Contains(r.Text(), "Quick commands")
		})
		r.Keys("enter")
		r.See("Quick commands manages this setting.")
	})
}

func TestBrokenListing(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		// Every call of the window fails from here on.
		if err := r.Link.Client().Close(); err != nil {
			t.Fatal(err)
		}
		r.Go("Agent")
		r.See("What the page itself shows.")
		r.Keys("2")
		r.See("Try again")
		if r.Shows("No setting") || r.Shows("Filter") {
			t.Fatalf("A listing that failed looks like an empty one:\n%s", r.Text())
		}
		if at := r.Find(utility.Query{Role: "alert"}); len(at) == 0 {
			t.Fatalf("Nothing says that the listing failed:\n%s", r.Text())
		}
		r.Shot("broken-" + size)

		// What was read before stays, and says that it may be old.
		r.Keys("esc")
		// Over the list itself. The choices of the setting beside it are read separately and say the same about themselves.
		r.Until("the list to say that it may be old", func() bool {
			said, _, below := strings.Cut(r.Text(), "Filter ")
			return below && strings.Contains(said, "This may be out of date.")
		})
		r.Shot("stale-" + size)
	})
}

// TestASettingAnotherPageHas shows a key of a section, and a section inside it, that another page has: the line is in its place, Enter
// lands there with the setting open, and Esc comes back.
func TestASettingAnotherPageHas(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		r.Go("Agent")
		r.See("What the page itself shows.")
		r.Keys("2")
		r.See("Max steps")
		has(r, "listbox")
		cursor := func(title string) {
			t.Helper()
			r.Keys("home")
			for range 60 {
				if at := r.Find(utility.Query{Role: "option", State: style.Selected}); len(at) > 0 && at[0].Label() == title {
					return
				}
				r.Keys("down")
			}
			t.Fatalf("No line %s:\n%s", title, r.Text())
		}
		cursor("Messages while busy")
		r.See("on Talk")
		r.Shot("away-" + size)
		r.Keys("enter")
		r.Until("the page that has it", func() bool { return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], "Talk") })
		has(r, "combobox")
		r.See("agent.busy_input_mode")
		r.Shot("away-there-" + size)
		r.Keys("enter")
		r.Keys("end", "enter")
		r.Until("the change", func() bool { return setting(t, r.Conn, "agent.busy_input_mode").GetChanged() })
		for range 3 {
			if strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], "Agent") {
				break
			}
			r.Keys("esc")
		}
		r.Until("the page it came from", func() bool { return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], "Agent") })
		r.See("on Talk")

		// The whole section is one line, and opens at its first setting.
		title := ""
		all, err := configv1connect.NewConfigServiceClient(r.Conn).List(background(t), &configv1.ListRequest{Bare: true})
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range all.GetSections() {
			if x.GetKey() == "agent.prompt" {
				title = x.GetTitle()
			}
		}
		cursor(title)
		r.Keys("enter")
		r.Until("the page that has the section", func() bool { return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], "Talk") })
		r.See("Agent / " + title)
	})
}

// TestEnterRightAfterTyping types the key of a setting of another page and presses Enter with nothing in between, as a fast typist does,
// and lands on that setting each time and never on what the first letters found.
func TestEnterRightAfterTyping(t *testing.T) {
	r := start(t, harness.Options{})
	header := func() string { return strings.SplitN(r.Text(), "\n", 2)[0] }
	targets := []string{"agent.max_turns", "delegation.max_iterations", "agent.tool_timeouts.concurrent_batch"}
	for i := range 10 {
		want := targets[i%len(targets)]
		r.Keys("/", "end", "ctrl+u")
		if i%2 == 0 {
			r.Keys(append(strings.Split(want, ""), "enter")...)
		} else {
			r.Type(want)
			r.Press("enter")
		}
		r.Until("the page of "+want, func() bool { return strings.Contains(header(), "Agent") })
		has(r, "textbox")
		title := setting(t, r.Conn, want).GetTitle()
		if _, said, ok := strings.Cut(r.Text(), title); !ok || !strings.Contains(said, setting(t, r.Conn, want).GetDescription()[:20]) {
			t.Fatalf("Round %d: %s is not open:\n%s", i, want, r.Text())
		}
		for range 4 {
			if strings.Contains(header(), "General") {
				break
			}
			r.Keys("esc")
		}
		r.Until("the page with the search", func() bool { return strings.Contains(header(), "General") })
	}
}

// TestAModelBringsItsProvider picks a model for a helper task: the choice saves the provider beside it in one save, and going back to the
// default takes both away.
func TestAModelBringsItsProvider(t *testing.T) {
	model := harness.NewModel(t)
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) { model.Connect(t, conn) }})
	const key = "auxiliary.vision.model"
	beside := setting(t, r.Conn, key).GetPicker().GetBeside()
	if len(beside) == 0 {
		t.Fatal("The server names nothing that goes with the model.")
	}
	find(r, key, "Model")
	r.Keys("enter")
	has(r, "combobox")
	r.Keys("enter")
	r.Until("the models", func() bool { return r.Shows("Filter, or type a value") })
	r.Shot("model")
	r.Keys("down", "enter")
	r.Until("the model and its provider", func() bool {
		return icebath.ValueText(setting(t, r.Conn, key).GetValue()) != "" && icebath.ValueText(setting(t, r.Conn, beside[0]).GetValue()) != ""
	})
	r.See("changed")
	r.TabTo("button", "Back to the default")
	r.Keys("enter")
	r.Until("both to be gone", func() bool {
		return !setting(t, r.Conn, key).GetChanged() && !setting(t, r.Conn, beside[0]).GetChanged()
	})

	// A chain of models keeps every one that is added.
	const chain = "auxiliary.vision.fallback_chain"
	r.Gone("changed")
	find(r, chain, "")
	r.Keys("enter")
	has(r, "combobox")
	for n := range 2 {
		r.Keys("enter")
		r.Until("the models", func() bool { return r.Shows("Filter, or type a value") })
		r.Keys("enter")
		r.Until("one more model", func() bool { return len(icebath.ValueList(setting(t, r.Conn, chain).GetValue())) == n+1 })
		has(r, "combobox")
	}
}

func TestTextOnSeveralLines(t *testing.T) {
	r := start(t, harness.Options{})
	find(r, "approvals.smart_policy", "Policy")
	r.Keys("enter")
	has(r, "textbox")
	r.TabTo("button", "Several lines")
	r.Keys("enter")
	r.TabTo("textbox", "")
	r.Type("Ask about money.")
	r.Keys("enter")
	r.Type("Never delete.")
	r.Shot("lines")
	r.Keys("ctrl+enter")
	agree(r, "approvals.smart_policy")
	r.Until("both lines", func() bool {
		return icebath.ValueText(setting(t, r.Conn, "approvals.smart_policy").GetValue()) == "Ask about money.\nNever delete."
	})
}

func TestAPathIsChecked(t *testing.T) {
	r := start(t, harness.Options{})
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(home, "copies")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	find(r, "backup.folder", "Folder")
	r.Keys("enter")
	has(r, "textbox")
	r.TabTo("button", "Browse")
	r.Keys("enter")
	r.See("copies")
	r.Shot("browse")
	r.Keys("esc")
	r.Gone("copies")
	r.TabTo("textbox", "")
	r.Keys("end", "ctrl+u")
	r.Type(folder)
	r.Keys("enter")
	r.Until("the folder", func() bool { return icebath.ValueText(setting(t, r.Conn, "backup.folder").GetValue()) == folder })
}

// TestLight takes the pictures of the states of a form in a light terminal.
func TestLight(t *testing.T) {
	r := start(t, harness.Options{Light: true, Prepare: func(_ string, conn link.Conn) {
		set(t, conn, "api.model_name", `"house model"`)
		set(t, conn, "peers.list.home", `{url: "http://127.0.0.1:1"}`)
	}})
	r.Shot("light-form")
	find(r, "widgets.weather.refresh", "Weather refresh")
	r.Keys("enter")
	has(r, "textbox")
	r.Keys("end", "ctrl+u")
	r.Type("1")
	r.Keys("enter")
	r.See("takes at least")
	r.Shot("light-refused")
	r.Keys("esc", "esc")
	find(r, "peers.list", "Connections")
	r.Shot("light-table")
	find(r, "relay.enabled", "Enabled")
	r.Keys("enter")
	has(r, "switch")
	r.Keys("space")
	r.See("Turn on")
	r.Shot("light-consent")
}

// TestTheBrowserOpensOnTheSetting opens the browser from a setting with a search and a draft, which go along, and from a secret, whose
// draft does not.
func TestTheBrowserOpensOnTheSetting(t *testing.T) {
	r := start(t, harness.Options{Webapp: true})
	find(r, "api.model_name", "Model name")
	r.Keys("enter")
	has(r, "textbox")
	r.Type("half a name")
	r.Keys("alt+k")
	brought := harness.Arrive(t, r.Opens(1)).Brought
	if brought.Get("to") != "general" || brought.Get("arg") != "api.model_name" || brought.Get("draft") != "half a name" || brought.Get("filter") != "api.model_name" {
		t.Fatalf("The browser should open on the setting with the search and the draft, not with %v.", brought)
	}
	r.Keys("esc", "esc")
	find(r, "server.token", "Password")
	r.Keys("enter")
	has(r, "textbox")
	r.Type("hunter22222")
	r.Keys("alt+k")
	address := r.Opens(2)
	if strings.Contains(address, "hunter22222") {
		t.Fatal("The link carries a secret that was typed.")
	}
	if got := harness.Arrive(t, address).Brought.Get("arg"); got != "server.token" {
		t.Fatalf("The browser should open on the password, not on %q.", got)
	}
}

// TestASearchChangesNothing presses the keys that change a setting on what a search found, on the page and in the palette. They open it.
// In the list without a search, Space turns the switch.
func TestASearchChangesNothing(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		const key = "widgets.weather.enabled"
		title := setting(t, r.Conn, key).GetTitle()
		same := func(want string) {
			t.Helper()
			r.Advance(300 * time.Millisecond)
			if got := setting(t, r.Conn, key).GetValue(); got != want {
				t.Fatalf("The search changed the setting to %s:\n%s", got, r.Text())
			}
		}
		set(t, r.Conn, key, "true")
		find(r, key, title)
		r.See("changed")
		r.Keys("r")
		same("true")
		has(r, "listbox")
		r.Keys("space")
		has(r, "switch")
		same("true")
		r.Keys("space")
		holds(r, key, "false")

		r.Keys("/", "end", "ctrl+u")
		r.TabTo("listbox", "Settings")
		r.Until("the switch to be the row under the cursor", func() bool {
			for _, row := range r.Find(utility.Query{Role: "option"}) {
				if row.State()&style.Selected != 0 {
					return strings.HasPrefix(row.Label(), title)
				}
			}
			return false
		})
		r.Keys("space")
		holds(r, key, "true")
		has(r, "listbox")

		r.Go("Agent")
		r.See("What the page itself shows.")
		r.Keys("ctrl+k")
		r.Type(key)
		r.Until("the setting in the palette", func() bool {
			rows := r.Find(utility.Query{Role: "option"})
			return len(rows) > 0 && strings.Contains(rows[0].Label(), title)
		})
		r.Keys("enter")
		has(r, "switch")
		same("true")
	})
}

// TestSlashAfterADialog has the settings appear while the search of the window is open over the page. A / after it was closed puts the
// keyboard in the filter, and the letters that follow run nothing.
func TestSlashAfterADialog(t *testing.T) {
	var arrive func(bool)
	late := component.View(func(c *state.Ctx) element.Node {
		there, set := state.UseState(c, false)
		arrive = set
		if !there {
			return component.Text("Not yet")
		}
		return settingsform.Everything("general", shell.Visit{})
	})
	r := harness.Start(t, harness.Options{Places: []shell.Place{{ID: "settings", Title: "Settings", Letter: "e", Pages: []shell.Page{
		{ID: "general", Title: "General", Areas: []string{"*"}, View: func(shell.Visit) element.Node { return late() }}}}}})
	r.See("Not yet")
	r.Keys("ctrl+k")
	r.Act(func() { arrive(true) })
	r.See("Every section")
	r.Keys("esc")
	r.Until("the search to be gone", func() bool { return len(r.Find(utility.Query{Role: "dialog"})) == 0 })
	r.Keys("/")
	r.Type("tools.terminal")
	has(r, "searchbox")
	r.See("tools.terminal")
}
