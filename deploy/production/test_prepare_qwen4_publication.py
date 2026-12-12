"""Exercise task41820 isolation, semantic preservation and dangerous receipt failures."""

import contextlib
import copy
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import prepare_qwen4_publication as tool


class Qwen4PreparationTests(unittest.TestCase):
    """Keep source identity, model selection and unchanged behavior independently checked."""

    def setUp(self):
        """Use the fresh sanitized source snapshot and deterministic fresh identities."""
        self.source = json.loads(tool.SOURCE.read_text())
        self.originals = {row["id"]: row for row in self.source["nodes"]}
        self.mapping = {old: 910000001 + index for index, old in enumerate(sorted(tool.OWNED))}

    def test_exact_model_only_delta_and_untouched_source(self):
        """Preserve actual prompts, thinking omission, actions, exports and memory filters."""
        saved = copy.deepcopy(self.source)
        result = tool.prepare(self.source, self.mapping, True)
        inverse = {new: old for old, new in self.mapping.items()}
        seen = set()
        for node in result["memberWrites"]:
            old = inverse[node["id"]]
            before = json.loads(self.originals[old]["content"])
            after = json.loads(node["content"])
            if before["kind"] == "judgement":
                seen.add(old)
                self.assertEqual(after.pop("model"), "qwen4:35b-a3b-q4_K_M")
                self.assertNotIn("thinking", after)
            self.assertEqual(after, before)
        self.assertEqual(seen, {152803, 152805, 152810, 152815, 152817, 152820, 152822})
        self.assertEqual(result["borrowedMembers"], [self.originals[key] for key in sorted(set(self.originals) - tool.OWNED)])
        self.assertEqual(result["externalNodes"], self.source["externalNodes"])
        self.assertTrue(all("content" not in row for row in result["externalNodes"]))
        self.assertEqual(self.source, saved)

    def test_exact_forward_edges_and_root_member_hashes(self):
        """Reject old executable endpoints and stale root pins even when counts still match."""
        result = tool.prepare(self.source, self.mapping)
        all_rows = result["memberWrites"] + result["borrowedMembers"] + result["externalNodes"]
        nodes = {row["id"]: row for row in all_rows}
        for before, after in zip(self.source["links"], result["links"]):
            self.assertEqual(after, dict(before, sourceId=self.mapping.get(before["sourceId"], before["sourceId"]),
                                        targetId=self.mapping.get(before["targetId"], before["targetId"])))
            self.assertIn(after["sourceId"], nodes)
            self.assertIn(after["targetId"], nodes)
        for root in result["rootWritesLast"]:
            definition = json.loads(root["content"])
            old = next(key for key, value in self.mapping.items() if value == root["id"])
            baseline = json.loads(self.originals[old]["content"])
            self.assertEqual(definition["entry"], self.mapping[baseline["entry"]])
            self.assertEqual([row["id"] for row in definition["members"]],
                             [self.mapping.get(row["id"], row["id"]) for row in baseline["members"]])
            for member in definition["members"]:
                self.assertEqual(member["sha256"], nodes[member["id"]]["sha256"])
            members = {row["id"] for row in definition["members"]}
            rows = sorted([edge["sourceId"], edge["targetId"], edge["context"]] for edge in result["links"]
                          if edge["sourceId"] in members and edge["targetId"] in members)
            self.assertEqual(definition["transitionsSha256"], tool.digest(tool.encoded(rows)))
        self.assertEqual(len(result["memberWrites"]), 18)
        self.assertEqual(len(result["rootWritesLast"]), 2)
        self.assertEqual(len(result["borrowedMembers"]) + len(result["externalNodes"]), 15)

    def test_receipt_refuses_duplicate_alias_and_every_source_collision(self):
        """No allocation can disappear through JSON collapse or overlap borrowed/private IDs."""
        raw = json.dumps({str(key): value for key, value in self.mapping.items()})
        first = min(self.mapping)
        malformed = [raw[:-1] + f',"{first}":919999999}}', raw.replace(f'"{first}"', f'"0{first}"', 1),
                     raw[:-1] + ',"extra":919999999}']
        for value in malformed:
            with self.subTest(value=value), self.assertRaises(ValueError):
                tool.receipt(value)
        self.assertEqual(tool.receipt(raw), self.mapping)
        for value in list(self.originals) + [148925, 149467, 149468, True, 0, -1, 2**63, 1.5, "910000001"]:
            mapping = dict(self.mapping)
            mapping[first] = value
            with self.subTest(value=value), self.assertRaises(ValueError):
                tool.prepare(self.source, mapping)
        for mapping in [{key: value for key, value in self.mapping.items() if key != first},
                        dict(self.mapping, **{str(first): 919999999}),
                        dict(self.mapping, **{"other": 919999999}),
                        dict(self.mapping, **{}) | {first: max(self.mapping.values())}]:
            with self.subTest(mapping=mapping), self.assertRaises(ValueError):
                tool.prepare(self.source, mapping)

    def test_candidate_mutants_fail_without_rebaselining(self):
        """Content hashes alone cannot bless changed persona binding, model policy or topology."""
        result = tool.prepare(self.source, self.mapping)
        mutants = []
        for change in ("model", "thinking", "persona", "action"):
            bad = copy.deepcopy(result)
            target = next(row for row in bad["memberWrites"] if row["id"] == self.mapping[152803 if change != "action" else 152804])
            body = json.loads(target["content"])
            if change == "model":
                body["model"] = "qwen3.8:27b"
            elif change == "thinking":
                body["thinking"] = False
            elif change == "persona":
                body["context"][-1] = {"key": "persona", "required": True, "value": {"source": "argument", "path": "persona"}}
            else:
                body["input"]["filter"]["rootNodeId"] = 1
            target.update(content=tool.encoded(body))
            target.update(sha256=tool.digest(target["content"]), bytes=len(target["content"].encode()))
            mutants.append(bad)
        bad = copy.deepcopy(result)
        bad["links"][0]["targetId"] = 152803
        mutants.append(bad)
        bad = copy.deepcopy(result)
        bad["links"][0]["sourceId"], bad["links"][0]["targetId"] = bad["links"][0]["targetId"], bad["links"][0]["sourceId"]
        mutants.append(bad)
        bad = copy.deepcopy(result)
        bad["borrowedMembers"][0]["content"] += "x"
        mutants.append(bad)
        bad = copy.deepcopy(result)
        del bad["allocationMap"][str(min(self.mapping))]
        mutants.append(bad)
        for field in ("inputs", "members", "transitionsSha256"):
            bad = copy.deepcopy(result)
            root = bad["rootWritesLast"][0]
            body = json.loads(root["content"])
            if field == "inputs":
                body["inputs"]["history"]["type"] = "string"
            elif field == "members":
                body["members"][0]["sha256"] = "0" * 64
            else:
                body[field] = "0" * 64
            root.update(content=tool.encoded(body))
            root.update(sha256=tool.digest(root["content"]), bytes=len(root["content"].encode()))
            mutants.append(bad)
        for index, bad in enumerate(mutants):
            with self.subTest(mutant=index), self.assertRaises(ValueError):
                tool.validate_manifest(self.source, bad)

    def test_cli_freshness_create_only_and_receipt_mode(self):
        """Refuse stale source bytes and preserve existing artifacts; allocated mode stays unqualified."""
        with tempfile.TemporaryDirectory() as directory:
            source = Path(directory) / "source.json"
            output = Path(directory) / "output.json"
            allocation = Path(directory) / "allocation.json"
            source.write_text(tool.SOURCE.read_text() + " ")
            with patch("sys.argv", ["prepare", "--source", str(source), "--fake-ids", "--output", str(output)]):
                with self.assertRaisesRegex(ValueError, "source bytes differ"):
                    tool.main()
            self.assertFalse(output.exists())
            source.write_bytes(tool.SOURCE.read_bytes().replace(b"\n", b"\r\n"))
            with patch("sys.argv", ["prepare", "--source", str(source), "--fake-ids", "--output", str(output)]):
                with self.assertRaisesRegex(ValueError, "source bytes differ"):
                    tool.main()
            self.assertFalse(output.exists())
            allocation.write_text(json.dumps({str(key): value for key, value in self.mapping.items()}))
            argv = ["prepare", "--allocation-map", str(allocation), "--output", str(output)]
            with patch("sys.argv", argv), contextlib.redirect_stdout(io.StringIO()):
                tool.main()
            raw = output.read_text()
            candidate = json.loads(raw)
            self.assertEqual(candidate["state"], "offline-allocated-ids-unqualified")
            self.assertIn("current-native-load-render-model-selector", candidate["requiredGates"])
            self.assertEqual(candidate["expectedOwnerId"], 3)
            self.assertEqual(candidate["allocationMetadata"], {"access": "Read, Write", "skipEmbedding": True})
            self.assertEqual(candidate["rollbackSelectors"], {"chat": 152812, "thought": 152800, "persona": 148925})
            self.assertEqual(candidate["sourcePins"],
                             [{key: row[key] for key in ("id", "sha256", "bytes")}
                              for row in self.source["nodes"] + self.source["externalNodes"]])
            with patch("sys.argv", argv), self.assertRaises(FileExistsError):
                tool.main()
            self.assertEqual(output.read_text(), raw)
            changed = copy.deepcopy(self.source)
            changed["links"][0]["context"] = "drift"
            with self.assertRaisesRegex(ValueError, "source snapshot changed"):
                tool.prepare(changed, self.mapping)


if __name__ == "__main__":
    unittest.main()
