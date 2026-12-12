import { renderSource, renderDiagramDetail } from "./render-source.js";
import { diagramDetailVisible } from "./diagram-detail.js";
import { artboardCaptionOffset, colorArtboards, layoutArtboards, outlineArtboard, placeArtboards, prepareArtboards } from "./artboard-decorations.js";
import { mermaidDiagnostic } from "./mermaid-diagnostics.js";
import { select } from "d3-selection";
import { zoom, zoomIdentity } from "d3-zoom";

const canvas = document.querySelector("#canvas");
const find = document.querySelector("#find");
const query = document.querySelector("#query");
const count = document.querySelector("#matches");
const selection = select(canvas);
const svgNamespace = "http://www.w3.org/2000/svg";
const unbounded = [[-Infinity, -Infinity], [Infinity, Infinity]];
const artboardScaleExtent = [0.001, 8];
const documentScaleExtent = [0.0001, 48];
let documentSerial = 0;
let diagram;
let diagramDetail;
let natural;
let matches = [];
let matchIndex = -1;
let transform = zoomIdentity;
let framePending = false;
let needsFit = false;
let fitting = false;
let fullDiagram = false;
let viewerRevision = "";
let viewerShortcuts = [];
let diagramRevision = "";
let canvasRevision = "";
let artboardFocus;
let artboards = [];
let captionScale = 0;
let fitScale = 1;
let viewportTimer;
let initialViewport;
let viewSize = [canvas.clientWidth, canvas.clientHeight];
let artboardSize = viewSize;

const navigation = zoom()
    .extent(() => canvasRevision ? [[0, 0], artboardSize] : canvasExtent())
    .scaleExtent(documentScaleExtent)
    .filter(event => event.type === "wheel" ? diagramRevision || canvasRevision || event.ctrlKey || event.metaKey : !event.button)
    .on("zoom", event => {
        transform = event.transform;
        if (event.sourceEvent) fitting = false;
        if (framePending) return;
        framePending = true;
        requestAnimationFrame(() => {
            framePending = false;
            const frame = currentFrame();
            diagram?.setAttribute("viewBox", [frame.x, frame.y, frame.width, frame.height].join(" "));
            if (artboards.length && transform.k !== captionScale) {
                placeArtboards(artboards, transform.k);
                captionScale = transform.k;
            }
            updateDiagramDetail(frame);
            if ((diagramRevision || canvasRevision) && viewportTimer === undefined) {
                viewportTimer = setTimeout(() => {
                    viewportTimer = undefined;
                    if (diagramRevision) reportViewport();
                    if (canvasRevision) void reportCanvasViewport();
                }, 40);
            }
        });
    });

function canvasExtent() {
    return [[0, 0], [canvas.clientWidth, canvas.clientHeight]];
}

function currentFrame() {
    return {
        x: transform.invertX(0), y: transform.invertY(0),
        width: canvas.clientWidth / transform.k, height: canvas.clientHeight / transform.k
    };
}

function updateDiagramDetail(frame) {
    const detail = diagramDetail;
    if (!detail) return;
    const visible = find.hidden && diagramDetailVisible(detail.raster, natural, frame, transform.k, window.devicePixelRatio);
    if (detail.layer) {
        const display = visible ? "" : "none";
        if (detail.layer.style.display !== display) detail.layer.style.display = display;
    } else if (visible && !detail.abort) {
        detail.abort = new AbortController();
        renderDiagramDetail(detail.kind, detail.body, `document-detail-${detail.serial}`, detail.abort.signal).then(graphic => {
            if (diagramDetail !== detail || !graphic) return;
            const { x, y, width, height } = graphic.viewBox.baseVal;
            if (!(width > 0 && height > 0)) return;
            graphic.removeAttribute("style");
            for (const [key, value] of Object.entries(natural)) graphic.setAttribute(key, String(value));
            graphic.setAttribute("preserveAspectRatio", "none");
            graphic.setAttribute("aria-hidden", "true");
            graphic.setAttribute("data-diagram-detail", "");
            graphic.style.pointerEvents = "none";
            graphic.style.overflow = "hidden";
            prependWhiteMatte(graphic, { x, y, width, height });
            detail.layer = graphic;
            updateDiagramDetail(currentFrame());
            diagram.append(graphic);
        }).catch(() => {
            // Drawing a detail is optional; retain the base graphic on failure.
        });
    }
}

