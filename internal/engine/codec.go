package engine

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"kbridge/internal/descriptor"
)

// maxXMLDepth bounds recursion when decoding hostile or broken XML.
const maxXMLDepth = 64

var xmlNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]*$`)

// Decode parses a body in the encoding of a provider; an empty body yields nil.
func Decode(enc descriptor.Encoding, raw []byte) (any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	if enc == descriptor.EncodingXML {
		return decodeXML(raw)
	}
	return decodeJSON(raw)
}

// Encode renders a body in the encoding of a provider.
func Encode(enc descriptor.Encoding, v any) ([]byte, error) {
	if enc == descriptor.EncodingXML {
		return encodeXML(v)
	}
	return json.Marshal(v)
}

// decodeJSON parses one JSON value and turns integral numbers into int64, so that they
// compare equal to the integer fields of a spec.
func decodeJSON(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after the JSON value")
	}
	return normalizeNumbers(v), nil
}

// normalizeNumbers replaces json.Number values with int64 or float64.
func normalizeNumbers(v any) any {
	switch val := v.(type) {
	case json.Number:
		if i, err := val.Int64(); err == nil {
			return i
		}
		f, _ := val.Float64()
		return f
	case map[string]any:
		for k, x := range val {
			val[k] = normalizeNumbers(x)
		}
	case []any:
		for i, x := range val {
			val[i] = normalizeNumbers(x)
		}
	}
	return v
}

// encodeXML writes a map with exactly one root key as an XML document. Maps become child
// elements in key order, lists become repeated elements and scalars become text.
func encodeXML(v any) ([]byte, error) {
	m, ok := v.(map[string]any)
	if !ok || len(m) != 1 {
		return nil, errors.New("XML body must be a map with exactly one root element")
	}
	var buf bytes.Buffer
	enc := xml.NewEncoder(&buf)
	for name, val := range m {
		if err := writeXML(enc, name, val); err != nil {
			return nil, err
		}
	}
	if err := enc.Flush(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeXML writes one element, or one element per item when v is a list.
func writeXML(enc *xml.Encoder, name string, v any) error {
	if !xmlNameRe.MatchString(name) {
		return fmt.Errorf("invalid XML element name %q", name)
	}
	if list, ok := v.([]any); ok {
		for _, item := range list {
			if err := writeXML(enc, name, item); err != nil {
				return err
			}
		}
		return nil
	}
	start := xml.StartElement{Name: xml.Name{Local: name}}
	if err := enc.EncodeToken(start); err != nil {
		return err
	}
	switch val := v.(type) {
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(val)) {
			if err := writeXML(enc, k, val[k]); err != nil {
				return err
			}
		}
	case nil:
	case float64:
		if err := enc.EncodeToken(xml.CharData(strconv.FormatFloat(val, 'f', -1, 64))); err != nil {
			return err
		}
	default:
		if err := enc.EncodeToken(xml.CharData(fmt.Sprint(val))); err != nil {
			return err
		}
	}
	return enc.EncodeToken(start.End())
}

// decodeXML turns an XML document into nested maps keyed by element name: repeated
// elements become lists, text-only elements strings and empty elements empty maps.
// Attributes and namespaces are ignored.
func decodeXML(raw []byte) (any, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if start, ok := tok.(xml.StartElement); ok {
			v, err := decodeElement(dec, 1)
			if err != nil {
				return nil, err
			}
			return map[string]any{start.Name.Local: v}, nil
		}
	}
}

// decodeElement reads the content of the element whose start tag was just consumed.
func decodeElement(dec *xml.Decoder, depth int) (any, error) {
	if depth > maxXMLDepth {
		return nil, fmt.Errorf("XML nesting exceeds %d levels", maxXMLDepth)
	}
	children := map[string]any{}
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			v, err := decodeElement(dec, depth+1)
			if err != nil {
				return nil, err
			}
			addChild(children, t.Name.Local, v)
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if len(children) > 0 {
				return children, nil
			}
			if strings.TrimSpace(text.String()) != "" {
				return text.String(), nil
			}
			return map[string]any{}, nil
		}
	}
}

// addChild stores a child value and turns a repeated element into a list. Element values
// are never lists themselves, so an existing list always means a repeated element.
func addChild(children map[string]any, name string, v any) {
	prev, seen := children[name]
	switch list, isList := prev.([]any); {
	case !seen:
		children[name] = v
	case isList:
		children[name] = append(list, v)
	default:
		children[name] = []any{prev, v}
	}
}
