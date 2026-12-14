package etchosts

import (
	"maps"
	"net"
	"slices"
	"sync"

	"github.com/sirupsen/logrus"
	"go.podman.io/common/libnetwork/types"
	"go.podman.io/common/libnetwork/util"
	"go.podman.io/common/pkg/config"
	"go.podman.io/common/pkg/machine"
	"go.podman.io/storage/pkg/unshare"
)

// HostContainersInternalOptions contains the options for GetHostContainersInternalIPs().
type HostContainersInternalOptions struct {
	// Conf is the containers.Conf, must not be nil
	Conf *config.Config
	// NetStatus is the network status for the container,
	// if this is set networkInterface must not be nil
	NetStatus map[string]types.StatusBlock
	// NetworkInterface of the current runtime
	NetworkInterface types.ContainerNetwork
	// Exclude are then ips that should not be returned, this is
	// useful to prevent returning the same ip as in the container.
	Exclude []net.IP
	// PreferIP is a ip that should be used if set but it has a
	// lower priority than the containers.conf config option.
	// This is used for the pasta --map-guest-addr ip.
	PreferIP string
	// HostNetwork should be set to true when the container runs in the host netns.
	// When this is set we will use 127.0.0.1 as returned ip address.
	HostNetwork bool
}

// deduplicateIPs returns unique, non-empty IP strings in their original order.
func deduplicateIPs[T string | net.IP](rawIPs []T) []string {
	if len(rawIPs) == 0 {
		return nil
	}
	ips := make([]string, 0, len(rawIPs))
	for _, rawIP := range rawIPs {
		var ip string
		switch v := any(rawIP).(type) {
		case string:
			ip = v
		case net.IP:
			if len(v) > 0 {
				ip = v.String()
			}
		}
		if ip != "" && !slices.Contains(ips, ip) {
			ips = append(ips, ip)
		}
	}
	if len(ips) == 0 {
		return nil
	}
	return ips
}

func gvProxyHostIPs() []string {
	var errMsg string
	addrs, err := net.LookupIP(HostContainersInternal)
	if err == nil {
		if ips := deduplicateIPs(addrs); len(ips) > 0 {
			return ips
		}
		errMsg = "lookup result is empty"
	} else {
		errMsg = err.Error()
	}
	logrus.Warnf("Failed to resolve %s for the host entry ip address: %s", HostContainersInternal, errMsg)
	return nil
}

// Lookup "host.containers.internal" dns name so we can add it to /etc/hosts when running inside podman machine.
var machineHostContainersInternalIPs = sync.OnceValue(func() []string {
	// If machine using gvproxy we let the gvproxy dns server handle resolve the name and then use that ip.
	if machine.IsGvProxyBased() {
		return gvProxyHostIPs()
	}
	if ip := wslHostIP(); ip != "" {
		return []string{ip}
	}
	return nil
})

// GetHostContainersInternalIPs returns the host.containers.internal ips.
func GetHostContainersInternalIPs(opts HostContainersInternalOptions) []string {
	switch opts.Conf.Containers.HostContainersInternalIP {
	case "":
		if machine.IsPodmanMachine() {
			return slices.Clone(machineHostContainersInternalIPs())
		}
	case "none":
		return nil
	default:
		return []string{opts.Conf.Containers.HostContainersInternalIP}
	}

	if opts.HostNetwork {
		return []string{"127.0.0.1"}
	}

	// caller has a specific ip it prefers
	if opts.PreferIP != "" {
		return []string{opts.PreferIP}
	}

	// Only use the bridge ip when root, as rootless the interfaces are created
	// inside the special netns and not the host so we cannot use them.
	if unshare.IsRootless() {
		if ip := util.GetLocalIPExcluding(opts.Exclude); ip != "" {
			return []string{ip}
		}
		return nil
	}
	if ips := getBridgeGatewayIPs(opts.NetStatus, opts.NetworkInterface); len(ips) > 0 {
		return ips
	}
	if ip := util.GetLocalIPExcluding(opts.Exclude); ip != "" {
		return []string{ip}
	}
	return nil
}

// getBridgeGatewayIPs returns all unique gateway IPs from bridge networks in netStatus,
// ordered deterministically with IPv4 addresses before IPv6 addresses.
func getBridgeGatewayIPs(netStatus map[string]types.StatusBlock, networkInterface types.ContainerNetwork) []string {
	var ipv4s, ipv6s []net.IP
	for _, netName := range slices.Sorted(maps.Keys(netStatus)) {
		status := netStatus[netName]
		network, err := networkInterface.NetworkInspect(netName)
		// only add the host entry for bridge networks
		// ip/macvlan gateway is normally not on the host
		if err != nil || network.Driver != types.BridgeNetworkDriver {
			continue
		}
		for _, ifName := range slices.Sorted(maps.Keys(status.Interfaces)) {
			netInt := status.Interfaces[ifName]
			for _, netAddress := range netInt.Subnets {
				if len(netAddress.Gateway) == 0 {
					continue
				}
				if util.IsIPv4(netAddress.Gateway) {
					ipv4s = append(ipv4s, netAddress.Gateway)
				} else {
					ipv6s = append(ipv6s, netAddress.Gateway)
				}
			}
		}
	}
	return deduplicateIPs(append(ipv4s, ipv6s...))
}

// GetHostContainersInternalIP returns the host.containers.internal ip.
//
// Deprecated: Use GetHostContainersInternalIPs instead.
func GetHostContainersInternalIP(opts HostContainersInternalOptions) string {
	if ips := GetHostContainersInternalIPs(opts); len(ips) > 0 {
		return ips[0]
	}
	return ""
}

// GetHostContainersInternalIPExcluding returns the host.containers.internal ip.
// Exclude are ips that should not be returned, this is useful to prevent returning the same ip as in the container.
// if netStatus is not nil then networkInterface also must be non nil otherwise this function panics.
//
// Deprecated: Use GetHostContainersInternalIPs instead.
func GetHostContainersInternalIPExcluding(conf *config.Config, netStatus map[string]types.StatusBlock, networkInterface types.ContainerNetwork, exclude []net.IP) string {
	if ips := GetHostContainersInternalIPs(HostContainersInternalOptions{
		Conf:             conf,
		NetStatus:        netStatus,
		NetworkInterface: networkInterface,
		Exclude:          exclude,
	}); len(ips) > 0 {
		return ips[0]
	}
	return ""
}

// GetNetworkHostEntries returns HostEntries for all ips in the network status
// with the given hostnames.
func GetNetworkHostEntries(netStatus map[string]types.StatusBlock, names ...string) HostEntries {
	hostEntries := make(HostEntries, 0, len(netStatus))
	for _, status := range netStatus {
		for _, netInt := range status.Interfaces {
			for _, netAddress := range netInt.Subnets {
				e := HostEntry{IP: netAddress.IPNet.IP.String(), Names: names}
				hostEntries = append(hostEntries, e)
			}
		}
	}
	return hostEntries
}
