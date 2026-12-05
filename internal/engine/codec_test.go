package engine

import (
	"reflect"
	"strings"
	"testing"

	"kbridge/internal/descriptor"
)

func TestDecodeJSON(t *testing.T) {
	got, err := decode(descriptor.EncodingJSON, []byte(`{"i": 3, "f": 1.5, "l": [1, {"n": 2}], "big": 1e400}`))
	if err != nil {
		t.Fatal(err)
	}
	m := got.(map[string]any)
	if m["i"] != int64(3) || m["f"] != 1.5 || !reflect.DeepEqual(m["l"], []any{int64(1), map[string]any{"n": int64(2)}}) {
		t.Fatalf("decode() = %#v", got)
	}
	if v, err := decode(descriptor.EncodingJSON, []byte("  \n")); v != nil || err != nil {
		t.Fatalf("empty body = %v, %v", v, err)
	}
	if _, err := decode(descriptor.EncodingJSON, []byte("{")); err == nil {
		t.Fatal("invalid JSON accepted")
	}
}

func TestEncodeXML(t *testing.T) {
	tests := []struct {
		in   map[string]any
		want string
	}{
		{
			map[string]any{"Tagging": map[string]any{"TagSet": map[string]any{"Tag": []any{
				map[string]any{"Value": "1", "Key": "a"},
				map[string]any{"Key": "b", "Value": "2"},
			}}}},
			"<Tagging><TagSet><Tag><Key>a</Key><Value>1</Value></Tag><Tag><Key>b</Key><Value>2</Value></Tag></TagSet></Tagging>",
		},
		{
			map[string]any{"R": map[string]any{"A": int64(3), "B": 1.5, "C": true, "D": nil, "E": "<&>"}},
			"<R><A>3</A><B>1.5</B><C>true</C><D></D><E>&lt;&amp;&gt;</E></R>",
		},
	}
	for _, tt := range tests {
		got, err := encodeXML(tt.in)
		if err != nil || string(got) != tt.want {
			t.Fatalf("encodeXML() = %s, %v\nwant %s", got, err, tt.want)
		}
	}
}

func TestEncodeXMLErrors(t *testing.T) {
	for name, in := range map[string]any{
		"not a map":    []any{1},
		"two roots":    map[string]any{"A": 1, "B": 2},
		"invalid name": map[string]any{"a b": 1},
		"nested name":  map[string]any{"A": map[string]any{"1x": 1}},
		"list item":    map[string]any{"A": map[string]any{"B": []any{map[string]any{"?": 1}}}},
	} {
		if _, err := encodeXML(in); err == nil {
			t.Fatalf("%s: encodeXML() succeeded", name)
		}
	}
}

func TestDecodeXML(t *testing.T) {
	tests := []struct {
		name, in string
		want     any
	}{
		{"s3 versioning", `<?xml version="1.0"?><VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Enabled</Status></VersioningConfiguration>`,
			map[string]any{"VersioningConfiguration": map[string]any{"Status": "Enabled"}}},
		{"empty element", `<VersioningConfiguration xmlns="x"/>`, map[string]any{"VersioningConfiguration": map[string]any{}}},
		{"repeated", "<T><S>\n  <Tag><K>a</K></Tag>\n  <Tag><K>b</K></Tag>\n  <Tag><K>c</K></Tag>\n</S></T>",
			map[string]any{"T": map[string]any{"S": map[string]any{"Tag": []any{
				map[string]any{"K": "a"}, map[string]any{"K": "b"}, map[string]any{"K": "c"},
			}}}}},
		{"single", "<T><Tag><K>a</K></Tag></T>", map[string]any{"T": map[string]any{"Tag": map[string]any{"K": "a"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decode(descriptor.EncodingXML, []byte(tt.in))
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("decode() = %#v, %v", got, err)
			}
		})
	}
}

func TestDecodeXMLErrors(t *testing.T) {
	deep := strings.Repeat("<a>", maxXMLDepth+1) + strings.Repeat("</a>", maxXMLDepth+1)
	for name, in := range map[string]string{
		"too deep":   deep,
		"malformed":  "<a><b></a>",
		"no root":    "<!-- nothing -->",
		"unfinished": "<a><b>",
	} {
		if _, err := decode(descriptor.EncodingXML, []byte(in)); err == nil {
			t.Fatalf("%s: decode() succeeded", name)
		}
	}
}
