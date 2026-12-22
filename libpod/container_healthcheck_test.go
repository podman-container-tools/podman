//go:build !remote && (linux || freebsd)

package libpod

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

func TestUpdateHealthCheckCommand(t *testing.T) {
	for _, tc := range []struct {
		name string
		test []string
	}{
		{"exec", []string{"CMD", "printf", "%s %s", "one two", ""}},
		{"shell", []string{"CMD-SHELL", "echo", "one  two"}},
		{"raw", []string{"printf", "%s", "one two"}},
		{"nil test", nil},
		{"empty test", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := &HealthCheckConfig{Schema2HealthConfig: &manifest.Schema2HealthConfig{
				Test:    tc.test,
				Timeout: time.Second,
				Retries: 3,
			}}
			updated, changed, err := GetNewHealthCheckConfig(original, define.UpdateHealthCheckConfig{HealthTimeout: new("5s")})
			require.NoError(t, err)
			require.True(t, changed)
			var config ContainerConfig
			updated.SetTo(&config)
			require.Equal(t, tc.test, config.HealthCheckConfig.Test)
			assert.Equal(t, 5*time.Second, config.HealthCheckConfig.Timeout)

			startup := &StartupHealthCheckConfig{StartupHealthCheck: &define.StartupHealthCheck{
				Schema2HealthConfig: *original.Schema2HealthConfig,
			}}
			updated, changed, err = GetNewHealthCheckConfig(startup, define.UpdateHealthCheckConfig{HealthStartupTimeout: new("6s")})
			require.NoError(t, err)
			require.True(t, changed)
			updated.SetTo(&config)
			require.Equal(t, tc.test, config.StartupHealthCheckConfig.Test)
			assert.Equal(t, 6*time.Second, config.StartupHealthCheckConfig.Timeout)

			if len(tc.test) > 0 {
				last := len(tc.test) - 1
				want := tc.test[last]
				config.HealthCheckConfig.Test[last] = "changed regular argument"
				require.Equal(t, want, original.Test[last])
				config.StartupHealthCheckConfig.Test[last] = "changed startup argument"
				assert.Equal(t, want, startup.Test[last])
			}
		})
	}
}

func TestUpdateHealthCheckFields(t *testing.T) {
	current := manifest.Schema2HealthConfig{
		Test:          []string{"CMD", "echo", "one two"},
		Interval:      14 * time.Second,
		StartInterval: 2 * time.Second,
		StartPeriod:   19 * time.Second,
		Timeout:       4 * time.Second,
		Retries:       7,
	}
	regular := &HealthCheckConfig{Schema2HealthConfig: &current}
	startup := &StartupHealthCheckConfig{StartupHealthCheck: &define.StartupHealthCheck{
		Schema2HealthConfig: current,
		Successes:           3,
	}}
	update := define.UpdateHealthCheckConfig{
		HealthTimeout:        new("8s"),
		HealthStartupRetries: new(uint(0)),
	}

	want := current
	want.Timeout = 8 * time.Second
	updated, changed, err := GetNewHealthCheckConfig(regular, update)
	require.NoError(t, err)
	require.True(t, changed)
	var config ContainerConfig
	updated.SetTo(&config)
	assert.Equal(t, &want, config.HealthCheckConfig)

	wantStartup := *startup.StartupHealthCheck
	wantStartup.Retries = 0
	updated, changed, err = GetNewHealthCheckConfig(startup, update)
	require.NoError(t, err)
	require.True(t, changed)
	updated.SetTo(&config)
	assert.Equal(t, &wantStartup, config.StartupHealthCheckConfig)
	assert.Equal(t, 4*time.Second, regular.Timeout)
	assert.Equal(t, 7, startup.Retries)
}

func TestUpdateHealthCheckZeroRetries(t *testing.T) {
	regular := &HealthCheckConfig{Schema2HealthConfig: &manifest.Schema2HealthConfig{
		Test:    []string{"CMD", "true"},
		Timeout: time.Second,
		Retries: 0,
	}}

	_, _, err := GetNewHealthCheckConfig(regular, define.UpdateHealthCheckConfig{HealthRetries: new(uint(0))})
	assert.Error(t, err)

	updated, changed, err := GetNewHealthCheckConfig(regular, define.UpdateHealthCheckConfig{HealthTimeout: new("5s")})
	require.NoError(t, err)
	require.True(t, changed)
	var config ContainerConfig
	updated.SetTo(&config)
	assert.Zero(t, config.HealthCheckConfig.Retries)
	assert.Equal(t, 5*time.Second, config.HealthCheckConfig.Timeout)
}

