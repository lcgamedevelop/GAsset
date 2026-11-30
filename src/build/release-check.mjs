import { execFile } from "node:child_process";
import { appendFile, mkdir, readFile, readdir, rename, rm, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { gitAt } from "./release-git.mjs";
import { isNewerStableTag, releaseProfile, updateTag } from "./release-profile.mjs";

const exec = promisify(execFile);
const shaPattern = /^[0-9a-f]{40}$/;
const runNumberPattern = /^[1-9]\d*$/;
const checkNamePattern = /^([1-9]\d*)-([1-9]\d*)\.json$/;

function requestFrom(event, repository) {
    const request = event.pull_request;
    if (!request || !Number.isSafeInteger(request.number) || request.number < 1 ||
        request.head?.repo?.full_name !== repository || request.base?.repo?.full_name !== repository ||
        !shaPattern.test(request.head.sha) || !shaPattern.test(request.base.sha) ||
        !["dev", "main"].includes(request.base.ref)) {
        throw new Error("Expected a trusted GAsset pull request into dev or main");
    }
    return request;
}

async function mergeTree(git, revision = "HEAD") {
    const [commit, tree, base, head, ...extra] = (await git("show", "-s", "--format=%H %T %P", revision)).split(" ");
    if (![commit, tree, base, head].every(value => shaPattern.test(value)) || extra.length > 0) {
        throw new Error("Expected a two-parent merge commit for the pull request");
    }
    return { commit, tree, base, head };
}

function promotion(request) {
    return request.base.ref === "main" && request.head.ref === "dev";
}

export async function checkedPullRequest(git, event, repository) {
    const request = requestFrom(event, repository);
    const result = await mergeTree(git);
    if (result.head !== request.head.sha || result.base !== request.base.sha) {
        throw new Error("The tested merge differs from the pull request head or base. Refresh the pull request check.");
    }
    if (promotion(request) || request.base.ref === "main" && request.head.ref.startsWith("hotfix/")) {
        const profileAt = async revision => releaseProfile(JSON.parse(await git("show", `${revision}:mygo.json`)), "stable");
        const base = await profileAt(result.base);
        const candidate = await profileAt(result.commit);
        const tag = updateTag(candidate);
        if (!isNewerStableTag(tag, base.version)) {
            throw new Error(`Advance mygo.json from ${base.version} before merging this release pull request`);
        }
        if (await git("tag", "--list", tag)) throw new Error(`The stable tag ${tag} already exists`);
    }
    return { repository, pullRequest: request.number, head: result.head, base: result.base, tree: result.tree, promotion: promotion(request) };
}

export async function mergedPromotion(git, event, repository, revision) {
    const request = requestFrom(event, repository);
    if (event.action !== "closed" || request.merged !== true || !promotion(request) ||
        !shaPattern.test(revision) || revision !== request.merge_commit_sha) {
        throw new Error("Expected the actual merge revision of a merged dev pull request into main");
    }
    const result = await mergeTree(git, revision);
    if (result.head !== request.head.sha || await git("rev-parse", "HEAD") !== revision) {
        throw new Error("The checked out stable revision does not preserve the merged dev head");
    }
    return { repository, pullRequest: request.number, head: result.head, base: result.base, tree: result.tree };
}

export function verifyPromotionCheck(merge, check, run) {
    if (Object.entries(merge).some(([key, value]) => check[key] !== value)) {
        throw new Error("The formal merge tree differs from the verified pull request tree");
    }
    if (String(run.id) !== check.runID || run.run_attempt !== check.attempt || run.head_sha !== check.head ||
        run.event !== "pull_request" || run.path !== ".github/workflows/go-pr.yml" ||
        run.status !== "completed" || run.conclusion !== "success") {
        throw new Error("The recorded Linux full suite attempt did not complete successfully for the selected dev head");
    }
}

function checkDirectory(root, { pullRequest, head, base }) {
    return join(root, "pull-request-tests", String(pullRequest), `${head}-${base}`);
}

export async function recordPromotionCheck(root, result, runID, attempt) {
    if (!runNumberPattern.test(runID) || !runNumberPattern.test(attempt)) {
        throw new Error("Expected a GitHub Actions run ID and attempt");
    }
    const directory = checkDirectory(root, result);
    const path = join(directory, `${runID}-${attempt}.json`);
    const staged = `${path}.tmp`;
    await mkdir(directory, { recursive: true });
    try {
        await writeFile(staged, `${JSON.stringify({ ...result, runID, attempt: Number(attempt) })}\n`);
        await rename(staged, path);
    } finally {
        await rm(staged, { force: true });
    }
}

export async function verifyRecordedPromotion(root, merge, readRun) {
    const directory = checkDirectory(root, merge);
    const entries = await readdir(directory).catch(error => {
        if (error.code !== "ENOENT") throw error;
        return [];
    });
    let failure;
    for (const entry of entries.sort().reverse()) {
        const identity = checkNamePattern.exec(entry);
        if (!identity) continue;
        const [, runID, attempt] = identity;
        try {
            const check = JSON.parse(await readFile(join(directory, entry), "utf8"));
            if (check.runID !== runID || check.attempt !== Number(attempt)) {
                throw new Error("The recorded pull request test identity does not match its file");
            }
            verifyPromotionCheck(merge, check, await readRun(runID, attempt));
            return check;
        } catch (error) {
            failure ??= error;
        }
    }
    throw failure ?? new Error(`No self-hosted test result for PR #${merge.pullRequest} at the merged head and base`);
}

async function run() {
    const { GITHUB_EVENT_PATH, GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_RUN_ATTEMPT, GITHUB_STEP_SUMMARY,
        GASSET_CI_ROOT } = process.env;
    if (!GITHUB_EVENT_PATH || !GITHUB_REPOSITORY || !GASSET_CI_ROOT) throw new Error("Expected GitHub Actions runner metadata");
    const event = JSON.parse(await readFile(GITHUB_EVENT_PATH, "utf8"));
    const [operation, revision] = process.argv.slice(2);
    const git = gitAt(process.cwd());
    if (operation === "record") {
        const result = await checkedPullRequest(git, event, GITHUB_REPOSITORY);
        if (result.promotion) await recordPromotionCheck(GASSET_CI_ROOT, result, GITHUB_RUN_ID, GITHUB_RUN_ATTEMPT);
        console.log(`Verified PR #${result.pullRequest} at ${result.head} on ${result.base} with tree ${result.tree}`);
        if (GITHUB_STEP_SUMMARY) {
            await appendFile(GITHUB_STEP_SUMMARY, `### Tested pull request merge\n\n- Head commit \`${result.head}\`\n- Base commit \`${result.base}\`\n- Tree \`${result.tree}\`\n`);
        }
    } else if (operation === "verify") {
        const merge = await mergedPromotion(git, event, GITHUB_REPOSITORY, revision);
        const check = await verifyRecordedPromotion(GASSET_CI_ROOT, merge, async (runID, attempt) => {
            const { stdout } = await exec("gh", ["api", `repos/${GITHUB_REPOSITORY}/actions/runs/${runID}/attempts/${attempt}`]);
            return JSON.parse(stdout);
        });
        console.log(`Formal merge ${revision} matches Linux full suite run ${check.runID} attempt ${check.attempt}`);
    } else {
        throw new Error("Expected record or verify for release checks");
    }
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) await run();
