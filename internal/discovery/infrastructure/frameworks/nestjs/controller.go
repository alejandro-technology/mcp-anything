package nestjs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// ExtractedParam is a decorated method parameter resolved to an HTTP binding.
type ExtractedParam struct {
	Name             string
	In               shared.ParamLocation
	WireName         string
	TypeExpr         string
	Optional         bool
	ExplicitRequired bool
	Description      string
	EnumRef          string
	Line             int
}

// ExtractedEndpoint is a NestJS controller handler discovered statically.
type ExtractedEndpoint struct {
	ControllerName     string
	MethodName         string
	Group              string
	HTTPMethod         shared.HTTPMethod
	Path               string
	Summary            string
	Description        string
	DescriptionSource  shared.DescriptionSource
	Params             []ExtractedParam
	RequiresBearerAuth bool
	GuardNames         []string
	HasMultipart       bool
	Deprecated         bool
	File               string
	RelFile            string
	Line               int
	ParsedFile         *ParsedFile
}

type paramMetadata struct {
	description string
	required    *bool
	enumRef     string
	typeExpr    string
}

type apiOperationMeta struct {
	summary     string
	description string
	deprecated  bool
	hasText     bool
}

// ScanControllers walks rootDir and extracts HTTP endpoints from NestJS
// *.controller.ts files.
func ScanControllers(ctx context.Context, rootDir string, info *ProjectInfo) ([]ExtractedEndpoint, shared.Diagnostics, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, nil, shared.WrapErr(shared.KindInvalidInput, "nestjs.scan", err, "resolve project root")
	}
	stat, err := os.Stat(absRoot)
	if err != nil {
		return nil, nil, shared.WrapErr(shared.KindIO, "nestjs.scan", err, "stat project root")
	}
	if !stat.IsDir() {
		return nil, nil, shared.NewErr(shared.KindInvalidInput, "nestjs.scan", "project root is not a directory: %s", rootDir)
	}

	skipDirs := map[string]bool{
		"node_modules": true,
		"dist":         true,
		"build":        true,
		".git":         true,
		"coverage":     true,
	}
	endpoints := make([]ExtractedEndpoint, 0)
	var diags shared.Diagnostics

	walkErr := filepath.WalkDir(absRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if d.IsDir() {
			if path != absRoot && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".controller.ts") {
			return nil
		}
		if strings.HasSuffix(name, ".spec.ts") || strings.HasSuffix(name, ".test.ts") || strings.HasSuffix(name, ".d.ts") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return shared.WrapErr(shared.KindIO, "nestjs.scan", err, "read controller %s", path)
		}
		parsed, err := ParseFile(path, src)
		if err != nil {
			diags = append(diags, shared.Diagnostic{
				Severity: shared.SeverityWarning,
				Code:     shared.CodeUnsupportedType,
				Message:  fmt.Sprintf("could not parse controller %s: %v", path, err),
				File:     relSlash(absRoot, path),
			})
			return nil
		}
		rel := relSlash(absRoot, path)
		endpoints = append(endpoints, extractControllerEndpoints(parsed, path, rel, info)...)
		return nil
	})
	if walkErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, nil, ctxErr
		}
		return nil, nil, shared.WrapErr(shared.KindIO, "nestjs.scan", walkErr, "walk project root")
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return endpoints, diags, nil
}

