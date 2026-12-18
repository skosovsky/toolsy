package openapi

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/skosovsky/toolsy"
)

func quoteSpec(schema string) string {
	const paths = `{"/a":{"get":{"operationId":"ping","responses":{"204":{"description":"empty"}}}},"/quote":{"post":{"operationId":"quote","requestBody":{"required":true,"content":{"application/json":{"schema":%s}}},"responses":{"200":{"description":"ok","content":{"application/json":{"schema":{"$ref":"#/components/schemas/Price"}}}}}}}}`
	return fixtureSpec(fmt.Sprintf(paths, schema), `{"schemas":{"Price":{"type":"integer","minimum":1}}}`)
}

func TestReferenceBoundary(t *testing.T) {
	// Arrange.
	var external atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { external.Add(1) }))
	defer other.Close()
	const ref = `{"$ref":"#/components/schemas/Price"}`
	for name, spec := range map[string]string{
		"yaml":        "openapi: 3.0.3\ninfo: {title: demo, version: '1'}\npaths: {}",
		"3.1":         strings.Replace(quoteSpec(ref), "3.0.3", "3.1.0", 1),
		"3.2.1":       strings.Replace(quoteSpec(ref), "3.0.3", "3.2.1", 1),
		"external":    quoteSpec(fmt.Sprintf(`{"$ref":"%s/spec"}`, other.URL)),
		"conflict":    quoteSpec(`{"$ref":"#/components/schemas/Price","type":"string"}`),
		"description": quoteSpec(`{"$ref":"#/components/schemas/Price","description":"other"}`),
		"cycle":       strings.Replace(quoteSpec(ref), `{"type":"integer","minimum":1}`, ref, 1),
		"recursive":   strings.Replace(quoteSpec(ref), `{"type":"integer","minimum":1}`, `{"type":"object","properties":{"price":`+ref+`}}`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			// Act.
			tools, err := discoverFixture(t, spec, nil)
			// Assert.
			if _, ok := errors.AsType[*UnsupportedError](err); !ok || len(tools) != 0 || external.Load() != 0 {
				t.Fatalf("tools=%d external=%d err=%v", len(tools), external.Load(), err)
			}
		})
	}
}

func TestReferencePrice(t *testing.T) {
	// Arrange.
	const exact = "9007199254740993"
	tools, err := discoverFixture(
		t,
		quoteSpec(`{"$ref":"#/components/schemas/Price"}`),
		func(w http.ResponseWriter, r *http.Request) {
			raw, e := io.ReadAll(r.Body)
			if e != nil || string(raw) != exact || r.URL.Path != "/quote" {
				t.Errorf("request %s: %s %v", r.URL.Path, raw, e)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, exact)
		},
	)
	if err != nil || len(tools) != 2 {
		t.Fatalf("discovery: %v", err)
	}
	var result string
	// Act.
	err = tools[1].Execute(
		t.Context(),
		toolsy.NewRunEnv(nil),
		toolsy.ToolInput{ArgsJSON: []byte(`{"body":` + exact + `}`)},
		func(c toolsy.Chunk) error { result += string(c.Data); return nil },
	)
	// Assert.
	if err != nil || result != exact {
		t.Fatalf("quote: %s %v", result, err)
	}
}

func TestReferenceLiterals(t *testing.T) {
	// Arrange. The same spelling has different roles in data and in a schema.
	const literal = `{"$ref":"#/components/schemas/Price","currency":"USD"}`
	for _, field := range []string{"default", "example", "enum"} {
		t.Run(field, func(t *testing.T) {
			value := literal
			if field == "enum" {
				value = "[" + value + "]"
			}
			spec := quoteSpec(fmt.Sprintf(`{"type":"object","%s":%s}`, field, value))
			// Act.
			tools, err := discoverFixture(t, spec, nil)
			// Assert.
			if err != nil || len(tools) != 2 {
				t.Fatalf("literal %s: %v", field, err)
			}
		})
	}
}

