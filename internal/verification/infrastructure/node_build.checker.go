package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
	domain "github.com/alejandro-technology/mcp-anything/internal/verification/domain"
)

// NodeBuildChecker valida package.json, instala dependencias si hace falta y
// ejecuta `npm run typecheck` y `npm run build`.
type NodeBuildChecker struct{}

// NewNodeBuildChecker construye el checker de build para proyectos Node/TS.
func NewNodeBuildChecker() *NodeBuildChecker { return &NodeBuildChecker{} }

func (c *NodeBuildChecker) Check(ctx context.Context, projectDir string, skipInstall bool) (domain.CheckResult, error) {
	start := time.Now()
	result := domain.CheckResult{Name: "build"}

	finishFailure := func(message string, output string, err error, format string, args ...any) (domain.CheckResult, error) {
		result.Passed = false
		result.Message = message
		result.Output = output
		result.DurationMs = time.Since(start).Milliseconds()
		return result, shared.WrapErr(shared.KindVerification, "verify.build", err, format, args...)
	}

	ctx, cancel := withDefaultTimeout(ctx, defaultBuildTimeout)
	defer cancel()

	pkgPath := filepath.Join(projectDir, "package.json")
	info, err := os.Stat(pkgPath)
	if err != nil {
		return finishFailure("package.json no encontrado", "", err, "package.json no encontrado en %s", projectDir)
	}
	if info.IsDir() {
		return finishFailure("package.json inválido", "", fmt.Errorf("package.json es un directorio"), "package.json inválido en %s", projectDir)
	}

	var output strings.Builder

	if !skipInstall {
		if _, err := os.Stat(filepath.Join(projectDir, "node_modules")); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				stepOut, cmdErr := runNPMCommand(ctx, projectDir, "install", "--no-audit", "--no-fund")
				output.WriteString("$ npm install --no-audit --no-fund\n")
				output.WriteString(stepOut)
				if len(stepOut) > 0 && !strings.HasSuffix(stepOut, "\n") {
					output.WriteByte('\n')
				}
				if cmdErr != nil {
					return finishFailure("npm install falló", output.String(), cmdErr,
						"npm install falló: %s", strings.TrimSpace(stepOut))
				}
			}
		}
	}

	stepOut, err := runNPMCommand(ctx, projectDir, "run", "typecheck")
	output.WriteString("$ npm run typecheck\n")
	output.WriteString(stepOut)
	if len(stepOut) > 0 && !strings.HasSuffix(stepOut, "\n") {
		output.WriteByte('\n')
	}
	if err != nil {
		return finishFailure("npm run typecheck falló", output.String(), err,
			"npm run typecheck falló: %s", strings.TrimSpace(stepOut))
	}

	stepOut, err = runNPMCommand(ctx, projectDir, "run", "build")
	output.WriteString("$ npm run build\n")
	output.WriteString(stepOut)
	if len(stepOut) > 0 && !strings.HasSuffix(stepOut, "\n") {
		output.WriteByte('\n')
	}
	if err != nil {
		return finishFailure("npm run build falló", output.String(), err,
			"npm run build falló: %s", strings.TrimSpace(stepOut))
	}

	result.Passed = true
	result.Message = "typecheck y build OK"
	result.Output = output.String()
	result.DurationMs = time.Since(start).Milliseconds()
	return result, nil
}

func runNPMCommand(ctx context.Context, projectDir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "npm", args...)
	cmd.Dir = projectDir
	out, err := cmd.CombinedOutput()
	return string(out), err
}
