package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// DiscoverHTTPUseCase implementa `mcp-anything --http <baseURL>`: descubre la
// spec expuesta por un servicio en ejecución y la traduce al IR canónico.
type DiscoverHTTPUseCase struct {
	fetcher domain.SpecFetcher
	parser  domain.SpecParser
}

// NewDiscoverHTTPUseCase inyecta los adaptadores del caso de uso.
func NewDiscoverHTTPUseCase(fetcher domain.SpecFetcher, parser domain.SpecParser) *DiscoverHTTPUseCase {
	return &DiscoverHTTPUseCase{fetcher: fetcher, parser: parser}
}

// Execute descubre, parsea y valida. Un IR que no supera Validate() es error:
// discovery nunca entrega un contrato roto a curation/generation.
func (u *DiscoverHTTPUseCase) Execute(ctx context.Context, target domain.SourceTarget) (domain.DiscoveryResult, error) {
	const op = "discovery.usecase.http"

	baseURL := strings.TrimSpace(target.URL)
	if baseURL == "" {
		return domain.DiscoveryResult{}, shared.NewErr(shared.KindInvalidInput, op, "se requiere una URL base (--http <url>)")
	}
	if u.fetcher == nil || u.parser == nil {
		return domain.DiscoveryResult{}, shared.NewErr(shared.KindInternal, op, "DiscoverHTTPUseCase sin fetcher o parser")
	}

	fetched, tried, err := u.fetcher.Discover(ctx, baseURL, target.Headers)
	if err != nil {
		return domain.DiscoveryResult{}, err
	}

	location := specLocation(fetched, baseURL)
	ir, err := u.parser.Parse(ctx, fetched.Data, location, shared.SourceHTTPOpenAPI, target.BaseURLOverride)
	if err != nil {
		return domain.DiscoveryResult{}, err
	}

	res, err := finalize(ir, domain.DiscoveryResult{
		IR:             ir,
		DiscoveredFrom: location,
		TriedURLs:      tried,
	})
	if err != nil {
		return domain.DiscoveryResult{}, wrapInvalidIR(op, err)
	}
	return res, nil
}

// wrapInvalidIR añade contexto de capa conservando los diagnósticos del IR,
// que son lo que un agente necesita para autocorregirse con --json.
func wrapInvalidIR(op string, err error) *shared.Error {
	wrapped := shared.WrapErr(shared.KindInvalidIR, op, err, "la fuente generó un IR inválido")
	wrapped.Diagnostics = shared.DiagnosticsOf(err)
	return wrapped
}

// specLocation elige la traza más precisa del origen: la URL final (tras redirects)
// permite resolver servers y `$ref` relativos correctamente.
func specLocation(fetched domain.FetchedSpec, fallback string) string {
	switch {
	case strings.TrimSpace(fetched.FinalURL) != "":
		return fetched.FinalURL
	case strings.TrimSpace(fetched.SourceURL) != "":
		return fetched.SourceURL
	default:
		return fallback
	}
}

// finalize valida el IR y devuelve el resultado con los warnings de capa.
func finalize(ir *shared.IR, result domain.DiscoveryResult) (domain.DiscoveryResult, error) {
	if ir == nil {
		return result, fmt.Errorf("el parser devolvió un IR nil sin error")
	}
	diags, err := ir.Validate()
	result.Warnings = append(result.Warnings, diags...)
	if err != nil {
		return result, err
	}
	return result, nil
}
