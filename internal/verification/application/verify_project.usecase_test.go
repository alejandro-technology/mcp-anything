package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
	domain "github.com/alejandro-technology/mcp-anything/internal/verification/domain"
)

type fakeBuildChecker struct {
	result domain.CheckResult
	err    error
	calls  int
}

func (f *fakeBuildChecker) Check(_ context.Context, _ string, _ bool) (domain.CheckResult, error) {
	f.calls++
	return f.result, f.err
}

type fakeHandshakeChecker struct {
	transport string
	result    domain.HandshakeResult
	err       error
	calls     int
}

func (f *fakeHandshakeChecker) Transport() string { return f.transport }

func (f *fakeHandshakeChecker) Check(_ context.Context, _ string, _ string) (domain.HandshakeResult, error) {
	f.calls++
	res := f.result
	if res.Transport == "" {
		res.Transport = f.transport
	}
	return res, f.err
}

func okBuild() domain.CheckResult {
	return domain.CheckResult{Name: "build", Passed: true, Message: "ok"}
}

func okHandshake(transport string) domain.HandshakeResult {
	return domain.HandshakeResult{
		Transport:    transport,
		Passed:       true,
		ServerInfo:   domain.ServerInfo{Name: "demo-mcp", Version: "1.0.0"},
		Instructions: "Usa las tools con cuidado.",
		Tools:        []string{"list_items"},
	}
}

func writeTransportFiles(t *testing.T, dir string, stdio, http bool) {
	t.Helper()
	base := filepath.Join(dir, "src", "shared", "infrastructure", "mcp")
	if err := os.MkdirAll(base, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if stdio {
		if err := os.WriteFile(filepath.Join(base, "stdio.transport.ts"), []byte("export {};\n"), 0o644); err != nil {
			t.Fatalf("write stdio: %v", err)
		}
	}
	if http {
		if err := os.WriteFile(filepath.Join(base, "http.transport.ts"), []byte("export {};\n"), 0o644); err != nil {
			t.Fatalf("write http: %v", err)
		}
	}
}

func writeIR(t *testing.T, dir string, toolNames ...string) {
	t.Helper()
	ir := shared.New(
		shared.SourceInfo{
			Type:       shared.SourceHTTPOpenAPI,
			Location:   "https://example.com/openapi.json",
			SpecFormat: shared.SpecOpenAPI30,
		},
		shared.APIInfo{
			Name:               "demo-mcp",
			Title:              "Demo MCP",
			Version:            "1.0.0",
			BaseURL:            "https://example.com",
			Description:        "Demo API",
			Instructions:       "Instrucciones curadas.",
			InstructionsSource: shared.InstructionsCurated,
		},
		time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	)
	for _, name := range toolNames {
		ir.Tools = append(ir.Tools, shared.ToolSpec{
			Name:              name,
			Group:             "items",
			Summary:           "List items.",
			Description:       "Lista items del catálogo.",
			DescriptionSource: shared.DescriptionCurated,
			HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/items", Accept: "application/json"},
			InputSchema:       shared.SchemaNode{Type: shared.TypeObject, Properties: map[string]*shared.SchemaNode{}},
			ParamBindings:     []shared.ParamBinding{},
			AuthIDs:           []string{},
			Annotations:       shared.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: true},
		})
	}
	raw, _, err := shared.Marshal(ir)
	if err != nil {
		t.Fatalf("marshal IR: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mcp-anything.ir.json"), raw, 0o644); err != nil {
		t.Fatalf("write IR: %v", err)
	}
}

func TestVerifyProject_AutoDetectsTransportsAndPasses(t *testing.T) {
	dir := t.TempDir()
	writeTransportFiles(t, dir, true, true)

	build := &fakeBuildChecker{result: okBuild()}
	stdio := &fakeHandshakeChecker{transport: "stdio", result: okHandshake("stdio")}
	http := &fakeHandshakeChecker{transport: "http", result: okHandshake("http")}
	uc := NewVerifyProjectUseCase(build, stdio, http)

	report, err := uc.Execute(context.Background(), domain.VerifyOptions{ProjectDir: dir})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !report.Passed {
		t.Fatalf("report should pass: %+v", report)
	}
	if build.calls != 1 || stdio.calls != 1 || http.calls != 1 {
		t.Fatalf("unexpected calls build=%d stdio=%d http=%d", build.calls, stdio.calls, http.calls)
	}
	if len(report.Handshakes) != 2 {
		t.Fatalf("expected 2 handshakes, got %d", len(report.Handshakes))
	}
}

