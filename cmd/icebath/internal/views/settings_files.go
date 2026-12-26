package views

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	configv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/config/v1/configv1connect"
)

// settingsFilesHeld is what the files tab reads: the files that keep the settings, the problems their check finds, the profile's
// summary, and why a part could not be read.
type settingsFilesHeld struct {
	files    *configv1.FilesResponse
	check    *configv1.CheckResponse
	shown    *configv1.ShowResponse
	problems []string
}

// settingsFilesRead reads the files that keep the profile's settings, their check and the profile's summary. It fails only when none
// of the three could be read.
func settingsFilesRead(ctx context.Context, conn core.Conn, profile string) (settingsFilesHeld, error) {
	service := configv1connect.NewConfigServiceClient(conn)
	var held settingsFilesHeld
	var first error
	keep := func(err error) {
		if err != nil {
			if first == nil {
				first = err
			}
			held.problems = append(held.problems, core.Said(err))
		}
	}
	var err error
	held.files, err = service.Files(ctx, &configv1.FilesRequest{Profile: profile})
	keep(err)
	held.check, err = service.Check(ctx, &configv1.CheckRequest{Profile: profile})
	keep(err)
	held.shown, err = service.Show(ctx, &configv1.ShowRequest{Profile: profile})
	keep(err)
	if held.files == nil && held.check == nil && held.shown == nil {
		return held, first
	}
	return held, nil
}

// settingsAttention counts what the files tab asks the user to look at: the problems the check finds and the variables a setting needs
// that nothing sets.
func settingsAttention(held settingsFilesHeld) int {
	count := len(held.check.GetDiagnostics())
	for _, variable := range held.check.GetRequired() {
		if !variable.GetSet() {
			count++
		}
	}
	return count
}

// settingsFileKind says what a files tab row stands for.
type settingsFileKind uint8

const (
	// settingsFileText is a settings file or the keys file, which the tab reads, edits and creates
	settingsFileText settingsFileKind = iota
	// settingsFileManaged is the folder that keeps the settings an administrator sets
	settingsFileManaged
	// settingsFileRemote is the remote store that keeps a profile's settings without a file
	settingsFileRemote
	// settingsFileInstall is the icebath installation folder
	settingsFileInstall
	// settingsFileProblem is a problem the check finds
	settingsFileProblem
	// settingsFileVariable is a keys file variable that a setting or a provider reads
	settingsFileVariable
	// settingsFileStray is a remote settings key that no setting reads
	settingsFileStray
	// settingsFileSummary is one line in the profile's summary: a key, a chat app or a skill value
	settingsFileSummary
	// settingsFileUnread is a part of the tab the server could not read
	settingsFileUnread
)

// settingsFileRow is one row on the files tab.
type settingsFileRow struct {
	// kind says what the row stands for, and key tells it from the other rows
	kind settingsFileKind
	key  string
	// title, note and badge are how the row reads, group heads the rows that belong together, and tone colors its mark
	title, note, badge, group string
	tone                      core.Tone
	plain, dim                bool
	// path is the row's file or folder, and exists says the file is there
	path   string
	exists bool
	// variable is a variable row's variable
	variable *configv1.Variable
	// summary is the line of a summary row
	summary *configv1.Shown
	// text is the whole problem text, the stray key, or why a part could not be read
	text string
	// required says a setting needs the row's variable
	required bool
}

// filesTab draws the files tab: the files that keep the settings, the problems and the variables the check finds, the remote keys
// that no setting reads, and the profile's summary. check chooses the first problem when the view opens.
func (k settingsKit) filesTab(page kit.PageProps, files kit.Load[settingsFilesHeld], check bool) m.Node {
	w := k.w
	held := files.Value
	rows := k.fileRows(held)
	page.Title = w.T("Settings")
	if f := held.files; f != nil {
		page.Note = w.T("Profile %s", f.GetProfile())
		if host := f.GetHost(); host != "" {
			page.Note = w.T("Profile %s on %s", f.GetProfile(), host)
		}
	}
	page.Busy = page.Busy || (files.Loading && files.Ready)
	page.Actions = []kit.Action{{Key: "R", Title: w.T("refresh"), Run: files.Reload}}
	choose := ""
	if check {
		for _, row := range rows {
			if row.kind == settingsFileProblem || row.kind == settingsFileVariable && row.required && !row.variable.GetSet() {
				choose = row.key
				break
			}
		}
	}
	return m.Box(m.Props{Key: "files", Style: kit.Fill()}, kit.Browse(kit.BrowseProps[settingsFileRow]{
		Page: page, ID: "settings-files", Items: rows, Choose: choose,
		Empty: kit.EmptyProps{Loading: !files.Ready && files.Problem == "", Problem: files.Problem, Title: w.T("No settings files"),
			About: w.T("The server has no settings files for this profile.")},
		Row: func(r settingsFileRow) kit.Row {
			return kit.Row{Key: r.key, Title: r.title, Note: kit.OneLine(r.note), Badge: r.badge, Group: r.group, Tone: r.tone, Plain: r.plain,
				Dim: r.dim, Find: r.path + " " + r.text}
		},
		Detail:  func(r settingsFileRow) m.Node { return k.fileDetail(held, r) },
		Actions: func(r settingsFileRow) []kit.Action { return k.fileActions(held, r) },
	}))
}

