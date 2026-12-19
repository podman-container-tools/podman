//go:build !remote && (linux || freebsd)

package autoupdate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWaitForRestart(t *testing.T) {
	t.Run("done", func(t *testing.T) {
		ch := make(chan string, 1)
		ch <- "done"
		require.NoError(t, waitForRestart(context.Background(), "foo.service", ch))
	})

	t.Run("failed job", func(t *testing.T) {
		ch := make(chan string, 1)
		ch <- "failed"
		err := waitForRestart(context.Background(), "foo.service", ch)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `received "failed"`)
	})

	t.Run("cancelled while the unit never finishes starting", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		ch := make(chan string)
		errCh := make(chan error, 1)
		go func() { errCh <- waitForRestart(ctx, "foo.service", ch) }()

		cancel()
		select {
		case err := <-errCh:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(5 * time.Second):
			t.Fatal("waitForRestart did not return after the context was cancelled")
		}
	})

	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		err := waitForRestart(ctx, "foo.service", make(chan string))
		require.Error(t, err)
		assert.True(t, errors.Is(err, context.DeadlineExceeded))
	})
}
