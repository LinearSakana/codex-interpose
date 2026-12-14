"""Read a bounded UTF-8 window without loading the entire sidecar."""
import argparse
import sys
from pathlib import Path


def read_slice(path: Path, offset: int, count: int) -> str:
    if offset < 0 or not 1 <= count <= 4096:
        raise ValueError("offset must be nonnegative and count must be 1..4096")
    with path.open("rb") as f:
        f.seek(offset)
        data = f.read(count)
    # A window can start or end in the middle of a UTF-8 code point.
    return data.decode("utf-8", errors="ignore")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("path", type=Path)
    parser.add_argument("offset", type=int)
    parser.add_argument("count", type=int, nargs="?", default=2048)
    args = parser.parse_args()
    try:
        sys.stdout.reconfigure(encoding="utf-8")
        sys.stdout.write(read_slice(args.path, args.offset, args.count))
    except (OSError, ValueError, OverflowError) as error:
        parser.error(str(error))
