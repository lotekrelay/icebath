package settings

import (
	"context"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	providerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/provider/v1/providerv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// shell shows the view for an argument, or the last page opened above it, the same way the program does.
var shell = component.New(func(c *state.Ctx, arg *state.Store[string]) element.Node {
	if pages := kit.UsePages(c); len(pages) > 0 {
		page := pages[len(pages)-1]
		return element.Fragment(page.Node).Key(page.Key)
	}
	asked := state.Use(c, arg)
	return element.Fragment(Views()[0].Render(asked)).Key(asked)
})

// bench is a mounted view with its server.
type bench struct {
	*testing.T
	*utility.Harness
	desk
	arg *state.Store[string]
}

// open mounts the view for an argument on a new server.
func open(t *testing.T, arg string, size style.Size, others ...kit.View) *bench {
	t.Helper()
	env := kittest.Start(t, append(Views(), others...)...)
	b := &bench{T: t, desk: desk{env: env}, arg: state.NewStore(arg)}
	b.Harness = kittest.Mount(t, env, shell(b.arg), size)
	return b
}

// goTo opens the view again with another argument.
func (b *bench) goTo(arg string) {
	b.Helper()
	b.Act(func() { b.arg.Set(arg) })
}

// see waits until every text is on the screen. It also advances the clock, because some work waits until the user stops typing.
func (b *bench) see(texts ...string) {
	b.Helper()
	b.until(func() bool {
		for _, text := range texts {
			if !kittest.Shows(b.Harness, text) {
				return false
			}
		}
		return true
	}, texts...)
}

// gone waits until a text disappears from the screen.
func (b *bench) gone(text string) {
	b.Helper()
	b.until(func() bool { return !kittest.Shows(b.Harness, text) }, "without "+text)
}

func (b *bench) until(ok func() bool, what ...string) {
	b.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		b.Advance(typing / 5)
		if ok() {
			return
		}
	}
	b.show()
	b.Fatalf("waited for %q", what)
}

// show prints the screen.
func (b *bench) show() {
	b.Helper()
	b.Log("\n" + b.Harness.Screen().String())
}

// press clicks the button with a label.
func (b *bench) press(label string) {
	b.Helper()
	found := b.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		b.show()
		b.Fatalf("there is no button %q", label)
	}
	b.Click(found[len(found)-1])
}

// value returns a setting from the server.
func (b *bench) value(key string) *configv1.Setting {
	b.Helper()
	answer, err := b.api().Get(context.Background(), &configv1.GetRequest{Key: key})
	if err != nil {
		b.Fatal(err)
	}
	return answer.GetSetting()
}

func TestSections(t *testing.T) {
	b := open(t, "", style.Size{W: 100, H: 30})
	b.see("General", "Time zone", "2 advanced settings are hidden")
	b.show()
	b.Harness.Press("v")
	b.see("Hide advanced", "Catalog folder")
	b.Resize(style.Size{W: 80, H: 24})
	b.show()

	// Open other sections by their keys.
	b.goTo("agent")
	b.see("Default model, reasoning and fallbacks", "Max steps")
	b.show()
	b.goTo("gateway.telegram")
	b.see("Chat apps / Telegram")
	b.show()
}

func TestChoose(t *testing.T) {
	b := open(t, "general.timezone", style.Size{W: 100, H: 30})
	b.see("Server time zone", "Press / to search", "Africa/Abidjan")
	b.show()
	b.Harness.Press("/")
	b.Type("berlin")
	b.see("Europe/Berlin")
	b.gone("Africa/Abidjan")
	b.show()
	b.Harness.Press("enter") // Move from the search field to the choices.
	b.Harness.Press("enter")
	b.gone("Press / to search")
	b.see("Europe/Berlin", "Changed")
	b.show()
	if got := b.value("general.timezone").GetShown(); got != "Europe/Berlin" {
		t.Fatalf("the time zone is %q", got)
	}

	// Another client's change appears automatically.
	if _, err := b.api().Set(context.Background(), &configv1.SetRequest{Key: "general.timezone", Value: "'Asia/Tokyo'"}); err != nil {
		t.Fatal(err)
	}
	b.see("Asia/Tokyo")

	b.Harness.Press("x")
	b.see("back to its default")
	b.show()
	b.Harness.Press("y")
	b.gone("Asia/Tokyo")
	if b.value("general.timezone").GetChanged() {
		t.Fatal("the time zone was not reset")
	}
}

