package application

import (
	"context"
	"errors"
	"testing"

	domain "github.com/alejandro-technology/mcp-anything/internal/curation/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

type fakeIRRepo struct {
	loadIR    *shared.IR
	loadDiags shared.Diagnostics
	loadErr   error
	saveDiags shared.Diagnostics
	saveErr   error
	loadPath  string
	savePath  string
	savedIR   *shared.IR
	loadCalls int
	saveCalls int
	lastCtx   context.Context
}

func (f *fakeIRRepo) Load(ctx context.Context, path string) (*shared.IR, shared.Diagnostics, error) {
	f.loadCalls++
	f.lastCtx = ctx
	f.loadPath = path
	return f.loadIR, f.loadDiags, f.loadErr
}

func (f *fakeIRRepo) Save(ctx context.Context, path string, ir *shared.IR) (shared.Diagnostics, error) {
	f.saveCalls++
	f.lastCtx = ctx
	f.savePath = path
	f.savedIR = ir
	return f.saveDiags, f.saveErr
}

var _ domain.IRRepository = (*fakeIRRepo)(nil)

func TestLoadIRUseCaseDelegates(t *testing.T) {
	ir := &shared.IR{IRVersion: shared.IRVersion}
	diags := shared.Diagnostics{shared.NewWarning(shared.CodeNoTools, "/tools", "sin tools")}
	repo := &fakeIRRepo{loadIR: ir, loadDiags: diags}
	uc := NewLoadIRUseCase(repo)
	gotIR, gotDiags, err := uc.Execute(context.Background(), "/tmp/ir.json")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if gotIR != ir || len(gotDiags) != 1 || repo.loadPath != "/tmp/ir.json" || repo.loadCalls != 1 {
		t.Fatalf("delegation failed: ir=%v diags=%v path=%q calls=%d", gotIR, gotDiags, repo.loadPath, repo.loadCalls)
	}
}

func TestLoadIRUseCasePropagatesError(t *testing.T) {
	wantErr := errors.New("boom")
	repo := &fakeIRRepo{loadErr: wantErr}
	uc := NewLoadIRUseCase(repo)
	if _, _, err := uc.Execute(context.Background(), "/tmp/ir.json"); !errors.Is(err, wantErr) {
		t.Fatalf("got %v, want %v", err, wantErr)
	}
}

func TestLoadIRUseCaseNilRepo(t *testing.T) {
	if _, _, err := NewLoadIRUseCase(nil).Execute(context.Background(), "/x"); !errors.Is(err, shared.ErrInternal) {
		t.Fatalf("nil repo error = %v, want internal", err)
	}
	var uc *LoadIRUseCase
	if _, _, err := uc.Execute(context.Background(), "/x"); !errors.Is(err, shared.ErrInternal) {
		t.Fatalf("nil usecase error = %v, want internal", err)
	}
}

func TestSaveIRUseCaseDelegates(t *testing.T) {
	ir := &shared.IR{IRVersion: shared.IRVersion}
	diags := shared.Diagnostics{shared.NewWarning(shared.CodeRequired, "/api/description", "vacía")}
	repo := &fakeIRRepo{saveDiags: diags}
	uc := NewSaveIRUseCase(repo)
	gotDiags, err := uc.Execute(context.Background(), "/tmp/out.json", ir)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if len(gotDiags) != 1 || repo.savePath != "/tmp/out.json" || repo.saveCalls != 1 || repo.savedIR != ir {
		t.Fatalf("delegation failed: diags=%v path=%q calls=%d", gotDiags, repo.savePath, repo.saveCalls)
	}
}

func TestSaveIRUseCasePropagatesError(t *testing.T) {
	wantErr := errors.New("boom")
	repo := &fakeIRRepo{saveErr: wantErr}
	if _, err := NewSaveIRUseCase(repo).Execute(context.Background(), "/x", &shared.IR{}); !errors.Is(err, wantErr) {
		t.Fatalf("got %v, want %v", err, wantErr)
	}
}

func TestSaveIRUseCaseNilRepo(t *testing.T) {
	if _, err := NewSaveIRUseCase(nil).Execute(context.Background(), "/x", &shared.IR{}); !errors.Is(err, shared.ErrInternal) {
		t.Fatalf("nil repo error = %v, want internal", err)
	}
	var uc *SaveIRUseCase
	if _, err := uc.Execute(context.Background(), "/x", &shared.IR{}); !errors.Is(err, shared.ErrInternal) {
		t.Fatalf("nil usecase error = %v, want internal", err)
	}
}
