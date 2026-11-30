import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { checkedPullRequest, mergedPromotion, recordPromotionCheck, verifyPromotionCheck, verifyRecordedPromotion } from "./release-check.mjs";
import { gitAt, releaseNotes } from "./release-git.mjs";
import { desktopTargets, downloadName, publishedAssetsComplete, releaseProfile, repository } from "./release-profile.mjs";

const config = { name: "GAsset", identifier: "com.lcgamedevelop.gasset.mygo", version: "0.1.1" };
const repo = { full_name: repository };

function opened(base, head, baseRef = "main", headRef = "dev") {
    return { action: "opened", pull_request: { number: 75,
        base: { sha: base, ref: baseRef, repo }, head: { sha: head, ref: headRef, repo } } };
}

async function fixture(t) {
    const dir = await mkdtemp(join(tmpdir(), "gasset-release-flow-"));
    t.after(() => rm(dir, { recursive: true, force: true }));
    const git = gitAt(dir);
    await git("init", "-b", "main");
    await git("config", "user.name", "GAsset Test");
    await git("config", "user.email", "gasset-test@example.invalid");
    await git("config", "commit.gpgSign", "false");
    const version = async (value, subject) => {
        await writeFile(join(dir, "mygo.json"), JSON.stringify({ ...config, version: value }));
        await git("add", "mygo.json");
        await git("commit", "-m", subject);
        return git("rev-parse", "HEAD");
    };
    await version("0.1.0", "First published baseline");
    await git("tag", "v0.1.0");
    const base = await version(config.version, "Current published baseline");
    await git("tag", "v0.1.1");
    const change = async (path, subject) => {
        await writeFile(join(dir, path), `${subject}\n`);
        await git("add", path);
        await git("commit", "-m", subject);
        return git("rev-parse", "HEAD");
    };
    return { git, base, version, change };
}

test("a dev promotion must advance the stable version and match the checked merge tree", async t => {
    const { git, base, version, change } = await fixture(t);
    await git("switch", "-c", "dev");
    const unversioned = await change("feature.md", "Add feature");
    await git("switch", "-c", "test-unchanged", "main");
    await git("merge", "--no-ff", "-m", "Preview unchanged version", "dev");
    await assert.rejects(checkedPullRequest(git, opened(base, unversioned), repository), /Advance mygo.json/);

    await git("switch", "dev");
    const head = await version("0.2.0", "Prepare the promoted version");
    await git("switch", "-c", "test-promotion", "main");
    await git("merge", "--no-ff", "-m", "Prospective GitHub merge", "dev");
    const candidate = await git("rev-parse", "HEAD");
    const request = opened(base, head);
    await assert.rejects(checkedPullRequest(git, opened(unversioned, head), repository), /head or base/);
    const check = { ...await checkedPullRequest(git, request, repository), runID: "1234", attempt: 2 };
    assert.equal(check.promotion, true);

    await git("switch", "main");
    await git("merge", "--no-ff", "-m", "Promote dev after approval", "dev");
    const merged = await git("rev-parse", "HEAD");
    assert.notEqual(merged, candidate);
    const event = { action: "closed", pull_request: { ...request.pull_request,
        base: { ...request.pull_request.base, sha: merged }, merged: true, merge_commit_sha: merged } };
    const promotion = await mergedPromotion(git, event, repository, merged);
    assert.equal(promotion.tree, check.tree);
    assert.equal(promotion.base, base);
    const run = { id: 1234, run_attempt: 2, head_sha: head, path: ".github/workflows/go-pr.yml",
        event: "pull_request", status: "completed", conclusion: "success" };
    assert.doesNotThrow(() => verifyPromotionCheck(promotion, check, run));
    assert.throws(() => verifyPromotionCheck(promotion, { ...check, tree: base }, run), /formal merge tree/);
    assert.throws(() => verifyPromotionCheck(promotion, check, { ...run, conclusion: "failure" }), /complete successfully/);
    assert.throws(() => verifyPromotionCheck(promotion, check, { ...run, run_attempt: 3 }), /complete successfully/);
    await assert.rejects(mergedPromotion(git, event, repository, candidate), /actual merge revision/);
    await assert.rejects(mergedPromotion(git, { ...event, pull_request: { ...event.pull_request, merged: false } }, repository, merged),
        /merged dev pull request/);
});

