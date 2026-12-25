"""Generate fnOS app icons from the supplied artwork in assets/app-icon-source.png.

The source is a 224 x 224 RGBA PNG. fnOS requires 64 x 64 ICON.PNG and a
256 x 256 ICON_256.PNG at the package root, plus matching desktop-entry icons
under app/ui/images.
"""
from __future__ import annotations

from pathlib import Path

from PIL import Image


ROOT = Path(__file__).resolve().parent.parent
SOURCE = ROOT / "assets" / "app-icon-source.png"


def main() -> None:
    with Image.open(SOURCE) as source:
        image = source.convert("RGBA")
        targets = [
            (ROOT / "ICON.PNG", 64),
            (ROOT / "ICON_256.PNG", 256),
            (ROOT / "app" / "ui" / "images" / "icon_64.png", 64),
            (ROOT / "app" / "ui" / "images" / "icon_256.png", 256),
            (ROOT / "src" / "backend" / "web" / "assets" / "icon.png", 256),
        ]
        for target, size in targets:
            target.parent.mkdir(parents=True, exist_ok=True)
            resized = image.resize((size, size), Image.Resampling.LANCZOS)
            resized.save(target, "PNG", optimize=True)
            print(f"{target}: {size}x{size}, {target.stat().st_size} bytes")


if __name__ == "__main__":
    main()
