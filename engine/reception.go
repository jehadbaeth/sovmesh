package engine

import (
	"context"
	"crypto/ecdh"
	"crypto/hpke"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jehadbaeth/sovmesh/udp"
)

// A television has no camera, and nobody wants to type a code of 100 letters
// with a remote control. So it is the other way round: the television shows a
// code of its own, the phone scans it and passes the invitation on through the
// home network.
//
// The shown code holds a fresh public key and the television's addresses. The
// invitation is encrypted for that key, so neither somebody who listens in the
// Wi-Fi nor somebody who has photographed the screen can read it. The phone
// knows from the answer that it was the television that got it.
//
// Whoever sees the screen could send an invitation to another mesh. The
// television tells its person which device it has found, and it can leave again.

const (
	receptionPrefix = "meshtv1-"
	receptionInfo   = "sovmesh invitation for a television, version 1"
	receptionMax    = 2048 // an invitation has about 150 letters
	receptionTime   = 5 * time.Second
	receptionAtOnce = 8
	receiptLen      = 16
)

// Reception waits for one invitation.
type Reception struct {
	l    net.Listener
	key  hpke.PrivateKey
	text string
	got  chan string
	once sync.Once
	stop chan struct{}
}

// NewReception listens on all addresses. own are the addresses to show, of
// which only those of a home network are used.
func NewReception(own []netip.Addr) (*Reception, error) {
	own = slices.DeleteFunc(slices.Clone(own), func(a netip.Addr) bool { return !homeAddr(a) })
	if len(own) == 0 {
		return nil, errors.New("this device is in no home network")
	}
	raw, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	key, err := hpke.NewDHKEMPrivateKey(raw)
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp4", ":0")
	if err != nil {
		return nil, err
	}
	b := binary.BigEndian.AppendUint16(raw.PublicKey().Bytes(), uint16(l.Addr().(*net.TCPAddr).Port))
	for _, a := range own[:min(len(own), 4)] {
		b = append(b, a.AsSlice()...)
	}
	r := &Reception{l: l, key: key, text: receptionPrefix + base64.RawURLEncoding.EncodeToString(b), got: make(chan string, 1), stop: make(chan struct{})}
	go r.serve()
	return r, nil
}

// homeAddr tells whether an address belongs to a network at home. A code with
// another one could lead an invitation out of the house.
func homeAddr(a netip.Addr) bool { return a.Is4() && a.IsPrivate() }

// Text is what the screen shows.
func (r *Reception) Text() string { return r.text }

func (r *Reception) Close() { r.once.Do(func() { close(r.stop); r.l.Close() }) }

// Wait returns the invitation. It is over after the first one, or with Close.
func (r *Reception) Wait() (string, error) {
	defer r.Close()
	select {
	case c := <-r.got:
		return c, nil
	case <-r.stop:
		select {
		case c := <-r.got: // both at once
			return c, nil
		default:
		}
		return "", errors.New("stopped")
	}
}

func (r *Reception) serve() {
	free := make(chan struct{}, receptionAtOnce)
	for {
		c, err := r.l.Accept()
		if err != nil {
			select {
			case <-r.stop:
				return
			case <-time.After(100 * time.Millisecond): // such as too many open files
				continue
			}
		}
		select {
		case free <- struct{}{}:
			go func() { defer func() { c.Close(); <-free }(); r.take(c) }()
		default:
			c.Close()
		}
	}
}

func (r *Reception) take(c net.Conn) {
	_ = c.SetDeadline(time.Now().Add(receptionTime))
	var n [2]byte
	if _, err := io.ReadFull(c, n[:]); err != nil {
		return
	}
	size := int(binary.BigEndian.Uint16(n[:]))
	if size > receptionMax {
		return
	}
	sealed := make([]byte, size)
	if _, err := io.ReadFull(c, sealed); err != nil {
		return
	}
	b, err := hpke.Open(r.key, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), []byte(receptionInfo), sealed)
	if err != nil || len(b) < receiptLen || !LooksLikeCode(string(b[receiptLen:])) {
		detail("tv", "something that is no invitation came from %v", c.RemoteAddr())
		return
	}
	select {
	case r.got <- string(b[receiptLen:]):
		_, _ = c.Write(b[:receiptLen])
	default: // there was one already
	}
}

// LooksLikeReception tells whether a text is the code of a television.
func LooksLikeReception(s string) bool {
	_, _, err := parseReception(s)
	return err == nil
}

func parseReception(s string) (key hpke.PublicKey, to []netip.AddrPort, err error) {
	bad := errors.New("this is not the code that a television shows")
	rest, ok := strings.CutPrefix(strings.TrimSpace(s), receptionPrefix)
	if !ok || len(rest) > 100 {
		return nil, nil, bad
	}
	b, err := base64.RawURLEncoding.DecodeString(rest)
	if err != nil || len(b) < 38 || (len(b)-34)%4 != 0 {
		return nil, nil, bad
	}
	raw, err := ecdh.X25519().NewPublicKey(b[:32])
	if err != nil {
		return nil, nil, bad
	}
	if key, err = hpke.NewDHKEMPublicKey(raw); err != nil {
		return nil, nil, bad
	}
	port := binary.BigEndian.Uint16(b[32:])
	for b = b[34:]; len(b) > 0; b = b[4:] {
		a := netip.AddrFrom4([4]byte(b))
		if !homeAddr(a) || port == 0 {
			return nil, nil, bad
		}
		to = append(to, netip.AddrPortFrom(a, port))
	}
	return key, to, nil
}

// HandOver gives an invitation to the television that shows the text tv.
// prepare may be nil, see System.Prepare.
func HandOver(tv, invitation string, prepare udp.Prepare) error {
	if !LooksLikeCode(invitation) {
		return errors.New("this is not a complete code, please copy it again")
	}
	key, to, err := parseReception(tv)
	if err != nil {
		return err
	}
	receipt := make([]byte, receiptLen)
	_, _ = rand.Read(receipt)
	sealed, err := hpke.Seal(key, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), []byte(receptionInfo), append(slices.Clone(receipt), invitation...))
	if err != nil {
		return err
	}
	msg := append(binary.BigEndian.AppendUint16(nil, uint16(len(sealed))), sealed...)
	ctx, cancel := context.WithTimeout(context.Background(), receptionTime)
	defer cancel()
	done := make(chan error, len(to))
	for _, a := range to {
		go func() {
			d := net.Dialer{Control: func(_, _ string, raw syscall.RawConn) (err error) {
				if prepare != nil {
					_ = raw.Control(func(fd uintptr) { err = prepare(fd) })
				}
				return err
			}}
			c, err := d.DialContext(ctx, "tcp4", a.String())
			if err != nil {
				done <- err
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(receptionTime))
			back := make([]byte, receiptLen)
			if _, err = c.Write(msg); err == nil {
				_, err = io.ReadFull(c, back)
			}
			if err == nil && subtle.ConstantTimeCompare(back, receipt) != 1 {
				err = errors.New("a wrong answer")
			}
			done <- err
		}()
	}
	for range to {
		if err = <-done; err == nil {
			return nil
		}
		detail("tv", "handing over has failed: %v", err)
	}
	return errors.New("the television did not answer. Both have to be in the same network, and the television has to show the code")
}
