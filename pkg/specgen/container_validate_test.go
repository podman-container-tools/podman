package specgen

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateSchedPolicy(t *testing.T) {
	tests := []struct {
		policy   string
		expected string
		wantErr  bool
	}{
		{"", "", false},
		{"other", "other", false},
		{"batch", "batch", false},
		{"idle", "idle", false},
		{"ext", "ext", false},
		{"EXT", "ext", false},
		{"Batch", "batch", false},
		{"fifo", "", true},
		{"bogus", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.policy, func(t *testing.T) {
			s := NewSpecGenerator("alpine", false)
			s.SchedPolicy = tt.policy
			err := s.Validate()
			if tt.wantErr {
				require.ErrorIs(t, err, ErrInvalidSpecConfig)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expected, s.SchedPolicy)
		})
	}
}
