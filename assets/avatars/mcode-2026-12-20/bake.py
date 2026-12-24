from PIL import Image, ImageDraw, ImageFont

S = 1024
SS = 4  # supersample
RING = (0, 183, 255)  # #00B7FF
SURFACE = (255, 250, 243)
FONT = '/System/Library/Fonts/Supplemental/Arial Bold.ttf'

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

def badge(kind):
    b = int(0.32 * S * SS)
    tile = Image.new('RGBA', (b, b), (0, 0, 0, 0))
    d = ImageDraw.Draw(tile)
    bw = int(0.025 * S * SS)
    if kind == 'A':
        d.ellipse([0, 0, b - 1, b - 1], fill=SURFACE + (255,))
        d.ellipse([bw, bw, b - 1 - bw, b - 1 - bw], fill=(255, 174, 88, 255))
        fg = (37, 21, 3)
    else:
        r = int(0.075 * S * SS)
        d.rounded_rectangle([0, 0, b - 1, b - 1], radius=r, fill=SURFACE + (255,))
        d.rounded_rectangle([bw, bw, b - 1 - bw, b - 1 - bw], radius=max(r - bw, 0), fill=(169, 34, 72, 255))
        fg = (255, 255, 255)
    f = ImageFont.truetype(FONT, int(0.23 * S * SS))
    d.text((b / 2, b / 2 + 0.02 * b), kind, font=f, fill=fg + (255,), anchor='mm')
    return tile.resize((int(0.32 * S), int(0.32 * S)), Image.LANCZOS)

def bake(base_path, out, mark=None):
    base = Image.open(base_path).convert('RGB').resize((S, S), Image.LANCZOS)
    ov = ring_overlay()
    if mark:
        tile = badge(mark)
        b = tile.size[0]
        import math
        if mark == 'A':
            dist = S / 2 - b / 2 - 0.015 * S
        else:
            dist = S / 2 - (b / 2) * math.sqrt(2) - 0.015 * S
        cx = S / 2 + dist / math.sqrt(2)
        cy = S / 2 + dist / math.sqrt(2)
        ov.alpha_composite(tile, (int(cx - b / 2), int(cy - b / 2)))
    base = base.convert('RGBA')
    base.alpha_composite(ov)
    base.convert('RGB').save(out)
    print('saved', out)

bake('base-qingci.png', 'final-qingci.png')
bake('base-yinpo.png', 'final-yinpo.png')
bake('base-dian.jpg', 'final-modai.png', 'A')
bake('base-dian.jpg', 'final-xuedai.png', 'V')
bake('base-chenyan.png', 'final-chenyan.png')

# contact sheet: 40px and 24px on light + dark
names = ['final-qingci.png', 'final-yinpo.png', 'final-modai.png', 'final-xuedai.png', 'final-chenyan.png']
sheet = Image.new('RGB', (5 * 120, 2 * 120), (255, 250, 243))
dark = Image.new('RGB', (5 * 120, 2 * 120), (33, 29, 25))
for i, n in enumerate(names):
    im = Image.open(n)
    for row, sz in ((0, 40), (1, 24)):
        t = im.resize((sz, sz), Image.LANCZOS)
        x = i * 120 + 60 - sz // 2
        y = row * 120 + 60 - sz // 2
        sheet.paste(t, (x, y))
        dark.paste(t, (x, y))
sheet.save('sheet-light.png')
dark.save('sheet-dark.png')
print('sheets saved')