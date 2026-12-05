package descriptor

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseTemplate(t *testing.T) {
	tests := []struct {
		in       string
		params   []string
		rendered string
	}{
		{"", nil, ""},
		{"/plain", nil, "/plain"},
		{"{x}", []string{"x"}, "X"},
		{"/a/{x}/b/{y_2}", []string{"x", "y_2"}, "/a/X/b/Y_2"},
		{"https://{bucket}.s3.{region}.amazonaws.com", []string{"bucket", "region"}, "https://BUCKET.s3.REGION.amazonaws.com"},
	}
	upper := func(name string) (string, error) { return strings.ToUpper(name), nil }
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			tpl, err := ParseTemplate(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if got := tpl.Params(); !reflect.DeepEqual(got, tt.params) {
				t.Fatalf("Params() = %v, want %v", got, tt.params)
			}
			got, err := tpl.Render(upper)
			if err != nil || got != tt.rendered {
				t.Fatalf("Render() = %q, %v, want %q", got, err, tt.rendered)
			}
		})
	}
}

func TestParseTemplateErrors(t *testing.T) {
	tests := map[string]string{
		"/a/{x":    "unbalanced braces",
		"/a/x}":    "unbalanced braces",
		"/a/}{x}":  "unbalanced braces",
		"/a/{}":    "invalid placeholder",
		"/a/{1x}":  "invalid placeholder",
		"/a/{x-y}": "invalid placeholder",
	}
	for in, want := range tests {
		t.Run(in, func(t *testing.T) {
			if _, err := ParseTemplate(in); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("ParseTemplate(%q) error = %v, want %q", in, err, want)
			}
		})
	}
}

func TestRenderPropagatesResolveError(t *testing.T) {
	tpl, err := ParseTemplate("/a/{x}")
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if _, err := tpl.Render(func(string) (string, error) { return "", boom }); !errors.Is(err, boom) {
		t.Fatalf("Render() error = %v, want %v", err, boom)
	}
}
