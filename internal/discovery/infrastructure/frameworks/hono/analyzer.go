package hono

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/jscommon"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var _ domain.FrameworkAnalyzer = (*Analyzer)(nil)

// Analyzer implements discovery/domain.FrameworkAnalyzer for local Hono
// projects using pure-Go static analysis.
type Analyzer struct {
	now func() time.Time
}

// Option configures a Hono Analyzer.
type Option func(*Analyzer)

// WithClock overrides the clock used for IR.GeneratedAt (useful in tests).
func WithClock(now func() time.Time) Option {
	return func(a *Analyzer) {
		if now != nil {
			a.now = now
		}
	}
}

// NewAnalyzer constructs the Hono FrameworkAnalyzer adapter.
func NewAnalyzer(opts ...Option) *Analyzer {
	a := &Analyzer{
		now: func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Name returns the canonical framework slug ("hono").
func (a *Analyzer) Name() string { return "hono" }

// Detect reports whether rootDir contains a Hono project.
func (a *Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	const op = "hono.detect"
	if ctx == nil {
		ctx = context.Background()
	}
	ok, err := jscommon.DetectDependency(ctx, rootDir, op, "hono")
	if err != nil || !ok {
		return ok, err
	}
	cleanRoot := filepath.Clean(strings.TrimSpace(rootDir))
	pkg, err := jscommon.ReadPackageJSON(cleanRoot)
	if err != nil {
		return false, nil
	}
	if pkg.HasAnyDep("@nestjs/core", "@nestjs/common") {
		return false, nil
	}
	files, err := jscommon.WalkSourceFiles(ctx, cleanRoot)
	if err != nil {
		return false, shared.WrapErr(shared.KindIO, op, err, "walk source files")
	}
	return len(files) > 0, nil
}

// Analyze inspects a Hono project at rootDir and emits a validated IR v1.0.
func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	const op = "hono.analyze"
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, op, err, "analysis canceled")
	}

	cleanRoot := filepath.Clean(strings.TrimSpace(rootDir))
	if abs, err := filepath.Abs(cleanRoot); err == nil {
		cleanRoot = abs
	}

	var pkg *jscommon.PackageJSON
	if p, err := jscommon.ReadPackageJSON(cleanRoot); err == nil {
		pkg = p
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, shared.WrapErr(shared.KindIO, op, err, "read package.json")
	}

	files, err := jscommon.WalkSourceFiles(ctx, cleanRoot)
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, op, err, "walk source files")
	}

	resolver := jscommon.NewSchemaResolver(cleanRoot)
	endpoints, warnings, err := extractEndpoints(ctx, cleanRoot, files, resolver)
	if err != nil {
		return nil, err
	}
	jscommon.SortEndpoints(endpoints)

	port := detectHonoPort(cleanRoot, files)

	ir, err := jscommon.BuildIR(jscommon.BuildOptions{
		Framework:   a.Name(),
		RootDir:     cleanRoot,
		Package:     pkg,
		Port:        port,
		Endpoints:   endpoints,
		Warnings:    warnings,
		GeneratedAt: a.now(),
	})
	if err != nil {
		return nil, err
	}
	return ir, nil
}

func detectHonoPort(rootDir string, files []string) int {
	const defaultPort = 3000
	if port := jscommon.DetectPort(rootDir, files, defaultPort); port != defaultPort {
		return port
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if port, ok := detectDefaultExportPort(f, src); ok {
			return port
		}
	}
	return defaultPort
}

func detectDefaultExportPort(file string, src []byte) (int, bool) {
	tokens := jscommon.Lex(file, src)
	for i := 0; i+3 < len(tokens); i++ {
		if tokens[i].Kind != jscommon.TokIdent || tokens[i].Text != "export" {
			continue
		}
		if tokens[i+1].Kind != jscommon.TokIdent || tokens[i+1].Text != "default" {
			continue
		}
		if tokens[i+2].Kind != jscommon.TokLBrace {
			continue
		}
		closeIdx := jscommon.MatchClose(tokens, i+2, jscommon.TokLBrace, jscommon.TokRBrace)
		if closeIdx <= i+2 {
			continue
		}
		obj := jscommon.ParseObjectLiteral(string(src[tokens[i+2].Start:tokens[closeIdx].End]))
		raw, ok := obj["port"]
		if !ok {
			continue
		}
		if n, ok := jscommon.ParseNumberLiteral(raw); ok && n > 0 && n <= 65535 {
			return int(n), true
		}
	}
	return 0, false
}
