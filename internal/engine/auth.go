package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"kbridge/internal/descriptor"
)

// signing groups what authenticates one request.
type signing struct {
	auth   descriptor.Auth
	creds  Credentials
	params map[string]string
}

// apply adds the credentials of the provider scheme to req. payload is the request body,
// which SigV4 hashes.
func (s signing) apply(ctx context.Context, req *http.Request, payload []byte) error {
	switch s.auth.Type {
	case descriptor.AuthBearer:
		token, err := s.secret("token")
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	case descriptor.AuthHeader:
		value, err := s.secret("value")
		if err != nil {
			return err
		}
		req.Header.Set(s.auth.Header, value)
	case descriptor.AuthBasic:
		user, err := s.secret("username")
		if err != nil {
			return err
		}
		password, err := s.secret("password")
		if err != nil {
			return err
		}
		req.SetBasicAuth(user, password)
	case descriptor.AuthAWSSigV4:
		return s.signV4(ctx, req, payload)
	default:
		return fmt.Errorf("unsupported auth type %q", s.auth.Type)
	}
	return nil
}

// secret returns a mandatory credential value. Errors name the key, never the value.
func (s signing) secret(key string) (string, error) {
	v := s.creds.Values[key]
	if v == "" {
		return "", fmt.Errorf("credentials: key %q is missing or empty", key)
	}
	return v, nil
}

// signV4 signs req with AWS Signature Version 4. S3 signs the path as sent, while every
// other service expects it escaped twice.
func (s signing) signV4(ctx context.Context, req *http.Request, payload []byte) error {
	if s.creds.AWS == nil {
		return errors.New("credentials: no AWS credentials provider")
	}
	cred, err := s.creds.AWS.Retrieve(ctx)
	if err != nil {
		return fmt.Errorf("credentials: retrieve AWS credentials: %w", err)
	}
	sum := sha256.Sum256(payload)
	hash := hex.EncodeToString(sum[:])
	req.Header.Set("X-Amz-Content-Sha256", hash)
	service := s.params["service"]
	signer := v4.NewSigner(func(o *v4.SignerOptions) { o.DisableURIPathEscaping = service == "s3" })
	return signer.SignHTTP(ctx, cred, req, hash, service, s.params["region"], time.Now())
}
