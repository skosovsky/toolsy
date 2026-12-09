package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"slices"

	tekuri "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/skosovsky/toolsy/internal/jsonschemax"
)

const (
	inlineFileKeyword        = "x-mcp-file"
	inlineFileSchemaResource = "https://toolsy.invalid/schemas/wire-schema"
	jsonSchemaObject         = "object"
	jsonSchemaString         = "string"
	fileFieldMIME            = "mimeType"
	fileFieldName            = "name"
	fileFieldData            = "data"
	fileFieldDigest          = "digest"
	fileIDMaxLength          = 128
)

const inlineFileShape = `{
  "type":"object",
  "x-mcp-file":{},
  "required":["id","mimeType","size"],
  "properties":{
    "id":{"type":"string","minLength":1,"maxLength":128},
    "name":{"type":"string"},
    "mimeType":{"type":"string"},
    "size":{"type":"integer","minimum":0},
    "digest":{
      "type":"object",
      "required":["algorithm","value"],
      "properties":{"algorithm":{"const":"sha-256"},"value":{"type":"string"}}
    },
    "data":{"type":"string"}
  }
}`

// InlineFileInputSchema returns a fresh MCP Files draft argument schema.
// Customize the descriptor under x-mcp-file and add application constraints
// before registering the tool. Export publishes the registered schema as is.
func InlineFileInputSchema() map[string]any {
	var schema map[string]any
	// This package-owned literal is always valid JSON.
	if err := json.Unmarshal([]byte(inlineFileShape), &schema); err != nil {
		panic(err)
	}
	return schema
}

type inlineFileDescriptor struct {
	maxSize *int64
}

// File semantics are checked after JSON Schema selects the applicable branches.
func (inlineFileDescriptor) Validate(*tekuri.ValidatorContext, any) {}

//nolint:nilnil // Tools without Files annotations need no adapter validator.
func compileInlineFiles(raw []byte) (*inlineExportSchema, error) {
	if !bytes.Contains(raw, []byte(`"x-mcp-file"`)) {
		return nil, nil
	}
	value, err := jsonschemax.Decode(raw)
	if err != nil {
		return nil, err
	}
	compiler := tekuri.NewCompiler()
	compiler.DefaultDraft(tekuri.Draft2020)
	// The default compiler has no external URL loader.
	compiler.RegisterVocabulary(&tekuri.Vocabulary{ //nolint:exhaustruct_v5 // The vocabulary adds no schema positions.
		URL:     "https://toolsy.invalid/vocabularies/mcp-inline-files",
		Compile: compileInlineFileDescriptor,
	})
	compiler.AssertVocabs()
	if addErr := compiler.AddResource(inlineFileSchemaResource, value); addErr != nil {
		return nil, addErr
	}
	schema, err := compiler.Compile(inlineFileSchemaResource)
	if err != nil {
		return nil, err
	}
	scan := newInlineSchemaScan()
	if scanErr := scan.visit(schema, inlineSchemaRoot); scanErr != nil {
		return nil, scanErr
	}
	if len(scan.marks) == 0 {
		return nil, nil
	}
	if scan.unsupportedReference {
		return nil, errors.New("MCP Files argument schemas require Draft 2020-12 and static references")
	}
	return &inlineExportSchema{root: schema, filePaths: scan.filePaths()}, nil
}

func compileInlineFileDescriptor(_ *tekuri.CompilerContext, schema map[string]any) (tekuri.SchemaExt, error) {
	raw, marked := schema[inlineFileKeyword]
	if !marked {
		return nil, nil //nolint:nilnil // The vocabulary API uses nil for an absent annotation.
	}
	if !declaresInlineFileShape(schema) {
		return nil, errors.New("x-mcp-file must declare FileInput fields; use mcp.InlineFileInputSchema")
	}
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("x-mcp-file must be an object")
	}
	var descriptor inlineFileDescriptor
	if limit, present := fields["maxSize"]; present {
		value, ok := limit.(json.Number)
		if !ok {
			return nil, errors.New("x-mcp-file maxSize must be a non-negative integer")
		}
		maxSize, valid := inlineInt64(value)
		if !valid || maxSize < 0 {
			return nil, errors.New("x-mcp-file maxSize must be a non-negative int64")
		}
		descriptor.maxSize = &maxSize
	}
	if accept, present := fields["accept"]; present {
		list, ok := accept.([]any)
		if !ok {
			return nil, errors.New("x-mcp-file accept must be an array of strings")
		}
		for _, entry := range list {
			if _, ok := entry.(string); !ok {
				return nil, errors.New("x-mcp-file accept must be an array of strings")
			}
		}
	}
	return descriptor, nil
}

