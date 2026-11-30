import { execFile } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm, rmdir, stat, writeFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs, promisify } from "node:util";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const exec = promisify(execFile);
const { values } = parseArgs({
    options: {
        target: { type: "string" },
        "signed-updates": { type: "boolean" },
        "release-notes": { type: "string" },
        help: { type: "boolean", short: "h" },
    },
});
const platforms = [
    "windows-amd64", "windows-arm64", "linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64",
];
if (values.help) {
    console.log("Usage: node src/build/package.mjs [--target <platform>] [--signed-updates [--release-notes <file>]]");
    console.log("Platforms: " + platforms.join(", "));
    console.log("The default target is the current platform. macOS packages require a Mac.");
    process.exit(0);
}
const hostOS = { win32: "windows", darwin: "darwin", linux: "linux" }[process.platform];
const hostArch = { x64: "amd64", arm64: "arm64" }[process.arch];
const target = values.target ?? `${process.env.GOOS || hostOS}-${process.env.GOARCH || hostArch}`;
if (!platforms.includes(target)) {
    throw new Error("Unsupported target: " + target);
}
const [goos, goarch] = target.split("-");
if (goos === "darwin" && process.platform !== "darwin") {
    throw new Error("Packaging GAsset.app requires a macOS build host for signing");
}
const signed = values["signed-updates"] ?? false;
if (values["release-notes"] !== undefined && !signed) {
    throw new Error("--release-notes requires --signed-updates");
}
if (signed && goos === "linux") {
    throw new Error("Signed GAsset updates are available for Windows and macOS");
}
const publicKey = process.env.GASSET_UPDATE_PUBLIC_KEY?.trim();
const privateKey = process.env.MYGO_UPDATER_PRIVATE_KEY?.trim();
if (signed && (!publicKey || !privateKey)) {
    throw new Error("--signed-updates requires GASSET_UPDATE_PUBLIC_KEY and MYGO_UPDATER_PRIVATE_KEY");
}
const env = { ...process.env, CGO_ENABLED: "0" };
delete env.GOOS;
delete env.GOARCH;
delete env.MYGO_UPDATER_PRIVATE_KEY;
const hostOptions = { cwd: root, windowsHide: true, maxBuffer: 8 << 20, env };
const output = join(root, "build", "go-port-packages");
const directory = join(output, target);
const filename = { darwin: "GAsset.app", linux: "gasset", windows: "GAsset.exe" }[goos];
const artifact = join(directory, filename);
const executable = goos === "darwin" ? join(artifact, "Contents", "MacOS", "GAsset") : artifact;

const config = signed ? JSON.parse(await readFile(join(root, "mygo.json"), "utf8")) : undefined;
const notes = values["release-notes"] === undefined ? undefined :
    (await readFile(values["release-notes"], "utf8")).replace(/\r\n/g, "\n").replace(/^## /gm, "### ").trim();
if (notes === "") {
    throw new Error("The release notes file is empty");
}
const repository = "lcgamedevelop/GAsset";
let staged;
try {
    if (signed) {
        await mkdir(join(root, "build"), { recursive: true });
        staged = await mkdtemp(join(root, "build", ".mygo-update-"));
        const changelog = notes === undefined ? join(root, "CHANGELOG.md") : join(staged, "CHANGELOG.md");
        if (notes !== undefined) {
            await writeFile(changelog, `## ${config.version}\n\n${notes}\n`);
        }
        const updateConfig = {
            ...config,
            main: resolve(root, config.main),
            icon: resolve(root, config.icon),
            bindings: resolve(root, config.bindings),
            frontendDist: resolve(root, config.frontendDist),
            updates: { github: repository, publicKey, changelog },
        };
        await writeFile(join(staged, "mygo.json"), JSON.stringify(updateConfig));
    }

    await exec("node", ["src/viewer/build.mjs"], {
        ...hostOptions, env: { ...env, GOOS: goos, GOARCH: goarch },
    });
    const flags = ["tool", "mygo", "build", "-platform", goos + "/" + goarch,
        "-o", output, "-skip-build-command", "-skip-dmg", "-skip-notarize", "-skip-installer"];
    if (signed) {
        flags.push(staged);
    }
    const { stdout } = await exec("go", flags, {
        ...hostOptions, env: signed ? { ...env, MYGO_UPDATER_PRIVATE_KEY: privateKey } : env,
    });
    process.stdout.write(stdout);
} catch (error) {
    if (error.stdout) process.stderr.write(error.stdout);
    if (error.stderr) process.stderr.write(error.stderr);
    throw error;
} finally {
    if (staged) {
        await rm(join(staged, "mygo.json"), { force: true });
        await rm(join(staged, "CHANGELOG.md"), { force: true });
        await rmdir(staged);
    }
}

const { size } = await stat(executable);
if (signed) {
    const manifest = JSON.parse(await readFile(join(directory, `update-${target}.json`), "utf8"));
    if (manifest.version !== config.version || !manifest.notes?.trim()) {
        throw new Error("The update manifest must include the current version and its release notes");
    }
    if (notes !== undefined && manifest.notes !== notes) {
        throw new Error("The update manifest did not preserve the complete release notes");
    }
    const releaseURL = `https://github.com/${repository}/releases/download/v${config.version}/`;
    for (const file of [manifest, ...(manifest.deltas ?? [])]) {
        const name = file.url?.startsWith(releaseURL) ? file.url.slice(releaseURL.length) : "";
        if (!/^[A-Za-z0-9._-]+\.(tar\.gz|delta)$/.test(name) || !file.signature || !(file.size > 0) ||
            (await stat(join(directory, name))).size !== file.size) {
            throw new Error(`The update manifest references an invalid ${target} release file`);
        }
    }
}
if (goos === "windows") {
    // GAsset loads these native runtimes from the executable's embedded assets.
    await Promise.all(["Sqlitecore.dll", "ghostty-vt.dll", ".mygo-files"].map(file =>
        rm(join(directory, file), { force: true })));
}
console.log(JSON.stringify({ platform: target, artifact, executable, bytes: size }));
