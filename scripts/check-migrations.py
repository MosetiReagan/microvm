from pathlib import Path
for path in Path("migrations").glob("*.sql"):
    assert path.read_bytes() == (Path("internal/database") / path.name).read_bytes(), path
print("Embedded migration checksums match published SQL files")
