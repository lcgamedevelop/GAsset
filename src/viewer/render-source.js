import mermaid from "mermaid";
import tidyTree from "@mermaid-js/layout-tidy-tree";
import DOMPurify from "dompurify";
import { frameClassTitle } from "./diagram-title-frame.js";
import { usesDefaultClassTitle } from "./diagram-title-source.js";
import { mermaidDiagnostic } from "./mermaid-diagnostics.js";
import diagramFontData from "./fonts/diagram-latin.woff";
import cjkBuckets from "./fonts/cjk-buckets.json";

const svgNamespace = "http://www.w3.org/2000/svg";
const diagramFontFamily = "GAsset Diagram";
const latinFont = { format: "woff", data: diagramFontData, range: "U+0000-052F,U+1E00-1EFF,U+2000-22FF" };
const fontBucketSize = 512;
const cjkFonts = new Map(cjkBuckets.map(bucket => [bucket, null]));

function fontBuckets(text) {
    const buckets = new Set();
    const add = point => {
        const bucket = Math.floor(point / fontBucketSize);
        if (cjkFonts.has(bucket)) buckets.add(bucket);
    };
    for (const char of text) add(char.codePointAt(0));
    for (const entity of text.matchAll(/#([0-9]+);|#x([a-f0-9]+);|\\u([a-f0-9]{4})/gi)) {
        add(entity[1] === undefined ? parseInt(entity[2] ?? entity[3], 16) : Number(entity[1]));
    }
    return buckets;
}

function fontURL({ format, data }) {
    return `url(data:font/${format};base64,${data})`;
}

function loadDiagramFont(font) {
    if (!font.loading) {
        const face = new FontFace(diagramFontFamily, fontURL(font), { unicodeRange: font.range });
        font.loading = face.load().then(loaded => document.fonts.add(loaded));
    }
    return font.loading;
}

async function ensureDiagramFonts(text) {
    const rows = Array.from(fontBuckets(text), bucket => {
        let pending = cjkFonts.get(bucket);
        if (!pending) {
            const start = bucket * fontBucketSize;
            const range = `U+${start.toString(16)}-${(start + fontBucketSize - 1).toString(16)}`;
            const modulePath = `./diagram-cjk/${bucket}.js`;
            pending = import(modulePath).then(async ({ default: fragments }) => {
                const faces = fragments.map(data => ({ format: "woff2", data, range }));
                await Promise.all(faces.map(loadDiagramFont));
                return [bucket, faces];
            });
            cjkFonts.set(bucket, pending);
        }
        return pending;
    });
    const [, ...fonts] = await Promise.all([loadDiagramFont(latinFont), ...rows]);
    return new Map(fonts);
}

function embedDiagramFonts(graphic, fonts) {
    if (!graphic.querySelector("style")?.textContent.includes(diagramFontFamily)) return graphic;
    const text = Array.from(graphic.querySelectorAll("text"), label => label.textContent).join("\n");
    const faces = [latinFont];
    for (const bucket of fontBuckets(text)) {
        if (fonts.has(bucket)) faces.push(...fonts.get(bucket));
    }
    const style = document.createElementNS(graphic.namespaceURI, "style");
    style.textContent = faces.map(font =>
        `@font-face{font-family:"${diagramFontFamily}";src:${fontURL(font)} format("${font.format}");unicode-range:${font.range};}`
    ).join("\n");
    graphic.prepend(style);
    return graphic;
}

mermaid.registerLayoutLoaders(tidyTree);
const mermaidConfig = {
    startOnLoad: false, securityLevel: "strict", maxTextSize: 2_000_000,
    maxEdges: 50_000, layout: "dagre", htmlLabels: false, suppressErrorRendering: true,
    fontFamily: `"${diagramFontFamily}", sans-serif`,
    class: { layout: "elk" },
    mindmap: { layout: "cose-bilkent" }
};
// The detail viewport uses native labels and Classic class geometry for detail.
const detailConfig = {
    ...mermaidConfig,
    class: { ...mermaidConfig.class, look: "classic", theme: "redux", htmlLabels: false },
    mindmap: { ...mermaidConfig.mindmap, htmlLabels: false },
    themeCSS: '.node[data-look="classic"] > .label-group text { font-weight: normal }'
};
const maximumDetailBytes = 16 * 1024 * 1024;

mermaid.initialize(mermaidConfig);
let mermaidWork = Promise.resolve();

function runMermaid(operation) {
    // Mermaid's site defaults and render queue are shared by this page.
    const result = mermaidWork.then(operation);
    mermaidWork = result.then(() => {}, () => {});
    return result;
}

function isClassDiagram(type) {
    return type === "class" || type === "classDiagram" || type === "classDiagram-v2";
}

export async function validateMermaid(kind, body) {
    try {
        const { diagramType } = await runMermaid(() => mermaid.parse(body.replace(/^\ufeff/, "")));
        const actual = isClassDiagram(diagramType) ? "class" : diagramType;
        if (actual === kind) return [];
        const name = kind === "class" ? "classDiagram" : kind;
        return [{ line: 1, column: 1, severity: "error", message: `Expected one Mermaid ${name} diagram` }];
    } catch (error) {
        return [mermaidDiagnostic(error, body)];
    }
}

function sanitizeSVG(body, mermaidSource) {
    const rasterHref = /^data:image\/(png|jpeg|gif|webp);base64,/i;
    const fragment = DOMPurify.sanitize(body, {
        RETURN_DOM_FRAGMENT: true,
        USE_PROFILES: { svg: true, svgFilters: true },
        ADD_TAGS: ["use"],
        FORBID_TAGS: ["foreignObject", "script", "a", "animate", "set", ...(mermaidSource ? [] : ["style"])],
        FORBID_ATTR: mermaidSource ? [] : ["style"]
    });
    const graphic = fragment.firstElementChild;
    if (graphic?.localName !== "svg" || graphic.namespaceURI !== svgNamespace || graphic.nextElementSibling ||
        [...fragment.childNodes].some(node => node.nodeType === Node.TEXT_NODE && node.data.trim())) {
        throw new Error("The document has no valid SVG root.");
    }
    for (const element of fragment.querySelectorAll("*")) {
        for (const attribute of [...element.attributes]) {
            if (attribute.localName === "href") {
                const value = attribute.value;
                if (!value.startsWith("#") && !rasterHref.test(value)) {
                    element.removeAttribute(attribute.name);
                }
            } else {
                const references = [...attribute.value.matchAll(/url\(([^)]*)\)/gi)];
                if (references.some(reference => !reference[1].trim().replace(/^["']|["']$/g, "").startsWith("#"))) {
                    element.removeAttribute(attribute.name);
                }
            }
        }
    }
    for (const use of fragment.querySelectorAll("use")) {
        const href = use.getAttribute("href");
        const target = href?.startsWith("#") && fragment.getElementById(href.slice(1));
        if (use.hasAttributeNS("http://www.w3.org/1999/xlink", "href") ||
            target?.localName !== "image" || !rasterHref.test(target.getAttribute("href") || "")) {
            use.remove();
        }
    }
    return document.adoptNode(graphic);
}

function prepareMermaidGraphic(result, source) {
    const graphic = sanitizeSVG(result.svg, true);
    if (isClassDiagram(result.diagramType)) {
        const title = graphic.querySelector(":scope > text.classDiagramTitleText");
        if (title?.textContent.trim() && usesDefaultClassTitle(source)) frameClassTitle(graphic, title);
    }
    return graphic;
}

async function renderMermaid(id, source) {
    try {
        return await mermaid.render(id, source);
    } catch (error) {
        // CoSE Bilkent can produce an absent SVG edge path on wide mind maps.
        if (!(error instanceof TypeError) || !error.message.includes("replace")) throw error;
        const parsed = await mermaid.parse(source, { suppressErrors: true });
        if (parsed?.diagramType !== "mindmap" ||
            (parsed.config.layout && parsed.config.layout !== "cose-bilkent")) throw error;
        return mermaid.render(id, source + '\n%%{init: {"layout": "tidy-tree"}}%%\n');
    }
}

export async function renderSource(kind, body, id) {
    await document.fonts.ready;
    if (kind === "image") {
        const bitmap = new Image();
        bitmap.src = body;
        await bitmap.decode();
        const node = document.createElementNS(svgNamespace, "svg");
        node.setAttribute("viewBox", "0 0 " + bitmap.naturalWidth + " " + bitmap.naturalHeight);
        const image = document.createElementNS(node.namespaceURI, "image");
        image.setAttribute("width", String(bitmap.naturalWidth));
        image.setAttribute("height", String(bitmap.naturalHeight));
        image.setAttribute("href", body);
        node.append(image);
        return node;
    }
    if (kind === "mermaid" || kind === "class" || kind === "mindmap") {
        const fonts = await ensureDiagramFonts(body);
        const source = body.replace(/^\ufeff/, "");
        const result = await runMermaid(() => renderMermaid(id, source));
        return embedDiagramFonts(prepareMermaidGraphic(result, source), fonts);
    }
    return sanitizeSVG(body, false);
}

export async function renderDiagramDetail(kind, body, id, signal) {
    if (kind !== "mermaid" && kind !== "class" && kind !== "mindmap") return;
    await document.fonts.ready;
    await ensureDiagramFonts(body);
    const source = body.replace(/^\ufeff/, "");
    const result = await runMermaid(async () => {
        if (signal?.aborted) return;
        mermaid.initialize(detailConfig);
        try {
            return await renderMermaid(id, source);
        } finally {
            mermaid.initialize(mermaidConfig);
        }
    });
    if (!result || signal?.aborted || (!isClassDiagram(result.diagramType) && result.diagramType !== "mindmap")) return;
    const { svg } = result;
    if (/<(?:[\w.-]+:)?image(?:\s|\/|>)/i.test(svg) || svg.length > maximumDetailBytes ||
        new TextEncoder().encode(svg).byteLength > maximumDetailBytes) return;
    return prepareMermaidGraphic(result, source);
}
