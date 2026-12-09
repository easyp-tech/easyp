package modules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
)

// ErrBSRModuleUnsupported indicates that a BSR resolver has no mapping for the requested module.
var ErrBSRModuleUnsupported = errors.New("unsupported BSR module")

// BSRResolver chooses a pinned Git source while preserving the original Buf request.
// Implementations may use local mappings or a service; the Git graph consumes the same requirement.
type BSRResolver interface {
	Resolve(context.Context, v1.BSRDependency) (v1.BSRResolution, error)
}

// formatUnresolvedBSRHint describes unmapped BSR dependencies skipped in lock so
// unresolved-import errors point users at the missing Git requirement to add.
func formatUnresolvedBSRHint(lock v1.Lock) string {
	var skipped []string
	seen := make(map[string]bool)
	for _, entry := range lock.Modules {
		for _, binding := range entry.BSR {
			if binding.Resolution != v1.BSRUnresolved {
				continue
			}
			label := fmt.Sprintf("%s (from %s %s)", binding.Dependency.Module, entry.Source, binding.Dependency.Config)
			if seen[label] {
				continue
			}
			seen[label] = true
			skipped = append(skipped, label)
		}
	}
	if len(skipped) == 0 {
		return ""
	}
	slices.Sort(skipped)
	return fmt.Sprintf("; unmapped BSR dependencies were skipped: %s — add the corresponding Git module to protobuf.mod", strings.Join(skipped, ", "))
}
