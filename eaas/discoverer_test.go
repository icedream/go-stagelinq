package eaas

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Shutdown must return even when it races with the goroutines ScanEvery
// starts: those wait for the shutdown signal, and a signal sent before one of
// them reached its wait used to be lost. The scans here are real broadcasts on
// every interface of the machine running the test.
func Test_Discoverer_ShutdownAfterScanEvery(t *testing.T) {
	for range 20 {
		discoverer, err := NewDiscoverer()
		require.NoError(t, err)

		discoverer.ScanEvery(10 * time.Millisecond)

		shutdown := make(chan struct{})
		go func() {
			discoverer.Shutdown()
			close(shutdown)
		}()

		select {
		case <-shutdown:
		case <-time.After(5 * time.Second):
			t.Fatal("Shutdown did not return")
		}
	}
}

// A discoverer which is already shut down does not scan again.
func Test_Discoverer_ScanEveryAfterShutdown(t *testing.T) {
	discoverer, err := NewDiscoverer()
	require.NoError(t, err)
	require.NoError(t, discoverer.Shutdown())

	returned := make(chan struct{})
	go func() {
		discoverer.ScanEvery(time.Second)
		close(returned)
	}()

	select {
	case <-returned:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("ScanEvery on a shut down discoverer did not return")
	}
}

// Discover without a timeout waits for the next device announcement. A previous
// call with a timeout left its read deadline on the shared socket and gave up
// at once instead.
func Test_Discoverer_DiscoverWithoutTimeoutWaits(t *testing.T) {
	discoverer, err := NewDiscoverer()
	require.NoError(t, err)
	t.Cleanup(func() { discoverer.Shutdown() })

	device, err := discoverer.Discover(10 * time.Millisecond)
	require.NoError(t, err)
	require.Nil(t, device)

	returned := make(chan struct{})
	go func() {
		discoverer.Discover(0)
		close(returned)
	}()

	select {
	case <-returned:
		t.Fatal("Discover without a timeout returned at once: the deadline of the previous call is still set")
	case <-time.After(200 * time.Millisecond):
	}
}
