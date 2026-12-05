package stagelinq

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/icedream/go-stagelinq/internal/messages"
	"github.com/stretchr/testify/require"
)

// fakeDevice is one end of a loopback TCP pair. The end named "device" answers
// like a StagelinQ device would, the end named "client" is handed to a
// MainConnection.
type fakeDevice struct {
	clientConn net.Conn
	msgConn    *messageConnection
}

func newFakeDevice(t *testing.T) *fakeDevice {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		accepted <- conn
	}()

	clientConn, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)

	deviceConn := <-accepted

	t.Cleanup(func() {
		clientConn.Close()
		deviceConn.Close()
		listener.Close()
	})

	return &fakeDevice{
		clientConn: clientConn,
		msgConn: newMessageConnection(deviceConn, newDeviceConnMessageSet([]messages.Message{
			&serviceAnnouncementMessage{},
			&referenceMessage{},
			&servicesRequestMessage{},
		})),
	}
}

// answerFast writes back to the client as soon as any byte arrives, without
// waiting to parse what was sent.
func (d *fakeDevice) answerFast(t *testing.T, token Token) {
	t.Helper()

	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := d.clientPeerRead(buf); err != nil {
				return
			}
			if err := d.msgConn.WriteMessage(&serviceAnnouncementMessage{
				TokenPrefixedMessage: messages.TokenPrefixedMessage{Token: messages.Token(token)},
				Service:              "StateMap",
				Port:                 50000,
			}); err != nil {
				return
			}
			if err := d.msgConn.WriteMessage(&referenceMessage{
				TokenPrefixedMessage: messages.TokenPrefixedMessage{Token: messages.Token(token)},
				Reference:            1,
			}); err != nil {
				return
			}
		}
	}()
}

func (d *fakeDevice) clientPeerRead(buf []byte) (int, error) {
	return d.msgConn.conn.Read(buf)
}

// A device which answers a services request faster than the client registers
// its receiving channel after sending the request has its answer dropped, and
// the request then never returns.
func Test_MainConnection_RequestServicesAnsweredByFastDevice(t *testing.T) {
	token := Token{1}

	for range 500 {
		device := newFakeDevice(t)
		device.answerFast(t, token)

		conn, err := newMainConnection(device.clientConn, token, token, nil)
		require.NoError(t, err)

		type result struct {
			services []*Service
			err      error
		}
		resultC := make(chan result, 1)
		go func() {
			services, err := conn.RequestServices()
			resultC <- result{services, err}
		}()

		select {
		case got := <-resultC:
			require.NoError(t, got.err)
			if len(got.services) == 0 {
				conn.Close()
				t.Fatalf("RequestServices returned no services: the device answer was dropped")
			}
		case <-time.After(2 * time.Second):
			conn.Close()
			t.Fatalf("RequestServices did not return: the device answer arrived before the receiving channel was registered")
		}

		conn.Close()
	}
}

// Once the reading loop gave up on a device which sent garbage, a services
// request must report that instead of waiting for answers that can never come.
func Test_MainConnection_RequestServicesAfterReadLoopGaveUp(t *testing.T) {
	token := Token{1}
	device := newFakeDevice(t)

	// Not a StagelinQ message: the reading loop stops on this.
	_, err := device.msgConn.conn.Write([]byte{0xde, 0xad, 0xbe, 0xef, 0x00, 0x01, 0x02, 0x03})
	require.NoError(t, err)

	conn, err := newMainConnection(device.clientConn, token, token, nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	// Give the reading loop a moment to run into the garbage.
	time.Sleep(100 * time.Millisecond)

	resultC := make(chan error, 1)
	go func() {
		_, err := conn.RequestServices()
		resultC <- err
	}()

	select {
	case got := <-resultC:
		if got == nil {
			t.Fatalf("RequestServices returned no error although the reading loop had given up")
		}
		if !errors.Is(got, ErrInvalidMessageReceived) {
			t.Logf("RequestServices returned %v, wanted it to report the reading loop failure", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("RequestServices waits for services that can never arrive")
	}
}
