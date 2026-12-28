package projects

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/google/uuid"

	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
	workspacev1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Comparisons to choose from: everything since the last commit, unstaged changes, staged changes, and everything since the session
// began.
const (
	compareAll     = "all"
	compareWorking = "working"
	compareStaged  = "staged"
	compareSession = "session"
)

// changesProps are changesPage's props.
type changesProps struct {
	scope  *workspacev1.Scope
	folder string // A folder in the repository to compare
	file   string // File to compare, or empty for all files
	local  bool   // The files are on the server's computer, not in a session's remote terminal
}

// patch is one file's part of a comparison.
type patch struct {
	name           string
	text           string
	added, removed int
	kind           string
}

// changesPage shows a folder's git repository: its branch, the changed files, and each file's diff.
var changesPage = component.New(func(c *state.Ctx, props changesProps) element.Node {
	env := kit.Use(c)
	mode, setMode := state.UseState(c, compareAll)
	selected, setSelected := state.UseState(c, "")
	target := kit.Or(props.file, props.folder)
	git := kit.UseQuery(c, func(ctx context.Context) (*workspacev1.GitResponse, error) {
		return workspaceService(env).Git(ctx, &workspacev1.GitRequest{Scope: props.scope, Path: target})
	}, target)
	read := kit.UseQuery(c, func(ctx context.Context) (*[]patch, error) {
		text, err := compared(ctx, env, props, mode)
		if err != nil {
			return nil, err
		}
		all := patches(text)
		return &all, nil
	}, props.folder, props.file, mode)
	hasSession := props.scope.GetSessionId() != ""
	names := map[string]string{
		compareAll:     kit.T("Everything since the last commit"),
		compareWorking: kit.T("Unstaged changes"),
		compareStaged:  kit.T("Staged changes"),
		compareSession: kit.T("Everything since the session began"),
	}
	order := []string{compareAll, compareWorking, compareStaged}
	if hasSession {
		order = append(order, compareSession)
	}
	choices := make([]component.Choice[string], len(order))
	for i, m := range order {
		choices[i] = component.Choice[string]{Item: component.Item{ID: m, Label: names[m]}, Value: m}
	}
	about := kit.T("Loading")
	switch {
	case git.Err != nil:
		about = kit.Said(git.Err)
	case git.Loaded && git.Value.GetRoot() == "":
		about = kit.T("This folder is not in a git repository.")
	case git.Loaded:
		about = joined(git.Value.GetRoot(), kit.Or(git.Value.GetBranch(), kit.T("not on a branch")))
	}
	return kit.Body(kit.BodyProps{Group: kit.T("Changes"), Actions: []kit.Action{
		{Label: kit.T("Switch comparison"), Key: "v", Do: func() {
			next := order[0]
			for i, m := range order[:len(order)-1] {
				if m == mode {
					next = order[i+1]
				}
			}
			setMode(next)
		}},
		{Label: kit.T("Worktrees"), Key: "t", Do: func() { env.Push(kit.T("Worktrees"), worktreesIn(props.folder)) }},
		{Label: kit.T("Reload"), Key: "r", Do: func() {
			git.Reload()
			read.Reload()
		}},
	}},
		short(about),
		component.Select(component.SelectProps[string]{
			Field:   component.Field[string]{Props: component.Props{Label: kit.T("Compare"), Style: style.Style{FlexShrink: style.Off}}, Value: state.Bind(mode, setMode)},
			Choices: component.Choices[string]{Options: choices},
		}),
		kit.Load(read, func(got *[]patch) element.Node {
			if got == nil || len(*got) == 0 {
				return kit.Empty(kit.T("There are no changes to show."))
			}
			current := (*got)[0]
			for _, p := range *got {
				if p.name == selected {
					current = p
				}
			}
			view := component.ScrollView(component.ScrollViewProps{Props: component.Props{Key: current.name, Label: kit.T("File changes"), Style: kit.Fill}},
				component.DiffView(component.DiffViewProps{Patch: current.text, FileName: current.name, WordDiff: true}))
			if len(*got) == 1 {
				return view
			}
			return kit.Split("changes", 0.42, kit.Table(kit.TableProps[patch]{
				Label: kit.T("Changed files"), Items: *got, Key: func(p patch) string { return p.name }, NoSort: true, Filter: len(*got) > 12,
				Selected: state.Bind(selected, setSelected),
				Columns: []kit.Column[patch]{
					{Title: kit.T("File"), Width: style.Fr(1), Text: func(p patch) string { return p.name }},
					{Title: kit.T("Change"), Width: 9, Quiet: true, Text: func(p patch) string { return p.kind }},
					{Title: kit.T("Lines"), Width: 13, Align: style.End, Text: func(p patch) string {
						return "+" + kit.Number(p.added) + " -" + kit.Number(p.removed)
					}},
				},
			}), view)
		}),
	)
})

