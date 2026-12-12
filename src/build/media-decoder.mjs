import { execFile, spawn } from "node:child_process";
import { createWriteStream } from "node:fs";
import { createHash } from "node:crypto";
import { mkdir, mkdtemp, readFile, rename, rm, writeFile } from "node:fs/promises";
import { basename, dirname, join } from "node:path";
import { promisify } from "node:util";
import { gunzipSync } from "node:zlib";
import { pipeline } from "node:stream/promises";

const mograph = "https://github.com/mt-mograph/ffmpeg-lgpl/releases/download/8.1.2";
const btbn = "https://github.com/FFmpeg-Builds/FFmpeg-Builds/releases/download/autobuild-2026-12-11-12-45";
const btbnPrefix = "ffmpeg-n9.1-34-g0cad0744d7-";
const mographSource = "FFmpeg 8.1.2, LGPL-2.1-or-later.\n" +
    "Corresponding source: " + mograph + "/ffmpeg-8.1.2.tar.xz\n" +
    "Build recipe: https://github.com/mt-mograph/ffmpeg-lgpl/tree/296ef9dbdbc150c863886d8f3669c02a396a9946\n";
const btbnSource = "FFmpeg 9.1-34-g0cad0744d7, LGPL build.\n" +
    "Corresponding source: https://github.com/FFmpeg/FFmpeg/tree/0cad0744d7\n" +
    "Build recipe: https://github.com/FFmpeg-Builds/FFmpeg-Builds/tree/572b5a81cf03f3b5cee8763e21d8bac1201edf0b\n";
const releases = {
    "darwin-arm64": [mograph + "/ffmpeg-darwin-arm64.gz", "0c6dd6d1d0197048be12263ad34afc7f99464ea18679abca7aa111a94107b3c4", mographSource],
    "darwin-amd64": [mograph + "/ffmpeg-darwin-x64.gz", "6e03487ac953e64a39d9372fbfa883cbdf756be14dd88aeb85a37b6562e25196", mographSource],
    "windows-amd64": [btbn + "/" + btbnPrefix + "win64-lgpl-9.1.zip", "e2879516fa23fc6d5c5bfdc08d7f7eb674f49bf0d969b7adcb47379efa2024d8", btbnSource],
    "windows-arm64": [btbn + "/" + btbnPrefix + "winarm64-lgpl-9.1.zip", "0377e67037f1b86e270cb05232942d64412fffab526b4274a0670e23c801b9b5", btbnSource],
    "linux-amd64": [btbn + "/" + btbnPrefix + "linux64-lgpl-9.1.tar.xz", "9ac785b116c57b614691d9a5ee35191004bbe6cdc7a4d1fd6c555dbb4847de0a", btbnSource],
    "linux-arm64": [btbn + "/" + btbnPrefix + "linuxarm64-lgpl-9.1.tar.xz", "a752a60f1c1334f31ea3c025e72352e8390212ab5b7e3458a9fecd4c8fe5b70b", btbnSource],
};

const exec = promisify(execFile);
const digestOf = (bytes) => createHash("sha256").update(bytes).digest("hex");

async function readIfPresent(path) {
    try {
        return await readFile(path);
    } catch (error) {
        if (error.code === "ENOENT") return null;
        throw error;
    }
}

export async function prepareMediaDecoder(root, platform) {
    const release = releases[platform];
    if (!release) throw new Error("Missing preview decoder for " + platform);
    const [url, digest, source] = release;
    const executable = platform.startsWith("windows-") ? "ffmpeg.exe" : "ffmpeg";
    const notices = await readFile(join(root, "src/plugins/builtin/previewmedia/COPYING.LGPLv2.1"), "utf8");
    const cache = join(root, "build", "media-decoder");
    const directory = join(cache, platform);
    const suffix = basename(url);
    const archivePath = join(cache, digest + "-" + suffix);
    const preparedPath = join(directory, executable);
    const prepared = await readIfPresent(preparedPath);
    const record = await readIfPresent(join(directory, "build.txt"));
    const provenance = source + "Archive: " + url + "\nSHA-256: " + digest + "\n";
    if (prepared && record?.toString().startsWith(provenance + "Executable SHA-256: " + digestOf(prepared) + "\n")) return directory;

    await mkdir(cache, { recursive: true });
    const stage = await mkdtemp(join(cache, "unpack-"));
    try {
        let archive = await readIfPresent(archivePath);
        if (!archive || digestOf(archive) !== digest) {
            const response = await fetch(url, { signal: AbortSignal.timeout(120_000) });
            if (!response.ok) throw new Error("Preview decoder download returned " + response.status + " for " + platform);
            archive = Buffer.from(await response.arrayBuffer());
            if (digestOf(archive) !== digest) throw new Error("Preview decoder checksum mismatch for " + platform);
            const pending = join(stage, suffix);
            await writeFile(pending, archive);
            await rename(pending, archivePath);
        }
        let bytes;
        let upstream = "";
        if (url.endsWith(".gz")) {
            bytes = gunzipSync(archive, { maxOutputLength: 160 << 20 });
        } else {
            // The pinned upstream archives put the decoder and licenses in a
            // single top-level directory.
            const zip = url.endsWith(".zip") && process.platform !== "win32";
            const program = zip ? "unzip" : "tar";
            const options = { cwd: stage, windowsHide: true, maxBuffer: 2 << 20 };
            const input = url.endsWith(".xz") ? await expandTar(archivePath, stage) : archivePath;
            const listing = await exec(program, zip ? ["-Z1", input] : ["-tf", input], options);
            const names = listing.stdout.split(/\r?\n/).filter((name) => /^[\w.-]+\/[\w./-]+$/.test(name) &&
                !name.split("/").includes(".."));
            const binary = names.find((name) => name.endsWith("/bin/" + executable));
            if (!binary) throw new Error("Preview archive is missing its executable for " + platform);
            const licenseFiles = names.filter((name) => /\/(LICENSE|COPYING|README|NOTICE)[\w.-]*$/i.test(name));
            const selected = [...licenseFiles, binary];
            await exec(program, zip ? ["-q", input, ...selected] : ["-xf", input, ...selected], options);
            bytes = await readFile(join(stage, binary));
            upstream = (await Promise.all(licenseFiles.map(async (name) => "\n" + name + "\n" +
                await readFile(join(stage, name), "utf8")))).join("");
        }
        if (!bytes.length || bytes.length > 160 << 20) throw new Error("Invalid preview decoder size for " + platform);
        await mkdir(dirname(preparedPath), { recursive: true });
        const pending = join(stage, executable);
        await writeFile(pending, bytes, { mode: 0o755 });
        await rename(pending, preparedPath);
        await writeFile(join(directory, "build.txt"), provenance + "Executable SHA-256: " + digestOf(bytes) + "\n" +
            "Executable bytes: " + bytes.length + "\n\n" + notices + upstream);
    } finally {
        await rm(stage, { force: true, recursive: true });
    }
    return directory;
}

async function expandTar(archive, stage) {
    const tar = join(stage, "decoder.tar");
    const decoder = spawn("xz", ["-dc", archive], {
        stdio: ["ignore", "pipe", "inherit"], windowsHide: true, signal: AbortSignal.timeout(120_000),
    });
    const exited = new Promise((resolve, reject) => {
        decoder.once("error", reject);
        decoder.once("close", code => code === 0 ? resolve() : reject(new Error(`xz exited with code ${code}`)));
    });
    try {
        await Promise.all([pipeline(decoder.stdout, createWriteStream(tar)), exited]);
    } finally {
        if (decoder.exitCode === null && decoder.signalCode === null) decoder.kill();
    }
    return tar;
}
