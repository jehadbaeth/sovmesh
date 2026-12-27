package engine

import (
	"context"
	"net"
	"net/netip"
)

// localNames answers the questions that the block takes from the programs of
// this computer, see block_linux.go. It asks at home, never the network here.
// All questions of one connection go the same way as on a phone.
func localNames(names func() map[string]byte, dial func(ctx context.Context, network, addr string) (net.Conn, error)) (port uint16, stop func(), err error) {
	s := &nameServer{names: names, servers: func() []netip.AddrPort { return nil }, free: make(chan struct{}, 200),
		home: func() func(context.Context, string, string) (net.Conn, error) { return dial }}
	var open []interface{ Close() error }
	stop = func() {
		for _, c := range open {
			c.Close()
		}
	}
	// One port for both kinds and both families, as a redirect can name only one.
	for range 20 {
		var u net.PacketConn
		if u, err = net.ListenPacket("udp4", "127.0.0.1:0"); err != nil {
			return 0, nil, err
		}
		open = append(open, u)
		port = uint16(u.LocalAddr().(*net.UDPAddr).Port)
		var l net.Listener
		if l, err = net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)}); err != nil {
			stop()
			open = nil
			continue
		}
		open = append(open, l)
		go s.serveUDP(u)
		go s.serveTCP(l)
		// Without IPv6 nobody asks there either.
		if u6, err := net.ListenUDP("udp6", &net.UDPAddr{IP: net.IPv6loopback, Port: int(port)}); err == nil {
			open = append(open, u6)
			go s.serveUDP(u6)
		}
		if l6, err := net.ListenTCP("tcp6", &net.TCPAddr{IP: net.IPv6loopback, Port: int(port)}); err == nil {
			open = append(open, l6)
			go s.serveTCP(l6)
		}
		return port, stop, nil
	}
	return 0, nil, err
}
