package rt

import (
	"errors"
	"strings"

	icebath "github.com/lotekrelay/icebath-server/v2"
)

// ErrorInfo classifies a server or transport error via icebath.RefusalOf so views can
// trigger typed actions (consent confirmation, sign-in dialog, domain jump) cleanly.
type ErrorInfo struct {
	Message      string
	NeedsConsent bool
	NeedsSignIn  bool
	NeedsModel   bool
	CustomDomain bool
	Locked       bool
	Moved        bool
	Blocked      *icebath.SwitchBlock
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
		return ErrorInfo{
			Message:      msg,
			NeedsConsent: ref.Marked(icebath.DetailConfigConsent),
			NeedsSignIn:  ref.Marked(icebath.DetailAgentProviderSignIn),
			NeedsModel:   ref.Marked(icebath.DetailAgentNeedsModel) || ref.Marked(icebath.DetailAgentProviderNotConfigured),
			CustomDomain: ref.Marked(icebath.DetailConfigCustom),
			Locked:       ref.Marked(icebath.DetailConfigLocked) || ref.Marked(icebath.DetailConfigWide),
		}
	}
	return ErrorInfo{Message: strings.TrimSpace(err.Error())}
}
