package media_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/thiagoB-Labs/labs-kit/media"
)

func TestAssertSafeKey(t *testing.T) {
	valid := []string{
		"casa/media/foto/2026/11/abc-123.webp",
		"eattrack/media/meal/2026/11/01.webp",
		"a.webp",
		"dir_1/sub-2/file.01.webp",
	}
	for _, k := range valid {
		if err := media.AssertSafeKey(k); err != nil {
			t.Fatalf("expected valid key %q, got %v", k, err)
		}
	}

	invalid := []string{
		"",
		"/leading/slash.webp",
		"casa//double.webp",
		"casa/../secret.webp",
		"..",
		".hidden/file.webp",
		"-dash/file.webp",
		"casa/with space.webp",
		"casa/with?query=1",
		"casa/with\nnewline.webp",
	}
	for _, k := range invalid {
		if err := media.AssertSafeKey(k); !errors.Is(err, media.ErrInvalidKey) {
			t.Fatalf("expected ErrInvalidKey for %q, got %v", k, err)
		}
	}
}

func TestBuildObjectKey(t *testing.T) {
	ts := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	k, err := media.BuildObjectKey("casa", "foto", ts, "550e8400-e29b-41d4-a716-446655440000")
	if err != nil {
		t.Fatalf("BuildObjectKey: %v", err)
	}
	want := "casa/media/foto/2026/11/550e8400-e29b-41d4-a716-446655440000.webp"
	if k != want {
		t.Fatalf("got %q, want %q", k, want)
	}
}

func TestLocalStoreCRUDAndConfinement(t *testing.T) {
	root := t.TempDir()
	st, err := media.NewLocalStore(root)
	if err != nil {
		t.Fatalf("NewLocalStore: %v", err)
	}
	ctx := context.Background()
	key := "casa/media/foto/2026/11/item1.webp"
	body := []byte("RIFF\x00\x00\x00\x00WEBP")

	if err := st.Put(ctx, key, body, "image/webp"); err != nil {
		t.Fatalf("Put: %v", err)
	}

	exists, err := st.Exists(ctx, key)
	if err != nil || !exists {
		t.Fatalf("Exists: %v, %v", exists, err)
	}

	got, err := st.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("Get mismatch: %x vs %x", got, body)
	}

	keys, err := st.List(ctx, "casa/media/")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(keys) != 1 || keys[0] != key {
		t.Fatalf("List got %v, want [%s]", keys, key)
	}

	if err := st.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	exists, err = st.Exists(ctx, key)
	if err != nil || exists {
		t.Fatalf("expected deleted, got exists=%v err=%v", exists, err)
	}
	if _, err := st.Get(ctx, key); !errors.Is(err, media.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Reject unsafe key on all methods
	if err := st.Put(ctx, "../escape.webp", body, "image/webp"); !errors.Is(err, media.ErrInvalidKey) {
		t.Fatalf("Put should reject unsafe key, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "..", "escape.webp")); !os.IsNotExist(err) {
		t.Fatal("escape file should not exist")
	}
}
