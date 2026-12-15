package application

import (
	"context"
	"os"
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// ParseSpecUseCase implementa `mcp-anything --spec <file|url>`: lee un contrato
// OpenAPI/Swagger desde disco o desde una URL remota y lo traduce al IR.
type ParseSpecUseCase struct {
	fetcher domain.SpecFetcher
	parser  domain.SpecParser
}

// NewParseSpecUseCase inyecta los adaptadores del caso de uso.
func NewParseSpecUseCase(fetcher domain.SpecFetcher, parser domain.SpecParser) *ParseSpecUseCase {
	return &ParseSpecUseCase{fetcher: fetcher, parser: parser}
}

// Execute resuelve la ruta de spec (URL remota o archivo local) y la parsea.
func (u *ParseSpecUseCase) Execute(ctx context.Context, target domain.SourceTarget) (domain.DiscoveryResult, error) {
	const op = "discovery.usecase.spec"

	location := specPath(target)
	if location == "" {
		return domain.DiscoveryResult{}, shared.NewErr(shared.KindInvalidInput, op, "se requiere una ruta o URL de spec (--spec <file-or-url>)")
	}
	if u.parser == nil {
		return domain.DiscoveryResult{}, shared.NewErr(shared.KindInternal, op, "ParseSpecUseCase sin parser")
	}

	var (
		data   []byte
		source shared.SourceType
		from   = location
		tried  []string
	)

	if isHTTPURL(location) {
		if u.fetcher == nil {
			return domain.DiscoveryResult{}, shared.NewErr(shared.KindInternal, op, "ParseSpecUseCase sin fetcher para una spec remota")
		}
		fetched, err := u.fetcher.Fetch(ctx, location, target.Headers)
		if err != nil {
			return domain.DiscoveryResult{}, err
		}
		data, source, tried = fetched.Data, shared.SourceHTTPOpenAPI, []string{from}
		if loc := specLocation(fetched, location); loc != "" {
			from = loc
		}
	} else {
		raw, err := os.ReadFile(location)
		if err != nil {
			return domain.DiscoveryResult{}, shared.WrapErr(shared.KindIO, op, err, "no se pudo leer la spec %q", location)
		}
		data, source = raw, shared.SourceFileOpenAPI
	}

	ir, err := u.parser.Parse(ctx, data, from, source, target.BaseURLOverride)
	if err != nil {
		return domain.DiscoveryResult{}, err
	}
	res, err := finalize(ir, domain.DiscoveryResult{
		IR:             ir,
		DiscoveredFrom: from,
		TriedURLs:      tried,
	})
	if err != nil {
		return domain.DiscoveryResult{}, wrapInvalidIR(op, err)
	}
	return res, nil
}

// specPath normaliza la entrada de --spec: FilePath es el campo canónico y URL
// se acepta como alias para no acoplar al llamante al layout interno del target.
func specPath(target domain.SourceTarget) string {
	if s := strings.TrimSpace(target.FilePath); s != "" {
		return s
	}
	return strings.TrimSpace(target.URL)
}

func isHTTPURL(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}
