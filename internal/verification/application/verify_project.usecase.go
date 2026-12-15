package application

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
	domain "github.com/alejandro-technology/mcp-anything/internal/verification/domain"
)

const (
	stdioTransportFile = "src/shared/infrastructure/mcp/stdio.transport.ts"
	httpTransportFile  = "src/shared/infrastructure/mcp/http.transport.ts"
	irFileName         = "mcp-anything.ir.json"
)

// VerifyProjectUseCase orquesta la verificación end-to-end de un proyecto MCP:
// build/typecheck, handshakes reales y cross-check contra el IR.
type VerifyProjectUseCase struct {
	build      domain.BuildChecker
	handshakes []domain.HandshakeChecker
}

// NewVerifyProjectUseCase construye el caso de uso con sus puertos.
func NewVerifyProjectUseCase(build domain.BuildChecker, handshakes ...domain.HandshakeChecker) *VerifyProjectUseCase {
	return &VerifyProjectUseCase{build: build, handshakes: handshakes}
}

// Execute ejecuta la verificación completa del proyecto.
func (uc *VerifyProjectUseCase) Execute(ctx context.Context, opts domain.VerifyOptions) (domain.VerificationReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}

	report := domain.VerificationReport{
		ProjectDir:  opts.ProjectDir,
		Diagnostics: shared.Diagnostics{},
	}

	if uc.build == nil {
		err := shared.NewErr(shared.KindInternal, "verify.build", "build checker no configurado")
		report.Passed = false
		return report, err
	}

	buildResult, err := uc.build.Check(ctx, opts.ProjectDir, opts.SkipInstall)
	if buildResult.Name == "" {
		buildResult.Name = "build"
	}
	report.Build = buildResult
	if err != nil {
		report.Passed = false
		report.Diagnostics = append(report.Diagnostics,
			shared.NewError(domain.CodeBuildFailed, "/build", "build/typecheck falló: %v", err))
		wrapped := shared.WrapErr(shared.KindVerification, "verify.build", err, "build/typecheck falló")
		wrapped.Diagnostics = report.Diagnostics
		return report, wrapped
	}
	if !buildResult.Passed {
		report.Passed = false
		msg := buildResult.Message
		if strings.TrimSpace(msg) == "" {
			msg = "build/typecheck falló"
		}
		report.Diagnostics = append(report.Diagnostics,
			shared.NewError(domain.CodeBuildFailed, "/build", "build/typecheck falló: %s", msg))
		e := shared.NewErr(shared.KindVerification, "verify.build", "build/typecheck falló: %s", msg)
		e.Diagnostics = report.Diagnostics
		return report, e
	}

	expectedTools, err := loadIRTools(opts.ProjectDir)
	if err != nil {
		report.Passed = false
		report.Diagnostics = append(report.Diagnostics,
			shared.NewError(domain.CodeIRUnreadable, "/tools", "no se pudo leer mcp-anything.ir.json: %v", err))
		e := shared.WrapErr(shared.KindVerification, "verify.ir", err, "no se pudo leer %s", irFileName)
		e.Diagnostics = report.Diagnostics
		return report, e
	}

	requested := uc.requestedTransports(opts.ProjectDir, opts.Transports)
	failed := false
	for _, checker := range uc.handshakes {
		if checker == nil {
			continue
		}
		if !requested[checker.Transport()] {
			continue
		}

		res, checkErr := checker.Check(ctx, opts.ProjectDir, opts.APIBaseURL)
		if res.Transport == "" {
			res.Transport = checker.Transport()
		}
		if checkErr != nil {
			res.Passed = false
			if strings.TrimSpace(res.Error) == "" {
				res.Error = checkErr.Error()
			}
			failed = true
			report.Handshakes = append(report.Handshakes, res)
			report.Diagnostics = append(report.Diagnostics,
				shared.NewError(domain.CodeHandshakeFailed, "/handshakes/"+res.Transport,
					"handshake %s falló: %v", res.Transport, checkErr))
			continue
		}
		if !res.Passed {
			failed = true
			if strings.TrimSpace(res.Error) == "" {
				res.Error = "handshake falló"
			}
			report.Handshakes = append(report.Handshakes, res)
			report.Diagnostics = append(report.Diagnostics,
				shared.NewError(domain.CodeHandshakeFailed, "/handshakes/"+res.Transport,
					"handshake %s falló: %s", res.Transport, res.Error))
			continue
		}

		if strings.TrimSpace(res.ServerInfo.Name) == "" {
			res.Passed = false
			res.Error = "serverInfo.name está vacío"
			failed = true
			report.Handshakes = append(report.Handshakes, res)
			report.Diagnostics = append(report.Diagnostics,
				shared.NewError(domain.CodeMissingMetadata, "/handshakes/"+res.Transport+"/serverInfo/name",
					"el handshake %s no declaró serverInfo.name", res.Transport))
			continue
		}
		if strings.TrimSpace(res.Instructions) == "" {
			res.Passed = false
			res.Error = "instructions está vacío"
			failed = true
			report.Handshakes = append(report.Handshakes, res)
			report.Diagnostics = append(report.Diagnostics,
				shared.NewError(domain.CodeMissingInstructions, "/handshakes/"+res.Transport+"/instructions",
					"el handshake %s no devolvió instructions", res.Transport))
			continue
		}

		if expectedTools != nil {
			missing, unexpected, duplicates := diffTools(expectedTools, res.Tools)
			if len(missing) > 0 || len(unexpected) > 0 || len(duplicates) > 0 {
				res.Passed = false
				res.Error = toolsMismatchMessage(missing, unexpected, duplicates)
				failed = true
				report.Handshakes = append(report.Handshakes, res)
				report.Diagnostics = append(report.Diagnostics,
					shared.NewError(domain.CodeToolsMismatch, "/handshakes/"+res.Transport+"/tools",
						"%s", res.Error))
				continue
			}
		}

		res.Passed = true
		report.Handshakes = append(report.Handshakes, res)
	}

	if !failed {
		report.Passed = true
		return report, nil
	}
	report.Passed = false
	e := shared.NewErr(shared.KindVerification, "verify.project",
		"la verificación del proyecto falló (%d diagnóstico(s))", len(report.Diagnostics.Errors()))
	e.Diagnostics = report.Diagnostics
	return report, e
}

