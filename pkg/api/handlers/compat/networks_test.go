//go:build !remote && (linux || freebsd)

package compat

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/gorilla/mux"
	dockerNetwork "github.com/moby/moby/api/types/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	nettypes "go.podman.io/common/libnetwork/types"
	netutil "go.podman.io/common/libnetwork/util"
)

// leaseRangeFor builds a LeaseRange the way CreateNetwork does when it receives a
// Docker IPRange, so the tests exercise the exact shape the mapping has to undo.
func leaseRangeFor(t *testing.T, cidr string) *nettypes.LeaseRange {
	t.Helper()

	_, ipNet, err := net.ParseCIDR(cidr)
	require.NoError(t, err)

	first, err := netutil.FirstIPInSubnet(ipNet)
	require.NoError(t, err)
	last, err := netutil.LastIPInSubnet(ipNet)
	require.NoError(t, err)

	return &nettypes.LeaseRange{StartIP: first, EndIP: last}
}

func TestLeaseRangeToDockerIPRange(t *testing.T) {
	t.Run("round-trips a CIDR the Docker API could have supplied", func(t *testing.T) {
		for _, cidr := range []string{
			"10.0.0.0/24",
			"10.10.8.0/22",
			"192.168.1.128/25",
			"172.16.0.0/16",
			"10.0.0.0/8",
			"fd00::/64",
			"2001:db8:1::/48",
			"2001:db8::/32",
		} {
			got := leaseRangeToDockerIPRange(leaseRangeFor(t, cidr))
			assert.Equal(t, cidr, got.String(), "lease range for %s must map back to it", cidr)
		}
	})

	t.Run("nil lease range yields no IPRange", func(t *testing.T) {
		// Networks created without an IPRange have no LeaseRange, and IPAMConfig.IPRange
		// is omitzero, so the field is left out of the response entirely.
		assert.False(t, leaseRangeToDockerIPRange(nil).IsValid())
	})

	t.Run("partially populated lease range yields no IPRange", func(t *testing.T) {
		cases := map[string]*nettypes.LeaseRange{
			"both unset":  {},
			"no end IP":   {StartIP: net.ParseIP("10.0.0.1")},
			"no start IP": {EndIP: net.ParseIP("10.0.0.255")},
		}
		for name, lr := range cases {
			assert.False(t, leaseRangeToDockerIPRange(lr).IsValid(), "%s", name)
		}
	})

	t.Run("range that is not a whole CIDR yields no IPRange", func(t *testing.T) {
		// Returning a wrong-but-plausible prefix here would be worse than returning
		// nothing, since the caller cannot tell it is wrong.
		cases := map[string]*nettypes.LeaseRange{
			"arbitrary sub-range": {
				StartIP: net.ParseIP("10.0.0.5"),
				EndIP:   net.ParseIP("10.0.0.99"),
			},
			"start not aligned to the mask": {
				StartIP: net.ParseIP("10.0.0.2"),
				EndIP:   net.ParseIP("10.0.0.255"),
			},
			"end is not the broadcast address": {
				StartIP: net.ParseIP("10.0.0.1"),
				EndIP:   net.ParseIP("10.0.0.254"),
			},
			"reversed": {
				StartIP: net.ParseIP("10.0.0.200"),
				EndIP:   net.ParseIP("10.0.0.1"),
			},
		}
		for name, lr := range cases {
			assert.False(t, leaseRangeToDockerIPRange(lr).IsValid(), "%s", name)
		}
	})

	t.Run("single address maps to a host route", func(t *testing.T) {
		v4 := &nettypes.LeaseRange{
			StartIP: net.ParseIP("10.0.0.7"),
			EndIP:   net.ParseIP("10.0.0.7"),
		}
		assert.Equal(t, "10.0.0.7/32", leaseRangeToDockerIPRange(v4).String())

		v6 := &nettypes.LeaseRange{
			StartIP: net.ParseIP("fd00::7"),
			EndIP:   net.ParseIP("fd00::7"),
		}
		assert.Equal(t, "fd00::7/128", leaseRangeToDockerIPRange(v6).String())
	})

	t.Run("mixed address families yield no IPRange", func(t *testing.T) {
		lr := &nettypes.LeaseRange{
			StartIP: net.ParseIP("10.0.0.1"),
			EndIP:   net.ParseIP("fd00::ffff"),
		}
		assert.False(t, leaseRangeToDockerIPRange(lr).IsValid())
	})

	t.Run("4-in-6 encoded addresses are treated as IPv4", func(t *testing.T) {
		// net.ParseIP returns 16-byte 4-in-6 for dotted quads; the mapping must not
		// mistake that for an IPv6 range.
		lr := &nettypes.LeaseRange{
			StartIP: net.ParseIP("10.0.0.1").To16(),
			EndIP:   net.ParseIP("10.0.0.255").To16(),
		}
		assert.Equal(t, "10.0.0.0/24", leaseRangeToDockerIPRange(lr).String())
	})

	t.Run("all-zero start yields no IPRange", func(t *testing.T) {
		// There is no network address below 0.0.0.0, so this cannot be the usable
		// span of any CIDR.
		lr := &nettypes.LeaseRange{
			StartIP: net.IPv4zero,
			EndIP:   net.ParseIP("255.255.255.255"),
		}
		assert.False(t, leaseRangeToDockerIPRange(lr).IsValid())
	})
}