func TestNumber(t *testing.T) {
	b := open(t, "agent.max_turns", style.Size{W: 100, H: 30})
	b.see("Maximum model calls per reply", "Takes 1 or more")
	b.show()
	b.Type("abc")
	b.see("Enter a number")
	b.show()
	b.Harness.Press("ctrl+u")
	b.Type("25")
	b.see("This will be saved as: 25 calls")
	b.Harness.Press("enter")
	b.gone("This will be saved as")
	b.see("25 calls")
	if got := b.value("agent.max_turns").GetValue(); got != "25" {
		t.Fatalf("the value is %q", got)
	}
}

func TestConsent(t *testing.T) {
	b := open(t, "widgets.ticker.yahoo", style.Size{W: 100, H: 34})
	b.see("Query Yahoo Finance despite")
	b.show()
	b.Harness.Press("space")
	b.see("You will be asked to agree")
	b.press("Save")
	b.see("Yahoo Finance anyway?", "Turn it on")
	b.show()
	if b.value("widgets.ticker.yahoo").GetChanged() {
		t.Fatal("the setting is on without consent")
	}
	b.Harness.Press("y")
	b.gone("Leave it off")
	b.see("Changed")
	if b.value("widgets.ticker.yahoo").GetValue() != "true" {
		t.Fatal("the setting was not turned on")
	}
}

func TestList(t *testing.T) {
	b := open(t, "api.cors_origins", style.Size{W: 100, H: 34})
	b.see("Add: website")
	b.Type("https://a.example")
	b.Harness.Press("enter")
	b.Type("https://b.example")
	b.Harness.Press("enter")
	b.see("2. https://b.example")
	b.show()
	b.press("Save")
	b.gone("Add: website")
	if got := b.value("api.cors_origins").GetValue(); got != "['https://a.example', 'https://b.example']" {
		t.Fatalf("the list is %q", got)
	}

	b.goTo("widgets.ticker.sources")
	b.see("1. Coinbase", "Move down")
	b.show()
	b.Resize(style.Size{W: 80, H: 24})
	b.show()
	b.press("Move down")
	b.see("2. Coinbase", "1. Twelve Data")
	b.Harness.Press("ctrl+s")
	b.gone("Move down")
	if got := b.value("widgets.ticker.sources").GetValue(); got != "[twelvedata, coinbase, finnhub, alphavantage, yahoo, cnbc]" {
		t.Fatalf("the order is %q", got)
	}
}

func TestTable(t *testing.T) {
	b := open(t, "peers.list", style.Size{W: 100, H: 30})
	b.see("Named connections to remote profiles", "No peers")
	b.show()
	b.Harness.Press("a")
	b.see("Add to Connections", "Show 2 more fields")
	b.Type("home")
	b.press("Show 2 more fields")
	b.see("Remote profile")
	b.show()
	b.Click(b.Get(utility.Query{Role: "textbox", Label: "Address"}))
	b.Type("ftp://x")
	b.see("https:// or http://.")
	b.Harness.Press("ctrl+u")
	b.Type("https://peer.example")
	b.see("This will be saved as")
	b.press("Save")
	b.see("The peer home in Connections", "https://peer.example")
	b.show()

	// The entry's note is a separate setting.
	b.Click(b.Find(utility.Query{Text: "Note"})[len(b.Find(utility.Query{Text: "Note"}))-1])
	b.see("Optional description of this connection", "Enter saves")
	b.Type("At home")
	b.Harness.Press("enter")
	b.gone("Enter saves")
	b.see("At home")

	b.Harness.Press("n")
	b.see("New name")
	b.Harness.Press("ctrl+u")
	b.Type("office")
	b.Harness.Press("enter")
	b.see("The peer office in Connections")
	b.env.Back()
	b.see("office", "Address: https://peer.example")
	b.show()
	b.Harness.Press("d")
	b.see("Remove the peer office")
	b.Harness.Press("y")
	b.see("No peers")
	if got := b.value("peers.list").GetValue(); got != "{}" {
		t.Fatalf("the peers are %q", got)
	}
}

func TestValues(t *testing.T) {
	b := open(t, "transports.default_headers", style.Size{W: 100, H: 30})
	b.see("Headers sent with every model request")
	b.Harness.Press("a")
	b.see("Header name")
	b.Type("X-One")
	b.Harness.Press("tab")
	b.Type("first")
	b.see("This will be saved as: first")
	b.show()
	b.press("Save")
	b.gone("Add to Extra headers")
	b.see("X-One", "first")
	b.Click(b.Find(utility.Query{Text: "X-One"})[len(b.Find(utility.Query{Text: "X-One"}))-1])
	b.see("Header value")
	b.show()
	b.Type(" and more")
	b.Harness.Press("enter")
	b.gone("Header value")
	b.see("first and more")
	b.Harness.Press("y")
	b.see("as written in the settings file")
	b.show()
}

