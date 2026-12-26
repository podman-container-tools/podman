//go:build !remote && (linux || freebsd)

package compat

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"

	nettypes "go.podman.io/common/libnetwork/types"
	netutil "go.podman.io/common/libnetwork/util"
	"go.podman.io/podman/v6/libpod"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/api/handlers/utils"
	"go.podman.io/podman/v6/pkg/api/handlers/utils/apiutil"
	api "go.podman.io/podman/v6/pkg/api/types"
	"go.podman.io/podman/v6/pkg/domain/entities"
	"go.podman.io/podman/v6/pkg/domain/infra/abi"
	"go.podman.io/podman/v6/pkg/util"

	dockerNetwork "github.com/moby/moby/api/types/network"
	"github.com/sirupsen/logrus"
)

// leaseRangeToDockerIPRange maps a Libpod LeaseRange back to the Docker IPAM
// IPRange it was derived from, or the zero Prefix when the range is not exactly
// the usable span of a CIDR.
//
// CreateNetwork builds the lease range with FirstIPInSubnet/LastIPInSubnet, so
// StartIP is the network address plus one and EndIP is the broadcast address.
// XORing the network address with EndIP yields the host mask, which identifies
// the prefix length in a single step; requiring that mask to be a run of
// trailing ones, and the network address to be aligned to it, is what rejects
// partial ranges such as 10.0.0.5-10.0.0.99.
func leaseRangeToDockerIPRange(lr *nettypes.LeaseRange) netip.Prefix {
	if lr == nil || lr.StartIP == nil || lr.EndIP == nil {
		return netip.Prefix{}
	}

	start, ok := netip.AddrFromSlice(lr.StartIP)
	if !ok {
		return netip.Prefix{}
	}
	end, ok := netip.AddrFromSlice(lr.EndIP)
	if !ok {
		return netip.Prefix{}
	}

	// Collapse 4-in-6 so both addresses agree on a family and bit length.
	start = start.Unmap()
	end = end.Unmap()
	if start.BitLen() != end.BitLen() || end.Less(start) {
		return netip.Prefix{}
	}

	// A single-address range is a host route; there is no network address below it.
	if start == end {
		return netip.PrefixFrom(start, start.BitLen())
	}

	network := start.Prev()
	if !network.IsValid() {
		// start was the all-zero address, so no network address precedes it.
		return netip.Prefix{}
	}

	hostBits, ok := hostBitsBetween(network, end)
	if !ok {
		return netip.Prefix{}
	}

	// Masked clears the host bits, so a network address that does not survive it
	// was never aligned to the prefix and the range is not a whole CIDR.
	pfx := netip.PrefixFrom(network, network.BitLen()-hostBits)
	if pfx.Masked().Addr() != network {
		return netip.Prefix{}
	}
	return pfx
}

// hostBitsBetween counts the host bits implied by the mask network^end, and
// reports whether that mask is a contiguous run of trailing ones, i.e. of the
// form 0...01...1. Anything else means the range does not line up with a CIDR
// boundary. Both addresses are compared in their 16-byte form, which is safe
// because the caller has already established that they share a family.
func hostBitsBetween(network, end netip.Addr) (int, bool) {
	n, e := network.As16(), end.As16()

	hostBits := 0
	i := 15
	for i >= 0 && n[i]^e[i] == 0xff {
		hostBits += 8
		i--
	}
	if i >= 0 {
		h := n[i] ^ e[i]
		if h&(h+1) != 0 {
			return 0, false
		}
		for h != 0 {
			hostBits++
			h >>= 1
		}
		// Every byte above the mask must match, or the two ends sit in
		// different networks.
		for i--; i >= 0; i-- {
			if n[i] != e[i] {
				return 0, false
			}
		}
	}
	return hostBits, true
}

func normalizeNetworkName(rt *libpod.Runtime, name string) (string, bool) {
	if name == nettypes.BridgeNetworkDriver {
		return rt.Network().DefaultNetworkName(), true
	}
	return name, false
}

