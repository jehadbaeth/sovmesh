package engine

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"

	"github.com/google/nftables"
	"github.com/google/nftables/expr"
	"golang.org/x/sys/unix"
)

// The rules in routes_linux.go make traffic go through home. They do not hold
// programs that insist on a network card, such as systemd-resolved. This table
// does, and it also stays after a crash:
//
//   - questions for names go to our own small server, see localNames
//   - nothing else leaves, except for our own packets, the network here, and
//     what a computer needs to get an address
//
// It uses netlink, because the program nft may be missing. CAP_NET_ADMIN is
// enough.
const blockTable = "sovmesh"

type matches []expr.Any

func (m matches) and(o ...expr.Any) matches { return append(append(matches{}, m...), o...) }

func equals(b ...byte) expr.Any { return &expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: b} }

func meta(k expr.MetaKey, b ...byte) matches {
	return matches{&expr.Meta{Key: k, Register: 1}, equals(b...)}
}

func outBy(name string) matches {
	b := make([]byte, unix.IFNAMSIZ)
	copy(b, name)
	return meta(expr.MetaKeyOIFNAME, b...)
}

func (m matches) port(offset uint32, port uint16) matches {
	return m.and(&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseTransportHeader, Offset: offset, Len: 2}, equals(binary.BigEndian.AppendUint16(nil, port)...))
}

// to matches packets to these addresses.
func to(p netip.Prefix) matches {
	family, offset, size := byte(unix.NFPROTO_IPV4), uint32(16), uint32(4)
	if p.Addr().Is6() {
		family, offset, size = unix.NFPROTO_IPV6, 24, 16
	}
	mask := make([]byte, size)
	for i := range p.Bits() {
		mask[i/8] |= 0x80 >> (i % 8)
	}
	return meta(expr.MetaKeyNFPROTO, family).and(
		&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseNetworkHeader, Offset: offset, Len: size},
		&expr.Bitwise{SourceRegister: 1, DestRegister: 1, Len: size, Mask: mask, Xor: make([]byte, size)},
		equals(p.Masked().Addr().AsSlice()...))
}

// block writes the table, in one step, so that there is no gap when it is there
// already. port is where our name server listens, 0 refuses all questions.
func block(name string, port uint16) error {
	c, err := nftables.New()
	if err != nil {
		return err
	}
	t := &nftables.Table{Family: nftables.TableFamilyINet, Name: blockTable}
	c.AddTable(t) // or deleting it fails
	c.DelTable(t)
	c.AddTable(t)
	yes := nftables.ChainPolicyAccept
	mark := binary.NativeEndian.AppendUint32(nil, ourMark)
	const tcp, udp = unix.IPPROTO_TCP, unix.IPPROTO_UDP
	add := func(chain *nftables.Chain, m matches, then expr.Any) {
		c.AddRule(&nftables.Rule{Table: t, Chain: chain, Exprs: m.and(then)})
	}
	accept := func() expr.Any { return &expr.Verdict{Kind: expr.VerdictAccept} }
	refuse := func() expr.Any {
		return &expr.Reject{Type: unix.NFT_REJECT_ICMPX_UNREACH, Code: unix.NFT_REJECT_ICMPX_ADMIN_PROHIBITED}
	}
	free := []matches{outBy("lo"), outBy(name), meta(expr.MetaKeyMARK, mark...)}

	if port != 0 {
		dns := c.AddChain(&nftables.Chain{Name: "names", Table: t, Type: nftables.ChainTypeNAT, Hooknum: nftables.ChainHookOutput, Priority: nftables.ChainPriorityNATDest, Policy: &yes})
		for _, m := range free {
			add(dns, m, accept())
		}
		for _, proto := range []byte{udp, tcp} {
			m := meta(expr.MetaKeyL4PROTO, proto).port(2, 53).and(&expr.Immediate{Register: 1, Data: binary.BigEndian.AppendUint16(nil, port)})
			add(dns, m, &expr.Redir{RegisterProtoMin: 1})
		}
	}

	check := c.AddChain(&nftables.Chain{Name: "check", Table: t})
	for _, m := range free {
		add(check, m, accept())
	}
	add(check, to(netip.MustParsePrefix("127.0.0.0/8")), accept()) // redirected above
	add(check, to(netip.MustParsePrefix("::1/128")), accept())
	add(check, meta(expr.MetaKeyL4PROTO, udp).port(0, 68).port(2, 67), accept()) // DHCP
	add(check, meta(expr.MetaKeyL4PROTO, udp).port(0, 546).port(2, 547), accept())
	for _, kind := range []byte{133, 135, 136} { // finding the router and the neighbours
		add(check, meta(expr.MetaKeyL4PROTO, unix.IPPROTO_ICMPV6).and(&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseTransportHeader, Len: 1}, equals(kind)), accept())
	}
	for _, proto := range []byte{udp, tcp} {
		for _, port := range []uint16{53, 853} {
			add(check, meta(expr.MetaKeyL4PROTO, proto).port(2, port), refuse())
		}
	}
	add(check, to(netip.PrefixFrom(MeshIP(0), 24)), refuse()) // never over another card
	for _, f := range []byte{unix.AF_INET, unix.AF_INET6} {
		for _, p := range nearby[f] {
			add(check, to(netip.MustParsePrefix(p)), accept())
		}
	}
	add(check, to(netip.MustParsePrefix("255.255.255.255/32")), accept())
	add(check, nil, refuse())

	jump := func() expr.Any { return &expr.Verdict{Kind: expr.VerdictJump, Chain: "check"} }
	add(c.AddChain(&nftables.Chain{Name: "out", Table: t, Type: nftables.ChainTypeFilter, Hooknum: nftables.ChainHookOutput, Priority: nftables.ChainPriorityFilter, Policy: &yes}), nil, jump())
	// Containers and virtual machines on this computer.
	add(c.AddChain(&nftables.Chain{Name: "through", Table: t, Type: nftables.ChainTypeFilter, Hooknum: nftables.ChainHookForward, Priority: nftables.ChainPriorityFilter, Policy: &yes}), nil, jump())
	if err := c.Flush(); err != nil {
		return fmt.Errorf("the firewall of the kernel refuses the block: %w", err)
	}
	return nil
}

func unblock() error {
	c, err := nftables.New()
	if err != nil {
		return err
	}
	c.DelTable(&nftables.Table{Family: nftables.TableFamilyINet, Name: blockTable})
	if err := c.Flush(); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

// blocked tells whether the table is there. Other firewalls delete all tables
// when they start.
func blocked() bool {
	c, err := nftables.New()
	if err != nil {
		return false
	}
	t, err := c.ListTableOfFamily(blockTable, nftables.TableFamilyINet)
	return err == nil && t != nil
}
