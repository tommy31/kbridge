//go:build load

package loadtest

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/go-logr/logr"
	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	apiruntime "k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/config"
	crmetrics "sigs.k8s.io/controller-runtime/pkg/metrics"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	"kbridge/internal/api"
	"kbridge/internal/controller"
	"kbridge/internal/descriptor"
	"kbridge/internal/envtesting"
)

const (
	// controllerNamespace holds the credential Secret, as the controller reads it there.
	controllerNamespace = "kbridge"
	// dummyToken is the API token of the fake API; it is not a credential.
	dummyToken = "load-test-token" // #nosec G101 -- the token of the fake API.
	// pollEvery is how often the scenarios read the Items while they wait for them.
	pollEvery = 200 * time.Millisecond
	// sampleEvery is how often the process is sampled for its peaks.
	sampleEvery = 50 * time.Millisecond
)

// workqueueRegistry is the registry that controller-runtime fills with the workqueue metrics. It is read at package
// initialisation, before any scenario replaces the registry that Setup fills.
var workqueueRegistry prometheus.Gatherer = crmetrics.Registry

// scenarioFunc runs one scenario, sets its measured window, and fills its own result fields.
type scenarioFunc func(h *harness, res *Result) error

// harness holds what one scenario needs: a fresh fake API, an envtest API server and the controller of the scenario.
type harness struct {
	t        *testing.T
	ctx      context.Context
	p        runParams
	fake     *FakeAPI
	cfg      *rest.Config
	kube     client.Client
	scheme   *apiruntime.Scheme
	set      *descriptor.Set
	counter  *KubeCounter
	cancelMg context.CancelFunc
	mgrDone  chan error

	windowFrom, windowTo time.Time
	kubeFrom, kubeTo     Snapshot
}

// newHarness starts the fake API and the envtest API server of one scenario, and seeds the namespaces and the
// ProviderConfig. The cleanups stop the controller, the API server and the fake API when the test ends.
func newHarness(t *testing.T, p runParams, scenario string) *harness {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), p.timeout)
	t.Cleanup(cancel)
	fake, err := NewFakeAPI(FakeConfig{Latency: p.latency, QuotaRPS: quotaFor(p, scenario), ErrorRate: p.errorRate, Seed: p.seed})
	must(t, err)
	t.Cleanup(fake.Close)
	dir := t.TempDir()
	must(t, WriteDescriptors(dir, Shape{RPS: p.rps, Burst: p.burst, DriftInterval: p.driftInterval}))
	set, err := descriptor.Load(dir, nil)
	must(t, err)
	cfg, stopEnv, err := envtesting.Start(set)
	must(t, err)
	t.Cleanup(stopEnv)
	setLogger(p.logs)
	h := &harness{t: t, ctx: ctx, p: p, fake: fake, cfg: cfg, set: set, counter: NewKubeCounter()}
	t.Cleanup(func() {
		if err := h.stopController(); err != nil {
			t.Error(err)
		}
	})
	must(t, h.initClient())
	must(t, h.seedCluster())
	return h
}

// setLogger sends the controller-runtime logs to stderr: the errors of the syncs always, and every message with -log.
func setLogger(all bool) {
	level := slog.LevelError
	if all {
		level = slog.LevelInfo
	}
	ctrl.SetLogger(logr.FromSlogHandler(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
}

// quotaFor returns the fake API quota of a scenario: only the throttle scenario has one.
func quotaFor(p runParams, scenario string) int {
	if scenario == "throttle" {
		return p.quota
	}
	return 0
}

// must fails the test when err is set.
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// initClient creates the harness client, which talks to the API server without the counting transport.
func (h *harness) initClient() error {
	h.scheme = apiruntime.NewScheme()
	if err := clientgoscheme.AddToScheme(h.scheme); err != nil {
		return err
	}
	kube, err := client.New(h.cfg, client.Options{Scheme: h.scheme})
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}
	h.kube = kube
	return nil
}

// seedCluster creates the namespaces, the credential Secret and the ProviderConfig that points at the fake API.
func (h *harness) seedCluster() error {
	objs := []client.Object{
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: controllerNamespace}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: envtesting.Namespace}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: ProviderName, Namespace: controllerNamespace},
			StringData: map[string]string{"token": dummyToken}},
		providerConfig(h.fake.URL()),
	}
	for _, o := range objs {
		if err := h.kube.Create(h.ctx, o); err != nil {
			return fmt.Errorf("seed %s: %w", o.GetName(), err)
		}
	}
	return nil
}

// providerConfig builds the ProviderConfig of the load test, which allows the test namespace and trusts the fake API
// certificate as a self-hosted provider does.
func providerConfig(endpoint string) *unstructured.Unstructured {
	pc := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{
		"provider":              ProviderName,
		"allowedNamespaces":     []any{envtesting.Namespace},
		"endpoint":              endpoint,
		"insecureSkipTLSVerify": true,
		"credentials":           map[string]any{"source": api.SourceSecret, "secretRef": map[string]any{"name": ProviderName}},
	}}}
	pc.SetGroupVersionKind(api.ProviderConfigGVK)
	pc.SetName(ProviderName)
	return pc
}

