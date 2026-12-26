package terminal

import (
	"context"
	"strings"
	"testing"
	"time"
)

// refusingRunner is a scriptedRunner whose computer has not allowed the command, and which counts the commands that started anyway.
type refusingRunner struct {
	scriptedRunner
	refusal *Result
	started int
}

func (r *refusingRunner) Admit(context.Context) *Result { return r.refusal }

func (r *refusingRunner) Run(ctx context.Context, script string, login bool, timeout time.Duration, stdin *string) (Proc, error) {
	r.started++
	return r.scriptedRunner.Run(ctx, script, login, timeout, stdin)
}

// askingEnv is a job environment on a computer that asks its owner: it records the commands that ran there, answers them with reply,
// and says whether a command would start without asking.
type askingEnv struct {
	Environment
	unasked bool
	reply   *Result
	ran     []string
}

func (e *askingEnv) Execute(_ context.Context, command string, _ Exec) (*Result, error) {
	e.ran = append(e.ran, command)
	return e.reply, nil
}

func (e *askingEnv) Backend() string { return "asking" }

func (e *askingEnv) Unasked(context.Context) bool { return e.unasked }

func (e *askingEnv) Unreached(result *Result) bool { return result.Code == 126 }

// A command its computer has not allowed never starts: the runner's own result stands for it.
func TestACommandItsComputerRefusedNeverStarts(t *testing.T) {
	refusal := &Result{Output: "[the computer did not run this]", Code: 126}
	runner := &refusingRunner{refusal: refusal}
	s := NewShell(&Spec{Terminal: heldHost(t)}, runner, ShellOptions{Backend: "scripted", Timeout: 30 * time.Second})
	result, err := s.Execute(context.Background(), "echo hello", Exec{Raw: true})
	if err != nil || result != refusal || runner.started != 0 {
		t.Fatalf("Execute = (%+v, %v) with %d command(s) started, want the refusal and none started", result, err, runner.started)
	}
	runner.refusal = nil
	runner.output = "hello" + closingLines(s, "/")
	result, err = s.Execute(context.Background(), "echo hello", Exec{Raw: true})
	if err != nil || runner.started != 1 || !strings.Contains(result.Output, "hello") {
		t.Fatalf("Execute once allowed = (%+v, %v) with %d command(s) started", result, err, runner.started)
	}
}

// A kill that never reached its process is no kill, and a sweep asks nobody for one.
func TestAKillThatNeverReachedItsProcessIsNoKill(t *testing.T) {
	profile := heldProfile(t, "unreached")
	tm := heldHost(t)
	held := func(id string, env *askingEnv) *Job {
		j := newJob(id, "sleep 30", profile)
		j.env, j.Pid, j.Session = env, 4242, "s1"
		tm.Jobs.mu.Lock()
		tm.Jobs.insertRunning(j)
		tm.Jobs.mu.Unlock()
		return j
	}

	// The far side refused the kill, so the job is reported as still running and stays among the running jobs.
	refused := &askingEnv{unasked: true, reply: &Result{Output: "[the computer did not run this: it has not allowed this action]", Code: 126}}
	j := held("proc_refused", refused)
	report := tm.Jobs.Kill(context.Background(), nil, "", j.ID, "", false)
	if report.Status != "error" || !report.ProcessRunning || !strings.Contains(report.Error, "never reached it") || j.Exited() {
		t.Fatalf("refused kill report = %+v, exited=%v", report, j.Exited())
	}
	if len(refused.ran) != 1 {
		t.Fatalf("refused kill ran %q, want one kill command", refused.ran)
	}

	// A sweep at a session's end leaves a computer alone that would have to ask its owner.
	asking := &askingEnv{reply: &Result{}}
	k := held("proc_asking", asking)
	if stopped := tm.Jobs.ReleaseOn(context.Background(), "s1", "asking"); stopped != 0 || len(asking.ran) != 0 || k.Exited() {
		t.Fatalf("sweep stopped %d job(s) and ran %q on a computer that asks, exited=%v", stopped, asking.ran, k.Exited())
	}
	// A kill somebody asked for may raise the question there, and one that ran ends the job.
	report = tm.Jobs.Kill(context.Background(), nil, "", k.ID, "", false)
	if report.Status != "killed" || len(asking.ran) != 1 || !k.Exited() {
		t.Fatalf("requested kill report = %+v after %q, exited=%v", report, asking.ran, k.Exited())
	}
}

// racingEnv is a job environment where the kill command ends the job the way a terminal reader does when it sees the process end before
// the kill returns: with the exit status the process ended with. It keeps what that end recorded.
type racingEnv struct {
	Environment
	jobs           *Jobs
	job            *Job
	code           *int
	reason, source string
}

func (e *racingEnv) Execute(context.Context, string, Exec) (*Result, error) {
	e.jobs.finish(e.job, ptr(1), "exited", "", true)
	e.job.mu.Lock()
	e.code, e.reason, e.source = e.job.code, e.job.reason, e.job.source
	e.job.mu.Unlock()
	return &Result{}, nil
}

func (e *racingEnv) Backend() string { return "racing" }

// An exit the reader sees while a kill runs is the kill's: the job ends killed whoever records the end first, and its exit status is
// the kill's, as for a process without a terminal.
func TestAnExitSeenDuringAKillEndsTheJobKilled(t *testing.T) {
	profile := heldProfile(t, "racing")
	tm := heldHost(t)
	j := newJob("proc_racing", "sleep 30", profile)
	env := &racingEnv{jobs: tm.Jobs, job: j}
	j.env, j.Pid, j.Session = env, 4243, "s1"
	tm.Jobs.mu.Lock()
	tm.Jobs.insertRunning(j)
	tm.Jobs.mu.Unlock()
	report := tm.Jobs.Kill(context.Background(), nil, "", j.ID, "process.kill", false)
	if report.Status != "killed" || report.CompletionReason != "killed" || report.TerminationSource != "process.kill" {
		t.Fatalf("kill report = %+v, want killed by process.kill", report)
	}
	if env.reason != "killed" || env.source != "process.kill" || env.code == nil || *env.code != -15 {
		t.Fatalf("the end seen during the kill recorded reason %q, source %q, code %v, want the kill's", env.reason, env.source, env.code)
	}
	j.mu.Lock()
	killing := j.killing
	j.mu.Unlock()
	if killing != "" {
		t.Fatalf("killing = %q after the kill returned, want none", killing)
	}
}
