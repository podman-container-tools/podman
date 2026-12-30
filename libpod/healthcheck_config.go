//go:build !remote && (linux || freebsd)

package libpod

import (
	"errors"
	"time"

	"go.podman.io/image/v5/manifest"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/specgenutil"
)

type HealthCheckConfig struct {
	*manifest.Schema2HealthConfig
}

type StartupHealthCheckConfig struct {
	*define.StartupHealthCheck
}

type IHealthCheckConfig interface {
	SetTo(config *ContainerConfig)
	IsStartup() bool
	IsNil() bool
	IsTimeChanged(oldInterval time.Duration) bool
	GetInterval() time.Duration
	// GetCurrentConfig returns the configuration and, for a startup
	// healthcheck, the required number of successes. The configuration is
	// nil if the healthcheck is not configured, and must not be modified.
	GetCurrentConfig() (*manifest.Schema2HealthConfig, int)
	IsHealthCheckCommandSet(updateHealthCheckConfig define.UpdateHealthCheckConfig) bool
}

func (h *HealthCheckConfig) SetTo(config *ContainerConfig) {
	config.HealthCheckConfig = h.Schema2HealthConfig
}

func (h *StartupHealthCheckConfig) SetTo(config *ContainerConfig) {
	config.StartupHealthCheckConfig = h.StartupHealthCheck
}

func (h *HealthCheckConfig) IsNil() bool {
	return h.Schema2HealthConfig == nil
}

func (h *StartupHealthCheckConfig) IsNil() bool {
	return h.StartupHealthCheck == nil
}

func (h *HealthCheckConfig) IsStartup() bool {
	return false
}

func (h *StartupHealthCheckConfig) IsStartup() bool {
	return true
}

func (h *HealthCheckConfig) IsTimeChanged(oldInterval time.Duration) bool {
	return h.Interval != oldInterval
}

func (h *StartupHealthCheckConfig) IsTimeChanged(oldInterval time.Duration) bool {
	return h.Interval != oldInterval
}

func (h *HealthCheckConfig) GetInterval() time.Duration {
	return h.Interval
}

func (h *StartupHealthCheckConfig) GetInterval() time.Duration {
	return h.Interval
}

func (h *HealthCheckConfig) GetCurrentConfig() (*manifest.Schema2HealthConfig, int) {
	return h.Schema2HealthConfig, 0
}

func (h *StartupHealthCheckConfig) GetCurrentConfig() (*manifest.Schema2HealthConfig, int) {
	if h.StartupHealthCheck == nil {
		return nil, 0
	}
	return &h.Schema2HealthConfig, h.Successes
}

func (h *HealthCheckConfig) IsHealthCheckCommandSet(updateHealthCheckConfig define.UpdateHealthCheckConfig) bool {
	return updateHealthCheckConfig.IsHealthCheckCommandSet(h.Schema2HealthConfig)
}

func (h *StartupHealthCheckConfig) IsHealthCheckCommandSet(updateHealthCheckConfig define.UpdateHealthCheckConfig) bool {
	return updateHealthCheckConfig.IsStartupHealthCheckCommandSet(h.StartupHealthCheck)
}

// GetNewHealthCheckConfig returns the updated healthcheck configuration without sharing storage with original.
func GetNewHealthCheckConfig(original IHealthCheckConfig, update define.UpdateHealthCheckConfig) (IHealthCheckConfig, bool, error) {
	if original.IsHealthCheckCommandSet(update) {
		return nil, false, errors.New("healthcheck command is not set")
	}

	startup := original.IsStartup()
	cmd, interval := update.HealthCmd, update.HealthInterval
	retries, timeout, startPeriod := update.HealthRetries, update.HealthTimeout, update.HealthStartPeriod
	var success *uint
	if startup {
		cmd, interval = update.HealthStartupCmd, update.HealthStartupInterval
		retries, timeout = update.HealthStartupRetries, update.HealthStartupTimeout
		startPeriod, success = nil, update.HealthStartupSuccess
	}
	otherChanged := interval != nil || retries != nil || timeout != nil || startPeriod != nil || success != nil
	changed := cmd != nil || otherChanged
	if update.NoHealthCheck != nil && *update.NoHealthCheck {
		if changed {
			return nil, false, errors.New("cannot specify both --no-healthcheck and other HealthCheck flags")
		}
		if startup {
			return &StartupHealthCheckConfig{}, true, nil
		}
		return &HealthCheckConfig{Schema2HealthConfig: &manifest.Schema2HealthConfig{Test: []string{define.HealthConfigTestNone}}}, true, nil
	}
	current, successes := original.GetCurrentConfig()
	if current == nil && !changed {
		if startup {
			return &StartupHealthCheckConfig{}, false, nil
		}
		return &HealthCheckConfig{}, false, nil
	}

	var base manifest.Schema2HealthConfig
	if current != nil {
		base = *current
	}
	next, err := specgenutil.UpdateHealthCheck(base, cmd, interval, retries, timeout, startPeriod, startup)
	if err != nil {
		return nil, false, err
	}
	hasCommand := healthCheckTestHasCommand(next.Test)
	if startup && current == nil && !hasCommand && !otherChanged {
		return &StartupHealthCheckConfig{}, false, nil
	}

	// Fill defaults when first configuring a healthcheck that has no command (absent, NONE or empty) so explicit zero values are preserved if a command is added later.
	if !healthCheckTestHasCommand(base.Test) && base.Timeout == 0 && (hasCommand || otherChanged) {
		if interval == nil && next.Interval == 0 {
			next.Interval, err = time.ParseDuration(define.DefaultHealthCheckInterval)
			if err != nil {
				return nil, false, err
			}
		}
		if timeout == nil {
			next.Timeout, err = time.ParseDuration(define.DefaultHealthCheckTimeout)
			if err != nil {
				return nil, false, err
			}
		}
		if !startup && retries == nil && next.Retries == 0 {
			next.Retries = int(define.DefaultHealthCheckRetries)
		}
	}
	if startup {
		if success != nil {
			successes = int(*success)
		}
		return &StartupHealthCheckConfig{StartupHealthCheck: &define.StartupHealthCheck{
			Schema2HealthConfig: *next,
			Successes:           successes,
		}}, changed, nil
	}
	return &HealthCheckConfig{Schema2HealthConfig: next}, changed, nil
}
