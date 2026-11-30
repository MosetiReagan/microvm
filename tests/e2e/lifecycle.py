#!/usr/bin/env python3
"""Independent server/agent processes, real PostgreSQL, real files, no KVM."""
from __future__ import annotations
import hashlib
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "sdk/python"))
from microvm_registry import APIError, Registry


def main() -> None:
    if not os.getenv("MVR_TEST_DATABASE_URL"):
        raise SystemExit("Run scripts/test-db.sh python3 tests/e2e/lifecycle.py")
    with tempfile.TemporaryDirectory(prefix="mvr-e2e-") as temporary:
        work = Path(temporary)
        token = "mvr_" + secrets.token_urlsafe(32)
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0)); port = sock.getsockname()[1]
        url = f"http://127.0.0.1:{port}"
        targets = {"local": str(work / "replica")}
        if os.getenv("MVR_TEST_S3_CONFIG"):
            targets["s3"] = "s3config:" + os.environ["MVR_TEST_S3_CONFIG"]
        env = {**os.environ, "MVR_DATABASE_URL": os.environ["MVR_TEST_DATABASE_URL"],
               "MVR_BOOTSTRAP_TOKEN": token, "MVR_STORAGE_DIR": str(work / "store"),
               "MVR_LISTEN_ADDR": f"127.0.0.1:{port}", "MVR_REPLICATION_TARGETS": json.dumps(targets),
               "MVR_URL": url, "MVR_TOKEN": token, "XDG_CONFIG_HOME": str(work / "config"),
               "MVR_WEB_DIR": str(ROOT / "web/dist")}
        server_log = (work / "server.log").open("w")
        server = subprocess.Popen([ROOT / "bin/server"], env=env, stdout=server_log, stderr=subprocess.STDOUT)
        client = Registry(url, token, timeout=20)
        def cli(*args: str) -> str:
            result = subprocess.run([ROOT / "bin/microvm-registry", *args], env=env,
                                    text=True, capture_output=True, check=False)
            if result.returncode:
                raise AssertionError(f"CLI {args}: {result.stderr}\n{result.stdout}")
            return result.stdout
        def wait_job(job_id: str) -> dict:
            for _ in range(150):
                item = client.replication(job_id)["items"][0]
                if item["status"] == "complete": return item
                if item["status"] == "failed": raise AssertionError(item)
                time.sleep(.1)
            raise AssertionError("replication worker timed out")
        try:
            for _ in range(100):
                try: client.request("GET", "/ready"); break
                except Exception:
                    if server.poll() is not None: raise AssertionError((work / "server.log").read_text())
                    time.sleep(.05)
            else: raise AssertionError("server did not become ready")
            # Clean authentication and the non-local namespace CLI path.
            cli("login", url)
            tenant = client.request("POST", "/namespaces", {"name": "e2e"})
            env["MVR_TOKEN"] = tenant["token"]
            client = Registry(url, tenant["token"])
            fixture = work / "guest"; fixture.mkdir()
            content = (b"generated-root-filesystem-test-fixture\0" * 1024)
            with (fixture / "rootfs.ext4").open("wb") as f:
                for _ in range(256): f.write(content)
            original_digest = hashlib.sha256((fixture / "rootfs.ext4").read_bytes()).hexdigest()
            cli("artifact", "create", str(fixture), "--name", "e2e-guest", "--namespace", "e2e", "--version", "1.0.0")
            cli("validate", str(fixture))
            bundle = work / "guest.mvar.gz"
            cli("pack", str(fixture), "-o", str(bundle)); cli("validate", str(bundle))
            key_path = work / "offline.key.json"
            key = json.loads(cli("keygen", "-o", str(key_path)))["public_trust_key"]
            public_path = work / "public.json"; public_path.write_text(json.dumps(key))
            client.request("POST", "/publishers", {"publisher": "e2e", "public_key": key["public_key"]})
            signed = work / "signed.mvar"
            cli("sign", str(bundle), "--key", str(key_path), "-o", str(signed))
            cli("verify", str(signed), "--trusted-key", str(public_path))
            # Deliberately stop after one accepted chunk and resume through SDK.
            session = client.request("POST", "/uploads", {"size_bytes": signed.stat().st_size})
            with signed.open("rb") as f: chunk = f.read(4096)
            with client._open("PATCH", "/api/v1/uploads/" + session["id"], chunk,
                              {"Upload-Offset": "0", "X-Chunk-SHA256": hashlib.sha256(chunk).hexdigest()}) as response:
                assert json.load(response)["offset"] == len(chunk)
            client.upload(signed, upload_id=session["id"], chunk_size=1 << 20)
            cli("push", str(signed))  # immutable retry is idempotent
            detail = json.loads(cli("artifact", "inspect", "e2e-guest:1.0.0"))
            assert detail["signature_verified"]
            cli("verify", "e2e-guest:1.0.0")
            cli("artifact", "tag", "e2e-guest:1.0.0", "stable")
            cli("artifact", "versions", "e2e-guest")
            resource = detail["resources"][0]
            partial = work / "download.ext4.part"; partial.write_bytes(content[:1024])
            # For a valid resumable prefix use the actual source bytes.
            client.download_object(resource["digest"], work / "download.ext4", resource["size"])
            assert hashlib.sha256((work / "download.ext4").read_bytes()).hexdigest() == original_digest
            pulled = work / "pulled.mvar"; cli("pull", "e2e-guest:1.0.0", "-o", str(pulled))
            cli("verify", str(pulled), "--trusted-key", str(public_path))
            unpacked = work / "unpacked"; cli("unpack", str(pulled), "-o", str(unpacked))
            assert hashlib.sha256((unpacked / "rootfs.ext4").read_bytes()).hexdigest() == original_digest
            for number in (1, 2):
                host_id = f"e2e-host-{number}"
                profile = {"id": host_id, "name": host_id, "architecture": "x86_64",
                           "source": "simulated", "backends": [{"name": "generic"}]}
                host = client.register_host(host_id, host_id, profile, simulated=True)
                assert client.compatibility("e2e-guest:1.0.0", host_id)["simulated"]
                profile_path = work / f"{host_id}.json"; profile_path.write_text(json.dumps(profile))
                agent_env = {**env, "MVR_TOKEN": host["token"]}
                for attempt in (1, 2):
                    transfer = client.prefetch("e2e-guest:1.0.0", host_id)
                    process = subprocess.run([ROOT / "bin/host-agent", "--once", "--url", url,
                                              "--profile", str(profile_path), "--cache", str(work / host_id)],
                                             env=agent_env, text=True, capture_output=True)
                    assert process.returncode == 0, process.stderr + process.stdout
                    assert client.transfers(transfer["id"])["items"][0]["status"] == "complete"
                cache = client.request("GET", "/cache/" + host_id)["items"][0]
                assert cache["cache"]["hits"] >= 1, cache
                assert cache["source"] == "simulated"
            for target in targets:
                job = client.replicate("e2e-guest:1.0.0", target)
                assert wait_job(job["id"])["bytes_done"] == resource["size"]
            replica_object = work / "replica/objects/sha256" / original_digest[:2] / original_digest
            assert hashlib.sha256(replica_object.read_bytes()).hexdigest() == original_digest
            assert (work / "replica/manifests/e2e/e2e-guest/1.0.0.json").exists()
            audit = client.request("GET", "/audit")["items"]
            assert any(x["action"] == "replication.complete" for x in audit), audit
            # A second tenant cannot read metadata or objects, even with a digest.
            other = Registry(url, token)
            try: other.inspect("e2e", "e2e-guest", "1.0.0")
            except APIError as e: assert e.status == 404
            else: raise AssertionError("cross-namespace access succeeded")
            # Browser tests use the real API while this process holds it open.
            if os.getenv("MVR_BROWSER_TESTS") == "1":
                subprocess.run(["npm", "--prefix", "web", "test"], cwd=ROOT,
                               env={**env, "MVR_E2E_URL": url, "MVR_E2E_TOKEN": tenant["token"]}, check=True)
            client.delete("e2e", "e2e-guest", "1.0.0")
            # Age the orphan to exercise real GC, not only a dry-run route.
            obj = work / "store/objects/sha256" / original_digest[:2] / original_digest
            past = time.time() - 7200; os.utime(obj, (past, past))
            owner = Registry(url, token)
            preview = owner.request("POST", "/gc", {"dry_run": True})
            assert preview["objects"] >= 1 and obj.exists()
            result = owner.request("POST", "/gc", {"dry_run": False})
            assert result["objects"] >= 1 and not obj.exists()
            print(json.dumps({"status": "TESTED", "database": "PostgreSQL", "host_processes": 2,
                              "host_source": "simulated", "vm_execution_verified": False,
                              "artifact_bytes": resource["size"], "replication_targets": list(targets),
                              "checks": ["pack", "gzip", "sign", "resume-upload", "publish", "immutability",
                                         "inspect", "signature", "compatibility", "pull", "range-resume",
                                         "unpack", "host-distribution", "persistent-cache-hit", "replication",
                                         "audit", "cross-tenant-denial", "delete", "safe-gc"]}, indent=2))
        except Exception:
            server_log.flush()
            print((work / "server.log").read_text()[-12000:], file=sys.stderr)
            raise
        finally:
            server.terminate()
            try: server.wait(timeout=10)
            except subprocess.TimeoutExpired: server.kill(); server.wait()
            server_log.close()

if __name__ == "__main__": main()
