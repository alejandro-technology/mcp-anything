//go:build live

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// TestLive_PublicAPIs valida el Nivel 3 de docs/04-casos-de-prueba.md contra
// APIs públicas reales. Se ejecuta solo explícitamente con `-tags=live`.
func TestLive_PublicAPIs(t *testing.T) {
	app := newDefaultApp()

	t.Run("petstore v3 generate and verify", func(t *testing.T) {
		outDir := filepath.Join(t.TempDir(), "petstore-live-mcp")
		var genOut, genErr bytes.Buffer
		code := run(context.Background(), app, []string{
			"generate",
			"--http", "https://petstore3.swagger.io/api/v3",
			"--out", outDir,
			"--json",
		}, &genOut, &genErr)
		if code != exitOK {
			t.Fatalf("generate petstore failed (code=%d): stdout=%s stderr=%s", code, genOut.String(), genErr.String())
		}

		linkOrInstallNodeModules(t, outDir)

		var verOut, verErr bytes.Buffer
		code = run(context.Background(), app, []string{
			"verify", outDir, "--skip-install", "--json",
		}, &verOut, &verErr)
		if code != exitOK {
			t.Fatalf("verify petstore failed (code=%d): stdout=%s stderr=%s", code, verOut.String(), verErr.String())
		}
	})

	t.Run("fakerestapi discovery and generate", func(t *testing.T) {
		outDir := filepath.Join(t.TempDir(), "fakerest-live-mcp")
		var genOut, genErr bytes.Buffer
		code := run(context.Background(), app, []string{
			"generate", "--http", "https://fakerestapi.azurewebsites.net", "--out", outDir, "--json",
		}, &genOut, &genErr)
		if code != exitOK {
			t.Fatalf("fakerestapi failed (code=%d): stdout=%s stderr=%s", code, genOut.String(), genErr.String())
		}
	})

	t.Run("spaceflight news v4 yaml discovery and generate", func(t *testing.T) {
		outDir := filepath.Join(t.TempDir(), "spaceflight-live-mcp")
		var genOut, genErr bytes.Buffer
		code := run(context.Background(), app, []string{
			"generate", "--http", "https://api.spaceflightnewsapi.net/v4", "--out", outDir, "--json",
		}, &genOut, &genErr)
		if code != exitOK {
			t.Fatalf("spaceflight failed (code=%d): stdout=%s stderr=%s", code, genOut.String(), genErr.String())
		}
	})

	t.Run("negative apis without openapi fail cleanly", func(t *testing.T) {
		for _, target := range []string{
			"https://jsonplaceholder.typicode.com",
			"https://rickandmortyapi.com/api",
		} {
			var out, errBuf bytes.Buffer
			code := run(context.Background(), app, []string{
				"generate", "--http", target, "--out", filepath.Join(t.TempDir(), "never"), "--json",
			}, &out, &errBuf)
			if code != exitDiscovery {
				t.Fatalf("%s: code=%d want=%d stdout=%s", target, code, exitDiscovery, out.String())
			}
			var env errorEnvelopeJSON
			if err := json.Unmarshal(out.Bytes(), &env); err != nil {
				t.Fatalf("%s: invalid json: %v", target, err)
			}
			if env.Error == nil || env.Error.Kind != shared.KindSpecNotFound {
				t.Fatalf("%s: expected spec_not_found, got %+v", target, env)
			}
		}
	})
}
