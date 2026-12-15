// Package http implementa el puerto domain.SpecFetcher sobre net/http: descarga
// de specs remotas y descubrimiento de endpoints OpenAPI/Swagger convencionales.
//
// Sin dependencias de otras capas salvo domain y shared/domain.
package http

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

const (
	// DefaultTimeout acota cualquier lectura de red de discovery.
	DefaultTimeout = 15 * time.Second
	// MaxBodyBytes limita la respuesta leída a 20 MiB (una spec gigante es siempre un error).
	MaxBodyBytes int64 = 20 << 20
	// UserAgent identifica la CLI ante el servidor origen.
	UserAgent = "mcp-anything/1.0"

	opFetch = "discovery.http.fetch"
)

// HTTPFetcher es el adaptador de red del módulo discovery.
type HTTPFetcher struct {
	client   *http.Client
	maxBytes int64
}

// NewHTTPFetcher construye el adaptador. Con client nil (o sin Timeout) se usa
// un cliente propio con DefaultTimeout, de modo que discovery nunca cuelga.
func NewHTTPFetcher(client *http.Client) *HTTPFetcher {
	if client == nil {
		client = &http.Client{Timeout: DefaultTimeout}
	} else if client.Timeout == 0 {
		c := *client
		c.Timeout = DefaultTimeout
		client = &c
	}
	return &HTTPFetcher{client: client, maxBytes: MaxBodyBytes}
}

// get es el punto único de salida a la red: aplica UA, headers y límite de cuerpo.
func (f *HTTPFetcher) get(ctx context.Context, rawURL string, headers map[string]string) (domain.FetchedSpec, error) {
	target, err := absoluteURL(rawURL)
	if err != nil {
		return domain.FetchedSpec{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return domain.FetchedSpec{}, shared.WrapErr(shared.KindInvalidInput, opFetch, err, "URL no procesable %q", rawURL)
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json, application/yaml, application/x-yaml, text/yaml, text/html;q=0.8, */*;q=0.5")
	for k, v := range headers {
		if !shared.HeaderTokenPattern.MatchString(k) {
			continue // un header inválido abortaría la petición completa
		}
		req.Header.Set(k, v)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return domain.FetchedSpec{}, shared.WrapErr(shared.KindNetwork, opFetch, err, "fallo de red obteniendo %s", target)
	}
	defer func() { _, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16)); resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBytes+1))
	if err != nil {
		return domain.FetchedSpec{}, shared.WrapErr(shared.KindNetwork, opFetch, err, "respuesta truncada de %s", target)
	}
	if int64(len(data)) > f.maxBytes {
		return domain.FetchedSpec{}, shared.NewErr(shared.KindSpecInvalid, opFetch,
			"respuesta de %s supera %d MiB", target, f.maxBytes>>20)
	}
	if err := statusError(resp, target); err != nil {
		return domain.FetchedSpec{}, err
	}

	return domain.FetchedSpec{
		Data:        data,
		ContentType: resp.Header.Get("Content-Type"),
		SourceURL:   target,
		FinalURL:    resp.Request.URL.String(),
	}, nil
}

// Fetch obtiene una URL concreta de spec (modo --spec <url>).
func (f *HTTPFetcher) Fetch(ctx context.Context, rawURL string, headers map[string]string) (domain.FetchedSpec, error) {
	return f.get(ctx, rawURL, headers)
}

// absoluteURL valida que la entrada sea una URL absoluta http(s) con host.
func absoluteURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", shared.WrapErr(shared.KindInvalidInput, opFetch, err, "URL inválida %q", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", shared.NewErr(shared.KindInvalidInput, opFetch, "se esperaba una URL http(s), obtenido %q", raw)
	}
	if u.Host == "" {
		return "", shared.NewErr(shared.KindInvalidInput, opFetch, "URL sin host: %q", raw)
	}
	return u.String(), nil
}

// statusError traduce un código HTTP no exitoso a las categorías de shared.Error.
func statusError(resp *http.Response, target string) error {
	if resp.StatusCode < 400 {
		return nil
	}
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusGone:
		return shared.NewErr(shared.KindSpecNotFound, opFetch, "HTTP %d en %s", resp.StatusCode, target)
	default:
		return shared.NewErr(shared.KindNetwork, opFetch, "HTTP %d (%s) en %s", resp.StatusCode, resp.Status, target)
	}
}

var _ domain.SpecFetcher = (*HTTPFetcher)(nil)
