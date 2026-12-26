package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	migratev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/migrate/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/migrate/v1/migratev1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// migrateReceive reads an import stream's next message.
type migrateReceive = func() (*migratev1.ApplyResponse, error)

// migrateEdit is one item edit the /migrate words ask for once the plan was read.
type migrateEdit struct {
	// kind is the edit, and key the item it is for
	kind migratev1.EditKind
	key  string
	// take says whether a taking edit wants the item in the import
	take bool
	// settle is the resolution a settling edit gives
	settle string
}

// migrateOpening is what the /migrate words ask the view for.
type migrateOpening struct {
	// verb is the first word, and program the app it names
	verb, program string
	// text is a pasted export
	text string
	// ask is the import the flags describe
	ask *migratev1.Ask
	// edits are the item edits the flags ask for
	edits []migrateEdit
}

// migrateRead reads the /migrate words: a verb, a program, a pasted export, and the flags that shape an import.
func migrateRead(argument string) migrateOpening {
	opening := migrateOpening{ask: &migratev1.Ask{}}
	rest := strings.TrimSpace(argument)
	cut := func() string {
		rest = strings.TrimLeft(rest, " \t\r\n")
		end := strings.IndexAny(rest, " \t\r\n")
		if end < 0 {
			word := rest
			rest = ""
			return word
		}
		word := rest[:end]
		rest = rest[end:]
		return word
	}
	opening.verb = strings.ToLower(cut())
	if opening.verb == "paste" {
		opening.program = cut()
		if trimmed := strings.TrimLeft(rest, " \t\r\n"); strings.HasPrefix(strings.ToLower(trimmed), "--run") {
			rest = trimmed[len("--run"):]
		}
		opening.text = strings.TrimSpace(rest)
		return opening
	}
	words := strings.Fields(rest)
	for n := 0; n < len(words); n++ {
		word := words[n]
		if !strings.HasPrefix(word, "--") {
			if opening.program == "" {
				opening.program = word
			}
			continue
		}
		name, inline, given := strings.Cut(strings.TrimPrefix(word, "--"), "=")
		values := func(many bool) []string {
			if given {
				return []string{inline}
			}
			var out []string
			for n+1 < len(words) && !strings.HasPrefix(words[n+1], "--") {
				n++
				out = append(out, words[n])
				if !many {
					break
				}
			}
			return out
		}
		one := func() string {
			if got := values(false); len(got) > 0 {
				return got[0]
			}
			return ""
		}
		ask := opening.ask
		switch strings.ToLower(name) {
		case "keys":
			ask.Keys = true
		case "overwrite":
			ask.Settle = "replace"
		case "rename":
			ask.Settle = "rename"
		case "anyway":
			ask.Anyway = true
		case "with":
			ask.With = append(ask.With, values(true)...)
		case "without":
			ask.Without = append(ask.Without, values(true)...)
		case "part":
			ask.Parts = append(ask.Parts, values(true)...)
		case "preset":
			ask.Preset = one()
		case "into":
			ask.Into = one()
		case "place":
			ask.Place = one()
		case "take", "leave":
			for _, key := range values(true) {
				opening.edits = append(opening.edits, migrateEdit{kind: migratev1.EditKind_EDIT_KIND_TAKE, key: key, take: name == "take"})
			}
		case "settle":
			for _, pair := range values(true) {
				if key, way, ok := strings.Cut(pair, "="); ok {
					opening.edits = append(opening.edits, migrateEdit{kind: migratev1.EditKind_EDIT_KIND_SETTLE, key: key, settle: way})
				}
			}
		}
	}
	return opening
}

// migrateChange returns list after change, the way the import record's follower reports it.
func migrateChange[T any](list []*T, change icebath.ListChange[T], id func(*T) string) []*T {
	switch change.Kind {
	case icebath.ListReplaced:
		return slices.Clone(change.Items)
	case icebath.ListChanged:
		next := slices.Clone(list)
		if at := slices.IndexFunc(next, func(item *T) bool { return id(item) == change.ID }); at >= 0 {
			next[at] = change.Item
			return next
		}
		return append(next, change.Item)
	case icebath.ListRemoved:
		return slices.DeleteFunc(slices.Clone(list), func(item *T) bool { return id(item) == change.ID })
	}
	return list
}

// migrateAsideID returns the ID the follower keeps a renamed folder under: its source, the folder, its new name and when, joined by
// NUL characters.
func migrateAsideID(aside *migratev1.Aside) string {
	return aside.GetSource() + "\x00" + aside.GetFrom() + "\x00" + aside.GetTo() + "\x00" + kit.At(aside.GetAt()).Format(time.RFC3339Nano)
}

