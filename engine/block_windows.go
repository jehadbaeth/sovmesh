package engine

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"unsafe"

	"github.com/tailscale/wf"
	"golang.org/x/sys/windows"
)

// The routes alone do not hold programs that insist on a network card, IPv6, and
// the name service of Windows, which asks the servers of all cards at once. These
// filters do, see block_linux.go for the same thing there. Windows keeps them
// after a crash and a restart, until unblock.
//
// Our program is let through by its path. Only administrators can change it.
var blockLayer = wf.SublayerID{Data1: 0x5b1f6a02, Data2: 0x7c1d, Data3: 0x4e0b, Data4: [8]byte{0x8d, 0x3a, 0x51, 0x0f, 0x6e, 0x27, 0x90, 0xc4}}

const blockRules = 64 // more than there have ever been

func blockRule(i int) wf.RuleID {
	id := wf.RuleID(blockLayer)
	id.Data1, id.Data2 = id.Data1+1, uint16(i)
	return id
}

func is(f wf.FieldID, v any) *wf.Match {
	return &wf.Match{Field: f, Op: wf.MatchTypeEqual, Value: v}
}

type filter struct {
	name   string
	action wf.Action
	when   []*wf.Match // the same field twice means "or", others "and"
}

// filters come in their order of importance.
func filters(v6 bool, app string, luid uint64) []filter {
	near := []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32"}
	from, to := uint16(68), uint16(67)
	if v6 {
		near = []string{"fe80::/10", "fc00::/7", "ff00::/8"}
		from, to = 546, 547
	}
	var nets []*wf.Match
	for _, p := range near {
		nets = append(nets, is(wf.FieldIPRemoteAddress, netip.MustParsePrefix(p)))
	}
	out := []filter{
		{"our own packets", wf.ActionPermit, []*wf.Match{is(wf.FieldALEAppID, app)}},
		{"inside this computer", wf.ActionPermit, []*wf.Match{{Field: wf.FieldFlags, Op: wf.MatchTypeFlagsAllSet, Value: wf.ConditionFlagIsLoopback}}},
		{"through home", wf.ActionPermit, []*wf.Match{is(wf.FieldIPLocalInterface, luid)}},
		{"getting an address", wf.ActionPermit, []*wf.Match{is(wf.FieldIPProtocol, wf.IPProtoUDP), is(wf.FieldIPLocalPort, from), is(wf.FieldIPRemotePort, to)}},
		{"names go home", wf.ActionBlock, []*wf.Match{is(wf.FieldIPProtocol, wf.IPProtoUDP), is(wf.FieldIPProtocol, wf.IPProtoTCP), is(wf.FieldIPRemotePort, uint16(53)), is(wf.FieldIPRemotePort, uint16(853))}},
	}
	if !v6 {
		out = append(out, filter{"the mesh over another card", wf.ActionBlock, []*wf.Match{is(wf.FieldIPRemoteAddress, netip.PrefixFrom(MeshIP(0), 24))}})
	}
	return append(out, filter{"the network here", wf.ActionPermit, nets}, filter{"everything else", wf.ActionBlock, nil})
}

// block replaces the filters in one step, so that there is no gap.
func block(name string) error {
	luid, err := luidOf(name)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	app, err := wf.AppID(exe)
	if err != nil {
		return fmt.Errorf("the name of our program: %w", err)
	}
	return changeBlock(func(s *wf.Session) error {
		if err := s.AddSublayer(&wf.Sublayer{ID: blockLayer, Name: "sovmesh: internet through home", Persistent: true, Weight: 0xffff}); err != nil {
			return err
		}
		i := 0
		for _, l := range []struct {
			id wf.LayerID
			v6 bool
		}{{wf.LayerALEAuthConnectV4, false}, {wf.LayerALEAuthConnectV6, true}, {wf.LayerALEAuthRecvAcceptV4, false}, {wf.LayerALEAuthRecvAcceptV6, true}} {
			fs := filters(l.v6, app, luid)
			for k, f := range fs {
				if err := s.AddRule(&wf.Rule{ID: blockRule(i), Name: "sovmesh: " + f.name, Layer: l.id, Sublayer: blockLayer,
					Weight: uint64(len(fs) - k), Conditions: f.when, Action: f.action, Persistent: true}); err != nil {
					return fmt.Errorf("%s: %w", f.name, err)
				}
				i++
			}
		}
		return nil
	})
}

// changeBlock removes what is there and lets add write something new.
func changeBlock(add func(*wf.Session) error) error {
	s, err := wf.New(&wf.Options{Name: "sovmesh"})
	if err != nil {
		return fmt.Errorf("the filters of Windows do not answer: %w", err)
	}
	defer s.Close()
	tx, err := s.BeginTransaction()
	if err != nil {
		return err
	}
	defer tx.Abort()
	for i := range blockRules {
		_ = s.DeleteRule(blockRule(i)) // an error means that there is none
	}
	_ = s.DeleteSublayer(blockLayer)
	if add != nil {
		if err := add(s); err != nil {
			return fmt.Errorf("the filters of Windows refuse the block: %w", err)
		}
	}
	return tx.Commit()
}

func unblock() error { return changeBlock(nil) }

func luidOf(name string) (uint64, error) {
	i, err := indexOf(name)
	if err != nil {
		return 0, err
	}
	row := windows.MibIpInterfaceRow{Family: windows.AF_INET, InterfaceIndex: i}
	if err := windows.GetIpInterfaceEntry(&row); err != nil {
		return 0, fmt.Errorf("the interface %s: %w", name, err)
	}
	return row.InterfaceLuid, nil
}

var flushNames = windows.NewLazySystemDLL("dnsapi.dll").NewProc("DnsFlushResolverCache")

var deleteForward = ipHelper.NewProc("DeleteIpForwardEntry2")

// changeRoute adds or removes a route into the mesh that wins against equal ones.
func changeRoute(call *windows.LazyProc, luid uint64, to netip.Prefix) error {
	var r windows.MibIpForwardRow2
	for _, p := range []*windows.LazyProc{initForward, call} {
		if err := p.Find(); err != nil {
			return err
		}
	}
	_, _, _ = initForward.Call(uintptr(unsafe.Pointer(&r)))
	r.InterfaceLuid = luid
	at := (*windows.RawSockaddrInet4)(unsafe.Pointer(&r.DestinationPrefix.Prefix))
	at.Family, at.Addr = windows.AF_INET, to.Addr().As4()
	r.DestinationPrefix.PrefixLength = uint8(to.Bits())
	(*windows.RawSockaddrInet4)(unsafe.Pointer(&r.NextHop)).Family = windows.AF_INET
	r.Metric = 0
	if e, _, _ := call.Call(uintptr(unsafe.Pointer(&r))); e != 0 && !errors.Is(windows.Errno(e), windows.ERROR_OBJECT_ALREADY_EXISTS) {
		return fmt.Errorf("route to %s: %w", to, windows.Errno(e))
	}
	return nil
}
