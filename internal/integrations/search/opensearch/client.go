package opensearch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awssigner "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"

	"github.com/ghrushneshr25/querion/internal/certs"
	"github.com/ghrushneshr25/querion/internal/config"
)

const maxResponseBytes = 64 << 20

type client struct {
	profile     config.Profile
	baseURL     string
	httpClient  *http.Client
	transport   *http.Transport
	awsConfig   awsConfigHolder
	awsRegion   string
	awsService  string
	fingerprint string
}

type awsConfigHolder struct {
	loader func(context.Context) (aws.Credentials, error)
}

func newClient(profile config.Profile) (*client, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(profile.Connection.Endpoint), "/")
	parsed, err := url.Parse(endpoint)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, &Error{Kind: KindValidation, Code: "invalid_endpoint", Message: "connection.endpoint must be a valid http(s) URL", HTTPStatus: http.StatusBadRequest}
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, &Error{Kind: KindValidation, Code: "invalid_endpoint", Message: "connection.endpoint must not include a query string or fragment", HTTPStatus: http.StatusBadRequest}
	}
	connTimeout := time.Duration(profile.Connection.ConnectionTimeoutSeconds) * time.Second
	if connTimeout <= 0 {
		connTimeout = 10 * time.Second
	}
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: profile.Connection.TLSInsecureSkipVerify || strings.EqualFold(profile.Connection.SSLMode, "disable"),
	}
	if rootPEM, err := certs.Resolve(profile.Connection.SSLRootCert); err != nil {
		return nil, &Error{Kind: KindValidation, Code: "invalid_tls", Message: err.Error(), HTTPStatus: http.StatusBadRequest}
	} else if len(rootPEM) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(rootPEM) {
			return nil, &Error{Kind: KindValidation, Code: "invalid_tls", Message: "CA bundle does not contain a valid PEM certificate", HTTPStatus: http.StatusBadRequest}
		}
		tlsCfg.RootCAs = pool
	}
	if profile.Connection.SSLCert != "" || profile.Connection.SSLKey != "" {
		if profile.Connection.SSLCert == "" || profile.Connection.SSLKey == "" {
			return nil, &Error{Kind: KindValidation, Code: "invalid_tls", Message: "both connection.sslcert and connection.sslkey are required for client certificates", HTTPStatus: http.StatusBadRequest}
		}
		certPEM, err := os.ReadFile(profile.Connection.SSLCert)
		if err != nil {
			return nil, &Error{Kind: KindValidation, Code: "invalid_tls", Message: fmt.Sprintf("read client certificate: %v", err), HTTPStatus: http.StatusBadRequest}
		}
		keyPEM, err := os.ReadFile(profile.Connection.SSLKey)
		if err != nil {
			return nil, &Error{Kind: KindValidation, Code: "invalid_tls", Message: fmt.Sprintf("read client key: %v", err), HTTPStatus: http.StatusBadRequest}
		}
		cert, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return nil, &Error{Kind: KindValidation, Code: "invalid_tls", Message: "invalid client certificate/key pair", HTTPStatus: http.StatusBadRequest}
		}
		tlsCfg.Certificates = []tls.Certificate{cert}
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: connTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       tlsCfg,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   16,
		ForceAttemptHTTP2:     true,
	}
	httpClient := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				return errors.New("refusing cross-host redirect")
			}
			return nil
		},
	}
	fp, _ := config.ProfileFingerprint(profile)
	c := &client{
		profile:     profile,
		baseURL:     endpoint,
		httpClient:  httpClient,
		transport:   transport,
		fingerprint: fp,
	}
	if profile.Connection.AuthType == config.AuthTypeSigV4 {
		region := profile.Credentials.Region
		if region == "" && profile.AWS != nil {
			region = profile.AWS.Region
		}
		if region == "" {
			return nil, &Error{Kind: KindValidation, Code: "missing_region", Message: "aws.region or credentials.region is required for aws_sigv4 authentication", HTTPStatus: http.StatusBadRequest}
		}
		awsProfile := profile.Credentials.Profile
		if awsProfile == "" && profile.AWS != nil {
			awsProfile = profile.AWS.Profile
		}
		service := "es"
		if profile.Connection.DeploymentType == config.DeploymentAWSServerless {
			service = "aoss"
		}
		c.awsConfig = awsConfigHolder{loader: func(ctx context.Context) (aws.Credentials, error) {
			opts := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(region)}
			if awsProfile != "" {
				opts = append(opts, awsconfig.WithSharedConfigProfile(awsProfile))
			}
			cfg, err := awsconfig.LoadDefaultConfig(ctx, opts...)
			if err != nil {
				return aws.Credentials{}, err
			}
			return cfg.Credentials.Retrieve(ctx)
		}}
		c.awsRegion = region
		c.awsService = service
	}
	return c, nil
}

