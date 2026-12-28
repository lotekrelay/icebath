package secrets

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	secretsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/secrets/v1"
	vaultv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/vault/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"
	"github.com/lotekrelay/matrix/utility"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/kit/kittest"
)

// These scripts replace the password manager programs and answer the server's calls the same way the real programs do.
const (
	fakeOp = `#!/bin/sh
case "$1 $2" in
"--version "*) echo 2.30.0 ;;
"account list") echo '[{"url":"my.1password.com","email":"ada@example.com"},{"url":"work.1password.com","email":"ada@work.example"}]' ;;
"whoami"*) [ "$OP_SERVICE_ACCOUNT_TOKEN" = ops_wrong ] && { echo "unauthorized" >&2; exit 1; }; echo "ada@example.com" ;;
"read"*) for last; do :; done
	case "$last" in *missing*) echo "no such item" >&2; exit 1 ;; esac
	echo "value-from-op" ;;
*) echo "unknown command" >&2; exit 1 ;;
esac
`
	fakeBw = `#!/bin/sh
case "$1" in
unlock) [ "$ICEBATH_BW_MASTER" = open-sesame ] || { echo "Invalid master password." >&2; exit 1; }; echo session-key ;;
list) echo '[{"id":"one","type":1,"name":"Forge","login":{"username":"ada","uris":[{"uri":"https://forge.example.com"}]}}]' ;;
*) echo "unknown command" >&2; exit 1 ;;
esac
`
	fakeBws = `#!/bin/sh
case "$1 $2" in
"--version "*) echo "bws 1.0.0" ;;
"project list") echo '[{"id":"11111111-1111-1111-1111-111111111111","name":"Agents"}]' ;;
"secret list") echo '[{"id":"a","key":"FROM_BITWARDEN_KEY","value":"value-from-bws"}]' ;;
*) echo "unknown command" >&2; exit 1 ;;
esac
`
)

// start returns a client for a new server that finds the password manager programs in a temporary folder. The server cannot reach the
// computer's keychain or the network.
func start(t *testing.T) *kit.Env {
	t.Helper()
	bin := t.TempDir()
	for name, script := range map[string]string{"op": fakeOp, "bw": fakeBw, "bws": fakeBws} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	for _, name := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		t.Setenv(name, "http://127.0.0.1:1")
	}
	for _, name := range []string{"OP_SERVICE_ACCOUNT_TOKEN", "OP_ACCOUNT", "OP_CONNECT_HOST", "BWS_ACCESS_TOKEN", "BWS_SERVER_URL"} {
		t.Setenv(name, "")
	}
	return kittest.Start(t, Views()...)
}

// pages shows the top page and hides the pages below it, like the program's shell.
var pages = component.View(func(c *state.Ctx) element.Node {
	open := kit.UsePages(c)
	all := make([]element.Node, len(open))
	for i, p := range open {
		all[i] = element.Activity(i == len(open)-1, component.Col(component.Props{Style: kit.Fill}, p.Node)).Key(p.Key)
	}
	return element.Fragment(all...)
})

// window is a client with a view open.
type window struct {
	*utility.Harness
	t   *testing.T
	env *kit.Env
}

// open mounts a view with an argument in a terminal with the given size.
func open(t *testing.T, env *kit.Env, id, arg string, size style.Size) window {
	t.Helper()
	if !env.Open(id, arg) {
		t.Fatalf("there is no view %s", id)
	}
	return window{Harness: kittest.Mount(t, env, pages(), size), t: t, env: env}
}

func (w window) until(what string, ok func() bool) {
	w.t.Helper()
	for range 600 {
		if ok() {
			return
		}
		w.Advance(50 * time.Millisecond)
		time.Sleep(20 * time.Millisecond)
	}
	w.t.Fatalf("waiting for %s\n%s", what, w.Screen().String())
}

// see waits until a text is on the screen and advances the view's clock while it waits.
func (w window) see(want string) {
	w.t.Helper()
	w.until("\""+want+"\" to show", func() bool { return kittest.Shows(w.Harness, want) })
}

