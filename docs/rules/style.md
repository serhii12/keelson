# Code style rules

Comments and the Go anti-slop analyzers.

## Comments

- Write a comment only when the code cannot say it. Say why, not what.
- Do not repeat the code in a comment.
- Give each interface and each exported name one short doc sentence. These are the map for humans.
- Put almost no comments in implementations. Agents read the code.
- Keep each comment short. If a comment needs a paragraph, make the code simpler.
- Do not put rule numbers, ticket ids or other repo names in code or tests.

Enforcer: the revive `exported` rule in `.golangci.yml` fails on an exported name without a doc comment. Everything else: review only.

## Go anti-slop

Use named types. Do not use `any` to avoid a decision about a type. The analyzers in `tools/antislop` ban these:

- `anyparam`: a parameter typed `any` or `interface{}`. Use a named type, an interface with the necessary methods, or a type parameter.
- `anyresult`: a result typed `any`. Return a named type.
- `anyalias`: `type X = any`, `type X any` and `type X interface{}`.
- `anymap`: `map[K]any`. Use a struct or a named value type.
- `anyswitch`: a type switch or a type assertion on an `any` parameter.
- `chainassert`: `x.(A).(B)`, and `any(x).(T)` when `x` has a concrete type.
- `widenassert`: `var v any = user` and then `v.(User)`.
- `anywiden`: a value of a known type that goes into an `any` variable.
- `loopcopy`: `acc = append(slices.Clone(acc), x)` in a loop.
- `monkeypatch`: a test that sets a package-level func or interface variable. Give the dependency as a parameter or an interface.
- `shapename`: a type word in a name, for example `userMap`, `idSlice`, `IUser`, `UserStruct` or `ServerImpl`.

The analyzers allow `any` in a signature that an imported package sets, for example a `slog` or OpenTelemetry interface. If an external signature forces `any` in a different way, put this directive on the line above the finding or at the end of the line:

```go
//antislop:allow anyparam the JSON encoder owns this boundary
```

Give one rule or a comma-separated list of rules, and then a reason. A directive without a reason is a finding.

Enforcers: `make lint` and the CI `antislop` job run `bin/antislop ./...` and fail on a finding. forbidigo bans `reflect.Value.Call`, `Method`, `MethodByName`, `FieldByName`, `FieldByIndex` and `MapIndex`.
