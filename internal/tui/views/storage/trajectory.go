package storage

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"

	icebath "github.com/lotekrelay/icebath-server/v2"
	runnerv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/runner/v1"
	sessionsv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/sessions/v1"
	trajectoriesv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/trajectories/v1/trajectoriesv1connect"
	"github.com/lotekrelay/matrix/component"
	"github.com/lotekrelay/matrix/element"
	"github.com/lotekrelay/matrix/state"
	"github.com/lotekrelay/matrix/style"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// Tabs in the trajectories view.
const (
	partFiles = "files"
	partJobs  = "jobs"
)

// training is the trajectories view's state. It outlives the components.
type training struct {
	profile string
	tab     *state.Store[string]
	file    *state.Store[string] // Selected file
	job     *state.Store[string] // Selected compression
	start   *starting
}

// trajectories returns the client for the saved trajectories.
func trajectories(env *kit.Env) trajectoriesv1connect.TrajectoriesServiceClient {
	return trajectoriesv1connect.NewTrajectoriesServiceClient(env.Conn())
}

// renderTrajectories returns the trajectories view for "[list|save|upload|compress|jobs|show|stop|continue|remove ...]", the same
// argument that /trajectory takes.
func renderTrajectories(arg string) element.Node {
	profile, rest := splitProfile(arg)
	given := parse(rest, "to", "set", "output", "target", "summary", "tokenizer", "model", "sample", "seed")
	t := &training{profile: profile, tab: state.NewStore(partFiles), file: state.NewStore(""), job: state.NewStore(""), start: &starting{}}
	named := given.word(1)
	switch given.word(0) {
	case "jobs":
		t.tab.Set(partJobs)
	case "show", "stop", "continue", "remove":
		t.tab.Set(partJobs)
		if named != "" {
			t.start.run = func(env *kit.Env) { t.openJob(env, named) }
		}
	case "save":
		if on := strings.EqualFold(named, "on"); on || strings.EqualFold(named, "off") {
			t.start.run = func(env *kit.Env) { t.askSaving(env, on, nil) }
		}
	case "upload":
		if named != "" {
			start := sending{name: given.value("to"), values: map[string]string{}, keep: given.has("keep")}
			for _, pair := range given.options["set"] {
				if key, value, ok := strings.Cut(pair, "="); ok {
					start.values[key] = value
				}
			}
			t.start.run = func(env *kit.Env) { t.askUpload(env, named, start) }
		}
	case "compress":
		options := &trajectoriesv1.CompressOptions{
			Input: named, Output: given.value("output"), Tokenizer: given.value("tokenizer"), Model: given.value("model"), Dry: given.has("dry"),
		}
		number := func(name string) int64 {
			n, _ := strconv.ParseInt(strings.ReplaceAll(given.value(name), "_", ""), 10, 64)
			return n
		}
		options.Target, options.Summary, options.Seed = int32(number("target")), int32(number("summary")), number("seed")
		options.Sample, _ = strconv.ParseFloat(strings.TrimSuffix(given.value("sample"), "%"), 64)
		t.start.run = func(env *kit.Env) { t.askCompress(env, options) }
	}
	return trainingView(t)
}

// trainingView is the view for trajectories saved for model training.
func trainingView(t *training) *element.Element {
	return element.New(func(c *state.Ctx, t *training) element.Node {
		env := kit.Use(c)
		useStart(c, t.start)
		// The server sends the jobs when the view opens, and again after every change to a job.
		jobs := kit.UseFollow(c, func(ctx context.Context, each func(*runnerv1.JobsResponse)) *icebath.Follower {
			return env.Client.FollowJobs(ctx, &runnerv1.JobsRequest{Profile: t.profile, Owner: compressions}, each, icebath.FollowOptions{}).Follower
		})
		badge := ""
		if n := running(jobs.Value.GetJobs()); n > 0 {
			badge = strconv.Itoa(n)
		}
		return kit.Body(kit.BodyProps{About: kit.T("A trajectory is a session in a format for training models. Secrets in it are masked.")},
			aboutProfile(t.profile),
			tabs(tabsProps{at: t.tab, all: []kit.Tab{
				{ID: partFiles, Label: kit.T("Files"), Content: files(filesProps{t: t, done: finished(jobs.Value.GetJobs())})},
				{ID: partJobs, Label: kit.T("Compressions"), Badge: badge, Content: compressionsPart(jobsProps{t: t, jobs: jobs})},
			}}),
		)
	}, t)
}

// filesProps are the props for the files component.
type filesProps struct {
	t    *training
	done int // Number of finished compressions. Each can leave a new file.
}

