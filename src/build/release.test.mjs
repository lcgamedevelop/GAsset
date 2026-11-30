import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { tmpdir } from "node:os";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { desktopTargets, downloadName, isNewerStableTag, releaseProfile, repository, updateAssets, updateTag } from "./release-profile.mjs";

const config = { name: "GAsset", identifier: "com.lcgamedevelop.gasset.mygo", version: "0.0.1" };
const script = fileURLToPath(new URL("release.mjs", import.meta.url));
const root = resolve(dirname(script), "../..");

test("stable and development keep separate identities and publish the same six targets", () => {
    const stable = releaseProfile(config, "stable");
    const development = releaseProfile(config, "development", "37");
    assert.equal(updateTag(stable), "v0.0.1");
    assert.equal(updateTag(development), "dev-v0.0.1-dev.37");
    assert.equal(development.name, "GAsset Dev");
    assert.equal(development.identifier, "com.lcgamedevelop.gasset.mygo.dev");
    assert.deepEqual(desktopTargets, ["windows-amd64", "windows-arm64", "darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64"]);
    assert.deepEqual(desktopTargets.map(target => downloadName(development, target)), [
        "GAsset-Dev-0.0.1-dev.37-windows-amd64.zip", "GAsset-Dev-0.0.1-dev.37-windows-arm64.zip",
        "gasset-dev-0.0.1-dev.37-darwin-amd64.tar.gz", "gasset-dev-0.0.1-dev.37-darwin-arm64.tar.gz",
        "gasset-dev-0.0.1-dev.37-linux-amd64.tar.gz", "gasset-dev-0.0.1-dev.37-linux-arm64.tar.gz",
    ]);
    for (const target of desktopTargets) assert.notEqual(downloadName(stable, target), downloadName(development, target));
    assert.throws(() => releaseProfile(config, "stable", "37"), /requires the development channel/);
    assert.throws(() => releaseProfile(config, "development", "0"), /positive/);
});

test("a historical stable release cannot displace a newer Latest release", () => {
    assert.equal(isNewerStableTag("v0.10.0", "0.9.8"), true);
    assert.equal(isNewerStableTag("v0.1.0", "0.0.1"), true);
    assert.equal(isNewerStableTag("v0.0.2", "0.0.2"), false);
    assert.equal(isNewerStableTag("v1.1.1", "2.0.0"), false);
    assert.equal(isNewerStableTag("dev-v2.0.0-dev.17", "0.0.1"), false);
});

test("a development manifest must point to the matching development tag and target", async t => {
    const directory = await temporaryDirectory(t);
    const profile = releaseProfile(config, "development", "37");
    const target = "linux-arm64";
    const download = downloadName(profile, target);
    const manifestName = `update-${target}.json`;
    const manifest = { version: profile.version, notes: "### Fix", size: 4, signature: "fixture" };
    await writeFile(join(directory, download), "test");
    const save = tag => writeFile(join(directory, manifestName), JSON.stringify({
        ...manifest, url: `https://github.com/${repository}/releases/download/${tag}/${download}`,
    }));

    await save(updateTag(profile));
    assert.deepEqual(await updateAssets(directory, target, profile, manifest.notes), [manifestName, download]);
    await save("v0.0.1");
    await assert.rejects(updateAssets(directory, target, profile, manifest.notes), /invalid linux-arm64 release file/);
});

test("the runner-local bundle requires all six downloads from the selected revision", async t => {
    const directory = await temporaryDirectory(t);
    const git = args => execFileSync("git", args, { cwd: root, encoding: "utf8", windowsHide: true }).trim();
    const revision = git(["rev-parse", "HEAD"]);
    const profile = releaseProfile(JSON.parse(git(["show", `${revision}:mygo.json`])), "stable");
    const tag = updateTag(profile);
    const linuxARM = downloadName(profile, "linux-arm64");
    const assetNames = ["LICENSE", "THIRD_PARTY_NOTICES.md", "install.sh", "release-notes.md",
        ...desktopTargets.map(target => downloadName(profile, target))].sort();
    const content = "fixture\n";
    const digest = createHash("sha256").update(content).digest("hex");
    await Promise.all(assetNames.map(name => writeFile(join(directory, name), content)));
    await writeFile(join(directory, "SHA256SUMS"), assetNames.map(name => `${digest}  ${name}\n`).join(""));
    await writeFile(join(directory, "release.json"), JSON.stringify({
        channel: "stable", tag, version: profile.version, revision, signed: false,
    }));
    const verify = () => spawnSync(process.execPath, [script, "verify", "--channel", "stable", "--revision", revision,
        "--output", directory], { cwd: root, encoding: "utf8", windowsHide: true });
    const complete = verify();
    assert.equal(complete.status, 0, complete.stderr);

    await writeFile(join(directory, linuxARM), "changed\n");
    const changed = verify();
    assert.notEqual(changed.status, 0);
    assert.match(changed.stderr, /checksums do not match/);

    await rm(join(directory, linuxARM));
    const incomplete = verify();
    assert.notEqual(incomplete.status, 0);
    assert.match(incomplete.stderr, /linux-arm64\.tar\.gz/);
});

async function temporaryDirectory(t) {
    const directory = await mkdtemp(join(tmpdir(), "gasset-release-test-"));
    t.after(() => rm(directory, { recursive: true, force: true }));
    return directory;
}
