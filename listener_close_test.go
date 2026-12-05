package stagelinq

import (
	"testing"
	"time"
)

// Close must return even when it races with the goroutines AnnounceEvery
// starts: those wait for the shutdown signal on a condition variable, and a
// Broadcast sent before one of them reaches Wait is lost.
func Test_Listener_CloseAfterAnnounceEvery(t *testing.T) {
	for i := range 200 {
		listener, err := Listen()
		if err != nil {
			t.Fatalf("iteration %d: failed to listen: %s", i, err.Error())
		}

		listener.AnnounceEvery(time.Millisecond)

		closed := make(chan struct{})
		go func() {
			listener.Close()
			close(closed)
		}()

		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatalf("iteration %d: Close did not return", i)
		}
	}
}