// files lists the trajectory files and shows whether the server saves new trajectories.
var files = component.New(func(c *state.Ctx, props filesProps) element.Node {
	env, t := kit.Use(c), props.t
	read := kit.UseQuery(c, func(ctx context.Context) (*trajectoriesv1.FilesResponse, error) {
		return trajectories(env).Files(ctx, &trajectoriesv1.FilesRequest{Profile: t.profile})
	}, props.done)
	r := read.Value
	selected := rowsOf(c, t.file, r.GetFiles(), (*trajectoriesv1.File).GetPath)
	return kit.Body(kit.BodyProps{Plain: true, Actions: []kit.Action{
		{Label: kit.T("Save every reply"), Key: "s", Primary: true, Hidden: !read.Loaded || r.GetSaving(), Do: func() { t.askSaving(env, true, read.Reload) }},
		{Label: kit.T("Stop saving"), Key: "s", Hidden: !r.GetSaving(), Do: func() { t.askSaving(env, false, read.Reload) }},
		{Label: kit.T("Compress a file or a folder"), Key: "n", Do: func() {
			t.askCompress(env, &trajectoriesv1.CompressOptions{Input: r.GetFolder()})
		}},
		{Label: kit.T("Export sessions"), Key: "e", Do: func() { env.Open("storage", "export --format trajectory") }},
		{Label: kit.T("Reload"), Key: "r", Do: read.Reload},
	}},
		kit.Load(read, func(r *trajectoriesv1.FilesResponse) element.Node {
			saves := kit.Banner(style.Neutral, kit.T("Replies are not saved as trajectories. The folder for them is %s.", r.GetFolder()))
			if r.GetSaving() {
				saves = kit.Banner(style.Success, kit.T("Every reply is saved as a trajectory in %s.", r.GetFolder()))
			}
			return column(saves, focused(kit.Table(kit.TableProps[*trajectoriesv1.File]{
				Label: kit.T("Trajectory files"), Items: r.GetFiles(), Key: (*trajectoriesv1.File).GetPath, Selected: selected, Filter: len(r.GetFiles()) > 10,
				Empty: kit.T("There are no trajectory files. Save every reply, or export sessions in the Trajectory format."),
				Columns: []kit.Column[*trajectoriesv1.File]{
					{Title: kit.T("File"), Width: style.Fr(2), Text: func(f *trajectoriesv1.File) string { return kit.Or(f.GetTitle(), f.GetName(), f.GetPath()) }},
					{Title: kit.T("Kind"), Width: 12, Text: func(f *trajectoriesv1.File) string { return kindOf(f.GetKind()) }},
					{Title: kit.T("Trajectories"), Width: 15, Align: style.End, Text: func(f *trajectoriesv1.File) string { return count(f.GetLines()) }},
					{Title: kit.T("Size"), Width: 10, Align: style.End, Text: func(f *trajectoriesv1.File) string { return kit.Size(float64(f.GetSize())) }},
					{Title: kit.T("Changed"), Width: 18, Text: func(f *trajectoriesv1.File) string { return kit.Short(at(f.GetModified())) }},
				},
				OnOpen: func(f *trajectoriesv1.File) {
					env.Show(f.GetTitle(), kit.Facts(
						kit.Fact{Label: kit.T("Path"), Value: f.GetPath()},
						kit.Fact{Label: kit.T("Kind"), Value: kindOf(f.GetKind())},
						kit.Fact{Label: kit.T("Trajectories"), Value: kit.Number(f.GetLines())},
						kit.Fact{Label: kit.T("Size"), Value: kit.Size(float64(f.GetSize()))},
						kit.Fact{Label: kit.T("Changed"), Value: moment(f.GetModified())},
						kit.Fact{Label: kit.T("Upload name"), Value: f.GetName()},
					))
				},
				Actions: func(f *trajectoriesv1.File) []kit.Action {
					return []kit.Action{
						{Label: kit.T("Compress"), Key: "c", Hidden: f.GetKind() == "compressed", Do: func() {
							t.askCompress(env, &trajectoriesv1.CompressOptions{Input: f.GetPath()})
						}},
						{Label: kit.T("Upload"), Key: "u", Do: func() { t.askUpload(env, f.GetPath(), sending{}) }},
						{Label: kit.T("Copy the path"), Key: "y", Do: func() { env.Copy(f.GetPath()) }},
					}
				},
			})))
		}),
	)
})

// kindOf returns the label for a trajectory file's kind.
func kindOf(kind string) string {
	switch kind {
	case "turns":
		return kit.T("Completed")
	case "failed":
		return kit.T("Incomplete")
	case "batch":
		return kit.T("Batch")
	case "compressed":
		return kit.T("Compressed")
	}
	return kit.Humanize(kind)
}

// askSaving asks for confirmation, then turns saving every reply as a trajectory on or off.
func (t *training) askSaving(env *kit.Env, on bool, done func()) {
	title, body := kit.T("Stop saving"), kit.T("Stop saving replies as trajectories? Existing files are kept.")
	if on {
		title, body = kit.T("Save every reply"), kit.T("Save the session as a trajectory after every reply? Secrets in it are masked.")
	}
	env.Confirm(kit.Confirmation{Title: title, Body: body, Run: func(ctx context.Context) error {
		answer, err := trajectories(env).Save(ctx, &trajectoriesv1.SaveRequest{Profile: t.profile, On: on})
		if err != nil {
			return err
		}
		if done != nil {
			done()
		} else {
			// The current file list was fetched before the change.
			env.Refresh()
		}
		env.Notify(style.Success, title, answer.GetMessage())
		return nil
	}})
}

// askUpload asks for a file's destination and uploads it.
func (t *training) askUpload(env *kit.Env, path string, start sending) {
	askUpload(env, kit.T("Upload the trajectories"), uploadProps{profile: t.profile, format: "trajectory", start: start,
		send: func(to *sessionsv1.Destination, values map[string]string, keep bool) {
			env.Task(kit.Task{Title: kit.T("Upload to %s", to.GetTitle()), Run: func(ctx context.Context, log *kit.Log) error {
				log.Progress(kit.T("Uploading %s", path), 0, 0)
				answer, err := trajectories(env).Upload(ctx, &trajectoriesv1.UploadRequest{
					Profile: t.profile, Path: serverPath(env, path), Destination: to.GetName(), Values: values, Keep: keep, RequestId: uuid.NewString(),
				})
				if err != nil {
					return err
				}
				tone := style.Success
				if !answer.GetSent() {
					tone = style.Neutral
				}
				log.Say(tone, answer.GetMessage())
				return nil
			}})
		},
	})
}
