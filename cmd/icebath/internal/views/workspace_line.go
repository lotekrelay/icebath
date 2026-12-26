package views

import (
	"cmp"
	"context"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	linesv1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/lines/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/lines/v1/linesv1connect"
	"github.com/lotekrelay/icebath/v2/pkg/lang"
)

// workspaceWindows reports whether path is a Windows path: one that starts with a drive letter, or a network share.
func workspaceWindows(path string) bool {
	if strings.HasPrefix(path, `\\`) {
		return true
	}
	if len(path) < 2 || path[1] != ':' {
		return false
	}
	letter := path[0] | 0x20
	return letter >= 'a' && letter <= 'z'
}

// workspaceSeparator returns the separator that a folder's paths use.
func workspaceSeparator(dir string) string {
	if workspaceWindows(dir) && !strings.Contains(dir, "/") {
		return `\`
	}
	return "/"
}

// workspaceJoin returns the path of name inside the folder dir, written with dir's separator.
func workspaceJoin(dir, name string) string {
	sep := workspaceSeparator(dir)
	if sep == `\` {
		name = strings.ReplaceAll(name, "/", `\`)
	}
	if strings.HasSuffix(dir, sep) {
		return dir + name
	}
	return dir + sep + name
}

// workspaceParent returns the folder above path, and nothing when path is the root of a file system.
func workspaceParent(p string) string {
	if !workspaceWindows(p) {
		clean := strings.TrimRight(p, "/")
		if clean == "" {
			return ""
		}
		return path.Dir(clean)
	}
	clean := strings.TrimRight(p, `\/`)
	if strings.HasPrefix(clean, `\\`) {
		if strings.Count(strings.Trim(clean, `\`), `\`) < 2 {
			return ""
		}
	} else if len(clean) <= 2 {
		return ""
	}
	at := strings.LastIndexAny(clean, `\/`)
	switch {
	case at < 0:
		return ""
	case at == 2 && clean[1] == ':':
		return clean[:3]
	}
	return clean[:at]
}

// workspaceBase returns the last name of path.
func workspaceBase(p string) string {
	clean := strings.TrimRight(p, `\/`)
	if at := strings.LastIndexAny(clean, `\/`); at >= 0 {
		return clean[at+1:]
	}
	return cmp.Or(clean, p)
}

// workspaceTilde returns p with the workspace user's home folder written as "~".
func workspaceTilde(p, home string) string {
	if home == "" || p == "" {
		return p
	}
	home = strings.TrimRight(home, `\/`)
	if p == home {
		return "~"
	}
	for _, sep := range []string{"/", `\`} {
		if rest, ok := strings.CutPrefix(p, home+sep); ok {
			return "~" + sep + rest
		}
	}
	return p
}

// workspaceQuote returns text quoted for the shell a line runs in: PowerShell on Windows, a POSIX shell anywhere else. Both take a
// single-quoted word literally, and PowerShell takes a doubled quote mark inside such a word for one quote mark.
func workspaceQuote(text string, windows bool) string {
	if !windows {
		return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
	}
	var quoted strings.Builder
	quoted.WriteByte('\'')
	for _, r := range text {
		switch r {
		case '\'', '‘', '’', '‚', '‛':
			quoted.WriteRune(r)
		}
		quoted.WriteRune(r)
	}
	quoted.WriteByte('\'')
	return quoted.String()
}

// workspaceRemove returns the shell line that deletes path, a folder with everything in it when folder is set, and the shell it runs in.
func workspaceRemove(path string, folder bool) (line, shell string) {
	if workspaceWindows(path) {
		line = "Remove-Item -LiteralPath " + workspaceQuote(path, true) + " -Force"
		if folder {
			line += " -Recurse"
		}
		return line, "powershell"
	}
	if folder {
		return "rm -rf -- " + workspaceQuote(path, false), "sh"
	}
	return "rm -f -- " + workspaceQuote(path, false), "sh"
}

// workspaceMake returns the shell line that makes the folder path with every missing folder above it, and the shell it runs in.
func workspaceMake(path string) (line, shell string) {
	if workspaceWindows(path) {
		return "[System.IO.Directory]::CreateDirectory(" + workspaceQuote(path, true) + ") | Out-Null", "powershell"
	}
	return "mkdir -p -- " + workspaceQuote(path, false), "sh"
}

// workspaceGrep returns the shell line that finds text in every file below the folder dir, line by line, and the shell it runs in.
// It looks for the text exactly as typed, skips binary files and git's own folder, and writes each match with its file and line number.
func workspaceGrep(dir, text string) (line, shell string) {
	if workspaceWindows(dir) {
		return "Get-ChildItem -LiteralPath " + workspaceQuote(dir, true) + " -Recurse -File | Where-Object { $_.FullName -notmatch '[\\\\/]\\.git[\\\\/]' } | " +
			"Select-String -SimpleMatch -Pattern " + workspaceQuote(text, true) + " | ForEach-Object { $_.Path + ':' + $_.LineNumber + ':' + $_.Line }", "powershell"
	}
	return "grep -rInF --exclude-dir=.git -e " + workspaceQuote(text, false) + " -- " + workspaceQuote(dir, false), "sh"
}

// workspaceLine runs one shell line in the shown session's terminal, or in the window's folder when no session is shown, through the
// session's approvals, tells each piece of its output, and returns its exit code. It fails with the line's own error when the line did
// not run to its end. The session records the line beside its transcript, like a line the user types after "!".
func workspaceLine(ctx context.Context, conn core.Conn, w *lang.Language, request *linesv1.RunRequest, tell func(string)) (int32, error) {
	stream, err := linesv1connect.NewLineServiceClient(conn).Run(ctx, request)
	if err != nil {
		return 0, err
	}
	defer stream.Close()
	told := false
	var done *linesv1.Line
	for {
		event, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
		if output := event.GetOutput(); output != "" {
			tell(output)
			told = true
		}
		if line := event.GetDone(); line != nil {
			done = line
		}
	}
	if done == nil {
		return 0, errors.New(w.T("The server stopped before the command finished."))
	}
	if !told && strings.TrimSpace(done.GetOutput()) != "" {
		tell(done.GetOutput())
	}
	switch {
	case done.GetError() != "":
		return done.GetCode(), errors.New(done.GetError())
	case done.GetStopped():
		return done.GetCode(), errors.New(w.T("The command was stopped."))
	}
	return done.GetCode(), nil
}