// gone waits until a text is not on the screen.
func (w window) gone(want string) {
	w.t.Helper()
	w.until("\""+want+"\" to go", func() bool { return !kittest.Shows(w.Harness, want) })
}

// print logs the screen.
func (w window) print() {
	w.t.Helper()
	w.t.Log("\n" + w.Screen().String())
}

// press waits for the toasts to disappear and clicks the last button with a label. If a dialog is open, that is the dialog's button.
func (w window) press(label string) {
	w.t.Helper()
	w.Advance(20 * time.Second)
	found := w.Find(utility.Query{Role: "button", Label: label})
	if len(found) == 0 {
		w.t.Fatalf("there is no button %q\n%s", label, w.Screen().String())
	}
	w.Click(found[len(found)-1])
}

// tab opens a tab by its label.
func (w window) tab(label string) {
	w.t.Helper()
	w.Click(w.Get(utility.Query{Role: "tab", Label: label}))
}

// write types text into the field with a label.
func (w window) write(label, text string) {
	w.t.Helper()
	w.until("the field "+label, func() bool { return len(w.Find(utility.Query{Role: "textbox", Label: label})) > 0 })
	found := w.Find(utility.Query{Role: "textbox", Label: label})
	w.Click(found[len(found)-1])
	w.Type(text)
}

// rewrite replaces the text in the field with a label. The length is the number of characters to delete first.
func (w window) rewrite(label string, length int, text string) {
	w.t.Helper()
	w.write(label, "")
	w.Press("end")
	for range length {
		w.Press("backspace")
	}
	w.Type(text)
}

// hides fails if a secret is on the screen.
func (w window) hides(secret string) {
	w.t.Helper()
	if kittest.Shows(w.Harness, secret) {
		w.t.Fatalf("the secret %q shows\n%s", secret, w.Screen().String())
	}
}

var wide, small = style.Size{W: 100, H: 30}, style.Size{W: 80, H: 24}

func TestStores(t *testing.T) {
	env := start(t)
	w := open(t, env, "secrets", "", wide)
	w.see("Custom command")
	w.see("Set up")
	w.print()
	w.Resize(small)
	w.print()
	w.Resize(wide)

	// The two stores that load all their secrets change places.
	order := func() []string {
		answer, err := desk{env: env}.stores().Sources(t.Context(), &secretsv1.SourcesRequest{Bare: true})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, s := range answer.GetSources() {
			names = append(names, s.GetName())
		}
		return names
	}
	before := order()
	w.Press("down")
	w.see("Move down")
	w.Press("n")
	w.see("Store order")
	if after := order(); after[1] != before[2] || after[2] != before[1] {
		t.Fatalf("the order went from %v to %v", before, after)
	}
	w.Press("r")
	w.see("Checking the stores")
	w.gone("Checking the stores")
}

