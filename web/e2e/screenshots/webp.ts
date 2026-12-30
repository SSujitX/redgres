import type { Page } from "@playwright/test";

/**
 * Chromium writes WebP itself, so no other tool is needed. A page of the console has few colours, and the rest are shades
 * at the edge of letters. So 256 of them are enough, and without loss the picture is sharp and half as large as with loss.
 */
export async function toWebp(page: Page, png: Buffer): Promise<Buffer> {
  const base64 = await page.evaluate(async (data) => {
    const picture = new Image();
    picture.src = `data:image/png;base64,${data}`;
    await picture.decode();
    const canvas = document.createElement("canvas");
    canvas.width = picture.naturalWidth;
    canvas.height = picture.naturalHeight;
    const context = canvas.getContext("2d")!;
    context.drawImage(picture, 0, 0);
    const image = context.getImageData(0, 0, canvas.width, canvas.height);
    const pixels = new Uint32Array(image.data.buffer);

    const uses = new Map<number, number>();
    for (const pixel of pixels) {
      uses.set(pixel, (uses.get(pixel) ?? 0) + 1);
    }
    const colours = [...uses].map(([colour, count]) => ({ colour, weight: Math.min(count, 2_000), away: Number.MAX_SAFE_INTEGER, becomes: colour }));
    // Next comes the colour that is missed most: used often, and far from all that were taken.
    for (let taken = 0; taken < 256; taken += 1) {
      const next = colours.reduce((most, one) => (one.weight * one.away > most.weight * most.away ? one : most));
      if (next.away === 0) {
        break;
      }
      for (const one of colours) {
        let away = 0;
        for (const shift of [0, 8, 16, 24]) {
          away += (((one.colour >>> shift) & 255) - ((next.colour >>> shift) & 255)) ** 2;
        }
        if (away < one.away) {
          one.away = away;
          one.becomes = next.colour;
        }
      }
    }
    const becomes = new Map(colours.map((one) => [one.colour, one.becomes]));
    pixels.forEach((pixel, at) => (pixels[at] = becomes.get(pixel)!));
    context.putImageData(image, 0, 0);

    // The highest quality means without loss.
    const blob = await new Promise<Blob | null>((done) => canvas.toBlob(done, "image/webp", 1));
    const bytes = new Uint8Array(await blob!.arrayBuffer());
    let text = "";
    for (let at = 0; at < bytes.length; at += 32_768) {
      text += String.fromCharCode(...bytes.subarray(at, at + 32_768));
    }
    return btoa(text);
  }, png.toString("base64"));
  return Buffer.from(base64, "base64");
}
