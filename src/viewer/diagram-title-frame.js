const graphPadding = 8;
const titleHeight = 48;
const titleBaseline = 23;

function restoreAttribute(element, name, value) {
    if (value === null) element.removeAttribute(name);
    else element.setAttribute(name, value);
}

export function frameClassTitle(graphic, title) {
    if (title.hasAttribute("transform")) return;
    const view = graphic.viewBox.baseVal;
    if (!(view.width > 0 && view.height > 0)) return;

    // SVG text and graph bounds require an attached, styled element.
    const measure = document.createElement("div");
    measure.style.cssText = "position:absolute;left:-10000px;visibility:hidden;overflow:visible";
    const attributes = ["width", "height", "style"].map(name => [name, graphic.getAttribute(name)]);
    const position = ["x", "y"].map(name => [name, title.getAttribute(name)]);
    const afterTitle = title.nextSibling;
    let frame;
    try {
        graphic.style.removeProperty("max-width");
        graphic.setAttribute("width", String(view.width));
        graphic.setAttribute("height", String(view.height));
        measure.append(graphic);
        document.body.append(measure);
        title.remove();
        const graph = graphic.getBBox();
        graphic.insertBefore(title, afterTitle);
        if (!(graph.width > 0 && graph.height > 0)) return;

        const top = graph.y - graphPadding - titleHeight;
        title.setAttribute("x", String(graph.x + graph.width / 2));
        title.setAttribute("y", String(top + titleBaseline));
        const glyphs = title.getBBox();
        if (!(glyphs.width > 0 && glyphs.height > 0) || glyphs.y < top ||
            glyphs.y + glyphs.height > graph.y) return;
        const left = Math.min(graph.x, glyphs.x) - graphPadding;
        const right = Math.max(graph.x + graph.width, glyphs.x + glyphs.width) + graphPadding;
        const extents = [left, top, right - left, graph.height + 2 * graphPadding + titleHeight];
        if (extents.every(Number.isFinite)) frame = extents;
    } catch {
        // Keep the authored render when a browser cannot measure the title.
    } finally {
        if (title.parentNode !== graphic) graphic.insertBefore(title, afterTitle);
        graphic.remove();
        measure.remove();
        for (const [name, value] of attributes) restoreAttribute(graphic, name, value);
        if (!frame) {
            for (const [name, value] of position) restoreAttribute(title, name, value);
        }
    }
    if (frame) graphic.setAttribute("viewBox", frame.join(" "));
}
