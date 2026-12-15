package http_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	discoveryhttp "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/http"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

const (
	yamlSpec = "openapi: 3.0.0\ninfo:\n  title: t\n  version: \"1\"\npaths: {}\n"
	jsInit   = "window.onload = function() { Window.ui = SwaggerUIBundle({ url: '/api/openapi.json', dom_id: '#swagger-ui' }) }"
)

// stubAPI es un servidor offline con rutas fijas y registro determinista de hits.
type stubAPI struct {
	mu      sync.Mutex
	hits    []string
	headers map[string]string
	routes  map[string]string // path -> body
	unknown func(w http.ResponseWriter)
}

func newStubAPI(routes map[string]string) *stubAPI {
	return &stubAPI{routes: routes, headers: map[string]string{}}
}

func (s *stubAPI) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		s.mu.Lock()
		s.hits = append(s.hits, path)
		for k, v := range r.Header {
			if len(v) > 0 {
				s.headers[k+": "+v[0]] = v[0]
			}
		}
		body, key, ok := s.lookup(path)
		s.mu.Unlock()

		if !ok {
			if s.unknown != nil {
				s.unknown(w)
				return
			}
			http.NotFound(w, r)
			return
		}
		switch {
		case strings.HasSuffix(key, ".json"):
			w.Header().Set("Content-Type", "application/json")
		case strings.HasSuffix(key, ".yaml"), strings.HasSuffix(key, ".yml"):
			w.Header().Set("Content-Type", "text/yaml")
		case strings.HasSuffix(key, ".js"):
			w.Header().Set("Content-Type", "text/javascript")
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		_, _ = w.Write([]byte(body))
	}
}

// lookup tolera la barra final: /schema/ responde también en /schema.
func (s *stubAPI) lookup(path string) (body, key string, ok bool) {
	for _, cand := range []string{path, strings.TrimSuffix(path, "/"), path + "/"} {
		if b, found := s.routes[cand]; found {
			return b, cand, true
		}
	}
	return "", "", false
}

func (s *stubAPI) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(s.handler())
	t.Cleanup(srv.Close)
	return srv
}

func (s *stubAPI) hitPaths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.hits))
	copy(out, s.hits)
	return out
}

func (s *stubAPI) hitSuffix(suffix string) int {
	n := 0
	for _, h := range s.hitPaths() {
		if strings.HasSuffix(h, suffix) {
			n++
		}
	}
	return n
}

func TestDiscover_DirectSpec(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		path string
		want string
	}{
		{"json directo", "/openapi.json", specJSON},
		{"yaml directo", "/openapi.yaml", yamlSpec},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stub := newStubAPI(map[string]string{tc.path: tc.want})
			srv := stub.serve(t)

			// --http apunta directamente al documento: se usa tal cual, sin sondear más.
			spec, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL+tc.path, nil)
			if err != nil {
				t.Fatalf("Discover: %v", err)
			}
			if strings.TrimSpace(string(spec.Data)) != strings.TrimSpace(tc.want) {
				t.Errorf("Data = %q", spec.Data)
			}
			if spec.ContentType == "" {
				t.Errorf("ContentType vacío")
			}
			if len(tried) != 1 || tried[0] != srv.URL+tc.path {
				t.Errorf("tried = %v", tried)
			}
			if got := stub.hitPaths(); len(got) != 1 {
				t.Errorf("se esperaba 1 petición, obtenido %v", got)
			}
		})
	}
}

