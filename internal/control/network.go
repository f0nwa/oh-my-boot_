package control

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"sort"
	"strings"

	"omb/internal/network"
)

type UplinkInterface struct {
	Name       string
	Address    string
	HasDefault bool
}

// HostUplinkInterfaces lists candidate uplink interfaces for PXE NAT,
// excluding loopback and the active PXE interface.
var HostUplinkInterfaces = func(pxeIface, currentNATIface string) []UplinkInterface {
	defaultIface := defaultRouteInterface()
	ifaces, err := net.Interfaces()
	if err != nil {
		if currentNATIface != "" && currentNATIface != pxeIface && currentNATIface != "lo" {
			return []UplinkInterface{{Name: currentNATIface}}
		}
		return nil
	}
	var out []UplinkInterface
	seen := map[string]bool{}
	for _, nic := range ifaces {
		if nic.Name == "" || nic.Name == "lo" || nic.Name == pxeIface || nic.Flags&net.FlagLoopback != 0 {
			continue
		}
		var ipv4 string
		if addrs, err := nic.Addrs(); err == nil {
			for _, a := range addrs {
				if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
					ipv4 = p.String()
					break
				}
			}
		}
		if ipv4 == "" && nic.Name != currentNATIface {
			continue
		}
		out = append(out, UplinkInterface{
			Name:       nic.Name,
			Address:    ipv4,
			HasDefault: nic.Name == defaultIface,
		})
		seen[nic.Name] = true
	}
	if currentNATIface != "" && currentNATIface != pxeIface && currentNATIface != "lo" && !seen[currentNATIface] {
		out = append(out, UplinkInterface{Name: currentNATIface})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].HasDefault != out[j].HasDefault {
			return out[i].HasDefault
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func defaultRouteInterface() string {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == "00000000" {
			return fields[0]
		}
	}
	return ""
}

func ValidateNetworkTarget(c network.Config, allowed map[string]bool, interfaceIPs []netip.Addr) error {
	if !allowed[c.Interface] {
		return fmt.Errorf("PXE interface is not allowed")
	}
	if err := network.Validate(c); err != nil {
		return err
	}
	wanted, err := netip.ParseAddr(c.ServerIP)
	if err != nil {
		return err
	}
	for _, ip := range interfaceIPs {
		if ip == wanted {
			return nil
		}
	}
	return fmt.Errorf("server IP is not assigned to selected interface")
}

var InterfaceIPs = func(name string) ([]netip.Addr, error) {
	nic, err := net.InterfaceByName(name)
	if err != nil {
		return nil, err
	}
	addresses, err := nic.Addrs()
	if err != nil {
		return nil, err
	}
	out := []netip.Addr{}
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil {
			out = append(out, prefix.Addr())
		}
	}
	return out, nil
}