// Verify es un alias de Execute para consumidores que prefieren un nombre más corto.
func (uc *VerifyProjectUseCase) Verify(ctx context.Context, opts domain.VerifyOptions) (domain.VerificationReport, error) {
	return uc.Execute(ctx, opts)
}

func (uc *VerifyProjectUseCase) requestedTransports(projectDir string, explicit []string) map[string]bool {
	out := map[string]bool{}
	var transports []string
	if len(explicit) == 0 {
		transports = detectTransports(projectDir)
	} else {
		transports = append(transports, explicit...)
	}
	for _, raw := range transports {
		t := strings.ToLower(strings.TrimSpace(raw))
		switch t {
		case "both":
			out["stdio"] = true
			out["http"] = true
		case "stdio", "http":
			out[t] = true
		}
	}
	return out
}

func detectTransports(projectDir string) []string {
	var out []string
	if fileExists(filepath.Join(projectDir, filepath.FromSlash(stdioTransportFile))) {
		out = append(out, "stdio")
	}
	if fileExists(filepath.Join(projectDir, filepath.FromSlash(httpTransportFile))) {
		out = append(out, "http")
	}
	return out
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func loadIRTools(projectDir string) (map[string]bool, error) {
	raw, err := os.ReadFile(filepath.Join(projectDir, irFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	ir, _, err := shared.Unmarshal(raw)
	if err != nil {
		return nil, err
	}
	tools := make(map[string]bool, len(ir.Tools))
	for _, t := range ir.Tools {
		tools[t.Name] = true
	}
	return tools, nil
}

func diffTools(expected map[string]bool, got []string) (missing, unexpected, duplicates []string) {
	seen := make(map[string]bool, len(got))
	for _, name := range got {
		if seen[name] {
			duplicates = append(duplicates, name)
			continue
		}
		seen[name] = true
		if !expected[name] {
			unexpected = append(unexpected, name)
		}
	}
	for name := range expected {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(unexpected)
	sort.Strings(duplicates)
	return missing, unexpected, duplicates
}

func toolsMismatchMessage(missing, unexpected, duplicates []string) string {
	var parts []string
	if len(missing) > 0 {
		parts = append(parts, "faltan ["+strings.Join(missing, ", ")+"]")
	}
	if len(unexpected) > 0 {
		parts = append(parts, "sobran ["+strings.Join(unexpected, ", ")+"]")
	}
	if len(duplicates) > 0 {
		parts = append(parts, "duplicadas ["+strings.Join(duplicates, ", ")+"]")
	}
	return "tools no coinciden con el IR: " + strings.Join(parts, "; ")
}
