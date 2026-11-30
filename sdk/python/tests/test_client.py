import hashlib
import http.server
import json
import tempfile
import threading
import unittest
from pathlib import Path
from microvm_registry import APIError, Registry


class SDKTest(unittest.TestCase):
    def test_ranges_and_error(self):
        data = b"test-object" * 500
        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                if self.headers.get("Authorization") != "Bearer token":
                    self.send_response(401); self.end_headers(); return
                if self.path.startswith("/api/v1/objects/"):
                    offset = int(self.headers.get("Range", "bytes=0-").split("=")[1].split("-")[0])
                    self.send_response(206 if offset else 200)
                    if offset: self.send_header("Content-Range", f"bytes {offset}-{len(data)-1}/{len(data)}")
                    self.end_headers(); self.wfile.write(data[offset:]); return
                self.send_response(404); self.end_headers(); self.wfile.write(b'{"error":{"message":"missing"}}')
            def log_message(self, *args): pass
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        thread = threading.Thread(target=server.serve_forever, daemon=True); thread.start()
        try:
            client = Registry(f"http://127.0.0.1:{server.server_port}", "token")
            with tempfile.TemporaryDirectory() as root:
                target = Path(root) / "disk"
                target.with_name("disk.part").write_bytes(data[:100])
                client.download_object("sha256:" + hashlib.sha256(data).hexdigest(), target, len(data))
                self.assertEqual(target.read_bytes(), data)
            with self.assertRaises(APIError) as err: client.artifacts()
            self.assertEqual(err.exception.status, 404)
        finally: server.shutdown(); server.server_close(); thread.join()

    def test_url_validation(self):
        with self.assertRaises(ValueError): Registry("file:///etc/passwd")
        with self.assertRaises(ValueError): Registry("https://secret@localhost")


if __name__ == "__main__": unittest.main()
