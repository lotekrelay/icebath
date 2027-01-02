package views

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"time"

	diskcleanupv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/diskcleanup/v1"
	"github.com/lotekrelay/matrix/app"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
	"github.com/lotekrelay/icebath/v3/internal/tui/nav"
	"github.com/lotekrelay/icebath/v3/internal/tui/rt"
)

func conCleanupCategoryLabel(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "temp":
		return "Temporary"
	case "test":
		return "Test output"
	case "research":
		return "Research"
	case "download":
		return "Download"
	case "chrome-profile":
		return "Chrome profile"
	case "cron-output":
		return "Cron output"
	case "other":
		return "Other"
	case "":
		return "Other"
	default:
		return strings.ReplaceAll(cat, "-", " ")
	}
}

func conFormatCleanupRun(resp *diskcleanupv1.RunResponse) string {
	if resp == nil {
		return "Disk cleanup completed"
	}
	r := resp.GetRun()
	if s := strings.TrimSpace(resp.GetSaid()); s != "" {
		if r != nil && len(r.GetErrors()) > 0 && !strings.Contains(strings.ToLower(s), "error") && !strings.Contains(strings.ToLower(s), "fail") {
			return fmt.Sprintf("%s (%s)", s, kit.Plural(len(r.GetErrors()), "error", "errors"))
		}
		return s
	}
	if r == nil {
		return "Disk cleanup completed"
	}
	if s := strings.TrimSpace(r.GetSaid()); s != "" {
		return s
	}
	var parts []string
	parts = append(parts, fmt.Sprintf("Deleted %s, freed %s", kit.Plural(int(r.GetDeleted()), "path", "paths"), kit.FormatBytes(r.GetFreed())))
	if len(r.GetKept()) > 0 {
		parts = append(parts, fmt.Sprintf("%d kept", len(r.GetKept())))
	}
	if len(r.GetErrors()) > 0 {
		parts = append(parts, fmt.Sprintf("%s failed: %s", kit.Plural(len(r.GetErrors()), "path", "paths"), r.GetErrors()[0]))
	}
	return strings.Join(parts, " · ")
}

type trackedPathsPanelProps struct {
	Runtime    *rt.Runtime
	Status     *diskcleanupv1.StatusResponse
	OnNavigate func(nav.Route)
	OnNotice   func(string)
}

