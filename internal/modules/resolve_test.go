package modules

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

func TestResolve(t *testing.T) {
	t.Parallel()
	const commitA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const commitB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	fetchErr := errors.New("module unavailable")
	tests := []struct {
		name        string
		requires    []v1.Requirement
		revisions   map[string]Fetched
		pins        map[string]v1.LockedModule
		fetchErrors map[string]error
		canceled    bool
		want        []v1.LockedModule
		wantCalls   []string
		wantError   error
		wantMessage string
	}{
		{name: "empty graph", want: []v1.LockedModule{}},
		{
			name:     "highest minimum with deterministic module order",
			requires: []v1.Requirement{{Module: "b", Version: "v1.0.0"}, {Module: "a", Version: "v1.0.0"}},
			revisions: map[string]Fetched{
				"b@v1.0.0": {Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: "v1.2.0"}}}, Lock: v1.LockedModule{Source: "b", Version: "v1.0.0", Commit: commitB}},
				"a@v1.0.0": {Lock: v1.LockedModule{Source: "a", Version: "v1.0.0", Commit: commitA}},
				"a@v1.2.0": {Lock: v1.LockedModule{Source: "a", Version: "v1.2.0", Commit: commitB}},
			},
			want:      []v1.LockedModule{{Source: "a", Version: "v1.2.0", Commit: commitB}, {Source: "b", Version: "v1.0.0", Commit: commitB}},
			wantCalls: []string{"b@v1.0.0", "a@v1.0.0", "a@v1.2.0"},
		},
		{
			name:      "repeated cyclic requirement loads a revision once",
			requires:  []v1.Requirement{{Module: "a", Version: "v1.0.0"}, {Module: "a", Version: "v1.0.0"}},
			revisions: map[string]Fetched{"a@v1.0.0": {Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: "v1.0.0"}}}, Lock: v1.LockedModule{Source: "a", Version: "v1.0.0", Commit: commitA}}},
			want:      []v1.LockedModule{{Source: "a", Version: "v1.0.0", Commit: commitA}}, wantCalls: []string{"a@v1.0.0"},
		},
		{
			name:      "versionless dependency resolves head once",
			requires:  []v1.Requirement{{Module: "a"}, {Module: "a"}},
			revisions: map[string]Fetched{"a@": {Lock: v1.LockedModule{Source: "a", Version: commitA, Commit: commitA}}},
			want:      []v1.LockedModule{{Source: "a", Version: commitA, Commit: commitA}}, wantCalls: []string{"a@"},
		},
		{
			name:      "versionless requirement uses existing commit pin",
			requires:  []v1.Requirement{{Module: "a"}},
			pins:      map[string]v1.LockedModule{"a": {Source: "a", Commit: commitB}},
			revisions: map[string]Fetched{"a@" + commitB: {Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}}},
			want:      []v1.LockedModule{{Source: "a", Version: commitB, Commit: commitB}}, wantCalls: []string{"a@" + commitB},
		},
		{
			name:      "explicit version ignores previous pin",
			requires:  []v1.Requirement{{Module: "a", Version: "v1.0.0"}},
			pins:      map[string]v1.LockedModule{"a": {Source: "a", Commit: commitB}},
			revisions: map[string]Fetched{"a@v1.0.0": {Lock: v1.LockedModule{Source: "a", Version: "v1.0.0", Commit: commitA}}},
			want:      []v1.LockedModule{{Source: "a", Version: "v1.0.0", Commit: commitA}}, wantCalls: []string{"a@v1.0.0"},
		},
		{
			name:     "newer committer date wins",
			requires: []v1.Requirement{{Module: "a", Version: commitA}, {Module: "a", Version: commitB}},
			revisions: map[string]Fetched{
				"a@" + commitA: {Lock: v1.LockedModule{Source: "a", Version: commitA, Commit: commitA}, CommitTime: time.Unix(1, 0).UTC()},
				"a@" + commitB: {Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}, CommitTime: time.Unix(2, 0).UTC()},
			},
			want:      []v1.LockedModule{{Source: "a", Version: commitB, Commit: commitB}},
			wantCalls: []string{"a@" + commitA, "a@" + commitB},
		},
		{
			name:     "older requirement order still selects newer commit",
			requires: []v1.Requirement{{Module: "a", Version: commitB}, {Module: "a", Version: commitA}},
			revisions: map[string]Fetched{
				"a@" + commitA: {Lock: v1.LockedModule{Source: "a", Version: commitA, Commit: commitA}, CommitTime: time.Unix(1, 0).UTC()},
				"a@" + commitB: {Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}, CommitTime: time.Unix(2, 0).UTC()},
			},
			want:      []v1.LockedModule{{Source: "a", Version: commitB, Commit: commitB}},
			wantCalls: []string{"a@" + commitB, "a@" + commitA},
		},
		{
			name:     "equal committer dates conflict",
			requires: []v1.Requirement{{Module: "a", Version: commitA}, {Module: "a", Version: commitB}},
			revisions: map[string]Fetched{
				"a@" + commitA: {Lock: v1.LockedModule{Source: "a", Version: commitA, Commit: commitA}, CommitTime: time.Unix(1, 0).UTC()},
				"a@" + commitB: {Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}, CommitTime: time.Unix(1, 0).UTC()},
			},
			wantCalls:   []string{"a@" + commitA, "a@" + commitB},
			wantMessage: "share committer date",
		},
		{
			name:     "missing committer date",
			requires: []v1.Requirement{{Module: "a", Version: commitA}, {Module: "a", Version: commitB}},
			revisions: map[string]Fetched{
				"a@" + commitA: {Lock: v1.LockedModule{Source: "a", Version: commitA, Commit: commitA}, CommitTime: time.Unix(1, 0).UTC()},
				"a@" + commitB: {Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}},
			},
			wantCalls:   []string{"a@" + commitA, "a@" + commitB},
			wantMessage: "no committer date",
		},
		{
			name:     "explicit commit rollback ignores newer lock pin and drops its transitive dep",
			requires: []v1.Requirement{{Module: "a", Version: commitA}},
			pins:     map[string]v1.LockedModule{"a": {Source: "a", Version: commitB, Commit: commitB}},
			revisions: map[string]Fetched{
				"a@" + commitA: {Lock: v1.LockedModule{Source: "a", Version: commitA, Commit: commitA}, CommitTime: time.Unix(1, 0).UTC()},
				"a@" + commitB: {Module: v1.Module{Requires: []v1.Requirement{{Module: "obsolete", Version: "v1.0.0"}}}, Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}, CommitTime: time.Unix(2, 0).UTC()},
			},
			want:      []v1.LockedModule{{Source: "a", Version: commitA, Commit: commitA}},
			wantCalls: []string{"a@" + commitA},
		},
		{
			name:     "same-second explicit commit replacement ignores superseded lock pin",
			requires: []v1.Requirement{{Module: "a", Version: commitB}},
			pins:     map[string]v1.LockedModule{"a": {Source: "a", Version: commitA, Commit: commitA}},
			revisions: map[string]Fetched{
				"a@" + commitA: {Lock: v1.LockedModule{Source: "a", Version: commitA, Commit: commitA}, CommitTime: time.Unix(1, 0).UTC()},
				"a@" + commitB: {Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}, CommitTime: time.Unix(1, 0).UTC()},
			},
			want:      []v1.LockedModule{{Source: "a", Version: commitB, Commit: commitB}},
			wantCalls: []string{"a@" + commitB},
		},
		{
			name:     "older weak lock pin does not resurrect dropped transitive dep",
			requires: []v1.Requirement{{Module: "a"}, {Module: "bridge", Version: "v1.0.0"}},
			pins:     map[string]v1.LockedModule{"a": {Source: "a", Commit: commitA}},
			revisions: map[string]Fetched{
				"bridge@v1.0.0": {Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: commitB}}}, Lock: v1.LockedModule{Source: "bridge", Version: "v1.0.0", Commit: commitA}},
				"a@" + commitA:  {Module: v1.Module{Requires: []v1.Requirement{{Module: "obsolete", Version: "v1.0.0"}}}, Lock: v1.LockedModule{Source: "a", Version: commitA, Commit: commitA}, CommitTime: time.Unix(1, 0).UTC()},
				"a@" + commitB:  {Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}, CommitTime: time.Unix(2, 0).UTC()},
			},
			want: []v1.LockedModule{
				{Source: "a", Version: commitB, Commit: commitB},
				{Source: "bridge", Version: "v1.0.0", Commit: commitA},
			},
			wantCalls: []string{"bridge@v1.0.0", "a@" + commitB, "a@" + commitA},
		},
		{
			name:     "lock pin newer than pseudo-version",
			requires: []v1.Requirement{{Module: "a"}, {Module: "bridge", Version: "v1.0.0"}},
			pins:     map[string]v1.LockedModule{"a": {Source: "a", Commit: commitB}},
			revisions: map[string]Fetched{
				"bridge@v1.0.0": {Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: "v0.0.0-20260829113941-" + commitA}}}, Lock: v1.LockedModule{Source: "bridge", Version: "v1.0.0", Commit: commitA}},
				"a@" + commitA:  {Lock: v1.LockedModule{Source: "a", Version: commitA, Commit: commitA}, CommitTime: time.Unix(1, 0).UTC()},
				"a@" + commitB:  {Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}, CommitTime: time.Unix(2, 0).UTC()},
			},
			want: []v1.LockedModule{
				{Source: "a", Version: commitB, Commit: commitB},
				{Source: "bridge", Version: "v1.0.0", Commit: commitA},
			},
			wantCalls: []string{"bridge@v1.0.0", "a@" + commitA, "a@" + commitB},
		},
		{
			name:     "semantic tag is not ordered by committer date",
			requires: []v1.Requirement{{Module: "a", Version: "v1.0.0"}, {Module: "a", Version: commitB}},
			revisions: map[string]Fetched{
				"a@v1.0.0":     {Lock: v1.LockedModule{Source: "a", Version: "v1.0.0", Commit: commitA}, CommitTime: time.Unix(1, 0).UTC()},
				"a@" + commitB: {Lock: v1.LockedModule{Source: "a", Version: commitB, Commit: commitB}, CommitTime: time.Unix(9, 0).UTC()},
			},
			wantCalls:   []string{"a@v1.0.0", "a@" + commitB},
			wantMessage: "conflicting requirements",
		},
		{
			name:        "short pseudo-version",
			requires:    []v1.Requirement{{Module: "a", Version: "v0.0.0-20260101123456-0123456"}},
			wantMessage: "full Git commit",
		},
		{
			name:      "tag and equivalent commit agree",
			requires:  []v1.Requirement{{Module: "a", Version: "v1.0.0"}, {Module: "a", Version: commitA}},
			revisions: map[string]Fetched{"a@v1.0.0": {Lock: v1.LockedModule{Source: "a", Version: "v1.0.0", Commit: commitA}}},
			wantCalls: []string{"a@v1.0.0"}, want: []v1.LockedModule{{Source: "a", Version: "v1.0.0", Commit: commitA}},
		},
		{name: "invalid version", requires: []v1.Requirement{{Module: "a", Version: "branch"}}, wantMessage: "expected semantic version or full Git commit"},
		{name: "fetch error keeps its cause", requires: []v1.Requirement{{Module: "a", Version: "v1.0.0"}}, fetchErrors: map[string]error{"a@v1.0.0": fetchErr}, wantCalls: []string{"a@v1.0.0"}, wantError: fetchErr},
		{name: "head error keeps its cause", requires: []v1.Requirement{{Module: "a"}}, fetchErrors: map[string]error{"a@": fetchErr}, wantCalls: []string{"a@"}, wantError: fetchErr},
		{name: "canceled before fetching", requires: []v1.Requirement{{Module: "a"}}, canceled: true, wantError: context.Canceled},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			source := &fakeSource{revisions: tt.revisions, errors: tt.fetchErrors}
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(cancel)
			if tt.canceled {
				cancel()
			}
			root := v1.Module{Requires: tt.requires}

			lock, err := Resolve(ctx, root, source, tt.pins)

			assert.Equal(t, tt.wantCalls, source.calls)
			if tt.wantMessage != "" {
				require.ErrorContains(t, err, tt.wantMessage)
				assert.Empty(t, lock)
				return
			}
			require.ErrorIs(t, err, tt.wantError)
			if err != nil {
				assert.Empty(t, lock)
				return
			}
			assert.Equal(t, v1.LockVersion, lock.Version)
			assert.Equal(t, tt.want, lock.Modules)
		})
	}
}

