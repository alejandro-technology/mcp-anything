package http

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
	"gopkg.in/yaml.v3"
)

const (
	// probeWorkers acota el paralelismo del sondeo. El orden de prioridad se
	// preserva procesando lotes y eligiendo el primer candidato válido del lote.
	probeWorkers = 4
	// maxProbes acota el esfuerzo total de descubrimiento por baseURL.
	maxProbes = 64
	// maxExtractDepth cuántas cadenas de extracción se siguen
	// (p. ej. /docs -> swagger-initializer.js -> /openapi.json).
	maxExtractDepth = 3
)

// conventionalRoutes son las rutas de spec más habituales, en orden de prioridad.
var conventionalRoutes = []string{
	"/openapi.json",
	"/openapi.yaml",
	"/swagger.json",
	"/swagger.yaml",
	"/v3/api-docs",
	"/v2/api-docs",
	"/swagger/v1/swagger.json",
	"/api-json",
	"/docs-json",
	"/schema/",
	"/api/schema/",
	"/.well-known/openapi.json",
}

// docPages son las páginas HTML de documentación que se inspeccionan en busca de
// referencias a la spec (último recurso, antes de rendirse).
var docPages = []string{
	"/docs",
	"/docs/",
	"/swagger",
	"/swagger/",
	"/swagger/index.html",
	"/api-docs",
	"/index.html",
}

// probeState acumula la trazabilidad determinista de un Discover.
type probeState struct {
	mu        sync.Mutex
	tried     []string
	attempted map[string]bool
	bodies    map[string]domain.FetchedSpec // url -> última respuesta exitosa
	extracted map[string]bool
	lastErr   error
}

func newProbeState() *probeState {
	return &probeState{
		attempted: map[string]bool{},
		bodies:    map[string]domain.FetchedSpec{},
		extracted: map[string]bool{},
	}
}

// claim marca una URL como intentada (respetando el presupuesto) e indica si era
// nueva: evita repetir peticiones y duplicar entradas en tried.
func (s *probeState) claim(rawURL string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attempted[rawURL] || len(s.tried) >= maxProbes {
		return false
	}
	s.attempted[rawURL] = true
	s.tried = append(s.tried, rawURL)
	return true
}

func (s *probeState) recordBody(rawURL string, spec domain.FetchedSpec) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodies[rawURL] = spec
}

func (s *probeState) markExtracted(rawURL string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.extracted[rawURL] {
		return false
	}
	s.extracted[rawURL] = true
	return true
}

func (s *probeState) body(rawURL string) (domain.FetchedSpec, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	spec, ok := s.bodies[rawURL]
	return spec, ok
}

func (s *probeState) recordError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastErr == nil {
		s.lastErr = err
	}
}

func (s *probeState) lastErrSnapshot() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

func (s *probeState) snapshot() ([]string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.tried))
	copy(out, s.tried)
	return out, len(s.tried)
}

// Discover sondea baseURL en busca de una spec OpenAPI/Swagger.
//
// Estrategia determinista, en este orden de prioridad:
//  1. la propia URL objetivo (JSON/YAML con clave raíz openapi|swagger);
//  2. si el objetivo responde HTML, las URLs de spec extraídas de la página
//     (Swagger UI, Redoc, Scalar, swagger-initializer.js);
//  3. rutas de spec convencionales relativas al path del objetivo;
//  4. rutas de spec convencionales en el origen (si el objetivo tiene path no raíz);
//  5. páginas de docs convencionales + extracción de sus URLs de spec.
func (f *HTTPFetcher) Discover(ctx context.Context, baseURL string, headers map[string]string) (domain.FetchedSpec, []string, error) {
	const op = "discovery.http"

	base, err := parseBase(baseURL, op)
	if err != nil {
		return domain.FetchedSpec{}, nil, err
	}
	st := newProbeState()
	p := &prober{fetcher: f, headers: headers, st: st, ctx: ctx, base: base}
	// El objetivo conserva la query original (--http https://h/api-docs?format=openapi);
	// las rutas derivadas se construyen sin ella, sobre el origin/path.
	target := targetURL(base, baseURL)

	// 1) Objetivo directo como spec.
	if got := p.probeSpecs([]string{target}); len(got) > 0 {
		return got[0], p.tried(), nil
	}

	// 2) Objetivo como página de docs.
	if pages := p.probeDocs([]string{target}); len(pages) > 0 {
		if got := p.followLinks(pages, 1); len(got) > 0 {
			return got[0], p.tried(), nil
		}
	}

	// 3) Rutas convencionales relativas al path del objetivo.
	if got := p.probeSpecs(p.routes(base.Path, conventionalRoutes)); len(got) > 0 {
		return got[0], p.tried(), nil
	}

	// 4) Rutas convencionales en el origen, prioridad inferior.
	if cleanSlash(base.Path) != "/" {
		if got := p.probeSpecs(p.routes("", conventionalRoutes)); len(got) > 0 {
			return got[0], p.tried(), nil
		}
	}

	// 5) Páginas de docs convencionales (path del objetivo y origen).
	docURLs := dedupe(append(p.routes(base.Path, docPages), p.routes("", docPages)...))
	if pages := p.probeDocs(docURLs); len(pages) > 0 {
		if got := p.followLinks(pages, 1); len(got) > 0 {
			return got[0], p.tried(), nil
		}
	}

	if err := ctx.Err(); err != nil {
		return domain.FetchedSpec{}, p.tried(), shared.WrapErr(shared.KindNetwork, op, err,
			"descubrimiento de %s cancelado (%d URLs intentadas)", target, len(p.tried()))
	}
	return domain.FetchedSpec{}, p.tried(), p.notDiscovered(op, target)
}

