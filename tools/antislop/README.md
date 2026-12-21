# antislop

antislop is a set of Go analyzers. They port the rules of [dmmulroy/anti-slop](https://github.com/dmmulroy/anti-slop) from TypeScript to Go. The port uses upstream commit `63dbb09`.

This module is separate from the app module. This keeps `golang.org/x/tools` out of the app's `go.mod`.

## Rule mapping

Upstream rule files are in `src/rules/` of the upstream repository.

| Upstream rule | Go meaning | Go check |
|---|---|---|
| `no-unknown-parameters.ts`, `no-object-parameters.ts` | A parameter typed `any` or `interface{}` | `anyparam` |
| `no-unknown-returns.ts` | A result typed `any` | `anyresult` |
| `no-unknown-type-aliases.ts` | `type X = any`, `type X any`, `type X interface{}` | `anyalias` |
| `no-unsafe-dictionary-type.ts` | `map[K]any` outside a type parameter constraint | `anymap` |
| `no-runtime-typeof.ts` | A type switch or type assertion on an `any` parameter | `anyswitch` |
| `no-chained-type-assertions.ts` | `x.(A).(B)`, and `any(x).(T)` when `x` has a concrete type | `chainassert` |
| `no-widen-then-assert.ts` | `var v any = user` and then `v.(User)` | `widenassert` |
| `no-known-value-widening.ts` | `var v any = user`, or `v = user` when `v` is `any` | `anywiden` |
| `no-reduce-accumulator-copy.ts`, `oxc/no-accumulating-spread` | `acc = append(slices.Clone(acc), x)` in a loop | `loopcopy` |
| `no-module-mocking.ts` | A test that sets a package-level func or interface variable | `monkeypatch`, plus `depguard` |
| `no-shape-in-symbol-names.ts` | `shape` in a name, `userMap`, `idSlice`, `nodePtr`, `IUser`, `UserStruct`, `ReaderInterface`, `ServerImpl` | `shapename` |
| `no-reflect-apply.ts` | `reflect.Value.Call`, `CallSlice`, `Method`, `MethodByName` | `forbidigo` |
| `no-reflect-get.ts` | `reflect.Value.FieldByName`, `FieldByNameFunc`, `FieldByIndex`, `MapIndex` | `forbidigo` |
| `require-safety-comment-for-type-assertion.ts` | A single-value type assertion that can panic | `errcheck` with `check-type-assertions: true` (on). The escape is `//nolint:errcheck // <invariant>`, which `nolintlint` checks (on). |
| `require-readable-spacing.ts` | Blank lines between declarations and around blocks | `gofumpt` (on) for top-level declarations. `wsl_v5` and `nlreturn` for blocks (off). |
| `no-array-filter-map.ts` | Does not apply. Go has no eager `filter` and `map` chains. One `for` loop does both. | none |
| `no-conditional-empty-object-spread.ts` | Does not apply. Go has no object spread. | none |
| `effect/rules/*.ts` (5 rules) | Does not apply. The rules are for the Effect TypeScript library. | none |

## What each analyzer allows

- `anyparam`: variadic `...any`, type parameters, function literals, and a signature that an imported package sets. An imported package sets a signature with an interface method, a func type, a func-typed field or a callback parameter. `Scan(any) error` is also allowed.
- `anyresult`: the same exceptions as `anyparam`.
- `anyswitch`: values from other packages, such as `ctx.Value(k)` and `recover()`. Function literal parameters. Signatures that an imported package sets. Assertions to a type parameter.
- `chainassert` and `widenassert`: types that contain a type parameter. Generic code has no other way to reach such a type.
- `anywiden`: `nil`, interface values, type parameters, and struct fields.
- `loopcopy`: copies of a variable that the loop body declares, and copies outside a loop.
- `monkeypatch`: variables that a test file declares, and variables that are not func or interface typed.
- `shapename`: a type word that does not match the type. For example, `heatMap` of type `string` is allowed.

## Escape hatch

Put the directive on the line above the finding, or at the end of the same line:

```go
//antislop:allow anyparam the JSON encoder owns this boundary
func Encode(v any) error {
```

You can give more than one rule: `//antislop:allow anyparam,anyswitch <reason>`. A directive without a reason is a finding.

## Run

Run as a vet tool:

```sh
go -C tools/antislop build -o "$PWD/bin/antislop" ./cmd/antislop
go vet -vettool="$PWD/bin/antislop" ./...
```

Run standalone. Use `-<name>=false` to turn off one analyzer:

```sh
bin/antislop ./...
bin/antislop -anymap=false ./...
```

Run the tests:

```sh
go -C tools/antislop test ./...
```

## Makefile target

`make antislop` builds `bin/antislop` and runs it on the app module. `make lint` runs it after golangci-lint.

## golangci-lint v2 module plugin

The `plugin` package registers the plugin `antislop`. Put this in `.custom-gcl.yml` at the repository root:

```yaml
version: v2.16.0
name: golangci-lint-antislop
destination: ./bin
plugins:
  - module: github.com/serhii12/keelson/tools/antislop
    import: github.com/serhii12/keelson/tools/antislop/plugin
    path: ./tools/antislop
```

The stock golangci-lint stops with `plugin "antislop" not found` when a config names the plugin. So the plugin settings go in their own file, `.golangci.antislop.yml`, and the main `.golangci.yml` stays usable by the stock binary:

```yaml
version: "2"
linters:
  default: none
  enable:
    - antislop
  settings:
    custom:
      antislop:
        type: module
        description: Go port of the dmmulroy/anti-slop rules
        original-url: github.com/dmmulroy/anti-slop
```

Build the binary with `golangci-lint custom`. Then run `bin/golangci-lint-antislop run -c .golangci.antislop.yml`. `make lint-plugin` does both. CI runs the multichecker instead, so CI needs no custom binary.

## Settings for the linters that golangci-lint has

Add these to `.golangci.yml`:

```yaml
linters:
  settings:
    forbidigo:
      analyze-types: true
      forbid:
        - pattern: ^reflect\.Value\.(Call|CallSlice|Method|MethodByName)$
          msg: call the typed function or method directly
        - pattern: ^reflect\.Value\.(FieldByName|FieldByNameFunc|FieldByIndex|MapIndex)$
          msg: read the typed field or map entry, or parse the input into a named type first
    depguard:
      rules:
        banned:
          deny:
            - pkg: github.com/golang/mock
              desc: replace dependencies through a parameter or an interface
            - pkg: go.uber.org/mock
              desc: replace dependencies through a parameter or an interface
            - pkg: github.com/vektra/mockery
              desc: replace dependencies through a parameter or an interface
            - pkg: github.com/agiledragon/gomonkey
              desc: do not patch functions at run time
            - pkg: bou.ke/monkey
              desc: do not patch functions at run time
```
