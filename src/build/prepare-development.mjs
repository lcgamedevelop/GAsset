import { readFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { buildComponents, currentTarget } from "./component-build.mjs";
import { releaseProfile } from "./release-profile.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const config = JSON.parse(await readFile(join(root, "mygo.json"), "utf8"));
try {
    await buildComponents({ root, config, profile: releaseProfile(config, "stable"), target: currentTarget,
        output: join(root, "build", "development-layout"), component: "development" });
} catch (error) {
    if (error.stdout) process.stderr.write(error.stdout);
    if (error.stderr) process.stderr.write(error.stderr);
    throw error;
}