// prober agrupa el estado mutable de un Discover sobre un mismo fetcher.
type prober struct {
	fetcher *HTTPFetcher
	headers map[string]string
	st      *probeState
	ctx     context.Context
	base    *url.URL
}

func (p *prober) tried() []string {
	out, _ := p.st.snapshot()
	return out
}

// probeSpecs devuelve las respuestas que son specs válidas, en orden de prioridad.
func (p *prober) probeSpecs(urls []string) []domain.FetchedSpec {
	return p.probe(urls, acceptSpec)
}

// acceptSpec es el predicado de candidato válido para discovery.
func acceptSpec(spec domain.FetchedSpec) bool { return sniffSpecDocument(spec.Data) }

// probeDocs devuelve las respuestas que son documentos (HTML/JS) de los que se
// puede extraer una referencia a la spec.
func (p *prober) probeDocs(urls []string) []domain.FetchedSpec {
	return p.probe(urls, isDocPage)
}

// probe sondea urls preservando el orden de prioridad y reutilizando cuerpos ya
// descargados (una URL se pide a lo sumo una vez por Discover):
//   - los candidatos ya conocidos se resuelven in situ;
//   - los pendientes se sondean en lotes de probeWorkers, deteniendo el sondeo en
//     el primer lote que produce un candidato aceptado.
func (p *prober) probe(urls []string, accept func(domain.FetchedSpec) bool) []domain.FetchedSpec {
	if len(urls) == 0 {
		return nil
	}
	if err := p.ctx.Err(); err != nil {
		return nil
	}

	type slot struct {
		spec domain.FetchedSpec
		ok   bool
	}
	results := make([]slot, len(urls))
	pending := make([]string, 0, len(urls))
	index := make([]int, 0, len(urls))
	var reused []domain.FetchedSpec

	for i, rawURL := range urls {
		if body, known := p.st.body(rawURL); known {
			if accept(body) {
				reused = append(reused, body)
			}
			continue
		}
		pending = append(pending, rawURL)
		index = append(index, i)
	}
	if len(reused) > 0 {
		return reused
	}

	fresh := make([]string, 0, len(pending))
	freshIndex := make([]int, 0, len(pending))
	for j, rawURL := range pending {
		if p.st.claim(rawURL) {
			fresh = append(fresh, rawURL)
			freshIndex = append(freshIndex, index[j])
		}
	}

	for start := 0; start < len(fresh); start += probeWorkers {
		end := min(start+probeWorkers, len(fresh))
		batch := fresh[start:end]
		batchIndex := freshIndex[start:end]

		var wg sync.WaitGroup
		for k := range batch {
			wg.Add(1)
			go func(k int) {
				defer wg.Done()
				i := batchIndex[k]
				spec, err := p.fetcher.get(p.ctx, urls[i], p.headers)
				if err != nil {
					p.st.recordError(err)
					return
				}
				p.st.recordBody(urls[i], spec)
				if accept(spec) {
					results[i] = slot{spec: spec, ok: true}
				}
			}(k)
		}
		wg.Wait()

		var matched []domain.FetchedSpec
		for _, i := range batchIndex {
			if results[i].ok {
				matched = append(matched, results[i].spec)
			}
		}
		if len(matched) > 0 {
			return matched
		}
	}
	return nil
}