func TestUpdateHealthCheckUnchanged(t *testing.T) {
	current := manifest.Schema2HealthConfig{Test: []string{"CMD", "true"}, Timeout: time.Second}
	regular := &HealthCheckConfig{Schema2HealthConfig: &current}
	startup := &StartupHealthCheckConfig{StartupHealthCheck: &define.StartupHealthCheck{Schema2HealthConfig: current}}
	var config ContainerConfig
	for _, original := range []IHealthCheckConfig{regular, startup} {
		updated, changed, err := GetNewHealthCheckConfig(original, define.UpdateHealthCheckConfig{})
		require.NoError(t, err)
		require.False(t, changed)
		updated.SetTo(&config)
	}
	config.HealthCheckConfig.Test[1] = "false"
	assert.Equal(t, "true", regular.Test[1])
	assert.Equal(t, "true", config.StartupHealthCheckConfig.Test[1])
	config.StartupHealthCheckConfig.Test[1] = "false"
	config.StartupHealthCheckConfig.Timeout = 2 * time.Second
	assert.Equal(t, "true", startup.Test[1])
	assert.Equal(t, time.Second, startup.Timeout)
}

func TestUpdateHealthCheckDefaults(t *testing.T) {
	want := &manifest.Schema2HealthConfig{
		Test:     []string{"CMD-SHELL", "true"},
		Interval: 30 * time.Second,
		Timeout:  30 * time.Second,
		Retries:  3,
	}
	for _, tc := range []struct {
		name     string
		original *manifest.Schema2HealthConfig
	}{
		{"no healthcheck", nil},
		{"disabled healthcheck", &manifest.Schema2HealthConfig{Test: []string{"NONE"}}},
		{"empty healthcheck", &manifest.Schema2HealthConfig{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := &HealthCheckConfig{Schema2HealthConfig: tc.original}
			updated, changed, err := GetNewHealthCheckConfig(original, define.UpdateHealthCheckConfig{HealthCmd: new("true")})
			require.NoError(t, err)
			require.True(t, changed)
			var config ContainerConfig
			updated.SetTo(&config)
			assert.Equal(t, want, config.HealthCheckConfig)
		})
	}
}

func TestUpdateDisabledHealthCheck(t *testing.T) {
	for _, tc := range []struct {
		name   string
		update define.UpdateHealthCheckConfig
	}{
		{"timeout", define.UpdateHealthCheckConfig{HealthTimeout: new("9s")}},
		{"disable timer", define.UpdateHealthCheckConfig{HealthInterval: new("disable")}},
		{"retries", define.UpdateHealthCheckConfig{HealthRetries: new(uint(6))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			disabled := &HealthCheckConfig{Schema2HealthConfig: &manifest.Schema2HealthConfig{Test: []string{"NONE"}}}
			staged, _, err := GetNewHealthCheckConfig(disabled, tc.update)
			require.NoError(t, err)
			cmd := new("true")
			enabled, _, err := GetNewHealthCheckConfig(staged, define.UpdateHealthCheckConfig{HealthCmd: cmd})
			require.NoError(t, err)
			together := tc.update
			together.HealthCmd = cmd
			direct, _, err := GetNewHealthCheckConfig(disabled, together)
			require.NoError(t, err)
			assert.Equal(t, direct, enabled)
		})
	}

	for _, cmd := range []string{"none", `["NONE"]`} {
		t.Run("keep zero fields on "+cmd, func(t *testing.T) {
			disabled := &HealthCheckConfig{Schema2HealthConfig: &manifest.Schema2HealthConfig{Test: []string{"NONE"}}}
			updated, changed, err := GetNewHealthCheckConfig(disabled, define.UpdateHealthCheckConfig{HealthCmd: new(cmd)})
			require.NoError(t, err)
			require.True(t, changed)
			var config ContainerConfig
			updated.SetTo(&config)
			assert.Equal(t, &manifest.Schema2HealthConfig{Test: []string{"NONE"}}, config.HealthCheckConfig)
		})
	}

	t.Run("new startup healthcheck keeps zero start period", func(t *testing.T) {
		updated, changed, err := GetNewHealthCheckConfig(&StartupHealthCheckConfig{}, define.UpdateHealthCheckConfig{
			HealthStartupCmd: new("true"),
		})
		require.NoError(t, err)
		require.True(t, changed)
		var config ContainerConfig
		updated.SetTo(&config)
		require.NotNil(t, config.StartupHealthCheckConfig)
		assert.Equal(t, []string{"CMD-SHELL", "true"}, config.StartupHealthCheckConfig.Test)
		assert.Zero(t, config.StartupHealthCheckConfig.StartPeriod)
	})

	t.Run("startup none keeps NONE test", func(t *testing.T) {
		startup := &StartupHealthCheckConfig{StartupHealthCheck: &define.StartupHealthCheck{
			Schema2HealthConfig: manifest.Schema2HealthConfig{
				Test:    []string{"CMD-SHELL", "true"},
				Timeout: 5 * time.Second,
			},
		}}
		updated, changed, err := GetNewHealthCheckConfig(startup, define.UpdateHealthCheckConfig{
			HealthStartupCmd: new("none"),
		})
		require.NoError(t, err)
		require.True(t, changed)
		var config ContainerConfig
		updated.SetTo(&config)
		require.NotNil(t, config.StartupHealthCheckConfig)
		assert.Equal(t, []string{"NONE"}, config.StartupHealthCheckConfig.Test)
		assert.Equal(t, 5*time.Second, config.StartupHealthCheckConfig.Timeout)
	})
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