func TestDiscover_ConventionalRoutes(t *testing.T) {
	t.Parallel()

	for _, route := range []string{
		"/openapi.json", "/openapi.yaml", "/swagger.json", "/swagger.yaml",
		"/v3/api-docs", "/v2/api-docs", "/swagger/v1/swagger.json",
		"/api-json", "/docs-json", "/schema/", "/api/schema/", "/.well-known/openapi.json",
	} {
		route := route
		t.Run("bajo path "+route, func(t *testing.T) {
			t.Parallel()
			body := specJSON
			if strings.HasSuffix(route, ".yaml") {
				body = yamlSpec
			}
			// Solo la ruta convencional responde; el objetivo directo da 404.
			stub := newStubAPI(map[string]string{route: body})
			srv := stub.serve(t)

			spec, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL, nil)
			if err != nil {
				t.Fatalf("Discover(%s): %v\ntried=%v", route, err, tried)
			}
			if len(spec.Data) == 0 {
				t.Errorf("spec vacía para %s", route)
			}
			if !containsStr(tried, srv.URL+route) {
				t.Errorf("tried no incluye %s: %v", route, tried)
			}
		})
	}
}

func TestDiscover_PriorityOrderAndEarlyStop(t *testing.T) {
	t.Parallel()
	stub := newStubAPI(map[string]string{
		"/openapi.json": specJSON,
		"/v3/api-docs":  specJSON,
	})
	srv := stub.serve(t)

	spec, _, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(spec.FinalURL, "/openapi.json") {
		t.Errorf("ganadora = %q, se esperaba /openapi.json por prioridad", spec.FinalURL)
	}
	if n := stub.hitSuffix("/v3/api-docs"); n != 0 {
		t.Errorf("se sondeó /v3/api-docs pese a tener ganador anterior: %d hits", n)
	}
}

func TestDiscover_TargetWithNonRootPathTriesOrigin(t *testing.T) {
	t.Parallel()
	stub := newStubAPI(map[string]string{"/openapi.json": specJSON})
	srv := stub.serve(t)

	_, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL+"/api/v3", nil)
	if err != nil {
		t.Fatalf("Discover: %v\ntried=%v", err, tried)
	}
	rel := indexOf(tried, srv.URL+"/api/v3/openapi.json")
	origin := indexOf(tried, srv.URL+"/openapi.json")
	if rel < 0 || origin < 0 {
		t.Fatalf("tried = %v", tried)
	}
	if rel > origin {
		t.Errorf("la ruta relativa al objetivo debía intentarse antes que el origen: %v", tried)
	}
}

func TestDiscover_SwaggerUIWithInitializer(t *testing.T) {
	t.Parallel()
	stub := newStubAPI(map[string]string{
		"/":                       `<html><head><script src="./swagger-initializer.js" charset="UTF-8"></script></head><body><div id="swagger-ui"></div></body></html>`,
		"/swagger-initializer.js": jsInit,
		"/api/openapi.json":       specJSON,
	})
	srv := stub.serve(t)

	spec, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL+"/", nil)
	if err != nil {
		t.Fatalf("Discover: %v\ntried=%v", err, tried)
	}
	if !strings.Contains(spec.FinalURL, "/api/openapi.json") {
		t.Errorf("descubierta %q", spec.FinalURL)
	}
	if stub.hitSuffix("/swagger-initializer.js") != 1 {
		t.Errorf("initializer no obtenido exactamente una vez: %v", stub.hitPaths())
	}
}

func TestDiscover_SwaggerUIInlineURL(t *testing.T) {
	t.Parallel()
	stub := newStubAPI(map[string]string{
		"/docs":           `<html><body><div id="swagger-ui"></div><script>SwaggerUIBundle({ urls: [{url: "pets.json", name:"Pets"}], dom_id: "#swagger-ui" })</script></body></html>`,
		"/docs/pets.json": specJSON,
	})
	srv := stub.serve(t)

	spec, _, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL+"/docs/", nil)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if !strings.HasSuffix(spec.FinalURL, "/docs/pets.json") {
		t.Errorf("descubierta %q", spec.FinalURL)
	}
}