func InspectNetwork(w http.ResponseWriter, r *http.Request) {
	runtime := r.Context().Value(api.RuntimeKey).(*libpod.Runtime)

	// scope is only used to see if the user passes any illegal value, verbose is not used but implemented
	// for compatibility purposes only.
	query := struct {
		scope   string `schema:"scope"`
		verbose bool   `schema:"verbose"`
	}{
		scope: "local",
	}
	decoder := utils.GetDecoder(r)
	if err := decoder.Decode(&query, r.URL.Query()); err != nil {
		utils.Error(w, http.StatusBadRequest, fmt.Errorf("failed to parse parameters for %s: %w", r.URL.String(), err))
		return
	}

	if query.scope != "local" {
		utils.Error(w, http.StatusBadRequest, define.ErrInvalidArg)
		return
	}
	name, changed := normalizeNetworkName(runtime, utils.GetName(r))
	net, err := runtime.Network().NetworkInspect(name)
	if err != nil {
		utils.NetworkNotFound(w, name, err)
		return
	}
	ic := abi.ContainerEngine{Libpod: runtime}
	statuses, err := ic.GetContainerNetStatuses()
	if err != nil {
		utils.InternalServerError(w, err)
		return
	}
	report, err := convertLibpodNetworktoDockerNetwork(runtime, statuses, &net, changed)
	if err != nil {
		utils.InternalServerError(w, err)
		return
	}
	utils.WriteResponse(w, http.StatusOK, report)
}

func convertLibpodNetworktoDockerNetwork(runtime *libpod.Runtime, statuses []abi.ContainerNetStatus, network *nettypes.Network, changeDefaultName bool) (*dockerNetwork.Inspect, error) {
	containerEndpoints := make(map[string]dockerNetwork.EndpointResource, len(statuses))
	for _, st := range statuses {
		if netData, ok := st.Status[network.Name]; ok {
			var err error
			var ipv4_pfx netip.Prefix
			var ipv6_pfx netip.Prefix
			macAddr := nettypes.HardwareAddr{}
			for _, dev := range netData.Interfaces {
				for _, subnet := range dev.Subnets {
					// Note the docker API really wants the full CIDR subnet not just a single ip.
					// https://github.com/containers/podman/pull/12328
					if netutil.IsIPv4(subnet.IPNet.IP) {
						ipv4_pfx, err = netip.ParsePrefix(subnet.IPNet.String())
						if err != nil {
							return nil, fmt.Errorf("invalid IPv4Address %q: %w", subnet.IPNet.String(), err)
						}
					} else {
						ipv6_pfx, err = netip.ParsePrefix(subnet.IPNet.String())
						if err != nil {
							return nil, fmt.Errorf("invalid IPv6Address %q: %w", subnet.IPNet.String(), err)
						}
					}
				}
				macAddr = dev.MacAddress
				break
			}

			containerEndpoint := dockerNetwork.EndpointResource{
				Name:        st.Name,
				MacAddress:  dockerNetwork.HardwareAddr(net.HardwareAddr(macAddr)),
				IPv4Address: ipv4_pfx,
				IPv6Address: ipv6_pfx,
			}
			containerEndpoints[st.ID] = containerEndpoint
		}
	}
	enableIPv4 := network.IPAMOptions[nettypes.Driver] == nettypes.DHCPIPAMDriver
	ipamConfigs := make([]dockerNetwork.IPAMConfig, 0, len(network.Subnets))
	for _, sub := range network.Subnets {
		subnet, err := netip.ParsePrefix(sub.Subnet.String())
		if err != nil {
			return nil, err
		}
		if subnet.Addr().Unmap().Is4() {
			enableIPv4 = true
		}
		// A subnet may have no gateway, e.g. an internal network without DNS.
		var gateway netip.Addr
		if len(sub.Gateway) > 0 {
			var ok bool
			gateway, ok = netip.AddrFromSlice(sub.Gateway)
			if !ok {
				return nil, fmt.Errorf("invalid gateway IP %v", sub.Gateway)
			}
		}
		ipamConfig := dockerNetwork.IPAMConfig{
			Subnet:  subnet,
			Gateway: gateway,
			IPRange: leaseRangeToDockerIPRange(sub.LeaseRange),
		}
		ipamConfigs = append(ipamConfigs, ipamConfig)
	}
	ipamDriver := network.IPAMOptions["driver"]
	if ipamDriver == nettypes.HostLocalIPAMDriver {
		ipamDriver = "default"
	}
	ipam := dockerNetwork.IPAM{
		Driver:  ipamDriver,
		Options: network.IPAMOptions,
		Config:  ipamConfigs,
	}

	name := network.Name
	if changeDefaultName && name == runtime.Network().DefaultNetworkName() {
		name = nettypes.BridgeNetworkDriver
	}

	report := dockerNetwork.Inspect{
		Network: dockerNetwork.Network{
			Name:       name,
			ID:         network.ID,
			Driver:     network.Driver,
			Created:    network.Created,
			Scope:      "local",
			EnableIPv4: enableIPv4,
			EnableIPv6: network.IPv6Enabled,
			IPAM:       ipam,
			Internal:   network.Internal,
			Attachable: false,
			Ingress:    false,
			ConfigFrom: dockerNetwork.ConfigReference{},
			ConfigOnly: false,
			Options:    network.Options,
			Labels:     network.Labels,
			Peers:      nil,
		},
		Containers: containerEndpoints,
		Services:   nil,
	}
	return &report, nil
}

