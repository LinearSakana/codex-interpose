"""Estimate follow-up reads per strategy from a chronological interpose trace."""
import argparse
import json
import re
from collections import Counter, defaultdict, deque
from pathlib import Path

from observe_server import default_trace_path

PASS = re.compile(r"(?m)^[ \t]*(?://|#)[ \t]*interpose:pass[ \t]*\r?$")
CACHE = re.compile(r"\b[a-f0-9]{16}\.(?:txt|json)\b", re.I)
LOOKUP = re.compile(r"\bALL_TOOLS\s*\.\s*(?:find|filter)\s*\(")


class Session:
    def __init__(self):
        self.sources = {}
        self.pending = deque()

    def execute(self, execution, source, hits, window):
        source = PASS.sub("", source).strip()
        self.sources[execution] = source
        files = set(CACHE.findall(source.lower()))
        lookup = LOOKUP.search(source)
        # A single request can recall multiple files, but assign each signal
        # only to the most recent matching outcome.
        retry = bool(source)
        for item in reversed(self.pending):
            item["age"] += 1
            if item["age"] > window:
                continue
            matched = files & item["files"].keys()
            reasons = {}
            for name in matched:
                owner = item["files"][name]
                for step in ([owner] if owner else item["steps"]):
                    reasons[step] = "cache"
            files.difference_update(matched)
            if retry and item["source"] == source:
                for step in item["steps"]:
                    reasons.setdefault(step, "retry")
                retry = False
            if lookup and "catalog" in item["steps"]:
                reasons.setdefault("catalog", "lookup")
                lookup = False
            for step, reason in reasons.items():
                if step in item["steps"] and step not in item["seen"]:
                    hits[step][reason] += 1
                    item["seen"].add(step)
        while self.pending and self.pending[0]["age"] >= window:
            self.pending.popleft()


def measure(rows, window=20):
    sessions = defaultdict(Session)
    triggers, hits = Counter(), defaultdict(Counter)
    for row in rows:
        sid = row.get("session_id")
        if not sid:
            continue
        key = row.get("pid"), sid
        if row["rpc"] == "CloseSession":
            sessions.pop(key, None)
            continue
        session = sessions[key]
        execution = row.get("execution_id")
        if row["rpc"] == "Execute" and row["direction"] == "core->host":
            session.execute(execution, row.get("decoded", {}).get("source", ""), hits, window)
        hook = row.get("hook", {})
        if (hook.get("stage") != "outcome" or not row.get("mutated")
                or hook.get("error") or hook.get("rollback")):
            continue
        steps = {s["name"] for s in hook.get("steps", []) if s["changed"]}
        if not steps:
            continue
        triggers.update(steps)
        manifest = hook.get("cache")
        if not isinstance(manifest, list):
            manifest = []
        session.pending.append(dict(age=0, steps=steps, seen=set(),
                                    source=session.sources.get(execution),
                                    files={Path(f["ref"]).name: f.get("strategy")
                                           for f in manifest}))
    return {step: dict(triggered=n, recalled=hits[step].total(),
                       rate=round(hits[step].total() / n, 4), reasons=hits[step])
            for step, n in sorted(triggers.items())}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("trace", type=Path, nargs="?", default=default_trace_path())
    parser.add_argument("--window", type=int, default=20)
    args = parser.parse_args()
    if args.window < 1:
        parser.error("window must be positive")
    with args.trace.open(encoding="utf-8-sig") as f:
        print(json.dumps(measure((json.loads(line) for line in f if line.strip()), args.window), indent=2))
