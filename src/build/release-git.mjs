import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { isNewerStableTag, normalizeReleaseNotes, stableTagVersion, updateTag } from "./release-profile.mjs";

const exec = promisify(execFile);

export function gitAt(directory) {
    return async (...args) => (await exec("git", args, { cwd: directory, windowsHide: true, maxBuffer: 8 << 20 })).stdout.trim();
}

async function publishedBase(git, profile, revision, previousTag, publishedTags) {
    const tag = updateTag(profile);
    const earlier = candidate => {
        const version = stableTagVersion(candidate);
        return version !== undefined && isNewerStableTag(tag, version);
    };
    const reachableCommit = async candidate => {
        const commit = await git("rev-parse", "--verify", `refs/tags/${candidate}^{commit}`);
        if (commit === revision) return;
        try {
            await git("merge-base", "--is-ancestor", commit, revision);
            return commit;
        } catch (error) {
            if (error.code !== 1) throw error;
        }
    };

    if (previousTag) {
        if (!earlier(previousTag) || publishedTags && !publishedTags.includes(previousTag)) {
            throw new Error("--previous-release must be an earlier published stable version tag");
        }
        const base = await reachableCommit(previousTag);
        if (!base) throw new Error("The previous stable release must be an ancestor of the selected revision");
        return base;
    }

    let bestVersion;
    let base;
    for (const candidate of publishedTags ?? []) {
        if (!earlier(candidate) || bestVersion !== undefined && !isNewerStableTag(candidate, bestVersion)) continue;
        const commit = await reachableCommit(candidate);
        if (!commit) continue;
        bestVersion = stableTagVersion(candidate);
        base = commit;
    }
    return base;
}

export async function releaseNotes(git, profile, revision, previousTag, publishedTags) {
    const options = ["--reverse", "--topo-order", "--format=### %s%n%nCommit `%H`%n%n%b"];
    let range = revision;
    if (profile.channel === "development") {
        if (previousTag) throw new Error("--previous-release is available only for the stable channel");
        options.push("-1");
    } else {
        const base = await publishedBase(git, profile, revision, previousTag, publishedTags);
        if (base) range = `${base}..${revision}`;
    }
    const notes = normalizeReleaseNotes(await git("log", ...options, range, "--"));
    if (!notes) throw new Error("The release revision has no new commits for the release notes");
    return notes;
}
