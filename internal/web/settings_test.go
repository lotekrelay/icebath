package web

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"
)

// value reads a setting back from the server, as one line of YAML.
func value(r *rig, key string) string {
	r.t.Helper()
	return ask(r, configv1connect.NewConfigServiceClient(r.Conn).Get, &configv1.GetRequest{Key: key}).GetSetting().GetValue()
}

// has waits until a setting has a value on the server.
func (r *rig) has(key, want string) {
	r.t.Helper()
	r.Eventually(key+" = "+want+" (it is "+value(r, key)+")", func() bool { return value(r, key) == want })
}

// row is the row of a setting on the page.
func row(key string) string {
	return `document.querySelector('.page:not([hidden]) .set[data-key="` + key + `"]')`
}

// setting opens a setting by its link, which puts the focus on its row with the editor open.
func (r *rig) setting(key string) {
	r.t.Helper()
	r.Visit("general?setting=" + url.QueryEscape(key))
	r.Until("the row of "+key, `document.activeElement === `+row(key)+`?.querySelector('.l') && `+row(key)+`.classList.contains('open')`)
}

func TestSettingsEditors(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "general/agent", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400")
	r.See("Fallback models")
	r.Press("Escape")

	// A number: refused at its field with what was typed still there, then saved, then taken back.
	r.setting("agent.goals.max_turns")
	r.Press("Tab")
	r.Clear()
	r.Type("0")
	r.Press("Enter")
	r.Until("the refusal at the field", row("agent.goals.max_turns")+`.querySelector('[role=alert]')?.innerText.length > 10 && document.activeElement.value === '0' && document.activeElement.getAttribute('aria-invalid') === 'true'`)
	r.Shot("settings-refused")
	r.has("agent.goals.max_turns", "20")
	r.Clear()
	r.Type("60")
	r.Press("Enter")
	r.has("agent.goals.max_turns", "60")
	r.Until("the changed mark", row("agent.goals.max_turns")+`.classList.contains('chg')`)
	r.Press("Escape")
	r.Until("the focus on the row", `document.activeElement === `+row("agent.goals.max_turns")+`.querySelector('.l')`)
	r.Press("Ctrl+Z")
	r.has("agent.goals.max_turns", "20")
	// Leaving the field saves too, and Esc in it puts back what was there.
	r.Press("Enter")
	r.Clear()
	r.Type("33")
	r.Press("Escape")
	r.Until("the old text", `document.activeElement.value === '20'`)
	r.Clear()
	r.Type("44")
	r.Press("Tab", "Tab")
	r.has("agent.goals.max_turns", "44")
	r.setting("agent.goals.max_turns")
	r.Press("Delete")
	r.has("agent.goals.max_turns", "20")

	// A duration keeps the unit it is typed in.
	r.setting("agent.orphan_end_grace")
	r.Press("Tab")
	r.Clear()
	r.Type("10m")
	r.Press("Enter")
	r.has("agent.orphan_end_grace", "600")
	r.Until("the duration in words", row("agent.orphan_end_grace")+`.querySelector('.va').innerText === '10 minutes'`)

	// A switch turns with Space on its row.
	r.setting("agent.save_model_switches")
	r.Press("Space")
	r.has("agent.save_model_switches", "true")

	// A choice is one stop of the Tab key, and the arrows move in it.
	r.setting("agent.busy_input_mode")
	r.Press("Tab", "ArrowDown", "Space")
	r.Eventually("another choice", func() bool { return value(r, "agent.busy_input_mode") != "interrupt" })

	// Several models in an order, from the choices of the server.
	r.setting("agent.fallback_providers")
	r.Press("Tab")
	r.Until("the choices", row("agent.fallback_providers")+`.querySelectorAll('.models .m').length > 1`)
	r.Reach("Choose a model")
	r.Type("model-a")
	r.Until("the first choice", row("agent.fallback_providers")+`.querySelector('.models .m')?.innerText.includes('model-a')`)
	r.Press("Enter")
	r.Eventually("one fallback", func() bool { return strings.Count(value(r, "agent.fallback_providers"), "model-") == 1 })
	r.Type("model-b")
	r.Until("the second choice", row("agent.fallback_providers")+`.querySelector('.models .m')?.innerText.includes('model-b')`)
	r.Press("Enter")
	r.Eventually("two fallbacks", func() bool { return strings.Count(value(r, "agent.fallback_providers"), "model-") == 2 })
	r.Until("both rows", row("agent.fallback_providers")+`.querySelectorAll('.li').length === 2`)
	r.Shot("settings-models")
	r.setting("agent.fallback_providers")
	r.Press("Tab", "Alt+ArrowDown")
	r.Eventually("the other order", func() bool {
		v := value(r, "agent.fallback_providers")
		return strings.Index(v, "model-b") >= 0 && strings.Index(v, "model-b") < strings.Index(v, "model-a")
	})
	r.Until("the focus on the moved row", `document.activeElement.classList.contains('li') && document.activeElement.innerText.includes('model-a')`)
	r.Press("Delete")
	r.Eventually("one fallback", func() bool { return !strings.Contains(value(r, "agent.fallback_providers"), "model-a") })

	// A plain list.
	r.setting("terminal.env_passthrough")
	r.Reach("Add a")
	r.Type("GOPRIVATE")
	r.Press("Enter")
	r.Eventually("the item", func() bool { return strings.Contains(value(r, "terminal.env_passthrough"), "GOPRIVATE") })
	r.Until("the empty field", `document.activeElement.value === ''`)
	r.Until("the item and nothing that says there is none", row("terminal.env_passthrough")+`.querySelectorAll('.li').length === 1 && !`+row("terminal.env_passthrough")+`.querySelector('.none')`)
	r.Type("CGO, with a comma")
	r.Press("Enter")
	r.Eventually("one item for one line", func() bool { return strings.Contains(value(r, "terminal.env_passthrough"), "CGO, with a comma") })
	r.Shot("settings-list")
}

