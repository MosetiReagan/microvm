# Python SDK

Install from the checkout: `python3 -m pip install ./sdk/python`.
Python 3.10+; no runtime dependencies.

```python
import os
from microvm_registry import Registry

registry = Registry("http://127.0.0.1:8080", os.environ["MVR_TOKEN"])
registry.upload("guest.mvar", progress=lambda upload_id, done, total: print(upload_id, done, total))
print(registry.inspect("local", "guest", "1.0"))
print(registry.verify("local", "guest", "1.0"))
registry.download_bundle("local", "guest", "1.0", "download.mvar")
```

Persist the upload ID from the progress callback and pass `upload_id=...` to
resume across process restarts. Downloads of individual objects persist a `.part`
file, issue ranges, and verify SHA-256 and declared size before atomic rename.
Generated bundle downloads stream but restart as a whole; use object downloads
for resumable large transfers. `download_bundle` is a transport operation; run
`microvm-registry verify` before extraction or execution in another runtime.

`APIError` exposes `status`, `message`, `request_id`. Timeouts and bounded retries
are configurable. JSON methods are typed with `Any` because manifest schema
extensions are versioned at the API boundary. Host registration returns a unique
credential once; use that credential for the host agent, not an owner token.
