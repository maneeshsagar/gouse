package actions

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// SchemaFrom derives a JSON Schema InputSchema from the fields of type P.
// It runs once at registration time, never on the hot path.
// Supported field types: string, int, float64, bool, []string.
// Use struct tags `json:"name"` for field names and `desc:"..."` for descriptions.
//
// Panics if the generated schema cannot be JSON-marshalled (which is only
// possible if a field type maps to a value that encoding/json cannot handle).
// This is intentional: schema generation happens at startup, so a panic here
// surfaces configuration mistakes early rather than silently producing a broken
// agent at runtime.
func SchemaFrom[P any]() json.RawMessage {
	var zero P
	t := reflect.TypeOf(zero)
	if t == nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}

	props := make(map[string]any)
	required := []string{}

	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := jsonFieldName(f)
		if name == "-" {
			continue
		}

		prop := map[string]any{"type": jsonType(f.Type)}
		if desc := f.Tag.Get("desc"); desc != "" {
			prop["description"] = desc
		}
		if f.Type.Kind() == reflect.Slice && f.Type.Elem().Kind() == reflect.String {
			prop["type"] = "array"
			prop["items"] = map[string]string{"type": "string"}
		}
		props[name] = prop

		if !strings.Contains(string(f.Tag.Get("json")), "omitempty") {
			required = append(required, name)
		}
	}

	schema := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		schema["required"] = required
	}

	data, err := json.Marshal(schema)
	if err != nil {
		panic(fmt.Sprintf("actions: SchemaFrom: marshal schema: %v", err))
	}
	return data
}

func jsonFieldName(f reflect.StructField) string {
	tag := f.Tag.Get("json")
	if tag == "" {
		return strings.ToLower(f.Name)
	}
	parts := strings.Split(tag, ",")
	if parts[0] == "" {
		return strings.ToLower(f.Name)
	}
	return parts[0]
}

func jsonType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Bool:
		return "boolean"
	case reflect.Slice:
		return "array"
	default:
		return "string"
	}
}
