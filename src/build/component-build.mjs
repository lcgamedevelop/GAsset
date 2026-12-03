import { execFile } from "node:child_process";
import { cp, copyFile, mkdir, mkdtemp, open, readdir, rename, rm, writeFile } from "node:fs/promises";
import { basename, dirname, join, resolve } from "node:path";
import { promisify } from "node:util";
import { officialRoster, prepareProvider } from "./prepare-providers.mjs";
import { prepareRuntime, runtimeLibraries } from "./prepare-runtime.mjs";

const exec = promisify(execFile);

export const currentTarget = `${({ win32: "windows", darwin: "darwin", linux: "linux" })[process.platform]}-${({ x64: "amd64", arm64: "arm64" })[process.arch]}`;

export function hostEntries(profile, target) {
    if (target.startsWith("windows-")) return [`${profile.name}.exe`];
    if (target.startsWith("darwin-")) return [`${profile.name}.app`];
    return [profile.slug, `${profile.slug}.desktop`, `${profile.slug}.png`];
}

export function toolEnvironment() {
    const env = { ...process.env, CGO_ENABLED: "0" };
    delete env.GOOS;
    delete env.GOARCH;
    delete env.MYGO_UPDATER_PRIVATE_KEY;
    delete env.MYGO_DEV_UPDATER_PRIVATE_KEY;
    return env;
}

export async function buildComponents({ root, config, profile, target, output, component, plugin }) {
    const env = toolEnvironment();
    const roster = ["assets", "plugin", "all", "development"].includes(component)
        ? await officialRoster(root, target, profile.channel, env) : undefined;
    if (plugin && !roster.packages.some(entry => entry.id === plugin)) throw new Error(`Unknown official plugin: ${plugin}`);
    const directory = join(output, target);
    await mkdir(output, { recursive: true });
    const stage = await mkdtemp(join(output, ".components-"));
    const staged = join(stage, "install");
    try {
        await mkdir(staged);
        const products = [];
        const all = component === "all";
        const development = component === "development";
        if (all || component === "host") {
            console.log(`Build host for ${target}`);
            await buildHost(root, config, profile, target, staged, env);
            products.push(...hostEntries(profile, target));
        }
        if (all || development || component === "runtime") {
            console.log(`Prepare native runtimes for ${target}`);
            await prepareRuntime(root, target, profile.channel, join(staged, "runtime"), env);
            products.push("runtime");
        }
        if (all || development || component === "assets") {
            console.log(`Build application assets for ${target}`);
            await buildAssets(root, join(staged, "assets"), roster, env);
            products.push("assets");
        }
        if (all || development || component === "plugin") {
            const ids = plugin ? [plugin] : roster.packages.map(entry => entry.id);
            for (const id of ids) {
                await prepareProvider(root, target, id, join(staged, "plugins"), stage, env);
                products.push(join("plugins", `${id}-${target}.zip`));
            }
        }
        await publishComponents(stage, staged, directory, products);
        return products.map(name => join(directory, name));
    } catch (error) {
        if (error.restoreFailed) {
            console.error(`Original files and staging retained at ${stage}`);
            throw error;
        }
        await rm(stage, { recursive: true, force: true });
        throw error;
    }
}

