#!/usr/bin/env python3
"""Deterministic Retina (2560x720 RGB) README banner generator for telaio.

Generates:
  - docs/assets/telaio-banner-dark.png  (#09090B opaque RGB)
  - docs/assets/telaio-banner-light.png (#F8F8F9 opaque RGB)

Usage:
  uv run --with pillow --with numpy --with scipy --with fonttools --with brotli \
    python scripts/gen_banners.py
"""

from __future__ import annotations

import io
from pathlib import Path

import numpy as np
from fontTools.ttLib import TTFont
from PIL import Image, ImageDraw, ImageFilter, ImageFont
from scipy import ndimage

ROOT = Path(__file__).resolve().parent.parent
SRC_PAINTING = ROOT / "docs" / "assets" / "source-painting.png"
OUT_DARK = ROOT / "docs" / "assets" / "telaio-banner-dark.png"
OUT_LIGHT = ROOT / "docs" / "assets" / "telaio-banner-light.png"

FONT_ROOT = ROOT / "web" / "node_modules" / "@fontsource"
W, H = 2560, 720

BG_DARK = (9, 9, 11)        # #09090B
BG_LIGHT = (248, 248, 249)  # #F8F8F9

ASCII_RAMP = " .:-=+*#%@"


def load_woff_font(woff_path: Path, size: int) -> ImageFont.FreeTypeFont:
    """Decode @fontsource .woff into an in-memory TTF for deterministic Pillow rendering."""
    tt = TTFont(str(woff_path))
    tt.flavor = None
    buf = io.BytesIO()
    tt.save(buf)
    buf.seek(0)
    return ImageFont.truetype(buf, size=size)


def load_fonts() -> dict[str, ImageFont.FreeTypeFont]:
    jb = FONT_ROOT / "jetbrains-mono" / "files"
    inter = FONT_ROOT / "inter" / "files"
    return {
        "eyebrow": load_woff_font(jb / "jetbrains-mono-latin-500-normal.woff", 35),
        "title": load_woff_font(jb / "jetbrains-mono-latin-600-normal.woff", 174),
        "subtitle": load_woff_font(inter / "inter-latin-400-normal.woff", 37),
        "specs": load_woff_font(jb / "jetbrains-mono-latin-400-normal.woff", 25),
        "footer": load_woff_font(jb / "jetbrains-mono-latin-400-normal.woff", 24),
        "ascii": load_woff_font(jb / "jetbrains-mono-latin-600-normal.woff", 13),
    }


