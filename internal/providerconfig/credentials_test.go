package providerconfig

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
)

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
		var perr *Error
		if !errors.As(err, &perr) || perr.Kind != KindCredentials {
			t.Fatalf("%s: error = %v, want a CredentialsError", name, err)
		}
	}
	pc.SetName("aws")
	if _, err := store.get(ctx, pc, failures["missing secret"], descriptor.AuthAWSSigV4); err == nil {
		t.Fatal("AWS credentials resolved without a secret")
	}
}

// TestCredentialStoreDropsStaleEntries checks that an expired entry leaves the store before its re-resolution, so
// that a failed re-resolution keeps no credentials in memory, and that forget drops an entry.
func TestCredentialStoreDropsStaleEntries(t *testing.T) {
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "cf", Namespace: "kbridge"}, Data: map[string][]byte{"token": []byte("tok")}}
	cached := fake.NewClientBuilder().WithObjects(secret).Build()
	store := newCredentialStore(cached, "kbridge", time.Minute)
	pc := &unstructured.Unstructured{}
	pc.SetName("cloudflare")
	pc.SetResourceVersion("1")
	spec := api.ProviderConfigSpec{Credentials: api.CredentialsSpec{Source: api.SourceSecret, SecretRef: &api.SecretRef{Name: "cf"}}}
	ctx := context.Background()
	if _, err := store.get(ctx, pc, spec, descriptor.AuthBearer); err != nil {
		t.Fatal(err)
	}
	store.forget("cloudflare")
	if _, ok := store.entries["cloudflare"]; ok {
		t.Fatal("forget kept the entry")
	}
	if _, err := store.get(ctx, pc, spec, descriptor.AuthBearer); err != nil {
		t.Fatal(err)
	}
	e := store.entries["cloudflare"]
	e.expires = time.Now().Add(-time.Second)
	store.entries["cloudflare"] = e
	if err := cached.Delete(ctx, secret); err != nil {
		t.Fatal(err)
	}
	if _, err := store.get(ctx, pc, spec, descriptor.AuthBearer); err == nil {
		t.Fatal("a re-resolution without its Secret succeeded")
	}
	if _, ok := store.entries["cloudflare"]; ok {
		t.Fatal("an expired entry survived a failed re-resolution")
	}
}

func TestSpecDecodeError(t *testing.T) {
	pc := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"allowedNamespaces": "web"}}}
	if _, err := Spec(pc); err == nil {
		t.Fatal("Spec() decoded a string list")
	}
}

func TestCheckAddress(t *testing.T) {
	set, err := descriptor.Load("../../providers", []string{"unifi/dns-record", "cloudflare/r2-bucket"})
	if err != nil {
		t.Fatal(err)
	}
	selfHosted, fixed := set.Resources[0], set.Resources[1]
	tests := []struct {
		name string
		res  *descriptor.Resource
		spec api.ProviderConfigSpec
		want string
	}{
		{"self-hosted with endpoint", selfHosted, api.ProviderConfigSpec{Endpoint: "https://192.168.1.1", InsecureSkipTLSVerify: true}, ""},
		{"self-hosted without endpoint", selfHosted, api.ProviderConfigSpec{}, "needs endpoint"},
		{"self-hosted over http", selfHosted, api.ProviderConfigSpec{Endpoint: "http://192.168.1.1", InsecureAllowHTTP: true}, ""},
		{"self-hosted over http without consent", selfHosted, api.ProviderConfigSpec{Endpoint: "http://192.168.1.1"}, "needs insecureAllowHTTP"},
		{"self-hosted over https with http allowed", selfHosted, api.ProviderConfigSpec{Endpoint: "https://192.168.1.1", InsecureAllowHTTP: true}, ""},
		{"fixed address over http", fixed, api.ProviderConfigSpec{InsecureAllowHTTP: true}, "sets insecureAllowHTTP"},
		{"fixed address", fixed, api.ProviderConfigSpec{}, ""},
		{"fixed address with endpoint", fixed, api.ProviderConfigSpec{Endpoint: "https://192.168.1.1"}, "sets endpoint"},
		{"fixed address without verification", fixed, api.ProviderConfigSpec{InsecureSkipTLSVerify: true}, "sets insecureSkipTLSVerify"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkAddress(tt.res, "pc", tt.spec)
			var perr *Error
			if (tt.want == "") != (err == nil) || (err != nil && (!strings.Contains(err.Error(), tt.want) || !errors.As(err, &perr) || perr.Kind != KindProviderConfig)) {
				t.Fatalf("checkAddress() = %v, want %q", err, tt.want)
			}
		})
	}
}
