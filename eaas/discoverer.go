package eaas

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net"
	"sync"
	"time"

	"github.com/icedream/go-stagelinq/internal/messages"
	"github.com/icedream/go-stagelinq/internal/socket"
)

type Token messages.Token

// ErrTooShortDiscoveryMessageReceived is returned by Listener.Discover if a
// too short message has been received on the EAAS discovery port.
// This would indicate another application using UDP port 11224 on the network
// for broadcasts.
var ErrTooShortDiscoveryMessageReceived = errors.New("too short discovery message received")

// ErrInvalidMessageReceived is returned by Listener.Discover if a message has
// been received but it is not a EAAS message.
// This would indicate another application using UDP port 11224 on the network
// for broadcasts.
var ErrInvalidMessageReceived = errors.New("invalid message received")

const (
	eaasDiscoveryNetwork       = "udp"
	eaasDiscoveryAddressString = ":11224"
)

func makeEAASDiscoveryAddress(ip net.IP) *net.UDPAddr {
	return &net.UDPAddr{
		IP:   ip,
		Port: 11224,
	}
}

// Discoverer regularly broadcasts on UDP port 11224 to scan for EAAS devices.
type Discoverer struct {
	packetConn        net.PacketConn
	token             Token
	shutdownC         chan struct{}
	shutdownLock      sync.Mutex
	shutdownWaitGroup sync.WaitGroup
}

// Shutdown shuts down the listener.
//
// Call this after you're done using [Discoverer] to free up its resources.
func (l *Discoverer) Shutdown() error {
	// notify goroutines we are going to shut down and wait for them to finish.
	// The lock keeps ScanEvery from joining the wait group while we are already
	// waiting for it.
	l.shutdownLock.Lock()
	select {
	case <-l.shutdownC:
	default:
		close(l.shutdownC)
	}
	l.shutdownLock.Unlock()

	l.shutdownWaitGroup.Wait()

	return l.packetConn.Close()
}

// Scan requests EAAS devices to send a response back on the network.
func (l *Discoverer) Scan() error {
	return l.sendBroadcast()
}

// ScanEvery will start a goroutine which calls the [Discoverer.Scan] function
// at given interval. It will automatically terminate once this listener is shut
// down. A recommended value for the interval is 5 seconds.
func (l *Discoverer) ScanEvery(interval time.Duration) {
	// make Shutdown() wait for us, unless it already happened
	l.shutdownLock.Lock()
	select {
	case <-l.shutdownC:
		l.shutdownLock.Unlock()
		return
	default:
	}
	l.shutdownWaitGroup.Add(1)
	l.shutdownLock.Unlock()

	go func() {
		defer l.shutdownWaitGroup.Done()

		// timestamp for when to send next broadcast
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		// do first broadcast immediately to save time
		l.Scan()

		for {
			select {
			case <-ticker.C: // next interval - broadcast
				if err := l.Scan(); errors.Is(err, net.ErrClosed) {
					return
				}
				// NOTE - Handle errors here better.
				//
				// Considering BeaconEvery is a fire-and-forget command we're
				// ignoring other errors here for now. Not sure how to properly
				// handle them otherwise atm.
			case <-l.shutdownC:
				return
			}
		}
	}()
}

func (l *Discoverer) sendBroadcast() (err error) {
	// TODO - optimization: cache the built message because it will be sent repeatedly?
	m := &eaasDiscoveryRequestMessage{}
	b := new(bytes.Buffer)
	err = m.WriteMessageTo(b)
	if err != nil {
		log.Println(err)
		return
	}
	finalBytes := b.Bytes()
	ips, err := socket.GetAllBroadcastIPs()
	packetConn := l.packetConn
	for _, bcastIP := range ips {
		bcastAddr := &net.UDPAddr{
			IP:   bcastIP,
			Port: 11224,
		}
		_, err = packetConn.WriteTo(finalBytes, bcastAddr)
		if err != nil {
			log.Println(err)
		}
	}

	return
}

// Discover listens for any EAAS devices announcing to the network.
// If no device is found within the given timeout or any non-EAAS message has been received, nil is returned for the device.
// If a device has been discovered before, the returned device object is not going to be the same as when the device was previously discovered.
// Use device.IsEqual for such comparison.
func (l *Discoverer) Discover(timeout time.Duration) (device *Device, err error) {
	b := make([]byte, 8*1024)

	// A zero timeout means no deadline, which has to be set explicitly: a
	// previous call leaves its deadline on this socket.
	deadline := time.Time{}
	if timeout != 0 {
		deadline = time.Now().Add(timeout)
	}
	l.packetConn.SetReadDeadline(deadline)

	var n int
	n, _, err = l.packetConn.ReadFrom(b)
	if err != nil {
		if nerr, ok := err.(net.Error); ok && nerr.Timeout() {
			// ignore i/o timeout since we set the timeout ourself
			err = nil
		}
		return
	}

	// message smaller than expected magic bytes?
	if n < 4 {
		err = ErrTooShortDiscoveryMessageReceived
		return
	}

	// decode message
	r := bytes.NewReader(b)
	m := new(eaasDiscoveryResponseMessage)
	if err = m.ReadMessageFrom(r); err != nil {
		return
	}

	device = newDeviceFromDiscovery(m)
	return device, nil
}

// NewDiscoverer sets up an EAAS discoverer.
func NewDiscoverer() (*Discoverer, error) {
	return NewDiscovererWithConfiguration(nil)
}

// NewDiscovererWithConfiguration sets up an EAAS discoverer with the given
// configuration.
func NewDiscovererWithConfiguration(
	discovererConfig *DiscovererConfiguration,
) (discoverer *Discoverer, err error) {
	// Use empty configuration if no configuration object was passed
	if discovererConfig == nil {
		discovererConfig = new(DiscovererConfiguration)
	}

	// Use background context if none was configured
	ctx := discovererConfig.Context
	if ctx == nil {
		ctx = context.Background()
	}

	// select random source port
	config := &net.ListenConfig{
		Control: socket.SetSocketControlForReusePort,
	}
	packetConn, err := config.ListenPacket(ctx, eaasDiscoveryNetwork, ":0")
	if err != nil {
		return
	}

	discoverer = &Discoverer{
		packetConn: packetConn,
		shutdownC:  make(chan struct{}),
	}

	return
}
