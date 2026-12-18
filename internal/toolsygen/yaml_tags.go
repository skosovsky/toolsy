package toolsygen

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"

	"go.yaml.in/yaml/v4"
)

// yaml.Node normalizes both !!map and the unrelated local URI !<!!map>
// to the same Tag. Inspect only explicit node properties, in source order.
// YAML positions count Unicode characters starting at one.
type yamlTagReader struct {
	rest         string
	line, column int
}

func (r *yamlTagReader) check(data []byte, node *yaml.Node) error {
	if node.Style&yaml.TaggedStyle == 0 {
		return nil
	}
	if r.line == 0 {
		source := yamlSourceText(data)
		yamlBreaks := strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")
		r.rest = yamlBreaks.Replace(source)
		r.line, r.column = 1, 1
		if hasTagDirective(r.rest) {
			return errors.New("YAML tag directives are outside the manifest subset")
		}
	}
	source := r.at(node.Line, node.Column)
	if node.Anchor != "" {
		if tail, ok := strings.CutPrefix(source, "&"+node.Anchor); ok {
			source = skipYAMLSeparation(tail)
		}
	}
	name, core := strings.CutPrefix(node.Tag, "!!")
	if core && (strings.HasPrefix(source, node.Tag) || strings.HasPrefix(source, "!<tag:yaml.org,2002:"+name+">")) {
		return nil
	}
	return fmt.Errorf("unsupported YAML tag at %d:%d", node.Line, node.Column)
}

func (r *yamlTagReader) at(line, column int) string {
	for i, c := range r.rest {
		if r.line == line && r.column == column {
			r.rest = r.rest[i:]
			return r.rest
		}
		if c == '\n' {
			r.line++
			r.column = 1
		} else {
			r.column++
		}
	}
	return ""
}

func skipYAMLSeparation(s string) string {
	for {
		s = strings.TrimLeft(s, " \t\n")
		if !strings.HasPrefix(s, "#") {
			return s
		}
		_, s, _ = strings.Cut(s, "\n")
	}
}

func hasTagDirective(s string) bool {
	for line := range strings.SplitSeq(s, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "%TAG ") || strings.HasPrefix(line, "%TAG\t") {
			return true
		}
		if line != "" && !strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "%") {
			break
		}
	}
	return false
}

// yaml.Load has already validated the encoding. Match its BOM handling so
// that the source cursor counts code points in the same text as the parser.
func yamlSourceText(data []byte) string {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	default:
		return strings.TrimPrefix(string(data), "\uFEFF")
	}
	data = data[2:]
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = order.Uint16(data[i*2:])
	}
	return string(utf16.Decode(units))
}
