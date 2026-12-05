package stagelinq

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Close must return even when it races with the goroutines AnnounceEvery
// starts: those wait for the shutdown signal, and a signal sent before one of
// them reached its wait used to be lost. The announcements here are real
// broadcast packets on every interface of the machine running the test.
func Test_Listener_CloseAfterAnnounceEvery(t *testing.T) {
	for range 50 {
		listener, err := Listen()
		require.NoError(t, err)

		listener.AnnounceEvery(10 * time.Millisecond)

		closed := make(chan struct{})
		go func() {
			listener.Close()
			close(closed)
		}()

		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			t.Fatal("Close did not return")
		}
	}
}

// AnnounceEvery started at the same moment as Close must not join the shutdown
// wait after Close stopped waiting for anybody.
func Test_Listener_AnnounceEveryRacingClose(t *testing.T) {
	for range 50 {
		listener, err := Listen()
		require.NoError(t, err)

		var group sync.WaitGroup
		group.Add(2)
		go func() {
			defer group.Done()
			listener.AnnounceEvery(10 * time.Millisecond)
		}()
		go func() {
			defer group.Done()
			listener.Close()
		}()

		finished := make(chan struct{})
		go func() {
			group.Wait()
			close(finished)
		}()

		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatal("Close and AnnounceEvery deadlocked")
		}
	}
}

// A listener which is already closed does not announce again.
func Test_Listener_AnnounceEveryAfterClose(t *testing.T) {
	listener, err := Listen()
	require.NoError(t, err)
	require.NoError(t, listener.Close())

	returned := make(chan struct{})
	go func() {
		listener.AnnounceEvery(time.Second)
		close(returned)
	}()

	select {
	case <-returned:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("AnnounceEvery on a closed listener did not return")
	}
}
