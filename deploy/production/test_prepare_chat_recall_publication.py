"""Exercise the recall and memory chat preparation: pins, sheet, remap and CLI."""

import contextlib
import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import prepare_chat_recall_publication as tool

CHANNEL = "Twitch/85767945"
SHEET = 940000000


def load(kind):
    """Read a fresh candidate and allocate its owned keys in order."""
    candidate = json.loads(tool.CANDIDATES[kind][0].read_text(encoding="utf-8"))
    owned = sorted(candidate["artifact"]["ownedNodeIds"])
    return candidate, {old: 930000001 + index for index, old in enumerate(owned)}


class ChatRecallPreparationTests(unittest.TestCase):
    """Keep every manifest equal to its candidate apart from identities and the recall target."""

    def assert_pins(self, result):
        """Identities, root members, hashes and the edge digest agree with the written rows."""
        root = result["rootWritesLast"][0]
        definition = json.loads(root["content"])
        rows = {row["id"]: row for row in result["memberWrites"]}
        self.assertEqual({item["id"]: item["sha256"] for item in definition["members"]},
                         {key: row["sha256"] for key, row in rows.items() if key != root["id"]})
        mapping = {int(key): value for key, value in result["allocationMap"].items()}
        candidate = next(candidate for candidate, _ in map(load, tool.CANDIDATES) if root["id"] in
                         {mapping.get(int(key)) for key in candidate["roots"]})
        entry = json.loads(next(iter(candidate["roots"].values()))["content"])["entry"]
        self.assertEqual(definition["entry"], mapping[entry])
        self.assertEqual([(edge["sourceId"], edge["targetId"], edge["context"]) for edge in result["links"]],
                         [(mapping[edge["sourceId"]], mapping[edge["targetId"]], edge["context"])
                          for edge in candidate["links"]])
        self.assertEqual(result["rollbackSelectors"], {"chat": 158923})
        for row in [*rows.values(), root]:
            self.assertEqual(row["sha256"], tool.digest(row["content"]))
        edges = sorted([edge["sourceId"], edge["targetId"], edge["context"]] for edge in result["links"])
        self.assertEqual(definition["transitionsSha256"], tool.digest(tool.encoded(edges)))

    def test_recall_manifest_reads_the_given_sheet_alone(self):
        """The read step names one sheet, and the channel reaches name and setting."""
        candidate, mapping = load("recall")
        result = tool.prepare("recall", candidate, mapping, CHANNEL, SHEET)
        steps = [json.loads(row["content"]) for row in result["memberWrites"] if row["type"] == "process-step"]
        self.assertEqual([step["input"] for step in steps if "input" in step], [{"id": SHEET}])
        self.assertNotIn("900661600006", json.dumps(result))
        root = result["rootWritesLast"][0]
        self.assertEqual(result["recallSetting"], f"{CHANNEL}={root['id']}")
        self.assertIn(CHANNEL, root["name"])
        self.assert_pins(result)

    def test_recall_target_outside_its_bounds_is_refused(self):
        """Old or allocated sheet IDs and unnamed channels never reach a manifest."""
        candidate, mapping = load("recall")
        for channel, sheet in (("85767945", SHEET), (CHANNEL, 158927), (CHANNEL, mapping[min(mapping)])):
            with self.subTest(channel=channel, sheet=sheet):
                with self.assertRaises(ValueError):
                    tool.prepare("recall", candidate, mapping, channel, sheet)

    def test_memory_manifest_keeps_every_body_but_the_compose_references(self):
        """Prompts reach the manifest byte for byte and no recall target is accepted."""
        candidate, mapping = load("memory")
        result = tool.prepare("memory", candidate, mapping)
        rows = {row["id"]: row for row in result["memberWrites"]}
        for old, row in candidate["members"].items():
            self.assertEqual(rows[mapping[int(old)]]["content"], row["content"])
        self.assertEqual(result["memoryChatSetting"], str(result["rootWritesLast"][0]["id"]))
        self.assert_pins(result)
        with self.assertRaises(ValueError):
            tool.prepare("memory", candidate, mapping, CHANNEL)

    def test_changed_candidate_and_low_allocation_are_refused(self):
        """A drifted body or an ID at or below a live workflow stops the preparation."""
        candidate, mapping = load("memory")
        with self.assertRaises(ValueError):
            tool.prepare("memory", candidate, {old: 158000 + index for index, old in enumerate(mapping)})
        candidate["members"][next(iter(candidate["members"]))]["content"] += " "
        with self.assertRaises(ValueError):
            tool.prepare("memory", candidate, mapping)

    def test_cli_writes_one_new_manifest_and_requires_the_recall_target(self):
        """The command writes a manifest, and a recall run without its target writes none."""
        _, mapping = load("recall")
        with tempfile.TemporaryDirectory() as folder:
            receipt = Path(folder) / "allocation.json"
            receipt.write_text(json.dumps({str(key): value for key, value in mapping.items()}), encoding="utf-8")
            output = Path(folder) / "manifest.json"
            command = ["tool", "--process", "recall", "--allocation-map", str(receipt), "--output", str(output)]
            with patch("sys.argv", command), contextlib.redirect_stderr(io.StringIO()):
                with self.assertRaises(SystemExit):
                    tool.main()
            self.assertFalse(output.exists())
            target = ["--channel", CHANNEL, "--sheet", str(SHEET)]
            with patch("sys.argv", command + target), contextlib.redirect_stdout(io.StringIO()):
                tool.main()
            self.assertEqual(json.loads(output.read_text(encoding="utf-8"))["recallSetting"],
                             f"{CHANNEL}={mapping[min(mapping)]}")


if __name__ == "__main__":
    unittest.main()