def segment_figure_and_grade(src_path: Path) -> tuple[np.ndarray, np.ndarray, np.ndarray]:
    """Segment Michelangelo's figure cleanly from the light-gray plaster & Adam's corner.

    Returns (fg_alpha [H, W], lum_dark [H, W], lum_light [H, W]) positioned on the
    2560x720 canvas right third, with zero rectangular borders or background bleed.
    """
    raw = Image.open(src_path).convert("RGB")
    arr = np.array(raw, dtype=np.float32)
    sh, sw, _ = arr.shape  # 348 x 291

    r, g, b = arr[:, :, 0], arr[:, :, 1], arr[:, :, 2]
    lum = 0.299 * r + 0.587 * g + 0.114 * b
    warmth = r - b
    chroma = np.max(arr, axis=2) - np.min(arr, axis=2)

    yy, xx = np.mgrid[0:sh, 0:sw]

    # 1. Remove non-target crop intrusions:
    #    - Adam's fingertip peeking on far-left edge (x < 10)
    #    - Adam's lower-left blue-gray hillside/leg/foot below diagonal (0, 212) -> (112, 348)
    ignore_zone = np.zeros((sh, sw), dtype=bool)
    ignore_zone[:, :10] = True
    ignore_zone |= (yy > 205 + 1.25 * xx)

    # 2. Identify exterior light plaster pixels (cool-neutral high luminance + subtle plaster cracks)
    #    Plaster is distinctly cool (R - B < 5) and bright (lum > 132), or thin neutral plaster cracks
    #    adjacent to bright plaster. Warm skin (R - B >= +10) and burgundy mantle (R - B >= +25) stay protected.
    plaster_candidate = (
        ((lum > 132.0) & (warmth < 5.5) & (chroma < 26.0))
        | ((lum > 152.0) & (warmth < 9.0) & (chroma < 22.0))
        | ((lum > 105.0) & (warmth < 2.0) & (chroma < 16.0))  # hairline fresco cracks in plaster
        | ignore_zone
    )

    # Flood-fill plaster ONLY from exterior plaster borders so God's bright white inner tunic stays 100% solid.
    seed = np.zeros((sh, sw), dtype=bool)
    seed[:2, :195] = True       # top plaster left of upper mantle
    seed[:, :12] = True         # left border
    seed[sh - 2 :, :185] = True # bottom plaster under arm/mantle
    seed &= plaster_candidate

    exterior_plaster = ndimage.binary_propagation(seed, mask=plaster_candidate)

    # Remove tiny plaster crevices trapped right beside fingers/under-arm by light morphological open/close
    fg = ~exterior_plaster
    fg &= ~ignore_zone

    # Keep only the primary connected figure component (drops any stray plaster speckles)
    labeled, n_comp = ndimage.label(fg)
    if n_comp > 0:
        sizes = ndimage.sum(fg, labeled, range(1, n_comp + 1))
        main_label = int(np.argmax(sizes)) + 1
        fg = labeled == main_label

    # Close tiny interior pinholes inside tunic/hand without puffing outward silhouette
    fg = ndimage.binary_closing(fg, structure=np.ones((3, 3)))
    fg = ndimage.binary_fill_holes(fg)

    # Trim 1px bright plaster fringe along outer edge of silhouette via gentle distance-based matte
    dist_in = ndimage.distance_transform_edt(fg)
    # Smooth anti-aliased edge ramp: 0 outside, ramping 0..1 across 2.5px inward
    fg_soft = np.clip((dist_in - 0.5) / 2.6, 0.0, 1.0)
    fg_soft = ndimage.gaussian_filter(fg_soft, sigma=1.15)
    fg_soft = np.clip(fg_soft, 0.0, 1.0)

    # Frame crop y in [4..252] (248px tall x 291px wide) to heroically fill ~36-40% of banner width
    # while keeping full top mantle, angels, God's face, flowing beard, outstretched arm & pointing hand,
    # and the sweeping lower mantle curve.
    crop_y0 = 4
    crop_y1 = 254
    src_crop = raw.crop((0, crop_y0, sw, crop_y1))
    mask_crop = Image.fromarray((fg_soft[crop_y0:crop_y1, :] * 255.0).astype(np.uint8), mode="L")

    target_h = 756
    target_w = int(round(sw * (target_h / (crop_y1 - crop_y0))))  # ~880px -> x in [1680..2560], ASCII to ~1520 (~40.6% span)

    # High-quality Lanczos upscale + subtle painterly micro-contrast to counter low-res source softness
    src_up = src_crop.resize((target_w, target_h), Image.Resampling.LANCZOS)
    src_up = src_up.filter(ImageFilter.UnsharpMask(radius=2.2, percent=130, threshold=3))
    mask_up = mask_crop.resize((target_w, target_h), Image.Resampling.LANCZOS)

    # Paste onto full 2560x720 canvas aligned flush-right with subtle vertical centering (y_crop_top = 14)
    canvas_rgb = np.zeros((H, W, 3), dtype=np.float32)
    canvas_mask = np.zeros((H, W), dtype=np.float32)

    x0 = W - target_w  # ~1680
    y_crop_top = 14
    paste_h = min(H, target_h - y_crop_top)
    src_arr = np.array(src_up, dtype=np.float32)[y_crop_top : y_crop_top + paste_h, :, :]
    msk_arr = np.array(mask_up, dtype=np.float32)[y_crop_top : y_crop_top + paste_h, :] / 255.0

    canvas_rgb[:paste_h, x0 : x0 + target_w, :] = src_arr
    canvas_mask[:paste_h, x0 : x0 + target_w] = msk_arr

    # Soft directional feather along top & bottom edges only so the mantle flows gracefully off the right frame
    cy, _cx = np.mgrid[0:H, 0:W]
    top_fade = np.clip((cy - 2.0) / 56.0, 0.0, 1.0)
    bot_fade = np.clip((H - 1 - cy - 2.0) / 84.0, 0.0, 1.0)
    smooth = lambda t: t * t * (3.0 - 2.0 * t)
    edge_vignette = smooth(top_fade) * smooth(bot_fade)

    fg_alpha = np.clip(canvas_mask * edge_vignette, 0.0, 1.0)

    # Compute rich chiaroscuro luminance from the painting (weighted slightly toward Red channel
    # so warm skin highlights & white beard glow dramatically against deep umber mantle folds)
    p_lum = (0.42 * canvas_rgb[:, :, 0] + 0.45 * canvas_rgb[:, :, 1] + 0.13 * canvas_rgb[:, :, 2]) / 255.0

    # Local detail boost (unsharp chiaroscuro) + dramatic S-curve matching tela-banner-dark.png
    p_blur = ndimage.gaussian_filter(p_lum, sigma=18.0)
    p_detail = np.clip(p_lum + 0.28 * (p_lum - p_blur), 0.0, 1.0)

    # Stretch contrast over actual figure pixels only
    fig_vals = p_detail[fg_alpha > 0.35]
    lo, hi = np.percentile(fig_vals, [4, 98.5])
    norm = np.clip((p_detail - lo) / max(hi - lo, 1e-4), 0.0, 1.0)

    # Chiaroscuro gamma/S-curve for dark canvas (deep velvety shadows, luminous sculpted skin/beard)
    lum_dark = np.power(norm, 1.38)
    lum_dark = np.clip(lum_dark * 0.90, 0.0, 0.92)

    # Rich fresco/etching tone curve for light canvas (deep umber shadows, warm parchment highlights)
    lum_light = np.power(norm, 1.08)
    lum_light = np.clip(0.10 + lum_light * 0.80, 0.08, 0.92)

    return fg_alpha, lum_dark, lum_light


