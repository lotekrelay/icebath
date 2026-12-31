package harness

import (
	"context"
	"sync"
	"time"

	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
)

// Silence is a microphone that hears nothing and a speaker that plays nothing. A test that starts anything with sound hands it over in
// place of the devices of this computer, which no test may open.
type Silence struct {
	mu    sync.Mutex
	heard chan []int16
}

// Start opens the microphone.
func (s *Silence) Start(context.Context) (<-chan []int16, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heard = make(chan []int16)
	return s.heard, nil
}

// Stop closes the microphone.
func (s *Silence) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.heard != nil {
		close(s.heard)
		s.heard = nil
	}
	return nil
}

// Live says that a microphone hears while the person speaks.
func (*Silence) Live() bool { return true }

// Err returns nil, since silence never fails.
func (*Silence) Err() error { return nil }

// Tells says that the speaker does not know what sounded.
func (*Silence) Tells() bool { return false }

// Clip takes a clip.
func (*Silence) Clip(*speechv1.AudioFormat, func(time.Duration, bool, bool)) error { return nil }

// Write takes the bytes of a clip.
func (*Silence) Write([]byte) error { return nil }

// End ends a clip.
func (*Silence) End() {}

// Cut drops what plays.
func (*Silence) Cut() {}
