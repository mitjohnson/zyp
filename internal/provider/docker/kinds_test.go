package docker

// Kinds register from their collectors, which docker doesn't import.
import (
	_ "zyp/internal/collector/file"
	_ "zyp/internal/collector/postgres"
	_ "zyp/internal/collector/sqlite"
)
