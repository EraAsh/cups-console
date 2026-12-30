#!/usr/bin/env python3
"""ID card helper: detect edges, perspective-warp, adjust, compose layout PDF/preview."""
import argparse
import json
import math
import os
import sys

from PIL import Image, ImageDraw, ImageEnhance, ImageFilter, ImageFont

try:
    import cv2
    import numpy as np
except Exception:  # pragma: no cover
    cv2 = None
    np = None

CARD_W_MM, CARD_H_MM = 85.6, 54.0
CARD_W_PX, CARD_H_PX = 1011, 638  # 300 dpi
FONT_CANDIDATES = [
    "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
    "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
]


def load_font(px):
    for p in FONT_CANDIDATES:
        if os.path.exists(p):
            try:
                return ImageFont.truetype(p, max(6, int(px)))
            except Exception:
                pass
    return ImageFont.load_default()


def cv2_or_die():
    if cv2 is None or np is None:
        raise RuntimeError("缺少 OpenCV（python3-opencv），无法处理证件图像")


def order_points(pts):
    pts = np.array(pts, dtype="float32")
    s = pts.sum(axis=1)
    d = np.diff(pts, axis=1).reshape(-1)
    rect = np.zeros((4, 2), dtype="float32")
    rect[0] = pts[np.argmin(s)]
    rect[2] = pts[np.argmax(s)]
    rect[1] = pts[np.argmin(d)]
    rect[3] = pts[np.argmax(d)]
    return rect


def quality_report(gray, img_w, img_h):
    warnings = []
    lap = cv2.Laplacian(gray, cv2.CV_64F).var()
    if lap < 60:
        warnings.append({"code": "blur", "message": "图片可能模糊，建议重拍或提高清晰度"})
    mean = float(gray.mean())
    if mean < 60:
        warnings.append({"code": "dark", "message": "图片偏暗，建议增加光线或提高亮度"})
    elif mean > 205:
        warnings.append({"code": "bright", "message": "图片过曝，可能丢失细节"})
    glare = float((gray > 244).mean())
    if glare > 0.08:
        warnings.append({"code": "glare", "message": "可能有反光，建议避开强光重拍"})
    return warnings


