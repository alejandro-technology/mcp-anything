package main

import (
	"fmt"
	"strings"

	shared "github.com/alejandro-technology/mcp-anything/internal/shared/domain"
)

// stringSliceFlag permite repetir un flag (p. ej. --include a --include b) o
// pasar listas separadas por comas (--include a,b).
type stringSliceFlag []string

func (f *stringSliceFlag) String() string {
	return strings.Join(*f, ",")
}

func (f *stringSliceFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

// headerFlag parsea cabeceras HTTP repetibles con formato "Key: Value".
type headerFlag map[string]string

func (h *headerFlag) String() string {
	if len(*h) == 0 {
		return ""
	}
	parts := make([]string, 0, len(*h))
	for k, v := range *h {
		parts = append(parts, k+": "+v)
	}
	return strings.Join(parts, ", ")
}

func (h *headerFlag) Set(raw string) error {
	idx := strings.IndexByte(raw, ':')
	if idx <= 0 {
		return fmt.Errorf("header %q inválido (se esperaba \"Nombre: Valor\")", raw)
	}
	key := strings.TrimSpace(raw[:idx])
	val := strings.TrimSpace(raw[idx+1:])
	if key == "" || !shared.HeaderTokenPattern.MatchString(key) {
		return fmt.Errorf("nombre de header HTTP inválido: %q", key)
	}
	if *h == nil {
		*h = map[string]string{}
	}
	(*h)[key] = val
	return nil
}

// reorderFlagsFirst mueve los flags delante de argumentos posicionales para
// soportar invocaciones naturales como `mcp-anything verify ./mi-mcp --json`.
// Respeta el separador `--` y los flags que consumen un valor siguiente.
func reorderFlagsFirst(args []string, valueFlags map[string]bool) []string {
	var flags []string
	var positionals []string

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") {
				name := strings.TrimLeft(arg, "-")
				if valueFlags[name] && i+1 < len(args) {
					i++
					flags = append(flags, args[i])
				}
			}
			continue
		}
		positionals = append(positionals, arg)
	}
	return append(flags, positionals...)
}
