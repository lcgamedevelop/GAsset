const svgNamespace = "http://www.w3.org/2000/svg";
const captionSize = 12;
const captionOffset = 19;

function element(name, attributes) {
    const node = document.createElementNS(svgNamespace, name);
    for (const [key, value] of Object.entries(attributes)) node.setAttribute(key, String(value));
    return node;
}

export function prepareArtboards(graphic, screens, colors) {
    const boards = [...graphic.children].filter(node => node.localName === "svg");
    if (boards.length !== screens.length) return [];
    return boards.map((board, index) => {
        const screen = screens[index];
        const { x, y, width, height } = screen;
        const bounds = { x, y, width, height, "pointer-events": "none" };
        const caption = element("text", {
            x, fill: colors.text, "font-family": "Inter Preview, system-ui, sans-serif",
            "dominant-baseline": "text-before-edge", "pointer-events": "none"
        });
        caption.textContent = screen.name;
        const surface = element("rect", { ...bounds, fill: colors.surface, "aria-hidden": "true" });
        const outline = element("rect", {
            ...bounds, fill: "none", stroke: colors.focus, "stroke-width": 1,
            "vector-effect": "non-scaling-stroke", "aria-hidden": "true"
        });
        board.before(caption, surface);
        board.after(outline);
        return { screen, caption, surface, outline };
    });
}

export function scaleArtboardCaptions(artboards, scale) {
    for (const { screen, caption } of artboards) {
        caption.setAttribute("font-size", String(captionSize / scale));
        caption.setAttribute("y", String(screen.y - captionOffset / scale));
    }
}

export function colorArtboards(artboards, colors) {
    for (const { caption, surface, outline } of artboards) {
        caption.setAttribute("fill", colors.text);
        surface.setAttribute("fill", colors.surface);
        outline.setAttribute("stroke", colors.focus);
    }
}

export function outlineArtboard(artboards, id) {
    for (const { screen, outline } of artboards) {
        outline.style.display = screen.id === id ? "" : "none";
    }
}
