package automations

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1/sessionsv1connect"
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1/trajectoriesv1connect"
	"github.com/lotekrelay/icebath-server/v2/pkg/lang"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"

	"github.com/lotekrelay/icebath/v3/internal/tui/archive"
	"github.com/lotekrelay/icebath/v3/internal/tui/jobs"
	"github.com/lotekrelay/icebath/v3/internal/tui/link"
	"github.com/lotekrelay/icebath/v3/internal/tui/ui"
)

// compressions is the service whose background jobs compress trajectories.
const compressions = "trajectories"

// piece is a row of the Training data list: a file of trajectories, or a compression.
type piece struct {
	file *trajectoriesv1.File
	job  *runnerv1.Job
}

func (p piece) key() string {
	if p.job != nil {
		return "job/" + p.job.GetId()
	}
	return p.file.GetPath()
}

func (p piece) group() string {
	if p.job != nil {
		return "Compressions"
	}
	switch p.file.GetKind() {
	case "turns":
		return "From conversations"
	case "failed":
		return "From conversations that failed"
	case "batch":
		return "From batches"
	case "compressed":
		return "Compressed"
	}
	return word(p.file.GetKind())
}

// openedPiece is a dialog of the Training data tab: what it does, and the file it is about.
type openedPiece struct {
	what string
	file *trajectoriesv1.File
}

// training lists the files of trajectories, which are conversations in the form a model is trained on, with what makes and sends them.
var training = component.View(func(c *state.Ctx) element.Node {
	words, controls, copying := link.Words(c), jobs.Use(c), useCopy(c)
	dialogs, open := state.UseState(c, openedPiece{})
	shut := func() { open(openedPiece{}) }
	files := link.Load(c, func(ctx context.Context, conn link.Conn) (*trajectoriesv1.FilesResponse, error) {
		return trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Files(ctx, &trajectoriesv1.FilesRequest{})
	})
	state.UseInterval(c, readEvery, files.Reload)
	running := jobs.Follow(c, compressions)
	save := link.Do(c, link.Act[bool]{Name: "Save each conversation", Done: func(bool, link.Outcome) { files.Reload() },
		Ask: func(on bool) *link.Question {
			if !on {
				return nil
			}
			return &link.Question{Title: "Keep every conversation as training data?", Text: "From now on the server saves each reply of this profile with everything before it. The files are not encrypted, and they hold what was said, also by tools.", Yes: "Save them"}
		},
		Call: func(ctx context.Context, conn link.Conn, on bool) (link.Outcome, error) {
			done, err := trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Save(ctx, &trajectoriesv1.SaveRequest{On: on})
			return link.Did(done.GetMessage()), err
		}})
	export := archive.SaveSessions(c, nil)
	return ui.Show(files, func(r *trajectoriesv1.FilesResponse) element.Node {
		return ui.Show(running, func(all []*runnerv1.Job) element.Node {
			var items []piece
			for _, j := range all {
				items = append(items, piece{job: j})
			}
			for _, group := range []string{"batch", "compressed", "turns", "failed"} {
				for _, f := range r.GetFiles() {
					if f.GetKind() == group {
						items = append(items, piece{file: f})
					}
				}
			}
			turn := ui.Do("Save every conversation", "t", save, true)
			state := ui.Status(ui.Off, "Conversations are not saved as training data")
			if r.GetSaving() {
				turn = ui.Do("Stop saving conversations", "t", save, false)
				state = ui.Status(ui.Good, "Every conversation is saved as training data")
			}
			page := []ui.Command{turn, ui.Can("Export conversations", "e", func() { open(openedPiece{what: "export"}) })}
			var dialog element.Node
			switch dialogs.what {
			case "compress":
				dialog = compressForm(compressProps{file: dialogs.file, defaults: r.GetDefaults(), shut: shut})
			case "send":
				dialog = sendForm(sendProps{file: dialogs.file, shut: shut})
			case "export":
				dialog = exportForm(exportProps{run: export.Run, shut: shut})
			}
			return ui.Page([]element.Node{state, ui.Buttons(false, page...)}, archive.Show(words, export), ui.Browse(ui.Browser[piece]{Label: "Training data", Items: items, Key: piece.key, Group: piece.group, Page: page,
				Row: func(p piece) ui.Row {
					if p.job != nil {
						return jobs.Row(p.job)
					}
					return ui.Row{Name: first(p.file.GetTitle()), About: words.N(p.file.GetLines(), "One trajectory", "%d trajectories", p.file.GetLines()) + ", " + words.Size(float64(p.file.GetSize())), Status: away(words, p.file.GetModified())}
				},
				Text: func(p piece) string { return p.file.GetPath() },
				Commands: func(p piece) []ui.Command {
					if p.job != nil {
						return controls.Commands(p.job)
					}
					return []ui.Command{ui.Can("Compress", "c", func() { open(openedPiece{"compress", p.file}) }), ui.Can("Send to a data hub", "s", func() { open(openedPiece{"send", p.file}) }),
						ui.Can("Copy the path", "y", func() { copying("path of the file", p.file.GetPath()) })}
				},
				Detail: func(p piece) element.Node {
					if p.job != nil {
						return compressionDetail(words, p.job)
					}
					var facts sheet
					facts.add("File", reveal(p.file.GetPath()), "On the server's computer")
					facts.add("Trajectories", words.Number(p.file.GetLines()))
					facts.add("Size", words.Size(float64(p.file.GetSize())))
					facts.add("Changed", at(words, p.file.GetModified()))
					return ui.Sheet(facts...)
				},
				Empty: ui.Empty("No training data yet", "A batch leaves its answers here with every step, and so do conversations once they are saved. The files go to "+r.GetFolder()+".", turn)}), dialog)
		})
	})
})

