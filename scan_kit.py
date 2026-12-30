#!/usr/bin/env python3
"""Scan post-processing helpers: blank-page detection, auto crop/rotate/enhance, PDF merge."""
import argparse
import json
import os
import sys

from PIL import Image, ImageChops, ImageEnhance, ImageOps


def is_blank(img):
    gray = img.convert("L")
    hist = gray.histogram()
    total = sum(hist)
    if total == 0:
        return True
    dark = sum(hist[:200])
    if dark / total < 0.004:
        return True
    stat = gray.getextrema()
    return stat[1] - stat[0] < 18


def autocrop(img):
    gray = img.convert("L")
    inv = ImageOps.invert(gray).point(lambda v: 255 if v > 40 else 0)
    bbox = inv.getbbox()
    if not bbox:
        return img
    w, h = img.size
    bw, bh = bbox[2] - bbox[0], bbox[3] - bbox[1]
    if bw < w * 0.05 or bh < h * 0.05:
        return img
    # 留一点边距并限制最大裁剪幅度
    pad = 8
    box = (max(0, bbox[0] - pad), max(0, bbox[1] - pad), min(w, bbox[2] + pad), min(h, bbox[3] + pad))
    if (box[2] - box[0]) * (box[3] - box[1]) < w * h * 0.2:
        return img
    return img.crop(box)


def autorotate(img):
    w, h = img.size
    gray = img.convert("L")
    inv = ImageOps.invert(gray).point(lambda v: 255 if v > 40 else 0)
    bbox = inv.getbbox()
    if not bbox:
        return img
    bw, bh = bbox[2] - bbox[0], bbox[3] - bbox[1]
    if h > w and bw > bh * 1.25:
        return img.rotate(-90, expand=True)
    if w > h and bh > bw * 1.25:
        return img.rotate(90, expand=True)
    return img


def enhance(img):
    img = img.convert("L").convert("RGB")
    img = ImageOps.autocontrast(img, cutoff=1)
    img = ImageEnhance.Contrast(img).enhance(1.15)
    return img


def cmd_process(args):
    img = Image.open(args.input)
    img.load()
    blank = is_blank(img) if (args.check_blank or args.drop_blank) else False
    out = img
    if args.autocrop:
        out = autocrop(out)
    if args.autorotate:
        out = autorotate(out)
    if args.enhance:
        out = enhance(out)
    out.save(args.output, "PNG")
    return {"blank": bool(blank), "width": out.size[0], "height": out.size[1]}


def cmd_merge(args):
    names = [n for n in (args.pages or "").split(",") if n]
    if not names:
        names = sorted(f for f in os.listdir(args.dir) if f.startswith("page-") or f.startswith("proc-"))
    images = []
    for n in names:
        p = n if os.path.isabs(n) else os.path.join(args.dir, n)
        im = Image.open(p).convert("RGB")
        images.append(im)
    if not images:
        raise RuntimeError("没有可合并的扫描页")
    images[0].save(args.output, "PDF", resolution=200.0, save_all=True, append_images=images[1:])
    return {"pages": len(images)}


def main():
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(dest="cmd", required=True)
    p = sub.add_parser("process")
    p.add_argument("--input", required=True)
    p.add_argument("--output", required=True)
    p.add_argument("--check-blank", action="store_true")
    p.add_argument("--drop-blank", action="store_true")
    p.add_argument("--autocrop", action="store_true")
    p.add_argument("--autorotate", action="store_true")
    p.add_argument("--enhance", action="store_true")
    m = sub.add_parser("merge")
    m.add_argument("--dir", required=True)
    m.add_argument("--output", required=True)
    m.add_argument("--pages", default="")
    args = ap.parse_args()
    try:
        fn = {"process": cmd_process, "merge": cmd_merge}[args.cmd]
        print(json.dumps(fn(args), ensure_ascii=False))
    except Exception as exc:  # noqa: BLE001
        print(str(exc), file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
