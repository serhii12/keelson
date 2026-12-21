package action

import (
	"encoding/json/jsontext"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// The schema tag holds constraints, for example
// `schema:"minLength=1,maxLength=120,format=uuid,enum=a|b,minimum=1,maximum=100,default=20"`.
// The doc tag holds the field description. A field is required unless it is
// a pointer or its json tag has omitzero or omitempty.

type schema struct {
	Type                 string             `json:"type"`
	Description          string             `json:"description,omitzero"`
	Format               string             `json:"format,omitzero"`
	Enum                 []string           `json:"enum,omitzero"`
	MinLength            *int               `json:"minLength,omitzero"`
	MaxLength            *int               `json:"maxLength,omitzero"`
	Minimum              *int               `json:"minimum,omitzero"`
	Maximum              *int               `json:"maximum,omitzero"`
	Default              jsontext.Value     `json:"default,omitzero"`
	Items                *schema            `json:"items,omitzero"`
	MaxItems             *int               `json:"maxItems,omitzero"`
	Properties           map[string]*schema `json:"properties,omitzero"`
	Required             []string           `json:"required,omitzero"`
	AdditionalProperties *bool              `json:"additionalProperties,omitzero"`
}

func schemaOf[T any](input bool) (*schema, error) {
	t := reflect.TypeFor[T]()
	if t.Kind() != reflect.Struct {
		return nil, fmt.Errorf("action: %s: the root type must be a struct", t)
	}
	s, err := build(t, input, 0)
	if err != nil {
		return nil, fmt.Errorf("action: %s: %w", t, err)
	}
	return s, nil
}

func build(t reflect.Type, input bool, depth int) (*schema, error) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return &schema{Type: "string"}, nil
	case reflect.Bool:
		return &schema{Type: "boolean"}, nil
	case reflect.Int, reflect.Int32, reflect.Int64:
		return &schema{Type: "integer"}, nil
	case reflect.Float64:
		return &schema{Type: "number"}, nil
	case reflect.Slice:
		items, err := build(t.Elem(), input, depth)
		if err != nil {
			return nil, err
		}
		return &schema{Type: "array", Items: items}, nil
	case reflect.Struct:
		if input && depth > 1 {
			return nil, fmt.Errorf("input objects may nest one level deep, %s is deeper", t)
		}
		return object(t, input, depth)
	default:
		return nil, fmt.Errorf("unsupported type %s", t)
	}
}

func object(t reflect.Type, input bool, depth int) (*schema, error) {
	s := &schema{Type: "object", Properties: map[string]*schema{}, AdditionalProperties: new(false)}
	for f := range t.Fields() {
		if !f.IsExported() {
			continue
		}
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			return nil, fmt.Errorf("field %s needs a json name", f.Name)
		}
		p, err := build(f.Type, input, depth+1)
		if err != nil {
			return nil, err
		}
		p.Description = f.Tag.Get("doc")
		if err := constrain(p, f.Tag.Get("schema")); err != nil {
			return nil, fmt.Errorf("field %s: %w", f.Name, err)
		}
		s.Properties[name] = p
		optional := f.Type.Kind() == reflect.Pointer || strings.Contains(opts, "omitzero") || strings.Contains(opts, "omitempty")
		if !optional {
			s.Required = append(s.Required, name)
		}
	}
	return s, nil
}

// constrain applies tag to s. On an array, maxItems stays on the array and
// every other key applies to its items.
func constrain(s *schema, tag string) error {
	if tag == "" {
		return nil
	}
	for part := range strings.SplitSeq(tag, ",") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return fmt.Errorf("schema tag %q needs key=value", part)
		}
		if s.Items != nil && k != "maxItems" {
			if err := constrain(s.Items, part); err != nil {
				return err
			}
			continue
		}
		if k == "format" {
			s.Format = v
			continue
		}
		if k == "enum" {
			s.Enum = strings.Split(v, "|")
			continue
		}
		if k == "default" {
			s.Default = jsontext.Value(v)
			if s.Type == "string" {
				s.Default = jsontext.Value(strconv.Quote(v))
			}
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("schema tag %s needs a number", k)
		}
		switch k {
		case "minLength":
			s.MinLength = &n
		case "maxLength":
			s.MaxLength = &n
		case "minimum":
			s.Minimum = &n
		case "maximum":
			s.Maximum = &n
		case "maxItems":
			s.MaxItems = &n
		default:
			return fmt.Errorf("unknown schema tag key %s", k)
		}
	}
	return nil
}

// argNames returns the top-level json names of t, in field order.
func argNames(t reflect.Type) []string {
	var out []string
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.IsExported() && name != "" && name != "-" {
			out = append(out, name)
		}
	}
	return out
}