// The base shape is explicit at the annotation for clients examining the
// object directly. Tools can still add arbitrary JSON Schema constraints.
func declaresInlineFileShape(schema map[string]any) bool {
	properties, _ := schema["properties"].(map[string]any)
	if !declaresInlineFields(
		schema,
		properties,
		map[string]string{"id": jsonSchemaString, fileFieldMIME: jsonSchemaString, "size": "integer"},
	) {
		return false
	}
	id, _ := properties["id"].(map[string]any)
	size, _ := properties["size"].(map[string]any)
	return inlineSchemaBound(id["minLength"], 1, fileIDMaxLength) &&
		inlineSchemaBound(id["maxLength"], 1, fileIDMaxLength) &&
		inlineSchemaBound(size["minimum"], 0, math.MaxInt64) &&
		declaresInlineOptionalFields(schema, properties)
}

func declaresInlineFields(schema, properties map[string]any, fields map[string]string) bool {
	if schema["type"] != jsonSchemaObject {
		return false
	}
	required, _ := schema["required"].([]any)
	for name, typ := range fields {
		if !slices.Contains(required, any(name)) || !hasInlineSchemaType(properties[name], typ) {
			return false
		}
	}
	return true
}

func declaresInlineOptionalFields(schema, properties map[string]any) bool {
	for name, typ := range map[string]string{fileFieldName: jsonSchemaString, fileFieldData: jsonSchemaString, fileFieldDigest: jsonSchemaObject} {
		property, declared := properties[name]
		patterns, _ := schema["patternProperties"].(map[string]any)
		if !declared && schema["additionalProperties"] == false && len(patterns) == 0 {
			continue
		}
		if property == false {
			continue
		}
		if !hasInlineSchemaType(property, typ) {
			return false
		}
		if name == fileFieldDigest {
			digest, _ := property.(map[string]any)
			fields, _ := digest["properties"].(map[string]any)
			algorithm, _ := fields["algorithm"].(map[string]any)
			required, _ := digest["required"].([]any)
			if algorithm["const"] != "sha-256" || !hasInlineSchemaType(fields["value"], jsonSchemaString) ||
				!slices.Contains(required, any("algorithm")) || !slices.Contains(required, any("value")) {
				return false
			}
		}
	}
	return true
}

func hasInlineSchemaType(schema any, typ string) bool {
	value, ok := schema.(map[string]any)
	return ok && value["type"] == typ
}

func inlineSchemaBound(value any, minimum, maximum int64) bool {
	number, ok := value.(json.Number)
	if !ok {
		return false
	}
	bound, valid := inlineInt64(number)
	return valid && bound >= minimum && bound <= maximum
}

type inlineSchemaPosition uint8

const (
	inlineSchemaBlocked inlineSchemaPosition = iota
	inlineSchemaRoot
	inlineSchemaArgument
)

type inlineSchemaNode struct {
	schema   *tekuri.Schema
	position inlineSchemaPosition
}

type inlineExportSchema struct {
	root      *tekuri.Schema
	filePaths map[*tekuri.Schema]struct{}
}

type inlineSchemaScan struct {
	visited              map[inlineSchemaNode]struct{}
	marks                []*tekuri.Schema
	parents              map[*tekuri.Schema][]*tekuri.Schema
	unsupportedReference bool
}

