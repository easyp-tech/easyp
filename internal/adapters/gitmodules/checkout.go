package gitmodules

import (
	"time"

	v1 "github.com/easyp-tech/easyp/internal/config/v1"
	"github.com/easyp-tech/easyp/internal/modules"
)

type v1ModuleCheckout struct {
	dir        string
	module     v1.Module
	commit     string
	commitTime time.Time
	snapshot   string
	inspection *modules.RootInspection
}
