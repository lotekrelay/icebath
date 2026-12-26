package views

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	backupv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/backup/v1/backupv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// overviewTab shows the backup schedule and how its last run went, a full backup's contents, and the feature databases' health.
func (s backupScope) overviewTab() m.Node {
	w, th := s.w, s.th
	listed := s.archives.Value
	check := kit.Action{Key: "t", Title: w.T("check databases"), Main: true, Run: func() { s.check(false) }}
	mend := kit.Action{Key: "m", Title: w.T("repair databases"), Danger: true, Run: s.mendConfirm}
	create := kit.Action{Key: "n", Title: w.T("back up now"), Run: func() { s.createForm(nil) }}
	last := listed.GetLast()
	result, tone := "", core.ToneGood
	switch {
	case last == nil:
	case last.GetFailure() != "":
		result, tone = last.GetFailure(), core.ToneError
	default:
		result = w.T("Worked")
	}
	lastRun := programsWhen(w, programsAt(last.GetAt()))
	switch last.GetWhat() {
	case "snapshot":
		lastRun = strings.TrimSpace(lastRun + ", " + w.T("a snapshot"))
	case "full":
		lastRun = strings.TrimSpace(lastRun + ", " + w.T("a full backup"))
	}
	if programsAt(last.GetAt()).IsZero() {
		lastRun = ""
	}
	scheduled := []kit.Fact{
		{Name: w.T("Makes"), Value: backupMakes(w, listed.GetSchedule())},
		{Name: w.T("Next run"), Value: w.Capital(backupNext(w, programsAt(listed.GetNext())))},
		{Name: w.T("Last run"), Value: lastRun},
		{Name: w.T("Last result"), Value: result, Tone: tone},
		{Name: w.T("Saved as"), Value: kit.Tilde(last.GetTaken()), Code: true},
		{Name: w.T("Archive folder"), Value: kit.Tilde(listed.GetFolder()), Code: true},
		{Name: w.T("Signing key"), Value: cmp.Or(listed.GetKey(), off(s.archives.Ready, w.T("Made with the first archive"))), Code: listed.GetKey() != ""},
		{Name: w.T("Snapshots kept"), Value: programsCount(w, int64(s.snapshots.Value.GetKept()))},
	}
	// The schedule's sheet and the contents' sheet share one name column, so their values start in one column.
	width := kit.FactsWidth(scheduled, s.contentFacts())
	schedule := kit.Part(th, w.T("Schedule"), kit.FactsWide(scheduled, width),
		kit.Buttons("backup-schedule", kit.Action{Title: w.T("schedule settings"), Run: func() { s.nav.Setting("backup.schedule") }}),
	)
	return kit.Page(s.frame(check, mend, create), kit.Scroll("backup-overview",
		kit.Heading(th, w.T("Schedule and health"), w.T("When icebath backs up automatically, what goes into a backup, and whether the feature databases are intact.")),
		schedule,
		s.contentsPart(width),
		s.databasesPart(check),
	))
}

// backupMakes says what the backup schedule makes.
func backupMakes(w *lang.Language, schedule string) string {
	switch schedule {
	case "off":
		return w.T("Nothing, since backups on schedule are off")
	case "snapshot":
		return w.T("A snapshot")
	case "full":
		return w.T("A full backup in a signed archive")
	}
	return kit.OneLine(schedule)
}

// contentFacts returns the parts that go into a full backup with their sizes, and nothing while the contents are not read.
func (s backupScope) contentFacts() []kit.Fact {
	w, answer := s.w, s.contents.Value
	if !s.contents.Ready || answer == nil {
		return nil
	}
	facts := make([]kit.Fact, 0, len(answer.GetParts())+1)
	for _, part := range answer.GetParts() {
		value := w.T("%s, %s", w.N(part.GetFiles(), "%d file", "%d files", part.GetFiles()), w.Size(float64(part.GetBytes())))
		tone := core.ToneInfo
		if part.GetKind() == "secret" {
			value, tone = w.T("%s, keys and passwords", value), core.ToneWarn
		}
		facts = append(facts, kit.Fact{Name: part.GetTitle(), Value: value, Tone: tone})
	}
	return append(facts, kit.Fact{Name: w.T("In all"), Value: w.T("%s, %s unpacked",
		w.N(answer.GetFiles(), "%d file", "%d files", answer.GetFiles()), w.Size(float64(answer.GetBytes())))})
}

