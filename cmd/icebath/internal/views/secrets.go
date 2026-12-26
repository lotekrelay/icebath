package views

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	bitwardenv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/bitwarden/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/bitwarden/v1/bitwardenv1connect"
	onepasswordv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/onepassword/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/onepassword/v1/onepasswordv1connect"
	secretsv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/secrets/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/secrets/v1/secretsv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// secretsSection is the settings section of the secret stores.
const secretsSection = "secrets"

// secretsBitwarden and secretsOnePassword are the names SecretService lists the stores under that BitwardenService and
// OnePasswordService set up.
const (
	secretsBitwarden   = "bitwarden"
	secretsOnePassword = "onepassword"
)

// secretsMapped is the shape a store has when it fills each variable from its own reference.
const secretsMapped = "mapped"

// secretsView is the secret stores view: which are on, the order they are asked in, the variables each fills, and what their
// last load did.
func secretsView() View {
	return View{
		Target: "secrets", Title: "Secret stores", About: "Load API keys and other variables into the profile from a password manager or a command",
		Group: GroupSafety, Words: "keys environment variables tokens password manager store env load references",
		Render: func(open Open) m.Node { return secretsPage(open) },
	}
}

// secretsNarrow splits what the secrets view is opened with into the profile an "@profile" word gives and the words after it.
func secretsNarrow(argument string) (profile, rest string) {
	argument = strings.TrimSpace(argument)
	if !strings.HasPrefix(argument, "@") {
		return "", argument
	}
	word, rest, _ := strings.Cut(argument, " ")
	return strings.TrimPrefix(word, "@"), strings.TrimSpace(rest)
}

// secretsOpen reads what the secrets view is opened with: an "@profile", then a verb with the store it acts on, or the store to choose.
// It returns the profile and the store.
func secretsOpen(argument string) (profile, store string) {
	profile, rest := secretsNarrow(argument)
	word, after, _ := strings.Cut(rest, " ")
	first, _, _ := strings.Cut(strings.TrimSpace(after), " ")
	switch strings.ToLower(word) {
	case "", "reload", "order":
		return profile, ""
	case "status", "on", "off", "set", "rename", "remove", "sync", "forget":
		return profile, first
	}
	return profile, rest
}

// secretsLine is one row in the stores list: a store, or a variable a mapped store fills.
type secretsLine struct {
	// source is the store
	source *secretsv1.Source
	// binding is the variable the row stands for, nil on the store's own row
	binding *secretsv1.Binding
}

// secretsKey tells each row in the stores list apart from the others.
func secretsKey(line secretsLine) string {
	if line.binding == nil {
		return "store:" + line.source.GetName()
	}
	return "variable:" + line.source.GetName() + ":" + line.binding.GetVariable()
}

// secretsStoreOf returns the store a row key belongs to.
func secretsStoreOf(key string) string {
	_, rest, _ := strings.Cut(key, ":")
	name, _, _ := strings.Cut(rest, ":")
	return name
}

// secretsExtra is what the store setup services say about the chosen store, when one of them sets it up.
type secretsExtra struct {
	// bitwarden is the Bitwarden settings, nil unless the chosen store is Bitwarden
	bitwarden *bitwardenv1.StateResponse
	// onepassword is the 1Password settings, nil unless the chosen store is 1Password
	onepassword *onepasswordv1.StateResponse
	// accounts are the 1Password accounts op knows, nil unless the chosen store is 1Password
	accounts *onepasswordv1.AccountsResponse
}

