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
    if (target.startsWith("windows-")) return `${profile.assetStem}-${target}.exe`;
    return `${profile.assetStem}-host-${target}.tar.gz`;
}

export function releaseComponents(profile, plugins) {
    return desktopTargets.flatMap(target => [
        { target, component: "host", name: downloadName(profile, target) },
        { target, component: "runtime", name: `${profile.assetStem}-runtime-${target}.zip` },
        { target, component: "assets", name: `${profile.assetStem}-assets-${target}.zip` },
        ...plugins.map(plugin => ({ target, component: "plugin", plugin, name: `${plugin}-${target}.zip` })),
    ]);
}

export function publishedAssetsComplete(files, requiredNames) {
    const required = new Set(requiredNames);
    const names = new Set(files.map(file => file.name));
    return names.size === files.length && [...required].every(name => names.has(name)) &&
        files.every(file => required.has(file.name) &&
            file.state === "uploaded" && file.size > 0 && /^sha256:[0-9a-f]{64}$/.test(file.digest));
}

export function normalizeReleaseNotes(notes) {
    return notes.replace(/\r\n/g, "\n").replace(/^## /gm, "### ").trim();
}