func ListNetworks(w http.ResponseWriter, r *http.Request) {
	runtime := r.Context().Value(api.RuntimeKey).(*libpod.Runtime)
	filterMap, err := util.PrepareFilters(r)
	if err != nil {
		utils.Error(w, http.StatusInternalServerError, fmt.Errorf("failed to parse parameters for %s: %w", r.URL.String(), err))
		return
	}

	options := entities.NetworkListOptions{
		Filters: *filterMap,
	}

	ic := abi.ContainerEngine{Libpod: runtime}
	nets, err := ic.NetworkList(r.Context(), options)
	if err != nil {
		utils.InternalServerError(w, err)
		return
	}
	statuses, err := ic.GetContainerNetStatuses()
	if err != nil {
		utils.InternalServerError(w, err)
		return
	}
	reports := make([]*dockerNetwork.Summary, 0, len(nets))
	for _, net := range nets {
		report, err := convertLibpodNetworktoDockerNetwork(runtime, statuses, &net, true)
		if err != nil {
			utils.InternalServerError(w, err)
			return
		}
		reports = append(reports, &dockerNetwork.Summary{
			Network: report.Network,
		})
	}
	utils.WriteResponse(w, http.StatusOK, reports)
}

// isIPv4IPAMConfig reports whether an IPAMConfig entry configures IPv4 addressing.
func isIPv4IPAMConfig(conf dockerNetwork.IPAMConfig) bool {
	if conf.Subnet.IsValid() {
		return conf.Subnet.Addr().Unmap().Is4()
	}
	if conf.Gateway.IsValid() {
		return conf.Gateway.Unmap().Is4()
	}
	if conf.IPRange.IsValid() {
		return conf.IPRange.Addr().Unmap().Is4()
	}
	return false
}

// randomIPv6Subnet generates a random RFC 4193 ULA /64 IPv6 subnet (fd00::/8),
// mirroring netavark's IPv6 auto-allocation.
func randomIPv6Subnet() (nettypes.Subnet, error) {
	var raw [16]byte
	raw[0] = 0xfd
	if _, err := rand.Read(raw[1:8]); err != nil {
		return nettypes.Subnet{}, err
	}
	return nettypes.Subnet{
		Subnet: nettypes.IPNet{
			IPNet: net.IPNet{
				IP:   net.IP(raw[:]),
				Mask: net.CIDRMask(64, 128),
			},
		},
	}, nil
}

func subnetsIntersect(a *net.IPNet, existing []*net.IPNet) bool {
	for _, b := range existing {
		if b.Contains(a.IP) || a.Contains(b.IP) {
			return true
		}
	}
	return false
}

func allocateFreeIPv6Subnet(existing []*net.IPNet) (nettypes.Subnet, error) {
	const maxAttempts = 1000
	for range maxAttempts {
		sub, err := randomIPv6Subnet()
		if err != nil {
			return nettypes.Subnet{}, err
		}
		if !subnetsIntersect(&sub.Subnet.IPNet, existing) {
			return sub, nil
		}
	}
	return nettypes.Subnet{}, errors.New("failed to allocate free IPv6 subnet")
}

func allocateIPv6SubnetForRuntime(runtime *libpod.Runtime) (nettypes.Subnet, error) {
	nets, err := runtime.Network().NetworkList()
	if err != nil {
		return nettypes.Subnet{}, err
	}
	var existing []*net.IPNet
	for i := range nets {
		for j := range nets[i].Subnets {
			if netutil.IsIPv6(nets[i].Subnets[j].Subnet.IP) {
				existing = append(existing, &nets[i].Subnets[j].Subnet.IPNet)
			}
		}
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range addrs {
			if _, ipNet, err := net.ParseCIDR(addr.String()); err == nil && netutil.IsIPv6(ipNet.IP) {
				existing = append(existing, ipNet)
			}
		}
	}
	return allocateFreeIPv6Subnet(existing)
}

