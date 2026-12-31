package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

func TestDriftReportNote(t *testing.T) {
	tests := []struct {
		report driftReport
		want   string
	}{
		{driftReport{policy: descriptor.DriftReapply, reason: "DriftDetected", fields: []string{"storageClass"}},
			"changed outside kbridge: storageClass; drift policy Reapply"},
		{driftReport{policy: descriptor.DriftAlert, reason: "ImmutableDrift", fields: []string{"name", "region"}},
			"changed outside kbridge: name, region; drift policy Alert"},
		{driftReport{policy: descriptor.DriftAlert, reason: "ExternallyDeleted"},
			"deleted outside kbridge; drift policy Alert"},
	}
	for _, tt := range tests {
		if got := tt.report.note(); got != tt.want {
			t.Errorf("note() = %q, want %q", got, tt.want)
		}
	}
}

// intervalResource returns a resource with a one minute drift interval.
func intervalResource() *descriptor.Resource {
	return &descriptor.Resource{Spec: descriptor.ResourceSpec{Drift: descriptor.Drift{Interval: metav1.Duration{Duration: time.Minute}}}}
}

func TestResult(t *testing.T) {
	r := &Reconciler{resource: intervalResource()}
	ctx := context.Background()
	inInterval := func(d time.Duration) bool {
		return d >= time.Minute && d <= time.Minute+6*time.Second
	}
	tests := []struct {
		name    string
		err     error
		returns bool
		after   time.Duration
	}{
		{"success", nil, false, -1},
		{"permanent", &permanentError{reason: "X", err: errors.New("x")}, false, -1},
		{"terminal api", &engine.APIError{Status: 409}, false, -1},
		{"retry after", &engine.APIError{Status: 429, Retryable: true, RetryAfter: 7 * time.Second}, false, 7 * time.Second},
		{"retryable", &engine.APIError{Status: 503, Retryable: true}, true, 0},
		{"transient", errors.New("connection reset"), true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := r.result(ctx, tt.err)
			if (err != nil) != tt.returns {
				t.Fatalf("result() error = %v", err)
			}
			switch {
			case tt.after == -1 && !inInterval(res.RequeueAfter):
				t.Fatalf("RequeueAfter = %v, want the drift interval with jitter", res.RequeueAfter)
			case tt.after >= 0 && res.RequeueAfter != tt.after:
				t.Fatalf("RequeueAfter = %v, want %v", res.RequeueAfter, tt.after)
			}
		})
	}
}

func TestReasonOf(t *testing.T) {
	if got := reasonOf(&permanentError{reason: "AlreadyExists", err: errors.New("x")}); got != "AlreadyExists" {
		t.Fatalf("reasonOf(permanent) = %q", got)
	}
	if got := reasonOf(&engine.APIError{Status: 500}); got != "APIError" {
		t.Fatalf("reasonOf(api) = %q", got)
	}
	if got := reasonOf(errors.New("x")); got != "ReconcileError" {
		t.Fatalf("reasonOf(other) = %q", got)
	}
}

func TestStatusConditions(t *testing.T) {
	s := status{generation: 4}
	s.set(condSynced, false, "APIError", strings.Repeat("x", maxMessage+10))
	if len(s.Conditions) != 1 || len(s.Conditions[0].Message) != maxMessage || s.Conditions[0].ObservedGeneration != 4 {
		t.Fatalf("conditions = %+v", s.Conditions)
	}
	m := managed{obj: &unstructured.Unstructured{Object: map[string]any{"status": "broken"}}}
	if _, err := m.status(); err == nil {
		t.Fatal("status() decoded a malformed status")
	}
}

