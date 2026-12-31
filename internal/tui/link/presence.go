package link

import (
	"context"
	"slices"
	"sync"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
	agentv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1"
	"github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/plugins/agent/v1/agentv1connect"
)

// reportEvery is how often input alone reports that the person is still here. The server counts the idle time on from each report.
const reportEvery = 15 * time.Second

// presence tells the server which sessions the window shows and when the person last gave input.
type presence struct {
	to *icebath.Presence

	mu       sync.Mutex
	shows    []string // The sessions on screen, the newest first. A session appears once for each component that shows it.
	input    time.Time
	reported time.Time
}

func newPresence(l *Link) *presence {
	p := &presence{to: l.client.Presence(l.life, nil), input: time.Now()}
	p.report()
	return p
}

// Touch records input of the person. The root window calls it for every key and every mouse event.
func (l *Link) Touch() {
	p := l.presence
	p.mu.Lock()
	p.input = time.Now()
	due := p.input.Sub(p.reported) >= reportEvery
	p.mu.Unlock()
	if due {
		p.report()
	}
}

// Touched reports whether the person gave input after at. What was asked for at that moment then no longer takes the focus from them.
func (l *Link) Touched(at time.Time) bool { return l.presence.since(at) }

// since reports whether the person gave input after at.
func (p *presence) since(at time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.input.After(at)
}

// show records that a component shows a session, or no longer does.
func (p *presence) show(id string, on bool) {
	p.mu.Lock()
	if on {
		p.shows = slices.Insert(p.shows, 0, id)
	} else if i := slices.Index(p.shows, id); i >= 0 {
		p.shows = slices.Delete(p.shows, i, i+1)
	}
	p.mu.Unlock()
	p.report()
}

// report hands the newest state to the SDK, which sends reports in order and again on the next server.
func (p *presence) report() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reported = time.Now()
	var shows []string
	for _, id := range p.shows {
		if !slices.Contains(shows, id) {
			shows = append(shows, id)
		}
	}
	p.to.Report(icebath.Activity{Sessions: shows, Idle: p.reported.Sub(p.input), Basis: icebath.BasisWindow})
}

// Parting returns a sentence for each session of the window in which work goes on once the window is gone.
func (l *Link) Parting(ctx context.Context) ([]string, error) {
	parting, err := agentv1connect.NewAgentServiceClient(l.client.Conn()).Parting(ctx, &agentv1.PartingRequest{})
	if err != nil {
		return nil, err
	}
	var words []string
	for _, session := range parting.GetSessions() {
		if session.GetWords() != "" {
			words = append(words, session.GetWords())
		}
	}
	return words, nil
}

// leave tells the server that the person is gone and leaves the window's sessions. A server that does not answer is left as it is.
func (l *Link) leave() {
	ctx, cancel := context.WithTimeout(l.life, leaveWait)
	defer cancel()
	_ = l.client.Report(ctx, icebath.Activity{Away: true})
	_, _ = agentv1connect.NewAgentServiceClient(l.client.Conn()).Depart(ctx, &agentv1.DepartRequest{})
}