// secretsPage draws the secret stores in the order they are asked, with the variables each mapped store fills under it, and turns
// stores on and off, orders them, maps variables, previews and applies loads, sets stores up and replaces or forgets their tokens.
var secretsPage = m.Component(func(c *m.Ctx, open Open) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	nav := kit.UseNav(c)
	run := kit.UseRun(c)
	clip := m.UseClipboard(c)
	profile, store := secretsOpen(open.Argument)
	first := ""
	if store != "" {
		first = "store:" + store
	}
	chosen, setChosen := m.UseState(c, first)
	listed := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*secretsv1.SourcesResponse, error) {
		return secretsv1connect.NewSecretServiceClient(conn).Sources(ctx, &secretsv1.SourcesRequest{Profile: profile})
	}, nil, profile)
	name := secretsStoreOf(chosen)
	extra := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (secretsExtra, error) {
		switch name {
		case secretsBitwarden:
			state, err := bitwardenv1connect.NewBitwardenServiceClient(conn).State(ctx, &bitwardenv1.StateRequest{Profile: profile})
			return secretsExtra{bitwarden: state}, err
		case secretsOnePassword:
			service := onepasswordv1connect.NewOnePasswordServiceClient(conn)
			state, err := service.State(ctx, &onepasswordv1.StateRequest{Profile: profile})
			if err != nil {
				return secretsExtra{}, err
			}
			accounts, err := service.Accounts(ctx, &onepasswordv1.AccountsRequest{Profile: profile})
			return secretsExtra{onepassword: state, accounts: accounts}, err
		}
		return secretsExtra{}, nil
	}, nil, profile, name)

	changed := func() {
		listed.Reload()
		extra.Reload()
	}
	told := func(note string) {
		if note != "" {
			app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Secret stores"), Text: note, Key: "secrets"})
		}
		changed()
	}
	sources := listed.Value.GetSources()
	lines := make([]secretsLine, 0, len(sources)*2)
	for _, source := range sources {
		lines = append(lines, secretsLine{source: source})
		if source.GetShape() == secretsMapped {
			for _, binding := range source.GetBindings() {
				lines = append(lines, secretsLine{source: source, binding: binding})
			}
		}
	}
	bind := func(source *secretsv1.Source) {
		nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{
				Title: w.T("Fill a variable from %s", source.GetLabel()), Action: w.T("Add"), Close: close,
				About: w.T("The store fills the variable from the reference each time the profile loads its secrets."),
				Fields: []kit.Field{
					{Key: "variable", Label: w.T("Variable"), Hint: "MY_API_KEY", Needed: true},
					{Key: "reference", Label: w.T("Reference"), Hint: source.GetExample(), Needed: true, Help: source.GetFind()},
				},
				Submit: func(ctx context.Context, values map[string]string) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*secretsv1.ChangeResponse, error) {
						return secretsv1connect.NewSecretServiceClient(conn).Bind(ctx, &secretsv1.BindRequest{Profile: profile, Name: source.GetName(),
							Variable: strings.TrimSpace(values["variable"]), Reference: strings.TrimSpace(values["reference"]), Add: true,
							RequestId: uuid.NewString()})
					})
					if err == nil {
						told(answer.GetNote())
					}
					return err
				},
			})
		})
	}
	reorder := func(at, by int) {
		names := make([]string, 0, len(sources))
		for _, source := range sources {
			names = append(names, source.GetName())
		}
		names[at], names[at+by] = names[at+by], names[at]
		run.Do(w.T("Secret stores"), func(ctx context.Context, conn core.Conn) error {
			answer, err := secretsv1connect.NewSecretServiceClient(conn).Reorder(ctx, &secretsv1.ReorderRequest{Profile: profile, Names: names})
			if err == nil {
				told(answer.GetNote())
			}
			return err
		})
	}

	enabled := 0
	for _, source := range sources {
		if source.GetEnabled() {
			enabled++
		}
	}
	note := w.N(enabled, "%d store on", "%d stores on", enabled)
	if enabled == 0 {
		note = w.T("No store is on")
	}
	if conflicts := len(listed.Value.GetConflicts()); conflicts > 0 {
		note += ", " + w.N(conflicts, "%d variable from more than one store", "%d variables from more than one store", conflicts)
	}
	if profile != "" {
		note = "@" + profile + "  " + note
	}
	actions := []kit.Action{
		{Key: "R", Title: w.T("refresh"), Run: changed},
		{Key: "l", Title: w.T("reload all stores"), Off: off(enabled == 0, w.T("No store is on.")), Run: func() {
			run.Do(w.T("Secret stores"), func(ctx context.Context, conn core.Conn) error {
				_, err := secretsv1connect.NewSecretServiceClient(conn).Reload(ctx, &secretsv1.ReloadRequest{Profile: profile})
				if err == nil {
					told(w.T("Reloaded all stores."))
				}
				return err
			})
		}},
	}
	if len(lines) == 0 {
		actions = append(actions, kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(secretsSection) }})
	}
	page := kit.PageProps{Title: w.T("Secret stores"), Note: note, Actions: actions, Close: open.Close,
		Busy: run.Busy || (listed.Loading && listed.Ready) || extra.Loading}
	if !listed.Ready {
		return kit.Page(page, kit.Empty(kit.EmptyProps{Loading: listed.Problem == "", Problem: listed.Problem}))
	}

	return kit.Browse(kit.BrowseProps[secretsLine]{
		Page: page, ID: "secrets", Items: lines, Choose: first,
		Chosen: func(line secretsLine) { setChosen(secretsKey(line)) },
		Empty: kit.EmptyProps{Title: w.T("No secret stores"),
			About:  w.T("A secret store loads API keys and other variables into the profile. There are no stores for this profile."),
			Action: &kit.Action{Title: w.T("Open the settings"), Run: func() { nav.Setting(secretsSection) }}},
		Row: func(line secretsLine) kit.Row {
			source := line.source
			group := w.T("Load all their secrets")
			if source.GetShape() == secretsMapped {
				group = w.T("Fill the variables you map")
			}
			if line.binding != nil {
				return kit.Row{Key: secretsKey(line), Title: kit.OneLine(line.binding.GetVariable()), Note: kit.OneLine(line.binding.GetReference()), Depth: 1,
					Plain: true, Dim: !source.GetEnabled(), Group: group, Find: source.GetName()}
			}
			standing, tone := secretsStanding(w, source)
			row := kit.Row{Key: secretsKey(line), Title: kit.OneLine(cmp.Or(source.GetLabel(), source.GetName())), Note: standing, Tone: tone, Group: group,
				Find: source.GetName()}
			if !source.GetEnabled() {
				row.Plain, row.Dim = true, true
			}
			if source.GetError() != "" {
				row.Badge = w.T("failed")
			}
			return row
		},
		Detail: func(line secretsLine) m.Node {
			if line.binding != nil {
				return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
					kit.Heading(th, kit.OneLine(line.binding.GetVariable()), w.T("Filled by %s", cmp.Or(line.source.GetLabel(), line.source.GetName()))),
					kit.Facts([]kit.Fact{
						{Name: w.T("Variable"), Value: line.binding.GetVariable(), Code: true},
						{Name: w.T("Reference"), Value: line.binding.GetReference(), Code: true},
					}),
					kit.Quiet(th, line.source.GetFind()),
				)
			}
			return secretsStore(w, th, line.source, listed.Value.GetConflicts(), extra)
		},
		Actions: func(line secretsLine) []kit.Action {
			source := line.source
			label := cmp.Or(source.GetLabel(), source.GetName())
			if line.binding != nil {
				return secretsVariable(app, w, nav, clip, profile, source, line.binding, told, bind)
			}
			at := 0
			for n, each := range sources {
				if each.GetName() == source.GetName() {
					at = n
				}
			}
			up := at > 0 && sources[at-1].GetShape() == source.GetShape()
			down := at < len(sources)-1 && sources[at+1].GetShape() == source.GetShape()
			switchTitle := w.T("turn on")
			if source.GetEnabled() {
				switchTitle = w.T("turn off")
			}
			ready := source.GetNeeds() == ""
			var acts []kit.Action
			if ready {
				acts = append(acts, kit.Action{Key: "enter", Title: w.T("preview"), Main: true, Run: func() {
					nav.Ask(func(close func()) m.Node {
						return secretsPreview(secretsPreviewProps{profile: profile, name: source.GetName(), label: label, done: changed, close: close})
					})
				}})
			}
			acts = append(acts,
				kit.Action{Key: "space", Title: switchTitle, Run: func() {
					run.Do(w.T("Secret stores"), func(ctx context.Context, conn core.Conn) error {
						answer, err := secretsv1connect.NewSecretServiceClient(conn).Switch(ctx, &secretsv1.SwitchRequest{Profile: profile,
							Name: source.GetName(), On: !source.GetEnabled()})
						if err == nil {
							told(answer.GetNote())
						}
						return err
					})
				}})
			if source.GetShape() == secretsMapped {
				acts = append(acts, kit.Action{Key: "n", Title: w.T("add variable"), Run: func() { bind(source) }})
			}
			var setup []kit.Action
			switch source.GetName() {
			case secretsBitwarden:
				setup = secretsBitwardenActions(app, w, nav, run, profile, extra.Value.bitwarden, told)
			case secretsOnePassword:
				setup = secretsOnePasswordActions(app, w, nav, profile, label, extra.Value.onepassword, told)
			}
			settings := kit.Action{Key: "s", Title: w.T("settings"), Run: func() { nav.Setting(cmp.Or(source.GetSection(), secretsSection)) }}
			if !ready {
				// Enter sets up a store that cannot load yet: Bitwarden and 1Password in their setup dialogs, and any other store in its
				// settings.
				lead := kit.Action{Key: "enter", Title: w.T("set up"), Main: true, Run: settings.Run}
				if len(setup) > 0 {
					lead, setup = setup[0], setup[1:]
					lead.Key, lead.Also, lead.Main = "enter", []string{lead.Key}, true
				}
				acts = append([]kit.Action{lead}, acts...)
			}
			token := off(source.GetTokenEnv() == "" || !source.GetTokenSet(), w.T("This store has no saved token."))
			acts = append(append(acts, setup...),
				settings,
				kit.Action{Key: "K", Title: w.T("ask earlier"), Quiet: true, Off: off(!up, w.T("This store is asked first among stores like it.")),
					Run: func() { reorder(at, -1) }},
				kit.Action{Key: "J", Title: w.T("ask later"), Quiet: true, Off: off(!down, w.T("This store is asked last among stores like it.")),
					Run: func() { reorder(at, 1) }},
				kit.Action{Key: "d", Title: w.T("forget token"), Danger: true, Off: token,
					Run: func() {
						nav.Ask(func(close func()) m.Node {
							return kit.Confirm(kit.ConfirmProps{Title: w.T("Forget the %s token?", label), Detail: source.GetTokenEnv(), Danger: true,
								Action: w.T("Forget"), Close: close,
								About: w.T("The token leaves the profile's keys file, and the store cannot load until it gets a new token."),
								Run: func(ctx context.Context) error {
									answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*secretsv1.ChangeResponse, error) {
										return secretsv1connect.NewSecretServiceClient(conn).Forget(ctx, &secretsv1.ForgetRequest{Profile: profile,
											Name: source.GetName(), RequestId: uuid.NewString()})
									})
									if err == nil {
										told(answer.GetNote())
									}
									return err
								}})
						})
					}},
				kit.Action{Key: "c", Title: w.T("copy name"), Quiet: true, Run: func() { clip.Copy(source.GetName()) }},
			)
			return acts
		},
	})
})