func relSlash(absRoot, path string) string {
	rel, err := filepath.Rel(absRoot, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

func extractControllerEndpoints(parsed *ParsedFile, absFile, relFile string, info *ProjectInfo) []ExtractedEndpoint {
	var out []ExtractedEndpoint
	if parsed == nil {
		return out
	}
	for _, class := range parsed.Classes {
		ctrlDec, ok := findDecorator(class.Decorators, "Controller")
		if !ok {
			continue
		}
		ctrlPath, ctrlOptVersion := extractControllerPath(ctrlDec)
		classVersion := ""
		if d, ok := findDecorator(class.Decorators, "Version"); ok {
			classVersion = decoratorVersionArg(d)
		}
		classAuth := authDecoratorsRequireBearer(class.Decorators)
		classGuards := collectGuardNames(class.Decorators)
		group := apiTagsFrom(class.Decorators)
		if group == "" {
			group = firstNonParamSegment(ctrlPath)
		}
		if group == "" {
			group = strings.TrimSuffix(class.Name, "Controller")
			if group == "" {
				group = class.Name
			}
		}

		for _, method := range class.Methods {
			if method.Name == "constructor" {
				continue
			}
			verbDec, httpMethod, ok := methodVerbDecorator(method.Decorators)
			if !ok {
				continue
			}
			methodPath := decoratorStringArg(verbDec)

			effectiveVersion := ""
			if d, ok := findDecorator(method.Decorators, "Version"); ok {
				effectiveVersion = decoratorVersionArg(d)
			}
			if effectiveVersion == "" {
				effectiveVersion = classVersion
			}
			if effectiveVersion == "" {
				effectiveVersion = ctrlOptVersion
			}
			if effectiveVersion == "" && info != nil {
				effectiveVersion = info.Versioning.DefaultVersion
			}

			prefix := ""
			if info != nil {
				prefix = info.GlobalPrefix
			}
			versionSegment := ""
			if info != nil && info.Versioning.Enabled && effectiveVersion != "" {
				if info.Versioning.Type == "" || strings.EqualFold(info.Versioning.Type, "URI") {
					versionSegment = info.Versioning.Prefix + effectiveVersion
				}
			}
			fullPath := normalizeRoutePath(prefix, versionSegment, ctrlPath, methodPath)

			op := parseApiOperation(method.Decorators)
			summary, description := "", ""
			source := shared.DescriptionSynthesized
			switch {
			case op.hasText:
				source = shared.DescriptionSpec
				summary = op.summary
				if summary == "" {
					summary = firstLine(op.description)
				}
				description = op.description
				if description == "" {
					description = summary
				}
			case strings.TrimSpace(method.JSDoc) != "":
				source = shared.DescriptionJSDoc
				description = strings.TrimSpace(method.JSDoc)
				summary = firstLine(description)
			default:
				summary = fmt.Sprintf("%s %s", string(httpMethod), fullPath)
				description = fmt.Sprintf("%s %s — %s.%s", string(httpMethod), fullPath, class.Name, method.Name)
			}

			auth := classAuth || authDecoratorsRequireBearer(method.Decorators)
			guardNames := append([]string(nil), classGuards...)
			guardNames = append(guardNames, collectGuardNames(method.Decorators)...)
			hasMultipart := methodUsesMultipart(method)
			out = append(out, ExtractedEndpoint{
				ControllerName:     class.Name,
				MethodName:         method.Name,
				Group:              group,
				HTTPMethod:         httpMethod,
				Path:               fullPath,
				Summary:            summary,
				Description:        description,
				DescriptionSource:  source,
				Params:             extractParams(method),
				RequiresBearerAuth: auth,
				GuardNames:         guardNames,
				HasMultipart:       hasMultipart,
				Deprecated:         op.deprecated,
				File:               absFile,
				RelFile:            relFile,
				Line:               method.Line,
				ParsedFile:         parsed,
			})
		}
	}
	return out
}

func findDecorator(decs []Decorator, name string) (Decorator, bool) {
	for _, d := range decs {
		if d.Name == name {
			return d, true
		}
	}
	return Decorator{}, false
}

func extractControllerPath(d Decorator) (path, version string) {
	if !d.HasParens || len(d.Args) == 0 {
		return "", ""
	}
	arg := strings.TrimSpace(d.Args[0])
	if arg == "" {
		return "", ""
	}
	if s, ok := ParseStringLiteral(arg); ok {
		return s, ""
	}
	if arr, ok := ParseStringArray(arg); ok {
		if len(arr) > 0 {
			return arr[0], ""
		}
		return "", ""
	}
	if strings.HasPrefix(arg, "{") {
		opts := ParseObjectLiteral(arg)
		if opts == nil {
			return "", ""
		}
		if pv, ok := opts["path"]; ok {
			if s, ok := ParseStringLiteral(pv); ok {
				path = s
			} else if arr, ok := ParseStringArray(pv); ok && len(arr) > 0 {
				path = arr[0]
			}
		}
		if vv, ok := opts["version"]; ok {
			version = parseVersionValue(vv)
		}
	}
	return path, version
}

func parseVersionValue(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if v, ok := ParseStringLiteral(s); ok {
		return v
	}
	if arr, ok := ParseStringArray(s); ok {
		if len(arr) > 0 {
			return arr[0]
		}
		return ""
	}
	return s
}

func decoratorStringArg(d Decorator) string {
	if !d.HasParens {
		return ""
	}
	for _, a := range d.Args {
		s := strings.TrimSpace(a)
		if s == "" {
			continue
		}
		if v, ok := ParseStringLiteral(s); ok {
			return v
		}
		if arr, ok := ParseStringArray(s); ok {
			if len(arr) > 0 {
				return arr[0]
			}
		}
	}
	return ""
}

func decoratorVersionArg(d Decorator) string {
	if !d.HasParens || len(d.Args) == 0 {
		return ""
	}
	s := strings.TrimSpace(d.Args[0])
	if s == "" {
		return ""
	}
	if v, ok := ParseStringLiteral(s); ok {
		return v
	}
	if arr, ok := ParseStringArray(s); ok {
		if len(arr) > 0 {
			return arr[0]
		}
		return ""
	}
	if isNumericVersionLiteral(s) {
		return s
	}
	return ""
}

func isNumericVersionLiteral(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c == '.') {
			return false
		}
	}
	return true
}

