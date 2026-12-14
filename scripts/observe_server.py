#!/usr/bin/env python3
"""Micro HTTP + SSE server for codex-interpose live Core <-> Code Mode Host workbench."""

from __future__ import annotations

import argparse
import json
import os
import re
import sys
import time
import webbrowser
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlparse

SCRIPT_DIR = Path(__file__).resolve().parent
WORKBENCH_HTML = SCRIPT_DIR / "workbench.html"


def default_trace_path() -> Path:
    env_path = os.environ.get("CODEX_INTERPOSE_TRACE_LOG", "").strip()
    if env_path:
        return Path(env_path)
    local_app_data = os.environ.get("LOCALAPPDATA", "").strip()
    if local_app_data:
        return Path(local_app_data) / "codex-interpose" / "trace.jsonl"
    return Path.cwd() / "trace.jsonl"


def parse_jsonl_line(line: str) -> dict | None:
    line = line.strip()
    if not line:
        return None
    try:
        return json.loads(line)
    except json.JSONDecodeError:
        return {"raw_line": line, "rpc": "PARSE_ERROR", "direction": "unknown"}


def make_handler(trace_file: Path, cache_dir: Path | None = None):
    cache_root = (cache_dir or Path(str(trace_file) + ".cache")).resolve()

    class Handler(BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, fmt: str, *args) -> None:
            pass

        def _send_bytes(self, status: int, content_type: str, data: bytes) -> None:
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(data)))
            self.send_header("Cache-Control", "no-store")
            self.send_header("X-Content-Type-Options", "nosniff")
            self.send_header("Cross-Origin-Resource-Policy", "same-origin")
            self.send_header("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; frame-ancestors 'none'; base-uri 'none'")
            self.end_headers()
            self.wfile.write(data)

        def do_GET(self) -> None:
            path = urlparse(self.path).path

            if path.startswith("/api/cache/"):
                key = path.removeprefix("/api/cache/")
                if not re.fullmatch(r"(?:[0-9a-f]{32}/[0-9a-f]{64}|[0-9]{4}-[0-9]{2}-[0-9]{2}/[0-9a-f]{32}/[0-9a-f]{24})\.(txt|json)", key):
                    self._send_bytes(HTTPStatus.NOT_FOUND, "text/plain", b"Invalid cache key")
                    return
                try:
                    file = (cache_root / key).resolve(strict=True)
                    if not file.is_relative_to(cache_root) or not file.is_file():
                        raise FileNotFoundError
                    with file.open("rb") as f:
                        data = f.read(1024 * 1024 + 1)
                except (OSError, RuntimeError):
                    self._send_bytes(HTTPStatus.NOT_FOUND, "text/plain", b"Cache not found")
                    return
                if len(data) > 1024 * 1024:
                    data = data[:1024 * 1024] + b"\n[preview limited to 1 MiB]"
                self._send_bytes(HTTPStatus.OK, "text/plain; charset=utf-8", data)
                return

            if path in ("/", "/index.html", "/workbench.html"):
                if not WORKBENCH_HTML.exists():
                    self._send_bytes(HTTPStatus.NOT_FOUND, "text/plain; charset=utf-8", b"workbench.html not found")
                    return
                self._send_bytes(HTTPStatus.OK, "text/html; charset=utf-8", WORKBENCH_HTML.read_bytes())
                return

            if path == "/api/info":
                info = {
                    "trace_file": str(trace_file),
                    "cache_dir": str(cache_root),
                    "exists": trace_file.exists(),
                    "size": trace_file.stat().st_size if trace_file.exists() else 0,
                }
                self._send_bytes(
                    HTTPStatus.OK,
                    "application/json; charset=utf-8",
                    json.dumps(info, ensure_ascii=False).encode("utf-8"),
                )
                return

            if path == "/api/events":
                events = []
                if trace_file.exists():
                    with trace_file.open("r", encoding="utf-8", errors="replace") as f:
                        for line in f:
                            obj = parse_jsonl_line(line)
                            if obj is not None:
                                events.append(obj)
                self._send_bytes(
                    HTTPStatus.OK,
                    "application/json; charset=utf-8",
                    json.dumps(events, ensure_ascii=False).encode("utf-8"),
                )
                return

            if path == "/api/stream":
                self._handle_sse()
                return

            self._send_bytes(HTTPStatus.NOT_FOUND, "text/plain; charset=utf-8", b"Not Found")

        def _handle_sse(self) -> None:
            # This stream owns the connection until the browser disconnects.
            self.close_connection = True
            self.send_response(HTTPStatus.OK)
            self.send_header("Content-Type", "text/event-stream; charset=utf-8")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("Connection", "close")
            self.end_headers()

            cursor = self.headers.get("Last-Event-ID", "")
            offset = int(cursor) if cursor.isdecimal() and len(cursor) < 20 else 0
            if not offset and trace_file.exists():
                # Bound initial replay when old traces contain inline images.
                with trace_file.open("rb") as f:
                    start = max(0, trace_file.stat().st_size - 8 * 1024 * 1024)
                    if start:
                        f.seek(start)
                        f.readline()
                        offset = f.tell()
            last_ping = time.monotonic()

            try:
                while True:
                    sent_any = False
                    if trace_file.exists():
                        size = trace_file.stat().st_size
                        if size < offset:
                            offset = 0
                            self.wfile.write(b"event: reset\ndata: {}\n\n")
                            self.wfile.flush()

                        if size > offset:
                            with trace_file.open("rb") as f:
                                f.seek(offset)
                                while True:
                                    line = f.readline()
                                    if not line:
                                        break
                                    if not line.endswith(b"\n"):
                                        break
                                    offset = f.tell()
                                    obj = parse_jsonl_line(line.decode("utf-8", errors="replace"))
                                    if obj is not None:
                                        payload = json.dumps(obj, ensure_ascii=False)
                                        self.wfile.write(f"id: {offset}\ndata: {payload}\n\n".encode("utf-8"))
                                        sent_any = True
                            if sent_any:
                                self.wfile.flush()

                    now = time.monotonic()
                    if now - last_ping >= 10.0:
                        self.wfile.write(b": keepalive\n\n")
                        self.wfile.flush()
                        last_ping = now

                    time.sleep(0.15)
            except (BrokenPipeError, ConnectionResetError, ConnectionAbortedError, OSError):
                return

    return Handler


def main() -> int:
    parser = argparse.ArgumentParser(description="codex-interpose visual observer micro-server")
    parser.add_argument("--file", type=str, default="", help="Path to trace.jsonl")
    parser.add_argument("--cache-dir", default="", help="Override <trace>.cache")
    parser.add_argument("--host", type=str, default="127.0.0.1", help="Bind host (default: 127.0.0.1)")
    parser.add_argument("--port", type=int, default=18765, help="Bind port (default: 18765)")
    parser.add_argument("--open", action="store_true", help="Open workbench in default browser")
    args = parser.parse_args()

    trace_file = Path(args.file).expanduser().resolve() if args.file else default_trace_path()
    url = f"http://{args.host}:{args.port}/"

    cache = args.cache_dir or ("" if args.file else os.environ.get("CODEX_INTERPOSE_CACHE_DIR", ""))
    server = ThreadingHTTPServer((args.host, args.port), make_handler(trace_file, Path(cache) if cache else None))
    print(f"codex-interpose workbench listening on {url}", flush=True)
    print(f"observing trace file: {trace_file}", flush=True)
    print("Press Ctrl+C to stop.", flush=True)

    if args.open:
        webbrowser.open(url)

    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\nShutting down observer server.", flush=True)
    finally:
        server.server_close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