func newInlineSchemaScan() inlineSchemaScan {
	return inlineSchemaScan{
		visited: make(map[inlineSchemaNode]struct{}), marks: nil,
		parents: make(map[*tekuri.Schema][]*tekuri.Schema), unsupportedReference: false,
	}
}

func (s *inlineSchemaScan) filePaths() map[*tekuri.Schema]struct{} {
	paths := make(map[*tekuri.Schema]struct{})
	path := slices.Clone(s.marks)
	for index := 0; index < len(path); index++ {
		node := path[index]
		if _, seen := paths[node]; !seen {
			paths[node] = struct{}{}
			path = append(path, s.parents[node]...)
		}
	}
	return paths
}

func (s *inlineSchemaScan) visitChild(parent, child *tekuri.Schema, position inlineSchemaPosition) error {
	if child == nil {
		return nil
	}
	if position != inlineSchemaBlocked {
		s.parents[child] = append(s.parents[child], parent)
	}
	return s.visit(child, position)
}

func (s *inlineSchemaScan) visit(schema *tekuri.Schema, position inlineSchemaPosition) error {
	if schema == nil {
		return nil
	}
	node := inlineSchemaNode{schema: schema, position: position}
	if _, seen := s.visited[node]; seen {
		return nil
	}
	s.visited[node] = struct{}{}
	if schema.DynamicRef != nil || schema.RecursiveRef != nil || schema.DraftVersion != 2020 {
		s.unsupportedReference = true
	}
	for _, extension := range schema.Extensions {
		if _, marked := extension.(inlineFileDescriptor); marked {
			if position != inlineSchemaArgument {
				return errors.New("x-mcp-file is outside a supported argument schema position")
			}
			s.marks = append(s.marks, schema)
		}
	}
	return s.visitChildren(schema, position)
}

func (s *inlineSchemaScan) visitChildren(schema *tekuri.Schema, position inlineSchemaPosition) error {
	for _, group := range [][]*tekuri.Schema{schema.AllOf, schema.AnyOf, schema.OneOf, {schema.Ref, schema.Then, schema.Else}} {
		for _, child := range group {
			if err := s.visitChild(schema, child, position); err != nil {
				return err
			}
		}
	}
	argument := inlineSchemaBlocked
	if position != inlineSchemaBlocked {
		argument = inlineSchemaArgument
	}
	for _, child := range schema.Properties {
		if err := s.visitChild(schema, child, argument); err != nil {
			return err
		}
	}
	for _, child := range append(slices.Clone(schema.PrefixItems), schema.Items2020) {
		if err := s.visitChild(schema, child, argument); err != nil {
			return err
		}
	}
	return s.visitUnsupported(schema)
}

// The SDK supports the full JSON Schema language. Reject file markings in
// positions outside the adapter's instance walker even if reached by a ref.
func (s *inlineSchemaScan) visitUnsupported(schema *tekuri.Schema) error {
	additionalProperties, _ := schema.AdditionalProperties.(*tekuri.Schema)
	additionalItems, _ := schema.AdditionalItems.(*tekuri.Schema)
	children := []*tekuri.Schema{
		schema.Not,
		schema.If,
		schema.Contains,
		schema.PropertyNames,
		additionalProperties,
		additionalItems,
		schema.UnevaluatedProperties,
		schema.UnevaluatedItems,
		schema.ContentSchema,
		schema.RecursiveRef,
	}
	if schema.DynamicRef != nil {
		children = append(children, schema.DynamicRef.Ref)
	}
	switch items := schema.Items.(type) {
	case *tekuri.Schema:
		children = append(children, items)
	case []*tekuri.Schema:
		children = append(children, items...)
	}
	for _, dependency := range schema.Dependencies {
		if child, ok := dependency.(*tekuri.Schema); ok {
			children = append(children, child)
		}
	}
	for _, child := range schema.PatternProperties {
		children = append(children, child)
	}
	for _, child := range schema.DependentSchemas {
		children = append(children, child)
	}
	for _, child := range children {
		if err := s.visit(child, inlineSchemaBlocked); err != nil {
			return err
		}
	}
	return nil
}
