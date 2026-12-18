package toolsygen

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/skosovsky/toolsy/internal/jsonschemax"
)

// decodeYAMLManifest preserves JSON number precision and bounds the syntax tree
// before converting it. YAML aliases and non-JSON tags are outside the subset.
func decodeYAMLManifest(data []byte) (any, error) {
	var node yaml.Node
	if err := yaml.Load(data, &node); err != nil {
		return nil, err
	}
	var decoder yamlManifestDecoder
	decoder.source = data
	return decoder.value(&node, 0)
}

type yamlManifestDecoder struct {
	source []byte
	nodes  int
	tags   yamlTagReader
}

func (d *yamlManifestDecoder) value(node *yaml.Node, depth int) (any, error) {
	d.nodes++
	if depth > 128 || d.nodes > 100_000 {
		return nil, errors.New("manifest YAML exceeds depth/node limits")
	}
	if err := d.tags.check(d.source, node); err != nil {
		return nil, err
	}
	switch node.Kind {
	case yaml.StreamNode:
		return nil, errors.New("manifest YAML must contain exactly one document")
	case yaml.DocumentNode:
		if len(node.Content) != 1 {
			return nil, errors.New("manifest YAML must contain one document")
		}
		return d.value(node.Content[0], depth+1)
	case yaml.MappingNode:
		if node.Tag != "!!map" {
			return nil, fmt.Errorf("unsupported YAML mapping tag %q", node.Tag)
		}
		return d.mapping(node, depth)
	case yaml.SequenceNode:
		if node.Tag != "!!seq" {
			return nil, fmt.Errorf("unsupported YAML sequence tag %q", node.Tag)
		}
		out := make([]any, len(node.Content))
		for i, child := range node.Content {
			value, err := d.value(child, depth+1)
			if err != nil {
				return nil, err
			}
			out[i] = value
		}
		return out, nil
	case yaml.ScalarNode:
		return yamlJSONScalar(node)
	case yaml.AliasNode:
		return nil, fmt.Errorf("manifest YAML aliases and node kind %d are unsupported", node.Kind)
	default:
		return nil, fmt.Errorf("manifest YAML aliases and node kind %d are unsupported", node.Kind)
	}
}

func (d *yamlManifestDecoder) mapping(node *yaml.Node, depth int) (any, error) {
	out := make(map[string]any, len(node.Content)/2)
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			return nil, errors.New("manifest YAML mapping keys must be strings")
		}
		if err := d.tags.check(d.source, key); err != nil {
			return nil, err
		}
		if _, exists := out[key.Value]; exists {
			return nil, fmt.Errorf("manifest YAML duplicate key %q", key.Value)
		}
		value, err := d.value(node.Content[i+1], depth+1)
		if err != nil {
			return nil, err
		}
		out[key.Value] = value
	}
	return out, nil
}

func yamlJSONScalar(node *yaml.Node) (any, error) {
	switch node.Tag {
	case "!!str":
		return node.Value, nil
	case "!!null":
		switch node.Value {
		case "", "~", jsonNull, "Null", "NULL":
		default:
			return nil, fmt.Errorf("unsupported YAML null %q", node.Value)
		}
		return nil, nil //nolint:nilnil // JSON null is a valid scalar representation.
	case "!!bool":
		switch node.Value {
		case "true", "True", "TRUE":
			return true, nil
		case "false", "False", "FALSE":
			return false, nil
		default:
			return nil, fmt.Errorf("unsupported YAML boolean %q", node.Value)
		}
	case "!!int":
		n, ok := new(big.Int).SetString(node.Value, 0)
		if !ok {
			return nil, fmt.Errorf("unsupported YAML integer %q", node.Value)
		}
		return json.Number(n.String()), nil
	case "!!float":
		return yamlJSONFloat(node.Value)
	default:
		return nil, fmt.Errorf("unsupported YAML tag %q", node.Tag)
	}
}

// Check the original spelling before removing separators and adding missing zeros.
const digits = `[0-9](_?[0-9])*`

var yamlFloat = regexp.MustCompile(
	`^[+-]?(` + digits + `(\.(` + digits + `)?)?|\.` + digits + `)([eE][+-]?` + digits + `)?$`,
)

func yamlJSONFloat(input string) (any, error) {
	if !yamlFloat.MatchString(input) {
		return nil, fmt.Errorf("unsupported YAML float %q", input)
	}
	raw := strings.ReplaceAll(input, "_", "")
	raw = strings.TrimPrefix(raw, "+")
	if strings.HasPrefix(raw, ".") {
		raw = "0" + raw
	}
	if strings.HasPrefix(raw, "-.") {
		raw = "-0" + raw[1:]
	}
	if strings.HasSuffix(raw, ".") {
		raw += "0"
	}
	value, err := jsonschemax.Decode([]byte(raw))
	if err != nil {
		return nil, fmt.Errorf("unsupported YAML JSON number %q: %w", input, err)
	}
	if _, ok := value.(json.Number); !ok {
		return nil, fmt.Errorf("unsupported YAML number %q", input)
	}
	return value, nil
}
