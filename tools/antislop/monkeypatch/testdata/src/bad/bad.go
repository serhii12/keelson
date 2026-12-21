package bad

import "time"

var now = time.Now

type Store interface{ Get() string }

var store Store
