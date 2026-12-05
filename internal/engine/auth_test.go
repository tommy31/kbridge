package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"

	"kbridge/internal/descriptor"
)

// newRequest returns a request to sign.
func newRequest(t *testing.T) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPut, "https://b.s3.eu-west-3.amazonaws.com/?versioning", nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestSecretSchemes(t *testing.T) {
	values := map[string]string{"token": "tok", "value": "v", "username": "u", "password": "p"}
	tests := []struct {
		auth  descriptor.Auth
		check func(*http.Request) bool
	}{
		{descriptor.Auth{Type: descriptor.AuthBearer}, func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer tok" }},
		{descriptor.Auth{Type: descriptor.AuthHeader, Header: "X-Api-Key"}, func(r *http.Request) bool { return r.Header.Get("X-Api-Key") == "v" }},
		{descriptor.Auth{Type: descriptor.AuthBasic}, func(r *http.Request) bool {
			u, p, ok := r.BasicAuth()
			return ok && u == "u" && p == "p"
		}},
	}
	for _, tt := range tests {
		t.Run(string(tt.auth.Type), func(t *testing.T) {
			req := newRequest(t)
			if err := (signing{auth: tt.auth, creds: Credentials{Values: values}}).apply(context.Background(), req, nil); err != nil || !tt.check(req) {
				t.Fatalf("apply() = %v, headers %v", err, req.Header)
			}
			err := (signing{auth: tt.auth, creds: Credentials{Values: map[string]string{"username": "u"}}}).apply(context.Background(), newRequest(t), nil)
			if err == nil || !strings.Contains(err.Error(), "is missing or empty") {
				t.Fatalf("missing secret error = %v", err)
			}
		})
	}
	if err := (signing{auth: descriptor.Auth{Type: "magic"}}).apply(context.Background(), newRequest(t), nil); err == nil {
		t.Fatal("unsupported auth type accepted")
	}
}

func TestSignV4(t *testing.T) {
	payload := []byte("<VersioningConfiguration/>")
	s := signing{
		auth:   descriptor.Auth{Type: descriptor.AuthAWSSigV4},
		creds:  Credentials{AWS: credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")},
		params: map[string]string{"service": "s3", "region": "eu-west-3"},
	}
	req := newRequest(t)
	if err := s.apply(context.Background(), req, payload); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	auth := req.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKID/") || !strings.Contains(auth, "/eu-west-3/s3/aws4_request") {
		t.Fatalf("Authorization = %q", auth)
	}
	if req.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(sum[:]) || req.Header.Get("X-Amz-Date") == "" {
		t.Fatalf("signature headers = %v", req.Header)
	}
	if strings.Contains(auth, "SECRET") {
		t.Fatal("the secret key leaked into the Authorization header")
	}

	s.creds.AWS = nil
	if err := s.apply(context.Background(), newRequest(t), payload); err == nil {
		t.Fatal("signing without a credentials provider succeeded")
	}
	s.creds.AWS = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
		return aws.Credentials{}, errors.New("sts unavailable")
	})
	if err := s.apply(context.Background(), newRequest(t), payload); err == nil || !strings.Contains(err.Error(), "sts unavailable") {
		t.Fatalf("retrieve error = %v", err)
	}
}