// secretsVariable returns what the user can do with a variable a mapped store fills: change its reference, rename it, remove it, copy
// its reference, or add another variable.
func secretsVariable(app *core.App, w *lang.Language, nav kit.Nav, clip m.ClipboardHandle, profile string, source *secretsv1.Source,
	binding *secretsv1.Binding, told func(string), bind func(*secretsv1.Source)) []kit.Action {
	variable, reference := binding.GetVariable(), binding.GetReference()
	change := func() {
		nav.Ask(func(close func()) m.Node {
			return kit.Prompt(kit.PromptProps{Title: w.T("Reference for %s", variable), Value: reference, Hint: source.GetExample(),
				About: source.GetFind(), Action: w.As("verb", "Change"), Close: close,
				Submit: func(ctx context.Context, typed string) error {
					answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*secretsv1.ChangeResponse, error) {
						return secretsv1connect.NewSecretServiceClient(conn).Bind(ctx, &secretsv1.BindRequest{Profile: profile, Name: source.GetName(),
							Variable: variable, Reference: strings.TrimSpace(typed), RequestId: uuid.NewString()})
					})
					if err == nil {
						told(answer.GetNote())
					}
					return err
				}})
		})
	}
	return []kit.Action{
		{Key: "enter", Also: []string{"e"}, Title: w.T("change reference"), Main: true, Run: change},
		{Key: "r", Title: w.T("rename"), Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Prompt(kit.PromptProps{Title: w.T("Rename %s", variable), Value: variable, Action: w.T("Rename"), Close: close,
					About: w.T("The store fills the new variable from the same reference."),
					Submit: func(ctx context.Context, typed string) error {
						answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*secretsv1.ChangeResponse, error) {
							return secretsv1connect.NewSecretServiceClient(conn).Rename(ctx, &secretsv1.RenameRequest{Profile: profile,
								Name: source.GetName(), Variable: variable, To: strings.TrimSpace(typed), RequestId: uuid.NewString()})
						})
						if err == nil {
							told(answer.GetNote())
						}
						return err
					}})
			})
		}},
		{Key: "d", Title: w.T("remove"), Danger: true, Run: func() {
			nav.Ask(func(close func()) m.Node {
				return kit.Confirm(kit.ConfirmProps{Title: w.T("Stop filling %s?", variable), Detail: reference, Danger: true, Action: w.T("Remove"),
					Close: close,
					About: w.T("The profile no longer gets the variable from %s. The item in the store stays.", cmp.Or(source.GetLabel(), source.GetName())),
					Run: func(ctx context.Context) error {
						answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*secretsv1.ChangeResponse, error) {
							return secretsv1connect.NewSecretServiceClient(conn).Unbind(ctx, &secretsv1.UnbindRequest{Profile: profile,
								Name: source.GetName(), Variable: variable, RequestId: uuid.NewString()})
						})
						if err == nil {
							told(answer.GetNote())
						}
						return err
					}})
			})
		}},
		{Key: "n", Title: w.T("add variable"), Run: func() { bind(source) }},
		{Key: "c", Title: w.T("copy reference"), Run: func() { clip.Copy(reference) }},
	}
}