func TestHostBitsBetween(t *testing.T) {
	t.Run("counts a contiguous run of trailing ones", func(t *testing.T) {
		cases := []struct {
			network string
			end     string
			want    int
		}{
			{"10.0.0.0", "10.0.0.0", 0},
			{"10.0.0.0", "10.0.0.255", 8},
			{"10.0.0.0", "10.0.3.255", 10},
			{"10.0.0.0", "10.0.255.255", 16},
			{"0.0.0.0", "255.255.255.255", 32},
			{"fd00::", "fd00::ffff", 16},
			{"2001:db8::", "2001:db8::ffff:ffff:ffff:ffff", 64},
			{"::", "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", 128},
		}
		for _, tc := range cases {
			got, ok := hostBitsBetween(netip.MustParseAddr(tc.network), netip.MustParseAddr(tc.end))
			require.True(t, ok, "%s^%s must be a valid host mask", tc.network, tc.end)
			assert.Equal(t, tc.want, got, "%s^%s", tc.network, tc.end)
		}
	})

	t.Run("rejects a mask whose ones are not contiguous", func(t *testing.T) {
		// A host mask must be 0...01...1; anything else means the range does not
		// line up with a CIDR boundary.
		cases := [][2]string{
			{"10.0.0.0", "10.0.1.0"},      // 0x00000100
			{"10.0.0.0", "10.0.254.255"},  // 0x0000feff
			{"10.0.0.0", "11.0.0.255"},    // 0x010000ff
			{"10.0.0.0", "245.0.255.255"}, // 0xff00ffff
			{"fd00::", "fd00::1:0"},       // gap above the trailing ones
			{"fd00::", "fd01::ffff"},      // differing byte above the mask
		}
		for _, tc := range cases {
			_, ok := hostBitsBetween(netip.MustParseAddr(tc[0]), netip.MustParseAddr(tc[1]))
			assert.False(t, ok, "%s^%s must be rejected", tc[0], tc[1])
		}
	})
}

// Guard against the prefix being computed from the wrong end of the range.
func TestLeaseRangeToDockerIPRangeUsesNetworkAddress(t *testing.T) {
	lr := leaseRangeFor(t, "10.10.8.0/22")

	got := leaseRangeToDockerIPRange(lr)
	require.True(t, got.IsValid())

	assert.Equal(t, netip.MustParseAddr("10.10.8.0"), got.Addr(),
		"prefix must start at the network address, not at StartIP")
	assert.Equal(t, 22, got.Bits())
}

