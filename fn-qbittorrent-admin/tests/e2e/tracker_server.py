"""Minimal in-memory HTTP BitTorrent tracker for the local end-to-end test."""
from __future__ import annotations

import argparse
import socket
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse


def bencode(value) -> bytes:
    if isinstance(value, int):
        return b"i" + str(value).encode() + b"e"
    if isinstance(value, bytes):
        return str(len(value)).encode() + b":" + value
    if isinstance(value, str):
        return bencode(value.encode())
    if isinstance(value, dict):
        return b"d" + b"".join(bencode(k) + bencode(value[k]) for k in sorted(value)) + b"e"
    if isinstance(value, list):
        return b"l" + b"".join(bencode(v) for v in value) + b"e"
    raise TypeError(type(value))


def make_handler(peers, advertised_ip):
    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def do_GET(self):
            parsed = urlparse(self.path)
            if parsed.path != "/announce":
                self.send_error(404)
                return
            params = parse_qs(parsed.query)
            try:
                port = int(params["port"][0])
            except (KeyError, ValueError, IndexError):
                self.send_error(400)
                return
            # Both test clients run on the NAS and may connect over loopback,
            # while the BitTorrent client filters loopback peer addresses.
            # Advertise the NAS LAN address so the peer-validity check passes.
            ip = advertised_ip or self.client_address[0]
            peers[port] = ip
            compact = b"".join(
                socket.inet_aton(peer_ip) + peer_port.to_bytes(2, "big")
                for peer_port, peer_ip in sorted(peers.items())
                if peer_port != port
            )
            body = bencode({
                "complete": 1,
                "incomplete": 1,
                "interval": 10,
                "min interval": 5,
                "peers": compact,
            })
            self.send_response(200)
            self.send_header("Content-Type", "text/plain")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            print(f"announce port={port} peers={sorted(peers)}", flush=True)

        def log_message(self, fmt, *args):
            pass

    return Handler


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=18090)
    parser.add_argument("--bind", default="127.0.0.1")
    parser.add_argument("--advertise-ip", default="")
    args = parser.parse_args()
    server = ThreadingHTTPServer((args.bind, args.port), make_handler({}, args.advertise_ip))
    print(f"tracker on {args.bind}:{args.port}", flush=True)
    server.serve_forever()


if __name__ == "__main__":
    main()
