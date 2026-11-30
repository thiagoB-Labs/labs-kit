package media

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	r2DefaultTimeout = 15 * time.Second
	r2HeadTimeout    = 10 * time.Second
	r2Region         = "auto"
	r2Service        = "s3"
)

// R2Config configures an S3-compatible Cloudflare R2 Store.
type R2Config struct {
	Endpoint        string
	Bucket          string
	AccessKeyID     string
	SecretAccessKey string
	HTTPClient      *http.Client
	Now             func() time.Time
}

// R2Store implements Store against Cloudflare R2 using pure-stdlib AWS SigV4.
type R2Store struct {
	endpoint   *url.URL
	bucket     string
	accessKey  string
	secretKey  string
	client     *http.Client
	headClient *http.Client
	now        func() time.Time
}

// NewR2Store validates config and constructs an R2Store.
func NewR2Store(cfg R2Config) (*R2Store, error) {
	if strings.TrimSpace(cfg.Endpoint) == "" ||
		strings.TrimSpace(cfg.Bucket) == "" ||
		strings.TrimSpace(cfg.AccessKeyID) == "" ||
		strings.TrimSpace(cfg.SecretAccessKey) == "" {
		return nil, errors.New("media: incomplete R2Config")
	}
	u, err := url.Parse(strings.TrimRight(cfg.Endpoint, "/"))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("media: invalid R2 endpoint %q", cfg.Endpoint)
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: r2DefaultTimeout}
	}
	headClient := cfg.HTTPClient
	if headClient == nil {
		headClient = &http.Client{Timeout: r2HeadTimeout}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &R2Store{
		endpoint:   u,
		bucket:     cfg.Bucket,
		accessKey:  cfg.AccessKeyID,
		secretKey:  cfg.SecretAccessKey,
		client:     client,
		headClient: headClient,
		now:        now,
	}, nil
}

func (s *R2Store) Put(ctx context.Context, key string, body []byte, contentType string) error {
	if err := AssertSafeKey(key); err != nil {
		return err
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	resp, err := s.do(ctx, s.client, http.MethodPut, "/"+s.bucket+"/"+key, "", body, contentType)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("media: r2 put %s: status %d", key, resp.StatusCode)
	}
	return nil
}

func (s *R2Store) Get(ctx context.Context, key string) ([]byte, error) {
	if err := AssertSafeKey(key); err != nil {
		return nil, err
	}
	resp, err := s.do(ctx, s.client, http.MethodGet, "/"+s.bucket+"/"+key, "", nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("media: r2 get %s: status %d", key, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 10<<20))
}

func (s *R2Store) Delete(ctx context.Context, key string) error {
	if err := AssertSafeKey(key); err != nil {
		return err
	}
	resp, err := s.do(ctx, s.client, http.MethodDelete, "/"+s.bucket+"/"+key, "", nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("media: r2 delete %s: status %d", key, resp.StatusCode)
	}
	return nil
}

func (s *R2Store) Exists(ctx context.Context, key string) (bool, error) {
	if err := AssertSafeKey(key); err != nil {
		return false, err
	}
	resp, err := s.do(ctx, s.headClient, http.MethodHead, "/"+s.bucket+"/"+key, "", nil, "")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode >= 300 {
		return false, fmt.Errorf("media: r2 head %s: status %d", key, resp.StatusCode)
	}
	return true, nil
}

type listBucketResult struct {
	Contents []struct {
		Key string `xml:"Key"`
	} `xml:"Contents"`
}

func (s *R2Store) List(ctx context.Context, prefix string) ([]string, error) {
	if prefix != "" {
		if err := AssertSafeKey(prefix); err != nil {
			return nil, err
		}
	}
	q := url.Values{}
	q.Set("list-type", "2")
	if prefix != "" {
		q.Set("prefix", prefix)
	}
	resp, err := s.do(ctx, s.client, http.MethodGet, "/"+s.bucket, q.Encode(), nil, "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("media: r2 list: status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var parsed listBucketResult
	if err := xml.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("media: r2 list xml: %w", err)
	}
	keys := make([]string, 0, len(parsed.Contents))
	for _, c := range parsed.Contents {
		keys = append(keys, c.Key)
	}
	sort.Strings(keys)
	return keys, nil
}

func (s *R2Store) do(ctx context.Context, client *http.Client, method, path, rawQuery string, body []byte, contentType string) (*http.Response, error) {
	basePath := strings.TrimRight(s.endpoint.Path, "/")
	fullPath := basePath + path
	targetURL := s.endpoint.Scheme + "://" + s.endpoint.Host + fullPath
	if rawQuery != "" {
		targetURL += "?" + rawQuery
	}

	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}

	now := s.now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex(body)

	req.Header.Set("Host", s.endpoint.Host)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n",
		s.endpoint.Host, payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{
		method,
		canonicalURI(fullPath),
		canonicalQuery(rawQuery),
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, r2Region, r2Service)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	sigKey := deriveSigningKey(s.secretKey, dateStamp, r2Region, r2Service)
	signature := hex.EncodeToString(hmacSHA256(sigKey, []byte(stringToSign)))

	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.accessKey, scope, signedHeaders, signature)
	req.Header.Set("Authorization", auth)

	return client.Do(req)
}

func canonicalURI(p string) string {
	if p == "" {
		return "/"
	}
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = awsURIEscape(seg)
	}
	return strings.Join(parts, "/")
}

func canonicalQuery(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	vals, err := url.ParseQuery(rawQuery)
	if err != nil {
		return rawQuery
	}
	keys := make([]string, 0, len(vals))
	for k := range vals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var pairs []string
	for _, k := range keys {
		vs := append([]string(nil), vals[k]...)
		sort.Strings(vs)
		ek := awsURIEscape(k)
		for _, v := range vs {
			pairs = append(pairs, ek+"="+awsURIEscape(v))
		}
	}
	return strings.Join(pairs, "&")
}

func awsURIEscape(s string) string {
	esc := url.QueryEscape(s)
	esc = strings.ReplaceAll(esc, "+", "%20")
	esc = strings.ReplaceAll(esc, "*", "%2A")
	esc = strings.ReplaceAll(esc, "%7E", "~")
	return esc
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(data)
	return mac.Sum(nil)
}

func deriveSigningKey(secret, dateStamp, region, service string) []byte {
	kDate := hmacSHA256([]byte("AWS4"+secret), []byte(dateStamp))
	kRegion := hmacSHA256(kDate, []byte(region))
	kService := hmacSHA256(kRegion, []byte(service))
	return hmacSHA256(kService, []byte("aws4_request"))
}