// startController runs a manager with every resource of the set, counting its Kubernetes requests. The workqueue
// metrics are reset with the manager, because controller-runtime keeps no metric of a stopped manager.
func (h *harness) startController() error {
	if h.cancelMg != nil {
		return errors.New("the controller is already running")
	}
	crmetrics.Registry = prometheus.NewRegistry()
	mcfg := rest.CopyConfig(h.cfg)
	// The controller runs without a client-side limit, as the run command sets it; -kube-qps brings one back to
	// measure what it costs.
	mcfg.QPS = -1
	if h.p.kubeQPS > 0 {
		mcfg.QPS, mcfg.Burst = float32(h.p.kubeQPS), h.p.kubeBurst
	}
	mcfg.Wrap(h.counter.Wrap)
	mgr, err := newManager(mcfg, h.scheme)
	if err != nil {
		return err
	}
	err = controller.Setup(mgr, h.set, controller.Options{
		Namespace: controllerNamespace, Workers: h.p.workers,
		Transport: h.fake.Transport(), InsecureTransport: insecureTransport(),
		CredentialsTTL: time.Minute,
	})
	if err != nil {
		return fmt.Errorf("set up controllers: %w", err)
	}
	ctx, cancel := context.WithCancel(h.ctx)
	done := make(chan error, 1)
	go func() { done <- mgr.Start(ctx) }()
	h.cancelMg, h.mgrDone = cancel, done
	return nil
}

// newManager builds a manager without metrics and probe servers. Controller names are reused by each manager of a
// scenario, so the name validation of controller-runtime is skipped.
func newManager(cfg *rest.Config, scheme *apiruntime.Scheme) (ctrl.Manager, error) {
	skip := true
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsserver.Options{BindAddress: "0"},
		HealthProbeBindAddress: "0",
		Client:                 client.Options{Cache: &client.CacheOptions{Unstructured: true}},
		Controller:             config.Controller{SkipNameValidation: &skip},
	})
	if err != nil {
		return nil, fmt.Errorf("create manager: %w", err)
	}
	return mgr, nil
}

// insecureTransport accepts the certificate of the fake API, which the ProviderConfig asks for.
func insecureTransport() http.RoundTripper {
	return &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} // #nosec G402 -- the fake API certificate is self-signed.
}

// stopController stops the running manager and waits until its controllers have returned; it does nothing when none runs.
func (h *harness) stopController() error {
	if h.cancelMg == nil {
		return nil
	}
	h.cancelMg()
	err := <-h.mgrDone
	h.cancelMg, h.mgrDone = nil, nil
	if err != nil {
		return fmt.Errorf("controller stopped with an error: %w", err)
	}
	return nil
}

// waitUntil calls done every interval until it reports true, and stops with the error of done or of the scenario context.
func (h *harness) waitUntil(every time.Duration, done func() (bool, error)) error {
	for {
		ok, err := done()
		if err != nil || ok {
			return err
		}
		select {
		case <-h.ctx.Done():
			return fmt.Errorf("waiting: %w", h.ctx.Err())
		case <-time.After(every):
		}
	}
}

// sleepUntil waits until the time at, or until the scenario context ends.
func (h *harness) sleepUntil(at time.Time) error {
	select {
	case <-h.ctx.Done():
		return fmt.Errorf("sleeping: %w", h.ctx.Err())
	case <-time.After(time.Until(at)):
		return nil
	}
}

// itemName returns the name of the i-th item, which is also the name of its external object.
func itemName(i int) string {
	return fmt.Sprintf("item-%06d", i)
}

// itemSize returns the size of the i-th item.
func itemSize(i int) int {
	return 1 + i%100
}

// createItems creates the managed Items of the run; with adopt, each names the external object by its name.
func (h *harness) createItems(adopt bool) error {
	for i := range h.p.objects {
		name := itemName(i)
		obj := envtesting.ManagedObject(ItemGVK, name, ProviderName, map[string]any{"name": name, "size": itemSize(i)}, nil)
		if adopt {
			obj.SetAnnotations(map[string]string{api.AnnotationAdopt: "name"})
		}
		if err := h.kube.Create(h.ctx, obj); err != nil {
			return fmt.Errorf("create %s: %w", name, err)
		}
	}
	return nil
}

// seedExternal creates the external objects that the adopt scenario finds.
func (h *harness) seedExternal() {
	for i := range h.p.objects {
		h.fake.Seed(itemName(i), itemSize(i))
	}
}

// syncedCount returns how many Items carry the Synced condition with status True.
func (h *harness) syncedCount() (int, error) {
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(ItemGVK.GroupVersion().WithKind(ItemGVK.Kind + "List"))
	if err := h.kube.List(h.ctx, list, client.InNamespace(envtesting.Namespace)); err != nil {
		return 0, fmt.Errorf("list items: %w", err)
	}
	n := 0
	for i := range list.Items {
		if envtesting.ConditionIs(&list.Items[i], "Synced", "True", "") {
			n++
		}
	}
	return n, nil
}

