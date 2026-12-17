package aspnet

import (
	"strings"

	"github.com/alejandro-technology/mcp-anything/internal/discovery/infrastructure/frameworks/irbuilder"
	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

type routeGroupInfo struct {
	prefix       string
	tag          string
	requiresAuth bool
}

func scanMinimalAPIs(files []CSFile, resolver *TypeResolver) []irbuilder.EndpointSpec {
	var endpoints []irbuilder.EndpointSpec
	for _, f := range files {
		if f.Lexed == nil {
			continue
		}
		endpoints = append(endpoints, scanMinimalFile(f, resolver)...)
	}
	return endpoints
}

func scanMinimalFile(f CSFile, resolver *TypeResolver) []irbuilder.EndpointSpec {
	toks := f.Lexed.Tokens
	n := len(toks)

	// Index local/static handler method parameter lists in this file so
	// `app.MapGet("/orders", GetOrders)` can resolve parameter schemas.
	fileFuncs := indexFileFunctions(toks)

	groups := map[string]routeGroupInfo{}
	var endpoints []irbuilder.EndpointSpec

	for i := 0; i < n; i++ {
		// Look for `<receiver>.MapGroup("...")` assigned to `var <name> = ...`
		if toks[i].Kind == TokIdent && toks[i].Val == "MapGroup" && i >= 2 && toks[i-1].Kind == TokPunct && toks[i-1].Val == "." && toks[i-2].Kind == TokIdent {
			receiver := toks[i-2].Val
			if i+1 < n && toks[i+1].Kind == TokPunct && toks[i+1].Val == "(" {
				closeParen := matchBalanced(toks, i+1, "(", ")")
				if closeParen > i+1 {
					prefix := extractFirstString(toks[i+2 : closeParen])
					parent := groups[receiver]
					fullPrefix := irbuilder.NormalizeRoutePath(parent.prefix, prefix)
					info := routeGroupInfo{
						prefix:       fullPrefix,
						tag:          parent.tag,
						requiresAuth: parent.requiresAuth,
					}
					// Scan chained fluent calls until `;`
					stmtEnd := scanFluentMeta(toks, closeParen+1, &info.tag, &info.requiresAuth, nil, nil, nil)
					// Check if assigned to `var <groupVar> =` or `<type> <groupVar> =`
					if varName := findAssignedVarBefore(toks, i-2); varName != "" {
						groups[varName] = info
					}
					i = stmtEnd
					continue
				}
			}
		}

		// Look for `<receiver>.MapGet|MapPost|MapPut|MapPatch|MapDelete|MapMethods(...)`
		if toks[i].Kind == TokIdent && i >= 2 && toks[i-1].Kind == TokPunct && toks[i-1].Val == "." && toks[i-2].Kind == TokIdent {
			receiver := toks[i-2].Val
			mapName := toks[i].Val
			var methods []shared.HTTPMethod
			isMapMethods := false
			switch mapName {
			case "MapGet":
				methods = []shared.HTTPMethod{shared.MethodGet}
			case "MapPost":
				methods = []shared.HTTPMethod{shared.MethodPost}
			case "MapPut":
				methods = []shared.HTTPMethod{shared.MethodPut}
			case "MapPatch":
				methods = []shared.HTTPMethod{shared.MethodPatch}
			case "MapDelete":
				methods = []shared.HTTPMethod{shared.MethodDelete}
			case "MapMethods":
				isMapMethods = true
			default:
				continue
			}

			if i+1 >= n || !(toks[i+1].Kind == TokPunct && toks[i+1].Val == "(") {
				continue
			}
			closeParen := matchBalanced(toks, i+1, "(", ")")
			if closeParen <= i+1 {
				continue
			}

			args := splitTopLevelComma(toks[i+2 : closeParen])
			if len(args) < 2 {
				continue
			}

			routeTpl := extractFirstString(args[0])
			var handlerToks []Token
			if isMapMethods {
				if len(args) < 3 {
					continue
				}
				for _, t := range args[1] {
					if t.Kind == TokString || t.Kind == TokIdent {
						if m, ok := irbuilder.HTTPMethodFromName(t.Val); ok {
							methods = append(methods, m)
						}
					}
				}
				handlerToks = args[2]
			} else {
				handlerToks = args[1]
			}

			if len(methods) == 0 || routeTpl == "" {
				continue
			}

			grp := groups[receiver]
			tag := grp.tag
			requiresAuth := grp.requiresAuth
			var opName, summary, description string
			stmtEnd := scanFluentMeta(toks, closeParen+1, &tag, &requiresAuth, &opName, &summary, &description)

			line := toks[i].Line
			xmlDesc := f.Lexed.SummaryBefore(line)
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

			fullPath := irbuilder.NormalizeRoutePath(grp.prefix, routeTpl)
			placeholders := map[string]bool{}
			for _, ph := range irbuilder.ExtractPathPlaceholders(fullPath) {
				placeholders[strings.ToLower(ph)] = true
			}

			handlerParams, handlerHint := extractHandlerParams(handlerToks, fileFuncs)
			if opName == "" {
				opName = handlerHint
			}

			for _, m := range methods {
				params, bodySchema, bodyReq, contentType := parseActionParameters(handlerParams, m, placeholders, resolver)
				endpoints = append(endpoints, irbuilder.EndpointSpec{
					Method:             m,
					Path:               fullPath,
					Group:              tag,
					OperationHint:      opName,
					Summary:            summary,
					Description:        description,
					DescriptionSource:  descSource,
					Params:             params,
					BodySchema:         bodySchema,
					BodyRequired:       bodyReq,
					ContentType:        contentType,
					RequiresBearerAuth: requiresAuth,
					RelFile:            f.RelPath,
					Line:               line,
				})
			}

			i = stmtEnd
		}
	}
	return endpoints
}

func scanFluentMeta(toks []Token, start int, tag *string, requiresAuth *bool, opName, summary, description *string) int {
	i := start
	n := len(toks)
	for i < n {
		if toks[i].Kind == TokPunct && toks[i].Val == ";" {
			return i
		}
		if toks[i].Kind == TokPunct && toks[i].Val == "." && i+1 < n && toks[i+1].Kind == TokIdent {
			method := toks[i+1].Val
			if i+2 < n && toks[i+2].Kind == TokPunct && toks[i+2].Val == "(" {
				end := matchBalanced(toks, i+2, "(", ")")
				if end > i+2 {
					inner := toks[i+3 : end]
					val := extractFirstString(inner)
					switch method {
					case "WithTags":
						if tag != nil && val != "" {
							*tag = val
						}
					case "WithName":
						if opName != nil && val != "" {
							*opName = val
						}
					case "WithSummary":
						if summary != nil && val != "" {
							*summary = val
						}
					case "WithDescription":
						if description != nil && val != "" {
							*description = val
						}
					case "RequireAuthorization":
						if requiresAuth != nil {
							*requiresAuth = true
						}
					case "AllowAnonymous":
						if requiresAuth != nil {
							*requiresAuth = false
						}
					}
					i = end + 1
					continue
				}
			}
		}
		i++
	}
	return n - 1
}

func findAssignedVarBefore(toks []Token, receiverIdx int) string {
	if receiverIdx >= 2 && toks[receiverIdx-1].Kind == TokPunct && toks[receiverIdx-1].Val == "=" && toks[receiverIdx-2].Kind == TokIdent {
		return toks[receiverIdx-2].Val
	}
	return ""
}

func extractFirstString(toks []Token) string {
	for _, t := range toks {
		if t.Kind == TokString {
			return t.Val
		}
	}
	return ""
}

func extractHandlerParams(handlerToks []Token, fileFuncs map[string][]Token) ([]Token, string) {
	// Skip optional `async`
	if len(handlerToks) > 0 && handlerToks[0].Kind == TokIdent && handlerToks[0].Val == "async" {
		handlerToks = handlerToks[1:]
	}
	// Inline lambda: `(params) => ...`
	if len(handlerToks) >= 2 && handlerToks[0].Kind == TokPunct && handlerToks[0].Val == "(" {
		if closeIdx := matchBalanced(handlerToks, 0, "(", ")"); closeIdx > 0 {
			return handlerToks[1:closeIdx], ""
		}
	}
	// Method reference: `GetOrders` or `Handlers.GetOrders`
	for i := len(handlerToks) - 1; i >= 0; i-- {
		if handlerToks[i].Kind == TokIdent {
			name := handlerToks[i].Val
			if pToks, ok := fileFuncs[name]; ok {
				return pToks, name
			}
			return nil, name
		}
	}
	return nil, ""
}

func indexFileFunctions(toks []Token) map[string][]Token {
	out := map[string][]Token{}
	n := len(toks)
	for i := 0; i < n; i++ {
		if toks[i].Kind == TokPunct && toks[i].Val == "(" && i > 0 && toks[i-1].Kind == TokIdent {
			name := toks[i-1].Val
			closeIdx := matchBalanced(toks, i, "(", ")")
			if closeIdx > i && closeIdx+1 < n && toks[closeIdx+1].Kind == TokPunct &&
				(toks[closeIdx+1].Val == "{" || toks[closeIdx+1].Val == "=>") {
				if _, exists := out[name]; !exists {
					out[name] = toks[i+1 : closeIdx]
				}
			}
		}
	}
	return out
}
