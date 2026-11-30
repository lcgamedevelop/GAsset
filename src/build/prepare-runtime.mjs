import { createHash } from "node:crypto";
import { execFile } from "node:child_process";
import { mkdir, mkdtemp, readFile, rename, rm, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const exec = promisify(execFile);
const download = await exec("go", ["mod", "download", "-json", "github.com/egoist/mygo"], {
    cwd: root, windowsHide: true
});
const { Dir: moduleDirectory } = JSON.parse(download.stdout);
const goos = process.env.GOOS || ({ win32: "windows", darwin: "darwin", linux: "linux" })[process.platform];
const goarch = process.env.GOARCH || ({ x64: "amd64", arm64: "arm64" })[process.arch];
const target = goos + "-" + goarch;
const userCache = process.platform === "win32" ? process.env.LOCALAPPDATA :
    process.platform === "darwin" ? join(homedir(), "Library/Caches") : process.env.XDG_CACHE_HOME || join(homedir(), ".cache");
const directory = join(root, "src/app/runtimeassets/payload", target);

await Promise.all([
    prepareRuntime("Sqlitecore", "plugins/sqlite/internal/sqlitecore/mygo-plugin.json", true),
    prepareRuntime("libghostty-vt", "plugins/terminal/mygo-plugin.json", goos === "windows"),
]);

async function prepareRuntime(name, manifestPath, embed) {
    const manifest = JSON.parse(await readFile(join(moduleDirectory, manifestPath), "utf8"));
    const library = manifest.libraries.find(item => item.name === name)?.files[target];
    if (!library) throw new Error("The pinned " + name + " runtime does not support " + target);
    const destination = join(directory, library.name);
    const cached = join(userCache, "mygo/natives", library.sha256, library.name);
    const staged = embed ? await validRuntime(destination, library.sha256) : null;
    const shared = await validRuntime(cached, library.sha256);
    const bytes = staged ?? shared ?? await downloadRuntime(library);

    if (!shared) await storeRuntime(cached, bytes);
    if (embed && !staged) await storeRuntime(destination, bytes);
}

function matches(bytes, digest) {
    return createHash("sha256").update(bytes).digest("hex") === digest;
}

async function validRuntime(path, digest) {
    try {
        const bytes = await readFile(path);
        return matches(bytes, digest) ? bytes : null;
    } catch (error) {
        if (error.code === "ENOENT") return null;
        throw error;
    }
}

async function downloadRuntime(library) {
    const response = await fetch(library.url, { signal: AbortSignal.timeout(120_000) });
    if (!response.ok) throw new Error(library.name + " download returned " + response.status);
    const bytes = Buffer.from(await response.arrayBuffer());
    if (!matches(bytes, library.sha256)) {
        throw new Error(library.name + " digest does not match the pinned MyGo manifest");
    }
    return bytes;
}

async function storeRuntime(path, bytes) {
    const parent = dirname(path);
    await mkdir(parent, { recursive: true });
    const temporary = await mkdtemp(join(parent, ".gasset-"));
    try {
        const file = join(temporary, basename(path));
        await writeFile(file, bytes, { mode: 0o755 });
        await rename(file, path);
    } finally {
        await rm(temporary, { recursive: true, force: true });
    }
}