func TestVerifyProject_ExplicitTransportsFiltersCheckers(t *testing.T) {
	dir := t.TempDir()
	writeTransportFiles(t, dir, true, true)

	build := &fakeBuildChecker{result: okBuild()}
	stdio := &fakeHandshakeChecker{transport: "stdio", result: okHandshake("stdio")}
	http := &fakeHandshakeChecker{transport: "http", result: okHandshake("http")}
	uc := NewVerifyProjectUseCase(build, stdio, http)

	report, err := uc.Execute(context.Background(), domain.VerifyOptions{
		ProjectDir: dir,
		Transports: []string{"http"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !report.Passed {
		t.Fatalf("report should pass: %+v", report)
	}
	if stdio.calls != 0 || http.calls != 1 {
		t.Fatalf("expected only http called: stdio=%d http=%d", stdio.calls, http.calls)
	}
}

func TestVerifyProject_BuildFailureStops(t *testing.T) {
	dir := t.TempDir()
	writeTransportFiles(t, dir, true, false)

	build := &fakeBuildChecker{result: domain.CheckResult{Name: "build", Passed: false, Message: "typecheck falló"}}
	stdio := &fakeHandshakeChecker{transport: "stdio", result: okHandshake("stdio")}
	uc := NewVerifyProjectUseCase(build, stdio)

	report, err := uc.Execute(context.Background(), domain.VerifyOptions{ProjectDir: dir})
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, shared.ErrVerification) {
		t.Fatalf("expected KindVerification, got %v", err)
	}
	if report.Passed {
		t.Fatal("report must not pass")
	}
	if stdio.calls != 0 {
		t.Fatalf("handshakes should not run after build failure, got %d", stdio.calls)
	}
}

func TestVerifyProject_BuildErrorPreservesResult(t *testing.T) {
	dir := t.TempDir()
	writeTransportFiles(t, dir, true, false)

	build := &fakeBuildChecker{result: domain.CheckResult{Name: "build", Passed: false}, err: errors.New("npm missing")}
	uc := NewVerifyProjectUseCase(build)

	report, err := uc.Execute(context.Background(), domain.VerifyOptions{ProjectDir: dir})
	if err == nil || !errors.Is(err, shared.ErrVerification) {
		t.Fatalf("expected verification error, got %v", err)
	}
	if report.Build.Passed {
		t.Fatal("report build should not pass")
	}
	if len(shared.DiagnosticsOf(err)) == 0 {
		t.Fatal("expected diagnostics on error")
	}
}

func TestVerifyProject_MissingMetadataFails(t *testing.T) {
	dir := t.TempDir()
	writeTransportFiles(t, dir, true, false)

	bad := okHandshake("stdio")
	bad.ServerInfo.Name = ""
	build := &fakeBuildChecker{result: okBuild()}
	stdio := &fakeHandshakeChecker{transport: "stdio", result: bad}
	uc := NewVerifyProjectUseCase(build, stdio)

	report, err := uc.Execute(context.Background(), domain.VerifyOptions{ProjectDir: dir})
	if err == nil || !errors.Is(err, shared.ErrVerification) {
		t.Fatalf("expected verification error, got %v", err)
	}
	if report.Passed {
		t.Fatal("report must not pass")
	}
	if len(report.Handshakes) != 1 || report.Handshakes[0].Passed {
		t.Fatalf("handshake should be marked failed: %+v", report.Handshakes)
	}
}

func TestVerifyProject_MissingInstructionsFails(t *testing.T) {
	dir := t.TempDir()
	writeTransportFiles(t, dir, true, false)

	bad := okHandshake("stdio")
	bad.Instructions = "   "
	build := &fakeBuildChecker{result: okBuild()}
	stdio := &fakeHandshakeChecker{transport: "stdio", result: bad}
	uc := NewVerifyProjectUseCase(build, stdio)

	report, err := uc.Execute(context.Background(), domain.VerifyOptions{ProjectDir: dir})
	if err == nil || !errors.Is(err, shared.ErrVerification) {
		t.Fatalf("expected verification error, got %v", err)
	}
	if report.Passed {
		t.Fatal("report must not pass")
	}
}

func TestVerifyProject_CrossChecksIRTools(t *testing.T) {
	dir := t.TempDir()
	writeTransportFiles(t, dir, true, false)
	writeIR(t, dir, "list_items")

	build := &fakeBuildChecker{result: okBuild()}
	stdio := &fakeHandshakeChecker{transport: "stdio", result: okHandshake("stdio")}
	uc := NewVerifyProjectUseCase(build, stdio)

	if _, err := uc.Execute(context.Background(), domain.VerifyOptions{ProjectDir: dir}); err != nil {
		t.Fatalf("matching tools should pass: %v", err)
	}

	mismatch := okHandshake("stdio")
	mismatch.Tools = []string{"other_tool"}
	stdosecond := &fakeHandshakeChecker{transport: "stdio", result: mismatch}
	uc2 := NewVerifyProjectUseCase(&fakeBuildChecker{result: okBuild()}, stdosecond)
	report, err := uc2.Execute(context.Background(), domain.VerifyOptions{ProjectDir: dir})
	if err == nil || !errors.Is(err, shared.ErrVerification) {
		t.Fatalf("expected verification error, got %v", err)
	}
	if report.Passed {
		t.Fatal("report must not pass on tool mismatch")
	}
}

func TestVerifyProject_InvalidIRFails(t *testing.T) {
	dir := t.TempDir()
	writeTransportFiles(t, dir, true, false)
	if err := os.WriteFile(filepath.Join(dir, "mcp-anything.ir.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatalf("write invalid IR: %v", err)
	}

	build := &fakeBuildChecker{result: okBuild()}
	stdio := &fakeHandshakeChecker{transport: "stdio", result: okHandshake("stdio")}
	uc := NewVerifyProjectUseCase(build, stdio)

	report, err := uc.Execute(context.Background(), domain.VerifyOptions{ProjectDir: dir})
	if err == nil || !errors.Is(err, shared.ErrVerification) {
		t.Fatalf("expected verification error, got %v", err)
	}
	if report.Passed {
		t.Fatal("report must not pass")
	}
	if stdio.calls != 0 {
		t.Fatalf("handshake should not run with unreadable IR, got %d calls", stdio.calls)
	}
}
