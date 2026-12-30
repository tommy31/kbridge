package ui

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/api"
	"kbridge/internal/topology"
)

// mapOf answers the lists of the map with one node and no other object, and refuses the pods.
func mapOf(lists *int) func(client.WithWatch, client.ObjectList, ...client.ListOption) error {
	return func(c client.WithWatch, l client.ObjectList, opts ...client.ListOption) error {
		switch l := l.(type) {
		case *corev1.NodeList:
			*lists++
			l.Items = []corev1.Node{{ObjectMeta: metav1.ObjectMeta{Name: "n1"}}}
			return nil
		case *corev1.PodList:
			return errors.New("forbidden")
		}
		if err := c.List(context.Background(), l, opts...); err != nil && !strings.Contains(err.Error(), "no kind is registered") {
			return err
		}
		return nil
	}
}

func TestMapIsOptional(t *testing.T) {
	lists := 0
	h := Handler(cluster(t, mapOf(&lists), sample()...), Options{LocalOnly: true})
	if rec := get(t, h, http.MethodGet, "http://localhost/api/map"); rec.Code != http.StatusNotFound {
		t.Errorf("map = %d without the option", rec.Code)
	}
	if view := decode[overview](t, get(t, h, http.MethodGet, "http://localhost/api/overview")); view.Map || lists != 0 {
		t.Errorf("map offered = %v, nodes read %d times without the option", view.Map, lists)
	}
}

func TestMap(t *testing.T) {
	lists := 0
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	h := newHandler(&server{cluster: cluster(t, mapOf(&lists), sample()...), now: func() time.Time { return now }, opts: Options{LocalOnly: true, Map: true}})
	if view := decode[overview](t, get(t, h, http.MethodGet, "http://localhost/api/overview")); !view.Map {
		t.Error("the overview does not offer the map")
	}
	view := decode[mapView](t, get(t, h, http.MethodGet, "http://localhost/api/map"))
	states := map[string]string{}
	for _, it := range view.Items {
		states[it.ID] = it.State
	}
	want := map[string]string{
		"Node//n1": topology.StateOK, "Provider//aws-prod": topology.StateOK, "Provider//unifi-home": topology.StateOK, "Device//192.0.2.1": topology.StateOK,
		"Resource/web/Bucket.s3.aws.kbridge.io/assets": topology.StateOK, "Resource/web/Record.dns.unifi.kbridge.io/nas": topology.StateDrifted,
	}
	if !maps.Equal(states, want) {
		t.Errorf("items = %v, want %v", states, want)
	}
	if len(view.Errors) != 1 || !strings.Contains(view.Errors[0], "pods") {
		t.Errorf("errors = %q, want the pods", view.Errors)
	}
	get(t, h, http.MethodGet, "http://localhost/api/map")
	if lists != 1 {
		t.Errorf("the nodes were read %d times within the cache time", lists)
	}
	now = now.Add(mapTTL)
	get(t, h, http.MethodGet, "http://localhost/api/map")
	if lists != 2 {
		t.Errorf("the nodes were read %d times after the cache time", lists)
	}
}

func TestMapOfAnUnreadableCluster(t *testing.T) {
	c := cluster(t, func(client.WithWatch, client.ObjectList, ...client.ListOption) error { return errors.New("down") })
	if rec := get(t, Handler(c, Options{LocalOnly: true, Map: true}), http.MethodGet, "http://localhost/api/map"); rec.Code != http.StatusBadGateway {
		t.Errorf("map = %d %s", rec.Code, rec.Body)
	}
}

// Only an API that does not answer is an outage of what is behind it.
func TestUnreachable(t *testing.T) {
	for _, tc := range []struct {
		reason, message string
		want            bool
	}{
		{"ReconcileError", `Get "https://192.0.2.5/": dial tcp 192.0.2.5:443: connect: connection refused`, true},
		{"ReconcileError", "context deadline exceeded", true},
		{"ReconcileError", "decoding the answer: unexpected end", false},
		{"APIError", "HTTP 504: upstream timeout", false},
		{"CredentialsError", "secret not found", false},
	} {
		u := managed(recordGroup, "Record", "web", "nas", nil, conditions("False", tc.reason, tc.message, "False"))
		if m := newManaged(newResourceView("unifi", *u), *u); !m.Failing || m.Unreachable != tc.want {
			t.Errorf("%s %q: failing %v, unreachable %v, want %v", tc.reason, tc.message, m.Failing, m.Unreachable, tc.want)
		}
	}
}

func TestDeclaredDependencyOfAManagedResource(t *testing.T) {
	u := managed(recordGroup, "Record", "web", "nas", nil, nil)
	u.SetAnnotations(map[string]string{api.AnnotationDependsOn: "proxy:443"})
	if m := newManaged(newResourceView("unifi", *u), *u); m.DependsOn != "proxy:443" {
		t.Errorf("depends on %q", m.DependsOn)
	}
}
