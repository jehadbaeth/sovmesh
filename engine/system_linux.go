package engine

import "net/netip"

func systemServers() []netip.AddrPort { return resolvConf() }
