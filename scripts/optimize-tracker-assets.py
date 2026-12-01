"""Make compact PNG thumbnails from a staged upstream portrait tree."""

from argparse import ArgumentParser
from io import BytesIO
from pathlib import Path

from PIL import Image


def optimize_portraits(source: Path, destination: Path) -> None:
    for original in sorted(source.rglob("*.png")):
        target = destination / original.relative_to(source)
        target.parent.mkdir(parents=True, exist_ok=True)

        with Image.open(original) as image:
            portrait = image.convert("RGBA")
        portrait.thumbnail((160, 160), Image.Resampling.LANCZOS)
        # Keep color and alpha lossless if the resized PNG is already small.
        with BytesIO() as lossless:
            portrait.save(lossless, format="PNG", optimize=True)
            data = lossless.getvalue()
        if len(data) > 25 * 1024:
            palette = portrait.quantize(colors=256, method=Image.Quantize.FASTOCTREE)
            with BytesIO() as indexed:
                palette.save(indexed, format="PNG", optimize=True)
                if indexed.tell() < len(data):
                    data = indexed.getvalue()
        target.write_bytes(data)


if __name__ == "__main__":
    parser = ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    optimize_portraits(args.source, args.destination)
