package settings_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	languagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1/languagesv1connect"
	profilev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/profile/v1/profilev1connect"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1/speechv1connect"

	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/internal/harness"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/settings"
	"github.com/lotekrelay/icebath/v3/internal/tui/shell"
)

func TestMain(m *testing.M) { harness.Main(m) }

func start(t *testing.T, o harness.Options) *harness.Rig {
	o.Places = []shell.Place{settings.Place()}
	r := harness.Start(t, o)
	r.See("Filter ")
	return r
}

func sizes(t *testing.T, run func(t *testing.T, r *harness.Rig, size string)) {
	for size, o := range map[string]harness.Options{"wide": {}, "small": {Size: harness.Small}} {
		t.Run(size, func(t *testing.T) { run(t, start(t, o), size) })
	}
}

func background(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// has waits until what has the keyboard starts with these words.
func has(r *harness.Rig, what string) {
	r.T.Helper()
	r.Until(what+" to have the keyboard, not "+r.Focus(), func() bool { return strings.HasPrefix(r.Focus(), what) })
}

// pick filters a list to one row, and opens the row where the window is narrow.
func pick(r *harness.Rig, size, words string) {
	r.T.Helper()
	has(r, "listbox")
	r.Keys("/")
	r.Type(words)
	r.Keys("enter")
	r.Until("the row "+words, func() bool { return len(r.Find(utility.Query{Role: "option"})) > 0 })
	if size == "small" {
		r.Keys("enter")
	}
}

func setting(t *testing.T, conn link.Conn, key string) *configv1.Setting {
	t.Helper()
	got, err := configv1connect.NewConfigServiceClient(conn).Get(background(t), &configv1.GetRequest{Key: key})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetSetting()
}

// names returns the profiles the server has.
func names(t *testing.T, conn link.Conn) []string {
	t.Helper()
	all, err := profilev1connect.NewProfileServiceClient(conn).List(background(t), &profilev1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, p := range all.GetProfiles() {
		found = append(found, p.GetName())
	}
	return found
}

func profile(t *testing.T, conn link.Conn, name string) *profilev1.Profile {
	t.Helper()
	got, err := profilev1connect.NewProfileServiceClient(conn).Show(background(t), &profilev1.ShowRequest{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return got.GetProfile()
}

func TestVariables(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		const name, value = "TAVILY_API_KEY", "tvly-0123456789"
		held := func() string {
			got, err := configv1connect.NewConfigServiceClient(r.Conn).Value(background(t), &configv1.ValueRequest{Key: name, Raw: true})
			if err != nil {
				t.Fatal(err)
			}
			return got.GetJson()
		}
		r.Keys("2")
		r.See("Filter variables")
		pick(r, size, name)
		r.Shot("variables-" + size)
		r.TabTo("button", "Set it")
		r.Keys("enter")
		has(r, "textbox")
		r.Type(value)
		if r.Shows(value) {
			t.Fatal("The key shows as it is typed.")
		}
		r.Keys("enter")
		r.Until("the server to hold the key", func() bool { return held() == `"`+value+`"` })
		r.Until("the row to say so", func() bool { return r.Shows("Replace it") })
		if r.Shows(value) {
			t.Fatalf("The key shows once it is saved:\n%s", r.Text())
		}
		r.Keys("x")
		r.See("Remove " + name + "?")
		r.Keys("y")
		r.Until("the server to forget the key", func() bool { return !strings.Contains(held(), value) })
	})
}

// TestAVariableOfAProtectedSetting sets and removes a variable that stands for a setting the server protects. Both ask once, in the server's
// words, and no leaves the keys file as it was.
func TestAVariableOfAProtectedSetting(t *testing.T) {
	const name, value = "OSV_ENDPOINT", "https://osv.example/v1/query"
	r := start(t, harness.Options{})
	service := configv1connect.NewConfigServiceClient(r.Conn)
	held := func() bool {
		got, err := service.Value(background(t), &configv1.ValueRequest{Key: name, Raw: true})
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(got.GetJson(), value)
	}
	words := setting(t, r.Conn, "osv.endpoint").GetConsent()[:28]
	r.Keys("2")
	r.See("Filter variables")
	pick(r, "wide", name)
	save := func() {
		r.TabTo("button", "Set it")
		r.Keys("enter")
		has(r, "textbox")
		r.Type(value)
		r.Keys("enter")
		r.See(words)
	}
	save()
	r.Keys("esc")
	r.Gone(words)
	r.Advance(300 * time.Millisecond)
	if held() {
		t.Fatal("The variable was saved although the person said no.")
	}
	r.Keys("enter") // The form is open still, with what was typed.
	r.See(words)
	r.Keys("y")
	r.Until("the server to hold it", held)
	r.Until("the row to say so", func() bool { return r.Shows("Replace it") })
	remove := func() {
		r.Keys("x")
		r.See("Remove " + name + "?")
		r.See(words)
		if r.Shows("The server forgets the value") {
			t.Fatalf("The page adds words of its own to the server's:\n%s", r.Text())
		}
	}
	remove()
	r.Keys("esc")
	r.Gone(words)
	r.Advance(300 * time.Millisecond)
	if !held() {
		t.Fatal("The variable went although the person said no.")
	}
	remove()
	r.Keys("y")
	r.Until("the server to forget it", func() bool { return !held() })
}

func TestLanguages(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		r.Keys("3")
		r.See("Filter languages")
		r.See("Deutsch")
		r.Shot("languages-" + size)
		pick(r, size, "German")
		r.TabTo("button", "Speak it in this profile")
		r.Keys("enter")
		r.Until("the language of the profile", func() bool { return icebath.ValueText(setting(t, r.Conn, "language.use").GetValue()) == "de" })
		r.Until("the window to speak it", func() bool { return r.Link.Here().Language == "de" })

		listed, err := languagesv1connect.NewLanguageServiceClient(r.Conn).List(background(t), &languagesv1.ListRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if listed.GetChosen() != "de" {
			t.Fatalf("The server says the profile chose %q.", listed.GetChosen())
		}
		r.Until("the language in use", func() bool { return r.Shows("in use") || r.Shows("This profile") })
		if size == "small" && len(r.Find(utility.Query{Role: "listbox", Label: "languages"})) == 0 {
			r.Keys("esc")
		}
		r.TabTo("listbox", "languages")
		r.Keys("/", "esc")
		pick(r, size, "German")
		r.Until("its commands", func() bool { return r.Shows("Write what is not translated") })
		r.Keys("w")
		r.Until("the file for a translator, or why there is none", func() bool {
			return r.Shows("wait for a translator") || r.Shows("failed") || r.Shows("untranslated.yaml")
		})
		r.Keys("f")
		r.Until("the profile to follow the computer", func() bool { return !setting(t, r.Conn, "language.use").GetChanged() })
	})
}

func TestFiles(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "api.model_name", Value: `"from the file"`}); err != nil {
			t.Fatal(err)
		}
	}})
	r.Keys("4")
	r.See("Settings of every profile")
	pick(r, "wide", "Settings of this profile")
	r.See("icebath settings, all at their")
	r.Shot("files-wide")
}