// compared returns a comparison in git's output format. For the session's repository, the server creates it with the /diff command.
// For any other folder on this computer, the local git creates it.
func compared(ctx context.Context, env *kit.Env, props changesProps, mode string) (string, error) {
	session := props.scope.GetSessionId()
	if session == "" {
		return comparedHere(ctx, props, mode)
	}
	client := workspaceService(env)
	mine, err := client.Git(ctx, &workspacev1.GitRequest{Scope: props.scope, Path: kit.Or(env.Session().Folder, ".")})
	if err != nil {
		return "", err
	}
	asked, err := client.Git(ctx, &workspacev1.GitRequest{Scope: props.scope, Path: props.folder})
	switch {
	case err != nil:
		return "", err
	case mine.GetRoot() == asked.GetRoot():
	case mode == compareSession:
		return "", errorSaid(kit.T("The session does not work in this repository, so its changes here are not known."))
	case here(env) && props.local:
		return comparedHere(ctx, props, mode)
	default:
		return "", errorSaid(kit.T("The session works in another repository. Move it to this repository to compare the changes here."))
	}
	words := "/diff"
	if mode != compareWorking {
		words += " " + mode
	}
	if props.file != "" && mode != compareSession {
		// The command splits its arguments at every space. A question mark matches any character, so it replaces each space in the
		// path.
		words += " -- " + strings.Join(strings.Fields(strings.ReplaceAll(props.file, " ", "?")), "?")
	}
	answer, err := agentv1connect.NewAgentServiceClient(env.Conn()).Command(ctx, &agentv1.CommandRequest{
		SessionId: session, Line: words, Surface: kit.Surface, Folder: props.folder, RequestId: uuid.NewString(),
	})
	if err != nil {
		return "", err
	}
	_, text, ok := strings.Cut(answer.GetOutput(), "```diff\n")
	if !ok {
		return "", nil
	}
	if end := strings.LastIndex(text, "\n```"); end >= 0 {
		text = text[:end]
	}
	if props.file != "" && mode == compareSession {
		text = only(text, props.file)
	}
	return text, nil
}

// only returns one file's part of a comparison.
func only(text, file string) string {
	for _, p := range patches(text) {
		if strings.HasSuffix(slashed(file), "/"+p.name) {
			return p.text
		}
	}
	return ""
}

