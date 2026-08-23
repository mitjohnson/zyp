package app

import (
	// register engines
	_ "zyp/internal/engine/rclone"
	_ "zyp/internal/engine/restic"
)
