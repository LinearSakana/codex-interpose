import unittest
from recall import measure

NAME = "a" * 16 + ".json"


def request(source, sid="s"):
    return dict(session_id=sid, execution_id="x", rpc="Execute", direction="core->host",
                decoded=dict(source=source))


def outcome(**kw):
    hook = dict(stage="outcome", steps=[dict(name=n, changed=True) for n in ("catalog", "ansi")],
                cache=[dict(ref="dir/" + NAME, strategy="catalog")], **kw)
    return dict(session_id="s", execution_id="x", rpc="Wait", mutated=True, hook=hook)


class RecallTests(unittest.TestCase):
    def test_owner_and_deduplication(self):
        rows = [request("dump"), outcome(), request(NAME, "other"), request(NAME),
                request(NAME), request("ALL_TOOLS.find(x)")]
        result = measure(rows)
        self.assertEqual(result["catalog"]["reasons"], {"cache": 1})
        self.assertEqual(result["ansi"]["rate"], 0)
        self.assertEqual(measure(rows[:3])["catalog"]["rate"], 0)

    def test_non_manifest_cache(self):
        row = outcome()
        row["hook"]["cache"] = "old.txt"
        self.assertEqual(measure([row, request(NAME)])["catalog"]["recalled"], 0)

    def test_window_and_retry(self):
        rows = [request("dump"), outcome(), request("other"), request("// interpose:pass\ndump")]
        self.assertEqual(measure(rows, 1)["ansi"]["rate"], 0)
        self.assertEqual(measure(rows, 2)["ansi"]["reasons"], {"retry": 1})
        self.assertEqual(measure([request("dump"), outcome(), request("# interpose:pass\ndump")], 1)["ansi"]["reasons"], {"retry": 1})
        self.assertEqual(measure([outcome(rollback="never worse")]), {})
        self.assertEqual(measure([outcome(), request("ALL_TOOLS.filter(x)")])["catalog"]["rate"], 1)
