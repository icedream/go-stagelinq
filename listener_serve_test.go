package stagelinq

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/icedream/go-stagelinq/internal/messages"
	"github.com/stretchr/testify/require"
)

var testDeviceToken = Token{
	0xaa, 0xbb, 0xcc, 0xdd, 0xee, 0xff, 0x01, 0x02,
	0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a,
}

// A device which dials the port we announce has to be told which services we
// have, the same way we are told which services a device has.
func Test_Listener_ServeServicesAnswersServicesRequest(t *testing.T) {
	listener, err := Listen()
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })

	port, err := listener.ServeServices("127.0.0.1:0", []*Service{
		{Name: "DirectoryService", Port: 51999},
	})
	require.NoError(t, err)
	require.NotZero(t, port)

	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	require.NoError(t, err)
	defer conn.Close()

	deviceConn := newMessageConnection(conn, newDeviceConnMessageSet([]messages.Message{
		&serviceAnnouncementMessage{},
		&referenceMessage{},
	}))
	require.NoError(t, deviceConn.WriteMessage(&servicesRequestMessage{
		TokenPrefixedMessage: messages.TokenPrefixedMessage{Token: messages.Token(testDeviceToken)},
	}))

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	for {
		msg, err := deviceConn.ReadMessage()
		if err != nil {
			t.Fatalf("no services announcement arrived: %s", err.Error())
		}

		announcement, ok := msg.(*serviceAnnouncementMessage)
		if !ok {
			continue
		}
		require.Equal(t, "DirectoryService", announcement.Service)
		require.Equal(t, uint16(51999), announcement.Port)
		break
	}
}

// The port we listen on is the port we announce, and Close gives it back.
func Test_Listener_ServeServicesAnnouncesItsPort(t *testing.T) {
	listener, err := Listen()
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })

	port, err := listener.ServeServices("127.0.0.1:0", []*Service{})
	require.NoError(t, err)
	require.Equal(t, port, listener.announcedPort())

	_, err = listener.ServeServices("127.0.0.1:0", nil)
	require.ErrorIs(t, err, ErrAlreadyServing)

	require.NoError(t, listener.Close())

	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err == nil {
		conn.Close()
		t.Fatal("the main connection port still accepts after Close")
	}
}

// A configured port is announced without serving anything.
func Test_Listener_MainTCPPortConfiguration(t *testing.T) {
	listener, err := ListenWithConfiguration(&ListenerConfiguration{
		Name:        "test",
		MainTCPPort: 51234,
	})
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })

	require.Equal(t, uint16(51234), listener.announcedPort())
}

// A device which dials us announces its own token in its messages, and our
// reference messages have to carry it once we know it.
func Test_Listener_ServeServicesReferencesThePeerToken(t *testing.T) {
	listener, err := Listen()
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })

	port, err := listener.ServeServices("127.0.0.1:0", []*Service{})
	require.NoError(t, err)

	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	require.NoError(t, err)
	defer conn.Close()

	deviceConn := newMessageConnection(conn, newDeviceConnMessageSet([]messages.Message{
		&referenceMessage{},
	}))
	require.NoError(t, deviceConn.WriteMessage(&servicesRequestMessage{
		TokenPrefixedMessage: messages.TokenPrefixedMessage{Token: messages.Token(testDeviceToken)},
	}))

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(2*time.Second)))
	msg, err := deviceConn.ReadMessage()
	require.NoError(t, err)

	reference, ok := msg.(*referenceMessage)
	require.Truef(t, ok, "expected a reference message, got %T", msg)
	require.Equal(t, messages.Token(listener.Token()), reference.Token)
	require.Equal(t, messages.Token(testDeviceToken), reference.Token2)
}