func TestDiscover_RedocAndScalar(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		pages map[string]string
		spec  string
	}{
		{
			name:  "redoc",
			pages: map[string]string{"/docs": `<redoc spec-url='v3/openapi.yaml'></redoc>`},
			spec:  "/docs/v3/openapi.yaml",
		},
		{
			name:  "scalar data-url",
			pages: map[string]string{"/docs": `<scalar-api-client data-url="../schema/json"></scalar-api-client>`},
			spec:  "/schema/json",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := map[string]string{tc.spec: specJSON}
			for k, v := range tc.pages {
				routes[k] = v
			}
			stub := newStubAPI(routes)
			srv := stub.serve(t)

			// El objetivo (/) no es docs: se descubre por las páginas convencionales.
			spec, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL, nil)
			if err != nil {
				t.Fatalf("Discover: %v\ntried=%v", err, tried)
			}
			if !strings.HasSuffix(spec.FinalURL, tc.spec) {
				t.Errorf("descubierta %q, esperada sufijo %q", spec.FinalURL, tc.spec)
			}
		})
	}
}

func TestDiscover_TargetKeepsQueryString(t *testing.T) {
	t.Parallel()
	stub := newStubAPI(map[string]string{"/api-docs": specJSON})
	srv := stub.serve(t)

	spec, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL+"/api-docs?format=openapi", nil)
	if err != nil {
		t.Fatalf("Discover: %v\ntried=%v", err, tried)
	}
	if len(tried) != 1 || tried[0] != srv.URL+"/api-docs?format=openapi" {
		t.Errorf("tried = %v", tried)
	}
	if !strings.Contains(spec.FinalURL, "format=openapi") {
		t.Errorf("FinalURL perdió la query: %q", spec.FinalURL)
	}
}

func TestDiscover_ForwardsCustomHeaders(t *testing.T) {
	t.Parallel()
	stub := newStubAPI(map[string]string{"/v3/api-docs": specJSON})
	srv := stub.serve(t)

	_, _, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL, map[string]string{
		"Authorization": "Bearer token-xyz",
	})
	if err != nil {
		t.Fatal(err)
	}
	stub.mu.Lock()
	defer stub.mu.Unlock()
	if stub.headers["Authorization: Bearer token-xyz"] != "Bearer token-xyz" {
		t.Errorf("headers recibidas: %v", stub.headers)
	}
}

func TestDiscover_NotFound(t *testing.T) {
	t.Parallel()
	stub := newStubAPI(nil)
	srv := stub.serve(t)

	spec, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL, nil)
	if spec.Data != nil {
		t.Errorf("spec no vacía: %s", spec.Data)
	}
	if shared.KindOf(err) != shared.KindSpecNotFound {
		t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
	}
	if !errors.Is(err, shared.ErrSpecNotFound) {
		t.Errorf("errors.Is(ErrSpecNotFound) = false")
	}

	var se *shared.Error
	if !errors.As(err, &se) {
		t.Fatalf("err no es *shared.Error: %T", err)
	}
	if se.Op != "discovery.http" {
		t.Errorf("Op = %q", se.Op)
	}
	if len(se.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %v", se.Diagnostics)
	}
	d := se.Diagnostics[0]
	if d.Code != shared.CodeSpecNotDiscovered || d.Severity != shared.SeverityError {
		t.Errorf("diagnostic = %+v", d)
	}
	const hint = "provide an explicit spec with --spec <file-or-url> or analyze local source code with --local <dir>"
	if d.Hint != hint {
		t.Errorf("Hint = %q", d.Hint)
	}
	if !strings.Contains(se.Message, strings.Join(tried, ", ")) || !strings.Contains(se.Message, srv.URL) {
		t.Errorf("message sin URLs intentadas: %q", se.Message)
	}
	if len(tried) < 13 {
		t.Errorf("se esperaban al menos las 12 rutas convencionales + objetivo, obtenido %d", len(tried))
	}
	for _, want := range []string{"/openapi.json", "/v3/api-docs", "/.well-known/openapi.json", "/docs"} {
		if !containsStr(tried, srv.URL+want) && !containsStr(tried, srv.URL+want+"/") {
			t.Errorf("tried sin %s: %v", want, tried)
		}
	}
}

