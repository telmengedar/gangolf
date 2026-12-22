"""Exercise the plain-text chat preparation: pins, remap, prompt bytes, receipts and CLI."""

import contextlib
import copy
import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import prepare_chat_plain_text_publication as tool


class ChatPlainTextPreparationTests(unittest.TestCase):
    """Keep the manifest equal to the candidate with only the identities and their pins replaced."""

    def setUp(self):
        """Load a fresh candidate and a deterministic allocation."""
        self.candidate = json.loads(tool.DEFAULT_CANDIDATE.read_text(encoding="utf-8"))
        self.root, self.compose, self.reply, self.system, self.user = sorted(
            self.candidate["artifact"]["ownedNodeIds"])
        self.mapping = {old: 930000001 + index for index, old in enumerate(
            (self.root, self.compose, self.reply, self.system, self.user))}

    def receipt(self):
        """Encode the allocation as Ops returns it."""
        return json.dumps({str(key): value for key, value in self.mapping.items()})

    def test_manifest_pins_every_body_member_and_edge_to_the_allocated_ids(self):
        """Bodies, root members, entry, edges with their contexts and the edge digest follow the receipt."""
        result = tool.prepare(self.candidate, self.mapping)
        root = result["rootWritesLast"][0]
        definition = json.loads(root["content"])
        rows = {row["id"]: row for row in result["memberWrites"]}
        self.assertEqual(root["id"], self.mapping[self.root])
        self.assertEqual(set(rows), {self.mapping[key] for key in (self.compose, self.reply, self.system, self.user)})
        for old in (self.compose, self.reply, self.system, self.user):
            self.assertEqual(rows[self.mapping[old]]["content"], self.candidate["members"][str(old)]["content"])
        for row in [*rows.values(), root]:
            self.assertEqual(row["sha256"], tool.digest(row["content"]))
            self.assertEqual(row["bytes"], len(row["content"].encode()))
        self.assertEqual(definition["entry"], self.mapping[self.compose])
        self.assertEqual({item["id"]: item["sha256"] for item in definition["members"]},
                         {key: row["sha256"] for key, row in rows.items()})
        self.assertEqual([(edge["sourceId"], edge["targetId"], edge["context"]) for edge in result["links"]],
                         [(self.mapping[self.system], self.mapping[self.compose],
                           '{"kind":"process-reference","role":"prompt"}'),
                          (self.mapping[self.user], self.mapping[self.compose],
                           '{"kind":"process-reference","role":"userPrompt"}'),
                          (self.mapping[self.compose], self.mapping[self.reply],
                           '{"default":true,"kind":"process-transition"}')])
        edges = sorted([edge["sourceId"], edge["targetId"], edge["context"]] for edge in result["links"])
        self.assertEqual(definition["transitionsSha256"], tool.digest(tool.encoded(edges)))
        self.assertEqual(result["allocationMap"], {str(key): value for key, value in self.mapping.items()})
        self.assertEqual(result["candidateSha256"], "dc119a6b41389b73f650fc7f02f8d8d183082f18fa065385caeae2d914981be6")
        self.assertEqual(len(result["rootWritesLast"]), 1)
        self.assertEqual((result["borrowedMembers"], result["externalNodes"]), ([], []))
        self.assertEqual(result["requiredGates"], ["native-full-Engine-fake", "actual-ID-native-repeat-before-root",
                                                   "independent-QA", "Ops-publication-release"])
        self.assertNotIn("900551", json.dumps([result["memberWrites"], result["links"], result["rootWritesLast"]]))

    def test_prompt_texts_reach_the_manifest_byte_for_byte(self):
        """The system text keeps the designed sha256 and both texts equal the candidate's."""
        result = tool.prepare(self.candidate, self.mapping)
        rows = {row["id"]: row for row in result["memberWrites"]}
        system = rows[self.mapping[self.system]]["content"]
        self.assertEqual(tool.digest(system), "47c5f01100424bd4af0cfd5b893eb0e277e0a63e460b1c6ef0defe892a5792ed")
        self.assertEqual(system.encode(), self.candidate["members"][str(self.system)]["content"].encode())
        self.assertEqual(rows[self.mapping[self.user]]["content"].encode(),
                         self.candidate["members"][str(self.user)]["content"].encode())

    def test_receipt_refuses_incomplete_extra_duplicate_and_aliased_keys(self):
        """No receipt can collapse, omit or add a candidate key."""
        raw = self.receipt()
        self.assertEqual(tool.receipt(raw, set(self.mapping)), self.mapping)
        for value in [raw[:-1] + f',"{self.root}":939999999}}', raw.replace(f'"{self.root}"', f'"0{self.root}"'),
                      raw[:-1] + ',"extra":939999999}', raw.replace(f'"{self.root}": {self.mapping[self.root]}, ', "")]:
            with self.subTest(value=value):
                self.assertNotEqual(value, raw)
                with self.assertRaises(ValueError):
                    tool.receipt(value, set(self.mapping))

    def test_allocation_refuses_used_duplicate_and_invalid_ids(self):
        """Ids of Gangolf workflows up to 157873 are refused, as are repeats and non-integers."""
        for value in (148925, 148926, 149466, 153055, 153587, 153591, *range(157862, 157874),
                      self.compose, self.mapping[self.compose], True, 0, -1, 2**63, 930000001.0, "930000001", []):
            with self.subTest(value=value), self.assertRaises(ValueError):
                tool.prepare(self.candidate, {**self.mapping, self.root: value})
        for value in (157874, 2**63 - 1):
            with self.subTest(value=value):
                result = tool.prepare(self.candidate, {**self.mapping, self.root: value})
                self.assertEqual(result["rootWritesLast"][0]["id"], value)

    def test_allocation_refuses_missing_and_extra_keys(self):
        """The mapping covers the owned keys exactly."""
        for mapping in [{key: value for key, value in self.mapping.items() if key != self.root},
                        {**self.mapping, self.user + 1: 939999999}]:
            with self.subTest(mapping=mapping), self.assertRaises(ValueError):
                tool.prepare(self.candidate, mapping)

    def test_changed_candidate_is_refused(self):
        """A rewritten prompt or edge cannot be re-pinned by hash alone."""
        prompt = copy.deepcopy(self.candidate)
        row = prompt["members"][str(self.system)]
        row["content"] += " "
        row.update(sha256=tool.digest(row["content"]), bytes=len(row["content"].encode()))
        edge = copy.deepcopy(self.candidate)
        edge["links"][1]["context"] = '{"kind":"process-reference","role":"prompt"}'
        for candidate in (prompt, edge):
            with self.subTest(candidate=candidate["links"]), self.assertRaisesRegex(ValueError, "candidate changed"):
                tool.prepare(candidate, self.mapping)

    def test_cli_writes_once_without_network_and_writes_nothing_on_refusal(self):
        """The receipt run is create-only and offline; a refused receipt leaves no file."""
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "output.json"
            allocation = Path(directory) / "allocation.json"
            argv = ["prepare", "--allocation-map", str(allocation), "--output", str(output)]
            allocation.write_text(json.dumps({str(key): 153587 + index
                                              for index, key in enumerate(self.mapping)}))
            with patch("sys.argv", argv), self.assertRaisesRegex(ValueError, "allocated IDs must be above"):
                tool.main()
            self.assertFalse(output.exists())
            allocation.write_text(self.receipt()[:-1] + f',"{self.root}":939999999}}')
            with patch("sys.argv", argv), self.assertRaisesRegex(ValueError, "duplicate JSON key"):
                tool.main()
            self.assertFalse(output.exists())
            allocation.write_text(self.receipt())
            with patch("sys.argv", argv), patch("socket.socket", side_effect=AssertionError("network")), \
                    contextlib.redirect_stdout(io.StringIO()):
                tool.main()
            raw = output.read_text(encoding="utf-8")
            manifest = json.loads(raw)
            self.assertEqual(manifest, tool.prepare(self.candidate, self.mapping))
            self.assertEqual(manifest["state"], "offline-allocated-ids-unqualified")
            self.assertEqual(manifest["expectedOwnerId"], 3)
            self.assertEqual(manifest["allocationMetadata"], {"access": "Read, Write", "skipEmbedding": True})
            self.assertEqual(manifest["rollbackSelectors"], {"chat": 153587, "persona": 148925})
            with patch("sys.argv", argv), self.assertRaises(FileExistsError):
                tool.main()
            self.assertEqual(output.read_text(encoding="utf-8"), raw)


if __name__ == "__main__":
    unittest.main()
