package aspnet

import (
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/irbuilder"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

func scanControllers(files []CSFile, resolver *TypeResolver) ([]irbuilder.EndpointSpec, shared.Diagnostics) {
	var endpoints []irbuilder.EndpointSpec
	var diags shared.Diagnostics

	for _, f := range files {
		if f.Lexed == nil {
			continue
		}
		eps, fDiags := scanControllerFile(f, resolver)
		endpoints = append(endpoints, eps...)
		diags = append(diags, fDiags...)
	}
	return endpoints, diags
}

func scanControllerFile(f CSFile, resolver *TypeResolver) ([]irbuilder.EndpointSpec, shared.Diagnostics) {
	var endpoints []irbuilder.EndpointSpec
	var diags shared.Diagnostics
	toks := f.Lexed.Tokens
	n := len(toks)

	var pendingAttrs []Attribute
	for i := 0; i < n; i++ {
		if toks[i].Kind == TokPunct && toks[i].Val == "[" {
			if end := matchBalanced(toks, i, "[", "]"); end > i {
				pendingAttrs = append(pendingAttrs, parseAttributeGroup(toks[i+1:end], toks[i].Line)...)
				i = end
				continue
			}
		}

		// Reset pending attributes if we hit a namespace/using/semicolon at top level
		if toks[i].Kind == TokPunct && toks[i].Val == ";" {
			pendingAttrs = nil
			continue
		}

		if toks[i].Kind == TokIdent && toks[i].Val == "class" && i+1 < n && toks[i+1].Kind == TokIdent {
			// Skip `where T : class`
			if i > 0 && toks[i-1].Kind == TokPunct && toks[i-1].Val == ":" {
				pendingAttrs = nil
				continue
			}
			className := toks[i+1].Val
			classLine := toks[i+1].Line
			j := i + 2

			// Skip generic args
			if j < n && toks[j].Kind == TokPunct && toks[j].Val == "<" {
				if end := matchBalanced(toks, j, "<", ">"); end > 0 {
					j = end + 1
				}
			}

			// Collect base types
			var baseTypes []string
			if j < n && toks[j].Kind == TokPunct && toks[j].Val == ":" {
				j++
				for j < n && !(toks[j].Kind == TokPunct && toks[j].Val == "{") {
					if toks[j].Kind == TokIdent {
						baseTypes = append(baseTypes, toks[j].Val)
					}
					j++
				}
			}

			if j < n && toks[j].Kind == TokPunct && toks[j].Val == "{" {
				closeBrace := matchBalanced(toks, j, "{", "}")
				if closeBrace > j {
					if isControllerClass(className, baseTypes, pendingAttrs) {
						eps := extractControllerActions(f, className, classLine, pendingAttrs, toks[j+1:closeBrace], resolver)
						endpoints = append(endpoints, eps...)
					}
					i = closeBrace
				}
			}
			pendingAttrs = nil
		}
	}
	return endpoints, diags
}

func isControllerClass(className string, baseTypes []string, attrs []Attribute) bool {
	for _, a := range attrs {
		switch strings.ToLower(a.Name) {
		case "apicontroller", "controller":
			return true
		}
	}
	for _, b := range baseTypes {
		if b == "ControllerBase" || b == "Controller" {
			return true
		}
	}
	return strings.HasSuffix(className, "Controller") && hasAttr(attrs, "route")
}

func extractControllerActions(
	f CSFile,
	className string,
	classLine int,
	classAttrs []Attribute,
	bodyToks []Token,
	resolver *TypeResolver,
) []irbuilder.EndpointSpec {
	controllerSlug := irbuilder.ToKebab(strings.TrimSuffix(className, "Controller"))
	if controllerSlug == "" {
		controllerSlug = "default"
	}

	classRoute := ""
	classAuth := hasAttr(classAttrs, "authorize") && !hasAttr(classAttrs, "allowanonymous")
	classDeprecated := hasAttr(classAttrs, "obsolete")
	classTag := ""

	for _, a := range classAttrs {
		switch strings.ToLower(a.Name) {
		case "route":
			if len(a.PosArgs) > 0 {
				classRoute = substituteControllerToken(a.PosArgs[0], controllerSlug)
			}
		case "tags":
			if len(a.PosArgs) > 0 {
				classTag = a.PosArgs[0]
			}
		}
	}
	_ = classLine

	var endpoints []irbuilder.EndpointSpec
	n := len(bodyToks)
	var mAttrs []Attribute

	for i := 0; i < n; i++ {
		if bodyToks[i].Kind == TokPunct && bodyToks[i].Val == "[" {
			if end := matchBalanced(bodyToks, i, "[", "]"); end > i {
				mAttrs = append(mAttrs, parseAttributeGroup(bodyToks[i+1:end], bodyToks[i].Line)...)
				i = end
				continue
			}
		}
		if bodyToks[i].Kind == TokPunct && bodyToks[i].Val == "{" {
			if end := matchBalanced(bodyToks, i, "{", "}"); end > i {
				i = end
			}
			mAttrs = nil
			continue
		}
		if bodyToks[i].Kind == TokPunct && bodyToks[i].Val == ";" {
			mAttrs = nil
			continue
		}

		// Detect method signature: `... MethodName ( params )` followed by `{` or `=>` (skip constructors where name == className)
		if bodyToks[i].Kind == TokPunct && bodyToks[i].Val == "(" && i > 0 && bodyToks[i-1].Kind == TokIdent {
			methodName := bodyToks[i-1].Val
			methodLine := bodyToks[i-1].Line
			closeParen := matchBalanced(bodyToks, i, "(", ")")
			if closeParen > i {
				// Skip constructor or attribute-like calls
				if methodName != className {
					// Check that after `)` (skipping `where ...`), there's `{` or `=>`
					k := closeParen + 1
					isMethodBody := false
					for k < n {
						if bodyToks[k].Kind == TokPunct && (bodyToks[k].Val == "{" || bodyToks[k].Val == "=>") {
							isMethodBody = true
							break
						}
						if bodyToks[k].Kind == TokPunct && bodyToks[k].Val == ";" {
							break
						}
						k++
					}
					if isMethodBody {
						eps := buildControllerActionEndpoints(f, controllerSlug, classRoute, classTag, classAuth, classDeprecated, methodName, methodLine, mAttrs, bodyToks[i+1:closeParen], resolver)
						endpoints = append(endpoints, eps...)
						if bodyToks[k].Val == "{" {
							if end := matchBalanced(bodyToks, k, "{", "}"); end > k {
								i = end
							}
						} else {
							for k < n && !(bodyToks[k].Kind == TokPunct && bodyToks[k].Val == ";") {
								k++
							}
							i = k
						}
						mAttrs = nil
						continue
					}
				}
				i = closeParen
			}
			mAttrs = nil
		}
	}
	return endpoints
}

type routeBinding struct {
	method   shared.HTTPMethod
	template string
	name     string
}

func buildControllerActionEndpoints(
	f CSFile,
	controllerSlug, classRoute, classTag string,
	classAuth, classDeprecated bool,
	methodName string,
	methodLine int,
	attrs []Attribute,
	paramToks []Token,
	resolver *TypeResolver,
) []irbuilder.EndpointSpec {
	var routes []routeBinding
	var routeOnlyTemplates []string

	requiresAuth := classAuth
	if hasAttr(attrs, "authorize") {
		requiresAuth = true
	}
	if hasAttr(attrs, "allowanonymous") {
		requiresAuth = false
	}
	deprecated := classDeprecated || hasAttr(attrs, "obsolete")

	summary := ""
	description := ""
	opHint := ""
	group := classTag
	if group == "" {
		group = controllerSlug
	}

	for _, a := range attrs {
		lower := strings.ToLower(a.Name)
		switch lower {
		case "httpget":
			routes = append(routes, routeBinding{method: shared.MethodGet, template: firstPosArg(a), name: a.NamedArg["Name"]})
		case "httppost":
			routes = append(routes, routeBinding{method: shared.MethodPost, template: firstPosArg(a), name: a.NamedArg["Name"]})
		case "httpput":
			routes = append(routes, routeBinding{method: shared.MethodPut, template: firstPosArg(a), name: a.NamedArg["Name"]})
		case "httppatch":
			routes = append(routes, routeBinding{method: shared.MethodPatch, template: firstPosArg(a), name: a.NamedArg["Name"]})
		case "httpdelete":
			routes = append(routes, routeBinding{method: shared.MethodDelete, template: firstPosArg(a), name: a.NamedArg["Name"]})
		case "httphead":
			routes = append(routes, routeBinding{method: shared.MethodHead, template: firstPosArg(a), name: a.NamedArg["Name"]})
		case "httpoptions":
			routes = append(routes, routeBinding{method: shared.MethodOptions, template: firstPosArg(a), name: a.NamedArg["Name"]})
		case "acceptverbs":
			for _, arg := range a.PosArgs {
				if m, ok := irbuilder.HTTPMethodFromName(arg); ok {
					routes = append(routes, routeBinding{method: m, template: a.NamedArg["Route"], name: a.NamedArg["Name"]})
				}
			}
		case "route":
			if t := firstPosArg(a); t != "" {
				routeOnlyTemplates = append(routeOnlyTemplates, t)
			}
		case "endpointsummary":
			if s := firstPosArg(a); s != "" {
				summary = s
			}
		case "endpointdescription":
			if d := firstPosArg(a); d != "" {
				description = d
			}
		case "swaggeroperation":
			if s := a.NamedArg["Summary"]; s != "" {
				summary = s
			}
			if d := a.NamedArg["Description"]; d != "" {
				description = d
			}
			if op := a.NamedArg["OperationId"]; op != "" {
				opHint = op
			}
		case "tags":
			if t := firstPosArg(a); t != "" {
				group = t
			}
		}
	}

	if len(routes) == 0 {
		return nil
	}

	xmlDesc := f.Lexed.SummaryBefore(methodLine)
	descSource := shared.DescriptionSynthesized
	if description != "" {
		descSource = shared.DescriptionSpec
	} else if xmlDesc != "" {
		description = xmlDesc
		descSource = shared.DescriptionJSDoc
	} else if summary != "" {
		description = summary
		descSource = shared.DescriptionSpec
	}

	var endpoints []irbuilder.EndpointSpec
	for _, rb := range routes {
		tpl := rb.template
		if tpl == "" && len(routeOnlyTemplates) > 0 {
			tpl = routeOnlyTemplates[0]
		}
		tpl = substituteControllerToken(tpl, controllerSlug)
		fullPath := joinASPNetRoute(classRoute, tpl)
		normPath := irbuilder.NormalizeRoutePath(fullPath)
		placeholders := map[string]bool{}
		for _, ph := range irbuilder.ExtractPathPlaceholders(normPath) {
			placeholders[strings.ToLower(ph)] = true
		}

		params, bodySchema, bodyReq, contentType := parseActionParameters(paramToks, rb.method, placeholders, resolver)

		hint := opHint
		if hint == "" {
			hint = rb.name
		}
		if hint == "" {
			hint = methodName
		}

		endpoints = append(endpoints, irbuilder.EndpointSpec{
			Method:             rb.method,
			Path:               normPath,
			Group:              group,
			OperationHint:      hint,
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
	return endpoints
}

func parseActionParameters(
	paramToks []Token,
	method shared.HTTPMethod,
	pathPlaceholders map[string]bool,
	resolver *TypeResolver,
) (params []irbuilder.ParamSpec, bodySchema *shared.SchemaNode, bodyRequired bool, contentType string) {
	parts := splitTopLevelComma(paramToks)
	for _, part := range parts {
		if len(part) == 0 {
			continue
		}
		attrs, rest := consumeLeadingAttributes(part)
		// Strip optional `this` or `params`
		if len(rest) > 0 && rest[0].Kind == TokIdent && (rest[0].Val == "this" || rest[0].Val == "params") {
			rest = rest[1:]
		}
		hasDefault := false
		typeAndName := rest
		for idx, t := range rest {
			if t.Kind == TokPunct && t.Val == "=" {
				hasDefault = true
				typeAndName = rest[:idx]
				break
			}
		}
		if len(typeAndName) < 2 {
			continue
		}
		pName := typeAndName[len(typeAndName)-1].Val
		typeExpr, nullable := joinTypeExpr(typeAndName[:len(typeAndName)-1])
		if typeExpr == "" || IsFrameworkInjectedType(typeExpr) {
			continue
		}

		if hasAttr(attrs, "fromservices") {
			continue
		}

		schema := resolver.ResolveType(typeExpr)
		required := !nullable && !hasDefault

		// Check explicit binding attributes
		bound := false
		for _, a := range attrs {
			switch strings.ToLower(a.Name) {
			case "fromroute":
				wire := firstNonEmpty(a.NamedArg["Name"], firstPosArg(a), pName)
				params = append(params, irbuilder.ParamSpec{
					WireName: wire,
					ArgName:  wire,
					In:       shared.ParamInPath,
					Required: true,
					Schema:   schema,
				})
				bound = true
			case "fromquery":
				wire := firstNonEmpty(a.NamedArg["Name"], firstPosArg(a), pName)
				params = append(params, irbuilder.ParamSpec{
					WireName: wire,
					ArgName:  wire,
					In:       shared.ParamInQuery,
					Required: required,
					Schema:   schema,
				})
				bound = true
			case "fromheader":
				wire := firstNonEmpty(a.NamedArg["Name"], firstPosArg(a), pName)
				params = append(params, irbuilder.ParamSpec{
					WireName: wire,
					ArgName:  irbuilder.ToSnake(wire),
					In:       shared.ParamInHeader,
					Required: required,
					Schema:   schema,
				})
				bound = true
			case "frombody":
				bodySchema = schema
				bodyRequired = required
				contentType = shared.ContentTypeJSON
				bound = true
			case "fromform":
				bodySchema = schema
				bodyRequired = required
				contentType = shared.ContentTypeFormURLEncoded
				bound = true
			}
		}
		if bound {
			continue
		}

		// [ApiController] implicit binding inference
		if pathPlaceholders[strings.ToLower(pName)] {
			params = append(params, irbuilder.ParamSpec{
				WireName: pName,
				ArgName:  pName,
				In:       shared.ParamInPath,
				Required: true,
				Schema:   schema,
			})
			continue
		}

		isWriteMethod := method == shared.MethodPost || method == shared.MethodPut || method == shared.MethodPatch
		if isWriteMethod && !IsPrimitiveType(typeExpr) {
			bodySchema = schema
			bodyRequired = required
			contentType = shared.ContentTypeJSON
			continue
		}

		params = append(params, irbuilder.ParamSpec{
			WireName: pName,
			ArgName:  pName,
			In:       shared.ParamInQuery,
			Required: required,
			Schema:   schema,
		})
	}
	return params, bodySchema, bodyRequired, contentType
}

func substituteControllerToken(tpl, controllerSlug string) string {
	if tpl == "" {
		return ""
	}
	repl := strings.NewReplacer(
		"[controller]", controllerSlug,
		"[Controller]", controllerSlug,
	)
	return repl.Replace(tpl)
}

func joinASPNetRoute(classRoute, methodRoute string) string {
	if strings.HasPrefix(methodRoute, "~/") {
		return strings.TrimPrefix(methodRoute, "~")
	}
	if strings.HasPrefix(methodRoute, "/") {
		return methodRoute
	}
	if strings.HasPrefix(classRoute, "~/") {
		classRoute = strings.TrimPrefix(classRoute, "~")
	}
	return classRoute + "/" + methodRoute
}

func hasAttr(attrs []Attribute, name string) bool {
	for _, a := range attrs {
		if strings.EqualFold(a.Name, name) {
			return true
		}
	}
	return false
}

func firstPosArg(a Attribute) string {
	if len(a.PosArgs) > 0 {
		return a.PosArgs[0]
	}
	return ""
}