func apiTagsFrom(decs []Decorator) string {
	d, ok := findDecorator(decs, "ApiTags")
	if !ok {
		return ""
	}
	return decoratorStringArg(d)
}

func authDecoratorsRequireBearer(decs []Decorator) bool {
	for _, d := range decs {
		if d.Name == "ApiBearerAuth" {
			return true
		}
		if d.Name == "UseGuards" {
			args := d.Args
			if len(args) == 0 && strings.TrimSpace(d.RawArgs) != "" {
				args = []string{d.RawArgs}
			}
			for _, a := range args {
				low := strings.ToLower(a)
				if strings.Contains(low, "jwt") || strings.Contains(low, "auth") {
					return true
				}
			}
		}
	}
	return false
}

func collectGuardNames(decs []Decorator) []string {
	var out []string
	for _, d := range decs {
		if d.Name != "UseGuards" {
			continue
		}
		args := d.Args
		if len(args) == 0 && strings.TrimSpace(d.RawArgs) != "" {
			args = []string{d.RawArgs}
		}
		for _, a := range args {
			s := strings.TrimSpace(a)
			if s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func methodUsesMultipart(method MethodDecl) bool {
	for _, d := range method.Decorators {
		if d.Name == "UseInterceptors" {
			raw := strings.Join(d.Args, " ") + " " + d.RawArgs
			for _, name := range []string{"FileInterceptor", "FilesInterceptor", "FileFieldsInterceptor", "AnyFilesInterceptor"} {
				if strings.Contains(raw, name) {
					return true
				}
			}
		}
	}
	for _, p := range method.Params {
		for _, d := range p.Decorators {
			if d.Name == "UploadedFile" || d.Name == "UploadedFiles" {
				return true
			}
		}
	}
	return false
}

func methodVerbDecorator(decs []Decorator) (Decorator, shared.HTTPMethod, bool) {
	for _, d := range decs {
		switch d.Name {
		case "Get":
			return d, shared.MethodGet, true
		case "Post":
			return d, shared.MethodPost, true
		case "Put":
			return d, shared.MethodPut, true
		case "Patch":
			return d, shared.MethodPatch, true
		case "Delete":
			return d, shared.MethodDelete, true
		case "Head":
			return d, shared.MethodHead, true
		case "Options":
			return d, shared.MethodOptions, true
		}
	}
	return Decorator{}, "", false
}

func parseApiOperation(decs []Decorator) apiOperationMeta {
	d, ok := findDecorator(decs, "ApiOperation")
	if !ok {
		return apiOperationMeta{}
	}
	var m apiOperationMeta
	if len(d.Args) > 0 {
		opts := ParseObjectLiteral(d.Args[0])
		if opts != nil {
			if v, ok := opts["summary"]; ok {
				if s, ok := ParseStringLiteral(v); ok {
					m.summary = strings.TrimSpace(s)
				}
			}
			if v, ok := opts["description"]; ok {
				if s, ok := ParseStringLiteral(v); ok {
					m.description = strings.TrimSpace(s)
				}
			}
			if v, ok := opts["deprecated"]; ok {
				m.deprecated = strings.TrimSpace(v) == "true"
			}
		}
	}
	m.hasText = m.summary != "" || m.description != ""
	return m
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

func firstNonParamSegment(path string) string {
	for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" || strings.HasPrefix(seg, ":") {
			continue
		}
		return seg
	}
	return ""
}

func collectParamMetadata(methodDecs []Decorator) (pathMeta, queryMeta, bodyMeta map[string]paramMetadata) {
	pathMeta = map[string]paramMetadata{}
	queryMeta = map[string]paramMetadata{}
	bodyMeta = map[string]paramMetadata{}
	for _, d := range methodDecs {
		var target map[string]paramMetadata
		switch d.Name {
		case "ApiParam":
			target = pathMeta
		case "ApiQuery":
			target = queryMeta
		case "ApiBody":
			target = bodyMeta
		default:
			continue
		}
		if len(d.Args) == 0 {
			continue
		}
		opts := ParseObjectLiteral(d.Args[0])
		if opts == nil {
			continue
		}
		name := ""
		if v, ok := opts["name"]; ok {
			if s, ok := ParseStringLiteral(v); ok {
				name = s
			} else {
				name = strings.TrimSpace(v)
			}
		}
		meta := paramMetadata{}
		if v, ok := opts["description"]; ok {
			if s, ok := ParseStringLiteral(v); ok {
				meta.description = strings.TrimSpace(s)
			}
		}
		if v, ok := opts["required"]; ok {
			switch strings.TrimSpace(v) {
			case "false":
				b := false
				meta.required = &b
			case "true":
				b := true
				meta.required = &b
			}
		}
		if v, ok := opts["enum"]; ok {
			if s := strings.TrimSpace(v); s != "" {
				meta.enumRef = s
			}
		}
		if v, ok := opts["type"]; ok {
			if s := strings.TrimSpace(v); s != "" {
				meta.typeExpr = s
			}
		}
		target[name] = meta
	}
	return pathMeta, queryMeta, bodyMeta
}

func lookupParamMetadata(m map[string]paramMetadata, wireName, tsName string) (paramMetadata, bool) {
	if wireName != "" {
		if v, ok := m[wireName]; ok {
			return v, true
		}
	}
	if tsName != "" {
		if v, ok := m[tsName]; ok {
			return v, true
		}
	}
	if v, ok := m[""]; ok {
		return v, true
	}
	return paramMetadata{}, false
}

func paramBindingDecorator(decs []Decorator) (Decorator, shared.ParamLocation, bool) {
	for _, d := range decs {
		switch d.Name {
		case "Param":
			return d, shared.ParamInPath, true
		case "Query":
			return d, shared.ParamInQuery, true
		case "Headers", "Header":
			return d, shared.ParamInHeader, true
		case "Body":
			return d, shared.ParamInBody, true
		}
	}
	return Decorator{}, "", false
}

func extractParams(method MethodDecl) []ExtractedParam {
	pathMeta, queryMeta, bodyMeta := collectParamMetadata(method.Decorators)
	params := make([]ExtractedParam, 0, len(method.Params))
	for _, p := range method.Params {
		dec, loc, ok := paramBindingDecorator(p.Decorators)
		if !ok {
			continue
		}
		wire := decoratorStringArg(dec)
		param := ExtractedParam{
			Name:     p.Name,
			In:       loc,
			WireName: wire,
			TypeExpr: strings.TrimSpace(p.TypeExpr),
			Optional: p.Optional,
			Line:     p.Line,
		}
		switch loc {
		case shared.ParamInPath:
			param.Optional = false
			if meta, ok := lookupParamMetadata(pathMeta, wire, p.Name); ok {
				param.Description = meta.description
				param.EnumRef = meta.enumRef
				if param.TypeExpr == "" {
					param.TypeExpr = meta.typeExpr
				}
			}
		case shared.ParamInQuery:
			if meta, ok := lookupParamMetadata(queryMeta, wire, p.Name); ok {
				param.Description = meta.description
				param.EnumRef = meta.enumRef
				if param.TypeExpr == "" {
					param.TypeExpr = meta.typeExpr
				}
				if meta.required != nil {
					param.Optional = !*meta.required
					param.ExplicitRequired = *meta.required
				}
			}
		case shared.ParamInHeader:
		case shared.ParamInBody:
			if meta, ok := lookupParamMetadata(bodyMeta, wire, p.Name); ok {
				param.Description = meta.description
				if param.TypeExpr == "" {
					param.TypeExpr = meta.typeExpr
				}
			}
		}
		params = append(params, param)
	}
	return params
}

func normalizeRoutePath(segments ...string) string {
	parts := make([]string, 0, len(segments))
	for _, seg := range segments {
		s := strings.Trim(strings.TrimSpace(seg), "/")
		if s != "" {
			parts = append(parts, s)
		}
	}
	path := "/" + strings.Join(parts, "/")
	for strings.Contains(path, "//") {
		path = strings.ReplaceAll(path, "//", "/")
	}
	path = normalizeRouteParams(path)
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return path
}

func normalizeRouteParams(path string) string {
	var b strings.Builder
	for i := 0; i < len(path); {
		if path[i] != ':' {
			b.WriteByte(path[i])
			i++
			continue
		}
		j := i + 1
		if j >= len(path) || !isRouteParamStart(path[j]) {
			b.WriteByte(path[i])
			i++
			continue
		}
		for j < len(path) && isRouteParamContinue(path[j]) {
			j++
		}
		name := path[i+1 : j]
		if j < len(path) && path[j] == '(' {
			depth := 0
			for j < len(path) {
				if path[j] == '(' {
					depth++
				} else if path[j] == ')' {
					depth--
					if depth == 0 {
						j++
						break
					}
				}
				j++
			}
		}
		if j < len(path) && path[j] == '?' {
			j++
		}
		b.WriteByte('{')
		b.WriteString(name)
		b.WriteByte('}')
		i = j
	}
	return b.String()
}

func isRouteParamStart(c byte) bool {
	return isIdentStart(c) || c >= '0' && c <= '9'
}

func isRouteParamContinue(c byte) bool {
	return isIdentContinue(c)
}
