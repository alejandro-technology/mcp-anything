package http_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	discoveryhttp "github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/http"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

const specJSON = `{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{}}`

const (
	shortDeadline = 50 * time.Millisecond
	clientTimeout = 3 * time.Second
)

func TestHTTPFetcher_Fetch(t *testing.T) {
	t.Parallel()

	t.Run("obtiene cuerpo, contentType y trazas", func(t *testing.T) {
		t.Parallel()
		var gotUA string
		var gotAccept, gotCustom string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotUA, gotAccept, gotCustom = r.Header.Get("User-Agent"), r.Header.Get("Accept"), r.Header.Get("X-Api-Key")
			w.Header().Set("Content-Type", "application/json;charset=utf-8")
			_, _ = w.Write([]byte(specJSON))
		}))
		defer srv.Close()

		f := discoveryhttp.NewHTTPFetcher(nil)
		got, err := f.Fetch(context.Background(), srv.URL+"/openapi.json", map[string]string{
			"X-Api-Key":  "secret",
			"Bad Header": "ignorado",
		})
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		if string(got.Data) != specJSON {
			t.Errorf("Data = %s", got.Data)
		}
		if got.ContentType != "application/json;charset=utf-8" {
			t.Errorf("ContentType = %q", got.ContentType)
		}
		if got.SourceURL != srv.URL+"/openapi.json" || got.FinalURL != srv.URL+"/openapi.json" {
			t.Errorf("SourceURL=%q FinalURL=%q", got.SourceURL, got.FinalURL)
		}
		if gotUA != discoveryhttp.UserAgent {
			t.Errorf("User-Agent = %q, esperado %q", gotUA, discoveryhttp.UserAgent)
		}
		if !strings.Contains(gotAccept, "application/json") {
			t.Errorf("Accept = %q", gotAccept)
		}
		if gotCustom != "secret" {
			t.Errorf("header custom no enviado: %q", gotCustom)
		}
	})

	t.Run("finalURL sigue el redirect", func(t *testing.T) {
		t.Parallel()
		mux := http.NewServeMux()
		mux.HandleFunc("/old", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/new", http.StatusFound)
		})
		mux.HandleFunc("/new", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(specJSON))
		})
		srv := httptest.NewServer(mux)
		defer srv.Close()

		got, err := discoveryhttp.NewHTTPFetcher(nil).Fetch(context.Background(), srv.URL+"/old", nil)
		if err != nil {
			t.Fatalf("Fetch: %v", err)
		}
		if got.FinalURL != srv.URL+"/new" {
			t.Errorf("FinalURL = %q", got.FinalURL)
		}
		if got.SourceURL != srv.URL+"/old" {
			t.Errorf("SourceURL = %q", got.SourceURL)
		}
	})

	t.Run("404 es spec_not_found", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()

		_, err := discoveryhttp.NewHTTPFetcher(nil).Fetch(context.Background(), srv.URL+"/openapi.json", nil)
		if shared.KindOf(err) != shared.KindSpecNotFound {
			t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
		}
		if !errors.Is(err, shared.ErrSpecNotFound) {
			t.Errorf("errors.Is(ErrSpecNotFound) = false")
		}
	})

	t.Run("500 es network", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()

		_, err := discoveryhttp.NewHTTPFetcher(nil).Fetch(context.Background(), srv.URL, nil)
		if shared.KindOf(err) != shared.KindNetwork {
			t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
		}
	})
}

func TestHTTPFetcher_URLValidation(t *testing.T) {
	t.Parallel()
	f := discoveryhttp.NewHTTPFetcher(nil)

	for _, bad := range []string{"", "   ", "petstore.json", "ftp://host/openapi.json", "https://", "://x", "openapi%2.json"} {
		bad := bad
		t.Run("url_"+bad, func(t *testing.T) {
			t.Parallel()
			_, err := f.Fetch(context.Background(), bad, nil)
			if shared.KindOf(err) != shared.KindInvalidInput {
				t.Fatalf("kind = %q para %q (%v)", shared.KindOf(err), bad, err)
			}
			if !errors.Is(err, shared.ErrInvalidInput) {
				t.Errorf("errors.Is(ErrInvalidInput) = false")
			}
		})
	}
}

func TestHTTPFetcher_NetworkAndCancelation(t *testing.T) {
	t.Parallel()

	t.Run("puerto cerrado es network", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.NotFoundHandler())
		url := srv.URL
		srv.Close()

		_, err := discoveryhttp.NewHTTPFetcher(nil).Fetch(context.Background(), url+"/openapi.json", nil)
		if shared.KindOf(err) != shared.KindNetwork {
			t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
		}
		if !errors.Is(err, shared.ErrNetwork) {
			t.Errorf("errors.Is(ErrNetwork) = false")
		}
	})

	t.Run("contexto cancelado es network", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer srv.Close()

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := discoveryhttp.NewHTTPFetcher(nil).Fetch(ctx, srv.URL, nil)
		if shared.KindOf(err) != shared.KindNetwork {
			t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
		}
	})

	t.Run("timeout por defecto acotado", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), shortDeadline)
		defer cancel()
		if _, err := discoveryhttp.NewHTTPFetcher(nil).Fetch(ctx, srv.URL, nil); err == nil {
			t.Fatal("se esperaba error de timeout")
		}
	})
}

func TestHTTPFetcher_BodySizeLimit(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		chunk := strings.Repeat("a", 256<<10)
		for i := 0; i < 100; i++ { // ~25 MiB > 20 MiB
			if _, err := w.Write([]byte(chunk)); err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}))
	defer srv.Close()

	_, err := discoveryhttp.NewHTTPFetcher(nil).Fetch(context.Background(), srv.URL, nil)
	if shared.KindOf(err) != shared.KindSpecInvalid {
		t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
	}
	if !strings.Contains(err.Error(), "MiB") {
		t.Errorf("mensaje sin referencia al límite: %v", err)
	}
}

func TestHTTPFetcher_RespectsClientTimeout(t *testing.T) {
	t.Parallel()
	client := &http.Client{Timeout: clientTimeout}
	f := discoveryhttp.NewHTTPFetcher(client)
	_, err := f.Fetch(context.Background(), "https://127.0.0.1:1/openapi.json", nil)
	if shared.KindOf(err) != shared.KindNetwork {
		t.Fatalf("kind = %q (%v)", shared.KindOf(err), err)
	}
}
