package rt

import (
	"errors"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
)

// ErrorInfo classifies a server or transport error via icebath.RefusalOf so views can
// trigger typed actions (consent confirmation, sign-in dialog, domain jump) cleanly.
type ErrorInfo struct {
	Message       string
	NeedsConsent  bool
	NeedsSignIn   bool
	NeedsModel    bool
	CustomDomain  bool
	Locked        bool
	Moved         bool
	SessionReason string
	SessionID     string
	Blocked       *icebath.SwitchBlock
}

// DescribeError translates any error returned by icebath-server into a clean human sentence and typed flags.
func DescribeError(err error) ErrorInfo {
	if err == nil {
		return ErrorInfo{}
	}
	if errors.Is(err, icebath.ErrMoved) {
		return ErrorInfo{Message: "Connection moved to another server.", Moved: true}
	}
	if errors.Is(err, icebath.ErrClosed) {
		return ErrorInfo{Message: "Connection closed."}
	}
	var blocked *icebath.BlockedError
	if errors.As(err, &blocked) {
		return ErrorInfo{
			Message: blocked.Error(),
			Blocked: blocked.Block,
		}
	}
	if ref, ok := icebath.RefusalOf(err); ok {
		msg := strings.TrimSpace(ref.Message)
		if msg == "" {
			msg = err.Error()
		}
		needsConsent := ref.Marked(icebath.DetailConfigConsent)
		if needsConsent {
			msg = cleanConsentMessage(msg)
		}
		return ErrorInfo{
			Message:       msg,
			NeedsConsent:  needsConsent,
			NeedsSignIn:   ref.Marked(icebath.DetailAgentProviderSignIn),
			NeedsModel:    ref.Marked(icebath.DetailAgentNeedsModel) || ref.Marked(icebath.DetailAgentProviderNotConfigured),
			CustomDomain:  ref.Marked(icebath.DetailConfigCustom),
			Locked:        ref.Marked(icebath.DetailConfigLocked) || ref.Marked(icebath.DetailConfigWide),
			SessionReason: ref.Session.GetReason(),
			SessionID:     ref.Session.GetSessionId(),
		}
	}
	return ErrorInfo{Message: strings.TrimSpace(err.Error())}
}

var consentReplacer = strings.NewReplacer(
	"Fewer risky commands are put to you. With Smart a helper model approves some of them, and with Never the agent runs them without asking.",
	"Lowers command approval checks. Smart auto-approves safe commands; Never runs commands without prompting.",
	"Commands that destroy something then run at once, without a last question to you.",
	"Destructive commands run immediately without asking.",
	"without you having looked at them", "without review",
	"without you looking at them", "without review",
	"without you having approved them", "without approval",
	"runs this command by itself", "runs this command automatically",
	"run by themselves", "run automatically",
	"starts by itself", "runs automatically",
	" can then ", " can ",
	" is then ", " is ",
	" are then ", " are ",
)

var keepThenBefore = map[string]bool{
	"and":    true,
	"or":     true,
	"but":    true,
	"until":  true,
	"since":  true,
	"before": true,
	"by":     true,
	"from":   true,
	"only":   true,
	"back":   true,
	"now":    true,
	"even":   true,
	"as":     true,
	"than":   true,
}

// cleanConsentMessage strips redundant trailing confirmation sentences (already shown by the modal
// title and Confirm/Cancel buttons) and smooths awkward server consent prose into plain English.
func cleanConsentMessage(msg string) string {
	orig := strings.TrimSpace(msg)
	if orig == "" {
		return ""
	}
	s := orig
	for _, suffix := range []string{"Confirm to save it.", "Confirm to enable it."} {
		if strings.HasSuffix(s, suffix) {
			s = strings.TrimSpace(strings.TrimSuffix(s, suffix))
		}
	}
	s = consentReplacer.Replace(s)
	s = stripFillerThen(s)
	s = strings.TrimSpace(s)
	if s == "" {
		return orig
	}
	return s
}

// stripFillerThen removes awkward mid-sentence filler " then " inserted between a subject and verb
// while preserving conditionals ("If ... then ...") and normal temporal phrases ("and then", "until then", ", then").
func stripFillerThen(s string) string {
	const needle = " then "
	var b strings.Builder
	b.Grow(len(s))
	rest := s
	for {
		idx := strings.Index(rest, needle)
		if idx < 0 {
			b.WriteString(rest)
			return b.String()
		}
		prefix := rest[:idx]
		b.WriteString(prefix)
		if keepFillerThen(b.String()) {
			b.WriteString(needle)
		} else {
			b.WriteByte(' ')
		}
		rest = rest[idx+len(needle):]
	}
}

func keepFillerThen(before string) bool {
	trimmed := strings.TrimRight(before, " \t")
	if trimmed == "" {
		return true
	}
	switch trimmed[len(trimmed)-1] {
	case ',', ';', ':', '.', '!', '?', '\n':
		return true
	}
	// Find the start of the current sentence so earlier sentences don't affect conditional detection.
	sentStart := 0
	for i := len(trimmed) - 1; i >= 0; i-- {
		switch trimmed[i] {
		case '.', '!', '?', '\n':
			sentStart = i + 1
			goto foundSent
		}
	}
foundSent:
	sent := strings.ToLower(strings.TrimSpace(trimmed[sentStart:]))
	if strings.HasPrefix(sent, "if ") || strings.Contains(sent, " if ") || strings.HasPrefix(sent, "when ") {
		return true
	}
	lastSpace := strings.LastIndexAny(sent, " \t")
	prevWord := sent
	if lastSpace >= 0 {
		prevWord = sent[lastSpace+1:]
	}
	return keepThenBefore[prevWord]
}
