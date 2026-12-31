package settings

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	configv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/config/v1/configv1connect"
	languagesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/languages/v1/languagesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// languages lists the languages icebath speaks in the profile, and turns to one.
var languages = component.View(func(c *state.Ctx) element.Node {
	listed := link.Load(c, func(ctx context.Context, conn link.Conn) (*languagesv1.ListResponse, error) {
		return languagesv1connect.NewLanguageServiceClient(conn).List(ctx, &languagesv1.ListRequest{})
	}).On(c, "languages")
	use := link.Do(c, link.Act[string]{Name: "Change the language", Done: func(string, link.Outcome) { listed.Reload() },
		Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
			value := icebath.ResetValue
			if id != "" {
				var err error
				if value, err = icebath.EncodeValue(id); err != nil {
					return link.Outcome{}, err
				}
			}
			saved, err := configv1connect.NewConfigServiceClient(conn).Set(ctx, &configv1.SetRequest{Key: "language.use", Value: value, Consented: link.Consented(ctx)})
			return link.Did(saved.GetNote()), err
		}})
	export := link.Do(c, link.Act[string]{Name: "Write what is not translated", Call: func(ctx context.Context, conn link.Conn, id string) (link.Outcome, error) {
		done, err := languagesv1connect.NewLanguageServiceClient(conn).Export(ctx, &languagesv1.ExportRequest{Language: id})
		return link.Outcome{Said: fmt.Sprintf("%d texts wait for a translator.", done.GetTexts()), Detail: done.GetPath()}, err
	}})
	return ui.Show(listed, func(all *languagesv1.ListResponse) element.Node {
		return ui.Browse(ui.Browser[*languagesv1.Language]{Label: "languages", Items: all.GetLanguages(), Key: (*languagesv1.Language).GetId,
			Row: func(l *languagesv1.Language) ui.Row {
				row := ui.Row{Name: l.GetEndonym(), About: l.GetEnglish(), Status: share(l)}
				if l.GetId() == all.GetSpeaking() {
					row.State, row.Status = ui.Good, "in use, "+row.Status
				}
				return row
			},
			Page: []ui.Command{ui.Do("Follow this computer", "f", use, "")},
			Commands: func(l *languagesv1.Language) []ui.Command {
				commands := []ui.Command{ui.Do("Speak it in this profile", "", use, l.GetId())}
				if l.GetSaid() < l.GetTexts() {
					commands = append(commands, ui.Do("Write what is not translated", "w", export, l.GetId()))
				}
				return commands
			},
			Detail: func(l *languagesv1.Language) element.Node {
				facts := []ui.Fact{{Label: "English name", Value: l.GetEnglish()}, {Label: "ID", Value: l.GetId()},
					{Label: "Translated", Value: fmt.Sprintf("%d of %d texts", l.GetSaid(), l.GetTexts())}}
				if l.GetId() == all.GetChosen() {
					facts = append(facts, ui.Fact{Label: "Chosen by", Value: "This profile", Notes: []string{"F follows the language of this computer instead."}})
				}
				if len(l.GetSources()) > 0 {
					facts = append(facts, ui.Fact{Label: "Comes from", Value: strings.Join(l.GetSources(), ", ")})
				}
				return ui.Sheet(facts...)
			}})
	})
})

// share says how much of the server's words a language translates.
func share(l *languagesv1.Language) string {
	if l.GetTexts() == 0 {
		return "no texts"
	}
	return strconv.Itoa(int(int64(l.GetSaid())*100/int64(l.GetTexts()))) + "%"
}