func (c *client) close() {
	if c != nil && c.transport != nil {
		c.transport.CloseIdleConnections()
	}
}

func expandSecret(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	if !strings.Contains(value, "${") {
		return value, nil
	}
	var missing []string
	out := os.Expand(value, func(name string) string {
		v, ok := os.LookupEnv(name)
		if !ok {
			missing = append(missing, name)
		}
		return v
	})
	if len(missing) > 0 {
		return "", &Error{Kind: KindAuthenticationFailure, Code: "missing_credential_env", Message: fmt.Sprintf("credential environment variable %s is not set", strings.Join(missing, ", ")), HTTPStatus: http.StatusUnauthorized}
	}
	if out == "" {
		return "", &Error{Kind: KindAuthenticationFailure, Code: "empty_credential", Message: "credential resolved to an empty value", HTTPStatus: http.StatusUnauthorized}
	}
	return out, nil
}

func (c *client) applyAuth(ctx context.Context, req *http.Request, body []byte) error {
	switch c.profile.Connection.AuthType {
	case "", config.AuthTypeNone:
		return nil
	case config.AuthTypeBasic:
		password, err := expandSecret(c.profile.Credentials.Password)
		if err != nil {
			return err
		}
		req.SetBasicAuth(c.profile.Connection.User, password)
		return nil
	case config.AuthTypeAPIKey:
		key, err := expandSecret(c.profile.Credentials.APIKey)
		if err != nil {
			return err
		}
		lower := strings.ToLower(strings.TrimSpace(key))
		if strings.HasPrefix(lower, "apikey ") || strings.HasPrefix(lower, "bearer ") {
			req.Header.Set("Authorization", strings.TrimSpace(key))
		} else {
			req.Header.Set("Authorization", "ApiKey "+strings.TrimSpace(key))
		}
		return nil
	case config.AuthTypeSigV4:
		creds, err := c.awsConfig.loader(ctx)
		if err != nil {
			return &Error{Kind: KindAuthenticationFailure, Code: "aws_credentials", Message: "could not resolve AWS credentials for SigV4", HTTPStatus: http.StatusUnauthorized}
		}
		sum := sha256.Sum256(body)
		payloadHash := hex.EncodeToString(sum[:])
		// OpenSearch Service and Serverless require the content SHA-256 header
		// to be present and signed for SigV4 requests.
		req.Header.Set("X-Amz-Content-Sha256", payloadHash)
		signer := awssigner.NewSigner()
		if err := signer.SignHTTP(ctx, creds, req, payloadHash, c.awsService, c.awsRegion, time.Now().UTC()); err != nil {
			return &Error{Kind: KindAuthenticationFailure, Code: "sigv4_sign_failed", Message: "failed to sign request with AWS SigV4", HTTPStatus: http.StatusUnauthorized}
		}
		return nil
	default:
		return &Error{Kind: KindAuthenticationFailure, Code: "unsupported_auth", Message: "unsupported authentication type", HTTPStatus: http.StatusUnauthorized}
	}
}

type rawResponse struct {
	status  int
	body    []byte
	headers http.Header
}