// secretsStanding says in a few words whether a store is on, what it lacks or what it fills, and its tone.
func secretsStanding(w *lang.Language, source *secretsv1.Source) (string, core.Tone) {
	switch {
	case !source.GetEnabled():
		return w.T("Off"), core.ToneInfo
	case source.GetError() != "":
		return kit.OneLine(cmp.Or(source.GetNeeds(), w.T("The last load failed"))), core.ToneError
	case source.GetNeeds() != "":
		return source.GetNeeds(), core.ToneWarn
	}
	return w.N(source.GetFills(), "Fills %d variable", "Fills %d variables", source.GetFills()), core.ToneGood
}

// secretsStore draws one store: what it is and how it loads, what it says about itself, how its last load went, and what the service
// that sets it up says about it.
func secretsStore(w *lang.Language, th m.Theme, source *secretsv1.Source, conflicts []string, extra kit.Load[secretsExtra]) m.Node {
	loads := w.T("Every secret in the store, each under its own name")
	if source.GetShape() == secretsMapped {
		loads = w.T("Each variable from the reference mapped to it")
	}
	standing, tone := secretsStanding(w, source)
	token := ""
	if env := source.GetTokenEnv(); env != "" {
		token = w.T("%s, not set", env)
		if source.GetTokenSet() {
			token = w.T("%s, set", env)
		}
	}
	// The heading says what the store lacks, so the facts leave it out, and the facts the store gives about itself follow, each once.
	facts := []kit.Fact{
		{Name: w.T("Loads"), Value: loads},
		{Name: w.T("State"), Value: standing, Tone: tone},
		{Name: w.T("Token"), Value: token},
	}
	for _, fact := range source.GetFacts() {
		if value := fact.GetValue(); value != source.GetLacks() && value != standing {
			facts = append(facts, kit.Fact{Name: fact.GetLabel(), Value: value})
		}
	}
	facts = append(facts, kit.Fact{Name: w.T("Store"), Value: source.GetName(), Code: true})
	var failed m.Node
	if source.GetError() != "" {
		failed = kit.Part(th, w.T("Last load failed"),
			m.Text(kit.Clean(source.GetError()), m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)),
			kit.Quiet(th, source.GetRemedy()))
	}
	var references m.Node
	if source.GetShape() == secretsMapped && (source.GetFind() != "" || source.GetExample() != "") {
		references = kit.Part(th, w.T("References"), kit.Quiet(th, source.GetFind()), kit.Block(th, source.GetExample()))
	}
	loaded := []kit.Fact{
		{Name: w.As("state", "Set"), Value: strings.Join(source.GetApplied(), ", "), Code: true},
		{Name: w.T("Left as you set them"), Value: strings.Join(source.GetExisting(), ", "), Code: true},
		{Name: w.T("Left to an earlier store"), Value: strings.Join(source.GetClaimed(), ", "), Code: true},
		{Name: w.T("Kept by icebath"), Value: strings.Join(source.GetProtected(), ", "), Code: true},
		{Name: w.T("Not variable names"), Value: strings.Join(source.GetInvalid(), ", "), Code: true},
	}
	// The detail's sheets share one name column, so their values start in one place.
	width := kit.FactsWidth(facts, loaded)
	var last m.Node
	if len(source.GetApplied())+len(source.GetExisting())+len(source.GetClaimed())+len(source.GetProtected())+len(source.GetInvalid()) > 0 {
		last = kit.Part(th, w.T("Last load"), kit.FactsWide(loaded, width))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, kit.OneLine(cmp.Or(source.GetLabel(), source.GetName())), source.GetLacks()),
		kit.FactsWide(facts, width),
		failed,
		last,
		kit.Part(th, w.T("Warnings"), kit.Items(th, core.ToneWarn, source.GetWarnings()...)),
		references,
		secretsExtraPart(w, th, source.GetName(), len(source.GetFacts()) > 0, width, extra),
		kit.Part(th, w.T("From more than one store"), kit.Items(th, core.ToneWarn, conflicts...)),
	)
}