// fileRows returns the files tab rows.
func (k settingsKit) fileRows(held settingsFilesHeld) []settingsFileRow {
	w := k.w
	var rows []settingsFileRow
	text := func(key, title, path string, exists bool) {
		row := settingsFileRow{kind: settingsFileText, key: key, title: title, note: k.where(path), path: path, exists: exists,
			group: w.T("Files"), plain: true}
		if !exists {
			row.badge = w.T("not created")
		}
		rows = append(rows, row)
	}
	if f := held.files; f != nil {
		switch {
		case f.GetOwn() != "":
			text("own", w.T("This profile"), f.GetOwn(), f.GetOwnExists())
		case f.GetRemote() != "":
			rows = append(rows, settingsFileRow{kind: settingsFileRemote, key: "remote", title: w.T("Remote settings"), note: f.GetRemote(),
				group: w.T("Files"), plain: true})
		}
		if f.GetShared() != "" {
			text("shared", w.T("Every profile"), f.GetShared(), f.GetSharedExists())
		}
		if f.GetEnv() != "" {
			text("keys", w.T("Keys file"), f.GetEnv(), f.GetEnvExists())
		}
		if dir := f.GetManagedDir(); dir != "" {
			count := len(f.GetManagedKeys()) + len(f.GetManagedEnv())
			rows = append(rows, settingsFileRow{kind: settingsFileManaged, key: "managed", title: w.T("Administrator settings"), note: k.where(dir),
				path: dir, badge: w.T("%d managed", count), group: w.T("Files"), plain: true})
		}
	}
	if install := held.shown.GetInstall(); install != "" {
		rows = append(rows, settingsFileRow{kind: settingsFileInstall, key: "install", title: w.T("icebath installation"), note: k.where(install),
			path: install, group: w.T("Files"), plain: true})
	}
	for n, problem := range held.check.GetDiagnostics() {
		rows = append(rows, settingsFileRow{kind: settingsFileProblem, key: "problem:" + strconv.Itoa(n), title: kit.OneLine(problem), text: problem,
			group: w.T("Problems"), tone: core.ToneWarn})
	}
	var missing, set, other, deep []settingsFileRow
	seen := map[string]bool{}
	variables := func(listed []*configv1.Variable, required bool) {
		for _, variable := range listed {
			name := variable.GetName()
			if seen[name] {
				continue
			}
			seen[name] = true
			row := settingsFileRow{kind: settingsFileVariable, key: "variable:" + name, title: name, note: variable.GetAbout(), variable: variable,
				required: required}
			switch {
			case variable.GetSet():
				row.group, row.tone, row.badge = w.T("Variables set"), core.ToneGood, w.As("state", "set")
				set = append(set, row)
			case required:
				row.group, row.tone, row.badge = w.T("Missing variables"), core.ToneError, w.T("missing")
				missing = append(missing, row)
			case variable.GetAdvanced():
				row.group, row.plain, row.dim, row.badge = w.T("Advanced variables"), true, true, w.T("not set")
				deep = append(deep, row)
			default:
				row.group, row.plain, row.dim, row.badge = w.T("Other variables"), true, true, w.T("not set")
				other = append(other, row)
			}
		}
	}
	variables(held.check.GetRequired(), true)
	variables(held.check.GetOptional(), false)
	rows = append(append(append(append(rows, missing...), set...), other...), deep...)
	for _, stray := range held.check.GetStrays() {
		rows = append(rows, settingsFileRow{kind: settingsFileStray, key: "stray:" + stray, title: stray, text: stray,
			group: w.T("Remote settings nothing reads"), tone: core.ToneWarn})
	}
	summary := func(prefix, group string, lines []*configv1.Shown) {
		for n, line := range lines {
			row := settingsFileRow{kind: settingsFileSummary, key: prefix + strconv.Itoa(n), title: line.GetLabel(), note: line.GetValue(),
				summary: line, group: group, plain: true}
			switch {
			case line.GetOwner() != "":
				row.badge = line.GetOwner()
			case line.GetSet():
				row.badge = w.As("state", "set")
			default:
				row.badge, row.dim = w.T("not set"), true
			}
			rows = append(rows, row)
		}
	}
	summary("key:", w.As("credential", "Keys"), held.shown.GetKeys())
	summary("platform:", w.T("Chat apps"), held.shown.GetPlatforms())
	summary("skill:", w.T("Skill values"), held.shown.GetSkills())
	for n, problem := range held.problems {
		rows = append(rows, settingsFileRow{kind: settingsFileUnread, key: "unread:" + strconv.Itoa(n), title: kit.OneLine(problem), text: problem,
			group: w.T("Could not be read"), tone: core.ToneError})
	}
	return rows
}

