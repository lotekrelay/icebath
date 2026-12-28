package backup

import (
	"strings"

	backupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/backup/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// restoring is a backup that the user wants to restore.
type restoring struct {
	at       source
	name     string
	profiles []string // Profiles in the backup
	shared   bool     // The backup includes the shared state
	signer   string
	start    bringing // The form's initial values
}

// bringing selects the parts to restore from a backup and the target profile.
type bringing struct {
	part     string   // One of the bring constants. Empty means bringAll.
	profiles []string // Profiles to restore. Empty means all of them.
	as       string   // Target profile when a single profile is restored
	trust    bool     // The user trusts the backup
}

// bringingOf reads the restore options from a slash command.
func bringingOf(line given) bringing {
	b := bringing{profiles: line.all("profile"), as: line.value("as"), trust: line.has("trust")}
	switch {
	case line.has("common"):
		b.part = bringShared
	case line.has("alone"):
		b.part = bringProfiles
	}
	return b
}

// Backup parts to restore.
const (
	bringAll      = "all"
	bringProfiles = "profiles"
	bringShared   = "shared"
)

// askRestore asks which parts of a backup to restore, and restores them.
func askRestore(env *kit.Env, kept *shelf, r restoring) {
	env.Dialog(kit.Dialog{Title: kit.T("Restore %s", r.name), Tone: style.Danger, Width: 84, Body: func(shut func()) element.Node {
		return restoreForm(restoreProps{restoring: r, kept: kept, shut: shut})
	}})
}

type restoreProps struct {
	restoring
	kept *shelf
	shut func()
}

// restoreForm is the content of askRestore's dialog.
var restoreForm = component.New(func(c *state.Ctx, props restoreProps) element.Node {
	env := kit.Use(c)
	parts := state.UseBinding(c, state.Default(kit.Or(props.start.part, bringAll)))
	picked := state.UseBinding(c, state.Default(props.start.profiles))
	as := state.UseBinding(c, state.Default(props.start.as))
	trust := state.UseBinding(c, state.Default(props.start.trust))

	// A single profile can be restored under another name, whether it is the backup's only profile or the only selected profile.
	names := picked.Get()
	if len(names) == 0 {
		names = props.profiles
	}
	profiles := parts.Get() != bringShared
	single := profiles && len(names) == 1

	var choose, which, other, notice, trusted element.Node
	if props.shared && len(props.profiles) > 0 {
		choose = component.RadioGroup(component.RadioGroupProps[string]{
			Field: component.Field[string]{Props: component.Props{Label: kit.T("What to restore")}, Value: parts},
			Choices: component.Choices[string]{Options: []component.Choice[string]{
				{Item: component.Item{Label: kit.T("Everything")}, Value: bringAll},
				{Item: component.Item{Label: kit.T("Only the profiles")}, Value: bringProfiles},
				{Item: component.Item{Label: kit.T("Only the shared state")}, Value: bringShared},
			}},
		})
	}
	if profiles && len(props.profiles) > 1 {
		which = profilePicks(kit.T("Profiles"), kit.T("Leave this empty to restore all profiles."), props.profiles, picked)
	}
	if single {
		other = input(kit.T("Into the profile"), kit.T("Leave this empty to restore into %s. Enter another name to leave that profile unchanged.", names[0]),
			names[0], as)
	}
	if said, tone := signerNotice(props.signer); said != "" {
		notice = kit.Banner(tone, said)
		if props.signer != "forged" {
			trusted = toggle(kit.T("I trust this backup"), kit.T("If this is off, you are asked again before anything is written."), trust)
		}
	}
	send := func() {
		request := &backupv1.RestoreRequest{Path: props.at.path, Snapshot: props.at.snapshot, Upload: props.at.upload, Trust: trust.Get()}
		switch {
		case !profiles:
			request.Common = true
		case parts.Get() == bringProfiles:
			request.Alone = true
		}
		if profiles {
			request.Profiles = picked.Get()
		}
		if single {
			request.As = strings.TrimSpace(as.Get())
		}
		props.shut()
		restore(env, props.kept, props.name, request)
	}
	return dialog(footer(kit.T("Restore"), style.Danger, props.signer == "forged", props.shut, send),
		component.Text(kit.T("The backup's files replace the files on the server. The server first takes a snapshot of everything it replaces, so that you can go back.")),
		notice, choose, which, other, trusted,
	)
})