type fakeSource struct {
	revisions map[string]Fetched
	errors    map[string]error
	calls     []string
}

func (s *fakeSource) Fetch(_ context.Context, module, version string) (Fetched, error) {
	key := module + "@" + version
	s.calls = append(s.calls, key)
	if err := s.errors[key]; err != nil {
		return Fetched{}, err
	}
	revision, ok := s.revisions[key]
	if !ok {
		return Fetched{}, fmt.Errorf("unexpected module revision %s", key)
	}
	if revision.Module.Name == "" {
		revision.Module.Name = module
	}
	return revision, nil
}

type fakeAncestrySource struct {
	*fakeSource
	// parents maps "source@commit" to its direct parent commits.
	parents map[string][]string
}

func (s *fakeAncestrySource) IsCommitAncestor(_ context.Context, source, ancestor, descendant string) (bool, error) {
	if ancestor == descendant {
		return true, nil
	}
	queue := []string{descendant}
	visited := map[string]bool{descendant: true}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, parent := range s.parents[source+"@"+current] {
			if parent == ancestor {
				return true, nil
			}
			if !visited[parent] {
				visited[parent] = true
				queue = append(queue, parent)
			}
		}
	}
	return false, nil
}

func TestResolveSameSecondAncestryTieBreaker(t *testing.T) {
	t.Parallel()
	const (
		commitA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		commitB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		commitC = "cccccccccccccccccccccccccccccccccccccccc"
		commitD = "dddddddddddddddddddddddddddddddddddddddd"
	)
	sameTime := time.Unix(100, 0).UTC()
	fetched := func(commit string) Fetched {
		return Fetched{
			Lock:       v1.LockedModule{Source: "a", Version: commit, Commit: commit},
			CommitTime: sameTime,
		}
	}
	tests := []struct {
		name        string
		requires    []v1.Requirement
		pins        map[string]v1.LockedModule
		parents     map[string][]string
		wantCommit  string
		wantMessage string
	}{
		{
			name:       "linear_parent_child_forward_order",
			requires:   []v1.Requirement{{Module: "a", Version: commitA}, {Module: "a", Version: commitB}},
			parents:    map[string][]string{"a@" + commitB: {commitA}},
			wantCommit: commitB,
		},
		{
			name:       "linear_parent_child_reverse_order",
			requires:   []v1.Requirement{{Module: "a", Version: commitB}, {Module: "a", Version: commitA}},
			parents:    map[string][]string{"a@" + commitB: {commitA}},
			wantCommit: commitB,
		},
		{
			name:       "three_commit_chain_middle_first",
			requires:   []v1.Requirement{{Module: "a", Version: commitB}, {Module: "a", Version: commitC}, {Module: "a", Version: commitA}},
			parents:    map[string][]string{"a@" + commitB: {commitA}, "a@" + commitC: {commitB}},
			wantCommit: commitC,
		},
		{
			name:       "diamond_merge_wins",
			requires:   []v1.Requirement{{Module: "a", Version: commitB}, {Module: "a", Version: commitC}, {Module: "a", Version: commitD}},
			parents:    map[string][]string{"a@" + commitB: {commitA}, "a@" + commitC: {commitA}, "a@" + commitD: {commitB, commitC}},
			wantCommit: commitD,
		},
		{
			name:        "incomparable_siblings_conflict",
			requires:    []v1.Requirement{{Module: "a", Version: commitA}, {Module: "a", Version: commitB}, {Module: "a", Version: commitC}},
			parents:     map[string][]string{"a@" + commitB: {commitA}, "a@" + commitC: {commitA}},
			wantMessage: "share committer date",
		},
		{
			name:       "weak_pin_same_second_descendant_adopted",
			requires:   []v1.Requirement{{Module: "a"}, {Module: "a", Version: commitA}},
			pins:       map[string]v1.LockedModule{"a": {Source: "a", Commit: commitB}},
			parents:    map[string][]string{"a@" + commitB: {commitA}},
			wantCommit: commitB,
		},
		{
			name:       "weak_pin_same_second_ancestor_not_adopted",
			requires:   []v1.Requirement{{Module: "a"}, {Module: "a", Version: commitB}},
			pins:       map[string]v1.LockedModule{"a": {Source: "a", Commit: commitA}},
			parents:    map[string][]string{"a@" + commitB: {commitA}},
			wantCommit: commitB,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			source := &fakeAncestrySource{
				fakeSource: &fakeSource{revisions: map[string]Fetched{
					"a@" + commitA: fetched(commitA),
					"a@" + commitB: fetched(commitB),
					"a@" + commitC: fetched(commitC),
					"a@" + commitD: fetched(commitD),
				}},
				parents: tt.parents,
			}
			lock, err := Resolve(t.Context(), v1.Module{Requires: tt.requires}, source, tt.pins)
			if tt.wantMessage != "" {
				require.ErrorContains(t, err, tt.wantMessage)
				assert.Empty(t, lock)
				return
			}
			require.NoError(t, err)
			require.Len(t, lock.Modules, 1)
			assert.Equal(t, tt.wantCommit, lock.Modules[0].Commit)
		})
	}
}

