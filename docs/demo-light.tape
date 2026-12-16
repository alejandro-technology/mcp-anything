# Hero demo for the README (light theme).
# Requirements: vhs (https://github.com/charmbracelet/vhs) and mcp-anything on PATH.
# Run from the repository root:  vhs docs/demo.tape
# Light variant:                 vhs docs/demo-light.tape

Output docs/assets/demo-light.gif

Require mcp-anything

Set Shell "bash"
Set Theme "Catppuccin Latte"
Set FontSize 18
Set Width 1200
Set Height 680
Set Padding 24
Set TypingSpeed 40ms
Set PlaybackSpeed 1.0

Hide
Type "rm -rf /tmp/users-mcp && clear" Enter
Show

Type "# A NestJS API with no Swagger setup at all" Sleep 400ms Enter
Sleep 600ms
Type "ls testdata/nestjs/01-basic-crud/src/users" Sleep 300ms Enter
Sleep 1.5s

Type "mcp-anything generate --local testdata/nestjs/01-basic-crud --out /tmp/users-mcp" Sleep 300ms Enter
Sleep 3s

Type "find /tmp/users-mcp/src/modules -type f" Sleep 300ms Enter
Sleep 2.5s

Type "mcp-anything verify /tmp/users-mcp" Sleep 300ms Enter
# verify runs tsc + live stdio / HTTP handshakes (~5s); raise if your machine is slower.
Sleep 12s

Sleep 3s
