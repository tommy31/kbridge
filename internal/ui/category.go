package ui

import (
	"maps"
	"slices"
	"strings"

	"kbridge/internal/api"
	"kbridge/internal/inventory"
)

// otherCategory holds the providers that nothing classifies.
const otherCategory = "Other"

// categoryView groups the providers of one use.
type categoryView struct {
	Name      string   `json:"name"`
	Providers []string `json:"providers"`
}

// knownCategories sorts the usual providers by what they are mostly used for, in the order of the page. A provider of your own
// takes its category from the annotation of its ProviderConfig.
var knownCategories = []categoryView{
	{"Hypervisors", []string{"proxmox", "vsphere", "xcp-ng", "harvester", "incus"}},
	{"Storage", []string{"truenas", "synology", "minio", "ceph"}},
	{"Cloud", []string{"aws", "azure", "gcp", "hetzner", "ovh", "scaleway", "digitalocean"}},
	{"Network", []string{"unifi", "opnsense", "pfsense", "mikrotik", "netbox"}},
	{"DNS and CDN", []string{"cloudflare", "powerdns", "pi-hole", "adguard-home", "fastly"}},
	{"Identity and secrets", []string{"authentik", "keycloak", "vault"}},
	{"Databases", []string{"postgresql", "mysql", "mongodb"}},
	{"Monitoring", []string{"grafana", "uptime-kuma", "datadog"}},
	{"Developer tools", []string{"github", "gitlab", "forgejo", "harbor"}},
	{"Home automation", []string{"home-assistant"}},
}

// categories sorts the providers of the cluster into every known category, even one that stays empty: the map also uses them for
// what kbridge does not manage. The annotation of a ProviderConfig comes first, and may name a new category.
func categories(kinds []inventory.Kind, configs []inventory.ProviderConfig) []categoryView {
	chosen := map[string]string{}
	for _, k := range kinds {
		chosen[k.Provider] = ""
	}
	for _, pc := range configs {
		if chosen[pc.Spec.Provider] == "" {
			chosen[pc.Spec.Provider] = strings.TrimSpace(pc.Object.GetAnnotations()[api.AnnotationCategory])
		}
	}
	out := make([]categoryView, 0, len(knownCategories)+1)
	for _, c := range knownCategories {
		out = append(out, categoryView{c.Name, []string{}})
	}
	var added []categoryView
	other := categoryView{otherCategory, []string{}}
	for _, provider := range slices.Sorted(maps.Keys(chosen)) {
		name := chosen[provider]
		if name == "" {
			name = knownCategory(provider)
		}
		is := func(c categoryView) bool { return strings.EqualFold(c.Name, name) }
		if strings.EqualFold(name, otherCategory) {
			other.Providers = append(other.Providers, provider)
		} else if i := slices.IndexFunc(out, is); i >= 0 {
			out[i].Providers = append(out[i].Providers, provider)
		} else if i := slices.IndexFunc(added, is); i >= 0 {
			added[i].Providers = append(added[i].Providers, provider)
		} else {
			added = append(added, categoryView{name, []string{provider}})
		}
	}
	slices.SortFunc(added, func(a, b categoryView) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	out = append(append(out, added...), other)
	return out
}

func knownCategory(provider string) string {
	for _, c := range knownCategories {
		if slices.Contains(c.Providers, provider) {
			return c.Name
		}
	}
	return otherCategory
}
