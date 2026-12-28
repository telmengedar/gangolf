"""Exercise the clean-evidence thought preparation: pins, exact delta from the live process, receipts and CLI."""

import contextlib
import copy
import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import prepare_thought_clean_publication as tool
import prepare_thought_gate_publication as gate
from prepare_persona_publication import digest, encoded


PROMPT_SHA256 = {
    "query_template": "bd78263e80f9dbe2dbb5cdefa6e91594086450cb97d8f6b373478a582e00d62f",
    "insight_template": "7baeb1b5492de8ad0585401dc0afede97a97a89e209c8da77349468d54229e10",
    "guard_template": "ff2d546192e6db308a85aceee16552a2bd82ed7e9c9b2d719cc14f0dd005ee85",
}


class ThoughtCleanPreparationTests(unittest.TestCase):
    """Keep the candidate equal to the live process except for the evidence, prompts and anchor."""

    def setUp(self):
        """Load fresh copies of the pinned inputs and a deterministic allocation."""
        self.candidate = json.loads(tool.DEFAULT_CANDIDATE.read_text())
        self.source = json.loads(tool.DEFAULT_SOURCE.read_text())
        self.owned = sorted(self.candidate["artifact"]["ownedNodeIds"])
        self.mapping = {old: 940000001 + index for index, old in enumerate(self.owned)}

    def test_source_snapshot_is_the_recorded_live_publication(self):
        """The snapshot rebuilds from the gate candidate to the manifest recorded at publication."""
        earlier = json.loads(gate.DEFAULT_CANDIDATE.read_text())
        ids = [tool.SOURCE_ROOT, *range(157862, 157873)]
        live = gate.prepare(earlier, json.loads(gate.DEFAULT_SOURCE.read_text()),
                            dict(zip(sorted(earlier["artifact"]["ownedNodeIds"]), ids)))
        manifest = json.dumps(live, ensure_ascii=False, indent=2) + "\n"
        self.assertEqual(digest(manifest), self.source["artifact"]["publicationManifestSha256"])
        self.assertTrue(digest(manifest).startswith("46781bfc"))
        self.assertEqual(self.source["roots"], {str(tool.SOURCE_ROOT): live["rootWritesLast"][0]})
        self.assertEqual(self.source["links"], live["links"])
        self.assertEqual(self.source["members"],
                         {str(row["id"]): row for row in live["memberWrites"] + live["borrowedMembers"]})

    def test_manifest_pins_members_references_and_edges_to_allocated_ids(self):
        """Every hash, the edge digest and both anchor references follow the allocation."""
        result = tool.PUBLICATION.prepare(self.candidate, self.source, self.mapping, True)
        self.assertEqual(result["state"], "offline-fake-ids")
        rows = {row["id"]: row for row in result["memberWrites"] + result["borrowedMembers"] + result["externalNodes"]}
        root = result["rootWritesLast"][0]
        definition = json.loads(root["content"])
        self.assertEqual((len(result["memberWrites"]), len(result["links"]), len(rows)), (16, 17, 19))
        self.assertEqual({item["id"] for item in definition["members"]}, set(rows))
        for item in definition["members"]:
            self.assertEqual(item["sha256"], rows[item["id"]]["sha256"])
        edges = sorted([edge["sourceId"], edge["targetId"], edge["context"]] for edge in result["links"])
        self.assertEqual(definition["transitionsSha256"], digest(encoded(edges)))
        for row in result["memberWrites"] + [root]:
            self.assertEqual(row["sha256"], digest(row["content"]))
            self.assertEqual(row["bytes"], len(row["content"].encode()))
        written = {row["id"] for row in result["memberWrites"]} | {root["id"]}
        self.assertEqual(written, set(self.mapping.values()))
        back = {new: old for old, new in self.mapping.items()}
        for edge in result["links"]:
            self.assertLessEqual({edge["sourceId"], edge["targetId"]}, set(rows))
        self.assertEqual([(back.get(edge["sourceId"], edge["sourceId"]), back.get(edge["targetId"], edge["targetId"]),
                           edge["context"]) for edge in result["links"]],
                         [(edge["sourceId"], edge["targetId"], edge["context"]) for edge in self.candidate["links"]])
        anchor = next(row["id"] for row in rows.values() if row["type"] == "gangolf-thought-anchor")
        self.assertIn(anchor, self.mapping.values())
        steps = [json.loads(row["content"]) for row in result["memberWrites"] if row["type"] == "process-step"]
        recall = next(step for step in steps if step["key"] == "recall_thoughts")
        memorize = json.loads(next(row["content"] for row in result["memberWrites"] if row["type"] == "process-tool"))
        self.assertEqual(recall["input"]["filter"]["linkedto"], [anchor])
        self.assertEqual(memorize["memory"]["anchor"], anchor)

    def test_candidate_changes_only_evidence_prompts_and_anchor(self):
        """Steps, edges, gate code and tool equal the live ones apart from the named differences."""
        back = {new: int(old) for old, new in self.candidate["artifact"]["sourceToCandidateIds"].items()}
        anchor = next(row["id"] for row in self.candidate["members"].values() if row["type"] == "gangolf-thought-anchor")
        live = self.source["members"]
        prompts = {}
        for row in self.candidate["members"].values():
            if row["id"] == anchor or row["id"] in tool.BORROWED:
                continue
            original = live[str(back[row["id"]])]
            self.assertEqual(row["type"], original["type"])
            if row["type"] == "process-prompt-template":
                prompts[row["name"]] = digest(row["content"])
            elif row["type"] == "process-step-code":
                self.assertEqual(row["content"], original["content"])
            elif row["type"] == "process-tool":
                expected = json.loads(original["content"])
                expected["memory"]["anchor"] = anchor
                self.assertEqual(json.loads(row["content"]), expected)
            else:
                expected = json.loads(original["content"])
                if "context" in expected:
                    expected["context"] = [item for item in expected["context"] if item["key"] != "assistantReply"]
                if expected["key"] == "recall_thoughts":
                    expected["input"]["filter"]["linkedto"] = [anchor]
                self.assertEqual(json.loads(row["content"]), expected)
        self.assertEqual(prompts, PROMPT_SHA256)
        translated = sorted((back.get(edge["sourceId"], edge["sourceId"]), back.get(edge["targetId"], edge["targetId"]),
                             edge["context"]) for edge in self.candidate["links"])
        self.assertEqual(translated, sorted((edge["sourceId"], edge["targetId"], edge["context"])
                                            for edge in self.source["links"]))
        before = json.loads(self.source["roots"][str(tool.SOURCE_ROOT)]["content"])
        after = json.loads(next(iter(self.candidate["roots"].values()))["content"])
        del before["inputs"]["assistantReply"]
        for field in ("inputs", "outputs", "version"):
            self.assertEqual(after[field], before[field])
        self.assertEqual(back[after["entry"]], before["entry"])

    def test_manifest_pins_the_whole_live_process_and_names_its_gates(self):
        """The way back is pinned row by row: live root, every member and every external node."""
        result = tool.PUBLICATION.prepare(self.candidate, self.source, self.mapping)
        live = [*self.source["members"].values(), self.source["roots"][str(tool.SOURCE_ROOT)],
                *self.source["externalNodes"]]
        self.assertEqual(sorted((pin["id"], pin["bytes"], pin["sha256"]) for pin in result["sourcePins"]),
                         sorted((row["id"], row["bytes"], row["sha256"]) for row in live))
        self.assertEqual(len(result["sourcePins"]), 20)
        self.assertIn(157873, {pin["id"] for pin in result["sourcePins"]})
        self.assertEqual(result["requiredGates"],
                         ["fresh-source-and-borrowed-pins", "step-code-probe-on-running-service",
                          "native-full-Engine-fake", "actual-ID-native-repeat-before-root",
                          "independent-QA", "Ops-publication-release"])
        self.assertEqual(result["borrowedMembers"], [self.source["members"]["149471"]])
        self.assertEqual(result["externalNodes"], self.candidate["externalNodes"])

    def test_process_anchor_and_setting_name_the_same_channel(self):
        """The setting to switch on carries the allocated root under the channel both names carry."""
        result = tool.PUBLICATION.prepare(self.candidate, self.source, self.mapping)
        root = result["rootWritesLast"][0]
        anchor = next(row for row in result["memberWrites"] if row["type"] == "gangolf-thought-anchor")
        self.assertEqual(result["thoughtSetting"], f"Twitch/85767945={root['id']}")
        self.assertTrue(root["name"].endswith(" Twitch/85767945"))
        self.assertEqual(anchor["name"], "thought_clean Twitch/85767945")
        self.assertIn("channel Twitch/85767945", anchor["content"])

    def test_way_back_names_the_live_process_and_the_build_that_can_call_it(self):
        """The live process still declares the own reply, so the earlier ai-core build switches with it."""
        result = tool.PUBLICATION.prepare(self.candidate, self.source, self.mapping)
        live = json.loads(self.source["roots"][str(tool.SOURCE_ROOT)]["content"])
        self.assertIn("assistantReply", live["inputs"])
        self.assertEqual(result["rollbackSelectors"],
                         {"thought": 157873, "aiCoreRevision": "39e89f77a8caf08669c23921245e43250f1c102c"})

    def test_receipt_refuses_every_collision_and_partial_allocation(self):
        """No allocation can overlap a retained identity or miss an owned key."""
        first = min(self.mapping)
        retained = [tool.SOURCE_ROOT, 157864, 157872, 149471, 148925, 149467, 149468, 149472, 152802]
        for value in retained + [True, 0, -1, 2**63, 1.5, "940000001", self.owned[3]]:
            mapping = {**self.mapping, first: value}
            with self.subTest(value=value), self.assertRaises(ValueError):
                tool.PUBLICATION.prepare(self.candidate, self.source, mapping)
        for mapping in [{key: value for key, value in self.mapping.items() if key != first},
                        {**self.mapping, first + 99: 949999999},
                        {**self.mapping, first: max(self.mapping.values())}]:
            with self.subTest(mapping=mapping), self.assertRaises(ValueError):
                tool.PUBLICATION.prepare(self.candidate, self.source, mapping)

    def test_changed_candidate_or_snapshot_is_refused(self):
        """A rewritten prompt or live member cannot be re-pinned by hash alone."""
        changed = copy.deepcopy(self.candidate)
        row = next(row for row in changed["members"].values() if row["type"] == "process-prompt-template")
        row["content"] += " "
        row.update(sha256=digest(row["content"]), bytes=len(row["content"].encode()))
        source = copy.deepcopy(self.source)
        source["links"][0]["context"] = "drift"
        for index, (candidate, snapshot) in enumerate([(changed, self.source), (self.candidate, source)]):
            with self.subTest(change=index), self.assertRaises(ValueError):
                tool.PUBLICATION.prepare(candidate, snapshot, self.mapping)

    def test_cli_is_create_only_and_records_the_way_back(self):
        """Receipt and fake modes write once, refuse overwrite and name the live process as rollback."""
        with tempfile.TemporaryDirectory() as directory:
            output = Path(directory) / "output.json"
            allocation = Path(directory) / "allocation.json"
            allocation.write_text(json.dumps({str(key): value for key, value in self.mapping.items()}))
            argv = ["prepare", "--allocation-map", str(allocation), "--output", str(output)]
            with patch("sys.argv", argv), contextlib.redirect_stdout(io.StringIO()):
                tool.PUBLICATION.main()
            raw = output.read_text()
            manifest = json.loads(raw)
            self.assertEqual(manifest["state"], "offline-allocated-ids-unqualified")
            self.assertEqual(manifest["rollbackSelectors"]["thought"], 157873)
            self.assertEqual(manifest["expectedOwnerId"], 3)
            self.assertEqual(manifest["allocationMetadata"], {"access": "Read, Write", "skipEmbedding": True})
            self.assertEqual(manifest["allocationMap"], {str(key): value for key, value in self.mapping.items()})
            with patch("sys.argv", argv), self.assertRaises(FileExistsError):
                tool.PUBLICATION.main()
            self.assertEqual(output.read_text(), raw)
            fake = Path(directory) / "fake.json"
            with patch("sys.argv", ["prepare", "--fake-ids", "--output", str(fake)]), contextlib.redirect_stdout(io.StringIO()):
                tool.PUBLICATION.main()
            self.assertEqual(json.loads(fake.read_text())["state"], "offline-fake-ids")


if __name__ == "__main__":
    unittest.main()
