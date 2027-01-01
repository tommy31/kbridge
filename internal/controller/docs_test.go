package controller

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// setupPages lists the example files that each page under docs repeats in its setup section.
var setupPages = map[string][]string{
	"cloudflare-dns.md":           {"secret-cloudflare.sh", "providerconfig-cloudflare.yaml"},
	"cloudflare-r2.md":            {"secret-cloudflare.sh", "providerconfig-cloudflare.yaml"},
	"cloudflare-secrets-store.md": {"secret-cloudflare.sh", "providerconfig-cloudflare.yaml"},
	"unifi-dns.md":                {"secret-unifi.sh", "providerconfig-unifi.yaml"},
	"unifi-network.md":            {"secret-unifi.sh", "providerconfig-unifi.yaml"},
	"unifi-port-forward.md":       {"secret-unifi.sh", "providerconfig-unifi-private.yaml"},
	"proxmox-vm.md":               {"secret-proxmox.sh", "providerconfig-proxmox.yaml"},
	"home-assistant.md":           {"secret-home-assistant.sh", "providerconfig-home-assistant.yaml"},
	"truenas.md":                  {"secret-truenas.sh", "providerconfig-truenas.yaml"},
	"helm.md":                     {"secret-cloudflare.sh", "providerconfig-cloudflare.yaml"},
	"sonarr.md":                   {"secret-sonarr.sh", "providerconfig-sonarr.yaml"},
	"radarr.md":                   {"secret-radarr.sh", "providerconfig-radarr.yaml"},
	"github.md":                   {"secret-github.sh", "providerconfig-github.yaml"},
	"holyarrs.md":                 {"secret-holyarrs.sh", "providerconfig-holyarrs.yaml"},
	"qbittorrent.md":              {"secret-qbittorrent.sh", "providerconfig-qbittorrent.yaml"},
	"operating.md":                {"secret-aws.sh", "providerconfig-aws.yaml", "secret-proxmox.sh"},
}

// TestDocsRepeatSetupExamples keeps the setup snippets of the documentation identical to the example files that the site and the tests use.
func TestDocsRepeatSetupExamples(t *testing.T) {
	used := map[string]bool{}
	for page, files := range setupPages {
		doc := readDoc(t, filepath.Join("..", "..", "docs", page))
		for _, f := range files {
			used[f] = true
			want := strings.TrimRight(readDoc(t, filepath.Join("..", "..", "docs", "examples", f)), "\n")
			if !strings.Contains(doc, want) {
				t.Errorf("%s does not hold the content of examples/%s", page, f)
			}
		}
	}
	for _, pattern := range []string{"secret-*.sh", "providerconfig-*.yaml"} {
		found, err := filepath.Glob(filepath.Join("..", "..", "docs", "examples", pattern))
		if err != nil || len(found) == 0 {
			t.Fatalf("examples %s: %v", pattern, err)
		}
		for _, f := range found {
			// The IRSA variant is a second way to authenticate, which the AWS section only links.
			if base := filepath.Base(f); !used[base] && base != "providerconfig-aws-irsa.yaml" {
				t.Errorf("examples/%s is not repeated in any documentation page", base)
			}
		}
	}
}

// shownExample finds a manifest that a page shows in full: the line above the block names its file.
var shownExample = regexp.MustCompile("`([a-z0-9-]+\\.yaml)`[^\n]*\n\n(?:[^\n`][^\n]*\n\n)?```yaml\n((?s:.*?))```")

// TestDocsShowExamplesInFull keeps every manifest that a page shows under the name of an example file identical to that file.
func TestDocsShowExamplesInFull(t *testing.T) {
	pages, err := filepath.Glob(filepath.Join("..", "..", "docs", "*.md"))
	if err != nil || len(pages) == 0 {
		t.Fatalf("documentation pages %v: %v", pages, err)
	}
	shown := 0
	for _, page := range pages {
		for _, m := range shownExample.FindAllStringSubmatch(readDoc(t, page), -1) {
			raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "examples", m[1])) // #nosec G304 -- the name matches a fixed pattern.
			if err != nil {
				continue
			}
			shown++
			if strings.TrimRight(string(raw), "\n") != strings.TrimRight(m[2], "\n") {
				t.Errorf("%s shows %s with a content that differs from examples/%s", filepath.Base(page), m[1], m[1])
			}
		}
	}
	if shown == 0 {
		t.Fatal("no page shows an example in full")
	}
	t.Logf("%d examples shown in full", shown)
}

// readDoc returns the content of a documentation file, and fails the test when it cannot be read.
func readDoc(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path) // #nosec G304 -- paths are built from the fixed lists of this test.
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
