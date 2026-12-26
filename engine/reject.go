package engine

import "encoding/binary"

// noRoute6 answers an IPv6 packet with "no route to destination", so that
// programs try IPv4 at once instead of waiting. It returns nil when no answer is
// allowed.
func noRoute6(p []byte) []byte {
	if len(p) < 40 || p[24] == 0xff || p[6] == 58 && (len(p) < 41 || p[40] < 128) { // multicast, or itself a message about a fault
		return nil
	}
	body := p[:min(len(p), 1232)]
	o := make([]byte, 48+len(body))
	o[0], o[6], o[7] = 0x60, 58, 64
	binary.BigEndian.PutUint16(o[4:], uint16(8+len(body)))
	copy(o[8:24], p[24:40])
	copy(o[24:40], p[8:24])
	o[40] = 1
	copy(o[48:], body)
	var pseudo [40]byte
	copy(pseudo[:32], o[8:40])
	binary.BigEndian.PutUint32(pseudo[32:], uint32(8+len(body)))
	pseudo[39] = 58
	binary.BigEndian.PutUint16(o[42:], ^sum16(o[40:], uint32(sum16(pseudo[:], 0))))
	return o
}
