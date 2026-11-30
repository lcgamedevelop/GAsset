const frontMatter = /^([^\S\n]*)---[^\S\n]*\n(?:[\s\S]*?\n)?\1---[^\S\n]*(?:\n|$)/;
const directives = /%%\{[\s\S]*?\}%%/g;
const comments = /^\s*%%(?!\{)[^\n]+\n?/gm;

function omit(parts, pattern) {
    const text = parts.map(part => part.text).join("");
    let index = 0;
    let offset = 0;
    const kept = [];
    const take = (start, end) => {
        while (index < parts.length && offset < end) {
            const part = parts[index];
            const next = offset + part.text.length;
            const from = Math.max(0, start - offset);
            const to = Math.min(part.text.length, end - offset);
            if (to > from) kept.push({ text: part.text.slice(from, to), start: part.start + from });
            if (next > end) break;
            offset = next;
            index += 1;
        }
    };
    let start = 0;
    for (const match of text.matchAll(pattern)) {
        take(start, match.index);
        start = match.index + match[0].length;
    }
    take(start, text.length);
    return kept;
}

function sourcePosition(source, offset) {
    const before = source.slice(0, offset);
    const line = 1 + (before.match(/\n/g) ?? []).length;
    const column = 1 + [...before.slice(before.lastIndexOf("\n") + 1)].length;
    return { line, column };
}

function parserPosition(source, contentStart, hash, fallbackLine) {
    // Mermaid parses without front matter, directives or ordinary comments.
    // Keep original character offsets while applying those location-only transformations.
    let parts = [{ text: source.slice(contentStart), start: contentStart }];
    parts = omit(omit(omit(parts, directives), comments), /^\s+/g);
    const clean = parts.map(part => part.text).join("");
    const lines = clean.split("\n");
    const line = Math.min(Math.max(1, (hash?.line ?? fallbackLine - 1) + 1), lines.length);
    let offset = 0;
    for (let index = 0; index < line - 1; index++) offset += lines[index].length + 1;
    const row = lines[line - 1];
    const lastTokenEnd = hash?.loc?.last_line === line ? hash.loc.last_column : 0;
    const token = typeof hash?.text === "string" ? hash.text : "";
    const nextToken = token ? row.indexOf(token, lastTokenEnd) : -1;
    offset += nextToken >= 0 ? nextToken : Math.min(lastTokenEnd, row.length);
    for (const part of parts) {
        if (offset < part.text.length) return sourcePosition(source, part.start + offset);
        offset -= part.text.length;
    }
    return sourcePosition(source, source.length);
}

export function mermaidDiagnostic(error, body, firstLine = 1) {
    const source = body.replace(/^\ufeff/, "").replace(/\r\n?/g, "\n");
    const contentStart = source.match(frontMatter)?.[0].length ?? 0;
    const raw = error instanceof Error ? error.message : String(error);
    const lines = raw.trim().split("\n");
    const parserLine = Number(lines[0]?.match(/^(?:Parse|Lexical) error on line (\d+)/)?.[1] ?? 1);
    let line = 1;
    let column = 1;
    let message = lines[0] || "Invalid Mermaid source";
    if (error?.name === "YAMLException" && error.mark) {
        line = error.mark.line + 2;
        column = error.mark.column + 1;
        message = error.reason || message;
    } else if (error?.hash || /^(?:Parse|Lexical) error on line /.test(message)) {
        ({ line, column } = parserPosition(source, contentStart, error?.hash, parserLine));
        if (error?.hash?.text && !/^\s+$/.test(error.hash.text)) {
            message = `Unexpected ${JSON.stringify(error.hash.text)}`;
        } else if (error?.hash?.token === 1 || error?.hash?.token === "EOF") {
            message = "Unexpected end of input";
        } else if (lines.at(-1)?.startsWith("Expecting ")) {
            message = lines.at(-1);
        }
    } else if (error?.name === "UnknownDiagramError") {
        message = "Expected a Mermaid diagram";
    }
    return { line: line + firstLine - 1, column, severity: "error", message: message.slice(0, 512) };
}