func TestSettingsTables(t *testing.T) {
	m := newModel(t)
	r := open(t, options{Path: "general/agent", Prepare: func(r *rig) { m.Connect(t, r.Conn) }})
	r.Allow("400")
	r.See("Model shortcuts")
	r.Press("Escape")
	r.setting("agent.aliases")
	r.Reach("Add a shortcut")
	r.Press("Enter")
	r.Until("the name field", `document.activeElement.closest('.newentry')`)
	r.Type("fast")
	r.Press("Tab")
	r.Type("model-a")
	r.Press("Enter")
	r.Eventually("the shortcut", func() bool { return strings.Contains(value(r, "agent.aliases"), "fast") })
	r.Until("its fields", row("agent.aliases")+`.querySelectorAll('.entry .set').length > 2`)
	r.Shot("settings-table")
	// A field of the entry.
	r.ReachBack("Model: model-a")
	r.Press("ArrowDown", "ArrowDown")
	r.Until("the row of the address", `document.activeElement.getAttribute('aria-label')?.startsWith('Address')`)
	r.Press("Enter")
	r.Until("the field", `document.activeElement.matches('.entry input')`)
	r.Type("nonsense")
	r.Press("Enter")
	r.Until("the refusal at the field of the entry", `document.activeElement.closest('.set').querySelector('[role=alert]')`)
	r.Clear()
	r.Type("http://127.0.0.1:9/v1")
	r.Press("Enter")
	r.Eventually("the address", func() bool { return strings.Contains(value(r, "agent.aliases"), "127.0.0.1:9") })
	// The rename follows at once, before the page read the table again. It must not take the address back.
	// Another name keeps what is in it.
	r.ReachBack("Name")
	r.Clear()
	r.Type("quick")
	r.Press("Enter")
	r.Eventually("the new name", func() bool {
		v := value(r, "agent.aliases")
		return strings.Contains(v, "quick") && !strings.Contains(v, "fast") && strings.Contains(v, "127.0.0.1:9")
	})
	r.Until("the row", row("agent.aliases")+`.querySelector('.tb .name')?.innerText === 'quick'`)
	// A name that is taken is refused before anything is sent, whatever its capitals.
	r.Reach("Add a shortcut")
	r.Press("Enter")
	r.Until("the name field", `document.activeElement.closest('.newentry')`)
	r.Type("Quick")
	r.Press("Tab")
	r.Type("model-b")
	r.Press("Enter")
	r.See("Quick is there already.")
	if v := value(r, "agent.aliases"); strings.Contains(v, "model-b") {
		t.Fatalf("Adding a name that is there changed it: %s", v)
	}
	r.Press("Escape")
	r.Until("the form to go", `!shown('.newentry')`)
	// Removing an entry asks, and Enter alone does not say yes.
	r.ReachBack("Remove quick")
	r.Press("Enter")
	r.Until("the question", inDialog+`?.innerText.includes('Remove quick?')`)
	r.Press("Enter")
	r.Until("the question to go", `!`+inDialog)
	if v := value(r, "agent.aliases"); !strings.Contains(v, "quick") {
		t.Fatalf("Enter on the question removed the entry: %s", v)
	}
	r.Press("Enter")
	r.Until("the question again", inDialog)
	r.Reach("Remove")
	r.Press("Enter")
	r.has("agent.aliases", "{}")
	r.Until("the way back", `document.querySelector('.toast .btn')?.innerText.includes('Undo')`)
	r.Eval("document.activeElement.blur()", nil)
	r.Press("Ctrl+Z")
	r.Eventually("the shortcut again", func() bool { return strings.Contains(value(r, "agent.aliases"), "127.0.0.1:9") })
}

