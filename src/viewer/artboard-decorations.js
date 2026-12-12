const svgNamespace = "http://www.w3.org/2000/svg";
const captionSize = 12;
export const artboardCaptionOffset = 19;
const captionClearance = artboardCaptionOffset + 4;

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
        return { screen, board, caption, surface, outline };
    });
}

export function layoutArtboards(artboards, scale) {
    const rows = new Map();
    for (const { screen } of artboards) {
        const row = rows.get(screen.y) ?? [];
        row.push(screen);
        rows.set(screen.y, row);
    }
    const tops = new Map();
    const placed = [];
    const gap = captionClearance / scale;
    let bottom = -Infinity;
    for (const [sourceY, row] of [...rows].sort(([a], [b]) => a - b)) {
        let top = sourceY;
        for (const screen of row) {
            for (const other of placed) {
                if (other.y + other.height <= sourceY &&
                    other.x + other.width > screen.x && screen.x + screen.width > other.x) {
                    top = Math.max(top, tops.get(other.id) + other.height + gap);
                }
            }
        }
        for (const screen of row) {
            tops.set(screen.id, top);
            bottom = Math.max(bottom, top + screen.height);
            placed.push(screen);
        }
    }
    return { tops, bottom };
}

export function placeArtboards(artboards, scale) {
    const { tops } = layoutArtboards(artboards, scale);
    for (const { screen, board, caption, surface, outline } of artboards) {
        const top = tops.get(screen.id);
        for (const node of [board, surface, outline]) node.setAttribute("y", String(top));
        caption.setAttribute("font-size", String(captionSize / scale));
        caption.setAttribute("y", String(top - artboardCaptionOffset / scale));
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
