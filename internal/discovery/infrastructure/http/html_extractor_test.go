package http_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	discoveryhttp "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/http"
)

func TestExtractSpecURLsFromHTML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		page string
		html string
		want []string
	}{
		{
			name: "swagger ui inline",
			page: "https://svc.example.com/docs/",
			html: `<html><body><div id="swagger-ui"></div><script>
Window.ui = SwaggerUIBundle({ url: "/api/v3/openapi.json", dom_id: '#swagger-ui' })</script></body></html>`,
			want: []string{"https://svc.example.com/api/v3/openapi.json"},
		},
		{
			name: "swagger ui urls array",
			page: "https://svc.example.com/docs/index.html",
			html: `<script>SwaggerUIBundle({urls: [{url: "pets.json", name: "Pets"},{url: 'store.yaml', name: "Store"}], "dom_id": "#swagger-ui"})</script>`,
			want: []string{
				"https://svc.example.com/docs/pets.json",
				"https://svc.example.com/docs/store.yaml",
			},
		},
		{
			name: "swagger initializer script",
			page: "https://svc.example.com/swagger-ui/index.html",
			html: `<html><head><script src="./swagger-initializer.js" charset="UTF-8"></script></head></html>`,
			want: []string{"https://svc.example.com/swagger-ui/swagger-initializer.js"},
		},
		{
			name: "redoc spec-url y Redoc.init",
			page: "https://svc.example.com/redoc",
			html: `<redoc spec-url='/openapi.yaml'></redoc><script>Redoc.init("https://cdn.example.com/spec.json", {})</script>`,
			want: []string{
				"https://svc.example.com/openapi.yaml",
				"https://cdn.example.com/spec.json",
			},
		},
		{
			name: "scalar data-url",
			page: "https://svc.example.com/api/docs",
			html: `<script src="https://cdn.scalar.com/dist/browser.js"></script>
<scalar-api-client data-url="../schema/json"></scalar-api-client>`,
			want: []string{"https://svc.example.com/schema/json"},
		},
		{
			name: "scalar data-configuration json",
			page: "https://svc.example.com/docs",
			html: `<scalar-api-reference data-configuration="{&quot;url&quot;:&quot;/openapi.json&quot;,&quot;theme&quot;:&quot;purple&quot;}"></scalar-api-reference>`,
			want: []string{"https://svc.example.com/openapi.json"},
		},
		{
			name: "descarta assets y fragmentos",
			page: "https://svc.example.com/docs",
			html: `<a href="logo.png">x</a><script src="/app.js"></script>
			<a href="#section">y</a><a href="mailto:a@b.c">z</a>
			<redoc spec-url="/openapi.json"></redoc>`,
			want: []string{"https://svc.example.com/openapi.json"},
		},
		{
			name: "dedupe mantiene primer orden",
			page: "https://svc.example.com/docs",
			html: `<redoc spec-url="./spec.json"></redoc><script>SwaggerUIBundle({url: "spec.json"})</script>`,
			want: []string{"https://svc.example.com/spec.json"},
		},
		{
			name: "sin pageURL válida",
			page: "/docs",
			html: `<redoc spec-url="/openapi.json"></redoc>`,
			want: nil,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := discoveryhttp.ExtractSpecURLsFromHTML(tc.page, []byte(tc.html))
			if len(got) != len(tc.want) {
				t.Fatalf("extraídas %d URLs %v, esperadas %d %v", len(got), got, len(tc.want), tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("URL[%d] = %q, esperada %q", i, got[i], tc.want)
				}
			}
		})
	}
}

func TestExtractSpecURLsFromHTML_Cap(t *testing.T) {
	t.Parallel()

	var b strings.Builder
	b.WriteString(`<html><body>`)
	for i := 0; i < 40; i++ {
		b.WriteString(`<script>SwaggerUIBundle({url: "spec` + strconv.Itoa(i) + `.json"})</script>`)
	}
	b.WriteString(`</body></html>`)

	got := discoveryhttp.ExtractSpecURLsFromHTML("https://svc.example.com/docs/", []byte(b.String()))
	if len(got) != 12 {
		t.Fatalf("se esperaba el tope de 12 URLs, obtenido %d", len(got))
	}
	if got[0] != "https://svc.example.com/docs/spec0.json" {
		t.Errorf("orden no determinista: %q", got[0])
	}
}

func TestExtractSpecURLsFromHTML_ResuelveContraLaURLReal(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<redoc spec-url="api/openapi.json"></redoc>`))
	}))
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/docs/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	got := discoveryhttp.ExtractSpecURLsFromHTML(resp.Request.URL.String(), body)
	if len(got) != 1 || got[0] != srv.URL+"/docs/api/openapi.json" {
		t.Fatalf("got = %v", got)
	}
}
