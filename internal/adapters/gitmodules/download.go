package gitmodules

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/easyp-tech/easyp/internal/adapters/gitcommand"
	moduleconfig "github.com/easyp-tech/easyp/internal/adapters/module_config"
	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/parallel"
)

const moduleAcquisitionLimit = 8

func v1ModuleCachePath(cacheRoot string, entry v1.LockedModule) string {
	identity := entry.Commit + ":" + entry.Hash
	if roots := v1RootSelectionKey(entry.Roots); roots != "" {
		identity += ":roots:" + roots
	}
	return filepath.Join(cacheRoot, "modules", v1CacheSourceKey(entry.Source), v1CacheSourceKey(identity))
}

// Install installs each locked Git commit and verifies its contents once per
// cache handle. Installed snapshots are immutable for the command's lifetime.
func (c *Cache) Install(ctx context.Context, lock v1.Lock) error {
	return c.install(ctx, lock, true)
}

// VerifyCached verifies already installed entries without downloading or writing.
// Missing content must be acquired by an explicit mod download first.
func (c *Cache) VerifyCached(ctx context.Context, lock v1.Lock) error {
	return c.install(ctx, lock, false)
}

func (c *Cache) install(ctx context.Context, lock v1.Lock, acquire bool) error {
	if acquire {
		if _, err := gitcommand.Timeout(); err != nil {
			return fmt.Errorf("Timeout: %w", err)
		}
	}
	if err := lock.Validate(); err != nil {
		return fmt.Errorf("Validate: %w", err)
	}
	err := parallel.Run(ctx, len(lock.Modules), moduleAcquisitionLimit, func(index int) error {
		return c.installEntry(ctx, lock.Modules[index], acquire)
	})
	if err != nil {
		return fmt.Errorf("Run: %w", err)
	}
	return nil
}

func (c *Cache) installEntry(ctx context.Context, entry v1.LockedModule, acquire bool) (err error) {
	ctx = c.operationContext(ctx, entry.Source, entry.Commit)
	ctx, finish := gitcommand.Start(ctx, "install module")
	defer func() { finish(err) }()
	installed := v1ModuleCachePath(c.root, entry)
	snapshot := c.snapshotState(installed)
	if err := snapshot.lock(ctx); err != nil {
		return fmt.Errorf("lock: %w", err)
	}
	defer snapshot.unlock()
	if !acquire {
		// Explicit read-only verification must not reuse an earlier success.
		// A failed check also invalidates later Install and SourceFiles calls.
		snapshot.verified = false
	}
	info, err := os.Lstat(installed)
	if err != nil || !os.SameFile(snapshot.identity, info) {
		snapshot.verified = false
	}
	if errors.Is(err, os.ErrNotExist) {
		if !acquire {
			return fmt.Errorf("policy module %s@%s is not cached; run easyp mod download before validate-config: %w", entry.Source, entry.Commit, err)
		}
		if err := os.MkdirAll(filepath.Dir(installed), 0o755); err != nil {
			return fmt.Errorf("MkdirAll: %w", err)
		}
		unlock, lockErr := lockObjectRepository(ctx, installed+".install.lock")
		if lockErr != nil {
			return fmt.Errorf("lockObjectRepository: %w", lockErr)
		}
		defer unlock()

		// Another process may have completed the same atomic install while this
		// process waited for the per-snapshot lock. Reuse and verify that result
		// rather than racing a second rename into the same cache directory.
		info, err = os.Lstat(installed)
		if errors.Is(err, os.ErrNotExist) {
			files, fetchErr := fetchPinnedV1Module(ctx, entry, c.root, installed, c.proxy)
			if fetchErr != nil {
				return fetchErr
			}
			if err := snapshot.accept(installed, files); err != nil {
				return fmt.Errorf("accept: %w", err)
			}
			info, err = os.Lstat(installed)
		}
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s: cached path %q is not a directory; inspect this path and keep protobuf.lock unchanged", entry.Source, installed)
	}
	if !snapshot.verified {
		files, err := verifiedSnapshotFiles(installed, entry, acquire)
		if err != nil {
			return fmt.Errorf("verify cached %s at %q: %w", entry.Source, installed, err)
		}
		snapshot.files, snapshot.identity = files, info
		snapshot.verified = true
	}
	if err := moduleconfig.ValidateLegacyMajor(installed, entry.Source, entry.Version); err != nil {
		snapshot.verified = false
		return fmt.Errorf("ValidateLegacyMajor: %w", err)
	}
	return nil
}

// RepairPolicySources is reserved for explicit mod download. Ordinary native
// source use does not require objects for unselected producer policy fragments.
func (c *Cache) RepairPolicySources(ctx context.Context, lock v1.Lock) error {
	for _, entry := range lock.Modules {
		if err := c.ensurePinnedSource(c.operationContext(ctx, entry.Source, entry.Commit), entry, true); err != nil {
			return fmt.Errorf("ensurePinnedSource: %w", err)
		}
	}
	// A corrupted shared store may have been quarantined after an earlier pin
	// passed verification. Restore every pin additively after all quarantines.
	for _, entry := range lock.Modules {
		if err := c.ensurePinnedSource(c.operationContext(ctx, entry.Source, entry.Commit), entry, false); err != nil {
			return fmt.Errorf("ensurePinnedSource: %w", err)
		}
	}
	return nil
}