async function buildHost(root, config, profile, target, destination, env) {
    const scratch = join(root, "build");
    await mkdir(scratch, { recursive: true });
    const stage = await mkdtemp(join(scratch, ".mygo-host-"));
    try {
        const [platform, arch] = target.split("-");
        let main = resolve(root, config.main);
        if (platform === "windows") {
            // MyGo writes its temporary Windows resources beside the main package.
            main = join(stage, "main");
            await mkdir(main);
            const source = resolve(root, config.main);
            for (const entry of await readdir(source, { withFileTypes: true })) {
                if (entry.isFile() && entry.name.endsWith(".go") && !entry.name.endsWith("_test.go")) {
                    await copyFile(join(source, entry.name), join(main, entry.name));
                }
            }
        }
        const settings = {
            ...config, main, name: profile.name, identifier: profile.identifier, slug: profile.slug, version: profile.version,
            icon: resolve(root, config.icon), buildCommand: undefined, frontendDist: undefined, bindings: undefined, updates: undefined,
            linux: platform === "linux" ? { ...config.linux, command: [profile.slug], formats: [] } : config.linux,
        };
        const compilerOutput = join(stage, "output");
        await writeFile(join(stage, "mygo.json"), JSON.stringify(settings));
        const { stdout } = await exec("go", ["tool", "mygo", "build", "-platform", `${platform}/${arch}`,
            "-o", compilerOutput, "-skip-build-command", "-skip-dmg", "-skip-notarize", "-skip-installer", stage], {
            cwd: root, windowsHide: true, env, maxBuffer: 8 << 20,
        });
        process.stdout.write(stdout);
        for (const entry of hostEntries(profile, target)) {
            await cp(join(compilerOutput, target, entry), join(destination, entry), { recursive: true, preserveTimestamps: true });
        }
        if (platform === "darwin") {
            const bundle = join(destination, `${profile.name}.app`);
            const resources = join(bundle, "Contents", "Resources");
            const libraries = await runtimeLibraries(root, target, env);
            for (const library of Object.values(libraries)) await rm(join(resources, library.name), { force: true });
            if (process.platform === "darwin") {
                await exec("codesign", ["--force", "--sign", config.macos?.signingIdentity || "-", bundle], { env });
            }
        }
    } finally {
        await rm(stage, { recursive: true, force: true });
    }
}

async function buildAssets(root, destination, roster, env) {
    await mkdir(destination);
    await exec(process.execPath, ["src/viewer/build.mjs", destination], { cwd: root, windowsHide: true, env, maxBuffer: 8 << 20 });
    const staticFiles = [
        ["src/app/desktop/locales", "locales"],
        ["src/framework/documents/export.html", "export/export.html"],
        ["src/framework/documents/export.js", "export/export.js"],
        ["src/framework/preferences/builtin-palettes.json", "builtin-palettes.json"],
        ["src/plugins/builtin/artboard/resources", "rendering/artboard"],
    ];
    for (const [source, relative] of staticFiles) {
        const target = join(destination, relative);
        await mkdir(dirname(target), { recursive: true });
        await cp(join(root, source), target, { recursive: true });
    }
    await writeFile(join(destination, "official-packages.json"), JSON.stringify(roster, null, 2) + "\n");
}

async function publishComponents(stage, source, directory, products) {
    const backup = join(stage, "previous");
    await mkdir(backup);
    const lockPath = join(dirname(directory), `.publish-${basename(directory)}.lock`);
    const lock = await open(lockPath, "wx").catch(error => {
        if (error.code === "EEXIST") throw new Error(`Another build is publishing to ${directory}`);
        throw error;
    });
    const moved = [];
    try {
        for (const [index, entry] of products.entries()) {
            const path = join(directory, entry);
            const saved = join(backup, String(index));
            const prepared = join(source, entry);
            await mkdir(dirname(path), { recursive: true });
            let existed = false;
            try {
                await rename(path, saved);
                existed = true;
            } catch (error) {
                if (error.code !== "ENOENT") throw error;
            }
            const move = { path, saved, prepared, existed, published: false };
            moved.push(move);
            await rename(prepared, path);
            move.published = true;
        }
    } catch (error) {
        try {
            for (const move of moved.reverse()) {
                if (move.published) await rename(move.path, move.prepared);
                if (move.existed) await rename(move.saved, move.path);
            }
        } catch (restoreError) {
            throw Object.assign(new AggregateError([error, restoreError], "Restore previous component output"), { restoreFailed: true });
        }
        throw error;
    } finally {
        await lock.close();
        await rm(lockPath, { force: true });
    }
    await rm(stage, { recursive: true, force: true });
}
