package media_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/thiagoB-Labs/labs-kit/media"
)

func TestR2StoreSigV4AndOperations(t *testing.T) {
	var seen []struct {
		method string
		path   string
		query  string
		auth   string
		amz    string
		ct     string
		body   []byte
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, struct {
			method string
			path   string
			query  string
			auth   string
			amz    string
			ct     string
			body   []byte
		}{
			method: r.Method,
			path:   r.URL.Path,
			query:  r.URL.RawQuery,
			auth:   r.Header.Get("Authorization"),
			amz:    r.Header.Get("X-Amz-Date"),
			ct:     r.Header.Get("Content-Type"),
			body:   b,
		})

		switch r.Method {
		case http.MethodPut:
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			if strings.Contains(r.URL.RawQuery, "list-type=2") {
				w.Header().Set("Content-Type", "application/xml")
				_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<ListBucketResult>
  <Contents><Key>casa/media/foto/2026/11/a.webp</Key></Contents>
  <Contents><Key>casa/media/foto/2026/11/b.webp</Key></Contents>
</ListBucketResult>`))
				return
			}
			_, _ = w.Write([]byte("WEBP_BYTES"))
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	st, err := media.NewR2Store(media.R2Config{
		Endpoint:        srv.URL,
		Bucket:          "labs-media",
		AccessKeyID:     "AKIAEXAMPLE",
		SecretAccessKey: "secret-key-example",
		Now: func() time.Time {
			return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
		},
	})
	if err != nil {
		t.Fatalf("NewR2Store: %v", err)
	}

	ctx := context.Background()
	key := "casa/media/foto/2026/11/a.webp"

	if err := st.Put(ctx, key, []byte("WEBP_BYTES"), "image/webp"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	got, err := st.Get(ctx, key)
	if err != nil || !bytes.Equal(got, []byte("WEBP_BYTES")) {
		t.Fatalf("Get: %v, %q", err, got)
	}
	ok, err := st.Exists(ctx, key)
	if err != nil || !ok {
		t.Fatalf("Exists: %v, %v", ok, err)
	}
	keys, err := st.List(ctx, "casa/media/")
	if err != nil || len(keys) != 2 {
		t.Fatalf("List: %v, %v", keys, err)
	}
	if err := st.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if len(seen) != 5 {
		t.Fatalf("expected 5 requests, got %d", len(seen))
	}
	for i, req := range seen {
		if !strings.HasPrefix(req.auth, "AWS4-HMAC-SHA256 Credential=AKIAEXAMPLE/20261130/auto/s3/aws4_request, SignedHeaders=") {
			t.Fatalf("req %d invalid SigV4 header: %s", i, req.auth)
		}
		if req.amz != "20261130T120000Z" {
			t.Fatalf("req %d invalid x-amz-date: %s", i, req.amz)
		}
	}
	if seen[0].ct != "image/webp" {
		t.Fatalf("PUT missing content-type, got %q", seen[0].ct)
	}

	// Unsafe key blocked before HTTP call
	if err := st.Put(ctx, "../bad", []byte("x"), "image/webp"); !errors.Is(err, media.ErrInvalidKey) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}
	if _, err := st.Get(ctx, "../bad"); !errors.Is(err, media.ErrInvalidKey) {
		t.Fatalf("expected ErrInvalidKey on Get, got %v", err)
	}
	if err := st.Delete(ctx, "../bad"); !errors.Is(err, media.ErrInvalidKey) {
		t.Fatalf("expected ErrInvalidKey on Delete, got %v", err)
	}
	if _, err := st.Exists(ctx, "../bad"); !errors.Is(err, media.ErrInvalidKey) {
		t.Fatalf("expected ErrInvalidKey on Exists, got %v", err)
	}
	if _, err := st.List(ctx, "../bad"); !errors.Is(err, media.ErrInvalidKey) {
		t.Fatalf("expected ErrInvalidKey on List, got %v", err)
	}
}

func TestR2StoreConfigAndNotFound(t *testing.T) {
	if _, err := media.NewR2Store(media.R2Config{}); err == nil {
		t.Fatal("expected error for empty R2Config")
	}
	if _, err := media.NewR2Store(media.R2Config{
		Endpoint: "not-a-url", Bucket: "b", AccessKeyID: "a", SecretAccessKey: "s",
	}); err == nil {
		t.Fatal("expected error for invalid endpoint")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	st, err := media.NewR2Store(media.R2Config{
		Endpoint: srv.URL, Bucket: "b", AccessKeyID: "a", SecretAccessKey: "s",
	})
	if err != nil {
		t.Fatalf("NewR2Store: %v", err)
	}
	ctx := context.Background()
	if _, err := st.Get(ctx, "casa/media/foto/2026/11/missing.webp"); !errors.Is(err, media.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	ok, err := st.Exists(ctx, "casa/media/foto/2026/11/missing.webp")
	if err != nil || ok {
		t.Fatalf("expected exists=false, err=nil, got %v %v", ok, err)
	}
	if err := st.Delete(ctx, "casa/media/foto/2026/11/missing.webp"); err != nil {
		t.Fatalf("expected Delete 404 to succeed, got %v", err)
	}
}
