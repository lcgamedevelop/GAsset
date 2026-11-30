import { readFile, stat } from "node:fs/promises";
import { join } from "node:path";

export const repository = "lcgamedevelop/GAsset";
export const desktopTargets = ["windows-amd64", "windows-arm64", "darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64"];

const versionPattern = /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/;
const runNumberPattern = /^[1-9]\d*$/;

export function releaseProfile(config, channel, devBuild) {
    if (!versionPattern.test(config.version)) {
        throw new Error("mygo.json must specify a three-component version");
    }
    switch (channel) {
    case "stable":
        if (devBuild !== undefined) throw new Error("--dev-build requires the development channel");
        return { channel, name: config.name, identifier: config.identifier, version: config.version,
            tagPrefix: "v", assetStem: "GAsset", slug: "gasset" };
    case "development":
        if (!runNumberPattern.test(devBuild ?? "")) {
            throw new Error("The development channel requires a positive --dev-build number");
        }
        return { channel, name: `${config.name} Dev`, identifier: `${config.identifier}.dev`,
            version: `${config.version}-dev.${devBuild}`, tagPrefix: "dev-v", assetStem: "GAsset-Dev", slug: "gasset-dev" };
    default:
        throw new Error(`Unknown release channel: ${channel}`);
    }
}

export function updateTag(profile) {
    return profile.tagPrefix + profile.version;
}

export function stableTagVersion(tag) {
    const version = tag?.startsWith("v") ? tag.slice(1) : "";
    return versionPattern.test(version) ? version : undefined;
}

export function isNewerStableTag(tag, candidateVersion) {
    const version = stableTagVersion(tag);
    if (version === undefined) return false;
    const candidate = candidateVersion.split(".").map(BigInt);
    const published = version.split(".").map(BigInt);
    for (const [index, component] of published.entries()) {
        if (component !== candidate[index]) return component > candidate[index];
    }
    return false;
}

export function downloadName(profile, target) {
    if (target.startsWith("windows-")) return `${profile.assetStem}-${profile.version}-${target}.zip`;
    return updateArchiveName(profile, target);
}

export function publishedAssetsComplete(profile, files, requiredNames) {
    const required = new Set(requiredNames);
    const signed = desktopTargets.some(target => files.some(file => file.name === `update-${target}.json`));
    if (signed) {
        for (const target of desktopTargets) {
            required.add(`update-${target}.json`);
            required.add(updateArchiveName(profile, target));
        }
    }
    const names = new Set(files.map(file => file.name));
    return names.size === files.length && [...required].every(name => names.has(name)) &&
        files.every(file => (required.has(file.name) || signed && file.name.endsWith(".delta")) &&
            file.state === "uploaded" && file.size > 0 && /^sha256:[0-9a-f]{64}$/.test(file.digest));
}

function updateArchiveName(profile, target) {
    return `${profile.slug}-${profile.version}-${target}.tar.gz`;
}

export function normalizeReleaseNotes(notes) {
    return notes.replace(/\r\n/g, "\n").replace(/^## /gm, "### ").trim();
}

export async function updateAssets(directory, target, profile, notes) {
    const manifestName = `update-${target}.json`;
    const manifest = JSON.parse(await readFile(join(directory, manifestName), "utf8"));
    if (manifest.version !== profile.version || !manifest.notes?.trim() ||
        notes !== undefined && manifest.notes !== notes) {
        throw new Error(`The ${target} update manifest has the wrong version or release notes`);
    }
    const releaseURL = `https://github.com/${repository}/releases/download/${updateTag(profile)}/`;
    const assets = new Set([manifestName]);
    for (const file of [manifest, ...(manifest.deltas ?? [])]) {
        const name = file.url?.startsWith(releaseURL) ? file.url.slice(releaseURL.length) : "";
        const expected = file === manifest ? name === updateArchiveName(profile, target) : /^[A-Za-z0-9._-]+\.delta$/.test(name);
        if (!expected || !file.signature || !(file.size > 0) ||
            assets.has(name) || (await stat(join(directory, name))).size !== file.size) {
            throw new Error(`The update manifest references an invalid ${target} release file`);
        }
        assets.add(name);
    }
    return [...assets];
}
