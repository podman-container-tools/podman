//go:build !remote && (linux || freebsd)

package generate

import (
	"fmt"

	spec "github.com/opencontainers/runtime-spec/specs-go"
	"github.com/opencontainers/runtime-tools/generate"
	"github.com/sirupsen/logrus"
	"go.podman.io/common/pkg/config"
	"tags.cncf.io/container-device-interface/pkg/cdi"
)

// addDevices adds the default devices from containers.conf and the specified
// user devices to the generator. CDI devices are injected using a single CDI
// cache; all other devices are processed by DevicesFromPath.
func addDevices(g *generate.Generator, rtc *config.Config, userDevices []spec.LinuxDevice) error {
	confDevices := rtc.Containers.Devices.Get()
	devices := make([]spec.LinuxDevice, 0, len(confDevices)+len(userDevices))
	for _, device := range confDevices {
		devices = append(devices, spec.LinuxDevice{Path: device})
	}
	devices = append(devices, userDevices...)

	cdiDevices, otherDevices := splitCDIDevices(devices)
	if err := injectCDIDevices(rtc.Engine.CdiSpecDirs.Get(), g.Config, cdiDevices); err != nil {
		return err
	}
	for _, device := range otherDevices {
		if err := DevicesFromPath(g, device.Path); err != nil {
			return err
		}
	}
	return nil
}

// splitCDIDevices separates the specified devices into the names of the CDI
// devices and all other devices. The order of the devices is preserved and
// duplicate CDI device names are removed.
func splitCDIDevices(devices []spec.LinuxDevice) (cdiDevices []string, otherDevices []spec.LinuxDevice) {
	otherDevices = make([]spec.LinuxDevice, 0, len(devices))
	seenCDIDevices := make(map[string]struct{}, len(devices))
	for _, device := range devices {
		if !isCDIDevice(device.Path) {
			logrus.Debugf("Non-CDI device %v; assuming standard device", device.Path)
			otherDevices = append(otherDevices, device)
			continue
		}
		logrus.Debugf("Identified CDI device %v", device.Path)
		if _, seen := seenCDIDevices[device.Path]; seen {
			continue
		}
		seenCDIDevices[device.Path] = struct{}{}
		cdiDevices = append(cdiDevices, device.Path)
	}
	return cdiDevices, otherDevices
}

// injectCDIDevices injects the specified CDI devices into the OCI spec using
// a single CDI cache.
func injectCDIDevices(cdiSpecDirs []string, ociSpec *spec.Spec, devices []string) error {
	if len(devices) == 0 {
		return nil
	}
	registry, err := cdi.NewCache(
		cdi.WithSpecDirs(cdiSpecDirs...),
		cdi.WithAutoRefresh(false),
	)
	if err != nil {
		return fmt.Errorf("creating CDI registry: %w", err)
	}
	if err := registry.Refresh(); err != nil {
		logrus.Debugf("The following error was triggered when refreshing the CDI registry: %v", err)
	}
	if _, err := registry.InjectDevices(ociSpec, devices...); err != nil {
		return fmt.Errorf("setting up CDI devices: %w", err)
	}
	return nil
}