def apply_warm_sepia(lum: np.ndarray, theme: str) -> np.ndarray:
    """Map scalar luminance [0..1] into desaturated warm sepia matching sfumato tela."""
    out = np.zeros((*lum.shape, 3), dtype=np.float32)
    if theme == "dark":
        # Exact sampled ratio curve from tela/docs/assets/tela-banner-dark.png:
        # mid-shadows warm amber-sepia [1.16, 1.01, 0.82] -> highlights warm ivory [1.05, 1.01, 0.94]
        base = lum * 208.0
        r_mult = 1.15 - 0.10 * lum
        g_mult = 1.01 * np.ones_like(lum)
        b_mult = 0.82 + 0.13 * lum
        out[:, :, 0] = np.clip(base * r_mult, 0, 255)
        out[:, :, 1] = np.clip(base * g_mult, 0, 255)
        out[:, :, 2] = np.clip(base * b_mult, 0, 255)
    else:
        # Warm museum sepia etching on #F8F8F9:
        # shadow (lum=0) -> deep espresso-umber (26, 22, 19); highlight (lum=1) -> warm alabaster (224, 217, 207)
        sh = np.array([26.0, 22.0, 19.0], dtype=np.float32)
        mid = np.array([124.0, 108.0, 92.0], dtype=np.float32)
        hi = np.array([224.0, 217.0, 207.0], dtype=np.float32)
        t = lum[:, :, None]
        low_part = sh + (mid - sh) * np.clip(t * 2.0, 0.0, 1.0)
        high_part = mid + (hi - mid) * np.clip((t - 0.5) * 2.0, 0.0, 1.0)
        out = np.where(t < 0.5, low_part, high_part)
    return out


