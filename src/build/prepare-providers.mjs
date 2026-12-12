import { execFile } from "node:child_process";
import { mkdir, mkdtemp, rm } from "node:fs/promises";
import { join } from "node:path";
import { promisify } from "node:util";
import { prepareMediaDecoder } from "./media-decoder.mjs";

const go = promisify(execFile);

export async function officialRoster(root, target, channel, env) {
    const { stdout } = await go("go", ["run", "./src/build/provider-bundle", "roster", target, channel], {
        cwd: root, windowsHide: true, env,
    });
    return JSON.parse(stdout);
}

export async function prepareProvider(root, target, id, destination, scratch, env) {
    await mkdir(destination, { recursive: true });
    const stage = await mkdtemp(join(scratch, "worker-"));
    try {
        const [GOOS, GOARCH] = target.split("-");
        const worker = join(stage, GOOS === "windows" ? "worker.exe" : "worker");
        const entry = id === "git" ? "./src/plugins/gitworker/cmd" : `./src/plugins/builtin/cmd/${id}`;
        const options = { cwd: root, windowsHide: true, env };
        console.log(`Build ${entry} for ${target}`);
        await go("go", ["build", "-trimpath", "-ldflags=-s -w", "-o", worker, entry], {
            ...options, env: { ...env, GOOS, GOARCH },
        });
        const decoder = id === "production-media" ? await prepareMediaDecoder(root, target) : stage;
        const archive = join(destination, `${id}-${target}.zip`);
        await go("go", ["run", "./src/build/provider-bundle", "archive", `${GOOS}/${GOARCH}`, id, archive, worker, decoder], options);
        return archive;
    } finally {
        await rm(stage, { recursive: true, force: true });
    }
}
