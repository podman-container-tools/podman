package shim

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	gvproxy "github.com/containers/gvisor-tap-vsock/pkg/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	machineDefine "go.podman.io/podman/v6/pkg/machine/define"
	"go.podman.io/podman/v6/pkg/machine/ignition"
	"go.podman.io/podman/v6/pkg/machine/vmconfigs"
)

// fakeProvider implements vmconfigs.VMProvider for recovery tests. When
// recoverErr is set it also implements vmconfigs.APIForwardingRecoverer.
type fakeProvider struct {
	state     machineDefine.Status
	stateErr  error
	recoverFn func(mc *vmconfigs.MachineConfig) error
	recovered []*vmconfigs.MachineConfig
}

func (f *fakeProvider) CreateVM(_ machineDefine.CreateVMOpts, _ *vmconfigs.MachineConfig, _ *ignition.IgnitionBuilder) error {
	return nil
}

func (f *fakeProvider) PrepareIgnition(_ *vmconfigs.MachineConfig, _ *ignition.IgnitionBuilder) (*ignition.ReadyUnitOpts, error) {
	return nil, nil
}
func (f *fakeProvider) Exists(_ string) (bool, error) { return false, nil }
func (f *fakeProvider) MountType() vmconfigs.VolumeMountType {
	return vmconfigs.VirtIOFS
}

func (f *fakeProvider) MountVolumesToVM(_ *vmconfigs.MachineConfig, _ bool) error {
	return nil
}

func (f *fakeProvider) Remove(_ *vmconfigs.MachineConfig) ([]string, func() error, error) {
	return nil, nil, nil
}

func (f *fakeProvider) RemoveAndCleanMachines(_ *machineDefine.MachineDirs) error {
	return nil
}

func (f *fakeProvider) SetProviderAttrs(_ *vmconfigs.MachineConfig, _ machineDefine.SetOptions) error {
	return nil
}

func (f *fakeProvider) StartNetworking(_ *vmconfigs.MachineConfig, _ *gvproxy.GvproxyCommand) error {
	return nil
}

func (f *fakeProvider) PostStartNetworking(_ *vmconfigs.MachineConfig, _ bool) error {
	return nil
}

func (f *fakeProvider) StartVM(_ *vmconfigs.MachineConfig) (func() error, func() error, error) {
	return nil, nil, nil
}

func (f *fakeProvider) State(_ *vmconfigs.MachineConfig, _ bool) (machineDefine.Status, error) {
	return f.state, f.stateErr
}
func (f *fakeProvider) StopVM(_ *vmconfigs.MachineConfig, _ bool) error { return nil }
func (f *fakeProvider) StopHostNetworking(_ *vmconfigs.MachineConfig, _ machineDefine.VMType) error {
	return nil
}
func (f *fakeProvider) VMType() machineDefine.VMType { return machineDefine.WSLVirt }
func (f *fakeProvider) UserModeNetworkEnabled(_ *vmconfigs.MachineConfig) bool {
	return false
}
func (f *fakeProvider) UseProviderNetworkSetup() bool { return false }
func (f *fakeProvider) RequireExclusiveActive() bool  { return false }
func (f *fakeProvider) UpdateSSHPort(_ *vmconfigs.MachineConfig, _ int) error {
	return nil
}

func (f *fakeProvider) GetRosetta(_ *vmconfigs.MachineConfig) (bool, error) {
	return false, nil
}

// RecoverAPIForwarding is only implemented when recoverFn is set so tests can
// exercise both recoverer and non-recoverer providers with one type.
func (f *fakeProvider) RecoverAPIForwarding(mc *vmconfigs.MachineConfig) error {
	f.recovered = append(f.recovered, mc)
	if f.recoverFn != nil {
		return f.recoverFn(mc)
	}
	return nil
}

