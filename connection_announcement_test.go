package stagelinq

import (
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

var errAnnouncementRejected = errors.New("announcement write not accepted")

// writeRejectingConn is a live loopback TCP connection whose writes fail, as
// they do on a connection the device already tore down.
type writeRejectingConn struct {
	net.Conn
}

func (c writeRejectingConn) Write(b []byte) (int, error) {
	return 0, errAnnouncementRejected
}

func newWriteRejectingConn(t *testing.T) writeRejectingConn {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })

	conn, err := net.Dial("tcp", listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	return writeRejectingConn{conn}
}

func Test_NewStateMapConnection_ReportsAnnouncementWriteFailure(t *testing.T) {
	stateMapConn, err := NewStateMapConnection(newWriteRejectingConn(t), Token{1})
	require.Nil(t, stateMapConn)
	require.ErrorIs(t, err, errAnnouncementRejected)
}

func Test_NewBeatInfoConnection_ReportsAnnouncementWriteFailure(t *testing.T) {
	beatInfoConn, err := NewBeatInfoConnection(newWriteRejectingConn(t), Token{1})
	require.Nil(t, beatInfoConn)
	require.ErrorIs(t, err, errAnnouncementRejected)
}
