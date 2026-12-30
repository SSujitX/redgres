//go:build !linux

package localpeer

import "net/netip"

func askKernel(_, _ netip.AddrPort) (view, error) { return view{}, errUnknown }