// contentsPart shows the parts that go into a full backup and their sizes, with the name column width cells wide, and the parts the
// settings leave out.
func (s backupScope) contentsPart(width int) m.Node {
	w, th := s.w, s.th
	contents := s.contents
	switch {
	case contents.Problem != "":
		return kit.Part(th, w.T("Backup contents"), kit.Items(th, core.ToneError, contents.Problem))
	case !contents.Ready || contents.Value == nil:
		return kit.Part(th, w.T("Backup contents"), m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary}))
	}
	answer := contents.Value
	var left m.Node
	if names := answer.GetLeft(); len(names) > 0 {
		left = kit.Quiet(th, w.T("Excluded by settings: %s.", w.List(names...)))
	}
	buttons := []kit.Action{
		{Title: w.T("preview other choices"), Run: s.previewForm},
		{Title: w.T("what to leave out"), Run: func() { s.nav.Setting("backup.skip") }},
	}
	if s.previewed != nil {
		buttons = append([]kit.Action{{Title: w.T("preview everything"), Run: func() { s.setPreviewed(nil) }}}, buttons...)
	}
	return kit.Part(th, w.T("Backup contents"), kit.Quiet(th, backupPreviewed(w, s.previewed)), kit.FactsWide(s.contentFacts(), width), left,
		kit.Buttons("backup-contents", buttons...))
}

// backupPreviewed describes the previewed backup: the profiles it covers and what it leaves out.
func backupPreviewed(w *lang.Language, previewed *backupv1.ContentsRequest) string {
	var parts []string
	if profiles := previewed.GetProfiles(); len(profiles) > 0 {
		parts = append(parts, w.N(len(profiles), "the profile %s", "the profiles %s", w.List(profiles...)))
	} else {
		parts = append(parts, w.T("every profile"))
	}
	if !previewed.GetAlone() {
		parts = append(parts, w.T("what every profile shares"))
	}
	said := w.T("A backup of %s", w.List(parts...))
	if previewed.GetBare() {
		said = w.T("%s, without keys and passwords", said)
	}
	return said + "."
}

// previewForm asks which profiles and parts to preview, and reads the contents of a backup with those choices.
func (s backupScope) previewForm() {
	w := s.w
	profiles := s.profiles.Value.GetProfiles()
	held := s.previewed
	var fields []kit.Field
	if len(profiles) > 1 {
		for _, profile := range profiles {
			value := "true"
			if len(held.GetProfiles()) > 0 && !slices.Contains(held.GetProfiles(), profile.GetName()) {
				value = "false"
			}
			fields = append(fields, kit.Field{Key: "profile:" + profile.GetName(), Label: w.T("The profile %s", profile.GetName()),
				Kind: kit.FieldToggle, Value: value})
		}
	}
	fields = append(fields,
		kit.Field{Key: "alone", Label: w.T("Leave out what every profile shares"), Kind: kit.FieldToggle, Value: strconv.FormatBool(held.GetAlone())},
		kit.Field{Key: "bare", Label: w.T("Leave out keys and passwords"), Kind: kit.FieldToggle, Value: strconv.FormatBool(held.GetBare())},
	)
	s.nav.Ask(func(close func()) m.Node {
		return kit.Form(kit.FormProps{Title: w.T("Preview a backup"), Action: w.T("Preview"), Close: close, Fields: fields,
			About: w.T("Shows the contents of a backup with these choices, without making one."),
			Submit: func(_ context.Context, values map[string]string) error {
				var chosen []string
				for _, profile := range profiles {
					if values["profile:"+profile.GetName()] == "true" {
						chosen = append(chosen, profile.GetName())
					}
				}
				if len(profiles) > 1 && len(chosen) == 0 {
					return errors.New(w.T("Choose at least one profile."))
				}
				if len(chosen) == len(profiles) {
					chosen = nil
				}
				s.setPreviewed(&backupv1.ContentsRequest{Profiles: chosen, Alone: values["alone"] == "true", Bare: values["bare"] == "true"})
				return nil
			}})
	})
}