func buildNetworkFromCreateRequest(
	r *http.Request,
	networkCreate dockerNetwork.CreateRequest,
	allocIPv6 func() (nettypes.Subnet, error),
) (nettypes.Network, string, int, error) {
	var (
		network         nettypes.Network
		responseWarning string
	)

	// EnableIPv4 was introduced in Docker API v1.48. Ignore it on older API versions.
	if _, err := apiutil.SupportedVersion(r, "<1.48.0"); err == nil {
		networkCreate.EnableIPv4 = nil
	}

	network.Name = networkCreate.Name
	if networkCreate.Driver == "" {
		networkCreate.Driver = nettypes.DefaultNetworkDriver
	}
	network.Driver = networkCreate.Driver
	network.Labels = networkCreate.Labels
	network.Internal = networkCreate.Internal

	enableIPv4 := true
	if networkCreate.EnableIPv4 != nil {
		enableIPv4 = *networkCreate.EnableIPv4
	}
	enableIPv6 := false
	if networkCreate.EnableIPv6 != nil {
		enableIPv6 = *networkCreate.EnableIPv6
	}

	network.Options = make(map[string]string)

	for opt, optVal := range networkCreate.Options {
		switch opt {
		case nettypes.MTUOption:
			fallthrough
		case "com.docker.network.driver.mtu":
			network.Options[nettypes.MTUOption] = optVal
		case "com.docker.network.bridge.name":
			if network.Driver == nettypes.BridgeNetworkDriver {
				network.NetworkInterface = optVal
			}
		case "com.docker.network.enable_ipv4":
			if networkCreate.EnableIPv4 == nil {
				v, err := strconv.ParseBool(optVal)
				if err != nil {
					return nettypes.Network{}, "", http.StatusBadRequest, fmt.Errorf("driver-opt %q is not a valid bool", opt)
				}
				enableIPv4 = v
			}
		case nettypes.ModeOption:
			if network.Driver == nettypes.MacVLANNetworkDriver || network.Driver == nettypes.IPVLANNetworkDriver {
				network.Options[opt] = optVal
			}
		case "parent":
			if network.Driver == nettypes.MacVLANNetworkDriver || network.Driver == nettypes.IPVLANNetworkDriver {
				network.NetworkInterface = optVal
			}
		default:
			responseWarning = "\"" + opt + ": " + optVal + "\" is not a recognized option"
		}
	}

	if !enableIPv4 && !enableIPv6 {
		if network.Driver == nettypes.BridgeNetworkDriver {
			return nettypes.Network{}, "", http.StatusBadRequest, errors.New("IPv4 or IPv6 must be enabled")
		}
		network.IPAMOptions = map[string]string{
			nettypes.Driver: nettypes.NoneIPAMDriver,
		}
	}

	// dns is only enabled for the bridge driver
	if network.Driver == nettypes.BridgeNetworkDriver {
		network.DNSEnabled = true
	}

	if networkCreate.IPAM != nil && len(networkCreate.IPAM.Config) > 0 {
		for _, conf := range networkCreate.IPAM.Config {
			if !enableIPv4 && (!enableIPv6 || isIPv4IPAMConfig(conf)) {
				continue
			}
			s := nettypes.Subnet{}
			if conf.Subnet.IsValid() {
				pfx := conf.Subnet.Masked()
				addr := pfx.Addr()

				s.Subnet = nettypes.IPNet{
					IPNet: net.IPNet{
						IP:   net.IP(addr.AsSlice()),
						Mask: net.CIDRMask(pfx.Bits(), addr.BitLen()),
					},
				}
			}
			if conf.Gateway.IsValid() {
				s.Gateway = net.IP(conf.Gateway.AsSlice())
			}
			if conf.IPRange.IsValid() {
				_, ipNet, err := net.ParseCIDR(conf.IPRange.String())
				if err != nil {
					return nettypes.Network{}, "", http.StatusInternalServerError, fmt.Errorf("failed to parse ip range: %w", err)
				}
				startIP, err := netutil.FirstIPInSubnet(ipNet)
				if err != nil {
					return nettypes.Network{}, "", http.StatusInternalServerError, fmt.Errorf("failed to get first ip in range: %w", err)
				}
				lastIP, err := netutil.LastIPInSubnet(ipNet)
				if err != nil {
					return nettypes.Network{}, "", http.StatusInternalServerError, fmt.Errorf("failed to get last ip in range: %w", err)
				}
				s.LeaseRange = &nettypes.LeaseRange{
					StartIP: startIP,
					EndIP:   lastIP,
				}
			}
			network.Subnets = append(network.Subnets, s)
		}
		// FIXME can we use the IPAM driver and options?
	}

	if enableIPv4 {
		network.IPv6Enabled = enableIPv6
	} else if enableIPv6 {
		// Leave network.IPv6Enabled false on input: netavark's create_bridge
		// auto-allocates an IPv4 subnet whenever ipv6_enabled is true on
		// input, whereas passing only IPv6 subnet(s) with ipv6_enabled=false
		// creates an IPv6-only network and sets ipv6_enabled=true during
		// subnet validation.
		if len(network.Subnets) == 0 {
			sub, err := allocIPv6()
			if err != nil {
				return nettypes.Network{}, "", http.StatusInternalServerError, err
			}
			network.Subnets = append(network.Subnets, sub)
		}
	}

	return network, responseWarning, 0, nil
}

