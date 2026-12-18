package app

import (
	// Registers sqlite collector
	_ "zyp/internal/collector/file"
	_ "zyp/internal/collector/postgres"
	_ "zyp/internal/collector/sqlite"
)
