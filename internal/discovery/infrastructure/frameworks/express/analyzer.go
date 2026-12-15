package express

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

// Analyzer statically extracts Express routes from JavaScript and TypeScript projects.
type Analyzer struct{ now func() time.Time }

// Option configures an Analyzer.
type Option func(*Analyzer)

// WithClock supplies the timestamp source used for GeneratedAt.
func WithClock(now func() time.Time) Option {
	return func(a *Analyzer) {
		if now != nil {
			a.now = now
		}
	}
}

// NewAnalyzer creates an Express analyzer.
func NewAnalyzer(opts ...Option) *Analyzer {
	a := &Analyzer{now: func() time.Time { return time.Now().UTC() }}
	for _, opt := range opts {
		if opt != nil {
			opt(a)
		}
	}
	return a
}

func (a *Analyzer) Name() string { return "express" }

// Detect requires Express, excludes NestJS projects, and requires JS/TS source.
func (a *Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	pkg, err := jscommon.ReadPackageJSON(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		var syntaxErr *os.PathError
		if errors.As(err, &syntaxErr) {
			return false, shared.WrapErr(shared.KindIO, "express.detect", err, "read package.json")
		}
		// Invalid package.json is not a recognizable project.
		return false, nil
	}
	if !pkg.HasDep("express") || pkg.HasAnyDep("@nestjs/core", "@nestjs/common") {
		return false, nil
	}
	files, err := jscommon.WalkSourceFiles(ctx, rootDir)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, shared.WrapErr(shared.KindIO, "express.detect", err, "walk source files")
	}
	return len(files) > 0, nil
}

// Analyze builds a validated canonical IR from the Express project.
func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	const op = "express.analyze"
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, op, err, "analysis canceled")
	}
	root, err := filepath.Abs(filepath.Clean(strings.TrimSpace(rootDir)))
	if err != nil {
		return nil, shared.WrapErr(shared.KindInvalidInput, op, err, "resolve project root")
	}
	pkg, err := jscommon.ReadPackageJSON(root)
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, op, err, "read package.json")
	}
	files, err := jscommon.WalkSourceFiles(ctx, root)
	if err != nil {
		return nil, shared.WrapErr(shared.KindIO, op, err, "walk source files")
	}
	endpoints, err := scanEndpoints(ctx, root, files)
	if err != nil {
		return nil, err
	}
	port := jscommon.DetectPort(root, files, 3000)
	ir, err := jscommon.BuildIR(jscommon.BuildOptions{
		Framework: "express", RootDir: root, Package: pkg, Port: port,
		Endpoints: endpoints, GeneratedAt: a.now(),
	})
	if err != nil {
		return nil, err
	}
	return ir, nil
}
