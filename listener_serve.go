package stagelinq

import (
	"errors"
	"net"

	"github.com/icedream/go-stagelinq/internal/socket"
)

// ErrAlreadyServing is returned by [Listener.ServeServices] when this listener
// already accepts main connections.
var ErrAlreadyServing = errors.New("services are already being served on this listener")

// ServeServices accepts main connections from devices on the given address and
// answers their services requests with the given services. The port it binds
// becomes the main TCP port announced in our discovery packets, so a device
// which sees our announcement can dial us back. Pass ":0" to have the
// operating system pick a port, and the chosen port is returned.
//
// [Listener.Close] stops accepting and closes the connections devices opened to
// us.
func (l *Listener) ServeServices(address string, services []*Service) (port uint16, err error) {
	l.serveLock.Lock()
	if l.tcpListener != nil {
		l.serveLock.Unlock()
		return 0, ErrAlreadyServing
	}
	l.serveLock.Unlock()

	tcpListener, err := net.Listen("tcp", address)
	if err != nil {
		return 0, err
	}

	// make Close() wait for us, unless it already happened
	l.shutdownLock.Lock()
	select {
	case <-l.shutdownC:
		l.shutdownLock.Unlock()
		tcpListener.Close()
		return 0, net.ErrClosed
	default:
	}
	l.shutdownWaitGroup.Add(1)
	l.shutdownLock.Unlock()

	port = socket.GetPort(tcpListener.Addr())

	l.serveLock.Lock()
	l.tcpListener = tcpListener
	l.port = port
	l.serveLock.Unlock()

	go func() {
		defer l.shutdownWaitGroup.Done()

		for {
			conn, err := tcpListener.Accept()
			if err != nil {
				return
			}

			// The peer's token is unknown until its first message: the reading
			// loop of the main connection learns it from there.
			mainConn, err := newMainConnection(conn, l.token, zeroToken, services)
			if err != nil {
				conn.Close()
				continue
			}

			l.serveLock.Lock()
			l.mainConnections = append(l.mainConnections, mainConn)
			l.serveLock.Unlock()
		}
	}()

	return port, nil
}

// announcedPort returns the main TCP port to put in discovery packets.
func (l *Listener) announcedPort() uint16 {
	l.serveLock.Lock()
	defer l.serveLock.Unlock()

	return l.port
}
