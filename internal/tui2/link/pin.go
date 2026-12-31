package link

import (
	"context"
	"errors"

	"connectrpc.com/connect/v2"

	icebath "github.com/lotekrelay/icebath-server/v2"
)

// The SDK names the profile of a request as it sends it. A person who presses a button while the window moves to another profile means the
// one on screen, so what a drawing starts is pinned to the profile of that drawing.

var (
	errServer  = errors.New("This window moved to another server before this ran, so nothing was sent. Do it again if you still want it here.")
	errProfile = errors.New("This window moved to another profile before this ran, so nothing was sent. Do it again if you still want it here.")
)

// pin is a connection that works in the profile of at. It sends nothing once the window reaches another server.
type pin struct {
	to *icebath.Client
	at Server
}

func (l *Link) pin(at Server) Conn { return connect.NewClient(pin{l.client, at}) }

func (p pin) moved() bool { return p.to.Reach().Server != p.at.Reach.Server }

// NewClientStream implements [connect.Transport]. The headers leave with the first message, so the profile is put right before anything is
// sent.
func (p pin) NewClientStream(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
	if p.moved() {
		return nil, errServer
	}
	stream, err := p.to.Conn().CallClientStream(ctx, spec)
	if err != nil {
		return nil, err
	}
	if p.moved() {
		return nil, errors.Join(errServer, stream.Close())
	}
	if info, ok := connect.CallInfoForClientContext(ctx); ok && p.at.Profile != "" {
		info.RequestHeader().Set(icebath.HeaderProfile, p.at.Profile)
	}
	return stream, nil
}

type atKey struct{}

// At returns where the action that runs with ctx was started: the server and the profile the person saw. Outside an action it is where the
// window works now.
func (l *Link) At(ctx context.Context) Server {
	if at, ok := ctx.Value(atKey{}).(Server); ok {
		return at
	}
	return l.Here()
}

// ConnOf returns the connection of a [Job], which works in the profile the person saw as they started it. The client's own Conn follows the
// window to the next one.
func ConnOf(ctx context.Context, w *icebath.Client) Conn {
	if at, ok := ctx.Value(atKey{}).(Server); ok {
		return watched(ctx, connect.NewClient(pin{w, at}))
	}
	return w.Conn()
}

// In returns the profile a [Job] names in what it asks of the client: profile itself, and in place of an empty one the profile the person saw as
// they started the job. An empty profile would be the window's at the moment of each request.
func In(ctx context.Context, profile string) string {
	if at, ok := ctx.Value(atKey{}).(Server); ok && profile == "" {
		return at.Profile
	}
	return profile
}

// onScreen returns where the drawing the person looks at works.
func (l *Link) onScreen() Server {
	if s := l.shown.Load(); s != nil {
		return *s
	}
	return l.Here()
}
