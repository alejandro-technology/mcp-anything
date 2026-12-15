package application_test

import (
	"context"
	"testing"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// ---------------------------------------------------------------------------
// Doble de SpecFetcher
// ---------------------------------------------------------------------------

type fetcherCall struct {
	method  string // "Fetch" | "Discover"
	url     string
	headers map[string]string
}

type fakeFetcher struct {
	discoverSpec  domain.FetchedSpec
	discoverTried []string
	discoverErr   error
	fetchSpec     domain.FetchedSpec
	fetchErr      error
	calls         []fetcherCall
}

func (f *fakeFetcher) Fetch(_ context.Context, rawURL string, headers map[string]string) (domain.FetchedSpec, error) {
	f.calls = append(f.calls, fetcherCall{method: "Fetch", url: rawURL, headers: headers})
	return f.fetchSpec, f.fetchErr
}

func (f *fakeFetcher) Discover(_ context.Context, baseURL string, headers map[string]string) (domain.FetchedSpec, []string, error) {
	f.calls = append(f.calls, fetcherCall{method: "Discover", url: baseURL, headers: headers})
	return f.discoverSpec, f.discoverTried, f.discoverErr
}

// ---------------------------------------------------------------------------
// Doble de SpecParser
// ---------------------------------------------------------------------------

type parseCall struct {
	data     []byte
	location string
	source   shared.SourceType
	override string
}

type fakeParser struct {
	ir    *shared.IR
	err   error
	calls []parseCall
}

func (p *fakeParser) Parse(_ context.Context, data []byte, sourceLocation string, sourceType shared.SourceType, baseURLOverride string) (*shared.IR, error) {
	p.calls = append(p.calls, parseCall{data: data, location: sourceLocation, source: sourceType, override: baseURLOverride})
	return p.ir, p.err
}

// ---------------------------------------------------------------------------
// Dobles de FrameworkAnalyzer / AnalyzerRegistry
// ---------------------------------------------------------------------------

type fakeAnalyzer struct {
	name     string
	ir       *shared.IR
	err      error
	analyzed []string
}

func (a *fakeAnalyzer) Name() string { return a.name }

func (a *fakeAnalyzer) Detect(context.Context, string) (bool, error) { return a.err == nil, a.err }

func (a *fakeAnalyzer) Analyze(_ context.Context, rootDir string) (*shared.IR, error) {
	a.analyzed = append(a.analyzed, rootDir)
	return a.ir, a.err
}

// fakeRegistry replica la semántica del registro real: Register acumula y
// Detect devuelve el primer analizador que se auto-reconoce en rootDir.
type fakeRegistry struct {
	analyzers []domain.FrameworkAnalyzer
	analyzer  domain.FrameworkAnalyzer // forzado, prioridad sobre analyzers
	err       error
	detected  []string
}

func (r *fakeRegistry) Register(a domain.FrameworkAnalyzer) {
	r.analyzers = append(r.analyzers, a)
}

func (r *fakeRegistry) Detect(ctx context.Context, rootDir string) (domain.FrameworkAnalyzer, error) {
	r.detected = append(r.detected, rootDir)
	if r.err != nil {
		return nil, r.err
	}
	if r.analyzer != nil {
		return r.analyzer, nil
	}
	for _, a := range r.analyzers {
		ok, err := a.Detect(ctx, rootDir)
		if err != nil {
			return nil, err
		}
		if ok {
			return a, nil
		}
	}
	return nil, nil
}

// ---------------------------------------------------------------------------
// IR de prueba válido
// ---------------------------------------------------------------------------

// validIR construye un IR mínimo que sí supera shared.IR.Validate().
func validIR(t *testing.T, location string) *shared.IR {
	t.Helper()
	ir := shared.New(
		shared.SourceInfo{
			Type:       shared.SourceHTTPOpenAPI,
			Location:   location,
			SpecFormat: shared.SpecOpenAPI30,
		},
		shared.APIInfo{
			Name:               "example-api",
			Title:              "Example API",
			Version:            shared.DefaultAPIVersion,
			BaseURL:            "https://api.example.com",
			Description:        "API de ejemplo para tests.",
			Instructions:       "Usa get_thing para leer.",
			InstructionsSource: shared.InstructionsSynthesized,
		},
		time.Unix(1700000000, 0),
	)
	ir.Tools = []shared.ToolSpec{{
		Name:              "get_thing",
		Group:             "things",
		Summary:           "Get a thing.",
		Description:       "GET /things/{id} — Get a thing.",
		DescriptionSource: shared.DescriptionSpec,
		HTTP:              shared.HTTPBinding{Method: shared.MethodGet, Path: "/things/{id}", Accept: "application/json"},
		InputSchema: shared.SchemaNode{
			Type:     shared.TypeObject,
			Required: []string{"id"},
			Properties: map[string]*shared.SchemaNode{
				"id": {Type: shared.TypeString, Description: "Thing id."},
			},
		},
		ParamBindings: []shared.ParamBinding{{ArgName: "id", In: shared.ParamInPath, WireName: "id"}},
		AuthIDs:       []string{},
	}}
	return ir
}

// mustParse executes fn and fails the test on error.
func mustParse[T any](t *testing.T, v T, err error) T {
	t.Helper()
	if err != nil {
		t.Fatalf("error inesperado: %v", err)
	}
	return v
}
