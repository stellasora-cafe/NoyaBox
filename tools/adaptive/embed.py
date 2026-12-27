"""Assemble a relocatable CPython runtime from the pinned Windows build environment.
No downloads, user settings, model files or game executables go into this archive.
"""
from __future__ import annotations
import ast
import hashlib
import importlib.metadata as metadata
import io
import json
from pathlib import Path
import sys
from zipfile import ZipFile, ZipInfo, ZIP_DEFLATED, ZIP_STORED

HERE = Path(__file__).resolve().parent
PACKAGES = tuple("archspec astc-encoder-py attrs brotli etcpak fsspec lz4 Pillow texture2ddecoder tpk_ar UnityPy xxhash xxtea".split())


def write(z, name, b, compression=ZIP_DEFLATED):
    if not name or name.startswith((".", "/")) or ".." in name.split("/") or "\\" in name or ":" in name:
        raise ValueError(name)
    if name in z.NameToInfo:
        raise ValueError("duplicate member " + name)
    info = ZipInfo(name, date_time=(2026, 1, 1, 0, 0, 0))
    info.external_attr = 0o100644 << 16
    info.create_system = 3
    z.writestr(info, b, compress_type=compression, compresslevel=5 if compression else None)


def selected(path, names):
    s = path.read_text("utf8")
    units = {fn.name: ast.get_source_segment(s, fn) for fn in ast.parse(s).body
             if isinstance(fn, ast.FunctionDef) and fn.name in names}
    return "\n\n".join(units[n] for n in names) + "\n"


def app_files(jp, cn):
    code = {p.name: p.read_bytes() for p in (HERE/"runtime.py", HERE/"merge_art.py", HERE/"merge_text.py",
                                              jp/"arcx.py", jp/"lua53.py")}
    code["literal_ops.py"] = ("from collections import defaultdict\nfrom lua53 import Literal\n\n" +
        selected(jp/"patch_lua.py", ("leaves", "usages", "encoded", "patch", "verify_tree"))).encode()
    code["artwork_ops.py"] = (
        "from copy import copy\nfrom PIL import Image, ImageChops, ImageDraw, ImageOps\n"
        "from UnityPy.helpers.MeshHelper import MeshHandler\n"
        "from UnityPy.streams import EndianBinaryReader\nfrom merge_text import require\n\n" +
        selected(jp/"patch_ui_art.py", ("_payload", "_mesh", "_fit")) + "\n" +
        selected(cn/"layout.py", ("current_tree", "streamed_objects", "streams", "compact"))).encode()
    for name, raw in code.items():
        compile(raw, name, "exec")
    return code


def stdlib(root):
    data = io.BytesIO()
    skipped = {"__pycache__", "test", "tests", "tkinter", "idlelib", "ensurepip", "turtledemo",
               "site-packages", "venv", "lib2to3", "distutils", "unittest", "pydoc_data"}
    with ZipFile(data, "w") as lib:
        for src in sorted(root.rglob("*.py")):
            rel = src.relative_to(root)
            if skipped.isdisjoint(rel.parts):
                write(lib, rel.as_posix(), src.read_bytes(), ZIP_STORED)
    return data.getvalue()


def build(dest, jp, cn, crt):
    if sys.version_info[:2] != (3, 12) or sys.platform != "win32":
        raise RuntimeError("Requires Windows x64 with Python 3.12")
    root = Path(sys.base_prefix)
    # Use the matching x64 redistributable, never a developer's System32 copy.
    for name in ("vcruntime140.dll", "vcruntime140_1.dll"):
        if (crt/name).read_bytes() != (root/name).read_bytes():
            raise RuntimeError("MSVC runtime version differs from the Python distribution")
    record = {}
    with ZipFile(dest, "w", allowZip64=True) as z:
        for name in ("python.exe", "python312.dll", "python3.dll", "LICENSE.txt", "vcruntime140.dll", "vcruntime140_1.dll"):
            write(z, name, (root/name).read_bytes())
        write(z, "msvcp140.dll", (crt/"msvcp140.dll").read_bytes())
        for p in sorted((root/"DLLs").iterdir()):
            if p.name.startswith(("_test", "_ctypes_test", "_tkinter", "tcl", "tk8", "_msi")):
                continue
            if p.suffix.lower() in (".pyd", ".dll"):
                write(z, "DLLs/"+p.name, p.read_bytes())
        write(z, "Lib.zip", stdlib(root/"Lib"))
        write(z, "python312._pth", b"Lib.zip\r\nDLLs\r\ndeps\r\napp\r\n")
        for name in PACKAGES:
            d = metadata.distribution(name)
            record[d.name] = d.version
            for f in sorted(d.files or (), key=str):
                if ".." in f.parts or "__pycache__" in f.parts or f.name in ("RECORD", "direct_url.json", "INSTALLER", "REQUESTED"):
                    continue
                if f.suffix in (".pyc", ".pyi", ".pdb", ".lib"):
                    continue
                src = Path(f.locate())
                if src.is_file():
                    payload = src.read_bytes()
                    if f.as_posix() == "UnityPy/export/__init__.py":
                        # The consumer only processes texture and sprite data.
                        # Leave the optional audio backend out of this distribution.
                        payload = b"# Cafe package: audio export disabled.\n" + b"".join(
                            line for line in payload.splitlines(True) if b"AudioClipConverter" not in line)
                    write(z, "deps/" + f.as_posix(), payload)
        for name, raw in app_files(jp, cn).items():
            write(z, "app/"+name, raw)
        write(z, "versions.json", json.dumps(dict(python=sys.version.split()[0], packages=record),
                                              sort_keys=True, indent=2).encode())
    print(dest, dest.stat().st_size, hashlib.sha256(dest.read_bytes()).hexdigest())


if __name__ == "__main__":
    build(*map(Path, sys.argv[1:]))
