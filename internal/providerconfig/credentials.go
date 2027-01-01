package providerconfig

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/endpointcreds"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"kbridge/internal/api"
	"kbridge/internal/descriptor"
	"kbridge/internal/engine"
)

// credentialStore caches the credentials of each ProviderConfig; entries expire so that a rotated Secret needs no watch.
type credentialStore struct {
	reader    client.Reader
	namespace string
	ttl       time.Duration
	mu        sync.Mutex
	entries   map[string]credentialEntry
}

// credentialEntry is one cached resolution, valid for one ProviderConfig version.
type credentialEntry struct {
	version string
	expires time.Time
	creds   engine.Credentials
}

// newCredentialStore reads Secrets of namespace through reader, which must not be cached.
func newCredentialStore(reader client.Reader, namespace string, ttl time.Duration) *credentialStore {
	return &credentialStore{reader: reader, namespace: namespace, ttl: ttl, entries: map[string]credentialEntry{}}
}

// Spec decodes the spec of a ProviderConfig.
func Spec(pc *unstructured.Unstructured) (api.ProviderConfigSpec, error) {
	var spec api.ProviderConfigSpec
	raw, _, err := unstructured.NestedMap(pc.Object, "spec")
	if err == nil {
		err = runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &spec)
	}
	if err != nil {
		return spec, fmt.Errorf("decode ProviderConfig %q: %w", pc.GetName(), err)
	}
	return spec, nil
}

// get returns the credentials of pc, from cache while its version and the TTL allow. A stale entry is dropped before
// the resolution, so that its credentials do not stay in memory when the resolution fails.
func (s *credentialStore) get(ctx context.Context, pc *unstructured.Unstructured, spec api.ProviderConfigSpec, auth descriptor.AuthType) (engine.Credentials, error) {
	s.mu.Lock()
	e, ok := s.entries[pc.GetName()]
	if ok && e.version == pc.GetResourceVersion() && time.Now().Before(e.expires) {
		s.mu.Unlock()
		return e.creds, nil
	}
	delete(s.entries, pc.GetName())
	s.mu.Unlock()
	creds, err := s.resolve(ctx, spec, auth)
	if err != nil {
		return engine.Credentials{}, err
	}
	s.mu.Lock()
	s.entries[pc.GetName()] = credentialEntry{version: pc.GetResourceVersion(), expires: time.Now().Add(s.ttl), creds: creds}
	s.mu.Unlock()
	return creds, nil
}

// forget drops the credentials of the ProviderConfig name, which the resolver calls once that ProviderConfig is gone.
func (s *credentialStore) forget(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.entries, name)
}

// resolve builds the credentials a provider auth scheme needs.
func (s *credentialStore) resolve(ctx context.Context, spec api.ProviderConfigSpec, auth descriptor.AuthType) (engine.Credentials, error) {
	var values map[string]string
	if spec.Credentials.Source == api.SourceSecret {
		var err error
		if values, err = s.readSecret(ctx, spec.Credentials.SecretRef); err != nil {
			return engine.Credentials{}, err
		}
	}
	if auth != descriptor.AuthAWSSigV4 {
		if spec.Credentials.Source != api.SourceSecret {
			return engine.Credentials{}, failf(KindCredentials, "auth type %s needs credentials source %s", auth, api.SourceSecret)
		}
		return engine.Credentials{Values: values}, nil
	}
	provider, err := awsCredentials(spec.Credentials, values)
	if err != nil {
		return engine.Credentials{}, err
	}
	return engine.Credentials{Values: values, AWS: provider}, nil
}

// readSecret returns the data of a Secret of the controller namespace.
func (s *credentialStore) readSecret(ctx context.Context, ref *api.SecretRef) (map[string]string, error) {
	if ref == nil {
		return nil, failf(KindCredentials, "credentials source %s needs secretRef", api.SourceSecret)
	}
	var secret corev1.Secret
	err := s.reader.Get(ctx, client.ObjectKey{Namespace: s.namespace, Name: ref.Name}, &secret)
	if apierrors.IsNotFound(err) {
		return nil, failf(KindCredentials, "secret %s/%s not found", s.namespace, ref.Name)
	}
	if err != nil {
		return nil, fmt.Errorf("read secret %s/%s: %w", s.namespace, ref.Name, err)
	}
	values := make(map[string]string, len(secret.Data))
	for k, v := range secret.Data {
		values[k] = string(v)
	}
	return values, nil
}

// awsCredentials never consults the implicit AWS chain: a missing setting is an error, not a silent switch to other keys.
func awsCredentials(spec api.CredentialsSpec, secret map[string]string) (aws.CredentialsProvider, error) {
	base, err := awsBase(spec, secret)
	if err != nil {
		return nil, err
	}
	if spec.AssumeRoleARN != "" {
		if spec.STSRegion == "" {
			return nil, failf(KindCredentials, "assumeRoleARN needs stsRegion")
		}
		client := sts.New(sts.Options{Region: spec.STSRegion, Credentials: base})
		base = stscreds.NewAssumeRoleProvider(client, spec.AssumeRoleARN)
	}
	return aws.NewCredentialsCache(base), nil
}

// awsBase returns the provider of the base credentials of a source.
func awsBase(spec api.CredentialsSpec, secret map[string]string) (aws.CredentialsProvider, error) {
	switch spec.Source {
	case api.SourceSecret:
		if secret["accessKeyId"] == "" || secret["secretAccessKey"] == "" {
			return nil, failf(KindCredentials, "the secret must hold accessKeyId and secretAccessKey")
		}
		return credentials.NewStaticCredentialsProvider(secret["accessKeyId"], secret["secretAccessKey"], secret["sessionToken"]), nil
	case api.SourceWebIdentity:
		role, file := os.Getenv("AWS_ROLE_ARN"), os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE")
		if role == "" || file == "" || spec.STSRegion == "" {
			return nil, failf(KindCredentials, "WebIdentity needs AWS_ROLE_ARN and AWS_WEB_IDENTITY_TOKEN_FILE (set by IRSA) and stsRegion")
		}
		return stscreds.NewWebIdentityRoleProvider(sts.New(sts.Options{Region: spec.STSRegion}), role, stscreds.IdentityTokenFile(file)), nil
	case api.SourcePodIdentity:
		uri, file := os.Getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI"), os.Getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE")
		if uri == "" || file == "" {
			return nil, failf(KindCredentials, "PodIdentity needs AWS_CONTAINER_CREDENTIALS_FULL_URI and AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE (set by EKS Pod Identity)")
		}
		token := endpointcreds.TokenProviderFunc(func() (string, error) {
			b, err := os.ReadFile(file) // #nosec G304 G703 -- path set by the EKS Pod Identity agent.
			return strings.TrimSpace(string(b)), err
		})
		return endpointcreds.New(uri, func(o *endpointcreds.Options) { o.AuthorizationTokenProvider = token }), nil
	}
	return nil, failf(KindCredentials, "unknown credentials source %q", spec.Source)
}
