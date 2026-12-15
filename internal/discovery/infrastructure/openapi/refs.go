package openapi

import (
	"net/url"
	"strings"
)

// refResolver resuelve `$ref` de tipo JSON Pointer local (#/...) sobre el
// documento raíz y detecta ciclos mediante la pila de refs visitadas.
//
// Los `$ref` externos (otra URL u otro archivo) no se descargan nunca: discovery
// debe ser offline y determinista, así que el llamante los degrada a `any`.
type refResolver struct {
	doc   map[string]any
	stack []string
	inSet map[string]bool
}

func newRefResolver(doc map[string]any) *refResolver {
	return &refResolver{doc: doc, inSet: map[string]bool{}}
}

// isLocal indica que el `$ref` apunta dentro del mismo documento.
func isLocalRef(ref string) bool {
	r := strings.TrimSpace(ref)
	return r == "#" || strings.HasPrefix(r, "#/") || strings.HasPrefix(r, "#%2F")
}

// lookup devuelve el valor apuntado por un JSON Pointer local.
func (r *refResolver) lookup(ref string) (any, bool) {
	pointer := strings.TrimSpace(ref)
	pointer = strings.TrimPrefix(pointer, "#")
	if pointer == "" {
		return r.doc, true
	}
	return resolvePointer(r.doc, pointer)
}

// resolvePointer recorre "components/schemas/Pet" aplicando el unescaping de
// RFC 6901 (~1 -> "/", ~0 -> "~") sobre cada token.
func resolvePointer(doc map[string]any, pointer string) (any, bool) {
	pointer = strings.TrimPrefix(pointer, "/")
	if pointer == "" {
		return doc, true
	}

	var current any = doc
	for _, token := range strings.Split(pointer, "/") {
		key := unescapeToken(token)

		if m, ok := asMap(current); ok {
			v, found := m[key]
			if !found {
				return nil, false
			}
			current = v
			continue
		}
		// Índices de arreglo (p. ej. #/paths/~1pets/get/responses/200/content).
		if list, ok := asSlice(current); ok {
			i, okInt := toInt(key)
			if !okInt || i < 0 || i >= len(list) {
				return nil, false
			}
			current = list[i]
			continue
		}
		return nil, false
	}
	return current, true
}

// unescapeToken aplica RFC 6901: primero ~1 y después ~0, para que "~01" se
// interprete como "~" y no como "/".
// urlQueryUnescape decodifica %xx solo cuando aparecen en el token.
func urlQueryUnescape(s string) (string, error) {
	if !strings.Contains(s, "%") {
		return s, nil
	}
	return url.PathUnescape(s)
}

func unescapeToken(token string) string {
	token = strings.ReplaceAll(token, "~1", "/")
	token = strings.ReplaceAll(token, "~0", "~")
	// %xx en punteros de URL (algunos generadores los emiten escapados).
	if decoded, err := urlQueryUnescape(token); err == nil {
		token = decoded
	}
	return token
}

// push marca ref como en curso; devuelve false si ya estaba en la pila (ciclo).
func (r *refResolver) push(ref string) bool {
	if r.inSet[ref] {
		return false
	}
	r.inSet[ref] = true
	r.stack = append(r.stack, ref)
	return true
}

// pop retira ref de la pila de visita.
func (r *refResolver) pop(ref string) {
	if !r.inSet[ref] {
		return
	}
	delete(r.inSet, ref)
	for i := len(r.stack) - 1; i >= 0; i-- {
		if r.stack[i] == ref {
			r.stack = append(r.stack[:i], r.stack[i+1:]...)
			break
		}
	}
}

// path describe la cadena de refs activa, útil para los mensajes de diagnóstico.
func (r *refResolver) path() string {
	if len(r.stack) == 0 {
		return ""
	}
	return strings.Join(r.stack, " -> ")
}
