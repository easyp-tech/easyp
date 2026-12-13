package modules

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

func TestValidateRequirementsCommitDate(t *testing.T) {
	t.Parallel()
	older := strings.Repeat("a", 40)
	newer := strings.Repeat("b", 40)
	hash := "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	clock := commitTimeClock{times: map[string]time.Time{
		"example.com/dep@" + older: time.Unix(1, 0).UTC(),
		"example.com/dep@" + newer: time.Unix(2, 0).UTC(),
	}}
	tests := []struct {
		name     string
		required string
		entry    v1.LockedModule
		wantErr  string
	}{
		{
			name:     "newer_lock_satisfies_older_commit",
			required: older,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: newer, Commit: newer, Hash: hash},
		},
		{
			name:     "newer_lock_satisfies_older_pseudo",
			required: "v0.0.0-20260829113941-" + older,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: newer, Commit: newer, Hash: hash},
		},
		{
			name:     "older_lock_rejects_newer_commit",
			required: newer,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: older, Commit: older, Hash: hash},
			wantErr:  "does not satisfy",
		},
		{
			name:     "tag_does_not_satisfy_a_different_commit",
			required: newer,
			entry:    v1.LockedModule{Source: "example.com/dep", Version: "v1.2.3", Commit: older, Hash: hash},
			wantErr:  "does not satisfy",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			requirements := []v1.Requirement{{Module: "example.com/dep", Version: tt.required}}
			lock := v1.Lock{Version: "v1", Modules: []v1.LockedModule{tt.entry}}
			err := ValidateRequirementsWithClock(t.Context(), requirements, lock, clock)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

type commitTimeClock struct {
	times map[string]time.Time
}

func (clock commitTimeClock) CommitTime(_ context.Context, source, commit string) (time.Time, error) {
	return clock.times[source+"@"+commit], nil
}
