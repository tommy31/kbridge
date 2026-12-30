package ui

import (
	"context"
	"net/http"
	"regexp"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"kbridge/internal/api"
	"kbridge/internal/topology"
)

// noAnswer recognises, in the message of a failed sync, an API that cannot be reached.
var noAnswer = regexp.MustCompile(`dial tcp|connection refused|connection reset|no route to host|no such host|[Tt]imeout|deadline exceeded`)

// mapStates gives the state on the map of a managed resource; the one in sync has none to report.
var mapStates = map[string]string{
	stateDrifted: topology.StateDrifted, stateFailing: topology.StateUnsynced, statePending: topology.StatePending, stateDeleting: topology.StateDeleting,
}

// mapView is the map, and what could not be read.
type mapView struct {
	topology.Graph

	GeneratedAt time.Time `json:"generatedAt"`
	Errors      []string  `json:"errors"`
	// Measured reports that the routes are asked whether they answer.
	Measured bool `json:"measured"`
}

// newManaged keeps what the map uses of a managed resource.
func newManaged(r resourceView, u unstructured.Unstructured) topology.Managed {
	observed, _, _ := unstructured.NestedMap(u.Object, "status", "atProvider")
	failing, message := r.State == stateFailing, r.Message
	if r.State == stateSynced {
		message = ""
	}
	return topology.Managed{
		Ref:            topology.Ref{Group: r.Group, Kind: r.Kind, Namespace: r.Namespace, Name: r.Name},
		ProviderConfig: r.ProviderConfig, ExternalName: r.ExternalName, State: mapStates[r.State], Observed: observed, Message: message,
		DependsOn: u.GetAnnotations()[api.AnnotationDependsOn],
		// An answer of the API has the reason APIError, whatever its text.
		Failing: failing, Unreachable: failing && r.Reason == "ReconcileError" && noAnswer.MatchString(r.Message),
	}
}

// topology answers with the map of the cluster.
func (s *server) topology(w http.ResponseWriter, r *http.Request) {
	snap, err := s.read(r.Context())
	if err != nil {
		fail(w, r, http.StatusBadGateway, err.Error())
		return
	}
	reply(w, r, http.StatusOK, s.readMap(r.Context(), snap))
}

// readMap returns a recent map. As for read, simultaneous requests wait for the same one.
func (s *server) readMap(ctx context.Context, snap *snapshot) *mapView {
	s.mapMu.Lock()
	defer s.mapMu.Unlock()
	if s.lastMap != nil && s.now().Sub(s.lastMap.GeneratedAt) < mapTTL {
		return s.lastMap
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), readTimeout)
	defer cancel()
	cluster, problems := topology.Read(ctx, s.cluster)
	cluster.Managed = snap.managed
	for _, pc := range snap.configs {
		cluster.Providers = append(cluster.Providers, topology.Provider{Name: pc.Object.GetName(), Provider: pc.Spec.Provider, Endpoint: pc.Spec.Endpoint, DisplayName: pc.Object.GetAnnotations()[api.AnnotationDisplayName]})
	}
	drawn := topology.Draw(cluster)
	var probes map[string]topology.Probe
	if s.measure != nil {
		probes = s.measure(drawn.Targets())
	}
	s.lastMap = &mapView{Graph: drawn.Finish(probes), GeneratedAt: s.now(), Errors: problems, Measured: s.measure != nil}
	return s.lastMap
}