// finishSync waits until want Items are synced, and records in res the time since the start of the scenario. When the
// scenario timeout ends the wait first, res records the scenario as not converged, with the reasons of the Items that
// stay unsynced, and the error is nil: a failure to converge is a result, not a failure of the harness.
func (h *harness) finishSync(res *Result, since time.Time, want int) error {
	err := h.waitUntil(pollEvery, func() (bool, error) {
		n, err := h.syncedCount()
		return n >= want, err
	})
	res.ConvergenceSeconds = time.Since(since).Seconds()
	switch {
	case err == nil:
		res.Converged = true
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return h.recordUnsynced(res)
	}
	return err
}

// recordUnsynced counts the Items without the Synced condition, and the reason that each one reports.
func (h *harness) recordUnsynced(res *Result) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(ItemGVK.GroupVersion().WithKind(ItemGVK.Kind + "List"))
	if err := h.kube.List(ctx, list, client.InNamespace(envtesting.Namespace)); err != nil {
		return fmt.Errorf("list unsynced items: %w", err)
	}
	res.UnsyncedReasons = map[string]int{}
	for i := range list.Items {
		obj := &list.Items[i]
		if envtesting.ConditionIs(obj, "Synced", "True", "") {
			continue
		}
		res.Unsynced++
		res.UnsyncedReasons[conditionReason(obj, "Synced")]++
	}
	return nil
}

// conditionReason returns the reason of the condition of type condType, or "none" when the condition gives no reason.
func conditionReason(obj *unstructured.Unstructured, condType string) string {
	conds, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, c := range conds {
		m, _ := c.(map[string]any)
		if reason, _ := m["reason"].(string); m["type"] == condType && reason != "" {
			return reason
		}
	}
	return "none"
}

// beginWindow starts the measured window now.
func (h *harness) beginWindow() {
	h.windowFrom = time.Now()
	h.kubeFrom = h.counter.Snapshot()
}

// endWindow ends the measured window now.
func (h *harness) endWindow() {
	h.windowTo = time.Now()
	h.kubeTo = h.counter.Snapshot()
}

// processMark is the state of the process at the start of a scenario, which the end is compared with.
type processMark struct {
	cpu   float64
	mem   runtime.MemStats
	queue QueueSnapshot
}

// markProcess reads the CPU time, the memory and the workqueue totals of the process.
func markProcess(t *testing.T) processMark {
	t.Helper()
	cpu, err := CPUSeconds()
	must(t, err)
	queue, err := WorkqueueSnapshot(workqueueRegistry)
	must(t, err)
	var m processMark
	m.cpu, m.queue = cpu, queue
	runtime.ReadMemStats(&m.mem)
	return m
}

// fillRuntime sets the process figures of a scenario from its start mark and its peaks.
func fillRuntime(t *testing.T, res *Result, start processMark, peaks Peaks) {
	t.Helper()
	end := markProcess(t)
	res.Runtime = RuntimeStats{
		CPUSeconds:      end.cpu - start.cpu,
		HeapInUsePeakMB: mib(peaks.HeapInUse),
		HeapInUseEndMB:  mib(end.mem.HeapInuse),
		TotalAllocMB:    mib(end.mem.TotalAlloc - start.mem.TotalAlloc),
		PeakGoroutines:  peaks.Goroutines,
		PeakQueueDepth:  peaks.QueueDepth,
	}
	if n := end.queue.WaitCount - start.queue.WaitCount; n > 0 {
		res.Runtime.MeanQueueWaitSeconds = (end.queue.WaitSum - start.queue.WaitSum) / float64(n)
	}
}

// mib converts bytes to mebibytes.
func mib(b uint64) float64 {
	return float64(b) / (1 << 20)
}

// fillTotals sets the whole-scenario counts of the fake API and of the Kubernetes API.
func (h *harness) fillTotals(res *Result) {
	st := h.fake.Stats()
	res.Provider = ProviderTotals{Requests: st.Requests, ByMethod: st.ByMethod, ByStatus: st.ByStatus, LiveObjects: st.LiveObjects}
	snap := h.counter.Snapshot()
	res.Kubernetes = KubeTotals{Requests: snap.Total, ByKey: snap.ByKey}
}

// fillWindow sets the rates of the measured window, for the fake API and for the Kubernetes API.
func (h *harness) fillWindow(res *Result) {
	if h.windowFrom.IsZero() {
		return
	}
	rates := h.fake.Window(h.windowFrom, h.windowTo)
	kube := h.kubeTo.Since(h.kubeFrom)
	res.Window = Window{
		Seconds:               rates.Seconds,
		ProviderRequests:      rates.Requests,
		ProviderPeakPerSecond: rates.PeakPerSecond,
		ProviderMeanPerSecond: rates.MeanPerSecond,
		KubeRequests:          kube.Total,
		KubeMeanPerSecond:     perSecond(kube.Total, rates.Seconds),
		KubeByKey:             kube.ByKey,
	}
}

// perSecond divides a count by a number of seconds, and returns zero for an empty window.
func perSecond(n int64, seconds float64) float64 {
	if seconds <= 0 {
		return 0
	}
	return float64(n) / seconds
}
