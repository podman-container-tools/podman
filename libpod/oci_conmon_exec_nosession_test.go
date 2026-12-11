//go:build !remote

package libpod

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCRLFWriter(t *testing.T) {
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{"bare LF, as from runc or crun 1.31", []string{"a\nb\n"}, "a\r\nb\r\n"},
		{"CRLF, as from crun before 1.31", []string{"a\r\nb\r\n"}, "a\r\nb\r\n"},
		{"CR and LF in separate writes", []string{"a\r", "\nb"}, "a\r\nb"},
		{"LF at the start of a write", []string{"a", "\n"}, "a\r\n"},
		{"lone CR is kept", []string{"a\rb"}, "a\rb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			w := &crlfWriter{w: &out}
			for _, s := range tt.writes {
				n, err := w.Write([]byte(s))
				assert.NoError(t, err)
				assert.Equal(t, len(s), n)
			}
			assert.Equal(t, tt.want, out.String())
		})
	}
}