func TestReferenceUnusedComponents(t *testing.T) {
	// Arrange.
	const paths = `{"/a":{"get":{"responses":{"204":{"description":"ok"}}}}}`
	for name, components := range map[string]string{
		"extension-like names": `{"schemas":{"x-example":{"type":"object","properties":{"x-field":{"$ref":"#/components/schemas/x-example"}}}}}`,
		"self":                 `{"schemas":{"Extra":{"type":"object","properties":{"inner":{"$ref":"#/components/schemas/Extra"}}}}}`,
		"mutual":               `{"schemas":{"A":{"type":"array","items":{"$ref":"#/components/schemas/B"}},"B":{"allOf":[{"$ref":"#/components/schemas/A"}]}}}`,
		"named":                `{"schemas":{"example":{"type":"object","properties":{"default":{"$ref":"#/components/schemas/example","description":"ignored"}}}}}`,
		"response":             `{"responses":{"default":{"$ref":"#/components/responses/default"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			// Act.
			tools, err := discoverFixture(t, fixtureSpec(paths, components), nil)
			// Assert.
			if _, ok := errors.AsType[*UnsupportedError](err); !ok || len(tools) != 0 {
				t.Fatalf("tools=%d err=%v", len(tools), err)
			}
		})
	}
}

func TestReferenceMetadata(t *testing.T) {
	// Arrange.
	const data = `{"$ref":"#/components/schemas/Price","currency":"USD"}`
	const paths = `{"/a":{"get":{"operationId":"ping","responses":{"204":{"description":"ok"}}}}}`
	for name, spec := range map[string]string{
		"paths extension":     fixtureSpec(`{"x-extra":`+data+","+paths[1:], "{}"),
		"responses extension": fixtureSpec(strings.Replace(paths, `"204":`, `"x-extra":`+data+`,"204":`, 1), "{}"),
		"link body":           fixtureSpec(paths, `{"links":{"next":{"operationId":"ping","requestBody":`+data+`}}}`),
		"link parameters":     fixtureSpec(paths, `{"links":{"next":{"operationId":"ping","parameters":{"id":{"$ref":"literal"}}}}}`),
	} {
		t.Run(name, func(t *testing.T) {
			// Act.
			tools, err := discoverFixture(t, spec, nil)
			// Assert.
			if err != nil || len(tools) != 1 {
				t.Fatalf("tools=%d err=%v", len(tools), err)
			}
		})
	}
}

func TestReferenceNestedTargets(t *testing.T) {
	// Arrange. Moving an error response to components must preserve the catalog.
	const nested = `{"$ref":"#/components/schemas/B/properties/id"}`
	const bad = `{"description":"bad","content":{"application/json":{"schema":` + nested + `}}}`
	const paths = `{"/a":{"get":{"responses":{"204":{"description":"ok"},"400":%s}}}}`
	const components = `{"schemas":{"B":{"type":"object","properties":{"id":%s,"copy":` + nested + `}},"A":` + nested + `},"responses":{"Bad":%s}}`
	for _, tc := range []struct {
		name, response, definition, id string
		allowed                        bool
	}{
		{"inline", bad, `{"description":"unused"}`, `{"type":"integer"}`, true},
		{"component", `{"$ref":"#/components/responses/Bad"}`, bad, `{"type":"integer"}`, true},
		{"cycle", bad, `{"description":"unused"}`, nested, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := fixtureSpec(fmt.Sprintf(paths, tc.response), fmt.Sprintf(components, tc.id, tc.definition))
			// Act.
			tools, err := discoverFixture(t, spec, nil)
			// Assert.
			if tc.allowed {
				if err != nil || len(tools) != 1 {
					t.Fatalf("tools=%d err=%v", len(tools), err)
				}
			} else if _, ok := errors.AsType[*UnsupportedError](err); !ok || len(tools) != 0 {
				t.Fatalf("cycle: tools=%d err=%v", len(tools), err)
			}
		})
	}
}
