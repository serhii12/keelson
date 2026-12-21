package secret_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/serhii12/keelson/foundation/secret"
)

func TestSecretNeverPrints(t *testing.T) {
	t.Parallel()
	const value = "s3cr3t-value"
	s := secret.New(value)

	type holder struct {
		Password secret.String
		Name     string
	}
	h := holder{Password: s, Name: "x"}

	var outputs []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		outputs = append(outputs, fmt.Sprintf(verb, s), fmt.Sprintf(verb, h))
	}

	data, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	outputs = append(outputs, string(data))

	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "pw", s, "holder", h)
	slog.New(slog.NewTextHandler(&buf, nil)).Info("x", "pw", s)
	outputs = append(outputs, buf.String())

	for _, out := range outputs {
		if strings.Contains(out, value) {
			t.Fatalf("secret leaked: %s", out)
		}
	}
	if s.Reveal() != value {
		t.Fatal("Reveal must return the value")
	}
}
