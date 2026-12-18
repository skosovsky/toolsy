package toolsygen

import (
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

func TestYAMLManifestUTF16Tags(t *testing.T) {
	t.Parallel()
	for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		for _, tag := range []string{"!!map", "!<tag:yaml.org,2002:map>", "!<!!map>"} {
			t.Run(order.String()+"/"+tag, func(t *testing.T) {
				t.Parallel()
				// Arrange. Include a surrogate pair before the explicit tag.
				units := utf16.Encode([]rune("\uFEFFname: item\r\n'🔧': " + tag + " {я: !!str value}"))
				data := make([]byte, len(units)*2)
				for i, unit := range units {
					order.PutUint16(data[2*i:], unit)
				}
				// Act.
				_, err := decodeYAMLManifest(data)
				// Assert.
				if (err != nil) != (tag == "!<!!map>") {
					t.Fatalf("tag %s: %v", tag, err)
				}
			})
		}
	}
}
