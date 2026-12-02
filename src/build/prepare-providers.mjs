import { execFile } from "node:child_process";
import { mkdir, mkdtemp, readdir, rename, rm } from "node:fs/promises";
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

const decoder = await prepareMediaDecoder(root, goos + "-" + goarch);
await mkdir(directory, { recursive: true });
const scratch = join(root, "build", "provider-bundles");
await mkdir(scratch, { recursive: true });
const stage = await mkdtemp(join(scratch, "build-"));
try {
    const worker = join(stage, "worker");
    const git = join(stage, "git-worker");
    const archives = join(stage, "archives");
    await mkdir(archives);
    const target = { ...options, env: { ...env, GOOS: goos, GOARCH: goarch } };
    // Host libraries used by format handlers must not embed the host's package archives in a worker.
    await go("go", ["build", "-tags", "gasset_worker", "-trimpath", "-ldflags=-s -w", "-o", worker, "./src/plugins/builtin/cmd"], target);
    await go("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", git, "./src/plugins/gitworker/cmd"], target);
    await go("go", ["run", "./src/build/provider-bundle", goos + "/" + goarch, archives, worker, git, decoder], options);
    for (const name of await readdir(archives)) {
        if (name !== "catalog.json") await rename(join(archives, name), join(directory, name));
    }
    await rename(join(archives, "catalog.json"), join(directory, "catalog.json"));
} finally {
    await rm(stage, { recursive: true, force: true });
}