// secretsExtraPart draws what BitwardenService or OnePasswordService says about the store it sets up, and draws nothing elsewhere. When
// described says the store's own facts show already, it leaves out what they say. Its name column is at least width cells wide.
func secretsExtraPart(w *lang.Language, th m.Theme, name string, described bool, width int, extra kit.Load[secretsExtra]) m.Node {
	if name != secretsBitwarden && name != secretsOnePassword {
		return nil
	}
	if extra.Problem != "" {
		return m.Text(extra.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	}
	if bw := extra.Value.bitwarden; bw != nil && name == secretsBitwarden {
		region := bw.GetRegion()
		for _, each := range bw.GetRegions() {
			if each.GetId() == bw.GetRegion() {
				region = cmp.Or(each.GetTitle(), each.GetId())
			}
		}
		server := bw.GetServerUrl()
		if server == "" && bw.GetEnvServerUrl() != "" {
			server = w.T("%s, from BWS_SERVER_URL", bw.GetEnvServerUrl())
		}
		facts := []kit.Fact{{Name: w.T("Keys file"), Value: kit.Tilde(bw.GetEnvPath()), Code: true}}
		if !described {
			facts = append([]kit.Fact{
				{Name: w.T("Region"), Value: region},
				{Name: w.T("Server"), Value: server, Code: true},
				{Name: w.T("Project"), Value: bw.GetProjectId(), Code: true},
				{Name: w.T("Program"), Value: strings.TrimSpace(kit.Tilde(bw.GetBinary()) + " " + bw.GetVersion()), Code: true},
				{Name: w.T("Installs bws"), Value: w.OnOff(bw.GetAutoInstall())},
				{Name: w.T("Keeps a load"), Value: secretsSpan(w, bw.GetCacheTtl())},
				{Name: w.T("Replaces your values"), Value: w.OnOff(bw.GetOverride())},
			}, facts...)
		}
		return kit.Part(th, w.T("Setup"), kit.FactsWide(facts, width), kit.Quiet(th, bw.GetTokenHelp()))
	}
	if op := extra.Value.onepassword; op != nil && name == secretsOnePassword {
		accounts := make([]string, 0, len(extra.Value.accounts.GetAccounts()))
		for _, account := range extra.Value.accounts.GetAccounts() {
			accounts = append(accounts, strings.TrimSpace(account.GetAddress()+"  "+account.GetEmail()))
		}
		// The accounts op knows are worth a part only once op is there to know them.
		var known m.Node
		switch {
		case len(accounts) > 0:
			known = kit.Part(th, w.T("Accounts op knows"), kit.Items(th, core.ToneInfo, accounts...))
		case op.GetBinary() != "":
			known = kit.Part(th, w.T("Accounts op knows"),
				kit.Quiet(th, strings.TrimSpace(extra.Value.accounts.GetError()+" "+extra.Value.accounts.GetRemedy())))
		}
		account := op.GetAccount()
		if account == "" && op.GetTokenSet() {
			account = w.T("The service account token")
		} else if account == "" {
			account = w.T("Default op account")
		}
		facts := []kit.Fact{
			{Name: w.T("Signed in as"), Value: op.GetSession()},
			{Name: w.T("Program setting"), Value: op.GetBinaryPath(), Code: true},
			{Name: w.T("Keys file"), Value: kit.Tilde(op.GetEnvPath()), Code: true},
		}
		if !described {
			facts = append(facts,
				kit.Fact{Name: w.T("Signs in with"), Value: account},
				kit.Fact{Name: w.T("Program"), Value: strings.TrimSpace(kit.Tilde(op.GetBinary()) + " " + op.GetVersion()), Code: true},
				kit.Fact{Name: w.T("Keeps a value"), Value: secretsSpan(w, op.GetCacheTtl())},
				kit.Fact{Name: w.T("Replaces your values"), Value: w.OnOff(op.GetOverride())},
			)
		}
		return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
			kit.Part(th, w.T("Setup"), kit.FactsWide(facts, width), kit.Quiet(th, op.GetTokenHelp())),
			known,
		)
	}
	return nil
}