func TestManagedAccessors(t *testing.T) {
	r := &descriptor.Resource{Spec: descriptor.ResourceSpec{Drift: descriptor.Drift{Policy: descriptor.DriftReapply}}}
	m := managed{obj: &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{}}}}
	if m.driftPolicy(r) != descriptor.DriftReapply || m.deletionPolicy() != api.DeletionDelete || m.createPending() {
		t.Fatal("defaults are wrong")
	}
	if _, err := m.forProvider(); err == nil {
		t.Fatal("forProvider() accepted a missing field")
	}
	m.obj.Object["spec"] = map[string]any{"driftPolicy": "Alert", "deletionPolicy": "Orphan", "forProvider": "x"}
	m.obj.SetAnnotations(map[string]string{api.AnnotationCreatePending: "now"})
	if m.driftPolicy(r) != descriptor.DriftAlert || m.deletionPolicy() != api.DeletionOrphan || !m.createPending() {
		t.Fatal("explicit values are ignored")
	}
	if _, err := m.forProvider(); err == nil {
		t.Fatal("forProvider() accepted a string")
	}
	vars := m.vars(map[string]any{"a": "b"}, map[string]string{"accountId": "acc"})
	if vars.Config["accountId"] != "acc" || vars.Meta["generation"] != int64(0) {
		t.Fatalf("vars = %+v", vars)
	}
}

func TestAWSCredentials(t *testing.T) {
	static := api.CredentialsSpec{Source: api.SourceSecret}
	p, err := awsCredentials(static, map[string]string{"accessKeyId": "AKID", "secretAccessKey": "SECRET"})
	if err != nil {
		t.Fatal(err)
	}
	if cred, err := p.Retrieve(context.Background()); err != nil || cred.AccessKeyID != "AKID" {
		t.Fatalf("Retrieve() = %v, %v", cred.AccessKeyID, err)
	}
	if _, err := awsCredentials(api.CredentialsSpec{Source: api.SourceSecret, AssumeRoleARN: "arn:aws:iam::1:role/x", STSRegion: "eu-west-3"},
		map[string]string{"accessKeyId": "AKID", "secretAccessKey": "SECRET"}); err != nil {
		t.Fatalf("assume role: %v", err)
	}
	keys := map[string]string{"accessKeyId": "AKID", "secretAccessKey": "SECRET"}
	failures := []struct {
		name   string
		spec   api.CredentialsSpec
		secret map[string]string
	}{
		{"missing keys", static, map[string]string{}},
		{"web identity env", api.CredentialsSpec{Source: api.SourceWebIdentity, STSRegion: "eu-west-3"}, nil},
		{"pod identity env", api.CredentialsSpec{Source: api.SourcePodIdentity}, nil},
		{"unknown source", api.CredentialsSpec{Source: "Vault"}, nil},
		{"assume without sts", api.CredentialsSpec{Source: api.SourceSecret, AssumeRoleARN: "arn:aws:iam::1:role/x"}, keys},
		{"web identity no sts", api.CredentialsSpec{Source: api.SourceWebIdentity}, nil},
		{"assume missing base", api.CredentialsSpec{Source: api.SourcePodIdentity, AssumeRoleARN: "arn", STSRegion: "eu-west-3"}, nil},
	}
	for _, tt := range failures {
		if _, err := awsCredentials(tt.spec, tt.secret); err == nil {
			t.Fatalf("%s: awsCredentials() succeeded", tt.name)
		}
	}
	t.Setenv("AWS_ROLE_ARN", "arn:aws:iam::1:role/x")
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "/var/run/token")
	t.Setenv("AWS_CONTAINER_CREDENTIALS_FULL_URI", "http://169.254.170.23/v1/credentials")
	t.Setenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "/var/run/pod-token")
	for _, spec := range []api.CredentialsSpec{{Source: api.SourceWebIdentity, STSRegion: "eu-west-3"}, {Source: api.SourcePodIdentity}} {
		if _, err := awsCredentials(spec, nil); err != nil {
			t.Fatalf("%s: %v", spec.Source, err)
		}
	}
}

// countingReader counts the reads that reach the API.
type countingReader struct {
	client.Reader
	gets int
}

// Get counts and forwards the read.
func (c *countingReader) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	c.gets++
	return c.Reader.Get(ctx, key, obj, opts...)
}

