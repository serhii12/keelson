package tests

import "regexp"

var traceRE = regexp.MustCompile(`"trace_id":"[0-9a-f]+"`)

func stripTrace(body string) string { return traceRE.ReplaceAllString(body, `"trace_id":""`) }