func TestConvertLibpodNetworkWithoutGateway(t *testing.T) {
	_, subnet, err := net.ParseCIDR("10.89.0.0/24")
	require.NoError(t, err)

	network := &nettypes.Network{
		Name:     "nogw",
		ID:       "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		Driver:   nettypes.BridgeNetworkDriver,
		Internal: true,
		Subnets:  []nettypes.Subnet{{Subnet: nettypes.IPNet{IPNet: *subnet}}},
	}

	report, err := convertLibpodNetworktoDockerNetwork(nil, nil, network, false)
	require.NoError(t, err)
	require.Len(t, report.IPAM.Config, 1)
	assert.Equal(t, netip.MustParsePrefix("10.89.0.0/24"), report.IPAM.Config[0].Subnet)
	assert.False(t, report.IPAM.Config[0].Gateway.IsValid())
	assert.True(t, report.EnableIPv4)
	assert.False(t, report.EnableIPv6)
}

func TestConvertLibpodNetworkEnableIPv4(t *testing.T) {
	mustSubnet := func(cidr string) nettypes.Subnet {
		t.Helper()
		sub, err := nettypes.ParseCIDR(cidr)
		require.NoError(t, err)
		return nettypes.Subnet{Subnet: sub}
	}

	_, v4In6Net, err := net.ParseCIDR("10.89.1.0/24")
	require.NoError(t, err)
	v4In6Net.IP = v4In6Net.IP.To16()

	tests := []struct {
		name     string
		network  nettypes.Network
		wantIPv4 bool
		wantIPv6 bool
	}{
		{
			name: "IPv4-only bridge",
			network: nettypes.Network{
				Name:        "v4",
				Driver:      nettypes.BridgeNetworkDriver,
				Subnets:     []nettypes.Subnet{mustSubnet("10.89.0.0/24")},
				IPAMOptions: map[string]string{nettypes.Driver: nettypes.HostLocalIPAMDriver},
			},
			wantIPv4: true,
			wantIPv6: false,
		},
		{
			name: "dual-stack bridge",
			network: nettypes.Network{
				Name:        "dual",
				Driver:      nettypes.BridgeNetworkDriver,
				IPv6Enabled: true,
				Subnets:     []nettypes.Subnet{mustSubnet("10.89.0.0/24"), mustSubnet("fd00:1::/64")},
				IPAMOptions: map[string]string{nettypes.Driver: nettypes.HostLocalIPAMDriver},
			},
			wantIPv4: true,
			wantIPv6: true,
		},
		{
			name: "IPv6-only bridge",
			network: nettypes.Network{
				Name:        "v6",
				Driver:      nettypes.BridgeNetworkDriver,
				IPv6Enabled: true,
				Subnets:     []nettypes.Subnet{mustSubnet("fd00:2::/64")},
				IPAMOptions: map[string]string{nettypes.Driver: nettypes.HostLocalIPAMDriver},
			},
			wantIPv4: false,
			wantIPv6: true,
		},
		{
			name: "4-in-6 encoded IPv4 subnet",
			network: nettypes.Network{
				Name:    "v4in6",
				Driver:  nettypes.BridgeNetworkDriver,
				Subnets: []nettypes.Subnet{{Subnet: nettypes.IPNet{IPNet: *v4In6Net}}},
			},
			wantIPv4: true,
			wantIPv6: false,
		},
		{
			name: "IPAM driver none has no IPv4 or IPv6",
			network: nettypes.Network{
				Name:        "noipam",
				Driver:      nettypes.MacVLANNetworkDriver,
				IPAMOptions: map[string]string{nettypes.Driver: nettypes.NoneIPAMDriver},
			},
			wantIPv4: false,
			wantIPv6: false,
		},
		{
			name: "IPAM driver dhcp enables IPv4 without static subnets",
			network: nettypes.Network{
				Name:        "dhcp",
				Driver:      nettypes.MacVLANNetworkDriver,
				IPAMOptions: map[string]string{nettypes.Driver: nettypes.DHCPIPAMDriver},
			},
			wantIPv4: true,
			wantIPv6: false,
		},
		{
			name: "no subnets and no IPAM options",
			network: nettypes.Network{
				Name:   "empty",
				Driver: nettypes.BridgeNetworkDriver,
			},
			wantIPv4: false,
			wantIPv6: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report, err := convertLibpodNetworktoDockerNetwork(nil, nil, &tc.network, false)
			require.NoError(t, err)
			assert.Equal(t, tc.wantIPv4, report.EnableIPv4)
			assert.Equal(t, tc.wantIPv6, report.EnableIPv6)
		})
	}
}

