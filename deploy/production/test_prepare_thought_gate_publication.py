"""Exercise the screened thought preparation: pins, exact delta from the live snapshot, receipts and CLI."""

import contextlib
import copy
import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import prepare_thought_gate_publication as tool


class ThoughtGatePreparationTests(unittest.TestCase):
    """Keep the candidate equal to the live snapshot plus the gate and nothing else."""

    def setUp(self):
        """Load fresh copies of the pinned inputs and a deterministic allocation."""
        self.candidate = json.loads(tool.DEFAULT_CANDIDATE.read_text())
        self.source = json.loads(tool.DEFAULT_SOURCE.read_text())
        self.owned = sorted(self.candidate["artifact"]["ownedNodeIds"])
        self.mapping = {old: 930000001 + index for index, old in enumerate(self.owned)}

    def test_manifest_pins_root_members_and_native_edge_digest_to_allocated_ids(self):
        """Every root member hash and the edge digest follow the remapped rows."""
        result = tool.prepare(self.candidate, self.source, self.mapping, True)
        self.assertEqual(result["state"], "offline-fake-ids")
        rows = {row["id"]: row for row in result["memberWrites"] + result["borrowedMembers"] + result["externalNodes"]}
        root = result["rootWritesLast"][0]
        definition = json.loads(root["content"])
        self.assertEqual(root["id"], self.mapping[self.owned[0]])
        self.assertEqual(len(result["memberWrites"]), 11)
        self.assertEqual(len(result["links"]), 17)
        self.assertEqual(definition["entry"], self.mapping[self.owned[1]])
        self.assertEqual({item["id"] for item in definition["members"]}, set(rows))
        for item in definition["members"]:
            self.assertEqual(item["sha256"], rows[item["id"]]["sha256"])
        edges = sorted([edge["sourceId"], edge["targetId"], edge["context"]] for edge in result["links"])
        self.assertEqual(definition["transitionsSha256"], tool.digest(tool.encoded(edges)))
        for row in result["memberWrites"] + [root]:
            self.assertEqual(row["sha256"], tool.digest(row["content"]))
            self.assertEqual(row["bytes"], len(row["content"].encode()))
        self.assertTrue(all("content" not in row for row in result["externalNodes"]))

    def test_candidate_is_the_live_snapshot_plus_the_gate(self):
        """Only the create_insight exit changes, four edges and three members are added."""
        result = tool.prepare(self.candidate, self.source, self.mapping)
        back = {self.mapping[placeholder]: int(old)
                for old, placeholder in self.candidate["artifact"]["sourceToCandidateIds"].items()}
        by_source = {back[row["id"]]: row for row in result["memberWrites"] if row["id"] in back}
        self.assertEqual(len(by_source), 8)
        for old, row in by_source.items():
            self.assertEqual(row["content"], self.source["members"][str(old)]["content"])
        self.assertEqual(result["borrowedMembers"], [self.source["members"][str(key)] for key in sorted(tool.BORROWED)])
        self.assertEqual(result["externalNodes"], self.source["externalNodes"])
        new_ids = {row["id"] for row in result["memberWrites"]} - {row["id"] for row in by_source.values()}
        self.assertEqual(len(new_ids), 3)
        translated = {(back.get(edge["sourceId"], edge["sourceId"]), back.get(edge["targetId"], edge["targetId"]), edge["context"])
                      for edge in result["links"]}
        original = {(edge["sourceId"], edge["targetId"], edge["context"]) for edge in self.source["links"]}
        self.assertEqual(original - translated, {(153058, 153062, '{"kind":"process-transition","default":true}')})
        added = translated - original
        self.assertEqual(len(added), 4)
        self.assertEqual(sorted(context for _, _, context in added),
                         ['{"kind":"process-reference","role":"code"}', '{"kind":"process-transition","default":true}',
                          '{"kind":"process-transition","name":"pass"}', '{"kind":"process-transition","name":"reject"}'])
        before = json.loads(self.source["roots"]["153055"]["content"])
        after = json.loads(result["rootWritesLast"][0]["content"])
        for field in ("inputs", "outputs", "version"):
            self.assertEqual(after[field], before[field])
        self.assertEqual(after["entry"], self.mapping[self.candidate["artifact"]["sourceToCandidateIds"]["153056"]])

    def test_receipt_refuses_duplicate_alias_and_every_collision(self):
        """No allocation can collapse through JSON or overlap a retained identity."""
        raw = json.dumps({str(key): value for key, value in self.mapping.items()})
        first = min(self.mapping)
        for value in [raw[:-1] + f',"{first}":939999999}}', raw.replace(f'"{first}"', f'"0{first}"', 1),
                      raw[:-1] + ',"extra":939999999}']:
            with self.subTest(value=value), self.assertRaises(ValueError):
                tool.receipt(value, set(self.mapping))
        self.assertEqual(tool.receipt(raw, set(self.mapping)), self.mapping)
        retained = [153055, 153062, 149471, 148925, 149467, 149468, 152802]
        for value in retained + [True, 0, -1, 2**63, 1.5, "930000001", self.owned[3]]:
            mapping = {**self.mapping, first: value}
            with self.subTest(value=value), self.assertRaises(ValueError):
                tool.prepare(self.candidate, self.source, mapping)
        for mapping in [{key: value for key, value in self.mapping.items() if key != first},
                        dict(self.mapping, **{str(first): 939999999}),
                        {**self.mapping, first + 99: 939999999},
                        {**self.mapping, first: max(self.mapping.values())}]:
            with self.subTest(mapping=mapping), self.assertRaises(ValueError):
                tool.prepare(self.candidate, self.source, mapping)

    def test_changed_candidate_or_snapshot_is_refused(self):
        """A rewritten prompt, gate, edge or borrowed definition cannot be re-pinned by hash alone."""
        changes = []
        changed = copy.deepcopy(self.candidate)
        row = next(row for row in changed["members"].values() if row["type"] == "process-step-code")
        row["content"] += " "
        row.update(sha256=tool.digest(row["content"]), bytes=len(row["content"].encode()))
        changes.append((changed, self.source))
        changed = copy.deepcopy(self.candidate)
        changed["links"][0]["context"] = "drift"
        changes.append((changed, self.source))
        changed = copy.deepcopy(self.source)
        changed["members"]["152802"]["content"] += " "
        changes.append((self.candidate, changed))
        changed = copy.deepcopy(self.source)
        changed["links"][0]["context"] = "drift"
        changes.append((self.candidate, changed))
        for index, (candidate, source) in enumerate(changes):
            with self.subTest(change=index), self.assertRaises(ValueError):
                tool.prepare(candidate, source, self.mapping)

    def test_cli_is_create_only_and_receipt_mode_stays_unqualified(self):
        """Fake and receipt modes both write once, refuse overwrite and require the extra gates."""
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "output.json"
            allocation = Path(directory) / "allocation.json"
            allocation.write_text(json.dumps({str(key): value for key, value in self.mapping.items()}))
            argv = ["prepare", "--allocation-map", str(allocation), "--output", str(output)]
            with patch("sys.argv", argv), contextlib.redirect_stdout(io.StringIO()):
                tool.main()
            raw = output.read_text()
            manifest = json.loads(raw)
            self.assertEqual(manifest["state"], "offline-allocated-ids-unqualified")
            self.assertIn("step-code-probe-on-running-service", manifest["requiredGates"])
            self.assertEqual(manifest["rollbackSelectors"], {"thought": 153055})
            self.assertEqual(manifest["expectedOwnerId"], 3)
            self.assertEqual(manifest["allocationMetadata"], {"access": "Read, Write", "skipEmbedding": True})
            self.assertEqual(manifest["allocationMap"], {str(key): value for key, value in self.mapping.items()})
            with patch("sys.argv", argv), self.assertRaises(FileExistsError):
                tool.main()
            self.assertEqual(output.read_text(), raw)
            fake = Path(directory) / "fake.json"
            with patch("sys.argv", ["prepare", "--fake-ids", "--output", str(fake)]), contextlib.redirect_stdout(io.StringIO()):
                tool.main()
            self.assertEqual(json.loads(fake.read_text())["state"], "offline-fake-ids")


if __name__ == "__main__":
    unittest.main()
