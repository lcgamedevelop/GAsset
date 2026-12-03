import { readFile } from "node:fs/promises";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { buildComponents, currentTarget } from "./component-build.mjs";
import { desktopTargets, releaseProfile } from "./release-profile.mjs";

const { values } = parseArgs({
    options: {
        target: { type: "string" },
        channel: { type: "string", default: "stable" },
        "dev-build": { type: "string" },
        project: { type: "string" },
        output: { type: "string" },
        component: { type: "string" },
        plugin: { type: "string" },
        help: { type: "boolean", short: "h" },
    },
});
if (values.help) {
    console.log("Usage: node src/build/package.mjs [--target <platform>] [--channel development --dev-build <number>]");
    console.log("       [--project <directory>] [--output <directory>] [--component host|runtime|assets|plugin]");
    console.log("       Pass --plugin <id> for a plugin build. Omit --component to build a complete installation.");
    console.log("Platforms: " + desktopTargets.join(", "));
    process.exit(0);
}

const root = resolve(values.project ?? resolve(dirname(fileURLToPath(import.meta.url)), "../.."));
const [defaultOS, defaultArch] = currentTarget.split("-");
const target = values.target ?? `${process.env.GOOS || defaultOS}-${process.env.GOARCH || defaultArch}`;
if (!desktopTargets.includes(target)) throw new Error("Unsupported target: " + target);
if (values.component !== undefined && !["host", "runtime", "assets", "plugin"].includes(values.component)) {
    throw new Error("Unknown build component: " + values.component);
}
const component = values.component ?? "all";
if (component === "plugin" ? !values.plugin : values.plugin !== undefined) {
    throw new Error("Use --component plugin with --plugin <id>");
}
const config = JSON.parse(await readFile(join(root, "mygo.json"), "utf8"));
const profile = releaseProfile(config, values.channel, values["dev-build"]);
const defaultOutput = join(root, "build", "go-port-packages");
const output = resolve(values.output ?? (profile.channel === "development" ? join(defaultOutput, "dev") : defaultOutput));
try {
    const artifacts = await buildComponents({ root, config, profile, target, output, component, plugin: values.plugin });
    console.log(JSON.stringify({ platform: target, component, artifacts }));
} catch (error) {
    if (error.stdout) process.stderr.write(error.stdout);
    if (error.stderr) process.stderr.write(error.stderr);
    throw error;
}
