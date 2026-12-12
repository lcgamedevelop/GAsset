import { createHash } from "node:crypto";
import { execFile } from "node:child_process";
import { mkdir, mkdtemp, readFile, rename, rm, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import { basename, dirname, join } from "node:path";
import { promisify } from "node:util";

const exec = promisify(execFile);
const userCache = process.platform === "win32" ? process.env.LOCALAPPDATA :
    process.platform === "darwin" ? join(homedir(), "Library/Caches") : process.env.XDG_CACHE_HOME || join(homedir(), ".cache");
export async function runtimeLibraries(root, target, env) {
    const { stdout } = await exec("go", ["mod", "download", "-json", "github.com/egoist/mygo"], {
        cwd: root, env, windowsHide: true,
    });
    const { Dir: moduleDirectory } = JSON.parse(stdout);
    const manifests = {
        sqlite: ["Sqlitecore", "plugins/sqlite/internal/sqlitecore/mygo-plugin.json"],
        terminal: ["libghostty-vt", "plugins/terminal/mygo-plugin.json"],
    };
    const entries = await Promise.all(Object.entries(manifests).map(async ([id, [name, path]]) => {
        const manifest = JSON.parse(await readFile(join(moduleDirectory, path), "utf8"));
        const library = manifest.libraries.find(item => item.name === name)?.files[target];
        if (!library) throw new Error(`The pinned ${name} runtime does not support ${target}`);
        return [id, library];
    }));
    return Object.fromEntries(entries);
}

export async function prepareRuntime(root, target, channel, directory, env) {
    await mkdir(directory, { recursive: true });
    const libraries = await runtimeLibraries(root, target, env);
    const files = await Promise.all(Object.entries(libraries).map(async ([id, library]) => {
        await copyRuntime(library, directory);
        return [id, { name: library.name, sha256: library.sha256 }];
    }));
    const metadata = { layout_version: 1, target, channel, files: Object.fromEntries(files) };
    await writeFile(join(directory, "runtime.json"), JSON.stringify(metadata, null, 2) + "\n");
}

async function copyRuntime(library, directory) {
    const cached = join(userCache, "mygo/natives", library.sha256, library.name);
    const shared = await validRuntime(cached, library.sha256);
    const bytes = shared ?? await downloadRuntime(library);

    if (!shared) await storeRuntime(cached, bytes);
    await writeFile(join(directory, library.name), bytes, { mode: 0o755 });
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
