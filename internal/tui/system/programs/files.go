package programs

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	packagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/packages/v1/packagesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/safetext"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// verdict is how a verification found a program, with the order it lists in.
type verdict struct {
	order int
	state ui.State
	word  string
}

var verdicts = map[packagesv1.Verdict]verdict{
	packagesv1.Verdict_VERDICT_TAMPERED:    {0, ui.Failed, "changed"},
	packagesv1.Verdict_VERDICT_BROKEN:      {1, ui.Failed, "broken"},
	packagesv1.Verdict_VERDICT_UNREADABLE:  {2, ui.Failed, "unreadable"},
	packagesv1.Verdict_VERDICT_OUTDATED:    {3, ui.Attention, "not at its pin"},
	packagesv1.Verdict_VERDICT_STAGED:      {4, ui.Attention, "cannot run here"},
	packagesv1.Verdict_VERDICT_ABSENT:      {5, ui.Off, "not installed"},
	packagesv1.Verdict_VERDICT_OK:          {6, ui.Good, "as installed"},
	packagesv1.Verdict_VERDICT_PROVIDED:    {7, ui.Good, "from the system"},
	packagesv1.Verdict_VERDICT_SYSTEM:      {7, ui.Good, "from the system"},
	packagesv1.Verdict_VERDICT_UNSUPPORTED: {8, ui.Off, "no build"},
}

// judge returns the verdict of a program. A required program that is absent needs the person.
func judge(v *packagesv1.Verified) verdict {
	is, known := verdicts[v.GetVerdict()]
	switch {
	case !known:
		return verdict{3, ui.Attention, "unknown"}
	case v.GetVerdict() == packagesv1.Verdict_VERDICT_ABSENT && !v.GetOptional():
		return verdict{3, ui.Attention, "missing"}
	}
	return is
}

// files compares what is on disk with what was installed, and deletes what nothing uses.
var files = component.New(func(c *state.Ctx, s shared) element.Node {
	found, keep := state.UseState[*packagesv1.VerifyResponse](c, nil)
	verify := link.Do(c, link.Act[bool]{Name: "Verify the files", Inline: true,
		Ask: func(repair bool) *link.Question {
			if !repair {
				return nil
			}
			return &link.Question{Title: "Delete the damaged downloads?", Yes: "Delete them", Danger: true,
				Text: "The server deletes the damaged entries of the Python download cache at " + found.GetCache() + ", which every profile shares. They are downloaded again when something needs them: " +
					strings.Join(found.GetCorrupt(), ", ") + "."}
		},
		Call: func(ctx context.Context, conn link.Conn, repair bool) (link.Outcome, error) {
			checked, err := packagesv1connect.NewPackageServiceClient(conn).Verify(ctx, &packagesv1.VerifyRequest{Repair: repair})
			if err != nil {
				return link.Outcome{}, err
			}
			keep(checked)
			return verified(checked), nil
		}})
	// A run changes the files, so what was found is found again.
	began := s.run.Began().UnixNano()
	seen := state.UseRef(c, began)
	state.UseEffect(c, func() state.Cleanup {
		if !s.run.Pending() && seen.Current != began {
			if seen.Current = began; found != nil {
				verify.Run(false)
			}
		}
		return nil
	}, state.On(s.run.Pending(), began))
	check := ui.Do("Verify the files", "v", verify, false)
	commands := []ui.Command{check, ui.Do("Clean up", "u", s.run, work{verb: clean, title: "Delete what nothing uses?",
		text: "The server deletes downloads no pin keeps, partial downloads and old Python environments, for every profile on this computer. Installed programs stay."})}
	if len(found.GetCorrupt()) > 0 {
		commands = append(commands, ui.Do("Delete the damaged downloads", "r", verify, true))
	}
	var body element.Node
	shown := commands
	if found == nil {
		ui.UseCommands(c, commands...)
		body = before(check)
		shown = commands[1:] // The empty state offers the verification.
	} else {
		ui.UseCommands(c)
		body = ui.Browse(ui.Browser[*packagesv1.Verified]{Label: "Verified programs", Items: inOrder(found), Key: (*packagesv1.Verified).GetName, Page: commands,
			Row: func(v *packagesv1.Verified) ui.Row {
				is := judge(v)
				return ui.Row{State: is.state, Name: v.GetName(), About: v.GetVersion(), Status: is.word}
			},
			Commands: func(v *packagesv1.Verified) []ui.Command {
				switch v.GetVerdict() {
				case packagesv1.Verdict_VERDICT_BROKEN, packagesv1.Verdict_VERDICT_TAMPERED, packagesv1.Verdict_VERDICT_UNREADABLE, packagesv1.Verdict_VERDICT_OUTDATED:
					return []ui.Command{ui.Do("Repair", "c", s.run, work{verb: "check", name: v.GetName()})}
				}
				return nil
			},
			Detail: func(v *packagesv1.Verified) element.Node {
				facts := []ui.Fact{{Label: "Version", Value: cmp.Or(v.GetVersion(), "None")}}
				if v.GetOptional() {
					facts = append(facts, ui.Fact{Label: "Needed", Value: "Only by what uses it"})
				}
				var why element.Node
				if v.GetDetail() != "" {
					why = component.Text(safetext.CleanText(v.GetDetail()), ui.Prose)
				}
				return component.Col(component.Props{Gap: 1, FlexShrink: style.Off}, why, ui.Sheet(facts...))
			}})
	}
	var working element.Node
	if verify.Pending() {
		working = ui.Status(ui.Working, "Reading every installed file")
	}
	return ui.Page([]element.Node{ui.Buttons(false, shown...), working}, s.panel, ui.Outcome(verify), body)
})

