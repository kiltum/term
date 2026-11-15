# 0003. TOML configuration with a native keybinding engine

- Status: accepted
- Date: 2026-11-14

## Context

Users need typed settings for fonts, themes, profiles and keybindings. Formats
carried different trade-offs: TOML (typed, commented, strict), YAML (familiar,
weaker typing), JSON (tooling-friendly, no comments) and Lua (scriptable, but an
embedded runtime).

## Decision

Use TOML decoded into a typed struct with explicit defaults and validation.
Keybindings are data:

```toml
[keybindings]
"cmd+t" = "new-tab"          # v2
"ctrl+shift+c" = "copy"
```

Chords are parsed by our own engine (`ctrl+shift+c`, `alt+left`, sequences for
v2), dispatched by `internal/input`, and overridable per profile. No scripting in
v1.

## Consequences

- Strict decoding catches typos and bad types; errors can point at keys.
- Comments and trailing commas make user-edited files pleasant.
- Some advanced dynamic behavior (conditional keymaps, computed themes) is not
  possible without Lua; if that demand appears, a scripting layer can be added
  above the resolved config without changing the file format.
- We own chord parsing and conflict detection, which is a small, testable
  component.

## Alternatives considered

- **YAML:** familiar, but implicit typing and ambiguous booleans make terminal
  configuration error-prone.
- **JSON:** no comments and verbose for hand-edited files.
- **Lua:** most powerful, but adds an embedding dependency, sandboxing questions
  and a much larger documentation surface for v1.
