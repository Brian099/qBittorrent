"""Create deterministic tiny .torrent fixtures for the qBittorrent admin e2e tests."""
from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path


def bencode(value) -> bytes:
    if isinstance(value, int):
        return b"i" + str(value).encode() + b"e"
    if isinstance(value, bytes):
        return str(len(value)).encode() + b":" + value
    if isinstance(value, str):
        return bencode(value.encode())
    if isinstance(value, list):
        return b"l" + b"".join(bencode(v) for v in value) + b"e"
    if isinstance(value, dict):
        out = b"d"
        for key in sorted(value):
            out += bencode(key) + bencode(value[key])
        return out + b"e"
    raise TypeError(type(value))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--host", default="127.0.0.1", help="host used in announce/webseed URLs")
    args = parser.parse_args()
    out_dir = Path(__file__).resolve().parent / "generated"
    out_dir.mkdir(exist_ok=True)

    content = bytes(((i * 37 + 11) % 256) for i in range(262144))
    piece_length = 32768
    pieces = b"".join(
        hashlib.sha1(content[i : i + piece_length]).digest()
        for i in range(0, len(content), piece_length)
    )
    result = {}
    variants = [
        # Web-seed variant exercised through the UI's file upload path.
        ("webseed", "qbittorrent-admin-e2e.bin", f"http://{args.host}:18090/announce",
         [f"http://{args.host}:18089/qbittorrent-admin-e2e.bin"]),
        # Tracker + local seeder variant for a real peer-to-peer download.
        ("seeded", "qbittorrent-admin-seeded-e2e.bin", f"http://{args.host}:18090/announce", None),
    ]
    for variant, name, announce, webseeds in variants:
        if not (out_dir / name).exists() or (out_dir / name).read_bytes() != content:
            (out_dir / name).write_bytes(content)
        info = {
            "length": len(content),
            "name": name,
            "piece length": piece_length,
            "pieces": pieces,
        }
        torrent = {"announce": announce, "info": info}
        if webseeds:
            torrent["url-list"] = webseeds
        torrent_bytes = bencode(torrent)
        (out_dir / f"qbittorrent-admin-{variant}.torrent").write_bytes(torrent_bytes)
        result[variant] = {
            "name": name,
            "size": len(content),
            "sha256": hashlib.sha256(content).hexdigest(),
            "infohash": hashlib.sha1(bencode(info)).hexdigest(),
            "torrentSha256": hashlib.sha256(torrent_bytes).hexdigest(),
        }
    (out_dir / "manifest.json").write_text(json.dumps(result, indent=2), encoding="utf-8")
    print((out_dir / "manifest.json").read_text(encoding="utf-8"))


if __name__ == "__main__":
    main()