// where returns a path on the server's computer in the form the window writes it: with the home folder written "~" when the window
// runs on that computer.
func (k settingsKit) where(path string) string {
	if k.here {
		return kit.Tilde(path)
	}
	return path
}

// locked returns why the profile's files cannot be changed, or nothing when they can.
func (k settingsKit) locked(held settingsFilesHeld) string {
	if system := held.files.GetManagedSystem(); system != "" {
		return k.w.T("%s manages this install, so its settings files cannot be changed.", system)
	}
	return ""
}

// fileDetail draws a files tab row.
func (k settingsKit) fileDetail(held settingsFilesHeld, r settingsFileRow) m.Node {
	w, th, f := k.w, k.th, held.files
	nodes := []m.Node{}
	switch r.kind {
	case settingsFileText:
		exists := w.T("Yes")
		if !r.exists {
			exists = w.T("Not yet")
		}
		backups := ""
		if r.key == "own" {
			backups = k.where(f.GetBackups())
		}
		nodes = append(nodes, kit.Heading(th, r.title, ""), kit.Facts([]kit.Fact{
			{Name: w.T("Path"), Value: r.path, Code: true},
			{Name: w.T("Created"), Value: exists},
			{Name: w.T("Computer"), Value: f.GetHost()},
			{Name: w.T("Profile"), Value: f.GetProfile()},
			{Name: w.T("Backups"), Value: backups, Code: true},
		}), kit.Quiet(th, k.locked(held)))
		if r.key == "keys" {
			nodes = append(nodes, kit.Quiet(th, w.T("Reading the keys file shows each secret masked, and saving it back keeps every masked secret.")))
		}
	case settingsFileManaged:
		nodes = append(nodes, kit.Heading(th, r.title, w.T("Settings and variables your administrator sets, which no profile file changes.")),
			kit.Facts([]kit.Fact{{Name: w.T("Folder"), Value: r.path, Code: true}, {Name: w.T("Manager"), Value: f.GetManagedSystem()}}),
			kit.Part(th, w.T("Settings"), kit.Items(th, core.ToneInfo, f.GetManagedKeys()...)),
			kit.Part(th, w.T("Variables"), kit.Items(th, core.ToneInfo, f.GetManagedEnv()...)))
	case settingsFileRemote:
		nodes = append(nodes, kit.Heading(th, r.title, r.note), kit.Quiet(th, w.T("This profile keeps its settings remotely, without a file.")))
	case settingsFileInstall:
		nodes = append(nodes, kit.Heading(th, r.title, ""), kit.Facts([]kit.Fact{{Name: w.T("Folder"), Value: r.path, Code: true}}))
	case settingsFileProblem:
		nodes = append(nodes, kit.Heading(th, w.T("Problem"), ""), kit.Quiet(th, r.text))
	case settingsFileVariable:
		v := r.variable
		state := w.T("Not set")
		if v.GetSet() {
			state = w.As("state", "Set")
		}
		needed, secret, advanced := "", "", ""
		if r.required {
			needed = w.T("A setting needs it")
		}
		if v.GetSecret() {
			secret = w.T("Yes, its value stays masked")
		}
		if v.GetAdvanced() {
			advanced = w.T("Yes")
		}
		var settings []string
		for _, key := range v.GetSettings() {
			settings = append(settings, k.held.titleOf(key)+"  "+key)
		}
		nodes = append(nodes, kit.Heading(th, v.GetName(), v.GetAbout()), kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: state, Tone: settingsVariableTone(r)},
			{Name: w.T("Needed"), Value: needed},
			{Name: w.T("Secret"), Value: secret},
			{Name: w.T("Provider"), Value: v.GetKind()},
			{Name: w.T("Advanced"), Value: advanced},
			{Name: w.T("Sign up at"), Value: v.GetSignupUrl(), Code: true},
		}), kit.Quiet(th, v.GetPrompt()), kit.Part(th, w.T("Settings that read it"), kit.Items(th, core.ToneInfo, settings...)))
	case settingsFileStray:
		nodes = append(nodes, kit.Heading(th, r.title, w.T("The remote settings keep this key, and no setting reads it.")))
	case settingsFileSummary:
		nodes = append(nodes, kit.Heading(th, r.title, r.note), kit.Facts([]kit.Fact{{Name: w.T("Owner"), Value: r.summary.GetOwner()}}))
	case settingsFileUnread:
		nodes = append(nodes, kit.Heading(th, w.T("Could not be read"), ""), kit.Quiet(th, r.text))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, nodes...)
}