func CreateNetwork(w http.ResponseWriter, r *http.Request) {
	var networkCreate dockerNetwork.CreateRequest
	runtime := r.Context().Value(api.RuntimeKey).(*libpod.Runtime)

	if err := utils.ReadJSONFromBody(r, &networkCreate); err != nil {
		utils.Error(w, http.StatusBadRequest, err)
		return
	}

	network, responseWarning, statusCode, err := buildNetworkFromCreateRequest(
		r,
		networkCreate,
		func() (nettypes.Subnet, error) {
			return allocateIPv6SubnetForRuntime(runtime)
		},
	)
	if err != nil {
		utils.Error(w, statusCode, err)
		return
	}

	opts := nettypes.NetworkCreateOptions{
		// networkCreate.CheckDuplicate is deprecated since API v1.44,
		// but it defaults to true when sent by the client package to
		// older daemons.
		IgnoreIfExists: false,
	}
	ic := abi.ContainerEngine{Libpod: runtime}
	newNetwork, err := ic.NetworkCreate(r.Context(), network, &opts)
	if err != nil {
		if errors.Is(err, nettypes.ErrNetworkExists) {
			utils.Error(w, http.StatusConflict, err)
		} else {
			utils.InternalServerError(w, err)
		}
		return
	}

	body := struct {
		ID      string `json:"Id"`
		Warning string `json:"Warning"`
	}{
		ID:      newNetwork.ID,
		Warning: responseWarning,
	}
	utils.WriteResponse(w, http.StatusCreated, body)
}

func RemoveNetwork(w http.ResponseWriter, r *http.Request) {
	runtime := r.Context().Value(api.RuntimeKey).(*libpod.Runtime)
	ic := abi.ContainerEngine{Libpod: runtime}

	query := struct {
		Force   bool  `schema:"force"`
		Timeout *uint `schema:"timeout"`
	}{
		// This is where you can override the golang default value for one of fields
	}

	decoder := utils.GetDecoder(r)
	if err := decoder.Decode(&query, r.URL.Query()); err != nil {
		utils.Error(w, http.StatusBadRequest, fmt.Errorf("failed to parse parameters for %s: %w", r.URL.String(), err))
		return
	}

	options := entities.NetworkRmOptions{
		Force:   query.Force,
		Timeout: query.Timeout,
	}

	name, _ := normalizeNetworkName(runtime, utils.GetName(r))
	reports, err := ic.NetworkRm(r.Context(), []string{name}, options)
	if err != nil {
		utils.Error(w, http.StatusInternalServerError, err)
		return
	}
	if len(reports) == 0 {
		utils.Error(w, http.StatusInternalServerError, fmt.Errorf("internal error"))
		return
	}
	report := reports[0]
	if report.Err != nil {
		if errors.Is(report.Err, define.ErrNoSuchNetwork) {
			utils.Error(w, http.StatusNotFound, define.ErrNoSuchNetwork)
			return
		}
		utils.InternalServerError(w, report.Err)
		return
	}

	utils.WriteResponse(w, http.StatusNoContent, nil)
}