def draw_halftone_icon(draw: ImageDraw.ImageDraw, x0: int, y0: int, theme: str) -> None:
    """Draw borderless 4-column sfumato halftone square icon (matches tela top-left mark)."""
    if theme == "dark":
        cols_colors = [(242, 242, 242), (206, 206, 212), (144, 144, 154), (82, 82, 92)]
    else:
        cols_colors = [(15, 15, 18), (63, 63, 70), (120, 120, 130), (180, 180, 190)]

    # Crisp 4-column dense-to-sparse pixel matrix (40x40 total, no enclosing box)
    col_specs = [
        (0, 8, [0, 10, 20, 30]),      # Col 1: dense solid
        (11, 7, [0, 10, 20, 30]),     # Col 2: medium-high
        (21, 5, [4, 15, 26]),         # Col 3: medium-low
        (30, 3, [8, 20, 31]),         # Col 4: sparse
    ]
    for (cx, sz, ys), color in zip(col_specs, cols_colors):
        for cy in ys:
            draw.rectangle([x0 + cx, y0 + cy, x0 + cx + sz, y0 + cy + sz], fill=color)


def draw_left_typography(img: Image.Image, fonts: dict[str, ImageFont.FreeTypeFont], theme: str) -> None:
    """Render clean Swiss editorial left typography (zero boxes, zero divider lines)."""
    draw = ImageDraw.Draw(img)
    if theme == "dark":
        c_eyebrow = (232, 232, 236)
        c_title = (242, 242, 242)
        c_sub = (176, 176, 184)
        c_specs = (132, 132, 142)
        c_footer = (118, 118, 128)
        ramp_colors = [(58, 58, 66), (112, 112, 122), (176, 176, 184), (242, 242, 242)]
    else:
        c_eyebrow = (24, 24, 28)
        c_title = (9, 9, 11)
        c_sub = (58, 58, 66)
        c_specs = (88, 88, 98)
        c_footer = (104, 104, 114)
        ramp_colors = [(206, 206, 212), (156, 156, 166), (82, 82, 92), (9, 9, 11)]

    x_margin = 136

    # Top-left eyebrow: borderless halftone mark + sfumato · workbench
    draw_halftone_icon(draw, x_margin, 94, theme)
    draw.text((x_margin + 52, 93), "sfumato · workbench", font=fonts["eyebrow"], fill=c_eyebrow)

    # Main wordmark `telaio` (large crisp monospace, tight subtle negative tracking via per-char spacing)
    tx = x_margin - 4
    ty = 202
    for ch in "telaio":
        draw.text((tx, ty), ch, font=fonts["title"], fill=c_title)
        tx += int(round(fonts["title"].getlength(ch))) - 5

    # 1-line technical subtitle (Inter)
    draw.text(
        (x_margin, 424),
        "Bare-metal WebUI & warm process supervisor for sfumato-ai/tela.",
        font=fonts["subtitle"],
        fill=c_sub,
    )

    # 1-line monospace specs separated by middots
    draw.text(
        (x_margin, 488),
        "Single Binary · Go + React · Warm tela serve · Cloud & Local · Zero Python",
        font=fonts["specs"],
        fill=c_specs,
    )

    # Bottom-left density ramp (4 squares) + build metadata
    fy = 608
    sq = 15
    gap = 7
    for i, col in enumerate(ramp_colors):
        rx = x_margin + i * (sq + gap)
        draw.rectangle([rx, fy + 6, rx + sq, fy + 6 + sq], fill=col)
    draw.text(
        (x_margin + 4 * (sq + gap) + 14, fy),
        "telaio · v0.1.0 · CGO_ENABLED=0",
        font=fonts["footer"],
        fill=c_footer,
    )


