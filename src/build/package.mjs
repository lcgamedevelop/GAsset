import { execFile } from "node:child_process";
import { mkdir, mkdtemp, readFile, rm, rmdir, stat, writeFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs, promisify } from "node:util";
import { desktopTargets, normalizeReleaseNotes, releaseProfile, repository, updateAssets } from "./release-profile.mjs";

const exec = promisify(execFile);
const { values } = parseArgs({
    options: {
        target: { type: "string" },
        channel: { type: "string", default: "stable" },
        "dev-build": { type: "string" },
        project: { type: "string" },
        output: { type: "string" },
        "signed-updates": { type: "boolean" },
        "release-notes": { type: "string" },
        help: { type: "boolean", short: "h" },
    },
});
if (values.help) {
    console.log("Usage: node src/build/package.mjs [--target <platform>] [--channel development --dev-build <number>]");
    console.log("       [--project <directory>] [--output <directory>] [--signed-updates [--release-notes <file>]]");
    console.log("Platforms: " + desktopTargets.join(", "));
    console.log("The default target is the current platform. The default channel is stable.");
    process.exit(0);
}
const root = resolve(values.project ?? resolve(dirname(fileURLToPath(import.meta.url)), "../.."));
const hostOS = { win32: "windows", darwin: "darwin", linux: "linux" }[process.platform];
const hostArch = { x64: "amd64", arm64: "arm64" }[process.arch];
const target = values.target ?? `${process.env.GOOS || hostOS}-${process.env.GOARCH || hostArch}`;
if (!desktopTargets.includes(target)) {
    throw new Error("Unsupported target: " + target);
}
const [goos, goarch] = target.split("-");
const signed = values["signed-updates"] ?? false;
if (values["release-notes"] !== undefined && !signed) {
    throw new Error("--release-notes requires --signed-updates");
}
const config = JSON.parse(await readFile(join(root, "mygo.json"), "utf8"));
const profile = releaseProfile(config, values.channel, values["dev-build"]);
const development = profile.channel === "development";
const publicKeyName = development ? "GASSET_DEV_UPDATE_PUBLIC_KEY" : "GASSET_UPDATE_PUBLIC_KEY";
const privateKeyName = development ? "MYGO_DEV_UPDATER_PRIVATE_KEY" : "MYGO_UPDATER_PRIVATE_KEY";
const publicKey = process.env[publicKeyName]?.trim();
const privateKey = process.env[privateKeyName]?.trim();
if (signed && (!publicKey || !privateKey)) {
    throw new Error(`--signed-updates requires ${publicKeyName} and ${privateKeyName}`);
}
const env = { ...process.env, CGO_ENABLED: "0" };
delete env.GOOS;
delete env.GOARCH;
delete env.MYGO_UPDATER_PRIVATE_KEY;
delete env.MYGO_DEV_UPDATER_PRIVATE_KEY;
const hostOptions = { cwd: root, windowsHide: true, maxBuffer: 8 << 20, env };
const defaultOutput = join(root, "build", "go-port-packages");
const output = resolve(values.output ?? (development ? join(defaultOutput, "dev") : defaultOutput));
const directory = join(output, target);
const filename = { darwin: `${profile.name}.app`, linux: profile.slug, windows: `${profile.name}.exe` }[goos];
const artifact = join(directory, filename);
const executable = goos === "darwin" ? join(artifact, "Contents", "MacOS", profile.name) : artifact;

const notes = values["release-notes"] === undefined ? undefined :
    normalizeReleaseNotes(await readFile(values["release-notes"], "utf8"));
if (notes === "") {
    throw new Error("The release notes file is empty");
}
if (signed && development && notes === undefined) {
    throw new Error("Signed development updates require --release-notes");
}
let staged;
try {
    if (signed || development || goos === "linux" && values.output !== undefined) {
        await mkdir(join(root, "build"), { recursive: true });
        staged = await mkdtemp(join(root, "build", ".mygo-update-"));
        const changelog = notes === undefined ? join(root, "CHANGELOG.md") : join(staged, "CHANGELOG.md");
        if (notes !== undefined) {
            await writeFile(changelog, `## ${profile.version}\n\n${notes}\n`);
        }
        const buildConfig = {
            ...config,
            name: profile.name,
            identifier: profile.identifier,
            version: profile.version,
            slug: profile.slug,
            main: resolve(root, config.main),
            icon: resolve(root, config.icon),
            bindings: resolve(root, config.bindings),
            frontendDist: resolve(root, config.frontendDist),
            linux: goos === "linux" ? { ...config.linux, command: [profile.slug], formats: [] } : config.linux,
            updates: signed ? { github: repository, tagPrefix: profile.tagPrefix, publicKey, changelog } : undefined,
        };
        await writeFile(join(staged, "mygo.json"), JSON.stringify(buildConfig));
    }

    await exec("node", ["src/viewer/build.mjs"], {
        ...hostOptions, env: { ...env, GOOS: goos, GOARCH: goarch },
    });
    const flags = ["tool", "mygo", "build", "-platform", goos + "/" + goarch,
        "-o", output, "-skip-build-command", "-skip-dmg", "-skip-notarize", "-skip-installer"];
    if (staged) {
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
    await updateAssets(directory, target, profile, notes);
}
if (goos === "windows") {
    // GAsset loads these native runtimes from the executable's embedded assets.
    await Promise.all(["Sqlitecore.dll", "ghostty-vt.dll", ".mygo-files"].map(file =>
        rm(join(directory, file), { force: true })));
}
console.log(JSON.stringify({ platform: target, artifact, executable, bytes: size }));
