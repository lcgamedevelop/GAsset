import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { createReadStream } from "node:fs";
import { copyFile, mkdir, mkdtemp, readFile, readdir, rename, rm, stat, writeFile } from "node:fs/promises";
import { basename, dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs, promisify } from "node:util";
import { desktopTargets, downloadName, isNewerStableTag, normalizeReleaseNotes, releaseProfile, repository, updateAssets, updateTag } from "./release-profile.mjs";

const exec = promisify(execFile);
const { positionals: [operation], values } = parseArgs({
    allowPositionals: true,
    options: {
        project: { type: "string", default: "." },
        channel: { type: "string" },
        revision: { type: "string" },
        output: { type: "string" },
        "signed-updates": { type: "boolean", default: false },
        "previous-release": { type: "string", default: "" },
    },
});
if (!["assemble", "verify", "publish"].includes(operation) || !values.output || !/^[0-9a-f]{40}$/.test(values.revision ?? "")) {
    throw new Error("Expected assemble, verify or publish with --channel, --revision and --output");
}
const root = resolve(values.project);
const output = resolve(values.output);
const revision = values.revision;
const git = async (...args) => (await exec("git", args, { cwd: root, maxBuffer: 8 << 20 })).stdout.trim();
const config = JSON.parse(await git("show", `${revision}:mygo.json`));
const development = values.channel === "development";
const devBuild = development ? process.env.GITHUB_RUN_NUMBER : undefined;
const profile = releaseProfile(config, values.channel, devBuild);
const tag = updateTag(profile);
const receipt = { channel: profile.channel, version: profile.version, tag, revision, signed: values["signed-updates"] };
const notesName = "release-notes.md";
const checksumsName = "SHA256SUMS";
const receiptName = "release.json";

if (operation === "assemble") {
    await assemble();
} else {
    const assets = await verify();
    if (operation === "publish") await publish(assets);
}

async function releaseNotes() {
    const previousTag = values["previous-release"];
    const options = ["--reverse", "--first-parent", "--format=### %s%n%nCommit `%H`%n%n%b"];
    let range = revision;
    if (previousTag) {
        if (development || !/^v\d+\.\d+\.\d+$/.test(previousTag)) {
            throw new Error("--previous-release must be a published stable version tag");
        }
        const previous = await git("rev-parse", "--verify", `refs/tags/${previousTag}^{commit}`);
        await git("merge-base", "--is-ancestor", previous, revision);
        range = `${previous}..${revision}`;
    } else if (development) {
        options.push("-1");
    }
    const notes = normalizeReleaseNotes(await git("log", ...options, range, "--"));
    if (!notes) throw new Error("The release revision has no new commits for the release notes");
    return notes;
}

async function assemble() {
    if (await git("rev-parse", "HEAD") !== revision) throw new Error("The source checkout does not match the candidate");
    const notes = await releaseNotes();
    await mkdir(dirname(output), { recursive: true });
    const work = await mkdtemp(join(dirname(output), ".gasset-release-"));
    const packages = join(work, "packages");
    const downloads = join(work, "downloads");
    try {
        await mkdir(downloads);
        const notesPath = join(downloads, notesName);
        await writeFile(notesPath, `${notes}\n`);
        for (const file of ["LICENSE", "THIRD_PARTY_NOTICES.md"]) {
            await copyFile(join(root, file), join(downloads, file));
        }
        for (const target of desktopTargets) {
            await buildTarget(target, packages, downloads, notesPath);
        }
        const { sums } = await assetChecksums(downloads, notes);
        await writeFile(join(downloads, checksumsName), sums);
        await writeFile(join(downloads, receiptName), `${JSON.stringify(receipt, null, 2)}\n`);
        await rename(downloads, output);
        console.log(`Assembled ${desktopTargets.length} packages for ${tag} at ${revision}`);
    } finally {
        await rm(work, { recursive: true, force: true });
    }
}

async function buildTarget(target, packages, downloads, notesPath) {
    const args = [fileURLToPath(new URL("package.mjs", import.meta.url)), "--project", root, "--output", packages,
        "--channel", profile.channel, "--target", target];
    if (development) args.push("--dev-build", devBuild);
    if (receipt.signed) args.push("--signed-updates", "--release-notes", notesPath);
    const { stdout } = await exec(process.execPath, args, { cwd: root, maxBuffer: 16 << 20 });
    process.stdout.write(stdout);

    const directory = join(packages, target);
    const [platform, arch] = target.split("-");
    const app = platform === "darwin" ? `${profile.name}.app` : `${profile.name}.exe`;
    const executable = { windows: app, darwin: join(app, "Contents", "MacOS", profile.name), linux: profile.slug }[platform];
    const metadata = (await exec("go", ["version", "-m", join(directory, executable)], { cwd: root })).stdout.split(/\r?\n/);
    for (const value of [`GOOS=${platform}`, `GOARCH=${arch}`, `vcs.revision=${revision}`]) {
        if (!metadata.includes(`\tbuild\t${value}`)) throw new Error(`Unexpected ${target} binary: expected ${value}`);
    }

    const download = downloadName(profile, target);
    const destination = join(downloads, download);
    if (platform === "windows") {
        const folder = join(directory, profile.name);
        await mkdir(folder);
        await copyFile(join(directory, app), join(folder, app));
        await exec("zip", ["-q", destination, `${profile.name}/${app}`], { cwd: directory });
    } else if (platform === "darwin" && !receipt.signed) {
        await exec("tar", ["-czf", destination, app], { cwd: directory });
    } else {
        await copyFile(join(directory, download), destination);
        if (target === "linux-amd64") await copyFile(join(directory, "install.sh"), join(downloads, "install.sh"));
    }
    if (receipt.signed) {
        for (const file of await updateAssets(directory, target, profile)) {
            if (file !== download) await copyFile(join(directory, file), join(downloads, file));
        }
    }
}