def compose_banner(
    theme: str,
    fg_alpha: np.ndarray,
    lum_dark: np.ndarray,
    lum_light: np.ndarray,
    fonts: dict[str, ImageFont.FreeTypeFont],
) -> Image.Image:
    """Compose complete 2560x720 RGB banner with organic ASCII-to-painting crossfade."""
    bg_rgb = np.array(BG_DARK if theme == "dark" else BG_LIGHT, dtype=np.float32)
    lum = lum_dark if theme == "dark" else lum_light

    # Start with 100% uniform solid opaque canvas
    canvas = np.broadcast_to(bg_rgb, (H, W, 3)).copy()

    # Deterministic subtle chiaroscuro film grain applied strictly inside the painting figure
    rng = np.random.default_rng(42)
    grain = rng.normal(0.0, 5.2 if theme == "dark" else 3.4, size=(H, W, 1)).astype(np.float32)

    sepia_rgb = apply_warm_sepia(lum, theme)
    sepia_rgb = np.clip(sepia_rgb + grain * fg_alpha[:, :, None], 0.0, 255.0)

    # Continuous spatial crossfade across the painting:
    #   x <= 1710 : ASCII emergence around fingertips + subtle chiaroscuro undertone
    #   x 1710..2170 : smooth organic crossfade from crisp ASCII -> detailed chiaroscuro painting
    #   x >= 2170 : crisp full-detail painting across face, beard, mantle & angels
    yy, xx = np.mgrid[0:H, 0:W].astype(np.float32)
    arc_offset = -68.0 * np.exp(-((yy - 365.0) / 215.0) ** 2)
    x_curved = xx + arc_offset

    # Painting visibility ramp (0 on left -> 1 on right)
    t_paint = np.clip((x_curved - 1660.0) / 480.0, 0.0, 1.0)
    paint_weight = t_paint * t_paint * (3.0 - 2.0 * t_paint)
    # Delicate chiaroscuro undertone (18% dark / 14% light) under ASCII on the outstretched hand/forearm
    undertone = 0.18 if theme == "dark" else 0.14
    paint_vis = fg_alpha * (undertone + (1.0 - undertone) * paint_weight)
    paint_vis *= np.clip((x_curved - 1520.0) / 140.0, 0.0, 1.0)

    # Blend painting smoothly onto solid background
    canvas = canvas * (1.0 - paint_vis[:, :, None]) + sepia_rgb * paint_vis[:, :, None]

    # Wide organic halo so sparse ASCII dots trail gracefully into the solid background left of hand/mantle
    halo_alpha = ndimage.gaussian_filter(fg_alpha, sigma=36.0)
    halo_lum = ndimage.gaussian_filter(lum * fg_alpha, sigma=22.0)

    ascii_layer = Image.new("RGBA", (W, H), (0, 0, 0, 0))
    adraw = ImageDraw.Draw(ascii_layer)
    font_ascii = fonts["ascii"]

    cell_w = 10
    cell_h = 15
    x_start = 1490  # strictly right of all typography (specs end ~1245, leaving >240px pure bg)
    x_end = 2290

    for cy in range(16, H - 16, cell_h):
        y1 = min(H, cy + cell_h)
        for cx in range(x_start, x_end, cell_w):
            x1 = min(W, cx + cell_w)

            a_fg = float(fg_alpha[cy:y1, cx:x1].mean())
            a_halo = float(halo_alpha[cy:y1, cx:x1].mean())

            presence = max(a_fg, a_halo * 0.68)
            if presence < 0.035:
                continue

            xc = cx + arc_offset[cy, 0]
            env_in = np.clip((xc - 1495.0) / 120.0, 0.0, 1.0)
            env_out = np.clip((2240.0 - xc) / 340.0, 0.0, 1.0)
            env = float(env_in * env_in * (3.0 - 2.0 * env_in) * env_out * env_out * (3.0 - 2.0 * env_out))
            if env < 0.03:
                continue

            cell_lum = float(lum[cy:y1, cx:x1].mean()) if a_fg > 0.12 else float(halo_lum[cy:y1, cx:x1].mean())

            if theme == "dark":
                tone = np.clip(cell_lum * 1.15 * presence + 0.14 * a_fg, 0.0, 1.0)
                idx = int(round(tone * (len(ASCII_RAMP) - 1)))
                if idx <= 0:
                    continue
                ch = ASCII_RAMP[idx]
                brightness = 68.0 + 174.0 * tone
                gr = int(np.clip(brightness * 1.04, 0, 245))
                gg = int(np.clip(brightness * 0.99, 0, 240))
                gb = int(np.clip(brightness * 0.91, 0, 230))
                ga = int(np.clip(255.0 * env * min(1.0, presence * 1.65), 0, 245))
            else:
                # Light theme: delicate warm-sepia ink glyphs without crushing deep mantle folds to solid black
                ink = np.clip((1.0 - cell_lum * 0.72) * presence * 0.88 + 0.12 * a_fg, 0.0, 0.92)
                idx = int(round(ink * (len(ASCII_RAMP) - 1)))
                if idx <= 0:
                    continue
                ch = ASCII_RAMP[idx]
                shade = 178.0 - 135.0 * ink
                gr = int(np.clip(shade * 1.07, 36, 198))
                gg = int(np.clip(shade * 0.98, 30, 188))
                gb = int(np.clip(shade * 0.89, 25, 178))
                ga = int(np.clip(210.0 * env * min(1.0, presence * 1.45), 0, 198))

            adraw.text((cx, cy), ch, font=font_ascii, fill=(gr, gg, gb, ga))

    # Composite ASCII RGBA onto opaque RGB canvas and flatten strictly to RGB
    base_img = Image.fromarray(np.clip(canvas, 0, 255).astype(np.uint8), mode="RGB").convert("RGBA")
    merged = Image.alpha_composite(base_img, ascii_layer).convert("RGB")

    # Render crisp left-side typography last
    draw_left_typography(merged, fonts, theme)
    return merged


