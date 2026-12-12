import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { tmpdir } from "node:os";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { desktopTargets, downloadName, isNewerStableTag, releaseComponents, releaseProfile, updateTag } from "./release-profile.mjs";
import { officialRoster } from "./prepare-providers.mjs";
import { toolEnvironment } from "./component-build.mjs";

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
        "GAsset-Dev-windows-amd64.exe", "GAsset-Dev-windows-arm64.exe",
        "GAsset-Dev-host-darwin-amd64.tar.gz", "GAsset-Dev-host-darwin-arm64.tar.gz",
        "GAsset-Dev-host-linux-amd64.tar.gz", "GAsset-Dev-host-linux-arm64.tar.gz",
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

test("each release target has an independent host, runtime, asset and plugin file", () => {
    const profile = releaseProfile(config, "stable");
    const inventory = releaseComponents(profile, ["git", "unity"]);
    assert.equal(inventory.length, 30);
    assert.equal(new Set(inventory.map(entry => entry.name)).size, 30);
    assert.deepEqual(inventory.filter(entry => entry.target === "windows-amd64").map(entry => entry.name), [
        "GAsset-windows-amd64.exe", "GAsset-runtime-windows-amd64.zip", "GAsset-assets-windows-amd64.zip",
        "git-windows-amd64.zip", "unity-windows-amd64.zip",
    ]);
});

test("the runner-local bundle requires all six downloads from the selected revision", async t => {
    const directory = await temporaryDirectory(t);
    const git = args => execFileSync("git", args, { cwd: root, encoding: "utf8", windowsHide: true }).trim();
    const revision = git(["rev-parse", "HEAD"]);
    const profile = releaseProfile(JSON.parse(git(["show", `${revision}:mygo.json`])), "stable");
    const tag = updateTag(profile);
    const linuxARM = downloadName(profile, "linux-arm64");
    const roster = await officialRoster(root, desktopTargets[0], "stable", toolEnvironment());
    const inventory = releaseComponents(profile, roster.packages.map(entry => entry.id));
    const assetNames = ["LICENSE", "THIRD_PARTY_NOTICES.md", "install.sh", "release-notes.md",
        ...inventory.map(entry => entry.name)].sort();
    const content = "fixture\n";
    const digest = createHash("sha256").update(content).digest("hex");
    await Promise.all(assetNames.map(name => writeFile(join(directory, name), content)));
    await writeFile(join(directory, "SHA256SUMS"), assetNames.map(name => `${digest}  ${name}\n`).join(""));
    const receipt = { channel: "stable", tag, version: profile.version, revision, layout_version: 1,
        artifacts: inventory.map(entry => ({ ...entry, size: Buffer.byteLength(content), digest: `sha256:${digest}` })) };
    await writeFile(join(directory, "release.json"), JSON.stringify(receipt));
    const verify = () => spawnSync(process.execPath, [script, "verify", "--channel", "stable", "--revision", revision,
        "--output", directory], { cwd: root, encoding: "utf8", windowsHide: true });
    const complete = verify();
    assert.equal(complete.status, 0, complete.stderr);

    await writeFile(join(directory, "release.json"), JSON.stringify({ ...receipt, channel: "development" }));
    assert.match(verify().stderr, /provenance does not match/);
    await writeFile(join(directory, "release.json"), JSON.stringify(receipt));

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
