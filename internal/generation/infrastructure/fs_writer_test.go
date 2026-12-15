package infrastructure

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func file(p, content string) domain.GeneratedFile {
	return domain.GeneratedFile{Path: p, Content: []byte(content), Mode: 0o644}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	return string(b)
}

func assertKindIO(t *testing.T, err error) {
	t.Helper()
	if shared.KindOf(err) != shared.KindIO {
		t.Fatalf("kind = %q, want io (err=%v)", shared.KindOf(err), err)
	}
}

func TestFSWriter_WritesNestedFilesAndCreatesOutDir(t *testing.T) {
	out := filepath.Join(t.TempDir(), "does", "not", "exist")
	w := NewFSWriter(false)

	files := []domain.GeneratedFile{
		file("package.json", "{}\n"),
		file("src/modules/pet/domain/pet.schemas.ts", "export {};\n"),
		{Path: "bin/run.sh", Content: []byte("#!/bin/sh\n"), Mode: 0o755},
		{Path: "zero-mode.txt", Content: []byte("z")}, // Mode 0 -> 0644
	}
	if err := w.WriteFiles(context.Background(), out, files); err != nil {
		t.Fatalf("WriteFiles: %v", err)
	}

	if got := readFile(t, filepath.Join(out, "src", "modules", "pet", "domain", "pet.schemas.ts")); got != "export {};\n" {
		t.Errorf("content = %q", got)
	}
	info, err := os.Stat(filepath.Join(out, "bin", "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Errorf("run.sh no es ejecutable: %v", info.Mode())
	}
	// Mode 0 se sustituye por 0644 (la umask puede recortarlo; comprobamos al menos rw del propietario).
	if info, _ := os.Stat(filepath.Join(out, "zero-mode.txt")); info.Mode().Perm()&0o600 != 0o600 {
		t.Errorf("zero mode perm = %v, want owner rw", info.Mode().Perm())
	}
}

func TestFSWriter_RejectsPathTraversalBeforeWriting(t *testing.T) {
	bad := []string{
		"",
		"/etc/passwd",
		"../escape.txt",
		"a/../../escape.txt",
		"..",
		".",
		`windows\path.txt`,
		"nul\x00byte.txt",
		"a/../../../b",
	}
	for _, p := range bad {
		t.Run(p, func(t *testing.T) {
			out := t.TempDir()
			w := NewFSWriter(true)
			err := w.WriteFiles(context.Background(), out, []domain.GeneratedFile{
				file("safe.txt", "ok"),
				file(p, "bad"),
			})
			assertKindIO(t, err)
			if _, statErr := os.Stat(filepath.Join(out, "safe.txt")); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("partial write: safe.txt was created despite invalid path %q", p)
			}
		})
	}
}

func TestFSWriter_RejectsDuplicatesAndDirectoryTargets(t *testing.T) {
	out := t.TempDir()
	w := NewFSWriter(false)

	assertKindIO(t, w.WriteFiles(context.Background(), out, []domain.GeneratedFile{file("a.ts", "1"), file("./a.ts", "2")}))

	if err := os.MkdirAll(filepath.Join(out, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	assertKindIO(t, w.WriteFiles(context.Background(), out, []domain.GeneratedFile{file("dir", "x")}))
}

func TestFSWriter_ExistingFilesRequireOverwrite(t *testing.T) {
	out := t.TempDir()
	existing := filepath.Join(out, "keep.ts")
	if err := os.WriteFile(existing, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Sin overwrite: rechaza y no escribe nada del lote.
	err := NewFSWriter(false).WriteFiles(context.Background(), out, []domain.GeneratedFile{file("new.ts", "n"), file("keep.ts", "replaced")})
	assertKindIO(t, err)
	if got := readFile(t, existing); got != "original" {
		t.Errorf("existing file modified without overwrite: %q", got)
	}
	if _, statErr := os.Stat(filepath.Join(out, "new.ts")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("batch partially written after refusal")
	}

	// Con overwrite: reemplaza.
	if err := NewFSWriter(true).WriteFiles(context.Background(), out, []domain.GeneratedFile{file("keep.ts", "replaced")}); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	if got := readFile(t, existing); got != "replaced" {
		t.Errorf("overwrite did not replace content: %q", got)
	}
}

func TestFSWriter_RefusesSymlinkTargets(t *testing.T) {
	out := t.TempDir()
	victim := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(victim, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(out, "link.ts")); err != nil {
		t.Fatal(err)
	}

	err := NewFSWriter(true).WriteFiles(context.Background(), out, []domain.GeneratedFile{file("link.ts", "pwned")})
	assertKindIO(t, err)
	if got := readFile(t, victim); got != "secret" {
		t.Errorf("symlink target was overwritten: %q", got)
	}
}

func TestFSWriter_RefusesSymlinkedParentEscapingRoot(t *testing.T) {
	out := t.TempDir()
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(out, "sub")); err != nil {
		t.Fatal(err)
	}

	err := NewFSWriter(false).WriteFiles(context.Background(), out, []domain.GeneratedFile{file("sub/x.ts", "x")})
	assertKindIO(t, err)
	if _, statErr := os.Stat(filepath.Join(elsewhere, "x.ts")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("file escaped outDir through a symlinked parent")
	}
}

func TestFSWriter_EmptyOutDirAndCancelledContext(t *testing.T) {
	w := NewFSWriter(false)
	assertKindIO(t, w.WriteFiles(context.Background(), "  ", []domain.GeneratedFile{file("a", "a")}))

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := t.TempDir()
	assertKindIO(t, w.WriteFiles(ctx, out, []domain.GeneratedFile{file("a.txt", "a")}))
	if _, statErr := os.Stat(filepath.Join(out, "a.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("file written despite cancelled context")
	}
}

func TestCleanRelPath(t *testing.T) {
	good := map[string]string{
		"a.ts":            "a.ts",
		"src//x/./y.ts":   "src/x/y.ts",
		"src/modules/a/b": "src/modules/a/b",
	}
	for in, want := range good {
		got, err := cleanRelPath(in)
		if err != nil || got != want {
			t.Errorf("cleanRelPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "/x", "../x", "a/../../x", ".", "..", `a\b`, "a\x00b", "C:/x"} {
		if _, err := cleanRelPath(in); shared.KindOf(err) != shared.KindIO {
			t.Errorf("cleanRelPath(%q) should fail with io, got %v", in, err)
		}
	}
}

func TestWithin(t *testing.T) {
	root := filepath.FromSlash("/srv/out")
	if !within(root, filepath.FromSlash("/srv/out/a/b")) {
		t.Errorf("child should be within root")
	}
	if within(root, filepath.FromSlash("/srv/outside")) {
		t.Errorf("sibling with common prefix must not be within root")
	}
	if within(root, filepath.FromSlash("/srv")) {
		t.Errorf("parent must not be within root")
	}
}
