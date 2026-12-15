package application_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/application"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestParseSpecUseCase_LocalFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	spec := filepath.Join(dir, "openapi.json")
	body := []byte(`{"openapi":"3.1.0","info":{"title":"x"}}`)
	if err := os.WriteFile(spec, body, 0o600); err != nil {
		t.Fatal(err)
	}

	fr := &fakeFetcher{}
	pr := &fakeParser{ir: validIR(t, spec)}
	uc := application.NewParseSpecUseCase(fr, pr)

	res, err := uc.Execute(context.Background(), domain.SourceTarget{
		FilePath:        spec,
		BaseURLOverride: "https://override.example.com",
	})
	mustParse(t, res, err)

	if len(fr.calls) != 0 {
		t.Errorf("un archivo local no debe pasar por la red: %+v", fr.calls)
	}
	c := pr.calls[0]
	if c.source != shared.SourceFileOpenAPI {
		t.Errorf("sourceType = %q, esperado %q", c.source, shared.SourceFileOpenAPI)
	}
	if c.location != spec {
		t.Errorf("location = %q, esperado %q", c.location, spec)
	}
	if string(c.data) != string(body) {
		t.Errorf("data = %s", c.data)
	}
	if c.override != "https://override.example.com" {
		t.Errorf("override = %q", c.override)
	}
	if res.DiscoveredFrom != spec {
		t.Errorf("DiscoveredFrom = %q", res.DiscoveredFrom)
	}
	if len(res.TriedURLs) != 0 {
		t.Errorf("TriedURLs = %v, esperado vacío", res.TriedURLs)
	}
}

func TestParseSpecUseCase_MissingFileIsIOError(t *testing.T) {
	t.Parallel()
	uc := application.NewParseSpecUseCase(&fakeFetcher{}, &fakeParser{ir: validIR(t, "x")})
	_, err := uc.Execute(context.Background(), domain.SourceTarget{
		FilePath: filepath.Join(t.TempDir(), "no-existe.json"),
	})
	if shared.KindOf(err) != shared.KindIO {
		t.Fatalf("kind = %q, esperado %q (%v)", shared.KindOf(err), shared.KindIO, err)
	}
	if !errors.Is(err, shared.ErrIO) {
		t.Errorf("errors.Is(ErrIO) = false")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("se esperaba conservar os.ErrNotExist como causa")
	}
}

func TestParseSpecUseCase_RemoteURL(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{
		"https://svc.example.com/openapi.json",
		"HTTP://svc.example.com/docs-json",
	} {
		raw := raw
		t.Run(raw, func(t *testing.T) {
			t.Parallel()
			fr := &fakeFetcher{fetchSpec: domain.FetchedSpec{
				Data:      []byte("spec"),
				SourceURL: raw,
				FinalURL:  "https://svc.example.com/api-docs",
			}}
			pr := &fakeParser{ir: validIR(t, "x")}
			uc := application.NewParseSpecUseCase(fr, pr)

			_, err := uc.Execute(context.Background(), domain.SourceTarget{
				FilePath: raw,
				Headers:  map[string]string{"X-Api-Key": "k"},
			})
			if err != nil {
				t.Fatalf("error inesperado: %v", err)
			}

			if fr.calls[0].method != "Fetch" {
				t.Errorf("método = %q", fr.calls[0].method)
			}
			if fr.calls[0].url != raw {
				t.Errorf("url = %q", fr.calls[0].url)
			}
			if fr.calls[0].headers["X-Api-Key"] != "k" {
				t.Errorf("headers = %v", fr.calls[0].headers)
			}
			if pr.calls[0].source != shared.SourceHTTPOpenAPI {
				t.Errorf("sourceType = %q", pr.calls[0].source)
			}
			if pr.calls[0].location != "https://svc.example.com/api-docs" {
				t.Errorf("location = %q", pr.calls[0].location)
			}
		})
	}
}

func TestParseSpecUseCase_URLAliasWhenFilePathEmpty(t *testing.T) {
	t.Parallel()
	fr := &fakeFetcher{fetchSpec: domain.FetchedSpec{Data: []byte("s"), SourceURL: "https://a/openapi.json"}}
	pr := &fakeParser{ir: validIR(t, "x")}
	uc := application.NewParseSpecUseCase(fr, pr)

	res, err := uc.Execute(context.Background(), domain.SourceTarget{URL: "https://a/openapi.json"})
	mustParse(t, res, err)
	if res.DiscoveredFrom != "https://a/openapi.json" {
		t.Errorf("DiscoveredFrom = %q", res.DiscoveredFrom)
	}
	if len(res.TriedURLs) != 1 {
		t.Errorf("TriedURLs = %v", res.TriedURLs)
	}
}

func TestParseSpecUseCase_Errors(t *testing.T) {
	t.Parallel()
	valid := validIR(t, "x")

	tests := []struct {
		name       string
		fetch      *fakeFetcher
		nilFetcher bool
		parser     *fakeParser
		target     domain.SourceTarget
		want       shared.ErrorKind
	}{
		{
			name:   "sin spec",
			parser: &fakeParser{ir: valid},
			target: domain.SourceTarget{},
			want:   shared.KindInvalidInput,
		},
		{
			name:       "remota sin fetcher",
			nilFetcher: true,
			parser:     &fakeParser{ir: valid},
			target:     domain.SourceTarget{FilePath: "https://a/openapi.json"},
			want:       shared.KindInternal,
		},
		{
			name:   "fallo de red",
			fetch:  &fakeFetcher{fetchErr: shared.NewErr(shared.KindNetwork, "discovery.http", "timeout")},
			parser: &fakeParser{ir: valid},
			target: domain.SourceTarget{FilePath: "https://a/openapi.json"},
			want:   shared.KindNetwork,
		},
		{
			name:   "spec inválida",
			fetch:  &fakeFetcher{fetchSpec: domain.FetchedSpec{Data: []byte("x")}},
			parser: &fakeParser{err: shared.NewErr(shared.KindSpecInvalid, "openapi.parse", "yaml roto")},
			target: domain.SourceTarget{FilePath: "https://a/openapi.json"},
			want:   shared.KindSpecInvalid,
		},
		{
			name:   "IR inválido",
			fetch:  &fakeFetcher{fetchSpec: domain.FetchedSpec{Data: []byte("x"), FinalURL: "https://a/openapi.json"}},
			parser: &fakeParser{ir: &shared.IR{IRVersion: shared.IRVersion}},
			target: domain.SourceTarget{FilePath: "https://a/openapi.json"},
			want:   shared.KindInvalidIR,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var f domain.SpecFetcher
			if !tc.nilFetcher {
				f = tc.fetch
				if f == nil {
					f = &fakeFetcher{}
				}
			}
			uc := application.NewParseSpecUseCase(f, tc.parser)
			_, err := uc.Execute(context.Background(), tc.target)
			if shared.KindOf(err) != tc.want {
				t.Fatalf("kind = %q, esperado %q (%v)", shared.KindOf(err), tc.want, err)
			}
		})
	}
}

func TestParseSpecUseCase_NilParserIsInternal(t *testing.T) {
	t.Parallel()
	uc := application.NewParseSpecUseCase(&fakeFetcher{}, nil)
	_, err := uc.Execute(context.Background(), domain.SourceTarget{FilePath: "whatever.json"})
	if shared.KindOf(err) != shared.KindInternal {
		t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
	}
}