func TestDiscover_DeterministicTriedOrder(t *testing.T) {
	t.Parallel()

	// Dos servidores equivalentes en puertos distintos: el orden de tried debe ser
	// idéntico salvo el origin, pese a la concurrencia de los lotes de 4.
	srvA := newStubAPI(nil).serve(t)
	srvB := newStubAPI(nil).serve(t)
	a, b := pathsOf(t, srvA.URL+"/api"), pathsOf(t, srvB.URL+"/api")

	if len(a) != len(b) || len(a) == 0 {
		t.Fatalf("longitudes distintas: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("tried[%d] = %q vs %q", i, a[i], b[i])
		}
	}
	firstDoc, lastRoute := indexOf(a, "/docs"), indexOf(a, "/.well-known/openapi.json")
	if firstDoc < 0 || lastRoute < 0 || firstDoc < lastRoute {
		t.Errorf("las rutas de spec deben agotarse antes que las páginas de docs: %v", a)
	}
}

func TestDiscover_ContextCancelation(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(ctx, srv.URL, nil)
	if shared.KindOf(err) != shared.KindNetwork {
		t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("se esperaba conservar context.Canceled: %v", err)
	}
	if len(tried) != 0 {
		t.Errorf("con el contexto cancelado no deben lanzarse sondeos: %v", tried)
	}
}

func TestDiscover_InvalidBaseURL(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "ftp://x/y", "not a url", "https://"} {
		bad := bad
		t.Run("bad_"+bad, func(t *testing.T) {
			t.Parallel()
			_, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), bad, nil)
			if shared.KindOf(err) != shared.KindInvalidInput {
				t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
			}
			if tried != nil {
				t.Errorf("tried = %v, esperaba nil", tried)
			}
		})
	}
}

func TestDiscover_HTMLOutputThatIsNotDocs(t *testing.T) {
	t.Parallel()
	stub := newStubAPI(map[string]string{
		"/":           `<html><body><p>landing sin referencias de spec</p></body></html>`,
		"/docs":       `<html><body>blog</body></html>`,
		"/index.html": `<html><body>home</body></html>`,
	})
	srv := stub.serve(t)

	_, tried, err := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL, nil)
	if shared.KindOf(err) != shared.KindSpecNotFound {
		t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
	}
	for _, u := range tried {
		if u != srv.URL && !strings.HasPrefix(u, srv.URL+"/") {
			t.Errorf("URL fuera del objetivo: %q", u)
		}
	}
	if !containsStr(tried, srv.URL+"/docs") {
		t.Errorf("no se inspeccionaron las páginas de docs: %v", tried)
	}
}

func TestDiscover_NoDoubleSlashes(t *testing.T) {
	t.Parallel()
	stub := newStubAPI(nil)
	srv := stub.serve(t)

	_, tried, _ := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), srv.URL+"/api/v3/", nil)
	for _, u := range tried {
		if strings.Contains(u, srv.URL+"/api/v3//") {
			t.Errorf("doble barra en %q (tried=%v)", u, tried)
		}
	}
}

// pathsOf devuelve las rutas intentadas por Discover, sin origin, para comparar
// órdenes entre servidores distintos.
func pathsOf(t *testing.T, baseURL string) []string {
	t.Helper()
	origin, rest := splitOrigin(t, baseURL)
	_, tried, _ := discoveryhttp.NewHTTPFetcher(nil).Discover(context.Background(), baseURL, nil)
	out := make([]string, 0, len(tried))
	for _, u := range tried {
		if !strings.HasPrefix(u, origin) {
			t.Fatalf("tried fuera del origin: %q", u)
		}
		p := strings.TrimPrefix(u, origin)
		if p == "" {
			p = rest
		}
		out = append(out, p)
	}
	return out
}

func splitOrigin(t *testing.T, raw string) (origin, path string) {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Scheme + "://" + u.Host, u.Path
}

func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func indexOf(list []string, v string) int {
	for i, s := range list {
		if s == v {
			return i
		}
	}
	return -1
}