function clearDiagramDetail() {
    diagramDetail?.abort?.abort();
    diagramDetail?.layer?.remove();
    diagramDetail = undefined;
}

function prependWhiteMatte(graphic, bounds) {
    const matte = document.createElementNS(svgNamespace, "rect");
    for (const [key, value] of Object.entries(bounds)) matte.setAttribute(key, String(value));
    matte.style.setProperty("fill", "#ffffff", "important");
    matte.style.setProperty("stroke", "none", "important");
    matte.setAttribute("pointer-events", "none");
    graphic.prepend(matte);
}

selection.call(navigation);
canvas.addEventListener("wheel", event => {
    if (diagramRevision || canvasRevision || event.ctrlKey || event.metaKey) return;
    event.preventDefault();
    const unit = event.deltaMode === 1 ? 16 : event.deltaMode === 2 ? canvas.clientHeight : 1;
    selection.call(navigation.translateBy, -event.deltaX * unit / transform.k, -event.deltaY * unit / transform.k);
}, { passive: false });
canvas.addEventListener("click", event => {
    if (!canvasRevision || event.defaultPrevented || event.button !== 0) return;
    canvas.focus({ preventScroll: true });
    const bounds = canvas.getBoundingClientRect();
    applyArtboardViewport("click", { x: event.clientX - bounds.left, y: event.clientY - bounds.top });
});
function motion(scale, x, y) {
    const view = zoomIdentity
        .translate(canvas.clientWidth / 2 - x * scale, canvas.clientHeight / 2 - y * scale)
        .scale(scale);
    setViewTransform(view);
}

function restoreViewport() {
    if (!initialViewport || !diagram || !canvas.clientWidth || !canvas.clientHeight) return false;
    const { scale, x, y } = initialViewport;
    initialViewport = undefined;
    if (canvasRevision) artboardSize = [canvas.clientWidth, canvas.clientHeight];
    fitScale = measureFit() || fitScale;
    fitting = false;
    needsFit = false;
    motion(scale, diagramRevision ? natural.x + x : x, diagramRevision ? natural.y + y : y);
    return true;
}

function setViewTransform(view) {
    const bounded = fullDiagram ? navigation.constrain()(view, canvasExtent(), navigation.translateExtent()) : view;
    selection.call(navigation.transform, bounded);
}

function panArtboard(dx, dy) {
    const bounded = value => Math.max(-1_000_000, Math.min(value, 1_000_000));
    setViewTransform(zoomIdentity.translate(bounded(transform.x + dx), bounded(transform.y + dy)).scale(transform.k));
}

function resizeArtboard(width, height) {
    const [previousWidth, previousHeight] = artboardSize;
    artboardSize = [width, height];
    if (!diagram) return;
    if (needsFit) fit();
    else if (previousWidth && previousHeight) panArtboard((width - previousWidth) / 2, (height - previousHeight) / 2);
    else setViewTransform(transform);
}

function measureFit() {
    if (!natural || canvas.clientWidth <= 32 || canvas.clientHeight <= 32) return 0;
    // The original full-window viewer fits the image to the entire canvas.
    const padding = fullDiagram ? 0 : 32;
    return Math.min(
        (canvas.clientWidth - padding) / natural.width,
        (canvas.clientHeight - padding) / natural.height
    );
}

function fit() {
    if (!natural) return;
    fitting = true;
    if (canvasRevision) {
        const [width, height] = artboardSize;
        needsFit = !width || !height;
        if (needsFit) return;
        const { target, scale } = fitArtboards(width, height);
        fitScale = scale;
        const view = zoomIdentity.translate(width / 2 - (target.x + target.width / 2) * fitScale,
            (height + artboardCaptionOffset) / 2 - (target.y + target.height / 2) * fitScale).scale(fitScale);
        setViewTransform(view);
        return;
    }
    const scale = measureFit();
    needsFit = scale === 0;
    if (needsFit) return;
    fitScale = scale;
    motion(fitScale, natural.x + natural.width / 2, natural.y + natural.height / 2);
}