// followLinks extrae las URLs de spec referenciadas por los documentos recibidos
// y las sondea, profundizando como máximo maxExtractDepth niveles
// (p. ej. /docs -> swagger-initializer.js -> /openapi.json).
func (p *prober) followLinks(pages []domain.FetchedSpec, depth int) []domain.FetchedSpec {
	if depth > maxExtractDepth || len(pages) == 0 {
		return nil
	}

	var candidates []string
	seen := map[string]bool{}
	for _, page := range pages {
		loc := page.FinalURL
		if loc == "" {
			loc = page.SourceURL
		}
		if loc == "" || !p.st.markExtracted(loc) {
			continue
		}
		for _, link := range ExtractSpecURLsFromHTML(loc, page.Data) {
			if !seen[link] {
				seen[link] = true
				candidates = append(candidates, link)
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}

	if got := p.probeSpecs(candidates); len(got) > 0 {
		return got
	}

	// Ningún candidato era una spec: los que resultaron ser JS/HTML se re-exploran.
	var nested []domain.FetchedSpec
	for _, rawURL := range candidates {
		if body, ok := p.st.body(rawURL); ok && isDocPage(body) {
			nested = append(nested, body)
		}
	}
	return p.followLinks(nested, depth+1)
}

func (p *prober) routes(prefix string, routes []string) []string {
	_, used := p.st.snapshot()
	out := make([]string, 0, len(routes))
	for _, r := range routes {
		if used+len(out) >= maxProbes {
			break
		}
		out = append(out, joinRoute(p.base, prefix, r))
	}
	return out
}

// notDiscovered construye el error terminal de descubrimiento con trazabilidad.
func (p *prober) notDiscovered(op, target string) *shared.Error {
	tried, _ := p.st.snapshot()
	list := strings.Join(tried, ", ")
	if len(tried) == 0 {
		list = target
	}
	d := shared.Diagnostic{
		Severity: shared.SeverityError,
		Code:     shared.CodeSpecNotDiscovered,
		Path:     "",
		Message:  fmt.Sprintf("no se encontró una spec OpenAPI/Swagger en %s (%d URLs intentadas)", target, len(tried)),
		Hint:     "provide an explicit spec with --spec <file-or-url> or analyze local source code with --local <dir>",
	}
	return &shared.Error{
		Kind: shared.KindSpecNotFound,
		Op:   op,
		Message: fmt.Sprintf("no se descubrió OpenAPI/Swagger en %s; URLs intentadas: %s",
			target, list),
		Diagnostics: shared.Diagnostics{d},
		Err:         p.st.lastErrSnapshot(),
	}
}

// ---------------------------------------------------------------------------
// utilidades
// ---------------------------------------------------------------------------

// targetURL reconstruye la URL objetivo con el query declarado en baseURL.
func targetURL(base *url.URL, raw string) string {
	trimmed := strings.TrimSpace(raw)
	withQuery := *base
	if parsed, err := url.Parse(trimmed); err == nil {
		withQuery.RawQuery = parsed.RawQuery
	}
	return withQuery.String()
}

func parseBase(raw, op string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, shared.WrapErr(shared.KindInvalidInput, op, err, "URL base inválida %q", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, shared.NewErr(shared.KindInvalidInput, op, "la URL base debe ser http(s)://, obtenido %q", raw)
	}
	if u.Host == "" {
		return nil, shared.NewErr(shared.KindInvalidInput, op, "la URL base no tiene host: %q", raw)
	}
	u.Fragment = ""
	u.RawQuery = ""
	return u, nil
}

func joinRoute(base *url.URL, prefix, route string) string {
	p := path.Join(prefix, strings.TrimPrefix(route, "/"))
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	if strings.HasSuffix(route, "/") && !strings.HasSuffix(p, "/") {
		p += "/"
	}
	u := url.URL{Scheme: base.Scheme, Host: base.Host, Path: p}
	return u.String()
}

// cleanSlash normaliza un path de URL; url.URL puede devolver "" o "//".
func cleanSlash(p string) string {
	if strings.TrimSpace(p) == "" {
		return "/"
	}
	return path.Clean(p)
}

func dedupe(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// sniffSpecDocument indica si el cuerpo es un documento JSON o YAML con clave
// raíz openapi o swagger.
func sniffSpecDocument(data []byte) bool {
	if len(strings.TrimSpace(string(data))) == 0 {
		return false
	}
	for _, decode := range []func([]byte, any) error{json.Unmarshal, yaml.Unmarshal} {
		var doc map[string]any
		if err := decode(data, &doc); err != nil || doc == nil {
			continue
		}
		if hasSpecRoot(doc) {
			return true
		}
	}
	return false
}

func hasSpecRoot(doc map[string]any) bool {
	for _, key := range []string{"openapi", "swagger"} {
		v, ok := doc[key]
		if !ok {
			continue
		}
		if s, isStr := v.(string); isStr {
			if strings.TrimSpace(s) != "" {
				return true
			}
			continue
		}
		if v != nil {
			return true
		}
	}
	return false
}

// isDocPage indica si el cuerpo es una página de la que extraer referencias de spec.
func isDocPage(spec domain.FetchedSpec) bool {
	if strings.Contains(strings.ToLower(spec.ContentType), "text/html") {
		return true
	}
	head := strings.ToLower(strings.TrimSpace(headString(spec.Data, 512)))
	if strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html") {
		return true
	}
	// swagger-initializer.js y bundles de Swagger UI son JS con `url:` literales.
	return strings.Contains(head, "swaggeruibundle") || strings.Contains(head, "swagger-initializer") ||
		strings.Contains(head, "url:") || strings.Contains(head, "spec-url")
}

func headString(data []byte, n int) string {
	if len(data) > n {
		return string(data[:n])
	}
	return string(data)
}
