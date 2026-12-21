// openapi-typescript builds its output with the classic TypeScript compiler API (ts.factory and
// the printer). TypeScript 7.1 exports a new API without them, so it gets its own TypeScript 5.
module.exports = {
  hooks: {
    readPackage(pkg) {
      if (pkg.name === "openapi-typescript") {
        delete pkg.peerDependencies.typescript;
        pkg.dependencies = { ...pkg.dependencies, typescript: "5.9.3" };
      }
      return pkg;
    },
  },
};