function fitArtboards(width, height) {
    const padding = 28;
    const availableWidth = Math.max(1, width - 2 * padding);
    const availableHeight = Math.max(1, height - 2 * padding - artboardCaptionOffset);
    const target = artboardFocus || natural;
    const minimum = artboardScaleExtent[0];
    let scale = Math.max(minimum, Math.min(1, availableWidth / target.width, availableHeight / target.height));
    let layout = layoutArtboards(artboards, scale);
    if (artboardFocus) {
        return { target: { ...target, y: layout.tops.get(target.id) ?? target.y }, scale };
    }
    if (artboards.length === 0) return { target, scale };
    if ((layout.bottom - target.y) * scale > availableHeight) {
        let low = minimum;
        let high = scale;
        for (let iteration = 0; iteration < 16; ++iteration) {
            const middle = (low + high) / 2;
            const { bottom } = layoutArtboards(artboards, middle);
            if ((bottom - target.y) * middle <= availableHeight) low = middle;
            else high = middle;
        }
        scale = low;
        layout = layoutArtboards(artboards, scale);
    }
    return { target: { ...target, height: layout.bottom - target.y }, scale };
}

function sendDiagramInput(action, state = {}) {
    if (!viewerRevision || !window.mygo) return;
    window.mygo.call("Documents.DiagramInput", { revision: viewerRevision, action, ...state }).catch(() => {});
}

function reportViewport(requestId) {
    if (!natural || !diagramRevision) return;
    sendDiagramInput("viewport", {
        scale: transform.k, fitScale, requestId,
        centerX: transform.invertX(canvas.clientWidth / 2) - natural.x,
        centerY: transform.invertY(canvas.clientHeight / 2) - natural.y
    });
}

function reportCanvasViewport({ requestId, screenId } = {}) {
    return window.mygo.call("Documents.ReportCanvasViewport", {
        revision: canvasRevision, requestId, screenId,
        viewport: {
            offset: { x: transform.x, y: transform.y }, scale: transform.k,
            width: artboardSize[0], height: artboardSize[1]
        }
    }).catch(() => {});
}

function applyArtboardViewport(action, motion = {}, scale, requestId) {
    let screenId;
    const { x = 0, y = 0, dx = 0, dy = 0, delta = 0 } = motion;
    switch (action) {
    case "click": {
        const worldX = transform.invertX(x), worldY = transform.invertY(y);
        const { tops } = layoutArtboards(artboards, transform.k);
        artboardFocus = undefined;
        for (let index = artboards.length - 1; index >= 0; --index) {
            const { screen } = artboards[index];
            const top = tops.get(screen.id);
            if (worldX >= screen.x && worldY >= top && worldX < screen.x + screen.width &&
                worldY < top + screen.height) {
                artboardFocus = screen;
                break;
            }
        }
        screenId = artboardFocus?.id ?? "";
        outlineArtboard(artboards, screenId);
        break;
    }
    case "fit":
        fit();
        break;
    case "pan":
        panArtboard(dx, dy);
        break;
    case "wheel":
        fitting = false;
        selection.call(navigation.scaleTo, transform.k * 1.2 ** Math.max(-100, Math.min(100, delta)), [x, y]);
        break;
    case "zoom_in":
    case "zoom_out":
    case "set_scale":
        fitting = false;
        selection.call(navigation.scaleTo, action === "set_scale" ? scale : transform.k * (action === "zoom_in" ? 1.25 : 0.8));
        break;
    case "resize":
        resizeArtboard(motion.width, motion.height);
        break;
    }
    if (requestId || screenId !== undefined) void reportCanvasViewport({ requestId, screenId });
}

function actual() {
    fitting = false;
    if (diagram) motion(1, transform.invertX(canvas.clientWidth / 2), transform.invertY(canvas.clientHeight / 2));
}

function openFind() {
    if (!diagram) return;
    find.hidden = false;
    updateDiagramDetail(currentFrame());
    query.focus();
    query.select();
}

function closeFind() {
    find.hidden = true;
    query.value = "";
    collectMatches();
    updateDiagramDetail(currentFrame());
    canvas.focus();
}