// secretsSpan writes a number of seconds as a length of time, and leaves it blank without seconds.
func secretsSpan(w *lang.Language, seconds int64) string {
	if seconds <= 0 {
		return ""
	}
	return w.Span(time.Duration(seconds) * time.Second)
}

// secretsPreviewProps configure the preview for one store load.
type secretsPreviewProps struct {
	// profile is the profile with the store, empty to use the window profile
	profile string
	// name is the store, and label its name for people
	name, label string
	// done hears that the load set the variables
	done func()
	// close closes the preview
	close func()
}

// secretsPreview loads one store without its cache and shows what the load does with each variable, then sets the variables now when
// the user asks.
var secretsPreview = m.Component(func(c *m.Ctx, p secretsPreviewProps) m.Node {
	app := kit.UseApp(c)
	w := kit.UseWords(c)
	th := m.UseTheme(c)
	win := m.UseWindowSize(c)
	mount := viewMountContext(c)
	applied, setApplied := m.UseState(c, false)
	busy, setBusy := m.UseState(c, false)
	problem, setProblem := m.UseState(c, "")
	preview := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (*secretsv1.PreviewResponse, error) {
		return secretsv1connect.NewSecretServiceClient(conn).Preview(ctx, &secretsv1.PreviewRequest{Profile: p.profile, Name: p.name})
	}, nil, p.profile, p.name)
	result, setResult := m.UseState[*secretsv1.PreviewResponse](c, nil)
	apply := func() {
		if busy {
			return
		}
		setBusy(true)
		setProblem("")
		ctx := mount()
		go func() {
			answer, err := core.Call(app, func(_ context.Context, conn core.Conn) (*secretsv1.PreviewResponse, error) {
				return secretsv1connect.NewSecretServiceClient(conn).Preview(ctx, &secretsv1.PreviewRequest{Profile: p.profile, Name: p.name,
					Apply: true})
			})
			if ctx.Err() != nil {
				return
			}
			setBusy(false)
			if err != nil {
				setProblem(app.Say(err))
				return
			}
			setResult(answer)
			setApplied(true)
			p.done()
		}()
	}
	shown := preview.Value
	if result != nil {
		shown = result
	}
	rows := []m.Node{}
	switch {
	case !preview.Ready && preview.Problem == "":
		rows = append(rows, m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary, Label: w.T("Loading the store")}))
	case preview.Problem != "" && !preview.Ready:
		rows = append(rows, m.Text(preview.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	case len(shown.GetOutcomes()) == 0:
		rows = append(rows, kit.Quiet(th, w.T("There are no variables in the store to load.")))
	default:
		for _, outcome := range shown.GetOutcomes() {
			rows = append(rows, m.Row(m.Props{Key: outcome.GetName(), Style: m.NewStyle().WPct(100).GapAll(1)},
				kit.Dot(th, secretsOutcome(outcome.GetAction())),
				m.Text(kit.OneLine(outcome.GetName()), m.NewStyle().FGColor(th.FGHighlight).Shrink(1).MinW(8).NoWrapText().Truncate()),
				m.Text(kit.OneLine(outcome.GetSaid()), m.NewStyle().FGColor(th.FGSecondary).Flex(1).MinW(0).WrapMode(m.WrapWord)),
			))
		}
	}
	if warnings := shown.GetWarnings(); len(warnings) > 0 {
		rows = append(rows, kit.Part(th, w.T("Warnings"), kit.Items(th, core.ToneWarn, warnings...)))
	}
	if problem != "" {
		rows = append(rows, m.Text(problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord)))
	}
	buttons := []m.Node{m.Button(m.ButtonProps{ID: "secrets-preview-close", Label: w.T("Close"), Variant: m.ButtonFlat, Compact: true,
		AutoFocus: true, OnClick: p.close})}
	if !applied && preview.Ready && len(shown.GetOutcomes()) > 0 {
		buttons = append(buttons, m.Button(m.ButtonProps{ID: "secrets-preview-apply", Label: w.T("Set them now"), Variant: m.ButtonSolid,
			Compact: true, Loading: busy, OnClick: apply}))
	}
	about := w.T("This is how the next %s load treats each variable. Setting them now changes the profile's environment at once.", p.label)
	if applied {
		about = w.T("The variables are set now.")
	}
	return m.Dialog(m.DialogProps{
		Open: true, Title: w.T("Preview of %s", p.label), Width: kit.DialogWidth(win.W, 96), OnClose: p.close, HideClose: true,
		Footer: m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)}, buttons...),
	}, m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Quiet(th, about),
		m.ScrollView(m.ScrollViewProps{ID: "secrets-preview", Focusable: true, Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-14))},
			m.Col(m.Props{Style: m.NewStyle().WPct(100)}, rows...)),
	))
})

// secretsOutcome returns the tone for a load outcome: good when the load sets a variable, info when it keeps the value in place, a
// warning when it skips the variable, and an error when the reference has no value.
func secretsOutcome(action secretsv1.Action) core.Tone {
	switch action {
	case secretsv1.Action_ACTION_EXPORT, secretsv1.Action_ACTION_OVERRIDE, secretsv1.Action_ACTION_EXPORTED, secretsv1.Action_ACTION_OVERRODE:
		return core.ToneGood
	case secretsv1.Action_ACTION_SKIP_TOKEN, secretsv1.Action_ACTION_SKIP_PROTECTED, secretsv1.Action_ACTION_SKIP_INVALID:
		return core.ToneWarn
	case secretsv1.Action_ACTION_UNRESOLVED:
		return core.ToneError
	}
	return core.ToneInfo
}