func TestSecretsAreNeverShown(t *testing.T) {
	r := open(t, options{Path: "general"})
	r.Until("the settings", `shown('.set')`)
	r.Press("Escape")
	r.setting("terminal.sudo_password")
	r.Press("Tab")
	r.Type("hunter22222")
	r.Press("Enter")
	r.Eventually("the secret", func() bool { return value(r, "terminal.sudo_password") != "" })
	r.Until("the empty field", `document.activeElement.value === '' && document.activeElement.placeholder.startsWith('Set')`)
	raw := func() string {
		return strings.Trim(ask(r, configv1connect.NewConfigServiceClient(r.Conn).Value, &configv1.ValueRequest{Key: "terminal.sudo_password", Raw: true}).GetJson(), `"`)
	}
	if got := raw(); got != "hunter22222" {
		t.Fatalf("The server keeps %q.", got)
	}
	r.Type("swordfish77")
	r.Press("Enter")
	r.Eventually("the second secret alone", func() bool { return raw() == "swordfish77" })
	// The field keeps what was typed until the server answered, for a save that is refused.
	r.Until("the empty field", `document.activeElement.type === 'password' && document.activeElement.value === ''`)
	r.Shot("settings-secret")
	for where, holds := range map[string]string{
		"The page":              `document.documentElement.outerHTML`,
		"A field":               `[...document.querySelectorAll('input,textarea')].map(i => i.value).join(' ')`,
		"The browser's storage": `JSON.stringify({ ...localStorage, ...sessionStorage })`,
	} {
		var leaked bool
		r.Eval(`/hunter22222|swordfish77/.test(`+holds+`)`, &leaked)
		if leaked {
			t.Errorf("%s holds the secret.", where)
		}
	}
	r.Reach("Remove")
	r.Press("Enter")
	r.Until("the question", `document.querySelector('[role=dialog]')?.innerText.includes('cannot be shown or brought back')`)
	r.Press("Enter")
	r.Until("the question to go", `!document.querySelector('[role=dialog]')`)
	if raw() != "swordfish77" {
		t.Fatal("Enter on the question removed the secret. The first button has to be the harmless one.")
	}
	r.Press("Enter")
	r.Until("the question again", `document.querySelector('[role=dialog]')`)
	r.Reach("Remove")
	r.Press("Enter")
	r.Eventually("no secret", func() bool { return raw() == "" })
}

