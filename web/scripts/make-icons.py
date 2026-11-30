#!/usr/bin/env python3
"""用鸿蒙版应用图标生成 Web / PWA 的全套图标。

源图就是仓库里 `web/public/icons/app_icon.png` —— 从鸿蒙工程
`TVBoxTV/AppScope/resources/base/media/app_icon.png` 原样拷过来的 512px 版本
（紫色渐变 + 月亮 + 播放键）。改图标时只替换这一个文件，再跑本脚本。

生成清单（都在 web/public/icons/）：
  app_icon.png          512  顶栏 Logo，保留透明圆角（= 源图，不动）
  icon-512.png          512  PWA any
  icon-192.png          192  PWA any
  icon-maskable-512.png 512  PWA maskable（满幅，圆角补满）
  icon-maskable-192.png 192  同上
  apple-touch-icon.png  180  iOS 主屏（iOS 不支持透明，必须满幅）
  favicon-32.png        32   浏览器标签页

为什么 maskable / apple-touch 要单独做：这两个用途会被系统用自己的形状去裁
（圆形、squircle），源图的透明圆角裁完会露出一圈白/黑边，所以先把透明角补满。

补满的做法：透明像素按最近邻扩散（颜色自然外扩）→ 高斯模糊成一层渐变底 →
再把带羽化的原图叠上去。羽化是为了让圆角弧线处的锐利边缘融进底里，否则
在 512px 下能看出一圈很细的接缝。

跑法：python3 scripts/make-icons.py
依赖：Pillow + numpy
"""

from pathlib import Path

import numpy as np
from PIL import Image, ImageFilter

ROOT = Path(__file__).resolve().parents[1]
ICONS = ROOT / "public" / "icons"
SRC = ICONS / "app_icon.png"


def bleed(img: Image.Image) -> Image.Image:
    """把透明像素用最近的不透明像素颜色补满（4 邻域逐层扩散）。

    只处理 alpha < 8 的像素，已有内容一个像素都不动。
    """
    arr = np.array(img.convert("RGBA"))
    h, w = arr.shape[:2]
    rgb = arr[..., :3].astype(np.float32)
    known = arr[..., 3] >= 8

    for _ in range(600):
        if known.all():
            break
        acc = np.zeros_like(rgb)
        cnt = np.zeros((h, w), dtype=np.float32)

        def spread(y_dst, y_src, x_dst, x_src):
            k = known[y_src, x_src]
            v = rgb[y_src, x_src]
            acc[y_dst, x_dst] += v * k[..., None]
            cnt[y_dst, x_dst] += k

        all_y, all_x = slice(None), slice(None)
        spread(slice(1, h), slice(0, h - 1), all_x, all_x)  # 上邻
        spread(slice(0, h - 1), slice(1, h), all_x, all_x)  # 下邻
        spread(all_y, all_y, slice(1, w), slice(0, w - 1))  # 左邻
        spread(all_y, all_y, slice(0, w - 1), slice(1, w))  # 右邻

        upd = (~known) & (cnt > 0)
        if not upd.any():
            break
        rgb[upd] = acc[upd] / cnt[upd][..., None]
        known = known | upd

    arr[..., :3] = np.clip(np.rint(rgb), 0, 255).astype(np.uint8)
    arr[..., 3] = 255
    return Image.fromarray(arr, "RGBA")


def flatten(img: Image.Image) -> Image.Image:
    """把圆角补满，返回满幅不透明图（maskable / iOS 用）。"""
    bg = bleed(img).filter(ImageFilter.GaussianBlur(16))
    layer = img.convert("RGBA")
    feathered = layer.getchannel("A").filter(ImageFilter.GaussianBlur(2.5))
    layer.putalpha(feathered)
    out = bg.copy()
    out.alpha_composite(layer)
    return out


def save(img: Image.Image, name: str, size: int) -> None:
    img.resize((size, size), Image.LANCZOS).save(ICONS / name, optimize=True)
    print(f"  {name:22s} {size}x{size}")


def main() -> None:
    if not SRC.exists():
        raise SystemExit(f"找不到源图：{SRC}")
    src = Image.open(SRC).convert("RGBA")
    if src.size != (512, 512):
        src = src.resize((512, 512), Image.LANCZOS)

    full = flatten(src)

    print(f"源图 {SRC.name} {src.size[0]}x{src.size[1]}")
    # app_icon.png 就是源图本身（顶栏 Logo 用它，保留透明圆角），不重写，免得二次编码
    print(f"  {'app_icon.png (源图)':22s} {src.size[0]}x{src.size[1]}")
    save(src, "icon-512.png", 512)
    save(src, "icon-192.png", 192)
    save(full, "icon-maskable-512.png", 512)
    save(full, "icon-maskable-192.png", 192)
    save(full, "apple-touch-icon.png", 180)
    save(src, "favicon-32.png", 32)
    print("完成")


if __name__ == "__main__":
    main()