// settingsVariableTone returns the tone for a variable state.
func settingsVariableTone(r settingsFileRow) core.Tone {
	switch {
	case r.variable.GetSet():
		return core.ToneGood
	case r.required:
		return core.ToneError
	}
	return core.ToneInfo
}

// fileActions returns what the user can do with a files tab row.
func (k settingsKit) fileActions(held settingsFilesHeld, r settingsFileRow) []kit.Action {
	w := k.w
	copyText := func(title, text string) kit.Action {
		return kit.Action{Key: "c", Title: title, Run: func() {
			k.clip(text)
			k.app.Notify(core.Note{Tone: core.ToneInfo, Title: w.T("Settings"), Text: w.T("Copied %s.", text), Key: "settings-copy"})
		}}
	}
	switch r.kind {
	case settingsFileText:
		locked := k.locked(held)
		open := kit.Action{Key: "enter", Title: w.T("read"), Main: true, Run: func() { k.readFile(r.title, r.path) }}
		if !r.exists {
			open = kit.Action{Key: "enter", Title: w.T("create"), Main: true, Off: locked, Run: func() { k.seedFile(r.path) }}
		}
		return []kit.Action{open,
			{Key: "e", Title: w.T("edit"), Off: cmp.Or(locked, off(!r.exists, w.T("Create the file first."))), Run: func() { k.editFile(r.title, r.path) }},
			copyText(w.T("copy path"), r.path),
		}
	case settingsFileManaged, settingsFileInstall:
		return []kit.Action{copyText(w.T("copy path"), r.path)}
	case settingsFileVariable:
		v := r.variable
		acts := []kit.Action{
			{Key: "enter", Title: w.T("set"), Main: true, Run: func() { k.setVariable(v) }},
			{Key: "d", Title: w.T("remove"), Danger: true, Off: off(!v.GetSet(), w.T("The variable has no value.")), Run: func() { k.removeKey(v.GetName(), true) }},
		}
		if address := v.GetSignupUrl(); address != "" {
			acts = append(acts, kit.Action{Key: "o", Title: w.T("get a key"), Run: func() { k.nav.Link(address) }})
		}
		return append(acts, copyText(w.T("copy name"), v.GetName()))
	case settingsFileStray:
		key := r.text
		return []kit.Action{{Key: "d", Title: w.T("remove"), Danger: true, Main: true, Run: func() { k.removeKey(key, false) }}, copyText(w.T("copy key"), key)}
	case settingsFileProblem, settingsFileUnread:
		return []kit.Action{copyText(w.T("copy"), r.text)}
	case settingsFileSummary:
		if value := r.summary.GetValue(); value != "" {
			return []kit.Action{copyText(w.T("copy"), value)}
		}
	}
	return nil
}

// readFile shows the text a settings file or the keys file has, with every secret in the keys file masked.
func (k settingsKit) readFile(title, path string) {
	k.run.Do(k.w.T("Settings"), func(ctx context.Context, conn core.Conn) error {
		answer, err := configv1connect.NewConfigServiceClient(conn).Read(ctx, &configv1.ReadRequest{Path: path, Profile: k.profile})
		if err != nil {
			return err
		}
		text := answer.GetText()
		if !answer.GetExists() {
			text = k.w.T("The file has not been created yet.")
		}
		k.nav.Ask(func(close func()) m.Node {
			return kit.Show(kit.ShowProps{Title: title + "  " + k.where(path), Text: text, Close: close})
		})
		return nil
	})
}