// databasesPart shows how the feature databases' last check ended, and offers to check or repair them.
func (s backupScope) databasesPart(check kit.Action) m.Node {
	w, th := s.w, s.th
	if s.checked == nil {
		return kit.Part(th, w.T("Databases"),
			kit.Quiet(th, w.T("Not checked yet. A check looks for damage in every feature database and finds the newest snapshot with a valid copy.")),
			kit.Buttons("backup-check", check))
	}
	damage := s.checked.GetDamage()
	if len(damage) == 0 {
		return kit.Part(th, w.T("Databases"), kit.Items(th, core.ToneGood, w.T("Every database is intact.")),
			kit.Buttons("backup-check", kit.Action{Title: w.T("recheck"), Run: check.Run}))
	}
	var bad, fixed []string
	for _, one := range damage {
		if one.GetRestored() != "" {
			fixed = append(fixed, backupDamage(w, one))
			continue
		}
		bad = append(bad, backupDamage(w, one))
	}
	buttons := []kit.Action{{Title: w.T("recheck"), Run: check.Run}}
	if backupMendable(damage) {
		buttons = append([]kit.Action{{Title: w.T("repair from snapshots"), Danger: true, Run: s.mendConfirm}}, buttons...)
	}
	return kit.Part(th, w.T("Databases"), kit.Items(th, core.ToneError, bad...), kit.Items(th, core.ToneGood, fixed...),
		kit.Buttons("backup-check", buttons...))
}

// backupMendable reports whether a repair can mend some of the damage: a snapshot holds a valid copy of a database not restored yet.
func backupMendable(damage []*backupv1.Damage) bool {
	for _, one := range damage {
		if one.GetRestored() == "" && one.GetCopy() != "" {
			return true
		}
	}
	return false
}

// backupDamage says what a check found about one database, and what a repair did about it.
func backupDamage(w *lang.Language, damage *backupv1.Damage) string {
	where := damage.GetTitle()
	if damage.GetProfile() != "" {
		where = w.T("%s of the profile %s", damage.GetTitle(), damage.GetProfile())
	}
	switch {
	case damage.GetRestored() != "":
		return w.T("%s was damaged and is restored from the snapshot %s.", where, damage.GetRestored())
	case damage.GetFailure() != "":
		return w.T("%s is damaged and could not be restored: %s", where, programsSentence(damage.GetFailure()))
	case damage.GetCopy() != "":
		return w.T("%s is damaged: %s The snapshot %s has a valid copy.", where, programsSentence(damage.GetProblem()), damage.GetCopy())
	}
	return w.T("%s is damaged: %s", where, programsSentence(damage.GetProblem()))
}

// check checks every feature database, and when mend is set, repairs each damaged database from the newest valid snapshot.
func (s backupScope) check(mend bool) {
	w, setChecked := s.w, s.setChecked
	title := w.T("Check the databases")
	if mend {
		title = w.T("Repair the databases")
	}
	s.task(title, func(ctx context.Context, conn core.Conn, told programsTold) (string, error) {
		done, err := backupFollow(ctx, conn, w, func(ctx context.Context, service backupv1connect.BackupServiceClient) (backupStream, error) {
			return service.Check(ctx, &backupv1.CheckRequest{Mend: mend})
		}, told)
		if err != nil {
			return "", err
		}
		setChecked(done)
		damage := done.GetDamage()
		bad := 0
		for _, one := range damage {
			ink := programsGood
			if one.GetRestored() == "" {
				ink = programsBad
				bad++
			}
			told.Line(backupDamage(w, one), ink)
		}
		switch {
		case len(damage) == 0:
			return w.T("Every database is intact."), nil
		case bad == 0:
			return w.T("Every damaged database is repaired."), nil
		}
		if !mend && backupMendable(damage) {
			told.Offer(kit.Action{Title: w.T("Repair from snapshots"), Danger: true, Run: s.mendConfirm})
		}
		return "", errors.New(w.N(bad, "%d database is damaged.", "%d databases are damaged.", bad))
	})
}

// mendConfirm asks before damaged databases are replaced with their copies in a snapshot, and repairs them.
func (s backupScope) mendConfirm() {
	w := s.w
	s.nav.Ask(func(close func()) m.Node {
		return kit.Confirm(kit.ConfirmProps{Title: w.T("Repair the damaged databases?"), Danger: true, Action: w.T("Repair"), Close: close,
			About: w.T("Each damaged database is replaced with its newest valid copy from a snapshot. What changed in it since that snapshot is lost."),
			Run: func(context.Context) error {
				s.check(true)
				return nil
			}})
	})
}

