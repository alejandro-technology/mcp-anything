package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/application"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestDiscoverHTTPUseCase_Execute(t *testing.T) {
	t.Parallel()

	t.Run("descubre, parsea y devuelve el IR", func(t *testing.T) {
		t.Parallel()
		ir := validIR(t, "https://svc.example.com/v3/api-docs")
		fr := &fakeFetcher{
			discoverSpec: domain.FetchedSpec{
				Data:      []byte(`{"openapi":"3.0.0"}`),
				FinalURL:  "https://svc.example.com/v3/api-docs",
				SourceURL: "https://svc.example.com",
			},
			discoverTried: []string{"https://svc.example.com/openapi.json", "https://svc.example.com/v3/api-docs"},
		}
		pr := &fakeParser{ir: ir}
		uc := application.NewDiscoverHTTPUseCase(fr, pr)

		res, err := uc.Execute(context.Background(), domain.SourceTarget{
			URL:             "https://svc.example.com",
			Headers:         map[string]string{"Authorization": "Bearer x"},
			BaseURLOverride: "https://prod.example.com",
		})
		mustParse(t, res, err)

		if res.IR != ir {
			t.Fatalf("IR esperado propagado, obtenido %+v", res.IR)
		}
		if res.DiscoveredFrom != "https://svc.example.com/v3/api-docs" {
			t.Errorf("DiscoveredFrom = %q", res.DiscoveredFrom)
		}
		if len(res.TriedURLs) != 2 || res.TriedURLs[1] != "https://svc.example.com/v3/api-docs" {
			t.Errorf("TriedURLs = %v", res.TriedURLs)
		}
		if len(fr.calls) != 1 || fr.calls[0].method != "Discover" || fr.calls[0].url != "https://svc.example.com" {
			t.Fatalf("llamadas al fetcher = %+v", fr.calls)
		}
		if fr.calls[0].headers["Authorization"] != "Bearer x" {
			t.Errorf("headers no propagadas: %v", fr.calls[0].headers)
		}
		if len(pr.calls) != 1 {
			t.Fatalf("parser no invocado")
		}
		c := pr.calls[0]
		if c.source != shared.SourceHTTPOpenAPI {
			t.Errorf("sourceType = %q, esperado %q", c.source, shared.SourceHTTPOpenAPI)
		}
		if c.override != "https://prod.example.com" {
			t.Errorf("baseURLOverride = %q", c.override)
		}
		if c.location != "https://svc.example.com/v3/api-docs" {
			t.Errorf("location = %q", c.location)
		}
		if string(c.data) != `{"openapi":"3.0.0"}` {
			t.Errorf("data = %s", c.data)
		}
	})

	t.Run("usa SourceURL cuando no hay FinalURL", func(t *testing.T) {
		t.Parallel()
		fr := &fakeFetcher{discoverSpec: domain.FetchedSpec{
			Data:      []byte(`{}`),
			SourceURL: "https://svc.example.com/openapi.json",
		}}
		pr := &fakeParser{ir: validIR(t, "x")}
		uc := application.NewDiscoverHTTPUseCase(fr, pr)

		res, err := uc.Execute(context.Background(), domain.SourceTarget{URL: " https://svc.example.com "})
		mustParse(t, res, err)
		if res.DiscoveredFrom != "https://svc.example.com/openapi.json" {
			t.Errorf("DiscoveredFrom = %q", res.DiscoveredFrom)
		}
	})

	t.Run("sin URL es invalid_input", func(t *testing.T) {
		t.Parallel()
		uc := application.NewDiscoverHTTPUseCase(&fakeFetcher{}, &fakeParser{})
		_, err := uc.Execute(context.Background(), domain.SourceTarget{URL: "   "})
		if shared.KindOf(err) != shared.KindInvalidInput {
			t.Fatalf("kind = %q, esperado %q (%v)", shared.KindOf(err), shared.KindInvalidInput, err)
		}
		if !errors.Is(err, shared.ErrInvalidInput) {
			t.Errorf("errors.Is(ErrInvalidInput) = false")
		}
	})

	t.Run("propaga el error del discover", func(t *testing.T) {
		t.Parallel()
		sentinel := &shared.Error{Kind: shared.KindSpecNotFound, Op: "discovery.http", Message: "nada"}
		pr := &fakeParser{ir: validIR(t, "x")}
		uc := application.NewDiscoverHTTPUseCase(&fakeFetcher{discoverErr: sentinel}, pr)

		_, err := uc.Execute(context.Background(), domain.SourceTarget{URL: "https://svc.example.com"})
		if !errors.Is(err, shared.ErrSpecNotFound) {
			t.Fatalf("err = %v", err)
		}
		if len(pr.calls) != 0 {
			t.Errorf("el parser no debe invocarse si el descubrimiento falla")
		}
	})

	t.Run("propaga el error del parser", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("yaml roto")
		uc := application.NewDiscoverHTTPUseCase(
			&fakeFetcher{discoverSpec: domain.FetchedSpec{Data: []byte("x"), FinalURL: "https://a/b"}},
			&fakeParser{err: boom},
		)
		_, err := uc.Execute(context.Background(), domain.SourceTarget{URL: "https://a"})
		if !errors.Is(err, boom) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("IR inválido se reporta como invalid_ir con diagnósticos", func(t *testing.T) {
		t.Parallel()
		broken := validIR(t, "https://svc.example.com/openapi.json")
		broken.API.Name = "Bad Name"
		broken.Tools[0].Name = "1bad"
		uc := application.NewDiscoverHTTPUseCase(
			&fakeFetcher{discoverSpec: domain.FetchedSpec{Data: []byte("x"), FinalURL: "https://svc"}},
			&fakeParser{ir: broken},
		)
		_, err := uc.Execute(context.Background(), domain.SourceTarget{URL: "https://svc"})
		if shared.KindOf(err) != shared.KindInvalidIR {
			t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
		}
		diags := shared.DiagnosticsOf(err)
		if len(diags) < 2 {
			t.Fatalf("diagnósticos = %v", diags)
		}
		if !diags.HasErrors() {
			t.Errorf("se esperaban errores en los diagnósticos")
		}
	})

	t.Run("los warnings de validación se propagan en DiscoveryResult.Warnings", func(t *testing.T) {
		t.Parallel()
		ir := validIR(t, "https://svc.example.com/openapi.json")
		ir.API.Description = ""
		ir.AddWarning(shared.NewWarning(shared.CodeNameTruncated, "/tools/0/name", "nombre truncado"))
		uc := application.NewDiscoverHTTPUseCase(
			&fakeFetcher{discoverSpec: domain.FetchedSpec{Data: []byte("x"), FinalURL: "https://svc"}},
			&fakeParser{ir: ir},
		)
		res, err := uc.Execute(context.Background(), domain.SourceTarget{URL: "https://svc"})
		mustParse(t, res, err)
		if res.Warnings.HasErrors() {
			t.Errorf("warnings con errores: %v", res.Warnings)
		}
		if len(res.Warnings) != 1 || res.Warnings[0].Code != shared.CodeRequired {
			t.Errorf("warnings de capa = %v", res.Warnings)
		}
		if len(ir.Warnings) != 1 || ir.Warnings[0].Code != shared.CodeNameTruncated {
			t.Errorf("warnings del IR = %v", ir.Warnings)
		}
	})

	t.Run("adaptadores ausentes es internal", func(t *testing.T) {
		t.Parallel()
		uc := application.NewDiscoverHTTPUseCase(nil, nil)
		_, err := uc.Execute(context.Background(), domain.SourceTarget{URL: "https://svc"})
		if shared.KindOf(err) != shared.KindInternal {
			t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
		}
	})
}