// editFile opens the whole text of a file for editing, and saves it back.
func (k settingsKit) editFile(title, path string) {
	w := k.w
	k.run.Do(w.T("Settings"), func(ctx context.Context, conn core.Conn) error {
		answer, err := configv1connect.NewConfigServiceClient(conn).Read(ctx, &configv1.ReadRequest{Path: path, Profile: k.profile})
		if err != nil {
			return err
		}
		k.nav.Ask(func(close func()) m.Node {
			return kit.Form(kit.FormProps{Title: w.T("Edit %s", title), About: k.where(path), Action: w.T("Save"), Close: close,
				Fields: []kit.Field{{Key: "text", Label: w.T("Text"), Kind: kit.FieldLong, Value: answer.GetText()}},
				Submit: func(_ context.Context, values map[string]string) error { return k.writeFile(path, values["text"]) }})
		})
		return nil
	})
}

// writeFile saves the whole text of a file. When the server finds a problem in the text, the file is saved and the form stays open
// with the problem.
func (k settingsKit) writeFile(path, text string) error {
	w := k.w
	answer, err := core.Call(k.app, func(ctx context.Context, conn core.Conn) (*configv1.WriteResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Write(ctx, &configv1.WriteRequest{Path: path, Text: text, Profile: k.profile,
			RequestId: uuid.NewString()})
	})
	if err != nil {
		return err
	}
	k.reread()
	if problem := strings.TrimSpace(answer.GetProblem()); problem != "" {
		return errors.New(w.T("Saved with a problem: %s", problem))
	}
	said := w.T("Saved %s.", k.where(path))
	if changed := answer.GetChanged(); changed > 0 {
		said = w.N(changed, "Changed %d variable: %s.", "Changed %d variables: %s.", changed, w.List(answer.GetChangedNames()...))
	}
	k.app.Notify(core.Note{Tone: core.ToneGood, Title: w.T("Settings"), Text: said, Key: "settings"})
	return nil
}

// seedFile creates a missing settings file with every default written out and commented, or an empty keys file.
func (k settingsKit) seedFile(path string) {
	w := k.w
	k.run.Do(w.T("Settings"), func(ctx context.Context, conn core.Conn) error {
		answer, err := configv1connect.NewConfigServiceClient(conn).Seed(ctx, &configv1.SeedRequest{Path: path, Profile: k.profile,
			RequestId: uuid.NewString()})
		if err != nil {
			return err
		}
		said, tone := w.T("Created %s.", k.where(path)), core.ToneGood
		if !answer.GetSeeded() {
			said, tone = w.T("%s is there already.", k.where(path)), core.ToneInfo
		}
		k.app.Notify(core.Note{Tone: tone, Title: w.T("Settings"), Text: said, Key: "settings"})
		k.reread()
		return nil
	})
}

// setVariable asks for a keys file variable value and saves it there, masked while typed when the variable is a credential.
func (k settingsKit) setVariable(v *configv1.Variable) {
	w := k.w
	about := cmp.Or(v.GetPrompt(), v.GetAbout())
	if v.GetSet() {
		about = strings.TrimSpace(about + " " + w.T("A value is stored. What you type replaces it."))
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Prompt(kit.PromptProps{Title: w.T("Set %s", v.GetName()), About: about, Hint: w.T("Value"), Secret: v.GetSecret(),
			Action: w.T("Save"), Close: close,
			Submit: func(_ context.Context, text string) error {
				if strings.TrimSpace(text) == "" {
					return nil
				}
				return k.put(v.GetName(), v.GetName(), text, "", false)
			}})
	})
}

// removeKey removes a variable from the keys file, or a key the remote settings keep that no setting reads, after the user confirms.
func (k settingsKit) removeKey(key string, variable bool) {
	w := k.w
	about := w.T("Its value is removed from the remote settings.")
	if variable {
		about = w.T("Its value is removed from the keys file, and every setting that reads it goes without it.")
	}
	k.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Remove %s?", key), About: about, Action: w.T("Remove"), Danger: true, Close: close,
			Run: func(context.Context) error { return k.unset(key) }})
	})
}