function collectMatches(pan = true) {
    for (const item of matches) item.classList.remove("found-label");
    matchIndex = -1;
    const search = query.value.trim().toLocaleLowerCase();
    matches = diagram && search
        ? [...diagram.querySelectorAll("text")].filter(label => !label.closest("[data-diagram-detail]") &&
            label.textContent.toLocaleLowerCase().includes(search))
        : [];
    count.textContent = search ? `${matches.length} matches` : "";
    if (matches.length !== 0 && pan) stepMatch(1);
}

function stepMatch(delta) {
    if (matches.length === 0) return;
    fitting = false;
    matches[matchIndex]?.classList.remove("found-label");
    if (matchIndex === -1 && delta < 0) matchIndex = 0;
    matchIndex = (matchIndex + delta + matches.length) % matches.length;
    const match = matches[matchIndex];
    match.classList.add("found-label");
    const bounds = match.getBoundingClientRect();
    const center = new DOMPoint(bounds.x + bounds.width / 2, bounds.y + bounds.height / 2)
        .matrixTransform(diagram.getScreenCTM().inverse());
    motion(Math.max(1, transform.k), center.x, center.y);
    count.textContent = `${matchIndex + 1} of ${matches.length}`;
}

find.addEventListener("submit", event => {
    event.preventDefault();
    stepMatch(1);
});
query.addEventListener("input", () => collectMatches());
document.querySelector("#previous").addEventListener("click", () => stepMatch(-1));
document.querySelector("#close").addEventListener("click", closeFind);
document.addEventListener("keydown", event => {
    if (event.defaultPrevented || event.isComposing) return;
    if (event.key === "Escape" && !find.hidden) {
        event.preventDefault();
        closeFind();
        return;
    }
    if (event.key === "Enter" && event.shiftKey && !find.hidden) {
        event.preventDefault();
        stepMatch(-1);
        return;
    }
    const binding = viewerShortcuts.find(binding => binding.code === event.code &&
        !!binding.ctrl === event.ctrlKey && !!binding.meta === event.metaKey &&
        !!binding.alt === event.altKey && !!binding.shift === event.shiftKey);
    if (!binding) return;
    const focus = event.target.closest?.("input, textarea, [contenteditable], button");
    if (binding.action === "find_in_preview" && !(focus && binding.preserveText)) {
        event.preventDefault();
        openFind();
        return;
    }
    if (focus) return;
    event.preventDefault();
    sendDiagramInput(binding.action);
});
new ResizeObserver(() => {
    const previous = viewSize;
    const width = canvas.clientWidth, height = canvas.clientHeight;
    if (canvasRevision && (!width || !height)) return;
    viewSize = [width, height];
    if (restoreViewport()) return;
    if (canvasRevision) {
        if (width !== previous[0] || height !== previous[1]) resizeArtboard(width, height);
        return;
    }
    if (!diagram) return;
    if (needsFit || diagramRevision && fitting) fit();
    else if (fullDiagram) motion(transform.k, transform.invertX(previous[0] / 2), transform.invertY(previous[1] / 2));
    else setViewTransform(transform);
}).observe(canvas);