func TestSettingsSearchAndViews(t *testing.T) {
	r := open(t, options{Path: "general"})
	r.Until("the settings", `shown('.set')`)
	r.Press("Escape")
	r.Press("/")
	r.Type("timeout")
	r.Until("the results", `shown('.ph h1').innerText === 'Search' && shownAll('.set').length > 20`)
	r.Until("the marked words", `shown('.set mark')`)
	r.Shot("settings-search")
	r.Press("Escape")
	r.Until("the group again", `document.activeElement.value === '' && shown('.ph h1').innerText !== 'Search'`)
	// Another client changes a setting that shows, and it shows here.
	r.Visit("general/agent")
	r.Until("the group", row("agent.orphan_end_grace"))
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "agent.orphan_end_grace", Value: "900"})
	r.Until("the change of the other client", row("agent.orphan_end_grace")+`.innerText.includes('15 minutes')`)
	r.Reach("All")
	r.Press("ArrowRight", "Space")
	r.Until("what is changed", `shown('.ph h1').innerText === 'Changed' && `+row("agent.orphan_end_grace"))
	r.Shot("settings-changed")
	var address string
	r.Eval("location.search", &address)
	if !strings.Contains(address, "show=changed") {
		t.Errorf("The address does not say what shows: %s", address)
	}
}

func TestSettingsFiles(t *testing.T) {
	r := open(t, options{Path: "general?view=files", Prepare: func(r *rig) {
		ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "agent.goals.max_turns", Value: "40"})
	}})
	r.Press("Escape")
	r.Until("the file", `shown('.yaml-in')?.value.includes('max_turns: 40')`)
	own := ask(r, configv1connect.NewConfigServiceClient(r.Conn).Files, &configv1.FilesRequest{}).GetOwn()
	if inside, err := filepath.Rel(filepath.Dir(r.Dir), own); err != nil || strings.HasPrefix(inside, "..") {
		t.Fatalf("The settings file %s is not in the test's folder.", own)
	}
	read := func() string { data, _ := os.ReadFile(own); return string(data) }
	r.Reach("The text of")
	r.Eval(`(() => { const a = document.activeElement, i = a.value.indexOf('max_turns: 40') + 'max_turns: '.length; a.setSelectionRange(i, i + 2) })()`, nil)
	r.Type("60")
	r.See("1 line changed, not saved")
	r.Shot("settings-yaml")
	if strings.Contains(read(), "max_turns: 60") {
		t.Fatal("The file was written before the person saved it.")
	}
	// What is typed is there after going away and coming back.
	r.Visit("general/agent")
	r.See("Goal replies")
	r.Visit("general?view=files")
	r.Until("the typed text", `shown('.yaml-in')?.value.includes('max_turns: 60')`)
	r.Reach("The text of")
	r.Press("Ctrl+Enter")
	r.Eventually("the saved file", func() bool { return strings.Contains(read(), "max_turns: 60") })
	r.Gone("not saved")
	r.has("agent.goals.max_turns", "60")

	// A file the server cannot read stays open, with the reason and the way back.
	r.Reach("The text of")
	r.Press("End")
	r.Eval(`document.activeElement.setSelectionRange(9e9, 9e9)`, nil)
	r.Type("bad: [")
	r.Press("Ctrl+Enter")
	r.See("The server could not read this text.")
	r.Shot("settings-yaml-refused")
	if r.Shows("The file is saved.") {
		t.Error("The page says a broken file is saved.")
	}
	r.Reach("Put back the last text")
	r.Press("Enter")
	r.Eventually("the good file", func() bool { return strings.Contains(read(), "max_turns: 60") && !strings.Contains(read(), "bad: [") })
	r.Gone("The server could not read this text.")
}

