const frontMatterFence = /^([ \t]*)---[ \t]*(?:\r\n?|\n)/;
const titleEntry = /^( *)(?:title|'title'|"title") *:(?:[ \t].*|)$/;

// Mermaid renders the title from frontmatter. A title-only block mapping carries
// no rendering settings. Leave other metadata forms and inline directives alone.
export function usesDefaultClassTitle(source) {
    source = source.replace(/^\ufeff/, "");
    const opening = frontMatterFence.exec(source);
    if (!opening) return false;

    const lines = source.slice(opening[0].length).split(/\r\n?|\n/);
    const indentation = opening[1];
    let titleIndent;
    for (const [index, raw] of lines.entries()) {
        if (raw.startsWith(indentation) && raw.slice(indentation.length).trimEnd() === "---") {
            return titleIndent !== undefined && !lines.slice(index + 1).some(line => line.includes("%%{"));
        }
        if (raw.trim() === "" || raw.trimStart().startsWith("#")) continue;
        if (!raw.startsWith(indentation)) return false;

        const line = raw.slice(indentation.length);
        if (titleIndent === undefined) {
            const title = titleEntry.exec(line);
            if (!title) return false;
            titleIndent = title[1].length;
        } else if (line.length - line.trimStart().length <= titleIndent) {
            return false;
        }
    }
    return false;
}