func TestBuildNetworkFromCreateRequestEnableIPv4(t *testing.T) {
	stubV6Sub, err := nettypes.ParseCIDR("fd12:3456:789a:bcde::/64")
	require.NoError(t, err)
	stubV6 := nettypes.Subnet{Subnet: stubV6Sub}

	newReq := func(version string) *http.Request {
		path := "/networks/create"
		if version != "" {
			path = "/v" + version + path
		}
		req := httptest.NewRequest(http.MethodPost, path, nil)
		if version != "" {
			req = mux.SetURLVars(req, map[string]string{"version": version})
		}
		return req
	}

	tests := []struct {
		name            string
		version         string
		req             dockerNetwork.CreateRequest
		wantStatus      int
		wantErr         string
		wantWarning     string
		wantIPv6Enabled bool
		wantSubnets     []string
		wantIPAMDriver  string
		wantAllocCalled bool
	}{
		{
			name:    "default enables IPv4 only",
			version: "1.48",
			req:     dockerNetwork.CreateRequest{Name: "default-net"},
		},
		{
			name:    "explicit EnableIPv4 true and EnableIPv6 true creates dual-stack",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "dual-net",
				EnableIPv4: new(true),
				EnableIPv6: new(true),
			},
			wantIPv6Enabled: true,
		},
		{
			name:    "EnableIPv4 false with EnableIPv6 true and explicit IPv6 subnet",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "v6-explicit",
				EnableIPv4: new(false),
				EnableIPv6: new(true),
				IPAM: &dockerNetwork.IPAM{
					Config: []dockerNetwork.IPAMConfig{
						{
							Subnet:  netip.MustParsePrefix("fd00:1::/64"),
							Gateway: netip.MustParseAddr("fd00:1::1"),
						},
					},
				},
			},
			wantIPv6Enabled: false,
			wantSubnets:     []string{"fd00:1::/64"},
		},
		{
			name:    "EnableIPv4 false with EnableIPv6 true and no IPAM auto-allocates IPv6",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "v6-auto",
				EnableIPv4: new(false),
				EnableIPv6: new(true),
			},
			wantIPv6Enabled: false,
			wantSubnets:     []string{"fd12:3456:789a:bcde::/64"},
			wantAllocCalled: true,
		},
		{
			name:    "unversioned request honors EnableIPv4 false",
			version: "",
			req: dockerNetwork.CreateRequest{
				Name:       "v6-unversioned",
				EnableIPv4: new(false),
				EnableIPv6: new(true),
			},
			wantIPv6Enabled: false,
			wantSubnets:     []string{"fd12:3456:789a:bcde::/64"},
			wantAllocCalled: true,
		},
		{
			name:    "EnableIPv4 false skips IPv4 IPAM config and keeps IPv6",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "v6-filter-v4",
				EnableIPv4: new(false),
				EnableIPv6: new(true),
				IPAM: &dockerNetwork.IPAM{
					Config: []dockerNetwork.IPAMConfig{
						{Subnet: netip.MustParsePrefix("10.10.0.0/24"), Gateway: netip.MustParseAddr("10.10.0.1")},
						{Subnet: netip.MustParsePrefix("fd00:2::/64"), Gateway: netip.MustParseAddr("fd00:2::1")},
					},
				},
			},
			wantIPv6Enabled: false,
			wantSubnets:     []string{"fd00:2::/64"},
		},
		{
			name:    "EnableIPv4 false skips IPv4 Gateway-only and IPRange-only IPAM entries",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "v6-filter-v4-partial",
				EnableIPv4: new(false),
				EnableIPv6: new(true),
				IPAM: &dockerNetwork.IPAM{
					Config: []dockerNetwork.IPAMConfig{
						{Gateway: netip.MustParseAddr("10.10.0.1")},
						{IPRange: netip.MustParsePrefix("10.10.0.128/25")},
						{Subnet: netip.MustParsePrefix("fd00:4::/64")},
					},
				},
			},
			wantIPv6Enabled: false,
			wantSubnets:     []string{"fd00:4::/64"},
		},
		{
			name:    "EnableIPv4 false with only IPv4 IPAM config skips it and auto-allocates IPv6",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "v6-only-v4-ipam",
				EnableIPv4: new(false),
				EnableIPv6: new(true),
				IPAM: &dockerNetwork.IPAM{
					Config: []dockerNetwork.IPAMConfig{
						{Subnet: netip.MustParsePrefix("10.10.0.0/24")},
					},
				},
			},
			wantIPv6Enabled: false,
			wantSubnets:     []string{"fd12:3456:789a:bcde::/64"},
			wantAllocCalled: true,
		},
		{
			name:    "bridge rejects EnableIPv4 false with EnableIPv6 false",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "bridge-none",
				EnableIPv4: new(false),
				EnableIPv6: new(false),
			},
			wantStatus: http.StatusBadRequest,
			wantErr:    "IPv4 or IPv6 must be enabled",
		},
		{
			name:    "bridge rejects EnableIPv4 false with EnableIPv6 omitted",
			version: "",
			req: dockerNetwork.CreateRequest{
				Name:       "bridge-no-v6",
				EnableIPv4: new(false),
			},
			wantStatus: http.StatusBadRequest,
			wantErr:    "IPv4 or IPv6 must be enabled",
		},
		{
			name:    "bridge rejects com.docker.network.enable_ipv4=false without EnableIPv6",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:    "bridge-opt-no-v6",
				Options: map[string]string{"com.docker.network.enable_ipv4": "false"},
			},
			wantStatus: http.StatusBadRequest,
			wantErr:    "IPv4 or IPv6 must be enabled",
		},
		{
			name:    "macvlan allows EnableIPv4 false and EnableIPv6 false with IPAM none",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "macvlan-noipam",
				Driver:     nettypes.MacVLANNetworkDriver,
				EnableIPv4: new(false),
				EnableIPv6: new(false),
				IPAM: &dockerNetwork.IPAM{
					Config: []dockerNetwork.IPAMConfig{
						{Subnet: netip.MustParsePrefix("10.10.0.0/24")},
						{Subnet: netip.MustParsePrefix("fd00:3::/64")},
					},
				},
			},
			wantIPAMDriver: nettypes.NoneIPAMDriver,
		},
		{
			name:    "ipvlan allows EnableIPv4 false and EnableIPv6 false with IPAM none",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "ipvlan-noipam",
				Driver:     nettypes.IPVLANNetworkDriver,
				EnableIPv4: new(false),
				EnableIPv6: new(false),
			},
			wantIPAMDriver: nettypes.NoneIPAMDriver,
		},
		{
			name:    "API < 1.48 ignores EnableIPv4 false and keeps dual-stack",
			version: "1.47",
			req: dockerNetwork.CreateRequest{
				Name:       "old-api-dual",
				EnableIPv4: new(false),
				EnableIPv6: new(true),
			},
			wantIPv6Enabled: true,
		},
		{
			name:    "API < 1.48 ignores EnableIPv4 false on bridge without EnableIPv6",
			version: "1.47",
			req: dockerNetwork.CreateRequest{
				Name:       "old-api-v4",
				EnableIPv4: new(false),
			},
		},
		{
			name:    "driver option com.docker.network.enable_ipv4=false disables IPv4",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "opt-disable-v4",
				EnableIPv6: new(true),
				Options:    map[string]string{"com.docker.network.enable_ipv4": "false"},
			},
			wantSubnets:     []string{"fd12:3456:789a:bcde::/64"},
			wantAllocCalled: true,
		},
		{
			name:    "top-level EnableIPv4 overrides com.docker.network.enable_ipv4 option",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:       "override-opt",
				EnableIPv4: new(true),
				EnableIPv6: new(true),
				Options:    map[string]string{"com.docker.network.enable_ipv4": "false"},
			},
			wantIPv6Enabled: true,
		},
		{
			name:    "invalid com.docker.network.enable_ipv4 option returns 400",
			version: "1.48",
			req: dockerNetwork.CreateRequest{
				Name:    "bad-opt",
				Options: map[string]string{"com.docker.network.enable_ipv4": "notabool"},
			},
			wantStatus: http.StatusBadRequest,
			wantErr:    `driver-opt "com.docker.network.enable_ipv4" is not a valid bool`,
		},
		{
			name:    "API < 1.48 still honors com.docker.network.enable_ipv4 driver option",
			version: "1.47",
			req: dockerNetwork.CreateRequest{
				Name:       "old-api-opt",
				EnableIPv4: new(true),
				EnableIPv6: new(true),
				Options:    map[string]string{"com.docker.network.enable_ipv4": "false"},
			},
			wantSubnets:     []string{"fd12:3456:789a:bcde::/64"},
			wantAllocCalled: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			allocCalled := false
			allocFn := func() (nettypes.Subnet, error) {
				allocCalled = true
				return stubV6, nil
			}
			origOptCount := len(tc.req.Options)

			got, warning, status, err := buildNetworkFromCreateRequest(newReq(tc.version), tc.req, allocFn)
			assert.Len(t, tc.req.Options, origOptCount)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Equal(t, tc.wantStatus, status)
				assert.EqualError(t, err, tc.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.wantWarning, warning)
			assert.Equal(t, tc.wantIPv6Enabled, got.IPv6Enabled)
			assert.Equal(t, tc.wantAllocCalled, allocCalled)
			assert.NotContains(t, got.Options, "com.docker.network.enable_ipv4")
			if tc.wantIPAMDriver != "" {
				assert.Equal(t, tc.wantIPAMDriver, got.IPAMOptions[nettypes.Driver])
			} else {
				assert.Empty(t, got.IPAMOptions)
			}

			gotSubnets := make([]string, len(got.Subnets))
			for i, s := range got.Subnets {
				gotSubnets[i] = s.Subnet.String()
			}
			if len(tc.wantSubnets) == 0 {
				assert.Empty(t, gotSubnets)
			} else {
				assert.Equal(t, tc.wantSubnets, gotSubnets)
			}
		})
	}
}

func TestAllocateFreeIPv6Subnet(t *testing.T) {
	_, existing, err := net.ParseCIDR("fd00:1234::/64")
	require.NoError(t, err)

	sub, err := allocateFreeIPv6Subnet([]*net.IPNet{existing})
	require.NoError(t, err)

	assert.True(t, netutil.IsIPv6(sub.Subnet.IP))
	ones, bits := sub.Subnet.Mask.Size()
	assert.Equal(t, 64, ones)
	assert.Equal(t, 128, bits)
	assert.Equal(t, byte(0xfd), sub.Subnet.IP[0])
	assert.False(t, subnetsIntersect(&sub.Subnet.IPNet, []*net.IPNet{existing}))

	// Exhaustive collision with the entire fd00::/8 ULA block must return an error.
	_, allULA, err := net.ParseCIDR("fd00::/8")
	require.NoError(t, err)
	_, err = allocateFreeIPv6Subnet([]*net.IPNet{allULA})
	require.Error(t, err)
}