func TestMappedStore(t *testing.T) {
	env := start(t)
	w := open(t, env, "secrets", "1password", wide)
	w.see("The store does not fill any variables yet")

	// A new variable gets another reference, then another name.
	w.Press("a")
	w.write("Variable", "TEST_API_KEY")
	w.write("Reference", "op://Private/Test/credential")
	w.print()
	w.press("Add")
	w.see("TEST_API_KEY")
	w.gone("Fill a variable from")
	w.see("Change the reference")
	w.Press("e")
	w.see("Fill TEST_API_KEY from")
	w.Type("2")
	w.press("Save")
	w.see("op://Private/Test/credential2")
	w.gone("Fill TEST_API_KEY from")
	w.Press("m")
	w.see("Rename TEST_API_KEY")
	w.Type("_TWO")
	w.press("Rename")
	w.see("TEST_API_KEY_TWO")
	w.gone("New name")

	// Turn it on, see what it loaded, and check it.
	w.Press("t")
	w.see("Turn on 1Password?")
	w.Press("y")
	w.see("Fills 1 variable")
	w.tab("Last load")
	w.see("Set by this store")
	w.hides("value-from-op")
	w.print()
	w.tab("About")
	w.see("ada@example.com")
	w.print()
	w.Press("c")
	w.see("accepts the sign-in")
	w.print()
	w.press("Close")

	// The preview does not change anything until the variables are set from it.
	w.Press("p")
	w.see("Nothing has changed yet")
	w.print()
	w.Press("s")
	w.see("Set the 1Password variables in this profile")
	w.Press("y")
	w.see("This is what loading 1Password did")
	w.hides("value-from-op")
	w.print()
	env.Back()

	w.see("Save a token")
	w.tab("Variables")
	w.Press("d")
	w.see("Stop filling TEST_API_KEY_TWO")
	w.Press("y")
	w.see("The store does not fill any variables yet")
	w.Press("t")
	w.see("Turn off 1Password?")
	w.Press("y")
	w.see("Turn on")
	w.gone("Turn off")
	w.Unmount()

	// A reference that the store does not have, on a small screen.
	for _, reference := range []string{"op://Private/missing/credential", "op://Private/there/credential"} {
		if _, err := (desk{env: env}).stores().Bind(t.Context(), &secretsv1.BindRequest{
			Name: onePassword, Variable: strings.ToUpper(strings.Split(reference, "/")[3]) + "_KEY", Reference: reference,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := (desk{env: env}).stores().Switch(t.Context(), &secretsv1.SwitchRequest{Name: onePassword, On: true}); err != nil {
		t.Fatal(err)
	}
	w = open(t, env, "secrets", "@default onepassword", small)
	w.see("could not read")
	w.see("THERE_KEY")
	w.print()
}

func TestToken(t *testing.T) {
	env := start(t)
	w := open(t, env, "secrets", "status onepassword", wide)
	w.see("Save a token")
	w.Press("w")
	w.write("Token", "ops_wrong")
	w.hides("ops_wrong")
	w.print()
	w.press("Save")
	w.see("rejected the service account token")
	w.hides("ops_wrong")
	w.rewrite("Token", len("ops_wrong"), "ops_right")
	w.press("Save")
	w.see("The token is saved")
	w.hides("ops_right")
	w.print()
	w.Press("esc")
	w.gone("The token is saved")
	w.see("Forget the token")
	w.Press("f")
	w.see("Remove the 1Password token")
	w.Press("y")
	w.gone("Forget the token")
}

func TestSetup(t *testing.T) {
	env := start(t)
	w := open(t, env, "secrets", "", wide)
	w.see("Set up")
	w.Press("s")
	w.see("Step 1 of 4")
	w.see("Service account token")
	w.print()

	// Without a token the setup continues with an account that op knows.
	w.press("Next")
	w.see("work.1password.com")
	w.print()
	w.press("Choose an account that op knows")
	w.see("1Password accounts")
	w.print()
	w.Press("esc")
	w.gone("1Password accounts")
	w.Click(w.Find(utility.Query{Role: "radio"})[1])
	w.press("Next")
	w.see("Step 3 of 4")
	w.print()
	for !kittest.Shows(w.Harness, "Check and finish") {
		w.press("Next")
		w.Advance(time.Second)
		time.Sleep(50 * time.Millisecond)
	}
	w.see("work.1password.com")
	w.print()
	w.press("Set up")
	w.see("Signed in as")
	w.print()
	w.press("Close")
	w.see("Secret stores load API keys")
	w.see("Needs variables")
}

func TestSetupListsWithWhatWasEntered(t *testing.T) {
	env := start(t)
	w := open(t, env, "secrets", "setup bitwarden", wide)
	w.see("Step 1 of 4")
	w.press("Next")
	w.see("Enter a value for")
	w.write("Access token", "0.secret-token")
	w.hides("secret-token")
	w.Press("enter")
	w.see("EU cloud")
	w.print()

	// A custom server needs an address, and icebath refuses an address without https://.
	w.Click(w.Find(utility.Query{Role: "radio"})[2])
	w.press("Next")
	w.see("Enter a value for")
	w.write("Your own value", "vault.example.com")
	w.press("Next")
	w.see("must start with https://")
	w.print()
	w.Click(w.Find(utility.Query{Role: "radio"})[1])
	w.press("Next")
	w.see("Agents")
	w.print()
	w.Click(w.Find(utility.Query{Role: "radio"})[0])
	w.press("Next")
	w.see("Check and finish")
	w.see("EU cloud")
	w.see("The new value you entered")
	w.hides("secret-token")
	w.print()
	w.press("Set up")
	w.see("FROM_BITWARDEN_KEY")
	w.hides("value-from-bws")
	w.print()
}

func TestCommandStore(t *testing.T) {
	env := start(t)
	w := open(t, env, "secrets", "setup command", small)
	w.write("Command", "printf 'FROM_A_COMMAND=%s-value' hidden")
	w.Press("enter")
	w.see("Check and finish")
	w.print()
	w.press("Set up")
	w.see("Sets it")
	w.see("FROM_A_COMMAND")
	w.hides("hidden-value")
	w.print()
	w.Unmount()
	w = open(t, env, "secrets", "sync command", small)
	w.see("FROM_A_COMMAND")
	w.hides("hidden-value")
	w.print()
}

func TestStoreArguments(t *testing.T) {
	env := start(t)
	for arg, want := range map[string]string{
		"nothing like it":              "There is no such secret store",
		"status nowhere":               "There is no secret store called",
		"\"Custom command\"":           "Result|The store is off",
		"@default":                     "This view shows the profile default",
		"set onepassword A op://a/b/c": "Add a variable",
	} {
		w := open(t, env, "secrets", arg, wide)
		w.until(want, func() bool {
			return slices.ContainsFunc(strings.Split(want, "|"), func(s string) bool { return kittest.Shows(w.Harness, s) })
		})
		w.Unmount()
	}
	w := open(t, env, "bitwarden", "", wide)
	w.see("Bitwarden")
	w.see("Save a token")
	w.Unmount()
}

func TestVaultItems(t *testing.T) {
	env := start(t)
	w := open(t, env, "vault", "", wide)
	w.see("The vault is empty")
	w.see("Vault key")
	w.gone("Checking the password managers")
	w.print()

	// An account, step by step.
	w.Press("a")
	w.see("What should the agent be able to fill in?")
	w.print()
	w.Press("down")
	w.Press("up")
	w.Press("enter")
	w.see("Step 1 of 3")
	w.write("Name", "Forge account")
	w.write("Site", "forge.example.com")
	w.press("Next")
	w.see("starting with https://")
	w.rewrite("Site", len("forge.example.com"), "https://forge.example.com")
	w.print()
	w.press("Next")
	w.see("Step 2 of 3")
	w.Click(w.Find(utility.Query{Role: "radio"})[0])
	w.press("Next")
	w.see("Step 3 of 3")
	w.write("Email address", "ada@example.com")
	w.press("Save")
	w.see("Enter a value for")
	w.write("Password", "hunter2-secret")
	w.hides("hunter2")
	w.print()
	w.press("Save")
	w.see("Set, never shown")
	w.hides("hunter2")
	w.print()

	// The account's fields can be changed.
	w.Press("e")
	w.see("Change Forge account")
	w.Type(" two")
	w.press("Save")
	w.see("Forge account two")
	w.gone("Change Forge account")
	for range 4 {
		w.Press("down")
	}
	w.Press("enter")
	w.see("Stored encrypted")
	w.Type("another-secret")
	w.hides("another-secret")
	w.press("Save")
	w.gone("Stored encrypted")
	w.Press("up")
	w.Press("up")
	w.Press("enter")
	w.see("Current")
	w.Press("esc")
	w.gone("Current")

	// Removing the account returns to the list.
	w.Press("d")
	w.see("Permanently remove Forge account two")
	w.Press("y")
	w.see("The vault is empty")
	w.see("Removed Forge account two")
}

func TestVaultAddFromArgument(t *testing.T) {
	env := start(t)
	w := open(t, env, "vault", "add address \"My home\" https://shop.example.com city=Springfield country=US", small)
	w.see("Step 1 of 3")
	w.see("My home")
	w.press("Next")
	w.see("Springfield")
	w.write("Address line 1", "1 Main St")
	w.print()
	w.press("Next")
	w.see("Step 3 of 3")
	w.write("Postal code", "12345")
	w.Press("ctrl+b")
	w.see("Step 2 of 3")
	w.see("1 Main St")
	w.Press("ctrl+s")
	w.see("Step 3 of 3")
	w.see("12345")
	w.press("Save")
	w.see("State or region")
	w.see("Stored in")
	w.see("My home")
	w.print()
	w.Unmount()

	w = open(t, env, "vault", "shop", small)
	w.see("Showing only items that match")
	w.see("My home")
	w.print()
	w.Press("x")
	w.gone("Showing only items that match")
	w.Press("e")
	w.see("1 Main St")

	// A field that is not needed can be cleared.
	w.see("Change")
	w.Press("e")
	w.see("Change My home")
	w.Press("esc")
	w.gone("Change My home")
	for range 7 {
		w.Press("down")
	}
	w.Press("enter")
	w.see("Change My home")
	w.Press("esc")
	w.gone("Change My home")
	w.Press("up")
	w.Press("up")
	w.Press("up")
	w.Press("up")
	w.Press("e")
	w.write("Address line 2", "Flat 3")
	w.press("Save")
	w.see("Flat 3")
	w.gone("The flat, floor or building")
	w.Press("x")
	w.see("Delete the \"Address line 2\" value")
	w.Press("y")
	w.gone("Flat 3")
}

func TestVaultManagers(t *testing.T) {
	env := start(t)
	w := open(t, env, "vault", "managers", wide)
	w.see("In use, locked")
	w.print()
	w.Unmount()

	w = open(t, env, "vault", "bitwarden", wide)
	w.see("Unlock it before the agent")
	w.Press("u")
	w.see("Unlock Bitwarden")
	w.Type("wrong-master")
	w.hides("wrong-master")
	w.press("Unlock")
	w.see("Invalid master password")
	w.print()
	w.rewrite("Master password", len("wrong-master"), "open-sesame")
	w.press("Unlock")
	w.see("In use, unlocked")
	w.gone("Master password")
	w.tab("Items")
	w.see("Forge")
	w.print()
	w.Press("e")
	w.see("can only be changed there")
	env.Back()
	w.see("Lock all password managers")
	w.Press("z")
	w.see("Every password manager is locked")
	w.tab("Password managers")
	w.gone("In use, unlocked")

	w.Press("s")
	w.see("Lock Bitwarden and stop")
	w.Press("y")
	w.see("The agent does not use its accounts")
	w.Press("t")
	w.see("Let the agent sign in")
	w.Press("y")
	w.see("Unlock it before the agent")

	// Unlock and lock only this password manager.
	w.Press("u")
	w.write("Master password", "open-sesame")
	w.press("Unlock")
	w.gone("Master password")
	w.see("In use, unlocked")
	w.Press("l")
	w.gone("In use, unlocked")
}

// TestVaultKeyInFile checks that the view shows the key file once a key exists.
func TestVaultKeyInFile(t *testing.T) {
	env := start(t)
	if _, err := (desk{env: env}).vault().Add(t.Context(), &vaultv1.AddRequest{
		Kind: "address", Label: "Home", Origin: "https://shop.example.com",
		Values: map[string]string{"address_line1": "1 Main St", "city": "Springfield", "postal_code": "12345", "country": "US"},
	}); err != nil {
		t.Fatal(err)
	}
	w := open(t, env, "vault", "key", wide)
	w.see("vault.key")
	w.print()
}

func TestVaultKey(t *testing.T) {
	env := start(t)
	d := desk{env: env}
	w := open(t, env, "vault", "key", wide)
	w.see("There is no key yet")
	w.print()

	// The server cannot reach the keychain in this test. It reports the error, and the key does not move.
	w.Press("c")
	w.see("Move the vault key to the server computer's keychain")
	w.Press("y")
	w.see("Cannot access the system keychain")
	w.Unmount()

	// A profile with its key in the keychain can move the key back to a file.
	listed, err := d.vault().List(t.Context(), &vaultv1.ListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(filepath.Dir(filepath.Dir(listed.GetKey().GetPath())), "config.yaml")
	text, err := os.ReadFile(settings)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, append(text, "\nvault:\n  key_storage: keychain\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	w = open(t, env, "vault", "key", wide)
	w.see("Keep the key in a file")
	w.Press("f")
	w.see("Move the vault key to a file")
	w.Press("y")
	w.see("icebath makes it in a file")
	w.print()
}

func TestParse(t *testing.T) {
	for arg, want := range map[string]storesPlace{
		"":                              {},
		"@work":                         {Profile: "work"},
		"@work status Custom command":   {Profile: "work", Page: storeDetail, Ref: "Custom command"},
		"status":                        {},
		"sync command apply":            {Page: storePreview, Ref: "command apply"},
		"rename onepassword OLD NEW":    {Page: storeDetail, Ref: "onepassword OLD NEW"},
		"order bitwarden":               {},
		"bitwarden":                     {Search: "bitwarden"},
		"setup \"Custom command\" more": {Page: storeSetup, Ref: "\"Custom command\" more"},
	} {
		if got := parseStores(arg); got != want {
			t.Errorf("parseStores(%q) = %+v, want %+v", arg, got, want)
		}
	}
	for arg, want := range map[string]vaultPlace{
		"":                          {Tab: tabItems},
		"@work managers":            {Profile: "work", Tab: tabManagers},
		"item vault_1":              {Page: vaultItem, Tab: tabItems, Handle: "vault_1"},
		"change vault_1 site x":     {Page: vaultItem, Tab: tabItems, Handle: "vault_1"},
		"item":                      {Tab: tabItems},
		"key move file":             {Tab: tabKey},
		"add card \"My card\" site": {Page: vaultAdd, Tab: tabItems, Add: "card \"My card\" site"},
		"1Password":                 {Tab: tabItems, Search: "1Password"},
	} {
		if got := parseVault(arg); got != want {
			t.Errorf("parseVault(%q) = %+v, want %+v", arg, got, want)
		}
	}
	if got := split(`one "two words" key="a b" ''`); !slices.Equal(got, []string{"one", "two words", "key=a b", ""}) {
		t.Errorf("split gives %q", got)
	}
	sources := []*secretsv1.Source{{Name: "command", Label: "Custom command"}, {Name: "bitwarden", Label: "Bitwarden"}}
	if s := namedStore(sources, "custom Command VARIABLE"); s.GetName() != "command" {
		t.Errorf("namedStore gives %v", s)
	}
}

// TestStarted checks that a secret in an argument is left out, so that the user types it into a masked field.
func TestStarted(t *testing.T) {
	kinds := []*vaultv1.Kind{{Kind: "login", Noun: "account", Fields: []*vaultv1.Field{{Key: "identifier"}, {Key: "password", Secret: true}}}}
	kind, values := started(kinds, "account Forge https://forge.example.com identifier=ada password=hunter2 other=x")
	if kind != kinds[0] || len(values) != 3 || values["identifier"] != "ada" || values[labelKey] != "Forge" {
		t.Errorf("started gives %v and %v", kind, values)
	}
}

func TestReordered(t *testing.T) {
	all := []*secretsv1.Source{{Name: "a", Shape: mapped}, {Name: "b", Shape: "bulk"}, {Name: "c", Shape: "bulk"}}
	if got := reordered(all, "c", -1); !slices.Equal(got, []string{"a", "c", "b"}) {
		t.Errorf("moving c up gives %v", got)
	}
	if reordered(all, "b", -1) != nil || reordered(all, "a", -1) != nil || reordered(all, "c", 1) != nil {
		t.Error("reordered allowed a move that is not possible")
	}
}