func (c *client) do(ctx context.Context, method, path string, query map[string]string, body []byte, bodyFormat BodyFormat) (*rawResponse, int64, error) {
	u, err := url.Parse(c.baseURL + path)
	if err != nil {
		return nil, 0, &Error{Kind: KindValidation, Code: "invalid_path", Message: "could not build OpenSearch request URL", HTTPStatus: http.StatusBadRequest}
	}
	q := u.Query()
	for k, v := range query {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()

	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	timeout := time.Duration(c.profile.Connection.RequestTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, method, u.String(), reader)
	if err != nil {
		return nil, 0, &Error{Kind: KindValidation, Code: "invalid_request", Message: "could not build OpenSearch request", HTTPStatus: http.StatusBadRequest}
	}
	req.Header.Set("Accept", "application/json")
	if len(body) > 0 {
		switch bodyFormat {
		case BodyNDJSON:
			req.Header.Set("Content-Type", "application/x-ndjson")
		default:
			req.Header.Set("Content-Type", "application/json")
		}
	}
	if err := c.applyAuth(reqCtx, req, body); err != nil {
		return nil, 0, err
	}
	start := time.Now()
	resp, err := c.httpClient.Do(req)
	duration := time.Since(start).Milliseconds()
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return nil, duration, &Error{Kind: KindTimeout, Code: "request_timeout", Message: fmt.Sprintf("OpenSearch request timed out after %s", timeout), HTTPStatus: http.StatusGatewayTimeout}
		}
		if errors.Is(err, context.Canceled) || errors.Is(reqCtx.Err(), context.Canceled) {
			return nil, duration, &Error{Kind: KindTimeout, Code: "request_cancelled", Message: "OpenSearch request was cancelled", HTTPStatus: 499}
		}
		return nil, duration, &Error{Kind: KindConnectionFailure, Code: "connect_failed", Message: "could not reach OpenSearch endpoint: " + sanitizeNetworkError(err), HTTPStatus: http.StatusBadGateway}
	}
	defer resp.Body.Close()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	duration = time.Since(start).Milliseconds()
	if readErr != nil {
		if errors.Is(readErr, context.DeadlineExceeded) || errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return nil, duration, &Error{Kind: KindTimeout, Code: "request_timeout", Message: "timed out reading OpenSearch response", HTTPStatus: http.StatusGatewayTimeout}
		}
		return nil, duration, &Error{Kind: KindOpenSearchRequest, Code: "response_read_failed", Message: "failed to read OpenSearch response", HTTPStatus: http.StatusBadGateway}
	}
	if len(data) > maxResponseBytes {
		return nil, duration, &Error{Kind: KindOpenSearchRequest, Code: "response_too_large", Message: "OpenSearch response exceeded the maximum supported size", HTTPStatus: http.StatusBadGateway}
	}
	return &rawResponse{status: resp.StatusCode, body: data, headers: resp.Header}, duration, nil
}

func sanitizeNetworkError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > 300 {
		msg = msg[:300]
	}
	return msg
}

func mapHTTPError(op Operation, resp *rawResponse) *Error {
	status := resp.status
	kind := KindOpenSearchRequest
	code := fmt.Sprintf("opensearch_http_%d", status)
	message := fmt.Sprintf("OpenSearch returned HTTP %d", status)
	var env struct {
		Error json.RawMessage `json:"error"`
	}
	if len(resp.body) > 0 && json.Unmarshal(resp.body, &env) == nil && len(env.Error) > 0 {
		var simple string
		if json.Unmarshal(env.Error, &simple) == nil && simple != "" {
			message = simple
		} else {
			var obj struct {
				Type   string `json:"type"`
				Reason string `json:"reason"`
			}
			if json.Unmarshal(env.Error, &obj) == nil {
				if obj.Reason != "" {
					message = obj.Reason
				} else if obj.Type != "" {
					message = obj.Type
				}
				if obj.Type != "" {
					code = obj.Type
				}
			}
		}
	}
	lower := strings.ToLower(message + " " + code)
	switch {
	case status == http.StatusUnauthorized:
		kind = KindAuthenticationFailure
	case status == http.StatusForbidden:
		kind = KindAuthorizationFailure
	case status == http.StatusNotFound:
		switch {
		case strings.Contains(lower, "document_missing"):
			kind = KindDocumentNotFound
		case strings.Contains(lower, "index_not_found"):
			kind = KindIndexNotFound
		case strings.Contains(op.Name, "snapshots."):
			kind = KindSnapshotFailure
		default:
			kind = KindIndexNotFound
		}
	case status == http.StatusTooManyRequests:
		kind = KindRateLimited
	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout:
		kind = KindTimeout
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		if strings.Contains(op.Name, "snapshots.") {
			kind = KindSnapshotFailure
		} else {
			kind = KindInvalidQuery
		}
	case status >= 500:
		if strings.Contains(op.Name, "snapshots.") {
			kind = KindSnapshotFailure
		} else {
			kind = KindOpenSearchRequest
		}
	}
	if strings.Contains(lower, "snapshot") && (status >= 400) {
		kind = KindSnapshotFailure
	}
	return &Error{Kind: kind, Code: code, Message: message, HTTPStatus: status, StatusCode: status}
}

func encodeBodyForJSONResponse(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	if json.Valid(raw) {
		return json.RawMessage(raw)
	}
	encoded, _ := json.Marshal(string(raw))
	return encoded
}
