// Package config loads one typed struct from environment variables described
// by the env, default and help struct tags.
package config

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/serhii12/keelson/foundation/secret"
)

// ErrHelpWanted is returned by Parse when the arguments ask for help.
var ErrHelpWanted = errors.New("help wanted")

var (
	durationType = reflect.TypeFor[time.Duration]()
	secretType   = reflect.TypeFor[secret.String]()
)

// Parse fills the struct that cfg points to and returns every bad value in one error.
func Parse[T any](args []string, cfg *T, lookup func(string) (string, bool)) error {
	for _, a := range args {
		if a == "--help" || a == "-h" {
			return ErrHelpWanted
		}
	}

	v := reflect.ValueOf(cfg).Elem()
	if v.Kind() != reflect.Struct {
		return errors.New("config: Parse needs a pointer to a struct")
	}

	var errs []error
	walk(v, func(f reflect.StructField, fv reflect.Value) {
		name := f.Tag.Get("env")
		raw, ok := lookup(name)
		if !ok {
			raw, ok = f.Tag.Lookup("default")
		}
		if !ok {
			return
		}
		if err := set(fv, raw); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	})

	return errors.Join(errs...)
}

// Var is one environment variable that a config struct reads.
type Var struct {
	Name    string `json:"name"`
	Default string `json:"default"`
	Help    string `json:"help"`
	Secret  bool   `json:"secret"`
}

// Vars lists the variables of the struct that cfg points to. A secret
// default is redacted.
func Vars[T any](cfg *T) []Var {
	var out []Var
	walk(reflect.ValueOf(cfg).Elem(), func(f reflect.StructField, _ reflect.Value) {
		v := Var{Name: f.Tag.Get("env"), Default: f.Tag.Get("default"), Help: f.Tag.Get("help"), Secret: f.Type == secretType}
		if v.Secret && v.Default != "" {
			v.Default = "[REDACTED]"
		}
		out = append(out, v)
	})
	return out
}

// Usage returns one line per variable: name, default and help text.
func Usage[T any](cfg *T) (string, error) {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(tw, "VARIABLE\tDEFAULT\tDESCRIPTION"); err != nil {
		return "", err
	}
	for _, v := range Vars(cfg) {
		if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\n", v.Name, v.Default, v.Help); err != nil {
			return "", err
		}
	}
	if err := tw.Flush(); err != nil {
		return "", err
	}
	return b.String(), nil
}

// Lookup returns os.LookupEnv.
func Lookup() func(string) (string, bool) { return os.LookupEnv }

// WithDotEnv returns a lookup that asks next first, then the KEY=VALUE lines
// of the file at path, as make reads them. A missing file adds nothing.
func WithDotEnv(path string, next func(string) (string, bool)) (func(string) (string, bool), error) {
	data, err := os.ReadFile(path) //nolint:gosec // the caller names a fixed file in the working directory
	if errors.Is(err, os.ErrNotExist) {
		return next, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	file := map[string]string{}
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if ok {
			file[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return func(k string) (string, bool) {
		if v, ok := next(k); ok {
			return v, true
		}
		v, ok := file[k]
		return v, ok
	}, nil
}

func walk(v reflect.Value, fn func(reflect.StructField, reflect.Value)) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		fv := v.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Type.Kind() == reflect.Struct && f.Type != secretType {
			walk(fv, fn)
			continue
		}
		if f.Tag.Get("env") == "" {
			continue
		}
		fn(f, fv)
	}
}

func set(fv reflect.Value, raw string) error {
	switch {
	case fv.Type() == secretType:
		fv.Set(reflect.ValueOf(secret.New(raw)))
		return nil
	case fv.Type() == durationType:
		d, err := time.ParseDuration(raw)
		if err != nil {
			return err
		}
		fv.SetInt(int64(d))
		return nil
	}

	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
	case reflect.Bool:
		b, err := strconv.ParseBool(raw)
		if err != nil {
			return err
		}
		fv.SetBool(b)
	case reflect.Int, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(raw, 10, fv.Type().Bits())
		if err != nil {
			return err
		}
		fv.SetInt(n)
	case reflect.Float64:
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return err
		}
		fv.SetFloat(n)
	case reflect.Slice:
		var parts []string
		for p := range strings.SplitSeq(raw, ",") {
			if p = strings.TrimSpace(p); p != "" {
				parts = append(parts, p)
			}
		}
		fv.Set(reflect.ValueOf(parts))
	default:
		return fmt.Errorf("unsupported type %s", fv.Type())
	}

	return nil
}
