//go:build !remote && (linux || freebsd)

package libpod

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	manifest "go.podman.io/image/v5/manifest"
	"go.podman.io/podman/v6/libpod/define"
)

func TestHasHealthCheckCases(t *testing.T) {
	ctr := &Container{config: &ContainerConfig{}}

	// nil HealthCheckConfig -> false
	ctr.config.HealthCheckConfig = nil
	assert.False(t, ctr.HasHealthCheck(), "nil HealthCheckConfig should not be considered a healthcheck")

	// Test == nil -> false
	ctr.config.HealthCheckConfig = &manifest.Schema2HealthConfig{Test: nil}
	assert.False(t, ctr.HasHealthCheck(), "nil Test slice should not be considered a healthcheck")

	// empty slice -> false
	ctr.config.HealthCheckConfig = &manifest.Schema2HealthConfig{Test: []string{}}
	assert.False(t, ctr.HasHealthCheck(), "empty Test slice should not be considered a healthcheck")

	// NONE sentinel -> false (case-insensitive)
	ctr.config.HealthCheckConfig = &manifest.Schema2HealthConfig{Test: []string{"NONE"}}
	assert.False(t, ctr.HasHealthCheck(), "[\"NONE\"] sentinel should not be considered a healthcheck")
	ctr.config.HealthCheckConfig = &manifest.Schema2HealthConfig{Test: []string{"none"}}
	assert.False(t, ctr.HasHealthCheck(), "[\"none\"] sentinel should not be considered a healthcheck")

	// valid CMD form -> true
	ctr.config.HealthCheckConfig = &manifest.Schema2HealthConfig{Test: []string{"CMD-SHELL", "echo hi"}}
	assert.True(t, ctr.HasHealthCheck(), "non-empty Test with command should be considered a healthcheck")
}

func TestHealthCheckStatusChanged(t *testing.T) {
	checks := []struct {
		name     string
		previous define.HealthCheckResults
		current  define.HealthCheckResults
		want     bool
	}{
		{
			name:     "first result after start",
			previous: define.HealthCheckResults{Status: define.HealthCheckStarting},
			current:  define.HealthCheckResults{Status: define.HealthCheckStarting, Log: []define.HealthCheckLog{{ExitCode: 1}}},
			want:     true,
		},
		{
			name:     "repeated starting result",
			previous: define.HealthCheckResults{Status: define.HealthCheckStarting, Log: []define.HealthCheckLog{{ExitCode: 1}}},
			current:  define.HealthCheckResults{Status: define.HealthCheckStarting, Log: []define.HealthCheckLog{{ExitCode: 1}, {ExitCode: 1}}},
			want:     false,
		},
		{
			name:     "starting to unhealthy",
			previous: define.HealthCheckResults{Status: define.HealthCheckStarting, Log: []define.HealthCheckLog{{ExitCode: 1}}},
			current:  define.HealthCheckResults{Status: define.HealthCheckUnhealthy, Log: []define.HealthCheckLog{{ExitCode: 1}, {ExitCode: 1}}},
			want:     true,
		},
		{
			name:     "repeated unhealthy result",
			previous: define.HealthCheckResults{Status: define.HealthCheckUnhealthy, Log: []define.HealthCheckLog{{ExitCode: 1}}},
			current:  define.HealthCheckResults{Status: define.HealthCheckUnhealthy, Log: []define.HealthCheckLog{{ExitCode: 1}, {ExitCode: 1}}},
			want:     false,
		},
		{
			name:     "unhealthy to healthy",
			previous: define.HealthCheckResults{Status: define.HealthCheckUnhealthy, Log: []define.HealthCheckLog{{ExitCode: 1}}},
			current:  define.HealthCheckResults{Status: define.HealthCheckHealthy, Log: []define.HealthCheckLog{{ExitCode: 1}, {ExitCode: 0}}},
			want:     true,
		},
		{
			name:     "first result after reset",
			previous: define.HealthCheckResults{Status: define.HealthCheckReset},
			current:  define.HealthCheckResults{Status: define.HealthCheckStarting, Log: []define.HealthCheckLog{{ExitCode: 1}}},
			want:     true,
		},
		{
			// unpause sets the status to reset but keeps the log and failing streak
			name:     "first healthy result after unpause",
			previous: define.HealthCheckResults{Status: define.HealthCheckReset, Log: []define.HealthCheckLog{{ExitCode: 0}}},
			current:  define.HealthCheckResults{Status: define.HealthCheckHealthy, Log: []define.HealthCheckLog{{ExitCode: 0}, {ExitCode: 0}}},
			want:     true,
		},
		{
			// below the retry threshold the status stays reset, so there is no change
			name:     "failing result after unpause below retries",
			previous: define.HealthCheckResults{Status: define.HealthCheckReset, Log: []define.HealthCheckLog{{ExitCode: 0}}},
			current:  define.HealthCheckResults{Status: define.HealthCheckReset, Log: []define.HealthCheckLog{{ExitCode: 0}, {ExitCode: 1}}},
			want:     false,
		},
		{
			name:     "repeated result with preserved log after unpause",
			previous: define.HealthCheckResults{Status: define.HealthCheckHealthy, Log: []define.HealthCheckLog{{ExitCode: 0}, {ExitCode: 0}}},
			current:  define.HealthCheckResults{Status: define.HealthCheckHealthy, Log: []define.HealthCheckLog{{ExitCode: 0}, {ExitCode: 0}, {ExitCode: 0}}},
			want:     false,
		},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			assert.Equal(t, check.want, healthCheckStatusChanged(check.previous, check.current))
		})
	}
}

