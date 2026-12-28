package daemon

import (
	"testing"

	"kero/internal/proto"
)

// kerod keeping a forward open is not idle, so the forward outlives the
// app, as Settings › Port Forwarding says.
func TestIdleWithForwards(t *testing.T) {
	d := testDaemon(t)
	if !d.idleLocked() {
		t.Fatal("not idle with nothing")
	}
	d.forwards = []proto.ForwardState{{Line: "a=pi local 1 a:1", State: "failed"}}
	if d.idleLocked() {
		t.Error("idle with a forward")
	}
}