// migrateImported returns the first place an import came from, nil when nothing was imported from the app.
func migrateImported(source *migratev1.Source) *migratev1.Place {
	for _, place := range source.GetPlaces() {
		if place.GetLast() != nil {
			return place
		}
	}
	return nil
}

// migrateFound returns 1 for an app found on this host and 0 otherwise, sorting found apps first.
func migrateFound(source *migratev1.Source) int {
	if len(source.GetPlaces()) > 0 {
		return 1
	}
	return 0
}

// migrateTaking reports whether the import ask describes takes the option id of source, by the rules a plan follows: a part left
// out, a part taken, the preset, then the option's default.
func migrateTaking(source *migratev1.Source, ask *migratev1.Ask, id string) bool {
	switch {
	case id == "":
		return true
	case slices.Contains(ask.GetWithout(), id):
		return false
	case slices.Contains(ask.GetWith(), id):
		return true
	}
	if preset := ask.GetPreset(); preset != "" {
		for _, each := range source.GetPresets() {
			if each.GetName() == preset {
				return slices.Contains(each.GetOptions(), id)
			}
		}
	}
	for _, option := range source.GetOptions() {
		if option.GetId() == id {
			return !option.GetOff()
		}
	}
	return true
}

// migrateRun shows a task that streams an import, a sync or an undo as it runs, and offers to run it again anyway when the other app
// runs. start opens the stream, and done hears that it ended well.
func migrateRun(nav kit.Nav, w *lang.Language, title string, anyway bool, done func(),
	start func(ctx context.Context, service migratev1connect.MigrateServiceClient, anyway bool) (migrateReceive, func() error, error)) {
	nav.Ask(func(close func()) m.Node {
		return kit.Task(kit.TaskProps{Title: title, Close: close, Done: done,
			Run: func(ctx context.Context, conn core.Conn, tell func(string)) (string, error) {
				receive, stop, err := start(ctx, migratev1connect.NewMigrateServiceClient(conn), anyway)
				if err == nil {
					defer func() { _ = stop() }()
					var said string
					if said, err = migrateFollow(w, receive, tell); err == nil {
						return said, nil
					}
				}
				if core.Code(err) == connect.CodeAborted && !anyway {
					refusal := core.Said(err)
					nav.Ask(func(close func()) m.Node {
						return kit.Confirm(kit.ConfirmProps{Title: w.T("Go ahead while the app runs?"), Detail: refusal, Action: w.T("Go ahead"),
							Close: close, About: w.T("The other app may change its files while icebath reads them."),
							Run: func(context.Context) error {
								migrateRun(nav, w, title, true, done, start)
								return nil
							}})
					})
				}
				return "", err
			}})
	})
}

// migrateFollow reads an import stream to its end, telling each line and each item's outcome, and returns what its summary says.
func migrateFollow(w *lang.Language, receive migrateReceive, tell func(string)) (string, error) {
	var result *migratev1.Result
	for {
		message, err := receive()
		if errors.Is(err, io.EOF) {
			return migrateResult(w, result), nil
		}
		if err != nil {
			return "", err
		}
		switch kind := message.GetKind().(type) {
		case *migratev1.ApplyResponse_Line:
			tell(kind.Line)
		case *migratev1.ApplyResponse_Outcome:
			line := w.T("%s: %s", kit.OneLine(cmp.Or(kind.Outcome.GetTitle(), kind.Outcome.GetKey())), kit.OneLine(kind.Outcome.GetSaid()))
			if kind.Outcome.GetFailed() {
				line = w.T("Failed, %s", line)
			}
			tell(line)
		case *migratev1.ApplyResponse_Result:
			result = kind.Result
		}
	}
}

// migrateResult says how an import, a sync or an undo ended.
func migrateResult(w *lang.Language, result *migratev1.Result) string {
	if result == nil {
		return w.T("It ended without a summary.")
	}
	said := []string{w.T("Done: %d, failed: %d.", result.GetDone(), result.GetFailed())}
	if profile := result.GetProfile(); profile != "" {
		said = append(said, w.T("Profile: %s.", profile))
	}
	if snapshot := result.GetSnapshot(); snapshot != "" {
		said = append(said, w.T("Snapshot taken first: %s.", snapshot))
	}
	if folder := result.GetFolder(); folder != "" {
		said = append(said, w.T("Saved files: %s.", kit.Tilde(folder)))
	}
	return strings.Join(said, " ")
}

// migrateCount returns a count, and nothing when it is zero.
func migrateCount(count int32) string {
	if count <= 0 {
		return ""
	}
	return strconv.Itoa(int(count))
}

