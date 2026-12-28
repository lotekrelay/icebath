package skills

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	skillsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/skills/v1"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// pages shows the last opened page and keeps the pages below it, like the program.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return component.Col(component.Props{Style: kit.Fill}, all...)
})

// window is a client with an open view.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, view, arg string, size style.Size) window {
	t.Helper()
	env.Home()
	env.Open(view, arg)
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

// see waits until a text is on the screen, and advances the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until(want, true)
}

// gone waits until a text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until(want, false)
}

func (w window) until(want string, shown bool) {
	w.t.Helper()
	for range 400 {
		if kittest.Shows(w.Harness, want) == shown {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(25 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %q to show: %v\n%s", want, shown, w.Screen().String())
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press clicks the last button with a label, which is the dialog's button when a dialog is open. It first waits until the toasts
// are gone, because they could cover the button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens a tab by its label after the toasts are gone.
func (w window) tab(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types text into the field with the given label.
func (w window) write(label, text string) {
	w.t.Helper()
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no field %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
	w.Type(text)
}

// listed returns the server's skills.
func listed(t *testing.T, env *kit.Env) *skillsv1.ListResponse {
	t.Helper()
	r, err := service(env).List(context.Background(), &skillsv1.ListRequest{Scope: scopeOf(env), Surface: kit.Surface})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// builtin returns a built-in skill that can be turned off.
func builtin(t *testing.T, env *kit.Env) *skillsv1.Skill {
	t.Helper()
	for _, s := range listed(t, env).GetSkills() {
		if s.GetSource() == "builtin" && !s.GetEssential() {
			return s
		}
	}
	t.Fatal("the server has no built-in skill that can be turned off")
	return nil
}

// made writes a skill file into the profile, like a user with an editor.
func made(t *testing.T, env *kit.Env, name string) {
	t.Helper()
	folder := filepath.Join(listed(t, env).GetSkillsDir(), "notes", name)
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	text := "---\nname: " + name + "\ndescription: How to keep good notes.\n---\n\n# Keeping notes\n\nWrite down what was decided.\n"
	if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service(env).Reload(context.Background(), &skillsv1.ReloadRequest{Scope: scopeOf(env)}); err != nil {
		t.Fatal(err)
	}
}

var (
	wide   = style.Size{W: 110, H: 34}
	narrow = style.Size{W: 80, H: 24}
)

func TestInstalled(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "good-notes")
	s := builtin(t, env)
	w := open(t, env, "skills", "", wide)
	w.see("Description")
	w.print()

	// The filter leaves only the skill that was made here.
	w.Press("f")
	w.see("Skills that are off")
	w.print()
	for range 6 {
		w.Press("down")
	}
	w.Press("enter")
	w.see("Showing 1 skill")
	w.see("good-notes")
	w.print()

	// The skill's page can turn it off and on.
	w.Click(w.Get(utility.Query{Role: "grid"}))
	w.Press("enter")
	w.see("Write down what was decided")
	w.print()
	switched := func(to string) { w.see("good-notes is now " + to) }
	w.Press("t")
	switched("off")
	w.see("Turn on")
	w.Press("t")
	switched("on")
	w.see("Turn off")
	w.Press("o")
	w.see("in one app")
	w.print()
	w.Press("down")
	w.Press("enter")
	w.see("Off here")
	w.tab("Details")
	w.see("Made here")
	w.print()

	// The skill can be locked and unlocked.
	w.Press("l")
	w.see("Unlock")
	w.Press("l")
	w.gone("Unlock")

	// An edited built-in skill shows its edits and can be restored.
	text, err := os.ReadFile(s.GetPath())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.GetPath(), append(text, "\nThis line was added.\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	w.Unmount()
	w = open(t, env, "skills", "diff "+s.GetName(), wide)
	w.see("This line was added.")
	w.print()
	w.Unmount()
	w = open(t, env, "skills", "modified", wide)
	w.see("Edited, so updates skip")
	w.see(s.GetName())
	w.print()
	w.Press("x")
	w.see("Restore the original text")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.see("it are lost")
	w.Press("y")
	w.see("You have not edited any")
}

func TestBundles(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "good-notes")
	w := open(t, env, "bundles", "", wide)
	w.see("There are no bundles")
	w.Press("a")
	w.see("0 skills selected")
	w.write("Name", "Office Work")
	w.press("Save")
	w.see("needs at least one skill")
	w.write("Name", "")
	w.Press("tab")
	w.Type("good-notes")
	w.Press("enter")
	w.Press("space")
	w.see("1 skill selected")
	w.write("Description", "Meetings")
	w.print()
	w.Press("ctrl+s")
	w.see("Delete")
	w.see("/office-work")
	w.see("Meetings")
	w.print()

	// A new name replaces the old name.
	w.Click(w.Get(utility.Query{Role: "grid"}))
	w.Press("e")
	w.see("1 skill selected")
	w.write("Name", " Again")
	w.Press("ctrl+s")
	w.see("Delete")
	w.see("/office-work-again")
	w.Click(w.Get(utility.Query{Role: "grid"}))
	w.Press("d")
	w.see("stay installed")
	w.Press("y")
	w.see("There are no bundles")
}

func TestHub(t *testing.T) {
	env := kittest.Start(t, Views()...)
	s := builtin(t, env)
	w := open(t, env, "skills", "search", wide)
	w.see("Search the hub")
	w.print()
	w.press("Install by name or address")
	w.see("The folder to install it in")
	w.print()

	// A built-in skill is on the server, so this task does not need the network.
	w.write("Skill", s.GetName())
	w.Press("enter")
	w.see("already present")
	w.see("Done in")
	w.print()
	w.press("Close")
	w.gone("Done in")

	w.tab("Updates")
	w.see("No skills are installed from the hub")
	w.print()
	w.Press("x")
	w.see("0 skills")
	w.print()
	path := filepath.Join(t.TempDir(), "list.json")
	importText(env, `{"skills":[],"taps":[]}`)
	w.see("Install without asking")
	w.press("Import")
	w.see("does not list any skills")
	w.see("Done in")
	w.print()
	w.press("Close")
	w.Press("s")
	w.see("A path on this computer")
	w.Press("ctrl+u")
	w.Type(path)
	w.Press("enter")
	w.gone("A path on this computer")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

// TestInstall installs an official skill that comes with the server, so the test does not need the network.
func TestInstall(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "skills", "check", wide)
	w.see("No skills are installed from the hub")
	stage(env, &skillsv1.StageRequest{Identifier: "official/creative/simple-english"})
	w.see("Install the download?")
	w.see("from icebath itself")
	w.print()

	// Closing the dialog discards the skill.
	w.Press("esc")
	w.gone("Install the download?")
	w.press("Close")
	w.see("No skills are installed from the hub")

	stage(env, &skillsv1.StageRequest{Identifier: "official/creative/simple-english"})
	w.see("Install the download?")
	w.press("Install")
	w.see("New sessions can use it")
	w.print()
	w.press("Close")
	w.gone("Install simple-english")
	w.press("Close")
	w.see("simple-english")
	w.see("Uninstall")
	w.print()

	// The skill comes from the server itself, so checking for an update does not need the network either.
	w.Press("c")
	w.see("Up to date")
	w.Press("u")
	w.see("Overwrite my changes")
	w.press("Update")
	w.see("Done in")
	w.print()
	w.press("Close")
	w.gone("Done in")

	// Installing it again asks whether to replace it.
	stage(env, &skillsv1.StageRequest{Identifier: "official/creative/simple-english"})
	w.see("Replace that copy?")
	w.Press("n")
	w.gone("Replace that copy?")
	w.press("Close")

	w.Press("s")
	w.see("Check Python scripts in depth")
	w.press("Scan")
	w.see("Done in")
	w.print()
	w.press("Close")
	w.gone("Done in")
	w.Press("x")
	w.see("1 skill and")
	w.print()
	env.Back()
	w.see("Uninstall")
	w.Press("d")
	w.see("This deletes its folder")
	w.Press("y")
	w.see("No skills are installed from the hub")
}

// TestHubSkills shows sample registry results without calling the registries.
func TestHubSkills(t *testing.T) {
	env := kittest.Start(t, Views()...)
	pdf := &skillsv1.HubSkill{Name: "pdf", Description: "Reads and writes PDF files.", Source: "github", Label: "anthropic",
		Repo: "anthropics/skills", Identifier: "anthropics/skills/pdf", Trust: "trusted", Installed: true, Tags: []string{"office"},
		Details: []string{"Installs: 1200"}}
	other := &skillsv1.HubSkill{Name: "pdf", Description: "Another one.", Source: "clawhub", Label: "clawhub", Identifier: "someone/pdf",
		Trust: "community"}
	w := window{Harness: kittest.Mount(t, env, hubTable([]*skillsv1.HubSkill{pdf, other}, "Nothing."), narrow), t: t, env: env}
	w.see("anthropics/sk")
	w.see("Community")
	w.print()
	w.Render(kit.Provide(env, component.Col(component.Props{Width: style.Full, Height: style.Full}, hubSkill(pdf, "# How to\n\nRead the file."))))
	w.see("Installs: 1200")
	w.see("Read the file.")
	w.print()
}

// TestLowTerminal checks that the install dialog fits in a small terminal.
func TestLowTerminal(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "skills", "check", narrow)
	w.see("No skills are installed from the hub")
	stage(env, &skillsv1.StageRequest{Identifier: "official/creative/simple-english"})
	w.see("Install the download?")
	w.see("Discard")
	w.print()
	w.press("Discard")
	w.gone("Install the download?")
}

func TestSources(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "skills", "tap", narrow)
	w.see("You have not added any repositories")
	w.Press("a")
	w.see("as owner/name")
	w.Press("esc")
	w.gone("as owner/name")
	project := t.TempDir()
	if err := trust(context.Background(), env, project, false); err != nil {
		t.Fatal(err)
	}
	w.see("Trusted project folders")
	w.see("Stop trusting the folder")
	w.gone("Loading")
	w.print()
	w.Press("u")
	w.see("no longer load")
	w.Press("y")
	w.see("No folders are trusted")
}

func TestBuiltin(t *testing.T) {
	env := kittest.Start(t, Views()...)
	w := open(t, env, "skills", "opt-out", narrow)
	w.see("and their updates")
	w.print()
	w.Press("o")
	w.see("Remove them too")
	w.Press("down")
	w.Press("down")
	w.Press("enter")
	w.see("Nothing has changed yet")
	w.see("Deleted")
	w.print()
	w.Press("d")
	w.see("have not edited?")
	w.Press("y")
	w.see("Removed")
	w.print()
	w.Press("esc")
	w.see("does not get the skills")
	w.Press("o")
	w.see("Copy them right away")
	w.Press("down")
	w.Press("enter")
	w.see("Copied")
	w.Press("esc")
	w.see("and their updates")
	w.Press("p")
	w.see("Restore the official text")
	w.press("Repair")
	w.see("nothing to repair")
}

func TestPublish(t *testing.T) {
	env := kittest.Start(t, Views()...)
	made(t, env, "good-notes")
	w := open(t, env, "skills", "publish notes/good-notes", wide)
	w.see("Repository")
	w.see("notes/good-notes")
	w.print()
}

func TestArguments(t *testing.T) {
	env := kittest.Start(t, Views()...)
	name := builtin(t, env).GetName()
	for arg, want := range map[string]string{
		"list --source hub":  "Showing 0 skills",
		"show " + name:       "Instructions",
		name:                 "Instructions",
		"disable " + name:    "Turn off",
		"pending":            "No skill changes are waiting",
		"snapshot export":    "Export the list",
		"bundles show thing": "There are no bundles",
		"nothing-like-that":  "nothing-like-that",
	} {
		w := open(t, env, "skills", arg, wide)
		w.see(want)
		w.Unmount()
	}
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]place{
		"":                                {Tab: tabInstalled},
		"list --source hub":               {Tab: tabInstalled, Only: "hub"},
		"list --enabled-only":             {Tab: tabInstalled, Only: onlyOn},
		"browse --source github --page 3": {Tab: tabHub, Hub: search{Source: "github", Page: 3, Asked: true}},
		`search "pdf files" --limit 5`:    {Tab: tabHub, Hub: search{Query: "pdf files", Page: 1, Asked: true}},
		"install official/a/b --now":      {Page: pageInspect, Ref: "official/a/b"},
		"check":                           {Tab: tabHubbed},
		"update pdf":                      {Page: pageSkill, Tab: tabDetails, Ref: "pdf"},
		"approve abc":                     {Tab: tabWaiting, Ref: "abc"},
		"diff pdf":                        {Page: pageDiff, Ref: "pdf"},
		"publish notes/x --to github":     {Page: pagePublish, Ref: "notes/x"},
		"bundles show office":             {Tab: tabBundles, Ref: "office"},
		"pdf":                             {Page: pageSkill, Tab: tabText, Ref: "pdf"},
	} {
		if got := parse(arg); got != want {
			t.Errorf("parse(%q) = %+v, want %+v", arg, got, want)
		}
	}
}