// before says what a verification does, while none ran.
var before = component.New(func(c *state.Ctx, verify ui.Command) element.Node {
	return ui.Empty("Nothing verified yet", "Verifying compares every installed file with what the server recorded when it installed it, and changes nothing. "+
		"It finds a program that was damaged or changed by something else.", verify)
})

// verified says how a verification went: the programs first, then the cache of Python downloads.
func verified(v *packagesv1.VerifyResponse) link.Outcome {
	good, words, bad := 0, []string{}, map[string][]string{}
	for _, p := range inOrder(v) {
		is := judge(p)
		if is.state == ui.Failed || is.word == "missing" || p.GetVerdict() == packagesv1.Verdict_VERDICT_OUTDATED && !p.GetOptional() {
			if bad[is.word] == nil {
				words = append(words, is.word)
			}
			bad[is.word] = append(bad[is.word], p.GetName())
		} else if p.GetVerdict() == packagesv1.Verdict_VERDICT_OK {
			good++
		}
	}
	var cache []string
	if v.GetCacheError() != "" {
		cache = append(cache, "The Python download cache could not be checked. "+safetext.CleanText(v.GetCacheError()))
	}
	if n := len(v.GetCorrupt()); n > 0 {
		cache = append(cache, fmt.Sprintf("The Python download cache holds %s: %s.", counted(n, "damaged package"), strings.Join(v.GetCorrupt(), ", ")))
	}
	if n := len(v.GetRepaired()); n > 0 {
		cache = append(cache, fmt.Sprintf("Deleted %s from the Python download cache.", counted(n, "damaged package")))
	}
	fine := "Nothing is installed yet."
	if good > 0 {
		fine = counted(good, "program") + " as installed."
	} else if !v.GetOk() {
		fine = ""
	}
	out := link.Outcome{Said: fine, Detail: strings.Join(cache, "\n")}
	if !v.GetOk() {
		var all []string
		for _, word := range words {
			label := strings.ToUpper(word[:1]) + word[1:]
			if word == "changed" {
				label += " since it was installed"
			}
			all = append(all, label+": "+strings.Join(bad[word], ", ")+".")
		}
		out.Tone, out.Said, out.Next = link.Broke, cmp.Or(strings.Join(all, "\n"), "The programs are not all as they should be."), fine
	}
	return out
}

// inOrder returns what a verification found, what needs the person first.
func inOrder(v *packagesv1.VerifyResponse) []*packagesv1.Verified {
	all := slices.Clone(v.GetPrograms())
	slices.SortStableFunc(all, func(a, b *packagesv1.Verified) int { return cmp.Compare(judge(a).order, judge(b).order) })
	return all
}
