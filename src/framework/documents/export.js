const response = await fetch("/job");
if (!response.ok) throw new Error("The export job expired.");
const job = await response.json();
const canvas = document.createElement("canvas");
const pixels = canvas.getContext("2d", { willReadFrequently: true });
const scene = new DOMParser().parseFromString(job.scene.svg, "image/svg+xml").documentElement;
scene.setAttribute("x", "0");
scene.setAttribute("y", "0");
scene.setAttribute("width", String(job.scene.nativeSize ? job.scene.width : job.width));
scene.setAttribute("height", String(job.scene.nativeSize ? job.scene.height : job.height));
scene.setAttribute("preserveAspectRatio", "none");
const serializer = new XMLSerializer();
const image = new Image();
const tile = scene.ownerDocument.createElementNS("http://www.w3.org/2000/svg", "svg");
tile.append(scene);

async function rasterize(y, width, height) {
    tile.setAttribute("width", String(width));
    tile.setAttribute("height", String(height));
    tile.setAttribute("viewBox", [0, y, width, height].join(" "));
    const svg = serializer.serializeToString(tile);
    const url = URL.createObjectURL(new Blob([svg], { type: "image/svg+xml" }));
    try {
        await new Promise((resolve, reject) => {
            image.onload = resolve;
            image.onerror = () => reject(new Error("The export strip could not be rendered."));
            image.src = url;
        });
        if (canvas.width !== width || canvas.height !== height) {
            canvas.width = width;
            canvas.height = height;
        }
        pixels.clearRect(0, 0, width, height);
        pixels.drawImage(image, 0, 0);
        const data = pixels.getImageData(0, 0, width, height).data;
        let body = data;
        let encoding = "";
        if (data.byteLength >= 256 * 1024 && typeof CompressionStream === "function") {
            const stream = new Blob([data]).stream().pipeThrough(new CompressionStream("deflate"));
            const compressed = await new Response(stream).arrayBuffer();
            if (compressed.byteLength < data.byteLength) {
                body = compressed;
                encoding = "&encoding=deflate";
            }
        }
        const result = await fetch(`/strip?id=${job.id}&y=${y}${encoding}`, {
            method: "POST",
            headers: { "Content-Type": "application/octet-stream" },
            body
        });
        if (!result.ok) throw new Error("Export strip was rejected.");
    } finally {
        image.onload = image.onerror = null;
        image.removeAttribute("src");
        URL.revokeObjectURL(url);
    }
}

try {
    for (let y = 0; y < job.height; y += job.stripRows) {
        await rasterize(y, job.width, Math.min(job.stripRows, job.height - y));
    }
} catch (error) {
    await fetch("/failed?id=" + job.id, { method: "POST", body: String(error).slice(0, 1024) });
}