// comparedHere compares a folder with git on this computer. It turns off everything that the repository's settings could run, because
// a repository can come from anywhere.
func comparedHere(ctx context.Context, props changesProps, mode string) (string, error) {
	ctx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	base := []string{"-C", props.folder, "-c", "core.quotePath=false", "-c", "core.fsmonitor=false", "-c", "core.hooksPath="}
	run := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, "git", append(base[:len(base):len(base)], args...)...).Output()
		failed := (*exec.ExitError)(nil)
		switch {
		case err == nil:
		case errors.Is(err, exec.ErrNotFound):
			return "", errorSaid(kit.T("Git is not installed on this computer, so the changes cannot be compared."))
		case ctx.Err() != nil:
			return "", errorSaid(kit.T("Git took too long to compare the changes."))
		case errors.As(err, &failed) && failed.ExitCode() == 1:
			// Git exits with code 1 when it finds nothing, or when two files differ.
		case errors.As(err, &failed):
			return "", errorSaid(line(string(failed.Stderr)))
		default:
			return "", err
		}
		return string(out), nil
	}
	drivers, err := run("config", "--includes", "--local", "--name-only", "--get-regexp", `^filter\.`)
	if err != nil {
		return "", err
	}
	for _, key := range strings.Fields(drivers) {
		value := ""
		if strings.HasSuffix(key, ".required") {
			value = "false"
		}
		base = append(base, "-c", key+"="+value)
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=all"}
	switch mode {
	case compareStaged:
		args = append(args, "--cached")
	case compareAll:
		// A repository without a commit is compared with an empty folder.
		since := "HEAD"
		if found, err := run("rev-parse", "--verify", "--quiet", since); err != nil {
			return "", err
		} else if found == "" {
			since = emptyFolder
		}
		args = append(args, since)
	}
	paths := []string{"--"}
	if props.file != "" {
		paths = append(paths, props.file)
	}
	text, err := run(append(args, paths...)...)
	if err != nil || mode == compareStaged {
		return text, err
	}
	// Untracked files are changes too.
	listed, err := run(append([]string{"ls-files", "--others", "--exclude-standard", "-z"}, paths...)...)
	if err != nil {
		return "", err
	}
	for i, file := range strings.Split(strings.TrimSuffix(listed, "\x00"), "\x00") {
		if file == "" || i >= untrackedMost {
			break
		}
		added, err := run("diff", "--no-ext-diff", "--no-textconv", "--no-index", "--", "/dev/null", file)
		if err != nil {
			return "", err
		}
		text += added
	}
	return text, nil
}

// emptyFolder is git's hash for an empty folder.
const emptyFolder = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// untrackedMost is the maximum number of untracked files to compare.
const untrackedMost = 200

// patches splits a comparison into one patch for each file.
func patches(text string) []patch {
	const head = "diff --git "
	if !strings.HasPrefix(text, head) {
		_, after, ok := strings.Cut(text, "\n"+head)
		if !ok {
			return nil
		}
		text = head + after
	}
	var out []patch
	for i, part := range strings.Split(text, "\n"+head) {
		if i > 0 {
			part = head + part
		}
		out = append(out, readPatch(part))
	}
	return out
}

// readPatch reads the file name, the kind of change and the line counts from one file's diff.
func readPatch(text string) patch {
	p := patch{text: text, kind: kit.T("Changed")}
	inside, old := false, ""
	for i, l := range strings.Split(text, "\n") {
		switch {
		case inside && strings.HasPrefix(l, "+"):
			p.added++
		case inside && strings.HasPrefix(l, "-"):
			p.removed++
		case inside:
		case strings.HasPrefix(l, "@@"):
			inside = true
		case i == 0:
			if _, name, ok := strings.Cut(l, " b/"); ok {
				p.name = strings.TrimSuffix(name, `"`)
			}
		case strings.HasPrefix(l, "new file"):
			p.kind = kit.T("New")
		case strings.HasPrefix(l, "deleted file"):
			p.kind = kit.T("Deleted")
		case strings.HasPrefix(l, "rename to "):
			p.kind, p.name = kit.T("Renamed"), strings.TrimPrefix(l, "rename to ")
		case strings.HasPrefix(l, "--- a/"):
			old = strings.TrimRight(strings.TrimPrefix(l, "--- a/"), "\t\r")
		case strings.HasPrefix(l, "+++ b/"):
			p.name = strings.TrimRight(strings.TrimPrefix(l, "+++ b/"), "\t\r")
		}
	}
	p.name = kit.Or(p.name, old, kit.T("A file"))
	return p
}
