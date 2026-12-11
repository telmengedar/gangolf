"""Check the task41073 offline remap and refusal boundaries without Graph or inference."""

import copy
import contextlib
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import prepare_persona_publication as tool


class PublicationPreparationTests(unittest.TestCase):
    """Keep publication identity changes separate from authored process semantics."""

    def setUp(self):
        """Load merged native source and deterministic allocation identities."""
        path = Path(__file__).resolve().parents[2] / "ai-core/workflows/persona-five-stages-candidate.json"
        self.candidate = json.loads(path.read_text())
        self.mapping = {old: 900000001 + index for index, old in enumerate(sorted(tool.allocation_ids(self.candidate)))}

    def test_inverse_remap_preserves_every_body_and_edge(self):
        """Only native references, member hashes and root digests may change."""
        original = copy.deepcopy(self.candidate)
        result = tool.prepare(self.candidate, self.mapping, True)
        inverse = {new: old for old, new in self.mapping.items()}
        for node in result["memberWrites"] + result["borrowedMembers"]:
            old = inverse.get(node["id"], node["id"])
            before = self.candidate["members"][str(old)]
            self.assertEqual((node["type"], node["name"], node["contentType"]), (before["type"], before["name"], before["contentType"]))
            if node["type"] == "process-step":
                self.assertEqual(json.loads(tool.remap_step(node["content"], inverse)), json.loads(before["content"]))
            else:
                self.assertEqual(node["content"], before["content"])
            self.assertEqual(node["sha256"], tool.digest(node["content"]))
        for node in result["rootWritesLast"]:
            old = inverse[node["id"]]
            after = json.loads(node["content"])
            before = json.loads(self.candidate["roots"][str(old)]["content"])
            self.assertEqual((node["type"], node["name"], node["contentType"]), ("process", self.candidate["roots"][str(old)]["name"], self.candidate["roots"][str(old)]["contentType"]))
            after["entry"] = inverse[after["entry"]]
            if after.get("exception"):
                after["exception"] = inverse[after["exception"]]
            for row in after["members"]:
                row["id"] = inverse.get(row["id"], row["id"])
            self.assertEqual([row["id"] for row in after["members"]], [row["id"] for row in before["members"]])
            after["members"] = before["members"]
            after["transitionsSha256"] = before["transitionsSha256"]
            self.assertEqual(after, before)
        for after, before in zip(result["links"], self.candidate["links"]):
            self.assertEqual(after["sourceId"], self.mapping.get(before["sourceId"], before["sourceId"]))
            self.assertEqual(after["targetId"], self.mapping.get(before["targetId"], before["targetId"]))
            restored = dict(after, sourceId=inverse.get(after["sourceId"], after["sourceId"]), targetId=inverse.get(after["targetId"], after["targetId"]))
            self.assertEqual(restored, before)
        self.assertEqual(self.candidate, original)

    def test_root_members_and_native_digest_cover_remapped_graph(self):
        """Stale source hashes or missing reference edges must not survive remapping."""
        result = tool.prepare(self.candidate, self.mapping, True)
        nodes = {node["id"]: node for node in result["memberWrites"] + result["borrowedMembers"]}
        for edge in result["links"]:
            self.assertIn(edge["sourceId"], nodes)
            self.assertIn(edge["targetId"], nodes)
        for root in result["rootWritesLast"]:
            definition = json.loads(root["content"])
            ids = {row["id"] for row in definition["members"]}
            for row in definition["members"]:
                expected = tool.PERSONA_SHA256 if row["id"] == tool.PERSONA else tool.digest(nodes[row["id"]]["content"])
                self.assertEqual(row["sha256"], expected)
            rows = sorted([edge["sourceId"], edge["targetId"], edge["context"]] for edge in result["links"] if edge["sourceId"] in ids and edge["targetId"] in ids)
            self.assertEqual(definition["transitionsSha256"], tool.digest(tool.encoded(rows)))
        self.assertEqual(len(result["memberWrites"]), 23)
        self.assertEqual(len(result["borrowedMembers"]), 9)
        self.assertEqual(len(result["rootWritesLast"]), 2)
        self.assertEqual(len(result["links"]), 31)
        self.assertEqual(result["memoryPlacement"], {"access": 0, "anchor": 149468, "root": 149467, "type": "thought"})
        self.assertNotIn(tool.PERSONA, nodes)
        self.assertEqual(result["rollbackSelectors"], {"chat": 151111, "thought": 149466, "persona": 148925})

    def test_partial_duplicate_collision_and_noninteger_receipts_are_rejected(self):
        """Never turn partial allocations or source IDs into writable payloads."""
        first, second = sorted(self.mapping)[:2]
        cases = []
        partial = dict(self.mapping)
        del partial[first]
        cases.append(partial)
        for value in (self.mapping[second], tool.PERSONA, first, True, 2.5, 0, 2**63):
            cases.append(dict(self.mapping, **{str(first): value}))
            cases[-1] = {int(key): item for key, item in cases[-1].items()}
        for mapping in cases:
            with self.subTest(mapping=mapping), self.assertRaises(ValueError):
                tool.prepare(self.candidate, mapping, False)

    def test_actual_receipt_mode_remains_unqualified(self):
        """An allocation receipt never establishes native Load or publication acceptance."""
        result = tool.prepare(self.candidate, self.mapping, False)
        self.assertEqual(result["state"], "offline-allocated-ids-unqualified")
        self.assertIn("native-load-and-context-render", result["requiredGates"])

    def test_cli_rejects_duplicate_and_aliased_receipt_keys_before_output(self):
        """Keep every allocation visible instead of silently collapsing JSON keys."""
        canonical = json.dumps({str(key): value for key, value in self.mapping.items()})
        malformed = [canonical[:-1] + ',"149466":910000001}',
                     canonical[:-1] + ',"0149466":910000001}']
        replacement = json.loads(canonical)
        replacement["0149466"] = replacement.pop("149466")
        malformed.append(json.dumps(replacement))
        with tempfile.TemporaryDirectory() as directory:
            receipt = Path(directory) / "receipt.json"
            output = Path(directory) / "manifest.json"
            for raw in malformed:
                receipt.write_text(raw)
                with self.subTest(raw=raw), patch("sys.argv", ["prepare", "--allocation-map", str(receipt), "--output", str(output)]), contextlib.redirect_stdout(io.StringIO()):
                    with self.assertRaises(ValueError):
                        tool.main()
                    self.assertFalse(output.exists())
                if output.exists():
                    output.unlink()
            receipt.write_text(canonical)
            with patch("sys.argv", ["prepare", "--allocation-map", str(receipt), "--output", str(output)]), contextlib.redirect_stdout(io.StringIO()):
                tool.main()
            self.assertEqual(json.loads(output.read_text())["allocationMap"], json.loads(canonical))

    def test_cli_rejects_candidate_drift_and_preserves_existing_output(self):
        """Never prepare from unreviewed bytes or overwrite a prior allocation artifact."""
        with tempfile.TemporaryDirectory() as directory:
            candidate = Path(directory) / "candidate.json"
            candidate.write_text("{}")
            output = Path(directory) / "manifest.json"
            with patch("sys.argv", ["prepare", "--candidate", str(candidate), "--fake-ids", "--output", str(output)]):
                with self.assertRaisesRegex(ValueError, "candidate differs"):
                    tool.main()
            self.assertFalse(output.exists())
            output.write_text("retained receipt")
            with patch("sys.argv", ["prepare", "--fake-ids", "--output", str(output)]), contextlib.redirect_stdout(io.StringIO()):
                with self.assertRaises(FileExistsError):
                    tool.main()
            self.assertEqual(output.read_text(), "retained receipt")


if __name__ == "__main__":
    unittest.main()
