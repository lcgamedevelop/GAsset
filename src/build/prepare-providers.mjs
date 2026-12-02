import { execFile } from "node:child_process";
import { mkdir, mkdtemp, rename, rm } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { prepareMediaDecoder } from "./media-decoder.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const go = promisify(execFile);
const goos = process.env.GOOS || ({ win32: "windows", darwin: "darwin", linux: "linux" })[process.platform];
const goarch = process.env.GOARCH || ({ x64: "amd64", arm64: "arm64" })[process.arch];
const directory = join(root, "src/framework/plugins/bundles/payload", goos + "-" + goarch);
const env = { ...process.env, CGO_ENABLED: "0" };
delete env.GOOS;
delete env.GOARCH;
const options = { cwd: root, windowsHide: true, env };

await prepareMediaDecoder(root, goos + "-" + goarch);
await mkdir(directory, { recursive: true });
const stage = await mkdtemp(join(directory, ".gasset-"));
try {
    const filename = goos === "windows" ? "gasset-git.exe" : "gasset-git";
    const worker = join(stage, filename);
    const archive = join(stage, "git.zip");
    await go("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", worker, "./src/plugins/gitworker/cmd"],
        { ...options, env: { ...env, GOOS: goos, GOARCH: goarch } });
    await go("go", ["run", "./src/build/provider-bundle", "src/plugins/gitworker/manifest.json",
        worker, goos + "/" + goarch, "bin/" + filename, archive], options);
    await rename(archive, join(directory, "git.zip"));
} finally {
    await rm(stage, { recursive: true, force: true });
}