// backupFlags splits a slash command's words into options, which start with --, and plain words. An option named in values takes
// the next word or the part after =, and every other option is a switch.
func backupFlags(words []string, values ...string) ([]string, map[string][]string) {
	var plain []string
	flags := map[string][]string{}
	for n := 0; n < len(words); n++ {
		option, ok := strings.CutPrefix(words[n], "--")
		if !ok {
			plain = append(plain, words[n])
			continue
		}
		name, value, has := strings.Cut(option, "=")
		name = strings.ToLower(name)
		if !slices.Contains(values, name) {
			flags[name] = append(flags[name], "true")
			continue
		}
		if !has && n+1 < len(words) {
			value = words[n+1]
			n++
		}
		flags[name] = append(flags[name], value)
	}
	return plain, flags
}

// backupLast returns the last value an option was given, empty when it was not given.
func backupLast(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

// backupRestoring builds the restore request from the options given to /backup restore or /snapshot restore.
func backupRestoring(flags map[string][]string) *backupv1.RestoreRequest {
	return &backupv1.RestoreRequest{Profiles: flags["profile"], As: backupLast(flags["as"]), Alone: len(flags["alone"]) > 0,
		Common: len(flags["common"]) > 0, Trust: len(flags["trust"]) > 0}
}

// archiveSource returns the source a verify or a restore reads for word: a listed archive by its number, name or path, or a path
// on the host as typed.
func (s backupScope) archiveSource(word string) backupSource {
	key := s.find("backup", word)
	for _, archive := range s.archives.Value.GetArchives() {
		if archive.GetPath() == key {
			return backupSource{path: archive.GetPath(), title: cmp.Or(archive.GetName(), kit.OneLine(archive.GetPath())),
				profiles: archive.GetProfiles(), shared: archive.GetShared()}
		}
	}
	return backupSource{path: word, title: kit.OneLine(word)}
}

// act carries out the verb in the /backup or /snapshot command that opened the view, with the words after it. A verb that changes
// data opens the dialog that asks first.
func (s backupScope) act(command, verb string, rest []string) {
	plain, flags := backupFlags(rest, "profile", "as", "to")
	first := backupLast(plain[:min(1, len(plain))])
	if command == "snapshot" {
		key := s.find(command, first)
		var found *backupv1.Snapshot
		for _, snapshot := range s.snapshots.Value.GetSnapshots() {
			if snapshot.GetId() == key {
				found = snapshot
			}
		}
		switch verb {
		case "create", "take", "new":
			s.snapshotPrompt(strings.Join(rest, " "))
		case "restore":
			switch {
			case found != nil:
				s.restoreForm(backupSnapshotSource(found), backupRestoring(flags))
			case first != "":
				s.restoreForm(backupSource{snapshot: first, title: first}, backupRestoring(flags))
			}
		case "prune":
			s.prunePrompt(true, first)
		case "remove", "rm", "delete":
			if found != nil {
				s.removeSnapshot(found)
			}
		}
		return
	}
	switch verb {
	case "create", "take", "new":
		s.createForm(&backupv1.CreateRequest{Profiles: flags["profile"], Alone: len(flags["alone"]) > 0, Bare: len(flags["bare"]) > 0,
			Output: backupLast(flags["to"])})
	case "contents":
		if len(flags) > 0 {
			s.setPreviewed(&backupv1.ContentsRequest{Profiles: flags["profile"], Alone: len(flags["alone"]) > 0, Bare: len(flags["bare"]) > 0})
		}
	case "verify", "check-archive":
		if first != "" {
			s.verify(s.archiveSource(first))
		}
	case "restore", "import":
		if first != "" {
			s.restoreForm(s.archiveSource(first), backupRestoring(flags))
		}
	case "remove", "rm", "delete":
		key := s.find(command, first)
		for _, archive := range s.archives.Value.GetArchives() {
			if first != "" && archive.GetPath() == key {
				s.removeArchive(archive)
			}
		}
	case "prune":
		s.prunePrompt(false, first)
	case "check":
		s.check(false)
	case "mend", "repair":
		s.mendConfirm()
	}
}
