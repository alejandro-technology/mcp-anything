package application

import (
	"context"
	"errors"
	"io/fs"
	"reflect"
	"testing"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/generation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// --- mocks ------------------------------------------------------------------

type mockGenerator struct {
	files []domain.GeneratedFile
	err   error
	calls int
	gotIR *shared.IR
	gotOp domain.GenerateOptions
}

func (m *mockGenerator) Generate(_ context.Context, ir *shared.IR, opts domain.GenerateOptions) ([]domain.GeneratedFile, error) {
	m.calls++
	m.gotIR = ir
	m.gotOp = opts
	return m.files, m.err
}

type mockWriter struct {
	err     error
	calls   int
	outDir  string
	written []domain.GeneratedFile
}

func (m *mockWriter) WriteFiles(_ context.Context, outDir string, files []domain.GeneratedFile) error {
	m.calls++
	m.outDir = outDir
	m.written = files
	return m.err
}

// --- fixtures ---------------------------------------------------------------

func validIR() *shared.IR {
	ir := shared.New(
		shared.SourceInfo{Type: shared.SourceHTTPOpenAPI, Location: "https://example.com/openapi.json", SpecFormat: shared.SpecOpenAPI30},
		shared.APIInfo{
			Name: "demo-mcp", Title: "Demo", Version: "1.0.0", BaseURL: "https://example.com/api",
			Description: "demo", Instructions: "use it", InstructionsSource: shared.InstructionsSynthesized,
		},
		mustTime(),
	)
	ir.Tools = []shared.ToolSpec{
		tool("list_items", "items"),
		tool("get_item", "items"),
		tool("get_user", "users"),
	}
	return ir
}

func tool(name, group string) shared.ToolSpec {
	return shared.ToolSpec{
		Name:              name,
		Group:             group,
		Description:       "desc " + name,
		DescriptionSource: shared.DescriptionSynthesized,
		HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/" + name},
		InputSchema:       shared.SchemaNode{Type: shared.TypeObject},
		ParamBindings:     []shared.ParamBinding{},
		AuthIDs:           []string{},
	}
}

func mustTime() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }

func okOpts() domain.GenerateOptions {
	return domain.GenerateOptions{OutDir: "/tmp/out", Transport: domain.TransportBoth}
}

// --- tests ------------------------------------------------------------------

func TestExecute_HappyPath(t *testing.T) {
	gen := &mockGenerator{files: []domain.GeneratedFile{
		{Path: "z.ts", Content: []byte("z"), Mode: 0o644},
		{Path: "a/b.ts", Content: []byte("b"), Mode: 0o644},
	}}
	wr := &mockWriter{}
	uc := NewGenerateProjectUseCase(gen, wr)

	res, err := uc.Execute(context.Background(), validIR(), okOpts())
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if gen.calls != 1 || wr.calls != 1 {
		t.Fatalf("calls generator=%d writer=%d, want 1/1", gen.calls, wr.calls)
	}
	if wr.outDir != "/tmp/out" {
		t.Errorf("writer outDir = %q", wr.outDir)
	}
	if len(wr.written) != 2 {
		t.Errorf("writer received %d files, want 2", len(wr.written))
	}
	if res.OutDir != "/tmp/out" || res.Transport != domain.TransportBoth {
		t.Errorf("result meta = %+v", res)
	}
	if want := []string{"a/b.ts", "z.ts"}; !reflect.DeepEqual(res.Files, want) {
		t.Errorf("Files = %v, want sorted %v", res.Files, want)
	}
	if want := []string{"items", "users"}; !reflect.DeepEqual(res.Groups, want) {
		t.Errorf("Groups = %v, want %v", res.Groups, want)
	}
	if res.ToolCount != 3 {
		t.Errorf("ToolCount = %d, want 3", res.ToolCount)
	}
}

