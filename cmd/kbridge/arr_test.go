package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// arrShared lists the descriptors whose API is the same in Sonarr and in Radarr.
var arrShared = []string{
	"provider", "tag", "root-folder", "host-config", "quality-definition", "download-client", "metadata",
	"remote-path-mapping", "auto-tagging", "custom-format", "delay-profile",
}

// TestArrDescriptorsStayAligned fails when a shared descriptor changes for one of the two providers only.
func TestArrDescriptorsStayAligned(t *testing.T) {
	rename := strings.NewReplacer("sonarr", "radarr", "Sonarr", "Radarr")
	for _, name := range arrShared {
		sonarr := readDescriptor(t, "sonarr", name)
		if radarr := readDescriptor(t, "radarr", name); rename.Replace(sonarr) != radarr {
			t.Errorf("providers/radarr/%s.yaml differs from the Sonarr one: apply the change to both", name)
		}
	}
}

// readDescriptor returns the text of one shipped descriptor.
func readDescriptor(t *testing.T, provider, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "providers", provider, name+".yaml")) // #nosec G304 -- the names are constants of this file.
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
