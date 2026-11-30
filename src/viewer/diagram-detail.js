export function diagramDetailVisible(raster, image, frame, viewScale, displayDensity) {
    if (!raster || frame.width <= 0 || frame.height <= 0) return false;
    const scale = viewScale / raster.scale;
    if (!(scale * displayDensity > 1)) return false;

    // Retain the original raster-area budget at the boundary of the viewport.
    const grid = Math.max(1, Math.floor(64 / scale));
    const padding = 96 / viewScale;
    const left = Math.max(0, Math.floor((frame.x - image.x - padding) * raster.scale / grid) * grid);
    const top = Math.max(0, Math.floor((frame.y - image.y - padding) * raster.scale / grid) * grid);
    const right = Math.min(raster.width, Math.ceil((frame.x + frame.width - image.x + padding) * raster.scale / grid) * grid);
    const bottom = Math.min(raster.height, Math.ceil((frame.y + frame.height - image.y + padding) * raster.scale / grid) * grid);
    const width = right - left;
    const height = bottom - top;
    return width > 0 && height > 0 && width < raster.maxSide && height < raster.maxSide &&
        width * height < raster.maxPixels;
}
