package main

import webui "github.com/serhii12/keelson/api/frontends/web"

// webDist is the embedded web app. scripts/strip-frontend.sh replaces this
// file with a nil value for a backend-only service.
var webDist = webui.Dist()
