import babel from "@rolldown/plugin-babel";
import stylex from "@stylexjs/unplugin/vite";
import { tanstackRouter } from "@tanstack/router-plugin/vite";
import react, { reactCompilerPreset } from "@vitejs/plugin-react";
import { defineConfig, type Plugin } from "vite-plus";

const AGENT_DIRECTORIES = [".agent/**", ".agents/**", ".claude/**", ".codex/**", ".cursor/**"];

const GENERATED = [
  "**/node_modules/**",
  "dist/**",
  "playwright-report/**",
  "test-results/**",
  "**/routeTree.gen.ts",
  "**/schema.d.ts",
  "tools/oxlint/anti-slop/**",
  ".pnpmfile.cjs",
];

const GO_APP = "http://127.0.0.1:3000";

// go:embed needs dist/ to exist before the first build, so git tracks dist/.gitkeep.
const keepGitkeep = (): Plugin => ({
  name: "keep-gitkeep",
  apply: "build",
  generateBundle() {
    this.emitFile({ type: "asset", fileName: ".gitkeep", source: "" });
  },
});

export default defineConfig(({ mode }) => ({
  plugins: [
    tanstackRouter({ target: "react", autoCodeSplitting: true }),
    // runtimeInjection off: all styles compile to one static CSS file, so the Go server's CSP
    // can stay style-src 'self' with no 'unsafe-inline'.
    stylex({ useCSSLayers: true, dev: mode === "development", runtimeInjection: false }),
    react(),
    babel({ presets: [reactCompilerPreset()] }),
    keepGitkeep(),
  ],
  server: {
    proxy: { "/api": GO_APP, "/auth": GO_APP },
  },
  build: {
    outDir: "dist",
  },
  test: {
    include: ["src/**/*.test.ts"],
    environment: "node",
  },

  lint: {
    ignorePatterns: [...AGENT_DIRECTORIES, ...GENERATED],
    plugins: ["typescript", "unicorn", "oxc", "import", "vitest", "react", "jsx-a11y"],
    categories: {
      correctness: "error",
      suspicious: "error",
      perf: "warn",
    },
    options: {
      typeAware: true,
      typeCheck: true,
    },
    jsPlugins: [{ name: "anti-slop", specifier: "./tools/oxlint/anti-slop/index.ts" }],
    rules: {
      "typescript/no-explicit-any": "error",
      "typescript/no-floating-promises": "error",
      "typescript/no-misused-promises": "error",
      "typescript/consistent-type-imports": "error",
      "typescript/switch-exhaustiveness-check": "error",
      "typescript/no-unsafe-assignment": "error",
      "typescript/no-unsafe-call": "error",
      "typescript/no-unsafe-member-access": "error",
      "typescript/no-unsafe-return": "error",
      "typescript/no-unsafe-argument": "error",
      "typescript/no-unnecessary-condition": "error",
      "typescript/strict-boolean-expressions": "error",
      "import/no-cycle": "error",
      "no-console": ["error", { allow: ["error"] }],

      "react/react-in-jsx-scope": "off",
      "react/rules-of-hooks": "error",
      "react/rule-suppression": "error",
      "import/no-unassigned-import": ["error", { allow: ["**/*.css"] }],

      "oxc/no-accumulating-spread": "error",
      "anti-slop/no-array-filter-map": "error",
      "anti-slop/no-reduce-accumulator-copy": "error",
      "anti-slop/no-chained-type-assertions": "error",
      "anti-slop/no-conditional-empty-object-spread": "error",
      "anti-slop/no-known-value-widening": "error",
      "anti-slop/no-module-mocking": "error",
      "anti-slop/no-object-parameters": "error",
      "anti-slop/no-reflect-apply": "error",
      "anti-slop/no-reflect-get": "error",
      "anti-slop/no-runtime-typeof": "error",
      "anti-slop/no-shape-in-symbol-names": "error",
      "anti-slop/no-unknown-parameters": "error",
      "anti-slop/no-unknown-returns": "error",
      "anti-slop/no-unknown-type-aliases": "error",
      "anti-slop/no-unsafe-dictionary-type": "error",
      "anti-slop/no-widen-then-assert": "error",
      "anti-slop/require-readable-spacing": "error",
      "anti-slop/require-safety-comment-for-type-assertion": "error",
    },
    overrides: [
      {
        files: ["src/**"],
        rules: {
          "no-restricted-globals": [
            "error",
            { name: "localStorage", message: "Session state lives in the server cookie." },
            { name: "sessionStorage", message: "Session state lives in the server cookie." },
          ],
        },
      },
    ],
  },

  fmt: {
    printWidth: 100,
    semi: true,
    singleQuote: false,
    sortImports: {},
    ignorePatterns: [...AGENT_DIRECTORIES, ...GENERATED, "pnpm-lock.yaml"],
  },
}));
