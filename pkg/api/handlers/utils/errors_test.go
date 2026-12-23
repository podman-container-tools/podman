//go:build !remote

package utils

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.podman.io/podman/v6/libpod/define"
)

func TestContainerNotFound(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"no such container", fmt.Errorf("no container with ID abc found in database: %w", define.ErrNoSuchCtr), http.StatusNotFound},
		{"removed", fmt.Errorf("container abc is not valid: %w", define.ErrCtrRemoved), http.StatusNotFound},
		{"other error", errors.New("permission denied"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			ContainerNotFound(w, "abc", tt.err)
			assert.Equal(t, tt.want, w.Code)
		})
	}
}