func TestCredentialStore(t *testing.T) {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "cf", Namespace: "kbridge"}, Data: map[string][]byte{"token": []byte("tok")}}
	reader := &countingReader{Reader: fake.NewClientBuilder().WithObjects(secret).Build()}
	store := newCredentialStore(reader, "kbridge", time.Minute)
	pc := &unstructured.Unstructured{}
	pc.SetName("cloudflare")
	pc.SetResourceVersion("1")
	spec := api.ProviderConfigSpec{Credentials: api.CredentialsSpec{Source: api.SourceSecret, SecretRef: &api.SecretRef{Name: "cf"}}}
	ctx := context.Background()
	for range 2 {
		creds, err := store.get(ctx, pc, spec, descriptor.AuthBearer)
		if err != nil || creds.Values["token"] != "tok" {
			t.Fatalf("get() = %v, %v", creds, err)
		}
	}
	if reader.gets != 1 {
		t.Fatalf("secret read %d times, want 1", reader.gets)
	}
	pc.SetResourceVersion("2")
	if _, err := store.get(ctx, pc, spec, descriptor.AuthBearer); err != nil || reader.gets != 2 {
		t.Fatalf("a new ProviderConfig version reused the cache: %v, %d reads", err, reader.gets)
	}

	failures := map[string]api.ProviderConfigSpec{
		"missing secret": {Credentials: api.CredentialsSpec{Source: api.SourceSecret, SecretRef: &api.SecretRef{Name: "nope"}}},
		"no secretRef":   {Credentials: api.CredentialsSpec{Source: api.SourceSecret}},
		"not a secret":   {Credentials: api.CredentialsSpec{Source: api.SourceWebIdentity}},
	}
	for name, spec := range failures {
		pc.SetName(name)
		_, err := store.get(ctx, pc, spec, descriptor.AuthBearer)
		var perm *permanentError
		if !errors.As(err, &perm) || perm.reason != "CredentialsError" {
			t.Fatalf("%s: error = %v, want a CredentialsError", name, err)
		}
	}
	pc.SetName("aws")
	if _, err := store.get(ctx, pc, failures["missing secret"], descriptor.AuthAWSSigV4); err == nil {
		t.Fatal("AWS credentials resolved without a secret")
	}
}

func TestProviderConfigSpecDecodeError(t *testing.T) {
	pc := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"allowedNamespaces": "web"}}}
	if _, err := providerConfigSpec(pc); err == nil {
		t.Fatal("providerConfigSpec() decoded a string list")
	}
}

func TestSetupValidatesOptions(t *testing.T) {
	if err := Setup(nil, &descriptor.Set{}, Options{}); err == nil {
		t.Fatal("Setup() accepted empty options")
	}
}

func TestDriftTracker(t *testing.T) {
	d := newDriftTracker()
	gk := s3GVK.GroupKind()
	d.mark(gk, managed{obj: &unstructured.Unstructured{}}.key(), true)
	d.mark(gk, managed{obj: &unstructured.Unstructured{}}.key(), false)
	if len(d.current[gk]) != 0 || len(d.collectors()) != 2 {
		t.Fatal("drift tracker kept a resolved resource")
	}
}

func TestCheckAddress(t *testing.T) {
	set, err := descriptor.Load("../../providers", []string{"unifi/dns-record", "cloudflare/r2-bucket"})
	if err != nil {
		t.Fatal(err)
	}
	selfHosted, fixed := &Reconciler{resource: set.Resources[0]}, &Reconciler{resource: set.Resources[1]}
	tests := []struct {
		name string
		r    *Reconciler
		spec api.ProviderConfigSpec
		want string
	}{
		{"self-hosted with endpoint", selfHosted, api.ProviderConfigSpec{Endpoint: "https://192.168.1.1", InsecureSkipTLSVerify: true}, ""},
		{"self-hosted without endpoint", selfHosted, api.ProviderConfigSpec{}, "needs endpoint"},
		{"fixed address", fixed, api.ProviderConfigSpec{}, ""},
		{"fixed address with endpoint", fixed, api.ProviderConfigSpec{Endpoint: "https://192.168.1.1"}, "sets endpoint"},
		{"fixed address without verification", fixed, api.ProviderConfigSpec{InsecureSkipTLSVerify: true}, "sets insecureSkipTLSVerify"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.r.checkAddress("pc", tt.spec)
			if (tt.want == "") != (err == nil) || (err != nil && (!strings.Contains(err.Error(), tt.want) || reasonOf(err) != reasonProviderConfig)) {
				t.Fatalf("checkAddress() = %v, want %q", err, tt.want)
			}
		})
	}
}

