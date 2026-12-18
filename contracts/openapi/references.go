package openapi

import "strings"

const (
	additionalPropertiesKeyword = "additionalProperties"
	contentKeyword              = "content"
	headersKeyword              = "headers"
	examplesKeyword             = "examples"
	parametersKeyword           = "parameters"
)

// Follow only positions that can contain references in OpenAPI 3.0.
// In particular Link parameters and requestBody, examples, defaults and
// extension payloads are data, regardless of how their keys are spelled.
type refKind uint8

const (
	refLeaf refKind = iota
	refPath
	refOperation
	refParameter
	refBody
	refResponse
	refCallback
	refMedia
	refEncoding
	refSchema
)

type refShape uint8

const (
	singleRef refShape = iota
	arrayRefs
	namedRefs
	extensibleRefs
)

type refField struct {
	key   string
	kind  refKind
	shape refShape
}

func (kind refKind) fields() []refField {
	switch kind {
	case refPath:
		return []refField{
			{"get", refOperation, singleRef},
			{"put", refOperation, singleRef},
			{"post", refOperation, singleRef},
			{
				"delete",
				refOperation,
				singleRef,
			},
			{"options", refOperation, singleRef},
			{"head", refOperation, singleRef},
			{
				"patch",
				refOperation,
				singleRef,
			},
			{"trace", refOperation, singleRef},
			{parametersKeyword, refParameter, arrayRefs},
		}
	case refOperation:
		return []refField{
			{parametersKeyword, refParameter, arrayRefs},
			{"requestBody", refBody, singleRef},
			{"responses", refResponse, extensibleRefs},
			{"callbacks", refCallback, namedRefs},
		}
	case refParameter:
		return []refField{
			{"schema", refSchema, singleRef},
			{contentKeyword, refMedia, namedRefs},
			{examplesKeyword, refLeaf, namedRefs},
		}
	case refBody:
		return []refField{{contentKeyword, refMedia, namedRefs}}
	case refResponse:
		return []refField{
			{headersKeyword, refParameter, namedRefs},
			{contentKeyword, refMedia, namedRefs},
			{"links", refLeaf, namedRefs},
		}
	case refMedia:
		return []refField{
			{"schema", refSchema, singleRef},
			{examplesKeyword, refLeaf, namedRefs},
			{"encoding", refEncoding, namedRefs},
		}
	case refEncoding:
		return []refField{{headersKeyword, refParameter, namedRefs}}
	case refSchema:
		return []refField{
			{propertiesKeyword, refSchema, namedRefs},
			{"items", refSchema, singleRef},
			{additionalPropertiesKeyword, refSchema, singleRef},
			{"not", refSchema, singleRef},
			{"allOf", refSchema, arrayRefs},
			{"anyOf", refSchema, arrayRefs},
			{"oneOf", refSchema, arrayRefs},
		}
	case refLeaf, refCallback:
		return nil
	}
	return nil
}

// Collect edges once per component, even outside the operation filter.
func checkReferences(source map[string]any) error {
	if err := collectEntries(source["paths"], refPath, true, nil); err != nil {
		return err
	}
	componentKinds := map[string]refKind{
		"schemas": refSchema, parametersKeyword: refParameter, headersKeyword: refParameter,
		"requestBodies": refBody, "responses": refResponse, "callbacks": refCallback,
		examplesKeyword: refLeaf, "links": refLeaf, "securitySchemes": refLeaf,
	}

	edges := map[string][]string{}
	components := object(source["components"])
	for category, kind := range componentKinds {
		for name, value := range object(components[category]) {
			var refs []string
			if err := collectReferences(value, kind, &refs); err != nil {
				return err
			}
			edges["#/components/"+category+"/"+name] = refs
		}
	}
	return checkComponentGraph(edges)
}

func collectEntries(value any, kind refKind, extensions bool, refs *[]string) error {
	for key, child := range object(value) {
		if extensions && strings.HasPrefix(key, "x-") {
			continue
		}
		if err := collectReferences(child, kind, refs); err != nil {
			return err
		}
	}
	return nil
}

func collectReferences(value any, kind refKind, refs *[]string) error {
	node := object(value)
	if node == nil {
		return nil
	}
	if ref, ok := node["$ref"]; ok {
		if len(node) != 1 {
			return unsupported("component references cannot have sibling fields")
		}
		pointer := stringValue(ref)
		if !strings.HasPrefix(pointer, "#/components/") {
			return unsupported("external or non-component reference " + pointer)
		}
		if refs != nil {
			*refs = append(*refs, pointer)
		}
		return nil
	}
	if kind == refCallback {
		return collectEntries(node, refPath, true, refs)
	}
	for _, field := range kind.fields() {
		if child, ok := node[field.key]; ok {
			if err := field.collect(child, refs); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f refField) collect(value any, refs *[]string) error {
	switch f.shape {
	case namedRefs, extensibleRefs:
		return collectEntries(value, f.kind, f.shape == extensibleRefs, refs)
	case arrayRefs:
		elements, _ := value.([]any)
		for _, element := range elements {
			if err := collectReferences(element, f.kind, refs); err != nil {
				return err
			}
		}
		return nil
	case singleRef:
		return collectReferences(value, f.kind, refs)
	default:
		return unsupported("invalid reference field")
	}
}

func checkComponentGraph(edges map[string][]string) error {
	// Remove one layer of leaves at a time without expanding shared schemas.
	pending := map[string]int{}
	parents := map[string][]string{}
	var leaves []string
	for name, refs := range edges {
		pending[name] = len(refs)
		if len(refs) == 0 {
			leaves = append(leaves, name)
		}
		for _, ref := range refs {
			if _, ok := edges[ref]; !ok {
				return unsupported("unresolved component " + ref)
			}
			parents[ref] = append(parents[ref], name)
		}
	}
	return removeLeaves(pending, parents, leaves)
}

func removeLeaves(pending map[string]int, parents map[string][]string, leaves []string) error {
	for depth := 0; len(leaves) > 0; depth++ {
		if depth > maxProjectionDepth {
			return unsupported("reference depth limit")
		}
		var next []string
		for _, leaf := range leaves {
			delete(pending, leaf)
			for _, parent := range parents[leaf] {
				pending[parent]--
				if pending[parent] == 0 {
					next = append(next, parent)
				}
			}
		}
		leaves = next
	}
	if len(pending) != 0 {
		return unsupported("component reference cycle")
	}
	return nil
}