async function render(source) {
    const serial = ++documentSerial;
    const { revision, kind, body, diagramKind } = source;
    viewerRevision = revision;
    viewerShortcuts = source.shortcuts ?? [];
    const isDiagram = kind === "mermaid" || kind === "class" || kind === "mindmap";
    diagramRevision = isDiagram ? revision : "";
    if (source.artboard && !canvasRevision) artboardSize = [canvas.clientWidth, canvas.clientHeight];
    canvasRevision = source.artboard ? revision : "";
    artboardFocus = source.screens?.find(screen => screen.id === source.artboardScreenId);
    navigation.scaleExtent(canvasRevision ? artboardScaleExtent : documentScaleExtent);
    clearDiagramDetail();
    if (viewportTimer !== undefined) clearTimeout(viewportTimer);
    viewportTimer = undefined;
    try {
        const graphic = await renderSource(kind, body, "document-" + serial);
        if (serial !== documentSerial) return;
        const box = graphic.viewBox.baseVal;
        const x = box.x, y = box.y;
        const width = box.width || Number.parseFloat(graphic.getAttribute("width") || "0");
        const height = box.height || Number.parseFloat(graphic.getAttribute("height") || "0");
        if (width <= 0 || height <= 0) throw new Error("The document has no positive dimensions.");
        graphic.setAttribute("xmlns", svgNamespace);
        graphic.setAttribute("width", String(width));
        graphic.setAttribute("height", String(height));
        graphic.setAttribute("viewBox", [x, y, width, height].join(" "));
        graphic.removeAttribute("style");
        if (source.diagramCanvasColor) {
            prependWhiteMatte(graphic, { x, y, width, height });
        }
        const svg = new XMLSerializer().serializeToString(graphic);
        fullDiagram = Boolean(source.diagramCanvasColor);
        artboards = source.artboardStyle ? prepareArtboards(graphic, source.screens ?? [], source.artboardStyle) : [];
        captionScale = 0;
        placeArtboards(artboards, transform.k);
        outlineArtboard(artboards, source.artboardScreenId ?? "");
        canvas.style.backgroundColor = source.diagramCanvasColor || source.artboardStyle?.background || "";
        canvas.replaceChildren(graphic);
        natural = { x, y, width, height };
        navigation.translateExtent(fullDiagram ? [[x, y], [x + width, y + height]] : unbounded);
        diagram = graphic;
        initialViewport = source.initialViewport;
        if (initialViewport) {
            collectMatches(false);
            restoreViewport();
        } else if (source.preserveViewport && !needsFit) {
            fitScale = measureFit() || fitScale;
            collectMatches(false);
            setViewTransform(transform);
        } else {
            collectMatches();
            fit();
        }
        if (canvasRevision) await reportCanvasViewport();
        if (serial !== documentSerial) return;
        const raster = await window.mygo.call("Documents.Publish", { revision, svg, width, height }, "");
        if (serial !== documentSerial) return;
        if (diagramKind && raster) {
            diagramDetail = { kind: diagramKind, body, serial, raster };
            updateDiagramDetail(currentFrame());
        }
        if ((isDiagram || canvasRevision) && !source.preserveViewport) {
            canvas.focus({ preventScroll: true });
        }
    } catch (error) {
        if (serial !== documentSerial) return;
        let diagnostic = error instanceof Error ? error.message : String(error);
        if (isDiagram) {
            const issue = mermaidDiagnostic(error, body, source.diagramStartLine || 1);
            diagnostic = `${issue.line}:${issue.column} ${issue.message}`;
        }
        await window.mygo.call("Documents.Publish", { revision, svg: "", width: 0, height: 0 },
            diagnostic);
    }
}

async function refresh() {
    try {
        await render(await window.mygo.call("Documents.Current"));
    } catch {
        // A page can finish loading before the user selects a document.
    }
}

if (window.mygo) {
    window.mygo.on("gasset-document", refresh);
    window.mygo.on("gasset-viewport", ({ action, scale, minScale, maxScale, revision, requestId, canvas: motion, artboardStyle, shortcuts }) => {
        if (revision && revision !== viewerRevision) return;
        if (action === "shortcuts") {
            viewerShortcuts = shortcuts ?? [];
            return;
        }
        if (action === "clear") {
            ++documentSerial;
            viewerRevision = "";
            viewerShortcuts = [];
            diagramRevision = "";
            canvasRevision = "";
            initialViewport = undefined;
            find.hidden = true;
            query.value = "";
            artboards = [];
            clearDiagramDetail();
            return;
        }
        if (action === "find") {
            openFind();
            return;
        }
        if (canvasRevision && revision === canvasRevision) {
            if (action === "style" && artboardStyle) {
                canvas.style.backgroundColor = artboardStyle.background;
                colorArtboards(artboards, artboardStyle);
            } else {
                applyArtboardViewport(action, motion, scale, requestId);
            }
            return;
        }
        if (action === "fit") fit();
        if (action === "actual") actual();
        if (action === "zoom_in") scale = transform.k * 1.25;
        if (action === "zoom_out") scale = transform.k / 1.25;
        if (diagram && Number.isFinite(scale) && scale > 0) {
            fitting = false;
            const [lo, hi] = navigation.scaleExtent();
            selection.call(navigation.scaleTo, Math.max(minScale ?? lo, Math.min(scale, maxScale ?? hi)));
        }
        if (requestId) reportViewport(requestId);
    });
    await refresh();
}
