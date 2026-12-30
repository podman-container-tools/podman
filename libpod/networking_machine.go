//go:build !remote && (linux || freebsd)

package libpod

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sirupsen/logrus"
	"go.podman.io/common/libnetwork/types"
	"go.podman.io/common/pkg/machine"
)

const machineGvproxyEndpoint = "gateway.containers.internal"

// machineExpose is the struct for the gvproxy port forwarding api send via json
type machineExpose struct {
	// Local is the local address on the vm host, format is ip:port
	Local string `json:"local"`
	// Remote is used to specify the vm ip:port
	Remote string `json:"remote,omitempty"`
	// Protocol to forward, tcp or udp
	Protocol string `json:"protocol"`
}

func requestMachinePorts(expose bool, ports []types.PortMapping) error {
	client := &http.Client{
		Transport: &http.Transport{
			// make sure to not set a proxy here so explicitly ignore the proxy
			// since we want to talk directly to gvproxy
			// https://github.com/containers/podman/issues/13628
			Proxy:                 nil,
			MaxIdleConns:          50,
			IdleConnTimeout:       30 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
	}
	url := "http://" + machineGvproxyEndpoint + "/services/forwarder/"
	return forwardPorts(context.Background(), client, url, expose, machinePorts(ports))
}

// machinePorts returns one entry per host port and protocol, gvproxy has no notion of port ranges.
func machinePorts(ports []types.PortMapping) []machineExpose {
	var result []machineExpose
	for _, port := range ports {
		for protocol := range strings.SplitSeq(port.Protocol, ",") {
			for i := uint16(0); i < port.Range; i++ {
				result = append(result, machineExpose{
					Local: net.JoinHostPort(port.HostIP, strconv.FormatInt(int64(port.HostPort+i), 10)),
					// only set the remote port, the ip will automatically be set by gvproxy
					Remote:   ":" + strconv.FormatInt(int64(port.HostPort+i), 10),
					Protocol: protocol,
				})
			}
		}
	}
	return result
}

// forwardPorts exposes or unexposes the given ports.
// Expose stops at the first error and frees the ports which were already exposed.
// Unexpose tries all ports even if gvproxy rejects some of them, otherwise they stay blocked on the host.
func forwardPorts(ctx context.Context, client *http.Client, url string, expose bool, ports []machineExpose) error {
	action := "unexpose"
	if expose {
		action = "expose"
	}
	var errs []error
	for i, port := range ports {
		if !expose {
			port.Remote = ""
		}
		err := makeMachineRequest(ctx, client, url+action, port)
		if err == nil {
			continue
		}
		if expose {
			if cerr := forwardPorts(ctx, client, url, false, ports[:i]); cerr != nil {
				logrus.Errorf("failed to free gvproxy machine ports: %v", cerr)
			}
			return err
		}
		errs = append(errs, err)
		// gvproxy cannot be reached, the other ports would fail the same way
		if _, ok := errors.AsType[*neturl.Error](err); ok {
			break
		}
	}
	return errors.Join(errs...)
}

func makeMachineRequest(ctx context.Context, client *http.Client, url string, port machineExpose) error {
	body, err := json.Marshal(port)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Add("Accept", "application/json")
	req.Header.Add("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return annotateGvproxyResponseError(resp.Body, port)
	}
	return nil
}

func annotateGvproxyResponseError(r io.Reader, port machineExpose) error {
	b, err := io.ReadAll(r)
	if err == nil && len(b) > 0 {
		body := string(b)
		// gvproxy runs unprivileged on the host and binds the published port
		// there, not inside the VM. On macOS, binding a privileged port
		// (< 1024) to a specific IP address is rejected for a normal user even
		// though binding to all interfaces is allowed, so give a more
		// actionable error in that case instead of the raw gvproxy message.
		// See https://github.com/containers/podman/issues/28009
		if host, portStr, perr := net.SplitHostPort(port.Local); perr == nil && strings.Contains(body, "permission denied") {
			if p, cerr := strconv.Atoi(portStr); cerr == nil && p < 1024 && !unspecifiedHostIP(host) {
				return fmt.Errorf("cannot bind port %s: %q: with podman machine the published port is bound on the host by gvproxy, which runs unprivileged; macOS does not permit binding a privileged port (< 1024) to a specific IP address as a normal user. Publish the port without a host IP to bind all interfaces, or use a port >= 1024", port.Local, body)
			}
		}
		return fmt.Errorf("something went wrong with the request: %q", body)
	}
	return errors.New("something went wrong with the request, could not read response")
}

// unspecifiedHostIP reports whether the host part of a published port maps to
// "all interfaces": an empty host or the unspecified address (0.0.0.0 / ::).
func unspecifiedHostIP(host string) bool {
	if host == "" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsUnspecified()
}

// exposeMachinePorts exposes the ports for podman machine via gvproxy
func (r *Runtime) exposeMachinePorts(ports []types.PortMapping) error {
	if !machine.IsGvProxyBased() {
		return nil
	}
	return requestMachinePorts(true, ports)
}

// unexposeMachinePorts closes the ports for podman machine via gvproxy
func (r *Runtime) unexposeMachinePorts(ports []types.PortMapping) error {
	if !machine.IsGvProxyBased() {
		return nil
	}
	return requestMachinePorts(false, ports)
}