// eventLog records the reason and the note of each event.
type eventLog struct{ notes []string }

// Eventf records one event.
func (l *eventLog) Eventf(_, _ runtime.Object, _, reason, _, note string, args ...any) {
	l.notes = append(l.notes, reason+": "+fmt.Sprintf(note, args...))
}

func TestAdoptAfterInterruptedCreate(t *testing.T) {
	set, err := descriptor.Load("../../providers", []string{"cloudflare/r2-bucket"})
	if err != nil {
		t.Fatal(err)
	}
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(schema.GroupVersionKind{Group: "r2.cloudflare.kbridge.io", Version: "v1alpha1", Kind: "Bucket"})
	obj.SetName("static")
	obj.SetNamespace("web")
	events := &eventLog{}
	r := &Reconciler{client: fake.NewClientBuilder().WithObjects(obj).Build(), resource: set.Resources[0], events: events}
	call := engine.Call{Resource: r.resource, Vars: descriptor.Vars{Spec: map[string]any{"name": "acme-static"}}}
	ctx := context.Background()

	if _, err := r.adopt(ctx, managed{obj: obj}, call); err == nil || reasonOf(err) != "AlreadyExists" || len(events.notes) != 0 {
		t.Fatalf("adopt() without a pending create = %v, events %v", err, events.notes)
	}
	obj.SetAnnotations(map[string]string{api.AnnotationCreatePending: "now"})
	id, err := r.adopt(ctx, managed{obj: obj}, call)
	if err != nil || id != "acme-static" {
		t.Fatalf("adopt() = %q, %v", id, err)
	}
	if ann := obj.GetAnnotations(); ann[api.AnnotationExternalName] != "acme-static" || ann[api.AnnotationCreatePending] != "" {
		t.Fatalf("annotations = %v", ann)
	}
	want := "Adopted: adopted external object acme-static, which an interrupted create left"
	if !slices.Equal(events.notes, []string{want}) {
		t.Fatalf("events = %v, want %q", events.notes, want)
	}
}

func TestManagedElsewhere(t *testing.T) {
	gvk := schema.GroupVersionKind{Group: "radarr.kbridge.io", Version: "v1alpha1", Kind: "CustomFormat"}
	// format builds a custom format resource, with the identifier of the object it manages when it has one.
	format := func(name, config, external, title string) *unstructured.Unstructured {
		obj := &unstructured.Unstructured{}
		obj.SetGroupVersionKind(gvk)
		obj.SetName(name)
		obj.SetNamespace("media")
		if external != "" {
			obj.SetAnnotations(map[string]string{api.AnnotationExternalName: external})
		}
		_ = unstructured.SetNestedField(obj.Object, config, "spec", "providerConfigRef")
		_ = unstructured.SetNestedMap(obj.Object, map[string]any{"name": title}, "spec", "forProvider")
		return obj
	}
	self := format("remux", "radarr", "", "Remux")
	objects := []client.Object{self, format("web", "radarr", "7", "WEB"), format("pending", "radarr", "", "Pending"), format("other", "radarr-4k", "9", "Other")}
	r := &Reconciler{reader: fake.NewClientBuilder().WithObjects(objects...).Build(), gvk: gvk}
	ctx := context.Background()

	// Only an object that a resource of the same ProviderConfig manages is left out of the lookup.
	taken, err := r.managedElsewhere(ctx, managed{obj: self}, []string{"name"})
	if err != nil || len(taken) != 1 || !taken["7"] {
		t.Fatalf("managedElsewhere() = %v, %v, want only the object 7", taken, err)
	}

	// A resource with the same identity fields already manages the object: two resources must not manage it.
	twin := format("remux-twin", "radarr", "", "WEB")
	if _, err := r.managedElsewhere(ctx, managed{obj: twin}, []string{"name"}); err == nil || reasonOf(err) != reasonAdoption {
		t.Fatalf("managedElsewhere() for a twin = %v, want %s", err, reasonAdoption)
	}
}