def cmd_detect(args):
    cv2_or_die()
    img = cv2.imread(args.input)
    if img is None:
        raise RuntimeError("无法读取图片")
    h, w = img.shape[:2]
    scale = min(1.0, 1000.0 / max(w, h))
    small = cv2.resize(img, (int(w * scale), int(h * scale)))
    gray = cv2.cvtColor(small, cv2.COLOR_BGR2GRAY)
    gray = cv2.GaussianBlur(gray, (5, 5), 0)
    edges = cv2.Canny(gray, 40, 140)
    edges = cv2.dilate(edges, np.ones((5, 5), np.uint8), iterations=2)
    contours, _ = cv2.findContours(edges, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    contours = sorted(contours, key=cv2.contourArea, reverse=True)[:10]
    area_total = small.shape[0] * small.shape[1]
    corners = None
    for c in contours:
        peri = cv2.arcLength(c, True)
        approx = cv2.approxPolyDP(c, 0.02 * peri, True)
        if len(approx) == 4 and cv2.contourArea(c) > 0.15 * area_total and cv2.isContourConvex(approx):
            corners = order_points(approx.reshape(4, 2))
            break
    report = {"auto": False, "corners": None, "warnings": []}
    full_gray = cv2.cvtColor(img, cv2.COLOR_BGR2GRAY)
    report["warnings"] = quality_report(full_gray, w, h)
    if corners is None:
        report["warnings"].append({"code": "detect_failed", "message": "未能自动识别证件边缘，请手动拖动四个角点"})
        return report
    corners = corners / scale
    report["auto"] = True
    report["corners"] = [[round(float(x), 1), round(float(y), 1)] for x, y in corners]
    # 完整性：角点是否贴边
    if any(x < w * 0.02 or x > w * 0.98 or y < h * 0.02 or y > h * 0.98 for x, y in corners):
        report["warnings"].append({"code": "incomplete", "message": "证件边缘可能不完整，请重新拍摄完整证件"})
    # 长宽比检查
    tl, tr, br, bl = corners
    width = (abs(tr[0] - tl[0]) + abs(br[0] - bl[0])) / 2
    height = (abs(bl[1] - tl[1]) + abs(br[1] - tr[1])) / 2
    if height > 0:
        ratio = width / height
        if ratio < 1.35 or ratio > 1.85:
            report["warnings"].append({"code": "aspect", "message": "检测到的长宽比接近身份证比例（85.6×54）时效果最好"})
    return report


def warp_from_corners(img, corners):
    cv2_or_die()
    src = order_points(corners)
    dst = np.array([[0, 0], [CARD_W_PX - 1, 0], [CARD_W_PX - 1, CARD_H_PX - 1], [0, CARD_H_PX - 1]], dtype="float32")
    matrix = cv2.getPerspectiveTransform(src, dst)
    warped = cv2.warpPerspective(img, matrix, (CARD_W_PX, CARD_H_PX), flags=cv2.INTER_CUBIC)
    return warped


def cmd_warp(args):
    cv2_or_die()
    img = cv2.imread(args.input)
    if img is None:
        raise RuntimeError("无法读取图片")
    corners = json.loads(args.corners)
    warped = warp_from_corners(img, corners)
    cv2.imwrite(args.output, warped)
    return {"ok": True, "width": CARD_W_PX, "height": CARD_H_PX}


def cmd_auto(args):
    """detect + warp in one go; writes warped image, returns corners/warnings."""
    cv2_or_die()
    report = cmd_detect(args)
    out = {"auto": report["auto"], "corners": report["corners"], "warnings": report["warnings"]}
    if report["corners"]:
        img = cv2.imread(args.input)
        warped = warp_from_corners(img, np.array(report["corners"], dtype="float32"))
        cv2.imwrite(args.output, warped)
        out["warped"] = True
    else:
        out["warped"] = False
    return out


def cmd_adjust(args):
    img = Image.open(args.input).convert("RGB")
    if args.gray:
        img = img.convert("L").convert("RGB")
    if args.brightness != 1 or args.contrast != 1:
        img = ImageEnhance.Brightness(img).enhance(args.brightness)
        img = ImageEnhance.Contrast(img).enhance(args.contrast)
    if args.sharpen > 0:
        img = ImageEnhance.Sharpness(img).enhance(1 + args.sharpen)
    if args.angle:
        img = img.rotate(args.angle, resample=Image.BICUBIC, expand=False)
    if args.rotate % 360:
        img = img.rotate(-args.rotate, expand=True)
    w, h = img.size
    if args.crop:
        x0, y0, x1, y1 = [float(v) for v in args.crop.split(",")]
        img = img.crop((int(x0 * w), int(y0 * h), int(x1 * w), int(y1 * h)))
        w, h = img.size
    if args.scale != 1.0:
        canvas = img.resize((max(1, int(w * args.scale)), max(1, int(h * args.scale))), Image.LANCZOS)
        img = canvas
    img.save(args.output, "PNG")
    return {"ok": True, "width": img.size[0], "height": img.size[1]}


def stamp_watermark(base, args):
    if not getattr(args, "wm_text", ""):
        return base
    opacity = max(0.05, min(0.6, getattr(args, "wm_opacity", 0.15)))
    px = max(8, int(getattr(args, "wm_size", 48) * 300 / 72))
    font = load_font(max(8, int(px * 0.55)))
    text = args.wm_text
    draw = ImageDraw.Draw(base)
    bbox = draw.textbbox((0, 0), text, font=font)
    tw, th = max(1, bbox[2] - bbox[0]), max(1, bbox[3] - bbox[1])
    layer = Image.new("RGBA", (tw + 40, th + 40), (0, 0, 0, 0))
    ld = ImageDraw.Draw(layer)
    ld.text((20 - bbox[0], 20 - bbox[1]), text, font=font, fill=(40, 40, 40, int(255 * opacity)))
    layer = layer.rotate(-getattr(args, "wm_angle", 45), expand=True, resample=Image.BICUBIC)
    pos = getattr(args, "wm_position", "center")
    margins = int(min(base.size) * 0.06)
    if pos == "outside" and getattr(args, "wm_outside_y", None) is not None:
        xy = ((base.size[0] - layer.size[0]) // 2, int(args.wm_outside_y))
    elif pos == "top-left":
        xy = (margins, margins)
    elif pos == "top-right":
        xy = (base.size[0] - layer.size[0] - margins, margins)
    elif pos == "bottom-left":
        xy = (margins, base.size[1] - layer.size[1] - margins)
    elif pos == "bottom-right":
        xy = (base.size[0] - layer.size[0] - margins, base.size[1] - layer.size[1] - margins)
    else:
        xy = ((base.size[0] - layer.size[0]) // 2, (base.size[1] - layer.size[1]) // 2)
    overlay = Image.new("RGBA", base.size, (0, 0, 0, 0))
    overlay.paste(layer, (max(0, xy[0]), max(0, xy[1])), layer)
    return Image.alpha_composite(base.convert("RGBA"), overlay).convert("RGB")


def mm_to_px(mm, dpi):
    return int(round(mm * dpi / 25.4))


def cmd_layout(args):
    opt = json.loads(args.options) if args.options else {}
    dpi = int(opt.get("dpi", 300))
    page_w_mm = float(opt.get("page_w_mm", 210))
    page_h_mm = float(opt.get("page_h_mm", 297))
    landscape = opt.get("orientation") == "landscape"
    if landscape:
        page_w_mm, page_h_mm = page_h_mm, page_w_mm
    page_w, page_h = mm_to_px(page_w_mm, dpi), mm_to_px(page_h_mm, dpi)
    margin = mm_to_px(float(opt.get("margin_mm", 8)), dpi)
    gap = mm_to_px(float(opt.get("gap_mm", 4)), dpi)
    off_x = mm_to_px(float(opt.get("offset_x_mm", 0)), dpi)
    off_y = mm_to_px(float(opt.get("offset_y_mm", 0)), dpi)

    scale = 1.0
    cs = str(opt.get("card_scale", "actual"))
    if cs == "110":
        scale = 1.1
    elif cs == "120":
        scale = 1.2
    elif cs == "custom":
        scale = float(opt.get("card_scale_percent", 100)) / 100.0
    copies = max(1, min(6, int(opt.get("copies_per_page", 1))))
    arrangement = opt.get("arrangement", "same-page-vertical")

    card_w = mm_to_px(CARD_W_MM * scale, dpi)
    card_h = mm_to_px(CARD_H_MM * scale, dpi)

    def load_card(path):
        if not path or not os.path.exists(path):
            return None
        img = Image.open(path).convert("RGB").resize((card_w, card_h), Image.LANCZOS)
        return img

    front = load_card(opt.get("front_path"))
    back = load_card(opt.get("back_path"))
    if arrangement in ("same-page-vertical", "same-page-horizontal") and (front is None or back is None):
        raise RuntimeError("正反面同页排版需要同时上传正面和反面")
    if arrangement == "front-only" and front is None:
        raise RuntimeError("缺少正面图片")
    if arrangement == "back-only" and back is None:
        raise RuntimeError("缺少反面图片")

    if arrangement == "same-page-vertical":
        cards = []
        for _ in range(copies):
            cards += [("front", front), ("back", back)]
        cols, rows = 1, len(cards)
    elif arrangement == "same-page-horizontal":
        cards = []
        for _ in range(copies):
            cards += [("front", front), ("back", back)]
        cols, rows = len(cards), 1
    elif arrangement == "separate":
        cards = [("front", front)] * copies
        cols, rows = 1, copies
        back = back
    elif arrangement == "front-only":
        cards = [("front", front)] * copies
        cols, rows = 1, copies
    elif arrangement == "back-only":
        cards = [("back", back)] * copies
        cols, rows = 1, copies
    else:
        raise RuntimeError("不支持的排版方式：%s" % arrangement)

    need_w = cols * card_w + (cols - 1) * gap
    need_h = rows * card_h + (rows - 1) * gap
    avail_w = page_w - 2 * margin
    avail_h = page_h - 2 * margin
    if need_w > avail_w or need_h > avail_h:
        raise RuntimeError("排版超出纸张可打印区域：需要 %d×%d px，可用 %d×%d px" % (need_w, need_h, avail_w, avail_h))

    border = bool(opt.get("border", False))
    rounded = bool(opt.get("rounded", False))
    crop_marks = bool(opt.get("crop_marks", False))
    labels = bool(opt.get("labels", False))
    label_font = load_font(int(3.2 * dpi / 25.4)) if labels else None

    def draw_card(page, card_img, x, y, kind):
        if rounded:
            mask = Image.new("L", (card_w, card_h), 0)
            ImageDraw.Draw(mask).rounded_rectangle([0, 0, card_w - 1, card_h - 1], radius=int(min(card_w, card_h) * 0.035), fill=255)
            page.paste(card_img, (x, y), mask)
        else:
            page.paste(card_img, (x, y))
        d = ImageDraw.Draw(page)
        if border:
            d.rectangle([x - 1, y - 1, x + card_w, y + card_h], outline=(120, 120, 120), width=1)
        if crop_marks:
            ln = int(4 * dpi / 25.4)
            for px, py, dx, dy in ((x, y, -1, -1), (x + card_w, y, 1, -1), (x, y + card_h, -1, 1), (x + card_w, y + card_h, 1, 1)):
                d.line([px, py, px + dx * ln, py], fill=(130, 130, 130), width=1)
                d.line([px, py, px, py + dy * ln], fill=(130, 130, 130), width=1)
        if labels and label_font is not None:
            text = "正面 FRONT" if kind == "front" else "反面 BACK"
            d.text((x, max(0, y - label_font.size - 6)), text, fill=(90, 90, 90), font=label_font)

    def compose_page(items, grid_cols, grid_rows):
        page = Image.new("RGB", (page_w, page_h), "white")
        total_w = grid_cols * card_w + (grid_cols - 1) * gap
        total_h = grid_rows * card_h + (grid_rows - 1) * gap
        start_x = (page_w - total_w) // 2 + off_x
        start_y = (page_h - total_h) // 2 + off_y
        for i, (kind, img) in enumerate(items):
            cx = start_x + (i % grid_cols) * (card_w + gap)
            cy = start_y + (i // grid_cols) * (card_h + gap)
            draw_card(page, img, cx, cy, kind)
        if getattr(args, "wm_position", "center") == "outside":
            below = start_y + total_h + gap
            args.wm_outside_y = below if below + 10 < page_h else None
        page = stamp_watermark(page, args)
        return page

    if arrangement == "separate":
        pages = [compose_page([("front", front)] * copies, 1, copies), compose_page([("back", back)] * copies, 1, copies)]
    else:
        pages = [compose_page(cards, cols, rows)]

    if args.preview:
        pages[0].save(args.preview, "PNG")
    pages[0].save(args.output, "PDF", resolution=float(dpi), save_all=True, append_images=pages[1:])
    info = {
        "pages": len(pages),
        "page_w_mm": round(page_w_mm, 1),
        "page_h_mm": round(page_h_mm, 1),
        "card_w_mm": round(CARD_W_MM * scale, 1),
        "card_h_mm": round(CARD_H_MM * scale, 1),
        "scale": scale,
        "dpi": dpi,
    }
    return info


def main():
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest="cmd", required=True)
    p = sub.add_parser("detect")
    p.add_argument("--input", required=True)
    p = sub.add_parser("auto")
    p.add_argument("--input", required=True)
    p.add_argument("--output", required=True)
    p = sub.add_parser("warp")
    p.add_argument("--input", required=True)
    p.add_argument("--corners", required=True)
    p.add_argument("--output", required=True)
    p = sub.add_parser("adjust")
    p.add_argument("--input", required=True)
    p.add_argument("--output", required=True)
    p.add_argument("--rotate", type=int, default=0)
    p.add_argument("--angle", type=float, default=0)
    p.add_argument("--scale", type=float, default=1.0)
    p.add_argument("--brightness", type=float, default=1.0)
    p.add_argument("--contrast", type=float, default=1.0)
    p.add_argument("--sharpen", type=float, default=0)
    p.add_argument("--gray", action="store_true")
    p.add_argument("--crop", default="")
    p = sub.add_parser("layout")
    p.add_argument("--options", required=True)
    p.add_argument("--output", required=True)
    p.add_argument("--preview", default="")
    p.add_argument("--wm-text", dest="wm_text", default="")
    p.add_argument("--wm-position", dest="wm_position", default="center")
    p.add_argument("--wm-angle", dest="wm_angle", type=int, default=45)
    p.add_argument("--wm-opacity", dest="wm_opacity", type=float, default=0.15)
    p.add_argument("--wm-size", dest="wm_size", type=int, default=48)
    args = parser.parse_args()
    handlers = {"detect": cmd_detect, "auto": cmd_auto, "warp": cmd_warp, "adjust": cmd_adjust, "layout": cmd_layout}
    try:
        result = handlers[args.cmd](args)
        print(json.dumps(result, ensure_ascii=False))
    except Exception as exc:  # noqa: BLE001
        print(str(exc), file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