// compressionDetail shows a compression with what it saved, which its record holds once it is done.
func compressionDetail(words *lang.Language, job *runnerv1.Job) element.Node {
	record, _ := icebath.CompressionOf(job)
	m := record.GetMetrics()
	if m == nil {
		return jobs.Detail(words, job)
	}
	var facts sheet
	facts.add("Tokens", words.Number(m.GetTokensBefore())+" before, "+words.Number(m.GetTokensAfter())+" after", fmt.Sprintf("%.0f%% of what it was", m.GetRatio()*100))
	facts.add("Compressed", words.Number(int(m.GetCompressed()))+" of "+words.Number(int(m.GetTotal())))
	if m.GetOverLimit() > 0 {
		facts.mark(ui.Attention, "Still too long", words.Number(int(m.GetOverLimit())))
	}
	if m.GetFailed() > 0 {
		facts.mark(ui.Failed, "Failed", words.Number(int(m.GetFailed())))
	}
	return stack(part("What it saved", ui.Sheet(facts...)), jobs.Detail(words, job))
}

type compressProps struct {
	file     *trajectoriesv1.File
	defaults *trajectoriesv1.CompressOptions
	shut     func()
}

// squeeze is a compression while the person writes it.
type squeeze struct {
	target, summary, sample int32
	output, tokenizer       string
	dry                     bool
}

// compressForm shortens the trajectories of a file to a number of tokens. The compression then shows in the list to its end.
var compressForm = component.New(func(c *state.Ctx, p compressProps) element.Node {
	path := p.file.GetPath()
	begin := link.Do(c, link.Act[squeeze]{Name: "Compress", Done: func(squeeze, link.Outcome) { p.shut() }, Call: func(ctx context.Context, conn link.Conn, v squeeze) (link.Outcome, error) {
		_, err := trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Compress(ctx, &trajectoriesv1.CompressRequest{RequestId: rand.Text(), Options: &trajectoriesv1.CompressOptions{
			Input: path, Output: strings.TrimSpace(v.output), Tokenizer: strings.TrimSpace(v.tokenizer), Target: v.target, Summary: v.summary, Sample: float64(v.sample), Dry: v.dry}})
		return link.Outcome{}, err
	}})
	return dialog("Compress "+first(p.file.GetTitle()), p.shut, func() element.Node {
		return component.Form(component.FormProps[squeeze]{Field: component.Field[squeeze]{Value: state.Default(squeeze{target: p.defaults.GetTarget(), summary: p.defaults.GetSummary(), tokenizer: p.defaults.GetTokenizer()})}, Action: begin.Submit, Render: func(v state.Binding[squeeze]) element.Node {
			return component.Col(component.Props{Gap: 1}, ui.Quiet("A model sums up the middle of each trajectory that is too long. The file stays as it is, and a new one gets the result.", ui.Prose),
				input("Tokenizer", "Qwen/Qwen3-8B", "That of the model you train: a repository at Hugging Face, or a folder on the server's computer.", v.Field(func(v *squeeze) *string { return &v.tokenizer }), nil),
				count("Tokens for each", "A trajectory that has fewer is copied.", v.Field(func(v *squeeze) *int32 { return &v.target }), 0, 100_000_000),
				count("Tokens for a summary", "", v.Field(func(v *squeeze) *int32 { return &v.summary }), 0, 1_000_000),
				count("Percent to take", "A part picked by chance. 0 takes all of them.", v.Field(func(v *squeeze) *int32 { return &v.sample }), 0, 100),
				input("Output", "Beside the file", "A file or folder on the server's computer.", v.Field(func(v *squeeze) *string { return &v.output }), nil),
				check("Only count, and write nothing", "", v.Field(func(v *squeeze) *bool { return &v.dry })), submit("Compress"))
		}})
	})
})

type sendProps struct {
	file *trajectoriesv1.File
	shut func()
}

// parcel is an upload while the person fills it in.
type parcel struct {
	place  string
	values map[string]string
	keep   bool
}

