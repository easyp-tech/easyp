package v1

import (
	"strings"
	"testing"
)

func TestLockRejectsCommitVersionThatDiffersFromPinnedCommit(t *testing.T) {
	commit := strings.Repeat("a", 40)
	lock := Lock{Version: LockVersion, Modules: []LockedModule{{
		Source: "example.com/foo", Version: commit, Commit: commit,
		Hash: "h1:" + strings.Repeat("A", 43) + "=",
	}}}
	if err := lock.Validate(); err != nil {
		t.Fatal(err)
	}
	lock.Modules[0].Commit = strings.Repeat("b", 40)
	if err := lock.Validate(); err == nil || !strings.Contains(err.Error(), "differs from commit") {
		t.Fatalf("expected mismatched pinned commit error, got %v", err)
	}
}

func TestParseLockRequiresStringV1Version(t *testing.T) {
	if _, err := ParseLock(strings.NewReader("version: v1\nmodules: []\n")); err != nil {
		t.Fatalf("expected version: v1 to succeed, got %v", err)
	}
	for _, raw := range []string{
		"version: 1\nmodules: []\n",
		"version: 2\nmodules: []\n",
		"version: v2\nmodules: []\n",
		"modules: []\n",
	} {
		if _, err := ParseLock(strings.NewReader(raw)); err == nil || !strings.Contains(err.Error(), "unsupported protobuf.lock version") {
			t.Fatalf("ParseLock(%q) = %v, want unsupported protobuf.lock version", raw, err)
		}
	}
}
