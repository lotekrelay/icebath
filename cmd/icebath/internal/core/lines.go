package core

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	linesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/lines/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/lines/v1/linesv1connect"
)

// Line is one shell command the user ran beside the conversation with "!", out of the model's sight.
type Line struct {
	// ID tells one line from another
	ID string
	// Command is the command line
	Command string
	// Output is what the command wrote so far, both streams together
	Output string
	// Cut says Output is only the end of what the command wrote
	Cut bool
	// Running says the command still runs
	Running bool
	// Code is the command's exit status once it ended
	Code int32
	// Stopped says the user stopped the command
	Stopped bool
	// Problem says why the command could not run, empty when it ran
	Problem string
	// Folder is the folder the command ran in
	Folder string
	// At is when the command started
	At time.Time
}

// lineKept is how much of a running command's output the window keeps: the end of it.
const lineKept = 256 << 10

// Shelling reports whether a shell command the user ran still runs.
func (s Shown) Shelling() bool {
	for _, line := range s.Lines {
		if line.Running {
			return true
		}
	}
	return false
}

// readLines reads the shell commands the user ran in the session id before the window showed it.
func (a *App) readLines(id string) {
	if id == "" {
		return
	}
	listed, err := Call(a, func(ctx context.Context, conn Conn) (*linesv1.ListResponse, error) {
		return linesv1connect.NewLineServiceClient(conn).List(ctx, &linesv1.ListRequest{SessionId: id})
	})
	if err != nil {
		return
	}
	a.Shown.Update(func(s Shown) Shown {
		if s.ID != id {
			return s
		}
		held := map[string]bool{}
		for _, line := range s.Lines {
			held[line.Command+line.At.UTC().Format(time.RFC3339)] = true
		}
		var read []Line
		for n, line := range listed.GetLines() {
			at := line.GetTime().AsTime()
			if held[line.GetCommand()+at.UTC().Format(time.RFC3339)] {
				continue
			}
			read = append(read, recorded(id+":"+at.UTC().Format(time.RFC3339Nano)+":"+strconv.Itoa(n), line))
		}
		s.Lines = append(read, s.Lines...)
		s.Seq++
		return s
	})
}

// recorded returns a Line from a line the server recorded.
func recorded(id string, line *linesv1.Line) Line {
	return Line{ID: id, Command: line.GetCommand(), Output: line.GetOutput(), Cut: line.GetCut(), Code: line.GetCode(),
		Stopped: line.GetStopped(), Problem: line.GetError(), Folder: line.GetFolder(), At: line.GetTime().AsTime()}
}

// lineBuf keeps a bounded UTF-8 tail of streaming shell output up to lineKept bytes.
type lineBuf struct {
	mu   sync.Mutex
	data []byte
	cut  bool
}

func (b *lineBuf) write(chunk string) {
	if chunk == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, chunk...)
	if len(b.data) > 2*lineKept {
		start := len(b.data) - lineKept
		for start < len(b.data) && !utf8.RuneStart(b.data[start]) {
			start++
		}
		n := copy(b.data, b.data[start:])
		b.data = b.data[:n]
		b.cut = true
	}
}

func (b *lineBuf) snapshot() (string, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.data) <= lineKept {
		return string(b.data), b.cut
	}
	start := len(b.data) - lineKept
	for start < len(b.data) && !utf8.RuneStart(b.data[start]) {
		start++
	}
	return string(b.data[start:]), true
}

// Shell runs a shell command beside the conversation in the shown session's working folder and streams its output.
func (a *App) Shell(command string) {
	command = strings.TrimSpace(command)
	if command == "" {
		return
	}
	shown := a.Shown.Get()
	folder := a.Folder
	if shown.T != nil {
		if dir := shown.T.State().GetDirectory(); dir != "" {
			folder = dir
		}
	}
	line := Line{ID: uuid.NewString(), Command: command, Running: true, At: time.Now(), Folder: folder}
	ctx, cancel := context.WithCancel(a.ctx)
	a.mu.Lock()
	if a.shells == nil {
		a.shells = map[string]context.CancelFunc{}
	}
	a.shells[line.ID] = cancel
	a.mu.Unlock()
	a.Shown.Update(func(s Shown) Shown {
		s.Lines = append(append([]Line(nil), s.Lines...), line)
		s.Seq++
		return s
	})
	change := func(fn func(*Line)) {
		a.Shown.Update(func(s Shown) Shown {
			for n := range s.Lines {
				if s.Lines[n].ID == line.ID {
					lines := append([]Line(nil), s.Lines...)
					fn(&lines[n])
					s.Lines = lines
					s.Seq++
					break
				}
			}
			return s
		})
	}
	go func() {
		defer func() {
			cancel()
			a.mu.Lock()
			delete(a.shells, line.ID)
			a.mu.Unlock()
		}()
		conn, err := a.Conn()
		if err != nil {
			change(func(l *Line) { l.Running, l.Problem = false, Said(err) })
			return
		}
		stream, err := linesv1connect.NewLineServiceClient(conn).Run(ctx, &linesv1.RunRequest{SessionId: shown.ID, Line: command,
			Folder: folder})
		if err != nil {
			change(func(l *Line) { l.Running, l.Problem = false, Said(err) })
			return
		}
		defer stream.Close()
		var buf lineBuf
		var pubMu sync.Mutex
		var told time.Time
		var timer *time.Timer
		var finished bool
		flush := func() {
			pubMu.Lock()
			if finished {
				pubMu.Unlock()
				return
			}
			told = time.Now()
			pubMu.Unlock()
			text, cut := buf.snapshot()
			change(func(l *Line) {
				if l.Running {
					l.Output, l.Cut = text, cut
				}
			})
		}
		stopTimer := func() {
			pubMu.Lock()
			finished = true
			if timer != nil {
				timer.Stop()
				timer = nil
			}
			pubMu.Unlock()
		}
		defer stopTimer()
		for {
			event, err := stream.Receive()
			if err != nil {
				stopTimer()
				text, cut := buf.snapshot()
				switch {
				case ctx.Err() != nil && a.ctx.Err() == nil:
					change(func(l *Line) { l.Running, l.Stopped, l.Output, l.Cut, l.Code = false, true, text, cut, 130 })
				case !errors.Is(err, io.EOF):
					change(func(l *Line) { l.Running, l.Output, l.Cut, l.Problem = false, text, cut, Said(err) })
				default:
					change(func(l *Line) { l.Running, l.Output, l.Cut = false, text, cut })
				}
				return
			}
			if done := event.GetDone(); done != nil {
				stopTimer()
				change(func(l *Line) {
					id, at := l.ID, l.At
					*l = recorded(id, done)
					if l.At.Unix() <= 0 {
						l.At = at
					}
				})
				return
			}
			buf.write(event.GetOutput())
			pubMu.Lock()
			wait := frame - time.Since(told)
			switch {
			case wait <= 0:
				if timer != nil {
					timer.Stop()
					timer = nil
				}
				pubMu.Unlock()
				flush()
			case timer == nil:
				timer = time.AfterFunc(wait, func() {
					pubMu.Lock()
					timer = nil
					pubMu.Unlock()
					flush()
				})
				pubMu.Unlock()
			default:
				pubMu.Unlock()
			}
		}
	}()
}

// StopShell stops every shell command the user ran that still runs.
func (a *App) StopShell() {
	a.mu.Lock()
	stops := make([]context.CancelFunc, 0, len(a.shells))
	for _, stop := range a.shells {
		stops = append(stops, stop)
	}
	a.mu.Unlock()
	for _, stop := range stops {
		stop()
	}
}