func TestSecret(t *testing.T) {
	b := open(t, "web.tavily.api_key", style.Size{W: 100, H: 30})
	b.see("instead of the secret")
	b.Type("tvly-abcdefghijkl")
	b.Harness.Press("enter")
	b.gone("instead of the secret")
	b.see("TAVILY_API_KEY", "••••••••")
	b.show()
	b.Harness.Press("e")
	b.see("instead of the secret", "••••••••")
	b.show()
	b.press("Save")
	b.gone("instead of the secret")
	text, found, err := b.env.Client.SettingText(context.Background(), "web.tavily.api_key", "")
	if err != nil || !found || text != "tvly-abcdefghijkl" {
		t.Fatalf("the secret is %q, %v, %v", text, found, err)
	}
}

func TestCustom(t *testing.T) {
	b := open(t, "agent.model", style.Size{W: 100, H: 30})
	b.see("This is managed with: Model.")
	b.show()
	b.press("Close")
	b.goTo("agent.aliases")
	b.see("This is managed with: Model shortcuts")
	b.show()
	b.Harness.Press("o")
	b.see("Save alias", "Remove alias")
	b.Harness.Press("enter")
	b.see("Send")
	b.press("Send")
	b.see("Nothing is set.")
	b.show()
}

func TestSearch(t *testing.T) {
	b := open(t, "time zone", style.Size{W: 100, H: 30})
	b.see("3 matches", "Message times")
	b.show()
	b.press("Back to the sections")
	b.see("Language and time zone")
	b.Harness.Press("f")
	b.Type("yahoo")
	b.see("Yahoo Finance")
	b.show()
}

func TestVariables(t *testing.T) {
	b := open(t, "variables", style.Size{W: 100, H: 30})
	b.see("OPENAI_API_KEY")
	b.show()
	b.Harness.Press("a")
	b.see("Uppercase letters")
	b.Type("my_test_name")
	b.Harness.Press("tab")
	b.Type("hello there")
	b.show()
	b.Harness.Press("enter")
	b.see("MY_TEST_NAME", "In the file")
	b.show()
	b.Harness.Press("u")
	b.see("hello there")
	b.show()
	b.press("Close")
	b.gone("hello there")
	b.Harness.Press("d")
	b.see("from the keys file?")
	b.Harness.Press("y")
	b.gone("MY_TEST_NAME")
}

func TestFiles(t *testing.T) {
	b := open(t, "files", style.Size{W: 100, H: 30})
	b.see("Shared settings", "Keys file", "Missing")
	b.show()
	b.Harness.Press("s")
	b.see("Exists")
	b.Harness.Press("e")
	b.see("Ctrl+G opens it")
	b.show()
	b.Harness.Press("ctrl+a")
	b.Paste("profiles: [\n")
	b.see("Show changes")
	b.Harness.Press("ctrl+s")
	b.see("part of it cannot be read")
	b.show()
	b.env.Home()

	b.see("Keys file")
	b.Click(b.Find(utility.Query{Text: "Keys file"})[len(b.Find(utility.Query{Text: "Keys file"}))-1])
	b.see("keep its secret")
	b.Paste("MY_NAME=one\nnonsense\n")
	b.press("Save")
	b.see("1 variable changed: MY_NAME")
	b.Paste("OPEN=\"one\n")
	b.press("Save")
	b.see("is not a NAME=value line")
	b.show()
}

func TestCheck(t *testing.T) {
	b := open(t, "check", style.Size{W: 100, H: 30})
	b.see("No problems found", "Chat apps")
	b.show()
}