def verify_banner(path: Path, expected_bg: tuple[int, int, int]) -> None:
    """Verify RGB mode (no alpha), 2560x720 dimensions, and zero vertical seam in mid-left gap."""
    im = Image.open(path)
    assert im.mode == "RGB", f"{path.name}: expected RGB, got {im.mode}"
    assert im.size == (W, H), f"{path.name}: expected {(W, H)}, got {im.size}"
    arr = np.array(im, dtype=np.int16)
    bg = np.array(expected_bg, dtype=np.int16)

    # Check untouched vertical gap strictly between end of specs text (~x=1320) and start of ASCII (x=1495)
    # plus far-left margin (x=0..120) — zero gradient step, zero seam, zero transparency bleed!
    for label, x0, x1 in [("left-margin", 0, 120), ("mid-gap", 1340, 1485)]:
        region = arr[:, x0:x1, :]
        max_diff = int(np.max(np.abs(region - bg)))
        assert max_diff == 0, f"{path.name}: non-uniform background in {label} [{x0}:{x1}], max_diff={max_diff}"

    # Verify zero horizontal divider lines anywhere across the mid-gap or top/bottom borders
    top_diff = int(np.max(np.abs(arr[0:4, 0:1485, :] - bg)))
    bot_diff = int(np.max(np.abs(arr[H - 4 : H, 0:1485, :] - bg)))
    assert top_diff == 0 and bot_diff == 0, f"{path.name}: border artifact detected (top={top_diff}, bot={bot_diff})"
    print(f"VERIFIED OK: {path.name} ({im.mode}, {im.size[0]}x{im.size[1]}, bg={expected_bg}, mid-gap diff=0)")


def main() -> None:
    if not SRC_PAINTING.exists():
        raise FileNotFoundError(f"Source painting not found: {SRC_PAINTING}")
    fonts = load_fonts()
    fg_alpha, lum_dark, lum_light = segment_figure_and_grade(SRC_PAINTING)

    dark_img = compose_banner("dark", fg_alpha, lum_dark, lum_light, fonts)
    dark_img.save(OUT_DARK, format="PNG", optimize=True)
    verify_banner(OUT_DARK, BG_DARK)

    light_img = compose_banner("light", fg_alpha, lum_dark, lum_light, fonts)
    light_img.save(OUT_LIGHT, format="PNG", optimize=True)
    verify_banner(OUT_LIGHT, BG_LIGHT)


if __name__ == "__main__":
    main()