func TestExecute_InvalidOptionsStopsBeforeGenerating(t *testing.T) {
	gen := &mockGenerator{}
	wr := &mockWriter{}
	uc := NewGenerateProjectUseCase(gen, wr)

	_, err := uc.Execute(context.Background(), validIR(), domain.GenerateOptions{OutDir: "", Transport: domain.TransportStdio})
	if !errors.Is(err, shared.ErrInvalidInput) {
		t.Fatalf("err = %v, want KindInvalidInput", err)
	}
	if gen.calls != 0 || wr.calls != 0 {
		t.Errorf("ports must not be called on invalid options (gen=%d wr=%d)", gen.calls, wr.calls)
	}
}

func TestExecute_InvalidIRStopsBeforeGenerating(t *testing.T) {
	gen := &mockGenerator{}
	wr := &mockWriter{}
	uc := NewGenerateProjectUseCase(gen, wr)

	ir := validIR()
	ir.IRVersion = "9.9"
	_, err := uc.Execute(context.Background(), ir, okOpts())
	if !errors.Is(err, shared.ErrUnsupportedIRVersion) {
		t.Fatalf("err = %v, want KindUnsupportedIRVersion", err)
	}
	if gen.calls != 0 || wr.calls != 0 {
		t.Errorf("ports must not be called on invalid IR")
	}
}

func TestExecute_NilIR(t *testing.T) {
	uc := NewGenerateProjectUseCase(&mockGenerator{}, &mockWriter{})
	_, err := uc.Execute(context.Background(), nil, okOpts())
	if !errors.Is(err, shared.ErrInvalidIR) {
		t.Fatalf("err = %v, want KindInvalidIR", err)
	}
}

func TestExecute_GeneratorErrorIsClassifiedAsGeneration(t *testing.T) {
	gen := &mockGenerator{err: errors.New("boom")}
	wr := &mockWriter{}
	uc := NewGenerateProjectUseCase(gen, wr)

	_, err := uc.Execute(context.Background(), validIR(), okOpts())
	if shared.KindOf(err) != shared.KindGeneration {
		t.Fatalf("kind = %q, want generation (err=%v)", shared.KindOf(err), err)
	}
	if wr.calls != 0 {
		t.Errorf("writer must not run when generation fails")
	}
}

func TestExecute_TypedGeneratorErrorIsPreserved(t *testing.T) {
	typed := shared.NewErr(shared.KindInvalidIR, "gen", "custom")
	uc := NewGenerateProjectUseCase(&mockGenerator{err: typed}, &mockWriter{})

	_, err := uc.Execute(context.Background(), validIR(), okOpts())
	if !errors.Is(err, typed) || shared.KindOf(err) != shared.KindInvalidIR {
		t.Fatalf("typed error not preserved: %v", err)
	}
}

func TestExecute_WriterErrorIsClassifiedAsIO(t *testing.T) {
	gen := &mockGenerator{files: []domain.GeneratedFile{{Path: "a.ts"}}}
	wr := &mockWriter{err: fs.ErrPermission}
	uc := NewGenerateProjectUseCase(gen, wr)

	_, err := uc.Execute(context.Background(), validIR(), okOpts())
	if shared.KindOf(err) != shared.KindIO {
		t.Fatalf("kind = %q, want io (err=%v)", shared.KindOf(err), err)
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("underlying cause must remain reachable via errors.Is")
	}
}

func TestExecute_PassesIRAndOptionsToGenerator(t *testing.T) {
	gen := &mockGenerator{}
	uc := NewGenerateProjectUseCase(gen, &mockWriter{})
	ir := validIR()
	opts := domain.GenerateOptions{OutDir: "/x", Transport: domain.TransportHTTP, SaveIR: true, Overwrite: true}

	res, err := uc.Execute(context.Background(), ir, opts)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if gen.gotIR != ir || gen.gotOp != opts {
		t.Errorf("generator received unexpected IR/options")
	}
	if len(res.Files) != 0 || res.Transport != domain.TransportHTTP {
		t.Errorf("empty generation result = %+v", res)
	}
}