async function fileIdentity(file) {
    const { size } = await stat(file);
    const digest = createHash("sha256");
    for await (const chunk of createReadStream(file)) digest.update(chunk);
    if (size === 0) throw new Error(`Empty release asset: ${basename(file)}`);
    return { name: basename(file), size, digest: `sha256:${digest.digest("hex")}` };
}

async function assetChecksums(directory, notes) {
    const names = new Set(["LICENSE", "THIRD_PARTY_NOTICES.md", notesName, "install.sh"]);
    for (const target of desktopTargets) {
        names.add(downloadName(profile, target));
        if (receipt.signed) {
            for (const name of await updateAssets(directory, target, profile, notes)) names.add(name);
        }
    }
    const assets = [];
    for (const name of [...names].sort()) assets.push(await fileIdentity(join(directory, name)));
    const sums = assets.map(({ name, digest }) => `${digest.slice("sha256:".length)}  ${name}\n`).join("");
    return { assets, sums };
}

async function verify() {
    const actual = JSON.parse(await readFile(join(output, receiptName), "utf8"));
    if (Object.entries(receipt).some(([key, value]) => actual[key] !== value)) {
        throw new Error("Local package provenance does not match the selected release");
    }
    const notes = normalizeReleaseNotes(await readFile(join(output, notesName), "utf8"));
    const { assets, sums } = await assetChecksums(output, notes);
    if (await readFile(join(output, checksumsName), "utf8") !== sums) throw new Error("Release checksums do not match the assets");
    assets.push(await fileIdentity(join(output, checksumsName)));
    const entries = await readdir(output);
    if (entries.length !== assets.length + 1) throw new Error("The release directory contains unexpected files");
    console.log(`Verified ${assets.length} assets for ${tag} at ${revision}`);
    return assets;
}

async function publish(assets) {
    if (process.env.GITHUB_REPOSITORY?.toLowerCase() !== repository.toLowerCase()) {
        throw new Error(`Publication is supported from the ${repository} workflow`);
    }
    const gh = async (...args) => (await exec("gh", [...args, "--repo", repository], { windowsHide: true })).stdout.trim();
    const api = async (path, ...args) => JSON.parse((await exec("gh", ["api", `repos/${repository}/${path}`, ...args])).stdout);
    const find = async (path) => {
        try {
            return await api(path);
        } catch (error) {
            if (!/HTTP 404\b/.test(error.stderr ?? "")) throw error;
        }
    };
    const readRelease = async () => {
        const release = JSON.parse(await gh("release", "view", tag, "--json", "apiUrl,isDraft,isPrerelease,targetCommitish,url"));
        const id = /\/releases\/([1-9]\d*)$/.exec(release.apiUrl)?.[1];
        if (!id) throw new Error(`GitHub did not return a release identifier for ${tag}`);
        return { ...release, id };
    };
    const readTag = async () => {
        let object = (await find(`git/ref/tags/${tag}`))?.object;
        if (!object) return;
        while (object.type === "tag") ({ object } = await api(`git/tags/${object.sha}`));
        if (object.type !== "commit" || object.sha !== revision) throw new Error(`${tag} points to another revision`);
        return object.sha;
    };
    const matches = (actual, expected) => actual.state === "uploaded" && actual.name === expected.name &&
        actual.size === expected.size && actual.digest === expected.digest;
    const releaseAssets = async (id) => api(`releases/${id}/assets?per_page=100`);
    const requireAssets = async (id) => {
        const actual = await releaseAssets(id);
        if (actual.length !== assets.length || !assets.every(expected => actual.some(asset => matches(asset, expected)))) {
            throw new Error(`GitHub does not have the complete verified asset set for ${tag}`);
        }
    };

    const existingTag = await readTag();
    let release;
    try {
        release = await readRelease();
    } catch (error) {
        if (error.stderr?.trim() !== "release not found") throw error;
        await gh("release", "create", tag, "--draft", `--prerelease=${development}`, "--latest=false",
            "--target", revision, "--title", `${profile.name} ${profile.version}`, "--notes-file", join(output, notesName));
        release = await readRelease();
    }
    if ((!existingTag && release.targetCommitish !== revision) || release.isPrerelease !== development) {
        throw new Error(`Existing release ${tag} does not match the selected revision and channel`);
    }
    if (release.isDraft) {
        const uploaded = await releaseAssets(release.id);
        if (uploaded.some(asset => !assets.some(expected => asset.name === expected.name))) {
            throw new Error(`Draft ${tag} contains an unexpected asset`);
        }
        const pending = assets.filter(expected => !uploaded.some(asset => matches(asset, expected)));
        if (pending.length > 0) {
            await gh("release", "upload", tag, "--clobber", ...pending.map(({ name }) => join(output, name)));
        }
        await requireAssets(release.id);
        if (!await readTag()) await api("git/refs", "-X", "POST", "-f", `ref=refs/tags/${tag}`, "-f", `sha=${revision}`);
        if (!await readTag()) throw new Error(`GitHub did not create the expected tag ${tag}`);
        const latest = development ? undefined : await find("releases/latest");
        const makeLatest = !development && !isNewerStableTag(latest?.tag_name, profile.version);
        await gh("release", "edit", tag, "--draft=false", `--latest=${makeLatest}`,
            "--title", `${profile.name} ${profile.version}`, "--notes-file", join(output, notesName));
        release = await readRelease();
    }
    if (release.isDraft || release.isPrerelease !== development || !await readTag()) {
        throw new Error(`GitHub did not publish ${tag} in the requested channel`);
    }
    await requireAssets(release.id);
    console.log(release.url);
}
