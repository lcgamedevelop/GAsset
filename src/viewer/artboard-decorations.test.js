import assert from "node:assert/strict";
import test from "node:test";
import { artboardCaptionOffset, layoutArtboards } from "./artboard-decorations.js";

const artboard = (id, x, y) => ({ screen: { id, x, y, width: 800, height: 480 } });

test("stacked captions get fixed clearance while shared rows remain aligned", () => {
    const first = artboard("first", 0, 0);
    const second = artboard("second", 0, 520);
    const adjacent = artboard("adjacent", 840, 520);
    const third = artboard("third", 840, 1040);
    const boards = [third, adjacent, first, second];
    const zoom = 0.125;
    const { tops, bottom } = layoutArtboards(boards, zoom);
    const needed = artboardCaptionOffset + 4;
    assert.equal(tops.get("first"), 0);
    assert.equal((tops.get("second") - first.screen.height) * zoom, needed);
    assert.equal(tops.get("adjacent"), tops.get("second"));
    assert.equal((tops.get("third") - tops.get("adjacent") - adjacent.screen.height) * zoom, needed);
    assert.equal(bottom, tops.get("third") + third.screen.height);

    const original = layoutArtboards(boards, 1);
    for (const { screen } of boards) assert.equal(original.tops.get(screen.id), screen.y);
});

test("separate columns and authored overlaps keep their positions", () => {
    const boards = [artboard("first", 0, 0), artboard("separate", 840, 500), artboard("overlap", 0, 400)];
    const { tops } = layoutArtboards(boards, 0.125);
    for (const { screen } of boards) assert.equal(tops.get(screen.id), screen.y);
});
