"""Compare one unabridged single-session trace to a fresh filtered replay.

Only aggregates are printed. This checks frame counts, tool ownership, outcome
sizes and cached originals without displaying command lines or response text.
"""
from __future__ import annotations

import argparse
import hashlib
import re
import json
from collections import Counter, defaultdict, deque
from pathlib import Path


def read(path):
    with path.open(encoding="utf-8-sig") as f:
        for line in f:
            if line.strip():
                yield json.loads(line)


def frames(rows):
    return Counter((r["rpc"], r["direction"]) for r in rows)


def require(condition, message):
    if not condition:
        raise ValueError(message)


def check(snapshot: Path, replay: Path, cache: Path):
    source, result = list(read(snapshot)), list(read(replay))
    require(frames(source) == frames(result), "RPC / direction counts differ")
    require(not any(r.get("mutated") for r in source), "expected unmodified input")
    calls, sessions, originals = {}, set(), defaultdict(deque)
    for row in source:
        d = row.get("decoded", {})
        if d.get("session_id"):
            sessions.add(d["session_id"])
        if row["rpc"] == "SubscribeToToolCalls" and d.get("invocation_id"):
            tool = ".".join(filter(None, [d.get("namespace"), d["tool_name"]]))
            calls[d["invocation_id"]] = (d["execution_id"], tool)
        if row["rpc"] in {"Execute", "Wait", "Terminate"} and d.get("state"):
            texts = [t.get("text", "") for t in d.get("content_items", []) if t["kind"] == "text"]
            originals[row["rpc"], d.get("cell_id")].append(texts)
    require(len(sessions) == 1, "expected one session")
    routes, changes = Counter(), Counter()
    before = after = cached = linked = 0
    indexes = {}
    for row in result:
        h = row.get("hook")
        if row.get("mutated"):
            require(h and h["stage"] == "outcome" and row["direction"] == "host->core", "unexpected mutation")
        if not h:
            continue
        tag = f"frame {row['seq']}"
        require(not h.get("error") and not h.get("warning"), tag + " hook warning or error")
        sid = row.get("session_id")
        require(sid in sessions, tag + " wrong session")
        if h["stage"] == "raw":
            expected = calls.get(row.get("invocation_id"))
            require(expected and expected == (row.get("execution_id"), ",".join(row.get("tools", []))),
                    tag + " incorrect invocation mapping")
            linked += 1
            continue
        d = row["decoded"]
        texts = originals[row["rpc"], d.get("cell_id")].popleft()
        require(h["before"] == sum(len(s.encode()) for s in texts), tag + " input bytes differ")
        require(h["blocks"] == len(texts), tag + " text block count differs")
        require(row.get("execution_id"), tag + " missing execution")
        routes[h["route"]] += 1
        changes.update(s["name"] for s in h.get("steps", []) if s["changed"])
        before += h["before"]
        after += h["after"]
        for item in h.get("cache", []):
            folder = hashlib.sha256(sid.encode()).hexdigest()[:32]
            file = (cache / item["ref"]).resolve()
            key = file.relative_to(cache.resolve()).as_posix()
            require(re.fullmatch(rf"\d{{4}}-\d{{2}}-\d{{2}}/{folder}/[a-f0-9]{{24}}\.(txt|json)", key), tag + " cache outside session")
            index = file.parent / "trajectory.jsonl"
            if index not in indexes:
                entries = {}
                for entry in read(index):
                    require(not ({"decoded", "raw_b64"} & entry.keys()) and
                            "input_preview" not in entry["hook"], tag + " payload in index")
                    entries[entry["pid"], entry["seq"], entry["time"]] = entry
                indexes[index] = entries
            entry = indexes[index].get((row["pid"], row["seq"], row["time"]))
            require(entry and entry["session_id"] == sid and entry["hook"]["cache"] == h["cache"],
                    tag + " missing or inconsistent cache index")
            data = file.read_bytes()
            require(hashlib.sha256(data).hexdigest()[:len(file.stem)] == file.stem, tag + " cache hash mismatch")
            recovered = json.loads(data) if file.suffix == ".json" else [data.decode()]
            require(len(data) == item["bytes"], tag + " file size mismatch")
            if not item.get("strategy"):
                require(recovered == texts, tag + " cached original differs")
            cached += 1
    require(not any(originals.values()), "missing outcomes")
    require(linked == frames(source)["CompleteToolCall", "core->host"], "missing tool completions")
    return dict(frames=len(result), linked_calls=linked, outcomes=sum(routes.values()),
                changed=sum(bool(r.get("mutated")) for r in result), routes=routes,
                strategies=changes, before_bytes=before, after_bytes=after, verified_caches=cached)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("snapshot", type=Path)
    parser.add_argument("replay", type=Path)
    parser.add_argument("--cache-dir", type=Path)
    args = parser.parse_args()
    print(json.dumps(check(args.snapshot, args.replay, args.cache_dir or Path(str(args.replay) + ".cache")), indent=2))
