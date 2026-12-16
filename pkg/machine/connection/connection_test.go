//go:build amd64 || arm64

package connection

import (
	"encoding/json"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.podman.io/common/pkg/config"
)

func Test_makeSSHURL(t *testing.T) {
	var (
		host     = "foobar"
		path     = "/path/to/socket"
		rc       = "ssh"
		username = "core"
	)
	type args struct {
		host     string
		path     string
		port     string
		userName string
	}
	tests := []struct {
		name string
		args args
		want *url.URL
	}{
		{
			name: "Good no port",
			args: args{
				host:     host,
				path:     path,
				port:     "",
				userName: username,
			},
			want: &url.URL{
				Scheme: rc,
				User:   url.User(username),
				Host:   host,
				Path:   path,
			},
		},
		{
			name: "Good with port",
			args: args{
				host:     host,
				path:     path,
				port:     "222",
				userName: username,
			},
			want: &url.URL{
				Scheme: rc,
				User:   url.User(username),
				Host:   net.JoinHostPort(host, "222"),
				Path:   path,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := makeSSHURL(tt.args.host, tt.args.path, tt.args.port, tt.args.userName)
			assert.Equal(t, tt.want, got, "URL matches")
		})
	}
}

func TestRemoveConnections(t *testing.T) {
	dst := config.Destination{URI: "ssh://core@127.0.0.1:1234/run/podman/podman.sock", IsMachine: true}
	tests := []struct {
		name            string
		connections     []string
		defaultConn     string
		remove          []string
		wantConnections []string
		wantDefault     string
	}{
		{
			name:            "machine without system connections",
			connections:     []string{"other"},
			defaultConn:     "other",
			remove:          []string{"ign", "ign-root"},
			wantConnections: []string{"other"},
			wantDefault:     "other",
		},
		{
			name:            "default points at a connection that is already gone",
			connections:     nil,
			defaultConn:     "ign",
			remove:          []string{"ign", "ign-root"},
			wantConnections: nil,
			wantDefault:     "",
		},
		{
			name:            "only one of the machine connections exists",
			connections:     []string{"test", "other"},
			defaultConn:     "test",
			remove:          []string{"test", "test-root"},
			wantConnections: []string{"other"},
			wantDefault:     "other",
		},
		{
			name:            "default is kept when another machine is removed",
			connections:     []string{"m2", "m2-root", "m3", "m3-root", "podman-machine-default", "podman-machine-default-root"},
			defaultConn:     "m2",
			remove:          []string{"m3", "m3-root"},
			wantConnections: []string{"m2", "m2-root", "podman-machine-default", "podman-machine-default-root"},
			wantDefault:     "m2",
		},
		{
			name:            "default moves to podman-machine-default",
			connections:     []string{"test", "test-root", "podman-machine-default", "podman-machine-default-root"},
			defaultConn:     "test",
			remove:          []string{"test", "test-root"},
			wantConnections: []string{"podman-machine-default", "podman-machine-default-root"},
			wantDefault:     "podman-machine-default",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "podman-connections.json")
			t.Setenv("PODMAN_CONNECTIONS_CONF", path)

			conf := config.ConnectionsFile{}
			conf.Connection.Default = tt.defaultConn
			conf.Connection.Connections = map[string]config.Destination{}
			for _, name := range tt.connections {
				conf.Connection.Connections[name] = dst
			}
			b, err := json.Marshal(conf)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(path, b, 0o600))

			err = RemoveConnections(map[string]bool{"podman-machine-default": false}, tt.remove...)
			require.NoError(t, err)

			b, err = os.ReadFile(path)
			require.NoError(t, err)
			got := config.ConnectionsFile{}
			require.NoError(t, json.Unmarshal(b, &got))
			names := make([]string, 0, len(got.Connection.Connections))
			for name := range got.Connection.Connections {
				names = append(names, name)
			}
			assert.ElementsMatch(t, tt.wantConnections, names)
			assert.Equal(t, tt.wantDefault, got.Connection.Default)
		})
	}
}
