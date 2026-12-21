package logger_test

import (
	"encoding/json/jsontext"
	"strings"
	"testing"

	"github.com/serhii12/keelson/foundation/logger"
)

func TestRedactJSONHidesSecretsAtAnyDepth(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		`{"password":"hunter2","name":"x"}`,
		`{"auth":{"Token":"hunter2"}}`,
		`{"items":[{"client_secret":"hunter2"}]}`,
		` {"secret":"hunter2"}`,
		`"hunter2"`,
		`{"password":`,
	} {
		out := string(logger.RedactJSON(jsontext.Value(in)))
		if strings.Contains(out, "hunter2") {
			t.Errorf("%s came out as %s", in, out)
		}
	}
	if got := string(logger.RedactJSON(jsontext.Value(`{"name":"Apollo","version":2}`))); got != `{"name":"Apollo","version":2}` {
		t.Errorf("plain arguments changed: %s", got)
	}
}
