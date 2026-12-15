package nestjs

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func TestDetectProject(t *testing.T) {
	root := t.TempDir()
	if got, err := DetectProject(context.Background(), root); err != nil || got {
		t.Fatalf("missing package: %v, %v", got, err)
	}
	writeFixture(t, root, "package.json", `{"name":"plain","dependencies":{"express":"1"}}`)
	if got, err := DetectProject(context.Background(), root); err != nil || got {
		t.Fatalf("non-Nest project: %v, %v", got, err)
	}
	writeFixture(t, root, "package.json", `{"dependencies":{"@nestjs/common":"^10"}}`)
	if got, err := DetectProject(context.Background(), root); err != nil || !got {
		t.Fatalf("Nest dependency: %v, %v", got, err)
	}
	writeFixture(t, root, "package.json", `{"devDependencies":{"@nestjs/core":"^10"}}`)
	if got, err := DetectProject(context.Background(), root); err != nil || !got {
		t.Fatalf("Nest devDependency: %v, %v", got, err)
	}
	writeFixture(t, root, "package.json", `not json`)
	if got, err := DetectProject(context.Background(), root); err != nil || got {
		t.Fatalf("invalid JSON should be ignored: %v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := DetectProject(ctx, root); err == nil {
		t.Fatal("expected context error")
	}
	file := filepath.Join(root, "file")
	writeFixture(t, root, "file", "x")
	if _, err := DetectProject(context.Background(), file); shared.KindOf(err) != shared.KindInvalidInput {
		t.Fatalf("non-directory error kind = %v (%v)", shared.KindOf(err), err)
	}
	if _, err := DetectProject(context.Background(), filepath.Join(root, "absent")); shared.KindOf(err) != shared.KindIO {
		t.Fatalf("missing root error kind = %v (%v)", shared.KindOf(err), err)
	}
}

func TestInspectProjectAndMainConfig(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "package.json", `{"name":"demo-api","description":"Demo API","version":"2.3.4","homepage":"https://example.test","dependencies":{"@nestjs/swagger":"^7"}}`)
	writeFixture(t, root, "src/main.ts", `// app.setGlobalPrefix('fake')
import { NestFactory } from '@nestjs/core';
async function bootstrap() {
  const app = await NestFactory.create(AppModule);
  app.setGlobalPrefix('/api/v1/');
  app.enableVersioning({ type: VersioningType.HEADER, prefix: false, defaultVersion: ['1', '2'] });
  const port = 4100;
  await app.listen(Number(process.env.PORT) || port);
}
`)
	info, err := InspectProject(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if info.RootDir != root || info.PackageName != "demo-api" || info.Version != "2.3.4" || info.Description != "Demo API" || info.Homepage != "https://example.test" || !info.HasSwagger {
		t.Fatalf("metadata: %#v", info)
	}
	if info.GlobalPrefix != "api/v1" || info.Port != 4100 {
		t.Fatalf("main config: %#v", info)
	}
	if !info.Versioning.Enabled || info.Versioning.Type != "HEADER" || info.Versioning.Prefix != "" || info.Versioning.DefaultVersion != "1" {
		t.Fatalf("versioning: %#v", info.Versioning)
	}
}

func TestInspectProjectPortPatternsAndDefaults(t *testing.T) {
	cases := []struct {
		name, expr string
		want       int
	}{
		{"number", "3001", 3001},
		{"nullish", "process.env.PORT ?? 3002", 3002},
		{"or", "process.env.PORT || 4000", 4000},
		{"number-or", "Number(process.env.PORT) || 4500", 4500},
		{"identifier", "port", 4700},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFixture(t, root, "package.json", `{"peerDependencies":{"@nestjs/core":"*"}}`)
			body := ""
			if tc.name == "identifier" {
				body = "const port = 4700;\n"
			}
			writeFixture(t, root, "main.ts", body+"const app = {}; app.listen("+tc.expr+");")
			info, err := InspectProject(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			if info.Port != tc.want {
				t.Fatalf("port=%d, want %d", info.Port, tc.want)
			}
		})
	}
	root := t.TempDir()
	writeFixture(t, root, "package.json", `{}`)
	info, err := InspectProject(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if info.Port != 3000 || info.Version != shared.DefaultAPIVersion {
		t.Fatalf("defaults: %#v", info)
	}
}

func TestInspectProjectVersioningDefaultsAndFallbackMain(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "package.json", `{"dependencies":{"@nestjs/common":"*"}}`)
	writeFixture(t, root, "main.ts", `const app = {}; app.enableVersioning(); app.setGlobalPrefix('///api///'); app.listen(3000);`)
	info, err := InspectProject(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if info.Versioning.Type != "URI" || info.Versioning.Prefix != "v" || info.GlobalPrefix != "api" || info.Port != 3000 {
		t.Fatalf("defaults: %#v", info)
	}
	root2 := t.TempDir()
	writeFixture(t, root2, "package.json", `{}`)
	writeFixture(t, root2, "main.ts", `const app = {}; app.enableVersioning({prefix: 'version', defaultVersion: 'v2'});`)
	info, err = InspectProject(context.Background(), root2)
	if err != nil {
		t.Fatal(err)
	}
	if info.Versioning.Prefix != "version" || info.Versioning.DefaultVersion != "v2" {
		t.Fatalf("fallback main: %#v", info.Versioning)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = InspectProject(ctx, root2); err == nil {
		t.Fatal("expected context error")
	}
}

func writeFixture(t *testing.T, root, name, contents string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}
