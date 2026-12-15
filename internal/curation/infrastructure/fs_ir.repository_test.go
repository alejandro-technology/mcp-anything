package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func referenceIR(t *testing.T) *shared.IR {
	t.Helper()
	path := filepath.Join("..", "..", "..", "testdata", "reference", "petstore-mini-mcp", "mcp-anything.ir.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read reference: %v", err)
	}
	ir, diags, err := shared.Unmarshal(data)
	if err != nil {
		t.Fatalf("unmarshal reference: %v (%v)", err, diags)
	}
	return ir
}

func TestFSIRRepositorySaveLoadRoundTrip(t *testing.T) {
	repo := NewFSIRRepository()
	ir := referenceIR(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "out", "mcp-anything.ir.json")

	diags, err := repo.Save(context.Background(), path, ir)
	if err != nil {
		t.Fatalf("Save: %v (diags=%v)", err, diags)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat saved file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("file mode = %o, want 0644", perm)
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "mcp-anything.ir.json" {
		t.Fatalf("unexpected leftover files after atomic save: %v", entries)
	}

	loaded, loadDiags, err := repo.Load(context.Background(), path)
	if err != nil {
		t.Fatalf("Load: %v (diags=%v)", err, loadDiags)
	}
	if !reflect.DeepEqual(loaded, ir) {
		a, _ := json.Marshal(ir)
		b, _ := json.Marshal(loaded)
		t.Fatalf("round trip mismatch:\nwant %s\ngot  %s", a, b)
	}
}

func TestFSIRRepositoryLoadIOError(t *testing.T) {
	repo := NewFSIRRepository()
	_, diags, err := repo.Load(context.Background(), filepath.Join(t.TempDir(), "missing.json"))
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, shared.ErrIO) {
		t.Fatalf("error = %v, want io wrapper", err)
	}
	if shared.KindOf(err) != shared.KindIO {
		t.Fatalf("kind = %q, want io", shared.KindOf(err))
	}
	_ = diags
}

func TestFSIRRepositoryLoadInvalidJSON(t *testing.T) {
	repo := NewFSIRRepository()
	path := filepath.Join(t.TempDir(), "bad.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	ir, diags, err := repo.Load(context.Background(), path)
	if ir != nil || err == nil {
		t.Fatalf("expected error, got ir=%v err=%v", ir, err)
	}
	if shared.KindOf(err) != shared.KindInvalidIR {
		t.Fatalf("kind = %q, want invalid_ir", shared.KindOf(err))
	}
	_ = diags
}

func TestFSIRRepositoryLoadUnsupportedVersion(t *testing.T) {
	repo := NewFSIRRepository()
	path := filepath.Join(t.TempDir(), "future.json")
	if err := os.WriteFile(path, []byte(`{"irVersion":"9.9"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, diags, err := repo.Load(context.Background(), path)
	if shared.KindOf(err) != shared.KindUnsupportedIRVersion {
		t.Fatalf("kind = %q, want unsupported_ir_version (err=%v)", shared.KindOf(err), err)
	}
	if len(diags) == 0 {
		t.Fatal("expected diagnostics")
	}
}

func TestFSIRRepositorySaveInvalidIR(t *testing.T) {
	repo := NewFSIRRepository()
	ir := referenceIR(t)
	ir.API.BaseURL = "not-a-url"
	path := filepath.Join(t.TempDir(), "out.json")

	diags, err := repo.Save(context.Background(), path, ir)
	if err == nil {
		t.Fatal("expected validation error")
	}
	if shared.KindOf(err) != shared.KindInvalidIR {
		t.Fatalf("kind = %q, want invalid_ir", shared.KindOf(err))
	}
	if !diags.HasErrors() {
		t.Fatalf("expected error diagnostics, got %v", diags)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("invalid IR must not be written (stat=%v)", statErr)
	}
}

func TestFSIRRepositorySaveNilIR(t *testing.T) {
	repo := NewFSIRRepository()
	diags, err := repo.Save(context.Background(), filepath.Join(t.TempDir(), "x.json"), nil)
	if err == nil {
		t.Fatal("expected error for nil IR")
	}
	if shared.KindOf(err) != shared.KindInvalidIR {
		t.Fatalf("kind = %q, want invalid_ir", shared.KindOf(err))
	}
	if !diags.HasErrors() {
		t.Fatalf("expected diagnostics, got %v", diags)
	}
}

func TestFSIRRepositorySaveMkdirError(t *testing.T) {
	repo := NewFSIRRepository()
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := repo.Save(context.Background(), filepath.Join(blocker, "out.json"), referenceIR(t))
	if !errors.Is(err, shared.ErrIO) {
		t.Fatalf("err = %v, want io", err)
	}
}

func TestFSIRRepositoryContextCanceled(t *testing.T) {
	repo := NewFSIRRepository()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := repo.Load(ctx, "whatever.json"); !errors.Is(err, shared.ErrIO) {
		t.Fatalf("canceled load err = %v, want io", err)
	}
	if _, err := repo.Save(ctx, "whatever.json", referenceIR(t)); !errors.Is(err, shared.ErrIO) {
		t.Fatalf("canceled save err = %v, want io", err)
	}
}

func TestFSIRRepositorySaveOverwritesExisting(t *testing.T) {
	repo := NewFSIRRepository()
	dir := t.TempDir()
	path := filepath.Join(dir, "ir.json")
	ir := referenceIR(t)
	if _, err := repo.Save(context.Background(), path, ir); err != nil {
		t.Fatalf("first save: %v", err)
	}
	ir.API.Title = "Updated Title"
	if _, err := repo.Save(context.Background(), path, ir); err != nil {
		t.Fatalf("second save: %v", err)
	}
	loaded, _, err := repo.Load(context.Background(), path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.API.Title != "Updated Title" {
		t.Fatalf("title = %q", loaded.API.Title)
	}
}