test("a topic going into dev is checked at its current base with the existing version", async t => {
    const { git, base, change } = await fixture(t);
    await git("branch", "dev");
    await git("switch", "-c", "topic");
    const head = await change("topic.md", "Ordinary dev change");
    await git("switch", "dev");
    await git("merge", "--no-ff", "-m", "Prospective topic merge", "topic");
    const request = opened(base, head, "dev", "topic");
    const check = await checkedPullRequest(git, request, repository);
    assert.equal(check.promotion, false);
    assert.equal(check.head, head);
    request.pull_request.head.repo = { full_name: "another-owner/GAsset" };
    await assert.rejects(checkedPullRequest(git, request, repository), /trusted GAsset pull request/);
});

test("a canceled rerun preserves the successful test for the same merge tree", async t => {
    const directory = await mkdtemp(join(tmpdir(), "gasset-release-check-"));
    t.after(() => rm(directory, { recursive: true, force: true }));
    const merge = { repository, pullRequest: 75, head: "a".repeat(40), base: "b".repeat(40), tree: "c".repeat(40) };
    const checkedAttempts = [];
    const readRun = async (id, attempt) => {
        assert.equal(id, "1234");
        checkedAttempts.push(attempt);
        return { id: 1234, run_attempt: Number(attempt), head_sha: merge.head, path: ".github/workflows/go-pr.yml",
            event: "pull_request", status: "completed", conclusion: attempt === "1" ? "success" : "cancelled" };
    };
    await assert.rejects(verifyRecordedPromotion(directory, merge, readRun), /No self-hosted test result/);
    await recordPromotionCheck(directory, merge, "1234", "1");
    await recordPromotionCheck(directory, merge, "1234", "2");
    const proof = await verifyRecordedPromotion(directory, merge, readRun);
    assert.equal(proof.attempt, 1);
    assert.deepEqual(checkedAttempts, ["2", "1"]);
});

test("stable release notes select a published ancestor and include individual dev commits", async t => {
    const { git, version, change } = await fixture(t);
    await git("switch", "-c", "unrelated");
    await change("independent.md", "Unrelated release line");
    await git("tag", "v0.1.9");
    await git("switch", "-c", "dev", "main");
    const feature = await change("feature.md", "Add the first dev feature");
    const fix = await change("fix.md", "Fix the second dev change");
    await git("tag", "v0.1.5");
    await version("0.2.0", "Prepare stable 0.2.0");
    await git("switch", "main");
    await git("merge", "--no-ff", "-m", "Promote dev to main", "dev");
    const revision = await git("rev-parse", "HEAD");
    const profile = releaseProfile({ ...config, version: "0.2.0" }, "stable");
    const published = ["v0.1.9", "v0.1.0", "v0.1.1", "dev-v0.2.0-dev.14"];
    const notes = await releaseNotes(git, profile, revision, "", published);
    assert.match(notes, /Add the first dev feature/);
    assert.match(notes, /Fix the second dev change/);
    assert.match(notes, /Promote dev to main/);
    assert.ok(notes.indexOf(feature) < notes.indexOf(fix));
    assert.doesNotMatch(notes, /baseline|Unrelated release line/);
    await assert.rejects(releaseNotes(git, profile, revision, "v0.1.5", published), /published stable version tag/);
    await assert.rejects(releaseNotes(git, profile, revision, "v0.1.9", published), /ancestor/);
});

test("retry verification accepts the original uploaded package set and its optional deltas", () => {
    const profile = releaseProfile(config, "stable");
    const required = ["SHA256SUMS", ...desktopTargets.map(target => downloadName(profile, target))];
    const file = name => ({ name, size: 42, state: "uploaded", digest: `sha256:${"a".repeat(64)}` });
    const uploaded = required.map(file);
    assert.equal(publishedAssetsComplete(profile, uploaded, required), true);
    assert.equal(publishedAssetsComplete(profile, uploaded.slice(1), required), false);
    const signed = new Set(required);
    for (const target of desktopTargets) {
        signed.add(`update-${target}.json`);
        signed.add(`gasset-0.1.1-${target}.tar.gz`);
    }
    signed.add("previous-update.delta");
    assert.equal(publishedAssetsComplete(profile, [...signed].map(file), required), true);
    signed.delete("update-linux-arm64.json");
    assert.equal(publishedAssetsComplete(profile, [...signed].map(file), required), false);
});