// trackedPathsPanel lists the paths disk cleanup tracks, with Track, Untrack, search, and Delete.
var trackedPathsPanel = component.New(func(c *state.Ctx, p trackedPathsPanelProps) element.Node {
	t := state.Use(c, app.Theme)
	path, setPath := state.UseState(c, "")
	category, setCategory := state.UseState(c, "")
	search, setSearch := state.UseState(c, "")
	confirm, setConfirm := state.UseState[*diskcleanupv1.Item](c, nil)

	svcs := p.Runtime.Services()
	notice := func(msg string) {
		if p.OnNotice != nil && msg != "" {
			p.OnNotice(msg)
		}
	}
	track := func() {
		target := strings.TrimSpace(path)
		if target == "" || svcs == nil || svcs.DiskCleanup == nil {
			return
		}
		go func() {
			bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 20*time.Second)
			defer cancel()
			resp, err := svcs.DiskCleanup.Track(bg, &diskcleanupv1.TrackRequest{
				Path:      target,
				Category:  category,
				Cwd:       p.Runtime.CWD(),
				RequestId: rand.Text(),
			})
			if err != nil {
				notice(rt.DescribeError(err).Message)
				return
			}
			msg := strings.TrimSpace(resp.GetSaid())
			if !resp.GetTracked() && !resp.GetAlready() && resp.GetWhy() != "" {
				if msg != "" && !strings.Contains(msg, resp.GetWhy()) {
					msg += " (" + resp.GetWhy() + ")"
				} else if msg == "" {
					msg = "Not tracked: " + resp.GetWhy()
				}
			}
			notice(msg)
			if resp.GetTracked() || resp.GetAlready() {
				setPath("")
			}
		}()
	}

	catOpts := []component.Choice[string]{
		{Item: component.Item{Label: "Auto detect"}, Value: ""},
	}
	seenCat := map[string]bool{"": true}
	for _, tc := range p.Status.GetCategories() {
		cName := strings.TrimSpace(tc.GetCategory())
		if cName != "" && !seenCat[cName] {
			seenCat[cName] = true
			catOpts = append(catOpts, component.Choice[string]{Item: component.Item{Label: conCleanupCategoryLabel(cName)}, Value: cName})
		}
	}
	for _, cName := range []string{"temp", "test", "research", "download", "chrome-profile", "cron-output", "other"} {
		if !seenCat[cName] {
			seenCat[cName] = true
			catOpts = append(catOpts, component.Choice[string]{Item: component.Item{Label: conCleanupCategoryLabel(cName)}, Value: cName})
		}
	}

	nodes := []element.Node{kit.GroupCard(t, "Track a path", "", nil,
		component.Row(component.Props{Width: style.Full, Gap: 1, AlignItems: style.Center, FlexShrink: style.Off},
			component.Input(component.InputProps{
				TextField: component.TextField{
					Field: component.Field[string]{
						Props: component.Props{ID: "cleanup-path", FlexGrow: 1, FlexBasis: style.Zero, MinWidth: style.Zero},
						Value: state.Bind(path, setPath),
					},
					Placeholder: "File or folder on the server...",
					OnSubmit:    func(string) { track() },
				},
			}),
			component.Select(component.SelectProps[string]{
				Field: component.Field[string]{
					Props: component.Props{ID: "cleanup-category", Width: style.Cells(20)},
					Value: state.Bind(category, setCategory),
				},
				Choices: component.Choices[string]{Options: catOpts},
			}),
			kit.PrimaryBtn("cleanup-track", "Track", style.Primary, track),
		),
	)}

	allItems := p.Status.GetItems()
	if len(allItems) > 0 {
		nodes = append(nodes, component.Input(component.InputProps{
			TextField: component.TextField{
				Field: component.Field[string]{
					Props: component.Props{ID: "cleanup-search", Width: style.Full},
					Value: state.Bind(search, setSearch),
				},
				Placeholder: fmt.Sprintf("Filter %s...", kit.Plural(len(allItems), "tracked path", "tracked paths")),
			},
			Prefix: "⌕ ",
		}))
	}
	q := strings.ToLower(strings.TrimSpace(search))
	var items []*diskcleanupv1.Item
	for _, it := range allItems {
		if q != "" {
			hay := strings.ToLower(it.GetShown() + " " + it.GetPath() + " " + conCleanupCategoryLabel(it.GetCategory()) + " " + it.GetCategory() + " " + it.GetBy() + " " + it.GetNote() + " " + it.GetWhy())
			if !strings.Contains(hay, q) {
				continue
			}
		}
		items = append(items, it)
	}
	if len(allItems) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "No tracked paths", "Temporary files created by tools appear here.", nil))
	} else if len(items) == 0 {
		nodes = append(nodes, kit.EmptyState(t, "No matching paths", "Try a different filter term.", nil))
	}
	for start := 0; start < len(items); {
		end := start
		var rows []element.Node
		for ; end < len(items) && items[end].GetDue() == items[start].GetDue(); end++ {
			it := items[end]
			desc := it.GetNote()
			if desc == "" {
				desc = it.GetWhy()
			}
			var acts []element.Node
			if sid := strings.TrimSpace(it.GetSession()); sid != "" && p.OnNavigate != nil {
				acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("cleanup-sess-%d", end), "Open conversation", style.ToneAuto, func() {
					p.Runtime.OpenSession(sid)
					p.OnNavigate(nav.CanvasRoute(nav.ViewConversations, "chat", "", "", ""))
				}))
			}
			acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("cleanup-forget-%d", end), "Untrack", style.ToneAuto, func() {
				if svcs == nil || svcs.DiskCleanup == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 15*time.Second)
					defer cancel()
					resp, err := svcs.DiskCleanup.Forget(bg, &diskcleanupv1.ForgetRequest{Path: it.GetPath(), RequestId: rand.Text()})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					notice(resp.GetSaid())
				}()
			}))
			if it.GetDeletable() {
				acts = append(acts, kit.SecondaryBtn(fmt.Sprintf("cleanup-delete-%d", end), "Delete", style.Danger, func() { setConfirm(it) }))
			}
			var metaParts []string
			metaParts = append(metaParts, conCleanupCategoryLabel(it.GetCategory()))
			if it.GetDir() {
				metaParts = append(metaParts, "folder")
			}
			if it.GetAbout() != "" {
				metaParts = append(metaParts, it.GetAbout())
			}
			if by := strings.TrimSpace(it.GetBy()); by != "" {
				metaParts = append(metaParts, "by "+by)
			}
			meta := strings.Join(metaParts, " · ")
			if desc != "" {
				desc = meta + " · " + desc
			} else {
				desc = meta
			}
			rows = append(rows, kit.ListRow(t, it.GetShown(), "", desc, acts...))
		}
		if card := kit.GroupCard(t, items[start].GetHeading(), fmt.Sprintf("%d", end-start), nil, rows...); card != nil {
			nodes = append(nodes, card)
		}
		start = end
	}

	if confirm != nil {
		it := confirm
		title := "Delete tracked path?"
		msg := cmp.Or(strings.TrimSpace(it.GetQuestion()), "Permanently deletes "+it.GetShown()+".")
		if it.GetDir() {
			title = "Delete tracked folder?"
			msg += "\n\nThis is a folder — all files inside it will be permanently deleted."
		}
		nodes = append(nodes, kit.ConfirmDialog(t, kit.ConfirmDialogProps{
			ID:           "cleanup-delete-confirm",
			Title:        title,
			Message:      msg,
			ConfirmLabel: "Delete",
			ConfirmTone:  style.Danger,
			OnCancel:     func() { setConfirm(nil) },
			OnConfirm: func() {
				setConfirm(nil)
				if svcs == nil || svcs.DiskCleanup == nil {
					return
				}
				go func() {
					bg, cancel := context.WithTimeout(p.Runtime.Ctx(), 60*time.Second)
					defer cancel()
					resp, err := svcs.DiskCleanup.Delete(bg, &diskcleanupv1.DeleteRequest{Path: it.GetPath(), RequestId: rand.Text()})
					if err != nil {
						notice(rt.DescribeError(err).Message)
						return
					}
					notice(conFormatCleanupRun(resp))
				}()
			},
		}))
	}
	return component.Col(component.Props{Width: style.Full, Gap: 1, FlexShrink: style.Off}, nodes...)
})
