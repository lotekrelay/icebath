package speak

import (
	icebath "github.com/lotekrelay/icebath-server/v2"
	speechv1 "github.com/lotekrelay/icebath-server/v2/pkg/gen/icebath/speech/v1"
	"github.com/lotekrelay/matrix/element"
)

// Controlled is what the panel shows of the conversation on the server's own computer, with its controls.
func Controlled(id string, trigger speechv1.Trigger) element.Node {
	return watched(watch{id: id, here: true, trigger: trigger, moved: func() {}})
}

// Picking returns sound with devices to pick from, as this computer's own sound has.
func Picking(sound Sound, microphones, speakers []icebath.AudioDevice, err error) Sound {
	sound.devices = func() (devices, error) { return devices{microphones, speakers}, err }
	return sound
}
