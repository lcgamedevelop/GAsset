import { build } from "esbuild";
import { copyFile, mkdir, readFile, writeFile } from "node:fs/promises";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const source = dirname(fileURLToPath(import.meta.url));
const assetDirectory = process.argv[2];
if (!assetDirectory) throw new Error("Expected a staged assets directory");
const output = resolve(assetDirectory, "viewer");
const renderAssets = resolve(assetDirectory, "rendering");
const cjkDirectory = "diagram-cjk";
const fontPack = await readFile(resolve(source, "fonts/diagram-cjk.woffpack"));
const fontBuckets = JSON.parse(await readFile(resolve(source, "fonts/cjk-buckets.json"), "utf8"));
if (fontPack.toString("ascii", 0, 5) !== "GCJK1") throw new Error("Invalid diagram font pack version");
const faces = {};
for (let offset = 5; offset < fontPack.length;) {
    const bucket = fontPack.readUInt16BE(offset);
    const size = fontPack.readUInt32BE(offset + 2);
    offset += 6;
    if (size === 0 || offset + size > fontPack.length || fontPack.toString("ascii", offset, offset + 4) !== "wOF2") {
        throw new Error("Invalid diagram font data");
    }
    (faces[bucket] ??= []).push(fontPack.toString("base64", offset, offset + size));
    offset += size;
}
if (JSON.stringify(Object.keys(faces).map(Number)) !== JSON.stringify(fontBuckets)) throw new Error("Diagram font index does not match its pack");
await Promise.all([output, renderAssets].map(directory => mkdir(resolve(directory, cjkDirectory), { recursive: true })));
const writeFonts = (directory) => Promise.all(Object.entries(faces).map(([bucket, data]) =>
    writeFile(resolve(directory, cjkDirectory, `${bucket}.js`), `export default ${JSON.stringify(data)};\n`)));
await Promise.all([
    copyFile(resolve(source, "index.html"), resolve(output, "index.html")),
    copyFile(resolve(source, "viewer.css"), resolve(output, "viewer.css")),
    copyFile(resolve(source, "fonts/preview-inter-regular.ttf"), resolve(output, "preview-inter-regular.ttf")),
    copyFile(resolve(source, "fonts/LICENSE-Inter.txt"), resolve(output, "preview-font-license.txt")),
    copyFile(resolve(source, "fonts/OFL.txt"), resolve(output, "diagram-font-license.txt")),
    copyFile(resolve(source, "fonts/OFL.txt"), resolve(renderAssets, "diagram-font-license.txt")),
    writeFonts(output),
    writeFonts(renderAssets),
    build({
        entryPoints: [resolve(source, "viewer.js")],
        outfile: resolve(output, "viewer.js"),
        bundle: true,
        platform: "browser",
        loader: { ".woff": "base64" },
        format: "esm",
        target: "es2022",
        minify: true
    }),
    build({
        entryPoints: [resolve(source, "thumbnail.js")],
        outfile: resolve(renderAssets, "thumbnail.js"),
        bundle: true, platform: "browser", format: "esm", target: "es2022", minify: true,
        loader: { ".woff": "base64" }
    })
]);
