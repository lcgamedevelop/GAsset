import { execFile } from "node:child_process";
import { rm, stat } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs, promisify } from "node:util";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const exec = promisify(execFile);
const { values } = parseArgs({
    options: {
        target: { type: "string" },
        help: { type: "boolean", short: "h" },
    },
});
const platforms = [
    "windows-amd64", "windows-arm64", "linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64",
];
if (values.help) {
    console.log("Usage: node src/build/package.mjs [--target <platform>]");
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
const env = { ...process.env, CGO_ENABLED: "0" };
delete env.GOOS;
delete env.GOARCH;
const hostOptions = { cwd: root, windowsHide: true, maxBuffer: 8 << 20, env };
const output = "build/go-port-packages";
const directory = join(root, output, target);
const filename = { darwin: "GAsset.app", linux: "gasset", windows: "GAsset.exe" }[goos];
const artifact = join(directory, filename);
const executable = goos === "darwin" ? join(artifact, "Contents", "MacOS", "GAsset") : artifact;

try {
    await exec("node", ["src/viewer/build.mjs"], {
        ...hostOptions, env: { ...env, GOOS: goos, GOARCH: goarch },
    });
    const flags = ["tool", "mygo", "build", "-platform", goos + "/" + goarch,
        "-o", output, "-skip-build-command", "-skip-dmg", "-skip-notarize", "-skip-installer"];
    const { stdout } = await exec("go", flags, hostOptions);
    process.stdout.write(stdout);
} catch (error) {
    if (error.stdout) process.stderr.write(error.stdout);
    if (error.stderr) process.stderr.write(error.stderr);
    throw error;
}

const { size } = await stat(executable);
if (goos === "windows") {
    // GAsset loads these native runtimes from the executable's embedded assets.
    await Promise.all(["Sqlitecore.dll", "ghostty-vt.dll", ".mygo-files"].map(file =>
        rm(join(directory, file), { force: true })));
}
console.log(JSON.stringify({ platform: target, artifact, executable, bytes: size }));
