package infrastructure

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"
)

func referenceProjectDir(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node no está disponible en PATH")
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Skip("no se pudo resolver la ruta del test")
	}
	dir := filepath.FromSlash("../../../testdata/reference/petstore-mini-mcp")
	ref, err := filepath.Abs(filepath.Join(filepath.Dir(file), dir))
	if err != nil {
		t.Skipf("no se pudo resolver la referencia: %v", err)
	}
	if _, err := os.Stat(filepath.Join(ref, "node_modules")); err != nil {
		t.Skip("node_modules de la referencia no está instalado")
	}
	if _, err := os.Stat(filepath.Join(ref, "dist", "index.js")); err != nil {
		t.Skip("dist/index.js de la referencia no está construido")
	}
	return ref
}

func TestStdioHandshakeChecker_Reference(t *testing.T) {
	ref := referenceProjectDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	checker := NewStdioHandshakeChecker()
	res, err := checker.Check(ctx, ref, "")
	if err != nil {
		t.Fatalf("stdio handshake failed: %v (result=%+v)", err, res)
	}
	if !res.Passed || res.Transport != "stdio" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.ServerInfo.Name != "petstore-mini-mcp" {
		t.Fatalf("unexpected server name: %q", res.ServerInfo.Name)
	}
	if res.Instructions == "" {
		t.Fatal("expected non-empty instructions")
	}
	assertTools := append([]string(nil), res.Tools...)
	sort.Strings(assertTools)
	want := []string{"add_pet", "delete_pet", "find_pets_by_status", "get_inventory", "get_pet_by_id"}
	if len(assertTools) != len(want) {
		t.Fatalf("unexpected tools: %v", assertTools)
	}
	for i := range want {
		if assertTools[i] != want[i] {
			t.Fatalf("unexpected tools: %v, want %v", assertTools, want)
		}
	}
}

func TestHTTPHandshakeChecker_Reference(t *testing.T) {
	ref := referenceProjectDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	checker := NewHTTPHandshakeChecker()
	res, err := checker.Check(ctx, ref, "")
	if err != nil {
		t.Fatalf("http handshake failed: %v (result=%+v)", err, res)
	}
	if !res.Passed || res.Transport != "http" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.ServerInfo.Name != "petstore-mini-mcp" {
		t.Fatalf("unexpected server name: %q", res.ServerInfo.Name)
	}
	if res.Instructions == "" {
		t.Fatal("expected non-empty instructions")
	}
	if len(res.Tools) != 5 {
		t.Fatalf("expected 5 tools, got %v", res.Tools)
	}
}
