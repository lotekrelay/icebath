package views

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	m "github.com/lotekrelay/matrix"

	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/core"
	"github.com/lotekrelay/icebath/v2/cmd/icebath/internal/kit"
	workspacev1 "github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/workspace/v1"
	"github.com/lotekrelay/icebath/v2/pkg/gen/icebath/plugins/workspace/v1/workspacev1connect"
)

// The sizes a file is read in: the detail pane's preview, and the reader's part.
const (
	workspacePreviewSize = 32 << 10
	workspacePartSize    = 256 << 10
)

// workspacePiece is one part of a file as read.
type workspacePiece struct {
	// path is the file with its links resolved
	path string
	// text is the part's text
	text string
	// start and end are where the part starts and ends in the file, in bytes, and size is the file's size
	start, end, size int64
	// binary says the part is not text
	binary bool
}

// workspaceRead reads the part of path that starts at offset, at most length bytes, cut after the part's last line so a part never
// splits a line. A part that is one line longer than length is cut between two characters.
func workspaceRead(ctx context.Context, conn core.Conn, scope *workspacev1.Scope, path string, offset, length int64) (workspacePiece, error) {
	stream, err := workspacev1connect.NewWorkspaceServiceClient(conn).Stream(ctx, &workspacev1.StreamRequest{Scope: scope, Path: path,
		Offset: offset, Length: &length})
	if err != nil {
		return workspacePiece{}, err
	}
	defer stream.Close()
	piece := workspacePiece{path: path, start: offset, size: -1}
	var data []byte
	for {
		message, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return workspacePiece{}, err
		}
		if piece.size < 0 {
			piece.size = message.GetSize()
			piece.path = cmp.Or(message.GetPath(), path)
		}
		data = append(data, message.GetChunk()...)
	}
	piece.size = max(piece.size, offset+int64(len(data)))
	if offset+int64(len(data)) < piece.size {
		if cut := bytes.LastIndexByte(data, '\n'); cut >= 0 {
			data = data[:cut+1]
		} else {
			for trim := 0; trim < utf8.UTFMax-1 && len(data) > 1 && !utf8.Valid(data); trim++ {
				data = data[:len(data)-1]
			}
		}
	}
	piece.end = offset + int64(len(data))
	piece.binary = bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
	if !piece.binary {
		piece.text = string(data)
	}
	return piece, nil
}

// workspaceLines counts the lines a piece of text shows.
func workspaceLines(text string) int {
	lines := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		lines++
	}
	return lines
}

// workspaceReaderProps configure a file's reader.
type workspaceReaderProps struct {
	// scope is the workspace the file is in
	scope *workspacev1.Scope
	// path is the file, and home is the workspace user's home folder
	path, home string
	// close closes the reader
	close func()
}

// workspaceReader shows a file with syntax colors in a dialog that scrolls. It reads a part at a time, so even a huge file opens, and
// the user moves to the next or the previous part.
var workspaceReader = m.Component(func(c *m.Ctx, p workspaceReaderProps) m.Node {
	th := m.UseTheme(c)
	w := kit.UseWords(c)
	win := m.UseWindowSize(c)
	starts, setStarts := m.UseState(c, []int64{0})
	firsts, setFirsts := m.UseState(c, []int{1})
	at, first := starts[len(starts)-1], firsts[len(firsts)-1]
	part := kit.UseLoad(c, func(ctx context.Context, conn core.Conn) (workspacePiece, error) {
		return workspaceRead(ctx, conn, p.scope, p.path, at, workspacePartSize)
	}, nil, at)
	ready := part.Ready && part.Value.start == at
	piece := part.Value
	name := workspaceBase(p.path)

	var body m.Node
	switch {
	case part.Problem != "":
		body = m.Text(part.Problem, m.NewStyle().FGColor(th.Error).WrapMode(m.WrapWord))
	case !ready:
		body = m.Spinner(m.SpinnerProps{Kind: m.SpinnerMiniDot, Role: m.RolePrimary})
	case piece.binary:
		body = kit.Quiet(th, w.T("This file is not text, so it cannot be shown here."))
	case piece.text == "":
		body = kit.Quiet(th, w.T("This file has no text."))
	default:
		count := workspaceLines(piece.text)
		header := w.T("Lines %d to %d", first, first+max(0, count-1)) + "  " +
			w.T("%s of %s", w.Size(float64(piece.end)), w.Size(float64(piece.size)))
		body = m.CodeBlock(m.CodeBlockProps{Code: kit.Clean(piece.text), Lang: name, ShowLineNumbers: first == 1, SoftWrap: true,
			Header: m.Text(header, kit.Line().FGColor(th.FGSecondary)), Style: m.NewStyle().WPct(100)})
	}
	earlier := func() {
		if len(starts) > 1 {
			setStarts(starts[:len(starts)-1])
			setFirsts(firsts[:len(firsts)-1])
		}
	}
	later := func() {
		if ready && piece.end < piece.size && piece.end > at {
			setStarts(append(append([]int64(nil), starts...), piece.end))
			setFirsts(append(append([]int(nil), firsts...), first+strings.Count(piece.text, "\n")))
		}
	}
	foot := m.Row(m.Props{Style: m.NewStyle().WPct(100).GapAll(1).Justify(m.JustifyEnd)},
		m.Button(m.ButtonProps{ID: "workspace-reader-earlier", Label: w.T("Previous part"), Variant: m.ButtonFlat, Compact: true,
			Disabled: len(starts) < 2, OnClick: earlier}),
		m.Button(m.ButtonProps{ID: "workspace-reader-later", Label: w.T("Next part"), Variant: m.ButtonFlat, Compact: true,
			Disabled: !ready || piece.end >= piece.size, OnClick: later}),
		m.Button(m.ButtonProps{ID: "workspace-reader-close", Label: w.T("Close"), Variant: m.ButtonSolid, Compact: true, OnClick: p.close}),
	)
	return m.Dialog(m.DialogProps{Open: true, Title: name, Subtitle: workspaceTilde(p.path, p.home), Width: kit.DialogWidth(win.W, 140),
		OnClose: p.close, Footer: foot},
		m.ScrollView(m.ScrollViewProps{ID: "workspace-reader", Focusable: true, AutoFocus: true,
			Style: m.NewStyle().WPct(100).MaxH(max(6, win.H-10))},
			m.Box(m.Props{Key: "part:" + strconv.FormatInt(at, 10), Style: m.NewStyle().WPct(100)}, body)))
})