func TestProfileLife(t *testing.T) {
	for size, o := range map[string]harness.Options{"wide": {Joins: true}, "small": {Joins: true, Size: harness.Small}} {
		t.Run(size, func(t *testing.T) {
			r := start(t, o)
			// No profile is renamed or deleted while the server makes its scheduled snapshot.
			if _, err := configv1connect.NewConfigServiceClient(r.Conn).Set(background(t), &configv1.SetRequest{Key: "backup.schedule", Value: "'off'"}); err != nil {
				t.Fatal(err)
			}
			// list goes back to the list where a profile is open as a page of its own, and waits for it to have the keyboard.
			list := func() {
				t.Helper()
				r.Until("the profiles", func() bool { return r.Shows("Filter profiles") || r.Shows("Settings / Profiles / ") })
				if !r.Shows("Filter profiles") {
					r.Keys("esc")
				}
				has(r, "listbox profiles")
			}
			r.Go("Profiles")
			r.See("Filter profiles")
			r.See("in use here")
			has(r, "listbox profiles")
			r.Shot("profiles-" + size)

			// Create.
			r.Keys("n")
			r.See("What it is good at")
			has(r, "textbox Name")
			r.Type("work")
			r.Keys("tab")
			r.Type("Reviews contracts")
			r.Shot("profile-new-" + size)
			r.Keys("enter")
			r.Until("the server to have the profile", func() bool { return slices.Contains(names(t, r.Conn), "work") })
			if got := profile(t, r.Conn, "work").GetDescription(); got != "Reviews contracts" {
				t.Fatalf("The description is %q.", got)
			}
			r.Gone("What it is good at")
			has(r, "listbox profiles")

			// A name that is taken is refused, and what was typed stays.
			r.Keys("n")
			r.See("What it is good at")
			r.Type("work")
			r.Keys("enter")
			r.Until("the refusal", func() bool { return r.Shows("already") || r.Shows("exists") })
			r.Shot("profile-refused-" + size)
			r.Keys("esc")
			r.Gone("What it is good at")

			// Switch.
			pick(r, size, "work")
			r.TabTo("button", "Switch to it")
			r.Keys("enter")
			r.Until("the window to work in the profile", func() bool { return r.Link.Here().Profile == "work" })
			r.See("@work")

			// Rename, which the window follows.
			list()
			pick(r, size, "work")
			r.Shot("profile-" + size)
			r.Keys("e")
			r.See("Rename work")
			r.Keys("end", "ctrl+u")
			r.Type("contracts")
			r.Keys("enter")
			r.Until("the new name", func() bool {
				if r.Shows("A backup is running. Try again") {
					r.Keys("enter") // One that ran already.
				}
				return slices.Contains(names(t, r.Conn), "contracts") && !slices.Contains(names(t, r.Conn), "work")
			})
			r.Until("the window to follow it", func() bool { return r.Link.Here().Profile == "contracts" })

			// Delete says what goes, does nothing on no, and deletes on yes.
			list()
			pick(r, size, "contracts")
			folder := profile(t, r.Conn, "contracts").GetPath()
			r.Keys("delete")
			r.See("Delete the profile contracts?")
			r.See("goes with everything in it")
			r.Shot("profile-delete-" + size)
			r.Keys("esc")
			r.Gone("Delete the profile contracts?")
			if !slices.Contains(names(t, r.Conn), "contracts") {
				t.Fatal("The profile went although the person said no.")
			}
			r.Keys("delete")
			r.See("Delete the profile contracts?")
			r.Keys("y")
			// The server's list fails for the moment in which one of the profiles it reads is being deleted.
			r.Until("the server to have it no more", func() bool {
				all, err := profilev1connect.NewProfileServiceClient(r.Conn).List(background(t), &profilev1.ListRequest{})
				return err == nil && !slices.ContainsFunc(all.GetProfiles(), func(p *profilev1.Profile) bool { return p.GetName() == "contracts" })
			})
			if _, err := os.Stat(folder); !os.IsNotExist(err) {
				t.Fatalf("The folder of the deleted profile is still there: %v", err)
			}
			r.Until("the window to work in the default profile", func() bool { return r.Link.Here().Profile == "default" })
		})
	}
}

