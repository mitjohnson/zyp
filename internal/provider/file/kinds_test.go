package file

// Kinds register from their collectors, which this package doesn't import.
import (
	_ "zyp/internal/collector/file"
	_ "zyp/internal/collector/postgres"
	_ "zyp/internal/collector/sqlite"
)
