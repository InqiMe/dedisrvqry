package tests

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
)

// openAPIDocument returns the API's document after the validator has accepted it.
func openAPIDocument(t *testing.T) *openapi3.T {
	t.Helper()
	document, err := openapi3.NewLoader().LoadFromFile("../openapi.yaml")
	if err != nil {
		t.Fatalf("load openapi.yaml: %v", err)
	}
	if err := document.Validate(t.Context()); err != nil {
		t.Fatalf("openapi.yaml is not a valid document: %v", err)
	}
	return document
}

// TestOpenAPIDocument holds the document to the rules that the validator doesn't check.
func TestOpenAPIDocument(t *testing.T) {
	document := openAPIDocument(t)

	t.Run("head", func(t *testing.T) {
		rules := []struct {
			rule  string
			holds bool
		}{
			// The validator picks its rules by the version, and a type such as [integer, 'null'] exists only since 3.1.
			{"openapi is 3.1 or later", document.IsOpenAPI31OrLater()},
			// Without a server entry, "Try it out" sends its requests to the address that the reader came through.
			{"there is no server entry", len(document.Servers) == 0},
			{"info.version is v1, as in the paths", document.Info.Version == "v1"},
			// The licence and the contact are publishing metadata, which isn't decided yet.
			{"info has no license", document.Info.License == nil},
			{"info has no contact", document.Info.Contact == nil},
		}
		for _, r := range rules {
			if !r.holds {
				t.Errorf("want: %s", r.rule)
			}
		}
	})

	// An open object or an optional field would let an answer with an extra or a missing field count as valid, so the
	// document could drift from the service unnoticed.
	t.Run("objects are closed", func(t *testing.T) {
		objects := 0
		err := document.WalkSchemas(func(pointer string, ref *openapi3.SchemaRef) error {
			schema := ref.Value
			if schema.Properties == nil {
				if schema.Type.Includes("object") {
					t.Errorf("%s is an object without properties, so it stays open", pointer)
				}
				return nil
			}
			objects++
			// Without this type, the schema also accepts null, a string or anything else that is no object.
			if !schema.Type.Is("object") {
				t.Errorf("%s has properties, and its type is not object", pointer)
			}
			if has := schema.AdditionalProperties.Has; has == nil || *has {
				t.Errorf("%s: additionalProperties isn't false", pointer)
			}
			fields := slices.Sorted(maps.Keys(schema.Properties))
			if required := slices.Sorted(slices.Values(schema.Required)); !slices.Equal(required, fields) {
				t.Errorf("%s requires %v, want every field: %v", pointer, required, fields)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk the schemas: %v", err)
		}
		// A walk that finds too few schemas would pass without having looked.
		if objects < 14 {
			t.Errorf("found %d schemas with properties, want at least 14", objects)
		}
	})

	// The API refuses an empty value, and the minLength of a list's items says so in the document. Swagger UI 5.36.0
	// doesn't depend on it, since it leaves an emptied item out of its request with or without a minLength.
	t.Run("list items aren't empty", func(t *testing.T) {
		lists := 0
		for path, item := range document.Paths.Map() {
			for method, operation := range item.Operations() {
				for _, ref := range slices.Concat(item.Parameters, operation.Parameters) {
					parameter := ref.Value
					if parameter.Schema == nil || !parameter.Schema.Value.Type.Is("array") {
						continue
					}
					lists++
					if items := parameter.Schema.Value.Items; items == nil || items.Value.MinLength < 1 {
						t.Errorf("%s %s: the items of %s have no minLength", method, path, parameter.Name)
					}
				}
			}
		}
		if lists != 4 {
			t.Errorf("found %d list parameters, want 4", lists)
		}
	})

	// Swagger UI builds a missing example from the schema, where it takes the first value of an enum, so the answer for
	// "no offers yet" would say "ok". The validator has already checked that each example fits its schema.
	t.Run("examples", func(t *testing.T) {
		answers := []struct {
			path, code, mediaType string
			statuses              []string // what the example's "status" may say under this code
		}{
			{"/v1/offers", "200", "application/json", nil},
			{"/v1/offers", "400", "application/problem+json", []string{"400"}},
			{"/v1/health", "200", "application/json", []string{"ok", "degraded"}},
			{"/v1/health", "503", "application/json", []string{"starting", "failing"}},
		}
		for _, a := range answers {
			var example map[string]any
			if media := document.Paths.Value(a.path).Get.Responses.Value(a.code).Value.Content[a.mediaType]; media != nil {
				example, _ = media.Example.(map[string]any)
			}
			if example == nil {
				t.Errorf("GET %s: the %s answer has no %s example", a.path, a.code, a.mediaType)
				continue
			}
			if status := fmt.Sprint(example["status"]); a.statuses != nil && !slices.Contains(a.statuses, status) {
				t.Errorf("GET %s: the %s example's status is %s, want one of %v", a.path, a.code, status, a.statuses)
			}
			// A source waits at least its own interval after a reading before the next one, also after a failed one.
			sources, _ := example["sources"].([]any)
			if a.path == "/v1/health" && len(sources) == 0 {
				t.Errorf("GET %s: the %s example has no source", a.path, a.code)
			}
			for _, entry := range sources {
				source, _ := entry.(map[string]any)
				// A feed that failed after an earlier success waits from the failed reading.
				last := source["last_success"]
				if source["last_error"] != nil {
					last = source["last_attempt"]
				}
				lastTime, lastErr := time.Parse(time.RFC3339, fmt.Sprint(last))
				next, nextErr := time.Parse(time.RFC3339, fmt.Sprint(source["next_attempt"]))
				wait, waitErr := time.ParseDuration(fmt.Sprint(source["interval_seconds"]) + "s")
				if errors.Join(lastErr, nextErr, waitErr) != nil || next.Sub(lastTime) < wait {
					t.Errorf("GET %s: the %s example reads %v next at %v, want %v seconds or more after %v",
						a.path, a.code, source["source"], source["next_attempt"], source["interval_seconds"], last)
				}
			}
		}
	})
}
