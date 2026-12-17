package spring

import (
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/irbuilder"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func scanControllers(info *ProjectInfo, resolver *TypeResolver) ([]irbuilder.EndpointSpec, shared.Diagnostics) {
	var endpoints []irbuilder.EndpointSpec
	var diags shared.Diagnostics

	for _, f := range info.JavaFiles {
		if f.Lexed == nil {
			continue
		}
		eps, fDiags := scanControllerFile(f, info.ContextPath, resolver)
		endpoints = append(endpoints, eps...)
		diags = append(diags, fDiags...)
	}
	return endpoints, diags
}

func scanControllerFile(f JavaFile, contextPath string, resolver *TypeResolver) ([]irbuilder.EndpointSpec, shared.Diagnostics) {
	var endpoints []irbuilder.EndpointSpec
	var diags shared.Diagnostics
	toks := f.Lexed.Tokens
	n := len(toks)

	var pendingAnnos []Annotation
	for i := 0; i < n; i++ {
		if toks[i].Kind == TokPunct && toks[i].Val == "@" {
			a, next := parseAnnotation(toks, i)
			if a.Name != "" {
				pendingAnnos = append(pendingAnnos, a)
			}
			i = next - 1
			continue
		}
		if toks[i].Kind == TokPunct && toks[i].Val == ";" {
			pendingAnnos = nil
			continue
		}

		if toks[i].Kind == TokIdent && toks[i].Val == "class" && i+1 < n && toks[i+1].Kind == TokIdent {
			if i > 0 && toks[i-1].Kind == TokPunct && toks[i-1].Val == "." {
				pendingAnnos = nil
				continue
			}
			className := toks[i+1].Val
			j := i + 2
			for j < n && !(toks[j].Kind == TokPunct && toks[j].Val == "{") {
				j++
			}
			if j < n && toks[j].Kind == TokPunct && toks[j].Val == "{" {
				closeBrace := matchBalanced(toks, j, "{", "}")
				if closeBrace > j {
					if hasAnnotation(pendingAnnos, "RestController") || hasAnnotation(pendingAnnos, "Controller") {
						eps := extractControllerMethods(f, contextPath, className, pendingAnnos, toks[j+1:closeBrace], resolver)
						endpoints = append(endpoints, eps...)
					}
					i = closeBrace
				}
			}
			pendingAnnos = nil
		}
	}
	return endpoints, diags
}

func extractControllerMethods(
	f JavaFile,
	contextPath string,
	className string,
	classAnnos []Annotation,
	bodyToks []Token,
	resolver *TypeResolver,
) []irbuilder.EndpointSpec {
	controllerSlug := irbuilder.ToKebab(strings.TrimSuffix(className, "Controller"))
	if controllerSlug == "" {
		controllerSlug = "default"
	}

	classPaths := []string{""}
	classAuth := hasAuthAnnotation(classAnnos)
	classDeprecated := hasAnnotation(classAnnos, "Deprecated")
	classTag := ""

	for _, a := range classAnnos {
		switch a.Name {
		case "RequestMapping":
			if paths := extractMappingPaths(a); len(paths) > 0 {
				classPaths = paths
			}
		case "Tag":
			if t := firstNonEmpty(a.NamedArg["name"], firstPosArg(a)); t != "" {
				classTag = t
			}
		}
	}

	var endpoints []irbuilder.EndpointSpec
	n := len(bodyToks)
	var mAnnos []Annotation

	for i := 0; i < n; i++ {
		if bodyToks[i].Kind == TokPunct && bodyToks[i].Val == "@" {
			a, next := parseAnnotation(bodyToks, i)
			if a.Name != "" {
				mAnnos = append(mAnnos, a)
			}
			i = next - 1
			continue
		}
		if bodyToks[i].Kind == TokPunct && bodyToks[i].Val == "{" {
			if end := matchBalanced(bodyToks, i, "{", "}"); end > i {
				i = end
			}
			mAnnos = nil
			continue
		}
		if bodyToks[i].Kind == TokPunct && bodyToks[i].Val == ";" {
			mAnnos = nil
			continue
		}

		// Method signature: `... methodName ( params ) ... {`
		if bodyToks[i].Kind == TokPunct && bodyToks[i].Val == "(" && i > 0 && bodyToks[i-1].Kind == TokIdent {
			methodName := bodyToks[i-1].Val
			methodLine := bodyToks[i-1].Line
			closeParen := matchBalanced(bodyToks, i, "(", ")")
			if closeParen > i {
				if methodName != className {
					k := closeParen + 1
					isMethodBody := false
					for k < n {
						if bodyToks[k].Kind == TokPunct && bodyToks[k].Val == "{" {
							isMethodBody = true
							break
						}
						if bodyToks[k].Kind == TokPunct && bodyToks[k].Val == ";" {
							break
						}
						k++
					}
					if isMethodBody {
						eps := buildMethodEndpoints(f, contextPath, controllerSlug, classPaths, classTag, classAuth, classDeprecated, methodName, methodLine, mAnnos, bodyToks[i+1:closeParen], resolver)
						endpoints = append(endpoints, eps...)
						if end := matchBalanced(bodyToks, k, "{", "}"); end > k {
							i = end
						}
						mAnnos = nil
						continue
					}
				}
				i = closeParen
			}
			mAnnos = nil
		}
	}
	return endpoints
}