// Connect adds a container to a network
func Connect(w http.ResponseWriter, r *http.Request) {
	runtime := r.Context().Value(api.RuntimeKey).(*libpod.Runtime)

	var netConnect dockerNetwork.ConnectRequest
	if err := utils.ReadJSONFromBody(r, &netConnect); err != nil {
		utils.Error(w, http.StatusBadRequest, err)
		return
	}

	netOpts := nettypes.PerNetworkOptions{}

	name, _ := normalizeNetworkName(runtime, utils.GetName(r))
	if netConnect.EndpointConfig != nil {
		if netConnect.EndpointConfig.Aliases != nil {
			netOpts.Aliases = netConnect.EndpointConfig.Aliases
		}

		if netConnect.EndpointConfig.IPAMConfig != nil {
			ipam := netConnect.EndpointConfig.IPAMConfig

			// IPv4
			if ipam.IPv4Address.IsValid() {
				netOpts.StaticIPs = append(
					netOpts.StaticIPs,
					net.IP(ipam.IPv4Address.AsSlice()),
				)
			}

			// IPv6
			if ipam.IPv6Address.IsValid() {
				netOpts.StaticIPs = append(
					netOpts.StaticIPs,
					net.IP(ipam.IPv6Address.AsSlice()),
				)
			}
		}

		// If MAC address is provided
		if len(netConnect.EndpointConfig.MacAddress) != 0 {
			netOpts.StaticMAC = nettypes.HardwareAddr(
				net.HardwareAddr(netConnect.EndpointConfig.MacAddress),
			)
		}
	}
	err := runtime.ConnectContainerToNetwork(netConnect.Container, name, netOpts)
	if err != nil {
		if errors.Is(err, define.ErrNoSuchCtr) {
			utils.ContainerNotFound(w, netConnect.Container, err)
			return
		}
		if errors.Is(err, define.ErrNoSuchNetwork) {
			utils.Error(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, define.ErrNetworkConnected) {
			utils.Error(w, http.StatusForbidden, err)
			return
		}
		utils.Error(w, http.StatusInternalServerError, err)
		return
	}
	utils.WriteResponse(w, http.StatusOK, "OK")
}

// Disconnect removes a container from a network
func Disconnect(w http.ResponseWriter, r *http.Request) {
	runtime := r.Context().Value(api.RuntimeKey).(*libpod.Runtime)

	var netDisconnect dockerNetwork.DisconnectRequest
	if err := utils.ReadJSONFromBody(r, &netDisconnect); err != nil {
		utils.Error(w, http.StatusBadRequest, err)
		return
	}

	name, _ := normalizeNetworkName(runtime, utils.GetName(r))
	err := runtime.DisconnectContainerFromNetwork(netDisconnect.Container, name, netDisconnect.Force)
	if err != nil {
		if errors.Is(err, define.ErrNoSuchCtr) {
			utils.Error(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, define.ErrNoSuchNetwork) {
			utils.Error(w, http.StatusNotFound, err)
			return
		}
		utils.Error(w, http.StatusInternalServerError, err)
		return
	}
	utils.WriteResponse(w, http.StatusOK, "OK")
}

// Prune removes unused networks
func Prune(w http.ResponseWriter, r *http.Request) {
	runtime := r.Context().Value(api.RuntimeKey).(*libpod.Runtime)
	filterMap, err := util.PrepareFilters(r)
	if err != nil {
		utils.Error(w, http.StatusInternalServerError, fmt.Errorf("Decode(): %w", err))
		return
	}

	ic := abi.ContainerEngine{Libpod: runtime}
	pruneOptions := entities.NetworkPruneOptions{
		Filters: *filterMap,
	}
	pruneReports, err := ic.NetworkPrune(r.Context(), pruneOptions)
	if err != nil {
		utils.Error(w, http.StatusInternalServerError, err)
		return
	}
	type response struct {
		NetworksDeleted []string
	}
	prunedNetworks := []string{}
	for _, pr := range pruneReports {
		if pr.Error != nil {
			logrus.Error(pr.Error)
			continue
		}
		prunedNetworks = append(prunedNetworks, pr.Name)
	}
	utils.WriteResponse(w, http.StatusOK, response{NetworksDeleted: prunedNetworks})
}
