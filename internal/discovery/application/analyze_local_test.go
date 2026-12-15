package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/application"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestAnalyzeLocalUseCase_Success(t *testing.T) {
	t.Parallel()

	ir := validIR(t, "/srv/app")
	ir.Source = shared.SourceInfo{
		Type:       shared.SourceLocalNestJS,
		Location:   "/srv/app",
		SpecFormat: shared.SpecNestJSAST,
		Framework:  "nestjs",
	}
	an := &fakeAnalyzer{name: "nestjs", ir: ir}
	reg := &fakeRegistry{analyzer: an}
	uc := application.NewAnalyzeLocalUseCase(reg)

	res, err := uc.Execute(context.Background(), domain.SourceTarget{LocalDir: "/srv/app/"})
	mustParse(t, res, err)

	if res.IR != ir {
		t.Errorf("IR no propagado")
	}
	if res.DiscoveredFrom != "/srv/app" {
		t.Errorf("DiscoveredFrom = %q", res.DiscoveredFrom)
	}
	if len(an.analyzed) != 1 || an.analyzed[0] != "/srv/app" {
		t.Errorf("Analyze dirs = %v", an.analyzed)
	}
	if len(reg.detected) != 1 {
		t.Errorf("Detect dirs = %v", reg.detected)
	}
}

func TestAnalyzeLocalUseCase_FrameworkNotDetected(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		reg  domain.AnalyzerRegistry
	}{
		{"registro nil", nil},
		{"registro sin analizadores", &fakeRegistry{analyzer: nil}},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			uc := application.NewAnalyzeLocalUseCase(tc.reg)
			_, err := uc.Execute(context.Background(), domain.SourceTarget{LocalDir: t.TempDir()})
			if !errors.Is(err, shared.ErrFrameworkNotDetected) {
				t.Fatalf("errors.Is(ErrFrameworkNotDetected) = false, err = %v", err)
			}
			if shared.KindOf(err) != shared.KindFrameworkNotDetected {
				t.Fatalf("kind = %q", shared.KindOf(err))
			}
		})
	}
}

func TestAnalyzeLocalUseCase_Errors(t *testing.T) {
	t.Parallel()

	t.Run("sin directorio", func(t *testing.T) {
		t.Parallel()
		uc := application.NewAnalyzeLocalUseCase(&fakeRegistry{analyzer: &fakeAnalyzer{name: "nestjs"}})
		_, err := uc.Execute(context.Background(), domain.SourceTarget{LocalDir: "  "})
		if shared.KindOf(err) != shared.KindInvalidInput {
			t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
		}
	})

	t.Run("error de detección", func(t *testing.T) {
		t.Parallel()
		boom := shared.NewErr(shared.KindIO, "fs.stat", "permiso denegado")
		uc := application.NewAnalyzeLocalUseCase(&fakeRegistry{err: boom})
		_, err := uc.Execute(context.Background(), domain.SourceTarget{LocalDir: "/srv/app"})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
		if errors.Is(err, shared.ErrFrameworkNotDetected) {
			t.Errorf("un fallo de E/S no debe disfrazarse de framework_no_detected")
		}
	})

	t.Run("error de análisis", func(t *testing.T) {
		t.Parallel()
		boom := shared.NewErr(shared.KindInternal, "nestjs.analyze", "tsconfig ilegible")
		an := &fakeAnalyzer{name: "nestjs", err: boom}
		uc := application.NewAnalyzeLocalUseCase(&fakeRegistry{analyzer: an})
		_, err := uc.Execute(context.Background(), domain.SourceTarget{LocalDir: "/srv/app"})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("IR inválido del analizador", func(t *testing.T) {
		t.Parallel()
		an := &fakeAnalyzer{name: "nestjs", ir: &shared.IR{IRVersion: shared.IRVersion}}
		uc := application.NewAnalyzeLocalUseCase(&fakeRegistry{analyzer: an})
		_, err := uc.Execute(context.Background(), domain.SourceTarget{LocalDir: "/srv/app"})
		if shared.KindOf(err) != shared.KindInvalidIR {
			t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
		}
	})
}

// TestRegistryContract verifica que los dobles satisfacen los puertos de domain,
// documentando la forma exacta que la capa application espera de infrastructure.
func TestRegistryContract(t *testing.T) {
	t.Parallel()

	var _ domain.AnalyzerRegistry = &fakeRegistry{}
	var _ domain.FrameworkAnalyzer = &fakeAnalyzer{}
	var _ domain.SpecFetcher = &fakeFetcher{}
	var _ domain.SpecParser = &fakeParser{}

	an := &fakeAnalyzer{name: "nestjs"}
	reg := &fakeRegistry{}
	reg.Register(an)
	got, err := reg.Detect(context.Background(), "/srv/app")
	mustParse(t, got, err)
	if got != an {
		t.Fatalf("Detect devolvió %+v", got)
	}
	if ok, err := got.Detect(context.Background(), "/srv/app"); err != nil || !ok {
		t.Fatalf("Detect(analyzer) = %v, %v", ok, err)
	}
	if got.Name() != "nestjs" {
		t.Errorf("Name = %q", got.Name())
	}
}