func buildMethodEndpoints(
	f JavaFile,
	contextPath, controllerSlug string,
	classPaths []string,
	classTag string,
	classAuth, classDeprecated bool,
	methodName string,
	methodLine int,
	annos []Annotation,
	paramToks []Token,
	resolver *TypeResolver,
) []irbuilder.EndpointSpec {
	type mapping struct {
		method shared.HTTPMethod
		paths  []string
	}
	var mappings []mapping

	requiresAuth := classAuth
	if hasAuthAnnotation(annos) {
		requiresAuth = true
	}
	if hasAnnotation(annos, "PermitAll") {
		requiresAuth = false
	}
	deprecated := classDeprecated || hasAnnotation(annos, "Deprecated")

	summary := ""
	description := ""
	opHint := methodName
	group := classTag
	if group == "" {
		group = controllerSlug
	}

	for _, a := range annos {
		switch a.Name {
		case "GetMapping":
			mappings = append(mappings, mapping{method: shared.MethodGet, paths: extractMappingPathsOrEmpty(a)})
		case "PostMapping":
			mappings = append(mappings, mapping{method: shared.MethodPost, paths: extractMappingPathsOrEmpty(a)})
		case "PutMapping":
			mappings = append(mappings, mapping{method: shared.MethodPut, paths: extractMappingPathsOrEmpty(a)})
		case "PatchMapping":
			mappings = append(mappings, mapping{method: shared.MethodPatch, paths: extractMappingPathsOrEmpty(a)})
		case "DeleteMapping":
			mappings = append(mappings, mapping{method: shared.MethodDelete, paths: extractMappingPathsOrEmpty(a)})
		case "RequestMapping":
			paths := extractMappingPathsOrEmpty(a)
			methods := extractRequestMethods(a)
			for _, m := range methods {
				mappings = append(mappings, mapping{method: m, paths: paths})
			}
		case "Operation":
			if s := a.NamedArg["summary"]; s != "" {
				summary = s
			}
			if d := a.NamedArg["description"]; d != "" {
				description = d
			}
			if op := a.NamedArg["operationId"]; op != "" {
				opHint = op
			}
		case "Tag":
			if t := firstNonEmpty(a.NamedArg["name"], firstPosArg(a)); t != "" {
				group = t
			}
		}
	}

	if len(mappings) == 0 {
		return nil
	}

	javadoc := f.Lexed.SummaryBefore(methodLine)
	descSource := shared.DescriptionSynthesized
	if description != "" {
		descSource = shared.DescriptionSpec
	} else if javadoc != "" {
		description = javadoc
		descSource = shared.DescriptionJSDoc
	} else if summary != "" {
		description = summary
		descSource = shared.DescriptionSpec
	}

	var endpoints []irbuilder.EndpointSpec
	for _, mp := range mappings {
		for _, cp := range classPaths {
			for _, mpPath := range mp.paths {
				combined := irbuilder.NormalizeRoutePath(cp, mpPath)
				if contextPath != "" {
					normCtx := irbuilder.NormalizeRoutePath(contextPath)
					if normCtx != "/" && !strings.HasPrefix(combined, normCtx) {
						combined = irbuilder.NormalizeRoutePath(normCtx, combined)
					}
				}
				placeholders := map[string]bool{}
				for _, ph := range irbuilder.ExtractPathPlaceholders(combined) {
					placeholders[strings.ToLower(ph)] = true
				}
				params, bodySchema, bodyReq, contentType := parseMethodParameters(paramToks, placeholders, resolver)
				endpoints = append(endpoints, irbuilder.EndpointSpec{
					Method:             mp.method,
					Path:               combined,
					Group:              group,
					OperationHint:      opHint,
					Summary:            summary,
					Description:        description,
					DescriptionSource:  descSource,
					Params:             params,
					BodySchema:         bodySchema,
					BodyRequired:       bodyReq,
					ContentType:        contentType,
					RequiresBearerAuth: requiresAuth,
					Deprecated:         deprecated,
					RelFile:            f.RelPath,
					Line:               methodLine,
				})
			}
		}
	}
	return endpoints
}