func TestProfileKnobs(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		if _, err := profilev1connect.NewProfileServiceClient(conn).Create(background(t), &profilev1.CreateRequest{Name: "side"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.Go("Profiles")
	r.See("side")
	pick(r, "wide", "side")
	side := func() *profilev1.Profile { return profile(t, r.Conn, "side") }

	r.Keys("d")
	r.See("Description of side")
	r.Type("Keeps the garden")
	r.Keys("enter")
	r.Until("the description", func() bool { return side().GetDescription() == "Keeps the garden" })
	r.Gone("Description of side")

	r.Keys("p")
	r.See("Persona of side")
	r.Keys("ctrl+end")
	r.Type("You talk to plants.")
	r.Shot("persona")
	r.Keys("ctrl+enter")
	r.Until("the persona", func() bool {
		got, err := profilev1connect.NewProfileServiceClient(r.Conn).Persona(background(t), &profilev1.PersonaRequest{Name: "side"})
		return err == nil && strings.Contains(got.GetText(), "You talk to plants.")
	})
	r.Gone("Persona of side")

	r.Keys("m")
	r.See("Have the server write a description")
	r.Keys("s")
	r.Until("the start profile", func() bool { return side().GetSticky() })
	was := side().GetBundled()
	r.Keys("m")
	r.See("Have the server write a description")
	r.Keys("b")
	r.Until("the bundled skills", func() bool { return side().GetBundled() != was })
	r.Keys("m")
	r.See("Have the server write a description")
	r.Keys("l")
	// A server inside a test program cannot start again as itself, so it writes no launcher and says why. The way ends there.
	r.See("Change the launcher failed")
	if side().GetAlias() != "" {
		t.Fatal("The server wrote a launcher it said it could not write.")
	}

	// Nothing was imported from another agent here, which the server says.
	r.Keys("m")
	r.See("Have the server write a description")
	r.Keys("y")
	r.See("has no agent imports")

	// Without a model the server says why it cannot write a description.
	r.Keys("m")
	r.See("Have the server write a description")
	r.Keys("w")
	r.Until("why there is no description", func() bool { return r.Shows("Write a description failed") || r.Shows("No model") || r.Shows("model") })
	r.Shot("knobs")
}

func TestExportAndImport(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		service := profilev1connect.NewProfileServiceClient(conn)
		if _, err := service.Create(background(t), &profilev1.CreateRequest{Name: "side", Description: "Keeps the garden"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.Go("Profiles")
	r.See("side")
	pick(r, "wide", "side")
	folders, err := icebath.Folders(icebath.DownloadProfile, "")
	if err != nil {
		t.Fatal(err)
	}
	archive := ""
	r.Keys("x")
	r.Until("the archive", func() bool {
		for _, folder := range folders {
			if found, _ := filepath.Glob(filepath.Join(folder, "*.tar.gz")); len(found) > 0 {
				archive = found[0]
			}
		}
		return archive != ""
	})
	r.See("The archive of side is on this computer.")

	r.Keys("i")
	r.See("Archive on this computer")
	r.Type(filepath.Join(filepath.Dir(archive), "not-there.tar.gz"))
	r.Keys("enter")
	r.See("The archive cannot be read on this computer.")
	r.Shot("import-refused")
	r.Keys("end", "ctrl+u")
	r.Type(archive)
	r.Keys("tab")
	r.Type("again")
	r.Keys("enter")
	r.Until("the imported profile", func() bool { return slices.Contains(names(t, r.Conn), "again") })
	r.Gone("Archive on this computer")
}

func TestInstallADistribution(t *testing.T) {
	r := start(t, harness.Options{Prepare: func(_ string, conn link.Conn) {
		// Nothing is installed while the server makes its scheduled snapshot.
		if _, err := configv1connect.NewConfigServiceClient(conn).Set(background(t), &configv1.SetRequest{Key: "backup.schedule", Value: "'off'"}); err != nil {
			t.Fatal(err)
		}
	}})
	from := t.TempDir()
	for name, text := range map[string]string{"distribution.yaml": "name: gardener\nversion: 1.2.0\ndescription: Knows plants.\nauthor: Test\n", "SOUL.md": "You talk to plants.\n"} {
		if err := os.WriteFile(filepath.Join(from, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.Go("Profiles")
	r.See("Filter profiles")
	r.Keys("t")
	r.See("Where it is")
	r.Type(from)
	r.Keys("enter")
	r.See("Install gardener 1.2.0?")
	r.See("Knows plants.")
	r.Shot("install")
	if slices.Contains(names(t, r.Conn), "gardener") {
		t.Fatal("Looking at a distribution installed it.")
	}
	r.Keys("y")
	r.Until("the profile", func() bool { return slices.Contains(names(t, r.Conn), "gardener") })
	r.Gone("Where it is")
	pick(r, "wide", "gardener")
	r.See("1.2.0")
	r.See("Distribution")
	r.Shot("distribution")

	if err := os.WriteFile(filepath.Join(from, "distribution.yaml"), []byte("name: gardener\nversion: 1.3.0\ndescription: Knows plants.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Keys("m")
	r.See("Update the distribution")
	r.Shot("profile-more")
	r.Keys("u")
	r.See("Update gardener?")
	r.Keys("y")
	r.Until("the new version", func() bool { return profile(t, r.Conn, "gardener").GetDistributionVersion() == "1.3.0" })
}

// spoken reads the speech services as the server has them.
func spoken(t *testing.T, conn link.Conn) *speechv1.ServicesReply {
	t.Helper()
	all, err := speechv1connect.NewSpeechServiceClient(conn).Services(background(t), &speechv1.ServicesRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestSpeechServices(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		r.Go("Voice")
		r.See("Filter services")
		has(r, "listbox services")
		r.Shot("services-" + size)
		one := spoken(t, r.Conn).GetVoices()[0]
		pick(r, size, one.GetTitle())
		r.Shot("service-" + size)
		r.TabTo("button", "Use it")
		r.Keys("enter")
		r.Until("the voice", func() bool { return spoken(t, r.Conn).GetVoice() == one.GetName() })

		r.Until("the page to know", func() bool { return r.Shows("In use") || r.Shows("Not installed") })
		again := func() {
			t.Helper()
			if !r.Shows("Filter services") && size == "small" {
				r.Keys("esc")
			}
			r.TabTo("listbox", "services")
			r.Keys("/", "esc")
			r.See("Filter services")
		}
		again()

		// A program of the person's own: refused without what the command has to name, then added, renamed, changed and removed.
		own := func() map[string]any {
			value, _ := icebath.DecodeValue(setting(t, r.Conn, "tts.providers").GetValue())
			all, _ := value.(map[string]any)
			return all
		}
		command := func(name string) string {
			one, _ := own()[name].(map[string]any)
			text, _ := one["command"].(string)
			return text
		}
		r.Keys("n")
		r.See("It runs on the server's computer.")
		r.Type("parrot")
		r.Keys("tab", "tab")
		r.Type("cat")
		r.Keys("enter")
		r.See("input_path")
		r.Shot("program-refused-" + size)
		if len(own()) != 0 {
			t.Fatal("The server took a program it refused.")
		}
		r.Keys("end")
		r.Type(" {input_path} {output_path}")
		r.Keys("enter")
		r.Until("the program", func() bool { return command("parrot") == "cat {input_path} {output_path}" })
		r.Until("the dialog to close", func() bool { return !r.Shows("What it does") })
		again()
		pick(r, size, "parrot")
		r.Keys("e")
		r.See("Rename parrot")
		r.Keys("end", "ctrl+u")
		r.Type("macaw")
		r.Keys("enter")
		r.Until("the new name", func() bool { return command("macaw") != "" && command("parrot") == "" })
		r.Gone("Rename parrot")
		again()
		pick(r, size, "macaw")
		r.Keys("d")
		r.See("Command of macaw")
		r.Keys("home")
		r.Type("cat -u {input_path} {output_path} # ")
		r.Keys("enter")
		r.Until("the new command", func() bool { return strings.HasPrefix(command("macaw"), "cat -u ") })
		r.Gone("Command of macaw")
		r.Keys("x")
		r.See("Remove macaw?")
		r.Keys("y")
		r.Until("the program to go", func() bool { return len(own()) == 0 })
	})
}

func TestTranscribeARecording(t *testing.T) {
	r := start(t, harness.Options{})
	file := filepath.Join(t.TempDir(), "note.wav")
	if err := os.WriteFile(file, []byte("RIFF0000WAVEfmt "), 0o600); err != nil {
		t.Fatal(err)
	}
	r.Go("Voice")
	r.See("Filter services")
	r.Keys("t")
	r.See("Recording on this computer")
	r.Type(file)
	r.Keys("enter")
	// No recognizer is installed in a test, and none can be fetched, so the way ends at the reason the server gives.
	r.Until("why there are no words", func() bool { return r.Shows("✕") || r.Shows("!") })
	has(r, "textbox Recording on this computer")
	r.Shot("transcribe")
}

func TestWakeWord(t *testing.T) {
	sizes(t, func(t *testing.T, r *harness.Rig, size string) {
		r.Go("Voice")
		r.See("Filter services")
		r.Keys("2")
		r.See("Filter listeners")
		r.Shot("wake-" + size)
		r.Keys("p")
		r.See("What you say to have icebath listen.")
		r.Keys("end", "ctrl+u")
		r.Type("hey icebath")
		r.Keys("enter")
		r.Until("the phrase", func() bool {
			return icebath.ValueText(setting(t, r.Conn, "wake_word.phrase").GetValue()) == "hey icebath"
		})
		r.Gone("What you say to have icebath listen.")

		// The wake word is off, so the server refuses to listen before any microphone is asked for.
		r.Keys("l")
		r.Until("why it does not listen", func() bool { return r.Shows("✕") })
		r.Keys("o")
		r.Until("the wake word to be on", func() bool { return setting(t, r.Conn, "wake_word.enabled").GetValue() == "true" })
		r.See("Turn it off")
		r.Keys("o")
		r.Until("the wake word to be off", func() bool { return setting(t, r.Conn, "wake_word.enabled").GetValue() == "false" })

		engine := spoken(t, r.Conn).GetEngines()[0]
		pick(r, size, engine.GetTitle())
		r.TabTo("button", "Use it")
		r.Keys("enter")
		r.Until("the listener", func() bool { return spoken(t, r.Conn).GetEngine() == engine.GetName() })
	})
}

// quiet waits like Rig.Until and never writes the screen, which can hold the names of this computer's devices.
func quiet(r *harness.Rig, what string, ok func() bool) {
	r.T.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if r.Advance(50 * time.Millisecond); ok() {
			return
		}
	}
	r.T.Fatal("Waited for " + what + ". The screen is not shown, since it can name the devices of this computer.")
}

// TestSoundDevices reads the devices of the server's computer without opening one, and picks one.
// It takes no picture and writes no name of a device.
func TestSoundDevices(t *testing.T) {
	r := start(t, harness.Options{})
	r.Go("Voice")
	r.See("Filter services")
	service := speechv1connect.NewSpeechServiceClient(r.Conn)
	microphones, err := service.Microphones(background(t), &speechv1.MicrophonesRequest{Setting: "voice.here.input_device"})
	if err != nil {
		t.Fatal(err)
	}
	speakers, err := service.Speakers(background(t), &speechv1.SpeakersRequest{})
	if err != nil {
		t.Fatal(err)
	}
	r.Keys("3")
	quiet(r, "what the server's computer can do with sound", func() bool { return r.Shows("The server's computer ") })
	if len(microphones.GetMicrophones())+len(speakers.GetSpeakers()) == 0 {
		t.Log("This computer shows no sound device to a test, so the page says that and there is none to pick.")
		return
	}
	words, changed := "Microphones", "voice.here.input_device"
	if len(microphones.GetMicrophones()) == 0 {
		words, changed = "Speakers", "voice.here.output_device"
	}
	quiet(r, "the "+words, func() bool { return r.Shows(words) && strings.HasPrefix(r.Focus(), "listbox") })
	for range 40 {
		if r.Shows("Use it for voice mode") {
			break
		}
		r.Keys("down")
	}
	for range 40 {
		if strings.HasSuffix(r.Focus(), "Use it for voice mode") {
			break
		}
		r.Keys("tab")
	}
	r.Keys("enter")
	quiet(r, "a device in "+changed, func() bool { return setting(t, r.Conn, changed).GetChanged() })
}

// TestLight takes the pictures of the pages in a light terminal.
func TestLight(t *testing.T) {
	r := start(t, harness.Options{Light: true, Prepare: func(_ string, conn link.Conn) {
		if _, err := profilev1connect.NewProfileServiceClient(conn).Create(background(t), &profilev1.CreateRequest{Name: "work", Description: "Reviews contracts"}); err != nil {
			t.Fatal(err)
		}
	}})
	r.Keys("2")
	r.See("Filter variables")
	r.Shot("light-variables")
	r.Keys("3")
	r.See("Filter languages")
	r.Shot("light-languages")
	r.Keys("4")
	r.See("Filter files")
	r.Shot("light-files")
	r.Go("Profiles")
	r.See("Reviews contracts")
	r.Shot("light-profiles")
	r.Keys("n")
	r.See("What it is good at")
	r.Shot("light-profile-new")
	r.Keys("esc")
	r.Go("Voice")
	r.See("Filter services")
	r.Shot("light-services")
	r.Keys("2")
	r.See("Filter listeners")
	r.Shot("light-wake")
	for _, page := range []string{"Agent", "Startup", "Network"} {
		r.Go(page)
		r.Until("the settings of "+page, func() bool {
			return strings.Contains(strings.SplitN(r.Text(), "\n", 2)[0], page) && r.Shows("Filter ") && r.Shows(" settings")
		})
		r.Shot("light-" + strings.ToLower(page))
	}
}
