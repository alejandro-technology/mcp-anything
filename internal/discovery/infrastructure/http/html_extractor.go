package http

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

// maxExtracted acota cuántas URLs de spec se siguen desde una única página,
// para que una landing con cientos de enlaces no dispare cientos de peticiones.
const maxExtracted = 12

// extractRule es un patrón de extracción. allowJS autoriza explícitamente
// swagger-initializer.js, que es JS pero contiene la url de la spec.
type extractRule struct {
	re      *regexp.Regexp
	allowJS bool
}

// extractRules cubre los viewers de docs más extendidos: Swagger UI
// (SwaggerUIBundle / swagger-initializer.js), Redoc y Scalar.
// El orden es el de prioridad: es determinista y no depende del mapa de matches.
var extractRules = []extractRule{
	// Redoc: <redoc spec-url="...">
	{re: regexp.MustCompile(`(?i)spec-url\s*=\s*["']([^"'\s]+)["']`)},
	// Scalar: <scalar-api-client data-url="...">
	{re: regexp.MustCompile(`(?i)\bdata-url\s*=\s*["']([^"'\s]+)["']`)},
	// Swagger UI: url: "..." dentro de SwaggerUIBundle({...}) y urls: [{ url: "..." }]
	{re: regexp.MustCompile(`(?i)\burl\s*:\s*["']([^"']+)["']`)},
	// Configuraciones JSON embebidas ("url": "...") tras desescapar entidades HTML,
	// p. ej. data-configuration="{&quot;url&quot;:&quot;/openapi.json&quot;}" de Scalar
	{re: regexp.MustCompile(`(?i)"url"\s*:\s*"([^"]+)"`)},
	// Redoc.init("...")
	{re: regexp.MustCompile(`(?i)\bRedoc\s*\.\s*init\s*\(\s*["']([^"']+)["']`)},
	// swagger-initializer.js enlazado desde el HTML de Swagger UI
	{
		re:      regexp.MustCompile(`(?i)<script[^>]+\bsrc\s*=\s*["']([^"']*swagger-initializer\.js[^"']*)["']`),
		allowJS: true,
	},
}

// assetExts son destinos que nunca contienen una spec útil.
var assetExts = map[string]bool{
	".html": true, ".htm": true, ".js": true, ".mjs": true, ".css": true,
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true,
	".ico": true, ".webp": true, ".woff": true, ".woff2": true, ".ttf": true,
	".eot": true, ".map": true, ".mp4": true, ".webm": true,
}

// ExtractSpecURLsFromHTML devuelve, en orden determinista, las URLs absolutas de
// spec referenciadas por una página de documentación (Swagger UI, Redoc, Scalar).
//
// pageURL es la URL de la página escaneada y sirve para resolver rutas relativas.
// swagger-initializer.js se devuelve como candidato: su contenido (`url: "..."`)
// se extrae con este mismo extractor una vez descargado.
func ExtractSpecURLsFromHTML(pageURL string, body []byte) []string {
	page, err := url.Parse(strings.TrimSpace(pageURL))
	if err != nil || page.Host == "" {
		return nil
	}

	raw := html.UnescapeString(string(body))
	seen := map[string]bool{}
	var out []string

	push := func(candidate string, allowJS bool) {
		abs := resolve(page, candidate, allowJS)
		if abs == "" || seen[abs] {
			return
		}
		seen[abs] = true
		out = append(out, abs)
	}

	for _, rule := range extractRules {
		for _, m := range rule.re.FindAllStringSubmatch(raw, -1) {
			if len(m) < 2 {
				continue
			}
			push(m[1], rule.allowJS)
		}
		if len(out) >= maxExtracted {
			break
		}
	}

	if len(out) > maxExtracted {
		out = out[:maxExtracted]
	}
	return out
}

// resolve normaliza y absolutiza una candidatura, descartando basura.
func resolve(page *url.URL, candidate string, allowJS bool) string {
	c := strings.TrimSpace(candidate)
	c = strings.Trim(c, "'\"\\,;")
	if c == "" || strings.HasPrefix(c, "#") {
		return ""
	}
	lower := strings.ToLower(c)
	for _, bad := range []string{"data:", "mailto:", "javascript:", "about:", "blob:"} {
		if strings.HasPrefix(lower, bad) {
			return ""
		}
	}

	ref, err := url.Parse(c)
	if err != nil {
		return ""
	}
	abs := page.ResolveReference(ref)
	if (abs.Scheme != "http" && abs.Scheme != "https") || abs.Host == "" {
		return ""
	}
	abs.Fragment = ""
	if isAsset(abs.Path) && !allowJS {
		return ""
	}
	return abs.String()
}

func isAsset(path string) bool {
	dot := strings.LastIndex(path, ".")
	if dot < 0 {
		return false
	}
	if slash := strings.LastIndex(path, "/"); dot < slash {
		return false
	}
	return assetExts[strings.ToLower(path[dot:])]
}
