"""Ring avatars for the 2026-12-22 batch.

The ring recipe is the one from mcode-2026-12-20/bake.py: electric blue #00B7FF,
7.5% of the canvas wide, with a short soft glow on its inner edge. The base is
resized to 1024 px and the corners outside the ring stay as they are.

  python3 bake.py <base image> <output png> [--ring]
"""
import sys
from PIL import Image, ImageDraw

S = 1024
SS = 4  # supersample
RING = (0, 183, 255)  # #00B7FF


def ring_overlay():
    W = S * SS
    ov = Image.new('RGBA', (W, W), (0, 0, 0, 0))
    d = ImageDraw.Draw(ov)
    t = int(0.075 * W)
    c = W // 2
    d.ellipse([c - c, c - c, c + c, c + c], fill=RING + (255,))
    d.ellipse([c - (c - t), c - (c - t), c + (c - t), c + (c - t)], fill=(0, 0, 0, 0))
    # soft inner glow, ~2% of size, fading alpha
    g = int(0.02 * W)
    for i, a in enumerate((70, 40, 18)):
        r0 = c - t - g * (i + 1) // 3
        r1 = c - t - g * i // 3
        d.ellipse([c - r1, c - r1, c + r1, c + r1], fill=RING + (a,))
        d.ellipse([c - r0, c - r0, c + r0, c + r0], fill=(0, 0, 0, 0))
    return ov.resize((S, S), Image.LANCZOS)


def bake(base_path, out, ring):
    base = Image.open(base_path).convert('RGB').resize((S, S), Image.LANCZOS).convert('RGBA')
    if ring:
        base.alpha_composite(ring_overlay())
    base.convert('RGB').save(out)
    print('saved', out, 'ring' if ring else 'no ring')


if __name__ == '__main__':
    args = [a for a in sys.argv[1:] if not a.startswith('--')]
    if len(args) != 2:
        raise SystemExit(__doc__)
    bake(args[0], args[1], '--ring' in sys.argv[1:])
