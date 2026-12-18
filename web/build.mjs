// Build script for compiling web/src/* into internal/web/dist/* for Go //go:embed.
// Copyright 2026 ExoKomodo (MIT-0).

import { copyFile, mkdir } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as esbuild from "esbuild";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const outDir = path.resolve(__dirname, "..", "internal", "web", "dist");

await mkdir(outDir, { recursive: true });

await esbuild.build({
  entryPoints: [path.join(__dirname, "src", "app.ts")],
  outfile: path.join(outDir, "app.js"),
  bundle: true,
  format: "esm",
  target: ["es2022"],
  minify: true,
  sourcemap: false,
  legalComments: "none",
  banner: {
    js: "// Organon Live Web Visualizer — Copyright 2026 ExoKomodo (MIT-0).",
  },
});

await copyFile(
  path.join(__dirname, "src", "styles.css"),
  path.join(outDir, "styles.css"),
);

await copyFile(
  path.join(__dirname, "src", "index.html"),
  path.join(outDir, "index.html"),
);

console.log(`Built Organon web assets into ${outDir}`);
