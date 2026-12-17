package shim

import (
	"errors"

	"github.com/sirupsen/logrus"
	machineDefine "go.podman.io/podman/v6/pkg/machine/define"
	"go.podman.io/podman/v6/pkg/machine/provider"
	"go.podman.io/podman/v6/pkg/machine/vmconfigs"
)

// RecoverAPIForwarding restarts API forwarding for running machines whose
// forwarding process is no longer serving the machine's API endpoint. It is
// intended for use by installer helpers after an upgrade may have terminated
// forwarding processes while the VMs kept running. Machines that are not
// running, and providers without forwarding recovery support, are skipped.
// Per-machine failures are aggregated and reported without preventing
// recovery of the remaining machines, so repeated invocation is safe.
func RecoverAPIForwarding() error {
	mcs, err := getMCsOverProviders(provider.GetAll())
	if err != nil {
		return err
	}
	return recoverAPIForwarding(mcs)
}

func recoverAPIForwarding(mcs map[string]knownMachineConfig) error {
	var errs []error
	for name, mc := range mcs {
		err := recoverSingleMachine(name, mc)
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func recoverSingleMachine(name string, mc knownMachineConfig) error {
	mc.Lock()
	defer mc.Unlock()

	if err := mc.Refresh(); err != nil {
		logrus.Warnf("could not refresh machine %q during API forwarding recovery: %v", name, err)
		return nil
	}
	state, err := mc.Provider.State(mc.MachineConfig, true)
	if err != nil {
		logrus.Warnf("could not determine state of machine %q during API forwarding recovery: %v", name, err)
		return nil
	}
	if state != machineDefine.Running {
		return nil
	}
	recoverer, ok := mc.Provider.(vmconfigs.APIForwardingRecoverer)
	if !ok {
		return nil
	}
	if err := recoverer.RecoverAPIForwarding(mc.MachineConfig); err != nil {
		logrus.Warnf("could not recover API forwarding for machine %q: %v", name, err)
		return err
	}
	return nil
}