func TestResolveAdoptedWeakPinSupersededByLaterWeakDep(t *testing.T) {
	t.Parallel()
	const (
		commitA    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		commitB    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		commitC    = "cccccccccccccccccccccccccccccccccccccccc"
		commitHead = "dddddddddddddddddddddddddddddddddddddddd"
	)

	t.Run("superseded_by_tag_from_another_weak_dep", func(t *testing.T) {
		t.Parallel()
		source := &fakeSource{revisions: map[string]Fetched{
			"c@v1.0.0": {
				Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: commitA}}},
				Lock:   v1.LockedModule{Source: "c", Version: "v1.0.0", Commit: commitA},
			},
			"a@" + commitA: {
				Lock:       v1.LockedModule{Source: "a", Version: commitA, Commit: commitA},
				CommitTime: time.Unix(1, 0).UTC(),
			},
			"a@" + commitB: {
				Module:     v1.Module{Requires: []v1.Requirement{{Module: "obsolete", Version: "v1.0.0"}}},
				Lock:       v1.LockedModule{Source: "a", Version: commitB, Commit: commitB},
				CommitTime: time.Unix(2, 0).UTC(),
			},
			"obsolete@v1.0.0": {
				Lock: v1.LockedModule{Source: "obsolete", Version: "v1.0.0", Commit: commitA},
			},
			"b@": {
				Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: "v1.0.0"}}},
				Lock:   v1.LockedModule{Source: "b", Version: commitHead, Commit: commitHead},
			},
			"b@" + commitHead: {
				Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: "v1.0.0"}}},
				Lock:   v1.LockedModule{Source: "b", Version: commitHead, Commit: commitHead},
			},
			"a@v1.0.0": {
				Lock:       v1.LockedModule{Source: "a", Version: "v1.0.0", Commit: commitA},
				CommitTime: time.Unix(1, 0).UTC(),
			},
		}}
		root := v1.Module{Requires: []v1.Requirement{
			{Module: "a"},
			{Module: "b"},
			{Module: "c", Version: "v1.0.0"},
		}}
		pins := map[string]v1.LockedModule{
			"a": {Source: "a", Commit: commitB},
		}

		lock, err := Resolve(t.Context(), root, source, pins)
		require.NoError(t, err)
		assert.Equal(t, []v1.LockedModule{
			{Source: "a", Version: "v1.0.0", Commit: commitA},
			{Source: "b", Version: commitHead, Commit: commitHead},
			{Source: "c", Version: "v1.0.0", Commit: commitA},
		}, lock.Modules)
	})

	t.Run("superseded_by_newer_commit_drops_obsolete_transitive_dep", func(t *testing.T) {
		t.Parallel()
		source := &fakeSource{revisions: map[string]Fetched{
			"c@v1.0.0": {
				Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: commitA}}},
				Lock:   v1.LockedModule{Source: "c", Version: "v1.0.0", Commit: commitA},
			},
			"a@" + commitA: {
				Lock:       v1.LockedModule{Source: "a", Version: commitA, Commit: commitA},
				CommitTime: time.Unix(1, 0).UTC(),
			},
			"a@" + commitB: {
				Module:     v1.Module{Requires: []v1.Requirement{{Module: "obsolete", Version: "v1.0.0"}}},
				Lock:       v1.LockedModule{Source: "a", Version: commitB, Commit: commitB},
				CommitTime: time.Unix(2, 0).UTC(),
			},
			"a@" + commitC: {
				Lock:       v1.LockedModule{Source: "a", Version: commitC, Commit: commitC},
				CommitTime: time.Unix(3, 0).UTC(),
			},
			"obsolete@v1.0.0": {
				Lock: v1.LockedModule{Source: "obsolete", Version: "v1.0.0", Commit: commitA},
			},
			"b@": {
				Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: commitC}}},
				Lock:   v1.LockedModule{Source: "b", Version: commitHead, Commit: commitHead},
			},
			"b@" + commitHead: {
				Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: commitC}}},
				Lock:   v1.LockedModule{Source: "b", Version: commitHead, Commit: commitHead},
			},
		}}
		root := v1.Module{Requires: []v1.Requirement{
			{Module: "a"},
			{Module: "b"},
			{Module: "c", Version: "v1.0.0"},
		}}
		pins := map[string]v1.LockedModule{
			"a": {Source: "a", Commit: commitB},
		}

		lock, err := Resolve(t.Context(), root, source, pins)
		require.NoError(t, err)
		assert.Equal(t, []v1.LockedModule{
			{Source: "a", Version: commitC, Commit: commitC},
			{Source: "b", Version: commitHead, Commit: commitHead},
			{Source: "c", Version: "v1.0.0", Commit: commitA},
		}, lock.Modules)
	})

	t.Run("superseded_by_same_second_commit_from_another_weak_dep", func(t *testing.T) {
		t.Parallel()
		source := &fakeSource{revisions: map[string]Fetched{
			"c@v1.0.0": {
				Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: commitA}}},
				Lock:   v1.LockedModule{Source: "c", Version: "v1.0.0", Commit: commitA},
			},
			"a@" + commitA: {
				Lock:       v1.LockedModule{Source: "a", Version: commitA, Commit: commitA},
				CommitTime: time.Unix(1, 0).UTC(),
			},
			"a@" + commitB: {
				Module:     v1.Module{Requires: []v1.Requirement{{Module: "obsolete", Version: "v1.0.0"}}},
				Lock:       v1.LockedModule{Source: "a", Version: commitB, Commit: commitB},
				CommitTime: time.Unix(2, 0).UTC(),
			},
			"a@" + commitC: {
				Lock:       v1.LockedModule{Source: "a", Version: commitC, Commit: commitC},
				CommitTime: time.Unix(2, 0).UTC(),
			},
			"obsolete@v1.0.0": {
				Lock: v1.LockedModule{Source: "obsolete", Version: "v1.0.0", Commit: commitA},
			},
			"b@": {
				Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: commitC}}},
				Lock:   v1.LockedModule{Source: "b", Version: commitHead, Commit: commitHead},
			},
			"b@" + commitHead: {
				Module: v1.Module{Requires: []v1.Requirement{{Module: "a", Version: commitC}}},
				Lock:   v1.LockedModule{Source: "b", Version: commitHead, Commit: commitHead},
			},
		}}
		root := v1.Module{Requires: []v1.Requirement{
			{Module: "a"},
			{Module: "b"},
			{Module: "c", Version: "v1.0.0"},
		}}
		pins := map[string]v1.LockedModule{
			"a": {Source: "a", Commit: commitB},
		}

		lock, err := Resolve(t.Context(), root, source, pins)
		require.NoError(t, err)
		assert.Equal(t, []v1.LockedModule{
			{Source: "a", Version: commitC, Commit: commitC},
			{Source: "b", Version: commitHead, Commit: commitHead},
			{Source: "c", Version: "v1.0.0", Commit: commitA},
		}, lock.Modules)
	})
}
