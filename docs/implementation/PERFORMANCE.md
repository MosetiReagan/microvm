# Performance reproduction

Measured results and interpretation are in FINAL_DELIVERY_REPORT.md; raw output
is under `evidence/benchmarks.txt`, `memory.txt`, and `e2e-browser.txt`.

```sh
go test -run '^$' -bench . -benchmem -benchtime=3x \
  ./internal/storage ./internal/manifest ./internal/packaging ./internal/cache
scripts/test-db.sh go test -run '^$' -bench BenchmarkMetadataList -benchmem -benchtime=3x ./internal/api
go test -c -o /tmp/mvr-storage-bench ./internal/storage
/usr/bin/time -v /tmp/mvr-storage-bench -test.run '^$' \
  -test.bench 'BenchmarkCASStreaming/128MiB$' -test.benchmem -test.benchtime=1x
make e2e
```

Do not compare local cache/hash/pack benchmarks to end-to-end network throughput.
Record CPU allocation, disk, filesystem/cache conditions, artifact size,
concurrency and remote latency for capacity planning. S3 replication includes a
full verified GET after upload, so budget extra read traffic and time. Benchmark
longer/more concurrently on production-like hardware before capacity claims.
