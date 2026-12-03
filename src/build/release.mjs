import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { createReadStream } from "node:fs";
import { copyFile, mkdir, mkdtemp, readFile, readdir, rename, rm, stat, writeFile } from "node:fs/promises";
import { basename, dirname, join, resolve } from "node:path";
import { parseArgs, promisify } from "node:util";
import { gitAt, releaseNotes } from "./release-git.mjs";
import { desktopTargets, isNewerStableTag, publishedAssetsComplete, releaseComponents, releaseProfile, repository, updateTag } from "./release-profile.mjs";
import { hostEntries, toolEnvironment } from "./component-build.mjs";
import { officialRoster } from "./prepare-providers.mjs";

const exec = promisify(execFile);
const { positionals: [operation], values } = parseArgs({
    allowPositionals: true,
    options: {
        project: { type: "string", default: "." },
        channel: { type: "string" },
        revision: { type: "string" },
        output: { type: "string" },
        "previous-release": { type: "string", default: "" },
        "published-tags": { type: "string" },
    },
});
if (!["assemble", "verify", "publish"].includes(operation) || !values.output || !/^[0-9a-f]{40}$/.test(values.revision ?? "")) {
    throw new Error("Expected assemble, verify or publish with --channel, --revision and --output");
}
const root = resolve(values.project);
const output = resolve(values.output);
const revision = values.revision;
const git = gitAt(root);
const config = JSON.parse(await git("show", `${revision}:mygo.json`));
const development = values.channel === "development";
const devBuild = development ? process.env.GITHUB_RUN_NUMBER : undefined;
const profile = releaseProfile(config, values.channel, devBuild);
const tag = updateTag(profile);
const receipt = { channel: profile.channel, version: profile.version, tag, revision, layout_version: 1 };
const notesName = "release-notes.md";
const checksumsName = "SHA256SUMS";
const receiptName = "release.json";
const env = toolEnvironment();
const roster = await officialRoster(root, desktopTargets[0], profile.channel, env);
const components = releaseComponents(profile, roster.packages.map(entry => entry.id));
const manualDownloads = ["LICENSE", "THIRD_PARTY_NOTICES.md", notesName, "install.sh", ...components.map(entry => entry.name)];

if (operation === "assemble") {
    await assemble();
} else {
    const assets = await verify();
    if (operation === "publish") await publish(assets);
}

async function assemble() {
    if (await git("rev-parse", "HEAD") !== revision) throw new Error("The source checkout does not match the candidate");
    if (await git("status", "--porcelain", "--untracked-files=all")) throw new Error("Release source must match the selected revision without local edits");
    const publishedTags = values["published-tags"] === undefined ? undefined :
        (await readFile(values["published-tags"], "utf8")).trim().split(/\r?\n/);
    const notes = await releaseNotes(git, profile, revision, values["previous-release"], publishedTags);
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
        await copyFile(join(root, "src/build/install-linux.sh"), join(downloads, "install.sh"));
        for (const target of desktopTargets) await buildTarget(target, packages, downloads);
        const { assets, sums } = await assetChecksums(downloads);
        await writeFile(join(downloads, checksumsName), sums);
        await writeFile(join(downloads, receiptName), `${JSON.stringify({ ...receipt, artifacts: componentReceipts(assets) }, null, 2)}\n`);
        await rename(downloads, output);
        console.log(`Assembled ${desktopTargets.length} packages for ${tag} at ${revision}`);
    } finally {
        await rm(work, { recursive: true, force: true });
    }
}

async function buildTarget(target, packages, downloads) {
    const args = [join(root, "src/build/package.mjs"), "--project", root, "--output", packages,
        "--channel", profile.channel, "--target", target];
    if (development) args.push("--dev-build", devBuild);
    const { stdout } = await exec(process.execPath, args, { cwd: root, env, maxBuffer: 16 << 20 });
    process.stdout.write(stdout);

    const directory = join(packages, target);
    const [platform, arch] = target.split("-");
    const app = platform === "darwin" ? `${profile.name}.app` : `${profile.name}.exe`;
    const executable = { windows: app, darwin: join(app, "Contents", "MacOS", profile.name), linux: profile.slug }[platform];
    const metadata = (await exec("go", ["version", "-m", join(directory, executable)], { cwd: root })).stdout.split(/\r?\n/);
    for (const value of [`GOOS=${platform}`, `GOARCH=${arch}`, `vcs.revision=${revision}`]) {
        if (!metadata.includes(`\tbuild\t${value}`)) throw new Error(`Unexpected ${target} binary: expected ${value}`);
    }

    for (const asset of components.filter(entry => entry.target === target)) {
        const destination = join(downloads, asset.name);
        switch (asset.component) {
        case "host":
            if (platform === "windows") {
                await copyFile(join(directory, executable), destination);
            } else {
                await exec("tar", ["-czf", destination, ...hostEntries(profile, target)], { cwd: directory });
            }
            break;
        case "plugin":
            await copyFile(join(directory, "plugins", asset.name), destination);
            break;
        default:
            await exec("zip", ["-q", "-r", destination, asset.component], { cwd: directory });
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

async function assetChecksums(directory) {
    const assets = [];
    for (const name of [...manualDownloads].sort()) assets.push(await fileIdentity(join(directory, name)));
    const sums = assets.map(({ name, digest }) => `${digest.slice("sha256:".length)}  ${name}\n`).join("");
    return { assets, sums };
}

function componentReceipts(assets) {
    const identities = new Map(assets.map(asset => [asset.name, asset]));
    return components.map(entry => ({ ...entry, ...identities.get(entry.name) }));
}

async function verify() {
    const actual = JSON.parse(await readFile(join(output, receiptName), "utf8"));
    if (Object.entries(receipt).some(([key, value]) => actual[key] !== value)) {
        throw new Error("Local package provenance does not match the selected release");
    }
    const { assets, sums } = await assetChecksums(output);
    if (await readFile(join(output, checksumsName), "utf8") !== sums) throw new Error("Release checksums do not match the assets");
    if (JSON.stringify(actual.artifacts) !== JSON.stringify(componentReceipts(assets))) {
        throw new Error("Release component inventory does not match the selected targets and assets");
    }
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
    const releaseAssets = async (id) => (await api(`releases/${id}/assets?per_page=100`, "--paginate", "--slurp")).flat();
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
    const uploaded = await releaseAssets(release.id);
    if (!release.isDraft) {
        if (!existingTag || !publishedAssetsComplete(uploaded, [...manualDownloads, checksumsName])) {
            throw new Error(`Published release ${tag} does not have its expected tag and package set`);
        }
        console.log(release.url);
        return;
    }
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
    if (release.isDraft || release.isPrerelease !== development || !await readTag()) {
        throw new Error(`GitHub did not publish ${tag} in the requested channel`);
    }
    await requireAssets(release.id);
    console.log(release.url);
}
