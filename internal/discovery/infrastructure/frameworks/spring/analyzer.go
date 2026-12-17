package spring

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/domain"
	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/irbuilder"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

var _ domain.FrameworkAnalyzer = (*Analyzer)(nil)

// Analyzer implements discovery/domain.FrameworkAnalyzer for local Java / Spring Boot projects.
type Analyzer struct {
	now func() time.Time
}

// Option configures a Spring Boot Analyzer.
type Option func(*Analyzer)

// WithClock overrides the clock used for IR.GeneratedAt (useful in tests).
func WithClock(now func() time.Time) Option {
	return func(a *Analyzer) {
		if now != nil {
			a.now = now
		}
	}
}

// NewAnalyzer constructs the Spring Boot FrameworkAnalyzer adapter.
func NewAnalyzer(opts ...Option) *Analyzer {
	a := &Analyzer{
		now: func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// Name returns the canonical framework slug ("spring").
func (a *Analyzer) Name() string { return "spring" }

// Detect reports whether rootDir contains a Spring Boot / Spring Web MVC project.
func (a *Analyzer) Detect(ctx context.Context, rootDir string) (bool, error) {
	return DetectProject(ctx, rootDir)
}

// Analyze inspects a Spring Boot project at rootDir and emits a validated IR v1.0.
func (a *Analyzer) Analyze(ctx context.Context, rootDir string) (*shared.IR, error) {
	const op = "spring.analyze"

	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, shared.WrapErr(shared.KindInternal, op, err, "analysis canceled")
	}

	cleanRoot := filepath.Clean(strings.TrimSpace(rootDir))
	info, err := InspectProject(ctx, cleanRoot)
	if err != nil {
		return nil, err
	}

	resolver := NewTypeResolver(info.JavaFiles)
	endpoints, diags := scanControllers(info, resolver)
	irbuilder.SortEndpoints(endpoints)

	api := shared.APIInfo{
		Name:        irbuilder.NormalizeAPIName(info.Name, "spring-api"),
		Title:       info.Title,
		Version:     info.Version,
		BaseURL:     fmt.Sprintf("http://localhost:%d", info.Port),
		Description: info.Description,
	}

	return irbuilder.BuildIR(irbuilder.BuildOptions{
		Framework:   a.Name(),
		SpecFormat:  shared.SpecJavaAST,
		RootDir:     cleanRoot,
		API:         api,
		Endpoints:   endpoints,
		Warnings:    diags,
		GeneratedAt: a.now(),
	})
}
