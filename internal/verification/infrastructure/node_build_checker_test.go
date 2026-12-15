package infrastructure

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeFakeNPM(t *testing.T, script string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake npm script test uses POSIX shell")
	}
	binDir := t.TempDir()
	path := filepath.Join(binDir, "npm")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatalf("write fake npm: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return binDir
}

func TestNodeBuildChecker_Success(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "npm.log")
	writeFakeNPM(t, `echo "$@" >> "`+logFile+`"
echo "ok $@"
exit 0`)

	projectDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projectDir, "package.json"), []byte(`{"name":"demo"}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}

	checker := NewNodeBuildChecker()
	res, err := checker.Check(context.Background(), projectDir, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Passed {
		t.Fatalf("build should pass: %+v", res)
	}
	if res.Name != "build" {
		t.Fatalf("unexpected check name: %q", res.Name)
	}
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read npm log: %v", err)
	}
	log := string(raw)
	if !strings.Contains(log, "run typecheck") || !strings.Contains(log, "run build") {
		t.Fatalf("expected typecheck and build invocations, got:\n%s", log)
	}
	if strings.Contains(log, "install") {
		t.Fatalf("skipInstall should skip npm install, got:\n%s", log)
	}
}

func TestNodeBuildChecker_InstallWhenNodeModulesMissing(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "npm.log")
	writeFakeNPM(t, `echo "$@" >> "`+logFile+`"
exit 0`)

	projectDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projectDir, "package.json"), []byte(`{"name":"demo"}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}

	_, err := NewNodeBuildChecker().Check(context.Background(), projectDir, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	raw, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read npm log: %v", err)
	}
	if !strings.Contains(string(raw), "install --no-audit --no-fund") {
		t.Fatalf("expected npm install invocation, got:\n%s", raw)
	}
}

func TestNodeBuildChecker_TypecheckFailure(t *testing.T) {
	writeFakeNPM(t, `if [ "$1" = "run" ] && [ "$2" = "typecheck" ]; then
  echo "TS2322: type error"
  exit 2
fi
exit 0`)

	projectDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projectDir, "package.json"), []byte(`{"name":"demo"}`), 0o644); err != nil {
		t.Fatalf("write package.json: %v", err)
	}

	res, err := NewNodeBuildChecker().Check(context.Background(), projectDir, true)
	if err == nil {
		t.Fatal("expected error on typecheck failure")
	}
	if res.Passed {
		t.Fatal("result should not pass")
	}
	if !strings.Contains(res.Output, "TS2322") {
		t.Fatalf("expected compiler output, got %q", res.Output)
	}
}

func TestNodeBuildChecker_MissingPackageJSON(t *testing.T) {
	res, err := NewNodeBuildChecker().Check(context.Background(), t.TempDir(), true)
	if err == nil {
		t.Fatal("expected error for missing package.json")
	}
	if res.Passed {
		t.Fatal("result should not pass")
	}
}
