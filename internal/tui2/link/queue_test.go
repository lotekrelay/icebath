package link

import (
	"context"
	"testing"
	"time"

	icebath "github.com/lotekrelay/icebath-server/v2"
)

// TestDeviceConsentWaitsForThePerson asks for an action on this computer, which only a server on another computer does for real.
func TestDeviceConsentWaitsForThePerson(t *testing.T) {
	q := newQueue()
	waits := func(n int) []Request {
		for range 200 {
			if all := q.all.Get(); len(all) == n {
				return all
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("%d requests wait, not %d.", len(q.all.Get()), n)
		return nil
	}
	decided := make(chan icebath.DeviceDecision)
	go func() {
		decided <- q.consent(context.Background(), icebath.DeviceConsent{Session: "one", Summary: "List files"})
	}()
	waits(1)[0].Device.Answer(icebath.DeviceAllowOnce)
	if got := <-decided; got != icebath.DeviceAllowOnce {
		t.Fatalf("The answer was %v.", got)
	}
	waits(0)

	// A server that stops waiting takes the request along, and nothing is allowed.
	ctx, cancel := context.WithCancel(context.Background())
	go func() { decided <- q.consent(ctx, icebath.DeviceConsent{Session: "two"}) }()
	waits(1)
	cancel()
	if got := <-decided; got != icebath.DeviceDeny {
		t.Fatalf("The answer was %v.", got)
	}
	waits(0)
}
