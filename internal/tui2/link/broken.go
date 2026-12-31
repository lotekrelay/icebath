package link

import (
	"errors"
	"io"
	"net"
	"strings"
	"syscall"

	"connectrpc.com/connect/v2"
	"golang.org/x/net/http2"

	icebath "github.com/lotekrelay/icebath-server/v2"
)

// cutShort is what the person reads when the connection broke under a call, whose own words are about streams and sockets.
const cutShort = "The connection to the server broke before this finished. Part of it may be done, so check before you try again."

// cut reports whether err is the network's own: the connection broke, and neither the server nor the client library had anything to say
// about it. An error without a code of its own counts as well, since a connection that is reset has none.
func cut(err error) bool {
	failure, ok := errors.AsType[*connect.Error](err)
	if !ok || failure.IsRemote() {
		return false
	}
	switch failure.Code() {
	case connect.CodeInternal, connect.CodeUnavailable, connect.CodeUnknown:
	default:
		return false
	}
	// The client library explains these in sentences.
	if _, ok := errors.AsType[*icebath.UnreachedError](err); ok {
		return false
	}
	if _, ok := errors.AsType[*icebath.TimedOut](err); ok {
		return false
	}
	if _, ok := errors.AsType[*icebath.Silent](err); ok {
		return false
	}
	why := network(failure.Unwrap())
	return why != nil && strings.Contains(failure.Message(), why.Error())
}

// network returns the error of the network layer in err's chain, nil for none.
func network(err error) error {
	if stream, ok := errors.AsType[http2.StreamError](err); ok {
		return stream
	}
	if away, ok := errors.AsType[http2.GoAwayError](err); ok {
		return away
	}
	if broken, ok := errors.AsType[http2.ConnectionError](err); ok {
		return broken
	}
	if broken, ok := errors.AsType[*net.OpError](err); ok {
		return broken
	}
	for _, known := range []error{io.ErrUnexpectedEOF, net.ErrClosed, syscall.ECONNRESET, syscall.EPIPE} {
		if errors.Is(err, known) {
			return known
		}
	}
	// HTTP/2 has no type for a connection that is gone. Its errors all begin with its name.
	for ; err != nil; err = errors.Unwrap(err) {
		if strings.HasPrefix(err.Error(), "http2: ") {
			return err
		}
	}
	return nil
}