func TestVariables(t *testing.T) {
	r := open(t, options{Path: "general?view=variables"})
	r.Press("Escape")
	r.Until("the variables", `shown('.grid tbody tr[data-row]')`)
	r.Press("/")
	r.Type("openai_api_key")
	r.Until("the row", `shown('.grid tbody tr[data-row]')?.innerText.startsWith('OPENAI_API_KEY')`)
	r.Reach("OPENAI_API_KEY")
	r.Press("Enter")
	r.Until("the field", `document.activeElement.type === 'password'`)
	r.Type("sk-test-0123456789abcdef")
	r.Press("Enter")
	raw := func() string {
		return ask(r, configv1connect.NewConfigServiceClient(r.Conn).Value, &configv1.ValueRequest{Key: "OPENAI_API_KEY", Raw: true}).GetJson()
	}
	r.Eventually("the key", func() bool { return strings.Contains(raw(), "sk-test-0123456789abcdef") })
	r.Until("the state", `shown('.grid tbody tr[data-row]')?.innerText.includes('set') && !shown('.grid tbody tr[data-row]').innerText.includes('not set')`)
	r.Shot("settings-variables")
	r.Reach("OPENAI_API_KEY")
	r.Press("Enter")
	r.Reach("Remove")
	r.Press("Enter")
	r.Until("the question", `document.querySelectorAll('[role=dialog]').length === 2`)
	r.Reach("Remove")
	r.Press("Enter")
	r.Eventually("no key", func() bool { return !strings.Contains(raw(), "sk-test") })
}

// TestVoice sets up speech with programs on this computer, which need no account and no download, and tries both ways in the browser. The
// browser has a fake microphone that beeps, and the server has none.
func TestVoice(t *testing.T) {
	r := open(t, options{Path: "voice"})
	r.Allow("NotSupportedError", "400")
	speech := speechv1connect.NewSpeechServiceClient(r.Conn)
	services := func() *speechv1.ServicesReply { return ask(r, speech.Services, &speechv1.ServicesRequest{}) }
	r.Until("the services", `shownAll('.srv').length > 5`)
	r.Press("Escape")
	r.Shot("voice")

	// A program that reads aloud, added and chosen.
	r.Reach("Add a program")
	r.Press("Enter")
	r.Until("the name field", `document.activeElement.closest('[role=dialog] .f')?.innerText.startsWith('Name')`)
	r.Type("beep")
	r.Press("Tab")
	r.Type("cp {input_path} {output_path}")
	r.Press("Enter")
	r.Eventually("the program", func() bool {
		return slices.ContainsFunc(services().GetVoices(), func(s *speechv1.Service) bool { return s.GetProgram() && s.GetName() == "beep" })
	})
	r.Until("the dialog to go", `!document.querySelector('[role=dialog]')`)
	r.Visit("voice/speech?service=beep")
	r.Until("the program on the page", `shown('.dh h2')?.innerText.includes('beep')`)
	r.Reach("beep")
	r.Press("u")
	r.Eventually("the choice", func() bool { return services().GetVoice() == "beep" })
	r.Until("the state", `document.querySelector(".srv[aria-selected=true]").innerText.includes("In use")`)
	r.Reach("Play")
	r.Shot("voice-program")
	r.Press("Enter")
	r.Until("the end of the reading", `!shown('[aria-busy=true]')`)
	r.Reach("Command: cp")
	r.Press("Enter")
	r.Clear()
	r.Type("cat {input_path} > {output_path}")
	r.Press("Enter")
	r.Eventually("the other command", func() bool {
		return slices.ContainsFunc(services().GetVoices(), func(s *speechv1.Service) bool {
			return s.GetName() == "beep" && slices.ContainsFunc(s.GetFields(), func(f *configv1.Setting) bool { return strings.Contains(f.GetValue(), "cat {input_path}") })
		})
	})
	r.Press("Escape")
	r.Reach("Remove it")
	r.Press("Enter")
	r.Until("the question", `document.querySelector('[role=dialog]')`)
	r.Reach("Remove")
	r.Press("Enter")
	r.Eventually("no program", func() bool {
		reply := services()
		return reply.GetVoice() == "" && !slices.ContainsFunc(reply.GetVoices(), func(s *speechv1.Service) bool { return s.GetName() == "beep" })
	})

	// The same table and choice in the settings, saved with the calls of the speech service.
	r.Visit("voice/settings?setting=stt.providers")
	r.Until("the table", row("stt.providers")+`?.querySelector('.tableedit')`)
	r.Reach("Add a program")
	r.Press("Enter")
	r.Type("words")
	r.Press("Tab")
	r.Type("echo hello from the page > {output_path}")
	r.Press("Enter")
	r.See("Command must include {input_path}")
	r.Until("what was typed", `document.activeElement.value === 'echo hello from the page > {output_path}'`)
	r.Clear()
	r.Type("test -s {input_path} && echo hello from the page > {output_path}")
	r.Press("Enter")
	r.Eventually("the recognizer", func() bool {
		return slices.ContainsFunc(services().GetRecognizers(), func(s *speechv1.Service) bool { return s.GetProgram() && s.GetName() == "words" })
	})
	r.Shot("voice-settings")
	r.Visit("voice/recognition?service=words")
	r.Until("the recognizer on the page", `shown('.dh h2')?.innerText.includes('words')`)
	r.Reach("words")
	r.Press("u")
	r.Eventually("the choice", func() bool { return services().GetRecognizer() == "words" })
	r.Reach("Speak")
	r.Press("Enter")
	r.See("Listening")
	time.Sleep(time.Second)
	r.Press("Enter")
	r.See("hello from the page")
	r.Shot("voice-understood")

	// The wake word: its phrase, and what keeps it from running here.
	r.Visit("voice/wake")
	r.See("Listeners")
	r.Reach("Phrase")
	r.Press("Enter")
	r.Clear()
	r.Type("hey glacier")
	r.Press("Enter")
	r.Eventually("the phrase", func() bool {
		return ask(r, speech.WakeStatus, &speechv1.WakeStatusRequest{}).GetPhrase() == "hey glacier"
	})
	r.Press("Escape")
	ask(r, configv1connect.NewConfigServiceClient(r.Conn).Set, &configv1.SetRequest{Key: "wake_word.capture", Value: `"client"`})
	r.Reach("Listen in this browser")
	r.Press("Space")
	r.Until("why it does not listen", `shown('.outcome.bad, .setup, .stack .outcome')?.innerText.length > 20`)
	r.Shot("voice-wake")

	// The sound of the server's computer, which has none in a test.
	r.Visit("voice/sound")
	r.Until("the state of the sound", `shown('.kv')?.innerText.includes('Microphone')`)
	r.Shot("voice-sound")
}

