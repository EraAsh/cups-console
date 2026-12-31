"""Normalize one untrusted, bounded photo; stdout carries only the new JPEG."""
import io
import math
import sys
import warnings

from PIL import Image, ImageOps

Image.MAX_IMAGE_PIXELS = 24_000_000
warnings.simplefilter('error', Image.DecompressionBombWarning)


def decode():
    path, kind, rotate, color, *crop = sys.argv[1:]
    with Image.open(path, formats=[kind]) as source:
        w, h = source.size
        if max(w, h) > 10_000 or w * h > Image.MAX_IMAGE_PIXELS or getattr(source, 'n_frames', 1) != 1:
            raise ValueError()
        image = ImageOps.exif_transpose(source)
        w, h = image.size
        l, t, r, b = map(float, crop)
        image = image.crop((math.floor(l * w), math.floor(t * h), math.ceil(r * w), math.ceil(b * h)))
        if rotate != '0':
            image = image.rotate(-int(rotate), expand=True)
        image.thumbnail((3600, 3600), Image.Resampling.LANCZOS)
        if 'A' in image.getbands() or 'transparency' in image.info:
            rgba = image.convert('RGBA')
            image = Image.new('RGB', rgba.size, 'white')
            image.paste(rgba, mask=rgba.getchannel('A'))
        else:
            image = image.convert('RGB')
        if color == 'monochrome':
            image = ImageOps.grayscale(image).convert('RGB')
        image.info.clear()
        output = io.BytesIO()
        image.save(output, 'JPEG', quality=94, subsampling=0)
        if output.tell() > 16 * 1024 * 1024:
            raise ValueError()
        sys.stdout.buffer.write(output.getbuffer())


try:
    decode()
except (OSError, ValueError, SyntaxError, Image.DecompressionBombError, Image.DecompressionBombWarning):
    sys.exit(2)
