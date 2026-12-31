package settings

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"

	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

const attention = "Needs attention"

// held is a line of Files and checks: a settings file, something wrong in one, or a value in use.
type held struct {
	key, group  string
	name, about string
	path        string // The file it is.
	stray       string // The leftover key it is.
	state       ui.State
	status      string
}

// files shows the settings files whole, what the server found wrong in them, who manages them, and what is in use.
var files = component.View(func(c *state.Ctx) element.Node {
	known := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.FilesResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Files(ctx, &configv1.FilesRequest{})
	})
	used := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.ShowResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Show(ctx, &configv1.ShowRequest{})
	})
	checked := useChecks(c)
	unset := useUnset(c, checked.Reload)
	return ui.Show(known, func(f *configv1.FilesResponse) element.Node {
		found, _ := checked.Value()
		now, _ := used.Value()
		var trouble []element.Node
		if checked.Err() != nil {
			trouble = append(trouble, ui.Status(ui.Failed, "The checks did not run. "+link.Sentence(checked.Err())))
		}
		if used.Err() != nil {
			trouble = append(trouble, ui.Status(ui.Failed, "What is in use could not be read. "+link.Sentence(used.Err())))
		}
		return component.Col(ui.Filling(component.Props{Gap: 1}), element.Fragment(trouble...), ui.InBrowser("Edit the files as text", "e", "general", "files"), ui.Browse(ui.Browser[held]{Label: "files and checks",
			Items: slices.Concat(problems(found), onServer(f), inUse(now)),
			Key:   func(h held) string { return h.key }, Group: func(h held) string { return h.group },
			Row: func(h held) ui.Row { return ui.Row{State: h.state, Name: h.name, About: h.about, Status: h.status} },
			Detail: func(h held) element.Node {
				if h.path != "" {
					return contents(h.path)
				}
				if h.group == attention {
					return ui.Sheet(ui.Fact{Label: "Problem", Value: h.name, State: ui.Attention, Notes: []string{h.about}})
				}
				return ui.Sheet(ui.Fact{Label: "Value", Value: cmp.Or(h.about, "Not set")})
			},
			Commands: func(h held) []ui.Command {
				if h.stray == "" {
					return nil
				}
				return []ui.Command{ui.Do("Remove it", "x", unset, h.stray)}
			},
			Page: []ui.Command{ui.Can("Check again", "r", func() { known.Reload(); checked.Reload(); used.Reload() })}}))
	})
})

// problems lists what the server found wrong in the settings files.
func problems(found *configv1.CheckResponse) []held {
	var all []held
	for i, line := range found.GetDiagnostics() {
		all = append(all, held{key: "wrong " + strconv.Itoa(i), group: attention, name: line, state: ui.Attention})
	}
	for _, stray := range found.GetStrays() {
		all = append(all, held{key: "stray " + stray, group: attention, name: stray, about: "No setting has this name.", stray: stray, state: ui.Attention, status: "unused"})
	}
	return all
}

// onServer lists the settings files and who else decides over settings.
func onServer(f *configv1.FilesResponse) []held {
	var all []held
	file := func(path, name string, exists bool) {
		if path == "" {
			return
		}
		h := held{key: "file " + path, group: "Files on " + cmp.Or(f.GetHost(), "the server"), name: name, about: path, path: path}
		if !exists {
			h.state, h.status = ui.Off, "not there yet"
		}
		all = append(all, h)
	}
	file(f.GetShared(), "Settings of every profile", f.GetSharedExists())
	file(f.GetOwn(), "Settings of this profile", f.GetOwnExists())
	file(f.GetEnv(), "Keys of this profile", f.GetEnvExists())
	other := func(name, value string) {
		if value != "" {
			all = append(all, held{key: "managed " + name, group: "Managed by", name: name, about: value})
		}
	}
	other("Remote configuration", f.GetRemote())
	other("Package manager", f.GetManagedSystem())
	other("Administrator", f.GetManagedDir())
	other("Settings an administrator sets", strings.Join(f.GetManagedKeys(), ", "))
	other("Variables an administrator sets", strings.Join(f.GetManagedEnv(), ", "))
	other("Copies of the settings", f.GetBackups())
	return all
}

// inUse lists the keys, chat apps and skill values the profile has, with secrets masked by the server.
func inUse(now *configv1.ShowResponse) []held {
	var all []held
	add := func(group string, rows []*configv1.Shown) {
		for _, r := range rows {
			h := held{key: group + " " + r.GetOwner() + r.GetLabel(), group: group, name: r.GetLabel(), about: r.GetValue(), state: ui.Off, status: "not set"}
			if r.GetSet() {
				h.state, h.status = ui.Good, "set"
			}
			all = append(all, h)
		}
	}
	add("Keys", now.GetKeys())
	add("Chat apps", now.GetPlatforms())
	add("Skill values", now.GetSkills())
	return all
}

// contents shows a settings file as it is on disk. The server masks the secrets in the keys file.
var contents = component.New(func(c *state.Ctx, path string) element.Node {
	text := link.Load(c, func(ctx context.Context, conn link.Conn) (*configv1.ReadResponse, error) {
		return configv1connect.NewConfigServiceClient(conn).Read(ctx, &configv1.ReadRequest{Path: path})
	}, path)
	return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, ui.Quiet(path, ui.Prose), ui.Show(text, func(f *configv1.ReadResponse) element.Node {
		switch {
		case !f.GetExists():
			return ui.Quiet("The file is not there yet. The server makes it with the first change.", ui.Prose)
		case strings.TrimSpace(f.GetText()) == "":
			return ui.Quiet("The file is empty.")
		}
		return component.Text(f.GetText(), style.Style{TextWrap: style.WrapWord})
	}))
})
