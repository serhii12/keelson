package good

import (
	"database/sql/driver"
	"fmt"
)

var labels map[string]string

var values map[string]driver.Value

var printers map[string]fmt.Stringer

func Keys[M ~map[string]any](m M) int { return len(m) }

type Object interface{ ~map[string]any }

var sized map[string]interface{ Len() int }
