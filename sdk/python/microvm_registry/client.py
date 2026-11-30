from __future__ import annotations

import hashlib
import json
import os
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any, Callable, BinaryIO


class APIError(Exception):
    def __init__(self, status: int, message: str, request_id: str = ""):
        self.status, self.message, self.request_id = status, message, request_id
        super().__init__(f"registry HTTP {status}: {message}")


class IntegrityError(Exception):
    pass


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req: Any, fp: Any, code: int, msg: str,
                         headers: Any, newurl: str) -> None:
        return None


class Registry:
    """A synchronous, dependency-free client. Tokens are never put into URLs.

    GET requests retry transient HTTP failures. Upload PATCH retries resume from
    the last server-acknowledged offset, including after a client restart.
    """
    def __init__(self, url: str, token: str = "", *, timeout: float = 60,
                 retries: int = 3):
        parsed = urllib.parse.urlsplit(url)
        if parsed.scheme not in ("http", "https") or not parsed.hostname or parsed.username:
            raise ValueError("registry URL must be HTTP(S) without embedded credentials")
        self.url, self.token = url.rstrip("/"), token
        self.timeout, self.retries = timeout, retries
        self._opener = urllib.request.build_opener(_NoRedirect())

    def _open(self, method: str, path: str, data: Any = None,
              headers: dict[str, str] | None = None) -> BinaryIO:
        if not path.startswith("/api/v1/") and path not in ("/ready", "/health"):
            raise ValueError("expected a versioned API path")
        hdr = {"Authorization": f"Bearer {self.token}",
               "User-Agent": "microvm-registry-python/0.1.0"}
        if headers:
            hdr.update(headers)
        for attempt in range(self.retries + 1):
            req = urllib.request.Request(self.url + path, data=data, method=method, headers=hdr)
            try:
                return self._opener.open(req, timeout=self.timeout)
            except urllib.error.HTTPError as exc:
                body = exc.read(1 << 20)
                try:
                    message = json.loads(body).get("error", {}).get("message", exc.reason)
                except (ValueError, AttributeError):
                    message = str(exc.reason)
                if method == "GET" and exc.code in (429, 502, 503, 504) and attempt < self.retries:
                    time.sleep(min(0.2 * 2**attempt, 2))
                    continue
                raise APIError(exc.code, str(message), exc.headers.get("X-Request-ID", "")) from exc
        raise RuntimeError("retry loop exhausted")

    def request(self, method: str, path: str, body: Any = None) -> Any:
        if not path.startswith("/api/v1/") and path not in ("/health", "/ready"):
            path = "/api/v1" + path
        data = json.dumps(body).encode() if body is not None else None
        with self._open(method, path, data, {"Content-Type": "application/json"}) as response:
            raw = response.read(4 << 20)
            return json.loads(raw) if raw else None

    def login(self, username: str, password: str, namespace: str = "local") -> Any:
        result = self.request("POST", "/api/v1/login", dict(username=username, password=password,
                                                           namespace=namespace))
        self.token = result["token"]
        return result

    @staticmethod
    def _artifact(namespace: str, name: str, version: str) -> str:
        return "/api/v1/artifacts/" + "/".join(urllib.parse.quote(x, safe="")
                                                  for x in (namespace, name, version))

    def artifacts(self, *, limit: int = 50, offset: int = 0) -> Any:
        return self.request("GET", f"/api/v1/artifacts?limit={limit}&offset={offset}")

    def inspect(self, namespace: str, name: str, version: str) -> Any:
        return self.request("GET", self._artifact(namespace, name, version))

    def verify(self, namespace: str, name: str, version: str) -> Any:
        return self.request("POST", self._artifact(namespace, name, version) + "/verify")

    def delete(self, namespace: str, name: str, version: str) -> None:
        self.request("DELETE", self._artifact(namespace, name, version))

    def upload(self, bundle: str | Path, *, upload_id: str | None = None,
               chunk_size: int = 8 << 20,
               progress: Callable[[str, int, int], None] | None = None) -> Any:
        if not 0 < chunk_size <= 16 << 20:
            raise ValueError("chunk_size must be 1..16 MiB")
        path = Path(bundle)
        total = path.stat().st_size
        if upload_id is None:
            upload_id = self.request("POST", "/api/v1/uploads", {"size_bytes": total})["id"]
        session_path = "/api/v1/uploads/" + urllib.parse.quote(upload_id, safe="")
        state = self.request("GET", session_path)
        if state["size_bytes"] != total:
            raise ValueError("upload session size does not match local bundle")
        offset = state["offset"]
        if progress:
            progress(upload_id, offset, total)
        with path.open("rb") as source:
            failures = 0
            while offset < total:
                source.seek(offset)
                chunk = source.read(min(chunk_size, total - offset))
                if not chunk:
                    raise IntegrityError("local bundle changed during upload")
                try:
                    with self._open("PATCH", session_path, chunk,
                                    {"Upload-Offset": str(offset),
                                     "X-Chunk-SHA256": hashlib.sha256(chunk).hexdigest(),
                                     "Content-Type": "application/octet-stream"}) as response:
                        offset = json.load(response)["offset"]
                    failures = 0
                except (OSError, APIError) as exc:
                    failures += 1
                    if failures > self.retries or isinstance(exc, APIError) and exc.status not in (409, 429, 500, 502, 503, 504):
                        raise
                    time.sleep(min(0.2 * 2**failures, 2))
                    offset = self.request("GET", session_path)["offset"]
                if progress:
                    progress(upload_id, offset, total)
        return self.request("POST", session_path + "/publish")

    def download_object(self, digest: str, destination: str | Path, size: int) -> Path:
        if len(digest) != 71 or not digest.startswith("sha256:"):
            raise ValueError("SHA-256 digest required")
        int(digest[7:], 16)
        target = Path(destination)
        target.parent.mkdir(parents=True, exist_ok=True)
        partial = target.with_name(target.name + ".part")
        if target.exists() and self._digest(target) == digest and target.stat().st_size == size:
            return target
        for attempt in range(self.retries + 1):
            offset = partial.stat().st_size if partial.exists() else 0
            if offset > size:
                partial.unlink()
                offset = 0
            try:
                if offset < size or not partial.exists():
                    headers = {"Range": f"bytes={offset}-"} if offset else {}
                    with self._open("GET", "/api/v1/objects/" + digest, headers=headers) as response:
                        if response.status == 200:
                            offset = 0
                        elif response.status != 206 or not response.headers.get("Content-Range", "").startswith(f"bytes {offset}-"):
                            raise IntegrityError("server returned a mismatched range")
                        with partial.open("ab" if offset else "wb") as output:
                            received = offset
                            while chunk := response.read(64 << 10):
                                received += len(chunk)
                                if received > size:
                                    raise IntegrityError("download exceeds manifest size")
                                output.write(chunk)
                            output.flush()
                            os.fsync(output.fileno())
                if partial.stat().st_size != size or self._digest(partial) != digest:
                    partial.unlink(missing_ok=True)
                    raise IntegrityError("download failed digest or size verification")
                os.replace(partial, target)
                return target
            except (OSError, IntegrityError):
                if attempt == self.retries:
                    raise
                time.sleep(0.2 * 2**attempt)
        raise IntegrityError("download retries exhausted")

    @staticmethod
    def _digest(path: Path) -> str:
        h = hashlib.sha256()
        with path.open("rb") as source:
            while chunk := source.read(1 << 20):
                h.update(chunk)
        return "sha256:" + h.hexdigest()

    def download_bundle(self, namespace: str, name: str, version: str,
                        destination: str | Path) -> Path:
        target = Path(destination)
        target.parent.mkdir(parents=True, exist_ok=True)
        temporary = target.with_name(target.name + ".part")
        with self._open("GET", self._artifact(namespace, name, version) + "/bundle") as response:
            with temporary.open("wb") as output:
                while chunk := response.read(1 << 20):
                    output.write(chunk)
                output.flush()
                os.fsync(output.fileno())
        os.replace(temporary, target)
        return target

    def compatibility(self, artifact: str, host_id: str) -> Any:
        return self.request("POST", "/api/v1/compatibility/check", {"artifact": artifact, "host_id": host_id})

    def register_host(self, host_id: str, name: str, profile: dict[str, Any],
                      *, simulated: bool = False) -> Any:
        return self.request("POST", "/api/v1/hosts", dict(id=host_id, name=name,
                                                        profile=profile, simulated=simulated))

    def hosts(self) -> Any:
        return self.request("GET", "/api/v1/hosts")

    def prefetch(self, artifact: str, host_id: str, priority: int = 0) -> Any:
        return self.request("POST", "/api/v1/transfers", dict(artifact=artifact, host_id=host_id,
                                                            priority=priority))

    def transfers(self, transfer_id: str = "") -> Any:
        return self.request("GET", "/api/v1/transfers" + ("/" + urllib.parse.quote(transfer_id, safe="") if transfer_id else ""))

    def replicate(self, artifact: str, target: str) -> Any:
        return self.request("POST", "/api/v1/replication", dict(artifact=artifact, target=target))

    def replication(self, job_id: str = "") -> Any:
        return self.request("GET", "/api/v1/replication" + ("/" + urllib.parse.quote(job_id, safe="") if job_id else ""))
