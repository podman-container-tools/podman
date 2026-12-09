package parallel

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSetMaxThreadsZero(t *testing.T) {
	err := SetMaxThreads(0)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "non-zero")
}

func TestEnqueueSuccessAndError(t *testing.T) {
	require.NoError(t, SetMaxThreads(2))

	ch := Enqueue(context.Background(), func() error {
		return nil
	})
	err, ok := <-ch
	require.True(t, ok)
	assert.NoError(t, err)
	_, ok = <-ch
	assert.False(t, ok, "expected channel to be closed after result")

	expectedErr := errors.New("job failed")
	ch = Enqueue(context.Background(), func() error {
		return expectedErr
	})
	err, ok = <-ch
	require.True(t, ok)
	assert.ErrorIs(t, err, expectedErr)
	_, ok = <-ch
	assert.False(t, ok, "expected channel to be closed after error")
}

func TestEnqueueCancelledContext(t *testing.T) {
	require.NoError(t, SetMaxThreads(1))

	started := make(chan struct{})
	release := make(chan struct{})
	holderCh := Enqueue(context.Background(), func() error {
		close(started)
		<-release
		return nil
	})
	<-started

	ctx, cancel := context.WithCancel(context.Background())
	var ran atomic.Bool
	blockedCh := Enqueue(ctx, func() error {
		ran.Store(true)
		return nil
	})
	cancel()

	err, ok := <-blockedCh
	require.True(t, ok)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.False(t, ran.Load(), "cancelled job should not have executed")
	_, ok = <-blockedCh
	assert.False(t, ok, "expected channel to be closed on context cancellation")

	close(release)
	assert.NoError(t, <-holderCh)
}
