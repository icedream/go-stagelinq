package stagelinq

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Discover without a timeout is documented to wait forever. A previous call
// with a timeout leaves its read deadline on the shared socket, which makes the
// next call give up immediately instead.
func Test_Listener_DiscoverWithoutTimeoutWaits(t *testing.T) {
	listener, err := Listen()
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })

	device, _, err := listener.Discover(10 * time.Millisecond)
	require.NoError(t, err)
	require.Nil(t, device)

	returned := make(chan struct{})
	go func() {
		listener.Discover(0)
		close(returned)
	}()

	select {
	case <-returned:
		t.Fatal("Discover without a timeout returned at once: the deadline of the previous call is still set")
	case <-time.After(200 * time.Millisecond):
	}
}