// sendForm sends a file of trajectories to one of the places the server knows, with secrets masked.
var sendForm = component.New(func(c *state.Ctx, p sendProps) element.Node {
	l, path := state.Use(c, link.Current), p.file.GetPath()
	places := link.Load(c, func(ctx context.Context, conn link.Conn) ([]*sessionsv1.Destination, error) {
		all, err := sessionsv1connect.NewSessionServiceClient(conn).Destinations(ctx, &sessionsv1.DestinationsRequest{})
		return all.GetDestinations(), err
	})
	send := link.Do(c, link.Act[*parcel]{Name: "Send the file", Call: func(ctx context.Context, conn link.Conn, v *parcel) (link.Outcome, error) {
		done, err := trajectoriesv1connect.NewTrajectoriesServiceClient(conn).Upload(ctx, &trajectoriesv1.UploadRequest{Path: path, Destination: v.place, Values: v.values, Keep: v.keep, RequestId: rand.Text()})
		out := link.Did(done.GetMessage())
		if !done.GetSent() {
			out.Tone = link.Note
		}
		return out, err
	}, Done: func(_ *parcel, out link.Outcome) {
		l.Tell(link.Notice{Tone: out.Tone, Title: "Send the file", Body: out.Text()})
		p.shut()
	}})
	return dialog("Send "+first(p.file.GetTitle()), p.shut, func() element.Node {
		return ui.Show(places, func(all []*sessionsv1.Destination) element.Node {
			if len(all) == 0 {
				return stack(ui.Status(ui.Off, "The server knows no place to send training data to."), actions(ui.Can("Close", "", p.shut)))
			}
			return component.Form(component.FormProps[parcel]{Field: component.Field[parcel]{Value: state.Default(parcel{place: all[0].GetName(), values: map[string]string{}})}, Action: func(ctx context.Context, v parcel) error { return send.Submit(ctx, &v) },
				Render: func(v state.Binding[parcel]) element.Node {
					var options []component.Choice[string]
					at := all[0]
					for _, d := range all {
						options = append(options, option(d.GetName(), d.GetTitle(), ""))
						if d.GetName() == v.Get().place {
							at = d
						}
					}
					fields := []element.Node{ui.Quiet("The file leaves this server. Keys and passwords in it are masked, and everything else that was said is not.", ui.Prose),
						choose("Where to", at.GetAbout(), v.Field(func(v *parcel) *string { return &v.place }), nil, options...)}
					keeps := false
					for _, f := range at.GetFields() {
						value := v.Map(func(v parcel) string { return v.values[f.GetKey()] }, func(text string) parcel {
							next := v.Get()
							next.values = maps.Clone(next.values)
							if next.values[f.GetKey()] = text; text == "" {
								delete(next.values, f.GetKey())
							}
							return next
						})
						if keeps = keeps || f.GetKeeps(); f.GetToggle() {
							fields = append(fields, check(f.GetTitle(), f.GetAbout(), value.Map(func(v string) bool { return v == "true" }, func(on bool) string { return map[bool]string{true: "true"}[on] })))
							continue
						}
						field := component.InputProps{TextField: component.TextField{Field: component.Field[string]{Props: component.Props{Label: f.GetTitle()}, Hint: f.GetAbout(), Required: f.GetNeeded() && !f.GetSaved(), Value: value}}}
						if f.GetSaved() {
							field.Placeholder = "The one that is saved"
						}
						if f.GetSecret() {
							field.Mask = '•'
						}
						fields = append(fields, component.Input(field))
					}
					if keeps {
						fields = append(fields, check("Keep what I typed for the next time", "The server saves it in the keys file of the profile.", v.Field(func(v *parcel) *bool { return &v.keep })))
					}
					return component.Col(component.Props{Gap: 1}, append(fields, submit("Send it"))...)
				}})
		})
	})
})

type exportProps struct {
	run  func(archive.Sessions)
	shut func()
}

// exporting is an export of conversations while the person writes it.
type exporting struct {
	search, to string
	raw, over  bool
}

// exportForm saves conversations of the profile on this computer as trajectories.
var exportForm = component.New(func(c *state.Ctx, p exportProps) element.Node {
	return dialog("Export conversations", p.shut, func() element.Node {
		return component.Form(component.FormProps[exporting]{Action: func(_ context.Context, v exporting) error {
			p.shut()
			p.run(archive.Sessions{Format: "trajectory", Filter: &sessionsv1.Filter{Search: strings.TrimSpace(v.search)}, To: strings.TrimSpace(v.to), Raw: v.raw, Overwrite: v.over})
			return nil
		}, Render: func(v state.Binding[exporting]) element.Node {
			return component.Col(component.Props{Gap: 1}, ui.Quiet("Conversations come to this computer in the form a model is trained on.", ui.Prose),
				component.Input(component.InputProps{TextField: component.TextField{Placeholder: "Every conversation", Field: component.Field[string]{Props: component.Props{Label: "Only those with", AutoFocus: true}, Hint: "Words of the title or of the first message.", Value: v.Field(func(v *exporting) *string { return &v.search })}}}),
				input("Folder on this computer", "The folder icebath keeps for exports", "", v.Field(func(v *exporting) *string { return &v.to }), nil),
				check("Leave secrets in", "Keys and passwords are masked otherwise.", v.Field(func(v *exporting) *bool { return &v.raw })),
				check("Replace files that are there", "", v.Field(func(v *exporting) *bool { return &v.over })), submit("Export"))
		}})
	})
})
