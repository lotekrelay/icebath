package programs

import (
	"strings"

	"github.com/lotekrelay/icebath/v3/internal/tui/kit"
)

// lineWriter writes a program's output to a log line by line, even when the output arrives in arbitrary pieces.
type lineWriter struct {
	log  *kit.Log
	open string // The current unfinished line
}

// write adds a piece of output. An unfinished line, such as a question or a progress bar, shows below the log.
func (w *lineWriter) write(piece string) {
	w.open += piece
	if at := strings.LastIndexByte(w.open, '\n'); at >= 0 {
		for _, line := range strings.Split(w.open[:at], "\n") {
			w.log.Line(clean(line))
		}
		w.open = w.open[at+1:]
	}
	w.log.Progress(clean(w.open), 0, 0)
}

// close writes any remaining output as a separate line.
func (w *lineWriter) close() {
	w.log.Progress("", 0, 0)
	if strings.TrimSpace(clean(w.open)) != "" {
		w.log.Line(clean(w.open))
	}
	w.open = ""
}
