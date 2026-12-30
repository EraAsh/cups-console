#!/usr/bin/env python3
"""Rasterise a document, stamp a text watermark, and write a printable PDF/image."""
import argparse
import os
import subprocess
import sys
import tempfile

from PIL import Image, ImageDraw, ImageFont

DEFAULT_FONT = "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc"
IMAGE_EXT = {".png", ".jpg", ".jpeg", ".bmp", ".webp", ".tif", ".tiff"}


def load_font(path, px):
    for candidate in (path, DEFAULT_FONT, "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"):
        if candidate and os.path.exists(candidate):
            try:
                return ImageFont.truetype(candidate, px)
            except Exception:
                continue
    raise RuntimeError("找不到可用的中文字体")


def stamp(img, args, dpi):
    base = img.convert("RGBA")
    font = load_font(args.font, max(8, int(args.size * dpi / 72)))
    opacity = max(0.05, min(0.6, args.opacity))
    tmp = Image.new("RGBA", (200, 200), (0, 0, 0, 0))
    draw = ImageDraw.Draw(tmp)
    bbox = draw.textbbox((0, 0), args.text, font=font)
    tw, th = max(1, bbox[2] - bbox[0]), max(1, bbox[3] - bbox[1])
    pad = 12
    tmp = Image.new("RGBA", (tw + pad * 2, th + pad * 2), (0, 0, 0, 0))
    draw = ImageDraw.Draw(tmp)
    draw.text((pad - bbox[0], pad - bbox[1]), args.text, font=font, fill=(40, 40, 40, int(255 * opacity)))
    rotated = tmp.rotate(args.angle, expand=True, resample=Image.BICUBIC)
    margin_x = int(base.width * 0.06)
    margin_y = int(base.height * 0.06)
    pos = args.position
    if pos == "top-left":
        xy = (margin_x, margin_y)
    elif pos == "top-right":
        xy = (base.width - rotated.width - margin_x, margin_y)
    elif pos == "bottom-left":
        xy = (margin_x, base.height - rotated.height - margin_y)
    elif pos == "bottom-right":
        xy = (base.width - rotated.width - margin_x, base.height - rotated.height - margin_y)
    else:
        xy = ((base.width - rotated.width) // 2, (base.height - rotated.height) // 2)
    base.alpha_composite(rotated, (max(0, xy[0]), max(0, xy[1])))
    return base.convert("RGB")


def render_pdf(src, workdir, dpi):
    prefix = os.path.join(workdir, "page")
    cmd = ["pdftoppm", "-r", str(dpi), "-png", src, prefix]
    subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, timeout=120)
    pages = sorted(f for f in os.listdir(workdir) if f.startswith("page") and f.endswith(".png"))
    if not pages:
        raise RuntimeError("PDF 渲染失败：没有页面")
    return [Image.open(os.path.join(workdir, p)) for p in pages]


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--input", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--text", required=True)
    parser.add_argument("--position", default="center")
    parser.add_argument("--angle", type=int, default=45)
    parser.add_argument("--opacity", type=float, default=0.15)
    parser.add_argument("--size", type=int, default=48)
    parser.add_argument("--font", default=DEFAULT_FONT)
    parser.add_argument("--dpi", type=int, default=150)
    parser.add_argument("--max-pages", type=int, default=50)
    args = parser.parse_args()
    ext = os.path.splitext(args.input)[1].lower()
    if ext == ".pdf":
        with tempfile.TemporaryDirectory(dir=os.path.dirname(args.output) or None, prefix="wm-") as work:
            images = render_pdf(args.input, work, args.dpi)
            if len(images) > args.max_pages:
                raise RuntimeError(f"PDF 页数超过水印处理上限 {args.max_pages}")
            out = []
            for idx, img in enumerate(images):
                top = img.height > img.width
                img = stamp(img, args, args.dpi)
                out.append(img)
                del top
            out[0].save(args.output, "PDF", resolution=float(args.dpi), save_all=True, append_images=out[1:])
    elif ext in IMAGE_EXT:
        img = Image.open(args.input)
        img = stamp(img, args, args.dpi)
        img.save(args.output, "PNG")
    else:
        raise RuntimeError("不支持为 %s 叠加水印（仅支持 PDF 和图片）" % (ext or "未知类型"))


if __name__ == "__main__":
    try:
        main()
    except Exception as exc:  # noqa: BLE001
        print(str(exc), file=sys.stderr)
        sys.exit(1)
