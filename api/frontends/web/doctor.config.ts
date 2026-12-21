import { defineConfig } from "react-doctor/api";

export default defineConfig({
  ignore: {
    files: ["dist/**", "src/client/routeTree.gen.ts", "playwright-report/**", "tools/**"],
  },
  categories: {
    Security: "error",
    Bugs: "error",
  },
});