// TestALateAnswerLeavesTheFocusAlone moves on to another field while a save is on its way. What the answer changes must not call the person back.
func TestALateAnswerLeavesTheFocusAlone(t *testing.T) {
	r := open(t, options{Path: "general"})
	r.Until("the settings", `shown('.set')`)
	r.Press("Escape")
	r.watchCalls()
	const search = `document.querySelector('.page:not([hidden]) .set-h input')`
	const sources, overrides = "widgets.ticker.sources", "agent.reasoning_overrides"
	goesOn := func() {
		t.Helper()
		r.Until("the save on its way", `window.waits.length > 0`)
		r.Eval(search+`.focus(); window.let()`, nil)
	}
	stays := func(what string) {
		t.Helper()
		r.still()
		var there bool
		if r.Eval(`document.activeElement === `+search, &there); !there {
			t.Errorf("%s took the focus from the search field.", what)
		}
	}

	// An item of a list that was moved.
	r.setting(sources)
	r.Press("Tab")
	r.Until("an item", `document.activeElement.classList.contains('li')`)
	was := value(r, sources)
	r.Eval(`window.hold = 'ConfigService/SetAll'`, nil)
	r.Press("Alt+ArrowDown")
	goesOn()
	r.Eventually("another order", func() bool { return value(r, sources) != was })
	stays("The moved item")

	// An entry of a table that was added.
	r.setting(overrides)
	r.Reach("Add a")
	r.Press("Enter")
	r.Until("the name field", `document.activeElement.closest('.newentry')`)
	r.Type("model-a")
	r.Press("Tab")
	r.Type("high")
	r.Reach("Add the model")
	r.Eval(`window.hold = 'ConfigService/SetAll'`, nil)
	r.Press("Enter")
	goesOn()
	r.Eventually("the entry", func() bool { return strings.Contains(value(r, overrides), "model-a") })
	stays("The new entry")
}