// TestPicker saves a model together with the provider that the choice sets, and resets both.
func TestPicker(t *testing.T) {
	b := open(t, "", style.Size{W: 100, H: 34})
	b.see("Time zone")
	providers := providerv1connect.NewProviderServiceClient(b.env.Conn())
	_, err := providers.Add(context.Background(), &providerv1.AddRequest{Spec: "openai", Name: "mine", BaseUrl: "http://127.0.0.1:9/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := providers.SetModels(context.Background(), &providerv1.SetModelsRequest{Provider: "mine", Models: []string{"small-one", "large-one"}}); err != nil {
		t.Fatal(err)
	}
	b.goTo("auxiliary.vision.provider")
	b.see("Model used for this job", "small-one", "Set together")
	b.show()
	b.Harness.Press("/")
	b.Type("large")
	b.gone("small-one")
	b.Harness.Press("enter")
	b.Harness.Press("enter")
	b.gone("Set together")
	b.see("large-one", "Changed")
	if got := b.value("auxiliary.vision.provider").GetValue(); got != "mine" {
		t.Fatalf("the provider is %q", got)
	}
	b.Harness.Press("x")
	b.see("Provider as well")
	b.Harness.Press("y")
	b.gone("large-one")
	if b.value("auxiliary.vision.provider").GetChanged() {
		t.Fatal("the provider was not reset with the model")
	}
}

// TestEntryArgument opens an entry's field and an entry without fields directly, the same way OPEN_SETTING does.
func TestEntryArgument(t *testing.T) {
	b := open(t, "", style.Size{W: 80, H: 24})
	b.see("Time zone")
	b.set("peers.list.home", `{url: "https://peer.example", note: "At home"}`)
	b.set("tools.lsp.servers.ty.initialization_options", `{deep: {level: 5, name: "x"}, flag: {more: 1}}`)
	b.goTo("peers.list.home.note")
	b.see("Optional description of this connection", "Enter saves")
	b.show()
	b.press("Close")
	b.see("The peer home in Connections")
	b.env.Home()
	b.goTo("tools.lsp.servers.ty.initialization_options")
	b.see("deep", "flag")
	b.show()
	b.Click(b.Find(utility.Query{Text: "deep"})[len(b.Find(utility.Query{Text: "deep"}))-1])
	b.see("level", "name")
	b.Click(b.Find(utility.Query{Text: "level"})[len(b.Find(utility.Query{Text: "level"}))-1])
	b.see("Takes effect")
	b.show()
	b.Harness.Press("ctrl+u")
	b.Type("7")
	b.press("Save")
	b.gone("Takes effect")
	if got := b.value("tools.lsp.servers.ty.initialization_options").GetValue(); got != "{deep: {level: 7, name: x}, flag: {more: 1}}" {
		t.Fatalf("the options are %q", got)
	}
	b.Harness.Press("y")
	b.see("as written in the settings file", "level: 7")
	b.show()
	b.Harness.Press("alt+a")
	b.Type("name: [")
	b.see("This is not valid YAML")
	b.Harness.Press("alt+a")
	b.Type("name: y")
	b.Harness.Press("alt+enter")
	b.gone("as written in the settings file")
	if got := b.value("tools.lsp.servers.ty.initialization_options").GetValue(); got != `{deep: {name: "y"}, flag: {more: 1}}` {
		t.Fatalf("the options are %q", got)
	}
}

// TestStanding shows where values come from: a variable, the shared file, and the profile in the argument.
func TestStanding(t *testing.T) {
	b := open(t, "", style.Size{W: 100, H: 30})
	b.see("Time zone")
	b.set("ICEBATH_TIMEZONE", "'Asia/Tokyo'")
	b.set("network.force_ipv4", "true")
	b.see("ICEBATH_TIMEZONE", "Asia/Tokyo")
	b.goTo("@default general.timezone")
	b.see("Settings for the profile default", "sets this value. It overrides", "Press / to search")
	b.show()
	b.press("Close")
	b.Harness.Press("c")
	b.see("Show all")
	b.gone("Personalization")
	b.show()
	b.Harness.Press("z")
	b.see("Set the 1 changed setting in General")
	b.Harness.Press("y")
	b.gone("Prefer IPv4")
}

func (b *bench) set(key, value string) {
	b.Helper()
	if _, err := b.api().Set(context.Background(), &configv1.SetRequest{Key: key, Value: value}); err != nil {
		b.Fatal(err)
	}
}

// TestFeature opens the view for the feature that manages a custom setting.
func TestFeature(t *testing.T) {
	b := open(t, "web.backend", style.Size{W: 100, H: 30}, kit.View{
		ID: "web", Title: "Web", Render: func(string) element.Node { return component.Text("the web services view") },
	})
	b.see("This is managed with: Web search")
	b.press("Open Web search")
	b.see("the web services view")
	b.gone("This is managed with: Web search")
}

// TestLocked shows why a setting cannot be changed when a launch variable sets it.
func TestLocked(t *testing.T) {
	t.Setenv("ICEBATH_SERVER_TOKEN", "a-password-of-the-launch")
	b := open(t, "server.token", style.Size{W: 100, H: 30})
	b.see("ICEBATH_SERVER_TOKEN", "Key  ")
	b.show()
	if len(b.Find(utility.Query{Role: "textbox", Label: "Password"})) > 0 {
		t.Fatal("a locked setting has a field")
	}
	b.press("Close")
	b.see("Locked")
}
