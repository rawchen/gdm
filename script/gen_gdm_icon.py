# -*- coding: utf-8 -*-
"""生成 GDM 应用图标：蓝紫渐变徽章 + 居中的白色 G 字母。"""
import os
import numpy as np
from PIL import Image, ImageDraw, ImageFilter, ImageFont

S = 1024
OUT_PNG = r"d:/GolandProjects/GDM/build/appicon.png"
OUT_ICO = r"d:/GolandProjects/GDM/build/windows/icon.ico"
FONT = r"C:/Windows/Fonts/seguibl.ttf"   # Segoe UI Black

yy, xx = np.mgrid[0:S, 0:S].astype(np.float32)


def lerp3(a, b, t):
    a = np.array(a, np.float32)
    b = np.array(b, np.float32)
    return a[None, None, :] + (b - a)[None, None, :] * t[..., None]


def radial(cx, cy, rad, power=2.0):
    d = np.sqrt(((xx - cx) / rad) ** 2 + ((yy - cy) / rad) ** 2)
    return np.clip(1.0 - d, 0, 1) ** power


def screen(arr01, color, g):
    """arr01 为 0..1 归一化数组，color 为 0..255 RGB。"""
    col = np.array(color, np.float32)[None, None, :] / 255.0
    f = (g * 0.95)[..., None]
    return 1.0 - (1.0 - arr01) * (1.0 - col * f)


# ---------- 1. 底色：三段式斜向渐变 ----------
t = np.clip((xx * 0.50 + yy * 0.50) / (S - 1), 0, 1)
seg1 = lerp3((86, 140, 246), (48, 98, 220), np.clip(t / 0.55, 0, 1))
seg2 = lerp3((42, 92, 214), (30, 48, 140), np.clip((t - 0.55) / 0.45, 0, 1))
base = seg1 * (t[..., None] <= 0.55) + seg2 * (t[..., None] > 0.55)

# 柔和光晕（强度受控，避免过曝）
b01 = base / 255.0
b01 = screen(b01, (150, 200, 255), radial(0.18 * S, 0.06 * S, 0.60 * S, 2.0) * 0.62)
b01 = screen(b01, (150, 110, 255), radial(0.96 * S, 0.98 * S, 0.55 * S, 1.9) * 0.50)
b01 = screen(b01, (80, 160, 255), radial(0.02 * S, 0.99 * S, 0.50 * S, 2.4) * 0.32)

rgb = np.clip(b01 * 255.0, 0, 255).astype(np.uint8)

# ---------- 2. 圆角徽章 ----------
INSET = 54
RADIUS = 208
badge_mask = Image.new("L", (S, S), 0)
ImageDraw.Draw(badge_mask).rounded_rectangle(
    [INSET, INSET, S - INSET - 1, S - INSET - 1], radius=RADIUS, fill=255
)

img = Image.new("RGBA", (S, S), (0, 0, 0, 0))
img.paste(Image.fromarray(rgb, "RGB"), (0, 0), badge_mask)

transparent = Image.new("RGBA", (S, S), (0, 0, 0, 0))

# ---------- 3. 顶部柔光 + 斜向光带 ----------
yyv = np.linspace(0, 1, S, dtype=np.float32)
gloss_a = (np.clip(1.0 - (yyv / 0.55), 0, 1) ** 1.7) * 46
gl = Image.new("RGBA", (S, S), (255, 255, 255, 0))
gl.putalpha(Image.fromarray(np.repeat(gloss_a[None, :], S, axis=0).astype(np.uint8), "L"))
img = Image.alpha_composite(img, Image.composite(gl, transparent, badge_mask))

streak = Image.new("L", (S, S), 0)
ImageDraw.Draw(streak).polygon(
    [(S * 0.30, -80), (S * 0.60, -80), (S * 0.16, S + 80), (S * -0.14, S + 80)], fill=34
)
streak = streak.filter(ImageFilter.GaussianBlur(70))
sl = Image.new("RGBA", (S, S), (255, 255, 255, 0))
sl.putalpha(streak)
img = Image.alpha_composite(img, Image.composite(sl, transparent, badge_mask))

# ---------- 4. 内描边 ----------
edge = Image.new("RGBA", (S, S), (0, 0, 0, 0))
ImageDraw.Draw(edge).rounded_rectangle(
    [INSET, INSET, S - INSET - 1, S - INSET - 1], radius=RADIUS,
    outline=(255, 255, 255, 52), width=4
)
img = Image.alpha_composite(img, edge)

# ---------- 5. GDM 字标 ----------
TARGET_W = 610


def render_text(size):
    f = ImageFont.truetype(FONT, size)
    bbox = f.getbbox("G")
    m = Image.new("L", (bbox[2] - bbox[0] + 80, bbox[3] - bbox[1] + 80), 0)
    ImageDraw.Draw(m).text((40 - bbox[0], 40 - bbox[1]), "G", font=f, fill=255)
    return m.crop(m.getbbox())


size = 300
for _ in range(40):
    t_img = render_text(size)
    if abs(t_img.width - TARGET_W) <= 3:
        break
    size = max(20, int(size * TARGET_W / t_img.width))
letters = render_text(size)

K = 0.13
H = letters.height
letters = letters.transform(
    letters.size, Image.AFFINE, (1, K, -K * (H - 1), 0, 1, 0), resample=Image.BICUBIC
)

text_y = (S - letters.height) // 2
text_x = (S - letters.width) // 2 - 30

# 阴影
sh = Image.new("L", (S, S), 0)
sh.paste(letters, (text_x, text_y + 18))
sh = sh.filter(ImageFilter.GaussianBlur(20)).point(lambda v: int(v * 0.45))
shl = Image.new("RGBA", (S, S), (6, 12, 30, 0))
shl.putalpha(sh)
img = Image.alpha_composite(img, shl)

# 字母渐变填充（随字标位置自适应）
lg = np.clip((yyv * S - text_y) / max(letters.height, 1), 0, 1)
lcol = np.array([255, 255, 255], np.float32)[None, :] + \
    (np.array([223, 236, 255], np.float32) - np.array([255, 255, 255], np.float32))[None, :] * lg[:, None]
lfill = Image.fromarray(np.repeat(lcol[None, :, :], S, axis=0).astype(np.uint8), "RGB").convert("RGBA")
lm = Image.new("L", (S, S), 0)
lm.paste(letters, (text_x, text_y))
lfill.putalpha(lm)
img = Image.alpha_composite(img, lfill)

# ---------- 6. 输出 ----------
os.makedirs(os.path.dirname(OUT_PNG), exist_ok=True)
img.save(OUT_PNG)
print("saved", OUT_PNG, img.size)

ico = img.copy()
ico.save(OUT_ICO, format="ICO",
         sizes=[(16, 16), (24, 24), (32, 32), (48, 48), (64, 64), (128, 128), (256, 256)])
print("saved", OUT_ICO)

# 预览拼图：1024 / 128 / 64 / 32
prev = Image.new("RGBA", (1024 + 128 + 64 + 32 + 60, 1024), (245, 246, 250, 255))
x = 0
for sz in (1024, 128, 64, 32):
    r = img.resize((sz, sz), Image.LANCZOS)
    prev.alpha_composite(r, (x, (1024 - sz) // 2))
    x += sz + 20
prev.convert("RGB").save(r"C:/Users/Administrator/AppData/Local/Temp/gdm_preview.png")
print("preview saved")
