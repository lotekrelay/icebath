package backup

import (
	"strings"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// firstOf returns the words from a pair of words and tone.
func firstOf(words string, _ style.Tone) string { return words }

// toneOf returns the tone from a pair of words and tone.
func toneOf(_ string, tone style.Tone) style.Tone { return tone }

// signerWords describes who signed a backup in a few words.
func signerWords(signer string) (string, style.Tone) {
	switch signer {
	case "own":
		return kit.T("This server"), style.Success
	case "trusted":
		return kit.T("Trusted key"), style.Success
	case "other":
		return kit.T("Unknown key"), style.Warning
	case "unsigned", "":
		return kit.T("Not signed"), style.Warning
	case "forged":
		return kit.T("Forged"), style.Danger
	}
	return kit.Humanize(signer), style.Neutral
}

// signerNotice explains a backup's signature to a user who wants to restore it. It returns an empty string if the signature is fine.
func signerNotice(signer string) (string, style.Tone) {
	switch signer {
	case "other":
		return kit.T("Another icebath installation signed this backup with a key that this server does not recognize. Restore it only if you made it there."), style.Warning
	case "unsigned":
		return kit.T("This backup is not signed, so its origin is unknown. Restore it only if you trust its source."), style.Warning
	case "forged":
		return kit.T("This backup was changed after it was signed. It cannot be restored."), style.Danger
	}
	return "", style.Neutral
}

// reasonWords describes why a backup or a snapshot was made.
func reasonWords(reason string) string {
	switch reason {
	case "hand", "snapshot":
		return kit.T("By hand")
	case "schedule":
		return kit.T("Schedule")
	case "update":
		return kit.T("Before an update")
	case "restore":
		return kit.T("Before a restore")
	case "":
		return "-"
	}
	return kit.Humanize(reason)
}

// partKind returns a label for the kind of data in a backup part.
func partKind(kind string) string {
	switch kind {
	case "data":
		return kit.T("Data")
	case "state":
		return kit.T("State")
	case "secret":
		return kit.T("Keys")
	}
	return kit.Humanize(kind)
}

// scheduleWords describes the backup schedule.
func scheduleWords(r *backupv1.ArchivesResponse) string {
	next := kit.When(at(r.GetNext()))
	switch r.GetSchedule() {
	case "full":
		return kit.T("Full backups are made on a schedule. The next backup is at %s.", next)
	case "snapshot":
		return kit.T("Snapshots are taken on a schedule. The next snapshot is at %s.", next)
	}
	return kit.T("Scheduled backups are off.")
}

// holds lists a backup's profiles, and the shared state if it is included.
func holds(profiles []string, shared bool) string {
	all := profiles
	if shared {
		all = append(append([]string{}, profiles...), kit.T("shared state"))
	}
	if len(all) == 0 {
		return "-"
	}
	return strings.Join(all, ", ")
}

// yesNo returns "Yes" or "No" in the window's language.
func yesNo(yes bool) string {
	if yes {
		return kit.T("Yes")
	}
	return kit.T("No")
}