// migrateImportRow draws one import in the imports tab: where it came from, and how it went.
func migrateImportRow(w *lang.Language, imported *migratev1.Imported, group string) kit.Row {
	row := kit.Row{Key: imported.GetId(), Title: cmp.Or(imported.GetTitle(), imported.GetSource()), Note: kit.Tilde(imported.GetPlace()),
		Group: group, Tone: core.ToneGood, Find: imported.GetSource()}
	if row.Note == "" {
		row.Note = w.T("pasted export")
	}
	switch imported.GetState() {
	case "running":
		row.Busy, row.Badge = true, w.T("running")
	case "undone":
		row.Dim, row.Tone, row.Badge = true, core.ToneInfo, w.T("undone")
	default:
		row.Badge = kit.Since(w, kit.At(imported.GetAt()))
		if imported.GetFailed() > 0 {
			row.Tone = core.ToneWarn
		}
	}
	return row
}

// migrateStanding draws what changed at an import's source since it ran, when the user asked to check.
func migrateStanding(th m.Theme, w *lang.Language, standing *migratev1.Standing) m.Node {
	if standing == nil {
		return nil
	}
	if gone := standing.GetGone(); gone != "" {
		return kit.Part(th, w.T("Since the import"), kit.Items(th, core.ToneWarn, gone))
	}
	if standing.GetChanged()+standing.GetFresh()+standing.GetEdited() == 0 {
		return kit.Part(th, w.T("Since the import"), kit.Quiet(th, w.T("The source has no changes.")))
	}
	return kit.Part(th, w.T("Since the import"), kit.Facts([]kit.Fact{
		{Name: w.T("Changed at the source"), Value: migrateCount(standing.GetChanged())},
		{Name: w.T("New at the source"), Value: migrateCount(standing.GetFresh())},
		{Name: w.T("Changed in both places"), Value: migrateCount(standing.GetEdited()), Tone: core.ToneWarn},
	}))
}

// migrateImportDetail draws one import: where it came from, what it brought, and what changed at its source since.
func migrateImportDetail(th m.Theme, w *lang.Language, imported *migratev1.Imported, standing *migratev1.Standing) m.Node {
	title := cmp.Or(imported.GetTitle(), imported.GetSource())
	state := map[string]string{"running": w.T("Running"), "done": w.As("state", "Done"), "undone": w.T("Undone")}[imported.GetState()]
	tone := core.ToneGood
	switch imported.GetState() {
	case "running", "undone":
		tone = core.ToneInfo
	}
	when, undone, keys := "", "", ""
	if at := imported.GetAt(); at != nil {
		when = kit.Since(w, kit.At(at))
	}
	if at := imported.GetUndone(); at != nil {
		undone = kit.Since(w, kit.At(at))
	}
	if imported.GetKeys() {
		keys = w.T("Included")
	}
	from := kit.Tilde(imported.GetPlace())
	if from == "" {
		from = w.T("A pasted export")
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)},
		kit.Heading(th, title, w.T("An import from %s", title)),
		kit.Facts([]kit.Fact{
			{Name: w.T("State"), Value: cmp.Or(state, imported.GetState()), Tone: tone},
			{Name: w.T("From"), Value: from, Code: imported.GetPlace() != ""},
			{Name: w.T("When"), Value: when},
			{Name: w.T("Imported"), Value: strconv.Itoa(int(imported.GetLanded()))},
			{Name: w.T("Left out"), Value: migrateCount(imported.GetLeft())},
			{Name: w.T("Failed"), Value: migrateCount(imported.GetFailed()), Tone: core.ToneError},
			{Name: w.As("credential", "Keys"), Value: keys},
			{Name: w.T("Undone"), Value: undone},
			{Name: w.T("Snapshot"), Value: imported.GetSnapshot(), Code: true},
			{Name: w.T("Saved files"), Value: kit.Tilde(imported.GetFolder()), Code: true},
			{Name: w.As("noun", "Import"), Value: imported.GetId(), Code: true},
		}),
		migrateStanding(th, w, standing),
	)
}

