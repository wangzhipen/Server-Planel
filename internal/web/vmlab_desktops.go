package web

import "github.com/dapenginfo/server-panel-v4/internal/vmlabdesktop"

// vmlabDesktops is what the desktop clients reported about their labs; it
// lives in memory and is rebuilt from their next reports after a restart.
var vmlabDesktops = vmlabdesktop.NewRegistry()