func parseMethodParameters(
	paramToks []Token,
	pathPlaceholders map[string]bool,
	resolver *TypeResolver,
) (params []irbuilder.ParamSpec, bodySchema *shared.SchemaNode, bodyRequired bool, contentType string) {
	parts := splitTopLevelComma(paramToks)
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		annos, rest := consumeLeadingAnnotations(part)
		// Strip `final`
		if len(rest) > 0 && rest[0].Kind == TokIdent && rest[0].Val == "final" {
			rest = rest[1:]
		}
		if len(rest) < 2 {
			continue
		}
		pName := rest[len(rest)-1].Val
		typeExpr := joinTokensCompact(rest[:len(rest)-1])
		if typeExpr == "" || IsFrameworkInjectedType(typeExpr) {
			continue
		}
		if hasAnnotation(annos, "AuthenticationPrincipal") || hasAnnotation(annos, "RequestAttribute") || hasAnnotation(annos, "SessionAttribute") {
			continue
		}

		// Expand Spring Data Pageable into standard page/size/sort query params
		if stripPkg(typeExpr) == "Pageable" {
			params = append(params,
				irbuilder.ParamSpec{WireName: "page", ArgName: "page", In: shared.ParamInQuery, Required: false, Schema: &shared.SchemaNode{Type: shared.TypeInteger, Description: "Zero-based page index"}},
				irbuilder.ParamSpec{WireName: "size", ArgName: "size", In: shared.ParamInQuery, Required: false, Schema: &shared.SchemaNode{Type: shared.TypeInteger, Description: "Page size"}},
				irbuilder.ParamSpec{WireName: "sort", ArgName: "sort", In: shared.ParamInQuery, Required: false, Schema: &shared.SchemaNode{Type: shared.TypeString, Description: "Sorting criteria (property,asc|desc)"}},
			)
			continue
		}

		schema := resolver.ResolveType(typeExpr)
		isOpt := IsOptionalType(typeExpr)
		paramDesc := ""
		for _, a := range annos {
			if a.Name == "Parameter" {
				if d := a.NamedArg["description"]; d != "" {
					paramDesc = d
				}
			}
		}

		bound := false
		for _, a := range annos {
			switch a.Name {
			case "PathVariable":
				wire := firstNonEmpty(a.NamedArg["value"], a.NamedArg["name"], firstPosArg(a), pName)
				params = append(params, irbuilder.ParamSpec{
					WireName:    wire,
					ArgName:     wire,
					In:          shared.ParamInPath,
					Required:    true,
					Schema:      schema,
					Description: paramDesc,
				})
				bound = true
			case "RequestParam":
				wire := firstNonEmpty(a.NamedArg["value"], a.NamedArg["name"], firstPosArg(a), pName)
				req := !isOpt
				if rVal, ok := a.NamedArg["required"]; ok && rVal == "false" {
					req = false
				}
				if _, hasDef := a.NamedArg["defaultValue"]; hasDef {
					req = false
				}
				params = append(params, irbuilder.ParamSpec{
					WireName:    wire,
					ArgName:     wire,
					In:          shared.ParamInQuery,
					Required:    req,
					Schema:      schema,
					Description: paramDesc,
				})
				bound = true
			case "RequestHeader":
				wire := firstNonEmpty(a.NamedArg["value"], a.NamedArg["name"], firstPosArg(a), pName)
				req := !isOpt
				if rVal, ok := a.NamedArg["required"]; ok && rVal == "false" {
					req = false
				}
				if _, hasDef := a.NamedArg["defaultValue"]; hasDef {
					req = false
				}
				params = append(params, irbuilder.ParamSpec{
					WireName:    wire,
					ArgName:     irbuilder.ToSnake(wire),
					In:          shared.ParamInHeader,
					Required:    req,
					Schema:      schema,
					Description: paramDesc,
				})
				bound = true
			case "RequestBody":
				bodySchema = schema
				bodyRequired = !isOpt
				if rVal, ok := a.NamedArg["required"]; ok && rVal == "false" {
					bodyRequired = false
				}
				contentType = shared.ContentTypeJSON
				bound = true
			}
		}
		if bound {
			continue
		}

		if pathPlaceholders[strings.ToLower(pName)] {
			params = append(params, irbuilder.ParamSpec{
				WireName:    pName,
				ArgName:     pName,
				In:          shared.ParamInPath,
				Required:    true,
				Schema:      schema,
				Description: paramDesc,
			})
		}
	}
	return params, bodySchema, bodyRequired, contentType
}

func extractMappingPaths(a Annotation) []string {
	if len(a.ArrayArg) > 0 {
		return a.ArrayArg
	}
	if v := firstNonEmpty(a.NamedArg["value"], a.NamedArg["path"], firstPosArg(a)); v != "" {
		return []string{v}
	}
	return nil
}

func extractMappingPathsOrEmpty(a Annotation) []string {
	if paths := extractMappingPaths(a); len(paths) > 0 {
		return paths
	}
	return []string{""}
}

func extractRequestMethods(a Annotation) []shared.HTTPMethod {
	var out []shared.HTTPMethod
	if mStr, ok := a.NamedArg["method"]; ok && mStr != "" {
		if m, ok := irbuilder.HTTPMethodFromName(mStr); ok {
			out = append(out, m)
		}
	}
	for _, item := range a.ArrayArg {
		if m, ok := irbuilder.HTTPMethodFromName(item); ok {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return []shared.HTTPMethod{shared.MethodGet}
	}
	return out
}

func hasAnnotation(annos []Annotation, name string) bool {
	for _, a := range annos {
		if a.Name == name {
			return true
		}
	}
	return false
}

func hasAuthAnnotation(annos []Annotation) bool {
	return hasAnnotation(annos, "PreAuthorize") ||
		hasAnnotation(annos, "Secured") ||
		hasAnnotation(annos, "RolesAllowed") ||
		hasAnnotation(annos, "SecurityRequirement")
}
