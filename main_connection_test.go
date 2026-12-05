package stagelinq

import (
	"errors"
	"net"
	"testing"
	"time"

	"github.com/icedream/go-stagelinq/internal/messages"
	"github.com/stretchr/testify/require"
)

// fakeDevice is one end of a loopback TCP pair. Its msgConn speaks to a
// MainConnection built on clientConn.
type fakeDevice struct {
	clientConn net.Conn
	conn       net.Conn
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
		conn:       deviceConn,
		msgConn: newMessageConnection(deviceConn, newDeviceConnMessageSet([]messages.Message{
			&serviceAnnouncementMessage{},
			&referenceMessage{},
			&servicesRequestMessage{},
		})),
	}
}

func (d *fakeDevice) deviceRead(buf []byte) (int, error) {
	return d.conn.Read(buf)
}

func (d *fakeDevice) close() {
	d.clientConn.Close()
	d.conn.Close()
}

// writeBlockingConn hands writes through and then runs afterWrite, which is
// where a test can hold the client while the device answer is already on its
// way back.
type writeBlockingConn struct {
	net.Conn
	afterWrite func()
}

func (c *writeBlockingConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	if err == nil && c.afterWrite != nil {
		c.afterWrite()
	}
	return n, err
}

// writeFailingConn is a live connection whose writes are refused, as they are
// once the device tore the connection down.
type writeFailingConn struct {
	net.Conn
}

var errWriteRefused = errors.New("write refused")

func (c writeFailingConn) Write(b []byte) (int, error) {
	return 0, errWriteRefused
}

func announcementFor(token Token) *serviceAnnouncementMessage {
	return &serviceAnnouncementMessage{
		TokenPrefixedMessage: messages.TokenPrefixedMessage{Token: messages.Token(token)},
		Service:              "StateMap",
		Port:                 50000,
	}
}

// A device can answer a services request before the client registered the
// channel the answer is delivered on, because the request was sent first. The
// answer then has nowhere to go and the request waits for a message that
// already came and went.
func Test_MainConnection_RequestServicesRegistersChannelBeforeRequest(t *testing.T) {
	token := Token{1}
	device := newFakeDevice(t)
	defer device.close()

	answered := make(chan struct{})
	go func() {
		// Answer the first thing the client sends, and nothing after that.
		buf := make([]byte, 4096)
		if _, err := device.deviceRead(buf); err != nil {
			return
		}
		if err := device.msgConn.WriteMessage(announcementFor(token)); err != nil {
			return
		}
		if err := device.msgConn.WriteMessage(&referenceMessage{
			TokenPrefixedMessage: messages.TokenPrefixedMessage{Token: messages.Token(token)},
			Reference:            1,
		}); err != nil {
			return
		}
		close(answered)
	}()

	clientConn := &writeBlockingConn{
		Conn: device.clientConn,
		afterWrite: func() {
			<-answered
			// let the reading loop take the answer before the client continues
			time.Sleep(50 * time.Millisecond)
		},
	}

	conn, err := newMainConnection(clientConn, token, token, nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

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
		require.Len(t, got.services, 1)
		require.Equal(t, "StateMap", got.services[0].Name)
	case <-time.After(2 * time.Second):
		t.Fatal("RequestServices did not return: the device answer arrived before the receiving channel was registered")
	}
}

// Once the reading loop gave up on a device which sent garbage, a services
// request must report that instead of waiting for answers that can never come.
func Test_MainConnection_RequestServicesAfterReadLoopGaveUp(t *testing.T) {
	token := Token{1}
	device := newFakeDevice(t)
	defer device.close()

	// Not a StagelinQ message: the reading loop stops on this.
	_, err := device.conn.Write([]byte{0xde, 0xad, 0xbe, 0xef, 0x00, 0x01, 0x02, 0x03})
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
		require.ErrorIs(t, got, ErrInvalidMessageReceived)
	case <-time.After(2 * time.Second):
		t.Fatal("RequestServices waits for services that can never arrive")
	}
}

// A services request which could not be written must not leave its receiving
// channel registered: the reading loop would block on the next announcement
// while holding the connection lock.
func Test_MainConnection_RequestServicesFailedWriteClearsChannel(t *testing.T) {
	token := Token{1}
	device := newFakeDevice(t)
	defer device.close()

	conn, err := newMainConnection(writeFailingConn{device.clientConn}, token, token, nil)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	_, err = conn.RequestServices()
	require.ErrorIs(t, err, errWriteRefused)

	// The device announces a service on its own. With a stale receiving channel
	// this send blocks the reading loop, holding the lock.
	require.NoError(t, device.msgConn.WriteMessage(announcementFor(token)))
	time.Sleep(100 * time.Millisecond)

	resultC := make(chan error, 1)
	go func() {
		_, err := conn.RequestServices()
		resultC <- err
	}()

	select {
	case got := <-resultC:
		require.ErrorIs(t, got, errWriteRefused)
	case <-time.After(2 * time.Second):
		t.Fatal("the reading loop is blocked delivering an announcement to a channel nobody reads")
	}
}
