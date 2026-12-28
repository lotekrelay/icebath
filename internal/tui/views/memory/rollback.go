package memory

import (
	"context"
	"slices"
	"strconv"
	"strings"

	checkpointsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/checkpoints/v1/checkpointsv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Checkpoint tabs.
const (
	tabSaved   = "saved"
	tabStorage = "storage"
)

// checkpointSettings is the settings section for checkpoints.
const checkpointSettings = "tools.checkpoints"

// rollbackPlace is the part of the view that a /rollback or /checkpoints argument opens.
type rollbackPlace struct {
	profile string // Profile to show the storage for. Empty means the window's profile.
	tab     string
	diff    bool   // Whether to show the changes since the checkpoint in ref. An empty ref means the oldest checkpoint.
	ref     string // The checkpoint's number in the list, starting at 1, or the start of its hash
}

// parseRollback reads the /rollback or /checkpoints argument. The command finishes any restore before the view opens, so the view only
// selects the checkpoint.
func parseRollback(arg string) rollbackPlace {
	profile, arg := profileOf(arg)
	words := slices.DeleteFunc(strings.Fields(arg), func(w string) bool { return strings.HasPrefix(w, "--") })
	at := rollbackPlace{profile: profile, tab: tabSaved}
	if profile != "" {
		at.tab = tabStorage
	}
	if len(words) == 0 {
		return at
	}
	switch strings.ToLower(words[0]) {
	case "list", "ls":
	case "status", "prune", "clear", "checkpoints":
		at.tab = tabStorage
	case "diff":
		at.diff = true
		if len(words) > 1 {
			at.ref = words[1]
		}
	default:
		at.ref = words[0]
	}
	return at
}

// pickCheckpoint finds a checkpoint by its number in the list or by the start of its hash.
func pickCheckpoint(all []*checkpointsv1.Checkpoint, ref string) *checkpointsv1.Checkpoint {
	if n, err := strconv.Atoi(ref); err == nil && n > 0 && n <= len(all) {
		return all[n-1]
	}
	for _, p := range all {
		if ref != "" && strings.HasPrefix(p.GetHash(), strings.ToLower(ref)) {
			return p
		}
	}
	return nil
}

// checkpoints returns the checkpoint client.
func checkpoints(env *kit.Env) checkpointsv1connect.CheckpointServiceClient {
	return checkpointsv1connect.NewCheckpointServiceClient(env.Conn())
}

// rollbackView shows the chat session's checkpoints and the storage that all checkpoints use.
var rollbackView = component.New(func(c *state.Ctx, at rollbackPlace) element.Node {
	session := kit.UseSession(c)
	return kit.Body(kit.BodyProps{
		About: kit.T("icebath saves a project's files before the agent changes them. Use a checkpoint to restore them."),
	},
		kit.Tabs(at.tab,
			// The key resets the tab when the session changes.
			kit.Tab{ID: tabSaved, Label: kit.T("This session"), Content: savedTab(savedProps{at: at, session: session.ID, profile: session.Profile}).
				Key("session/" + session.ID)},
			kit.Tab{ID: tabStorage, Label: kit.T("Storage"), Content: storageTab(at.profile)},
		),
	)
})

// savedProps are the props of savedTab.
type savedProps struct {
	at      rollbackPlace
	session string
	profile string
}

// savedTab shows a session's checkpoints in a table, newest first.
var savedTab = component.New(func(c *state.Ctx, props savedProps) element.Node {
	env := kit.Use(c)
	listed := kit.UseQuery(c, func(ctx context.Context) (*checkpointsv1.ListResponse, error) {
		if props.session == "" {
			return nil, nil
		}
		return checkpoints(env).List(ctx, &checkpointsv1.ListRequest{SessionId: props.session, Profile: props.profile})
	})
	useReload(c, listed.Reload, kit.UseSession(c).Busy)
	of := project{session: props.session, profile: props.profile, folder: listed.Value.GetDirectory(), changed: listed.Reload}

	// The argument may ask for the changes since a checkpoint. They open once the list has loaded.
	opened := state.UseRef(c, false)
	state.UseEffect(c, func() state.Cleanup {
		all := listed.Value.GetCheckpoints()
		if !props.at.diff || opened.Current || len(all) == 0 {
			return nil
		}
		opened.Current = true
		if point := pickCheckpoint(all, props.at.ref); point != nil || props.at.ref == "" {
			openDiff(env, of, point)
		} else {
			env.Notify(style.Warning, kit.T("Checkpoints"), kit.T("No checkpoint matches \"%s\".", props.at.ref))
		}
		return nil
	}, state.On(listed.Loaded))

	if props.session == "" {
		return kit.Empty(kit.T("The chat has no session yet. Checkpoints show here once the agent changes files in a session."))
	}
	return kit.Load(listed, func(r *checkpointsv1.ListResponse) element.Node {
		var standing element.Node
		switch {
		case r == nil:
			return nil
		case !r.GetEnabled():
			standing = kit.Banner(style.Warning, kit.T("Checkpoints are off, so this session's files are not saved before the agent changes them."))
		case r.GetRefusal() != "":
			standing = kit.Banner(style.Warning, r.GetRefusal())
		}
		points := r.GetCheckpoints()
		selected := ""
		if p := pickCheckpoint(points, props.at.ref); p != nil {
			selected = p.GetHash()
		}
		number := map[string]int{}
		for i, p := range points {
			number[p.GetHash()] = i + 1
		}
		return kit.Body(kit.BodyProps{Plain: true, Group: kit.T("Checkpoints"), Actions: []kit.Action{
			{Label: kit.T("All changes"), Key: "a", Disabled: len(points) == 0, Do: func() { openDiff(env, of, nil) }},
			{Label: kit.T("Settings"), Key: "s", Primary: !r.GetEnabled(), Do: func() { env.Open(kit.SettingsView, checkpointSettings) }},
			{Label: kit.T("Reload"), Key: "r", Do: listed.Reload},
		}},
			standing,
			kit.Facts(kit.Fact{Label: kit.T("Project"), Value: r.GetDirectory()}),
			kit.Table(kit.TableProps[*checkpointsv1.Checkpoint]{
				Label: kit.T("Checkpoints"), Items: points, Key: (*checkpointsv1.Checkpoint).GetHash, Selected: state.Default(selected), NoSort: true,
				Empty: kit.T("This project has no checkpoints yet. icebath saves a checkpoint before the agent changes a file or runs a command."),
				Columns: []kit.Column[*checkpointsv1.Checkpoint]{
					{Title: kit.T("No."), Width: 4, Align: style.End, Text: func(p *checkpointsv1.Checkpoint) string { return kit.Number(number[p.GetHash()]) }},
					{Title: kit.T("Saved"), Width: 17, Text: func(p *checkpointsv1.Checkpoint) string { return short(p.GetWhen()) }},
					{Title: kit.T("Reason"), Width: style.Fr(1), Text: (*checkpointsv1.Checkpoint).GetReason},
					{Title: kit.T("Files"), Width: 6, Align: style.End, Text: func(p *checkpointsv1.Checkpoint) string { return some(p.GetFiles(), "") }},
					{Title: kit.T("Added"), Width: 7, Align: style.End, Text: func(p *checkpointsv1.Checkpoint) string { return some(p.GetInsertions(), "+") },
						Tone: func(*checkpointsv1.Checkpoint) style.Tone { return style.Success }},
					{Title: kit.T("Removed"), Width: 7, Align: style.End, Text: func(p *checkpointsv1.Checkpoint) string { return some(p.GetDeletions(), "-") },
						Tone: func(*checkpointsv1.Checkpoint) style.Tone { return style.Danger }},
				},
				OnOpen: func(p *checkpointsv1.Checkpoint) { openDiff(env, of, p) },
				Actions: func(p *checkpointsv1.Checkpoint) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Show changes"), Key: "v", Do: func() { openDiff(env, of, p) }},
						{Label: kit.T("Restore"), Key: "b", Tone: style.Danger, Do: func() { askRestore(env, of, p, "") }},
					}
				},
			}),
		)
	})
})

// some returns a number with a sign in front of it, or an empty string if n is zero.
func some(n int32, sign string) string {
	if n == 0 {
		return ""
	}
	return sign + kit.Number(n)
}

// project is a session's project. The checkpoints save its files.
type project struct {
	session string
	profile string
	folder  string
	changed func() // Called after a restore
}

// pointName describes a checkpoint by its short hash, its time and its reason.
func pointName(p *checkpointsv1.Checkpoint) string {
	if p.GetReason() == "" {
		return kit.T("%s from %s", p.GetShort(), kit.When(p.GetWhen().AsTime()))
	}
	return kit.T("%s from %s, \"%s\"", p.GetShort(), kit.When(p.GetWhen().AsTime()), p.GetReason())
}