func TestHealthCheckTimeout(t *testing.T) {
	checks := []struct {
		name      string
		hc        *manifest.Schema2HealthConfig
		startupHC *define.StartupHealthCheck
		isStartup bool
		want      time.Duration
	}{
		{
			name:      "regular check uses regular timeout",
			hc:        &manifest.Schema2HealthConfig{Timeout: 2 * time.Second},
			startupHC: &define.StartupHealthCheck{Schema2HealthConfig: manifest.Schema2HealthConfig{Timeout: 5 * time.Second}},
			isStartup: false,
			want:      2 * time.Second,
		},
		{
			name:      "startup check uses longer startup timeout",
			hc:        &manifest.Schema2HealthConfig{Timeout: 2 * time.Second},
			startupHC: &define.StartupHealthCheck{Schema2HealthConfig: manifest.Schema2HealthConfig{Timeout: 5 * time.Second}},
			isStartup: true,
			want:      5 * time.Second,
		},
		{
			name:      "startup check uses shorter startup timeout",
			hc:        &manifest.Schema2HealthConfig{Timeout: 10 * time.Second},
			startupHC: &define.StartupHealthCheck{Schema2HealthConfig: manifest.Schema2HealthConfig{Timeout: 1 * time.Second}},
			isStartup: true,
			want:      1 * time.Second,
		},
		{
			name:      "startup check falls back to regular timeout when unset",
			hc:        &manifest.Schema2HealthConfig{Timeout: 30 * time.Second},
			startupHC: &define.StartupHealthCheck{},
			isStartup: true,
			want:      30 * time.Second,
		},
		{
			name:      "startup check falls back to regular timeout when startup config is nil",
			hc:        &manifest.Schema2HealthConfig{Timeout: 30 * time.Second},
			startupHC: nil,
			isStartup: true,
			want:      30 * time.Second,
		},
	}
	for _, check := range checks {
		t.Run(check.name, func(t *testing.T) {
			ctr := &Container{config: &ContainerConfig{}}
			ctr.config.HealthCheckConfig = check.hc
			ctr.config.StartupHealthCheckConfig = check.startupHC
			assert.Equal(t, check.want, ctr.healthCheckTimeout(check.isStartup))
		})
	}
}