// migrateSourceDetail draws one app to import from: where its setups are, what it can bring, and what it asks for.
func migrateSourceDetail(th m.Theme, w *lang.Language, source *migratev1.Source, standings []*migratev1.Standing) m.Node {
	title := cmp.Or(source.GetTitle(), source.GetName())
	parts := []m.Node{kit.Heading(th, title, source.GetAbout())}
	var places []string
	for _, place := range source.GetPlaces() {
		line := kit.Tilde(place.GetPath())
		if label := kit.OneLine(place.GetLabel()); label != "" {
			line = w.T("%s: %s", label, line)
		}
		if last := place.GetLast(); last != nil {
			line = w.T("%s, imported %s", line, kit.Since(w, kit.At(last.GetAt())))
		}
		places = append(places, line)
	}
	if len(places) > 0 {
		parts = append(parts, kit.Part(th, w.T("Found here"), kit.Items(th, core.ToneGood, places...)))
	} else {
		parts = append(parts, kit.Quiet(th, w.T("icebath did not find this app's setup on the server host.")))
	}
	pasted, cleans := "", ""
	if source.GetPasted() {
		pasted = w.T("Taken")
	}
	if source.GetCleans() {
		cleans = w.T("Offered")
	}
	parts = append(parts, kit.Facts([]kit.Fact{
		{Name: w.T("Pasted export"), Value: pasted},
		{Name: w.T("Folder rename"), Value: cleans},
	}))
	var options []string
	for _, option := range source.GetOptions() {
		line := kit.OneLine(cmp.Or(option.GetTitle(), option.GetId()))
		if about := kit.OneLine(option.GetAbout()); about != "" {
			line = w.T("%s: %s", line, about)
		}
		if option.GetOff() {
			line = w.T("%s. Only when you take it.", line)
		}
		if option.GetKeys() {
			line = w.T("%s. Brings keys.", line)
		}
		options = append(options, line)
	}
	if len(options) > 0 {
		parts = append(parts, kit.Part(th, w.T("Parts it can import"), kit.Items(th, core.ToneInfo, options...)))
	}
	var presets []string
	for _, preset := range source.GetPresets() {
		presets = append(presets, w.T("%s: %s", cmp.Or(preset.GetTitle(), preset.GetName()), strings.Join(preset.GetOptions(), ", ")))
	}
	if len(presets) > 0 {
		parts = append(parts, kit.Part(th, w.T("Presets"), kit.Items(th, core.ToneInfo, presets...)))
	}
	var fields []string
	for _, field := range source.GetFields() {
		line := kit.OneLine(cmp.Or(field.GetTitle(), field.GetName()))
		if about := kit.OneLine(field.GetAbout()); about != "" {
			line = w.T("%s: %s", line, about)
		}
		fields = append(fields, line)
	}
	if len(fields) > 0 {
		parts = append(parts, kit.Part(th, w.T("Asks for"), kit.Items(th, core.ToneInfo, fields...)))
	}
	for _, standing := range standings {
		parts = append(parts, migrateStanding(th, w, standing))
	}
	if prompt := source.GetPrompt(); prompt != "" {
		parts = append(parts, kit.Part(th, w.T("Export prompt"), kit.Block(th, prompt)))
	}
	return m.Col(m.Props{Style: m.NewStyle().WPct(100).GapAll(1)}, parts...)
}

// migrateSettleWord returns the word for a way to settle a conflict with the profile.
func migrateSettleWord(w *lang.Language, settle string) string {
	switch settle {
	case "replace":
		return w.T("replaces yours")
	case "rename":
		return w.T("new name")
	case "merge":
		return w.T("merges")
	case "keep", "":
		return w.T("keeps yours")
	}
	return settle
}

// migrateItemWord says in a word or two what happens to a plan item, and the tone its mark takes: green for an item that comes in.
func migrateItemWord(w *lang.Language, item *migratev1.Item) (string, core.Tone) {
	conflict := item.GetState() == migratev1.State_STATE_DIFFERS || item.GetAgain() == migratev1.Again_AGAIN_EDITED
	switch {
	case item.GetState() == migratev1.State_STATE_REFUSED:
		return w.T("cannot import"), core.ToneError
	case item.GetComes() && conflict:
		return migrateSettleWord(w, item.GetSettle()), core.ToneGood
	case item.GetComes() && item.GetAgain() == migratev1.Again_AGAIN_CHANGED:
		return w.T("changed"), core.ToneGood
	case item.GetComes():
		return w.As("state", "new"), core.ToneGood
	case item.GetState() == migratev1.State_STATE_SAME:
		return w.T("already here"), core.ToneInfo
	case conflict:
		return w.T("conflict"), core.ToneWarn
	case item.GetAsk() != "":
		return w.T("needs a look"), core.ToneWarn
	case item.GetSecret():
		return w.T("secret"), core.ToneInfo
	case item.GetAgain() == migratev1.Again_AGAIN_UNCHANGED:
		return w.T("unchanged"), core.ToneInfo
	case item.GetAgain() == migratev1.Again_AGAIN_DROPPED:
		return w.T("skipped before"), core.ToneInfo
	}
	return w.T("left out"), core.ToneInfo
}

// migrateAgainWord says how an item changed since an earlier import from the same setup.
func migrateAgainWord(w *lang.Language, again migratev1.Again) string {
	switch again {
	case migratev1.Again_AGAIN_UNCHANGED:
		return w.T("Unchanged at the source")
	case migratev1.Again_AGAIN_CHANGED:
		return w.T("Changed at the source")
	case migratev1.Again_AGAIN_EDITED:
		return w.T("Changed at the source and in the profile")
	case migratev1.Again_AGAIN_DROPPED:
		return w.T("Left out last time")
	}
	return ""
}
