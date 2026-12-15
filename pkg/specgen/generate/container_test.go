//go:build !remote && (linux || freebsd)

package generate

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
	"go.podman.io/podman/v6/libpod/define"
	"go.podman.io/podman/v6/pkg/specgen"
)

func TestParseImageEnvs(t *testing.T) {
	tests := []struct {
		name      string
		imageEnvs []string
		want      map[string]string
		wantErr   bool
	}{
		{
			name: "no env",
			want: map[string]string{},
		},
		{
			name:      "single env",
			imageEnvs: []string{"TEST=1"},
			want: map[string]string{
				"TEST": "1",
			},
		},
		{
			name:      "multiple envs",
			imageEnvs: []string{"TEST=1", "ABC=b", "PATH=/bin"},
			want: map[string]string{
				"TEST": "1",
				"ABC":  "b",
				"PATH": "/bin",
			},
		},
		{
			name:      "invalid env without value",
			imageEnvs: []string{"HOST"},
			wantErr:   true,
		},
		{
			name:      "invalid env asterisk",
			imageEnvs: []string{"*"},
			wantErr:   true,
		},
		{
			name:      "invalid env no key",
			imageEnvs: []string{"=123"},
			wantErr:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseImageEnvs(tt.imageEnvs)
			if tt.wantErr {
				require.Error(t, err)
				return
			}

			assert.Equal(t, tt.want, got)
		})
	}
}

func logSpec(driver string, opts map[string]string) specgen.SpecGenerator {
	s := specgen.SpecGenerator{}
	if driver != "" || opts != nil {
		s.LogConfiguration = &specgen.LogConfig{Driver: driver, Options: opts}
	}
	return s
}

func TestApplyContainersConfLogging(t *testing.T) {
	syslogConf := config.ContainersConfig{
		LogDriver:      define.SyslogLogging,
		LogPath:        "/var/log/containers",
		LogTag:         "{{.Name}}",
		SyslogAddress:  "udp://127.0.0.1:514",
		SyslogFacility: "local0",
	}

	tests := []struct {
		name       string
		conf       config.ContainersConfig
		spec       specgen.SpecGenerator
		wantDriver string
		wantPath   string
		wantOpts   map[string]string
	}{
		{
			name:       "syslog defaults from containers.conf",
			conf:       syslogConf,
			wantDriver: define.SyslogLogging,
			wantOpts: map[string]string{
				"tag":             "{{.Name}}",
				"syslog-address":  "udp://127.0.0.1:514",
				"syslog-facility": "local0",
			},
		},
		{
			name:       "explicit syslog-facility overrides the configured default",
			conf:       syslogConf,
			spec:       logSpec("", map[string]string{"syslog-facility": "local1"}),
			wantDriver: define.SyslogLogging,
			wantOpts: map[string]string{
				"tag":             "{{.Name}}",
				"syslog-address":  "udp://127.0.0.1:514",
				"syslog-facility": "local1",
			},
		},
		{
			name:       "explicit journald driver does not receive syslog defaults",
			conf:       syslogConf,
			spec:       logSpec(define.JournaldLogging, nil),
			wantDriver: define.JournaldLogging,
			wantPath:   "/var/log/containers",
			wantOpts: map[string]string{
				"tag": "{{.Name}}",
			},
		},
		{
			name: "empty syslog settings leave the driver defaults unset",
			conf: config.ContainersConfig{
				LogDriver: define.SyslogLogging,
				LogTag:    "{{.Name}}",
				LogPath:   "/var/log/containers",
			},
			wantDriver: define.SyslogLogging,
			wantOpts: map[string]string{
				"tag": "{{.Name}}",
			},
		},
		{
			name: "only a non-empty syslog setting is applied",
			conf: config.ContainersConfig{
				LogDriver:     define.SyslogLogging,
				SyslogAddress: "udp://127.0.0.1:514",
			},
			wantDriver: define.SyslogLogging,
			wantOpts: map[string]string{
				"syslog-address": "udp://127.0.0.1:514",
			},
		},
		{
			name: "explicit tag and syslog-address are kept",
			conf: syslogConf,
			spec: logSpec("", map[string]string{
				"tag":            "harbor",
				"syslog-address": "tcp://loghost.example.com:514",
			}),
			wantDriver: define.SyslogLogging,
			wantOpts: map[string]string{
				"tag":             "harbor",
				"syslog-address":  "tcp://loghost.example.com:514",
				"syslog-facility": "local0",
			},
		},
		{
			name:       "explicit empty syslog-address is kept",
			conf:       syslogConf,
			spec:       logSpec("", map[string]string{"syslog-address": ""}),
			wantDriver: define.SyslogLogging,
			wantOpts: map[string]string{
				"tag":             "{{.Name}}",
				"syslog-address":  "",
				"syslog-facility": "local0",
			},
		},
		{
			name:       "explicit syslog option differs only by case",
			conf:       syslogConf,
			spec:       logSpec("", map[string]string{"SYSLOG-FACILITY": "local1"}),
			wantDriver: define.SyslogLogging,
			wantOpts: map[string]string{
				"tag":             "{{.Name}}",
				"syslog-address":  "udp://127.0.0.1:514",
				"SYSLOG-FACILITY": "local1",
			},
		},
		{
			name: "explicit syslog driver uses syslog defaults from another configured driver",
			conf: config.ContainersConfig{
				LogDriver:      "k8s-file",
				LogPath:        "/var/log/containers",
				LogTag:         "{{.Name}}",
				SyslogAddress:  "udp://127.0.0.1:514",
				SyslogFacility: "local0",
			},
			spec:       logSpec(define.SyslogLogging, nil),
			wantDriver: define.SyslogLogging,
			wantOpts: map[string]string{
				"tag":             "{{.Name}}",
				"syslog-address":  "udp://127.0.0.1:514",
				"syslog-facility": "local0",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.spec
			applyContainersConfLogging(&s, &tt.conf)
			require.NotNil(t, s.LogConfiguration)
			assert.Equal(t, tt.wantDriver, s.LogConfiguration.Driver)
			assert.Equal(t, tt.wantPath, s.LogConfiguration.Path)
			assert.Equal(t, tt.wantOpts, s.LogConfiguration.Options)
		})
	}
}