// testMachineConfig returns a MachineConfig loaded through the production
// load path so that its per-machine lockfile is initialized.
func testMachineConfig(t *testing.T, name string) *vmconfigs.MachineConfig {
	t.Helper()
	configDir := t.TempDir()
	configJSON := fmt.Sprintf(`{"Name":%q,"Version":%d}`, name, vmconfigs.MachineConfigVersion)
	require.NoError(t, os.WriteFile(filepath.Join(configDir, name+".json"), []byte(configJSON), 0o600))
	dirFile, err := machineDefine.NewMachineFile(configDir, nil)
	require.NoError(t, err)
	dirs := &machineDefine.MachineDirs{ConfigDir: dirFile}
	mc, err := vmconfigs.LoadMachineByName(name, dirs)
	require.NoError(t, err)
	return mc
}

func machines(t *testing.T, providers map[string]*fakeProvider) map[string]knownMachineConfig {
	t.Helper()
	mcs := make(map[string]knownMachineConfig, len(providers))
	for name, p := range providers {
		mcs[name] = knownMachineConfig{Provider: p, MachineConfig: testMachineConfig(t, name)}
	}
	return mcs
}

func TestRecoverAPIForwardingNoMachines(t *testing.T) {
	assert.NoError(t, recoverAPIForwarding(map[string]knownMachineConfig{}))
}

func TestRecoverAPIForwardingRunningMachine(t *testing.T) {
	p := &fakeProvider{state: machineDefine.Running}
	err := recoverAPIForwarding(machines(t, map[string]*fakeProvider{"vm1": p}))
	require.NoError(t, err)
	require.Len(t, p.recovered, 1)
	assert.Equal(t, "vm1", p.recovered[0].Name)
}

func TestRecoverAPIForwardingSkipsStoppedMachine(t *testing.T) {
	p := &fakeProvider{state: machineDefine.Stopped}
	err := recoverAPIForwarding(machines(t, map[string]*fakeProvider{"vm1": p}))
	require.NoError(t, err)
	assert.Empty(t, p.recovered)
}

func TestRecoverAPIForwardingSkipsNonRecoverer(t *testing.T) {
	// A provider that satisfies VMProvider but not APIForwardingRecoverer
	// must be skipped without invoking recovery.
	p := &fakeProvider{state: machineDefine.Running}
	mcs := map[string]knownMachineConfig{
		"vm1": {Provider: struct{ vmconfigs.VMProvider }{p}, MachineConfig: testMachineConfig(t, "vm1")},
	}
	assert.NoError(t, recoverAPIForwarding(mcs))
	assert.Empty(t, p.recovered)
}

func TestRecoverAPIForwardingErrorDoesNotBlockOthers(t *testing.T) {
	bad := &fakeProvider{state: machineDefine.Running, recoverFn: func(*vmconfigs.MachineConfig) error {
		return errors.New("proxy failed")
	}}
	good := &fakeProvider{state: machineDefine.Running}
	err := recoverAPIForwarding(machines(t, map[string]*fakeProvider{"bad": bad, "good": good}))
	require.Error(t, err)
	assert.Len(t, bad.recovered, 1)
	assert.Len(t, good.recovered, 1)
}

func TestRecoverAPIForwardingStateErrorSkipsMachine(t *testing.T) {
	p := &fakeProvider{stateErr: errors.New("wsl not running")}
	err := recoverAPIForwarding(machines(t, map[string]*fakeProvider{"vm1": p}))
	require.NoError(t, err)
	assert.Empty(t, p.recovered)
}

func TestRecoverAPIForwardingIdempotent(t *testing.T) {
	p := &fakeProvider{state: machineDefine.Running}
	mcs := machines(t, map[string]*fakeProvider{"vm1": p})
	require.NoError(t, recoverAPIForwarding(mcs))
	require.NoError(t, recoverAPIForwarding(mcs))
	assert.Len(t, p.recovered, 2)
}

// Note: machine configs are loaded through vmconfigs.LoadMachineByName so the
// per-machine lockfile is initialized exactly as in production.
