import { renderSource, validateMermaid } from "./render-source.js";

window.validateMermaid = validateMermaid;

let serial = 0;
window.renderThumbnail = async (source, bounds) => {
    const graphic = await renderSource(source.kind, source.body, "thumbnail-" + ++serial);
    const box = graphic.viewBox.baseVal;
    const width = box.width || Number.parseFloat(graphic.getAttribute("width") || "0");
    const height = box.height || Number.parseFloat(graphic.getAttribute("height") || "0");
    if (!(width > 0 && height > 0)) throw new Error("The document has no positive dimensions.");
    const scale = bounds / Math.max(width, height);
    const rasterWidth = source.coverBackground ? Math.max(1, Math.round(width * scale)) : bounds;
    const rasterHeight = source.coverBackground ? Math.max(1, Math.round(height * scale)) : bounds;
    graphic.setAttribute("xmlns", "http://www.w3.org/2000/svg");
    graphic.setAttribute("viewBox", [box.x, box.y, width, height].join(" "));
    graphic.setAttribute("width", String(rasterWidth));
    graphic.setAttribute("height", String(rasterHeight));
    graphic.setAttribute("preserveAspectRatio", "xMidYMid meet");
    const blob = new Blob([new XMLSerializer().serializeToString(graphic)], { type: "image/svg+xml" });
    const url = URL.createObjectURL(blob);
    try {
        const bitmap = new Image();
        bitmap.src = url;
        await bitmap.decode();
        const canvas = document.createElement("canvas");
        canvas.width = rasterWidth;
        canvas.height = rasterHeight;
        const context = canvas.getContext("2d");
        context.fillStyle = source.coverBackground || "#fff";
        context.fillRect(0, 0, rasterWidth, rasterHeight);
        context.drawImage(bitmap, 0, 0, rasterWidth, rasterHeight);
        return { png: canvas.toDataURL("image/png").split(",")[1], width, height };
    } finally {
        URL.revokeObjectURL(url);
    }
};
