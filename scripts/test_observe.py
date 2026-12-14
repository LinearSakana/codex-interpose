"""Network tests against a temporary local observer, no real session data."""
import json
import tempfile
import threading
import unittest
from http.client import HTTPConnection
from http.server import ThreadingHTTPServer
from pathlib import Path

from observe_server import make_handler


class ObserverTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.trace = Path(folder.name) / "demo.jsonl"
        self.root = Path(str(self.trace) + ".cache")
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), make_handler(self.trace))
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        threading.Thread(target=self.server.serve_forever, args=(0.02,), daemon=True).start()
        self.conn = HTTPConnection(*self.server.server_address, timeout=3)
        self.addCleanup(self.conn.close)

    def test_cache_is_text_and_scoped(self):
        session, name = "2026-12-14/" + "a" * 32, "b" * 24 + ".txt"
        file = self.root / session / name
        file.parent.mkdir(parents=True)
        file.write_bytes(b"<script>alert(1)</script>")
        self.conn.request("GET", f"/api/cache/{session}/{name}")
        res = self.conn.getresponse()
        self.assertEqual(res.status, 200)
        self.assertEqual(res.headers.get_content_type(), "text/plain")
        self.assertEqual(res.read(), file.read_bytes())
        for key in (f"{session}/trajectory.jsonl", f"../{name}", "../demo.jsonl", f"{session}/../{name}"):
            self.conn.request("GET", "/api/cache/" + key)
            res = self.conn.getresponse()
            self.assertEqual(res.status, 404)
            res.read()

    def test_daily_cache(self):
        file = self.root / "2026-12-14" / ("a" * 32) / ("b" * 24 + ".json")
        file.parent.mkdir(parents=True)
        file.write_bytes(b"[]")
        self.conn.request("GET", "/api/cache/" + file.relative_to(self.root).as_posix())
        self.assertEqual(self.conn.getresponse().read(), b"[]")

    def test_sse_resume_uses_byte_offsets(self):
        first = '{"seq":1,"text":"中文"}\r\n'.encode()
        second = b'{"seq":2}\n'
        self.trace.write_bytes(first + second)
        self.conn.request("GET", "/api/stream", headers={"Last-Event-ID": str(len(first))})
        res = self.conn.getresponse()
        self.assertEqual(res.readline(), f"id: {len(first + second)}\n".encode())
        self.assertEqual(json.loads(res.readline().removeprefix(b"data: ")), {"seq": 2})
        res.close()


if __name__ == "__main__":
    unittest.main()
